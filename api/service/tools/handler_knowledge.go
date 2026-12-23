package tools

import (
	"context"
	"fmt"
	"strings"
)

// KnowledgeToolRuntime 由 relay 层按当前请求与用户权限注入到 ctx，
// 使 service/tools 可以在不反向依赖 controller/relay 的前提下执行带权限隔离的知识工具。
type KnowledgeToolRuntime interface {
	SearchKnowledgeBase(ctx context.Context, queries []string, topK int, libraryHint string, fileRefs []string) (*ToolResult, error)
	ReadDocumentSection(ctx context.Context, fileRef string, aroundChunkRef string, window int, keyword string) (*ToolResult, error)
	SearchWiki(ctx context.Context, query string, topK int) (*ToolResult, error)
	ListKnowledgeFiles(ctx context.Context, keyword string, limit int, orderBy string, offset int) (*ToolResult, error)
	BatchExtractDocuments(ctx context.Context, fileRefs []string, extractionGoal string, keyword string, orderBy string) (*ToolResult, error)
}

// WithKnowledgeToolRuntime 将请求级知识库检索运行时注入到工具执行上下文中。
func WithKnowledgeToolRuntime(ctx context.Context, rt KnowledgeToolRuntime) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if rt == nil {
		return ctx
	}
	return context.WithValue(ctx, KnowledgeToolRuntimeKey, rt)
}

func getKnowledgeToolRuntime(ctx context.Context) (KnowledgeToolRuntime, error) {
	if ctx == nil {
		return nil, fmt.Errorf("缺少请求上下文，知识检索工具不可用")
	}
	rt, ok := ctx.Value(KnowledgeToolRuntimeKey).(KnowledgeToolRuntime)
	if !ok || rt == nil {
		return nil, fmt.Errorf("当前会话未挂载知识库检索运行时")
	}
	return rt, nil
}

func executeSearchKnowledgeBase(ctx context.Context, args map[string]interface{}) (*ToolResult, error) {
	rt, err := getKnowledgeToolRuntime(ctx)
	if err != nil {
		return &ToolResult{Output: err.Error(), ExitCode: 0}, nil
	}
	var parsed struct {
		Query       string   `json:"query"`
		Queries     []string `json:"queries"`
		TopK        int      `json:"top_k"`
		LibraryHint string   `json:"library_hint"`
		FileIDs     []string `json:"file_ids"`
	}
	if err := parseArgs(args, &parsed); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}

	queries := make([]string, 0, len(parsed.Queries)+1)
	seen := make(map[string]struct{})
	addQuery := func(q string) {
		q = strings.TrimSpace(q)
		if q == "" {
			return
		}
		if _, ok := seen[q]; ok {
			return
		}
		seen[q] = struct{}{}
		queries = append(queries, q)
	}
	for _, q := range parsed.Queries {
		addQuery(q)
		if len(queries) >= 4 {
			break
		}
	}
	if len(queries) < 4 {
		addQuery(parsed.Query)
	}
	if len(queries) == 0 {
		return nil, fmt.Errorf("queries 或 query 不能为空")
	}

	topK := parsed.TopK
	if topK <= 0 {
		topK = 8
	}
	if topK > 15 {
		topK = 15
	}
	seenFiles := make(map[string]struct{}, len(parsed.FileIDs))
	fileRefs := make([]string, 0, len(parsed.FileIDs))
	for _, ref := range parsed.FileIDs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		if _, ok := seenFiles[ref]; ok {
			continue
		}
		seenFiles[ref] = struct{}{}
		fileRefs = append(fileRefs, ref)
		if len(fileRefs) >= 50 {
			break
		}
	}
	return rt.SearchKnowledgeBase(ctx, queries, topK, strings.TrimSpace(parsed.LibraryHint), fileRefs)
}

func executeReadDocumentSection(ctx context.Context, args map[string]interface{}) (*ToolResult, error) {
	rt, err := getKnowledgeToolRuntime(ctx)
	if err != nil {
		return &ToolResult{Output: err.Error(), ExitCode: 0}, nil
	}
	var parsed struct {
		FileID        string `json:"file_id"`
		SourceID      string `json:"source_id"`
		AroundChunkID string `json:"around_chunk_id"`
		Window        int    `json:"window"`
		Keyword       string `json:"keyword"`
	}
	if err := parseArgs(args, &parsed); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}

	fileRef := strings.TrimSpace(parsed.FileID)
	if fileRef == "" {
		fileRef = strings.TrimSpace(parsed.SourceID)
	}
	if fileRef == "" {
		return nil, fmt.Errorf("file_id 或 source_id 不能为空")
	}

	window := parsed.Window
	if window <= 0 {
		window = 2
	}
	if window > 4 {
		window = 4
	}
	return rt.ReadDocumentSection(ctx, fileRef, strings.TrimSpace(parsed.AroundChunkID), window, strings.TrimSpace(parsed.Keyword))
}

func executeSearchWiki(ctx context.Context, args map[string]interface{}) (*ToolResult, error) {
	rt, err := getKnowledgeToolRuntime(ctx)
	if err != nil {
		return &ToolResult{Output: err.Error(), ExitCode: 0}, nil
	}
	var parsed struct {
		Query string `json:"query"`
		TopK  int    `json:"top_k"`
	}
	if err := parseArgs(args, &parsed); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	query := strings.TrimSpace(parsed.Query)
	if query == "" {
		return nil, fmt.Errorf("query 不能为空")
	}
	topK := parsed.TopK
	if topK <= 0 {
		topK = 6
	}
	if topK > 15 {
		topK = 15
	}
	return rt.SearchWiki(ctx, query, topK)
}

func normalizeListKnowledgeFilesOrderBy(orderBy string) string {
	switch strings.ToLower(strings.TrimSpace(orderBy)) {
	case "time_asc":
		return "time_asc"
	case "name_asc":
		return "name_asc"
	case "name_desc":
		return "name_desc"
	default:
		return "time_desc"
	}
}

func executeListKnowledgeFiles(ctx context.Context, args map[string]interface{}) (*ToolResult, error) {
	rt, err := getKnowledgeToolRuntime(ctx)
	if err != nil {
		return &ToolResult{Output: err.Error(), ExitCode: 0}, nil
	}
	var parsed struct {
		Keyword string `json:"keyword"`
		Limit   int    `json:"limit"`
		OrderBy string `json:"order_by"`
		Offset  int    `json:"offset"`
	}
	if err := parseArgs(args, &parsed); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	keyword := strings.TrimSpace(parsed.Keyword)
	limit := parsed.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 50 {
		limit = 50
	}
	offset := parsed.Offset
	if offset < 0 {
		offset = 0
	}
	orderBy := normalizeListKnowledgeFilesOrderBy(parsed.OrderBy)
	return rt.ListKnowledgeFiles(ctx, keyword, limit, orderBy, offset)
}

func executeBatchExtractDocuments(ctx context.Context, args map[string]interface{}) (*ToolResult, error) {
	rt, err := getKnowledgeToolRuntime(ctx)
	if err != nil {
		return &ToolResult{Output: err.Error(), ExitCode: 0}, nil
	}
	var parsed struct {
		FileIDs        []string `json:"file_ids"`
		ExtractionGoal string   `json:"extraction_goal"`
		Keyword        string   `json:"keyword"`
		OrderBy        string   `json:"order_by"`
	}
	if err := parseArgs(args, &parsed); err != nil {
		return nil, fmt.Errorf("参数解析失败: %w", err)
	}
	goal := strings.TrimSpace(parsed.ExtractionGoal)
	if goal == "" {
		return nil, fmt.Errorf("extraction_goal 不能为空")
	}
	seen := make(map[string]struct{}, len(parsed.FileIDs))
	fileRefs := make([]string, 0, len(parsed.FileIDs))
	for _, ref := range parsed.FileIDs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		if _, exists := seen[ref]; exists {
			continue
		}
		seen[ref] = struct{}{}
		fileRefs = append(fileRefs, ref)
		if len(fileRefs) >= 50 {
			break
		}
	}
	if len(fileRefs) == 0 {
		return nil, fmt.Errorf("file_ids 不能为空")
	}
	orderBy := "time_asc"
	if strings.EqualFold(strings.TrimSpace(parsed.OrderBy), "time_desc") {
		orderBy = "time_desc"
	}
	return rt.BatchExtractDocuments(ctx, fileRefs, goal, strings.TrimSpace(parsed.Keyword), orderBy)
}
