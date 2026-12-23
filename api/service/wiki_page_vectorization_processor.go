package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/rag"
	"github.com/53AI/53AIHub/service/vectorstore"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const wikiVectorCollectionPrefix = "wiki_eid_"
const wikiEmbeddingBatchSize = 10

// WikiPageVectorizationProcessorImpl 将一个已发布版本切分、向量化并写入企业级 Wiki 集合。
// Wiki 不复用 RetrievalChunk，页面版本和 Chunk 生命周期由 wiki_page_chunks 独立管理。
type WikiPageVectorizationProcessorImpl struct {
	db        *gorm.DB
	chunker   *WikiPageChunker
	embedding *rag.EmbeddingService
	vectorDB  vectorstore.VectorStore
}

func NewWikiPageVectorizationProcessor(db *gorm.DB) WikiPageVectorizationProcessor {
	store, err := vectorstore.GetGlobalVectorStore()
	if err != nil {
		logger.SysLogf("【Wiki生成】 获取向量库失败: %v", err)
	}
	return &WikiPageVectorizationProcessorImpl{
		db:        db,
		chunker:   NewWikiPageChunker(),
		embedding: rag.NewEmbeddingService(db),
		vectorDB:  store,
	}
}

func (s *WikiPageVectorizationProcessorImpl) Process(ctx context.Context, eid, pageID, versionID int64, force bool) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("wiki vectorization database is nil")
	}
	if eid <= 0 || pageID <= 0 || versionID <= 0 {
		return fmt.Errorf("eid, page_id and version_id are required")
	}

	var page model.WikiPage
	if err := s.db.WithContext(ctx).Where("eid = ? AND id = ?", eid, pageID).First(&page).Error; err != nil {
		return err
	}
	var version model.WikiPageVersion
	if err := s.db.WithContext(ctx).Where("eid = ? AND page_id = ? AND id = ?", eid, pageID, versionID).First(&version).Error; err != nil {
		return err
	}
	if !version.IsPublished {
		return fmt.Errorf("wiki page version is not published")
	}

	chunks, err := s.chunker.Chunk(WikiPageChunkInput{
		PageID:    page.ID,
		VersionID: version.ID,
		Title:     version.Title,
		Summary:   page.Summary,
		Body:      version.Body,
	})
	if err != nil {
		return err
	}
	if len(chunks) == 0 {
		if page.PageType != model.WikiPageTypeSummary && !isSummarySlug(page.Slug) {
			return fmt.Errorf("wiki page has no content to vectorize")
		}
		if _, err := s.replaceChunks(ctx, eid, page.ID, version.ID, nil, true); err != nil {
			return fmt.Errorf("clear empty wiki summary chunks: %w", err)
		}
		if err := s.deactivatePreviousVersions(ctx, eid, page.ID, version.ID); err != nil {
			return fmt.Errorf("deactivate previous wiki summary vectors: %w", err)
		}
		logger.Infof(ctx, "【Wiki向量化】摘要页无可索引内容，跳过向量化并清理旧版本: eid=%d page_id=%d version_id=%d", eid, page.ID, version.ID)
		return nil
	}

	reused, err := s.replaceChunks(ctx, eid, page.ID, version.ID, chunks, force)
	if err != nil {
		return err
	}
	if reused {
		return nil
	}
	if err := s.embedChunks(ctx, eid, page, version, chunks); err != nil {
		return err
	}
	return s.deactivatePreviousVersions(ctx, eid, page.ID, version.ID)
}

func (s *WikiPageVectorizationProcessorImpl) replaceChunks(ctx context.Context, eid, pageID, versionID int64, chunks []WikiPageChunk, force bool) (bool, error) {
	var old []model.WikiPageChunk
	if err := s.db.WithContext(ctx).Where("eid = ? AND wiki_page_id = ? AND wiki_page_version_id = ?", eid, pageID, versionID).Find(&old).Error; err != nil {
		return false, err
	}
	if !force && len(old) > 0 {
		allSucceeded := true
		for _, item := range old {
			if item.EmbeddingStatus != model.WikiPageChunkEmbeddingStatusSucceeded || item.IndexStatus != model.WikiPageChunkIndexStatusActive {
				allSucceeded = false
				break
			}
		}
		if allSucceeded {
			return true, nil
		}
	}

	// 向量删除失败时保留 chunk 行，确保重试仍能拿到 vector_id。
	ids := make([]interface{}, 0, len(old))
	for _, item := range old {
		if item.VectorID != "" {
			ids = append(ids, item.VectorID)
		}
	}
	if len(ids) > 0 {
		if s.vectorDB == nil {
			return false, fmt.Errorf("wiki vector store is unavailable; cannot replace existing vectors")
		}
		if err := s.vectorDB.Delete(ctx, WikiVectorCollectionName(eid), ids); err != nil && !vectorstore.IsNotFoundError(err) {
			return false, fmt.Errorf("delete old wiki vectors: %w", err)
		}
	}

	oldIDs := make([]int64, 0, len(old))
	for _, item := range old {
		oldIDs = append(oldIDs, item.ID)
	}
	replace := func(tx *gorm.DB) error {
		// 新版本不做空范围删除，避免 MySQL REPEATABLE READ 下的间隙锁。
		if len(oldIDs) > 0 {
			if err := tx.Where("eid = ? AND id IN ?", eid, oldIDs).Delete(&model.WikiPageChunk{}).Error; err != nil {
				return err
			}
		}
		rows := make([]model.WikiPageChunk, 0, len(chunks))
		for _, item := range chunks {
			rows = append(rows, model.WikiPageChunk{
				Eid: eid, WikiPageID: pageID, WikiPageVersionID: versionID,
				ChunkID: item.ChunkID, ParentSectionID: item.ParentSectionID,
				ChunkType: item.ChunkType, ChunkIndex: item.ChunkIndex,
				HeadingPath: item.HeadingPath, OriginalStart: item.OriginalStart,
				OriginalEnd: item.OriginalEnd, Content: item.Content,
				ContentHash: item.ContentHash, TokenCount: item.TokenCount,
				Oversized: item.Oversized, EmbeddingStatus: model.WikiPageChunkEmbeddingStatusPending,
				IndexStatus: model.WikiPageChunkIndexStatusPending,
			})
		}
		if len(rows) == 0 {
			return nil
		}
		// chunk_id 冲突（多为同版本并发写入）时幂等跳过，不再抛唯一约束错误拖垮整个 job。
		result := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "chunk_id"}},
			DoNothing: true,
		}).Create(&rows)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected < int64(len(rows)) {
			ids := make([]string, 0, len(rows))
			for _, row := range rows {
				ids = append(ids, row.ChunkID)
			}
			logger.Warnf(ctx, "【Wiki向量化】页面%d版本%d的分块写入发生 chunk_id 冲突，已跳过重复项（写入%d/%d）：chunk_id=%s",
				pageID, versionID, result.RowsAffected, len(rows), strings.Join(ids, ","))
		}
		return nil
	}
	for attempt := 0; ; attempt++ {
		err := s.db.WithContext(ctx).Transaction(replace)
		if err == nil || attempt >= 2 || !isWikiChunkTransactionRetryable(err) {
			return false, err
		}
		delay := time.Duration(50*(1<<attempt)+rand.Intn(50)) * time.Millisecond
		logger.Warnf(ctx, "【Wiki向量化】页面%d版本%d的分块替换事务：并发冲突已回滚，准备第%d次重试（等待%s）", pageID, versionID, attempt+1, delay)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, ctx.Err()
		case <-timer.C:
		}
	}
}

func isWikiChunkTransactionRetryable(err error) bool {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1213
	}
	var sqlState interface{ SQLState() string }
	return errors.As(err, &sqlState) && (sqlState.SQLState() == "40P01" || sqlState.SQLState() == "40001")
}

func (s *WikiPageVectorizationProcessorImpl) deactivatePreviousVersions(ctx context.Context, eid, pageID, versionID int64) error {
	var old []model.WikiPageChunk
	if err := s.db.WithContext(ctx).
		Where("eid = ? AND wiki_page_id = ? AND wiki_page_version_id <> ? AND index_status = ?", eid, pageID, versionID, model.WikiPageChunkIndexStatusActive).
		Find(&old).Error; err != nil {
		return err
	}
	if len(old) == 0 {
		return nil
	}
	// 先删除向量，再更新 DB 状态；删除失败时保留 active 记录供后续重试。
	ids := make([]interface{}, 0, len(old))
	for _, item := range old {
		if item.VectorID != "" {
			ids = append(ids, item.VectorID)
		}
	}
	if len(ids) > 0 {
		if s.vectorDB == nil {
			return fmt.Errorf("wiki vector store is unavailable; cannot deactivate previous vectors")
		}
		if err := s.vectorDB.Delete(ctx, WikiVectorCollectionName(eid), ids); err != nil && !vectorstore.IsNotFoundError(err) {
			return fmt.Errorf("delete previous wiki version vectors: %w", err)
		}
	}
	if err := s.db.WithContext(ctx).Model(&model.WikiPageChunk{}).
		Where("eid = ? AND wiki_page_id = ? AND wiki_page_version_id <> ?", eid, pageID, versionID).
		Update("index_status", model.WikiPageChunkIndexStatusInactive).Error; err != nil {
		return err
	}
	logger.Infof(ctx, "【Wiki生成】 旧版本下线: eid=%d page_id=%d version_id=%d old_chunk_count=%d", eid, pageID, versionID, len(old))
	return nil
}

func (s *WikiPageVectorizationProcessorImpl) embedChunks(ctx context.Context, eid int64, page model.WikiPage, version model.WikiPageVersion, chunks []WikiPageChunk) error {
	if s.embedding == nil || s.vectorDB == nil {
		return fmt.Errorf("wiki vectorization embedding or vector store is unavailable")
	}
	// Wiki 向量集合按企业统一维护，必须使用企业级 embedding 配置，不能按知识库配置产生不同维度的向量。
	config, err := rag.NewChunkConfigService(s.db).GetEnterpriseEmbeddingConfig(eid)
	if err != nil {
		return fmt.Errorf("get embedding config: %w", err)
	}
	if config.EmbeddingChannelID == nil || *config.EmbeddingChannelID <= 0 {
		return fmt.Errorf("embedding channel is not configured")
	}
	channel, err := model.GetChannelByID(*config.EmbeddingChannelID)
	if err != nil {
		return fmt.Errorf("get embedding channel: %w", err)
	}
	modelName := ""
	if config.EmbeddingModelName != nil {
		modelName = strings.TrimSpace(*config.EmbeddingModelName)
	}
	collection := WikiVectorCollectionName(eid)
	metric := vectorstore.LoadFromEnv().DistanceMetric
	eligible := make([]wikiEmbedChunkRow, 0, len(chunks))
	oversizedCount := 0
	for _, item := range chunks {
		var row model.WikiPageChunk
		if err := s.db.WithContext(ctx).Where("eid = ? AND chunk_id = ?", eid, item.ChunkID).First(&row).Error; err != nil {
			return err
		}
		if item.Oversized {
			oversizedCount++
			if err := s.db.WithContext(ctx).Model(&row).Updates(map[string]interface{}{
				"embedding_status": model.WikiPageChunkEmbeddingStatusFailed,
				"index_status":     model.WikiPageChunkIndexStatusOversized,
				"error_message":    "chunk exceeds the configured vectorization window",
			}).Error; err != nil {
				return err
			}
			logger.Warnf(ctx, "【Wiki生成】 跳过超长特殊 Chunk: eid=%d page_id=%d chunk_id=%s token_count=%d", eid, page.ID, item.ChunkID, item.TokenCount)
			continue
		}
		eligible = append(eligible, wikiEmbedChunkRow{item: item, row: row})
	}
	if len(eligible) == 0 {
		// 全是超长块也不再让整个 job 失败：chunker 已按窗口切分，走到这里只可能是历史遗留的 oversized 行。
		logger.Warnf(ctx, "【Wiki生成】 本次仅剩历史超长 Chunk，已跳过: eid=%d page_id=%d version_id=%d count=%d", eid, page.ID, version.ID, oversizedCount)
		return nil
	}
	for _, item := range eligible {
		if err := s.db.WithContext(ctx).Model(&item.row).Updates(map[string]interface{}{
			"embedding_status": model.WikiPageChunkEmbeddingStatusProcessing,
			"index_status":     model.WikiPageChunkIndexStatusPending,
			"error_message":    "",
		}).Error; err != nil {
			return err
		}
	}
	vectorDimension := 0
	collectionReady := false
	for _, batch := range splitWikiEmbeddingBatches(eligible) {
		batchContents := make([]string, 0, len(batch))
		for _, item := range batch {
			batchContents = append(batchContents, item.item.Content)
		}
		vector64, err := s.embedding.CallEmbeddingAPIBatchWithModel(batchContents, channel, modelName, rag.NewEmptyEmbeddingContext())
		if err != nil {
			s.markChunksFailed(ctx, eid, page.ID, eligible, err)
			return fmt.Errorf("embed wiki chunks: %w", err)
		}
		if len(vector64) != len(batch) {
			return fmt.Errorf("embed wiki chunks returned %d vectors, want %d", len(vector64), len(batch))
		}
		vectorRecords := make([]vectorstore.VectorRecord, 0, len(batch))
		for i, item := range batch {
			vector32 := make([]float32, len(vector64[i]))
			for j, value := range vector64[i] {
				vector32[j] = float32(value)
			}
			if vectorDimension == 0 {
				vectorDimension = len(vector32)
			}
			metadata := map[string]interface{}{
				"source_type": "wiki", "eid": eid, "space_id": page.SpaceID,
				"library_id": page.LibraryID, "wiki_page_id": page.ID,
				"wiki_page_version_id": version.ID, "chunk_id": item.item.ChunkID,
				"parent_section_id": item.item.ParentSectionID, "chunk_type": item.item.ChunkType,
				"heading_path": item.item.HeadingPath, "title": version.Title, "content": item.item.Content,
				"content_hash": item.item.ContentHash, "original_start": item.item.OriginalStart, "original_end": item.item.OriginalEnd,
				"status": model.WikiPageChunkIndexStatusActive,
			}
			vectorRecords = append(vectorRecords, vectorstore.VectorRecord{ID: wikiPageVectorID(item.item.ChunkID), Vector: vector32, Metadata: metadata})
		}
		if !collectionReady {
			if err := ensureWikiVectorCollection(ctx, s.vectorDB, collection, vectorDimension, metric); err != nil {
				s.markChunksFailed(ctx, eid, page.ID, eligible, err)
				return err
			}
			collectionReady = true
		}
		if err := s.vectorDB.BatchInsert(ctx, collection, vectorRecords); err != nil {
			s.markChunksFailed(ctx, eid, page.ID, eligible, err)
			return fmt.Errorf("index wiki chunks: %w", err)
		}
		for i, item := range batch {
			if err := s.db.WithContext(ctx).Model(&item.row).Updates(map[string]interface{}{
				"embedding_status": model.WikiPageChunkEmbeddingStatusSucceeded,
				"vector_id":        wikiPageVectorID(item.item.ChunkID), "embedding_model": modelName,
				"embedding_dimension": len(vector64[i]), "index_status": model.WikiPageChunkIndexStatusActive,
				"error_message": "",
			}).Error; err != nil {
				return err
			}
		}
	}
	logger.Infof(ctx, "【Wiki生成】 批量 Chunk 完成: eid=%d page_id=%d version_id=%d count=%d dimension=%d", eid, page.ID, version.ID, len(eligible), vectorDimension)
	if oversizedCount > 0 {
		// chunker 已按窗口切分，新增数据不会再产生 oversized；这里只可能是历史遗留行，记告警不再拖垮整个 job。
		logger.Warnf(ctx, "【Wiki生成】 跳过 %d 个历史超长 Chunk（未纳入向量化）: eid=%d page_id=%d version_id=%d", oversizedCount, eid, page.ID, version.ID)
	}
	return nil
}

func splitWikiEmbeddingBatches[T any](items []T) [][]T {
	if len(items) == 0 {
		return nil
	}
	batches := make([][]T, 0, (len(items)+wikiEmbeddingBatchSize-1)/wikiEmbeddingBatchSize)
	for start := 0; start < len(items); start += wikiEmbeddingBatchSize {
		end := start + wikiEmbeddingBatchSize
		if end > len(items) {
			end = len(items)
		}
		batches = append(batches, items[start:end])
	}
	return batches
}

// wikiEmbedChunkRow 是待向量化分片的行数据快照，失败时直接复用 EID/页面 ID，无需再次反查。
type wikiEmbedChunkRow struct {
	item WikiPageChunk
	row  model.WikiPageChunk
}

// markChunksFailed 整批标记分片失败，并按页重算一次文档队列状态。
// 队列状态是页级的，不能每片都算一遍，否则一个页面的失败会触发 N 次全量重算。
func (s *WikiPageVectorizationProcessorImpl) markChunksFailed(ctx context.Context, eid, pageID int64, rows []wikiEmbedChunkRow, cause error) {
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.row.ID)
	}
	if len(ids) > 0 {
		if err := s.db.WithContext(ctx).Model(&model.WikiPageChunk{}).Where("eid = ? AND id IN ?", eid, ids).Updates(map[string]interface{}{
			"embedding_status": model.WikiPageChunkEmbeddingStatusFailed,
			"index_status":     model.WikiPageChunkIndexStatusFailed,
			"error_message":    cause.Error(),
		}).Error; err != nil {
			logger.SysWarnf("【Wiki文档队列】页面%d分片失败状态写入失败：%v", pageID, err)
		}
	}
	// 文档队列列表与统计都读 files.wiki_queue_status，分片失败必须立刻重算来源文档状态，
	// 否则任务显示成功、分片却失败，列表要等下一次任务事件才会纠正。
	if err := model.RefreshWikiQueueStateForPage(ctx, s.db, eid, pageID); err != nil {
		logger.SysWarnf("【Wiki文档队列】页面%d队列状态重算失败：%v", pageID, err)
	}
}

func WikiVectorCollectionName(eid int64) string {
	return fmt.Sprintf("%s%d", wikiVectorCollectionPrefix, eid)
}

// wikiPageVectorID converts the internal chunk hash into a deterministic UUID.
// Qdrant accepts integer IDs or UUID strings; the 24-character chunk hash is
// neither, so passing it through directly makes every batch insert fail.
func wikiPageVectorID(chunkID string) string {
	sum := sha256.Sum256([]byte("wiki-vector:" + chunkID))
	b := sum[:]
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(b)
	return fmt.Sprintf("%s-%s-%s-%s-%s", encoded[0:8], encoded[8:12], encoded[12:16], encoded[16:20], encoded[20:32])
}

func ensureWikiVectorCollection(ctx context.Context, store vectorstore.VectorStore, collection string, dimension int, metric string) error {
	if dimension <= 0 {
		return fmt.Errorf("embedding dimension is invalid")
	}
	if err := store.CreateCollection(ctx, vectorstore.CollectionConfig{Name: collection, Dimension: dimension, Metric: metric}); err != nil {
		if !vectorstore.IsExistsError(err) {
			return fmt.Errorf("create wiki vector collection: %w", err)
		}
		info, infoErr := store.GetCollectionInfo(ctx, collection)
		if infoErr != nil {
			return fmt.Errorf("read wiki vector collection: %w", infoErr)
		}
		if info != nil && info.Dimension > 0 && info.Dimension != dimension {
			return fmt.Errorf("wiki vector collection dimension mismatch: collection=%d embedding=%d", info.Dimension, dimension)
		}
	}
	return nil
}
