package service

import (
	"context"
	"fmt"

	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/elasticsearch"
	"github.com/53AI/53AIHub/service/rag"
	"gorm.io/gorm"
)

// ListRAGChunkESBackfillFileIDs is a deterministic, bounded database cursor.
// Include deleted files so an old ES hit can be removed on reconciliation.
// This is a staging administration primitive; it never runs at service startup.
func ListRAGChunkESBackfillFileIDs(ctx context.Context, db *gorm.DB, eid, afterFileID int64, limit int) ([]int64, error) {
	if db == nil || eid <= 0 || afterFileID < 0 {
		return nil, fmt.Errorf("ES 回填请求参数无效")
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	var ids []int64
	err := db.WithContext(ctx).Model(&model.File{}).Where("eid=? AND id>? AND type=?", eid, afterFileID, model.FILE_TYPE_FILE).Order("id asc").Limit(limit).Pluck("id", &ids).Error
	return ids, err
}

// EnqueueRAGChunkESBackfillPage requires an existing, explicitly validated ES
// index and an allowed enterprise. It enqueues one bounded page of file
// reconciles and returns a cursor; it never re-parses documents or embeds them.
func EnqueueRAGChunkESBackfillPage(ctx context.Context, eid, afterFileID int64, limit int) (nextFileID int64, queued int, err error) {
	nextFileID = afterFileID
	if !RAGChunkESWriteAllowed(eid) {
		return nextFileID, 0, fmt.Errorf("ES RAG 分片索引写入未授权")
	}
	if err = elasticsearch.NewRAGChunkIndexService(elasticsearch.GetGlobalClient()).VerifyIndexReady(ctx); err != nil {
		return
	}
	ids, e := ListRAGChunkESBackfillFileIDs(ctx, model.DB, eid, afterFileID, limit)
	if e != nil {
		err = e
		return
	}
	for _, id := range ids {
		if e = EnqueueRAGChunkESReconcile(ctx, eid, id, "backfill"); e != nil {
			err = e
			return
		}
		nextFileID = id
		queued++
	}
	return
}

// ListRAGChunkESLibraryBackfillFileIDs returns up to limit+1 scoped file IDs.
// The extra item is only a has_more probe; deleted files are deliberately kept
// so reconciliation can remove stale ES entries.
func ListRAGChunkESLibraryBackfillFileIDs(ctx context.Context, db *gorm.DB, eid, libraryID, afterFileID int64, limit int) ([]int64, error) {
	if db == nil || eid <= 0 || libraryID <= 0 || afterFileID < 0 || limit < 1 || limit > 100 {
		return nil, fmt.Errorf("ES 知识库回填参数无效")
	}
	var ids []int64
	err := db.WithContext(ctx).Model(&model.File{}).
		Where("eid=? AND library_id=? AND id>? AND type=?", eid, libraryID, afterFileID, model.FILE_TYPE_FILE).
		Order("id asc").Limit(limit+1).Pluck("id", &ids).Error
	return ids, err
}

type RAGChunkESBackfillPage struct {
	EID             int64 `json:"eid"`
	LibraryID       int64 `json:"library_id"`
	NextAfterFileID int64 `json:"next_after_file_id"`
	MatchedCount    int   `json:"matched_count"`
	SubmittedCount  int   `json:"submitted_count"`
	HasMore         bool  `json:"has_more"`
	DryRun          bool  `json:"dry_run"`
}

type RAGChunkESRunBackfillPage struct {
	EID             int64 `json:"eid"`
	LibraryID       int64 `json:"library_id"`
	NextAfterFileID int64 `json:"next_after_file_id"`
	MatchedCount    int   `json:"matched_count"`
	ProcessedCount  int   `json:"processed_count"`
	HasMore         bool  `json:"has_more"`
	DryRun          bool  `json:"dry_run"`
}

// ReconcileRAGChunkESLibraryBackfillPage synchronously reconciles one bounded
// page. Unlike the administrator API, this migration path never creates RAG jobs.
func ReconcileRAGChunkESLibraryBackfillPage(ctx context.Context, eid, libraryID, afterFileID int64, limit int, dryRun bool) (RAGChunkESRunBackfillPage, error) {
	page := RAGChunkESRunBackfillPage{EID: eid, LibraryID: libraryID, NextAfterFileID: afterFileID, DryRun: dryRun}
	if model.DB == nil {
		return page, fmt.Errorf("数据库未初始化")
	}
	if eid <= 0 || libraryID <= 0 || afterFileID < 0 || limit < 1 || limit > 100 {
		return page, fmt.Errorf("ES 知识库回填参数无效")
	}
	var library model.Library
	if err := model.DB.WithContext(ctx).Where("eid=? AND id=?", eid, libraryID).Take(&library).Error; err != nil {
		return page, fmt.Errorf("知识库不存在或企业不匹配: %w", err)
	}
	if library.IsPersonalLibrary() {
		return page, fmt.Errorf("当前分片 ES 索引暂不支持个人知识库")
	}
	if !dryRun && !RAGChunkESWriteAllowed(eid) {
		return page, fmt.Errorf("企业 ES 分片写入开关未启用")
	}
	ids, err := ListRAGChunkESLibraryBackfillFileIDs(ctx, model.DB, eid, libraryID, afterFileID, limit)
	if err != nil {
		return page, err
	}
	if len(ids) > limit {
		page.HasMore = true
		ids = ids[:limit]
	}
	page.MatchedCount = len(ids)
	if len(ids) == 0 || dryRun {
		if len(ids) > 0 {
			page.NextAfterFileID = ids[len(ids)-1]
		}
		return page, nil
	}

	index := elasticsearch.NewRAGChunkIndexService(elasticsearch.GetGlobalClient())
	if err := index.CreateIndexIfMissing(ctx); err != nil {
		return page, fmt.Errorf("ES 分片索引未准备好: %w", err)
	}
	for _, fileID := range ids {
		if err := rag.ReconcileFileRAGChunks(ctx, model.DB, index, eid, fileID); err != nil {
			return page, fmt.Errorf("企业%d 文件%d ES 分片对账失败: %w", eid, fileID, err)
		}
		page.NextAfterFileID = fileID
		page.ProcessedCount++
	}
	return page, nil
}

// EnqueueRAGChunkESLibraryBackfillPage enqueues ONE bounded page. It is
// explicitly driven by an authenticated administrator, not an automatic scan.
// It idempotently ensures the versioned index and both aliases exist first, so
// a fresh environment can backfill without a manual ES bootstrap step.
func EnqueueRAGChunkESLibraryBackfillPage(ctx context.Context, eid, libraryID, afterFileID int64, limit int, dryRun bool) (RAGChunkESBackfillPage, error) {
	page := RAGChunkESBackfillPage{EID: eid, LibraryID: libraryID, NextAfterFileID: afterFileID, DryRun: dryRun}
	if model.DB == nil {
		return page, fmt.Errorf("数据库未初始化")
	}
	if eid <= 0 || libraryID <= 0 || afterFileID < 0 || limit < 1 || limit > 100 {
		return page, fmt.Errorf("ES 知识库回填参数无效")
	}
	var library model.Library
	if err := model.DB.WithContext(ctx).Where("eid=? AND id=?", eid, libraryID).Take(&library).Error; err != nil {
		return page, fmt.Errorf("知识库不存在或企业不匹配: %w", err)
	}
	if library.IsPersonalLibrary() {
		return page, fmt.Errorf("当前分片 ES 索引暂不支持个人知识库")
	}
	if !dryRun {
		if !RAGChunkESWriteAllowed(eid) {
			return page, fmt.Errorf("企业 ES 分片写入开关未启用")
		}
		if err := elasticsearch.NewRAGChunkIndexService(elasticsearch.GetGlobalClient()).CreateIndexIfMissing(ctx); err != nil {
			return page, fmt.Errorf("ES 分片索引未准备好: %w", err)
		}
	}
	ids, err := ListRAGChunkESLibraryBackfillFileIDs(ctx, model.DB, eid, libraryID, afterFileID, limit)
	if err != nil {
		return page, err
	}
	if len(ids) > limit {
		page.HasMore = true
		ids = ids[:limit]
	}
	page.MatchedCount = len(ids)
	if dryRun {
		if len(ids) > 0 {
			page.NextAfterFileID = ids[len(ids)-1]
		}
		return page, nil
	}
	for _, id := range ids {
		if err := EnqueueRAGChunkESReconcile(ctx, eid, id, "library_backfill"); err != nil {
			return page, err
		}
		page.NextAfterFileID = id
		page.SubmittedCount++
	}
	return page, nil
}
