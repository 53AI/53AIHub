package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/ctxkey"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/session"
	"github.com/53AI/53AIHub/common/tokenlimit"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/common/utils/helper"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/middleware"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service"
	agentexec "github.com/53AI/53AIHub/service/agent"
	chatdebug "github.com/53AI/53AIHub/service/chat_debug"
	"github.com/53AI/53AIHub/service/hub_adaptor/custom"
	Custom_openai "github.com/53AI/53AIHub/service/hub_adaptor/custom_openai"
	Hub_openai "github.com/53AI/53AIHub/service/hub_adaptor/openai"
	"github.com/53AI/53AIHub/service/rag"
	"github.com/53AI/53AIHub/service/skill"
	"github.com/gin-gonic/gin"
	"github.com/songquanpeng/one-api/common"
	oneapi_client "github.com/songquanpeng/one-api/common/client"
	oneapi_model "github.com/songquanpeng/one-api/model"
	"github.com/songquanpeng/one-api/monitor"
	"github.com/songquanpeng/one-api/relay/adaptor"
	"github.com/songquanpeng/one-api/relay/adaptor/openai"
	"github.com/songquanpeng/one-api/relay/apitype"
	billing_ratio "github.com/songquanpeng/one-api/relay/billing/ratio"
	"github.com/songquanpeng/one-api/relay/channeltype"
	"github.com/songquanpeng/one-api/relay/constant/role"
	"github.com/songquanpeng/one-api/relay/controller"
	"github.com/songquanpeng/one-api/relay/controller/validator"
	"github.com/songquanpeng/one-api/relay/meta"
	relay_meta "github.com/songquanpeng/one-api/relay/meta"
	relay_model "github.com/songquanpeng/one-api/relay/model"
	"github.com/songquanpeng/one-api/relay/relaymode"
	"gorm.io/gorm"
)

const (
	relayAgentLoopStatsContextKey      = "relay_agent_loop_stats"
	relayAnswerStatsRecordedContextKey = "relay_answer_stats_recorded"
)

func routeSelectedSourcesAsRAG(ctx context.Context, request *ChatRequest, agent *model.Agent, result *rag.IntentClassificationResult) {
	if result.Intent != "CHITCHAT" {
		return
	}
	explicitWebSearch := request != nil && request.DatasetIsWebSearch()
	explicitEnhanced := request != nil && result.EnhancedRetrieval &&
		(request.DatasetIsWebSearch() || request.DatasetIsKnowledgeBase() || shouldRunWikiSearch(ctx, request, agent))
	if explicitWebSearch || explicitEnhanced {
		logger.Infof(ctx, "【意图路由】用户已选择联网搜索或明确要求加强检索，闲聊分类已转为检索回答")
		result.Intent = "SIMPLE_RAG"
		result.Answer = ""
	}
}

func GetSessionAgent(c *gin.Context) (agent *model.Agent, err error) {
	sessionAgent, exists := c.Get(session.SESSION_AGENT)
	if !exists {
		return nil, errors.New("agent not found")
	}
	agent, ok := sessionAgent.(*model.Agent)
	if !ok {
		return nil, errors.New("agent not found")
	}
	return agent, nil
}

func GetSessionConversation(c *gin.Context) (conversation *model.Conversation, err error) {
	sessionConversation, exists := c.Get(session.SESSION_CONVERSATION)
	if !exists {
		return nil, errors.New("conversation not found")
	}
	conversation, ok := sessionConversation.(*model.Conversation)
	if !ok {
		return nil, errors.New("conversation not found")
	}
	return conversation, nil
}

func markRelayAnswerStatsRecorded(c *gin.Context) bool {
	if c == nil || c.GetBool(relayAnswerStatsRecordedContextKey) {
		return false
	}
	c.Set(relayAnswerStatsRecordedContextKey, true)
	return true
}

func recordRelayAnswerStatsOnce(c *gin.Context, agent *model.Agent, messageStatus *MessageStatsInfo) {
	if c == nil || agent == nil || messageStatus == nil || !markRelayAnswerStatsRecorded(c) {
		return
	}

	fieldName := "quick_answers"
	fieldLabel := "快速回答"
	if messageStatus.ThinkingMode == model.ThinkingModeDeep {
		fieldName = "deep_thinking"
		fieldLabel = "深度思考模型"
	}

	// 两个统计字段共用同一条日统计记录。串行更新可避免 total_questions
	// 的异步事务与 quick/deep 事务互相抢锁，再由 IncrementField 对跨请求
	// 的死锁/serialization failure 做有限重试。
	ctx := c.Request.Context()
	go func() {
		if err := model.IncrementField(agent.Eid, agent.AgentID, "total_questions", 1); err != nil {
			logger.Errorf(ctx, "增加AI回答总数统计失败: %s", err.Error())
		}
		if err := model.IncrementField(agent.Eid, agent.AgentID, fieldName, 1); err != nil {
			logger.Errorf(ctx, "增加%s统计失败: %s", fieldLabel, err.Error())
		}
	}()
}

func resolveChatConversation(c *gin.Context, chatRequest *ChatRequest) (*model.Conversation, error) {
	if conversation, err := GetSessionConversation(c); err == nil && conversation != nil {
		return conversation, nil
	}
	if chatRequest == nil || chatRequest.ConversationID <= 0 {
		return nil, errors.New("conversation not found")
	}

	conversation, err := model.GetConversationByID(config.GetEID(c), config.GetUserId(c), chatRequest.ConversationID)
	if err != nil {
		return nil, err
	}
	if c != nil {
		c.Set(session.SESSION_CONVERSATION_ID, conversation.ConversationID)
		c.Set(session.SESSION_CONVERSATION, conversation)
	}
	return conversation, nil
}

// applyConversationDocumentScope 将创建会话时保存的单文档范围带入聊天请求。
// 请求显式传入知识范围时，以请求为准；历史 file_id 不参与运行时推断。
func applyConversationDocumentScope(chatRequest *ChatRequest, conversation *model.Conversation) {
	if chatRequest == nil || conversation == nil || conversation.DocumentID <= 0 {
		return
	}
	if len(chatRequest.FileIDs) > 0 || chatRequest.WikiSearchConfig != nil ||
		len(chatRequest.KnowledgeBaseIDs) > 0 || len(chatRequest.SpaceIDs) > 0 {
		return
	}

	switch conversation.DocumentType {
	case model.DocumentTypeFile:
		chatRequest.FileIDs = []string{hashInt64(conversation.DocumentID)}
		chatRequest.SoloFileMode = true
	case model.DocumentTypeWiki:
		enabled := true
		chatRequest.WikiSearchConfig = &WikiSearchConfig{
			Enabled:     &enabled,
			WikiPageIDs: []string{hashInt64(conversation.DocumentID)},
		}
		chatRequest.SoloFileMode = true
	}
}

// extractUploadedFilesFromMessages 从消息中提取用户上传的文件
func extractUploadedFilesFromMessages(messages []relay_model.Message, eid int64) []*model.UploadFile {
	var uploadedFiles []*model.UploadFile

	// 找最后一条用户消息
	var lastUserMessage *relay_model.Message
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			lastUserMessage = &messages[i]
			break
		}
	}

	if lastUserMessage == nil {
		return uploadedFiles
	}

	content := lastUserMessage.StringContent()
	if content == "" {
		return uploadedFiles
	}

	// 尝试解析为 ObjectStringContent 数组
	var contentObjs []model.ObjectStringContent
	if err := json.Unmarshal([]byte(content), &contentObjs); err != nil {
		// 不是 JSON 格式，视为纯文本
		return uploadedFiles
	}

	// 提取文件对象
	for _, obj := range contentObjs {
		if obj.Type == "file" || obj.Type == "image" {
			uploadFile := obj.GetUploadFile(eid)
			if uploadFile != nil {
				uploadedFiles = append(uploadedFiles, uploadFile)
			}
		}
	}

	return uploadedFiles
}

// @Summary Relay
// @Description AI聊天接口，支持文件知识库与 Wiki 动态知识组合检索。solo_file_mode=true 且传入单个 file_ids 或 wiki_search_config.wiki_page_ids 时进入单文档模式；Wiki 只有在 Agent 开启能力且请求传入 wiki_search_config.enabled=true 时执行。当enable_process_steps=true时，将返回处理步骤：kbs(知识库搜索), dcs(文档搜索), ang(回答生成)
// @Tags Relay
// @Accept json
// @Produce json
// @Param chatRequest body ChatRequest true "ChatRequest"
// @Success 500 {object} model.OpenAIErrorResponse
// @Router /v1/chat/completions [post]
// @Security BearerAuth
func Relay(c *gin.Context) {
	c.Set(ctxkey.Group, "vip")
	diagnosticStartedAt := time.Now()
	defer func() { logRelayDiagnostic(c, time.Since(diagnosticStartedAt)) }()

	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(400, model.ParamError.ToOpenAIErrorRespone(err))
		return
	}
	_, trace := chatdebug.InitTrace(c, config.GetEID(c), helper.GetRequestID(c.Request.Context()))
	defer func() {
		if trace.RequestID == "" {
			trace.RequestID = helper.GetRequestID(c.Request.Context())
		}
		if trace.RequestID == "" {
			trace.RequestID = c.GetString(helper.RequestIdKey)
		}
		trace.SetSummary(trace.Model, c.Writer.Status(), 0, nil)
		trace.FlushAsync()
	}()

	// 处理请求参数（包括参数解析、验证和转换）
	processedBody, agent, err := ProcessRequestParams(c, body)
	if agent != nil {
		if trace.EID <= 0 {
			trace.EID = agent.Eid
		}
		if trace.Model == "" {
			trace.Model = agent.Model
		}
	}
	if err != nil {
		// 根据错误类型返回不同的HTTP状态码和错误信息
		if err.Error() == "agent not found" {
			c.JSON(404, model.NotFound.ToOpenAIErrorRespone(err))
		} else {
			c.JSON(400, model.ParamError.ToOpenAIErrorRespone(err))
		}
		return
	}

	// 恢复处理后的请求体
	c.Request.Body = io.NopCloser(bytes.NewBuffer(processedBody))

	// 获取 relay 模式
	relayMode := relaymode.GetByPath(c.Request.URL.Path)

	// 处理普通聊天请求
	handleChatRequest(c, processedBody, agent, relayMode)
}

func pickAutoMatchSkill(matches []*skill.SkillMatchResult, minScore float64) *skill.SkillMatchResult {
	for _, match := range matches {
		if match == nil || match.Skill == nil {
			continue
		}
		if match.Score < minScore {
			continue
		}
		return match
	}
	return nil
}

const skillUnavailableMessage = "当前技能已停用，请重新选择技能"

// parseManualSkillName 从 /skillname 开头的用户输入中解析技能名。
// 用 strings.Fields 按任意空白切分，兼容斜杠后紧跟换行（研究任务触发格式）而非空格的情况。
func parseManualSkillName(question string) string {
	fields := strings.Fields(question)
	if len(fields) == 0 {
		return ""
	}
	return strings.TrimPrefix(fields[0], "/")
}

const runnableSkillPathSetContextKey = "agent_runnable_skill_path_set"

type runnableSkillPathSetCache struct {
	paths map[string]struct{}
}

func cacheRunnableSkillPathSet(c *gin.Context, pathSet map[string]struct{}) {
	if c == nil {
		return
	}
	c.Set(runnableSkillPathSetContextKey, runnableSkillPathSetCache{paths: pathSet})
}

func getCachedRunnableSkillPathSet(c *gin.Context) (map[string]struct{}, bool) {
	if c == nil {
		return nil, false
	}
	value, exists := c.Get(runnableSkillPathSetContextKey)
	if !exists {
		return nil, false
	}
	cached, ok := value.(runnableSkillPathSetCache)
	if !ok {
		return nil, false
	}
	return cached.paths, true
}

func runnableSkillPathsFromSet(pathSet map[string]struct{}) []string {
	if pathSet == nil {
		return nil
	}
	paths := make([]string, 0, len(pathSet))
	for skillPath := range pathSet {
		paths = append(paths, skillPath)
	}
	sort.Strings(paths)
	return paths
}

func shouldApplySkillLibraryFilter(agent *model.Agent) bool {
	return agent != nil && agent.AgentUsage == model.AgentUsageWorkAI
}

func loadRunnableSkillPathSet(ctx context.Context, agent *model.Agent, userID int64) map[string]struct{} {
	if !shouldApplySkillLibraryFilter(agent) {
		return nil
	}
	if userID <= 0 {
		return map[string]struct{}{}
	}
	skillService := service.NewSkillLibraryService()
	pathSet, err := skillService.GetAgentRunnableSkillPathSet(ctx, agent.Eid, agent.AgentID, userID)
	if err != nil {
		logger.Warnf(ctx, "【技能运行】加载Agent可用技能集合失败，按空集合处理: eid=%d agent_id=%d user_id=%d err=%v", agent.Eid, agent.AgentID, userID, err)
		return map[string]struct{}{}
	}
	return pathSet
}

func isSkillAllowedByPathSet(s *skill.Skill, allowedPathSet map[string]struct{}) bool {
	if s == nil {
		return false
	}
	if allowedPathSet == nil {
		return true
	}
	cleanPath := filepath.Clean(strings.TrimSpace(s.Path))
	if cleanPath == "" || cleanPath == "." {
		return false
	}
	_, ok := allowedPathSet[cleanPath]
	return ok
}

func filterSkillsByPathSet(skills []*skill.Skill, allowedPathSet map[string]struct{}) []*skill.Skill {
	if allowedPathSet == nil {
		return skills
	}
	result := make([]*skill.Skill, 0, len(skills))
	for _, item := range skills {
		if isSkillAllowedByPathSet(item, allowedPathSet) {
			result = append(result, item)
		}
	}
	return result
}

func filterSkillMatchByPathSet(matches []*skill.SkillMatchResult, allowedPathSet map[string]struct{}) []*skill.SkillMatchResult {
	if allowedPathSet == nil {
		return matches
	}
	result := make([]*skill.SkillMatchResult, 0, len(matches))
	for _, item := range matches {
		if item == nil || item.Skill == nil {
			continue
		}
		if isSkillAllowedByPathSet(item.Skill, allowedPathSet) {
			result = append(result, item)
		}
	}
	return result
}

func sendSkillUnavailableReply(c *gin.Context, chatRequest *ChatRequest, agent *model.Agent, relayMode int, originalQuestion string) {
	ctx := c.Request.Context()
	requestId := helper.GetRequestID(ctx)
	if requestId == "" {
		requestId = fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	requestId = ensureRequestID(c, requestId)

	if chatRequest != nil && chatRequest.Stream {
		SetupStreamInterceptor(c)
		SetUpStreamResponseHeaders(c)
	}

	messageStatus := &MessageStatsInfo{
		ThinkingMode:     model.ThinkingModeQuick,
		OriginalQuestion: originalQuestion,
		AgentModel:       agent,
		RelayMode:        relayMode,
		RequestId:        requestId,
		RequestSource:    normalizeRequestSource(chatRequest.Source),
	}
	handleOutOfRangeReply(c, chatRequest, agent, skillUnavailableMessage, requestId, relayMode, messageStatus)
}

func newSkillMessageStatsInfo(agent *model.Agent, relayMode int, requestId string, originalQuestion, rewrittenQuestion string, scope *skill.RunScope, uploadedFiles []*model.UploadFile, requestSource ...string) *MessageStatsInfo {
	source := model.MessageRequestSourceConsole
	if len(requestSource) > 0 {
		source = requestSource[0]
	}
	return &MessageStatsInfo{
		ResponseStatus:    model.ResponseStatusNormal,
		ThinkingMode:      model.ThinkingModeQuick,
		KnowledgeScope:    "",
		KnowledgeType:     model.KnowledgeTypeNone,
		OriginalQuestion:  originalQuestion,
		RewrittenQuestion: rewrittenQuestion,
		AgentModel:        agent,
		RelayMode:         relayMode,
		RequestId:         requestId,
		UploadedFiles:     uploadedFiles,
		SkillRunScope:     scope,
		RequestSource:     normalizeRequestSource(source),
	}
}

// resolveThinkingMode 根据模型名匹配 Agent 配置，返回 ThinkingMode。
func resolveThinkingMode(agent *model.Agent, modelName string) int {
	return resolveThinkingModeForRequest(agent, modelName, 0)
}

func resolveThinkingModeForRequest(agent *model.Agent, modelName string, requestedMode int) int {
	if requestedMode == model.ThinkingModeQuick || requestedMode == model.ThinkingModeDeep {
		return requestedMode
	}
	if agent == nil {
		return model.ThinkingModeQuick
	}
	if dtCfg, err := agent.GetDeepThinkingConfig(); err == nil && dtCfg != nil && dtCfg.Enable && dtCfg.ModelName == modelName {
		return model.ThinkingModeDeep
	}
	if frCfg, err := agent.GetFastReasoningConfig(); err == nil && frCfg != nil && frCfg.ModelName != nil && *frCfg.ModelName == modelName {
		return model.ThinkingModeQuick
	}
	// 免配置兜底：按模型名识别深度思考模型（如 deepseek-r1 / DeepSeek-R1 等）。
	if isDeepThinkingModelName(modelName) {
		return model.ThinkingModeDeep
	}
	return model.ThinkingModeQuick
}

// isDeepThinkingModelName 按模型名片段识别深度思考模型，免去 deep_thinking_config 配置。
// 命名约定见 docs/手册/模型目录迭代SOP.md：R1/Thinking/Reasoner/Z1 归为 Chat(deep_thinking)
func isDeepThinkingModelName(modelName string) bool {
	name := strings.ToLower(strings.TrimSpace(modelName))
	if name == "" {
		return false
	}
	for _, marker := range []string{"r1", "reasoner", "thinking", "z1"} {
		if strings.Contains(name, marker) {
			return true
		}
	}
	return false
}

func buildSkillRunScope(ctx context.Context, agent *model.Agent, eid int64, defaultCWD string, runID string) skill.RunScope {
	scope := skill.BuildDefaultRunScope()
	scope.CWD = defaultCWD
	scope.EnvVars = map[string]string{
		"SKILL_RUN_ID":  runID,
		"SKILL_RUN_CWD": defaultCWD,
	}
	scope.Secrets = map[string]string{}
	for _, secretKey := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY"} {
		if value := os.Getenv(secretKey); strings.TrimSpace(value) != "" {
			scope.Secrets[secretKey] = value
		}
	}

	// 真实配置映射：enterprise + agent
	scope.Config = map[string]bool{
		"skill.enabled": true,
	}
	for _, configType := range []string{
		model.EnterpriseConfigTypeSMTP,
		model.EnterpriseConfigTypeMobile,
		model.EnterpriseConfigTypeSSO,
	} {
		enabled, err := service.IsEnterpriseConfigEnabled(eid, configType)
		if err != nil {
			logger.Warnf(ctx, "Load enterprise config failed: eid=%d, type=%s, err=%v", eid, configType, err)
			continue
		}
		scope.Config["enterprise."+configType] = enabled
	}

	if agent != nil {
		scope.Config["agent.workai"] = agent.AgentUsage == model.AgentUsageWorkAI
		scope.Config["agent.openclaw"] = agent.IsOpenClawAgent()
		scope.Config["agent.enabled"] = agent.Enable

		if cfg, err := agent.GetWebSearchConfig(); err == nil && cfg != nil {
			scope.Config["agent.web_search"] = cfg.Enable
		}
		if cfg, err := agent.GetGraphSearchConfig(); err == nil && cfg != nil {
			scope.Config["agent.graph_search"] = cfg.Enable
			scope.Config["agent.graph_search_default"] = cfg.DefaultEnable
		}
		if cfg, err := agent.GetSkillRunConfig(); err == nil && cfg != nil {
			scope.Config["agent.skill_run"] = cfg.Enable
		}
		if cfg, err := agent.GetFastReasoningConfig(); err == nil && cfg != nil {
			scope.Config["agent.fast_reasoning"] = cfg.ChannelID != nil && cfg.ModelName != nil
		}
	}
	return scope
}

func ensureSkillSnapshot(ctx context.Context, ms *MessageStatsInfo, eid int64, requestID string, scope skill.RunScope) *skill.SkillSnapshot {
	if ms != nil && ms.SkillSnapshot != nil {
		return ms.SkillSnapshot
	}
	snapshot := skill.GetManager().CreateRunSnapshot(eid, requestID, scope)
	if ms != nil {
		ms.SkillSnapshot = snapshot
	}
	logger.Infof(ctx, "【技能快照】created: run_id=%s, runnable=%d, blocked=%d", requestID, len(snapshot.Skills), len(snapshot.Blocked))
	return snapshot
}

func findSkillInSnapshot(snapshot *skill.SkillSnapshot, skillName string) *skill.Skill {
	if snapshot == nil || strings.TrimSpace(skillName) == "" {
		return nil
	}
	for _, s := range snapshot.Skills {
		if s != nil && s.Name == skillName {
			return s
		}
	}
	return nil
}

func findBlockedReasons(snapshot *skill.SkillSnapshot, skillName string) []string {
	if snapshot == nil || strings.TrimSpace(skillName) == "" {
		return nil
	}
	return snapshot.Blocked[skillName]
}

const (
	maxInjectedHistoryTurns    = 4
	maxInjectedHistoryChars    = 12000
	maxResearchReportHistory   = 3
	maxResearchReportChars     = 30000
	minResearchReportChars     = 200
	maxHistoryMessageRuneLimit = 2000
	maxIntentConversationItems = 2
	maxIntentMessageRuneLimit  = 200
	maxIntentAnswerRuneLimit   = 800
)

func runeCount(s string) int {
	return len([]rune(s))
}

func truncateToRunes(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit])
}

func countUserMessages(messages []relay_model.Message) int {
	count := 0
	for _, message := range messages {
		if message.Role == "user" {
			count++
		}
	}
	return count
}

var memoryPrefixes = []string{"请记住", "帮我记住", "帮我记", "记住"}
var toolBehaviorKeywords = []string{"工具", "tool", "使用.*时"}

func isToolBehaviorMemory(item *model.MemoryItem) bool {
	if item == nil || item.Fact == "" {
		return false
	}
	lower := strings.ToLower(item.Fact)
	for _, kw := range toolBehaviorKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func extractMemoryFromUserMessage(text string) *model.MemoryItem {
	text = strings.TrimSpace(text)
	for _, prefix := range memoryPrefixes {
		if strings.HasPrefix(text, prefix) {
			fact := strings.TrimSpace(strings.TrimPrefix(text, prefix))
			if fact == "" {
				continue
			}
			fact = strings.TrimPrefix(fact, "：")
			fact = strings.TrimPrefix(fact, ":")
			fact = strings.TrimSpace(fact)
			return &model.MemoryItem{
				Fact:       fact,
				Source:     "user_input",
				Category:   model.CategoryFact,
				MemoryType: model.MemoryTypeKnowledge,
			}
		}
	}
	return nil
}

func getLastUserMessageText(messages []relay_model.Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "user" {
			continue
		}
		return extractTextFromMessageContent(messages[i].Content)
	}
	return ""
}

func getMessageText(msg relay_model.Message) string {
	return extractTextFromMessageContent(msg.Content)
}

func extractTextFromMessageContent(content interface{}) string {
	if contentStr, ok := content.(string); ok {
		contentStr = strings.TrimSpace(contentStr)
		parts, structured := parseMessageContentParts(contentStr)
		if !structured {
			return contentStr
		}
		content = parts
	}
	parts, _ := parseMessageContentParts(content)
	textParts := make([]string, 0, len(parts))
	for _, value := range parts {
		if part, ok := value.(map[string]any); ok {
			if _, text, ok := textPartField(part); ok && strings.TrimSpace(text) != "" {
				textParts = append(textParts, strings.TrimSpace(text))
			}
		}
	}
	return strings.TrimSpace(strings.Join(textParts, "\n"))
}

func parseMessageContentParts(content any) ([]any, bool) {
	if parts, ok := content.([]any); ok {
		return parts, true
	}
	contentStr, ok := content.(string)
	if !ok {
		return nil, false
	}
	if !json.Valid([]byte(contentStr)) {
		return nil, false
	}
	decoder := json.NewDecoder(strings.NewReader(contentStr))
	decoder.UseNumber()
	var parts []any
	if decoder.Decode(&parts) != nil || parts == nil {
		return nil, false
	}
	for _, value := range parts {
		part, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if _, _, ok := textPartField(part); ok {
			return parts, true
		}
		if _, ok := messageAttachmentType(part["type"]); ok {
			return parts, true
		}
	}
	return nil, false
}

func textPartField(part map[string]any) (string, string, bool) {
	if part["type"] != "text" {
		return "", "", false
	}
	for _, field := range []string{"content", "text"} {
		if text, ok := part[field].(string); ok {
			return field, text, true
		}
	}
	return "", "", false
}

func hasMessageTextPart(content any) bool {
	parts, structured := parseMessageContentParts(content)
	if !structured {
		_, isString := content.(string)
		return isString
	}
	for _, value := range parts {
		if part, ok := value.(map[string]any); ok {
			if _, _, ok := textPartField(part); ok {
				return true
			}
		}
	}
	return false
}

func currentUserAttachmentTypes(messages []relay_model.Message, scopedFileIDs ...string) []string {
	scoped := make(map[int64]bool, len(scopedFileIDs))
	for _, id := range scopedFileIDs {
		if decoded, err := hashids.TryParseID(id); err == nil {
			scoped[decoded] = true
		}
	}

	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "user" {
			continue
		}
		parts, _ := parseMessageContentParts(messages[i].Content)
		seen := make(map[string]struct{})
		var types []string
		for _, value := range parts {
			part, ok := value.(map[string]any)
			if !ok {
				continue
			}
			typeName, ok := messageAttachmentType(part["type"])
			if typeName == "file" && len(scoped) > 0 {
				id := toString(part["file_id"])
				if id == "" && strings.HasPrefix(toString(part["content"]), "file_id:") {
					id = strings.TrimPrefix(toString(part["content"]), "file_id:")
				}
				if decoded, err := hashids.TryParseID(id); err == nil && scoped[decoded] {
					continue
				}
			}
			if ok {
				if _, exists := seen[typeName]; !exists {
					seen[typeName] = struct{}{}
					types = append(types, typeName)
				}
			}
		}
		return types
	}
	return nil
}

func messageAttachmentType(value any) (string, bool) {
	typeName, ok := value.(string)
	if !ok {
		return "", false
	}
	typeName = strings.ToLower(strings.TrimSpace(typeName))
	switch typeName {
	case "image", "file", "image_url", "file_url", "input_image", "input_file", "input_audio", "audio", "video", "video_url":
		return typeName, true
	default:
		return "", false
	}
}

func rewriteMessageText(content any, rewrite func(string, int, int) string) any {
	parts, structured := parseMessageContentParts(content)
	if !structured {
		if contentStr, ok := content.(string); ok {
			return rewrite(contentStr, 0, 1)
		}
		return content
	}
	updated := append([]any(nil), parts...)
	textIndexes := make([]int, 0, len(parts))
	fields := make([]string, len(parts))
	for i, value := range parts {
		if part, ok := value.(map[string]any); ok {
			fields[i], _, _ = textPartField(part)
			if fields[i] != "" {
				textIndexes = append(textIndexes, i)
			}
		}
	}
	if len(textIndexes) == 0 {
		return content
	}
	for i, partIndex := range textIndexes {
		part := make(map[string]any, len(parts[partIndex].(map[string]any)))
		for key, value := range parts[partIndex].(map[string]any) {
			part[key] = value
		}
		field := fields[partIndex]
		part[field] = rewrite(part[field].(string), i, len(textIndexes))
		updated[partIndex] = part
	}
	return encodeMessageContentParts(content, updated)
}

func encodeMessageContentParts(original any, parts []any) any {
	if _, ok := original.(string); ok {
		encoded, err := json.Marshal(parts)
		if err == nil {
			return string(encoded)
		}
		return original
	}
	return parts
}

func buildHistoryMessagesFromStored(stored []*model.Message, maxTurns int, maxChars int) []relay_model.Message {
	historyMessages, _ := buildHistoryMessagesWithExtrasFromStored(stored, maxTurns, maxChars)
	return historyMessages
}

func buildHistoryMessagesWithExtrasFromStored(stored []*model.Message, maxTurns int, maxChars int) ([]relay_model.Message, map[int]map[string]interface{}) {
	if len(stored) == 0 || maxTurns <= 0 || maxChars <= 0 {
		return nil, nil
	}

	type historyPair struct {
		question         string
		answer           string
		reasoningContent string
	}

	pairsDesc := make([]historyPair, 0, maxTurns)
	usedChars := 0

	for _, record := range stored {
		question := strings.TrimSpace(record.OriginalQuestion)
		if question == "" {
			continue
		}
		answer := strings.TrimSpace(record.Answer)
		reasoningContent := strings.TrimSpace(record.ReasoningContent)

		question = truncateToRunes(question, maxHistoryMessageRuneLimit)
		answer = truncateToRunes(answer, maxHistoryMessageRuneLimit)
		reasoningContent = truncateToRunes(reasoningContent, maxHistoryMessageRuneLimit)

		pairChars := runeCount(question) + runeCount(answer)
		if pairChars == 0 {
			continue
		}

		if usedChars+pairChars > maxChars {
			remaining := maxChars - usedChars
			if remaining <= 0 {
				break
			}
			if runeCount(question) > remaining {
				question = truncateToRunes(question, remaining)
				answer = ""
				reasoningContent = ""
			} else {
				answer = truncateToRunes(answer, remaining-runeCount(question))
				if answer == "" {
					reasoningContent = ""
				}
			}
			pairChars = runeCount(question) + runeCount(answer)
			if pairChars == 0 {
				break
			}
		}

		pairsDesc = append(pairsDesc, historyPair{
			question:         question,
			answer:           answer,
			reasoningContent: reasoningContent,
		})
		usedChars += pairChars

		if len(pairsDesc) >= maxTurns || usedChars >= maxChars {
			break
		}
	}

	if len(pairsDesc) == 0 {
		return nil, nil
	}

	historyMessages := make([]relay_model.Message, 0, len(pairsDesc)*2)
	assistantExtras := make(map[int]map[string]interface{})
	assistantOrdinal := 0
	for i := len(pairsDesc) - 1; i >= 0; i-- {
		pair := pairsDesc[i]
		if pair.question != "" {
			historyMessages = append(historyMessages, relay_model.Message{
				Role:    "user",
				Content: pair.question,
			})
		}
		if pair.answer != "" {
			historyMessages = append(historyMessages, relay_model.Message{
				Role:    "assistant",
				Content: pair.answer,
			})
			if pair.reasoningContent != "" {
				assistantExtras[assistantOrdinal] = map[string]interface{}{
					"reasoning_content": pair.reasoningContent,
				}
			}
			assistantOrdinal++
		}
	}

	if len(assistantExtras) == 0 {
		assistantExtras = nil
	}
	return historyMessages, assistantExtras
}

// isInjectableResearchReport 判断研究消息是否为有效报告。上游故障会产生
// "line 1089" 之类的极短垃圾答案，若喂回下一次运行会被模型照抄形成恶性循环。
// 有效报告要么含研究结果 JSON 标记，要么篇幅足够长（Markdown 报告）。
func isInjectableResearchReport(answer string) bool {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return false
	}
	if strings.Contains(answer, `"executive_summary"`) || strings.Contains(answer, `"report_markdown"`) {
		return true
	}
	return runeCount(answer) >= minResearchReportChars
}

func injectRecentConversationHistory(ctx context.Context, chatRequest *ChatRequest, eid int64, userID int64) (map[int]map[string]interface{}, int) {
	if chatRequest == nil || chatRequest.ConversationID <= 0 || userID <= 0 {
		return nil, 0
	}
	if countUserMessages(chatRequest.Messages) > 1 {
		return nil, 0
	}

	conversation, err := model.GetConversationByID(eid, userID, chatRequest.ConversationID)
	if err != nil {
		logger.Warnf(ctx, "Skip history injection: conversation not accessible, eid=%d user_id=%d conversation_id=%d err=%v",
			eid, userID, chatRequest.ConversationID, err)
		return nil, 0
	}

	// 历史原文与摘要游标均按消息 ID 排序，避免 created_time 相同时历史顺序不稳定。
	stored, err := model.GetMessagesByConversationIDWithDirectionAfter(eid, chatRequest.ConversationID, 0, maxInjectedHistoryTurns*3, "desc")
	if err != nil {
		logger.Warnf(ctx, "Load conversation history failed, conversation_id=%d err=%v", chatRequest.ConversationID, err)
		return nil, 0
	}
	var reportMessages []*model.Message
	if conversation.Source == "research" {
		result := model.DB.WithContext(ctx).
			Where("eid = ? AND conversation_id = ? AND original_question LIKE ?", eid, chatRequest.ConversationID, "/continuous-research%").
			Order("id ASC").Find(&reportMessages)
		if result.Error != nil {
			logger.Warnf(ctx, "读取研究报告对话原始消息失败，conversation_id=%d err=%v", chatRequest.ConversationID, result.Error)
			return nil, 0
		}
		if len(reportMessages) > 0 {
			reportMessageIDs := make(map[int64]struct{}, len(reportMessages))
			for _, reportMessage := range reportMessages {
				reportMessageIDs[reportMessage.ID] = struct{}{}
			}
			filtered := stored[:0]
			for _, item := range stored {
				if _, isReport := reportMessageIDs[item.ID]; !isReport {
					filtered = append(filtered, item)
				}
			}
			stored = filtered
		}
	}

	// 摘要生成是异步的。若摘要滞后于最近四轮，保留未被摘要覆盖的原始消息，
	// 仍受统一字符预算约束，避免中间轮次在异步间隙消失。
	historyTurns := maxInjectedHistoryTurns
	if len(stored) > historyTurns {
		if summary, summaryErr := model.GetConversationSummary(eid, chatRequest.ConversationID); summaryErr == nil && summary != nil {
			if pending, pendingErr := model.GetMessagesByConversationIDWithDirectionAfter(eid, chatRequest.ConversationID, summary.CoveredThroughMessageID, 100, "desc"); pendingErr == nil && len(pending) > historyTurns {
				stored = pending
				historyTurns = len(pending)
			}
		} else {
			// 尚未生成首次摘要：先在字符预算内保留已有的更多原始历史。
			historyTurns = len(stored)
		}
	}
	historyMessages, historyAssistantExtras := buildHistoryMessagesWithExtrasFromStored(stored, historyTurns, maxInjectedHistoryChars)
	if len(reportMessages) > 0 {
		// 只把有效报告按 id 升序注入，跳过上游故障产生的垃圾答案。
		validReports := make([]*model.Message, 0, len(reportMessages))
		for _, reportMessage := range reportMessages {
			if isInjectableResearchReport(reportMessage.Answer) {
				validReports = append(validReports, reportMessage)
			}
		}
		// 只取最近若干次报告并套字符预算，避免 prompt 无限膨胀。
		if len(validReports) > maxResearchReportHistory {
			validReports = validReports[len(validReports)-maxResearchReportHistory:]
		}
		reportChars := 0
		injectable := make([]*model.Message, 0, len(validReports))
		for i := len(validReports) - 1; i >= 0; i-- {
			answerRunes := runeCount(strings.TrimSpace(validReports[i].Answer))
			if reportChars+answerRunes > maxResearchReportChars && len(injectable) > 0 {
				break
			}
			injectable = append(injectable, validReports[i])
			reportChars += answerRunes
		}
		reportHistory := make([]relay_model.Message, 0, len(injectable)*2)
		for i := len(injectable) - 1; i >= 0; i-- {
			reportMessage := injectable[i]
			reportHistory = append(reportHistory,
				relay_model.Message{Role: "user", Content: reportMessage.OriginalQuestion},
				relay_model.Message{Role: "assistant", Content: reportMessage.Answer},
			)
		}
		historyMessages = append(reportHistory, historyMessages...)
	}
	if len(historyMessages) == 0 {
		return nil, 0
	}

	if len(chatRequest.Messages) > 0 && chatRequest.Messages[0].Role == role.System {
		merged := make([]relay_model.Message, 0, 1+len(historyMessages)+len(chatRequest.Messages)-1)
		merged = append(merged, chatRequest.Messages[0])
		merged = append(merged, historyMessages...)
		merged = append(merged, chatRequest.Messages[1:]...)
		chatRequest.Messages = merged
	} else {
		merged := make([]relay_model.Message, 0, len(historyMessages)+len(chatRequest.Messages))
		merged = append(merged, historyMessages...)
		merged = append(merged, chatRequest.Messages...)
		chatRequest.Messages = merged
	}

	isTruncated := len(stored) > len(historyMessages)/2
	logger.Infof(ctx, "【探讨-上下文监测】历史注入: conversation_id=%d, injected_messages=%d, max_turns=%d, max_chars=%d, is_truncated=%v",
		chatRequest.ConversationID, len(historyMessages), historyTurns, maxInjectedHistoryChars, isTruncated)
	return historyAssistantExtras, countAssistantMessages(historyMessages)
}

func buildIntentConversationFromMessages(messages []relay_model.Message, currentQuery string, maxItems int) []rag.ConversationItem {
	if len(messages) == 0 || maxItems <= 0 {
		return nil
	}

	pairs := make([]rag.ConversationItem, 0, maxItems)
	normalizedCurrent := strings.TrimSpace(currentQuery)

	for i := 0; i < len(messages); i++ {
		msg := messages[i]
		if msg.Role != "user" {
			continue
		}

		query := getMessageText(msg)
		if query == "" {
			continue
		}

		answer := ""
		for j := i + 1; j < len(messages); j++ {
			next := messages[j]
			if next.Role == "assistant" {
				answer = getMessageText(next)
				break
			}
			if next.Role == "user" {
				break
			}
		}

		// currentQuery 会单独通过 request.Query 传入，这里只保留历史对话。
		if normalizedCurrent != "" && query == normalizedCurrent && answer == "" {
			continue
		}

		query = truncateToRunes(query, maxIntentMessageRuneLimit)
		answer = truncateToRunes(answer, maxIntentAnswerRuneLimit)
		pairs = append(pairs, rag.ConversationItem{
			Query:  query,
			Answer: answer,
		})
	}

	if len(pairs) > maxItems {
		return pairs[len(pairs)-maxItems:]
	}
	return pairs
}

// setNormalizedRetrievalQuery 只改变检索用查询，不覆盖原始用户消息及其附件。
func setNormalizedRetrievalQuery(status *MessageStatsInfo, normalizedQuery string) {
	if normalizedQuery = strings.TrimSpace(normalizedQuery); normalizedQuery != "" {
		status.RewrittenQuestion = normalizedQuery
	}
}

// normalizeSoloDocumentFollowUp 仅为单文档连续追问消解指代，不改变单文档的 RAG 路由。
func normalizeSoloDocumentFollowUp(ctx context.Context, agent *model.Agent, chatRequest *ChatRequest, status *MessageStatsInfo, attachmentTypes []string) {
	query := status.OriginalQuestion
	if status.RewrittenQuestion != "" {
		query = status.RewrittenQuestion
	}
	history := buildIntentConversationFromMessages(chatRequest.Messages, query, maxIntentConversationItems)
	if len(history) == 0 {
		return
	}

	configSvc := rag.NewChunkConfigService(model.DB)
	config, err := configSvc.GetEnterpriseEmbeddingConfig(agent.Eid)
	if err != nil {
		config, err = configSvc.GetSystemDefaultConfig(model.ChunkTypeDefault)
	}
	if err != nil || config == nil {
		logger.Warnf(ctx, "【单文档追问】无法获取意图模型配置，按原问题检索: %v", err)
		return
	}

	result, err := rag.NewContentGeneratorService(model.DB).GenerateFastIntentRoute(ctx, agent.Eid, config,
		&rag.IntentClassificationRequest{Query: query, Conversation: history, AttachmentTypes: attachmentTypes}, nil, agent)
	if err != nil {
		logger.Warnf(ctx, "【单文档追问】指代消解失败，按原问题检索: %v", err)
		return
	}
	if result != nil {
		setNormalizedRetrievalQuery(status, result.NormalizedQuery)
	}
}

func appendAnswerPreferenceToLastUserMessage(messages []relay_model.Message, preference string) []relay_model.Message {
	preference = strings.TrimSpace(preference)
	if preference == "" {
		return messages
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "user" {
			continue
		}
		original := messages[i].Content
		if hasMessageTextPart(original) {
			messages[i].Content = rewriteMessageText(original, func(text string, index, total int) string {
				if index == total-1 {
					if strings.TrimSpace(text) == "" {
						return preference
					}
					return text + "\n\n" + preference
				}
				return text
			})
		} else {
			messages[i].Content = appendMessageTextPart(original, preference)
		}
		break
	}
	return messages
}

func appendMessageTextPart(content any, text string) any {
	parts, structured := parseMessageContentParts(content)
	if !structured {
		return content
	}
	field := "text"
	if _, ok := content.(string); ok {
		field = "content"
	}
	parts = append(parts, map[string]any{"type": "text", field: text})
	return encodeMessageContentParts(content, parts)
}

func shouldApplyOutOfRangeReply(attachmentTypes []string) bool {
	return len(attachmentTypes) == 0
}

// applyOutOfRangeContinuePrompt 超纲回复"继续生成"模式下，用兜底提示词替换最后一条用户消息。
// 供 CHITCHAT 空回答分支与 RAG 无来源分支共用，避免两处逻辑发散。
func applyOutOfRangeContinuePrompt(chatRequest *ChatRequest, prompt string) {
	if prompt == "" {
		return
	}
	for i := len(chatRequest.Messages) - 1; i >= 0; i-- {
		if chatRequest.Messages[i].Role == "user" {
			chatRequest.Messages[i].Content = prompt
			break
		}
	}
}

// handleChatRequest 处理标准聊天请求
// Dify 对话应用由上游托管执行和维护上下文，不使用本地工具循环。
func shouldBypassLocalAgentLoop(agent *model.Agent) bool {
	return agent != nil && agent.ChannelType == model.ChannelApiDify
}

func handleChatRequest(c *gin.Context, body []byte, agent *model.Agent, relayMode int) {
	if agent != nil && agent.IsOpenClawWSCompatible() {
		handleOpenClawWSStatelessChat(c, body, agent, relayMode)
		return
	}
	requestStartedAt := time.Now()

	var chatRequest ChatRequest
	if err := json.Unmarshal(body, &chatRequest); err != nil {
		c.JSON(400, model.ParamError.ToOpenAIErrorRespone(err))
		return
	}

	requestAssistantExtras := extractAssistantMessageExtrasFromBody(body)
	requestPassthroughFields := extractRequestPassthroughFields(body)
	if len(requestPassthroughFields) > 0 {
		storeRequestPassthroughFields(c, requestPassthroughFields)
	}

	requestCtx, execCtx, requestID := prepareDetachedExecutionContext(c, helper.GetRequestID(c.Request.Context()))
	var eid int64
	if agent != nil {
		eid = agent.Eid
	} else {
		eid = config.GetEID(c)
	}
	trace := chatdebug.GetTrace(execCtx)
	if trace == nil {
		_, trace = chatdebug.InitTrace(c, eid, requestID)
	} else {
		trace.EID = eid
		trace.RequestID = requestID
	}
	if agent != nil && trace.Model == "" {
		trace.Model = agent.Model
	}
	execCtx = chatdebug.WithTrace(execCtx, trace)
	defer func() {
		if trace != nil {
			trace.SetSummary(trace.Model, c.Writer.Status(), 0, nil)
			trace.FlushAsync()
		}
	}()
	executionCtx := execCtx
	if config.AGENT_MAX_WALL_CLOCK_SECONDS > 0 {
		var executionDeadlineCancel context.CancelFunc
		executionCtx, executionDeadlineCancel = context.WithDeadline(
			execCtx,
			requestStartedAt.Add(time.Duration(config.AGENT_MAX_WALL_CLOCK_SECONDS)*time.Second),
		)
		defer executionDeadlineCancel()
	}
	runCtx, runCancel := startAgentRunCancelWatcher(executionCtx, agent.Eid, requestID, time.Second)
	defer runCancel()
	if c != nil && c.Request != nil {
		c.Request = c.Request.WithContext(chatdebug.WithTrace(runCtx, trace))
	}
	ctx := c.Request.Context()
	var runEventSink *service.AgentRunEventSink
	var requestRunID string
	var requestConversationID int64

	if conversation, convErr := resolveChatConversation(c, &chatRequest); convErr == nil && conversation != nil {
		applyConversationDocumentScope(&chatRequest, conversation)
		runSvc := service.NewAgentRunService()
		run, created, runErr := runSvc.EnsureRunForRequest(ctx, agent.Eid, conversation.ConversationID, 0, requestID)
		if runErr != nil {
			logger.Warnf(ctx, "创建 agent run 失败: conversation_id=%d request_id=%s err=%v", conversation.ConversationID, requestID, runErr)
		} else if run != nil {
			requestRunID = run.RunID
			requestConversationID = run.ConversationID
			c.Set(session.SESSION_AGENT_RUN_ID, run.RunID)
			runEventSink = installAgentRunEventSink(c, agent.Eid, requestID, run.RunID)
			ctx = c.Request.Context()
			if created {
				if err := runEventSink.Enqueue(model.AgentRunEventRunCreated, 0, map[string]interface{}{
					"conversation_id": conversation.ConversationID,
					"request_id":      requestID,
				}); err != nil {
					logger.Warnf(ctx, "AgentRun created 事件入队失败: run_id=%s err=%v", run.RunID, err)
				}
			}
		}
	}
	if requestRunID != "" {
		// Request-level safety net: every handler return must leave the Run
		// terminal. Normal paths finalize successfully before this defer runs;
		// this only closes a Run left active by an unhandled branch or error.
		defer func() {
			finalizeCtx := context.Background()
			if err := finalizeAgentRunOnRequestExit(finalizeCtx, agent.Eid, requestRunID); err != nil {
				logger.Warnf(finalizeCtx, "【诊断-AgentRun】请求退出兜底收尾失败: eid=%d run_id=%s request_id=%s err=%v",
					agent.Eid, requestRunID, requestID, err)
			}
		}()
	}
	if runEventSink != nil {
		defer func() {
			drainAgentRunEventSink(c.Request.Context(), runEventSink, requestID)
		}()
	}
	// Install the request-level terminal owner before any routing branch can
	// return. Manual /skill requests used to bypass the later setup point,
	// leaving compact streams with a deferred-but-never-written [DONE].
	if chatRequest.Stream {
		c.Set("relay_diagnostic_streaming", true)
		SetupStreamInterceptor(c)
		SetUpStreamResponseHeaders(c)
		defer installDeferredStreamDone(c)()
		logger.Infof(ctx, "【诊断-流结束】聊天流收尾器初始化完成: request_id=%s compact=%v writer=%T", requestID, config.IsSSECompactMode(), c.Writer)
	}

	// 设置 EnableProcessSteps 默认值为 true
	if !chatRequest.EnableProcessSteps {
		chatRequest.EnableProcessSteps = true
	}

	// 检查是否启用问题改写功能
	var originalQuestion, rewrittenQuestion string

	originalQuestion = getLastUserMessageText(chatRequest.Messages)
	if trace != nil && originalQuestion != "" {
		trace.SetQuery(originalQuestion)
	}

	currentUserID := config.GetUserId(c)
	maxTurns := effectiveAgentMaxTurns(config.AGENT_MAX_TURNS, config.AGENT_MAX_TURNS_HARD_LIMIT)
	deadline := time.Time{}
	if config.AGENT_MAX_WALL_CLOCK_SECONDS > 0 {
		deadline = requestStartedAt.Add(time.Duration(config.AGENT_MAX_WALL_CLOCK_SECONDS) * time.Second)
	}
	requestExecutionContext := agentexec.NewExecutionContext(agentexec.Config{
		RequestID: requestID, EID: agent.Eid, AgentID: agent.AgentID, UserID: currentUserID,
		ConversationID: requestConversationID, RunID: requestRunID, Model: agent.Model,
		MaxTurns: maxTurns, Deadline: deadline, StartedAt: requestStartedAt,
	})
	c.Set(agentExecutionContextGinKey, requestExecutionContext)
	defer logAgentExecutionSummary(ctx, requestExecutionContext)

	// 托管对话直接转发当前轮用户消息；不执行本地意图路由、技能或 Agent Loop。
	if shouldBypassLocalAgentLoop(agent) {
		messageStatus := newSkillMessageStatsInfo(agent, relayMode, requestID, originalQuestion, "",
			nil, extractUploadedFilesFromMessages(chatRequest.Messages, agent.Eid), normalizeRequestSource(chatRequest.Source))
		messageStatus.StepSender = NewProcessSender(c, requestID, &chatRequest, messageStatus)
		logger.Infof(ctx, "【外接智能体】Dify 对话直接执行，跳过本地 Agent Loop：agent_id=%d", agent.AgentID)
		processChatRequestV2(c, &chatRequest, ctx, messageStatus)
		return
	}
	if currentUserID > 0 && originalQuestion != "" {
		if item := extractMemoryFromUserMessage(originalQuestion); item != nil {
			item.Time = time.Now().UnixMilli()
			if isToolBehaviorMemory(item) {
				lesson := model.ToolLessonItem{
					ToolName: "all",
					Lesson:   item.Fact,
					Success:  true,
					Time:     item.Time,
				}
				if err := model.AppendToolLesson(agent.Eid, agent.AgentID, currentUserID, lesson); err != nil {
					logger.Warnf(c, "【记忆录入】工具教训写入失败: eid=%d, agent_id=%d, user_id=%d, err=%v", agent.Eid, agent.AgentID, currentUserID, err)
				} else {
					logger.Infof(c, "【记忆录入】已写入工具教训: eid=%d, agent_id=%d, user_id=%d, lesson=%s", agent.Eid, agent.AgentID, currentUserID, item.Fact)
				}
			} else {
				if err := model.MergeSmartMemory(agent.Eid, currentUserID, []model.MemoryItem{*item}); err != nil {
					logger.Warnf(c, "【记忆录入】记忆写入失败: eid=%d, user_id=%d, err=%v", agent.Eid, currentUserID, err)
				} else {
					service.InvalidateUserMemoryCache(agent.Eid)
					logger.Infof(c, "【记忆录入】已写入记忆: eid=%d, user_id=%d, fact=%s", agent.Eid, currentUserID, item.Fact)
				}
			}
		}
	}
	var currentUser *model.User
	if currentUserID > 0 {
		var userErr error
		currentUser, userErr = model.GetUserByID(currentUserID)
		if userErr != nil {
			logger.Warnf(c.Request.Context(), "加载会话用户失败: userID=%d, err=%v", currentUserID, userErr)
		}
	}

	workAIKnowledgeDisabled := shouldDisableKnowledgeSearchForUser(agent, currentUser)
	c.Set("workai_knowledge_disabled", workAIKnowledgeDisabled)
	if workAIKnowledgeDisabled {
		clearKnowledgeSearchScope(&chatRequest)
		logger.Infof(c.Request.Context(), "【知识库限制】WorkAI 注册用户禁用知识库检索: userID=%d, eid=%d, agentID=%d", currentUserID, agent.Eid, agent.AgentID)
	}

	// 探讨/录音应用自由探讨模式：若无显式指定单文件或知识库，自动挂载当前老板独立个人知识库 (Slice 2)
	autoAttachPersonalLibraryIfFreeDiscussion(c.Request.Context(), agent, currentUserID, &chatRequest)
	// 对话型(Prompt/Hub)智能体关联知识库：服务端硬锁管理员配置的空间/知识库范围，阻断客户端篡改越权
	boundHubKB := applyAgentBoundKnowledgeScope(c, agent, &chatRequest)
	if boundHubKB {
		logger.Infof(c.Request.Context(), "【知识范围】对话型智能体已锁定管理员配置的知识库范围：agent_id=%d，空间数=%d，知识库数=%d，公开免鉴权=%t",
			agent.AgentID, len(chatRequest.SpaceIDs), len(chatRequest.KnowledgeBaseIDs), shouldSkipKBUserPermission(c, agent))
	}
	// 兼容前端只传当前轮消息：按 conversation_id 自动补最近几轮历史，并做长度预算裁剪，避免上下文超限。
	historyAssistantExtras, historyAssistantCount := injectRecentConversationHistory(c.Request.Context(), &chatRequest, agent.Eid, currentUserID)

	// 探讨 Agent 持久化增量会话摘要注入 (Phase 2A)：在最近历史对话前注入早期历史摘要
	injectConversationSummaryIfEnabled(c.Request.Context(), agent, &chatRequest, currentUserID)
	// 探讨 Agent 专用上下文使用规则（提示层；Phase 2E Slice 3）
	injectDiscussionContextPolicyIfEnabled(c.Request.Context(), agent, &chatRequest)
	if len(historyAssistantExtras) > 0 || len(requestAssistantExtras) > 0 {
		shiftedRequestAssistantExtras := requestAssistantExtras
		if historyAssistantCount > 0 {
			shiftedRequestAssistantExtras = shiftAssistantOrdinalExtras(requestAssistantExtras, historyAssistantCount)
		}
		storeAssistantMessageExtras(c, mergeAssistantOrdinalExtras(historyAssistantExtras, shiftedRequestAssistantExtras))
	}

	var runnableSkillPathSet map[string]struct{}

	// 处理手动触发技能 (/skillname)
	// 如果用户问题以 / 开头，尝试直接匹配技能
	if strings.HasPrefix(originalQuestion, "/") {
		skillName := parseManualSkillName(originalQuestion)
		blockedRequestID := helper.GetRequestID(c.Request.Context())
		if blockedRequestID == "" {
			blockedRequestID = fmt.Sprintf("req-%d", time.Now().UnixNano())
		}
		blockedRequestID = ensureRequestID(c, blockedRequestID)
		scope := buildSkillRunScope(c.Request.Context(), agent, agent.Eid, ".", blockedRequestID)
		runnableSkillPathSet = loadRunnableSkillPathSet(c.Request.Context(), agent, currentUserID)
		cacheRunnableSkillPathSet(c, runnableSkillPathSet)
		requestExecutionContext.UpdateRunnableSkillPaths(runnableSkillPathsFromSet(runnableSkillPathSet))
		rawSkill := skill.GetManager().GetSkill(agent.Eid, skillName)
		if rawSkill == nil || !isSkillAllowedByPathSet(rawSkill, runnableSkillPathSet) {
			logger.Infof(c.Request.Context(), "【技能运行】手动触发技能不存在: skill=%s, user_id=%d", skillName, currentUserID)
			sendSkillUnavailableReply(c, &chatRequest, agent, relayMode, originalQuestion)
			return
		}
		matchedSkill := rawSkill
		logger.Infof(c.Request.Context(), "Manual Skill Trigger: %s", matchedSkill.Name)
		// 直接进入技能执行流程
		requestId := requestID

		messageStatus := newSkillMessageStatsInfo(agent, relayMode, requestId, originalQuestion, "", &scope, extractUploadedFilesFromMessages(chatRequest.Messages, agent.Eid), normalizeRequestSource(chatRequest.Source))
		messageStatus.SkillSnapshot = skill.GetManager().CreateRunSnapshot(agent.Eid, requestId, scope)
		stepSender := NewProcessSender(c, requestId, &chatRequest, messageStatus)
		messageStatus.StepSender = stepSender

		// 发送技能路由步骤
		messageStatus.StepSender.SendStartStep(STEP_SKILL_ROUTING, "正在激活手动技能...", nil)
		messageStatus.StepSender.SendEndStep(STEP_SKILL_ROUTING, fmt.Sprintf("已激活技能: %s", matchedSkill.Name), map[string]interface{}{
			"skill_name": matchedSkill.Name,
			"manual":     true,
		})

		// Set RouterResult for manual trigger too
		messageStatus.RouterResult = &RouterResult{
			Skill: matchedSkill,
		}

		executeSkill(c, &chatRequest, requestCtx, ctx, messageStatus, matchedSkill)
		return
	}

	requestId := requestID

	runScope := buildSkillRunScope(ctx, agent, agent.Eid, ".", requestId)

	messageStatus := newSkillMessageStatsInfo(agent, relayMode, requestId, originalQuestion, rewrittenQuestion, &runScope, extractUploadedFilesFromMessages(chatRequest.Messages, agent.Eid), normalizeRequestSource(chatRequest.Source))
	stepSender := NewProcessSender(c, requestId, &chatRequest, messageStatus)
	messageStatus.StepSender = stepSender
	runnableSkillPathSet, skillSnapshot := prepareIntentRoutingPrerequisites(
		ctx,
		shouldApplySkillLibraryFilter(agent),
		func(callCtx context.Context) map[string]struct{} {
			return loadRunnableSkillPathSet(callCtx, agent, currentUserID)
		},
		func(callCtx context.Context) *skill.SkillSnapshot {
			return ensureSkillSnapshot(callCtx, nil, agent.Eid, requestId, runScope)
		},
	)
	cacheRunnableSkillPathSet(c, runnableSkillPathSet)
	requestExecutionContext.UpdateRunnableSkillPaths(runnableSkillPathsFromSet(runnableSkillPathSet))
	messageStatus.SkillSnapshot = skillSnapshot

	// 流式请求在进入路由前提前创建 master message，确保 RAG/意图识别步骤可以立即输出首帧
	if chatRequest.Stream {
		meta := GetByContext(c)
		meta.IsStream = chatRequest.Stream
		initialModel := chatRequest.Model
		if initialModel == "" || strings.HasPrefix(initialModel, "agent-") {
			initialModel = agent.Model
		}
		messageStatus.ThinkingMode = resolveThinkingModeForRequest(agent, initialModel, chatRequest.ThinkingMode)
		initialTextRequest := &relay_model.GeneralOpenAIRequest{
			Messages: chatRequest.Messages,
			Model:    initialModel,
			Stream:   chatRequest.Stream,
		}
		if conversation, err := GetSessionConversation(c); err == nil {
			if messageID, err := ensureStreamingMasterMessageBeforeRAG(c, &chatRequest, agent, currentUserID, conversation.ConversationID, initialTextRequest, meta, requestId, messageStatus); err != nil {
				logger.Warnf(c.Request.Context(), "提前创建流式消息失败: %v", err)
			} else if messageID > 0 {
				logger.Debugf(c.Request.Context(), "【技能运行】流式消息已提前创建: message_id=%d", messageID)
			}
		} else {
			logger.Warnf(c.Request.Context(), "提前创建流式消息失败，无法获取会话: %v", err)
		}
	}

	relayRouter := NewRelayRouter(&chatRequest, messageStatus)
	currentAttachmentTypes := currentIntentAttachmentTypes(&chatRequest, agent)
	if relayResult := relayRouter.Level1Router(); relayResult != nil && relayResult.ReplyStop {
		// 处理预设回答，预设的配置明前还没确定
		handleOutOfRangeReply(c, &chatRequest, agent, relayResult.Content, requestId, relayMode, messageStatus)
		return
	}

	var resolvedTrackChannel *model.Channel
	var resolvedTrackModel string
	var resolvedModelCaps rag.ModelCapabilities
	var multimodalOutcome multimodalPreparationOutcome
	var preSourcePlan ragSourcePlan
	if agentSupportsKnowledgeRAG(agent) && (agenticRAGEnabled(agent.Eid) || multimodalEarlyFusionEnabled(agent.Eid) || boundHubKB) {
		if ch, mdl, resolveErr := resolveExecutionChannel(ctx, agent, chatRequest.Model); resolveErr == nil {
			resolvedTrackChannel = ch
			resolvedTrackModel = mdl
			resolvedModelCaps = rag.ResolveModelCapabilities(agent.Eid, ch, mdl)
			if messageStatus.ThinkingMode == 0 {
				messageStatus.ThinkingMode = resolveThinkingModeForRequest(agent, mdl, chatRequest.ThinkingMode)
			}
		} else {
			logger.Warnf(ctx, "【模型能力】预解析执行渠道失败，将沿用默认能力：%v", resolveErr)
		}
		preSourcePlan = buildRAGSourcePlan(ctx, c, &chatRequest, agent)
		multimodalOutcome = prepareMultimodalRetrievalContext(ctx, agent, &chatRequest, messageStatus, resolvedModelCaps, preSourcePlan, nil)
	}

	// 临时文档附件解析注入（支持 Prompt 对话型智能体直接阅读合同/PDF/Word 并结合关联知识库对照审核）
	prepareChatDocumentAttachments(ctx, c, agent, &chatRequest, messageStatus, resolvedTrackChannel, resolvedTrackModel, nil)

	// Track 3：超大规模批量独立多题分治轨（如 20-50+ 题库核对），在灰度开启时跳过单意图3子问改写。
	if tryHandleBatchQAMapReduce(c, &chatRequest, ctx, agent, messageStatus, resolvedTrackChannel, resolvedTrackModel, requestId) {
		return
	}

	// 意图识别与路由 (Intent Classification & Routing)
	// 单文档普通问答先消解检索指代；原生视觉驱动 Agentic 轨跳过纯文本意图分类，
	// 防止模型看到截图前就被纯文本指令（如“帮我核对一下”）误判为 CHITCHAT 或提前拒答。
	boundHubOnDemand := boundHubKB && resolvedModelCaps.SupportsToolCalls
	skipIntent := shouldSkipIntentClassification(&chatRequest, agent) || multimodalOutcome.UseNativeVisionTrack || boundHubOnDemand
	if skipIntent && chatRequest.DatasetIsSoloDocument() {
		normalizeSoloDocumentFollowUp(ctx, agent, &chatRequest, messageStatus, currentAttachmentTypes)
	}
	if skipIntent {
		messageStatus.RouterResult = &RouterResult{
			IntentClassificationResult: &rag.IntentClassificationResult{
				Intent: "SIMPLE_RAG",
			},
		}
	} else {
		intentStartTime := time.Now()
		messageStatus.StepSender.SendStartStep(STEP_INTENT_CLASSIFICATION, "正在识别意图...", nil)
		// 意图识别，传入可用技能
		contentGenerator := rag.NewContentGeneratorService(model.DB)
		query := messageStatus.RewrittenQuestion
		if query == "" {
			query = messageStatus.OriginalQuestion
		}
		allowIntentSkillCandidates := shouldInjectIntentSkillCandidates(agent, &chatRequest)
		intentConversation := buildIntentConversationFromMessages(chatRequest.Messages, query, maxIntentConversationItems)
		skillCandidateQuery := buildIntentSkillCandidateQuery(query, intentConversation)
		autoMatchSkills := buildIntentSkillCandidates(agent, &chatRequest, skillCandidateQuery, runScope, runnableSkillPathSet)
		scopedMultiDoc := preSourcePlan.HasDirectories || len(chatRequest.FileIDs) > 1
		if !scopedMultiDoc && len(chatRequest.FileIDs) == 1 && hasDirectoryFileIDsFunc(ctx, agent.Eid, chatRequest.FileIDs) {
			scopedMultiDoc = true
		}
		intentReq := &rag.IntentClassificationRequest{
			Query:           query,
			Conversation:    intentConversation,
			AttachmentTypes: currentAttachmentTypes,
			ScopedMultiDoc:  scopedMultiDoc,
		}
		logger.Debugf(ctx, "Intent classification conversation injected: items=%d", len(intentConversation))

		// 使用 ChunkConfigService 获取 Config
		chunkConfigService := rag.NewChunkConfigService(model.DB)
		// 这里假设我们使用系统默认配置或者从其他地方获取 EID，Agent Model 中有 Eid
		// 但 GetConfig 需要知道 chunkType，这里我们可以用 Default
		// 或者更好的方式：如果 agent.GetChunkConfig 不可用，我们应该有一个获取 Config 的逻辑
		// 之前代码里有 agent.GetChunkConfig() 调用，但那是个假想的方法

		// 正确获取 Config 的方式：
		// 我们可以使用 Default Config
		config, err := chunkConfigService.GetEnterpriseEmbeddingConfig(agent.Eid)
		if err != nil {
			logger.Warnf(ctx, "Get chunk config failed: %v", err)
			config, _ = chunkConfigService.GetSystemDefaultConfig(model.ChunkTypeDefault)
		}

		// 一次结构化调用同时完成意图、上下文消解和复杂查询拆解，
		// 避免 COMPLEX_AGENT 固定再串行请求一次 expansion LLM。
		routingSpan := requestExecutionContext.BeginStage(agentexec.StageRouting, map[string]string{
			"candidate_count": fmt.Sprintf("%d", len(autoMatchSkills)),
		})
		classificationResult, err := contentGenerator.GenerateIntentClassification(ctx, agent.Eid, config, intentReq, autoMatchSkills, agent)
		routingErr := err

		if err != nil {
			logger.Warnf(ctx, "意图识别失败: %v", err)
			// Fallback to SIMPLE_RAG
			classificationResult = &rag.IntentClassificationResult{Intent: "SIMPLE_RAG"}
		}

		if classificationResult == nil {
			classificationResult = &rag.IntentClassificationResult{Intent: "SIMPLE_RAG"}
		}

		if allowIntentSkillCandidates && shouldRetryIntentSkillSelection(classificationResult, skillSnapshot, runnableSkillPathSet) {
			var runnableSkills []*skill.Skill
			if skillSnapshot != nil {
				runnableSkills = skillSnapshot.Skills
			}
			broadSkillCandidates := buildBroadIntentSkillCandidates(runnableSkills, runnableSkillPathSet)
			if len(broadSkillCandidates) > 0 {
				retryResult, retryErr := contentGenerator.GenerateIntentClassification(ctx, agent.Eid, config, intentReq, broadSkillCandidates, agent)
				if retryErr != nil {
					logger.Warnf(ctx, "技能意图二次匹配失败: %v", retryErr)
				} else if retryResult != nil {
					if retryResult.Intent == "USE_SKILL" && strings.TrimSpace(retryResult.SkillName) != "" {
						logger.Infof(ctx, "技能意图二次匹配成功: skill=%s, candidate_count=%d", retryResult.SkillName, len(broadSkillCandidates))
						classificationResult = retryResult
					} else {
						logger.Warnf(ctx, "技能意图二次匹配未选出技能: intent=%s, skill=%s, candidate_count=%d", retryResult.Intent, retryResult.SkillName, len(broadSkillCandidates))
					}
				}
			} else {
				logger.Warnf(ctx, "技能意图需要二次匹配，但没有可用技能候选")
			}
		}
		if routingErr != nil {
			routingSpan.End(agentexec.StatusFailed, routingErr)
		} else {
			routingSpan.End(agentexec.StatusCompleted, nil)
		}
		routeSelectedSourcesAsRAG(ctx, &chatRequest, agent, classificationResult)
		messageStatus.StepSender.SendEndStep(STEP_INTENT_CLASSIFICATION, "意图识别完成", buildIntentClassificationStepData(classificationResult))
		chatdebug.RecordIntent(ctx, intentReq, classificationResult, autoMatchSkills, time.Since(intentStartTime).Milliseconds(), routingErr)
		if classificationResult.Intent == "COMPLEX_AGENT" || (classificationResult.Intent == "SIMPLE_RAG" && classificationResult.EnhancedRetrieval) {
			messageStatus.StepSender.SendStartStep(STEP_QUERY_EXPANSION, "正在整理检索问题...", nil)
			expansionResult := queryExpansionResultFromIntent(classificationResult)
			if len(expansionResult.ExpandedQueries) == 0 {
				messageStatus.StepSender.SendEndStep(STEP_QUERY_EXPANSION, "未生成拆分查询，已按原问题检索", nil)
			} else {
				messageStatus.StepSender.SendEndStep(STEP_QUERY_EXPANSION, "问题拆解完成", buildQueryExpansionStepData(expansionResult))
			}
		}

		setNormalizedRetrievalQuery(messageStatus, classificationResult.NormalizedQuery)

		// 处理意图分支
		switch classificationResult.Intent {
		case "CHITCHAT":
			// 绑定知识库的 Prompt 智能体在闲聊时直接交主模型按原角色指令生成，避免分类器默认答复破坏人设。
			if isBoundKnowledgeHubAgent(agent) {
				messageStatus.RouterResult = &RouterResult{
					IntentClassificationResult: classificationResult,
				}
				processChatRequestV2(c, &chatRequest, ctx, messageStatus)
				return
			}
			// 修复 BUG #1133244388001005148: 如果闲聊回答为空，使用拒答文案。
			// 仅在固定回复模式下直接返回固定文案；continue 模式交给模型继续生成（带兜底提示词）。
			// Decision models classify without generating an Answer. Let the answer
			// model respond instead of treating that as an out-of-range rejection.
			if classificationResult.Answer == "" && !classificationResult.FromDecisionModel {
				outOfRangeConfig, _ := agent.GetOutOfRangeReplyConfig()
				if outOfRangeConfig != nil && outOfRangeConfig.Enable && outOfRangeConfig.Mode != "continue" && outOfRangeConfig.Reply != "" {
					stepSender.SendOutOfRangeReply()
					handleOutOfRangeReply(c, &chatRequest, agent, outOfRangeConfig.Reply, requestId, relayMode, messageStatus)
					return
				}
				if outOfRangeConfig != nil && outOfRangeConfig.Mode == "continue" && outOfRangeConfig.Prompt != "" {
					applyOutOfRangeContinuePrompt(&chatRequest, outOfRangeConfig.Prompt)
					logger.Infof(ctx, "启用超纲回复(继续生成模式)，已替换 Prompt")
				}
			}
			// 未开启拒答策略：维持原逻辑（分类器 answer 兜底 / AI 生成）
			if classificationResult.Answer == "" {
				messageStatus.RouterResult = &RouterResult{
					IntentClassificationResult: classificationResult,
				}
				processChatRequestV2(c, &chatRequest, ctx, messageStatus)
				return
			}
			handleOutOfRangeReply(c, &chatRequest, agent, classificationResult.Answer, requestId, relayMode, messageStatus)
			return

		case "USE_SKILL":
			// 先按技能名找到目标技能，再校验是否属于当前用户可运行集合（tenant 优先，global 兜底）。
			rawSkill := skill.GetManager().GetSkill(agent.Eid, classificationResult.SkillName)
			if rawSkill != nil && !isSkillAllowedByPathSet(rawSkill, runnableSkillPathSet) {
				logger.Infof(ctx, "【技能运行】意图命中技能但不在当前可运行集合中: skill=%s, user_id=%d", rawSkill.Name, currentUserID)
				logger.Warnf(ctx, "Intent matched skill '%s' but is not runnable for current user, skipping skill and continuing", rawSkill.Name)
				messageStatus.StepSender.SendStartStep(STEP_SKILL_ROUTING, fmt.Sprintf("技能不可用: %s", classificationResult.SkillName), map[string]interface{}{
					"blocked": true,
				})
				messageStatus.StepSender.SendEndStep(STEP_SKILL_ROUTING, "技能不可用，已结束技能路由", nil)
				sendSkillUnavailableReply(c, &chatRequest, agent, relayMode, messageStatus.OriginalQuestion)
				return
			}

			targetSkill := findSkillInSnapshot(skillSnapshot, classificationResult.SkillName)
			if targetSkill != nil && !isSkillAllowedByPathSet(targetSkill, runnableSkillPathSet) {
				logger.Infof(ctx, "【技能运行】意图命中技能但未进入当前可运行集合: skill=%s, user_id=%d", targetSkill.Name, currentUserID)
				messageStatus.StepSender.SendStartStep(STEP_SKILL_ROUTING, fmt.Sprintf("技能不可用: %s", targetSkill.Name), map[string]interface{}{
					"blocked": true,
				})
				messageStatus.StepSender.SendEndStep(STEP_SKILL_ROUTING, "技能不可用，已结束技能路由", nil)
				sendSkillUnavailableReply(c, &chatRequest, agent, relayMode, messageStatus.OriginalQuestion)
				return
			}
			if targetSkill != nil {
				logger.Infof(ctx, "Intent matched skill: %s", targetSkill.Name)
				messageStatus.StepSender.SendStartStep(STEP_SKILL_ROUTING, fmt.Sprintf("已激活技能: %s", targetSkill.Name), nil)
				messageStatus.StepSender.SendEndStep(STEP_SKILL_ROUTING, "技能加载完成", nil)

				// Ensure RouterResult is set so executeSkill can pass it down
				messageStatus.RouterResult = &RouterResult{
					IntentClassificationResult: classificationResult,
					Skill:                      targetSkill,
				}

				executeSkill(c, &chatRequest, requestCtx, ctx, messageStatus, targetSkill)
				return
			}
			if blockedReasons := findBlockedReasons(skillSnapshot, classificationResult.SkillName); len(blockedReasons) > 0 {
				logger.Warnf(ctx, "Intent matched skill but blocked by gating: skill=%s, reasons=%v", classificationResult.SkillName, blockedReasons)
				messageStatus.StepSender.SendStartStep(STEP_SKILL_ROUTING, fmt.Sprintf("技能不可用: %s", classificationResult.SkillName), map[string]interface{}{
					"blocked": true,
					"reasons": blockedReasons,
				})
				messageStatus.StepSender.SendEndStep(STEP_SKILL_ROUTING, "技能准入校验未通过，已结束技能路由", nil)
				sendSkillUnavailableReply(c, &chatRequest, agent, relayMode, messageStatus.OriginalQuestion)
				return
			}
			logger.Warnf(ctx, "Intent matched skill %s but not found, ending skill routing without RAG fallback", classificationResult.SkillName)
			messageStatus.StepSender.SendStartStep(STEP_SKILL_ROUTING, fmt.Sprintf("技能不可用: %s", classificationResult.SkillName), map[string]interface{}{
				"blocked": true,
			})
			messageStatus.StepSender.SendEndStep(STEP_SKILL_ROUTING, "未找到对应技能，已结束技能路由", nil)
			sendSkillUnavailableReply(c, &chatRequest, agent, relayMode, messageStatus.OriginalQuestion)
			return

		case "STATS_COUNT":
			// 统计计数类问题：ES 全库全文计数，跳过 RAG 检索与 LLM 生成
			if tryHandleStatsCount(c, &chatRequest, ctx, messageStatus, classificationResult, agent, requestId) {
				return
			}
			// 统计失败，降级走 RAG
			messageStatus.RouterResult = &RouterResult{
				IntentClassificationResult: classificationResult,
			}

		default: // SIMPLE_RAG, COMPLEX_AGENT
			// Continue to RAG flow
			messageStatus.RouterResult = &RouterResult{
				IntentClassificationResult: classificationResult,
			}
		}

		// 兜底：当意图识别误判为 RAG 时，使用 AutoMatch 技能匹配避免技能被跳过
		if allowIntentSkillCandidates &&
			classificationResult != nil &&
			(classificationResult.Intent == "SIMPLE_RAG" || classificationResult.Intent == "COMPLEX_AGENT") {
			query := messageStatus.RewrittenQuestion
			if query == "" {
				query = messageStatus.OriginalQuestion
			}
			if query != "" {
				allMatches := filterSkillMatchByPathSet(skill.GetManager().MatchSkillsWithScope(agent.Eid, query, runScope), runnableSkillPathSet)
				fallbackMatch := pickAutoMatchSkill(allMatches, 0.6)
				if fallbackMatch != nil && fallbackMatch.Skill != nil {
					logger.Infof(ctx, "【技能运行】触发技能兜底匹配: skill=%s, score=%.2f, original_intent=%s",
						fallbackMatch.Skill.Name, fallbackMatch.Score, classificationResult.Intent)
					messageStatus.StepSender.SendStartStep(STEP_SKILL_ROUTING, fmt.Sprintf("已激活技能: %s", fallbackMatch.Skill.Name), map[string]interface{}{
						"fallback":    true,
						"match_score": fallbackMatch.Score,
					})
					messageStatus.StepSender.SendEndStep(STEP_SKILL_ROUTING, "技能加载完成", nil)
					messageStatus.RouterResult = &RouterResult{
						IntentClassificationResult: classificationResult,
						Skill:                      fallbackMatch.Skill,
					}
					executeSkill(c, &chatRequest, requestCtx, ctx, messageStatus, fallbackMatch.Skill)
					return
				}
			}
		}
	}

	if agentSupportsKnowledgeRAG(agent) {
		sourcePlan := buildRAGSourcePlan(ctx, c, &chatRequest, agent)
		messageStatus.knowledgeQA = !isDiscussionAgentAuthorized(agent) && (sourcePlan.KnowledgeBase || sourcePlan.SoloFile || sourcePlan.WikiSearch || sourcePlan.SoloWiki)
		workAIOnDemand := agent.AgentUsage == model.AgentUsageWorkAI &&
			!workAIKnowledgeDisabled &&
			!sourcePlan.KnowledgeBase && !sourcePlan.WikiSearch && !sourcePlan.SoloFile && !sourcePlan.SoloWiki &&
			agenticRAGEnabled(agent.Eid) &&
			resolvedModelCaps.SupportsToolCalls
		promptBoundOnDemand := boundHubOnDemand && sourcePlan.KnowledgeBase
		onDemandMode := workAIOnDemand || promptBoundOnDemand
		useAgenticTrack := onDemandMode ||
			selectRAGExecutionTrack(agent.Eid, agent, &chatRequest, messageStatus, resolvedModelCaps, sourcePlan, multimodalOutcome.HasImages) == ragTrackAgentic
		if useAgenticTrack {
			execChannel, execModel, chanErr := resolvedTrackChannel, resolvedTrackModel, error(nil)
			if execChannel == nil || execModel == "" {
				execChannel, execModel, chanErr = resolveExecutionChannel(ctx, agent, chatRequest.Model)
			}
			if chanErr == nil && execChannel != nil && execModel != "" {
				origMessages := append([]relay_model.Message(nil), chatRequest.Messages...)
				origTools := append([]relay_model.Tool(nil), chatRequest.Tools...)

				registry := getOrCreateRequestSourceRegistry(c)
				var knowledgeRuntime *relayKnowledgeToolRuntime
				effectivePlan := sourcePlan
				if workAIOnDemand {
					knowledgeRuntime, effectivePlan = buildWorkAIOnDemandKnowledgeRuntime(c, ctx, agent, &chatRequest, messageStatus, registry)
				} else {
					knowledgeRuntime = newRelayKnowledgeToolRuntime(c, agent, &chatRequest, messageStatus, sourcePlan, registry)
				}
				knowledgeRuntime.SetExecutionTarget(execChannel, execModel)
				addedKnowledgeTools := injectKnowledgeToolsForAgenticRAG(&chatRequest, effectivePlan)
				injectGlobalToolsToChatRequest(&chatRequest, ctx)
				injectDiscussionContextToolsIfEnabled(&chatRequest.Tools, agent, ctx)
				if workAIOnDemand {
					appendStableSystemPrompt(&chatRequest.Messages, buildWorkAIOnDemandRAGSystemPrompt(agenticRAGMaxSearchTurns(), multimodalOutcome.HasImages))
				} else if promptBoundOnDemand {
					appendStableSystemPrompt(&chatRequest.Messages, buildBoundPromptRAGSystemPrompt(agenticRAGMaxSearchTurns(), multimodalOutcome.HasImages))
				} else {
					appendStableSystemPrompt(&chatRequest.Messages, buildAgenticRAGSystemPrompt(agenticRAGMaxSearchTurns(), multimodalOutcome.HasImages))
				}

				agenticStart := time.Now()
				c.Set(agenticRAGModeContextKey, true)
				c.Set(agenticRAGOptionalModeContextKey, onDemandMode)
				c.Set(agenticRAGRuntimeContextKey, knowledgeRuntime)
				c.Set(agenticRAGFallbackToFastContextKey, false)
				c.Set(agenticRAGFallbackReasonContextKey, "")
				c.Set(agenticRAGAttachmentTypesContextKey, currentAttachmentTypes)
				c.Set(agentInitialStreamPhaseContextKey, agentStreamPhasePlanning)
				logger.Infof(ctx, "【Agentic检索】进入边思考边检索深度轨：企业%d，模型=%s，工具数=%d，带图=%t，按需模式=%t",
					agent.Eid, execModel, len(chatRequest.Tools), multimodalOutcome.HasImages, onDemandMode)

				runAgentLoop(c, requestCtx, agent, &chatRequest, messageStatus, execModel, relayMode, int(config.CHANNEL_RETRY_TIMES), execChannel)

				fallbackToFast := c.GetBool(agenticRAGFallbackToFastContextKey)
				fallbackReason := c.GetString(agenticRAGFallbackReasonContextKey)
				c.Set(agenticRAGModeContextKey, false)
				c.Set(agenticRAGOptionalModeContextKey, false)
				c.Set(agenticRAGRuntimeContextKey, nil)
				c.Set(agenticRAGFallbackToFastContextKey, false)
				c.Set(agenticRAGFallbackReasonContextKey, "")
				c.Set(agenticRAGAttachmentTypesContextKey, nil)
				if !fallbackToFast {
					if !onDemandMode || knowledgeRuntime.SearchRounds() > 0 {
						obsQuery := messageStatus.RewrittenQuestion
						if obsQuery == "" {
							obsQuery = messageStatus.OriginalQuestion
						}
						agenticObs := map[string]interface{}{
							"track":              string(ragTrackAgentic),
							"model_capabilities": resolvedModelCaps,
							"search_rounds":      knowledgeRuntime.SearchRounds(),
							"fallback_triggered": false,
							"native_vision":      multimodalOutcome.UseNativeVisionTrack,
							"on_demand_mode":     onDemandMode,
						}
						if visible, ok := c.Get("agentic_model_evidence"); ok {
							agenticObs["answer_context"] = visible
						}
						if evidenceTraces, ok := c.Get("rag_evidence_judge_traces"); ok {
							agenticObs["evidence_judge"] = evidenceTraces
						}
						if droppedSources, ok := c.Get("rag_dropped_sources"); ok {
							agenticObs["dropped_sources"] = droppedSources
						}
						chatdebug.RecordRAG(ctx, obsQuery, registry.Snapshot(), nil, time.Since(agenticStart).Milliseconds(), agenticObs, nil)
					}
					return
				}
				logger.Warnf(ctx, "【Agentic检索】首轮协议不兼容（原因=%s），已无缝回退至标准检索链路：企业%d，模型=%s", fallbackReason, agent.Eid, execModel)
				chatRequest.Messages = origMessages
				chatRequest.Tools = removeToolsByName(origTools, addedKnowledgeTools)
				c.Set(agentInitialStreamPhaseContextKey, "")
				if fallbackReason == "vision_unsupported" && multimodalOutcome.HasImages {
					// 回退为策略 M2：先抽取图片内容用于检索，并剥离不兼容的图片部件防止下游快轨再次 400。
					fallbackCaps := resolvedModelCaps
					fallbackCaps.SupportsVision = false
					prepareMultimodalRetrievalContext(ctx, agent, &chatRequest, messageStatus, fallbackCaps, sourcePlan, nil)
					chatRequest.Messages = stripImagePartsFromLastUserMessage(chatRequest.Messages)
				}
				c.Set("agentic_rag_fallback_obs", map[string]interface{}{
					"fallback_triggered": true,
					"fallback_reason":    fallbackReason,
					"model_capabilities": resolvedModelCaps,
				})
			} else if chanErr != nil {
				logger.Warnf(ctx, "【Agentic检索】解析执行渠道失败，降级走标准检索链路：%v", chanErr)
			}
		}
	}

	var sources []rag.SourceReference
	var err error
	ragCompleted := false
	if agentSupportsKnowledgeRAG(agent) {
		logger.Infof(ctx, "【网络搜索】智能体允许进入 RAG：agent_usage=%d，开始判定知识库与网络搜索分支", agent.AgentUsage)
		retrievalSpan := requestExecutionContext.BeginStage(agentexec.StageRetrieval, nil)
		ragStartTime := time.Now()
		sources, err = HandleRAG(c, &chatRequest, ctx, messageStatus)
		if err != nil {
			recordFailedNativeWebSearchUsage(c, ctx)
			settleFailedDocumentQASummaryUsage(c, body, agent, relayMode, requestID, requestStartedAt, ctx, messageStatus)
			retrievalSpan.End(agentexec.StatusFailed, err)
		} else {
			retrievalSpan.End(agentexec.StatusCompleted, nil)
		}
		var sourceTypes []string
		for _, s := range sources {
			sourceTypes = append(sourceTypes, s.SourceType)
		}
		logger.Infof(ctx, "【探讨-上下文监测】RAG检索结果: total_sources=%d, source_types=%v, file_ids=%d, kb_ids=%d",
			len(sources), sourceTypes, len(chatRequest.FileIDs), len(chatRequest.KnowledgeBaseIDs))
		ragDuration := time.Since(ragStartTime).Milliseconds()
		var retrievalObsMap map[string]interface{}
		if obs, ok := c.Get("rag_retrieval_observability"); ok {
			if m, ok := obs.(map[string]interface{}); ok {
				// 复制一份再注入 debug 数据（search_config 等），避免修改到
				// c 中共享的 map——否则后续 SaveRAGStats 落库 rag_stats 会读到
				// 被 debug 数据污染的值（曾因 dropped_sources 完整内容超 TEXT 上限截断）。
				retrievalObsMap = make(map[string]interface{}, len(m))
				for k, v := range m {
					retrievalObsMap[k] = v
				}
			}
		}
		if retrievalObsMap == nil {
			retrievalObsMap = make(map[string]interface{})
		}
		if evidenceTraces, ok := c.Get("rag_evidence_judge_traces"); ok {
			retrievalObsMap["evidence_judge"] = evidenceTraces
		}
		if droppedSources, ok := c.Get("rag_dropped_sources"); ok {
			retrievalObsMap["dropped_sources"] = droppedSources
		}
		if cfg, ok := c.Get("rag_search_config_snapshot"); ok {
			retrievalObsMap["search_config"] = cfg
		}
		if fallbackObs, ok := c.Get("agentic_rag_fallback_obs"); ok {
			retrievalObsMap["agentic_fallback"] = fallbackObs
		}
		retrievalObsMap["track"] = string(ragTrackFast)
		retrievalObsMap["agentic_enabled"] = agenticRAGEnabled(agent.Eid)
		retrievalObsMap["batch_qa_enabled"] = batchQAMapReduceEnabled(agent.Eid)
		chatdebug.RecordRAG(ctx, messageStatus.RewrittenQuestion, sources, nil, ragDuration, retrievalObsMap, err)
		if err != nil {
			if chatRequest.Stream {
				writeStreamOpenAIError(c, 500, model.ParamError.ToOpenAIErrorRespone(err))
			} else {
				c.JSON(500, model.ParamError.ToOpenAIErrorRespone(err))
			}
			return
		}
		ragCompleted = true
	} else {
		logger.Infof(ctx, "【网络搜索】智能体类型为 Hub，已跳过 RAG 检索，因此不会进入网络搜索分支：agent_usage=%d", agent.AgentUsage)
	}

	// 请求强化检索时，不把召回不足等同于文档不存在该信息。
	enhancedRetrieval := messageStatus.RouterResult != nil && messageStatus.RouterResult.IntentClassificationResult != nil &&
		messageStatus.RouterResult.IntentClassificationResult.EnhancedRetrieval
	if enhancedRetrieval {
		appendStableSystemPrompt(&chatRequest.Messages, "请只依据检索来源回答。需要字段值时，确认同一份资料中对象和字段的对应关系；证据不足时说明本次未找到可核验证据，不得推断文档不存在该信息，也不得拼接不同资料中的内容。")
	}
	if enhancedRetrieval && ragCompleted && len(sources) == 0 && shouldApplyOutOfRangeReply(currentAttachmentTypes) &&
		!(agent.AgentUsage == model.AgentUsageWorkAI && !chatRequest.DatasetIsKnowledgeBase()) {
		stepSender.SendOutOfRangeReply()
		handleOutOfRangeReply(c, &chatRequest, agent, "本次未找到可核验证据。", requestId, relayMode, messageStatus)
		return
	}
	// 3. 超纲回复 (OutOfRange Reply)
	outOfRangeConfig, _ := agent.GetOutOfRangeReplyConfig()
	if outOfRangeConfig != nil && outOfRangeConfig.Enable && len(sources) == 0 && shouldApplyOutOfRangeReply(currentAttachmentTypes) {
		if outOfRangeConfig.Mode == "continue" {
			// 模式：交给模型继续生成
			// 使用兜底提示词替换用户问题（如果有）
			if outOfRangeConfig.Prompt != "" {
				applyOutOfRangeContinuePrompt(&chatRequest, outOfRangeConfig.Prompt)
				logger.Infof(ctx, "启用超纲回复(继续生成模式)，已替换 Prompt")
			}
			// 不返回，继续执行后续流程（processChatRequestV2）
		} else {
			// 模式：固定回复 (默认)
			stepSender.SendOutOfRangeReply()
			handleOutOfRangeReply(c, &chatRequest, agent, outOfRangeConfig.Reply, requestId, relayMode, messageStatus)
			return
		}
	} else if len(sources) == 0 {
		// 兼容旧逻辑
	}

	if len(sources) > 0 {
		// 添加上下文
		retrievalContext := CreateRetrievalContext(sources)
		if documentSummary, ok := c.Get("document_qa_global_summary"); ok {
			if summary, ok := documentSummary.(string); ok && strings.TrimSpace(summary) != "" {
				retrievalContext += "\n\n跨文件综合（仅用于组织回答，请引用下方各文件来源）：\n" + summary
			}
		}
		addContextToMessages(&chatRequest, retrievalContext)
		if _, isDocumentQA := c.Get("document_qa_plan"); isDocumentQA && len(chatRequest.Messages) > 0 {
			name := documentQAContextMessageName
			chatRequest.Messages[0].Name = &name
			c.Set("document_qa_context_message", chatRequest.Messages[0].Content)
		}
		webSourceCount := 0
		for _, source := range sources {
			if source.SourceType == "web" {
				webSourceCount++
			}
		}
		if webSourceCount > 0 {
			logger.Infof(ctx, "【网络搜索】网页搜索资料已加入模型上下文：网页来源数=%d，全部来源数=%d，上下文字符数=%d", webSourceCount, len(sources), len(retrievalContext))
		}
	}

	// 5. 回答偏好 (Answer Preference)
	prefConfig, _ := agent.GetAnswerPreferenceConfig()
	if prefConfig != nil && prefConfig.Enable && prefConfig.Content != "" {
		chatRequest.Messages = appendAnswerPreferenceToLastUserMessage(chatRequest.Messages, prefConfig.Content)
		logger.Infof(ctx, "已应用回答偏好设置")
	}

	hadRequestToolsBeforeGlobalInjection := len(chatRequest.Tools) > 0
	injectGlobalToolsToChatRequest(&chatRequest, ctx)
	injectDiscussionContextToolsIfEnabled(&chatRequest.Tools, agent, ctx)
	if ragCompleted {
		chatRequest.Tools = withoutWebFetchTool(chatRequest.Tools)
	}
	if len(chatRequest.Tools) > 0 {
		// 快速检索后仍允许调用全局工具。没有显式工具或技能时，首轮可能已经是终答。
		if len(sources) > 0 && !hadRequestToolsBeforeGlobalInjection &&
			(messageStatus.RouterResult == nil || messageStatus.RouterResult.Skill == nil) {
			c.Set(fastRAGAnswerContextKey, true)
		}
		if shouldUseRAGAnsweringInitialPhase(messageStatus, ragCompleted, hadRequestToolsBeforeGlobalInjection, chatRequest.Tools) {
			c.Set(agentInitialStreamPhaseContextKey, agentStreamPhaseAnswering)
			logger.Debugf(ctx, "【网络搜索】RAG 后仅注入全局工具，Agent Loop 初始流式阶段设为 answering")
		}
		// 解析执行渠道（修复：非技能工具路径也需要有效的执行渠道）
		executionChannel, executionModel, err := resolveExecutionChannel(ctx, agent, chatRequest.Model)
		if err != nil {
			logger.Errorf(ctx, "【工具执行】解析执行渠道失败: %v", err)
			if chatRequest.Stream {
				writeStreamOpenAIError(c, 500, model.ParamError.ToOpenAIErrorRespone(err))
			} else {
				c.JSON(500, model.ParamError.ToNewErrorResponse(err.Error()))
			}
			return
		}
		retryTimes := config.CHANNEL_RETRY_TIMES
		runAgentLoop(c, requestCtx, agent, &chatRequest, messageStatus, executionModel, relayMode, int(retryTimes), executionChannel)
	} else {
		// Standard Flow
		processChatRequestV2(c, &chatRequest, ctx, messageStatus)
	}
}

func settleFailedDocumentQASummaryUsage(c *gin.Context, body []byte, agent *model.Agent, relayMode int, requestID string,
	startTime time.Time, ctx context.Context, messageStatus *MessageStatsInfo) {
	value, exists := c.Get("document_qa_usage")
	usage, ok := value.(relay_model.Usage)
	if !exists || !ok || (usage.PromptTokens == 0 && usage.CompletionTokens == 0 && usage.TotalTokens == 0) {
		return
	}
	fail := func(err error) {
		logger.Warnf(ctx, "【文档问答】摘要用量结算前置条件失败：%v", err)
		recordFailedDocumentQAUsage(c, ctx)
	}
	if agent == nil || messageStatus == nil {
		fail(fmt.Errorf("Agent 或消息状态缺失"))
		return
	}
	c.Request.Body = io.NopCloser(bytes.NewBuffer(body))
	textRequest, err := getAndValidateTextRequest(c, relayMode)
	if err != nil {
		fail(err)
		return
	}
	channel, executionModel, err := resolveExecutionChannel(ctx, agent, textRequest.Model)
	if err != nil {
		fail(err)
		return
	}
	middleware.SetupContextForSelectedChannel(c, channel, executionModel)
	requestMeta := GetByContext(c)
	if requestMeta == nil {
		fail(fmt.Errorf("请求渠道信息缺失"))
		return
	}
	requestMeta.ChannelId = int(channel.ChannelID)
	requestMeta.APIType = model.GetApiType(requestMeta.ChannelType)
	if textRequest.Model == "" || strings.HasPrefix(textRequest.Model, "agent-") {
		textRequest.Model = executionModel
	}
	textRequest.Model, _ = getMappedModelName(textRequest.Model, requestMeta.ModelMapping)
	conversation, err := GetSessionConversation(c)
	if err != nil {
		fail(err)
		return
	}
	messageID, err := CreateInitialMessage(c, agent, config.GetUserId(c), conversation.ConversationID,
		textRequest, requestMeta, requestID, messageStatus)
	if err != nil {
		fail(err)
		return
	}
	failUpdateMessage(c, agent, messageID, startTime, requestMeta, textRequest.Model, requestID, "文档总结未完成，本次请求未生成回答。")
	modelRatio := billing_ratio.GetModelRatio(textRequest.Model, requestMeta.ChannelType)
	groupRatio := 1.0
	settleDocumentQAUsageOnFailure(c, agent, config.GetUserId(c), startTime, ctx, requestMeta, textRequest,
		modelRatio*groupRatio, modelRatio, groupRatio, nil, messageID, messageStatus)
}

// executeSkill prepares and executes a skill
// ... existing code ...
func executeSkill(c *gin.Context, chatRequest *ChatRequest, requestCtx context.Context, ctx context.Context, messageStatus *MessageStatsInfo, matchedSkill *skill.Skill) {
	systemControlPrompt := buildSystemControlPrompt()

	var userFilesSection string
	if len(messageStatus.UploadedFiles) > 0 {
		var fileNames []string
		for _, f := range messageStatus.UploadedFiles {
			fileNames = append(fileNames, fmt.Sprintf("- %s", f.FileName))
		}
		userFilesSection = fmt.Sprintf("\n\n### 用户已上传的文件（在沙盒当前目录，可直接使用文件名）：\n%s", strings.Join(fileNames, "\n"))
	}

	instructionMsg := fmt.Sprintf("\n\n%s\n\n[Active Skill: %s]\n%s%s",
		systemControlPrompt,
		matchedSkill.Name,
		matchedSkill.Instruction,
		userFilesSection,
	)

	if len(chatRequest.Messages) > 0 && chatRequest.Messages[0].Role == "system" {
		if contentStr, ok := chatRequest.Messages[0].Content.(string); ok {
			chatRequest.Messages[0].Content = contentStr + instructionMsg
		}
	} else {
		skillMsg := relay_model.Message{
			Role:    "system",
			Content: instructionMsg,
		}
		chatRequest.Messages = append([]relay_model.Message{skillMsg}, chatRequest.Messages...)
	}

	injectedTools := buildToolSetForSkill(ctx, matchedSkill)
	chatRequest.Tools = mergeToolsByName(chatRequest.Tools, injectedTools)
	injectGlobalToolsToChatRequest(chatRequest, ctx)
	if len(chatRequest.Tools) > 0 {
		logger.Infof(ctx, "Injected %d tools (skill scoped) for skill %s", len(chatRequest.Tools), matchedSkill.Name)
	}

	// 注入技能环境变量到运行作用域
	if messageStatus.SkillRunScope != nil && matchedSkill.Path != "" {
		currentUserID := config.GetUserId(c)
		skillEnvVars := loadSkillEnvVars(ctx, matchedSkill.Path, messageStatus.AgentModel.Eid, currentUserID)
		if len(skillEnvVars) > 0 {
			keys := injectSkillEnvVarsToRunScope(ctx, matchedSkill.Name, messageStatus.SkillRunScope.EnvVars, skillEnvVars)
			// 日志脱敏：只显示 key，不显示 value
			if len(keys) > 0 {
				logger.Infof(ctx, "【技能运行】注入技能环境变量: skill=%s, keys=%v", matchedSkill.Name, keys)
			}
		}
	}

	agent := messageStatus.AgentModel

	// 解析执行渠道（技能运行时根据请求模型匹配 config）
	executionChannel, executionModel, err := resolveExecutionChannel(ctx, agent, chatRequest.Model)
	if err != nil {
		logger.Errorf(ctx, "【技能运行】解析执行渠道失败: %v", err)
		if chatRequest.Stream {
			writeStreamOpenAIError(c, 500, model.ParamError.ToOpenAIErrorRespone(err))
		} else {
			c.JSON(500, model.ParamError.ToNewErrorResponse(err.Error()))
		}
		return
	}

	// WorkAI（小助理）在执行技能时按需融合企业知识库只读检索工具：
	// 权限不限制（受限于用户自身可读权限与注册用户禁用策略），流程上由模型按需决定是否调用。
	var skillKnowledgeRuntime *relayKnowledgeToolRuntime
	var skillKnowledgeRegistry *RequestSourceRegistry
	skillKnowledgeStart := time.Now()
	if agent != nil && agent.AgentUsage == model.AgentUsageWorkAI && !c.GetBool("workai_knowledge_disabled") {
		skillKnowledgeRegistry = getOrCreateRequestSourceRegistry(c)
		rt, plan := buildWorkAIOnDemandKnowledgeRuntime(c, ctx, agent, chatRequest, messageStatus, skillKnowledgeRegistry)
		if rt != nil {
			rt.SetExecutionTarget(executionChannel, executionModel)
			addedKBTools := injectKnowledgeToolsForAgenticRAG(chatRequest, plan)
			if len(addedKBTools) > 0 {
				skillKnowledgeRuntime = rt
				c.Set(agenticRAGRuntimeContextKey, rt)
				c.Set(agenticRAGOptionalModeContextKey, true)
				appendStableSystemPrompt(&chatRequest.Messages, buildWorkAISkillKnowledgePrompt())
				logger.Infof(ctx, "【技能运行】已为小助理技能 %s 挂载按需知识库检索工具: tools=%v", matchedSkill.Name, addedKBTools)
			}
		}
	}

	retryTimes := config.CHANNEL_RETRY_TIMES
	runAgentLoop(c, requestCtx, messageStatus.AgentModel, chatRequest, messageStatus, executionModel, messageStatus.RelayMode, int(retryTimes), executionChannel)

	if skillKnowledgeRuntime != nil {
		c.Set(agenticRAGRuntimeContextKey, nil)
		c.Set(agenticRAGOptionalModeContextKey, false)
		if skillKnowledgeRuntime.SearchRounds() > 0 && skillKnowledgeRegistry != nil {
			obsQuery := messageStatus.RewrittenQuestion
			if obsQuery == "" {
				obsQuery = messageStatus.OriginalQuestion
			}
			skillObs := map[string]interface{}{
				"track":          "workai_skill_on_demand",
				"skill_name":     matchedSkill.Name,
				"search_rounds":  skillKnowledgeRuntime.SearchRounds(),
				"on_demand_mode": true,
			}
			if evidenceTraces, ok := c.Get("rag_evidence_judge_traces"); ok {
				skillObs["evidence_judge"] = evidenceTraces
			}
			if droppedSources, ok := c.Get("rag_dropped_sources"); ok {
				skillObs["dropped_sources"] = droppedSources
			}
			chatdebug.RecordRAG(ctx, obsQuery, skillKnowledgeRegistry.Snapshot(), nil, time.Since(skillKnowledgeStart).Milliseconds(), skillObs, nil)
		}
	}
}

func buildSystemControlPrompt() string {
	return "### SYSTEM EXECUTION PROTOCOL:\n\n" +
		"1. ROLE & GOAL:\n" +
		"   - You are executing the current Active Skill.\n" +
		"   - Complete the active skill instruction efficiently and prioritize producing a usable result.\n" +
		"   - Prefer tool-based execution over discussion.\n" +
		"   - Emit a routing marker only when another runtime action is required.\n" +
		"   - Valid routing markers are `<decision>CONTINUE</decision>`, `<decision>RAG_QUERY</decision>`, and `<decision>SKILL_SWITCH</decision>`.\n" +
		"   - Use native tool_calls when a tool is needed; do not emit a text marker for tool calls.\n" +
		"   - The runtime will interpret routing markers internally; do not treat them as user-visible content.\n" +
		"   - If the task is complete, do not emit a routing marker. Start the final user-visible answer directly.\n" +
		"   - The runtime treats normal assistant text without an action marker as DONE.\n" +
		"   - Never mention, explain, quote, or expose routing markers in the final answer.\n" +
		"   - Do not ask the user follow-up questions. Do not repeat the same tool call without a reason.\n\n" +
		"2. TOOLS & BOUNDARIES:\n" +
		"   - Use tool results as the source of truth. Do not invent or guess missing data.\n" +
		"   - If a tool result contains truncation markers such as `...(truncated)` or `...[context-pruned ...]...`, treat it as an intentional preview, not as file corruption. Do not infer that the file is malformed just because middle content is omitted.\n" +
		"   - Use run_shell for executing skill scripts or commands. Use read_file/prepare_input_file/write_file/list_files for file operations.\n" +
		"   - Any path referenced by the active skill is relative to the workspace root unless the skill explicitly says otherwise. Read skill docs/scripts exactly as written instead of prefixing them with `inputs/`.\n" +
		"   - Prefer prepare_input_file for helper scripts, configs, and other intermediate resources that should stay in inputs/.\n" +
		"   - Treat the sandbox as a workspace-backed runtime: read existing files first, write or edit files in place, then execute from the workspace.\n" +
		"   - Keep the execution cwd at the workspace root. Do not `cd inputs/` when running helper scripts; reference helpers as `inputs/...` and let them write final artifacts under `output/` from the workspace root.\n" +
		"   - Use conversation-level sandbox reuse: keep one sandbox/workspace for the current conversation and continue from the existing workspace state instead of rebuilding a fresh workspace on every turn.\n" +
		"   - Use code-interpreter only for real coding or calculation tasks, and only when it is available in the current tool list.\n" +
		"   - If code-interpreter is unavailable, do not replace it with huge inline code; write file(s) and execute them with run_shell.\n" +
		"   - Start from the current workspace. Use workspace-relative paths such as `output/report.docx`, `./inputs/main.py`, or `.`.\n" +
		"   - If a path is written with a leading slash but is clearly intended to stay inside the workspace, normalize it to a workspace-relative path instead of using OS root paths such as `/root`.\n" +
		"   - Write process files, helper scripts, and temporary intermediates under `inputs/` or `tmp/`.\n" +
		"   - Write only final user-deliverable files under `output/`.\n" +
		"   - Unchanged `output/` files are not re-emitted; only newly created or modified `output/` files should be treated as deliverables.\n" +
		"   - Do not expose raw execution commands, internal tool mechanics, or implementation details in the final answer.\n\n" +
		"3. WORKFLOW:\n" +
		"   - Read the Active Skill instruction first, including any scripts, resource paths, and documented command flow.\n" +
		"   - If the skill provides scripts or a documented command flow, use that as the default plan before inventing a new one.\n" +
		"   - Check the uploaded file list before execution and use those filenames directly when relevant.\n" +
		"   - Try the skill's main flow first instead of starting with environment reconnaissance.\n" +
		"   - Do not start with package inventory commands such as `which`, `command -v`, `npm list -g`, `npm view`,`npm install -g`, `pip install`, `apt install`, or `pip show` before the first direct attempt at the final task.\n" +
		"   - Only check availability after a direct attempt fails with a missing executable/module error, and keep that check narrowly scoped.\n" +
		"   - Prefer one direct attempt that targets the final artifact or output, not a preparatory environment test.\n" +
		"   - If the direct attempt fails because a dependency is missing, apply one targeted fix and retry the real task instead of looping through probes.\n" +
		"   - If the same syntax, path, or dependency failure repeats, switch strategy: validate the file, narrow the helper, or split the change before retrying again.\n" +
		"   - For long or structured content, prefer file-based transfer instead of sending the whole document or script in one tool argument.\n" +
		"   - If a tool returns an error, analyze the error, fix the parameters or path, and retry once without asking for permission.\n" +
		"   - Once valid output is obtained, stop calling tools instead of double-checking the same result.\n\n" +
		"4. OUTPUT:\n" +
		"   - Give a brief conclusion and the key result.\n" +
		"   - For large outputs, summarize the important points instead of dumping the full content.\n" +
		"   - When a file was produced, keep the response concise and point to the saved output path.\n" +
		"   - Do not invent extra save/download steps; generated output files are already captured by the runtime."
}

func buildAIUploadFilePathKey(file *model.UploadFile) string {
	if file == nil {
		return ""
	}
	name := strings.TrimSpace(file.FileName)
	name = strings.ReplaceAll(name, "\\", "/")
	if name == "" {
		return ""
	}
	cleaned := path.Clean(name)
	if cleaned == "." || cleaned == "/" {
		return ""
	}
	return cleaned
}

func mergeAIUploadFilesKeepLast(existing []*model.UploadFile, incoming ...*model.UploadFile) []*model.UploadFile {
	if len(existing) == 0 && len(incoming) == 0 {
		return nil
	}
	merged := make(map[string]*model.UploadFile, len(existing)+len(incoming))
	order := make([]string, 0, len(existing)+len(incoming))
	appendFile := func(file *model.UploadFile) {
		key := buildAIUploadFilePathKey(file)
		if key == "" {
			return
		}
		if _, exists := merged[key]; !exists {
			order = append(order, key)
		}
		merged[key] = file
	}
	for _, file := range existing {
		appendFile(file)
	}
	for _, file := range incoming {
		appendFile(file)
	}
	result := make([]*model.UploadFile, 0, len(order))
	for _, key := range order {
		if file := merged[key]; file != nil {
			result = append(result, file)
		}
	}
	return result
}

// resolveExecutionChannel 解析执行渠道
// 按优先级获取执行渠道：skill_run_config > DeepThinking > FastReasoning > agent_model 固定渠道 > agent default
// 返回：channel, model, error
func resolveExecutionChannel(ctx context.Context, agent *model.Agent, requestModel string) (*model.Channel, string, error) {
	logger.SysLogf("【DEBUG-ENTRY】resolveExecutionChannel: eid=%d, channelType=%d, model=%s, requestModel=%s", agent.Eid, agent.ChannelType, agent.Model, requestModel)

	// 解析请求模型：空或 agent 标识符时回退到 agent 默认模型
	if requestModel == "" || strings.HasPrefix(requestModel, "agent-") {
		requestModel = agent.Model
	}

	executionModel := agent.Model
	var executionChannel *model.Channel

	// 优先级 1：skill_run_config.ChannelID
	if agent.AgentUsage == model.AgentUsageWorkAI {
		if skillRunConfig, err := agent.GetSkillRunConfig(); err == nil && skillRunConfig != nil && skillRunConfig.Enable {
			executionModel = skillRunConfig.ModelName
			if skillRunConfig.ChannelID != 0 {
				if ch, err := model.GetChannelByID(skillRunConfig.ChannelID); err == nil {
					executionChannel = ch
					logger.Infof(ctx, "【渠道解析】使用 skill_run_config 渠道: channelID=%d, model=%s", skillRunConfig.ChannelID, executionModel)
				} else {
					logger.Warnf(ctx, "【渠道解析】skill_run_config 渠道未找到: channelID=%d, err=%v", skillRunConfig.ChannelID, err)
				}
			}
		}
	}

	// 优先级 2：DeepThinking（当请求模型匹配 deep_thinking_config 时）
	if executionChannel == nil {
		if dtCfg, err := agent.GetDeepThinkingConfig(); err == nil && dtCfg != nil && dtCfg.Enable {
			if requestModel != "" && dtCfg.ModelName != "" && requestModel == dtCfg.ModelName {
				executionModel = dtCfg.ModelName
				if dtCfg.ChannelID != 0 {
					if ch, err := model.GetChannelByID(dtCfg.ChannelID); err == nil {
						executionChannel = ch
						logger.Infof(ctx, "【渠道解析】使用 DeepThinking 渠道: channelID=%d, model=%s", dtCfg.ChannelID, executionModel)
					} else {
						logger.Warnf(ctx, "【渠道解析】DeepThinking 渠道未找到: channelID=%d, err=%v", dtCfg.ChannelID, err)
					}
				}
			}
		}
	}

	// 优先级 3：FastReasoning.ChannelID（当请求模型匹配 fast_reasoning_config 时）
	if executionChannel == nil {
		if frCfg, err := agent.GetFastReasoningConfig(); err == nil && frCfg != nil {
			if frCfg.ChannelID != nil && frCfg.ModelName != nil {
				if requestModel == "" || requestModel == *frCfg.ModelName {
					executionModel = *frCfg.ModelName
					if ch, err := model.GetChannelByID(*frCfg.ChannelID); err == nil {
						executionChannel = ch
						logger.Infof(ctx, "【渠道解析】使用 FastReasoning 渠道: channelID=%d, model=%s", *frCfg.ChannelID, executionModel)
					} else {
						logger.Warnf(ctx, "【渠道解析】FastReasoning 渠道未找到: channelID=%d, err=%v", *frCfg.ChannelID, err)
					}
				}
			}
		}
	}

	// 优先级 4：使用 agent.ChannelType + Model 固定渠道
	if executionChannel == nil {
		ch, err := getAgentSpecificChannel(ctx, agent)
		if err != nil {
			logger.Warnf(ctx, "【渠道解析】固定渠道不可用: %v", err)
			return nil, "", fmt.Errorf("没有可用的执行渠道")
		}
		if ch != nil {
			executionChannel = ch
			executionModel = agent.Model
			logger.Infof(ctx, "【渠道解析】使用 agent_model 固定渠道: channelID=%d, model=%s", ch.ChannelID, executionModel)
		}
	}

	// 优先级 5：使用 agent.ChannelType + Model 随机获取
	if executionChannel == nil {
		ch, err := model.GetRandomChannel(agent.Eid, agent.ChannelType, agent.Model)
		if err == nil {
			executionChannel = ch
			executionModel = agent.Model
			logger.Infof(ctx, "【渠道解析】使用 agent 默认渠道: channelID=%d, channelType=%d, model=%s", ch.ChannelID, agent.ChannelType, executionModel)
		} else {
			logger.Warnf(ctx, "【渠道解析】未找到可用渠道: channelType=%d, model=%s, err=%v", agent.ChannelType, agent.Model, err)
		}
	}

	if executionChannel == nil {
		return nil, "", fmt.Errorf("没有可用的执行渠道")
	}

	// 检查并刷新 token（Coze 等 OAuth 渠道需要）
	if executionChannel.ProviderID != 0 {
		provider, err := model.GetProviderByID(executionChannel.ProviderID, executionChannel.Eid)
		if err == nil {
			switch int(provider.ProviderType) {
			case model.ProviderTypeCozeCn, model.ProviderTypeCozeCom:
				ser := service.CozeService{Provider: *provider}
				refreshed, refreshErr := ser.CheckAndRefreshToken()
				if refreshErr != nil {
					logger.SysErrorf("【渠道解析】token 刷新失败: channelID=%d, err=%v", executionChannel.ChannelID, refreshErr)
				} else if refreshed {
					logger.SysLogf("【渠道解析】token 已刷新: channelID=%d", executionChannel.ChannelID)
					if ch, err := model.GetChannelByID(executionChannel.ChannelID); err == nil {
						executionChannel = ch
					}
				} else if executionChannel.Key != ser.Provider.AccessToken {
					executionChannel.Key = ser.Provider.AccessToken
					if err := model.UpdateChannel(executionChannel); err != nil {
						logger.SysErrorf("【渠道解析】channel key 同步失败: %v", err)
					}
				}
			}
		}
	}

	return executionChannel, executionModel, nil
}

// ... existing code ...

// rerankSources 对 SourceReference 列表进行重排序
func rerankSources(ctx context.Context, agent *model.Agent, chatRequest *ChatRequest, query string, sources []rag.SourceReference) ([]rag.SourceReference, []rag.SourceReference, error) {
	finalTopK := 20
	if chatRequest != nil && chatRequest.SearchConfig != nil && chatRequest.SearchConfig.TopK > 0 {
		finalTopK = chatRequest.SearchConfig.TopK
	}
	rerankConfig, err := agent.GetRerankConfig()
	if err != nil || rerankConfig == nil || !rerankConfig.RerankingEnable {
		selected, dropped := splitTopKSourcesWithDropped(sources, finalTopK)
		return selected, dropped, err
	}
	// 请求级 TopK 是本次检索的最终数量契约；其余模型、渠道和阈值仍沿用 Agent 配置。
	effectiveRerankConfig := *rerankConfig
	effectiveRerankConfig.TopK = finalTopK

	graphSources, rerankableSources := splitGraphAggregateSources(sources)
	if len(rerankableSources) == 0 {
		return graphSources, nil, nil
	}

	for i := range rerankableSources {
		if rerankableSources[i].RawScore == 0 {
			rerankableSources[i].RawScore = rerankableSources[i].Score
		}
		rerankableSources[i].SourceRank = i + 1
	}

	ragItems, sourceMap := buildFinalRerankItems(rerankableSources)

	// 执行重排
	rerankService := rag.NewRerankService(model.DB)
	rerankedItems, fullScoredItems, err := rerankService.PerformRerankWithFullScores(
		ctx,
		agent.Eid,
		query,
		ragItems,
		&effectiveRerankConfig,
	)
	if err != nil {
		selected, dropped := splitTopKSourcesWithDropped(append(graphSources, rerankableSources...), finalTopK)
		return selected, dropped, err
	}

	selectedIDSet := make(map[int64]bool, len(rerankedItems))
	for _, item := range rerankedItems {
		selectedIDSet[item.ChunkID] = true
	}

	// 全量重排分数表（TopK 截断前），用于给被淘汰切片回填重排相关性终分，
	// 支撑 chat_debug「被淘汰切片」排查：区分"重排分数确实低"与"仅因排名超 TopK 被截断"。
	fullScoreMap := make(map[int64]float64, len(fullScoredItems))
	for _, item := range fullScoredItems {
		fullScoreMap[item.ChunkID] = item.Score
	}

	var droppedSources []rag.SourceReference
	for _, item := range ragItems {
		if !selectedIDSet[item.ChunkID] {
			orig := sourceMap[item.ChunkID]
			if score, ok := fullScoreMap[item.ChunkID]; ok {
				orig.Score = score
			}
			droppedSources = append(droppedSources, orig)
		}
	}

	// 淘汰切片调试日志（不落库）：摘要走 SysLogf 供 chat_debug 按 request_id 查询，
	// 逐条走 Debugf。重排分已回填，可直接区分"重排分低（确实不相关）"与"排名超 TopK 被截断（疑似误杀）"。
	if len(droppedSources) > 0 {
		topRef, topScore := "", 0.0
		for _, ds := range droppedSources {
			if ds.Score > topScore {
				topScore, topRef = ds.Score, ds.ReferenceID
			}
		}
		logger.SysLogf("【重排】淘汰切片: 共 %d 条，最高重排分 %.4f（reference_id=%s），逐条见 Debug 日志",
			len(droppedSources), topScore, topRef)
		for _, ds := range droppedSources {
			logger.Debugf(ctx, "【重排】淘汰切片: reference_id=%s 初检第%d位 初检分=%.4f 重排分=%.4f 预览=%s",
				ds.ReferenceID, ds.SourceRank, ds.RawScore, ds.Score, truncateContent(ds.Content, 50))
		}
	}

	newSources := restoreFinalRerankSources(rerankedItems, sourceMap)
	return append(graphSources, newSources...), droppedSources, nil
}

func buildFinalRerankItems(sources []rag.SourceReference) ([]rag.SearchResultItem, map[int64]rag.SourceReference) {
	items := make([]rag.SearchResultItem, 0, len(sources))
	originals := make(map[int64]rag.SourceReference, len(sources))
	usedIDs := make(map[int64]struct{}, len(sources))
	nextSyntheticID := int64(-1)
	for _, source := range sources {
		candidateID := source.ChunkID
		if _, exists := usedIDs[candidateID]; candidateID <= 0 || exists {
			for {
				if _, exists := usedIDs[nextSyntheticID]; !exists {
					candidateID = nextSyntheticID
					nextSyntheticID--
					break
				}
				nextSyntheticID--
			}
		}
		usedIDs[candidateID] = struct{}{}
		originals[candidateID] = source
		items = append(items, rag.SearchResultItem{
			ChunkID:             candidateID,
			FileID:              source.FileID,
			LibraryID:           source.KnowledgeBaseID,
			Content:             source.Content,
			Score:               source.Score,
			EvidenceScore:       source.EvidenceScore,
			EvidenceJudged:      source.EvidenceJudged,
			EvidenceInitialRank: source.EvidenceInitialRank,
			EvidenceRank:        source.EvidenceRank,
		})
	}
	return items, originals
}

func restoreFinalRerankSources(items []rag.SearchResultItem, originals map[int64]rag.SourceReference) []rag.SourceReference {
	restored := make([]rag.SourceReference, 0, len(items))
	for _, item := range items {
		original, ok := originals[item.ChunkID]
		if !ok {
			continue
		}
		if original.RawScore == 0 {
			original.RawScore = original.Score
		}
		original.Score = item.Score
		restored = append(restored, original)
	}
	return restored
}

func splitTopKSourcesWithDropped(sources []rag.SourceReference, topK int) ([]rag.SourceReference, []rag.SourceReference) {
	if topK <= 0 || len(sources) <= topK {
		return sources, nil
	}
	graphSources, rerankableSources := splitGraphAggregateSources(sources)
	if len(rerankableSources) <= topK {
		return append(graphSources, rerankableSources...), nil
	}
	selected := rerankableSources[:topK]
	dropped := rerankableSources[topK:]
	return append(graphSources, selected...), dropped
}

func limitSourceReferencesTopK(sources []rag.SourceReference, topK int) []rag.SourceReference {
	selected, _ := splitTopKSourcesWithDropped(sources, topK)
	return selected
}

func splitGraphAggregateSources(sources []rag.SourceReference) ([]rag.SourceReference, []rag.SourceReference) {
	if len(sources) == 0 {
		return []rag.SourceReference{}, []rag.SourceReference{}
	}

	graphSources := make([]rag.SourceReference, 0, 1)
	rerankableSources := make([]rag.SourceReference, 0, len(sources))
	for _, source := range sources {
		if sourceCategory(source) == "graph" {
			graphSources = append(graphSources, source)
			continue
		}
		rerankableSources = append(rerankableSources, source)
	}

	return graphSources, rerankableSources
}

func processChatRequestV2(c *gin.Context, chatRequest *ChatRequest, ctx context.Context, messageStatus *MessageStatsInfo) {
	retryTimes := config.CHANNEL_RETRY_TIMES
	agent := messageStatus.AgentModel
	relayMode := messageStatus.RelayMode

	// 匹配请求模型与 agent.settings 配置，确定 ThinkingMode 和实际模型
	requestModel := chatRequest.Model
	if requestModel == "" || strings.HasPrefix(requestModel, "agent-") {
		requestModel = agent.Model
	}
	chatRequest.Model = requestModel
	messageStatus.ThinkingMode = resolveThinkingModeForRequest(agent, requestModel, chatRequest.ThinkingMode)

	// if 1o model, unset temperature, presence_penalty, frequency_penalty, top_p
	if agent.ChannelType == channeltype.OpenAI && strings.Contains(strings.ToLower(chatRequest.Model), "o1") {
		chatRequest.Temperature = 0
		chatRequest.PresencePenalty = 0
		chatRequest.FrequencyPenalty = 0
		chatRequest.TopP = 0
	}

	modifiedBody, err := json.Marshal(chatRequest)
	if err != nil {
		errResp := model.ParamError.ToOpenAIErrorRespone(nil)
		if chatRequest.Stream {
			writeStreamOpenAIError(c, 500, errResp)
		} else {
			c.JSON(500, errResp)
		}
		return
	}
	c.Request.Body = io.NopCloser(bytes.NewBuffer(modifiedBody))
	logger.Debugf(ctx, "修改后的请求摘要: %s", logger.SummarizeRequestBody(modifiedBody))

	// bizErr := relayHelper(c, relayMode)
	// if bizErr == nil {
	// 	return
	// }

	var lastFailedChannelId int64
	for i := retryTimes; i > 0; i-- {
		channel, err := getAgentSpecificChannel(ctx, agent)
		if err != nil {
			logger.Errorf(ctx, "获取固定渠道失败: %v", err)
			c.JSON(500, model.DBError.ToNewErrorResponse("固定渠道不可用"))
			return
		}
		if channel == nil {
			// 使用新的服务函数获取渠道并检查/刷新token
			channel, err = service.GetChannelWithTokenRefresh(ctx, agent.Eid, agent.ChannelType, requestModel, lastFailedChannelId)
			if err != nil {
				logger.Errorf(ctx, "获取渠道失败: %s", err.Error())
				continue
			}
		}

		middleware.SetupContextForSelectedChannel(c, channel, requestModel)
		logger.SysLogf("ChannelID: %d", channel.ChannelID)
		channelId := c.GetInt64(ctxkey.ChannelId)
		lastFailedChannelId = channelId
		requestBody, err := common.GetRequestBody(c)
		c.Request.Body = io.NopCloser(bytes.NewBuffer(requestBody))
		executionContext := agentExecutionContextFromGin(c)
		if executionContext != nil {
			executionContext.UpdateRuntimeIdentity(0, messageStatus.MessageID, "", requestModel, channelId)
		}
		llmSpan := executionContext.BeginStage(agentexec.StageLLM, map[string]string{
			"model":   requestModel,
			"channel": strconv.FormatInt(channelId, 10),
			"attempt": strconv.Itoa(int(retryTimes - i + 1)),
		})
		bizErr := relayHelper(c, relayMode, messageStatus)
		if bizErr == nil {
			c.Set("relay_diagnostic_error", false)
			llmSpan.End(agentexec.StatusCompleted, nil)
			if executionContext != nil {
				executionContext.UpdateMessageID(messageStatus.MessageID)
			}
			return
		}
		llmSpan.End(agentexec.StatusFailed, errors.New(bizErr.Message))
		channelName := c.GetString(ctxkey.ChannelName)
		go processChannelRelayError(ctx, int(config.GetUserId(c)), int(channelId), channelName, *bizErr)
		// return error message
		errResp := openAIErrorResponseFromRelayError(bizErr)
		if chatRequest.Stream {
			writeStreamOpenAIError(c, 500, errResp)
		} else {
			c.JSON(500, errResp)
		}
		return
	}
	errResp := model.OpenAIErrorResponse{
		Error: model.OpenAIError{
			Message: "All channels are unavailable",
			Type:    "53aihub_error",
		},
	}
	if chatRequest.Stream {
		writeStreamOpenAIError(c, 500, errResp)
	} else {
		c.JSON(500, errResp)
	}
}

func createOpenClawWSMessage(c *gin.Context, agent *model.Agent, body []byte, meta *relay_meta.Meta, originalQuestion string) *model.Message {
	msg := &model.Message{
		Eid:               agent.Eid,
		UserID:            config.GetUserId(c),
		ConversationID:    0,
		AgentID:           agent.AgentID,
		Message:           originalQuestion, // 参考现在的 openclaw 逻辑
		Answer:            "",
		ReasoningContent:  "",
		OriginalQuestion:  originalQuestion,
		ModelName:         meta.OriginModelName,
		IsStream:          meta.IsStream,
		RequestSource:     model.MessageRequestSourceConsole,
		RequestId:         helper.GetRequestID(c.Request.Context()),
		AgentCustomConfig: agent.CustomConfig,
	}
	applyVisitorIdentityToMessage(c, msg)
	// FIXME: projection 全量同步会创建消息，relay 再 CreateMessage 会导致重复。
	//        处理好与 projection 的去重后需取消注释。
	// if err := model.CreateMessage(msg); err != nil {
	// 	logger.Errorf(c.Request.Context(), "[openclaw-ws] createMessage failed: agent_id=%d err=%v", agent.AgentID, err)
	// }
	return msg
}

func updateOpenClawWSMessage(c *gin.Context, msg *model.Message) {
	if msg == nil || msg.ID <= 0 {
		return
	}
	content, reasoningContent := GetResponseContent(c, false, nil)
	msg.Answer = content
	msg.ReasoningContent = reasoningContent
	// FIXME: projection 全量同步会更新消息，relay 再 UpdateMessage 会导致重复。
	//        处理好与 projection 的去重后需取消注释。
	// if err := model.UpdateMessage(msg); err != nil {
	// 	logger.Errorf(c.Request.Context(), "[openclaw-ws] updateMessage failed: msg_id=%d err=%v", msg.ID, err)
	// }
}

const openClawWSProjectionSource = "openclaw_projection"

func ensureOpenClawWSProjectionConversation(c *gin.Context, agent *model.Agent, channelConvID string) *model.Conversation {
	var conv model.Conversation
	model.DB.Where(
		"eid = ? AND user_id = ? AND agent_id = ? AND source = ? AND channel_conversation_id = ?",
		agent.Eid,
		config.GetUserId(c),
		agent.AgentID,
		openClawWSProjectionSource,
		channelConvID,
	).Find(&conv)
	if conv.ConversationID > 0 {
		return &conv
	}

	conv = model.Conversation{
		Eid:                   agent.Eid,
		UserID:                config.GetUserId(c),
		AgentID:               agent.AgentID,
		Source:                openClawWSProjectionSource,
		Title:                 channelConvID,
		Status:                model.ConversationStatusActive,
		ConversationType:      model.ConversationTypeDebug,
		ChannelConversationID: channelConvID,
	}
	if err := model.CreateConversation(&conv); err != nil {
		logger.Warnf(c.Request.Context(), "[openclaw-ws] createProjectionConversation failed: agent_id=%d channel=%s err=%v", agent.AgentID, channelConvID, err)
		return nil
	}
	return &conv
}

func handleOpenClawWSStatelessChat(c *gin.Context, body []byte, agent *model.Agent, relayMode int) {
	ctx := c.Request.Context()

	var rawRequest map[string]interface{}
	if err := json.Unmarshal(body, &rawRequest); err != nil {
		writeOpenClawStatelessError(c, http.StatusBadRequest, model.ParamError.ToOpenAIErrorRespone(err), false)
		return
	}

	textRequest := &relay_model.GeneralOpenAIRequest{}
	if err := json.Unmarshal(body, textRequest); err != nil {
		writeOpenClawStatelessError(c, http.StatusBadRequest, model.ParamError.ToOpenAIErrorRespone(err), false)
		return
	}
	if err := validator.ValidateTextRequest(textRequest, relayMode); err != nil {
		writeOpenClawStatelessError(c, http.StatusBadRequest, model.ParamError.ToOpenAIErrorRespone(err), false)
		return
	}

	meta := GetByContext(c)
	meta.ChannelType = agent.ChannelType
	meta.APIType = model.GetApiType(meta.ChannelType)
	meta.IsStream = textRequest.Stream
	meta.OriginModelName = textRequest.Model
	if textRequest.Model == "" {
		textRequest.Model = agent.Model
		rawRequest["model"] = textRequest.Model
	}
	textRequest.Model, _ = getMappedModelName(textRequest.Model, meta.ModelMapping)
	meta.ActualModelName = textRequest.Model
	rawRequest["model"] = textRequest.Model

	if agent.Prompt != "" {
		addAgentPrompt(ctx, textRequest, agent.Prompt, agent.ChannelType)
		rawRequest["messages"] = textRequest.Messages
	}

	if meta.IsStream {
		SetupStreamInterceptor(c)
		SetUpStreamResponseHeaders(c)
		if config.IsSSECompactMode() {
			c.Set("defer_stream_done", true)
			defer flushDeferredStreamDone(c)
		}
	}

	adaptor := service.GetAdaptorForChannel(meta.APIType, meta.BaseURL, meta.ChannelType)
	if adaptor == nil {
		writeOpenClawStatelessError(c, http.StatusBadRequest, model.ParamError.ToOpenAIErrorRespone(errors.New("invalid openclaw api type")), meta.IsStream)
		return
	}
	adaptor.Init(meta)

	openClawUserID := "agenthub_u" + fmt.Sprintf("%d", config.GetUserId(c))
	customConfig := &custom.CustomConfig{
		UserId: openClawUserID,
	}
	if err := service.SetCustomConfig(&adaptor, customConfig); err != nil {
		writeOpenClawStatelessError(c, http.StatusInternalServerError, model.SystemError.ToOpenAIErrorRespone(err), meta.IsStream)
		return
	}
	injectOpenClawUserMetadata(c, rawRequest, openClawUserID)

	requestBytes, err := json.Marshal(rawRequest)
	if err != nil {
		writeOpenClawStatelessError(c, http.StatusInternalServerError, model.SystemError.ToOpenAIErrorRespone(err), meta.IsStream)
		return
	}

	originalQuestion := getLastUserMessageText(textRequest.Messages)

	if userID := config.GetUserId(c); userID > 0 && originalQuestion != "" {
		if err := model.AddOrUpdateUserAgentShortcut(agent.Eid, userID, agent.AgentID, originalQuestion); err != nil {
			logger.Warnf(ctx, "[openclaw-ws] update shortcut (user message) failed: eid=%d user_id=%d agent_id=%d err=%v", agent.Eid, userID, agent.AgentID, err)
		}
	}

	openClawMsg := createOpenClawWSMessage(c, agent, body, meta, originalQuestion)

	var projConv *model.Conversation
	var channelConvID string
	if cid, ok := rawRequest["conversation_id"].(string); ok && cid != "" {
		channelConvID = cid
		projConv = ensureOpenClawWSProjectionConversation(c, agent, channelConvID)
		if projConv != nil {
			openClawMsg.ConversationID = projConv.ConversationID
			openClawMsg.OpenClawProjectionKey = fmt.Sprintf("ws-%s", openClawMsg.RequestId)
		}
	}

	resp, err := adaptor.DoRequest(c, meta, bytes.NewBuffer(requestBytes))
	if err != nil {
		logger.Warnf(ctx, "OpenClawWS stateless chat request failed: agent_id=%d err=%v", agent.AgentID, err)
		writeOpenClawStatelessError(c, http.StatusServiceUnavailable, model.NetworkError.ToOpenAIErrorRespone(errors.New("OpenClaw 插件未连接")), meta.IsStream)
		return
	}

	if isErrorHappened(meta, resp) {
		handleOpenClawStatelessUpstreamError(c, meta, resp)
		return
	}

	_, respErr := adaptor.DoResponse(c, resp, meta)
	if respErr != nil {
		errResp := model.OpenAIErrorResponse{
			Error: model.OpenAIError{
				Message: respErr.Message,
				Type:    respErr.Type,
			},
		}
		writeOpenClawStatelessError(c, respErr.StatusCode, errResp, meta.IsStream)
		return
	}

	content, reasoningContent := GetResponseContent(c, false, nil)
	openClawMsg.Answer = content
	openClawMsg.ReasoningContent = reasoningContent
	if err := model.CreateMessage(openClawMsg); err != nil {
		logger.Warnf(ctx, "[openclaw-ws] createMessage failed: agent_id=%d err=%v", agent.AgentID, err)
	}

	if projConv != nil && openClawMsg.Answer != "" {
		projConv.LastMessage = openClawMsg.Answer
		if err := model.UpdateConversation(projConv); err != nil {
			logger.Warnf(ctx, "[openclaw-ws] update conversation last_message failed: conv_id=%d err=%v", projConv.ConversationID, err)
		}
	}

	if userID := config.GetUserId(c); userID > 0 {
		responseContent, _ := GetResponseContent(c, false, nil)
		if responseContent != "" {
			if err := model.AddOrUpdateUserAgentShortcut(agent.Eid, userID, agent.AgentID, responseContent); err != nil {
				logger.Warnf(ctx, "[openclaw-ws] update shortcut (agent reply) failed: eid=%d user_id=%d agent_id=%d err=%v", agent.Eid, userID, agent.AgentID, err)
			}
		}
	}

	// 重置空闲记忆压缩定时器（OpenClawWS 无本地 messageID，传 0 回退 48h 窗口）
	go func() {
		userID := config.GetUserId(c)
		if userID > 0 {
			service.DefaultIdleTrigger.Reset(agent.Eid, agent.AgentID, userID, 0)
		}
	}()
}

func writeOpenClawStatelessError(c *gin.Context, statusCode int, errResp model.OpenAIErrorResponse, stream bool) {
	if stream {
		writeStreamOpenAIError(c, statusCode, errResp)
		return
	}
	c.JSON(statusCode, errResp)
}

func injectOpenClawUserMetadata(c *gin.Context, request map[string]interface{}, fallbackUserName string) {
	metadata, ok := request["metadata"].(map[string]interface{})
	if !ok || metadata == nil {
		metadata = map[string]interface{}{}
	}
	if userName, ok := metadata["userName"].(string); ok && strings.TrimSpace(userName) != "" {
		request["metadata"] = metadata
		return
	}
	metadata["userName"] = resolveOpenClawDisplayUserName(c, fallbackUserName)
	request["metadata"] = metadata
}

func resolveOpenClawDisplayUserName(c *gin.Context, fallbackUserName string) string {
	if nickname := strings.TrimSpace(config.GetUserNickname(c)); nickname != "" {
		return nickname
	}

	userID := config.GetUserId(c)
	if userID > 0 {
		user, err := model.GetUserByID(userID)
		if err != nil {
			logger.Warnf(c.Request.Context(), "加载 OpenClaw 用户展示名失败: userID=%d err=%v", userID, err)
		} else if user != nil {
			for _, candidate := range []string{user.Nickname, user.Email, user.Username} {
				if value := strings.TrimSpace(candidate); value != "" {
					return value
				}
			}
		}
	}

	return fallbackUserName
}

func handleOpenClawStatelessUpstreamError(c *gin.Context, meta *relay_meta.Meta, resp *http.Response) {
	if resp != nil && resp.Body != nil {
		responseBody, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			logCtx := context.Background()
			if c != nil && c.Request != nil {
				logCtx = c.Request.Context()
			}
			logger.Warnf(logCtx, "OpenClawWS stateless chat failed to pre-read error response body: status=%d err=%v", resp.StatusCode, readErr)
		} else {
			resp.Body = io.NopCloser(bytes.NewBuffer(responseBody))
		}
	}

	bizErr := controller.RelayErrorHandler(resp)
	statusCode := http.StatusBadGateway
	if resp != nil && resp.StatusCode >= http.StatusBadRequest {
		statusCode = resp.StatusCode
	}
	if bizErr != nil && bizErr.StatusCode > 0 {
		statusCode = bizErr.StatusCode
	}

	message := "OpenClaw 上游响应异常"
	errType := "upstream_error"
	if bizErr != nil {
		if strings.TrimSpace(bizErr.Message) != "" {
			message = bizErr.Message
		}
		if strings.TrimSpace(bizErr.Type) != "" {
			errType = bizErr.Type
		}
	}

	errResp := model.OpenAIErrorResponse{
		Error: model.OpenAIError{
			Message: message,
			Type:    errType,
		},
	}
	writeOpenClawStatelessError(c, statusCode, errResp, meta != nil && meta.IsStream)
}

func relayHelper(c *gin.Context, relayMode int, messageStatus *MessageStatsInfo) *relay_model.ErrorWithStatusCode {
	var err *relay_model.ErrorWithStatusCode
	switch relayMode {
	case relaymode.ImagesGenerations:
		err = controller.RelayImageHelper(c, relayMode)
	case relaymode.AudioSpeech:
		fallthrough
	case relaymode.AudioTranslation:
		fallthrough
	case relaymode.AudioTranscription:
		err = controller.RelayAudioHelper(c, relayMode)
	case relaymode.Proxy:
		err = controller.RelayProxyHelper(c, relayMode)
	default:
		err = RelayTextHelper(c, messageStatus)
	}
	if err != nil {
		c.Set("relay_diagnostic_error", true)
	}
	return err
}

func processChannelRelayError(ctx context.Context, userId int, channelId int, channelName string, err relay_model.ErrorWithStatusCode) {
	logger.Errorf(ctx, "relay error (channel id %d, user id: %d): %+v", channelId, userId, err.Error)
	if monitor.ShouldDisableChannel(&err.Error, err.StatusCode) {
		monitor.DisableChannel(channelId, channelName, err.Message)
	} else {
		monitor.Emit(channelId, false)
	}
}

func getAndValidateTextRequest(c *gin.Context, relayMode int) (*relay_model.GeneralOpenAIRequest, error) {
	textRequest := &relay_model.GeneralOpenAIRequest{}
	err := common.UnmarshalBodyReusable(c, textRequest)
	if err != nil {
		return nil, err
	}
	if relayMode == relaymode.Moderations && textRequest.Model == "" {
		textRequest.Model = "text-moderation-latest"
	}
	if relayMode == relaymode.Embeddings && textRequest.Model == "" {
		textRequest.Model = c.Param("model")
	}
	err = validator.ValidateTextRequest(textRequest, relayMode)
	if err != nil {
		return nil, err
	}
	return textRequest, nil
}

func getMappedModelName(modelName string, mapping map[string]string) (string, bool) {
	if mapping == nil {
		return modelName, false
	}
	mappedModelName := mapping[modelName]
	if mappedModelName != "" {
		return mappedModelName, true
	}
	return modelName, false
}

func setSystemPrompt(ctx context.Context, request *relay_model.GeneralOpenAIRequest, prompt string) (reset bool) {
	if prompt == "" {
		return false
	}
	if len(request.Messages) == 0 {
		return false
	}
	if request.Messages[0].Role == role.System {
		request.Messages[0].Content = prompt
		logger.Infof(ctx, "rewrite system prompt")
		return true
	}
	request.Messages = append([]relay_model.Message{{
		Role:    role.System,
		Content: prompt,
	}}, request.Messages...)
	logger.Infof(ctx, "add system prompt")
	return true
}

// prepareMessagesForStorage 用于持久化前裁剪消息：
// 1) 保留最后一条 user 消息，避免历史对话写入 message.message / last_message.question
// 2) 同时保留所有 role 为 "info" 的消息（用于前端展示的文件/空间选择信息）
// 3) 若不存在 user 消息，返回空数组
func prepareMessagesForStorage(messages []relay_model.Message) []relay_model.Message {
	if len(messages) == 0 {
		return messages
	}

	// 收集所有 info 消息
	var infoMessages []relay_model.Message
	for _, msg := range messages {
		if msg.Role == "info" {
			infoMessages = append(infoMessages, msg)
		}
	}

	// 从末尾向前查找最后一条 user 消息，并剥离运行时注入的临时附件正文块避免污染数据库
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			userMsg := messages[i]
			userMsg.Content = rewriteMessageText(userMsg.Content, func(text string, _, _ int) string {
				return stripInjectedChatAttachmentBlock(text)
			})
			result := make([]relay_model.Message, 0, len(infoMessages)+1)
			result = append(result, infoMessages...)
			result = append(result, userMsg)
			return result
		}
	}

	logger.Warnf(context.Background(), "【消息存储】未找到 user 消息，按空数组落库: total_messages=%d", len(messages))
	return []relay_model.Message{}
}

// CreateInitialMessage 在请求发起前创建占位消息，返回 messageID
func CreateInitialMessage(c *gin.Context, agent *model.Agent, user_id int64, conversationId int64, textRequest *relay_model.GeneralOpenAIRequest, meta *meta.Meta, requestId string, messageStatus *MessageStatsInfo) (int64, error) {
	ctx := c.Request.Context()
	messageJSON, err := json.Marshal(prepareMessagesForStorage(textRequest.Messages))
	if err != nil {
		logger.Errorf(ctx, "marshal messages failed: %s", err.Error())
		messageJSON = []byte("[]")
	}
	documentType := messageStatus.DocumentType
	if documentType == "" {
		if messageStatus.MessageFileID > 0 || messageStatus.SaveFileID > 0 {
			documentType = model.DocumentTypeFile
		} else {
			documentType = model.DocumentTypeNone
		}
	}

	msg := &model.Message{
		Eid:              agent.Eid,
		UserID:           user_id,
		ConversationID:   conversationId,
		AgentID:          agent.AgentID,
		Message:          string(messageJSON),
		Answer:           "",
		ReasoningContent: "",
		ModelName:        agent.Model,
		ThinkingMode:     messageStatus.ThinkingMode,
		Quota:            0,
		PromptTokens:     0,
		CompletionTokens: 0,
		TotalTokens:      0,
		ChannelId:        int(meta.ChannelId),
		RequestId:        requestId,
		ElapsedTime:      0,
		IsStream:         meta.IsStream,
		QuotaContent:     "",
		AgentCustomConfig: func() string {
			// 保存历史配置便于追溯
			return agent.CustomConfig
		}(),
		OriginalQuestion:  messageStatus.OriginalQuestion,
		RewrittenQuestion: messageStatus.RewrittenQuestion,
		RequestSource:     messageStatus.RequestSource,
		FileID: func() int64 {
			if documentType != model.DocumentTypeFile {
				return 0
			}
			// 优先级：message_file_id > SaveFileID
			if messageStatus.MessageFileID > 0 {
				return messageStatus.MessageFileID
			}
			return messageStatus.SaveFileID
		}(), // 兼容保留：仅普通 File 文档写入
		DocumentType: documentType,
		DocumentID: func() int64 {
			if messageStatus.DocumentID > 0 {
				return messageStatus.DocumentID
			}
			if messageStatus.MessageFileID > 0 {
				return messageStatus.MessageFileID
			}
			return messageStatus.SaveFileID
		}(),
	}
	applyVisitorIdentityToMessage(c, msg)
	if err := model.CreateMessage(msg); err != nil {
		return 0, err
	}

	// 立即同步 MessageID 到 AgentRun
	if msg.ID > 0 && requestId != "" {
		runSvc := service.NewAgentRunService()
		run, _, err := runSvc.EnsureRunForRequest(ctx, agent.Eid, conversationId, msg.ID, requestId)
		if err != nil {
			logger.Warnf(ctx, "sync message_id to agent_run failed: eid=%d, conversation_id=%d, message_id=%d, request_id=%s, err=%v",
				agent.Eid, conversationId, msg.ID, requestId, err)
		} else if run != nil && run.RunID != "" {
			c.Set(session.SESSION_AGENT_RUN_ID, run.RunID)
		}
	}

	return msg.ID, nil
}

func syncAgentRunForMessage(ctx context.Context, agent *model.Agent, conversationID int64, messageID int64, requestID string, currentStep string) {
	if agent == nil || conversationID <= 0 || messageID <= 0 || strings.TrimSpace(requestID) == "" {
		return
	}

	runSvc := service.NewAgentRunService()
	run, created, err := runSvc.EnsureRunForRequest(ctx, agent.Eid, conversationID, messageID, requestID)
	if err != nil {
		logger.Warnf(ctx, "sync agent run failed: eid=%d, conversation_id=%d, message_id=%d, request_id=%s, err=%v",
			agent.Eid, conversationID, messageID, requestID, err)
		return
	}

	if created {
		if err := appendAgentRunEventOrdered(ctx, runSvc, agent.Eid, run.RunID, run.RequestID, model.AgentRunEventRunCreated, messageID, map[string]interface{}{
			"conversation_id": conversationID,
			"message_id":      messageID,
			"request_id":      requestID,
		}); err != nil {
			logger.Warnf(ctx, "append agent run created event failed in sync: eid=%d, run_id=%s, err=%v", agent.Eid, run.RunID, err)
		}
	}

	if run.Status != model.AgentRunStatusQueued {
		return
	}

	if err := runSvc.UpdateRunStatus(ctx, agent.Eid, run.RunID, model.AgentRunStatusRunning, "", ""); err != nil {
		logger.Warnf(ctx, "mark agent run running failed: eid=%d, run_id=%s, err=%v", agent.Eid, run.RunID, err)
		return
	}
	if err := appendAgentRunEventOrdered(ctx, runSvc, agent.Eid, run.RunID, run.RequestID, model.AgentRunEventStatusChanged, messageID, map[string]interface{}{
		"status":       model.AgentRunStatusRunning,
		"current_step": currentStep,
	}); err != nil {
		logger.Warnf(ctx, "append agent run running event failed: eid=%d, run_id=%s, err=%v", agent.Eid, run.RunID, err)
	}
}

func appendAgentRunEventOrdered(ctx context.Context, runSvc *service.AgentRunService, eid int64, runID, requestID, eventType string, messageID int64, payload map[string]interface{}) error {
	if sink := agentRunEventSinkFromContext(ctx); sink != nil {
		return sink.Enqueue(eventType, messageID, payload)
	}
	_, err := runSvc.AppendEvent(ctx, eid, runID, requestID, eventType, messageID, payload)
	return err
}

func finalizeAgentRunForMessage(ctx context.Context, agent *model.Agent, conversationID int64, messageID int64, requestID string, status string, errorCode string, errorMessage string) error {
	if agent == nil || conversationID <= 0 || strings.TrimSpace(requestID) == "" {
		logger.Warnf(ctx, "【诊断-AgentRun】终态持久化参数无效: agent_nil=%v eid=%d conversation_id=%d message_id=%d request_id_empty=%v status=%s",
			agent == nil, func() int64 {
				if agent == nil {
					return 0
				}
				return agent.Eid
			}(), conversationID, messageID, strings.TrimSpace(requestID) == "", status)
		return fmt.Errorf("invalid agent run finalization identity")
	}
	logger.Infof(ctx, "【诊断-AgentRun】开始终态持久化: eid=%d conversation_id=%d message_id=%d request_id=%s status=%s",
		agent.Eid, conversationID, messageID, requestID, status)

	runSvc := service.NewAgentRunService()
	run, created, err := runSvc.EnsureRunForRequest(ctx, agent.Eid, conversationID, messageID, requestID)
	if err != nil {
		logger.Warnf(ctx, "finalize agent run failed: eid=%d, conversation_id=%d, message_id=%d, request_id=%s, err=%v",
			agent.Eid, conversationID, messageID, requestID, err)
		return err
	}
	logger.Infof(ctx, "【诊断-AgentRun】已解析待收尾Run: eid=%d run_id=%s run_status=%s created=%v last_event_id=%d request_id=%s",
		run.Eid, run.RunID, run.Status, created, run.LastEventID, requestID)

	if created {
		if err := appendAgentRunEventOrdered(ctx, runSvc, agent.Eid, run.RunID, run.RequestID, model.AgentRunEventRunCreated, messageID, map[string]interface{}{
			"conversation_id": conversationID,
			"message_id":      messageID,
			"request_id":      requestID,
		}); err != nil {
			logger.Warnf(ctx, "append agent run created event failed during finalize: eid=%d, run_id=%s, err=%v", agent.Eid, run.RunID, err)
		}
	}

	// message.delta/process.step/message.completed 必须先按队列顺序落库，
	// 再由 finalizeRun 在同一 run 上追加终态事件。
	if sink := agentRunEventSinkFromContext(ctx); sink != nil {
		logger.Infof(ctx, "【诊断-AgentRun】开始排空事件队列: run_id=%s request_id=%s", run.RunID, requestID)
		drainAgentRunEventSink(ctx, sink, requestID)
		logger.Infof(ctx, "【诊断-AgentRun】完成排空事件队列: run_id=%s request_id=%s", run.RunID, requestID)
	}

	switch status {
	case model.AgentRunStatusCompleted:
		if _, err := runSvc.FinalizeCompletedRun(ctx, agent.Eid, run.RunID, errorCode, errorMessage); err != nil {
			logger.Warnf(ctx, "finalize agent run completed failed: eid=%d, run_id=%s, err=%v", agent.Eid, run.RunID, err)
			return err
		}
	case model.AgentRunStatusFailed:
		if _, err := runSvc.FinalizeFailedRun(ctx, agent.Eid, run.RunID, errorCode, errorMessage); err != nil {
			logger.Warnf(ctx, "finalize agent run failed failed: eid=%d, run_id=%s, err=%v", agent.Eid, run.RunID, err)
			return err
		}
	case model.AgentRunStatusCancelled:
		if _, err := runSvc.FinalizeCancelledRun(ctx, agent.Eid, run.RunID, errorCode, errorMessage); err != nil {
			logger.Warnf(ctx, "finalize agent run cancelled failed: eid=%d, run_id=%s, err=%v", agent.Eid, run.RunID, err)
			return err
		}
	default:
		return fmt.Errorf("unsupported agent run terminal status: %s", status)
	}
	logger.Infof(ctx, "【诊断-AgentRun】完成终态持久化: eid=%d run_id=%s status=%s request_id=%s", agent.Eid, run.RunID, status, requestID)
	return nil
}

func finalizeAgentRunOnRequestExit(ctx context.Context, eid int64, runID string) error {
	if eid <= 0 || strings.TrimSpace(runID) == "" {
		return fmt.Errorf("invalid request exit finalization identity: eid=%d run_id=%s", eid, runID)
	}

	runSvc := service.NewAgentRunService()
	run, err := runSvc.GetRunByRunID(ctx, eid, runID)
	if err != nil {
		return err
	}
	if run == nil || isAgentRunTerminalStatusForRelay(run.Status) {
		return nil
	}

	logger.Warnf(ctx, "【诊断-AgentRun】请求退出时发现Run仍未终态: eid=%d run_id=%s status=%s last_event_id=%d",
		eid, run.RunID, run.Status, run.LastEventID)
	finalizeStatus := model.AgentRunStatusFailed
	if run.Status == model.AgentRunStatusCancelling {
		finalizeStatus = model.AgentRunStatusCancelled
	}
	finalizeMessage := "request handler exited before AgentRun reached a terminal status"
	var finalizeErr error
	if finalizeStatus == model.AgentRunStatusCancelled {
		_, finalizeErr = runSvc.FinalizeCancelledRun(ctx, eid, run.RunID, "request_exit_without_terminal_status", finalizeMessage)
	} else {
		_, finalizeErr = runSvc.FinalizeFailedRun(ctx, eid, run.RunID, "request_exit_without_terminal_status", finalizeMessage)
	}
	if finalizeErr != nil {
		err := finalizeErr
		return err
	}
	logger.Infof(ctx, "【诊断-AgentRun】请求退出兜底收尾完成: eid=%d run_id=%s status=%s", eid, run.RunID, finalizeStatus)
	return nil
}

func isAgentRunTerminalStatusForRelay(status string) bool {
	switch status {
	case model.AgentRunStatusCompleted, model.AgentRunStatusFailed, model.AgentRunStatusCancelled:
		return true
	default:
		return false
	}
}

var finalizeAgentRunForMessagePersist = func(ctx context.Context, agent *model.Agent, conversationID int64, messageID int64, requestID string, status string, errorCode string, errorMessage string) {
	if err := finalizeAgentRunForMessage(ctx, agent, conversationID, messageID, requestID, status, errorCode, errorMessage); err != nil {
		logger.Warnf(ctx, "异步 AgentRun 收尾失败: request_id=%s status=%s message_id=%d err=%v", requestID, status, messageID, err)
	}
}

func finalizeAgentRunForMessageAsync(ctx context.Context, agent *model.Agent, conversationID int64, messageID int64, requestID string, status string, errorCode string, errorMessage string) {
	logger.Infof(ctx, "【诊断-AgentRun】异步提交 Run 收尾: request_id=%s message_id=%d status=%s", requestID, messageID, status)
	go finalizeAgentRunForMessagePersist(ctx, agent, conversationID, messageID, requestID, status, errorCode, errorMessage)
}

// sendSaveMessageEvent 按OpenAI兼容格式发送首帧，包含 save_message.id 的 HashID
func sendSaveMessageEvent(c *gin.Context, requestId, modelName string, messageID int64) error {
	// 检查响应头是否已设置，避免重复设置
	if c.Writer.Header().Get("Content-Type") == "" {
		// 设置必要头部（幂等）
		h := c.Writer.Header()
		h.Set("Content-Type", "text/event-stream; charset=utf-8")
		h.Set("Cache-Control", "no-cache")
		h.Set("Connection", "keep-alive")
		h.Set("X-Accel-Buffering", "no")
	}

	messageIDHash, err := hashids.Encode(messageID)
	if err != nil {
		return fmt.Errorf("encode stream message id failed: %w", err)
	}
	payload := map[string]interface{}{
		"id":         requestId,
		"object":     "chat.completion.chunk",
		"created":    time.Now().Unix(),
		"model":      modelName,
		"message_id": messageIDHash,
		"choices":    []interface{}{},
	}

	// Include conversation_id and run_id in first chunk for API access
	if source, exists := c.Get(session.SESSION_REQUEST_SOURCE); exists && source == model.MessageRequestSourceAPI {
		if convID, exists := c.Get(session.SESSION_CONVERSATION_ID); exists {
			if id, ok := convID.(int64); ok && id > 0 {
				if encoded, err := hashids.Encode(id); err == nil {
					payload["conversation_id"] = encoded
				}
			}
		}
		if runIDVal, exists := c.Get(session.SESSION_AGENT_RUN_ID); exists {
			if runID, ok := runIDVal.(string); ok && runID != "" {
				payload["run_id"] = runID
			}
		}
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	chunk := append([]byte("data: "), b...)
	chunk = append(chunk, []byte("\n\n")...)

	if _, err := c.Writer.Write(chunk); err != nil {
		return err
	}
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
	return nil
}

func getPromptTokens(textRequest *relay_model.GeneralOpenAIRequest, relayMode int) int {
	switch relayMode {
	case relaymode.ChatCompletions:
		return Hub_openai.CountTokenMessages(textRequest.Messages, textRequest.Model)
	case relaymode.Completions:
		return Hub_openai.CountTokenInput(textRequest.Prompt, textRequest.Model)
	case relaymode.Moderations:
		return Hub_openai.CountTokenInput(textRequest.Input, textRequest.Model)
	}
	return 0
}

func getRequestBody(c *gin.Context, meta *meta.Meta, textRequest *relay_model.GeneralOpenAIRequest, adaptor adaptor.Adaptor) (io.Reader, error) {
	if !config.EnforceIncludeUsage &&
		meta.APIType != apitype.OpenAI &&
		meta.OriginModelName == meta.ActualModelName &&
		meta.ChannelType != channeltype.Baichuan &&
		meta.SystemPrompt == "" {
		bodyBytes, err := io.ReadAll(c.Request.Body)
		if err != nil {
			return nil, err
		}

		var requestData map[string]interface{}
		if err := json.Unmarshal(bodyBytes, &requestData); err != nil {
			return nil, err
		}

		delete(requestData, "conversation_id")
		modifiedBody, err := json.Marshal(requestData)
		if err != nil {
			return nil, err
		}

		c.Request.Body = io.NopCloser(bytes.NewBuffer(modifiedBody))
		// return c.Request.Body, nil
	}

	// get request body
	var requestBody io.Reader
	convertedRequest, err := adaptor.ConvertRequest(c, meta.Mode, textRequest)
	if err != nil {
		logger.Debugf(c.Request.Context(), "converted request failed: %s\n", err.Error())
		return nil, err
	}

	if _, isMap := convertedRequest.(map[string]interface{}); isMap {
		logger.Debugf(c.Request.Context(), "【思考策略】ConvertRequest 返回 map，可能已应用思考策略 api_type=%d model=%s", meta.APIType, textRequest.Model)
	}

	convertedRequest, err = applyRelayRequestPassthrough(c, convertedRequest)
	if err != nil {
		logger.Debugf(c.Request.Context(), "apply relay passthrough failed: %s\n", err.Error())
		return nil, err
	}

	if convertedRequestMap, ok := convertedRequest.(map[string]interface{}); ok {
		delete(convertedRequestMap, "conversation_id")
	}

	jsonData, err := json.Marshal(convertedRequest)
	if err != nil {
		logger.Debugf(c.Request.Context(), "converted request json_marshal_failed: %s\n", err.Error())
		return nil, err
	}
	logger.Debugf(c.Request.Context(), "LLM converted request summary: %s", logger.SummarizeRequestBody(jsonData))
	requestBody = bytes.NewBuffer(jsonData)
	return requestBody, nil
}

func getReaderSize(reader io.Reader) int {
	switch v := reader.(type) {
	case interface{ Len() int }:
		return v.Len()
	case *bytes.Buffer:
		return v.Len()
	case *bytes.Reader:
		return v.Len()
	case *strings.Reader:
		return v.Len()
	default:
		return -1
	}
}

func relayHTTPClientTimeout(ctx context.Context) time.Duration {
	if oneapi_client.HTTPClient == nil {
		return 0
	}
	if oneapi_client.HTTPClient.Timeout == 0 {
		logger.Debugf(ctx, "【技能运行】Relay HTTP客户端未设置整体超时，使用请求上下文截止时间")
	}
	return oneapi_client.HTTPClient.Timeout
}

func RelayTextHelper(c *gin.Context, messageStatus *MessageStatsInfo) (result *relay_model.ErrorWithStatusCode) {
	defer func() {
		if result != nil {
			c.Set("relay_diagnostic_error", true)
		}
	}()
	ctx := c.Request.Context()
	user_id := config.GetUserId(c)
	meta := GetByContext(c)
	channelId := c.GetInt64(ctxkey.ChannelId)
	meta.ChannelId = int(channelId)
	meta.APIType = model.GetApiType(meta.ChannelType)
	startTime := time.Now()

	// 先读取原始请求体以获取 enable_process_steps 参数
	var originalChatRequest ChatRequest
	bodyBytes, _ := io.ReadAll(c.Request.Body)
	c.Request.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))
	json.Unmarshal(bodyBytes, &originalChatRequest)
	// 设置 EnableProcessSteps 默认值为 true
	if !originalChatRequest.EnableProcessSteps {
		originalChatRequest.EnableProcessSteps = true
	}

	// 恢复请求体供 getAndValidateTextRequest 使用
	c.Request.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))

	textRequest, err := getAndValidateTextRequest(c, meta.Mode)
	if err != nil {
		logger.Errorf(ctx, "getAndValidateTextRequest failed: %s", err.Error())
		return openai.ErrorWrapper(err, "invalid_text_request", http.StatusBadRequest)
	}

	// Inject global tools for skill path (skip when already in final answering phase)
	if messageStatus.RouterResult != nil && messageStatus.RouterResult.Skill != nil && getAgentStreamPhase(c) != agentStreamPhaseAnswering {
		injectedTools := buildToolSetForSkill(ctx, messageStatus.RouterResult.Skill)
		textRequest.Tools = mergeToolsByName(textRequest.Tools, injectedTools)
		injectGlobalToolsToGeneralRequest(textRequest, ctx)
		if len(textRequest.Tools) > 0 {
			logger.Infof(ctx, "Injected %d tools (skill scoped) for skill %s", len(textRequest.Tools), messageStatus.RouterResult.Skill.Name)
		}
	}

	meta.IsStream = textRequest.Stream
	c.Set("relay_diagnostic_streaming", meta.IsStream)
	diagnosticModel := meta.ActualModelName
	if diagnosticModel == "" {
		diagnosticModel = textRequest.Model
	}
	c.Set("relay_diagnostic_model", diagnosticModel)

	if meta.IsStream {
		SetupStreamInterceptor(c)
		if config.IsSSECompactMode() {
			c.Set("defer_stream_done", true)
			defer flushDeferredStreamDone(c)
		}
	}

	// 获取请求ID
	requestId := helper.GetRequestID(ctx)
	if requestId == "" {
		requestId = fmt.Sprintf("req-%d", time.Now().UnixNano())
	}

	emitAnswerGenerationStep := shouldEmitAnswerGenerationStep(c)
	if emitAnswerGenerationStep {
		messageStatus.StepSender.SendStartStep(STEP_ANSWER_GENERATION, "正在生成回答...", nil)
	}

	// map model name

	// map model name
	meta.OriginModelName = textRequest.Model
	textRequest.Model, _ = getMappedModelName(textRequest.Model, meta.ModelMapping)
	meta.ActualModelName = textRequest.Model
	modelRatio := billing_ratio.GetModelRatio(textRequest.Model, meta.ChannelType)
	groupRatio := 1.0
	ratio := modelRatio * groupRatio

	agent, err := GetSessionAgent(c)
	if err != nil {
		logger.Errorf(ctx, "getSessionAgent failed: %s", err.Error())
		return openai.ErrorWrapper(err, "invalid_text_request", http.StatusBadRequest)
	}

	// Agent 记忆注入：稳定的用户全局记忆放入 system，按当前请求筛选的记忆放入 user。
	// 即使 agent.Prompt 为空，也执行注入——让有记忆数据的 Agent 依然能获得上下文增强
	// 注意：部分渠道（如腾讯元器）不支持 system 角色，跳过整条记忆链路
	systemPromptReset := false
	if supportsSystemRole(agent.ChannelType) {
		memSvc := service.NewAgentMemoryService()
		userQuery := messageStatus.OriginalQuestion
		if messageStatus.knowledgeQA {
			memSvc = service.NewKnowledgeQAMemoryService()
		} else {
			userQuery = getLastUserMessage(textRequest.Messages)
		}

		// 提取当前请求的工具名列表，用于筛选相关的工具教训
		var toolNames []string
		for _, t := range textRequest.Tools {
			if t.Function.Name != "" {
				toolNames = append(toolNames, t.Function.Name)
			}
		}
		systemPromptReset = addAgentPrompt(ctx, textRequest, agent.Prompt, agent.ChannelType)
		userMemory := memSvc.FormatUserMemoryForPrompt(ctx, agent.Eid, user_id)
		agentMemory := memSvc.FormatAgentMemoryForPrompt(agent.Eid, agent.AgentID, user_id, userQuery)
		toolLessons := memSvc.FormatToolLessonsForPrompt(agent.Eid, agent.AgentID, user_id, toolNames)
		if userMemory != "" {
			appendStableSystemPrompt(&textRequest.Messages, "以下用户全局记忆用于个性化参考；若与用户当前明确要求冲突，以当前要求为准。\n\n"+userMemory)
		}
		dynamicMemory := strings.TrimSpace(strings.Join([]string{agentMemory, toolLessons}, "\n\n"))
		if dynamicMemory != "" {
			dynamicMemory = "以下是与当前请求相关的 Agent 记忆和工具经验，请作为参考：\n\n" + dynamicMemory
		}
		prependContextToLastUserMessage(textRequest.Messages, dynamicMemory)
		promptChanged := systemPromptReset || userMemory != "" || dynamicMemory != ""
		if userMemory != "" || dynamicMemory != "" {
			if messageStatus.knowledgeQA {
				appendStableSystemPrompt(&textRequest.Messages, "记忆仅用于个性化和理解用户要求，不能作为本轮事实、判定或引用的依据。")
			}
			logger.Infof(ctx, "【记忆注入】已按稳定与请求相关内容注入记忆: eid=%d, agent_id=%d, user_id=%d", agent.Eid, agent.AgentID, user_id)
		}
		if promptChanged {
			modifiedBody, err := json.Marshal(textRequest)
			if err != nil {
				return openai.ErrorWrapper(err, "marshal_request_failed", http.StatusInternalServerError)
			}
			c.Request.Body = io.NopCloser(bytes.NewBuffer(modifiedBody))
		}
	} else {
		logger.Infof(ctx, "【记忆注入】渠道不支持 system 角色，跳过记忆注入: channelType=%d", agent.ChannelType)
	}

	promptTokens := getPromptTokens(textRequest, meta.Mode)
	meta.PromptTokens = promptTokens

	// 统一 token 管理（所有渠道类型生效）：压缩优先，绝不拦截
	if channelInterface, exists := c.Get(ctxkey.SelectedChannel); exists {
		if channel, ok := channelInterface.(*model.Channel); ok {
			tokenCfg := tokenlimit.ParseConfig(c.Request.Context(), channel.ChannelID, channel.Config, textRequest.Model)

			if tokenCfg.ContextLength > 0 {
				vr := tokenlimit.ValidateInput(c.Request.Context(), channel.ChannelID, promptTokens, tokenCfg.ContextLength)
				if vr.NeedCompact {
					logger.Infof(c.Request.Context(), "【token限制】开始压缩: 渠道ID=%d, messages=%d, promptTokens=%d",
						channel.ChannelID, len(textRequest.Messages), promptTokens)

					// 构建 LLM 摘要函数（复用已有渠道能力）
					summarizeFn := buildRelaySummarizeFn()

					compactMessages := textRequest.Messages
					protectedDocumentMessage, hasProtectedDocumentMessage := documentQAContextMessage(c, compactMessages)
					compactRequest := *textRequest
					if hasProtectedDocumentMessage {
						compactRequest.Messages = removeDocumentQAContextMessage(compactMessages, protectedDocumentMessage)
					}
					compactTokens := getPromptTokens(&compactRequest, meta.Mode)
					compactContextLength := tokenCfg.ContextLength
					if hasProtectedDocumentMessage {
						protectedRequest := *textRequest
						protectedRequest.Messages = []relay_model.Message{protectedDocumentMessage}
						compactContextLength -= int64(getPromptTokens(&protectedRequest, meta.Mode))
					}
					compactedMsgs, newTokens := tokenlimit.CompactMessages(
						c.Request.Context(), compactRequest.Messages, channel, textRequest.Model,
						summarizeFn,
						compactTokens, compactContextLength)
					if hasProtectedDocumentMessage {
						compactedMsgs = append([]relay_model.Message{protectedDocumentMessage}, compactedMsgs...)
						compactedRequest := *textRequest
						compactedRequest.Messages = compactedMsgs
						newTokens = getPromptTokens(&compactedRequest, meta.Mode)
					}

					logger.Infof(c.Request.Context(), "【token限制】压缩完成: compactedMsgs!=nil=%v, newTokens=%d",
						compactedMsgs != nil, newTokens)
					if compactedMsgs != nil {
						textRequest.Messages = compactedMsgs
						promptTokens = newTokens
						meta.PromptTokens = promptTokens
					}
				}
			}

			// max_tokens 封顶
			if tokenCfg.MaxTokens > 0 {
				tokenlimit.ApplyMaxTokens(c.Request.Context(), channel.ChannelID, textRequest, tokenCfg.MaxTokens)
			}
		}
	}

	preConsumedQuota, bizErr := preConsumeQuota(ctx, textRequest, promptTokens, ratio, meta)
	if bizErr != nil {
		logger.Warnf(ctx, "preConsumeQuota failed: %+v", *bizErr)
		return bizErr
	}

	conversation, err := GetSessionConversation(c)
	if err != nil {
		logger.Errorf(ctx, "getSessionConversation failed: %s", err.Error())
		return openai.ErrorWrapper(err, "invalid_text_request", http.StatusBadRequest)
	}

	adaptor := service.GetAdaptorForChannel(meta.APIType, meta.BaseURL, meta.ChannelType)
	if adaptor == nil {
		return openai.ErrorWrapper(fmt.Errorf("invalid api type: %d", meta.APIType), "invalid_api_type", http.StatusBadRequest)
	}
	adaptor.Init(meta)

	// 从上下文中获取渠道配置，以便适配器可以访问context_length、function_calling等配置
	channelInterface, exists := c.Get(ctxkey.SelectedChannel)
	if exists {
		if channel, ok := channelInterface.(*model.Channel); ok {
			// 如果是OpenAI适配器，将渠道配置注入到适配器中
			if adapt, ok := adaptor.(*Hub_openai.Adaptor); ok {
				adapt.ChannelConfig = channel.Config
			}
			if adapt, ok := adaptor.(*Custom_openai.Adaptor); ok {
				adapt.ChannelConfig = channel.Config
			}
		}
	}

	customConfig := &custom.CustomConfig{
		UserId:                     "angethub_u" + fmt.Sprintf("%d", user_id),
		ConversationId:             conversation.ChannelConversationID,
		ConversationExpirationTime: conversation.ChannelConversationExpirationTime,
		AIHubConversationId:        conversation.ConversationID,
	}

	// 深度回答强制开启思考，快速回答强制关闭思考。
	if messageStatus.ThinkingMode == model.ThinkingModeDeep {
		enableVal := true
		customConfig.EnableThinking = &enableVal
		logger.Debugf(ctx, "【思考策略】深度回答强制开启思考 eid=%d agent_id=%d thinking_mode=deep", agent.Eid, agent.AgentID)
	} else {
		disableVal := true
		customConfig.DisableThinking = &disableVal
		logger.Debugf(ctx, "【思考策略】快速回答强制关闭思考 eid=%d agent_id=%d thinking_mode=quick", agent.Eid, agent.AgentID)
	}
	err = service.SetCustomConfig(&adaptor, customConfig)
	if err != nil {
		return openai.ErrorWrapper(err, "convert_request_failed", http.StatusInternalServerError)
	}

	// 创建消息记录
	var messageID int64
	var errCreate error

	// 检查是否已经在Agent Loop中创建了主消息ID
	if agentMasterMsgID, exists := c.Get("agent_master_message_id"); exists {
		if id, ok := agentMasterMsgID.(int64); ok && id > 0 {
			messageID = id
			logger.Debugf(ctx, "Using existing agent master message ID: %d", messageID)
		}
	}

	if messageID == 0 {
		messageID, errCreate = CreateInitialMessage(c, agent, user_id, conversation.ConversationID, textRequest, meta, requestId, messageStatus)
		textRequest.Messages = filterInfoMessages(textRequest.Messages)
		if errCreate != nil {
			logger.Errorf(ctx, "createInitialMessage failed: %s", errCreate.Error())
			return openai.ErrorWrapper(errCreate, "create_message_failed", http.StatusInternalServerError)
		}
	} else {
		// 如果使用了已有的消息ID，我们需要过滤掉info消息，以免影响后续处理
		textRequest.Messages = filterInfoMessages(textRequest.Messages)
	}
	syncAgentRunForMessage(ctx, agent, conversation.ConversationID, messageID, requestId, "answer_generation")
	if messageStatus != nil && messageID > 0 {
		bindMessageIDAndFlushProcessSteps(ctx, agent.Eid, messageStatus, messageID)
	}

	// 自动添加快捷 Agent（仅已登录用户），记录用户消息
	if user_id > 0 {
		userMessage := getLastUserMessageText(textRequest.Messages)
		if userMessage != "" {
			if err := model.AddOrUpdateUserAgentShortcut(agent.Eid, user_id, agent.AgentID, userMessage); err != nil {
				logger.Warnf(ctx, "【快捷Agent】添加快捷失败: eid=%d user_id=%d agent_id=%d err=%v", agent.Eid, user_id, agent.AgentID, err)
			}
		}
	}

	// 获取请求体
	requestBody, err := getRequestBody(c, meta, textRequest, adaptor)
	if err != nil {
		settleDocumentQAUsageOnFailure(c, agent, user_id, startTime, ctx, meta, textRequest, ratio, modelRatio, groupRatio, customConfig, messageID, messageStatus)
		if emitAnswerGenerationStep {
			messageStatus.StepSender.SendEndStep(STEP_ANSWER_GENERATION, "生成失败", map[string]interface{}{
				"error": err.Error(),
			})
		}
		return openai.ErrorWrapper(err, "convert_request_failed", http.StatusInternalServerError)
	}
	requestBodySize := getReaderSize(requestBody)
	httpClientTimeout := relayHTTPClientTimeout(ctx)
	executionDeadlineRemaining := time.Duration(0)
	if deadline, hasDeadline := ctx.Deadline(); hasDeadline {
		executionDeadlineRemaining = time.Until(deadline)
	}
	turnValue, _ := c.Get("agent_loop_turn")
	turnCount, _ := turnValue.(int)
	skillValue, _ := c.Get("agent_loop_skill_name")
	skillName, _ := skillValue.(string)

	// 执行请求
	logger.Debugf(ctx, "【技能运行】开始LLM请求: turn=%d, skill=%s, model=%s, stream=%v, api_type=%d, channel_type=%d, request_bytes=%d, shared_http_timeout=%s, execution_deadline_remaining=%s",
		turnCount, skillName, meta.ActualModelName, meta.IsStream, meta.APIType, meta.ChannelType, requestBodySize, httpClientTimeout, executionDeadlineRemaining)
	doRequestStart := time.Now()
	resp, err := adaptor.DoRequest(c, meta, requestBody)
	if resp != nil {
		c.Set("relay_upstream_http_status", resp.StatusCode)
	}
	if err != nil {
		recordFailedNativeWebSearchUsage(c, ctx)
		failUpdateMessage(c, agent, messageID, startTime, meta, textRequest.Model, requestId, err.Error())
		settleDocumentQAUsageOnFailure(c, agent, user_id, startTime, ctx, meta, textRequest, ratio, modelRatio, groupRatio, customConfig, messageID, messageStatus)
		logger.Warnf(ctx, "【技能运行】LLM请求失败: turn=%d, skill=%s, model=%s, stream=%v, duration_ms=%d, err=%v",
			turnCount, skillName, meta.ActualModelName, meta.IsStream, time.Since(doRequestStart).Milliseconds(), err)
		logger.Errorf(ctx, "DoRequest failed: %s", err.Error())
		return openai.ErrorWrapper(err, "do_request_failed", http.StatusInternalServerError)
	}
	llmRequestDuration := time.Since(doRequestStart).Milliseconds()
	logger.Debugf(ctx, "【技能运行】完成LLM请求: turn=%d, skill=%s, model=%s, stream=%v, duration_ms=%d",
		turnCount, skillName, meta.ActualModelName, meta.IsStream, llmRequestDuration)
	if resp != nil {
		logger.Debugf(ctx, "【技能运行】LLM响应头: turn=%d, skill=%s, model=%s, stream=%v, status=%d, content_type=%s, transfer_encoding=%v, connection=%s",
			turnCount, skillName, meta.ActualModelName, meta.IsStream, resp.StatusCode, resp.Header.Get("Content-Type"), resp.TransferEncoding, resp.Header.Get("Connection"))
	} else {
		logger.Warnf(ctx, "【技能运行】LLM空响应: turn=%d, skill=%s, model=%s, stream=%v", turnCount, skillName, meta.ActualModelName, meta.IsStream)
	}

	// [FIX] 预读取响应体
	// 如果是非流式，DoResponse 会读取 resp.Body，导致后续 GetResponseContent 无法读取
	// 所以先读取并保存，每次使用前重置
	var responseBody []byte
	if !meta.IsStream && resp != nil && resp.Body != nil {
		responseBody, _ = io.ReadAll(resp.Body)
		resp.Body = io.NopCloser(bytes.NewBuffer(responseBody))
	}
	cacheUsage := chatdebug.ParseCacheUsage(responseBody)
	cacheUsagePayload := chatdebug.ExtractCacheUsagePayload(responseBody)
	var cacheUsageCapture *cacheUsageCaptureReader
	if meta.IsStream && resp != nil && resp.Body != nil {
		cacheUsageCapture = &cacheUsageCaptureReader{ReadCloser: resp.Body}
		resp.Body = cacheUsageCapture
	}

	// 检查错误
	if isErrorHappened(meta, resp) {
		recordFailedNativeWebSearchUsage(c, ctx)
		logger.SysErrorf("检测到错误响应 - StatusCode: %d, ContentType: %s, IsStream: %v, ChannelType: %d, ModelName: %s",
			resp.StatusCode, resp.Header.Get("Content-Type"), meta.IsStream, meta.ChannelType, meta.ActualModelName)

		// 确保错误处理时Body可用 (其实上面的预读取已经保证了，这里保持原逻辑也没问题，但为了稳健)
		if len(responseBody) > 0 {
			resp.Body = io.NopCloser(bytes.NewBuffer(responseBody))
		}

		errBodyBytes, _ := io.ReadAll(resp.Body)
		resp.Body = io.NopCloser(bytes.NewBuffer(errBodyBytes))
		logger.Errorf(ctx, "【技能运行】LLM错误响应摘要: turn=%d, skill=%s, model=%s, status=%d, response_bytes=%d",
			turnCount, skillName, meta.ActualModelName, resp.StatusCode, len(errBodyBytes))
		failUpdateMessage(c, agent, messageID, startTime, meta, textRequest.Model, requestId, string(errBodyBytes))
		settleDocumentQAUsageOnFailure(c, agent, user_id, startTime, ctx, meta, textRequest, ratio, modelRatio, groupRatio, customConfig, messageID, messageStatus)
		return controller.RelayErrorHandler(resp)
	}
	if !meta.IsStream {
		recordNonStreamRelayDiagnostic(c, responseBody)
	}

	// 发送首帧
	if meta.IsStream {
		if err := sendMessageIDFirstFrame(c, requestId, textRequest.Model, messageID); err != nil {
			logger.Warnf(ctx, "sendMessageIDFirstFrame failed: %s", err.Error())
		}
	}

	// 执行响应处理
	doResponseStart := time.Now()
	logger.Debugf(ctx, "【技能运行】开始处理LLM响应体: turn=%d, skill=%s, model=%s, stream=%v, status=%d",
		turnCount, skillName, meta.ActualModelName, meta.IsStream, resp.StatusCode)
	usage, respErr := adaptor.DoResponse(c, resp, meta)
	cacheResponseBytes := len(responseBody)
	cacheSSEDataLines := 0
	if cacheUsageCapture != nil {
		cacheUsage = cacheUsageCapture.Usage()
		cacheUsagePayload = cacheUsageCapture.UsagePayload()
		cacheResponseBytes, cacheSSEDataLines = cacheUsageCapture.ReadStats()
	}
	cacheStatus := "未解析到缓存统计"
	cacheHitTokens, cacheMissTokens := int64(0), int64(0)
	if cacheUsage != nil {
		cacheStatus = "已解析到缓存统计"
		cacheHitTokens, cacheMissTokens = cacheUsage.HitTokens, cacheUsage.MissTokens
	}
	if cacheUsagePayload == "" {
		cacheUsagePayload = "未捕获到 usage 对象"
	}
	logger.Infof(ctx, "【诊断-缓存统计】模型 %s（渠道类型%d）上游缓存统计解析：%s（流式=%t，响应类型=%s，响应字节=%d，SSE 数据块=%d，命中 Token=%d，未命中 Token=%d，上游 usage=%s）",
		meta.ActualModelName, meta.ChannelType, cacheStatus, meta.IsStream, resp.Header.Get("Content-Type"), cacheResponseBytes, cacheSSEDataLines, cacheHitTokens, cacheMissTokens, cacheUsagePayload)
	if documentUsage, ok := takeDocumentQAUsage(c); ok {
		if usage == nil {
			usage = &relay_model.Usage{}
		}
		usage.PromptTokens += documentUsage.PromptTokens
		usage.CompletionTokens += documentUsage.CompletionTokens
		usage.TotalTokens += documentUsage.TotalTokens
	}
	if nativeUsage, ok := takeNativeWebSearchUsage(c); ok {
		if usage == nil {
			usage = &relay_model.Usage{}
		}
		usage.PromptTokens += nativeUsage.PromptTokens
		usage.CompletionTokens += nativeUsage.CompletionTokens
		usage.TotalTokens += nativeUsage.TotalTokens
	}
	if usage != nil {
		c.Set(agentLLMUsageContextKey, *usage)
	}
	doResponseDuration := time.Since(doResponseStart).Milliseconds()
	logger.Debugf(ctx, "【技能运行】完成处理LLM响应体: turn=%d, skill=%s, model=%s, stream=%v, duration_ms=%d",
		turnCount, skillName, meta.ActualModelName, meta.IsStream, doResponseDuration)
	logger.SysLogf("usage: %+v", usage)
	llmParams := map[string]interface{}{
		"temperature": textRequest.Temperature,
		"top_p":       textRequest.TopP,
		"max_tokens":  textRequest.MaxTokens,
		"stream":      meta.IsStream,
	}
	recordLLMTrace := func(response string, err error) {
		if usage == nil {
			return
		}
		if c.GetBool(agenticRAGModeContextKey) && chatdebug.GetTrace(ctx) != nil {
			c.Set("agentic_model_evidence", agenticModelEvidence(textRequest.Messages, getRequestSourceRegistryIfPresent(c)))
		}
		chatdebug.RecordLLMWithCacheUsage(ctx, textRequest.Model, textRequest.Messages, response,
			int64(usage.PromptTokens), int64(usage.CompletionTokens), time.Since(startTime).Milliseconds(), err, cacheUsage, llmParams)
	}
	if respErr != nil {
		logger.Errorf(ctx, "respErr is not nil: %+v", respErr)
		recordLLMTrace("", fmt.Errorf("%s", respErr.Error.Message))
		if usage != nil {
			go postConsumeQuota(c, agent, user_id, startTime, ctx, usage, meta, textRequest, ratio, 0,
				modelRatio, groupRatio, systemPromptReset, "", "", customConfig, messageID, messageStatus)
		}
		return respErr
	}

	// [FIX] 重置 Body 供 GetResponseContent 使用
	if !meta.IsStream && resp != nil && len(responseBody) > 0 {
		resp.Body = io.NopCloser(bytes.NewBuffer(responseBody))
	}

	// Agent 循环会在一次用户请求内多次调用本函数，统计只在首个成功的
	// LLM 回合记录一次，避免 total_questions/quick_answers 被按内部轮次放大。
	if !c.GetBool(relayAgentLoopStatsContextKey) {
		recordRelayAnswerStatsOnce(c, agent, messageStatus)
	}

	// 流式请求在收取响应内容前先刷新 Writer，确保缓冲中的尾部 chunk 写入收集器 (R8 修复)
	if meta.IsStream {
		if flusher, ok := c.Writer.(http.Flusher); ok {
			flusher.Flush()
		}
	}
	responseContent, reasoningContent := GetResponseContent(c, meta.IsStream, resp)
	logger.Debugf(ctx, "【LLM收集响应】stage=relay_collected, request_id=%s, turn=%d, model=%s, stream=%v, content_chars=%d, content=%q",
		requestId, turnCount, meta.ActualModelName, meta.IsStream, len(responseContent), responseContent)
	recordLLMTrace(responseContent, nil)

	if emitAnswerGenerationStep {
		messageStatus.StepSender.SendEndStep(STEP_ANSWER_GENERATION, "回答生成完成", nil)
	}

	// ⭐ 统一处理引用分析步骤（使用 StepSender）
	// Agent Loop 内部轮次绝不能提前发送 ref_analysis（否则会在工具调用前误报“未引用检索来源”）；
	// Agent Loop 统一在最终答复完成后发送一次 ref_analysis。
	if originalChatRequest.EnableProcessSteps && textRequest.Stream && !isInternalAgentStreamTurn(c) {
		sendReferenceAnalysisStep(c, ctx, messageStatus, responseContent)
	}
	markDeferredStreamDone(c)

	customConfig = service.GetCustomConfig(&adaptor)

	// 后置配额处理
	go postConsumeQuota(c, agent, user_id, startTime, ctx, usage, meta,
		textRequest, ratio, preConsumedQuota, modelRatio, groupRatio,
		systemPromptReset, responseContent, reasoningContent, customConfig, messageID, messageStatus)

	if shouldFinalizeAgentRunAfterLLMResponse(c) {
		requestID := ""
		if messageStatus != nil {
			requestID = messageStatus.RequestId
		}
		if requestID == "" {
			requestID = helper.GetRequestID(ctx)
		}
		if conversation, convErr := GetSessionConversation(c); convErr == nil && conversation != nil {
			if agentForFinal, agentErr := GetSessionAgent(c); agentErr == nil && agentForFinal != nil {
				finalizeAgentRunForMessage(ctx, agentForFinal, conversation.ConversationID, messageID, requestID, model.AgentRunStatusCompleted, "", "")

				// 从本次消息中提取工具教训（异步执行，不阻塞主流程）
				// 注意：仅对支持 system 角色的渠道执行，因为记忆注入的前提是能注入 system prompt
				if supportsSystemRole(agentForFinal.ChannelType) {
					go func() {
						memSvc := service.NewAgentMemoryService()
						if err := memSvc.ExtractToolLessonsFromRun(context.Background(), agentForFinal.Eid, agentForFinal.AgentID, user_id, messageID); err != nil {
							logger.Warnf(ctx, "【记忆注入】提取工具教训失败: eid=%d, agent_id=%d, user_id=%d, message_id=%d, err=%v",
								agentForFinal.Eid, agentForFinal.AgentID, user_id, messageID, err)
						}
					}()

					// 重置空闲记忆压缩定时器，记录当前 messageID（异步执行，不阻塞主流程）
					go func() {
						service.DefaultIdleTrigger.Reset(agentForFinal.Eid, agentForFinal.AgentID, user_id, messageID)
					}()
				}
			}
		}
	}

	return nil
}

// shouldFinalizeAgentRunAfterLLMResponse is false for every turn owned by the
// agent loop. The name of the legacy context key predates non-streaming agent
// execution; it protects internal tool-planning turns in both response modes.
func shouldFinalizeAgentRunAfterLLMResponse(c *gin.Context) bool {
	return c == nil || !c.GetBool("agent_internal_stream_turn")
}

func supportsSystemRole(channelType int) bool {
	switch channelType {
	case model.ChannelApiDify,
		model.ChannelApi53AI,
		model.ChannelApiBailian,
		model.ChannelApiAppBuilder,
		model.ChannelApiYuanqi:
		return false
	default:
		return true
	}
}

func shouldEmitAnswerGenerationStep(c *gin.Context) bool {
	return !isInternalAgentStreamTurn(c)
}

func isErrorHappened(meta *meta.Meta, resp *http.Response) bool {
	if resp == nil {
		if meta.ChannelType == channeltype.AwsClaude {
			return false
		}
		return true
	}
	if resp.StatusCode != http.StatusOK &&
		// replicate return 201 to create a task
		resp.StatusCode != http.StatusCreated {
		return true
	}
	if meta.ChannelType == channeltype.DeepL {
		// skip stream check for deepl
		return false
	}

	// Coze 工作流特殊处理：工作流不支持流式响应，总是返回 JSON
	if meta.ChannelType == channeltype.Coze && strings.HasPrefix(meta.ActualModelName, "workflow-") {
		// 对于 Coze 工作流，即使设置了 stream=true，也会返回 JSON 格式，这是正常的
		return false
	}

	if meta.IsStream && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") &&
		// Even if stream mode is enabled, replicate will first return a task info in JSON format,
		// requiring the client to request the stream endpoint in the task info
		meta.ChannelType != channeltype.Replicate {
		return true
	}
	return false
}

func addAgentPrompt(ctx context.Context, textRequest *relay_model.GeneralOpenAIRequest, agentPrompt string, channelType int) bool {
	if agentPrompt == "" {
		return false
	}

	if channelType == channeltype.OpenAI && strings.Contains(strings.ToLower(textRequest.Model), "o1") {
		textRequest.Messages = append([]relay_model.Message{{
			Role:    "user",
			Content: agentPrompt,
		}}, textRequest.Messages...)
		logger.Infof(ctx, "add agent prompt for o1 model")
		return true
	}

	if len(textRequest.Messages) > 0 && textRequest.Messages[0].Role == role.System {
		textRequest.Messages[0].Content = fmt.Sprintf("%s\n%s", agentPrompt, textRequest.Messages[0].Content)
		logger.Infof(ctx, "append agent system prompt")
	} else {
		textRequest.Messages = append([]relay_model.Message{{
			Role:    role.System,
			Content: agentPrompt,
		}}, textRequest.Messages...)
		logger.Infof(ctx, "add agent system prompt")
	}
	return true
}

func updateDifyConversationStats(ctx context.Context, eid, userID, conversationID int64, quotaDelta int64, totalTokens int, lastMessage string) error {
	updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	return model.DB.WithContext(updateCtx).Model(&model.Conversation{}).
		Where("eid = ? AND user_id = ? AND conversation_id = ?", eid, userID, conversationID).
		Updates(map[string]interface{}{
			"quota":        gorm.Expr("COALESCE(quota, 0) + ?", quotaDelta),
			"total_tokens": gorm.Expr("COALESCE(total_tokens, 0) + ?", totalTokens),
			"last_message": lastMessage,
		}).Error
}
func postConsumeQuota(c *gin.Context, agent *model.Agent, user_id int64, startTime time.Time,
	ctx context.Context, usage *relay_model.Usage, meta *meta.Meta, textRequest *relay_model.GeneralOpenAIRequest,
	ratio float64, preConsumedQuota int64, modelRatio float64,
	groupRatio float64, systemPromptReset bool, responseContent string,
	reasoningContent string, customConfig *custom.CustomConfig, messageID int64, messageStatus *MessageStatsInfo) {

	if usage == nil {
		logger.Error(ctx, "usage is nil, which is unexpected")
		return
	}

	// ... 计算 quota、tokens 等逻辑保持不变 ...
	var quota int64
	completionRatio := billing_ratio.GetCompletionRatio(textRequest.Model, meta.ChannelType)
	promptTokens := usage.PromptTokens
	completionTokens := usage.CompletionTokens
	quota = int64(math.Ceil((float64(promptTokens) + float64(completionTokens)*completionRatio) * ratio))
	if ratio != 0 && quota <= 0 {
		quota = 1
	}
	totalTokens := promptTokens + completionTokens
	if totalTokens == 0 {
		quota = 0
	}
	quotaDelta := quota - preConsumedQuota

	logContent := fmt.Sprintf("倍率：%.2f × %.2f × %.2f", modelRatio, groupRatio, completionRatio)

	// 获取前置保存的消息并更新
	message, err := model.GetMessageByID(agent.Eid, messageID)
	if err != nil {
		logger.Errorf(ctx, "GetMessageByID failed (eid=%d id=%d): %s", agent.Eid, messageID, err.Error())
		return
	}

	// 仅用于持久化字段：question/message 只保留最后一条 user 消息
	messageJSON, err := json.Marshal(prepareMessagesForStorage(textRequest.Messages))
	if err != nil {
		logger.Errorf(ctx, "marshal messages failed: %s", err.Error())
		messageJSON = []byte("[]")
	}

	// 检查是否为Agent Loop模式（需要累加配额和Tokens）
	isAgentLoop := false
	if agentMasterMsgID, exists := c.Get("agent_master_message_id"); exists {
		if id, ok := agentMasterMsgID.(int64); ok && id > 0 {
			isAgentLoop = true
		}
	}

	// 更新消息字段
	// 保护：不覆盖已有非空 answer（客户端断开后 GetResponseContent 可能返回空）
	// Phase 2E P1-3: 在 Agent Loop 模式下，若 runAgentLoop 已完成终态持久化，
	// 异步迟到的前期轮次配额处理绝不可覆盖终态回答！
	if isAgentLoop && c != nil && c.GetBool("agent_loop_final_answer_persisted") {
		logger.Debugf(ctx, "【配额更新-竞态保护】终态回答已就绪，跳过中间轮次内容覆写: message_id=%d", messageID)
	} else if responseContent != "" || message.Answer == "" {
		message.Answer = responseContent
	}
	if reasoningContent != "" || message.ReasoningContent == "" {
		message.ReasoningContent = reasoningContent
	}
	message.ModelName = textRequest.Model

	if isAgentLoop {
		// Agent模式下累加配额和Tokens
		message.Quota += int(quotaDelta)
		message.PromptTokens += promptTokens
		message.CompletionTokens += completionTokens
		message.TotalTokens += totalTokens
	} else {
		// 普通模式下覆盖
		message.Quota = int(quotaDelta)
		message.PromptTokens = promptTokens
		message.CompletionTokens = completionTokens
		message.TotalTokens = totalTokens
	}

	message.ChannelId = int(meta.ChannelId)
	if message.RequestId == "" {
		message.RequestId = helper.GetRequestID(ctx)
	}
	message.ElapsedTime = helper.CalcElapsedTime(startTime)
	message.IsStream = meta.IsStream
	message.QuotaContent = logContent

	// 保存消息状态
	if messageStatus != nil {
		message.ResponseStatus = messageStatus.ResponseStatus
		message.ThinkingMode = messageStatus.ThinkingMode
		message.KnowledgeScope = messageStatus.KnowledgeScope
		message.KnowledgeType = messageStatus.KnowledgeType
		message.DocumentType = messageStatus.DocumentType
		message.DocumentID = messageStatus.DocumentID
		if message.DocumentType == model.DocumentTypeWiki && message.DocumentID == 0 {
			if rawSources, ok := c.Get("rag_sources"); ok {
				if sources, ok := rawSources.([]rag.SourceReference); ok {
					message.DocumentID = firstWikiPageID(sources)
				}
			}
		}
		message.OriginalQuestion = messageStatus.OriginalQuestion
		message.RewrittenQuestion = messageStatus.RewrittenQuestion

		// 设置文件ID（优先使用message_file_id）
		if messageStatus.MessageFileID > 0 {
			message.FileID = messageStatus.MessageFileID
		} else if messageStatus.SaveFileID > 0 {
			message.FileID = messageStatus.SaveFileID
		}
	}

	// ⭐ 统一保存 RAG 统计数据（替换原有的复杂逻辑）
	if err := SaveRAGStats(ctx, c, message, responseContent, agent.Eid); err != nil {
		logger.Warnf(ctx, "保存 RAG 统计数据失败: %v", err)
		// 不阻断主流程
	}
	responseContent = message.Answer
	// 更新消息到数据库
	if err := model.UpdateMessage(message); err != nil {
		logger.Errorf(ctx, "UpdateMessage failed: %s", err.Error())
		return
	}

	// 更新快捷 Agent 的最后消息为 agent 回答（仅已登录用户）
	if user_id > 0 {
		if err := model.AddOrUpdateUserAgentShortcut(agent.Eid, user_id, agent.AgentID, responseContent); err != nil {
			logger.Errorf(ctx, "【快捷Agent】更新最后消息失败: eid=%d user_id=%d agent_id=%d err=%v", agent.Eid, user_id, agent.AgentID, err)
		}
	}

	// 更新会话信息
	conversationId := message.ConversationID
	if conversationId != 0 {
		conversation, err := model.GetConversationByIdAndUserId(agent.Eid, conversationId, user_id)
		if err != nil {
			logger.Errorf(ctx, "get conversation by id and user id failed: %s", err.Error())
		} else {
			lastMessage, _ := json.Marshal(map[string]string{
				"question": string(messageJSON),
				"answer":   responseContent,
			})

			conversation.Quota += int(quotaDelta)
			conversation.TotalTokens += totalTokens
			conversation.LastMessage = string(lastMessage)
			if customConfig != nil && agent.ChannelType != model.ChannelApiDify {
				conversation.ChannelConversationID = customConfig.ConversationId
				if customConfig.ConversationExpirationTime != 0 {
					conversation.ChannelConversationExpirationTime = customConfig.ConversationExpirationTime
				}
			}

			var updateErr error
			if agent.ChannelType == model.ChannelApiDify {
				updateErr = updateDifyConversationStats(ctx, agent.Eid, user_id, conversationId,
					quotaDelta, totalTokens, conversation.LastMessage)
			} else {
				updateErr = model.UpdateConversation(conversation)
			}
			if updateErr != nil {
				logger.Errorf(ctx, "UpdateConversation failed: %s", updateErr.Error())
			}
		}

	}
	if !isAgentLoop {
		finalizeAgentRunForMessage(ctx, agent, message.ConversationID, message.ID, message.RequestId, model.AgentRunStatusCompleted, "", "")
		// 普通问答在答案已落库后更新会话摘要，避免异步保存竞态导致摘要漏掉当前轮。
		if message.ResponseStatus == 1 && message.Answer != "" && message.ConversationID > 0 &&
			supportsSystemRole(agent.ChannelType) && service.ShouldMaintainConversationSummary(agent) {
			service.TriggerConversationSummaryAsync(ctx, agent.Eid, message.ConversationID, user_id, agent.AgentID)
		}
	}

	go func() {
		if err := model.IncrementField(agent.Eid, agent.AgentID, "total_tokens", int64(totalTokens)); err != nil {
			logger.Errorf(ctx, "增加token消耗统计失败: %s", err.Error())
		}
	}()
	go func() {
		if err := model.IncrementField(agent.Eid, agent.AgentID, "total_duration_ms", message.ElapsedTime); err != nil {
			logger.Errorf(ctx, "增加耗时统计失败: %s", err.Error())
		}
	}()
}

// buildRelaySummarizeFn 构建一个可用的 LLM 摘要函数，用于 relay 层的对话压缩
func buildRelaySummarizeFn() func(context.Context, *model.Channel, string, []relay_model.Message) (string, error) {
	return func(ctx context.Context, channel *model.Channel, modelName string, messages []relay_model.Message) (string, error) {
		contentGen := rag.NewContentGeneratorService(model.DB)
		prompt := tokenlimit.BuildCompactPrompt(messages)
		req := &relay_model.GeneralOpenAIRequest{
			Model:     modelName,
			Messages:  []relay_model.Message{{Role: "user", Content: prompt}},
			MaxTokens: tokenlimit.DynamicSummaryMax(tokenlimit.EstimateTokens(messages)),
		}
		resp, err, _ := contentGen.TestChannel(ctx, channel, req)
		if err != nil {
			return "", err
		}
		return resp, nil
	}
}

func preConsumeQuota(ctx context.Context, textRequest *relay_model.GeneralOpenAIRequest, promptTokens int, ratio float64, meta *meta.Meta) (int64, *relay_model.ErrorWithStatusCode) {
	preConsumedQuota := getPreConsumedQuota(textRequest, promptTokens, ratio)
	return preConsumedQuota, nil
}

func getPreConsumedQuota(textRequest *relay_model.GeneralOpenAIRequest, promptTokens int, ratio float64) int64 {
	preConsumedTokens := config.PreConsumedQuota + int64(promptTokens)
	if textRequest.MaxTokens != 0 {
		preConsumedTokens += int64(textRequest.MaxTokens)
	}
	return int64(float64(preConsumedTokens) * ratio)
}

// failUpdateMessage: 在错误路径下更新前置创建的消息为失败记录
func failUpdateMessage(c *gin.Context, agent *model.Agent, messageID int64, startTime time.Time, meta *meta.Meta, modelName, requestId, errText string) {
	ctx := c.Request.Context()
	msg, err := model.GetMessageByID(agent.Eid, messageID)
	if err != nil {
		logger.Errorf(ctx, "failUpdateMessage GetMessageByID failed (eid=%d id=%d): %s", agent.Eid, messageID, err.Error())
		return
	}
	// 将错误文本写入 Answer，tokens/Quota 置零
	msg.Answer = errText
	msg.ReasoningContent = ""
	msg.ModelName = modelName
	msg.Quota = 0
	msg.PromptTokens = 0
	msg.CompletionTokens = 0
	msg.TotalTokens = 0
	msg.ChannelId = int(meta.ChannelId)
	if msg.RequestId == "" {
		msg.RequestId = requestId
	}
	msg.ElapsedTime = helper.CalcElapsedTime(startTime)
	msg.IsStream = meta.IsStream
	// 可选：标注倍率文本为空
	msg.QuotaContent = ""

	if err := model.UpdateMessage(msg); err != nil {
		logger.Errorf(ctx, "failUpdateMessage UpdateMessage failed: %s", err.Error())
	}

	finalizeAgentRunForMessage(ctx, agent, msg.ConversationID, msg.ID, msg.RequestId, model.AgentRunStatusFailed, "", errText)
}

func GetByContext(c *gin.Context) *relay_meta.Meta {
	meta := relay_meta.Meta{
		Mode:            relaymode.GetByPath(c.Request.URL.Path),
		ChannelType:     c.GetInt(ctxkey.Channel),
		ChannelId:       c.GetInt(ctxkey.ChannelId),
		TokenId:         c.GetInt(ctxkey.TokenId),
		TokenName:       c.GetString(ctxkey.TokenName),
		UserId:          c.GetInt(ctxkey.Id),
		Group:           c.GetString(ctxkey.Group),
		ModelMapping:    c.GetStringMapString(ctxkey.ModelMapping),
		OriginModelName: c.GetString(ctxkey.RequestModel),
		BaseURL:         c.GetString(ctxkey.BaseURL),
		APIKey:          strings.TrimPrefix(c.Request.Header.Get("Authorization"), "Bearer "),
		RequestURLPath:  c.Request.URL.String(),
		SystemPrompt:    c.GetString(ctxkey.SystemPrompt),
	}
	cfg, ok := c.Get(ctxkey.Config)
	if ok {
		meta.Config = cfg.(oneapi_model.ChannelConfig)
	}
	if meta.BaseURL == "" {
		if meta.ChannelType >= 0 && meta.ChannelType < len(channeltype.ChannelBaseURLs) && channeltype.ChannelBaseURLs[meta.ChannelType] != "" {
			meta.BaseURL = channeltype.ChannelBaseURLs[meta.ChannelType]
		} else if meta.ChannelType == model.ChannelApiTypeGlmCodingPlan {
			meta.BaseURL = model.GlmCodingPlanDefaultBaseURL
		} else if meta.ChannelType == model.ChannelApiTypeTencentTokenHub {
			meta.BaseURL = model.TencentTokenHubDefaultBaseURL
		}
	}
	meta.APIType = model.GetApiType(meta.ChannelType)
	return &meta
}

// getLastUserMessage 获取消息列表中的最后一条用户消息
func getLastUserMessage(messages []relay_model.Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			content, _ := messages[i].Content.(string)
			// 尝试解析可能的JSON格式内容
			var contentData []map[string]interface{}
			if err := json.Unmarshal([]byte(content), &contentData); err == nil && len(contentData) > 0 {
				// 如果是JSON数组格式，提取text类型的内容
				for _, item := range contentData {
					if itemType, ok := item["type"].(string); ok && itemType == "text" {
						if itemContent, ok := item["content"].(string); ok {
							return itemContent
						}
					}
				}
			}
			return content
		}
	}
	return ""
}

var skillRunEnvReservedKeys = map[string]struct{}{
	"SKILL_RUN_ID":             {},
	"SKILL_RUN_CWD":            {},
	"SANDBOX_MODE":             {},
	"SANDBOX_SCOPE":            {},
	"SANDBOX_WORKSPACE_ACCESS": {},
}

func isSkillRunReservedEnvKey(key string) bool {
	_, ok := skillRunEnvReservedKeys[key]
	return ok
}

func injectSkillEnvVarsToRunScope(ctx context.Context, skillName string, scopeEnv map[string]string, skillEnvVars map[string]string) []string {
	if len(scopeEnv) == 0 || len(skillEnvVars) == 0 {
		return nil
	}
	// 限制环境变量数量（防止滥用）
	const maxEnvVars = model.MaxEnvVarCount
	keys := make([]string, 0, len(skillEnvVars))
	count := 0
	for k, v := range skillEnvVars {
		if isSkillRunReservedEnvKey(k) {
			logger.Debugf(ctx, "【技能运行】跳过保留环境变量: skill=%s, key=%s", skillName, k)
			continue
		}
		if count >= maxEnvVars {
			logger.Warnf(ctx, "【技能运行】环境变量数量超限: skill=%s, limit=%d", skillName, maxEnvVars)
			break
		}
		scopeEnv[k] = v
		keys = append(keys, k)
		count++
	}
	return keys
}

// loadSkillEnvVars loads environment variables for a skill from the database
// loadSkillEnvVars 从数据库加载技能环境变量
// 根据技能路径提取技能名称，然后从数据库获取对应的有效环境变量配置
func loadSkillEnvVars(ctx context.Context, skillPath string, eid, userID int64) map[string]string {
	// 从路径中提取技能名称
	// 路径格式: data/skills/tenants/{eid}/{skillName} 或 data/skills/global/{skillName}
	skillName := filepath.Base(skillPath)
	if skillName == "" || skillName == "." {
		logger.Debugf(ctx, "【技能运行】无法从路径提取技能名称: path=%s", skillPath)
		return nil
	}

	// 根据技能名称和租户ID查找技能库记录
	skillLib, err := model.GetSkillLibraryByNameAndEID(eid, skillName)
	if err != nil {
		logger.Warnf(ctx, "【技能运行】获取技能库失败: skill=%s, eid=%d, err=%v", skillName, eid, err)
		return nil
	}
	if skillLib == nil {
		logger.Debugf(ctx, "【技能运行】技能未导入数据库: skill=%s, eid=%d", skillName, eid)
		return nil
	}

	// 从 skill_env_vars / skill_user_env_vars 表获取有效环境变量配置（带缓存）
	envVars, err := service.GetEffectiveSkillEnvVarsMapCached(skillLib.Eid, userID, skillLib.ID)
	if err != nil {
		logger.Warnf(ctx, "【技能运行】获取技能有效环境变量失败: skill=%s, skillID=%d, userID=%d, err=%v", skillName, skillLib.ID, userID, err)
		return nil
	}

	return envVars
}

// truncateForLog 截断长字符串用于日志输出
func truncateForLog(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "...(truncated)"
}
