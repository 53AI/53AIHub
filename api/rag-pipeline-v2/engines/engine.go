package engines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/keystone"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/utils/env"
	"github.com/53AI/53AIHub/model"
	v2factory "github.com/53AI/53AIHub/rag-pipeline-v2/factory"
	v2model "github.com/53AI/53AIHub/rag-pipeline-v2/model"
	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
)

// Heartbeat constants
const (
	heartbeatKeyPrefix = "rag:job:heartbeat"
	heartbeatInterval  = 30 * time.Second
	heartbeatKeyTTL    = 90 * time.Second
	// staleJobCutoff 无心跳判死阈值：processing/pending job 超过该时长无心跳即被清理（失败文案由 staleJobTimeoutFailureReason 从该常量推导，勿写死）
	staleJobCutoff         = 30 * time.Minute
	pendingReclaimInterval = 30 * time.Second
	pendingReclaimCutoff   = 30 * time.Second
	pendingReclaimBatch    = 500
	// lightQueueSuffix 轻文本（txt/md/markdown）专用解析队列后缀，避免被重 OCR 任务堵住。
	lightQueueSuffix = "_light"
)

type pendingReclaimResult string

const (
	pendingRequeued        pendingReclaimResult = "requeued"
	pendingRestored        pendingReclaimResult = "restored"
	pendingAlreadyQueued   pendingReclaimResult = "already_queued"
	pendingProcessing      pendingReclaimResult = "processing"
	pendingLockBusy        pendingReclaimResult = "lock_busy"
	pendingNotPending      pendingReclaimResult = "not_pending"
	pendingHeartbeatActive pendingReclaimResult = "heartbeat_active"
)

// StepHandler 定义每个步骤的处理函数
type StepHandler func(ctx context.Context, job *model.RagJob, config json.RawMessage) error

func jobStatusForError(err error) string {
	if errors.Is(err, model.ErrJobCancelled) {
		return model.RagJobStatusCancelled
	}
	return model.RagJobStatusFailed
}

// RecoveryConfig 断点恢复配置
type RecoveryConfig struct {
	GracePeriod time.Duration // 恢复窗口，默认 5min
	JobTimeout  time.Duration // 单 job 恢复超时，默认 12h（长任务不应被超时中断）
	Enabled     bool          // 是否启用恢复，默认 true
}

// LoadRecoveryConfigFromEnv 从环境变量加载恢复配置
func LoadRecoveryConfigFromEnv() RecoveryConfig {
	return RecoveryConfig{
		Enabled:     env.Bool("RAG_RECOVERY_ENABLED", true),
		GracePeriod: time.Duration(env.Int("RAG_RECOVERY_GRACE_PERIOD_SECONDS", 300)) * time.Second,
		JobTimeout:  time.Duration(env.Int("RAG_RECOVERY_JOB_TIMEOUT_SECONDS", 43200)) * time.Second,
	}
}

// RagJobEngineV2 V2版本任务引擎
type RagJobEngineV2 struct {
	rdb                   redis.Cmdable
	db                    *gorm.DB
	factory               *v2factory.JobFactory
	queuePrefix           string
	workers               int
	handlers              map[string]StepHandler
	recoveryHandlers      map[string]StepHandler // recovery handler 注册表
	recoveryConfig        RecoveryConfig         // 恢复配置
	ctx                   context.Context
	cancel                context.CancelFunc
	wg                    sync.WaitGroup
	processingQueueName   string // 统一前缀，实际使用时拼接 step_key
	postFinalizeHook      func(ctx context.Context, job model.RagJob, currentIndex int, profile v2model.RuntimeProfile) error
	pendingReclaimMu      sync.Mutex
	pendingReclaimAfter   int64
	pendingReclaimThrough int64
}

// JobWrapper 队列消息包装
type JobWrapper struct {
	JobID      int64     `json:"job_id"`
	Eid        int64     `json:"eid"`
	Type       string    `json:"type"`
	EnqueuedAt time.Time `json:"enqueued_at"`
	Retries    int       `json:"retries"`
}

func NewRagJobEngineV2(rdb redis.Cmdable, db *gorm.DB, factory *v2factory.JobFactory) *RagJobEngineV2 {
	ctx, cancel := context.WithCancel(context.Background())
	return &RagJobEngineV2{
		rdb:                 rdb,
		db:                  db,
		factory:             factory,
		queuePrefix:         "rag:job",
		workers:             5,
		handlers:            make(map[string]StepHandler),
		recoveryHandlers:    make(map[string]StepHandler),
		recoveryConfig:      LoadRecoveryConfigFromEnv(),
		ctx:                 ctx,
		cancel:              cancel,
		processingQueueName: "rag:job:processing",
	}
}

// RegisterHandler 注册步骤处理函数
func (e *RagJobEngineV2) RegisterHandler(stepKey string, handler StepHandler) {
	e.handlers[stepKey] = handler
}

// RegisterRecoveryHandler 注册恢复处理函数
func (e *RagJobEngineV2) RegisterRecoveryHandler(stepKey string, handler StepHandler) {
	e.recoveryHandlers[stepKey] = handler
}

// SetPostFinalizeHook 设置 job 成功后的扩展钩子
func (e *RagJobEngineV2) SetPostFinalizeHook(hook func(ctx context.Context, job model.RagJob, currentIndex int, profile v2model.RuntimeProfile) error) {
	e.postFinalizeHook = hook
}

// HasHandler reports whether a regular step handler is registered.
func (e *RagJobEngineV2) HasHandler(stepKey string) bool {
	_, ok := e.handlers[stepKey]
	return ok
}

// HasRecoveryHandler reports whether a recovery handler is registered.
func (e *RagJobEngineV2) HasRecoveryHandler(stepKey string) bool {
	_, ok := e.recoveryHandlers[stepKey]
	return ok
}

// StartWorkers 启动所有注册步骤的 Worker
func (e *RagJobEngineV2) StartWorkers() {
	if !common.IsRedisEnabled() {
		logger.SysLog("Redis not enabled, RagJobEngineV2 workers not started")
		return
	}

	for stepKey := range e.handlers {
		for i := 0; i < e.workers; i++ {
			e.wg.Add(1)
			workerID := fmt.Sprintf("v2_%s_%d", stepKey, i)
			queueName := fmt.Sprintf("%s:queue:%s", e.queuePrefix, stepKey)
			go e.workerLoop(workerID, stepKey, queueName)
		}
		// document_parsing 额外启动轻文本专用 worker，与重任务（OCR/语音）隔离
		if stepKey == "document_parsing" {
			for i := 0; i < e.workers; i++ {
				e.wg.Add(1)
				workerID := fmt.Sprintf("v2_%s_light_%d", stepKey, i)
				queueName := fmt.Sprintf("%s:queue:%s%s", e.queuePrefix, stepKey, lightQueueSuffix)
				go e.workerLoop(workerID, stepKey, queueName)
			}
		}
	}

	// 服务启动即复活孤儿 pending：worker 死亡/重启后立即消费堆积队列，不等 StaleJobCleaner
	e.reclaimOrphanPending(e.ctx)

	// 这里可以添加重试和死信队列的处理逻辑（略，复用 V1 或独立实现）
}

func (e *RagJobEngineV2) Stop() {
	e.cancel()
	e.wg.Wait()
}

func (e *RagJobEngineV2) workerLoop(workerID, stepKey, queueName string) {
	defer e.wg.Done()

	processingQueue := fmt.Sprintf("%s:%s", e.processingQueueName, stepKey)

	logger.SysLogf("V2 Worker %s started listening on %s", workerID, queueName)

	for {
		select {
		case <-e.ctx.Done():
			return
		default:
			// RPOPLPUSH 可靠队列模式
			result, err := e.rdb.BRPopLPush(e.ctx, queueName, processingQueue, 5*time.Second).Result()
			if err != nil {
				if err != redis.Nil {
					logger.Error(e.ctx, fmt.Sprintf("Worker %s redis error: %v", workerID, err))
					time.Sleep(time.Second)
				}
				continue
			}

			e.processJob(workerID, result, stepKey, processingQueue)
		}
	}
}

func (e *RagJobEngineV2) processJob(workerID, payload, stepKey, processingQueue string) {
	var wrapper JobWrapper
	if err := json.Unmarshal([]byte(payload), &wrapper); err != nil {
		logger.Error(e.ctx, fmt.Sprintf("Unmarshal job failed: %v", err))
		// 无法解析，移除坏消息
		e.rdb.LRem(e.ctx, processingQueue, 1, payload)
		return
	}

	var lockToken string
	for deadline := time.Now().Add(jobLockTTL + time.Second); time.Now().Before(deadline); {
		token, locked, err := AcquireJobLock(e.ctx, e.rdb, wrapper.JobID)
		if err != nil {
			logger.Errorf(e.ctx, "【RAG任务】获取 job %d 锁失败：%v", wrapper.JobID, err)
			return
		}
		if locked {
			lockToken = token
			break
		}
		select {
		case <-e.ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	if lockToken == "" {
		return
	}
	lockReleased := false
	releaseClaimLock := func() {
		if !lockReleased {
			if err := ReleaseJobLock(e.ctx, e.rdb, wrapper.JobID, lockToken); err != nil {
				logger.Warnf(e.ctx, "【RAG任务】释放 job %d 锁失败：%v", wrapper.JobID, err)
			}
			lockReleased = true
		}
	}
	defer releaseClaimLock()

	// 异常捕获
	defer func() {
		if r := recover(); r != nil {
			stack := string(debug.Stack())
			errMsg := fmt.Sprintf("Panic in job %d: %v\n%s", wrapper.JobID, r, stack)
			logger.Error(e.ctx, errMsg)
			e.handleFailure(wrapper, errMsg)
			e.rdb.LRem(e.ctx, processingQueue, 1, payload)
		}
	}()

	// 获取锁后重读，避免旧队列消息抢占状态已变化的任务。
	var job model.RagJob
	if err := e.db.WithContext(e.ctx).First(&job, wrapper.JobID).Error; err != nil {
		logger.Error(e.ctx, fmt.Sprintf("Load job %d failed: %v", wrapper.JobID, err))
		e.rdb.LRem(e.ctx, processingQueue, 1, payload)
		return
	}

	if job.Status != model.RagJobStatusPending {
		logger.Info(e.ctx, fmt.Sprintf("V2 worker %s skipping job %d with status %s", workerID, wrapper.JobID, job.Status))
		e.rdb.LRem(e.ctx, processingQueue, 1, payload)
		return
	}

	// 条件更新确保同一任务只被一个 worker 抢占。
	claim := e.db.WithContext(e.ctx).Model(&model.RagJob{}).
		Where("job_id = ? AND status = ?", wrapper.JobID, model.RagJobStatusPending).
		Update("status", model.RagJobStatusProcessing)
	if claim.Error != nil {
		logger.Errorf(e.ctx, "【RAG任务】抢占 job %d 失败：%v", wrapper.JobID, claim.Error)
		return
	}
	if claim.RowsAffected != 1 {
		logger.Infof(e.ctx, "【RAG任务】job %d 状态已变化，移除重复处理中消息（当前状态：%s）", wrapper.JobID, job.Status)
		e.rdb.LRem(e.ctx, processingQueue, 1, payload)
		return
	}
	job.Status = model.RagJobStatusProcessing
	model.RefreshWikiQueueStateForJobBestEffort(e.ctx, e.db, &job)

	// 写入 Redis 心跳：标记 job 正在运行
	if err := e.rdb.Set(e.ctx, fmt.Sprintf("%s:%d", heartbeatKeyPrefix, job.JobID),
		time.Now().UnixMilli(), heartbeatKeyTTL).Err(); err != nil {
		logger.Errorf(e.ctx, "【RAG任务】job %d 已抢占但写入心跳失败：%v", job.JobID, err)
	}
	releaseClaimLock()

	// 同步更新 File 的 run_status 为 processing
	// 显式传 processing 绕过 RunID 共享场景下旧 job 的干扰计算
	if fileID := model.ExtractFileIDFromJob(&job); fileID > 0 && job.RunID != "" {
		statusUpdate := "processing"
		if model.IsStandalonePipelineJobType(job.Type) {
			statusUpdate = ""
		}
		if err := model.UpdateFileCleaningRuleInfoHelper(e.db, fileID, job.RunID, statusUpdate); err != nil {
			logger.Warn(e.ctx, fmt.Sprintf("processJob: failed to update cleaning_rule_info for job %d: %v", wrapper.JobID, err))
		}
	}

	// 上报 Keystone 阶段开始
	if client := keystone.GlobalClient; client != nil {
		client.ReportTaskStageStarted(keystone.TaskEvent{
			ExternalTaskID: fmt.Sprintf("rag-pipeline-%d-%s", job.RelatedId, job.RunID),
			TaskType:       "RAG_INDEXING",
			ServiceKey:     "rag-indexing",
			StageKey:       job.Type,
			TraceID:        job.RunID,
			StartedAt:      time.Now().UTC(),
		})
	}

	// 解析 Profile 获取当前步骤配置
	var profile v2model.RuntimeProfile
	if err := json.Unmarshal([]byte(job.RuntimeProfile), &profile); err != nil {
		e.handleFailure(wrapper, fmt.Sprintf("Parse profile failed: %v", err))
		e.rdb.LRem(e.ctx, processingQueue, 1, payload)
		return
	}

	// 解析参数获取当前步骤索引
	var params map[string]interface{}
	// 如果 StartParameters 为空或非 JSON，params 为空 map
	json.Unmarshal([]byte(job.StartParameters), &params)

	// 查找当前步骤索引
	// 优先使用 __profile_step_index
	// 如果没有，尝试通过 step_key 匹配（不推荐，可能有重复）
	var currentIndex int = -1
	if val, ok := params["__profile_step_index"]; ok {
		if idx, ok := val.(float64); ok {
			currentIndex = int(idx)
		}
	}

	if currentIndex == -1 || currentIndex >= len(profile.Steps) {
		e.handleFailure(wrapper, fmt.Sprintf("Invalid step index: %d", currentIndex))
		e.rdb.LRem(e.ctx, processingQueue, 1, payload)
		return
	}

	stepConfig := profile.Steps[currentIndex]

	// 记录步骤开始执行
	jobStep := model.RagJobStep{
		JobID:      job.JobID,
		Eid:        job.Eid,
		StepOrder:  currentIndex,
		Status:     model.RagJobStepStatusProcessing,
		StartTime:  time.Now().UnixMilli(),
		Parameters: job.StartParameters, // 记录启动参数
	}

	// 尝试查找或创建 RagJobStep
	var existingStep model.RagJobStep
	if err := e.db.Where("job_id = ?", job.JobID).First(&existingStep).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			if err := e.db.Create(&jobStep).Error; err != nil {
				logger.Error(e.ctx, fmt.Sprintf("Failed to create RagJobStep: %v", err))
			}
		} else {
			logger.Error(e.ctx, fmt.Sprintf("Failed to query RagJobStep: %v", err))
		}
	} else {
		// 已存在，更新状态
		if err := e.db.Model(&existingStep).Updates(map[string]interface{}{
			"status":     model.RagJobStepStatusProcessing,
			"start_time": time.Now().UnixMilli(),
		}).Error; err != nil {
			logger.Error(e.ctx, fmt.Sprintf("Failed to update RagJobStep status: %v", err))
		}
	}

	// 执行 Handler
	handler, exists := e.handlers[stepKey]
	if !exists {
		e.handleFailure(wrapper, fmt.Sprintf("No handler for step_key: %s", stepKey))
		e.rdb.LRem(e.ctx, processingQueue, 1, payload)
		return
	}

	// 启动心跳 goroutine：handler 执行期间定期刷新 Redis 心跳
	heartbeatStop := e.startHeartbeat(e.ctx, job.JobID)
	defer heartbeatStop()

	start := time.Now()
	if err := handler(e.ctx, &job, stepConfig.Config); err != nil {
		// 更新 Step 状态为 Failed
		var failedStep model.RagJobStep
		stepFailureErr := e.db.Where("job_id = ?", job.JobID).First(&failedStep).Error
		if stepFailureErr == nil {
			stepFailureErr = failedStep.CompleteWithError(map[string]string{"error": err.Error()})
			if stepFailureErr == nil && errors.Is(err, model.ErrJobCancelled) {
				failedStep.Status = model.RagJobStepStatusCancelled
			}
			if stepFailureErr == nil {
				stepFailureErr = e.db.Save(&failedStep).Error
			}
		}

		if errors.Is(err, model.ErrJobCancelled) {
			e.handleCancellation(wrapper, err.Error())
		} else if stepFailureErr != nil {
			e.handleFailure(wrapper, fmt.Sprintf("保存步骤失败状态失败: %v（原始错误: %v）", stepFailureErr, err))
		} else if shouldContinueAfterContentCleaningFailure(stepKey, err) {
			e.handleContentCleaningFailure(wrapper, job, currentIndex, err.Error())
		} else {
			e.handleFailure(wrapper, err.Error())
		}
		// 这里可以添加重试逻辑（推入重试队列），暂时简化为直接移除
		e.rdb.LRem(e.ctx, processingQueue, 1, payload)
		return
	}

	logger.Info(e.ctx, fmt.Sprintf("Job %d (step: %s) completed in %v", job.JobID, stepKey, time.Since(start)))

	if err := e.finalizeJob(e.ctx, job, currentIndex, profile); err != nil {
		e.handleFailure(wrapper, "finalize failed: "+err.Error())
		e.rdb.LRem(e.ctx, processingQueue, 1, payload)
		return
	}

	// Ack (移除处理中消息)
	e.rdb.LRem(e.ctx, processingQueue, 1, payload)
}

func shouldContinueAfterContentCleaningFailure(stepKey string, err error) bool {
	return stepKey == string(model.RagPipelineStepKeyContentCleaning) &&
		!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
}

func (e *RagJobEngineV2) handleContentCleaningFailure(wrapper JobWrapper, job model.RagJob, currentIndex int, reason string) {
	result := e.db.Model(&model.RagJob{}).Where("job_id = ?", job.JobID).Updates(map[string]interface{}{
		"status":         model.RagJobStatusFailed,
		"failure_reason": reason,
	})
	if result.Error != nil || result.RowsAffected != 1 {
		logger.Errorf(e.ctx, "【RAG流水线】内容清洗失败状态写入失败，改按终止错误处理：job=%d, err=%v", job.JobID, result.Error)
		e.handleFailure(wrapper, reason)
		return
	}

	model.RefreshWikiQueueStateForJobBestEffort(e.ctx, e.db, &job)

	if job.PipelineID > 0 {
		if err := e.db.Model(&model.RagPipelineProfile{}).Where("id = ?", job.PipelineID).Updates(map[string]interface{}{
			"failure_count": gorm.Expr("failure_count + ?", 1),
			"last_run_time": time.Now().UnixMilli(),
		}).Error; err != nil {
			logger.Errorf(e.ctx, "【RAG流水线】内容清洗失败统计更新失败：job=%d, err=%v", job.JobID, err)
		}
	}
	e.rdb.Del(e.ctx, fmt.Sprintf("%s:%d", heartbeatKeyPrefix, job.JobID))

	var enqueueErr error
	if e.factory == nil {
		enqueueErr = errors.New("RAG job factory 未初始化")
	} else {
		enqueueErr = e.factory.EnqueueNextJob(e.ctx, job.RunID, currentIndex)
	}
	if enqueueErr != nil {
		logger.Errorf(e.ctx, "【RAG流水线】内容清洗失败后推进下一步失败，run 标记失败：job=%d, run_id=%s, err=%v", job.JobID, job.RunID, enqueueErr)
		fileID := model.ExtractFileIDFromJob(&job)
		if fileID > 0 {
			if updateErr := model.UpdateFileCleaningRuleInfoHelper(e.db, fileID, job.RunID, model.RagJobStatusFailed); updateErr != nil {
				logger.Errorf(e.ctx, "【RAG流水线】推进失败后更新文件状态失败：job=%d, file_id=%d, err=%v", job.JobID, fileID, updateErr)
			}
		}
		e.reportTaskFailure(job, "RAG_STEP_ENQUEUE_FAILED", enqueueErr.Error())
		return
	}

	fileID := model.ExtractFileIDFromJob(&job)
	if fileID <= 0 {
		return
	}
	if err := model.UpdateFileCleaningRuleInfoHelper(e.db, fileID, job.RunID, ""); err != nil {
		logger.Errorf(e.ctx, "【RAG流水线】内容清洗失败后重算文件状态失败：job=%d, file_id=%d, err=%v", job.JobID, fileID, err)
		return
	}

	var file model.File
	if err := e.db.Select("cleaning_rule_info").First(&file, fileID).Error; err != nil {
		logger.Errorf(e.ctx, "【RAG流水线】内容清洗失败后读取文件状态失败：job=%d, file_id=%d, err=%v", job.JobID, fileID, err)
		return
	}
	var info model.FileCleaningRuleInfo
	if err := json.Unmarshal([]byte(file.CleaningRuleInfo), &info); err != nil {
		logger.Errorf(e.ctx, "【RAG流水线】内容清洗失败后解析文件状态失败：job=%d, file_id=%d, err=%v", job.JobID, fileID, err)
		return
	}
	if info.Status == model.RagJobStatusSuccess {
		e.reportTaskSuccess(job)
	}
}

func (e *RagJobEngineV2) reportTaskFailure(job model.RagJob, code, reason string) {
	if client := keystone.GlobalClient; client != nil {
		client.ReportTaskFailed(keystone.TaskEvent{
			ExternalTaskID: fmt.Sprintf("rag-pipeline-%d-%s", job.RelatedId, job.RunID),
			TaskType:       "RAG_INDEXING",
			ServiceKey:     "rag-indexing",
			StageKey:       job.Type,
			TraceID:        job.RunID,
			StartedAt:      time.UnixMilli(job.CreatedTime),
		}, code, reason)
	}
}

func (e *RagJobEngineV2) reportTaskSuccess(job model.RagJob) {
	if client := keystone.GlobalClient; client != nil {
		client.ReportTaskSucceeded(keystone.TaskEvent{
			ExternalTaskID: fmt.Sprintf("rag-pipeline-%d-%s", job.RelatedId, job.RunID),
			TaskType:       "RAG_INDEXING",
			ServiceKey:     "rag-indexing",
			TraceID:        job.RunID,
			StartedAt:      time.UnixMilli(job.CreatedTime),
		})
	}
}

func (e *RagJobEngineV2) handleFailure(wrapper JobWrapper, reason string) {
	// 更新任务状态
	e.db.Model(&model.RagJob{}).Where("job_id = ?", wrapper.JobID).Updates(map[string]interface{}{
		"status":         model.RagJobStatusFailed,
		"failure_reason": reason,
	})

	// 获取任务信息以更新 Pipeline 统计
	var job model.RagJob
	if err := e.db.Select("job_id, eid, pipeline_id, run_id, related_id, start_parameters, type, created_time, failure_reason").First(&job, wrapper.JobID).Error; err == nil {
		model.RefreshWikiQueueStateForJobBestEffort(e.ctx, e.db, &job)
		fileID := model.ExtractFileIDFromJob(&job)
		if fileID > 0 {
			statusUpdate := "failed"
			if model.IsStandalonePipelineJobType(job.Type) {
				statusUpdate = ""
			}
			if updateErr := model.UpdateFileCleaningRuleInfoHelper(e.db, fileID, job.RunID, statusUpdate); updateErr != nil {
				logger.Error(e.ctx, fmt.Sprintf("Failed to update cleaning_rule_info for job %d: %v", wrapper.JobID, updateErr))
			}
		}
		if job.PipelineID > 0 {
			if err := e.db.Model(&model.RagPipelineProfile{}).Where("id = ?", job.PipelineID).Updates(map[string]interface{}{
				"failure_count": gorm.Expr("failure_count + ?", 1),
				"last_run_time": time.Now().UnixMilli(),
			}).Error; err != nil {
				logger.Error(e.ctx, fmt.Sprintf("Failed to update pipeline failure stats for job %d: %v", wrapper.JobID, err))
			}
		}

		// 清理 Redis 心跳
		e.rdb.Del(e.ctx, fmt.Sprintf("%s:%d", heartbeatKeyPrefix, job.JobID))

		// 上报 Keystone 任务失败
		e.reportTaskFailure(job, "RAG_STEP_FAILED", job.FailureReason)

		// 注意：不在此处推进流水线——下游步骤依赖上游输出，上游 failed 意味着
		// 下游数据不完整。Cleaner 场景（超过 staleJobCutoff 无心跳）由 cleanupStaleProcessingJobs
		// 单独取消下游 paused job；正常 handler 出错返回时，流水线保持 paused 状态，
		// 由用户或恢复机制决定后续处理。
	}
}

func (e *RagJobEngineV2) handleCancellation(wrapper JobWrapper, reason string) {
	e.db.Model(&model.RagJob{}).Where("job_id = ?", wrapper.JobID).Updates(map[string]interface{}{
		"status":         model.RagJobStatusCancelled,
		"failure_reason": reason,
	})
	e.db.Model(&model.RagJobStep{}).Where("job_id = ? AND status IN ?", wrapper.JobID, []string{
		model.RagJobStepStatusPending,
		model.RagJobStepStatusProcessing,
	}).Updates(map[string]interface{}{
		"status":   model.RagJobStepStatusCancelled,
		"end_time": time.Now().UnixMilli(),
	})
	e.rdb.Del(e.ctx, fmt.Sprintf("%s:%d", heartbeatKeyPrefix, wrapper.JobID))
	e.refreshWikiQueueStateByJobID(wrapper.JobID)
}

// refreshWikiQueueStateByJobID 按任务当前状态重算对应 Wiki 文档的队列状态列。
// 队列接口直接读取 files.wiki_queue_status，因此所有任务状态变更都要同步。
func (e *RagJobEngineV2) refreshWikiQueueStateByJobID(jobID int64) {
	var job model.RagJob
	if err := e.db.Select("job_id, eid, type, related_id").First(&job, jobID).Error; err != nil {
		return
	}
	model.RefreshWikiQueueStateForJobBestEffort(e.ctx, e.db, &job)
}

// startHeartbeat 启动心跳 goroutine，定期向 Redis 写入心跳标记
// 返回 stop 函数，调用后停止心跳
func (e *RagJobEngineV2) startHeartbeat(ctx context.Context, jobID int64) func() {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.rdb.Set(ctx, fmt.Sprintf("%s:%d", heartbeatKeyPrefix, jobID),
					time.Now().UnixMilli(), heartbeatKeyTTL)
			}
		}
	}()
	return cancel
}

// enqueueJob 将 job 入队到 Redis 步骤队列（从未开始的孤儿 pending 重新入队用）。
// document_parsing 按原始文件类型分流：txt/md/markdown 走轻文本专用队列，不被重 OCR 任务堵住。
// worker 领取时校验 DB status（非 pending 跳过），重复入队不会重复执行。
func (e *RagJobEngineV2) enqueueJob(ctx context.Context, job model.RagJob) (pendingReclaimResult, error) {
	queueName, processingQueue := e.jobQueueNames(ctx, job)
	wrapper := JobWrapper{JobID: job.JobID, Eid: job.Eid, Type: job.Type, EnqueuedAt: time.Now()}
	payload, _ := json.Marshal(wrapper)
	n, err := enqueueJobScript.Run(ctx, e.rdb, []string{queueName, processingQueue}, fmt.Sprint(job.JobID), string(payload)).Int()
	if err != nil {
		return "", err
	}
	switch n {
	case 1:
		return pendingRequeued, nil
	case 2:
		return pendingProcessing, nil
	default:
		return pendingAlreadyQueued, nil
	}
}

func (e *RagJobEngineV2) jobQueueNames(ctx context.Context, job model.RagJob) (string, string) {
	queueName := fmt.Sprintf("%s:queue:%s", e.queuePrefix, job.Type)
	if job.Type == "document_parsing" && e.isLightParsingJob(ctx, job) {
		queueName += lightQueueSuffix
	}
	return queueName, fmt.Sprintf("%s:%s", e.processingQueueName, job.Type)
}

func (e *RagJobEngineV2) reconcilePendingJob(ctx context.Context, jobID int64) (pendingReclaimResult, error) {
	token, locked, err := AcquireJobLock(ctx, e.rdb, jobID)
	if err != nil {
		return "", err
	}
	if !locked {
		return pendingLockBusy, nil
	}
	defer func() { _ = ReleaseJobLock(ctx, e.rdb, jobID, token) }()

	var current model.RagJob
	if err := e.db.WithContext(ctx).First(&current, jobID).Error; err != nil {
		return "", err
	}
	if current.Status != model.RagJobStatusPending {
		return pendingNotPending, nil
	}
	active, err := e.rdb.Exists(ctx, fmt.Sprintf("%s:%d", heartbeatKeyPrefix, jobID)).Result()
	if err != nil {
		return "", err
	}
	if active > 0 {
		return pendingHeartbeatActive, nil
	}
	queueName, processingQueue := e.jobQueueNames(ctx, current)
	if restored, err := RestoreProcessingJob(ctx, e.rdb, queueName, processingQueue, jobID); err != nil {
		return "", err
	} else if restored {
		return pendingRestored, nil
	}
	return e.enqueueJob(ctx, current)
}

// isLightParsingJob 判断解析任务是否为秒级文本（txt/md/markdown）。
// 依据原始上传文件名扩展名（files.Path 是转换后的 .md 命名，PDF 也会是 .pdf.md，不可用）。
func (e *RagJobEngineV2) isLightParsingJob(ctx context.Context, job model.RagJob) bool {
	fileID := model.ExtractFileIDFromJob(&job)
	if fileID <= 0 {
		return false
	}
	var file model.File
	if err := e.db.WithContext(ctx).Where("id = ?", fileID).First(&file).Error; err != nil {
		return false
	}
	name := ""
	if file.UploadFileID > 0 {
		var upload model.UploadFile
		if err := e.db.WithContext(ctx).Where("id = ?", file.UploadFileID).First(&upload).Error; err == nil && strings.TrimSpace(upload.FileName) != "" {
			name = upload.FileName
		}
	}
	if name == "" {
		name = file.Path
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".md", ".markdown":
		return true
	}
	return false
}

// reclaimOrphanPending 服务启动时复活孤儿 pending：worker 死亡后队列堆积的 job 重新入队，
// 由启动的 worker 立即消费（重复入队安全：worker 校验 DB status 非 pending 跳过）。
func (e *RagJobEngineV2) reclaimOrphanPending(ctx context.Context) {
	cutoff := time.Now().Add(-10 * time.Minute).UnixMilli()
	e.reclaimPendingJobs(ctx, cutoff)
}

// StartStaleJobCleaner 启动定时清理死 job 的任务
// 定期扫描 processing 状态但无心跳的 job，标记为失败并推进流水线
func (e *RagJobEngineV2) StartStaleJobCleaner(ctx context.Context, interval time.Duration) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		// 启动时先跑一次
		e.cleanupStaleProcessingJobs(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.cleanupStaleProcessingJobs(ctx)
			}
		}
	}()
}

// StartPendingJobReclaimer 定期补投创建后未进入 Redis 的 pending 任务。
// 队列消息丢失时，任务本身仍是 pending，不能等到 staleJobCutoff 死任务清理周期。
func (e *RagJobEngineV2) StartPendingJobReclaimer(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(pendingReclaimInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.reclaimPendingJobs(ctx, time.Now().Add(-pendingReclaimCutoff).UnixMilli())
			}
		}
	}()
}

// staleJobTimeoutFailureReason 生成 stale job 清理的失败原因文案（阈值取自 staleJobCutoff，保证与常量一致）
func staleJobTimeoutFailureReason() string {
	return fmt.Sprintf("超时未完成: 超过%d分钟无心跳", int(staleJobCutoff/time.Minute))
}

// staleJobTimeoutKeystoneMessage 生成 keystone 上报的流水线超时说明（阈值取自 staleJobCutoff）
func staleJobTimeoutKeystoneMessage() string {
	return fmt.Sprintf("%d分钟无心跳，流水线超时终止", int(staleJobCutoff/time.Minute))
}

// cleanupStaleProcessingJobs 清理超过 staleJobCutoff（当前 30 分钟）无心跳的 processing/pending job
//   - processing：worker 已死，标记失败
//   - pending：孤儿（从未入队/从未被领取），重新入队复活（从未开始，走正常 worker 消费）
//
// 避免孤儿永久卡 pending 污染排队统计。
func (e *RagJobEngineV2) cleanupStaleProcessingJobs(ctx context.Context) {
	cutoff := time.Now().Add(-staleJobCutoff).UnixMilli()

	var staleJobs []model.RagJob
	if err := e.db.Where("status IN ? AND updated_time < ?",
		[]string{model.RagJobStatusProcessing, model.RagJobStatusPending},
		cutoff,
	).Limit(500).Find(&staleJobs).Error; err != nil {
		logger.Errorf(ctx, "【StaleJobCleaner】查询死 job 失败: %v", err)
		return
	}

	if len(staleJobs) == 0 {
		return
	}

	var markedCount, reclaimedCount int
	for _, job := range staleJobs {
		if job.Status == model.RagJobStatusPending {
			if !e.HasHandler(job.Type) {
				// 无对应 worker/handler：重入队无人消费会反复重入队，直接标记失败
				logger.Warnf(ctx, "【StaleJobCleaner】孤儿 pending job %d 无 handler (type=%s)，标记失败", job.JobID, job.Type)
				e.handleFailure(JobWrapper{JobID: job.JobID, Eid: job.Eid, Type: job.Type}, "孤儿 pending 无可用 handler")
				markedCount++
				continue
			}
			// 孤儿 pending：从未开始 → 重新入队复活
			result, err := e.reconcilePendingJob(ctx, job.JobID)
			if err != nil {
				logger.Warnf(ctx, "【StaleJobCleaner】重新入队孤儿 pending job %d 失败，保留当前状态: %v", job.JobID, err)
			} else if result == pendingRequeued || result == pendingRestored {
				logger.Infof(ctx, "【StaleJobCleaner】孤儿 pending job %d 重新入队 (type=%s)", job.JobID, job.Type)
				reclaimedCount++
			}
			continue
		}

		// processing：检查 Redis 心跳是否存在
		exists, err := e.rdb.Exists(ctx, fmt.Sprintf("%s:%d", heartbeatKeyPrefix, job.JobID)).Result()
		if err != nil {
			logger.Warnf(ctx, "【StaleJobCleaner】检查心跳失败 job %d: %v", job.JobID, err)
			continue
		}
		if exists > 0 {
			continue // 有心跳，还活着
		}

		logger.Warnf(ctx, "【StaleJobCleaner】发现死 job %d (type=%s, run=%s, updated=%d)，标记为失败",
			job.JobID, job.Type, job.RunID, job.UpdatedTime)
		e.handleFailure(JobWrapper{
			JobID: job.JobID,
			Eid:   job.Eid,
			Type:  job.Type,
		}, staleJobTimeoutFailureReason())
		// 上报 Keystone 任务超时
		if client := keystone.GlobalClient; client != nil {
			client.ReportTaskFailed(
				keystone.TaskEvent{
					ExternalTaskID: fmt.Sprintf("rag-pipeline-%d-%s", job.RelatedId, job.RunID),
					TaskType:       "RAG_INDEXING",
					ServiceKey:     "rag-indexing",
					StageKey:       job.Type,
					TraceID:        job.RunID,
				},
				"RAG_STEP_TIMEOUT",
				staleJobTimeoutKeystoneMessage(),
			)
		}

		// 终止同 run 中剩余的 paused 步骤：上游已死，下游的数据依赖不成立
		if job.RunID != "" {
			var remaining []model.RagJob
			e.db.Where("run_id = ? AND status = ?", job.RunID, model.RagJobStatusPaused).Find(&remaining)
			for _, rj := range remaining {
				e.db.Model(&rj).Updates(map[string]interface{}{
					"status":         model.RagJobStatusCancelled,
					"failure_reason": "上游步骤超时失败，流水线终止",
				})
				model.RefreshWikiQueueStateForJobBestEffort(ctx, e.db, &rj)
				logger.Warnf(ctx, "【StaleJobCleaner】已取消下游 job %d (type=%s)", rj.JobID, rj.Type)
			}
		}

		markedCount++
	}

	if markedCount > 0 || reclaimedCount > 0 {
		logger.Infof(ctx, "【StaleJobCleaner】清理完成: 标记 %d 个死 processing job 为失败, 重新入队 %d 个孤儿 pending job", markedCount, reclaimedCount)
	}
}

func (e *RagJobEngineV2) reclaimPendingJobs(ctx context.Context, cutoff int64) {
	// 启动扫描与定时扫描共享游标，串行推进，避免并发轮次覆盖进度。
	e.pendingReclaimMu.Lock()
	defer e.pendingReclaimMu.Unlock()
	started := time.Now()
	if e.pendingReclaimThrough == 0 {
		// 固定本轮遍历的上界，持续新建任务也不会阻止游标回绕重试旧任务。
		var newest model.RagJob
		if err := e.db.WithContext(ctx).Select("job_id").Order("job_id DESC").Limit(1).Find(&newest).Error; err != nil {
			logger.Errorf(ctx, "【流水线恢复】读取待执行任务扫描上界失败：%v", err)
			return
		}
		e.pendingReclaimThrough = newest.JobID
	}
	var jobs []model.RagJob
	if err := e.db.WithContext(ctx).Select("job_id", "type").
		Where("status = ? AND updated_time < ? AND job_id > ? AND job_id <= ?", model.RagJobStatusPending, cutoff, e.pendingReclaimAfter, e.pendingReclaimThrough).
		Order("job_id ASC").Limit(pendingReclaimBatch).Find(&jobs).Error; err != nil {
		logger.Errorf(ctx, "【流水线恢复】查询 pending job 失败: %v", err)
		return
	}
	queued, err := e.pendingQueueSnapshot(ctx, jobs)
	if err != nil {
		logger.Warnf(ctx, "【流水线恢复】本轮待执行任务回收已跳过：读取队列快照失败（%v）", err)
		return // 快照不完整时不补投，也不推进游标，下轮重试。
	}
	counts := make(map[pendingReclaimResult]int)
	var failed, unhandled int
	for _, job := range jobs {
		if ctx.Err() != nil {
			return
		}
		if !e.HasHandler(job.Type) {
			unhandled++
			continue
		}
		if _, exists := queued[job.Type][job.JobID]; exists {
			counts[pendingAlreadyQueued]++
			continue
		}
		result, err := e.reconcilePendingJob(ctx, job.JobID)
		if err != nil {
			failed++
			logger.Warnf(ctx, "【流水线恢复】补投 pending job %d 失败: %v", job.JobID, err)
			continue
		}
		counts[result]++
	}
	e.pendingReclaimAfter = 0
	if len(jobs) == pendingReclaimBatch && jobs[len(jobs)-1].JobID < e.pendingReclaimThrough {
		e.pendingReclaimAfter = jobs[len(jobs)-1].JobID
	} else {
		e.pendingReclaimThrough = 0
	}
	if len(jobs) > 0 {
		logger.Infof(ctx, "【流水线恢复】本轮待执行任务回收完成：扫描%d个，新增入队%d个，恢复处理中消息%d个，已在队列%d个，正在领取%d个，锁占用%d个，状态已变化%d个，心跳活跃%d个，无处理器%d个，失败%d个（耗时%s）",
			len(jobs), counts[pendingRequeued], counts[pendingRestored], counts[pendingAlreadyQueued], counts[pendingProcessing], counts[pendingLockBusy], counts[pendingNotPending], counts[pendingHeartbeatActive], unhandled, failed, time.Since(started))
	}
}

// pendingQueueSnapshot 每种任务每轮只读一次各等待队列。快照仅用于跳过已排队任务；
// 未命中仍需加锁、重读状态并原子去重。processing 中的 pending 不能直接跳过，
// 否则 worker 领取后崩溃且未写心跳的消息会永久丢失恢复机会。
func (e *RagJobEngineV2) pendingQueueSnapshot(ctx context.Context, jobs []model.RagJob) (map[string]map[int64]struct{}, error) {
	queued := make(map[string]map[int64]struct{})
	for _, job := range jobs {
		if _, loaded := queued[job.Type]; loaded || !e.HasHandler(job.Type) {
			continue
		}
		ids := make(map[int64]struct{})
		queues := []string{fmt.Sprintf("%s:queue:%s", e.queuePrefix, job.Type)}
		if job.Type == "document_parsing" {
			queues = append(queues, queues[0]+lightQueueSuffix)
		}
		for _, queue := range queues {
			payloads, err := e.rdb.LRange(ctx, queue, 0, -1).Result()
			if err != nil {
				return nil, err
			}
			for _, payload := range payloads {
				var wrapper struct {
					JobID int64 `json:"job_id"`
				}
				if json.Unmarshal([]byte(payload), &wrapper) == nil {
					ids[wrapper.JobID] = struct{}{}
				}
			}
		}
		queued[job.Type] = ids
	}
	return queued, nil
}

// finalizeJob 共享最终化逻辑，processJob 和 recoverOneJob 共用
// 事务保护：步骤 1-4（DB 操作）在同一个事务中执行，步骤 5（Redis 操作）在事务外执行
// 幂等保护：通过检查 RagJobStep 的当前状态判断是否为首次完成，避免 success_count 重复累加
func (e *RagJobEngineV2) finalizeJob(ctx context.Context, job model.RagJob, currentIndex int, profile v2model.RuntimeProfile) error {
	fileID := model.ExtractFileIDFromJob(&job)
	isLastStep := currentIndex == len(profile.Steps)-1

	// 步骤 1-4 在事务中执行
	err := e.db.Transaction(func(tx *gorm.DB) error {
		// 1. 更新 Job 状态为 success（幂等：Update 不关心当前值）
		if err := tx.Model(&model.RagJob{}).Where("job_id = ?", job.JobID).Update("status", model.RagJobStatusSuccess).Error; err != nil {
			return err
		}

		// 2. 更新 RagJobStep 状态为 success（幂等：检查是否已是 success）
		var stepJustUpdated bool
		var jobStep model.RagJobStep
		if err := tx.Where("job_id = ?", job.JobID).First(&jobStep).Error; err == nil {
			if jobStep.Status != model.RagJobStepStatusSuccess {
				if err := jobStep.CompleteSuccessfully(nil); err == nil {
					tx.Save(&jobStep)
					stepJustUpdated = true
				}
			}
		}

		// 3. 更新 File Cleaning Rule Info
		if fileID > 0 {
			model.UpdateFileCleaningRuleInfoHelper(tx, fileID, job.RunID, "")
		}

		// 4. 如果是最后一步，更新 pipeline 统计信息（幂等：仅 step 刚从非 success 变为 success 时累加）
		if isLastStep && job.PipelineID > 0 && stepJustUpdated {
			if err := tx.Model(&model.RagPipelineProfile{}).Where("id = ?", job.PipelineID).Updates(map[string]interface{}{
				"success_count": gorm.Expr("success_count + ?", 1),
				"last_run_time": time.Now().UnixMilli(),
			}).Error; err != nil {
				return err
			}
		}

		if createdAt := job.CreatedTime; createdAt > 0 {
			if err := tx.Model(&model.RagJob{}).Where("job_id = ?", job.JobID).Update("completion_time", time.Now().UnixMilli()-createdAt).Error; err != nil {
				return err
			}
		}

		return nil
	})

	if err != nil {
		logger.Errorf(ctx, "finalizeJob 事务失败: job=%d, err=%v", job.JobID, err)
		return fmt.Errorf("finalizeJob transaction failed: %w", err)
	}

	model.RefreshWikiQueueStateForJobBestEffort(ctx, e.db, &job)

	if e.postFinalizeHook != nil {
		if hookErr := e.postFinalizeHook(ctx, job, currentIndex, profile); hookErr != nil {
			logger.Warnf(ctx, "finalizeJob post hook failed: job=%d type=%s err=%v", job.JobID, job.Type, hookErr)
		}
	}

	// 上报 Keystone 流水线进度
	if client := keystone.GlobalClient; client != nil {
		// 阶段完成
		client.ReportTaskStageCompleted(keystone.TaskEvent{
			ExternalTaskID: fmt.Sprintf("rag-pipeline-%d-%s", job.RelatedId, job.RunID),
			TaskType:       "RAG_INDEXING",
			ServiceKey:     "rag-indexing",
			StageKey:       job.Type,
			TraceID:        job.RunID,
			FinishedAt:     time.Now().UTC(),
		})

		// 如果是最后一个步骤，上报任务成功
		if isLastStep {
			client.ReportTaskSucceeded(keystone.TaskEvent{
				ExternalTaskID: fmt.Sprintf("rag-pipeline-%d-%s", job.RelatedId, job.RunID),
				TaskType:       "RAG_INDEXING",
				ServiceKey:     "rag-indexing",
				TraceID:        job.RunID,
				FinishedAt:     time.Now().UTC(),
			})
		}
	}

	// 步骤 5: 触发下一步（Redis 操作，在事务外执行）
	params, _, _ := parseProfileStepIndexFromParameters(job.StartParameters)
	isSingleStep := false
	if val, ok := params["__single_step_execution"]; ok {
		if b, ok := val.(bool); ok && b {
			isSingleStep = true
		}
	}
	isAsyncStep := false
	if val, ok := params["__async_step"]; ok {
		if b, ok := val.(bool); ok && b {
			isAsyncStep = true
		}
	}
	if !profile.Steps[currentIndex].ParallelGroup && !isSingleStep && !isAsyncStep {
		if err := e.factory.EnqueueNextJob(ctx, job.RunID, currentIndex); err != nil {
			logger.Errorf(ctx, "【重要】触发下一步失败，pipeline 可能断裂: job=%d, run_id=%s, err=%v", job.JobID, job.RunID, err)
		}
	}
	return nil
}

// RecoverStuckJobs 启动恢复扫描，阻塞式完成后再 StartWorkers
func (e *RagJobEngineV2) RecoverStuckJobs(ctx context.Context) {
	if !e.recoveryConfig.Enabled {
		logger.SysLog("【流水线恢复】Recovery 已禁用，跳过")
		return
	}

	engineStartTime := time.Now().UnixMilli()
	gracePeriod := int64(e.recoveryConfig.GracePeriod.Milliseconds())

	logger.Infof(ctx, "【流水线恢复】开始恢复扫描: engineStartTime=%d, gracePeriod=%dms", engineStartTime, gracePeriod)

	var wg sync.WaitGroup
	var attemptedCount int64
	var successCount atomic.Int64
	sem := make(chan struct{}, 20)

	// ===== Phase 1a: 恢复窗口内中断的 processing job（内联恢复执行，重建管线顺序） =====
	var stuckJobs []model.RagJob
	if err := e.db.Where("status = ? AND updated_time > ? AND updated_time < ?",
		model.RagJobStatusProcessing,
		engineStartTime-gracePeriod,
		engineStartTime,
	).Limit(200).Find(&stuckJobs).Error; err != nil {
		logger.Errorf(ctx, "【流水线恢复】Phase 1a 查询 stuck processing jobs 失败: %v", err)
	}

	if len(stuckJobs) > 0 {
		grouped := groupJobsByRunID(stuckJobs)

		for _, jobs := range grouped {
			sortJobsByStepIndex(jobs)
			for _, job := range jobs {
				sem <- struct{}{}
				wg.Add(1)
				go func(j model.RagJob) {
					defer wg.Done()
					defer func() { <-sem }()
					if e.recoverOneJob(ctx, j) {
						successCount.Add(1)
					}
					e.cleanupProcessingQueue(ctx, j)
				}(job)
				attemptedCount++
			}
		}
	}

	// Phase 1 全部完成后，再执行 Phase 2
	wg.Wait()

	// ===== Phase 1b: 长期未领取的孤儿 pending job（从未开始 → 重新入队，走正常 worker 消费） =====
	// 孤儿：DB 已写入但从未入队/从未被领取（如创建时 Redis 入队失败）。重新入队而非内联恢复，
	// 语义正确（从未开始的步骤走正常 worker），且非阻塞（毫秒级 LPush，不阻塞启动）。
	var orphanPending []model.RagJob
	if err := e.db.Where("status = ? AND created_time < ?",
		model.RagJobStatusPending,
		engineStartTime-gracePeriod,
	).Limit(200).Find(&orphanPending).Error; err != nil {
		logger.Errorf(ctx, "【流水线恢复】Phase 1b 查询孤儿 pending jobs 失败: %v", err)
	}
	for _, job := range orphanPending {
		if !e.HasHandler(job.Type) {
			// 无对应 worker/handler（如步骤类型已下线/配置残留）：重入队也无 worker 消费，
			// 会反复重入队永不收敛。直接标记失败。
			logger.Warnf(ctx, "【流水线恢复】孤儿 pending job %d 无 handler (type=%s)，标记失败", job.JobID, job.Type)
			e.handleFailure(JobWrapper{JobID: job.JobID, Eid: job.Eid, Type: job.Type}, "孤儿 pending 无可用 handler")
			continue
		}
		result, err := e.enqueueJob(ctx, job)
		if err != nil {
			logger.Errorf(ctx, "【流水线恢复】孤儿 pending job %d 重新入队失败，标记失败: %v", job.JobID, err)
			e.handleFailure(JobWrapper{JobID: job.JobID, Eid: job.Eid, Type: job.Type}, "孤儿 pending 重新入队失败: "+err.Error())
		} else if result == pendingRequeued {
			logger.Infof(ctx, "【流水线恢复】孤儿 pending job %d 重新入队 (type=%s)", job.JobID, job.Type)
		}
	}

	// ===== Phase 2: 修复断裂流水线 =====
	var repairedCount int64
	var brokenRunIDs []string
	if err := e.db.Model(&model.RagJob{}).
		Where("status = ? AND updated_time > ? AND updated_time < ?",
			model.RagJobStatusSuccess,
			engineStartTime-gracePeriod,
			engineStartTime,
		).
		Where("EXISTS (?)",
			e.db.Table("rag_jobs r2").Select("1").Where("r2.run_id = rag_jobs.run_id AND r2.status = ?", model.RagJobStatusPaused),
		).
		Where("NOT EXISTS (?)",
			e.db.Table("rag_jobs r3").Select("1").Where("r3.run_id = rag_jobs.run_id AND r3.status IN ?", []string{model.RagJobStatusProcessing, model.RagJobStatusPending}),
		).
		Distinct("run_id").
		Pluck("run_id", &brokenRunIDs).Error; err != nil {
		logger.Errorf(ctx, "【流水线恢复】Phase 2 查询断裂流水线失败: %v", err)
	}

	for _, runID := range brokenRunIDs {
		e.repairBrokenPipeline(ctx, runID)
		repairedCount++
	}

	logger.Infof(ctx, "【流水线恢复】恢复完成: 尝试恢复=%d, 成功恢复=%d, 修复流水线=%d",
		attemptedCount, successCount.Load(), repairedCount)
}

// recoverOneJob 恢复单个 job
func (e *RagJobEngineV2) recoverOneJob(ctx context.Context, job model.RagJob) bool {
	ctx, cancel := context.WithTimeout(ctx, e.recoveryConfig.JobTimeout)
	defer cancel()

	stepKey := job.Type
	makeWrapper := func() JobWrapper {
		return JobWrapper{JobID: job.JobID, Eid: job.Eid, Type: stepKey, EnqueuedAt: time.Now()}
	}

	defer func() {
		if r := recover(); r != nil {
			stack := string(debug.Stack())
			errMsg := fmt.Sprintf("panic in recovery job %d: %v\n%s", job.JobID, r, stack)
			logger.Errorf(ctx, "【流水线恢复】%s", errMsg)
			e.handleFailure(makeWrapper(), errMsg)
		}
	}()

	handler, exists := e.recoveryHandlers[stepKey]
	if !exists {
		handler = e.handlers[stepKey]
	}
	if handler == nil {
		logger.Errorf(ctx, "【流水线恢复】job %d 无可用 handler (step=%s)", job.JobID, stepKey)
		e.handleFailure(makeWrapper(), "no handler for recovery")
		return false
	}

	var profile v2model.RuntimeProfile
	if err := json.Unmarshal([]byte(job.RuntimeProfile), &profile); err != nil {
		e.handleFailure(makeWrapper(), "invalid profile: "+err.Error())
		return false
	}
	_, currentIndex, parseErr := parseProfileStepIndexFromParameters(job.StartParameters)
	if parseErr != nil {
		e.handleFailure(makeWrapper(), "parse step index failed: "+parseErr.Error())
		return false
	}
	if currentIndex < 0 || currentIndex >= len(profile.Steps) {
		e.handleFailure(makeWrapper(), fmt.Sprintf("invalid step index: %d (steps=%d)", currentIndex, len(profile.Steps)))
		return false
	}

	logger.Infof(ctx, "【流水线恢复】开始恢复 job %d (step=%s, run_id=%s, 中断于 %dms 前)",
		job.JobID, stepKey, job.RunID, time.Now().UnixMilli()-job.UpdatedTime)

	// 写初始心跳 + 启动心跳 goroutine
	e.rdb.Set(ctx, fmt.Sprintf("%s:%d", heartbeatKeyPrefix, job.JobID),
		time.Now().UnixMilli(), heartbeatKeyTTL)
	heartbeatStop := e.startHeartbeat(ctx, job.JobID)
	defer heartbeatStop()

	if err := handler(ctx, &job, profile.Steps[currentIndex].Config); err != nil {
		logger.Errorf(ctx, "【流水线恢复】job %d 恢复失败: %v", job.JobID, err)
		if errors.Is(err, model.ErrJobCancelled) {
			e.handleCancellation(makeWrapper(), err.Error())
		} else {
			e.handleFailure(makeWrapper(), "recovery_failed: "+err.Error())
		}
		return false
	}

	if err := e.finalizeJob(ctx, job, currentIndex, profile); err != nil {
		logger.Errorf(ctx, "【流水线恢复】job %d finalizeJob 失败: %v", job.JobID, err)
		return false
	}
	logger.Infof(ctx, "【流水线恢复】job %d 恢复成功", job.JobID)
	return true
}

// repairBrokenPipeline 修复断裂流水线（当前 job 已 success 但 EnqueueNextJob 未执行）
func (e *RagJobEngineV2) repairBrokenPipeline(ctx context.Context, runID string) {
	var successJobs []model.RagJob
	if err := e.db.Where("run_id = ? AND status = ?", runID, model.RagJobStatusSuccess).
		Find(&successJobs).Error; err != nil || len(successJobs) == 0 {
		return
	}

	var maxIndex int = -1
	for _, j := range successJobs {
		_, idx, _ := parseProfileStepIndexFromParameters(j.StartParameters)
		if idx > maxIndex {
			maxIndex = idx
		}
	}

	if maxIndex < 0 {
		logger.Warnf(ctx, "【流水线恢复】repairBrokenPipeline: 有 success job 但无法解析 step index，跳过修复 (run_id=%s, job_count=%d)", runID, len(successJobs))
		return
	}

	logger.Infof(ctx, "【流水线恢复】修复断裂流水线: run_id=%s, last_success_step=%d", runID, maxIndex)

	if err := e.factory.EnqueueNextJob(ctx, runID, maxIndex); err != nil {
		logger.Errorf(ctx, "【流水线恢复】修复断裂流水线失败: run_id=%s, err=%v", runID, err)
	}
}

// Lua 脚本：在 queue 中查找包含指定 jobID 的消息并删除（原子操作）
var cleanupQueueScript = redis.NewScript(`
local queue = KEYS[1]
local job_id = ARGV[1]
local payloads = redis.call('LRANGE', queue, 0, -1)
local pattern = '"job_id":' .. job_id .. '[^0-9]'
for i, v in ipairs(payloads) do
    if string.find(v, pattern) then
        redis.call('LREM', queue, 1, v)
        return 1
    end
end
return 0
`)

// cleanupProcessingQueue 清理 Redis 中残留的 processing queue 消息
func (e *RagJobEngineV2) cleanupProcessingQueue(ctx context.Context, job model.RagJob) {
	queueName := fmt.Sprintf("%s:%s", e.processingQueueName, job.Type)
	jobIDStr := fmt.Sprintf("%d", job.JobID)
	_, err := cleanupQueueScript.Run(ctx, e.rdb, []string{queueName}, jobIDStr).Result()
	if err != nil && err != redis.Nil {
		logger.Warnf(ctx, "【流水线恢复】清理 processing queue 失败: job=%d, queue=%s, err=%v", job.JobID, queueName, err)
	}
}

// groupJobsByRunID 按 run_id 分组
func groupJobsByRunID(jobs []model.RagJob) map[string][]model.RagJob {
	grouped := make(map[string][]model.RagJob)
	for _, job := range jobs {
		grouped[job.RunID] = append(grouped[job.RunID], job)
	}
	return grouped
}

// sortJobsByStepIndex 按 step_index 升序排列
func sortJobsByStepIndex(jobs []model.RagJob) {
	sort.Slice(jobs, func(i, j int) bool {
		_, idxI, _ := parseProfileStepIndexFromParameters(jobs[i].StartParameters)
		_, idxJ, _ := parseProfileStepIndexFromParameters(jobs[j].StartParameters)
		return idxI < idxJ
	})
}

// parseProfileStepIndexFromParameters 解析 StartParameters 获取 params 和 step index
// 注意：此函数是 service 包同名函数的复制版本（因包间循环依赖无法共享），两处需同步维护
func parseProfileStepIndexFromParameters(startParameters string) (map[string]interface{}, int, error) {
	var params map[string]interface{}
	if err := json.Unmarshal([]byte(startParameters), &params); err != nil {
		return make(map[string]interface{}), -1, fmt.Errorf("unmarshal start_parameters failed: %w", err)
	}
	currentIndex := -1
	if val, ok := params["__profile_step_index"]; ok {
		if idx, ok := val.(float64); ok {
			currentIndex = int(idx)
		}
	}
	return params, currentIndex, nil
}
