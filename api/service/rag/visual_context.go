package rag

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/docconv"
	relaymodel "github.com/songquanpeng/one-api/relay/model"
	"gorm.io/gorm"
)

// VisualModelCandidate 表示企业内可用的视觉模型候选。
type VisualModelCandidate struct {
	Channel   *model.Channel
	ModelName string
	Source    string // "env_override" | "enterprise_channel"
}

// VisualExtractionResult 表示前置视觉抽取的结构化结果（用于检索、路由与批量题检测）。
type VisualExtractionResult struct {
	Summary          string   `json:"summary"`
	ExtractedText    string   `json:"extracted_text"`
	KeyEntities      []string `json:"key_entities"`
	SuggestedQueries []string `json:"suggested_queries"`
	QuestionCount    int      `json:"question_count"`
	Provider         string   `json:"provider"`   // "vlm" | "ocr" | "none"
	ModelName        string   `json:"model_name"` // 实际使用的视觉模型或解析器名称
}

// ResolveEnterpriseVisionModel 自动发现企业在后台已启用的视觉模型：
// 1. 若配置了环境变量 RAG_VISION_FALLBACK_MODEL，优先匹配包含该模型的启用渠道；
// 2. 否则扫描企业已启用渠道的模型列表，按优先级选出首个 ResolveModelCapabilities 判定 SupportsVision=true 的模型。
func ResolveEnterpriseVisionModel(ctx context.Context, db *gorm.DB, eid int64) (*VisualModelCandidate, error) {
	if db == nil || eid <= 0 {
		return nil, nil
	}
	var channels []model.Channel
	err := db.WithContext(ctx).
		Where("eid = ? AND status = ?", eid, model.ChannelStatusEnabled).
		Order("priority DESC, channel_id ASC").
		Find(&channels).Error
	if err != nil {
		return nil, fmt.Errorf("查询企业启用渠道失败: %w", err)
	}
	if len(channels) == 0 {
		return nil, nil
	}

	preferredModel := strings.TrimSpace(os.Getenv("RAG_VISION_FALLBACK_MODEL"))
	if preferredModel != "" {
		for i := range channels {
			ch := &channels[i]
			for _, rawModel := range strings.Split(ch.Models, ",") {
				m := strings.TrimSpace(rawModel)
				if strings.EqualFold(m, preferredModel) {
					caps := ResolveModelCapabilities(eid, ch, m)
					if caps.VisionSource != "runtime_circuit_breaker" {
						return &VisualModelCandidate{Channel: ch, ModelName: m, Source: "env_override"}, nil
					}
				}
			}
		}
	}

	for i := range channels {
		ch := &channels[i]
		if ch.Type >= 1000 && ch.Type != model.ChannelApiTypeCustomOpenAI &&
			ch.Type != model.ChannelApiTypeTencent && ch.Type != model.ChannelApiTypeGlmCodingPlan &&
			ch.Type != model.ChannelApiTypeTencentTokenHub && ch.Type != model.ChannelApiBailian &&
			ch.Type != model.ChannelApiVolcengineModel {
			continue
		}
		for _, rawModel := range strings.Split(ch.Models, ",") {
			m := strings.TrimSpace(rawModel)
			if m == "" {
				continue
			}
			caps := ResolveModelCapabilities(eid, ch, m)
			if caps.SupportsVision {
				return &VisualModelCandidate{Channel: ch, ModelName: m, Source: "enterprise_channel"}, nil
			}
		}
	}
	return nil, nil
}

// VisualContextExtractor 为不支持原生视觉的主模型或快轨提供前置图片结构化抽取。
type VisualContextExtractor struct {
	db      *gorm.DB
	callVLM func(ctx context.Context, channel *model.Channel, req *relaymodel.GeneralOpenAIRequest) (string, error)
	callOCR func(ctx context.Context, eid int64, imageParts []map[string]any) (string, error)
}

func NewVisualContextExtractor(db *gorm.DB) *VisualContextExtractor {
	return &VisualContextExtractor{
		db:      db,
		callOCR: defaultDocconvOCRExtractor(db),
	}
}

// defaultDocconvOCRExtractor 在生产环境接入既有 docconv 文档解析服务作为图片 OCR 兜底。
// 未配置 DOC_CONVERT_BASE_URL 时安全返回空文本，不阻塞主流程。
func defaultDocconvOCRExtractor(db *gorm.DB) func(ctx context.Context, eid int64, imageParts []map[string]any) (string, error) {
	return func(ctx context.Context, eid int64, imageParts []map[string]any) (string, error) {
		if strings.TrimSpace(os.Getenv("DOC_CONVERT_BASE_URL")) == "" || len(imageParts) == 0 {
			return "", nil
		}
		ocrCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		docSvc := docconv.NewService(0)
		var chunks []string
		for idx, part := range imageParts {
			sourceURL, filename := resolveImagePartSourceForOCR(db, eid, part)
			if sourceURL == "" {
				continue
			}
			if filename == "" {
				filename = fmt.Sprintf("image_%d.png", idx+1)
			}
			text, err := docSvc.ConvertSyncWithConfig(ocrCtx, sourceURL, eid, filename, "", 0, 0)
			if err != nil {
				logger.Warnf(ctx, "【多模态检索】docconv OCR 解析第 %d 张图片失败（企业%d）：%v", idx+1, eid, err)
				continue
			}
			if trimmed := strings.TrimSpace(text); trimmed != "" {
				chunks = append(chunks, trimmed)
			}
		}
		return strings.Join(chunks, "\n\n"), nil
	}
}

// resolveImagePartSourceForOCR 从前端上报的图片 part（file_id:xxx / url / image_url.url）解析可供 docconv 抓取的地址。
func resolveImagePartSourceForOCR(db *gorm.DB, eid int64, part map[string]any) (string, string) {
	if part == nil {
		return "", ""
	}
	filename, _ := part["filename"].(string)
	if directURL, _ := part["url"].(string); strings.HasPrefix(strings.TrimSpace(directURL), "http://") || strings.HasPrefix(strings.TrimSpace(directURL), "https://") {
		return strings.TrimSpace(directURL), filename
	}
	if imageURLMap, ok := part["image_url"].(map[string]any); ok {
		if u, _ := imageURLMap["url"].(string); strings.HasPrefix(strings.TrimSpace(u), "http://") || strings.HasPrefix(strings.TrimSpace(u), "https://") {
			return strings.TrimSpace(u), filename
		}
	}
	fileIDRaw, _ := part["file_id"].(string)
	if fileIDRaw == "" {
		if content, _ := part["content"].(string); strings.HasPrefix(strings.TrimSpace(content), "file_id:") {
			fileIDRaw = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(content), "file_id:"))
		}
	}
	if fileIDRaw != "" && db != nil && eid > 0 {
		if uploadID, err := hashids.TryParseID(fileIDRaw); err == nil && uploadID > 0 {
			var uploadFile model.UploadFile
			if err := db.Where("id = ? AND eid = ?", uploadID, eid).First(&uploadFile).Error; err == nil {
				if filename == "" {
					filename = uploadFile.FileName
				}
				if u := strings.TrimSpace(uploadFile.ParseSourceURL()); u != "" {
					if filename == "" {
						filename = filepath.Base(u)
					}
					return u, filename
				}
			}
		}
	}
	return "", filename
}

const visualExtractionSystemPrompt = `你是企业知识库检索前置视觉解析助手，只输出合法 JSON，不输出任何解释。
请忠实提取图片中与用户问题相关的全部文字、题干、选项、标准号/型号/编号、表格关键字段和报错信息。
要求：
1. extracted_text 尽量完整保留图片文字和题号结构，不要自行猜测或编造答案。
2. key_entities 提取 1-8 个核心检索实体（标准号、设备型号、文件名称、专有名词等）。
3. suggested_queries 生成 1-3 条适合知识库检索的简短查询词。
4. question_count 统计图片中包含的独立题目数量（非题目类图片填 0）。
输出 JSON 格式：
{
  "summary": "一句话概括图片内容",
  "extracted_text": "图片中提取出的完整文字/题干/表格要点",
  "key_entities": [],
  "suggested_queries": [],
  "question_count": 0
}`

// Extract 优先使用企业已启用的 VLM 做结构化抽取，无 VLM 或调用失败时降级至 OCR 钩子，
// 若两者均不可用则返回 Provider="none"（非致命），让主链路优雅降级。
func (e *VisualContextExtractor) Extract(ctx context.Context, eid int64, userText string, imageParts []map[string]any) (*VisualExtractionResult, error) {
	if len(imageParts) == 0 {
		return nil, nil
	}

	candidate, err := ResolveEnterpriseVisionModel(ctx, e.db, eid)
	if err != nil {
		logger.Warnf(ctx, "【多模态检索】查询企业视觉模型失败（企业%d）：%v", eid, err)
	}

	if candidate != nil && candidate.Channel != nil {
		res, vlmErr := e.extractWithVLM(ctx, eid, candidate, userText, imageParts)
		if vlmErr == nil && res != nil && (strings.TrimSpace(res.ExtractedText) != "" || strings.TrimSpace(res.Summary) != "") {
			return res, nil
		}
		if vlmErr != nil {
			logger.Warnf(ctx, "【多模态检索】视觉模型抽取失败，尝试降级 OCR：企业%d，模型%s，原因=%v", eid, candidate.ModelName, vlmErr)
			if IsVisionUnsupportedError(400, vlmErr.Error()) {
				MarkModelCapabilityUnsupported(eid, candidate.Channel.ChannelID, candidate.ModelName, ModelCapabilityVision)
			}
		}
	}

	if e.callOCR != nil {
		ocrText, ocrErr := e.callOCR(ctx, eid, imageParts)
		if ocrErr == nil && strings.TrimSpace(ocrText) != "" {
			return &VisualExtractionResult{
				Summary:       "已通过 OCR 提取图片文本",
				ExtractedText: strings.TrimSpace(ocrText),
				Provider:      "ocr",
				ModelName:     "docconv_ocr",
			}, nil
		}
		if ocrErr != nil {
			logger.Warnf(ctx, "【多模态检索】OCR 兜底抽取失败（企业%d）：%v", eid, ocrErr)
		}
	}

	return &VisualExtractionResult{Provider: "none"}, nil
}

func (e *VisualContextExtractor) extractWithVLM(ctx context.Context, eid int64, candidate *VisualModelCandidate, userText string, imageParts []map[string]any) (*VisualExtractionResult, error) {
	parts := make([]any, 0, len(imageParts)+1)
	instruction := "请提取图片中的文字、编号、题干和关键信息，按要求输出 JSON。"
	if trimmed := strings.TrimSpace(userText); trimmed != "" {
		instruction = fmt.Sprintf("用户指令：%s\n请结合用户指令提取图片中的文字、编号、题干和关键信息，按要求输出 JSON。", trimmed)
	}
	parts = append(parts, map[string]any{"type": "text", "text": instruction})
	for _, img := range imageParts {
		parts = append(parts, img)
	}

	// 严格遵循 Token 预算规则：MaxTokens 必须为 0，由模型自由生成。
	req := &relaymodel.GeneralOpenAIRequest{
		Model: candidate.ModelName,
		Messages: []relaymodel.Message{
			{Role: "system", Content: visualExtractionSystemPrompt},
			{Role: "user", Content: parts},
		},
		MaxTokens: 0,
	}

	var raw string
	var err error
	if e.callVLM != nil {
		raw, err = e.callVLM(ctx, candidate.Channel, req)
	} else {
		gen := NewContentGeneratorService(e.db)
		var openaiErr *relaymodel.Error
		raw, err, openaiErr = gen.TestChannel(ctx, candidate.Channel, req)
		if err == nil && openaiErr != nil {
			err = fmt.Errorf("%s", openaiErr.Message)
		}
	}
	if err != nil {
		return nil, err
	}

	var parsed VisualExtractionResult
	if err := common.ParseLLMJSONInto(ctx, raw, &parsed); err != nil {
		return nil, fmt.Errorf("解析视觉抽取 JSON 失败: %w", err)
	}
	parsed.Summary = strings.TrimSpace(parsed.Summary)
	parsed.ExtractedText = strings.TrimSpace(parsed.ExtractedText)
	parsed.KeyEntities = cleanVisualStringList(parsed.KeyEntities, 8)
	parsed.SuggestedQueries = cleanVisualStringList(parsed.SuggestedQueries, 3)
	parsed.Provider = "vlm"
	parsed.ModelName = candidate.ModelName
	logger.Infof(ctx, "【多模态检索】前置视觉抽取完成：企业%d，模型%s，提取字符=%d，实体数=%d，识别题数=%d",
		eid, candidate.ModelName, len([]rune(parsed.ExtractedText)), len(parsed.KeyEntities), parsed.QuestionCount)
	return &parsed, nil
}

func cleanVisualStringList(items []string, maxCount int) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
		if maxCount > 0 && len(out) >= maxCount {
			break
		}
	}
	return out
}

// MergeVisualContextForRetrieval 将前置视觉提取的文本/实体与用户文本指令合并，用于意图识别与检索。
func MergeVisualContextForRetrieval(userText string, res *VisualExtractionResult) string {
	userText = strings.TrimSpace(userText)
	if res == nil || (res.ExtractedText == "" && res.Summary == "" && len(res.KeyEntities) == 0) {
		return userText
	}
	var b strings.Builder
	if userText != "" {
		b.WriteString(userText)
		b.WriteString("\n\n")
	}
	b.WriteString("[图片解析内容]\n")
	if res.ExtractedText != "" {
		b.WriteString(res.ExtractedText)
	} else if res.Summary != "" {
		b.WriteString(res.Summary)
	}
	if len(res.KeyEntities) > 0 {
		b.WriteString("\n关键词：")
		b.WriteString(strings.Join(res.KeyEntities, "、"))
	}
	return strings.TrimSpace(b.String())
}
