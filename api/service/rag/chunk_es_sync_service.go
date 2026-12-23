package rag

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/elasticsearch"
	"gorm.io/gorm"
)

// RAGChunkIndexWriter is independently testable; a production implementation
// uses the independent ES RAG chunk index, never the existing files index.
type RAGChunkIndexWriter interface {
	ListFileChunkIDs(context.Context, int64, int64) ([]int64, error)
	BulkUpsert(context.Context, []elasticsearch.RAGChunkDocument) error
	BulkDelete(context.Context, int64, []int64) error
}

// A cheap snapshot watermark detects concurrent changes during bulk indexing.
// Search separately validates each ES hit against the current retrieval-chunk content hash.
type ragFileSyncWatermark struct {
	FileUpdated      int64
	LibraryID        int64
	FileDeleted      bool
	RetrievalCount   int64
	RetrievalUpdated int64
	DocumentCount    int64
	DocumentUpdated  int64
}

func loadRAGFileSyncWatermark(ctx context.Context, db *gorm.DB, eid, fileID int64) (ragFileSyncWatermark, error) {
	var w ragFileSyncWatermark
	var f model.File
	err := db.WithContext(ctx).Select("library_id,is_deleted,updated_time").Where("eid=? AND id=?", eid, fileID).Take(&f).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return w, err
	}
	if err == nil {
		w.LibraryID = f.LibraryID
		w.FileDeleted = f.IsDeleted
		w.FileUpdated = f.UpdatedTime
	}
	var r struct {
		Count   int64 `gorm:"column:count"`
		Updated int64 `gorm:"column:updated"`
	}
	if err := db.WithContext(ctx).Model(&model.RetrievalChunk{}).Select("COUNT(*) AS count,COALESCE(MAX(updated_time),0) AS updated").Where("eid=? AND file_id=?", eid, fileID).Scan(&r).Error; err != nil {
		return w, err
	}
	w.RetrievalCount = r.Count
	w.RetrievalUpdated = r.Updated
	r = struct {
		Count   int64 `gorm:"column:count"`
		Updated int64 `gorm:"column:updated"`
	}{}
	if err := db.WithContext(ctx).Model(&model.DocumentChunk{}).Select("COUNT(*) AS count,COALESCE(MAX(updated_time),0) AS updated").Where("eid=? AND file_id=?", eid, fileID).Scan(&r).Error; err != nil {
		return w, err
	}
	w.DocumentCount = r.Count
	w.DocumentUpdated = r.Updated
	return w, nil
}

// ReconcileFileRAGChunks makes the ES side reflect committed database state.
// Call only after a successful transaction. Cross-process serialization and
// durable retries belong to the job dispatcher, not this primitive.
func ReconcileFileRAGChunks(ctx context.Context, db *gorm.DB, index RAGChunkIndexWriter, eid, fileID int64) error {
	if db == nil || index == nil || eid <= 0 || fileID <= 0 {
		return fmt.Errorf("无效的 ES 分片对账参数")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	initial, err := loadRAGFileSyncWatermark(ctx, db, eid, fileID)
	if err != nil {
		return err
	}
	existing, err := index.ListFileChunkIDs(ctx, eid, fileID)
	if err != nil {
		return fmt.Errorf("读取 ES 分片索引失败: %w", err)
	}
	var file model.File
	fileErr := db.WithContext(ctx).Where("eid = ? AND id = ?", eid, fileID).Take(&file).Error
	if fileErr != nil && !errors.Is(fileErr, gorm.ErrRecordNotFound) {
		return fileErr
	}
	active := fileErr == nil && !file.IsDeleted && file.Type == model.FILE_TYPE_FILE
	if active {
		var library model.Library
		err := db.WithContext(ctx).Where("eid = ? AND id = ?", eid, file.LibraryID).Take(&library).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			active = false
		} else if err != nil {
			return err
		}
		if active {
			// Match current files index policy. A personal-library decision is
			// required before it can be enabled by a separate tenant rollout.
			active = !library.IsPersonalLibrary()
		}
	}
	desired := make([]elasticsearch.RAGChunkDocument, 0)
	seen := make(map[int64]struct{})
	if active {
		var chunks []model.RetrievalChunk
		query := db.WithContext(ctx).Model(&model.RetrievalChunk{}).
			Joins("JOIN document_chunks AS dc ON dc.id = retrieval_chunks.knowledge_chunk_id AND dc.eid = retrieval_chunks.eid AND dc.file_id = retrieval_chunks.file_id").
			Where("retrieval_chunks.eid = ? AND retrieval_chunks.file_id = ? AND retrieval_chunks.library_id = ? AND retrieval_chunks.status = ? AND dc.status = ?", eid, fileID, file.LibraryID, "enabled", "enabled").
			Select("retrieval_chunks.*").Order("retrieval_chunks.id asc").Limit(100001)
		if err := query.Find(&chunks).Error; err != nil {
			return err
		}
		if len(chunks) > 100000 {
			return fmt.Errorf("单文件检索分片超过安全上限，拒绝不完整同步")
		}
		for _, chunk := range chunks {
			if chunk.KnowledgeChunkID <= 0 {
				continue
			}
			seen[chunk.ID] = struct{}{}
			desired = append(desired, elasticsearch.RAGChunkDocument{
				Eid: eid, FileID: fileID, LibraryID: chunk.LibraryID,
				RetrievalChunkID: chunk.ID, KnowledgeChunkID: chunk.KnowledgeChunkID,
				Content: chunk.Content, ChunkType: chunk.ChunkType,
				Status: "enabled", KnowledgeChunkStatus: "enabled",
				SearchKeywords: chunk.SearchKeywords, SearchWeight: chunk.SearchWeight,
				ContentHash: chunk.GenerateContentHash(),
				FileName:    model.ExtractSimpleFileName(file.Path),
			})
		}
	}
	stale := make([]int64, 0)
	for _, id := range existing {
		if _, ok := seen[id]; !ok {
			stale = append(stale, id)
		}
	}
	// Security first: remove stale rows before adding replacements.
	for i := 0; i < len(stale); i += 500 {
		end := i + 500
		if end > len(stale) {
			end = len(stale)
		}
		if err := index.BulkDelete(ctx, eid, stale[i:end]); err != nil {
			return fmt.Errorf("删除 ES 旧分片失败: %w", err)
		}
	}
	for i := 0; i < len(desired); i += 300 {
		end := i + 300
		if end > len(desired) {
			end = len(desired)
		}
		if err := index.BulkUpsert(ctx, desired[i:end]); err != nil {
			return fmt.Errorf("写入 ES 分片失败: %w", err)
		}
	}
	current, err := loadRAGFileSyncWatermark(ctx, db, eid, fileID)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(initial, current) {
		return fmt.Errorf("RAG 分片 ES 同步期间文件源发生变化，需要按最新状态重试: eid=%d file_id=%d", eid, fileID)
	}
	return nil
}
