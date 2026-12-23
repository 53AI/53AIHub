package research

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	relaycontroller "github.com/53AI/53AIHub/controller/relay"
	"github.com/53AI/53AIHub/model"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	defaultSchedulerInterval = 15 * time.Second
	defaultWorkerCount       = 2
	maxResearchRunDuration   = 30 * time.Minute
	maxResearchRunAttempts   = 3
	maxHistoricalReports     = 5
	maxHistoricalEvents      = 30
)

type researchArtifact struct {
	Source   string `json:"source"`
	FileName string `json:"file_name"`
	Length   int    `json:"length"`
	SHA256   string `json:"sha256"`
	Path     string `json:"path"`
}

func storeResearchArtifact(root, runID, source, fileName string, raw []byte) (researchArtifact, error) {
	sum := sha256.Sum256(raw)
	path := filepath.Join(root, "research-diagnostics", runID+".raw")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return researchArtifact{}, err
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		return researchArtifact{}, err
	}
	return researchArtifact{Source: source, FileName: fileName, Length: len(raw), SHA256: hex.EncodeToString(sum[:]), Path: path}, nil
}

// classifyResearchRunFailure 区分上游故障与研究结果校验错误。
// Relay 无 sandbox 交付常是上游 403/429/5xx 的下游症状，
// 落库成 result_semantic_invalid 会掩盖真实故障，必须单列。
func classifyResearchRunFailure(err error) string {
	if err == nil {
		return "result_semantic_invalid"
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"ip access denied", "api-key", "api key", "http 401", "http 403", "http 429", "unauthorized", "forbidden", "rate limit"} {
		if strings.Contains(message, marker) {
			return "upstream_rejected"
		}
	}
	for _, marker := range []string{"http 500", "http 502", "http 503", "http 504", "upstream_unavailable", "server error"} {
		if strings.Contains(message, marker) {
			return "upstream_unavailable"
		}
	}
	return classifyResearchValidationFailure(err)
}

// researchValidationFailError 构造落库错误文案。
// 上游故障的 err 已含根因（如 IP access denied），不再附加旧 artifact 元数据误导。
func researchValidationFailError(err error, artifact researchArtifact) error {
	if strings.HasPrefix(classifyResearchRunFailure(err), "upstream_") {
		return err
	}
	return fmt.Errorf("%w (校验路径: %s；原始交付来源=%s/%s 长度=%d SHA-256=%s artifact_id=%s)", err, validationErrorPath(err), artifact.Source, artifact.FileName, artifact.Length, artifact.SHA256, filepath.Base(artifact.Path))
}

func classifyResearchValidationFailure(err error) string {
	if err == nil {
		return "result_semantic_invalid"
	}
	message := strings.ToLower(err.Error())
	if common.IsTruncationError(err) || strings.Contains(message, "unexpected eof") || strings.Contains(message, "incomplete") || strings.Contains(message, "exceeds 4 mib") {
		return "result_truncated"
	}
	for _, marker := range []string{"decode", "invalid character", "cannot unmarshal", "expected a single", "must be one of", "must be a string", "must be an array", "type mismatch", "change_type is invalid", "fact_status is invalid", "importance is invalid", "source_type is invalid", "evidence_status is invalid", "run_status", "facts are invalid", "evidence must contain at least one source"} {
		if strings.Contains(message, marker) {
			return "result_structure_invalid"
		}
	}
	return "result_semantic_invalid"
}

type Manager struct {
	interval time.Duration
	workers  chan struct{}
	// executeRunFunc 仅供测试注入，生产路径为空时走真实 executeRun。
	executeRunFunc func(ctx context.Context, runID string)
}

var (
	defaultManagerMu sync.Mutex
	defaultManager   *Manager
)

// StartScheduler starts the persistent research scheduler once per process.
// Call it only after the Skill Manager has been initialized.
func StartScheduler(ctx context.Context) *Manager {
	defaultManagerMu.Lock()
	if defaultManager != nil {
		manager := defaultManager
		defaultManagerMu.Unlock()
		return manager
	}
	manager := &Manager{
		interval: defaultSchedulerInterval,
		workers:  make(chan struct{}, defaultWorkerCount),
	}
	defaultManager = manager
	defaultManagerMu.Unlock()

	go manager.loop(ctx)
	return manager
}

func CurrentManager() *Manager {
	defaultManagerMu.Lock()
	defer defaultManagerMu.Unlock()
	return defaultManager
}

func (m *Manager) loop(ctx context.Context) {
	m.runCycle(ctx)
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.runCycle(ctx)
		}
	}
}

func (m *Manager) runCycle(ctx context.Context) {
	m.recoverStaleRuns(ctx)
	if err := m.enqueueDueTasks(ctx); err != nil {
		logger.Errorf(ctx, "研究调度：创建到期运行记录失败: %v", err)
	}
	m.dispatchQueuedRuns(ctx)
}

func (m *Manager) enqueueDueTasks(ctx context.Context) error {
	now := time.Now().UTC()
	nowMS := now.UnixMilli()
	var candidates []model.ResearchTaskRecord
	if err := model.DB.WithContext(ctx).
		Where("status = ? AND next_run_at > 0 AND next_run_at <= ?", model.ResearchTaskStatusActive, nowMS).
		Order("next_run_at ASC").
		Limit(50).
		Find(&candidates).Error; err != nil {
		return err
	}

	for i := range candidates {
		candidate := candidates[i]
		err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var task model.ResearchTaskRecord
			query := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("id = ? AND eid = ?", candidate.ID, candidate.Eid).
				First(&task)
			if errors.Is(query.Error, gorm.ErrRecordNotFound) {
				return nil
			}
			if query.Error != nil {
				return query.Error
			}
			if task.Status != model.ResearchTaskStatusActive || task.NextRunAt <= 0 || task.NextRunAt > nowMS {
				return nil
			}

			scheduledAt := task.NextRunAt
			run := model.ResearchRunRecord{
				RunID:          uuid.NewString(),
				TaskID:         task.ID,
				Eid:            task.Eid,
				UserID:         task.UserID,
				AgentID:        task.AgentID,
				IdempotencyKey: fmt.Sprintf("scheduled:%d", scheduledAt),
				TriggerType:    "scheduled",
				ScheduledAt:    scheduledAt,
				Status:         model.ResearchRunStatusQueued,
				SkillVersion:   task.SkillVersion,
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "task_id"}, {Name: "idempotency_key"}},
				DoNothing: true,
			}).Create(&run).Error; err != nil {
				return err
			}

			updates := map[string]interface{}{"updated_time": nowMS}
			if task.ScheduleType == model.ResearchScheduleOnce {
				updates["status"] = model.ResearchTaskStatusPaused
				updates["next_run_at"] = 0
			} else {
				next, nextErr := NextScheduledTime(task.ScheduleType, string(task.ScheduleConfig), task.Timezone, now)
				if nextErr != nil {
					updates["status"] = model.ResearchTaskStatusPaused
					updates["next_run_at"] = 0
					updates["last_run_status"] = "invalid_schedule"
					logger.Errorf(ctx, "研究调度：暂停无效计划 task_id=%s: %v", task.TaskID, nextErr)
				} else {
					updates["next_run_at"] = next.UTC().UnixMilli()
				}
			}
			return tx.Model(&model.ResearchTaskRecord{}).Where("id = ? AND eid = ?", task.ID, task.Eid).Updates(updates).Error
		})
		if err != nil {
			logger.Errorf(ctx, "研究调度：处理到期任务失败 task_id=%s: %v", candidate.TaskID, err)
		}
	}
	return nil
}

// dispatchRunNow 立刻启动一次运行，不等调度轮询。worker 已满时不阻塞调用方，
// 留给调度器稍后兜底。ctx 必须已脱离请求生命周期，否则 HTTP 返回后运行会被取消。
func (m *Manager) dispatchRunNow(ctx context.Context, runID string) {
	select {
	case m.workers <- struct{}{}:
	default:
		logger.Infof(ctx, "研究调度：立即运行 %s 暂无可用 worker，交由调度器稍后执行", runID)
		return
	}
	go func() {
		defer func() { <-m.workers }()
		if m.executeRunFunc != nil {
			m.executeRunFunc(ctx, runID)
			return
		}
		m.executeRun(ctx, runID)
	}()
}

func (m *Manager) dispatchQueuedRuns(ctx context.Context) {
	available := cap(m.workers) - len(m.workers)
	if available <= 0 {
		return
	}
	var queued []model.ResearchRunRecord
	if err := model.DB.WithContext(ctx).
		Where("status = ? AND (next_retry_at = 0 OR next_retry_at <= ?)", model.ResearchRunStatusQueued, time.Now().UTC().UnixMilli()).
		Order("created_time ASC, id ASC").
		Limit(available).
		Find(&queued).Error; err != nil {
		logger.Errorf(ctx, "研究调度：读取排队任务失败: %v", err)
		return
	}
	for _, run := range queued {
		select {
		case m.workers <- struct{}{}:
			go func(runID string) {
				defer func() { <-m.workers }()
				m.executeRun(ctx, runID)
			}(run.RunID)
		default:
			return
		}
	}
}

func (m *Manager) recoverStaleRuns(ctx context.Context) {
	cutoff := time.Now().UTC().Add(-maxResearchRunDuration).UnixMilli()
	now := time.Now().UTC().UnixMilli()
	var staleRuns []model.ResearchRunRecord
	if err := model.DB.WithContext(ctx).
		Where("status = ? AND started_at > 0 AND started_at < ?", model.ResearchRunStatusRunning, cutoff).
		Find(&staleRuns).Error; err != nil {
		logger.Errorf(ctx, "研究调度：读取中断运行记录失败: %v", err)
		return
	}
	for _, run := range staleRuns {
		err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if run.Attempt >= maxResearchRunAttempts {
				update := tx.Model(&model.ResearchRunRecord{}).
					Where("run_id = ? AND status = ?", run.RunID, model.ResearchRunStatusRunning).
					Updates(map[string]interface{}{
						"status": model.ResearchRunStatusFailed, "started_at": 0, "next_retry_at": 0,
						"completed_at": now, "error_code": "worker_interrupted",
						"error_message": "worker stopped before completion and the retry limit was exhausted",
						"updated_time":  now,
					})
				if update.Error != nil {
					return update.Error
				}
				if update.RowsAffected == 0 {
					return nil
				}
				return tx.Model(&model.ResearchTaskRecord{}).
					Where("id = ? AND eid = ?", run.TaskID, run.Eid).
					Updates(map[string]interface{}{
						"last_run_at": now, "last_run_status": model.ResearchRunStatusFailed, "updated_time": now,
					}).Error
			}
			return tx.Model(&model.ResearchRunRecord{}).
				Where("run_id = ? AND status = ?", run.RunID, model.ResearchRunStatusRunning).
				Updates(map[string]interface{}{
					"status": model.ResearchRunStatusQueued, "started_at": 0, "next_retry_at": 0,
					"error_code":    "worker_interrupted",
					"error_message": "previous worker did not complete before the recovery threshold; queued for retry",
					"updated_time":  now,
				}).Error
		})
		if err != nil {
			logger.Errorf(ctx, "研究调度：恢复中断任务失败 run_id=%s: %v", run.RunID, err)
		}
	}
}
func (m *Manager) executeRun(ctx context.Context, runID string) {
	runCtx, cancel := context.WithTimeout(ctx, maxResearchRunDuration)
	defer cancel()
	ctx = runCtx
	now := time.Now().UTC().UnixMilli()
	claim := model.DB.WithContext(ctx).
		Model(&model.ResearchRunRecord{}).
		Where("run_id = ? AND status = ?", runID, model.ResearchRunStatusQueued).
		Updates(map[string]interface{}{
			"status":        model.ResearchRunStatusRunning,
			"attempt":       gorm.Expr("attempt + 1"),
			"started_at":    now,
			"next_retry_at": 0,
			"updated_time":  now,
		})
	if claim.Error != nil || claim.RowsAffected == 0 {
		return
	}

	var run model.ResearchRunRecord
	if err := model.DB.WithContext(ctx).Where("run_id = ?", runID).First(&run).Error; err != nil {
		logger.Errorf(ctx, "研究执行：读取运行记录失败 run_id=%s: %v", runID, err)
		return
	}
	startedAt := time.Now().UTC()
	fail := func(code string, err error, agentRunID string, conversationID int64, requestID string) {
		finished := time.Now().UTC()
		// 结论先行：上游故障单独高亮，日志一眼可见，不再淹没在校验错误里。
		if strings.HasPrefix(code, "upstream_") {
			logger.Errorf(ctx, "【研究执行】上游故障导致运行失败 run_id=%s 分类=%s 根因=%v", run.RunID, code, err)
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			requeued := model.DB.WithContext(context.Background()).
				Model(&model.ResearchRunRecord{}).
				Where("run_id = ? AND status = ?", run.RunID, model.ResearchRunStatusRunning).
				Updates(map[string]interface{}{
					"status": model.ResearchRunStatusQueued, "started_at": 0, "next_retry_at": 0,
					"attempt":      gorm.Expr("CASE WHEN attempt > 0 THEN attempt - 1 ELSE 0 END"),
					"completed_at": 0, "error_code": "worker_interrupted",
					"error_message": "worker context cancelled during shutdown; queued for recovery",
					"updated_time":  finished.UnixMilli(),
				})
			if requeued.Error != nil {
				logger.Errorf(ctx, "研究执行：关闭时恢复运行记录失败 run_id=%s: %v", run.RunID, requeued.Error)
			}
			return
		}

		retry := shouldRetryResearchRun(code, err, run.Attempt)
		runStatus := model.ResearchRunStatusFailed
		if code == "task_archived" {
			runStatus = model.ResearchRunStatusCancelled
		}
		completedAt := finished.UnixMilli()
		nextRetryAt := int64(0)
		if retry {
			runStatus = model.ResearchRunStatusQueued
			completedAt = 0
			nextRetryAt = finished.Add(researchRetryDelay(run.Attempt)).UnixMilli()
		}
		runUpdate := model.DB.WithContext(context.Background()).
			Model(&model.ResearchRunRecord{}).
			Where("run_id = ? AND status = ?", run.RunID, model.ResearchRunStatusRunning).
			Updates(map[string]interface{}{
				"status": runStatus, "started_at": 0, "next_retry_at": nextRetryAt,
				"completed_at": completedAt, "duration_ms": finished.Sub(startedAt).Milliseconds(),
				"agent_run_id": agentRunID, "conversation_id": conversationID,
				"request_id": requestID, "error_code": code,
				"error_message": truncateRunError(err), "updated_time": finished.UnixMilli(),
			})
		if runUpdate.Error != nil {
			logger.Errorf(ctx, "研究执行：更新失败运行记录失败 run_id=%s: %v", run.RunID, runUpdate.Error)
			return
		}
		if runUpdate.RowsAffected == 0 {
			logger.Warnf(ctx, "研究执行：运行状态已被其他调度流程变更，忽略本次失败回写 run_id=%s", run.RunID)
			return
		}
		if retry {
			logger.Warnf(ctx, "研究执行：运行失败，安排第 %d 次重试 run_id=%s retry_at=%s err=%v",
				run.Attempt+1, run.RunID, time.UnixMilli(nextRetryAt).UTC().Format(time.RFC3339), err)
			return
		}
		taskUpdate := model.DB.WithContext(context.Background()).
			Model(&model.ResearchTaskRecord{}).
			Where("id = ? AND eid = ?", run.TaskID, run.Eid).
			Updates(map[string]interface{}{
				"last_run_at": finished.UnixMilli(), "last_run_status": runStatus,
				"updated_time": finished.UnixMilli(),
			})
		if taskUpdate.Error != nil {
			logger.Errorf(ctx, "研究执行：更新任务失败状态失败 task_id=%d: %v", run.TaskID, taskUpdate.Error)
		}
	}
	var task model.ResearchTaskRecord
	if err := model.DB.WithContext(ctx).Where("id = ? AND eid = ?", run.TaskID, run.Eid).First(&task).Error; err != nil {
		fail("task_not_found", err, "", 0, run.RequestID)
		return
	}
	if task.Status == model.ResearchTaskStatusArchived || task.Status == model.ResearchTaskStatusCompleted || task.Status == model.ResearchTaskStatusDeleted {
		fail("task_finished", fmt.Errorf("research task is finished"), "", 0, run.RequestID)
		return
	}
	agent, err := model.GetAgentByIDWithContext(ctx, task.Eid, task.AgentID)
	if err != nil {
		fail("agent_not_found", err, "", 0, run.RequestID)
		return
	}
	user, err := model.GetUserByIDAndEidWithContext(ctx, task.Eid, task.UserID)
	if err != nil {
		fail("task_owner_not_found", err, "", 0, run.RequestID)
		return
	}
	if err := ValidateResearchAgentAccess(ctx, agent, user); err != nil {
		fail("agent_access_denied", err, "", 0, run.RequestID)
		return
	}
	if err := ValidateResearchWebSearchAccess(agent); err != nil {
		fail("web_search_not_configured", err, "", 0, run.RequestID)
		return
	}
	skillInfo, err := ValidateResearchSkillAccess(ctx, agent, user, task.SkillName)
	if err != nil {
		fail("skill_not_available", err, "", 0, run.RequestID)
		return
	}
	task.SkillVersion = skillInfo.Version
	run.AgentID = task.AgentID
	runContextUpdatedAt := time.Now().UTC().UnixMilli()
	if runContextUpdatedAt <= run.UpdatedTime {
		runContextUpdatedAt = run.UpdatedTime + 1
	}
	runContextUpdate := model.DB.WithContext(ctx).Model(&model.ResearchRunRecord{}).
		Where("run_id = ? AND status = ?", run.RunID, model.ResearchRunStatusRunning).
		Updates(map[string]interface{}{
			"agent_id": task.AgentID, "skill_version": skillInfo.Version, "updated_time": runContextUpdatedAt,
		})
	if runContextUpdate.Error != nil {
		fail("run_context_update_failed", runContextUpdate.Error, "", 0, run.RequestID)
		return
	}
	if runContextUpdate.RowsAffected == 0 {
		logger.Warnf(ctx, "研究执行：运行状态已变化，停止后续执行 run_id=%s", run.RunID)
		return
	}

	conversation, _, err := resolveResearchConversation(ctx, &task, agent, startedAt)
	if err != nil {
		fail("conversation_create_failed", err, "", 0, run.RequestID)
		return
	}
	requestID := "research-" + uuid.NewString()
	conversationUpdate := model.DB.WithContext(ctx).Model(&model.ResearchRunRecord{}).
		Where("run_id = ? AND status = ?", run.RunID, model.ResearchRunStatusRunning).
		Updates(map[string]interface{}{
			"conversation_id": conversation.ConversationID,
			"request_id":      requestID,
			"updated_time":    time.Now().UTC().UnixMilli(),
		})
	if conversationUpdate.Error != nil {
		fail("run_context_update_failed", conversationUpdate.Error, "", conversation.ConversationID, requestID)
		return
	}
	if conversationUpdate.RowsAffected == 0 {
		logger.Warnf(ctx, "研究执行：运行状态已变化，停止后续执行 run_id=%s", run.RunID)
		return
	}

	prompt, contextHash, err := buildResearchPrompt(ctx, &task, startedAt)
	if err != nil {
		fail("context_build_failed", err, "", conversation.ConversationID, requestID)
		return
	}
	// 邮件回复追问：run 上持久化的 ContextHint 作为本次重点追加到 prompt。
	prompt = appendResearchHintToPrompt(prompt, run.ContextHint)
	result, err := relaycontroller.RunResearchSkill(ctx, relaycontroller.ResearchSkillRunInput{
		Agent:        agent,
		User:         user,
		Conversation: conversation,
		SkillName:    task.SkillName,
		Prompt:       prompt,
		RequestID:    requestID,
	})
	if err != nil {
		code := "agent_execution_failed"
		if strings.Contains(err.Error(), "without a sandbox result delivery") {
			code = "result_delivery_missing"
		}
		if upstream := classifyResearchRunFailure(err); strings.HasPrefix(upstream, "upstream_") {
			code = upstream
		}
		fail(code, err, "", conversation.ConversationID, requestID)
		return
	}
	artifactRoot := strings.TrimSpace(os.Getenv("RESEARCH_DIAGNOSTIC_DIR"))
	if artifactRoot == "" {
		artifactRoot = "data"
	}
	artifact, artifactErr := storeResearchArtifact(artifactRoot, run.RunID, result.Delivery.Source, result.Delivery.FileName, []byte(result.Delivery.Payload))
	if artifactErr != nil {
		fail("result_artifact_store_failed", artifactErr, result.AgentRunID, conversation.ConversationID, requestID)
		return
	}
	var candidate ResearchCandidateResult
	finalDelivery, finalArtifact := result.Delivery, artifact
	repairAttempted := false
	err = parseResearchCandidate(ctx, result.Delivery, &candidate)
	if err != nil {
		primaryErr := err
		if classifyResearchValidationFailure(err) == "result_structure_invalid" {
			repairAttempted = true
			repairPrompt := buildRepairPrompt(err, result.Delivery.Payload)
			repairedCandidate, repairedDelivery, repairedArtifact, repairErr := repairResearchCandidate(ctx, agent, user, task.SkillName, requestID, repairPrompt, artifactRoot, run.RunID)
			if repairErr == nil {
				candidate, finalDelivery, finalArtifact, err = repairedCandidate, repairedDelivery, repairedArtifact, nil
			} else {
				err = mergeRepairFailureMessage(primaryErr, repairErr)
			}
		}
		if err != nil {
			fail(classifyResearchRunFailure(primaryErr), researchValidationFailError(err, artifact), result.AgentRunID, conversation.ConversationID, requestID)
			return
		}
	}
	window, err := researchWindowForTask(&task, startedAt)
	if err != nil {
		fail("result_validation_failed", err, result.AgentRunID, conversation.ConversationID, requestID)
		return
	}
	var assembleRepairCallback researchAssembleRepairFunc
	if !repairAttempted {
		assembleRepairCallback = func(validationErr error) (ResearchCandidateResult, relaycontroller.ResearchDelivery, researchArtifact, error) {
			repairPrompt := buildRepairPrompt(validationErr, result.Delivery.Payload)
			return repairResearchCandidate(ctx, agent, user, task.SkillName, requestID, repairPrompt, artifactRoot, run.RunID)
		}
	}
	parsed, repairedCandidate, repairedDelivery, repairedArtifact, repaired, err := assembleResearchResultWithRepair(ctx, candidate, window, assembleRepairCallback)
	if repaired {
		repairAttempted = true
	}
	if err != nil {
		fail(classifyResearchRunFailure(err), researchValidationFailError(err, artifact), result.AgentRunID, conversation.ConversationID, requestID)
		return
	}
	if repaired {
		candidate, finalDelivery, finalArtifact = repairedCandidate, repairedDelivery, repairedArtifact
	}
	parsed.Delivery = ResearchDeliveryMetadata{Version: finalDelivery.Version, Source: finalDelivery.Source, FileName: finalDelivery.FileName, Status: "complete", ArtifactID: filepath.Base(finalArtifact.Path), PayloadLength: finalArtifact.Length, PayloadSHA256: finalArtifact.SHA256}
	snapshotJSON, err := json.Marshal(parsed)
	if err != nil {
		fail("result_encode_failed", err, result.AgentRunID, conversation.ConversationID, requestID)
		return
	}
	reportID, newEventCount, err := persistResearchResult(ctx, &task, &run, parsed, string(snapshotJSON), ResearchRunCompletion{
		AgentRunID: result.AgentRunID, ConversationID: conversation.ConversationID,
		RequestID: requestID, ContextHash: contextHash, SkillVersion: task.SkillVersion,
		DurationMs: time.Since(startedAt).Milliseconds(),
	})
	if err != nil {
		fail("result_persist_failed", err, result.AgentRunID, conversation.ConversationID, requestID)
		return
	}
	// P1 待确认建议：从报告跟进节提取一条高置信建议落库，供右栏待确认卡片展示；失败不影响主流程。
	_ = persistResearchPendingAction(ctx, task.Eid, &task, run.RunID, reportID, parsed.ReportMarkdown, parsed.RunStatus)
	// P0 主动推送：硬门槛通过 + 任务显式开启站内信时，给任务创建人投递一条研究进展通知。
	// 推送失败不影响研究主流程（deliverResearchInAppNotification 内部只记日志）。
	if shouldNotifyResearch(parsed.RunStatus, newEventCount, parsed.DirectMarkdown) && researchNotificationEnabled(task.NotificationConfig) {
		title := task.Name + " · 有新研究进展"
		if runes := []rune(title); len(runes) > 200 {
			title = string(runes[:200])
		}
		content := title + "\n\n" + truncateForNotification(parsed.ExecutiveSummary, 500) + "\n\n报告ID：" + reportID
		deliverResearchInAppNotification(ctx, task.Eid, task.UserID, content)
	}
	// 个人邮箱投递：任务显式开启 email 渠道时，把研究报告送达创建人的绑定邮箱。
	// 失败只记日志，不影响研究主流程。
	_ = deliverResearchEmail(ctx, &task, task.NotificationConfig, parsed.ReportMarkdown, parsed.RunStatus, reportID)
	// 跟进写入：研报生成后把完整结论写入公海客户跟进记录；与站内信/邮件独立并存、故障隔离。
	deliverResearchWebhook(ctx, &task, string(run.ContextHint), parsed.ReportMarkdown)
}

func truncateForNotification(value string, maxRunes int) string {
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes]) + "…"
}

func parseResearchCandidate(ctx context.Context, delivery relaycontroller.ResearchDelivery, candidate *ResearchCandidateResult) error {
	if delivery.Version != "1.0" || delivery.Source != "sandbox_file" || delivery.Status != "complete" || strings.TrimSpace(delivery.Payload) == "" {
		return fmt.Errorf("delivery.version/source/status/payload is invalid")
	}
	if markdown := directResearchMarkdown(delivery.Payload); markdown != "" {
		candidate.DirectMarkdown = markdown
		candidate.RunStatus = "success"
		return nil
	}
	if err := common.ParseLLMJSONInto(ctx, delivery.Payload, candidate, common.WithAllowUnknownFields()); err != nil {
		return err
	}
	// 宽松解析可能从普通说明文本里截出内嵌 JSON 片段（如 args={"msg":"x"}），
	// 解析成功但候选全空：这不是候选交付，必须报错而不是落成空 run_status。
	if isEmptyResearchCandidate(*candidate) {
		return fmt.Errorf("research delivery payload is neither a Markdown report nor a structured candidate (missing run_status/executive_summary/facts)")
	}
	return nil
}

// isEmptyResearchCandidate 判断宽松解析得到的候选是否完全没有业务字段。
func isEmptyResearchCandidate(candidate ResearchCandidateResult) bool {
	return strings.TrimSpace(candidate.ExecutiveSummary) == "" &&
		strings.TrimSpace(candidate.RunStatus) == "" &&
		len(candidate.Facts) == 0 && len(candidate.SearchQueries) == 0 &&
		len(candidate.Limitations) == 0 && candidate.SourcesChecked == 0
}

func repairResearchCandidate(ctx context.Context, agent *model.Agent, user *model.User, skillName, requestID, prompt, artifactRoot, runID string) (ResearchCandidateResult, relaycontroller.ResearchDelivery, researchArtifact, error) {
	// 隔离修复：使用全新的无历史 Debug 会话，避免冗长历史诱导模型回显指令；
	// 修复输入自足（prompt 内嵌原始候选与校验路径），不触发研究 Skill 再检索。
	repairConversation := &model.Conversation{
		Eid:              agent.Eid,
		UserID:           user.UserID,
		AgentID:          agent.AgentID,
		Source:           "research-repair",
		Title:            "研究结构修复 " + runID,
		Status:           model.ConversationStatusActive,
		ConversationType: model.ConversationTypeDebug,
		Model:            agent.Model,
	}
	if err := model.CreateConversationWithContext(ctx, repairConversation); err != nil {
		return ResearchCandidateResult{}, relaycontroller.ResearchDelivery{}, researchArtifact{}, fmt.Errorf("创建隔离修复会话失败：%w", err)
	}
	repairRequestID := "research-repair-" + uuid.NewString()
	result, err := relaycontroller.RunResearchSkill(ctx, relaycontroller.ResearchSkillRunInput{Agent: agent, User: user, Conversation: repairConversation, SkillName: skillName, Prompt: prompt, RequestID: repairRequestID})
	if err != nil {
		return ResearchCandidateResult{}, relaycontroller.ResearchDelivery{}, researchArtifact{}, fmt.Errorf("定向结构修复调用失败：%w", err)
	}
	artifact, err := storeResearchArtifact(artifactRoot, runID+"-repair", result.Delivery.Source, result.Delivery.FileName, []byte(result.Delivery.Payload))
	if err != nil {
		return ResearchCandidateResult{}, result.Delivery, researchArtifact{}, err
	}
	if protocol := classifyRepairOutput(result.Delivery.Payload); protocol != "" {
		return ResearchCandidateResult{}, result.Delivery, artifact, fmt.Errorf("修复交付校验失败（%s，来源=%s/%s artifact_id=%s）", protocol, artifact.Source, artifact.FileName, filepath.Base(artifact.Path))
	}
	var candidate ResearchCandidateResult
	if err := parseResearchCandidate(ctx, result.Delivery, &candidate); err != nil {
		return ResearchCandidateResult{}, result.Delivery, artifact, fmt.Errorf("修复交付校验失败（来源=%s/%s 长度=%d SHA-256=%s artifact_id=%s）：%w", artifact.Source, artifact.FileName, artifact.Length, artifact.SHA256, filepath.Base(artifact.Path), err)
	}
	return candidate, result.Delivery, artifact, nil
}

func researchWindowForTask(task *model.ResearchTaskRecord, now time.Time) (ResearchWindow, error) {
	location, err := time.LoadLocation(task.Timezone)
	if err != nil {
		return ResearchWindow{}, err
	}
	lookback := 24
	if task.ScheduleType == model.ResearchScheduleWeekly {
		lookback = 24 * 7
	}
	var config struct {
		LookbackHours int `json:"lookback_hours"`
	}
	if strings.TrimSpace(string(task.TimeWindowConfig)) != "" {
		if err := json.Unmarshal([]byte(task.TimeWindowConfig), &config); err != nil {
			return ResearchWindow{}, err
		}
		if config.LookbackHours > 0 {
			lookback = config.LookbackHours
		}
	}
	if lookback > 24*90 {
		lookback = 24 * 90
	}
	return ResearchWindow{Start: now.Add(-time.Duration(lookback) * time.Hour).In(location).Format(time.RFC3339), End: now.In(location).Format(time.RFC3339), Timezone: task.Timezone}, nil
}

func (m *Manager) TriggerTaskNow(ctx context.Context, eid, userID int64, taskID string) (*model.ResearchRunRecord, error) {
	return m.TriggerTaskNowWithHint(ctx, eid, userID, taskID, "")
}

func (m *Manager) TriggerTaskNowWithHint(ctx context.Context, eid, userID int64, taskID, hint string) (*model.ResearchRunRecord, error) {
	return m.TriggerTaskNowFromSource(ctx, eid, userID, taskID, hint, "manual")
}

// TriggerTaskNowFromSource 按触发来源创建即时运行（manual / email / webhook），
// 让执行记录能区分人工立即运行与邮件、Webhook 入向触发。
func (m *Manager) TriggerTaskNowFromSource(ctx context.Context, eid, userID int64, taskID, hint, triggerType string) (*model.ResearchRunRecord, error) {
	run, err := m.createManualRun(ctx, eid, userID, taskID, triggerType)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(hint) != "" {
		if err := model.DB.WithContext(ctx).Model(&model.ResearchRunRecord{}).
			Where("id = ?", run.ID).Update("context_hint", hint).Error; err != nil {
			return nil, err
		}
	}
	m.dispatchRunNow(context.WithoutCancel(ctx), run.RunID)
	return run, nil
}

// createManualRun 创建一次即时运行记录（不含追问正文），供普通立即运行与邮件追问复用。
func (m *Manager) createManualRun(ctx context.Context, eid, userID int64, taskID, triggerType string) (*model.ResearchRunRecord, error) {
	var task model.ResearchTaskRecord
	if err := model.DB.WithContext(ctx).
		Where("eid = ? AND user_id = ? AND task_id = ?", eid, userID, strings.TrimSpace(taskID)).
		First(&task).Error; err != nil {
		return nil, err
	}
	if task.Status == model.ResearchTaskStatusArchived || task.Status == model.ResearchTaskStatusCompleted || task.Status == model.ResearchTaskStatusDeleted {
		return nil, fmt.Errorf("finished research task cannot be run")
	}
	if triggerType != "email" && triggerType != "webhook" {
		triggerType = "manual"
	}
	run := &model.ResearchRunRecord{
		RunID:          uuid.NewString(),
		TaskID:         task.ID,
		Eid:            task.Eid,
		UserID:         task.UserID,
		AgentID:        task.AgentID,
		IdempotencyKey: triggerType + ":" + uuid.NewString(),
		TriggerType:    triggerType,
		ScheduledAt:    time.Now().UTC().UnixMilli(),
		Status:         model.ResearchRunStatusQueued,
		SkillVersion:   task.SkillVersion,
	}
	if err := model.DB.WithContext(ctx).Create(run).Error; err != nil {
		return nil, err
	}
	return run, nil
}

func TriggerTaskNow(ctx context.Context, eid, userID int64, taskID string) (*model.ResearchRunRecord, error) {
	return TriggerTaskNowWithHint(ctx, eid, userID, taskID, "")
}

// TriggerTaskNowWithHint 创建即时运行并把追问正文写入 run 的 ContextHint，
// 由 executeRun 注入研究 prompt，实现「结果邮件 → 回复追问 → 新报告」闭环。
func TriggerTaskNowWithHint(ctx context.Context, eid, userID int64, taskID, hint string) (*model.ResearchRunRecord, error) {
	return TriggerTaskNowFromSource(ctx, eid, userID, taskID, hint, "manual")
}

// TriggerTaskNowFromSource 按触发来源创建即时运行（manual / email / webhook）。
func TriggerTaskNowFromSource(ctx context.Context, eid, userID int64, taskID, hint, triggerType string) (*model.ResearchRunRecord, error) {
	manager := CurrentManager()
	if manager == nil {
		return nil, fmt.Errorf("research scheduler is not initialized")
	}
	return manager.TriggerTaskNowFromSource(ctx, eid, userID, taskID, hint, triggerType)
}

func ValidateResearchAgentAccess(ctx context.Context, agent *model.Agent, user *model.User) error {
	if agent == nil || user == nil || !agent.Enable || agent.Eid != user.Eid {
		return fmt.Errorf("Agent is unavailable to this task owner")
	}
	if user.Status != model.UserStatusJoined || user.Type == model.UserTypeVisitor {
		return fmt.Errorf("research task owner is not an active registered user")
	}
	if agent.ChannelType == model.ChannelApiDify || agent.IsOpenClawWSCompatible() {
		return fmt.Errorf("research tasks require a native Hub Agent Loop, not an externally hosted Agent")
	}
	switch agent.AgentUsage {
	case model.AgentUsageWorkAI, model.AgentUsageResearch:
		if agent.OwnerID > model.AgentOwnerEnterprise && agent.OwnerID != user.UserID {
			return fmt.Errorf("personal Agent is owned by another user")
		}
		return nil
	case model.AgentUsageHub:
		// Continue with the same enterprise/personal Agent permission checks
		// used by the normal Hub Agent route.
	default:
		return fmt.Errorf("research tasks require a Hub or WorkAI Agent")
	}
	if agent.OwnerID > model.AgentOwnerEnterprise {
		if agent.OwnerID != user.UserID {
			return fmt.Errorf("personal Agent is owned by another user")
		}
		return nil
	}

	userGroups, err := user.GetUserGroupIds(ctx)
	if err != nil {
		return fmt.Errorf("load task owner Agent groups: %w", err)
	}
	if len(userGroups) == 0 {
		return fmt.Errorf("task owner does not have access to the selected Agent")
	}
	var agentGroups []int64
	if err := model.DB.WithContext(ctx).Model(&model.ResourcePermission{}).
		Where("resource_id = ? AND resource_type = ?", agent.AgentID, model.ResourceTypeAgent).
		Distinct().Pluck("group_id", &agentGroups).Error; err != nil {
		return fmt.Errorf("load Agent access groups: %w", err)
	}
	for _, groupID := range userGroups {
		var count int64
		if err := model.DB.WithContext(ctx).Model(&model.ResourcePermission{}).
			Where("group_id = ? AND resource_id = ? AND resource_type = ? AND permission = ?",
				groupID, agent.AgentID, model.ResourceTypeAgent, model.PermissionRead).
			Count(&count).Error; err != nil {
			return fmt.Errorf("check Agent read permission: %w", err)
		}
		if count > 0 {
			return nil
		}
		for _, agentGroup := range agentGroups {
			if agentGroup == groupID {
				return nil
			}
		}
	}
	return fmt.Errorf("task owner does not have access to the selected Agent")
}

func buildResearchConversationTitle(name string, now time.Time, timezone string) string {
	location, err := time.LoadLocation(timezone)
	if err != nil {
		location = time.UTC
	}
	title := fmt.Sprintf("研究：%s · %s", strings.TrimSpace(name), now.In(location).Format("2006-01-02 15:04"))
	runes := []rune(title)
	if len(runes) > 240 {
		title = string(runes[:240])
	}
	return title
}

// resolveResearchConversation 为一次研究运行解析对话：同一任务的历史运行已建过对话就复用，
// 否则新建，保证用户追问时能引用历次报告。
func resolveResearchConversation(ctx context.Context, task *model.ResearchTaskRecord, agent *model.Agent, startedAt time.Time) (*model.Conversation, bool, error) {
	var lastRun model.ResearchRunRecord
	if err := model.DB.WithContext(ctx).
		Where("task_id = ? AND eid = ? AND conversation_id > ?", task.ID, task.Eid, 0).
		Order("id DESC").Limit(1).Find(&lastRun).Error; err != nil {
		return nil, false, fmt.Errorf("query last research run conversation: %w", err)
	}

	if lastRun.ConversationID > 0 {
		var existing model.Conversation
		if err := model.DB.WithContext(ctx).
			Where("eid = ? AND user_id = ? AND agent_id = ? AND conversation_id = ? AND source = ?",
				task.Eid, task.UserID, task.AgentID, lastRun.ConversationID, "research").
			Limit(1).Find(&existing).Error; err != nil {
			return nil, false, fmt.Errorf("query reusable research conversation: %w", err)
		}
		if existing.ConversationID > 0 {
			return &existing, false, nil
		}
		logger.Warnf(ctx, "【研究运行】任务%s对历史对话%d的复用判定：不可复用，改为新建对话（归属、绑定智能体或来源与当前任务不一致）", task.TaskID, lastRun.ConversationID)
	}

	conversation := &model.Conversation{
		Eid:              task.Eid,
		UserID:           task.UserID,
		AgentID:          task.AgentID,
		Source:           "research",
		Title:            buildResearchConversationTitle(task.Name, startedAt, task.Timezone),
		Status:           model.ConversationStatusActive,
		ConversationType: model.ConversationTypeDebug,
		Model:            agent.Model,
	}
	if err := model.CreateConversationWithContext(ctx, conversation); err != nil {
		return nil, false, err
	}
	return conversation, true, nil
}

func mapResearchRunStatus(status string) string {
	switch status {
	case "success":
		return model.ResearchRunStatusSucceeded
	case "partial":
		return model.ResearchRunStatusPartial
	case "no_change":
		return model.ResearchRunStatusNoChange
	default:
		return model.ResearchRunStatusFailed
	}
}

func truncateRunError(err error) string {
	if err == nil {
		return ""
	}
	message := strings.TrimSpace(err.Error())
	if len(message) > 4000 {
		return message[:4000]
	}
	return message
}

func shouldRetryResearchRun(code string, err error, attempt int) bool {
	if err == nil || attempt >= maxResearchRunAttempts {
		return false
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		message := strings.ToLower(err.Error())
		transientSignals := []string{
			"timeout", "timed out", "temporarily unavailable", "temporary failure",
			"connection reset", "connection refused", "connection closed",
			"database is locked", "deadlock", "too many connections",
			"rate limit", "408", "429", "500", "502", "503", "504", "server error", "unexpected eof",
			"服务暂不可用", "连接超时", "网络超时",
		}
		transient := false
		var networkError net.Error
		if errors.As(err, &networkError) && (networkError.Timeout() || networkError.Temporary()) {
			transient = true
		}
		for _, signal := range transientSignals {
			if strings.Contains(message, signal) {
				transient = true
				break
			}
		}
		if !transient {
			return false
		}
	}
	switch code {
	case "agent_execution_failed", "conversation_create_failed", "context_build_failed", "result_persist_failed", "run_context_update_failed", "result_truncated", "upstream_rejected", "upstream_unavailable":
		return true
	default:
		return false
	}
}

func validationErrorPath(err error) string {
	message := err.Error()
	if start := strings.Index(message, "$"); start >= 0 {
		end := start
		for end < len(message) && message[end] != ' ' && message[end] != ':' {
			end++
		}
		return message[start:end]
	}
	for _, prefix := range []string{"facts[", "events[", "evidence[", "search_summary."} {
		if start := strings.Index(message, prefix); start >= 0 {
			end := start
			for end < len(message) && message[end] != ' ' && message[end] != ':' {
				end++
			}
			return message[start:end]
		}
	}
	return "根级"
}

func researchRetryDelay(attempt int) time.Duration {
	if attempt <= 1 {
		return time.Minute
	}
	return 5 * time.Minute
}

func decodeResearchJSON(value model.LongText, fallback interface{}) interface{} {
	content := strings.TrimSpace(string(value))
	if content == "" {
		return fallback
	}
	var decoded interface{}
	if err := json.Unmarshal([]byte(content), &decoded); err != nil {
		return string(value)
	}
	if decoded == nil {
		return fallback
	}
	return decoded
}

// appendResearchHintToPrompt 把邮件回复的追问正文锚定到 prompt 末尾，
// 明确要求模型优先回应；空 hint 原样返回，保证普通定时任务 prompt 不变。
func appendResearchHintToPrompt(prompt string, hint model.LongText) string {
	trimmed := strings.TrimSpace(string(hint))
	if trimmed == "" {
		return prompt
	}
	return prompt + "\n\n## 用户追问（本次优先回应）\n" + trimmed + "\n\n请在本次研究中优先回应上述追问，并结合下方权威上下文给出有来源的结论。"
}

func buildResearchPrompt(ctx context.Context, task *model.ResearchTaskRecord, now time.Time) (string, string, error) {
	if task == nil {
		return "", "", fmt.Errorf("research task is nil")
	}
	location, err := time.LoadLocation(task.Timezone)
	if err != nil {
		return "", "", fmt.Errorf("load task timezone: %w", err)
	}
	lookbackHours := 24
	if task.ScheduleType == model.ResearchScheduleWeekly {
		lookbackHours = 24 * 7
	}
	var windowConfig struct {
		LookbackHours int `json:"lookback_hours"`
	}
	if strings.TrimSpace(string(task.TimeWindowConfig)) != "" {
		if err := json.Unmarshal([]byte(task.TimeWindowConfig), &windowConfig); err != nil {
			return "", "", fmt.Errorf("invalid time_window_config: %w", err)
		}
		if windowConfig.LookbackHours > 0 {
			lookbackHours = windowConfig.LookbackHours
		}
	}
	if lookbackHours > 24*90 {
		lookbackHours = 24 * 90
	}
	start := now.Add(-time.Duration(lookbackHours) * time.Hour)
	window := ResearchWindow{
		Start:    start.In(location).Format(time.RFC3339),
		End:      now.In(location).Format(time.RFC3339),
		Timezone: task.Timezone,
	}

	type previousReport struct {
		Title            string `json:"title"`
		CreatedAt        int64  `json:"created_at"`
		ExecutiveSummary string `json:"executive_summary"`
	}
	var reports []model.ResearchReportRecord
	if err := model.DB.WithContext(ctx).
		Where("task_id = ? AND eid = ?", task.ID, task.Eid).
		Order("created_time DESC").
		Limit(maxHistoricalReports).
		Find(&reports).Error; err != nil {
		return "", "", err
	}
	previousReports := make([]previousReport, 0, len(reports))
	reportIDs := make([]string, 0, len(reports))
	for _, report := range reports {
		reportIDs = append(reportIDs, report.ReportID)
		previousReports = append(previousReports, previousReport{
			Title:            report.Title,
			CreatedAt:        report.CreatedTime,
			ExecutiveSummary: string(report.ExecutiveSummary),
		})
	}

	type previousEvent struct {
		EventID          string `json:"event_id"`
		EventKey         string `json:"event_key"`
		UpdateOfEventKey string `json:"update_of_event_key"`
		Title            string `json:"title"`
		EventType        string `json:"event_type"`
		LastSeenAt       int64  `json:"last_seen_at"`
		FactSummary      string `json:"fact_summary"`
		FactStatus       string `json:"fact_status"`
		Importance       string `json:"importance"`
	}
	var events []model.ResearchEventRecord
	if err := model.DB.WithContext(ctx).
		Where("task_id = ? AND eid = ? AND status = ?", task.ID, task.Eid, "active").
		Order("last_seen_at DESC").
		Limit(maxHistoricalEvents).
		Find(&events).Error; err != nil {
		return "", "", err
	}
	previousEvents := make([]previousEvent, 0, len(events))
	for _, event := range events {
		previousEvents = append(previousEvents, previousEvent{
			EventID:          event.EventID,
			EventKey:         event.EventKey,
			UpdateOfEventKey: event.UpdateOfEventKey,
			Title:            event.Title,
			EventType:        event.EventType,
			LastSeenAt:       event.LastSeenAt,
			FactSummary:      string(event.FactSummary),
			FactStatus:       event.FactStatus,
			Importance:       event.Importance,
		})
	}

	type previousEvidence struct {
		EventID        string `json:"event_id"`
		Title          string `json:"title"`
		URL            string `json:"url"`
		Publisher      string `json:"publisher"`
		PublishedAt    int64  `json:"published_at"`
		SourceType     string `json:"source_type"`
		EvidenceStatus string `json:"evidence_status"`
	}
	previousEvidences := make([]previousEvidence, 0)
	if len(reportIDs) > 0 {
		var evidences []model.ResearchEvidenceRecord
		if err := model.DB.WithContext(ctx).
			Where("task_id = ? AND eid = ? AND report_id IN ?", task.ID, task.Eid, reportIDs).
			Order("retrieved_at DESC").
			Limit(80).
			Find(&evidences).Error; err != nil {
			return "", "", err
		}
		for _, evidence := range evidences {
			previousEvidences = append(previousEvidences, previousEvidence{
				EventID: evidence.EventID, Title: evidence.Title, URL: evidence.URL,
				Publisher: evidence.Publisher, PublishedAt: evidence.PublishedAt,
				SourceType: evidence.SourceType, EvidenceStatus: evidence.EvidenceStatus,
			})
		}
	}

	businessContext := decodeResearchJSON(task.ContextConfig, nil)
	contextPayload := map[string]interface{}{
		"research_task": map[string]interface{}{
			"task_id":        task.TaskID,
			"name":           task.Name,
			"description":    string(task.Description),
			"research_scope": string(task.ResearchScope),
			"focus_topics":   decodeResearchJSON(task.FocusTopics, []string{}),
			"exclusions":     decodeResearchJSON(task.Exclusions, []string{}),
		},
		"research_window":           window,
		"business_context":          businessContext,
		"previous_research_context": map[string]interface{}{"reports": previousReports, "events": previousEvents, "evidence": previousEvidences},
		"notification_policy":       decodeResearchJSON(task.NotificationConfig, map[string]interface{}{}),
		"output_config":             decodeResearchJSON(task.OutputConfig, map[string]interface{}{}),
		"current_datetime":          now.In(location).Format(time.RFC3339),
	}
	promptBytes, err := json.MarshalIndent(contextPayload, "", "  ")
	if err != nil {
		return "", "", err
	}
	hash := sha256.Sum256(promptBytes)
	return "请执行以下持续研究任务。以下 JSON 是本次任务的权威上下文，请遵守其中的研究范围、时间窗口和输出要求。最终直接输出面向用户的中文 Markdown 研报正文，结构按内容需要安排。\n\n" + string(promptBytes),
		hex.EncodeToString(hash[:]), nil
}
