package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/storage"
	"github.com/53AI/53AIHub/common/tokenlimit"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/docconv"
	"github.com/gin-gonic/gin"
	"github.com/songquanpeng/one-api/relay/channeltype"
	relay_model "github.com/songquanpeng/one-api/relay/model"
)

const (
	chatAttachmentMaxFilesPerMessage = 5
	chatAttachmentMaxFileSizeBytes   = 20 * 1024 * 1024 // 20MB
	chatAttachmentTextCacheTTL       = 24 * time.Hour
	chatAttachmentDocconvTimeout     = 45 * time.Second
	chatAttachmentHistoryLookback    = 3

	chatAttachmentBlockStartMarker = "<!-- 53AI_CHAT_ATTACHMENTS_BEGIN -->"
	chatAttachmentBlockEndMarker   = "<!-- 53AI_CHAT_ATTACHMENTS_END -->"
)

var (
	errChatAttachmentExpired  = errors.New("临时附件已过期或已被清理，请重新上传")
	errChatAttachmentTooLarge = errors.New("单个临时附件大小不能超过 20MB")
)

type chatAttachmentTextExtractor func(ctx context.Context, eid int64, uf *model.UploadFile) (string, error)

// isExternalBotChannelType 判断渠道是否为外部托管 Bot/Workflow 平台（它们各自通过上游文件接口消费附件）。
func isExternalBotChannelType(channelType int) bool {
	switch channelType {
	case model.ChannelApiDify,
		model.ChannelApi53AI,
		model.ChannelApiBailian,
		model.ChannelApiVolcengine,
		model.ChannelApiAppBuilder,
		model.ChannelApiYuanqi,
		model.ChannelApiTypeFastGpt,
		model.ChannelApiTypeMaxKB,
		model.ChannelApiTypeCozeStudio,
		model.ChannelApiTypeN8n,
		model.ChannelApiTypeTencent,
		channeltype.Coze:
		return true
	default:
		return model.IsOpenClawWSCompatibleChannelType(channelType)
	}
}

func isImageAttachmentFile(uf *model.UploadFile, filename, mimeType string) bool {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	if m == "" && uf != nil {
		m = strings.ToLower(strings.TrimSpace(uf.MimeType))
	}
	if strings.HasPrefix(m, "image/") {
		return true
	}
	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(filename)))
	if ext == "" && uf != nil {
		ext = strings.ToLower(strings.TrimSpace(uf.Extension))
	}
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".svg", ".ico", ".heic", ".heif", ".tif", ".tiff":
		return true
	}
	return false
}

func isPlainTextAttachmentFile(uf *model.UploadFile) bool {
	if uf == nil {
		return false
	}
	mime := strings.ToLower(strings.TrimSpace(uf.MimeType))
	if strings.HasPrefix(mime, "text/") || mime == "application/json" || mime == "application/xml" {
		return true
	}
	ext := strings.ToLower(strings.TrimSpace(uf.Extension))
	if ext == "" {
		ext = strings.ToLower(strings.TrimSpace(filepath.Ext(uf.FileName)))
	}
	switch ext {
	case ".txt", ".md", ".markdown", ".csv", ".json", ".xml", ".html", ".htm", ".yaml", ".yml", ".log":
		return true
	}
	return false
}

func chatAttachmentTextCacheKey(eid int64, uf *model.UploadFile) string {
	return fmt.Sprintf("chat:attachment:text:v1:%d:%d:%s", eid, uf.ID, uf.Hash)
}

func defaultExtractChatAttachmentText(ctx context.Context, eid int64, uf *model.UploadFile) (string, error) {
	if uf == nil {
		return "", errChatAttachmentExpired
	}
	if uf.Status == model.UploadStatusExpired {
		return "", errChatAttachmentExpired
	}
	if uf.Size > chatAttachmentMaxFileSizeBytes {
		return "", errChatAttachmentTooLarge
	}

	cacheKey := chatAttachmentTextCacheKey(eid, uf)
	if common.IsRedisEnabled() && common.RDB != nil && uf.ID > 0 && uf.Hash != "" {
		if cached, err := common.RedisGetWithCtx(ctx, cacheKey); err == nil && strings.TrimSpace(cached) != "" {
			return cached, nil
		}
	}

	objectKey, _ := uf.ReadableObject()
	if objectKey == "" {
		objectKey = uf.Key
	}
	if objectKey == "" || !storage.StorageInstance.Exists(objectKey) {
		return "", errChatAttachmentExpired
	}

	var extracted string
	if isPlainTextAttachmentFile(uf) {
		raw, err := storage.StorageInstance.Load(objectKey)
		if err != nil {
			return "", fmt.Errorf("读取文本附件失败: %w", err)
		}
		if !utf8.Valid(raw) {
			extracted = strings.ToValidUTF8(string(raw), "")
		} else {
			extracted = string(raw)
		}
		extracted = strings.TrimSpace(extracted)
	} else {
		if strings.TrimSpace(os.Getenv("DOC_CONVERT_BASE_URL")) == "" {
			return "", errors.New("未配置文档解析服务（DOC_CONVERT_BASE_URL），暂无法解析该格式附件")
		}
		sourceURL := uf.ParseSourceURL()
		if strings.TrimSpace(sourceURL) == "" {
			return "", errors.New("无法生成附件解析地址")
		}
		parseCtx, cancel := context.WithTimeout(ctx, chatAttachmentDocconvTimeout)
		defer cancel()
		docSvc := docconv.NewService(0)
		text, err := docSvc.ConvertSyncWithConfig(parseCtx, sourceURL, eid, uf.FileName, "", 0, 0)
		if err != nil {
			return "", fmt.Errorf("文档解析失败: %w", err)
		}
		extracted = strings.TrimSpace(text)
	}

	if extracted != "" && common.IsRedisEnabled() && common.RDB != nil && uf.ID > 0 && uf.Hash != "" {
		if err := common.RedisSetWithCtx(ctx, cacheKey, extracted, chatAttachmentTextCacheTTL); err != nil {
			logger.Warnf(ctx, "【临时附件】写入 Redis 解析缓存失败: file_id=%d err=%v", uf.ID, err)
		}
	}
	return extracted, nil
}

// collectDocumentUploadFilesFromMessageContent 提取单条用户消息中的非图片文档附件（按 file_id 去重，上限 chatAttachmentMaxFilesPerMessage）。
func collectDocumentUploadFilesFromMessageContent(content any, eid int64) []*model.UploadFile {
	parts, structured := parseMessageContentParts(content)
	if !structured || len(parts) == 0 {
		return nil
	}
	var docs []*model.UploadFile
	seen := make(map[int64]struct{})
	for _, rawPart := range parts {
		part, ok := rawPart.(map[string]any)
		if !ok {
			continue
		}
		partType := strings.ToLower(strings.TrimSpace(toString(part["type"])))
		if partType != "file" && partType != "image" {
			continue
		}
		rawContent := strings.TrimSpace(toString(part["content"]))
		if !strings.HasPrefix(rawContent, "file_id:") {
			continue
		}
		filename := strings.TrimSpace(toString(part["filename"]))
		mimeType := strings.TrimSpace(toString(part["mime_type"]))
		if partType == "image" && isImageAttachmentFile(nil, filename, mimeType) {
			continue
		}
		obj := model.ObjectStringContent{Type: partType, Content: rawContent}
		uf := obj.GetUploadFile(eid)
		if uf == nil {
			// 记录已过期或被删除时仍保留占位信息，便于明确告知模型附件已过期
			if partType == "file" {
				if filename == "" {
					filename = strings.TrimPrefix(rawContent, "file_id:")
				}
				docs = append(docs, &model.UploadFile{
					FileName: filename,
					Status:   model.UploadStatusExpired,
				})
			}
			continue
		}
		if isImageAttachmentFile(uf, filename, mimeType) {
			continue
		}
		if _, dup := seen[uf.ID]; dup {
			continue
		}
		seen[uf.ID] = struct{}{}
		docs = append(docs, uf)
		if len(docs) >= chatAttachmentMaxFilesPerMessage {
			break
		}
	}
	return docs
}

// loadRecentConversationDocumentAttachments 在多轮追问时（当前轮未重新上传附件）回溯同一会话最近几轮上传的临时文档，
// 使第 2/3 轮追问（如“把第5条违约金改写一下”）仍可复用缓存中的合同原文。
func loadRecentConversationDocumentAttachments(ctx context.Context, eid, userID, conversationID int64) []*model.UploadFile {
	if model.DB == nil || eid <= 0 || conversationID <= 0 {
		return nil
	}
	query := model.DB.WithContext(ctx).Model(&model.Message{}).
		Where("eid = ? AND conversation_id = ?", eid, conversationID)
	if userID > 0 {
		query = query.Where("user_id = ?", userID)
	}
	var recent []model.Message
	if err := query.Order("id DESC").Limit(chatAttachmentHistoryLookback).Find(&recent).Error; err != nil || len(recent) == 0 {
		return nil
	}
	for _, msg := range recent {
		if strings.TrimSpace(msg.Message) == "" {
			continue
		}
		var storedMsgs []relay_model.Message
		if err := json.Unmarshal([]byte(msg.Message), &storedMsgs); err != nil {
			continue
		}
		for i := len(storedMsgs) - 1; i >= 0; i-- {
			if storedMsgs[i].Role != "user" {
				continue
			}
			docs := collectDocumentUploadFilesFromMessageContent(storedMsgs[i].Content, eid)
			if len(docs) > 0 {
				return docs
			}
		}
	}
	return nil
}

// shouldPrepareChatDocumentAttachments 判断当前请求是否应由平台侧解析并注入临时文档附件。
func shouldPrepareChatDocumentAttachments(agent *model.Agent, chatRequest *ChatRequest) bool {
	if agent == nil || chatRequest == nil {
		return false
	}
	if isExternalBotChannelType(agent.ChannelType) {
		return false
	}
	// 单文件直读 / 知识库显式 file_ids 问答由 relay_solo_file / relay_document_qa 处理
	if chatRequest.SoloFileMode || len(chatRequest.FileIDs) > 0 {
		return false
	}
	return true
}

// prepareChatDocumentAttachments 统一解析当前轮（或本会话最近一轮）临时上传的办公文档附件，
// 按 tokenlimit 预算截断后以 <attached_document> 标签注入当前用户消息，供主 LLM 直接阅读及结合关联知识库对照核查。
func prepareChatDocumentAttachments(
	ctx context.Context,
	c *gin.Context,
	agent *model.Agent,
	chatRequest *ChatRequest,
	messageStatus *MessageStatsInfo,
	execChannel *model.Channel,
	execModel string,
	extractor chatAttachmentTextExtractor,
) int {
	if !shouldPrepareChatDocumentAttachments(agent, chatRequest) {
		return 0
	}
	lastUserIdx := -1
	for i := len(chatRequest.Messages) - 1; i >= 0; i-- {
		if chatRequest.Messages[i].Role == "user" {
			lastUserIdx = i
			break
		}
	}
	if lastUserIdx < 0 {
		return 0
	}

	docs := collectDocumentUploadFilesFromMessageContent(chatRequest.Messages[lastUserIdx].Content, agent.Eid)
	fromHistory := false
	if len(docs) == 0 && chatRequest.ConversationID > 0 && agent.AgentUsage == model.AgentUsageHub {
		userID := int64(0)
		if c != nil {
			if uid, ok := c.Get("id"); ok {
				if v, ok := uid.(int64); ok {
					userID = v
				}
			}
		}
		docs = loadRecentConversationDocumentAttachments(ctx, agent.Eid, userID, chatRequest.ConversationID)
		fromHistory = len(docs) > 0
	}
	if len(docs) == 0 {
		return 0
	}

	if extractor == nil {
		extractor = defaultExtractChatAttachmentText
	}

	if !fromHistory && messageStatus != nil && messageStatus.StepSender != nil {
		messageStatus.StepSender.SendStartStep(STEP_DOCUMENT_READ, fmt.Sprintf("正在解析上传的 %d 份文档附件...", len(docs)), map[string]interface{}{
			"file_count": len(docs),
		})
	}

	// 计算输入预算（遵循 token-budget-rules：全量输入优先、MaxTokens=0，预留 40% 给知识库 RAG 与对话历史）
	var channelID int64
	var channelConfig string
	if execChannel != nil {
		channelID = int64(execChannel.ChannelID)
		channelConfig = execChannel.Config
	}
	modelName := strings.TrimSpace(execModel)
	if modelName == "" {
		modelName = strings.TrimSpace(agent.Model)
	}
	budget := tokenlimit.ComputeBudget(ctx, channelID, channelConfig, modelName, 2000, 0, 0)
	totalDocBudget := int(float64(budget.InputAvailable) * 0.6)
	if totalDocBudget < 4000 {
		totalDocBudget = 4000
	}
	perDocBudget := totalDocBudget / len(docs)
	if perDocBudget < 1500 {
		perDocBudget = 1500
	}

	var sections []string
	parsedCount := 0
	var firstFilename string
	for _, uf := range docs {
		name := strings.TrimSpace(uf.FileName)
		if name == "" {
			name = "未命名文档"
		}
		if firstFilename == "" {
			firstFilename = name
		}
		text, err := extractor(ctx, agent.Eid, uf)
		if err != nil {
			logger.Warnf(ctx, "【临时附件】解析失败: eid=%d file=%q err=%v", agent.Eid, name, err)
			sections = append(sections, fmt.Sprintf("<attached_document filename=%q status=\"unavailable\">\n[无法读取该附件：%s]\n</attached_document>", name, err.Error()))
			continue
		}
		if strings.TrimSpace(text) == "" {
			sections = append(sections, fmt.Sprintf("<attached_document filename=%q status=\"empty\">\n[该附件未能提取到文本内容]\n</attached_document>", name))
			continue
		}
		parsedCount++
		truncatedText := tokenlimit.TruncateContent(text, perDocBudget)
		truncNote := ""
		if len(truncatedText) < len(text) {
			truncNote = "\n\n[提示：文档较长，已按模型上下文预算截断，若需全量逐条审查建议按章节拆分上传]"
		}
		sections = append(sections, fmt.Sprintf("<attached_document filename=%q>\n%s%s\n</attached_document>", name, truncatedText, truncNote))
	}

	if !fromHistory && messageStatus != nil && messageStatus.StepSender != nil {
		endMsg := fmt.Sprintf("已解析 %d 份上传文档", parsedCount)
		if parsedCount == 0 {
			endMsg = "上传文档暂不可读取"
		}
		messageStatus.StepSender.SendEndStep(STEP_DOCUMENT_READ, endMsg, map[string]interface{}{
			"file_count":   len(docs),
			"parsed_count": parsedCount,
			"file_name":    firstFilename,
		})
	}

	if len(sections) == 0 {
		return 0
	}

	header := "以下为用户随消息上传的临时文档内容（临时附件未入知识库，请结合用户问题直接审阅，并在需要时调用知识库工具对照企业标准核查）："
	if fromHistory {
		header = "以下为本会话此前上传的临时文档参考内容（若当前问题与该文档相关请直接引用核查；若无关可忽略）："
	}
	block := chatAttachmentBlockStartMarker + "\n" + header + "\n\n" + strings.Join(sections, "\n\n") + "\n" + chatAttachmentBlockEndMarker
	prependContextToLastUserMessage(chatRequest.Messages, block)
	return parsedCount
}

// stripInjectedChatAttachmentBlock 从准备落库的消息文本中剥离运行时注入的临时附件正文，
// 防止数万字符文档内容污染 messages.message 字段。
func stripInjectedChatAttachmentBlock(text string) string {
	for {
		startIdx := strings.Index(text, chatAttachmentBlockStartMarker)
		if startIdx < 0 {
			break
		}
		endIdx := strings.Index(text[startIdx:], chatAttachmentBlockEndMarker)
		if endIdx < 0 {
			break
		}
		after := startIdx + endIdx + len(chatAttachmentBlockEndMarker)
		beforePart := strings.TrimRight(text[:startIdx], "\r\n")
		afterPart := strings.TrimLeft(text[after:], "\r\n")
		if beforePart == "" {
			text = afterPart
		} else if afterPart == "" {
			text = beforePart
		} else {
			text = beforePart + "\n\n" + afterPart
		}
	}
	return text
}
