package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/rag"
	hubtools "github.com/53AI/53AIHub/service/tools"
	"github.com/gin-gonic/gin"
)

const (
	maxResearchWebSearchResults      = 10
	maxResearchWebSearchExcerptRunes = 800
)

type researchWebSearchToolPayload struct {
	Query       string                      `json:"query"`
	ResultCount int                         `json:"result_count"`
	Results     []researchWebSearchToolItem `json:"results"`
}

type researchWebSearchToolItem struct {
	Title       string  `json:"title"`
	URL         string  `json:"url"`
	PublishedAt string  `json:"published_at,omitempty"`
	Excerpt     string  `json:"excerpt"`
	SourceType  string  `json:"source_type,omitempty"`
	Score       float64 `json:"score,omitempty"`
	Rank        int     `json:"rank"`
}

// newRelayWebSearchHandler binds the generic tools package to the existing
// request-scoped Hub Web Search implementation. Relay executes tool calls
// sequentially, so the current Gin context and MessageStatsInfo remain scoped
// to this request without introducing a second synchronization layer.
func newRelayWebSearchHandler(
	c *gin.Context,
	agent *model.Agent,
	chatRequest *ChatRequest,
	messageStatus *MessageStatsInfo,
) hubtools.WebSearchHandler {
	return func(ctx context.Context, query string) (*hubtools.ToolResult, error) {
		if agent == nil {
			return nil, fmt.Errorf("web search requires an Agent")
		}
		webSearchConfig, err := agent.GetWebSearchConfig()
		if err != nil {
			return nil, fmt.Errorf("read Agent Web Search configuration: %w", err)
		}
		if webSearchConfig == nil || !webSearchConfig.Enable {
			return nil, fmt.Errorf("Agent Web Search is not enabled; configure Web Search in Agent settings")
		}
		switch webSearchConfig.SourceType {
		case "api":
			if strings.TrimSpace(webSearchConfig.PlatformSettingID) == "" || strings.TrimSpace(webSearchConfig.PlatformKey) == "" {
				return nil, fmt.Errorf("Agent Web Search API configuration is incomplete")
			}
		case "model":
			// Model-native search resolves the selected channel from the current Relay context.
		default:
			return nil, fmt.Errorf("Agent Web Search source is not configured")
		}
		if c == nil || c.Request == nil || chatRequest == nil || messageStatus == nil || messageStatus.AgentModel == nil {
			return nil, fmt.Errorf("web search is unavailable outside an active Agent Relay execution")
		}

		requestCopy := *chatRequest
		requestCopy.WebSearchConfig = webSearchConfig

		sources, searchErr := handleConfiguredWebSearch(c, []string{query}, &requestCopy, ctx, messageStatus)
		if searchErr != nil {
			return nil, fmt.Errorf("web search failed: %w", searchErr)
		}
		return buildResearchWebSearchToolResult(query, sources)
	}
}

func buildResearchWebSearchToolResult(query string, sources []rag.SourceReference) (*hubtools.ToolResult, error) {
	results := make([]researchWebSearchToolItem, 0, len(sources))
	for _, source := range sources {
		if len(results) >= maxResearchWebSearchResults {
			break
		}
		rawURL := strings.TrimSpace(source.URL)
		if !isHTTPResearchSourceURL(rawURL) {
			continue
		}

		title := strings.TrimSpace(source.Title)
		if title == "" {
			title = strings.TrimSpace(source.FileName)
		}
		if title == "" {
			title = rawURL
		}

		sourceType := normalizeResearchSearchSourceType(source.SourceType)
		results = append(results, researchWebSearchToolItem{
			Title:       title,
			URL:         rawURL,
			PublishedAt: strings.TrimSpace(source.PublishedAt),
			Excerpt:     truncateResearchWebExcerpt(source.Content, maxResearchWebSearchExcerptRunes),
			SourceType:  sourceType,
			Score:       source.Score,
			Rank:        len(results) + 1,
		})
	}

	payload := researchWebSearchToolPayload{
		Query:       strings.TrimSpace(query),
		ResultCount: len(results),
		Results:     results,
	}
	output, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal web search results: %w", err)
	}
	return &hubtools.ToolResult{
		Output:   string(output),
		ExitCode: 0,
		Meta: map[string]interface{}{
			"query":        payload.Query,
			"result_count": payload.ResultCount,
		},
	}, nil
}

func normalizeResearchSearchSourceType(sourceType string) string {
	switch strings.ToLower(strings.TrimSpace(sourceType)) {
	case "official", "media", "research", "community":
		return strings.ToLower(strings.TrimSpace(sourceType))
	default:
		return "other"
	}
}

func isHTTPResearchSourceURL(raw string) bool {
	parsed, err := url.ParseRequestURI(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return false
	}
	if !strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https") {
		return false
	}
	hostname := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if hostname == "localhost" || strings.HasSuffix(hostname, ".localhost") || strings.HasSuffix(hostname, ".local") {
		return false
	}
	if ip := net.ParseIP(parsed.Hostname()); ip != nil {
		return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified()
	}
	return true
}

func truncateResearchWebExcerpt(value string, maxRunes int) string {
	value = strings.TrimSpace(value)
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes]) + "…"
}
