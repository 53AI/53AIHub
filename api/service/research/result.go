package research

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
)

type ResearchResult struct {
	SchemaVersion    string                   `json:"schema_version"`
	Delivery         ResearchDeliveryMetadata `json:"delivery,omitempty"`
	RunStatus        string                   `json:"run_status"`
	ResearchWindow   ResearchWindow           `json:"research_window"`
	ExecutiveSummary string                   `json:"executive_summary"`
	ReportMarkdown   string                   `json:"report_markdown"`
	Events           []ResearchEvent          `json:"events"`
	Evidence         []ResearchEvidence       `json:"evidence"`
	Notification     NotificationAdvice       `json:"notification_recommendation"`
	SearchSummary    ResearchSearchSummary    `json:"search_summary"`
	DirectMarkdown   bool                     `json:"direct_markdown,omitempty"`
}

type ResearchDeliveryMetadata struct {
	Version       string `json:"version"`
	Source        string `json:"source"`
	FileName      string `json:"file_name"`
	Status        string `json:"status"`
	ArtifactID    string `json:"artifact_id"`
	PayloadLength int    `json:"payload_length"`
	PayloadSHA256 string `json:"payload_sha256"`
}

type ResearchWindow struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone"`
}

type ResearchEvent struct {
	EventKey          string   `json:"event_key"`
	Title             string   `json:"title"`
	EntityNames       []string `json:"entity_names"`
	EventType         string   `json:"event_type"`
	EventTime         *string  `json:"event_time"`
	ChangeType        string   `json:"change_type"`
	UpdateOfEventKey  *string  `json:"update_of_event_key"`
	FactStatus        string   `json:"fact_status"`
	Importance        string   `json:"importance"`
	FactSummary       string   `json:"fact_summary"`
	ImpactAnalysis    string   `json:"impact_analysis"`
	RecommendedAction string   `json:"recommended_action"`
	FollowUpSignals   []string `json:"follow_up_signals"`
	SourceIDs         []string `json:"source_ids"`
}

type ResearchEvidence struct {
	SourceID       string  `json:"source_id"`
	URL            string  `json:"url"`
	Title          string  `json:"title"`
	Publisher      string  `json:"publisher"`
	PublishedAt    *string `json:"published_at"`
	RetrievedAt    string  `json:"retrieved_at"`
	SourceType     string  `json:"source_type"`
	EvidenceStatus string  `json:"evidence_status"`
	Excerpt        string  `json:"excerpt"`
}

type NotificationAdvice struct {
	Notify bool   `json:"notify"`
	Reason string `json:"reason"`
}

type ResearchSearchSummary struct {
	Queries        []string `json:"queries"`
	SourcesChecked int      `json:"sources_checked"`
	Limitations    []string `json:"limitations"`
}

// ResearchCandidateResult is the compact agent contract; source IDs and the final report belong to code.
type ResearchCandidateResult struct {
	ExecutiveSummary string                  `json:"executive_summary"`
	RunStatus        string                  `json:"run_status"`
	SearchQueries    []string                `json:"search_queries"`
	SourcesChecked   int                     `json:"sources_checked"`
	Limitations      []string                `json:"limitations"`
	Facts            []ResearchFactCandidate `json:"facts"`
	DirectMarkdown   string                  `json:"-"`
}

type ResearchFactCandidate struct {
	Title             string                      `json:"title"`
	EntityNames       []string                    `json:"entity_names"`
	EventType         string                      `json:"event_type"`
	EventTime         *string                     `json:"event_time"`
	ChangeType        string                      `json:"change_type"`
	UpdateOfEventKey  *string                     `json:"update_of_event_key"`
	FactStatus        string                      `json:"fact_status"`
	Importance        string                      `json:"importance"`
	FactSummary       string                      `json:"fact_summary"`
	ImpactAnalysis    string                      `json:"impact_analysis"`
	RecommendedAction string                      `json:"recommended_action"`
	FollowUpSignals   []string                    `json:"follow_up_signals"`
	Evidence          []ResearchEvidenceCandidate `json:"evidence"`
}

type ResearchEvidenceCandidate struct {
	URL            string  `json:"url"`
	Title          string  `json:"title"`
	Publisher      string  `json:"publisher"`
	PublishedAt    *string `json:"published_at"`
	RetrievedAt    string  `json:"retrieved_at"`
	SourceType     string  `json:"source_type"`
	EvidenceStatus string  `json:"evidence_status"`
	Excerpt        string  `json:"excerpt"`
}

// directResearchMarkdown 识别模型直出的中文研报。
// 报告结构随内容自由组织，不要求固定小节标题；有 Markdown 排版结构
// （标题行，或至少两行强调/引用/列表）且篇幅足够即视为报告，
// 避免把 "line 1089"、自言自语、乱码或 JSON 候选误判为直出报告。返回剥离围栏后的正文。
func directResearchMarkdown(content string) string {
	text := strings.TrimSpace(content)
	if strings.HasPrefix(text, "```") {
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			text = text[nl+1:]
		}
		text = strings.TrimSuffix(strings.TrimSpace(text), "```")
		text = strings.TrimSpace(text)
	}
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		return ""
	}
	if utf8.RuneCountInString(text) < 80 {
		return ""
	}
	if !containsMarkdownStructure(text) {
		return ""
	}
	return text
}

// containsMarkdownStructure 判断正文是否具备 Markdown 排版结构：
// 有标题行（# 开头且后跟空格），或至少两行强调/引用/列表（**、> 、- 、1. ）。
// 纯散文自言自语与乱码没有这些结构线，不会被误判为报告。
func containsMarkdownStructure(text string) bool {
	structured := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		trimmed := strings.TrimLeft(line, "#")
		if len(trimmed) < len(line) && strings.HasPrefix(trimmed, " ") {
			return true
		}
		switch {
		case strings.HasPrefix(line, "> "), strings.HasPrefix(line, "- "), strings.HasPrefix(line, "* "):
			structured++
		case strings.Contains(line, "**"):
			structured++
		case isMarkdownOrderedListLine(line):
			structured++
		}
		if structured >= 2 {
			return true
		}
	}
	return false
}

// extractDirectMarkdownSummary 从直出 Markdown 研报提炼单行摘要：
// 优先取第一个非标题的正文段落行（跳过列表项与元信息键值行），
// 没有正文行时再接受列表项，最后回退整篇正文。
func extractDirectMarkdownSummary(markdown string) string {
	lines := strings.Split(markdown, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "|") {
			continue
		}
		if isMarkdownOrderedListLine(line) {
			continue
		}
		return line
	}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		return strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "- "), "* "))
	}
	return markdown
}

func isMarkdownOrderedListLine(line string) bool {
	for i := 0; i < len(line) && line[i] >= '0' && line[i] <= '9'; i++ {
		if i+1 < len(line) && line[i+1] == '.' {
			return i+2 < len(line) && line[i+2] == ' '
		}
	}
	return false
}

func AssembleResearchResult(ctx context.Context, candidate ResearchCandidateResult, window ResearchWindow) (*ResearchResult, error) {
	if markdown := strings.TrimSpace(candidate.DirectMarkdown); markdown != "" {
		notificationReason := "研究结果由模型直出 Markdown 报告。"
		if candidate.RunStatus == "no_change" {
			notificationReason = "研究窗口内无实质变化，输出直出 Markdown 报告。"
		}
		summary := extractDirectMarkdownSummary(markdown)
		runStatus := strings.TrimSpace(candidate.RunStatus)
		if runStatus == "" {
			runStatus = "success"
		}
		result := &ResearchResult{
			SchemaVersion: "1.1", RunStatus: runStatus, ResearchWindow: window,
			ExecutiveSummary: summary, ReportMarkdown: markdown,
			Events: []ResearchEvent{}, Evidence: []ResearchEvidence{},
			Notification: NotificationAdvice{Reason: notificationReason},
			SearchSummary: ResearchSearchSummary{Queries: candidate.SearchQueries, SourcesChecked: candidate.SourcesChecked, Limitations: candidate.Limitations},
			DirectMarkdown: true,
		}
		if len(result.SearchSummary.Queries) == 0 {
			result.SearchSummary.Queries = []string{"continuous-research"}
		}
		if err := ValidateResearchResult(ctx, result); err != nil {
			return nil, err
		}
		return result, nil
	}
	result := &ResearchResult{SchemaVersion: "1.1", RunStatus: candidate.RunStatus, ResearchWindow: window, ExecutiveSummary: strings.TrimSpace(candidate.ExecutiveSummary), Events: make([]ResearchEvent, 0, len(candidate.Facts)), Evidence: make([]ResearchEvidence, 0), Notification: NotificationAdvice{Reason: "研究结果已按候选事实与证据组装。"}, SearchSummary: ResearchSearchSummary{Queries: candidate.SearchQueries, SourcesChecked: candidate.SourcesChecked, Limitations: candidate.Limitations}}
	now := window.End
	for i, fact := range candidate.Facts {
		if len(fact.Evidence) == 0 {
			return nil, fmt.Errorf("facts[%d].evidence must contain at least one source", i)
		}
		ids := make([]string, 0, len(fact.Evidence))
		for _, evidence := range fact.Evidence {
			id := fmt.Sprintf("S%d", len(result.Evidence)+1)
			ids = append(ids, id)
			if evidence.RetrievedAt == "" {
				evidence.RetrievedAt = now
			}
			result.Evidence = append(result.Evidence, ResearchEvidence{SourceID: id, URL: evidence.URL, Title: evidence.Title, Publisher: evidence.Publisher, PublishedAt: evidence.PublishedAt, RetrievedAt: evidence.RetrievedAt, SourceType: evidence.SourceType, EvidenceStatus: evidence.EvidenceStatus, Excerpt: evidence.Excerpt})
		}
		result.Events = append(result.Events, ResearchEvent{EventKey: CanonicalResearchEventKey(ResearchEvent{Title: fact.Title, EventType: fact.EventType, EntityNames: fact.EntityNames, EventTime: fact.EventTime}), Title: fact.Title, EntityNames: fact.EntityNames, EventType: fact.EventType, EventTime: fact.EventTime, ChangeType: fact.ChangeType, UpdateOfEventKey: fact.UpdateOfEventKey, FactStatus: fact.FactStatus, Importance: fact.Importance, FactSummary: fact.FactSummary, ImpactAnalysis: fact.ImpactAnalysis, RecommendedAction: fact.RecommendedAction, FollowUpSignals: fact.FollowUpSignals, SourceIDs: ids})
	}
	var report strings.Builder
	fmt.Fprintf(&report, "# 研究结果\n\n%s\n", result.ExecutiveSummary)
	for _, event := range result.Events {
		fmt.Fprintf(&report, "\n## %s\n\n%s\n\n**影响：** %s\n\n**建议：** %s\n\n来源：", event.Title, event.FactSummary, event.ImpactAnalysis, event.RecommendedAction)
		for _, id := range event.SourceIDs {
			for _, evidence := range result.Evidence {
				if evidence.SourceID == id {
					fmt.Fprintf(&report, " [%s](%s)", evidence.Title, evidence.URL)
				}
			}
		}
		report.WriteString("\n")
	}
	result.ReportMarkdown = report.String()
	if err := ValidateResearchResult(ctx, result); err != nil {
		return nil, err
	}
	return result, nil
}

func ParseResearchResult(ctx context.Context, content string) (*ResearchResult, error) {
	if len(content) > 4*1024*1024 {
		return nil, fmt.Errorf("research result exceeds 4 MiB")
	}
	// 模型偶发漏写末尾闭合括号：必须在候选提取前补齐，否则宽松解析会把
	// 内部平衡片段（如 search_summary）误当成完整结果，提前返回空对象。
	if repaired, changed := repairTruncatedJSONBrackets(content); changed {
		content = repaired
	}
	var result ResearchResult
	if parseErr := parseResearchResultObject(ctx, content, &result); parseErr != nil {
		return nil, fmt.Errorf("decode research result JSON: %w", parseErr)
	}
	if err := ValidateResearchResult(ctx, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// parseResearchResultObject 把 LLM 输出解析为单个研究对象。
// 模型偶发把单个结果对象包成数组（[{...}]）输出，此时按数组解析并在恰好一个元素时解包；
// 多元素数组视为异常，不静默取第一个。两条解析路径都走 common.ParseLLMJSONInto。
func parseResearchResultObject(ctx context.Context, content string, result *ResearchResult) error {
	// 研究交付由模型自由生成，常多写 schema 之外的说明字段（如 no_change_notes），
	// 这里忽略未知字段，只按已知结构校验，避免整份合法报告因多余字段被丢弃。
	firstErr := common.ParseLLMJSONInto(ctx, content, result, common.WithAllowUnknownFields())
	if firstErr == nil {
		return nil
	}
	var items []ResearchResult
	if arrayErr := common.ParseLLMJSONInto(ctx, content, &items, common.WithAllowUnknownFields()); arrayErr != nil {
		return firstErr
	}
	if len(items) != 1 {
		return fmt.Errorf("expected a single research result object, got %d array elements", len(items))
	}
	*result = items[0]
	return nil
}

// repairTruncatedJSONBrackets 补齐模型输出末尾缺失的右括号。
// 仅当结构完整（不在字符串/转义中）但括号栈非空时补闭合符；无法安全判断时不补。
func repairTruncatedJSONBrackets(content string) (string, bool) {
	runes := []rune(strings.TrimSpace(content))
	if len(runes) == 0 {
		return content, false
	}

	closers := make([]rune, 0, 8)
	inString, escaped := false, false
	for _, r := range runes {
		if inString {
			if escaped {
				escaped = false
			} else if r == '\\' {
				escaped = true
			} else if r == '"' {
				inString = false
			}
			continue
		}
		switch r {
		case '"':
			inString = true
		case '{':
			closers = append(closers, '}')
		case '[':
			closers = append(closers, ']')
		case '}', ']':
			if len(closers) > 0 {
				closers = closers[:len(closers)-1]
			}
		}
	}

	// 字符串被截断时补括号只会产生非法 JSON，跳过。
	if inString || len(closers) == 0 {
		return content, false
	}

	var builder strings.Builder
	builder.Grow(len(content) + len(closers))
	builder.WriteString(strings.TrimSpace(content))
	for i := len(closers) - 1; i >= 0; i-- {
		builder.WriteRune(closers[i])
	}
	return builder.String(), true
}

func ValidateResearchResult(ctx context.Context, result *ResearchResult) error {
	if result == nil {
		return fmt.Errorf("research result is nil")
	}
	if result.SchemaVersion != "1.0" && result.SchemaVersion != "1.1" {
		return fmt.Errorf("unsupported research result schema_version %q", result.SchemaVersion)
	}
	switch result.RunStatus {
	case "success", "partial", "no_change", "failed":
	default:
		return fmt.Errorf("invalid research run_status %q", result.RunStatus)
	}
	start, err := time.Parse(time.RFC3339, result.ResearchWindow.Start)
	if err != nil {
		return fmt.Errorf("research_window.start must be RFC3339: %w", err)
	}
	end, err := time.Parse(time.RFC3339, result.ResearchWindow.End)
	if err != nil {
		return fmt.Errorf("research_window.end must be RFC3339: %w", err)
	}
	if end.Before(start) {
		return fmt.Errorf("research_window.end must not be before start")
	}
	if strings.TrimSpace(result.ResearchWindow.Timezone) == "" {
		return fmt.Errorf("research_window.timezone is required")
	}
	if _, err := time.LoadLocation(result.ResearchWindow.Timezone); err != nil {
		return fmt.Errorf("research_window.timezone must be a valid IANA timezone: %w", err)
	}
	result.ReportMarkdown = strings.TrimSpace(result.ReportMarkdown)
	result.ExecutiveSummary = strings.TrimSpace(result.ExecutiveSummary)
	result.Notification.Reason = strings.TrimSpace(result.Notification.Reason)
	if strings.TrimSpace(result.ReportMarkdown) == "" {
		return fmt.Errorf("report_markdown is required")
	}
	if strings.TrimSpace(result.ExecutiveSummary) == "" {
		return fmt.Errorf("executive_summary is required")
	}
	if strings.TrimSpace(result.Notification.Reason) == "" {
		return fmt.Errorf("notification_recommendation.reason is required")
	}
	if len(result.SearchSummary.Queries) == 0 {
		return fmt.Errorf("search_summary.queries must contain the queries actually used")
	}
	for i := range result.SearchSummary.Queries {
		result.SearchSummary.Queries[i] = strings.TrimSpace(result.SearchSummary.Queries[i])
		if result.SearchSummary.Queries[i] == "" {
			return fmt.Errorf("search_summary.queries[%d] must not be empty", i)
		}
	}
	if len(result.ReportMarkdown) > 2*1024*1024 {
		return fmt.Errorf("report_markdown exceeds 2 MiB")
	}
	if len(result.Events) > 50 {
		return fmt.Errorf("research result contains more than 50 events")
	}
	if len(result.Evidence) > 200 {
		return fmt.Errorf("research result contains more than 200 evidence sources")
	}
	if result.SearchSummary.SourcesChecked < 0 {
		return fmt.Errorf("search_summary.sources_checked must not be negative")
	}

	evidenceByID := make(map[string]struct{}, len(result.Evidence))
	for i := range result.Evidence {
		evidence := &result.Evidence[i]
		evidence.SourceID = strings.TrimSpace(evidence.SourceID)
		evidence.URL = strings.TrimSpace(evidence.URL)
		evidence.RetrievedAt = strings.TrimSpace(evidence.RetrievedAt)
		evidence.Title = strings.TrimSpace(evidence.Title)
		evidence.Publisher = strings.TrimSpace(evidence.Publisher)
		evidence.Excerpt = strings.TrimSpace(evidence.Excerpt)
		if evidence.SourceID == "" {
			return fmt.Errorf("evidence[%d].source_id is required", i)
		}
		if len(evidence.SourceID) > 32 || len(evidence.URL) > 2048 || len(evidence.Title) > 512 || len(evidence.Publisher) > 255 {
			return fmt.Errorf("evidence[%d] exceeds a storage field limit", i)
		}
		if evidence.Title == "" || evidence.Publisher == "" || evidence.Excerpt == "" {
			return fmt.Errorf("evidence[%d] requires title, publisher and excerpt", i)
		}
		if _, exists := evidenceByID[evidence.SourceID]; exists {
			return fmt.Errorf("duplicate evidence source_id %q", evidence.SourceID)
		}
		evidenceByID[evidence.SourceID] = struct{}{}
		if _, err := NormalizeEvidenceURL(evidence.URL); err != nil {
			return fmt.Errorf("evidence[%d].url: %w", i, err)
		}
		if _, err := time.Parse(time.RFC3339, evidence.RetrievedAt); err != nil {
			return fmt.Errorf("evidence[%d].retrieved_at must be RFC3339: %w", i, err)
		}
		if evidence.PublishedAt != nil {
			publishedAt := strings.TrimSpace(*evidence.PublishedAt)
			if publishedAt == "" {
				evidence.PublishedAt = nil
			} else {
				*evidence.PublishedAt = publishedAt
				if _, err := parseISO8601(publishedAt); err != nil {
					return fmt.Errorf("evidence[%d].published_at must be ISO-8601 or null: %w", i, err)
				}
			}
		}
		switch evidence.SourceType {
		case "official", "media", "research", "community", "other":
		default:
			return fmt.Errorf("evidence[%d].source_type is invalid", i)
		}
		switch evidence.EvidenceStatus {
		case "primary", "corroborating", "unverified":
		default:
			return fmt.Errorf("evidence[%d].evidence_status is invalid", i)
		}
	}
	eventKeys := make(map[string]struct{}, len(result.Events))
	for i := range result.Events {
		event := &result.Events[i]
		event.EventKey = strings.TrimSpace(event.EventKey)
		event.Title = strings.TrimSpace(event.Title)
		event.EventType = strings.TrimSpace(event.EventType)
		event.FactSummary = strings.TrimSpace(event.FactSummary)
		event.ImpactAnalysis = strings.TrimSpace(event.ImpactAnalysis)
		event.RecommendedAction = strings.TrimSpace(event.RecommendedAction)
		if event.EventKey == "" || event.Title == "" {
			return fmt.Errorf("events[%d] requires event_key and title", i)
		}
		if len(event.EventKey) > 128 || len(event.Title) > 512 || len(event.EventType) > 64 {
			return fmt.Errorf("events[%d] exceeds a storage field limit", i)
		}
		if strings.TrimSpace(event.EventType) == "" || len(event.EntityNames) == 0 || strings.TrimSpace(event.FactSummary) == "" || strings.TrimSpace(event.ImpactAnalysis) == "" || strings.TrimSpace(event.RecommendedAction) == "" {
			return fmt.Errorf("events[%d] requires event_type, entity_names, fact_summary, impact_analysis and recommended_action", i)
		}
		for entityIndex := range event.EntityNames {
			event.EntityNames[entityIndex] = strings.TrimSpace(event.EntityNames[entityIndex])
			if event.EntityNames[entityIndex] == "" {
				return fmt.Errorf("events[%d] contains a blank entity name", i)
			}
		}
		if _, exists := eventKeys[event.EventKey]; exists {
			return fmt.Errorf("duplicate event_key %q", event.EventKey)
		}
		eventKeys[event.EventKey] = struct{}{}
		if event.UpdateOfEventKey != nil {
			// 可选前序引用是模型自由生成字段，填错不应让整份合法报告回滚。
			// 按原因分级归一化后清空，交给落库层走 canonical 内容匹配（见 persist.go）。
			key := strings.TrimSpace(*event.UpdateOfEventKey)
			switch {
			case key == "":
				event.UpdateOfEventKey = nil
			case key == event.EventKey:
				logger.Warnf(ctx, "【研究结果】事件 %s 的 update_of_event_key 自引用，已清空并按内容匹配", event.EventKey)
				event.UpdateOfEventKey = nil
			case len(key) > 128:
				logger.Warnf(ctx, "【研究结果】事件 %s 的 update_of_event_key 超过 128 字节，已清空并按内容匹配", event.EventKey)
				event.UpdateOfEventKey = nil
			default:
				*event.UpdateOfEventKey = key
			}
		}
		switch event.ChangeType {
		case "new", "update", "no_change":
		default:
			return fmt.Errorf("events[%d].change_type is invalid", i)
		}
		switch event.FactStatus {
		case "verified", "corroborated", "inferred", "unverified":
		default:
			return fmt.Errorf("events[%d].fact_status is invalid", i)
		}
		switch event.Importance {
		case "high", "medium", "low":
		default:
			return fmt.Errorf("events[%d].importance is invalid", i)
		}
		if event.EventTime != nil {
			eventTime := strings.TrimSpace(*event.EventTime)
			if eventTime == "" {
				event.EventTime = nil
			} else {
				*event.EventTime = eventTime
				if _, err := parseISO8601(eventTime); err != nil {
					return fmt.Errorf("events[%d].event_time must be ISO-8601 or null: %w", i, err)
				}
			}
		}
		if len(event.SourceIDs) == 0 {
			return fmt.Errorf("events[%d] must reference at least one evidence source", i)
		}
		seenSourceIDs := make(map[string]struct{}, len(event.SourceIDs))
		for sourceIndex := range event.SourceIDs {
			sourceID := strings.TrimSpace(event.SourceIDs[sourceIndex])
			event.SourceIDs[sourceIndex] = sourceID
			if _, exists := evidenceByID[sourceID]; !exists {
				return fmt.Errorf("events[%d] references missing source_id %q", i, sourceID)
			}
			if _, exists := seenSourceIDs[sourceID]; exists {
				return fmt.Errorf("events[%d] contains duplicate source_id %q", i, sourceID)
			}
			seenSourceIDs[sourceID] = struct{}{}
		}
	}
	if result.RunStatus == "no_change" && len(result.Events) > 0 {
		return fmt.Errorf("no_change result must not contain events")
	}
	return nil
}

func NormalizeEvidenceURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	parsed, err := url.ParseRequestURI(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return "", fmt.Errorf("invalid absolute URL")
	}
	if !strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https") {
		return "", fmt.Errorf("only HTTP and HTTPS source URLs are accepted")
	}
	hostname := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if hostname == "localhost" || strings.HasSuffix(hostname, ".localhost") || strings.HasSuffix(hostname, ".local") {
		return "", fmt.Errorf("local hostnames are not accepted as research sources")
	}
	if ip := net.ParseIP(hostname); ip != nil {
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return "", fmt.Errorf("non-public IP addresses are not accepted as research sources")
		}
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Fragment = ""
	query := parsed.Query()
	for key := range query {
		lower := strings.ToLower(key)
		if strings.HasPrefix(lower, "utm_") || lower == "gclid" || lower == "fbclid" || lower == "mc_cid" || lower == "mc_eid" {
			query.Del(key)
		}
	}
	parsed.RawQuery = query.Encode()
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return parsed.String(), nil
}

func CanonicalResearchEventKey(event ResearchEvent) string {
	entities := make([]string, 0, len(event.EntityNames))
	for _, entity := range event.EntityNames {
		if normalized := normalizeCanonicalText(entity); normalized != "" {
			entities = append(entities, normalized)
		}
	}
	sort.Strings(entities)
	eventDate := ""
	if event.EventTime != nil {
		if parsed, err := parseISO8601(*event.EventTime); err == nil {
			eventDate = parsed.UTC().Format("2006-01-02")
		}
	}
	parts := []string{
		normalizeCanonicalText(event.EventType),
		normalizeCanonicalText(event.Title),
		strings.Join(entities, "|"),
		eventDate,
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func normalizeCanonicalText(value string) string {
	var builder strings.Builder
	lastSpace := false
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			builder.WriteRune(r)
			lastSpace = false
			continue
		}
		if !lastSpace {
			builder.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.Join(strings.Fields(builder.String()), " ")
}

func parseISO8601(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed, nil
	}
	return time.Parse("2006-01-02", value)
}

func parseOptionalISO8601(value *string) int64 {
	if value == nil || strings.TrimSpace(*value) == "" {
		return 0
	}
	parsed, err := parseISO8601(*value)
	if err != nil {
		return 0
	}
	return parsed.UTC().UnixMilli()
}
