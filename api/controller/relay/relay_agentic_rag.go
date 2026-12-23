package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/utils/env"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/rag"
	"github.com/53AI/53AIHub/service/tools"
	"github.com/gin-gonic/gin"
	relay_model "github.com/songquanpeng/one-api/relay/model"
)

type ragExecutionTrack string

const (
	ragTrackFast           ragExecutionTrack = "fast"
	ragTrackAgentic        ragExecutionTrack = "agentic"
	ragTrackBatchMapReduce ragExecutionTrack = "batch_map_reduce"

	agenticRAGModeContextKey             = "agentic_rag_mode"
	agenticRAGOptionalModeContextKey     = "agentic_rag_optional_mode"
	agenticRAGRuntimeContextKey          = "agentic_rag_knowledge_runtime"
	agenticRAGFallbackToFastContextKey   = "agentic_rag_fallback_to_fast"
	agenticRAGFallbackReasonContextKey   = "agentic_rag_fallback_reason"
	agenticRAGAttachmentTypesContextKey  = "agentic_rag_attachment_types"
	agenticRAGMaxSearchTurnsDefault      = 4
	agenticRAGMaxParallelReadOnlyWorkers = 4
)

func getRequestSourceRegistryIfPresent(c *gin.Context) *RequestSourceRegistry {
	if c == nil {
		return nil
	}
	if existing, ok := c.Get(requestSourceRegistryGinKey); ok {
		if reg, ok := existing.(*RequestSourceRegistry); ok {
			return reg
		}
	}
	return nil
}

// hasAgenticAnswerOutputStarted 判断是否已经向客户端输出正式回答正文。
// 与 hasStreamResponseStarted 不同：前置 message_id 首帧和 process.step 进度事件已写入 c.Writer，
// 不应阻止首轮工具/视觉协议不兼容时的透明降级回退。
func hasAgenticAnswerOutputStarted(c *gin.Context, deltaCollector *LLMDeltaCollector) bool {
	if deltaCollector != nil && (deltaCollector.IsPassthrough() || deltaCollector.HasUpstreamEvents()) {
		return true
	}
	if c == nil {
		return false
	}
	if doneAny, exists := c.Get("stream_response_done"); exists {
		if done, ok := doneAny.(bool); ok && done {
			return true
		}
	}
	content, _ := getCollectedStreamResponseContent(c)
	return strings.TrimSpace(content) != ""
}

// stripImagePartsFromLastUserMessage 在主渠道明确拒绝图片输入并回退快轨前，
// 移除最后一条用户消息中的图片 part（保留文本），避免回退后再次触发上游 400。
func stripImagePartsFromLastUserMessage(messages []relay_model.Message) []relay_model.Message {
	if len(messages) == 0 {
		return messages
	}
	cloned := append([]relay_model.Message(nil), messages...)
	for i := len(cloned) - 1; i >= 0; i-- {
		if cloned[i].Role != "user" {
			continue
		}
		parts, structured := parseMessageContentParts(cloned[i].Content)
		if !structured {
			return cloned
		}
		var textParts []string
		for _, item := range parts {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if t, ok := messageAttachmentType(part["type"]); ok && (t == "image" || t == "image_url" || t == "input_image") {
				continue
			}
			if field, _, ok := textPartField(part); ok {
				if text, ok := part[field].(string); ok && strings.TrimSpace(text) != "" {
					textParts = append(textParts, strings.TrimSpace(text))
				}
			}
		}
		joined := strings.Join(textParts, "\n")
		if joined == "" {
			joined = "请结合图片解析内容回答"
		}
		cloned[i].Content = joined
		break
	}
	return cloned
}

// evaluateAgenticOutOfRangeAction 在深度轨未检索到任何可核验来源时，统一复用企业超纲回复策略。
// 返回 action: "fixed" | "continue" | ""。
func evaluateAgenticOutOfRangeAction(agent *model.Agent, messageStatus *MessageStatsInfo, attachmentTypes []string, sourceCount int) (string, string) {
	if sourceCount > 0 || agent == nil || !shouldApplyOutOfRangeReply(attachmentTypes) {
		return "", ""
	}
	enhancedRetrieval := messageStatus != nil && messageStatus.RouterResult != nil &&
		messageStatus.RouterResult.IntentClassificationResult != nil &&
		messageStatus.RouterResult.IntentClassificationResult.EnhancedRetrieval
	if enhancedRetrieval {
		return "fixed", "本次未找到可核验证据。"
	}
	outOfRangeConfig, _ := agent.GetOutOfRangeReplyConfig()
	if outOfRangeConfig != nil && outOfRangeConfig.Enable {
		if outOfRangeConfig.Mode == "continue" {
			return "continue", outOfRangeConfig.Prompt
		}
		if strings.TrimSpace(outOfRangeConfig.Reply) != "" {
			return "fixed", outOfRangeConfig.Reply
		}
	}
	return "", ""
}

func envFeatureEnabledForEID(enabledEnv, eidsEnv string, eid int64) bool {
	if eid <= 0 || !strings.EqualFold(strings.TrimSpace(os.Getenv(enabledEnv)), "true") {
		return false
	}
	allowlist := strings.TrimSpace(os.Getenv(eidsEnv))
	if allowlist == "" {
		return false
	}
	if strings.EqualFold(allowlist, "all") {
		return true
	}
	for _, part := range strings.Split(allowlist, ",") {
		parsed, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err == nil && parsed == eid {
			return true
		}
	}
	return false
}

// agenticRAGEnabled 判断是否开启 Track 2（边思考边检索深度轨）。
func agenticRAGEnabled(eid int64) bool {
	return eid > 0 && env.Bool("AGENTIC_RAG_ENABLED", true)
}

// agenticRAGMaxSearchTurns 返回单次 Agentic RAG 允许的最大检索轮次（默认 4，范围 1-10）。
func agenticRAGMaxSearchTurns() int {
	raw := strings.TrimSpace(os.Getenv("AGENTIC_RAG_MAX_SEARCH_TURNS"))
	if raw == "" {
		return agenticRAGMaxSearchTurnsDefault
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 0 {
		return agenticRAGMaxSearchTurnsDefault
	}
	if parsed > 10 {
		return 10
	}
	return parsed
}

// effectiveAgenticSearchTurns 计算 Agentic RAG 生效的最大检索轮次：
// 当全局 maxTurns > 1 时，强制至少预留最后 1 轮给无工具最终答复，防止检索占满全部轮次后触发硬停止。
func effectiveAgenticSearchTurns(configuredSearchTurns, maxTurns int) int {
	if configuredSearchTurns <= 0 {
		return 0
	}
	if maxTurns > 1 && configuredSearchTurns >= maxTurns {
		return maxTurns - 1
	}
	return configuredSearchTurns
}

// resolveNextAgentStreamPhase 统一计算下一轮流式阶段：
// 一旦进入 finalAnswerOnly（达到检索轮次上限 / CompletionPolicy 收尾 / 保留最后终答轮次），
// 任何工具重试或重复结果提示均不得将相位回退为 planning（否则工具不会剥离导致空转耗尽 maxTurns）。
func resolveNextAgentStreamPhase(
	turnOutcome agentToolTurnOutcome,
	isAgenticRAGMode bool,
	finalAnswerOnly bool,
	hasOutputFiles bool,
	hasRetryHint bool,
) string {
	if finalAnswerOnly {
		return agentStreamPhaseAnswering
	}
	phase := turnOutcome.NextStreamPhase()
	if isAgenticRAGMode {
		phase = agentStreamPhasePlanning
	}
	if hasOutputFiles {
		phase = agentStreamPhaseAnswering
	} else if hasRetryHint {
		phase = agentStreamPhasePlanning
	}
	return phase
}

// isScopedMultiDocAggregationQuery 判断用户是否在显式勾选文件夹或多文件范围后，
// 提出了跨文档汇总、按时间线提取或全量梳理类问题，自动升级进入 Agentic 深度轨。
func isScopedMultiDocAggregationQuery(chatRequest *ChatRequest, messageStatus *MessageStatsInfo, sourcePlan ragSourcePlan) bool {
	if chatRequest == nil {
		return false
	}
	if !sourcePlan.HasDirectories && len(chatRequest.FileIDs) <= 1 {
		return false
	}
	query := ""
	if messageStatus != nil {
		query = strings.TrimSpace(messageStatus.OriginalQuestion)
		if query == "" {
			query = strings.TrimSpace(messageStatus.RewrittenQuestion)
		}
	}
	if query == "" {
		query = strings.TrimSpace(getLastUserMessageText(chatRequest.Messages))
	}
	if query == "" {
		return false
	}
	lower := strings.ToLower(query)
	for _, kw := range []string{
		"按时间", "按照时间", "按日期", "时间线", "时间顺序",
		"历次", "每次", "所有", "全部", "汇总", "梳理",
		"提取总结", "整理总结", "归纳总结", "逐一", "逐份",
		"对比", "统计", "清单", "有哪些", "分别",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	// 兼容“按照例会时间”、“按会议时间”、“按发布时间”等中间带修饰词的时间排序表达
	if (strings.Contains(lower, "按") || strings.Contains(lower, "按照")) &&
		(strings.Contains(lower, "时间") || strings.Contains(lower, "日期") || strings.Contains(lower, "顺序")) {
		return true
	}
	return false
}

// selectRAGExecutionTrack 在不破坏存量链路的前提下，结合功能开关、模型能力、知识范围和提问特征选择执行轨。
func selectRAGExecutionTrack(
	eid int64,
	agent *model.Agent,
	chatRequest *ChatRequest,
	messageStatus *MessageStatsInfo,
	caps rag.ModelCapabilities,
	sourcePlan ragSourcePlan,
	hasImageAttachments bool,
) ragExecutionTrack {
	if !agenticRAGEnabled(eid) || agent == nil || chatRequest == nil {
		return ragTrackFast
	}
	if !agentSupportsKnowledgeRAG(agent) {
		return ragTrackFast
	}
	if !caps.SupportsToolCalls {
		return ragTrackFast
	}
	// 单文档/单 Wiki 沿用既有全文直读与 MapReduce 摘要链路，确保零回归。
	if sourcePlan.SoloFile || sourcePlan.SoloWiki {
		return ragTrackFast
	}
	if !sourcePlan.KnowledgeBase && !sourcePlan.WikiSearch {
		return ragTrackFast
	}

	if messageStatus != nil && messageStatus.ThinkingMode == model.ThinkingModeDeep {
		return ragTrackAgentic
	}
	if messageStatus != nil && messageStatus.RouterResult != nil && messageStatus.RouterResult.IntentClassificationResult != nil {
		intent := messageStatus.RouterResult.IntentClassificationResult
		if intent.Intent == "COMPLEX_AGENT" || intent.EnhancedRetrieval || intent.MultiDocAggregation {
			return ragTrackAgentic
		}
	}
	if isScopedMultiDocAggregationQuery(chatRequest, messageStatus, sourcePlan) {
		return ragTrackAgentic
	}
	if hasImageAttachments && caps.SupportsVision && multimodalEarlyFusionEnabled(eid) {
		return ragTrackAgentic
	}
	return ragTrackFast
}

// injectKnowledgeToolsForAgenticRAG 按当前请求已授权的知识范围注入对应只读知识工具，返回本次新增的工具名列表（便于回退清理）。
func injectKnowledgeToolsForAgenticRAG(chatRequest *ChatRequest, sourcePlan ragSourcePlan) []string {
	if chatRequest == nil {
		return nil
	}
	existing := make(map[string]struct{}, len(chatRequest.Tools))
	for _, t := range chatRequest.Tools {
		existing[strings.TrimSpace(t.Function.Name)] = struct{}{}
	}
	var desired []string
	if sourcePlan.KnowledgeBase {
		desired = append(desired, "search_knowledge_base", "read_document_section", "list_knowledge_files", "batch_extract_documents")
	}
	if sourcePlan.WikiSearch {
		desired = append(desired, "search_wiki")
	}
	var added []string
	for _, name := range desired {
		if _, ok := existing[name]; ok {
			continue
		}
		def, err := tools.GetToolDefinition(name)
		if err != nil || def == nil {
			continue
		}
		chatRequest.Tools = append(chatRequest.Tools, relay_model.Tool{
			Type: def.Type,
			Function: relay_model.Function{
				Name:        def.Function.Name,
				Description: def.Function.Description,
				Parameters:  def.Function.Parameters,
			},
		})
		existing[name] = struct{}{}
		added = append(added, name)
	}
	return added
}

func removeToolsByName(toolList []relay_model.Tool, names []string) []relay_model.Tool {
	if len(toolList) == 0 || len(names) == 0 {
		return toolList
	}
	drop := make(map[string]struct{}, len(names))
	for _, n := range names {
		drop[strings.TrimSpace(n)] = struct{}{}
	}
	out := make([]relay_model.Tool, 0, len(toolList))
	for _, t := range toolList {
		if _, remove := drop[strings.TrimSpace(t.Function.Name)]; remove {
			continue
		}
		out = append(out, t)
	}
	return out
}

func buildAgenticRAGSystemPrompt(maxSearchTurns int, hasImage bool) string {
	var b strings.Builder
	b.WriteString("你是企业知识库深度研究与问答助手。你可以边思考边自主调用知识库检索工具，最多进行 ")
	b.WriteString(strconv.Itoa(maxSearchTurns))
	b.WriteString(" 轮检索：\n")
	b.WriteString("1. 需要查证企业资料、标准条款、数据或对比多份文档时，主动调用 search_knowledge_base / search_wiki / list_knowledge_files；涉及多个子问题或对比维度时，可在同一轮并行检索，各查询须保留影响其适用范围的共同限定条件。当问题涉及最新年份、历次文档或已选文件夹全量梳理时，优先先调用 list_knowledge_files（keyword 可留空以浏览范围内全部文件）定位确切目标 file_id；定位到具体文档后，推荐直接在 search_knowledge_base 中传入 file_ids 限定精准检索，或在涉及 3 篇及以上目标文档需逐份抽取专题信息时一次性调用 batch_extract_documents 并发抽取，减少冗余轮次与无关年份干扰。\n")
	b.WriteString("2. 如果检索片段被截断、表格不完整或需要核对条款上下文，请使用 read_document_section 精读对应文档的相邻段落（keyword 尽量简短精准，如核心章节名或实体词）。\n")
	b.WriteString("3. 调用工具时直接发起 tool_calls，不要在正文 content 中输出过渡语或检索计划（如“我先检索...”、“已获取...继续精读...”）；只有在证据收集完毕、准备向用户作答时，才输出正式回答正文。\n")
	if hasImage {
		b.WriteString("4. 用户消息包含图片/截图：请先仔细阅读图片中的题干、标准号、型号、表格或报错信息，再提取精准检索词调用知识库工具查证，切勿跳过检索直接凭记忆作答。\n")
	}
	b.WriteString("5. 严禁编造或推测不存在的引用编号；回答中的事实论据必须标注工具返回的 [Source:x-y] 编号。" + rag.EvidenceScopeInstruction + "\n")
	return b.String()
}

// buildWorkAIOnDemandRAGSystemPrompt 用于小助理（WorkAI）未手动 @ 指定知识库时的按需检索模式：
// 权限上开放用户有权限的企业知识库，但流程上完全按需——不需要企业资料的任务直接回答，不强行触发检索。
func buildWorkAIOnDemandRAGSystemPrompt(maxSearchTurns int, hasImage bool) string {
	var b strings.Builder
	b.WriteString("你是企业工作AI小助理，同时拥有企业知识库只读检索工具（list_knowledge_files / search_knowledge_base / read_document_section / batch_extract_documents / search_wiki，最多 ")
	b.WriteString(strconv.Itoa(maxSearchTurns))
	b.WriteString(" 轮检索）。请严格遵循按需检索原则：\n")
	b.WriteString("1. 【按需判断】如果用户问题属于通用写作、翻译、润色、编程、常识解答或已提供全部所需材料，无需调用知识库工具，直接给出高质量回答；只有当任务涉及企业内部文档、报告、制度、项目记录或需要从知识库查找依据时，才主动调用知识库工具检索。\n")
	b.WriteString("2. 【高效精准检索】当需要查企业资料时，优先用 list_knowledge_files 定位目标文档 file_id，再通过 search_knowledge_base(file_ids=[...]) 定向检索，或在涉及 3 篇及以上文档专题整理时使用 batch_extract_documents 并发抽取。\n")
	b.WriteString("3. 【禁止过渡语】调用工具时直接发起 tool_calls，不要在正文 content 中输出“我先查看...”等过渡语。\n")
	if hasImage {
		b.WriteString("4. 用户消息包含图片/截图：先识别图片内容，若需要对照企业知识库查证再调用检索工具。\n")
	}
	b.WriteString("5. 【诚实引用】引用企业知识库事实时，必须标注工具返回的 [Source:x-y] 编号；严禁编造不存在的编号。" + rag.EvidenceScopeInstruction + "\n")
	return b.String()
}

// buildWorkAISkillKnowledgePrompt 用于小助理（WorkAI）执行 Skill 时按需融合知识库检索能力。
func buildWorkAISkillKnowledgePrompt() string {
	return "### 企业知识库按需检索能力：\n" +
		"- 你当前同时具备企业知识库只读检索工具（list_knowledge_files / search_knowledge_base / read_document_section / batch_extract_documents / search_wiki），权限已自动限定在当前用户可读范围内。\n" +
		"- 请按需使用：只有当技能执行过程中确实需要获取企业内部文档、历史数据、报告或制度资料时，才先调用知识库工具查证，再结合沙盒/技能工具完成文档产出或操作；若凭当前输入和技能本身即可完成，无需检索知识库。\n" +
		"- 先用 list_knowledge_files 定位确切文档 file_id，再用 search_knowledge_base(file_ids=[...]) 或 batch_extract_documents(file_ids=[...]) 高效提取所需信息；正文引用企业资料时标注 [Source:x-y]。"
}

// buildWorkAIOnDemandKnowledgeRuntime 为小助理构造按需知识库检索运行时：
// 若用户已手动 @ 指定知识库/文件/空间，则严格限定在用户所选范围；
// 若用户未手动 @ 指定，则构建虚拟全库范围（KnowledgeBaseIDs=["all"]，不污染外层 chatRequest），
// 并在每次工具调用时执行逐文件用户只读权限校验。
func buildWorkAIOnDemandKnowledgeRuntime(
	c *gin.Context,
	ctx context.Context,
	agent *model.Agent,
	chatRequest *ChatRequest,
	messageStatus *MessageStatsInfo,
	registry *RequestSourceRegistry,
) (*relayKnowledgeToolRuntime, ragSourcePlan) {
	if agent == nil || chatRequest == nil {
		return nil, ragSourcePlan{}
	}
	kbReqCopy := *chatRequest
	plan := buildRAGSourcePlan(ctx, c, chatRequest, agent)
	if !plan.KnowledgeBase && !plan.SoloFile && !plan.SoloWiki {
		kbReqCopy.KnowledgeBaseIDs = []string{"all"}
		plan.KnowledgeBase = true
	} else if plan.SoloFile && len(chatRequest.FileIDs) > 0 {
		plan.KnowledgeBase = true
	}
	if !plan.WikiSearch && agent != nil {
		if wikiCfg, err := agent.GetWikiSearchConfig(); err == nil && wikiCfg != nil && wikiCfg.Enable {
			enabled := true
			if kbReqCopy.WikiSearchConfig == nil {
				kbReqCopy.WikiSearchConfig = &WikiSearchConfig{Enabled: &enabled}
			}
			plan.WikiSearch = true
		}
	}
	rt := newRelayKnowledgeToolRuntime(c, agent, &kbReqCopy, messageStatus, plan, registry)
	return rt, plan
}

// relayKnowledgeToolRuntime 将内置知识工具绑定到当前请求的租户、用户权限、硬检索范围与共享引用注册表。
type relayKnowledgeToolRuntime struct {
	c                *gin.Context
	agent            *model.Agent
	chatRequest      *ChatRequest
	messageStatus    *MessageStatsInfo
	sourcePlan       ragSourcePlan
	registry         *RequestSourceRegistry
	authorizedTarget *SearchTarget
	scopeErr         error
	userID           int64
	skipUserPerm     bool
	execChannel      *model.Channel
	execModel        string
	docExtractor     docMapReduceExtractorFunc
	stepMu           sync.Mutex
	roundSeq         int64
	graphSearchDone  int32
}

// SetExecutionTarget 绑定用于文档级 Map-Reduce 并发抽取的推理渠道与模型名。
func (r *relayKnowledgeToolRuntime) SetExecutionTarget(channel *model.Channel, modelName string) {
	if r == nil {
		return
	}
	r.execChannel = channel
	r.execModel = strings.TrimSpace(modelName)
}

func newRelayKnowledgeToolRuntime(
	c *gin.Context,
	agent *model.Agent,
	chatRequest *ChatRequest,
	messageStatus *MessageStatsInfo,
	sourcePlan ragSourcePlan,
	registry *RequestSourceRegistry,
) *relayKnowledgeToolRuntime {
	var userID int64
	if c != nil {
		userID = config.GetUserId(c)
	}
	rt := &relayKnowledgeToolRuntime{
		c:             c,
		agent:         agent,
		chatRequest:   chatRequest,
		messageStatus: messageStatus,
		sourcePlan:    sourcePlan,
		registry:      registry,
		userID:        userID,
		skipUserPerm:  shouldSkipKBUserPermission(c, agent),
	}
	if sourcePlan.KnowledgeBase && agent != nil && chatRequest != nil {
		rt.authorizedTarget, rt.scopeErr = resolveSearchTargets(agent.Eid, chatRequest.SpaceIDs, chatRequest.KnowledgeBaseIDs, chatRequest.FileIDs)
	}
	return rt
}

// SearchRounds 返回当前请求中已发起的知识检索/精读轮次。
func (r *relayKnowledgeToolRuntime) SearchRounds() int64 {
	if r == nil {
		return 0
	}
	return atomic.LoadInt64(&r.roundSeq)
}

// ensureAuthorizedKBScope 统一强校验本会话的知识库硬授权范围（fail-closed）：
// 范围解析失败、展开为空或未挂载知识库时一律拒绝，避免精读/列表越权读取会话外同租户文档。
func (r *relayKnowledgeToolRuntime) ensureAuthorizedKBScope() (*SearchTarget, error) {
	if !r.sourcePlan.KnowledgeBase {
		return nil, fmt.Errorf("当前会话未挂载企业知识库范围。")
	}
	if r.scopeErr != nil {
		return nil, fmt.Errorf("授权知识库范围解析失败，已拒绝访问。")
	}
	if r.authorizedTarget == nil || r.authorizedTarget.Type == "" ||
		(len(r.authorizedTarget.LibraryIDs) == 0 && len(r.authorizedTarget.FileIDs) == 0) {
		return nil, fmt.Errorf("当前会话授权知识库范围为空，已拒绝访问。")
	}
	return r.authorizedTarget, nil
}

func (r *relayKnowledgeToolRuntime) nextRound() int64 {
	return atomic.AddInt64(&r.roundSeq, 1)
}

func (r *relayKnowledgeToolRuntime) sendStepStart(stepCode, message string, data map[string]interface{}) {
	if r.messageStatus == nil || r.messageStatus.StepSender == nil {
		return
	}
	r.stepMu.Lock()
	defer r.stepMu.Unlock()
	r.messageStatus.StepSender.SendStartStep(stepCode, message, data)
}

func (r *relayKnowledgeToolRuntime) sendStepEnd(stepCode, message string, data map[string]interface{}) {
	if r.messageStatus == nil || r.messageStatus.StepSender == nil {
		return
	}
	r.stepMu.Lock()
	defer r.stepMu.Unlock()
	r.messageStatus.StepSender.SendEndStep(stepCode, message, data)
}

func (r *relayKnowledgeToolRuntime) syncRegistry() {
	if r.registry == nil || r.c == nil {
		return
	}
	r.stepMu.Lock()
	defer r.stepMu.Unlock()
	r.registry.SyncToGin(r.c)
}

func (r *relayKnowledgeToolRuntime) narrowScopeByLibraryHint(ctx context.Context, target *SearchTarget, libraryHint string) []string {
	hint := strings.TrimSpace(libraryHint)
	if hint == "" || target == nil || len(target.LibraryIDs) == 0 || len(target.FileIDs) > 0 || model.DB == nil {
		return nil
	}
	var libs []model.Library
	if err := model.DB.WithContext(ctx).
		Where("eid = ? AND id IN ? AND LOWER(name) LIKE ?", r.agent.Eid, target.LibraryIDs, "%"+strings.ToLower(hint)+"%").
		Find(&libs).Error; err != nil || len(libs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(libs))
	for _, lib := range libs {
		if encoded := hashInt64(lib.ID); encoded != "" {
			ids = append(ids, encoded)
		}
	}
	return ids
}

func (r *relayKnowledgeToolRuntime) narrowScopeByFileRefs(ctx context.Context, target *SearchTarget, fileRefs []string) []string {
	if len(fileRefs) == 0 || target == nil || model.DB == nil {
		return nil
	}
	candidateIDs := make([]int64, 0, len(fileRefs))
	seen := make(map[int64]struct{}, len(fileRefs))
	for _, ref := range fileRefs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		var fileID int64
		if r.registry != nil {
			if resolved, ok := r.registry.ResolveReferenceID(ref); ok && resolved.FileID > 0 {
				fileID = resolved.FileID
			}
		}
		if fileID <= 0 {
			if parsed, err := hashids.TryParseID(ref); err == nil && parsed > 0 {
				fileID = parsed
			}
		}
		if fileID <= 0 {
			continue
		}
		if _, ok := seen[fileID]; ok {
			continue
		}
		seen[fileID] = struct{}{}
		candidateIDs = append(candidateIDs, fileID)
	}
	if len(candidateIDs) == 0 {
		return nil
	}
	var files []model.File
	if err := model.DB.WithContext(ctx).
		Select("id, library_id").
		Where("eid = ? AND id IN ? AND is_deleted = ? AND type = ?", r.agent.Eid, candidateIDs, false, model.FILE_TYPE_FILE).
		Find(&files).Error; err != nil || len(files) == 0 {
		return nil
	}
	allowed := make([]string, 0, len(files))
	for _, f := range files {
		if len(target.FileIDs) > 0 && !containsInt64(target.FileIDs, f.ID) {
			continue
		}
		if len(target.LibraryIDs) > 0 && !containsInt64(target.LibraryIDs, f.LibraryID) {
			continue
		}
		if encoded := hashInt64(f.ID); encoded != "" {
			allowed = append(allowed, encoded)
		}
	}
	return allowed
}

func (r *relayKnowledgeToolRuntime) appendDroppedSourcesToGin(dropped []rag.SourceReference) {
	if r.c == nil || len(dropped) == 0 {
		return
	}
	r.stepMu.Lock()
	defer r.stepMu.Unlock()
	if existingRaw, exists := r.c.Get("rag_dropped_sources"); exists {
		if existing, ok := existingRaw.([]rag.SourceReference); ok {
			merged := append(append([]rag.SourceReference(nil), existing...), dropped...)
			r.c.Set("rag_dropped_sources", merged)
			return
		}
	}
	r.c.Set("rag_dropped_sources", append([]rag.SourceReference(nil), dropped...))
}

func (r *relayKnowledgeToolRuntime) mergeEvidenceJudgeTracesFromWorker(workerGin *gin.Context) {
	if r.c == nil || workerGin == nil {
		return
	}
	raw, exists := workerGin.Get("rag_evidence_judge_traces")
	if !exists {
		return
	}
	traces, ok := raw.([]rag.EvidenceJudgeTrace)
	if !ok || len(traces) == 0 {
		return
	}
	r.stepMu.Lock()
	defer r.stepMu.Unlock()
	appendEvidenceJudgeTracesToContext(r.c, traces)
}

func (r *relayKnowledgeToolRuntime) SearchKnowledgeBase(ctx context.Context, queries []string, topK int, libraryHint string, fileRefs []string) (*tools.ToolResult, error) {
	if r.agent == nil || r.chatRequest == nil {
		return nil, fmt.Errorf("知识库检索上下文未初始化")
	}
	searchTarget, scopeErr := r.ensureAuthorizedKBScope()
	if scopeErr != nil {
		return &tools.ToolResult{Output: scopeErr.Error(), ExitCode: 0}, nil
	}

	round := r.nextRound()
	callID := fmt.Sprintf("kb_search_r%d", round)
	r.sendStepStart(STEP_KNOWLEDGE_SEARCH, "正在检索知识库...", map[string]interface{}{
		"call_id":      callID,
		"round":        round,
		"tool_name":    "search_knowledge_base",
		"queries":      queries,
		"library_hint": libraryHint,
		"file_ids":     fileRefs,
	})

	reqCopy := *r.chatRequest
	searchCfgCopy := &model.SearchConfigData{TopK: topK}
	if r.chatRequest.SearchConfig != nil {
		*searchCfgCopy = *r.chatRequest.SearchConfig
		searchCfgCopy.TopK = topK
	}
	reqCopy.SearchConfig = searchCfgCopy

	// file_ids 精准子集收敛优先于 library_hint，严格 fail-closed 限定在已授权范围内。
	if len(fileRefs) > 0 {
		matchedFileIDs := r.narrowScopeByFileRefs(ctx, searchTarget, fileRefs)
		if len(matchedFileIDs) == 0 {
			r.sendStepEnd(STEP_KNOWLEDGE_SEARCH, "检索完成，命中 0 条证据", map[string]interface{}{
				"call_id":   callID,
				"round":     round,
				"tool_name": "search_knowledge_base",
				"queries":   queries,
				"hit_count": 0,
			})
			return &tools.ToolResult{
				Output:   "指定的 file_ids 均不在当前授权范围内或不存在，已拒绝检索。",
				ExitCode: 0,
			}, nil
		}
		reqCopy.FileIDs = matchedFileIDs
		reqCopy.KnowledgeBaseIDs = nil
		reqCopy.SpaceIDs = nil
	} else if matchedKBIDs := r.narrowScopeByLibraryHint(ctx, searchTarget, libraryHint); len(matchedKBIDs) > 0 {
		// library_hint 仅允许在已授权知识库集合内进一步收敛，绝不越界；未命中则自动回退全量授权范围。
		reqCopy.KnowledgeBaseIDs = matchedKBIDs
		reqCopy.SpaceIDs = nil
	}

	// 知识图谱检索对齐智能体/请求配置：首轮检索按配置执行一次，后续轮次跳过避免重复聚合同一意图图谱。
	if atomic.CompareAndSwapInt32(&r.graphSearchDone, 0, 1) {
		normalizeGraphSearchSettingWithContext(ctx, &reqCopy, r.agent)
	} else {
		graphDisabled := false
		reqCopy.EnableGraphSearch = &graphDisabled
	}

	statusCopy := *r.messageStatus
	statusCopy.StepSender = nil
	if len(queries) > 0 {
		statusCopy.RewrittenQuestion = queries[0]
	}

	// 每次工具调用只评估当前检索目标，多个并行调用分别维护各自的候选池。
	query := strings.Join(queries, "；")
	target := query
	if original := strings.TrimSpace(statusCopy.OriginalQuestion); original != "" && original != query {
		target = "当前检索目标：" + query + "\n用户原问题（保留适用范围）：" + original
	}
	plan := rag.NewSAG2SubqueryPlan(r.agent.Eid, target)
	workerGin := r.c.Copy()
	// Gin.Copy 会继承之前轮次的追踪，合并回父请求前只保留本次新增的记录。
	workerGin.Set("rag_evidence_judge_traces", nil)
	sources, err := handleKnowledgeSearchRag(workerGin, queries, &reqCopy, ctx, &statusCopy, plan)
	// 同步 SAG2 (Evidence Judge) 观测追踪回父上下文，供 chat_debug 完整展示。
	r.mergeEvidenceJudgeTracesFromWorker(workerGin)
	if err != nil {
		r.sendStepEnd(STEP_KNOWLEDGE_SEARCH, "知识库检索失败", map[string]interface{}{
			"call_id":       callID,
			"round":         round,
			"tool_name":     "search_knowledge_base",
			"queries":       queries,
			"hit_count":     0,
			"error_count":   1,
			"search_errors": []string{err.Error()},
			"error":         err.Error(),
		})
		return nil, err
	}

	if len(sources) > 0 && shouldRerank(r.agent, &reqCopy) && !canUseEvidenceOrder(plan, r.agent, sources) {
		reranked, dropped, rerankErr := executeFinalRerank(ctx, r.agent, &reqCopy, query, sources)
		if rerankErr != nil {
			logger.Warnf(ctx, "【Agentic检索】第 %d 轮重排失败，降级按初筛顺序截断 TopK=%d：%v", round, topK, rerankErr)
		} else {
			sources = reranked
			r.appendDroppedSourcesToGin(dropped)
		}
	}

	if len(sources) > topK {
		sources = sources[:topK]
	}
	registered := r.registry.Register(sources)
	r.syncRegistry()

	r.sendStepEnd(STEP_KNOWLEDGE_SEARCH, fmt.Sprintf("检索完成，命中 %d 条证据", len(registered)), map[string]interface{}{
		"call_id":   callID,
		"round":     round,
		"tool_name": "search_knowledge_base",
		"queries":   queries,
		"hit_count": len(registered),
		"sources":   registered,
	})

	if len(registered) == 0 {
		return &tools.ToolResult{
			Output:   fmt.Sprintf("检索查询 %v 未在授权知识库中命中相关片段。你可以换更精准的标准号、别名或关键词再查，或调用 list_knowledge_files 先定位文档。", queries),
			ExitCode: 0,
		}, nil
	}
	return &tools.ToolResult{
		Output:   formatKnowledgeToolSourcesOutput(registered, query, r.execModel, knowledgePreviewTokens),
		ExitCode: 0,
	}, nil
}

func (r *relayKnowledgeToolRuntime) ReadDocumentSection(ctx context.Context, fileRef string, aroundChunkRef string, window int, keyword string) (*tools.ToolResult, error) {
	if r.agent == nil || r.chatRequest == nil {
		return nil, fmt.Errorf("文档精读上下文未初始化")
	}

	var fileID int64
	var centerChunkID int64
	if resolved, ok := r.registry.ResolveReferenceID(fileRef); ok && resolved.FileID > 0 {
		fileID = resolved.FileID
		centerChunkID = resolved.ChunkID
	} else if parsedID, err := hashids.TryParseID(fileRef); err == nil && parsedID > 0 {
		fileID = parsedID
	}
	if fileID <= 0 {
		return &tools.ToolResult{Output: fmt.Sprintf("无法识别文档标识 %q，请传入检索结果中的 source_id（如 1-2）或 list_knowledge_files 返回的 file_id。", fileRef), ExitCode: 0}, nil
	}
	if aroundChunkRef != "" {
		if resolved, ok := r.registry.ResolveReferenceID(aroundChunkRef); ok && resolved.ChunkID > 0 {
			centerChunkID = resolved.ChunkID
		} else if parsedChunkID, err := hashids.TryParseID(aroundChunkRef); err == nil && parsedChunkID > 0 {
			centerChunkID = parsedChunkID
		}
	}

	// 严格权限与范围校验（fail-closed）：统一授权范围 + 租户归属 + 用户文件读权限
	searchTarget, scopeErr := r.ensureAuthorizedKBScope()
	if scopeErr != nil {
		return &tools.ToolResult{Output: scopeErr.Error(), ExitCode: 0}, nil
	}
	var file model.File
	if err := model.DB.WithContext(ctx).Where("eid = ? AND id = ? AND is_deleted = ? AND type = ?", r.agent.Eid, fileID, false, model.FILE_TYPE_FILE).First(&file).Error; err != nil {
		return &tools.ToolResult{Output: "目标文档不存在或已删除。", ExitCode: 0}, nil
	}
	if len(searchTarget.FileIDs) > 0 && !containsInt64(searchTarget.FileIDs, file.ID) {
		return &tools.ToolResult{Output: "无权读取当前检索范围之外的文档。", ExitCode: 0}, nil
	}
	if len(searchTarget.LibraryIDs) > 0 && !containsInt64(searchTarget.LibraryIDs, file.LibraryID) {
		return &tools.ToolResult{Output: "无权读取当前授权知识库之外的文档。", ExitCode: 0}, nil
	}
	if !r.skipUserPerm && r.userID > 0 {
		perms, permErr := common.BatchGetUserPermissions(r.agent.Eid, model.RESOURCE_TYPE_FILE, []int64{file.ID}, r.userID)
		if permErr != nil || perms[file.ID] < model.PERMISSION_VIEW_ONLY {
			return &tools.ToolResult{Output: "当前用户无权读取该文档。", ExitCode: 0}, nil
		}
	}

	round := r.nextRound()
	callID := fmt.Sprintf("doc_read_r%d", round)
	fileName := filepath.Base(file.Path)
	r.sendStepStart(STEP_DOCUMENT_READ, fmt.Sprintf("正在精读《%s》...", fileName), map[string]interface{}{
		"call_id":   callID,
		"round":     round,
		"file_id":   hashInt64(file.ID),
		"file_name": fileName,
		"keyword":   keyword,
	})

	var chunks []model.DocumentChunk
	if err := model.DB.WithContext(ctx).
		Where("eid = ? AND file_id = ? AND status = ?", r.agent.Eid, file.ID, "enabled").
		Order("chunk_index ASC, id ASC").
		Limit(400).
		Find(&chunks).Error; err != nil {
		r.sendStepEnd(STEP_DOCUMENT_READ, "文档精读失败", map[string]interface{}{"call_id": callID, "round": round, "error": err.Error()})
		return nil, err
	}
	if len(chunks) == 0 {
		r.sendStepEnd(STEP_DOCUMENT_READ, "文档无可读取切片", map[string]interface{}{"call_id": callID, "round": round, "file_name": fileName, "chunk_count": 0})
		return &tools.ToolResult{Output: fmt.Sprintf("文档《%s》暂无可用切片内容。", fileName), ExitCode: 0}, nil
	}

	centerIdx := -1
	keywordMissed := false
	if centerChunkID > 0 {
		for i, ch := range chunks {
			if ch.ID == centerChunkID {
				centerIdx = i
				break
			}
		}
	}
	if centerIdx < 0 && keyword != "" {
		centerIdx = findBestChunkIndexByKeyword(chunks, keyword)
		if centerIdx < 0 {
			keywordMissed = true
		}
	}
	if centerIdx < 0 {
		centerIdx = 0
	}

	startIdx := centerIdx - window
	if startIdx < 0 {
		startIdx = 0
	}
	endIdx := centerIdx + window + 1
	if endIdx > len(chunks) {
		endIdx = len(chunks)
	}

	var lib model.Library
	_ = model.DB.WithContext(ctx).Where("eid = ? AND id = ?", r.agent.Eid, file.LibraryID).First(&lib).Error

	rawSources := make([]rag.SourceReference, 0, endIdx-startIdx)
	for _, ch := range chunks[startIdx:endIdx] {
		rawSources = append(rawSources, rag.SourceReference{
			SourceType:        "document",
			ChunkID:           ch.ID,
			FileID:            file.ID,
			FileName:          fileName,
			FilePath:          file.Path,
			ChunkType:         ch.ChunkType,
			Content:           ch.Content,
			Score:             1.0,
			KnowledgeBaseID:   file.LibraryID,
			KnowledgeBaseName: lib.Name,
			LibraryID:         hashInt64(file.LibraryID),
			LibraryName:       lib.Name,
		})
	}
	registered := r.registry.Register(rawSources)
	r.syncRegistry()

	r.sendStepEnd(STEP_DOCUMENT_READ, fmt.Sprintf("已精读《%s》%d 个连续段落", fileName, len(registered)), map[string]interface{}{
		"call_id":     callID,
		"round":       round,
		"file_id":     hashInt64(file.ID),
		"file_name":   fileName,
		"chunk_count": len(registered),
		"sources":     registered,
	})

	outputText := formatKnowledgeToolSourcesOutput(registered, keyword, r.execModel, knowledgePreviewTokens)
	if keywordMissed {
		outputText = fmt.Sprintf("提示：文档《%s》中未匹配到关键词 %q，已返回文档开头段落；建议改用更短的核心词（如单个实体名或章节词）或调用 search_knowledge_base(file_ids=[%q]) 定向语义检索。\n\n%s",
			fileName, keyword, hashInt64(file.ID), outputText)
	}
	return &tools.ToolResult{
		Output:   outputText,
		ExitCode: 0,
	}, nil
}

// tokenizeSearchKeyword 将包含空格或中英文标点的复合关键词拆分为去重后的检索词条。
func tokenizeSearchKeyword(keyword string) []string {
	trimmed := strings.TrimSpace(strings.ToLower(keyword))
	if trimmed == "" {
		return nil
	}
	rawParts := strings.FieldsFunc(trimmed, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', '、', ',', '，', ';', '；', '/', '|', '：', ':', '(', ')', '（', '）':
			return true
		default:
			return false
		}
	})
	tokens := make([]string, 0, len(rawParts))
	seen := make(map[string]struct{}, len(rawParts))
	for _, part := range rawParts {
		part = strings.TrimSpace(part)
		if len([]rune(part)) < 2 {
			continue
		}
		if _, ok := seen[part]; ok {
			continue
		}
		seen[part] = struct{}{}
		tokens = append(tokens, part)
	}
	if len(tokens) == 0 {
		return []string{trimmed}
	}
	return tokens
}

// findBestChunkIndexByKeyword 对文档所有切片进行多词条打分定位：
// 1. 完整短语命中优先；2. 多词条按覆盖词数与词频综合打分；
// 3. 避开仅含目录标题的极短/前部目录页（同等命中下偏向正文信息更丰富的切片）。
func findBestChunkIndexByKeyword(chunks []model.DocumentChunk, keyword string) int {
	lowerKW := strings.ToLower(strings.TrimSpace(keyword))
	if lowerKW == "" || len(chunks) == 0 {
		return -1
	}
	tokens := tokenizeSearchKeyword(lowerKW)
	bestIdx := -1
	bestScore := 0
	for i, ch := range chunks {
		lowerContent := strings.ToLower(ch.Content)
		if lowerContent == "" {
			continue
		}
		score := 0
		if strings.Contains(lowerContent, lowerKW) {
			score += 100
		}
		matchedTokens := 0
		for _, tok := range tokens {
			cnt := strings.Count(lowerContent, tok)
			if cnt > 0 {
				matchedTokens++
				if cnt > 4 {
					cnt = 4
				}
				score += 20 + cnt*3
			}
		}
		if score == 0 {
			continue
		}
		if matchedTokens > 0 && i <= 2 && (strings.Contains(lowerContent, "......") || strings.Contains(lowerContent, "目录")) {
			score -= 15
		}
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	return bestIdx
}

func (r *relayKnowledgeToolRuntime) SearchWiki(ctx context.Context, query string, topK int) (*tools.ToolResult, error) {
	if r.agent == nil || r.chatRequest == nil || !r.sourcePlan.WikiSearch {
		return &tools.ToolResult{Output: "当前会话未开启 Wiki 检索范围。", ExitCode: 0}, nil
	}
	round := r.nextRound()
	callID := fmt.Sprintf("wiki_search_r%d", round)
	r.sendStepStart(STEP_KNOWLEDGE_SEARCH, "正在检索 Wiki...", map[string]interface{}{
		"call_id":   callID,
		"round":     round,
		"tool_name": "search_wiki",
		"queries":   []string{query},
	})

	workerGin := r.c.Copy()
	statusCopy := *r.messageStatus
	statusCopy.StepSender = nil
	sources, err := HandleWikiSearchRag(workerGin, []string{query}, r.chatRequest, ctx, &statusCopy)
	if err != nil {
		r.sendStepEnd(STEP_KNOWLEDGE_SEARCH, "Wiki 检索失败", map[string]interface{}{
			"call_id":       callID,
			"round":         round,
			"tool_name":     "search_wiki",
			"hit_count":     0,
			"error_count":   1,
			"search_errors": []string{err.Error()},
			"error":         err.Error(),
		})
		return nil, err
	}
	if len(sources) > topK {
		sources = sources[:topK]
	}
	registered := r.registry.Register(sources)
	r.syncRegistry()

	r.sendStepEnd(STEP_KNOWLEDGE_SEARCH, fmt.Sprintf("Wiki 检索完成，命中 %d 条内容", len(registered)), map[string]interface{}{
		"call_id":   callID,
		"round":     round,
		"tool_name": "search_wiki",
		"queries":   []string{query},
		"hit_count": len(registered),
		"sources":   registered,
	})

	if len(registered) == 0 {
		return &tools.ToolResult{Output: fmt.Sprintf("Wiki 检索 %q 未命中相关页面。", query), ExitCode: 0}, nil
	}
	return &tools.ToolResult{Output: formatKnowledgeToolSourcesOutput(registered, query, r.execModel, knowledgePreviewTokens), ExitCode: 0}, nil
}

func formatKnowledgeFileDate(createdTime, updatedTime int64) string {
	ts := createdTime
	if ts <= 0 {
		ts = updatedTime
	}
	if ts <= 0 {
		return ""
	}
	var t time.Time
	if ts > 1_000_000_000_000 {
		t = time.UnixMilli(ts)
	} else {
		t = time.Unix(ts, 0)
	}
	return t.Format("2006-01-02")
}

func knowledgeFilesOrderClause(orderBy string) string {
	switch strings.ToLower(strings.TrimSpace(orderBy)) {
	case "time_asc":
		return "created_time ASC, id ASC"
	case "name_asc":
		return "path ASC, id ASC"
	case "name_desc":
		return "path DESC, id DESC"
	default:
		return "created_time DESC, id DESC"
	}
}

func (r *relayKnowledgeToolRuntime) ListKnowledgeFiles(ctx context.Context, keyword string, limit int, orderBy string, offset int) (*tools.ToolResult, error) {
	if r.agent == nil || r.chatRequest == nil {
		return &tools.ToolResult{Output: "当前会话未挂载企业知识库范围。", ExitCode: 0}, nil
	}
	searchTarget, scopeErr := r.ensureAuthorizedKBScope()
	if scopeErr != nil {
		return &tools.ToolResult{Output: scopeErr.Error(), ExitCode: 0}, nil
	}

	keyword = strings.TrimSpace(keyword)
	if limit <= 0 {
		limit = 30
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	orderClause := knowledgeFilesOrderClause(orderBy)

	round := r.nextRound()
	callID := fmt.Sprintf("kb_list_r%d", round)
	stepQueries := []string{}
	startMsg := "正在浏览已选范围文档清单..."
	if keyword != "" {
		stepQueries = []string{keyword}
		startMsg = fmt.Sprintf("正在查找「%s」相关文档...", keyword)
	}
	r.sendStepStart(STEP_KNOWLEDGE_SEARCH, startMsg, map[string]interface{}{
		"call_id":   callID,
		"round":     round,
		"tool_name": "list_knowledge_files",
		"queries":   stepQueries,
	})

	dbQuery := model.DB.WithContext(ctx).Model(&model.File{}).
		Where("eid = ? AND is_deleted = ? AND type = ?", r.agent.Eid, false, model.FILE_TYPE_FILE)
	if keyword != "" {
		dbQuery = dbQuery.Where("LOWER(path) LIKE ?", "%"+strings.ToLower(keyword)+"%")
	}
	if len(searchTarget.LibraryIDs) > 0 {
		dbQuery = dbQuery.Where("library_id IN ?", searchTarget.LibraryIDs)
	}
	if len(searchTarget.FileIDs) > 0 {
		dbQuery = dbQuery.Where("id IN ?", searchTarget.FileIDs)
	}

	fetchLimit := offset + limit*2
	if fetchLimit < limit*2 {
		fetchLimit = limit * 2
	}
	if fetchLimit > 500 {
		fetchLimit = 500
	}

	var files []model.File
	if err := dbQuery.Order(orderClause).Limit(fetchLimit).Find(&files).Error; err != nil {
		r.sendStepEnd(STEP_KNOWLEDGE_SEARCH, "文档清单查询失败", map[string]interface{}{
			"call_id":       callID,
			"round":         round,
			"tool_name":     "list_knowledge_files",
			"queries":       stepQueries,
			"hit_count":     0,
			"error_count":   1,
			"search_errors": []string{err.Error()},
			"error":         err.Error(),
		})
		return nil, fmt.Errorf("查询文档清单失败: %w", err)
	}
	if len(files) == 0 {
		emptyStepMsg := "当前授权范围内暂无文档"
		emptyOutput := "当前授权知识库或已选文件夹下暂无可访问文档。"
		if keyword != "" {
			emptyStepMsg = fmt.Sprintf("未找到包含 %q 的文档", keyword)
			emptyOutput = fmt.Sprintf("未在授权知识库中找到路径或文件名包含 %q 的文档。可尝试将 keyword 留空直接浏览当前范围下的全部文档清单。", keyword)
		}
		r.sendStepEnd(STEP_KNOWLEDGE_SEARCH, emptyStepMsg, map[string]interface{}{
			"call_id":   callID,
			"round":     round,
			"tool_name": "list_knowledge_files",
			"queries":   stepQueries,
			"hit_count": 0,
		})
		return &tools.ToolResult{Output: emptyOutput, ExitCode: 0}, nil
	}

	allowed := make(map[int64]bool, len(files))
	if !r.skipUserPerm && r.userID > 0 {
		ids := make([]int64, 0, len(files))
		for _, f := range files {
			ids = append(ids, f.ID)
		}
		perms, permErr := common.BatchGetUserPermissions(r.agent.Eid, model.RESOURCE_TYPE_FILE, ids, r.userID)
		if permErr != nil {
			r.sendStepEnd(STEP_KNOWLEDGE_SEARCH, "文档权限校验失败", map[string]interface{}{
				"call_id":       callID,
				"round":         round,
				"tool_name":     "list_knowledge_files",
				"error_count":   1,
				"search_errors": []string{permErr.Error()},
				"error":         permErr.Error(),
			})
			return nil, fmt.Errorf("校验文档权限失败: %w", permErr)
		}
		for _, id := range ids {
			if perms[id] >= model.PERMISSION_VIEW_ONLY {
				allowed[id] = true
			}
		}
	} else {
		for _, f := range files {
			allowed[f.ID] = true
		}
	}

	authorizedFiles := make([]model.File, 0, len(files))
	for _, f := range files {
		if allowed[f.ID] {
			authorizedFiles = append(authorizedFiles, f)
		}
	}

	totalAuthorized := len(authorizedFiles)
	var pageFiles []model.File
	if offset < totalAuthorized {
		end := offset + limit
		if end > totalAuthorized {
			end = totalAuthorized
		}
		pageFiles = authorizedFiles[offset:end]
	}

	hasMore := offset+len(pageFiles) < totalAuthorized || len(files) >= fetchLimit
	var b strings.Builder
	if len(pageFiles) > 0 {
		b.WriteString(fmt.Sprintf("已列出第 %d-%d 篇可访问文档（排序=%s", offset+1, offset+len(pageFiles), orderBy))
		if hasMore {
			b.WriteString(fmt.Sprintf("，仍有更多文档，可传 offset=%d 继续翻页", offset+len(pageFiles)))
		}
		b.WriteString("）：\n")
		for idx, f := range pageFiles {
			relPath := strings.TrimSpace(f.Path)
			fileName := filepath.Base(relPath)
			dateStr := formatKnowledgeFileDate(f.CreatedTime, f.UpdatedTime)
			line := fmt.Sprintf("%d. file_id=%s | 路径=%s | 文件名=%s", offset+idx+1, hashInt64(f.ID), relPath, fileName)
			if dateStr != "" {
				line += " | 日期=" + dateStr
			}
			b.WriteString(line + "\n")
		}
	}

	endMsg := fmt.Sprintf("查找到 %d 篇相关文档（%s）", len(pageFiles), keyword)
	if keyword == "" {
		endMsg = fmt.Sprintf("列出 %d 篇范围文档", len(pageFiles))
	}
	r.sendStepEnd(STEP_KNOWLEDGE_SEARCH, endMsg, map[string]interface{}{
		"call_id":   callID,
		"round":     round,
		"tool_name": "list_knowledge_files",
		"queries":   stepQueries,
		"hit_count": len(pageFiles),
	})
	if len(pageFiles) == 0 {
		if keyword == "" {
			return &tools.ToolResult{Output: "当前偏移位置之后已无更多可访问文档。", ExitCode: 0}, nil
		}
		return &tools.ToolResult{Output: fmt.Sprintf("未在授权知识库中找到路径或文件名包含 %q 的可访问文档。", keyword), ExitCode: 0}, nil
	}
	return &tools.ToolResult{Output: strings.TrimSpace(b.String()), ExitCode: 0}, nil
}

func containsInt64(list []int64, target int64) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

// preExecutedKnowledgeToolResult 保存单轮并行只读知识工具的预执行结果（按 toolCallIndex 一一对应）。
type preExecutedKnowledgeToolResult struct {
	args   map[string]interface{}
	result *tools.ToolResult
	err    error
}

func executeKnowledgeToolCallsConcurrently(
	ctx context.Context,
	toolCalls []relay_model.Tool,
	runtime tools.KnowledgeToolRuntime,
) []preExecutedKnowledgeToolResult {
	results := make([]preExecutedKnowledgeToolResult, len(toolCalls))
	if len(toolCalls) == 0 || runtime == nil {
		return results
	}
	sem := make(chan struct{}, agenticRAGMaxParallelReadOnlyWorkers)
	var wg sync.WaitGroup
	for idx, tc := range toolCalls {
		wg.Add(1)
		go func(i int, call relay_model.Tool) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[i].err = ctx.Err()
				return
			}
			var rawArgs string
			if s, ok := call.Function.Arguments.(string); ok {
				rawArgs = s
			} else if encoded, err := json.Marshal(call.Function.Arguments); err == nil {
				rawArgs = string(encoded)
			}
			parsedArgs, parseErr := tools.ParseToolArguments(rawArgs)
			if parseErr != nil {
				results[i].err = parseErr
				return
			}
			results[i].args = parsedArgs
			execCtx := tools.WithKnowledgeToolRuntime(ctx, runtime)
			res, execErr := tools.ExecuteToolWithResult(execCtx, call.Function.Name, parsedArgs)
			results[i].result = res
			results[i].err = execErr
		}(idx, tc)
	}
	wg.Wait()
	return results
}
