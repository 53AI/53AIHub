package model

import (
	"context"
	"encoding/json"
	"math"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RAGFileRunStatusRepairResult 描述单个文件的修复判定。
// Scenario 取值：skip（无需/无法修复）、restore_from_stats（按 run 统计快照恢复）、
// restore_from_jobs（按任务重算恢复）、reset_not_started（从未跑过 RAG 管线）。
type RAGFileRunStatusRepairResult struct {
	FileID    int64  `json:"file_id"`
	Scenario  string `json:"scenario"`
	Reason    string `json:"reason"`
	OldStatus string `json:"old_status"`
	OldRunID  string `json:"old_run_id"`
	NewStatus string `json:"new_status"`
	NewRunID  string `json:"new_run_id"`
	NewInfo   string `json:"new_info"`
	Applied   bool   `json:"applied"`
}

// RepairRAGFileRunStatus 修复被独立任务 run 覆盖的文件 RAG 状态。
//
// 独立任务（ES 分片对账、图谱/Wiki 生成等）的 run 不应写入文件 cleaning_rule_info，
// 历史版本因独立任务列表不一致，会把 run_status 覆盖成 pending 并把 run_id 改成独立 run。
// 这里只处理 run_status=pending 且当前 run 全部由独立任务组成、且存在最近一次真实 RAG run 的文件：
// 优先用 rag_file_run_stats 快照恢复，缺失则按目标 run 的 job 重算；从未跑过 RAG 管线的文件回到 not_started。
// apply=false 时只计算并返回预览结果，不写库。
func RepairRAGFileRunStatus(ctx context.Context, db *gorm.DB, fileID int64, apply bool) (RAGFileRunStatusRepairResult, error) {
	result := RAGFileRunStatusRepairResult{FileID: fileID, Scenario: "skip"}
	if db == nil {
		db = DB
	}
	db = db.WithContext(ctx)

	var file File
	if err := db.Select("id", "eid", "library_id", "type", "run_status", "cleaning_rule_info").First(&file, fileID).Error; err != nil {
		return result, err
	}
	result.OldStatus = strings.TrimSpace(file.RunStatus)

	var info FileCleaningRuleInfo
	if strings.TrimSpace(file.CleaningRuleInfo) != "" {
		if err := json.Unmarshal([]byte(file.CleaningRuleInfo), &info); err != nil {
			result.Reason = "cleaning_rule_info 解析失败"
			return result, nil
		}
	}
	result.OldRunID = strings.TrimSpace(info.RunID)

	if result.OldStatus != RagJobStatusPending {
		result.Reason = "run_status 不是 pending"
		return result, nil
	}
	if result.OldRunID == "" {
		result.Reason = "缺少 run_id"
		return result, nil
	}

	currentJobs, err := loadRunJobs(db, result.OldRunID)
	if err != nil {
		return result, err
	}
	if len(currentJobs) == 0 {
		result.Reason = "当前 run 无任务记录"
		return result, nil
	}
	for _, job := range currentJobs {
		if !IsStandalonePipelineJobType(job.Type) {
			result.Reason = "当前 run 含 RAG 管线任务"
			return result, nil
		}
	}

	targetJobs, err := loadNonStandaloneFileJobs(db, file.Eid, file.ID)
	if err != nil {
		return result, err
	}
	targetRunID := latestRunID(targetJobs)
	if targetRunID == "" && len(targetJobs) == 0 {
		// 从未跑过 RAG 管线：独立任务 run 的写入没有可恢复的来源。
		result.Scenario = "reset_not_started"
		result.NewStatus = "not_started"
		info.RunID = ""
		info.Status = ""
		info.Progress = 0
		info.SuccessCount = 0
		info.FailureCount = 0
		info.TotalSteps = 0
		info.StartTime = 0
		info.EndTime = 0
		info.CurrentJobType = ""
		info.StepKey, info.StepName, info.StepMode = "", "", ""
		info.NextStepKey, info.NextStepName, info.NextStepMode = "", "", ""
		newInfoBytes, err := json.Marshal(info)
		if err != nil {
			return result, err
		}
		result.NewInfo = string(newInfoBytes)
		return finishRepairResult(ctx, db, &file, result, apply)
	}
	if targetRunID == "" {
		result.Reason = "未找到最近一次 RAG run"
		return result, nil
	}
	result.NewRunID = targetRunID

	info.RunID = targetRunID
	info.EndTime = 0
	info.CurrentJobType = ""
	restoredFromStats := false
	var stats RagFileRunStats
	if err := db.Where("run_id = ? AND file_id = ?", targetRunID, file.ID).First(&stats).Error; err == nil {
		restoredFromStats = true
	} else if err != gorm.ErrRecordNotFound {
		return result, err
	}
	if restoredFromStats {
		info.Status = stats.Status
		if info.Status == "interrupted" {
			info.Status = RagJobStatusFailed
		}
		info.Progress = stats.Progress
		info.SuccessCount = stats.SuccessCount
		info.FailureCount = stats.FailureCount
		info.TotalSteps = stats.TotalSteps
		info.StartTime = stats.StartTime
		info.EndTime = stats.EndTime
	}

	runJobs := filterJobsByRun(targetJobs, targetRunID)
	if !restoredFromStats {
		status, progress, successCount, failureCount, totalSteps, startTime, endTime := computeRunInfo(runJobs)
		info.Status = status
		info.Progress = progress
		info.SuccessCount = successCount
		info.FailureCount = failureCount
		info.TotalSteps = totalSteps
		info.StartTime = startTime
		info.EndTime = endTime
	}
	applyStepFields(&info, runJobs)
	result.Scenario = "restore_from_jobs"
	if restoredFromStats {
		result.Scenario = "restore_from_stats"
	}
	result.NewStatus = info.Status
	newInfoBytes, err := json.Marshal(info)
	if err != nil {
		return result, err
	}
	result.NewInfo = string(newInfoBytes)
	return finishRepairResult(ctx, db, &file, result, apply)
}

func loadRunJobs(db *gorm.DB, runID string) ([]RagJob, error) {
	var jobs []RagJob
	err := db.Select("job_id", "type", "status", "run_id", "pipeline_id", "created_time", "completion_time", "runtime_profile_json").
		Where("run_id = ?", runID).Order("job_id ASC").Find(&jobs).Error
	return jobs, err
}

func loadNonStandaloneFileJobs(db *gorm.DB, eid, fileID int64) ([]RagJob, error) {
	var jobs []RagJob
	err := db.Select("job_id", "type", "status", "run_id", "pipeline_id", "created_time", "completion_time", "runtime_profile_json").
		Where("eid = ? AND related_id = ?", eid, fileID).Order("job_id ASC").Find(&jobs).Error
	if err != nil {
		return nil, err
	}
	result := jobs[:0]
	for _, job := range jobs {
		if !IsStandalonePipelineJobType(job.Type) {
			result = append(result, job)
		}
	}
	return result, nil
}

func filterJobsByRun(jobs []RagJob, runID string) []RagJob {
	result := make([]RagJob, 0, len(jobs))
	for _, job := range jobs {
		if job.RunID == runID {
			result = append(result, job)
		}
	}
	return result
}

// latestRunID 取最近一次 RAG run：created_time 最大，时间相同取 job_id 更大者。
func latestRunID(jobs []RagJob) string {
	var latest RagJob
	for _, job := range jobs {
		if latest.RunID == "" || job.CreatedTime > latest.CreatedTime ||
			(job.CreatedTime == latest.CreatedTime && job.JobID > latest.JobID) {
			latest = job
		}
	}
	return latest.RunID
}

// computeRunInfo 复刻 UpdateFileCleaningRuleInfoHelper 的统计口径（不写库）。
func computeRunInfo(jobs []RagJob) (status string, progress, successCount, failureCount, totalSteps int, startTime, endTime int64) {
	hasInterrupted := false
	processingCount := 0
	pendingCount := 0
	pausedCount := 0
	fatalFailureCount := 0
	nonFatalContentCleaningFailureCount := 0
	for _, job := range jobs {
		if job.CreatedTime > 0 && (startTime == 0 || job.CreatedTime < startTime) {
			startTime = job.CreatedTime
		}
		if job.CompletionTime > endTime {
			endTime = job.CompletionTime
		}
		switch job.Status {
		case RagJobStatusSuccess:
			successCount++
		case RagJobStatusFailed:
			failureCount++
			if job.Type == string(RagPipelineStepKeyContentCleaning) {
				nonFatalContentCleaningFailureCount++
			} else {
				fatalFailureCount++
			}
		case RagJobStatusPaused:
			pausedCount++
		case RagJobStatusPending:
			pendingCount++
		case RagJobStatusProcessing:
			processingCount++
		case RagJobStatusCancelled:
			hasInterrupted = true
		}
	}
	totalSteps = len(jobs)
	switch {
	case hasInterrupted || fatalFailureCount > 0:
		status = RagJobStatusFailed
	case totalSteps > 0 && successCount+nonFatalContentCleaningFailureCount == totalSteps:
		status = RagJobStatusSuccess
		progress = 100
	case pendingCount == 0 && processingCount == 0 && pausedCount > 0:
		status = "waiting"
	case processingCount > 0:
		status = RagJobStatusProcessing
	case successCount == 0 && failureCount == 0:
		status = RagJobStatusPending
	default:
		status = RagJobStatusProcessing
	}
	if totalSteps > 0 && progress < 100 {
		progress = int(math.Min(100, float64(successCount+failureCount)/float64(totalSteps)*100))
	}
	return status, progress, successCount, failureCount, totalSteps, startTime, endTime
}

// applyStepFields 按任务顺序填充当前/下一步信息。
func applyStepFields(info *FileCleaningRuleInfo, jobs []RagJob) {
	currentIndex := -1
	for i := range jobs {
		if jobs[i].Status != RagJobStatusSuccess {
			currentIndex = i
			break
		}
	}
	if currentIndex < 0 {
		info.StepKey, info.StepName, info.StepMode = "", "", ""
	} else {
		job := &jobs[currentIndex]
		info.StepKey = job.Type
		info.StepName = getStepDisplayName(job.Type)
		info.StepMode = resolveJobStepMode(job)
	}
	info.NextStepKey, info.NextStepName, info.NextStepMode = "", "", ""
	for i := currentIndex + 1; i < len(jobs); i++ {
		job := &jobs[i]
		if job.Status == RagJobStatusPending || job.Status == RagJobStatusProcessing || job.Status == RagJobStatusPaused {
			info.NextStepKey = job.Type
			info.NextStepName = getStepDisplayName(job.Type)
			info.NextStepMode = resolveJobStepMode(job)
			break
		}
	}
}

func finishRepairResult(ctx context.Context, db *gorm.DB, file *File, result RAGFileRunStatusRepairResult, apply bool) (RAGFileRunStatusRepairResult, error) {
	if !apply {
		return result, nil
	}

	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked File
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("run_status", "cleaning_rule_info").First(&locked, file.ID).Error; err != nil {
			return err
		}
		var lockedInfo FileCleaningRuleInfo
		if strings.TrimSpace(locked.CleaningRuleInfo) != "" {
			if err := json.Unmarshal([]byte(locked.CleaningRuleInfo), &lockedInfo); err != nil {
				return err
			}
		}
		if strings.TrimSpace(locked.RunStatus) != result.OldStatus || strings.TrimSpace(lockedInfo.RunID) != result.OldRunID {
			result.Scenario = "skip"
			result.Reason = "文件状态已变化，跳过"
			return nil
		}
		updates := map[string]interface{}{"run_status": result.NewStatus}
		updates["cleaning_rule_info"] = result.NewInfo
		if err := tx.Model(&File{}).Where("id = ?", file.ID).Updates(updates).Error; err != nil {
			return err
		}
		result.Applied = true
		return nil
	})
	return result, err
}
