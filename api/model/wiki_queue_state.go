package model

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/53AI/53AIHub/common/logger"
	"gorm.io/gorm"
)

// Wiki 文档队列相关任务类型。
const (
	WikiPageGenerationJobType    = "wiki_page_generation"
	WikiPageVectorizationJobType = "wiki_page_vectorization"
)

// Wiki 文档队列状态取值。空字符串表示文档不在队列中。
const (
	WikiQueueStatusNone       = ""
	WikiQueueStatusFailed     = "failed"
	WikiQueueStatusProcessing = "processing"
	WikiQueueStatusPending    = "pending"
	WikiQueueStatusWaiting    = "waiting"
	WikiQueueStatusSuccess    = "success"
)

// wikiQueueStateBatchSize 控制重算时 IN 列表的分批大小，避免超出驱动参数上限。
const wikiQueueStateBatchSize = 400

// WikiQueueState 文档在 Wiki 队列中的聚合状态。
// Status 与 /api/wiki/queue/documents 返回的 document.status 同口径，
// UpdatedTime 对应排序用的最大更新时间。
type WikiQueueState struct {
	Status      string
	UpdatedTime int64
}

// WikiQueueStatusFromJobStatus 把 rag_jobs.status 映射为队列状态。
// 与队列接口展示口径保持一致：取消按失败展示，暂停按等待展示。
func WikiQueueStatusFromJobStatus(raw string) string {
	switch raw {
	case RagJobStatusCancelled:
		return WikiQueueStatusFailed
	case RagJobStatusPaused:
		return WikiQueueStatusWaiting
	default:
		return raw
	}
}

// WikiQueueAggregateStatus 汇总文档下所有任务状态，优先级 failed > processing > pending > waiting > success。
func WikiQueueAggregateStatus(states []string) string {
	for _, status := range []string{WikiQueueStatusFailed, WikiQueueStatusProcessing, WikiQueueStatusPending, WikiQueueStatusWaiting} {
		for _, state := range states {
			if state == status {
				return status
			}
		}
	}
	return WikiQueueStatusSuccess
}

type wikiQueueFileRow struct {
	ID          int64
	UpdatedTime int64
}

type wikiQueueJobRow struct {
	JobID           int64
	RelatedID       int64
	Status          string
	UpdatedTime     int64
	StartParameters string
}

type wikiQueueSourceRow struct {
	PageID       int64
	SourceFileID int64
}

type wikiQueuePageRow struct {
	ID               int64
	CurrentVersionID int64
}

type wikiQueueVersionRow struct {
	PageID      int64
	IsPublished bool
}

type wikiQueueChunkFailureRow struct {
	WikiPageID        int64
	WikiPageVersionID int64
}

type wikiPageVectorizationParams struct {
	PageID    int64 `json:"page_id"`
	VersionID int64 `json:"version_id"`
}

// ComputeWikiQueueStates 按队列接口的判定规则计算指定文档的队列状态。
// 只依赖文档级数据（不涉及用户权限）：权限过滤由读取侧完成，因此结果是可见性超集。
func ComputeWikiQueueStates(ctx context.Context, db *gorm.DB, eid int64, fileIDs []int64) (map[int64]WikiQueueState, error) {
	result := make(map[int64]WikiQueueState, len(fileIDs))
	if db == nil || eid <= 0 || len(fileIDs) == 0 {
		return result, nil
	}
	db = db.WithContext(ctx)
	for start := 0; start < len(fileIDs); start += wikiQueueStateBatchSize {
		end := start + wikiQueueStateBatchSize
		if end > len(fileIDs) {
			end = len(fileIDs)
		}
		batch, err := computeWikiQueueStatesBatch(ctx, db, eid, fileIDs[start:end])
		if err != nil {
			return nil, err
		}
		for id, state := range batch {
			result[id] = state
		}
	}
	return result, nil
}

func computeWikiQueueStatesBatch(ctx context.Context, db *gorm.DB, eid int64, fileIDs []int64) (map[int64]WikiQueueState, error) {
	states := make(map[int64]WikiQueueState, len(fileIDs))

	var files []wikiQueueFileRow
	if err := db.Table("files").
		Select("id, updated_time").
		Where("eid = ? AND id IN ?", eid, fileIDs).
		Find(&files).Error; err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return states, nil
	}

	generations, err := latestWikiQueueJobs(ctx, db, eid, WikiPageGenerationJobType, fileIDs)
	if err != nil {
		return nil, err
	}

	var sources []wikiQueueSourceRow
	if err := db.Table("wiki_page_sources").
		Select("source_file_id, page_id").
		Where("eid = ? AND source_file_id IN ?", eid, fileIDs).
		Find(&sources).Error; err != nil {
		return nil, err
	}
	pagesByFile := make(map[int64][]int64, len(files))
	pageIDs := make([]int64, 0, len(sources))
	seenPage := make(map[int64]struct{}, len(sources))
	for _, source := range sources {
		pagesByFile[source.SourceFileID] = append(pagesByFile[source.SourceFileID], source.PageID)
		if _, ok := seenPage[source.PageID]; !ok {
			seenPage[source.PageID] = struct{}{}
			pageIDs = append(pageIDs, source.PageID)
		}
	}

	pageByID := make(map[int64]wikiQueuePageRow, len(pageIDs))
	if len(pageIDs) > 0 {
		var pages []wikiQueuePageRow
		if err := db.Table("wiki_pages").
			Select("id, current_version_id").
			Where("eid = ? AND id IN ?", eid, pageIDs).
			Find(&pages).Error; err != nil {
			return nil, err
		}
		for _, page := range pages {
			pageByID[page.ID] = page
		}
	}

	published, err := wikiQueuePublishedPages(ctx, db, eid, pageByID)
	if err != nil {
		return nil, err
	}
	currentVectorizations, err := currentWikiQueueVectorizations(ctx, db, eid, pageByID)
	if err != nil {
		return nil, err
	}
	taskedPages, err := wikiQueueTaskedPages(ctx, db, eid, pageIDs)
	if err != nil {
		return nil, err
	}
	chunkFailures, err := wikiQueueChunkFailures(ctx, db, eid, pageIDs, pageByID)
	if err != nil {
		return nil, err
	}

	for _, file := range files {
		state := WikiQueueState{UpdatedTime: file.UpdatedTime}
		statesList := make([]string, 0, 4)
		hasGeneration := false
		if generation, ok := generations[file.ID]; ok {
			hasGeneration = true
			statesList = append(statesList, WikiQueueStatusFromJobStatus(generation.Status))
			if generation.UpdatedTime > state.UpdatedTime {
				state.UpdatedTime = generation.UpdatedTime
			}
		}
		hasTask := false
		for _, pageID := range pagesByFile[file.ID] {
			page, ok := pageByID[pageID]
			if !ok {
				continue
			}
			if taskedPages[pageID] {
				hasTask = true
			}
			if page.CurrentVersionID <= 0 || !published[pageID] {
				continue
			}
			// 孤儿页面：已发布但从无向量化 job，说明它是未走完生成流程的空壳页面。
			// 这类页面若按默认 pending 聚合，会把文档永久卡在「排队中」且无可重试的失败 job。
			// 跳过它，让文档状态由真实任务决定。
			if _, ok := currentVectorizations[pageID]; !ok && !taskedPages[pageID] {
				continue
			}
			pageState := WikiQueueStatusPending
			if job, ok := currentVectorizations[pageID]; ok {
				pageState = WikiQueueStatusFromJobStatus(job.Status)
				if job.UpdatedTime > state.UpdatedTime {
					state.UpdatedTime = job.UpdatedTime
				}
				if pageState == WikiQueueStatusSuccess && chunkFailures[pageID] {
					pageState = WikiQueueStatusFailed
				}
			}
			statesList = append(statesList, pageState)
		}
		if !hasGeneration && !hasTask {
			// 不在队列的文档两个列都归零：读取侧用 wiki_queue_updated_time > 0 作为
			// 有序范围扫描条件（配合 idx_files_wiki_queue_time），零值不会进入扫描范围。
			state.Status = WikiQueueStatusNone
			state.UpdatedTime = 0
			states[file.ID] = state
			continue
		}
		state.Status = WikiQueueAggregateStatus(statesList)
		states[file.ID] = state
	}
	return states, nil
}

// latestWikiQueueJobs 返回每个 related_id 的最新任务（按 job_id 倒序取首条）。
func latestWikiQueueJobs(ctx context.Context, db *gorm.DB, eid int64, jobType string, relatedIDs []int64) (map[int64]wikiQueueJobRow, error) {
	result := make(map[int64]wikiQueueJobRow, len(relatedIDs))
	if len(relatedIDs) == 0 {
		return result, nil
	}
	var jobs []wikiQueueJobRow
	if err := db.Table("rag_jobs").
		Select("job_id, related_id, status, updated_time, start_parameters").
		Where("eid = ? AND type = ? AND related_id IN ?", eid, jobType, relatedIDs).
		Order("job_id DESC").
		Find(&jobs).Error; err != nil {
		return nil, err
	}
	for _, job := range jobs {
		if _, ok := result[job.RelatedID]; ok {
			continue
		}
		result[job.RelatedID] = job
	}
	return result, nil
}

// currentWikiQueueVectorizations 返回每个页面当前版本对应的最新向量化任务。
// 与队列接口一致：只看参数里 page_id/version_id 指向当前版本的任务，跳过旧版本任务。
func currentWikiQueueVectorizations(ctx context.Context, db *gorm.DB, eid int64, pages map[int64]wikiQueuePageRow) (map[int64]wikiQueueJobRow, error) {
	result := make(map[int64]wikiQueueJobRow, len(pages))
	pageIDs := make([]int64, 0, len(pages))
	for id := range pages {
		pageIDs = append(pageIDs, id)
	}
	if len(pageIDs) == 0 {
		return result, nil
	}
	var jobs []wikiQueueJobRow
	if err := db.Table("rag_jobs").
		Select("job_id, related_id, status, updated_time, start_parameters").
		Where("eid = ? AND type = ? AND related_id IN ?", eid, WikiPageVectorizationJobType, pageIDs).
		Order("job_id DESC").
		Find(&jobs).Error; err != nil {
		return nil, err
	}
	for _, job := range jobs {
		if _, ok := result[job.RelatedID]; ok {
			continue
		}
		page, ok := pages[job.RelatedID]
		if !ok {
			continue
		}
		var params wikiPageVectorizationParams
		if err := json.Unmarshal([]byte(job.StartParameters), &params); err != nil {
			continue
		}
		if params.PageID != page.ID || params.VersionID != page.CurrentVersionID {
			continue
		}
		result[job.RelatedID] = job
	}
	return result, nil
}

// wikiQueuePublishedPages 返回页面当前版本是否已发布。
func wikiQueuePublishedPages(ctx context.Context, db *gorm.DB, eid int64, pages map[int64]wikiQueuePageRow) (map[int64]bool, error) {
	result := make(map[int64]bool, len(pages))
	versionIDs := make([]int64, 0, len(pages))
	for _, page := range pages {
		if page.CurrentVersionID > 0 {
			versionIDs = append(versionIDs, page.CurrentVersionID)
		}
	}
	if len(versionIDs) == 0 {
		return result, nil
	}
	var versions []wikiQueueVersionRow
	if err := db.Table("wiki_page_versions").
		Select("page_id, is_published").
		Where("eid = ? AND id IN ?", eid, versionIDs).
		Find(&versions).Error; err != nil {
		return nil, err
	}
	for _, version := range versions {
		result[version.PageID] = version.IsPublished
	}
	return result, nil
}

// wikiQueueTaskedPages 返回存在过向量化任务的页面集合（用于判断文档是否属于队列）。
func wikiQueueTaskedPages(ctx context.Context, db *gorm.DB, eid int64, pageIDs []int64) (map[int64]bool, error) {
	result := make(map[int64]bool, len(pageIDs))
	if len(pageIDs) == 0 {
		return result, nil
	}
	var historical []int64
	if err := db.Table("rag_jobs").
		Distinct("related_id").
		Where("eid = ? AND type = ? AND related_id IN ?", eid, WikiPageVectorizationJobType, pageIDs).
		Pluck("related_id", &historical).Error; err != nil {
		return nil, err
	}
	for _, id := range historical {
		result[id] = true
	}
	return result, nil
}

// wikiQueueChunkFailures 返回当前版本存在失败分片的页面集合（部分失败按失败展示）。
func wikiQueueChunkFailures(ctx context.Context, db *gorm.DB, eid int64, pageIDs []int64, pages map[int64]wikiQueuePageRow) (map[int64]bool, error) {
	result := make(map[int64]bool, len(pageIDs))
	if len(pageIDs) == 0 {
		return result, nil
	}
	var rows []wikiQueueChunkFailureRow
	if err := db.Table("wiki_page_chunks").
		Select("wiki_page_id, wiki_page_version_id").
		Where("eid = ? AND wiki_page_id IN ? AND (index_status IN ? OR embedding_status = ?)",
			eid, pageIDs,
			[]string{WikiPageChunkIndexStatusFailed, WikiPageChunkIndexStatusOversized},
			WikiPageChunkEmbeddingStatusFailed).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		page, ok := pages[row.WikiPageID]
		if ok && page.CurrentVersionID == row.WikiPageVersionID {
			result[row.WikiPageID] = true
		}
	}
	return result, nil
}

// RefreshWikiQueueState 重算并回写文档队列状态列。
// 状态为空的文档同样会被写回（表示已不在队列中）。
func RefreshWikiQueueState(ctx context.Context, db *gorm.DB, eid int64, fileIDs []int64) error {
	states, err := ComputeWikiQueueStates(ctx, db, eid, fileIDs)
	if err != nil {
		return err
	}
	if err := ApplyWikiQueueStates(ctx, db, eid, states); err != nil {
		return err
	}
	// 状态列变了，统计缓存（30 秒）必须同时失效，否则列表按新状态查、统计还返回旧数字。
	invalidateWikiQueueStats(eid)
	return nil
}

// wikiQueueStatsInvalidator 由 service 层注册：统计缓存放在 Redis，model 层不能直接依赖 common。
var wikiQueueStatsInvalidator func(eid int64)

// SetWikiQueueStatsInvalidator 注册文档队列统计缓存失效回调，main.go 调用。
func SetWikiQueueStatsInvalidator(invalidator func(eid int64)) {
	wikiQueueStatsInvalidator = invalidator
}

func invalidateWikiQueueStats(eid int64) {
	if eid <= 0 || wikiQueueStatsInvalidator == nil {
		return
	}
	wikiQueueStatsInvalidator(eid)
}

// ApplyWikiQueueStates 把已算好的队列状态写入 files 表（供回填命令复用，避免重复计算）。
func ApplyWikiQueueStates(ctx context.Context, db *gorm.DB, eid int64, states map[int64]WikiQueueState) error {
	if len(states) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(states))
	for id := range states {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, id := range ids {
			state := states[id]
			if err := tx.Table("files").
				Where("eid = ? AND id = ?", eid, id).
				Updates(map[string]interface{}{
					"wiki_queue_status":       state.Status,
					"wiki_queue_updated_time": state.UpdatedTime,
				}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// RefreshWikiQueueStateForFile 重算单个文档的队列状态。
func RefreshWikiQueueStateForFile(ctx context.Context, db *gorm.DB, eid int64, fileID int64) error {
	return RefreshWikiQueueState(ctx, db, eid, []int64{fileID})
}

// RefreshWikiQueueStateForPage 重算来源该页面的所有文档的队列状态。
func RefreshWikiQueueStateForPage(ctx context.Context, db *gorm.DB, eid int64, pageID int64) error {
	if db == nil || eid <= 0 || pageID <= 0 {
		return nil
	}
	var fileIDs []int64
	if err := db.WithContext(ctx).Table("wiki_page_sources").
		Where("eid = ? AND page_id = ?", eid, pageID).
		Distinct("source_file_id").
		Pluck("source_file_id", &fileIDs).Error; err != nil {
		return err
	}
	if len(fileIDs) == 0 {
		return nil
	}
	return RefreshWikiQueueState(ctx, db, eid, fileIDs)
}

// RefreshWikiQueueStateForJob 按任务类型重算受影响文档的队列状态。
// wiki_page_generation 的 related_id 是文件 ID；wiki_page_vectorization 的 related_id 是页面 ID，
// 需要经 wiki_page_sources 反查来源文档。其它任务类型直接忽略。
func RefreshWikiQueueStateForJob(ctx context.Context, db *gorm.DB, job *RagJob) error {
	if db == nil || job == nil || job.Eid <= 0 || job.RelatedId <= 0 {
		return nil
	}
	switch strings.TrimSpace(job.Type) {
	case WikiPageGenerationJobType:
		return RefreshWikiQueueStateForFile(ctx, db, job.Eid, job.RelatedId)
	case WikiPageVectorizationJobType:
		return RefreshWikiQueueStateForPage(ctx, db, job.Eid, job.RelatedId)
	default:
		return nil
	}
}

// RefreshWikiQueueStateForJobBestEffort 失败只记日志，不阻断任务状态写入主流程。
func RefreshWikiQueueStateForJobBestEffort(ctx context.Context, db *gorm.DB, job *RagJob) {
	if err := RefreshWikiQueueStateForJob(ctx, db, job); err != nil {
		logger.SysWarnf("【Wiki文档队列】任务%d队列状态重算失败：%v", job.JobID, err)
	}
}

// RefreshWikiQueueStateForFileBestEffort 失败只记日志，不阻断任务状态写入主流程。
func RefreshWikiQueueStateForFileBestEffort(ctx context.Context, db *gorm.DB, eid int64, fileID int64) {
	if err := RefreshWikiQueueStateForFile(ctx, db, eid, fileID); err != nil {
		logger.SysWarnf("【Wiki文档队列】文档%d队列状态重算失败：%v", fileID, err)
	}
}

// RefreshWikiQueueStateForLibrary 重算单个知识库下所有文档的队列状态。
func RefreshWikiQueueStateForLibrary(ctx context.Context, db *gorm.DB, eid int64, libraryID int64) error {
	if db == nil || eid <= 0 || libraryID <= 0 {
		return nil
	}
	var fileIDs []int64
	if err := db.WithContext(ctx).Table("files").
		Where("eid = ? AND library_id = ?", eid, libraryID).
		Pluck("id", &fileIDs).Error; err != nil {
		return err
	}
	return RefreshWikiQueueState(ctx, db, eid, fileIDs)
}
