package relay

import (
	"context"
	"strings"

	"github.com/53AI/53AIHub/common"
	"github.com/gin-gonic/gin"
)

// researchDeliveryProbe 只探测研究交付的最小契约：非空 executive_summary。
// 用 WithAllowUnknownFields 容忍 facts/run_status 等其余字段。
type researchDeliveryProbe struct {
	ExecutiveSummary string `json:"executive_summary"`
}

// looksLikeResearchDelivery 判断正文是否是合法研究交付（允许带 Markdown 代码围栏）。
// 兼容两种契约：旧版 JSON 候选（非空 executive_summary）与新版中文 Markdown 研报。
func looksLikeResearchDelivery(ctx context.Context, content string) bool {
	var probe researchDeliveryProbe
	if err := common.ParseLLMJSONInto(ctx, content, &probe, common.WithAllowUnknownFields()); err == nil && strings.TrimSpace(probe.ExecutiveSummary) != "" {
		return true
	}
	return looksLikeDirectMarkdown(content)
}

// looksLikeDirectMarkdown 识别模型直出的中文研报：结构随内容自由组织，
// 有 Markdown 排版结构（标题行，或至少两行强调/引用/列表）且篇幅足够即算交付，
// 避免把 "line 1089"、自言自语、乱码或 JSON 候选误判为交付。与 research 包同口径。
func looksLikeDirectMarkdown(content string) bool {
	text := strings.TrimSpace(content)
	if strings.HasPrefix(text, "```") {
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			text = text[nl+1:]
		}
		text = strings.TrimSuffix(strings.TrimSpace(text), "```")
		text = strings.TrimSpace(text)
	}
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		return false
	}
	if len([]rune(text)) < 80 {
		return false
	}
	return hasMarkdownStructure(text)
}

// hasMarkdownStructure 判断正文是否具备 Markdown 排版结构：
// 有标题行（# 开头且后跟空格），或至少两行强调/引用/列表（**、> 、- 、1. ）。
// 纯散文自言自语与乱码没有这些结构线，不会被误判为报告。
func hasMarkdownStructure(text string) bool {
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

// isMarkdownOrderedListLine 判断行是否有序列表项（如 "1. "）。
func isMarkdownOrderedListLine(line string) bool {
	for i := 0; i < len(line) && line[i] >= '0' && line[i] <= '9'; i++ {
		if i+1 < len(line) && line[i+1] == '.' {
			return i+2 < len(line) && line[i+2] == ' '
		}
	}
	return false
}

// shouldForceExtraFinalAnswerTurn 决定规划轮是否强推额外最终答复轮。
// 研究运行禁止强推：历史上该额外轮会把已产出的合法报告改崩成自言自语/畸形 JSON。
func shouldForceExtraFinalAnswerTurn(agentUsage int, skillName string) bool {
	return !isResearchSkillRun(agentUsage, skillName)
}

// captureResearchChatDelivery 把研究运行的合法正文交付暂存到 gin.Context，
// 供 runner 在缺少沙箱文件时兜底取用。只允许写入一次：后续轮次的垃圾正文不得覆盖合法交付。
func captureResearchChatDelivery(ctx context.Context, c *gin.Context, agentUsage int, skillName, content string) bool {
	if !isResearchSkillRun(agentUsage, skillName) || c == nil {
		return false
	}
	if _, ok := getResearchResultJSON(c); ok {
		return false
	}
	if !looksLikeResearchDelivery(ctx, content) {
		return false
	}
	setResearchResultJSON(c, "output/chat-delivery.json", content)
	return true
}
