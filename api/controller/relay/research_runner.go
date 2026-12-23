package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/ctxkey"
	"github.com/53AI/53AIHub/common/session"
	"github.com/53AI/53AIHub/common/utils/helper"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/skill"
	"github.com/gin-gonic/gin"
	relay_model "github.com/songquanpeng/one-api/relay/model"
)

// ResearchSkillRunInput identifies the real task owner and the isolated technical
// conversation used by one background research execution.
type ResearchSkillRunInput struct {
	Agent        *model.Agent
	User         *model.User
	Conversation *model.Conversation
	SkillName    string
	Prompt       string
	RequestID    string
}

// ResearchSkillRunResult is the final result returned by the existing Relay/Agent
// runtime. AgentRun remains the source of truth for detailed execution events.
type ResearchSkillRunResult struct {
	RequestID      string
	AgentRunID     string
	ConversationID int64
	Delivery       ResearchDelivery
	StatusCode     int
	StartedAt      time.Time
	CompletedAt    time.Time
}

type ResearchDelivery struct {
	Version  string `json:"version"`
	Source   string `json:"source"`
	FileName string `json:"file_name"`
	Status   string `json:"status"`
	Payload  string `json:"payload"`
}

// newResearchChatRequest 构造研究运行的 Relay 请求。必须走流式：Relay 的
// process.step / llm_delta / message.delta 事件全部被 if chatRequest.Stream 包住，
// 非流式下前端订阅 AgentRun 拿不到任何运行过程。结果交付不从 HTTP body 读，
// 而是从共用 gin.Context 的 research-sandbox-result-json 取，所以流式不影响交付。
func newResearchChatRequest(agentID, conversationID int64, skillName, prompt string) ChatRequest {
	return ChatRequest{
		Model:          fmt.Sprintf("agent-%d", agentID),
		Stream:         true,
		ConversationID: conversationID,
		Messages: []relay_model.Message{{
			Role:    "user",
			Content: "/" + skillName + "\n\n" + prompt,
		}},
		Source: model.MessageRequestSourceConsole,
	}
}

// RunResearchSkill executes a manually-triggered Skill through the existing
// Relay handler. It deliberately uses the real task owner rather than an API
// Visitor identity, and requires an isolated Debug conversation.
func RunResearchSkill(ctx context.Context, input ResearchSkillRunInput) (*ResearchSkillRunResult, error) {
	if input.Agent == nil || input.User == nil || input.Conversation == nil {
		return nil, fmt.Errorf("research run requires Agent, User and Conversation")
	}
	if input.Agent.AgentID <= 0 || input.Agent.Eid <= 0 || !input.Agent.Enable {
		return nil, fmt.Errorf("research Agent is invalid or disabled")
	}
	if input.User.UserID <= 0 || input.User.Eid != input.Agent.Eid {
		return nil, fmt.Errorf("research task owner does not belong to the Agent enterprise")
	}
	conversation := input.Conversation
	if conversation.ConversationID <= 0 ||
		conversation.Eid != input.Agent.Eid ||
		conversation.UserID != input.User.UserID ||
		conversation.AgentID != input.Agent.AgentID ||
		conversation.ConversationType != model.ConversationTypeDebug {
		return nil, fmt.Errorf("research conversation scope does not match the Agent owner")
	}
	skillName := strings.TrimSpace(input.SkillName)
	if skillName == "" {
		skillName = "continuous-research"
	}
	if !isValidResearchSkillName(skillName) {
		return nil, fmt.Errorf("invalid research skill name")
	}
	matchedSkill := skill.GetManager().GetSkill(input.Agent.Eid, skillName)
	if matchedSkill == nil {
		return nil, fmt.Errorf("research skill %q is not installed for this enterprise", skillName)
	}
	if shouldApplySkillLibraryFilter(input.Agent) {
		runnablePaths := loadRunnableSkillPathSet(ctx, input.Agent, input.User.UserID)
		if !isSkillAllowedByPathSet(matchedSkill, runnablePaths) {
			return nil, fmt.Errorf("research skill %q is not published, enabled and bound to this Agent", skillName)
		}
	}
	prompt := strings.TrimSpace(input.Prompt)
	if prompt == "" {
		return nil, fmt.Errorf("research prompt must not be empty")
	}
	if len(prompt) > 100000 {
		return nil, fmt.Errorf("research prompt exceeds 100000 bytes")
	}
	requestID := strings.TrimSpace(input.RequestID)
	if requestID == "" {
		requestID = fmt.Sprintf("research-%d", time.Now().UnixNano())
	}
	requestCtx := context.WithValue(ctx, helper.RequestIdKey, requestID)

	chatRequest := newResearchChatRequest(input.Agent.AgentID, conversation.ConversationID, skillName, prompt)
	body, err := json.Marshal(chatRequest)
	if err != nil {
		return nil, fmt.Errorf("marshal research Relay request: %w", err)
	}

	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	ginContext.Request = request.WithContext(requestCtx)

	// Reconstruct the authenticated session fields normally populated by the
	// Relay middleware. No API key, API Visitor, or external HTTP request is used.
	ginContext.Set(session.SESSION_USER_ID, input.User.UserID)
	ginContext.Set(session.SESSION_USER_ROLE, input.User.Role)
	ginContext.Set(session.SESSION_USER_GROUP_ID, input.User.GroupId)
	ginContext.Set(session.SESSION_USER_NICKNAME, input.User.Nickname)
	ginContext.Set(session.ENV_EID, input.Agent.Eid)
	ginContext.Set(session.SESSION_AGENT_ID, input.Agent.AgentID)
	ginContext.Set(session.SESSION_AGENT, input.Agent)
	ginContext.Set(session.SESSION_AGENT_MODEL, chatRequest.Model)
	ginContext.Set(session.SESSION_CONVERSATION_ID, conversation.ConversationID)
	ginContext.Set(session.SESSION_CONVERSATION, conversation)

	// GetByContext reads the One API user id as int, while application-level
	// authorization reads the int64 session values above.
	ginContext.Set(ctxkey.Id, int(input.User.UserID))
	ginContext.Set(ctxkey.Role, input.User.Role)
	ginContext.Set(ctxkey.Group, "vip")
	ginContext.Set(ctxkey.TokenId, 0)
	ginContext.Set(ctxkey.TokenName, "research-runner")
	ginContext.Set(ctxkey.RequestModel, chatRequest.Model)
	ginContext.Set(ctxkey.ModelMapping, map[string]string{})

	startedAt := time.Now()
	Relay(ginContext)
	completedAt := time.Now()

	responseBody := recorder.Body.String()
	statusCode := recorder.Code
	if statusCode < http.StatusOK || statusCode >= http.StatusMultipleChoices {
		message := strings.TrimSpace(responseBody)
		if len(message) > 1200 {
			message = message[:1200]
		}
		return nil, fmt.Errorf("research Agent Relay returned HTTP %d: %s", statusCode, message)
	}
	content, err := resolveResearchRelayContent(ginContext)
	if err != nil {
		return nil, wrapResearchDeliveryError(err, responseBody)
	}
	if strings.TrimSpace(content) == "" {
		return nil, fmt.Errorf("research Agent Relay returned an empty result delivery")
	}
	fileName, _ := getResearchResultFileName(ginContext)
	delivery := ResearchDelivery{Version: "1.0", Source: "sandbox_file", FileName: fileName, Status: "complete", Payload: content}

	runID, _ := ginContext.Get(session.SESSION_AGENT_RUN_ID)
	agentRunID, _ := runID.(string)
	return &ResearchSkillRunResult{
		RequestID:      requestID,
		AgentRunID:     agentRunID,
		ConversationID: conversation.ConversationID,
		Delivery:       delivery,
		StatusCode:     statusCode,
		StartedAt:      startedAt,
		CompletedAt:    completedAt,
	}, nil
}

// researchResultJSONContextKey 让同一 gin.Context 内的 Relay 把沙箱产出
// 的完整研究 JSON 交给 runner。runner 与 Relay 共用该 Context（同步调用）。
const researchResultJSONContextKey = "research-sandbox-result-json"
const researchResultFileNameContextKey = "research-sandbox-result-file-name"

// isResearchResultFileName 识别沙箱产出的研究交付文件：output/<name>.json 或 output/<name>.md。
// 模型可能把 Markdown 研报写进 .json（约定名为 JSON 但内容是 Markdown），也可能直接写 .md。
func isResearchResultFileName(name string) bool {
	name = strings.TrimSpace(name)
	if !strings.HasPrefix(name, "output/") {
		return false
	}
	rest := strings.TrimPrefix(name, "output/")
	switch {
	case strings.HasSuffix(rest, ".json"):
		rest = strings.TrimSuffix(rest, ".json")
	case strings.HasSuffix(rest, ".md"):
		rest = strings.TrimSuffix(rest, ".md")
	default:
		return false
	}
	return rest != "" && !strings.Contains(rest, "/")
}

func setResearchResultJSON(c *gin.Context, fileName, content string) {
	c.Set(researchResultJSONContextKey, content)
	c.Set(researchResultFileNameContextKey, fileName)
}

func getResearchResultFileName(c *gin.Context) (string, bool) {
	value, exists := c.Get(researchResultFileNameContextKey)
	name, ok := value.(string)
	return name, exists && ok
}

func getResearchResultJSON(c *gin.Context) (string, bool) {
	value, exists := c.Get(researchResultJSONContextKey)
	if !exists {
		return "", false
	}
	content, ok := value.(string)
	return content, ok
}

// resolveResearchRelayContent 只接收显式 sandbox artifact，聊天正文不是业务交付。
func resolveResearchRelayContent(c *gin.Context) (string, error) {
	if content, ok := getResearchResultJSON(c); ok && strings.TrimSpace(content) != "" {
		return content, nil
	}
	return "", fmt.Errorf("research Agent completed without a sandbox result delivery")
}

// researchRelayErrorDetail 从 Relay 响应体里提取上游故障根因。
// 403/429/5xx 时 Relayer 只回错误 JSON，研究交付缺失只是下游症状；
// 把上游消息带出来，才能一眼看出是 API-Key 白名单还是别的问题。
func researchRelayErrorDetail(responseBody string) string {
	body := strings.TrimSpace(responseBody)
	if body == "" {
		return "Relay 响应体为空"
	}
	var parsed struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(body), &parsed) == nil && parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
		return strings.TrimSpace(parsed.Error.Message)
	}
	if len(body) > 500 {
		body = body[:500]
	}
	return body
}

// wrapResearchDeliveryError 把上游故障根因附加到"无 sandbox 交付"错误上。
func wrapResearchDeliveryError(err error, responseBody string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w：上游故障=%s", err, researchRelayErrorDetail(responseBody))
}

func isValidResearchSkillName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			continue
		}
		return false
	}
	return true
}

func extractResearchRelayResponseContent(body []byte) (string, error) {
	var response struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return "", fmt.Errorf("decode research Agent Relay response: %w", err)
	}
	if response.Error != nil && strings.TrimSpace(response.Error.Message) != "" {
		return "", fmt.Errorf("research Agent Relay error: %s", response.Error.Message)
	}
	if len(response.Choices) == 0 {
		return "", fmt.Errorf("research Agent Relay response contains no choices")
	}
	content := response.Choices[0].Message.Content
	if len(content) > 0 {
		var text string
		if err := json.Unmarshal(content, &text); err == nil {
			return text, nil
		}
		// Some upstream adaptors return content-part arrays. Preserve text parts
		// without flattening non-text objects into misleading citations.
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(content, &parts); err == nil {
			var textParts []string
			for _, part := range parts {
				if part.Type == "text" && strings.TrimSpace(part.Text) != "" {
					textParts = append(textParts, part.Text)
				}
			}
			if len(textParts) > 0 {
				return strings.Join(textParts, "\n"), nil
			}
		}
	}
	return response.Choices[0].Text, nil
}
