package relay

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/53AI/53AIHub/common/tokenlimit"
	"github.com/53AI/53AIHub/controller/relay/agentcore"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/hub_adaptor/openai"
	"github.com/53AI/53AIHub/service/rag"
	relay_model "github.com/songquanpeng/one-api/relay/model"
)

const (
	knowledgePreviewTokens  = 4096
	knowledgeEvidenceHeader = "已检索到以下授权知识库证据（回答引用时仅可使用下列 [Source:x-y] 编号）：\n"
)

func isKnowledgePreview(name, text string) bool {
	switch name {
	case "search_knowledge_base", "search_wiki", "read_document_section":
		return strings.Contains(text, strings.TrimSpace(knowledgeEvidenceHeader))
	}
	return false
}

// 检索轮与终答共用分片格式。按模型预算为各来源保留标题和正文。
func formatKnowledgeToolSourcesOutput(sources []rag.SourceReference, query, modelName string, budget int) string {
	const footer = "\n<end>\n"
	type part struct {
		header, content string
		tokens          int
	}
	budget -= openai.CountTokenText(knowledgeEvidenceHeader, modelName)
	parts := make([]part, 0, len(sources))
	costs := make([]int, 0, len(sources))
	for _, s := range sources {
		header := fmt.Sprintf("\n[Source:%s] 文档=%q", s.ReferenceID, sanitizeRetrievalContent(retrievalDocumentName(s)))
		if s.KnowledgeBaseName != "" {
			header += fmt.Sprintf(" 知识库=%q", sanitizeRetrievalContent(s.KnowledgeBaseName))
		}
		header = agentcore.RedactToolOutput(header) + "\n<begin>\n"
		content := agentcore.RedactToolOutput(sanitizeRetrievalContent(s.Content))
		overhead := openai.CountTokenText(header+footer, modelName) + 4
		if content == "" || budget < overhead+16 {
			continue
		}
		tokens := openai.CountTokenText(content, modelName)
		parts = append(parts, part{header, content, tokens})
		costs = append(costs, tokens)
		budget -= overhead + 16
	}
	// 按长度计算统一上限，短片段的剩余空间可供前面的长片段使用。输出仍保持原顺序。
	sort.Ints(costs)
	budget += 16 * len(parts)
	limit := budget
	for i, cost := range costs {
		limit = budget / (len(costs) - i)
		if cost >= limit {
			break
		}
		budget -= cost
	}
	terms := wikiBudgetQueryTerms(tokenlimit.TruncateContent(query, 512))
	var b strings.Builder
	b.WriteString(knowledgeEvidenceHeader)
	for _, p := range parts {
		b.WriteString(p.header)
		if p.tokens > limit {
			b.WriteString(evidenceWindow(p.content, terms, modelName, limit, p.tokens))
		} else {
			b.WriteString(p.content)
		}
		b.WriteString(footer)
	}
	return strings.TrimSpace(b.String())
}

// 只在超出份额时选窗口。优先命中较长的查询词，同时保留前后文，按 rune 切分避免损坏中文。
func evidenceWindow(content string, terms []string, modelName string, budget, tokens int) string {
	lower := strings.ToLower(content)
	center, longest := 0, 0
	for _, term := range terms {
		if len(term) <= longest {
			continue
		}
		if pos := strings.Index(lower, term); pos >= 0 {
			center, longest = utf8.RuneCountInString(lower[:pos]), len(term)
		}
	}
	runes := []rune(content)
	size := len(runes)
	for size > 0 {
		size = min(size-1, size*(budget-4)/tokens)
		start := min(max(0, center-size/3), len(runes)-size)
		excerpt := string(runes[start : start+size])
		if start > 0 {
			excerpt = "…" + excerpt
		}
		if start+size < len(runes) {
			excerpt += "…"
		}
		tokens = openai.CountTokenText(excerpt, modelName)
		if tokens <= budget {
			return excerpt
		}
	}
	return ""
}

// 终答仅替换当前请求的知识检索预览。保留其他工具的结果、历史和多模态消息。
func finalKnowledgeMessages(ctx context.Context, messages []relay_model.Message, reg *RequestSourceRegistry, channel *model.Channel, modelName, question string, start int) []relay_model.Message {
	if reg.Count() == 0 {
		return flattenMessagesForToolFreeFinalAnswer(messages)
	}
	kept := make([]relay_model.Message, 0, len(messages))
	for i, m := range messages {
		if i >= start && m.Role == "tool" && m.Name != nil && isKnowledgePreview(*m.Name, extractFlattenedToolResultText(m.StringContent())) {
			continue
		}
		kept = append(kept, m)
	}
	if len(kept) == len(messages) {
		return flattenMessagesForToolFreeFinalAnswer(messages)
	}
	kept = flattenMessagesForToolFreeFinalAnswer(kept)
	if channel == nil {
		channel = &model.Channel{}
	}
	available := wikiContextInputBudget(ctx, channel.ChannelID, channel.Config, modelName, openai.CountTokenMessages(kept, modelName)+512)
	if available <= 0 {
		return flattenMessagesForToolFreeFinalAnswer(messages)
	}
	text := formatKnowledgeToolSourcesOutput(reg.Snapshot(), question, modelName, available)
	if text == strings.TrimSpace(knowledgeEvidenceHeader) {
		return flattenMessagesForToolFreeFinalAnswer(messages)
	}
	return append(kept, relay_model.Message{Role: "user", Content: text + "\n\n请根据以上资料回答用户原问题，保留相应引用编号。"})
}

var knowledgeSourceHeader = regexp.MustCompile("\\[Source:([0-9]+-[0-9]+)\\] 文档=")

// 统计实际请求（含提前结束检索、上下文压缩），不把已注册的来源等同于模型可见的来源。
func agenticModelEvidence(messages []relay_model.Message, reg *RequestSourceRegistry) map[string]any {
	seen := make(map[string]bool)
	for _, m := range messages {
		if m.Role != "tool" && m.Role != "user" {
			continue
		}
		text := m.StringContent()
		if !strings.Contains(text, strings.TrimSpace(knowledgeEvidenceHeader)) {
			continue
		}
		for _, match := range knowledgeSourceHeader.FindAllStringSubmatch(text, -1) {
			seen[match[1]] = true
		}
	}
	ids := []string{}
	for _, source := range reg.Snapshot() {
		if seen[source.ReferenceID] {
			ids = append(ids, source.ReferenceID)
		}
	}
	return map[string]any{"registered_count": reg.Count(), "visible_count": len(ids), "visible_ids": ids}
}
