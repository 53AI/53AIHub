package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	v2engines "github.com/53AI/53AIHub/rag-pipeline-v2/engines"
	v2model "github.com/53AI/53AIHub/rag-pipeline-v2/model"
	"github.com/53AI/53AIHub/service/elasticsearch"
	"github.com/53AI/53AIHub/service/rag"
	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const ragChunkESJobType = "rag_chunk_es_reconcile"

func init() {
	rag.RegisterRAGChunkChangeObserver(func(ctx context.Context, eid, fileID int64, reason string) {
		// The source transaction has already committed. Do not lose the index
		// notification merely because the HTTP caller disconnects afterward.
		enqueueCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := EnqueueRAGChunkESReconcile(enqueueCtx, eid, fileID, reason); err != nil {
			logger.Warnf(enqueueCtx, "【RAG分片索引】提交后的分片同步任务登记失败：企业%d 文件%d 原因%s 错误%v", eid, fileID, reason, err)
		}
	})
	elasticsearch.RegisterRAGFileObserver(func(file *model.File, operation string) {
		if file == nil || !RAGChunkESWriteAllowed(file.Eid) {
			return
		}
		enqueueCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := EnqueueRAGChunkESReconcile(enqueueCtx, file.Eid, file.ID, "file_"+operation); err != nil {
			logger.SysWarnf("【RAG分片索引】文件变更已保存，但同步任务登记失败：企业%d，文件%d，错误%v", file.Eid, file.ID, err)
		}
	})
}

type ragChunkESJobParams struct {
	FileID              int64  `json:"file_id"`
	Reason              string `json:"reason,omitempty"`
	ProfileStepIndex    int    `json:"__profile_step_index"`
	SingleStepExecution bool   `json:"__single_step_execution"`
}

// RAGChunkESWriteAllowed never interprets an empty allowlist as all enterprises.
func RAGChunkESWriteAllowed(eid int64) bool {
	if eid <= 0 || !strings.EqualFold(strings.TrimSpace(os.Getenv("RAG_CHUNK_ES_INDEX_WRITE")), "true") {
		return false
	}
	allowlist := strings.TrimSpace(os.Getenv("RAG_CHUNK_ES_INDEX_WRITE_EIDS"))
	if allowlist == "" {
		return false
	}
	if strings.EqualFold(allowlist, "all") {
		return true
	}
	for _, entry := range strings.Split(allowlist, ",") {
		n, err := strconv.ParseInt(strings.TrimSpace(entry), 10, 64)
		if err == nil && n == eid {
			return true
		}
	}
	return false
}

// EnqueueRAGChunkESReconcile persists work in the EXISTING rag_jobs table and
// uses the already-running RAG Job Engine as dispatcher (no schema migration).
// The next job reads current DB state so duplicate events remain harmless.
func EnqueueRAGChunkESReconcile(ctx context.Context, eid, fileID int64, reason string) error {
	if !RAGChunkESWriteAllowed(eid) {
		return nil
	}
	if eid <= 0 || fileID <= 0 {
		return fmt.Errorf("RAG 分片索引任务缺少企业或文件 ID")
	}
	if model.DB == nil || common.RDB == nil || !common.IsRedisEnabled() {
		return fmt.Errorf("RAG 分片索引队列不可用")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	params, err := json.Marshal(ragChunkESJobParams{FileID: fileID, Reason: reason, ProfileStepIndex: 0, SingleStepExecution: true})
	if err != nil {
		return err
	}
	profile, err := json.Marshal(v2model.RuntimeProfile{Steps: []v2model.ProfileStep{{Enabled: true, RunMode: v2model.RunModeAuto, StepKey: ragChunkESJobType}}})
	if err != nil {
		return err
	}
	// Multiple successive edits while a sync is still pending require just one
	// reconcile: the worker always reads the latest committed DB state.
	var pending int64
	if err := model.DB.WithContext(ctx).Model(&model.RagJob{}).Where("eid=? AND type=? AND related_id=? AND status=?", eid, ragChunkESJobType, fileID, model.RagJobStatusPending).Count(&pending).Error; err != nil {
		return err
	}
	if pending > 0 {
		return nil
	}
	job := model.RagJob{
		Eid: eid, Type: ragChunkESJobType, Status: model.RagJobStatusPending,
		StartParameters: string(params), RelatedId: fileID, RunID: uuid.New().String(),
		RuntimeProfile: string(profile),
	}
	if err := model.DB.WithContext(ctx).Create(&job).Error; err != nil {
		return fmt.Errorf("保存 ES 分片同步任务失败: %w", err)
	}
	wrapper, err := json.Marshal(v2engines.JobWrapper{
		JobID: job.JobID, Eid: eid, Type: ragChunkESJobType, EnqueuedAt: time.Now(),
	})
	if err != nil {
		return err
	}
	if err := common.RDB.LPush(ctx, "rag:job:queue:"+ragChunkESJobType, wrapper).Err(); err != nil {
		return fmt.Errorf("RAG 分片任务已持久化但入队失败，等待任务恢复: %w", err)
	}
	return nil
}

// NewRAGChunkESJobHandler serializes all writers of one file across replicas
// with a Redis lease, bounded execution time and owner-checked release.
func NewRAGChunkESJobHandler(db *gorm.DB, rdb redis.Cmdable) func(context.Context, *model.RagJob, json.RawMessage) error {
	return func(ctx context.Context, job *model.RagJob, _ json.RawMessage) error {
		if job == nil || job.Type != ragChunkESJobType {
			return fmt.Errorf("非法 RAG ES 分片任务")
		}
		if db == nil || rdb == nil {
			return fmt.Errorf("RAG ES 分片同步后端不可用")
		}
		var params ragChunkESJobParams
		if err := json.Unmarshal([]byte(job.StartParameters), &params); err != nil {
			return err
		}
		if params.FileID <= 0 || job.Eid <= 0 {
			return fmt.Errorf("RAG ES 任务文件 ID 无效")
		}
		// Do not mutate the index while disabled. Leave this job failed so the
		// retry worker can replay it after the feature is re-enabled.
		if !RAGChunkESWriteAllowed(job.Eid) {
			return fmt.Errorf("RAG ES 分片写入功能当前未开启")
		}
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		lockKey := fmt.Sprintf("rag:chunk:es:sync:%d:%d", job.Eid, params.FileID)
		token := uuid.NewString()
		acquired, err := rdb.SetNX(ctx, lockKey, token, 120*time.Second).Result()
		if err != nil {
			return err
		}
		if !acquired {
			return fmt.Errorf("该文件的 ES 分片同步正在执行，等待重试")
		}
		defer func() {
			releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer releaseCancel()
			// Only this worker can release the lease, including after expiry.
			if e := rdb.Eval(releaseCtx, `if redis.call("get",KEYS[1]) == ARGV[1] then return redis.call("del",KEYS[1]) else return 0 end`, []string{lockKey}, token).Err(); e != nil {
				logger.Warnf(releaseCtx, "【RAG分片索引】释放文件同步锁失败：%v", e)
			}
		}()
		client := elasticsearch.GetGlobalClient()
		return rag.ReconcileFileRAGChunks(ctx, db, elasticsearch.NewRAGChunkIndexService(client), job.Eid, params.FileID)
	}
}
