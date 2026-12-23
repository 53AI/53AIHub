package rag

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/elasticsearch"
)

// RAGChunkESReadEnabled does not enable all tenants when the allowlist is empty.
func RAGChunkESReadEnabled(eid int64) bool {
	if eid <= 0 || !strings.EqualFold(strings.TrimSpace(os.Getenv("RAG_CHUNK_ES_SEARCH_ENABLED")), "true") {
		return false
	}
	allowlist := strings.TrimSpace(os.Getenv("RAG_CHUNK_ES_SEARCH_EIDS"))
	if allowlist == "" {
		return false
	}
	if strings.EqualFold(allowlist, "all") {
		return true
	}
	for _, part := range strings.Split(allowlist, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err == nil && id == eid {
			return true
		}
	}
	return false
}

func lexicalChunkScope(req *SearchRequest) *SearchRequest {
	scope := cloneSearchRequest(req)
	if req.lexicalOriginalScopeSet {
		scope.LibraryIDs = append([]int64(nil), req.lexicalOriginalLibraryIDs...)
		scope.FileIDs = append([]int64(nil), req.lexicalOriginalFileIDs...)
	}
	if scope.Scope != nil {
		if len(scope.Scope.LibraryIDs) > 0 {
			scope.LibraryIDs = scope.Scope.LibraryIDs
		}
		if len(scope.Scope.FileIDs) > 0 {
			scope.FileIDs = scope.Scope.FileIDs
		}
	}
	if len(req.HardLibraryIDs) > 0 {
		scope.LibraryIDs = append([]int64(nil), req.HardLibraryIDs...)
	}
	if len(req.HardFileIDs) > 0 {
		scope.FileIDs = append([]int64(nil), req.HardFileIDs...)
	}
	return scope
}

// esChunkFulltextSearch validates hits against the current DB and permissions.
func (s *SearchService) esChunkFulltextSearch(eid int64, req *SearchRequest) ([]SearchResultItem, error) {
	ctx := req.searchContext
	if ctx == nil {
		ctx = context.Background()
	}
	// ES 查询 + 逐页 DB 富化/鉴权在远端库上实测需 2-8s（冷 ES + 远端库），8s 仍会在高负载下误降级。
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	scope := lexicalChunkScope(req)
	logger.SysDebugf("【RAG词法召回】检索范围：企业%d，向量收敛库=%d，词法检索库=%d（上限%d）",
		eid, len(req.LibraryIDs), len(scope.LibraryIDs), elasticsearch.RAGChunkQueryMaxLibraryTerms)
	search := s.lexicalChunkSearch
	if search == nil {
		search = elasticsearch.NewRAGChunkIndexService(elasticsearch.GetGlobalClient()).Search
	}
	limit := req.TopK * 5
	if limit < 50 {
		limit = 50
	}
	if limit > 100 {
		// One ES page: a second page doubles the remote DB hydration cost and
		// routinely blows the lexical budget under load.
		limit = 100
	}
	results := make([]SearchResultItem, 0, limit)
	start := time.Now()
	var esElapsed time.Duration
	seen := make(map[int64]bool)
	// Bounded over-fetch prevents high-ranking unauthorized entries from
	// crowding out valid results. ES only returns IDs and scores.
outer:
	for offset := 0; offset < 500 && len(results) < limit; offset += 100 {
		if err := ctx.Err(); err != nil {
			if len(results) > 0 {
				break
			}
			return nil, err
		}
		esStart := time.Now()
		hits, err := search(ctx, elasticsearch.RAGChunkSearchRequest{
			Eid: eid, Query: req.Query, Keywords: req.EntityKeywords,
			LibraryIDs: scope.LibraryIDs, FileIDs: scope.FileIDs, ChunkTypes: req.ChunkTypes,
			Limit: 100, Offset: offset,
		})
		esElapsed += time.Since(esStart)
		if err != nil {
			if len(results) > 0 && ctx.Err() != nil {
				break
			}
			return nil, err
		}
		if len(hits) == 0 {
			break
		}
		// Hydrate in halves so a late timeout still keeps the first batch.
		for start := 0; start < len(hits); start += 50 {
			end := start + 50
			if end > len(hits) {
				end = len(hits)
			}
			pages, err := s.hydrateRAGChunkHits(ctx, eid, scope, hits[start:end])
			if err != nil {
				if len(results) > 0 && ctx.Err() != nil {
					break outer
				}
				return nil, err
			}
			for _, item := range pages {
				if !seen[item.ChunkID] {
					seen[item.ChunkID] = true
					results = append(results, item)
				}
				if len(results) >= limit {
					break
				}
			}
			if len(results) >= limit {
				break
			}
		}
		if len(hits) < 100 {
			break
		}
	}
	if ctx.Err() != nil {
		logger.SysDebugf("【RAG词法召回】ES 分片召回部分完成：企业%d，命中分片%d，ES耗时%dms，总耗时%dms（超时预算内返回已有结果）",
			eid, len(results), esElapsed.Milliseconds(), time.Since(start).Milliseconds())
		return results, nil
	}
	logger.SysDebugf("【RAG词法召回】ES 分片召回完成：企业%d，命中分片%d，ES耗时%dms，总耗时%dms",
		eid, len(results), esElapsed.Milliseconds(), time.Since(start).Milliseconds())
	return results, nil
}

func (s *SearchService) expandEvidence(ctx context.Context, eid int64, req *SearchRequest, terms []string, seen map[int64]bool, limit int) ([]SearchResultItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scope := lexicalChunkScope(req)
	search := elasticsearch.NewRAGChunkIndexService(elasticsearch.GetGlobalClient())
	buckets, err := search.SearchExpansions(ctx, elasticsearch.RAGChunkSearchRequest{
		Eid: eid, Query: req.Query, LibraryIDs: scope.LibraryIDs, FileIDs: scope.FileIDs,
		ChunkTypes: scope.ChunkTypes, Limit: limit,
	}, terms)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	candidateLimit := limit * 3
	seenCandidates := make(map[int64]bool, candidateLimit)
	hits := make([]elasticsearch.RAGChunkHit, 0, candidateLimit)
	for rank := 0; len(hits) < candidateLimit; rank++ {
		more := false
		for _, bucket := range buckets {
			if rank >= len(bucket) {
				continue
			}
			more = true
			hit := bucket[rank]
			id := hit.KnowledgeChunkID
			if id <= 0 || seen[id] || seenCandidates[id] {
				continue
			}
			seenCandidates[id] = true
			hits = append(hits, hit)
			if len(hits) >= candidateLimit {
				break
			}
		}
		if !more {
			break
		}
	}
	items, err := s.hydrateRAGChunkHits(ctx, eid, scope, hits)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

func (s *SearchService) hydrateRAGChunkHits(ctx context.Context, eid int64, req *SearchRequest, hits []elasticsearch.RAGChunkHit) ([]SearchResultItem, error) {
	if len(hits) == 0 {
		return []SearchResultItem{}, nil
	}
	allowedLibraries := make(map[int64]bool, len(req.LibraryIDs))
	for _, id := range req.LibraryIDs {
		allowedLibraries[id] = true
	}
	allowedFiles := make(map[int64]bool, len(req.FileIDs))
	for _, id := range req.FileIDs {
		allowedFiles[id] = true
	}
	fileIDs := make([]int64, 0, len(hits))
	retrievalIDs := make([]int64, 0, len(hits))
	knowledgeIDs := make([]int64, 0, len(hits))
	fileSet := make(map[int64]bool)
	for _, hit := range hits {
		if hit.Eid != eid || hit.RetrievalChunkID <= 0 || hit.KnowledgeChunkID <= 0 || hit.FileID <= 0 {
			continue
		}
		if len(allowedLibraries) > 0 && !allowedLibraries[hit.LibraryID] {
			continue
		}
		if len(allowedFiles) > 0 && !allowedFiles[hit.FileID] {
			continue
		}
		retrievalIDs = append(retrievalIDs, hit.RetrievalChunkID)
		knowledgeIDs = append(knowledgeIDs, hit.KnowledgeChunkID)
		if !fileSet[hit.FileID] {
			fileSet[hit.FileID] = true
			fileIDs = append(fileIDs, hit.FileID)
		}
	}
	if len(retrievalIDs) == 0 {
		return []SearchResultItem{}, nil
	}
	if !req.SkipUserPermission && req.searchUserID != nil && *req.searchUserID > 0 {
		authorized, err := s.filterFileIDsByPermission(eid, fileIDs, *req.searchUserID, ctx)
		if err != nil {
			return nil, fmt.Errorf("RAG 分片检索文件权限校验失败: %w", err)
		}
		fileSet = make(map[int64]bool, len(authorized))
		for _, fileID := range authorized {
			fileSet[fileID] = true
		}
	}
	lookup := &SearchService{db: s.db.WithContext(ctx)}
	fileInfos, err := lookup.batchGetFileInfo(eid, fileIDs)
	if err != nil {
		return nil, err
	}
	var retrievalChunks []model.RetrievalChunk
	if err := s.db.WithContext(ctx).Where("eid = ? AND id IN ? AND status = ?", eid, retrievalIDs, "enabled").Find(&retrievalChunks).Error; err != nil {
		return nil, err
	}
	retrievalByID := make(map[int64]model.RetrievalChunk, len(retrievalChunks))
	for _, rc := range retrievalChunks {
		retrievalByID[rc.ID] = rc
	}
	var documents []model.DocumentChunk
	if err := s.db.WithContext(ctx).Where("eid = ? AND id IN ? AND status = ?", eid, knowledgeIDs, "enabled").Find(&documents).Error; err != nil {
		return nil, err
	}
	documentByID := make(map[int64]model.DocumentChunk, len(documents))
	for _, doc := range documents {
		documentByID[doc.ID] = doc
	}
	libraryIDs := make([]int64, 0, len(hits))
	for _, hit := range hits {
		libraryIDs = append(libraryIDs, hit.LibraryID)
	}
	libraryInfos, err := lookup.batchGetLibraryInfo(eid, libraryIDs)
	if err != nil {
		return nil, err
	}
	items := make([]SearchResultItem, 0, len(hits))
	staleFileIDs := make(map[int64]struct{})
	for _, hit := range hits {
		if hit.Eid != eid || !fileSet[hit.FileID] {
			continue
		}
		info := fileInfos[hit.FileID]
		if info == nil || info.IsDeleted || !info.IsFile || info.LibraryID != hit.LibraryID {
			staleFileIDs[hit.FileID] = struct{}{}
			continue
		}
		rc, ok := retrievalByID[hit.RetrievalChunkID]
		if !ok || rc.KnowledgeChunkID != hit.KnowledgeChunkID || rc.FileID != hit.FileID || rc.LibraryID != hit.LibraryID {
			staleFileIDs[hit.FileID] = struct{}{}
			continue
		}
		doc, ok := documentByID[rc.KnowledgeChunkID]
		if !ok || doc.FileID != rc.FileID || doc.LibraryID != rc.LibraryID {
			staleFileIDs[hit.FileID] = struct{}{}
			continue
		}
		if hit.ContentHash == "" || hit.ContentHash != rc.GenerateContentHash() {
			staleFileIDs[hit.FileID] = struct{}{}
			continue
		}
		if len(req.KnowledgeChunkIDs) > 0 && !int64InSlice(req.KnowledgeChunkIDs, doc.ID) {
			continue
		}
		if len(req.ChunkTypes) > 0 && !stringInSlice(req.ChunkTypes, rc.ChunkType) {
			continue
		}
		lib := libraryInfos[rc.LibraryID]
		if lib == nil || !lib.Shared {
			staleFileIDs[hit.FileID] = struct{}{}
			continue
		}
		if req.Scope != nil && len(req.Scope.SpaceIDs) > 0 && !int64InSlice(req.Scope.SpaceIDs, lib.SpaceID) {
			continue
		}
		item := SearchResultItem{
			ChunkID: doc.ID, KnowledgeChunkID: doc.ID, KnowledgeChunkStatus: doc.Status,
			FileID: rc.FileID, LibraryID: rc.LibraryID, Content: doc.Content, Summary: doc.Summary,
			Score: hit.Score, TextScore: hit.Score, ChunkType: doc.ChunkType,
			FileName: info.FileName, FilePath: info.FilePath, FileCreatedAt: info.FileCreatedAt,
			LibraryName: lib.LibraryName, LibraryIcon: lib.LibraryIcon, SpaceID: lib.SpaceID,
			SpaceName: lib.SpaceName,
		}
		items = append(items, item)
	}
	for fileID := range staleFileIDs {
		NotifyRAGChunkChange(ctx, eid, fileID, "stale_es_chunk_hit")
	}
	return items, nil
}
func int64InSlice(values []int64, target int64) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}
func stringInSlice(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}
