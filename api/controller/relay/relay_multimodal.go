package relay

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/rag"
	relay_model "github.com/songquanpeng/one-api/relay/model"
)

// multimodalEarlyFusionEnabled 判断企业是否灰度开启截图前置/原生多模态检索融合。
func multimodalEarlyFusionEnabled(eid int64) bool {
	return envFeatureEnabledForEID("MULTIMODAL_EARLY_FUSION_ENABLED", "MULTIMODAL_EARLY_FUSION_EIDS", eid)
}

// extractCurrentUserImageParts 从当前轮用户消息中提取全部图片部件（支持结构化数组和 JSON 数组字符串）。
func extractCurrentUserImageParts(messages []relay_model.Message) []map[string]any {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "user" {
			continue
		}
		parts, structured := parseMessageContentParts(messages[i].Content)
		if !structured {
			if raw, ok := messages[i].Content.(string); ok && strings.HasPrefix(strings.TrimSpace(raw), "[") {
				var decoded []any
				if err := json.Unmarshal([]byte(raw), &decoded); err == nil {
					parts = decoded
					structured = true
				}
			}
		}
		if !structured || len(parts) == 0 {
			return nil
		}
		var images []map[string]any
		for _, item := range parts {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			t, ok := messageAttachmentType(part["type"])
			if !ok {
				continue
			}
			if t == "image" || t == "image_url" || t == "input_image" {
				images = append(images, part)
			}
		}
		return images
	}
	return nil
}

type multimodalPreparationOutcome struct {
	HasImages            bool
	UseNativeVisionTrack bool
	Extraction           *rag.VisualExtractionResult
}

// prepareMultimodalRetrievalContext 按双模策略处理带图提问：
// - 策略 M1：主模型支持 Vision + ToolCalls 且开启 Agentic 灰度 -> 直接交由 Track 2 原生看图检索（零额外模型调用）。
// - 策略 M2：主模型不支持 Vision 或走快轨 -> 前置调用 VisualContextExtractor 抽取图片文字/实体合并到 RewrittenQuestion。
// - 策略 M3：无任何视觉与 OCR 能力 -> 优雅降级，不阻断原流程。
func prepareMultimodalRetrievalContext(
	ctx context.Context,
	agent *model.Agent,
	chatRequest *ChatRequest,
	messageStatus *MessageStatsInfo,
	caps rag.ModelCapabilities,
	sourcePlan ragSourcePlan,
	extractor *rag.VisualContextExtractor,
) multimodalPreparationOutcome {
	if agent == nil || chatRequest == nil || messageStatus == nil {
		return multimodalPreparationOutcome{}
	}
	images := extractCurrentUserImageParts(chatRequest.Messages)
	if len(images) == 0 {
		return multimodalPreparationOutcome{}
	}
	outcome := multimodalPreparationOutcome{HasImages: true}
	if !multimodalEarlyFusionEnabled(agent.Eid) {
		return outcome
	}

	hasKnowledgeScope := sourcePlan.KnowledgeBase || sourcePlan.WikiSearch
	if hasKnowledgeScope && !sourcePlan.SoloFile && !sourcePlan.SoloWiki &&
		agenticRAGEnabled(agent.Eid) && caps.SupportsVision && caps.SupportsToolCalls {
		outcome.UseNativeVisionTrack = true
		logger.Infof(ctx, "【多模态检索】当前主模型具备原生视觉与工具能力，走策略 M1（原生看图驱动 Agentic 检索）：企业%d，图片数=%d", agent.Eid, len(images))
		return outcome
	}

	if extractor == nil {
		extractor = rag.NewVisualContextExtractor(model.DB)
	}
	if messageStatus.StepSender != nil {
		messageStatus.StepSender.SendStartStep(STEP_VISUAL_EXTRACTION, "正在解析图片内容以辅助知识库检索...", map[string]interface{}{
			"image_count": len(images),
		})
	}
	userText := messageStatus.RewrittenQuestion
	if userText == "" {
		userText = messageStatus.OriginalQuestion
	}
	extracted, err := extractor.Extract(ctx, agent.Eid, userText, images)
	if err != nil {
		logger.Warnf(ctx, "【多模态检索】前置图片解析异常，降级为纯文本检索：企业%d，原因=%v", agent.Eid, err)
		if messageStatus.StepSender != nil {
			messageStatus.StepSender.SendEndStep(STEP_VISUAL_EXTRACTION, "图片解析失败，已按文字继续检索", map[string]interface{}{
				"image_count": len(images),
				"provider":    "none",
			})
		}
		return outcome
	}
	outcome.Extraction = extracted
	if extracted == nil || extracted.Provider == "none" {
		if messageStatus.StepSender != nil {
			messageStatus.StepSender.SendEndStep(STEP_VISUAL_EXTRACTION, "未配置视觉解析模型，已按文字继续检索", map[string]interface{}{
				"image_count": len(images),
				"provider":    "none",
			})
		}
		return outcome
	}

	merged := rag.MergeVisualContextForRetrieval(userText, extracted)
	if merged != "" && merged != userText {
		messageStatus.RewrittenQuestion = merged
	}
	if messageStatus.StepSender != nil {
		messageStatus.StepSender.SendEndStep(STEP_VISUAL_EXTRACTION, "图片内容解析完成", map[string]interface{}{
			"image_count":       len(images),
			"provider":          extracted.Provider,
			"model_name":        extracted.ModelName,
			"extracted_summary": extracted.Summary,
			"key_entities":      extracted.KeyEntities,
			"question_count":    extracted.QuestionCount,
		})
	}
	return outcome
}
