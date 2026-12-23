package service

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/tokenlimit"
	relaymodel "github.com/songquanpeng/one-api/relay/model"
)

// 模型上下文按现有统一预算估算；只缩减候选页，不截断事实正文。
type WikiDedupLLMRunner interface {
	Generate(ctx context.Context, prompt string) (string, error)
}

type WikiDedupService struct {
	prompts *WikiPromptService
	llm     WikiDedupLLMRunner
}

type WikiDedupItem struct {
	Slug        string
	Type        string
	EntityType  string
	Name        string
	Description string
	Aliases     []string
}

type WikiDedupPage struct {
	Slug    string
	Type    string
	Title   string
	Summary string
	Aliases []string
}

type WikiDedupInput struct {
	NewItems      []WikiDedupItem
	ExistingPages []WikiDedupPage
}

func NewWikiDedupService(prompts *WikiPromptService, llm WikiDedupLLMRunner) *WikiDedupService {
	if prompts == nil {
		prompts = NewWikiPromptService()
	}
	return &WikiDedupService{
		prompts: prompts,
		llm:     llm,
	}
}

func (s *WikiDedupService) PlanDedup(ctx context.Context, input WikiDedupInput) (map[string]string, error) {
	if s == nil || s.prompts == nil {
		return nil, fmt.Errorf("wiki dedup service is nil")
	}
	if s.llm == nil {
		return nil, fmt.Errorf("wiki llm runner is nil")
	}
	if len(input.NewItems) == 0 || (len(input.ExistingPages) == 0 && len(input.NewItems) < 2) {
		return map[string]string{}, nil
	}

	pages := input.ExistingPages
	var prompt string
	for {
		var err error
		prompt, err = s.prompts.Render(WikiDeduplicationPrompt, map[string]any{
			"NewItems":      renderWikiDedupItemsXML(input.NewItems),
			"ExistingPages": renderWikiDedupPagesXML(pages),
		})
		if err != nil {
			return nil, fmt.Errorf("render wiki dedup prompt: %w", err)
		}
		budgeter, ok := s.llm.(wikiPromptInputBudgeter)
		if !ok {
			break
		}
		available, err := budgeter.InputBudget(ctx, "")
		if err != nil {
			return nil, err
		}
		if tokenlimit.EstimateTokens([]relaymodel.Message{{Role: "system", Content: prompt}}) <= available {
			break
		}
		if len(pages) <= 1 {
			return nil, fmt.Errorf("wiki dedup prompt exceeds model context budget")
		}
		pages = pages[:len(pages)-1]
	}

	raw, err := s.llm.Generate(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("generate wiki dedup plan: %w", err)
	}

	var parsed struct {
		Merges map[string]string `json:"merges"`
	}
	if err := common.ParseLLMJSONInto(ctx, raw, &parsed); err != nil {
		return nil, fmt.Errorf("parse wiki dedup JSON: %w", err)
	}
	if len(parsed.Merges) == 0 {
		return map[string]string{}, nil
	}

	newBySlug := make(map[string]WikiDedupItem, len(input.NewItems))
	for _, item := range input.NewItems {
		slug := strings.TrimSpace(item.Slug)
		if slug == "" {
			continue
		}
		if _, ok := newBySlug[slug]; !ok {
			newBySlug[slug] = item
		}
	}
	existingBySlug := make(map[string]WikiDedupPage, len(input.ExistingPages))
	for _, page := range pages {
		slug := strings.TrimSpace(page.Slug)
		if slug == "" {
			continue
		}
		if _, ok := existingBySlug[slug]; !ok {
			existingBySlug[slug] = page
		}
	}

	merges := make(map[string]string, len(parsed.Merges))
	sourceSlugs := make([]string, 0, len(parsed.Merges))
	for source := range parsed.Merges {
		sourceSlugs = append(sourceSlugs, source)
	}
	sort.Strings(sourceSlugs)
	for _, rawSource := range sourceSlugs {
		srcSlug := strings.TrimSpace(rawSource)
		dstSlug := strings.TrimSpace(parsed.Merges[rawSource])
		if srcSlug == "" || dstSlug == "" || srcSlug == dstSlug {
			continue
		}
		srcItem, ok := newBySlug[srcSlug]
		if !ok {
			continue
		}
		dstType := ""
		if dstPage, ok := existingBySlug[dstSlug]; ok {
			dstType = dstPage.Type
		} else if dstItem, ok := newBySlug[dstSlug]; ok {
			dstType = dstItem.Type
			sourceKind, targetKind := wikiIdentityBroadKind(srcItem.EntityType), wikiIdentityBroadKind(dstItem.EntityType)
			if sourceKind != "" && targetKind != "" && sourceKind != targetKind {
				continue
			}
		} else {
			continue
		}
		if !wikiDedupTypesCompatible(srcItem.Type, dstType) {
			continue
		}
		merges[srcSlug] = dstSlug
	}

	return merges, nil
}

func renderWikiDedupItemsXML(items []WikiDedupItem) string {
	if len(items) == 0 {
		return "(none)"
	}
	var builder strings.Builder
	for _, item := range items {
		if strings.TrimSpace(item.Slug) == "" || strings.TrimSpace(item.Name) == "" {
			continue
		}
		writeWikiDedupItemXML(&builder, item.Slug, item.Name, item.Type, item.EntityType, item.Aliases, item.Description)
	}
	result := strings.TrimSpace(builder.String())
	if result == "" {
		return "(none)"
	}
	return result
}

func renderWikiDedupPagesXML(pages []WikiDedupPage) string {
	if len(pages) == 0 {
		return "(none)"
	}
	var builder strings.Builder
	for _, page := range pages {
		if strings.TrimSpace(page.Slug) == "" || strings.TrimSpace(page.Title) == "" {
			continue
		}
		writeWikiDedupItemXML(&builder, page.Slug, page.Title, page.Type, "", page.Aliases, page.Summary)
	}
	result := strings.TrimSpace(builder.String())
	if result == "" {
		return "(none)"
	}
	return result
}

func writeWikiDedupItemXML(builder *strings.Builder, slug, name, itemType, entityType string, aliases []string, description string) {
	if builder == nil {
		return
	}
	builder.WriteString("<item>\n")
	builder.WriteString(fmt.Sprintf("<slug>%s</slug>\n", strings.TrimSpace(slug)))
	builder.WriteString(fmt.Sprintf("<type>%s</type>\n", strings.TrimSpace(itemType)))
	if entityType = strings.TrimSpace(entityType); entityType != "" {
		builder.WriteString(fmt.Sprintf("<entity_type>%s</entity_type>\n", entityType))
	}
	builder.WriteString(fmt.Sprintf("<name>%s</name>\n", wikiIdentityShortText(name, 200)))
	if summary := wikiIdentityShortText(description, 240); summary != "" {
		builder.WriteString(fmt.Sprintf("<description>%s</description>\n", summary))
	}
	if len(aliases) > 0 {
		selected := make([]string, 0, 8)
		seen := make(map[string]bool)
		for _, alias := range aliases {
			alias = wikiIdentityShortText(alias, 80)
			if alias != "" && !seen[alias] {
				selected = append(selected, alias)
				seen[alias] = true
			}
			if len(selected) == 8 {
				break
			}
		}
		builder.WriteString(fmt.Sprintf("<aliases>%s</aliases>\n", strings.Join(selected, ", ")))
	}
	builder.WriteString("</item>\n\n")
}

func wikiDedupTypesCompatible(left, right string) bool {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" || right == "" {
		return false
	}
	return left == right
}

// 仅识别确定互斥的实体大类；其他子类型交由语义判定，避免误拒绝同义子类型。
func wikiIdentityBroadKind(subtype string) string {
	switch strings.ToLower(strings.TrimSpace(subtype)) {
	case "person", "individual":
		return "person"
	case "organization", "company", "corporation", "enterprise":
		return "organization"
	case "product", "application", "app", "software":
		return "product"
	case "location", "place":
		return "location"
	case "event":
		return "event"
	case "document", "report", "standard":
		return "document"
	default:
		return ""
	}
}
