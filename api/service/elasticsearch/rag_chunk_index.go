package elasticsearch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/53AI/53AIHub/common"
)

// RAGChunkDocument indexes the existing retrieval_chunks row, not a new
// segmentation of the original file. The canonical citation is KnowledgeChunkID.
type RAGChunkDocument struct {
	Eid                  int64   `json:"eid"`
	LibraryID            int64   `json:"library_id"`
	FileID               int64   `json:"file_id"`
	RetrievalChunkID     int64   `json:"retrieval_chunk_id"`
	KnowledgeChunkID     int64   `json:"knowledge_chunk_id"`
	Content              string  `json:"content"`
	SearchKeywords       string  `json:"search_keywords,omitempty"`
	ChunkType            string  `json:"chunk_type"`
	Status               string  `json:"status"`
	KnowledgeChunkStatus string  `json:"knowledge_chunk_status"`
	ContentHash          string  `json:"content_hash"`
	SourceRevision       string  `json:"source_revision,omitempty"`
	FileName             string  `json:"file_name,omitempty"`
	SearchWeight         float64 `json:"search_weight,omitempty"`
}

type RAGChunkSearchRequest struct {
	Eid        int64
	Query      string
	Keywords   []string
	LibraryIDs []int64
	FileIDs    []int64
	ChunkTypes []string
	Limit      int
	Offset     int
}

type RAGChunkHit struct {
	Eid              int64   `json:"eid"`
	FileID           int64   `json:"file_id"`
	LibraryID        int64   `json:"library_id"`
	RetrievalChunkID int64   `json:"retrieval_chunk_id"`
	KnowledgeChunkID int64   `json:"knowledge_chunk_id"`
	ContentHash      string  `json:"content_hash"`
	Score            float64 `json:"-"`
}

type RAGChunkIndexService struct{ client *Client }

func NewRAGChunkIndexService(client *Client) *RAGChunkIndexService {
	return &RAGChunkIndexService{client: client}
}
func RAGChunkDocumentID(eid, retrievalChunkID int64) string {
	return fmt.Sprintf("rc:%d:%d", eid, retrievalChunkID)
}
func (s *RAGChunkIndexService) writeIndex() string {
	return s.client.GetIndexName() + "_rag_chunks_write"
}
func (s *RAGChunkIndexService) readIndex() string {
	return s.client.GetIndexName() + "_rag_chunks_read"
}
func (s *RAGChunkIndexService) physicalIndex() string {
	return s.client.GetIndexName() + "_rag_chunks_v1"
}

func buildRAGChunkIndexMapping() map[string]interface{} {
	long := func() map[string]string { return map[string]string{"type": "long"} }
	keyword := func() map[string]string { return map[string]string{"type": "keyword"} }
	return map[string]interface{}{
		"mappings": map[string]interface{}{
			"properties": map[string]interface{}{
				"eid": long(), "file_id": long(), "library_id": long(),
				"retrieval_chunk_id": long(), "knowledge_chunk_id": long(),
				"content":         map[string]string{"type": "text", "index_options": "offsets"},
				"search_keywords": map[string]string{"type": "text"},
				"file_name":       map[string]string{"type": "text"},
				"chunk_type":      keyword(), "status": keyword(), "knowledge_chunk_status": keyword(),
				"content_hash": keyword(), "source_revision": keyword(),
				"search_weight": map[string]string{"type": "float"},
			},
		},
		"settings": map[string]interface{}{"number_of_shards": 1, "number_of_replicas": 0},
	}
}

// VerifyIndexReady validates that BOTH aliases point to this versioned chunk
// index. It never attempts a destructive alias repair on an existing index.
func (s *RAGChunkIndexService) VerifyIndexReady(ctx context.Context) error {
	if err := s.available(); err != nil {
		return err
	}
	resp, err := s.client.Indices.GetAlias(s.client.Indices.GetAlias.WithContext(ctx), s.client.Indices.GetAlias.WithIndex(s.physicalIndex()), s.client.Indices.GetAlias.WithName(s.readIndex(), s.writeIndex()))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.IsError() {
		return fmt.Errorf("RAG ES 分片索引读写别名不可用: %s", resp.Status())
	}
	var indices map[string]struct {
		Aliases map[string]struct {
			IsWriteIndex bool `json:"is_write_index"`
		} `json:"aliases"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&indices); err != nil {
		return err
	}
	index, exists := indices[s.physicalIndex()]
	if !exists || index.Aliases == nil {
		return fmt.Errorf("RAG ES 物理分片索引与别名配置不一致")
	}
	if _, ok := index.Aliases[s.readIndex()]; !ok {
		return fmt.Errorf("RAG ES 读别名缺失")
	}
	write, ok := index.Aliases[s.writeIndex()]
	if !ok || !write.IsWriteIndex {
		return fmt.Errorf("RAG ES 写别名缺失或未标记唯一可写索引")
	}
	return nil
}

// CreateIndexIfMissing initializes ONLY the new versioned RAG index.
// It does not touch the production files index and never runs implicitly on Search.
func (s *RAGChunkIndexService) CreateIndexIfMissing(ctx context.Context) error {
	if err := s.available(); err != nil {
		return err
	}
	index := s.physicalIndex()
	exists, err := s.client.Indices.Exists([]string{index}, s.client.Indices.Exists.WithContext(ctx))
	if err != nil {
		return err
	}
	exists.Body.Close()
	if exists.StatusCode == 200 {
		return s.VerifyIndexReady(ctx)
	}
	if exists.StatusCode != 404 {
		return fmt.Errorf("检查 RAG 索引失败: %s", exists.Status())
	}
	mapping := buildRAGChunkIndexMapping()
	mapping["aliases"] = map[string]interface{}{s.readIndex(): map[string]interface{}{}, s.writeIndex(): map[string]interface{}{"is_write_index": true}}
	payload, err := json.Marshal(mapping)
	if err != nil {
		return err
	}
	resp, err := s.client.Indices.Create(index, s.client.Indices.Create.WithContext(ctx), s.client.Indices.Create.WithBody(bytes.NewReader(payload)))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.IsError() {
		return fmt.Errorf("创建 RAG 分片索引失败: %s", resp.Status())
	}
	return nil
}

// ragQueryIdentifiers extracts identifier-like tokens (letters+digits) from a
// natural-language query. Pure numbers and pure words are ignored to avoid
// over-boosting common terms.
func ragQueryIdentifiers(query string) []string {
	matches := ragQueryIdentifierPattern.FindAllString(query, -1)
	out := make([]string, 0, len(matches))
	seen := make(map[string]struct{}, len(matches))
	for _, token := range matches {
		if len(out) >= 8 {
			break
		}
		hasLetter, hasDigit := false, false
		for _, r := range token {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				hasLetter = true
			}
			if r >= '0' && r <= '9' {
				hasDigit = true
			}
		}
		if !hasLetter || !hasDigit {
			continue
		}
		if _, ok := seen[token]; ok {
			continue
		}
		seen[token] = struct{}{}
		out = append(out, token)
	}
	return out
}

var ragQueryIdentifierPattern = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9/_-]{5,}`)

// RAGChunkQueryMaxLibraryTerms and RAGChunkQueryMaxFileTerms bound the ES
// terms filter size. Beyond the cap, the query omits that terms filter and
// hydration enforces exact scope membership in Go.
const (
	RAGChunkQueryMaxLibraryTerms = 200
	RAGChunkQueryMaxFileTerms    = 500
	ragChunkExpansionMaxTerms    = 4
)

func buildRAGChunkFilters(req RAGChunkSearchRequest) []interface{} {
	filters := []interface{}{
		map[string]interface{}{"term": map[string]interface{}{"eid": req.Eid}},
		map[string]interface{}{"term": map[string]interface{}{"status": "enabled"}},
		map[string]interface{}{"term": map[string]interface{}{"knowledge_chunk_status": "enabled"}},
	}
	if n := len(req.LibraryIDs); n > 0 && n <= RAGChunkQueryMaxLibraryTerms {
		filters = append(filters, map[string]interface{}{"terms": map[string]interface{}{"library_id": req.LibraryIDs}})
	}
	if n := len(req.FileIDs); n > 0 && n <= RAGChunkQueryMaxFileTerms {
		filters = append(filters, map[string]interface{}{"terms": map[string]interface{}{"file_id": req.FileIDs}})
	}
	if len(req.ChunkTypes) > 0 {
		filters = append(filters, map[string]interface{}{"terms": map[string]interface{}{"chunk_type": req.ChunkTypes}})
	}
	return filters
}

func buildRAGChunkQuery(req RAGChunkSearchRequest) map[string]interface{} {
	filters := buildRAGChunkFilters(req)
	contentShould := []interface{}{
		map[string]interface{}{"match": map[string]interface{}{"content": map[string]interface{}{"query": req.Query, "boost": 3}}},
		map[string]interface{}{"match": map[string]interface{}{"search_keywords": map[string]interface{}{"query": req.Query, "boost": 2}}},
	}
	if len(req.Keywords) > 8 {
		req.Keywords = req.Keywords[:8]
	}
	for _, keyword := range req.Keywords {
		keyword = strings.TrimSpace(keyword)
		if keyword != "" && len(keyword) <= 256 {
			contentShould = append(contentShould, map[string]interface{}{"match_phrase": map[string]interface{}{"content": map[string]interface{}{"query": keyword, "boost": 4}}})
		}
	}
	// Identifier-like tokens (project codes, standard numbers, model names)
	// are weak in embedding space but exact in the index. Phrase-boost them so
	// a natural question containing the code does not get diluted by CJK unigrams.
	for _, identifier := range ragQueryIdentifiers(req.Query) {
		contentShould = append(contentShould, map[string]interface{}{"match_phrase": map[string]interface{}{"content": map[string]interface{}{"query": identifier, "boost": 6}}})
	}
	fileNameShould := []interface{}{
		map[string]interface{}{"match": map[string]interface{}{"file_name": map[string]interface{}{"query": req.Query, "boost": 0.3}}},
	}
	for _, code := range common.ExtractStandardCodes(req.Query) {
		contentShould = append(contentShould,
			buildStandardCodeESClause("content", code, 6),
			buildStandardCodeESClause("search_keywords", code, 4),
		)
		fileNameShould = append(fileNameShould, buildStandardCodeESClause("file_name", code, 1.5))
	}
	return map[string]interface{}{
		"_source": []string{"eid", "file_id", "library_id", "retrieval_chunk_id", "knowledge_chunk_id", "content_hash"},
		"query": map[string]interface{}{"bool": map[string]interface{}{
			"filter": filters,
			"must":   []interface{}{map[string]interface{}{"bool": map[string]interface{}{"should": contentShould, "minimum_should_match": 1}}},
			// A filename match may boost a chunk that already matches content,
			// but must never make every chunk in that file a lexical candidate.
			"should": fileNameShould,
		}},
		"sort": []interface{}{map[string]interface{}{"_score": "desc"}, map[string]interface{}{"retrieval_chunk_id": "asc"}},
	}
}

func buildRAGChunkExpansionQuery(req RAGChunkSearchRequest, term string) map[string]interface{} {
	// Require the expansion in the body or search keywords. The original
	// question and file name can improve rank but cannot satisfy the match.
	return map[string]interface{}{
		"_source": []string{"eid", "file_id", "library_id", "retrieval_chunk_id", "knowledge_chunk_id", "content_hash"},
		"sort":    []interface{}{map[string]interface{}{"_score": "desc"}, map[string]interface{}{"retrieval_chunk_id": "asc"}},
		"query": map[string]interface{}{"bool": map[string]interface{}{
			"filter": buildRAGChunkFilters(req),
			"must": []interface{}{map[string]interface{}{"multi_match": map[string]interface{}{
				"query": term, "fields": []string{"content", "search_keywords"}, "type": "phrase",
			}}},
			"should": []interface{}{map[string]interface{}{"multi_match": map[string]interface{}{
				"query": req.Query, "fields": []string{"file_name^5", "content^3", "search_keywords^2"},
			}}},
		}},
	}
}

// buildStandardCodeESClause 在默认 standard 分词下兼容标准号分隔/粘连/分卷写法：
// 如查询 GB20801 可命中 GB/T 20801、GB/T 20801.1、GB/T 20801.5、GB/T20801.1、GBT20801 等。
func buildStandardCodeESClause(field string, code common.StandardCode, boost float64) map[string]interface{} {
	numToken := code.NumberToken()
	numberClauses := []interface{}{
		map[string]interface{}{"term": map[string]interface{}{field: numToken}},
	}
	if code.Part == "" {
		numberClauses = append(numberClauses, map[string]interface{}{"prefix": map[string]interface{}{field: code.Number + "."}})
	}
	for _, qual := range code.QualifierTokens() {
		numberClauses = append(numberClauses, map[string]interface{}{"term": map[string]interface{}{field: qual + numToken}})
		if code.Part == "" {
			numberClauses = append(numberClauses, map[string]interface{}{"prefix": map[string]interface{}{field: qual + code.Number + "."}})
		}
	}

	prefixTerms := code.PrefixTerms()
	branches := []interface{}{
		map[string]interface{}{"bool": map[string]interface{}{
			"must": []interface{}{
				map[string]interface{}{"terms": map[string]interface{}{field: prefixTerms}},
				map[string]interface{}{"bool": map[string]interface{}{"should": numberClauses, "minimum_should_match": 1}},
			},
		}},
	}
	for _, pt := range prefixTerms {
		branches = append(branches, map[string]interface{}{"term": map[string]interface{}{field: pt + numToken}})
		if code.Part == "" {
			branches = append(branches, map[string]interface{}{"prefix": map[string]interface{}{field: pt + code.Number + "."}})
		}
	}
	return map[string]interface{}{"bool": map[string]interface{}{
		"should":               branches,
		"minimum_should_match": 1,
		"boost":                boost,
	}}
}
func (s *RAGChunkIndexService) available() error {
	if s == nil || s.client == nil || s.client.Client == nil || s.client.IsDisabled() {
		return errors.New("RAG Elasticsearch 不可用")
	}
	return nil
}
func (s *RAGChunkIndexService) Search(ctx context.Context, req RAGChunkSearchRequest) ([]RAGChunkHit, error) {
	if err := s.available(); err != nil {
		return nil, err
	}
	if req.Eid <= 0 || strings.TrimSpace(req.Query) == "" {
		return []RAGChunkHit{}, nil
	}
	if req.Limit <= 0 {
		req.Limit = 30
	}
	if req.Limit > 500 {
		req.Limit = 500
	}
	if req.Offset < 0 {
		req.Offset = 0
	}
	if req.Offset > 5000 {
		req.Offset = 5000
	}
	body, err := json.Marshal(buildRAGChunkQuery(req))
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Search(s.client.Search.WithContext(ctx), s.client.Search.WithIndex(s.readIndex()), s.client.Search.WithBody(bytes.NewReader(body)), s.client.Search.WithFrom(req.Offset), s.client.Search.WithSize(req.Limit))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.IsError() {
		return nil, fmt.Errorf("ES 分片召回失败: %s", resp.Status())
	}
	var result struct {
		Hits struct {
			Hits []struct {
				Score  float64     `json:"_score"`
				Source RAGChunkHit `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&result); err != nil {
		return nil, err
	}
	hits := make([]RAGChunkHit, 0, len(result.Hits.Hits))
	for _, entry := range result.Hits.Hits {
		hit := entry.Source
		hit.Score = entry.Score
		if hit.Eid != req.Eid || hit.RetrievalChunkID <= 0 || hit.KnowledgeChunkID <= 0 || hit.FileID <= 0 || hit.LibraryID <= 0 {
			continue
		}
		hits = append(hits, hit)
	}
	return hits, nil
}

// SearchExpansions runs one required-term query per expansion in one _msearch.
// Results retain their per-term order so callers can interleave them fairly.
func (s *RAGChunkIndexService) SearchExpansions(ctx context.Context, req RAGChunkSearchRequest, terms []string) ([][]RAGChunkHit, error) {
	if err := s.available(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.Eid <= 0 || strings.TrimSpace(req.Query) == "" || len(terms) == 0 {
		return nil, nil
	}
	cleanTerms := make([]string, 0, len(terms))
	seenTerms := make(map[string]struct{}, len(terms))
	for _, term := range terms {
		term = strings.TrimSpace(term)
		if term == "" || len(term) > 256 {
			continue
		}
		if _, exists := seenTerms[term]; exists {
			continue
		}
		seenTerms[term] = struct{}{}
		cleanTerms = append(cleanTerms, term)
		if len(cleanTerms) == ragChunkExpansionMaxTerms {
			break
		}
	}
	if len(cleanTerms) == 0 {
		return nil, nil
	}
	if req.Limit <= 0 {
		req.Limit = 12
	}
	if req.Limit > 60 {
		req.Limit = 60
	}
	// Bound aggregate ES hits while keeping at least one candidate per term.
	maxTotal := req.Limit * 3
	if maxTotal < len(cleanTerms) {
		maxTotal = len(cleanTerms)
	}
	perTerm := maxTotal / len(cleanTerms)
	if perTerm < 1 {
		perTerm = 1
	}
	var body bytes.Buffer
	for _, term := range cleanTerms {
		header, err := json.Marshal(map[string]interface{}{"index": s.readIndex()})
		if err != nil {
			return nil, err
		}
		query := buildRAGChunkExpansionQuery(req, term)
		query["size"] = perTerm
		queryBody, err := json.Marshal(query)
		if err != nil {
			return nil, err
		}
		body.Write(header)
		body.WriteByte('\n')
		body.Write(queryBody)
		body.WriteByte('\n')
	}
	resp, err := s.client.Msearch(bytes.NewReader(body.Bytes()), s.client.Msearch.WithContext(ctx))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.IsError() {
		return nil, fmt.Errorf("ES 扩展分片召回失败: %s", resp.Status())
	}
	var result struct {
		Responses []struct {
			Status int             `json:"status"`
			Error  json.RawMessage `json:"error"`
			Hits   struct {
				Hits []struct {
					Score  float64     `json:"_score"`
					Source RAGChunkHit `json:"_source"`
				} `json:"hits"`
			} `json:"hits"`
		} `json:"responses"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&result); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(result.Responses) != len(cleanTerms) {
		return nil, fmt.Errorf("ES 扩展分片召回响应数量不匹配: expected=%d actual=%d", len(cleanTerms), len(result.Responses))
	}
	results := make([][]RAGChunkHit, len(cleanTerms))
	succeeded := 0
	for i, response := range result.Responses {
		if response.Status >= 400 || len(response.Error) > 0 && string(response.Error) != "null" {
			continue
		}
		succeeded++
		for _, entry := range response.Hits.Hits {
			hit := entry.Source
			hit.Score = entry.Score
			if hit.Eid == req.Eid && hit.RetrievalChunkID > 0 && hit.KnowledgeChunkID > 0 && hit.FileID > 0 && hit.LibraryID > 0 {
				results[i] = append(results[i], hit)
			}
		}
	}
	if succeeded == 0 {
		return nil, fmt.Errorf("ES 扩展分片召回全部子查询失败")
	}
	return results, nil
}
func (s *RAGChunkIndexService) BulkUpsert(ctx context.Context, docs []RAGChunkDocument) error {
	if len(docs) == 0 {
		return nil
	}
	if err := s.available(); err != nil {
		return err
	}
	var body bytes.Buffer
	for _, doc := range docs {
		if doc.Eid <= 0 || doc.RetrievalChunkID <= 0 || doc.KnowledgeChunkID <= 0 || doc.FileID <= 0 {
			return fmt.Errorf("无效 ES 检索分片标识: %+v", doc)
		}
		if strings.TrimSpace(doc.ContentHash) == "" {
			return fmt.Errorf("ES 检索分片缺少内容版本哈希: eid=%d retrieval_chunk_id=%d", doc.Eid, doc.RetrievalChunkID)
		}
		meta := map[string]interface{}{"index": map[string]interface{}{"_index": s.writeIndex(), "_id": RAGChunkDocumentID(doc.Eid, doc.RetrievalChunkID)}}
		b, _ := json.Marshal(meta)
		body.Write(b)
		body.WriteByte('\n')
		b, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		body.Write(b)
		body.WriteByte('\n')
	}
	return s.bulk(ctx, &body, len(docs))
}
func (s *RAGChunkIndexService) BulkDelete(ctx context.Context, eid int64, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	if err := s.available(); err != nil {
		return err
	}
	var body bytes.Buffer
	for _, id := range ids {
		if eid <= 0 || id <= 0 {
			return fmt.Errorf("无效 ES 检索分片删除标识")
		}
		b, _ := json.Marshal(map[string]interface{}{"delete": map[string]interface{}{"_index": s.writeIndex(), "_id": RAGChunkDocumentID(eid, id)}})
		body.Write(b)
		body.WriteByte('\n')
	}
	return s.bulk(ctx, &body, len(ids))
}
func (s *RAGChunkIndexService) bulk(ctx context.Context, body *bytes.Buffer, expectedItems int) error {
	resp, err := s.client.Bulk(body, s.client.Bulk.WithContext(ctx))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.IsError() {
		return fmt.Errorf("ES 分片 Bulk 请求失败: %s", resp.Status())
	}
	var result struct {
		Errors bool `json:"errors"`
		Items  []map[string]struct {
			Status int             `json:"status"`
			Error  json.RawMessage `json:"error"`
		} `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&result); err != nil {
		return err
	}
	if len(result.Items) != expectedItems {
		return fmt.Errorf("ES Bulk 响应项目数量不匹配: expected=%d actual=%d", expectedItems, len(result.Items))
	}
	hasItemFailure := false
	for _, item := range result.Items {
		if len(item) != 1 {
			return fmt.Errorf("ES Bulk 响应包含无效操作项: %+v", item)
		}
		for action, entry := range item {
			if entry.Status < 200 || entry.Status >= 300 {
				hasItemFailure = true
				if action == "delete" && entry.Status == 404 {
					continue
				}
				return fmt.Errorf("ES Bulk 分片操作失败: action=%s,status=%d,error=%s", action, entry.Status, entry.Error)
			}
		}
	}
	if result.Errors && !hasItemFailure {
		return fmt.Errorf("ES Bulk 响应 errors=true，但未返回对应失败项目")
	}
	return nil
}

// ListFileChunkIDs enumerates existing ES IDs for authoritative file-state reconciliation.
// Search after pagination avoids an arbitrary fixed file-size cap.
func (s *RAGChunkIndexService) ListFileChunkIDs(ctx context.Context, eid, fileID int64) ([]int64, error) {
	if err := s.available(); err != nil {
		return nil, err
	}
	if eid <= 0 || fileID <= 0 {
		return nil, fmt.Errorf("企业或文件 ID 无效")
	}
	out := make([]int64, 0)
	var after interface{}
	for {
		query := map[string]interface{}{
			"_source": []string{"eid", "file_id", "retrieval_chunk_id"},
			"query": map[string]interface{}{"bool": map[string]interface{}{"filter": []interface{}{
				map[string]interface{}{"term": map[string]interface{}{"eid": eid}},
				map[string]interface{}{"term": map[string]interface{}{"file_id": fileID}},
			}}},
			"sort": []interface{}{map[string]interface{}{"retrieval_chunk_id": "asc"}},
			"size": 500,
		}
		if after != nil {
			query["search_after"] = []interface{}{after}
		}
		b, _ := json.Marshal(query)
		resp, err := s.client.Search(s.client.Search.WithContext(ctx), s.client.Search.WithIndex(s.readIndex()), s.client.Search.WithBody(bytes.NewReader(b)))
		if err != nil {
			return nil, err
		}
		if resp.IsError() {
			resp.Body.Close()
			return nil, fmt.Errorf("ES 文件分片枚举失败: %s", resp.Status())
		}
		var page struct {
			Hits struct {
				Hits []struct {
					Source struct {
						Eid              int64 `json:"eid"`
						FileID           int64 `json:"file_id"`
						RetrievalChunkID int64 `json:"retrieval_chunk_id"`
					} `json:"_source"`
					Sort []interface{} `json:"sort"`
				} `json:"hits"`
			} `json:"hits"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		hits := page.Hits.Hits
		for _, hit := range hits {
			if hit.Source.Eid == eid && hit.Source.FileID == fileID && hit.Source.RetrievalChunkID > 0 {
				out = append(out, hit.Source.RetrievalChunkID)
			}
		}
		if len(hits) < 500 {
			return out, nil
		}
		if len(hits[len(hits)-1].Sort) == 0 {
			return nil, fmt.Errorf("ES 枚举分片缺少 search_after 游标")
		}
		after = hits[len(hits)-1].Sort[0]
		if len(out) > 500000 {
			return nil, fmt.Errorf("ES 单文件分片超过安全上限")
		}
	}
}
