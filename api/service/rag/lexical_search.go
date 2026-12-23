package rag

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/service/elasticsearch"
)

// The ES lexical channel is opt-in. An optional EID allowlist isolates test
// enterprises without modifying stored enterprise search configurations.
func ragESLexicalEnabled(eid int64) bool {
	if RAGChunkESReadEnabled(eid) {
		return true
	}
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("RAG_ES_LEXICAL_RECALL_ENABLED")), "true") {
		return false
	}
	allowlist := strings.TrimSpace(os.Getenv("RAG_ES_LEXICAL_RECALL_EIDS"))
	if allowlist == "" {
		return false // legacy V1 never allows all enterprises by accident
	}
	for _, entry := range strings.Split(allowlist, ",") {
		parsed, err := strconv.ParseInt(strings.TrimSpace(entry), 10, 64)
		if err == nil && parsed == eid {
			return true
		}
	}
	return false
}

// Configured enterprises always use hybrid retrieval; callers no longer need
// to pass a search type. Explicit fulltext stays available for the ES-only
// comparison case, while auto/vector are upgraded to hybrid.
func ragEffectiveSearchType(eid int64, searchType string) string {
	if searchType == "" || searchType == "auto" || searchType == "vector" {
		if ragESLexicalEnabled(eid) {
			return "hybrid"
		}
		return "vector"
	}
	return searchType
}

func (s *SearchService) esFulltextSearch(eid int64, req *SearchRequest) ([]SearchResultItem, error) {
	if RAGChunkESReadEnabled(eid) {
		return s.esChunkFulltextSearch(eid, req)
	}
	ctx := req.searchContext
	if ctx == nil {
		return nil, fmt.Errorf("ES 检索缺少请求上下文")
	}
	// Keep request cancellation and the overall request deadline effective.
	esCtx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	defer cancel()
	scope := cloneSearchRequest(req)
	// ES backstop is allowed to search the original request scope: entity
	// inference may incorrectly narrow the vector path. Explicit filters remain.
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
	limit := req.TopK * 3
	if limit < 20 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	esReq := elasticsearch.RAGLexicalRequest{
		Eid: eid, Query: req.Query, Keywords: req.EntityKeywords,
		LibraryIDs: scope.LibraryIDs, FileIDs: scope.FileIDs, Limit: limit,
	}
	lexicalSearch := s.lexicalFileSearch
	if lexicalSearch == nil {
		lexicalSearch = elasticsearch.NewRAGLexicalService(elasticsearch.GetGlobalClient()).Search
	}
	start := time.Now()
	hits, err := lexicalSearch(esCtx, esReq)
	if err != nil {
		return nil, err
	}
	esElapsed := time.Since(start)
	if len(hits) == 0 {
		logger.SysDebugf("【RAG词法召回】ES 搜索完成：无命中文件（企业%d，耗时%dms）", eid, esElapsed.Milliseconds())
		return []SearchResultItem{}, nil
	}
	if !req.SkipUserPermission && req.searchUserID != nil && *req.searchUserID != 0 {
		fileIDs := make([]int64, 0, len(hits))
		for _, hit := range hits {
			fileIDs = append(fileIDs, hit.FileID)
		}
		authorized, err := s.filterFileIDsByPermission(eid, fileIDs, *req.searchUserID)
		if err != nil {
			return nil, fmt.Errorf("RAG ES 文件权限检查失败: %w", err)
		}
		allowed := make(map[int64]bool, len(authorized))
		for _, fileID := range authorized {
			allowed[fileID] = true
		}
		filtered := make([]elasticsearch.RAGLexicalFileHit, 0, len(hits))
		for _, hit := range hits {
			if allowed[hit.FileID] {
				filtered = append(filtered, hit)
			}
		}
		hits = filtered
	}
	results, err := s.mapLexicalFileHits(eid, scope, hits)
	if err != nil {
		return nil, err
	}
	// SearchScope may also restrict spaces, which the file-level ES index does
	// not carry. Enforce that constraint on fully hydrated library metadata.
	if scope.Scope != nil && len(scope.Scope.SpaceIDs) > 0 {
		allowedSpaces := make(map[int64]bool, len(scope.Scope.SpaceIDs))
		for _, id := range scope.Scope.SpaceIDs {
			allowedSpaces[id] = true
		}
		filtered := results[:0]
		for _, item := range results {
			if allowedSpaces[item.SpaceID] {
				filtered = append(filtered, item)
			}
		}
		results = filtered
	}
	logger.SysDebugf("【RAG词法召回】ES 文件映射完成：企业%d，命中文件%d，合格分片%d，ES耗时%dms，总耗时%dms",
		eid, len(hits), len(results), esElapsed.Milliseconds(), time.Since(start).Milliseconds())
	return results, nil
}

// batchESFulltextSearch performs bounded concurrent lexical recall for each
// decomposed question; results preserve input order and per-query errors.
func (s *SearchService) batchESFulltextSearch(ctx context.Context, eid int64, reqs []*SearchRequest, maxWorkers int) []BatchSearchResult {
	results := make([]BatchSearchResult, len(reqs))
	if maxWorkers < 1 {
		maxWorkers = 1
	}
	if maxWorkers > 4 {
		maxWorkers = 4
	}
	limiter := make(chan struct{}, maxWorkers)
	var wg sync.WaitGroup
	for i, req := range reqs {
		if req == nil || req.SearchType != "hybrid" {
			continue
		}
		wg.Add(1)
		go func(index int, query *SearchRequest) {
			defer wg.Done()
			results[index].Query = query.Query
			select {
			case limiter <- struct{}{}:
				defer func() { <-limiter }()
			case <-ctx.Done():
				results[index].Error = ctx.Err()
				return
			}
			results[index].Results, results[index].Error = s.esFulltextSearch(eid, query)
		}(i, req)
	}
	wg.Wait()
	return results
}

func (s *SearchService) esHybridSearch(eid int64, req *SearchRequest, configService *ChunkConfigService) ([]SearchResultItem, error) {
	type outcome struct {
		source string
		items  []SearchResultItem
		err    error
	}
	channel := make(chan outcome, 2)
	// Allow fusion to consider more than the final answer's small TopK.
	recallReq := cloneSearchRequest(req)
	recallReq.TopK = req.TopK * 3
	if recallReq.TopK < 20 {
		recallReq.TopK = 20
	}
	if recallReq.TopK > 60 {
		recallReq.TopK = 60
	}
	go func() {
		items, err := s.vectorSearch(eid, recallReq, configService)
		channel <- outcome{source: "vector", items: items, err: err}
	}()
	go func() {
		lexicalStart := time.Now()
		items, err := s.esFulltextSearch(eid, req)
		req.trace.add("lexical_ms", time.Since(lexicalStart))
		channel <- outcome{source: "lexical", items: items, err: err}
	}()
	var vectors, lexical []SearchResultItem
	var vectorErr, lexicalErr error
	for i := 0; i < 2; i++ {
		r := <-channel
		if r.source == "vector" {
			vectors, vectorErr = r.items, r.err
		} else {
			lexical, lexicalErr = r.items, r.err
		}
	}
	if vectorErr != nil && lexicalErr != nil {
		return nil, fmt.Errorf("RAG 向量与 ES 词法召回均失败: vector=%w; es=%v", vectorErr, lexicalErr)
	}
	if lexicalErr != nil {
		logger.SysLogf("【RAG混合召回】ES 词法通道失败，已降级为向量召回：企业%d（%v）", eid, lexicalErr)
		return vectors, nil
	}
	if vectorErr != nil {
		logger.SysLogf("【RAG混合召回】向量通道失败，已保留 ES 证据：企业%d（%v）", eid, vectorErr)
		return lexical, nil
	}
	return s.authorizedRAGChunkCandidates(eid, req, vectors, lexical, recallReq.TopK)
}
