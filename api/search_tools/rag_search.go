package search_tools

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/rag"
	"gorm.io/gorm"
)

// RagSearcher RAG搜索适配器
type RagSearcher struct {
	db     *gorm.DB
	eid    int64
	userID *int64
	config *RagConfig

	mu                       sync.Mutex
	lastSearchReqByQuery     map[string]*rag.SearchRequest
	lastSearchTimingsByQuery map[string]map[string]int64
	lastSearchQuery          string
}

// NewRagSearcher 创建RAG搜索适配器
func NewRagSearcher(db *gorm.DB, eid int64, userID *int64, config *RagConfig) *RagSearcher {
	if config == nil {
		config = &RagConfig{
			Type: "vector", // 默认向量搜索
		}
	}

	return &RagSearcher{
		db:                       db,
		eid:                      eid,
		userID:                   userID,
		config:                   config,
		lastSearchReqByQuery:     make(map[string]*rag.SearchRequest),
		lastSearchTimingsByQuery: make(map[string]map[string]int64),
	}
}

func (r *RagSearcher) Search(query string, count int) ([]*SearchItem, error) {
	config := r.getConfigSnapshot()

	searchService := rag.NewSearchService(r.db)

	searchReq := &rag.SearchRequest{
		Query:                    query,
		SearchType:               getSearchTypeByConfig(config),
		TopK:                     count,
		LibraryIDs:               config.LibraryIDs,
		FileIDs:                  config.FileIDs,
		ChunkTypes:               config.ChunkTypes,
		SearchConfig:             config.SearchConfig,
		EntityKeywords:           config.EntityKeywords,
		HardLibraryIDs:           config.HardLibraryIDs,
		HardFileIDs:              config.HardFileIDs,
		SkipUserPermission:       config.SkipUserPermission,
		DocumentType:             config.DocumentType,
		SkipEntityScopeNarrowing: len(config.FileIDs) > 0,
	}

	searchResponse, err := searchService.Search(r.eid, searchReq, r.userID)
	if err != nil {
		return nil, fmt.Errorf("RAG搜索失败: %v", err)
	}

	r.setLastSearchRequest(query, searchReq)
	r.setLastSearchTimings(query, searchResponse.StageTimings)

	return r.convertResults(searchResponse.Results), nil
}

func (r *RagSearcher) SearchContext(ctx context.Context, query string, count int) (*SearchResult, error) {
	return r.SearchBatch(ctx, []string{query}, count)
}

func (r *RagSearcher) SearchBatch(ctx context.Context, queries []string, count int) (*SearchResult, error) {
	if len(queries) == 0 {
		return &SearchResult{Items: []*SearchItem{}, Errors: []error{fmt.Errorf("queries is empty")}}, nil
	}

	config := r.getConfigSnapshot()
	searchService := rag.NewSearchService(r.db)

	requests := make([]*rag.SearchRequest, 0, len(queries))
	for _, query := range queries {
		trimmed := strings.TrimSpace(query)
		if trimmed == "" {
			continue
		}
		req := &rag.SearchRequest{
			Query:                    trimmed,
			SearchType:               getSearchTypeByConfig(config),
			TopK:                     count,
			LibraryIDs:               config.LibraryIDs,
			FileIDs:                  config.FileIDs,
			ChunkTypes:               config.ChunkTypes,
			SearchConfig:             config.SearchConfig,
			EntityKeywords:           config.EntityKeywords,
			HardLibraryIDs:           config.HardLibraryIDs,
			HardFileIDs:              config.HardFileIDs,
			SkipUserPermission:       config.SkipUserPermission,
			DocumentType:             config.DocumentType,
			SkipEntityScopeNarrowing: len(config.FileIDs) > 0,
		}
		requests = append(requests, req)
	}

	if len(requests) == 0 {
		return &SearchResult{Items: []*SearchItem{}, Errors: []error{fmt.Errorf("queries is empty")}}, nil
	}

	var batchResults []rag.BatchSearchResult
	var evidenceTraces []rag.EvidenceJudgeTrace
	var items []*SearchItem
	var err error
	if config.SAG2 != nil {
		var selected []rag.SearchResultItem
		batchResults, selected, evidenceTraces, err = searchService.SearchQuestion(ctx, r.eid, requests, r.userID, config.SAG2)
		items = r.convertResults(selected)
	} else {
		batchResults, err = searchService.SearchBatch(ctx, r.eid, requests, r.userID)
	}
	if err != nil {
		return nil, fmt.Errorf("RAG批量搜索失败: %v", err)
	}

	var errs []error
	for _, result := range batchResults {
		if result.Error != nil {
			errs = append(errs, result.Error)
			continue
		}
		if result.EvidenceJudgeTrace != nil {
			evidenceTraces = append(evidenceTraces, *result.EvidenceJudgeTrace)
		}
		if config.SAG2 == nil {
			items = append(items, r.convertResults(result.Results)...)
		}
		r.setLastSearchRequest(result.Query, &rag.SearchRequest{
			Query:                    result.Query,
			SearchType:               getSearchTypeByConfig(config),
			TopK:                     count,
			LibraryIDs:               config.LibraryIDs,
			FileIDs:                  config.FileIDs,
			ChunkTypes:               config.ChunkTypes,
			SearchConfig:             config.SearchConfig,
			EntityKeywords:           config.EntityKeywords,
			HardLibraryIDs:           config.HardLibraryIDs,
			HardFileIDs:              config.HardFileIDs,
			DocumentType:             config.DocumentType,
			SkipEntityScopeNarrowing: len(config.FileIDs) > 0,
		})
		r.setLastSearchTimings(result.Query, result.StageTimings)
	}

	if config.SAG2 == nil {
		items = deduplicateSearchItems(items)
		sortSearchItemsByEvidence(items)
	}
	if count > 0 && len(items) > count {
		items = items[:count]
	}

	return &SearchResult{Items: items, Errors: errs, EvidenceTraces: evidenceTraces}, nil
}

func (r *RagSearcher) setLastSearchRequest(query string, req *rag.SearchRequest) {
	if req == nil {
		return
	}
	cloned := cloneSearchRequest(req)
	r.mu.Lock()
	r.lastSearchReqByQuery[query] = &cloned
	r.mu.Unlock()
}

func (r *RagSearcher) setLastSearchTimings(query string, timings map[string]int64) {
	if query == "" {
		return
	}

	cloned := cloneTimingMap(timings)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lastSearchTimingsByQuery == nil {
		r.lastSearchTimingsByQuery = make(map[string]map[string]int64)
	}
	r.lastSearchTimingsByQuery[query] = cloned
	r.lastSearchQuery = query
}

func cloneSearchRequest(req *rag.SearchRequest) rag.SearchRequest {
	cloned := *req
	cloned.LibraryIDs = append([]int64(nil), req.LibraryIDs...)
	cloned.FileIDs = append([]int64(nil), req.FileIDs...)
	cloned.ChunkTypes = append([]string(nil), req.ChunkTypes...)
	cloned.EntityKeywords = append([]string(nil), req.EntityKeywords...)
	cloned.DocumentType = req.DocumentType
	cloned.KnowledgeChunkIDs = append([]int64(nil), req.KnowledgeChunkIDs...)
	return cloned
}

func cloneTimingMap(timings map[string]int64) map[string]int64 {
	if len(timings) == 0 {
		return nil
	}
	cloned := make(map[string]int64, len(timings))
	for key, value := range timings {
		cloned[key] = value
	}
	return cloned
}

func deduplicateSearchItems(items []*SearchItem) []*SearchItem {
	if len(items) == 0 {
		return []*SearchItem{}
	}

	seen := make(map[string]int, len(items))
	deduped := make([]*SearchItem, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		contentKey := strings.TrimSpace(strings.ToLower(item.Content))
		if contentKey == "" {
			contentKey = strings.TrimSpace(strings.ToLower(item.FilePath))
		}
		if contentKey == "" {
			contentKey = fmt.Sprintf("chunk:%d", item.ChunkID)
		}
		if existingIndex, exists := seen[contentKey]; exists {
			existing := deduped[existingIndex]
			if item.EvidenceJudged && (!existing.EvidenceJudged || item.EvidenceScore > existing.EvidenceScore) {
				// Identical text can belong to different files/chunks. Keep the winning
				// chunk's identity together with its evidence score for correct citations.
				cloned := *item
				deduped[existingIndex] = &cloned
			}
			continue
		}
		seen[contentKey] = len(deduped)
		cloned := *item
		deduped = append(deduped, &cloned)
	}

	return deduped
}

// Keep the original multi-query ordering unless Evidence Judge actually scored
// candidates. Otherwise, the first query could consume the entire final TopK.
func sortSearchItemsByEvidence(items []*SearchItem) {
	judged := false
	for _, item := range items {
		if item != nil && item.EvidenceJudged {
			judged = true
			break
		}
	}
	if !judged {
		return
	}
	sort.SliceStable(items, func(i, j int) bool {
		left, right := items[i], items[j]
		if left.EvidenceJudged != right.EvidenceJudged {
			return left.EvidenceJudged
		}
		return left.EvidenceJudged && left.EvidenceScore > right.EvidenceScore
	})
}

func (r *RagSearcher) GetLastSearchRequests() map[string]*rag.SearchRequest {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make(map[string]*rag.SearchRequest, len(r.lastSearchReqByQuery))
	for q, req := range r.lastSearchReqByQuery {
		if req == nil {
			out[q] = nil
			continue
		}
		cloned := cloneSearchRequest(req)
		out[q] = &cloned
	}
	return out
}

func (r *RagSearcher) GetLastSearchTimings() map[string]int64 {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.lastSearchQuery == "" {
		return nil
	}
	return cloneTimingMap(r.lastSearchTimingsByQuery[r.lastSearchQuery])
}

func getSearchTypeByConfig(config *RagConfig) string {
	if config == nil {
		return "auto"
	}

	// 优先使用配置的搜索类型
	if config.Type != "" {
		return config.Type
	}

	// 如果有 SearchConfig，根据其配置推断搜索类型
	if config.SearchConfig != nil {
		if config.SearchConfig.Vector && !config.SearchConfig.Fulltext {
			return "vector"
		}
		if !config.SearchConfig.Vector && config.SearchConfig.Fulltext {
			return "fulltext"
		}
		if config.SearchConfig.Vector && config.SearchConfig.Fulltext {
			return "hybrid"
		}
	}

	// 默认由 RAG Service 决定：普通企业仍为 vector，灰度企业可使用 hybrid。
	return "auto"
}

// convertResults 转换搜索结果格式
func (r *RagSearcher) convertResults(ragResults []rag.SearchResultItem) []*SearchItem {
	if len(ragResults) == 0 {
		return []*SearchItem{}
	}

	results := make([]*SearchItem, 0, len(ragResults))

	for _, item := range ragResults {
		searchItem := &SearchItem{
			ChunkID:             item.ChunkID,
			FileID:              item.FileID,
			LibraryID:           item.LibraryID,
			FilePath:            item.FilePath,
			FileName:            item.FileName,
			LibraryName:         item.LibraryName,
			LibraryIcon:         item.LibraryIcon,
			FileCreatedAt:       item.FileCreatedAt,
			SpaceID:             item.SpaceID,
			SpaceName:           item.SpaceName,
			ChunkType:           item.ChunkType,
			Content:             item.Content,
			Score:               item.Score,
			EvidenceScore:       item.EvidenceScore,
			EvidenceJudged:      item.EvidenceJudged,
			EvidenceInitialRank: item.EvidenceInitialRank,
			EvidenceRank:        item.EvidenceRank,
		}
		results = append(results, searchItem)
	}

	return results
}

func cloneRagConfig(config *RagConfig) *RagConfig {
	if config == nil {
		return &RagConfig{}
	}

	cloned := *config
	cloned.LibraryIDs = append([]int64(nil), config.LibraryIDs...)
	cloned.FileIDs = append([]int64(nil), config.FileIDs...)
	cloned.ChunkTypes = append([]string(nil), config.ChunkTypes...)
	cloned.EntityKeywords = append([]string(nil), config.EntityKeywords...)
	return &cloned
}

func (r *RagSearcher) getConfigSnapshot() *RagConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneRagConfig(r.config)
}

// SetLibraryIDs 设置知识库ID列表（链式调用）
func (r *RagSearcher) SetLibraryIDs(libraryIDs []int64) *RagSearcher {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.config.LibraryIDs = append([]int64(nil), libraryIDs...)
	return r
}

// SetFileIDs 设置文件ID列表（链式调用）
func (r *RagSearcher) SetFileIDs(fileIDs []int64) *RagSearcher {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.config.FileIDs = append([]int64(nil), fileIDs...)
	return r
}

// SetChunkTypes 设置分片类型列表（链式调用）
func (r *RagSearcher) SetChunkTypes(chunkTypes []string) *RagSearcher {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.config.ChunkTypes = append([]string(nil), chunkTypes...)
	return r
}

// SetSearchConfig 设置搜索详细配置（链式调用）
func (r *RagSearcher) SetSearchConfig(searchConfig *model.SearchConfigData) *RagSearcher {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.config.SearchConfig = searchConfig
	return r
}

// GetConfig 获取当前配置
func (r *RagSearcher) GetConfig() *RagConfig {
	return r.getConfigSnapshot()
}
