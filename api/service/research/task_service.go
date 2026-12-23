package research

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/skill"
	"gorm.io/gorm"
)

var ErrResearchTaskConflict = errors.New("research task changed concurrently")

// ResolveDefaultResearchAgent picks the enterprise's designated research Agent
// (usage=Research, owner=0, enabled) so task creation needs no Agent selection.
func ResolveDefaultResearchAgent(ctx context.Context, eid int64) (*model.Agent, error) {
	if eid <= 0 {
		return nil, fmt.Errorf("enterprise is required")
	}
	var agent model.Agent
	err := model.DB.WithContext(ctx).
		Where("eid = ? AND agent_usage = ? AND owner_id = ? AND enable = ?",
			eid, model.AgentUsageResearch, model.AgentOwnerEnterprise, true).
		Order("sort DESC").Order("agent_id DESC").
		First(&agent).Error
	if err != nil {
		return nil, err
	}
	return &agent, nil
}

type ResearchTaskFilter struct {
	AgentID int64
	Status  string
	Offset  int
	Limit   int
}

// ResolveResearchTaskRuntime loads the authenticated task owner and Agent,
// then applies the same Agent, Web Search and Skill Library gates used at run time.
func ResolveResearchTaskRuntime(ctx context.Context, eid, userID, agentID int64, skillName string) (*model.User, *model.Agent, *skill.Skill, error) {
	if eid <= 0 || userID <= 0 || agentID <= 0 {
		return nil, nil, nil, fmt.Errorf("enterprise, task owner and Agent are required")
	}
	user, err := model.GetUserByIDAndEidWithContext(ctx, eid, userID)
	if err != nil {
		return nil, nil, nil, err
	}
	agent, err := model.GetAgentByIDWithContext(ctx, eid, agentID)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := ValidateResearchAgentAccess(ctx, agent, user); err != nil {
		return nil, nil, nil, err
	}
	if err := ValidateResearchWebSearchAccess(agent); err != nil {
		return nil, nil, nil, err
	}
	loadedSkill, err := ValidateResearchSkillAccess(ctx, agent, user, skillName)
	if err != nil {
		return nil, nil, nil, err
	}
	return user, agent, loadedSkill, nil
}

func ListResearchTasks(ctx context.Context, eid, userID int64, filter ResearchTaskFilter) (int64, []*model.ResearchTaskRecord, error) {
	query := model.DB.WithContext(ctx).Model(&model.ResearchTaskRecord{}).
		Where("eid = ? AND user_id = ? AND status <> ?", eid, userID, model.ResearchTaskStatusDeleted)
	if filter.AgentID > 0 {
		query = query.Where("agent_id = ?", filter.AgentID)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return 0, nil, err
	}
	var items []*model.ResearchTaskRecord
	if err := query.Order("updated_time DESC, id DESC").Offset(filter.Offset).Limit(filter.Limit).Find(&items).Error; err != nil {
		return 0, nil, err
	}
	// 存量 archived 行读兼容映射为 paused（回填 SQL 执行前的保底）。
	for _, item := range items {
		if item.Status == model.ResearchTaskStatusArchived {
			item.Status = model.ResearchTaskStatusPaused
		}
	}
	return count, items, nil
}

func GetResearchTask(ctx context.Context, eid, userID int64, taskKey string) (*model.ResearchTaskRecord, error) {
	var task model.ResearchTaskRecord
	err := model.DB.WithContext(ctx).
		Where("eid = ? AND user_id = ? AND task_id = ?", eid, userID, taskKey).
		First(&task).Error
	if err != nil {
		return nil, err
	}
	return &task, nil
}

func CreateResearchTask(ctx context.Context, task *model.ResearchTaskRecord) error {
	if task == nil {
		return fmt.Errorf("research task is required")
	}
	return model.DB.WithContext(ctx).Create(task).Error
}

// SaveResearchTask applies an optimistic update. It deliberately does not write
// status so a stale task form cannot overwrite a concurrent pause or archive.
func SaveResearchTask(ctx context.Context, task *model.ResearchTaskRecord) error {
	if task == nil || task.ID <= 0 {
		return fmt.Errorf("research task is required")
	}
	now := time.Now().UTC().UnixMilli()
	if now <= task.UpdatedTime {
		now = task.UpdatedTime + 1
	}
	updates := map[string]interface{}{
		"agent_id":            task.AgentID,
		"name":                task.Name,
		"description":         task.Description,
		"research_scope":      task.ResearchScope,
		"focus_topics":        task.FocusTopics,
		"exclusions":          task.Exclusions,
		"skill_name":          task.SkillName,
		"skill_version":       task.SkillVersion,
		"trigger_source":      task.TriggerSource,
		"trigger_config":      task.TriggerConfig,
		"schedule_type":       task.ScheduleType,
		"schedule_config":     task.ScheduleConfig,
		"timezone":            task.Timezone,
		"next_run_at":         task.NextRunAt,
		"time_window_config":  task.TimeWindowConfig,
		"context_config":      task.ContextConfig,
		"output_config":       task.OutputConfig,
		"notification_config": task.NotificationConfig,
		"updated_time":        now,
	}
	result := model.DB.WithContext(ctx).Model(&model.ResearchTaskRecord{}).
		Where("id = ? AND eid = ? AND user_id = ? AND updated_time = ? AND status <> ?",
			task.ID, task.Eid, task.UserID, task.UpdatedTime, model.ResearchTaskStatusArchived).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrResearchTaskConflict
	}
	task.UpdatedTime = now
	return nil
}

// UpdateResearchTaskStatus changes task state and cancels queued runs atomically.
func UpdateResearchTaskStatus(ctx context.Context, task *model.ResearchTaskRecord, status string) error {
	if task == nil || task.ID <= 0 {
		return fmt.Errorf("research task is required")
	}
	switch status {
	case model.ResearchTaskStatusPaused, model.ResearchTaskStatusCompleted,
		model.ResearchTaskStatusDeleted, model.ResearchTaskStatusArchived:
	default:
		return fmt.Errorf("unsupported research task status %q", status)
	}
	// 终态幂等：已经是目标状态就不再重复写。
	if task.Status == status {
		return nil
	}
	now := time.Now().UTC().UnixMilli()
	if now <= task.UpdatedTime {
		now = task.UpdatedTime + 1
	}
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.ResearchTaskRecord{}).
			Where("id = ? AND eid = ? AND user_id = ? AND updated_time = ? AND status <> ?",
				task.ID, task.Eid, task.UserID, task.UpdatedTime, model.ResearchTaskStatusArchived).
			Updates(map[string]interface{}{
				"status":       status,
				"next_run_at":  0,
				"updated_time": now,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrResearchTaskConflict
		}
		errorCode := "task_paused"
		errorMessage := "queued research run cancelled because its task was paused"
		if status == model.ResearchTaskStatusCompleted || status == model.ResearchTaskStatusArchived {
			errorCode = "task_completed"
			errorMessage = "queued research run cancelled because its task was completed"
		} else if status == model.ResearchTaskStatusDeleted {
			errorCode = "task_deleted"
			errorMessage = "queued research run cancelled because its task was deleted"
		}
		return tx.Model(&model.ResearchRunRecord{}).
			Where("task_id = ? AND eid = ? AND user_id = ? AND status = ?",
				task.ID, task.Eid, task.UserID, model.ResearchRunStatusQueued).
			Updates(map[string]interface{}{
				"status":        model.ResearchRunStatusCancelled,
				"started_at":    0,
				"completed_at":  now,
				"next_retry_at": 0,
				"error_code":    errorCode,
				"error_message": errorMessage,
				"updated_time":  now,
			}).Error
	})
	if err != nil {
		return err
	}
	task.Status = status
	task.NextRunAt = 0
	task.UpdatedTime = now
	return nil
}

func ResumeResearchTask(ctx context.Context, task *model.ResearchTaskRecord, nextRunAt int64) error {
	if task == nil || task.ID <= 0 {
		return fmt.Errorf("research task is required")
	}
	if task.Status == model.ResearchTaskStatusDeleted {
		return ErrResearchTaskConflict
	}
	now := time.Now().UTC().UnixMilli()
	if now <= task.UpdatedTime {
		now = task.UpdatedTime + 1
	}
	result := model.DB.WithContext(ctx).Model(&model.ResearchTaskRecord{}).
		Where("id = ? AND eid = ? AND user_id = ? AND updated_time = ? AND status <> ?",
			task.ID, task.Eid, task.UserID, task.UpdatedTime, model.ResearchTaskStatusDeleted).
		Updates(map[string]interface{}{
			"status":       model.ResearchTaskStatusActive,
			"next_run_at":  nextRunAt,
			"updated_time": now,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrResearchTaskConflict
	}
	task.Status = model.ResearchTaskStatusActive
	task.NextRunAt = nextRunAt
	task.UpdatedTime = now
	return nil
}

func ListResearchTaskRuns(ctx context.Context, task *model.ResearchTaskRecord, offset, limit int) (int64, []*model.ResearchRunRecord, error) {
	if task == nil {
		return 0, nil, fmt.Errorf("research task is required")
	}
	query := model.DB.WithContext(ctx).Model(&model.ResearchRunRecord{}).
		Where("task_id = ? AND eid = ? AND user_id = ?", task.ID, task.Eid, task.UserID)
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return 0, nil, err
	}
	var items []*model.ResearchRunRecord
	if err := query.Order("created_time DESC, id DESC").Offset(offset).Limit(limit).Find(&items).Error; err != nil {
		return 0, nil, err
	}
	return count, items, nil
}

func GetResearchRun(ctx context.Context, eid, userID int64, runKey string) (*model.ResearchRunRecord, error) {
	var run model.ResearchRunRecord
	err := model.DB.WithContext(ctx).
		Where("eid = ? AND user_id = ? AND run_id = ?", eid, userID, runKey).
		First(&run).Error
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func GetResearchReport(ctx context.Context, eid, userID int64, reportKey string) (*model.ResearchReportRecord, error) {
	var report model.ResearchReportRecord
	err := model.DB.WithContext(ctx).
		Where("eid = ? AND user_id = ? AND report_id = ?", eid, userID, reportKey).
		First(&report).Error
	if err != nil {
		return nil, err
	}
	return &report, nil
}

func ListResearchEvidence(ctx context.Context, report *model.ResearchReportRecord) ([]*model.ResearchEvidenceRecord, error) {
	if report == nil {
		return nil, fmt.Errorf("research report is required")
	}
	var evidence []*model.ResearchEvidenceRecord
	err := model.DB.WithContext(ctx).
		Where("eid = ? AND task_id = ? AND report_id = ?", report.Eid, report.TaskID, report.ReportID).
		Order("publisher ASC, title ASC").
		Find(&evidence).Error
	if err != nil {
		return nil, err
	}
	return evidence, nil
}
