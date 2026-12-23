package elasticsearch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/53AI/53AIHub/common"
)

// RAGLexicalRequest searches the existing file-level ES index for evidence.
// The caller must still check file permissions and resolve hits to document chunks.
type RAGLexicalRequest struct {
	Eid        int64
	Query      string
	Keywords   []string
	LibraryIDs []int64
	FileIDs    []int64
	Limit      int
}

type RAGLexicalFileHit struct {
	FileID    int64
	LibraryID int64
	Score     float64
	Fragments []string
}

type RAGLexicalService struct {
	client *Client
}

func NewRAGLexicalService(client *Client) *RAGLexicalService {
	return &RAGLexicalService{client: client}
}

func buildRAGLexicalQuery(req RAGLexicalRequest) map[string]interface{} {
	filters := []interface{}{
		map[string]interface{}{"term": map[string]interface{}{"eid": req.Eid}},
		map[string]interface{}{"term": map[string]interface{}{"is_deleted": false}},
		map[string]interface{}{"term": map[string]interface{}{"type": 1}},
	}
	if n := len(req.LibraryIDs); n > 0 && n <= RAGChunkQueryMaxLibraryTerms {
		filters = append(filters, map[string]interface{}{"terms": map[string]interface{}{"library_id": req.LibraryIDs}})
	}
	if n := len(req.FileIDs); n > 0 && n <= RAGChunkQueryMaxFileTerms {
		filters = append(filters, map[string]interface{}{"terms": map[string]interface{}{"file_id": req.FileIDs}})
	}
	should := []interface{}{
		map[string]interface{}{"match": map[string]interface{}{"content": map[string]interface{}{"query": req.Query, "boost": 3}}},
	}
	seen := map[string]bool{}
	for _, keyword := range req.Keywords {
		keyword = strings.TrimSpace(keyword)
		if keyword == "" || utf8.RuneCountInString(keyword) > 128 || seen[keyword] {
			continue
		}
		seen[keyword] = true
		should = append(should, map[string]interface{}{"match_phrase": map[string]interface{}{"content": map[string]interface{}{"query": keyword, "boost": 4}}})
	}
	should = append(should, map[string]interface{}{"match": map[string]interface{}{
		"file_name": map[string]interface{}{"query": req.Query, "boost": 0.3},
	}})
	for _, code := range common.ExtractStandardCodes(req.Query) {
		should = append(should,
			buildStandardCodeESClause("content", code, 6),
			buildStandardCodeESClause("file_name", code, 1.5),
		)
	}
	return map[string]interface{}{
		"_source": []string{"file_id", "library_id"},
		"query": map[string]interface{}{"bool": map[string]interface{}{
			"filter":               filters,
			"should":               should,
			"minimum_should_match": 1,
		}},
		"highlight": map[string]interface{}{"fields": map[string]interface{}{
			"content": map[string]interface{}{
				"type": "unified", "fragment_size": 200, "number_of_fragments": 3,
				"pre_tags": []string{"<mark>"}, "post_tags": []string{"</mark>"},
			},
		}},
		"sort": []interface{}{map[string]interface{}{"_score": "desc"}, map[string]interface{}{"file_id": "asc"}},
	}
}

func (s *RAGLexicalService) Search(ctx context.Context, req RAGLexicalRequest) ([]RAGLexicalFileHit, error) {
	if s == nil || s.client == nil || s.client.IsDisabled() || s.client.Client == nil {
		return nil, fmt.Errorf("RAG Elasticsearch 词法召回不可用")
	}
	if req.Eid <= 0 || strings.TrimSpace(req.Query) == "" {
		return []RAGLexicalFileHit{}, nil
	}
	if req.Limit <= 0 {
		req.Limit = 20
	}
	if req.Limit > 50 {
		req.Limit = 50
	}
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(buildRAGLexicalQuery(req)); err != nil {
		return nil, fmt.Errorf("RAG Elasticsearch 构建请求失败: %w", err)
	}
	resp, err := s.client.Search(
		s.client.Search.WithContext(ctx),
		s.client.Search.WithIndex(s.client.GetIndexName()),
		s.client.Search.WithSize(req.Limit),
		s.client.Search.WithBody(&body),
	)
	if err != nil {
		return nil, fmt.Errorf("RAG Elasticsearch 查询失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.IsError() {
		return nil, fmt.Errorf("RAG Elasticsearch 返回状态: %s", resp.Status())
	}
	var result struct {
		Hits struct {
			Hits []struct {
				Score  float64 `json:"_score"`
				Source struct {
					FileID    int64 `json:"file_id"`
					LibraryID int64 `json:"library_id"`
				} `json:"_source"`
				Highlight struct {
					Content []string `json:"content"`
				} `json:"highlight"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("RAG Elasticsearch 响应解析失败: %w", err)
	}
	hits := make([]RAGLexicalFileHit, 0, len(result.Hits.Hits))
	for _, hit := range result.Hits.Hits {
		if hit.Source.FileID <= 0 || hit.Source.LibraryID <= 0 {
			continue
		}
		hits = append(hits, RAGLexicalFileHit{
			FileID: hit.Source.FileID, LibraryID: hit.Source.LibraryID,
			Score: hit.Score, Fragments: hit.Highlight.Content,
		})
	}
	return hits, nil
}
