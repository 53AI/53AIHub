package relay

import (
	"strconv"
	"strings"

	"github.com/53AI/53AIHub/model"
	"github.com/gin-gonic/gin"
)

const agentPublicKBBypassContextKey = "agent_public_kb_bypass"

// agentSupportsKnowledgeRAG 判断当前智能体是否允许进入知识库 RAG 检索链路：
// 非 Hub 智能体（如 AI 搜问、小助理、录音应用等）默认允许；
// 企业级对话型（Prompt/Hub）智能体在管理员绑定了知识库/空间范围后也允许进入。
func agentSupportsKnowledgeRAG(agent *model.Agent) bool {
	if agent == nil {
		return false
	}
	if agent.AgentUsage != model.AgentUsageHub {
		return true
	}
	return agent.HasBoundKnowledgeScope()
}

// isBoundKnowledgeHubAgent 判断是否为绑定了知识库/空间的企业对话型（Prompt/Hub）智能体。
func isBoundKnowledgeHubAgent(agent *model.Agent) bool {
	return agent != nil && agent.AgentUsage == model.AgentUsageHub && agent.HasBoundKnowledgeScope()
}

// shouldSkipKBUserPermission 判断当前请求是否因智能体主动公开绑定而跳过单用户知识库权限过滤。
// 仅在服务端硬锁定了智能体白名单空间/知识库范围时生效。
func shouldSkipKBUserPermission(c *gin.Context, agent *model.Agent) bool {
	if c != nil && c.GetBool(agentPublicKBBypassContextKey) {
		return true
	}
	return agent != nil && agent.ShouldBypassKnowledgeUserPermission()
}

// applyAgentBoundKnowledgeScope 对绑定知识库的企业对话型（Prompt/Hub）智能体执行服务端硬锁范围：
// 1. 强制以管理员在 Agent.Settings 中绑定的 space_ids/library_ids 覆盖请求范围，清空客户端自传 FileIDs，防止抓包篡改拖全库；
// 2. 若配置为公开访问（默认 true），在服务端上下文写入 agentPublicKBBypassContextKey。
func applyAgentBoundKnowledgeScope(c *gin.Context, agent *model.Agent, chatRequest *ChatRequest) bool {
	if !isBoundKnowledgeHubAgent(agent) || chatRequest == nil {
		return false
	}
	cfg, err := agent.GetKnowledgeScopeConfig()
	if err != nil || !cfg.HasTargets() {
		return false
	}

	chatRequest.SpaceIDs = append([]string(nil), cfg.SpaceIDs...)
	chatRequest.KnowledgeBaseIDs = append([]string(nil), cfg.LibraryIDs...)
	chatRequest.FileIDs = nil
	chatRequest.MessageFileID = 0
	chatRequest.SoloFileMode = false
	if c != nil && cfg.IsPublicAccess() {
		c.Set(agentPublicKBBypassContextKey, true)
	}
	return true
}

// buildBoundPromptRAGSystemPrompt 为绑定知识库的对话型（Prompt）智能体构造按需检索指令：
// 严格保留智能体原有角色指令，仅在需要查证企业资料时主动调用只读知识工具。
func buildBoundPromptRAGSystemPrompt(maxSearchTurns int, hasImage bool) string {
	var b strings.Builder
	b.WriteString("你已关联指定的企业知识库只读检索工具（list_knowledge_files / search_knowledge_base / read_document_section / batch_extract_documents，最多 ")
	b.WriteString(strconv.Itoa(maxSearchTurns))
	b.WriteString(" 轮检索）。请严格遵循以下规则：\n")
	b.WriteString("1. 【角色优先】始终遵守你在系统角色指令中定义的人物身份、语气、规则与输出风格。\n")
	b.WriteString("2. 【按需检索】如果用户只是打招呼、闲聊、角色互动、通用常识问答或已提供全部所需信息，无需调用知识库工具，直接按角色指令自然回答；只有当问题涉及已关联知识库中的业务规则、产品/文档资料、制度、数据或需要依据企业资料核实作答时，才主动调用知识库工具检索。\n")
	b.WriteString("3. 【高效查证】需要查证多篇文档或按时间线整理时，优先调用 list_knowledge_files 定位文档 file_id，再通过 search_knowledge_base(file_ids=[...]) 或 batch_extract_documents 精准提取。\n")
	b.WriteString("4. 【禁止过渡语】调用工具时直接发起 tool_calls，不要在正文 content 中输出“我先查一下...”等过渡语。\n")
	if hasImage {
		b.WriteString("5. 用户消息包含图片/截图：先识别图片内容，若需对照关联知识库查证再调用检索工具。\n")
	}
	b.WriteString("6. 【诚实引用】引用知识库事实时必须标注工具返回的 [Source:x-y] 编号；严禁编造不存在的编号。若经检索确认关联知识库未收录相关内容，请如实说明。\n")
	return b.String()
}
