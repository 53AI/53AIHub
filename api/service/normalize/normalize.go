package normalize

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/storage"
	"github.com/53AI/53AIHub/common/utils/env"
	"github.com/53AI/53AIHub/model"
)

const (
	// QueueKey holds pending normalization tasks.
	QueueKey = "km:doc:normalize"
	// ProcessingKey holds tasks that are currently being worked on.
	ProcessingKey = "km:doc:normalize:processing"
	// MaxAttempts bounds retries for transient optimizer failures.
	MaxAttempts = 3
)

// Task identifies one upload file waiting for a compressed variant.
type Task struct {
	UploadFileID int64 `json:"upload_file_id"`
	Attempt      int   `json:"attempt"`
}

var (
	minSizeBytes int64
	client       *Client
	startOnce    sync.Once
)

func init() {
	sizeMB := env.Int("DOC_OPTIMIZE_MIN_SIZE_MB", 5)
	if sizeMB <= 0 {
		sizeMB = 5
	}
	minSizeBytes = int64(sizeMB) << 20
}

// Start launches the normalization worker. It is a no-op when Redis or the
// optimizer endpoint is not configured, so the feature degrades gracefully.
func Start(ctx context.Context) {
	startOnce.Do(func() {
		if !common.IsRedisEnabled() || common.RDB == nil {
			logger.SysLog("normalize: redis disabled, optimized variants will not be generated")
			return
		}
		client = NewClient()
		if client == nil {
			logger.SysLog("normalize: DOC_OPTIMIZE_BASE_URL/DOC_CONVERT_BASE_URL not set, optimized variants will not be generated")
			return
		}
		recoverProcessing(ctx)
		go workerLoop(ctx)
		logger.SysLogf("normalize: worker started (queue=%s, min_size=%dMB)", QueueKey, minSizeBytes>>20)
	})
}

// WantsOptimize reports whether the file should get (or refresh) a variant.
func WantsOptimize(uploadFile *model.UploadFile) bool {
	if uploadFile == nil || uploadFile.ID == 0 {
		return false
	}
	if uploadFile.Hash == "" || !uploadFile.SupportsOptimize() || uploadFile.Size < minSizeBytes {
		return false
	}
	switch uploadFile.OptimizeStatus {
	case model.OptimizeStatusSkipped:
		return false
	case model.OptimizeStatusReady:
		if uploadFile.OptimizeVersion >= model.OptimizeVersionCurrent && uploadFile.OptimizedKey != "" {
			if storage.StorageInstance == nil || storage.StorageInstance.Exists(uploadFile.OptimizedKey) {
				return false
			}
		}
	}
	return true
}

// EnqueueFile schedules an upload file for normalization if it qualifies.
func EnqueueFile(uploadFile *model.UploadFile) {
	if uploadFile == nil || !WantsOptimize(uploadFile) {
		return
	}
	EnqueueID(uploadFile.ID)
}

// EnqueueID schedules an upload file id; the worker re-reads and re-checks it.
func EnqueueID(uploadFileID int64) {
	if uploadFileID <= 0 || !common.IsRedisEnabled() || common.RDB == nil {
		return
	}
	payload, err := json.Marshal(Task{UploadFileID: uploadFileID})
	if err != nil {
		return
	}
	if err := common.RDB.LPush(context.Background(), QueueKey, payload).Err(); err != nil {
		logger.SysWarnf("normalize: enqueue file %d failed: %v", uploadFileID, err)
	}
}

func workerLoop(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		raw, err := common.RDB.BRPopLPush(ctx, QueueKey, ProcessingKey, 5*time.Second).Result()
		if err == common.ErrRedisNil {
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			logger.SysWarnf("normalize: dequeue failed: %v", err)
			time.Sleep(time.Second)
			continue
		}
		processSafely(ctx, raw)
		common.RDB.LRem(context.Background(), ProcessingKey, 1, raw)
	}
}

func processSafely(ctx context.Context, raw string) {
	defer func() {
		if r := recover(); r != nil {
			logger.SysWarnf("normalize: panic while processing task: %v", r)
		}
	}()

	var task Task
	if err := json.Unmarshal([]byte(raw), &task); err != nil {
		logger.SysWarnf("normalize: bad task payload: %v", err)
		return
	}
	var uploadFile model.UploadFile
	if err := model.DB.Where("id = ?", task.UploadFileID).First(&uploadFile).Error; err != nil {
		return
	}
	if !WantsOptimize(&uploadFile) {
		return
	}

	key := uploadFile.OptimizedObjectKey()
	if storage.StorageInstance != nil && storage.StorageInstance.Exists(key) {
		// Another replica or an earlier attempt already wrote the variant.
		markReady(&uploadFile, key, objectSize(key), "reused")
		return
	}

	if err := runOptimize(ctx, &uploadFile, key); err != nil {
		if task.Attempt+1 < MaxAttempts {
			task.Attempt++
			retryLater(ctx, task)
			logger.SysWarnf("normalize: file %d attempt %d failed: %v", uploadFile.ID, task.Attempt, err)
			return
		}
		markFailed(&uploadFile, err)
		logger.SysWarnf("normalize: file %d gave up after %d attempts: %v", uploadFile.ID, task.Attempt+1, err)
	}
}

func retryLater(ctx context.Context, task Task) {
	payload, err := json.Marshal(task)
	if err != nil {
		return
	}
	delay := time.Duration(task.Attempt) * 30 * time.Second
	go func() {
		select {
		case <-time.After(delay):
			_ = common.RDB.RPush(ctx, QueueKey, payload).Err()
		case <-ctx.Done():
		}
	}()
}

// runOptimize streams the original bytes through KM to file-service and stores
// the returned variant. This path is used for every storage backend, including
// OSS: pre-signed GET/PUT URLs proved unreliable in production (the GET URL
// returned 404 when file-service downloaded it), whereas this byte-relay path
// is fully exercised by the local-storage integration tests.
func runOptimize(ctx context.Context, uploadFile *model.UploadFile, key string) error {
	content, err := storage.StorageInstance.Load(uploadFile.Key)
	if err != nil {
		return fmt.Errorf("load source: %w", err)
	}
	report, optimized, err := client.OptimizeBytes(ctx, uploadFile.FileName, "auto", content)
	if err != nil {
		return err
	}
	apply := func() error { return storage.StorageInstance.Save(optimized, key) }
	return applyReport(uploadFile, key, report, apply)
}

func applyReport(uploadFile *model.UploadFile, key string, report *Report, store func() error) error {
	if report == nil {
		return fmt.Errorf("empty optimizer report")
	}
	switch report.Status {
	case "optimized":
		if store != nil {
			if err := store(); err != nil {
				return fmt.Errorf("store variant: %w", err)
			}
		}
		if storage.StorageInstance == nil || !storage.StorageInstance.Exists(key) {
			return fmt.Errorf("optimizer reported success but variant %s is missing", key)
		}
		size := report.OptimizedSize
		if size <= 0 {
			size = objectSize(key)
		}
		markReady(uploadFile, key, size, report.Strategy)
		return nil
	case "skipped":
		markSkipped(uploadFile, report.Reason)
		return nil
	default:
		return fmt.Errorf("optimizer status %q: %s", report.Status, report.Reason)
	}
}

func objectSize(key string) int64 {
	if sizer, ok := storage.StorageInstance.(interface {
		Size(string) (int64, error)
	}); ok {
		if size, err := sizer.Size(key); err == nil {
			return size
		}
	}
	return 0
}

func markReady(uploadFile *model.UploadFile, key string, size int64, strategy string) {
	updates := map[string]any{
		"optimized_key":     key,
		"optimized_size":    size,
		"optimize_status":   model.OptimizeStatusReady,
		"optimize_strategy": strategy,
		"optimize_version":  model.OptimizeVersionCurrent,
		"optimize_reason":   "",
	}
	if err := model.DB.Model(&model.UploadFile{}).Where("id = ?", uploadFile.ID).Updates(updates).Error; err != nil {
		logger.SysWarnf("normalize: mark file %d ready failed: %v", uploadFile.ID, err)
		return
	}
	uploadFile.OptimizedKey = key
	uploadFile.OptimizedSize = size
	uploadFile.OptimizeStatus = model.OptimizeStatusReady
	uploadFile.OptimizeStrategy = strategy
	uploadFile.OptimizeVersion = model.OptimizeVersionCurrent
	uploadFile.OptimizeReason = ""
}

func markSkipped(uploadFile *model.UploadFile, reason string) {
	if len(reason) > 100 {
		reason = reason[:100]
	}
	updates := map[string]any{
		"optimize_status":  model.OptimizeStatusSkipped,
		"optimize_reason":  reason,
		"optimize_version": model.OptimizeVersionCurrent,
	}
	if err := model.DB.Model(&model.UploadFile{}).Where("id = ?", uploadFile.ID).Updates(updates).Error; err != nil {
		logger.SysWarnf("normalize: mark file %d skipped failed: %v", uploadFile.ID, err)
	}
}

func markFailed(uploadFile *model.UploadFile, cause error) {
	reason := ""
	if cause != nil {
		reason = cause.Error()
	}
	if len(reason) > 100 {
		reason = reason[:100]
	}
	updates := map[string]any{
		"optimize_status": model.OptimizeStatusFailed,
		"optimize_reason": reason,
	}
	if err := model.DB.Model(&model.UploadFile{}).Where("id = ?", uploadFile.ID).Updates(updates).Error; err != nil {
		logger.SysWarnf("normalize: mark file %d failed: %v", uploadFile.ID, err)
	}
}

func recoverProcessing(ctx context.Context) {
	if common.RDB == nil {
		return
	}
	items, err := common.RDB.LRange(ctx, ProcessingKey, 0, -1).Result()
	if err != nil || len(items) == 0 {
		return
	}
	for _, item := range items {
		_ = common.RDB.RPush(ctx, QueueKey, item).Err()
	}
	_ = common.RDB.Del(ctx, ProcessingKey).Err()
	logger.SysLogf("normalize: recovered %d in-flight task(s)", len(items))
}
