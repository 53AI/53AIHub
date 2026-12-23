package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	v2engines "github.com/53AI/53AIHub/rag-pipeline-v2/engines"
	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
)

const ragChunkESMaxRetryAttempts = 3

const ragChunkESRetryPageSize = 100

type ragChunkESRetryMeta struct {
	Attempts   int  `json:"attempts"`
	Exhausted  bool `json:"exhausted,omitempty"`
	Superseded bool `json:"superseded,omitempty"`
}

func decodeRAGChunkESRetryMeta(raw string) (ragChunkESRetryMeta, map[string]json.RawMessage) {
	fields := make(map[string]json.RawMessage)
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &fields)
	}
	if fields == nil {
		fields = make(map[string]json.RawMessage)
	}
	var meta ragChunkESRetryMeta
	_ = json.Unmarshal(fields["attempts"], &meta.Attempts)
	_ = json.Unmarshal(fields["exhausted"], &meta.Exhausted)
	_ = json.Unmarshal(fields["superseded"], &meta.Superseded)
	return meta, fields
}

func encodeRAGChunkESRetryMeta(meta ragChunkESRetryMeta, fields map[string]json.RawMessage) string {
	fields["attempts"], _ = json.Marshal(meta.Attempts)
	if meta.Exhausted {
		fields["exhausted"], _ = json.Marshal(true)
	} else {
		delete(fields, "exhausted")
	}
	if meta.Superseded {
		fields["superseded"], _ = json.Marshal(true)
	} else {
		delete(fields, "superseded")
	}
	encoded, _ := json.Marshal(fields)
	return string(encoded)
}

func ragChunkESRetryDelay(attempt int) time.Duration {
	delay := time.Minute
	for n := 0; n < attempt && n < 4; n++ {
		delay *= 2
	}
	return delay
}

// Retry only the optional ES jobs. Other RAG job types retain their existing
// failure semantics. Keyset pagination prevents delayed or exhausted rows from
// occupying the first page and starving later retryable work.
func retryFailedRAGChunkESJobs(ctx context.Context, db *gorm.DB, rdb redis.Cmdable, now time.Time) (int, error) {
	if db == nil || rdb == nil {
		return 0, fmt.Errorf("RAG ES 任务后端不可用")
	}
	retried := 0
	cutoff := now.Add(-time.Minute).UnixMilli()
	var cursorUpdated int64
	var cursorJobID int64
	for {
		if err := ctx.Err(); err != nil {
			return retried, err
		}
		query := db.WithContext(ctx).Where(
			"type = ? AND status = ? AND updated_time < ? AND (metadata IS NULL OR metadata NOT LIKE ?) AND (metadata IS NULL OR metadata NOT LIKE ?)",
			ragChunkESJobType, model.RagJobStatusFailed, cutoff, `%"exhausted":true%`, `%"superseded":true%`,
		)
		if cursorJobID > 0 {
			query = query.Where("(updated_time > ? OR (updated_time = ? AND job_id > ?))", cursorUpdated, cursorUpdated, cursorJobID)
		}
		var jobs []model.RagJob
		if err := query.Order("updated_time ASC, job_id ASC").Limit(ragChunkESRetryPageSize).Find(&jobs).Error; err != nil {
			return retried, err
		}
		if len(jobs) == 0 {
			break
		}
		last := jobs[len(jobs)-1]
		cursorUpdated, cursorJobID = last.UpdatedTime, last.JobID

		for _, job := range jobs {
			if err := ctx.Err(); err != nil {
				return retried, err
			}
			if !RAGChunkESWriteAllowed(job.Eid) {
				continue
			}
			meta, fields := decodeRAGChunkESRetryMeta(job.Metadata)
			if meta.Exhausted || meta.Superseded {
				continue
			}
			if meta.Attempts >= ragChunkESMaxRetryAttempts {
				meta.Exhausted = true
				updated := db.WithContext(ctx).Model(&model.RagJob{}).Where("job_id=? AND status=?", job.JobID, model.RagJobStatusFailed).Updates(map[string]interface{}{
					"metadata": encodeRAGChunkESRetryMeta(meta, fields), "updated_time": now.UnixMilli(),
				})
				if updated.Error != nil {
					return retried, updated.Error
				}
				continue
			}
			// A newer completed/pending job for the same file supersedes this old
			// reconcile: replaying it would add no value and may increase load.
			var newer int64
			if err := db.WithContext(ctx).Model(&model.RagJob{}).Where("eid=? AND type=? AND related_id=? AND job_id>? AND status IN ?", job.Eid, ragChunkESJobType, job.RelatedId, job.JobID, []string{model.RagJobStatusPending, model.RagJobStatusProcessing, model.RagJobStatusSuccess}).Count(&newer).Error; err != nil {
				return retried, err
			}
			if newer > 0 {
				meta.Superseded = true
				updated := db.WithContext(ctx).Model(&model.RagJob{}).Where("job_id=? AND status=?", job.JobID, model.RagJobStatusFailed).Updates(map[string]interface{}{
					"metadata": encodeRAGChunkESRetryMeta(meta, fields), "updated_time": now.UnixMilli(),
				})
				if updated.Error != nil {
					return retried, updated.Error
				}
				continue
			}
			if now.UnixMilli()-job.UpdatedTime < int64(ragChunkESRetryDelay(meta.Attempts)/time.Millisecond) {
				continue
			}
			meta.Attempts++
			newMeta := encodeRAGChunkESRetryMeta(meta, fields)
			changed := db.WithContext(ctx).Model(&model.RagJob{}).Where("job_id=? AND status=?", job.JobID, model.RagJobStatusFailed).Updates(map[string]interface{}{"status": model.RagJobStatusPending, "metadata": newMeta, "failure_reason": "", "updated_time": now.UnixMilli()})
			if changed.Error != nil {
				return retried, changed.Error
			}
			if changed.RowsAffected == 0 {
				continue
			}
			body, err := json.Marshal(v2engines.JobWrapper{JobID: job.JobID, Eid: job.Eid, Type: ragChunkESJobType, EnqueuedAt: now})
			if err != nil {
				return retried, err
			}
			if err := rdb.LPush(ctx, "rag:job:queue:"+ragChunkESJobType, body).Err(); err != nil {
				// Keep pending; the existing PendingJobReclaimer will recover it.
				return retried, fmt.Errorf("ES 任务 %d 已重置为 pending，等待重新入队: %w", job.JobID, err)
			}
			retried++
		}
		if len(jobs) < ragChunkESRetryPageSize {
			break
		}
	}
	return retried, nil
}

func StartRAGChunkESRetryWorker(ctx context.Context, db *gorm.DB, rdb redis.Cmdable) {
	if db == nil || rdb == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				retried, err := retryFailedRAGChunkESJobs(ctx, db, rdb, now)
				if err != nil {
					logger.Warnf(ctx, "【RAG分片索引】失败任务补偿失败：%v", err)
				}
				if retried > 0 {
					logger.Infof(ctx, "【RAG分片索引】重新入队失败任务=%d", retried)
				}
			}
		}
	}()
}
