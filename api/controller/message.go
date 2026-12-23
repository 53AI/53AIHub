package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"errors"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/session"
	"github.com/53AI/53AIHub/common/storage"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/common/utils/jwt"
	"github.com/53AI/53AIHub/common/utils/sandboxdl"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/middleware"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/elasticsearch"
	"github.com/gin-gonic/gin"
)

type MessagesResponse struct {
	Count    int64              `json:"count"`
	Messages []*EnhancedMessage `json:"messages"`
}

// parseRAGStats 解析RAG统计数据JSON字符串
func parseRAGStats(ragStatsStr string) (map[string]interface{}, error) {
	var ragStats map[string]interface{}
	if err := json.Unmarshal([]byte(ragStatsStr), &ragStats); err != nil {
		return nil, err
	}
	return ragStats, nil
}

// EnhancedMessage 增强的消息结构，包含解析后的内容
// @Description EnhancedMessage 扩展了基础消息结构，提供解析后的内容和RAG统计信息
type EnhancedMessage struct {
	*model.Message
	MessageType    model.MessageType           `json:"message_type" example:"chat"` // 消息类型：chat(聊天), workflow(工作流)
	ParsedMessage  interface{}                 `json:"parsed_message"`              // 解析后的 message 内容
	ParsedAnswer   interface{}                 `json:"parsed_answer"`               // 解析后的 answer 内容
	RAGStats       map[string]interface{}      `json:"rag_stats"`                   // RAG检索统计数据，包含知识库搜索、文档检索(含完整分片信息)、性能等统计信息
	FileName       string                      `json:"file_name,omitempty"`         // 关联文件名
	DocumentName   string                      `json:"document_name,omitempty"`     // 关联文档名称（文件或 Wiki）
	ProcessRecords []*model.MessageProcessStep `json:"process_records"`             // 过程记录（技能运行步骤）
	ResearchTrigger *ResearchTriggerInfo       `json:"research_trigger,omitempty"`  // 邮件/Webhook 触发摘要
}

// ResearchTriggerInfo 是邮件/Webhook 触发的研究运行摘要，随消息一并返回供前端渲染触发卡片。
type ResearchTriggerInfo struct {
	TriggerType   string `json:"trigger_type"`
	TriggeredAt   int64  `json:"triggered_at"`
	TaskName      string `json:"task_name"`
	Subject       string `json:"subject,omitempty"`
	Sender        string `json:"sender,omitempty"`
	Payload       string `json:"payload"`
	PayloadFormat string `json:"payload_format"`
}

type MessageListRequest struct {
	Keyword        string `json:"keyword" form:"keyword" example:"gpt"`
	FileKeyword    string `json:"file_keyword" form:"file_keyword" example:"report"`
	FileID         int64  `json:"file_id" form:"file_id"`
	DocumentType   string `json:"document_type" form:"document_type" example:"file"`
	DocumentID     int64  `json:"document_id" form:"document_id" example:"0"`
	Offset         int    `json:"offset" form:"offset" example:"0"`
	Limit          int    `json:"limit" form:"limit" example:"10"`
	Direction      string `json:"direction" form:"direction" example:"desc"`
	ThinkingMode   *int   `json:"thinking_mode" form:"thinking_mode" example:"1"`
	ResponseStatus *int   `json:"response_status" form:"response_status" example:"1"`
	// KnowledgeTypes 知识类型筛选，多选逗号分隔（如 3,4,5）。前端筛选选项与取值映射：
	// 全部=不传；指定内容=3,4,7；知识文档=1；动态知识=6；知识文档+动态知识=5；
	// 知识文档+知识图谱=8；知识文档+动态知识+知识图谱=9；联网搜索=2。
	// 取值语义见 model/message.go 的 KnowledgeType* 常量注释。
	KnowledgeTypes []int  `json:"knowledge_type" form:"knowledge_type" collection_format:"csv" example:"3,4,5"`
	StartDate      *int64 `json:"start_date" form:"start_date" example:"1640995200"`
	EndDate        *int64 `json:"end_date" form:"end_date" example:"1641081600"`
	AgentID        *int64 `json:"agent_id" example:"1"`
	Source         string `json:"source" form:"source" example:"h5,api"`
	// BeforeID / AfterID 会话消息游标（仅 /api/conversations/:id/messages 使用）：
	// 传任一参数表示按 message id 取相邻消息，忽略 offset 分页，limit 缺省 1。
	// before_id 返回 id 更小的一条（上一条），after_id 返回 id 更大的一条（下一条）。
	// HashID 由 middleware.RequestDecoder 统一解码（见 hashids.DefaultIDFieldMatcher），
	// 这里按数字声明即可，客户端可直接传 HashID。
	BeforeID *int64 `json:"before_id" form:"before_id" example:"ZTSbMU"`
	AfterID  *int64 `json:"after_id" form:"after_id" example:"ZTSbMU"`
}

type MessageListAllRequest struct {
	MessageListRequest
	UID string `json:"uid" form:"uid" example:"ccuasQ"`
}

// convertToEnhancedMessages 将普通消息转换为增强消息
func convertToEnhancedMessages(messages []*model.Message, fileMap, wikiMap map[int64]string) []*EnhancedMessage {
	enhancedMessages := make([]*EnhancedMessage, len(messages))

	for i, msg := range messages {
		enhanced := &EnhancedMessage{
			Message:        msg,
			MessageType:    msg.GetMessageType(),
			ProcessRecords: []*model.MessageProcessStep{},
		}

		// 填充文件名
		if msg.FileID > 0 && fileMap != nil {
			enhanced.FileName = fileMap[msg.FileID]
		}
		if msg.DocumentType == model.DocumentTypeFile && msg.DocumentID > 0 && fileMap != nil {
			enhanced.FileName = fileMap[msg.DocumentID]
			enhanced.DocumentName = fileMap[msg.DocumentID]
		}
		if msg.DocumentType == model.DocumentTypeWiki && msg.DocumentID > 0 && wikiMap != nil {
			enhanced.DocumentName = wikiMap[msg.DocumentID]
		}

		// 根据消息类型解析内容
		switch enhanced.MessageType {
		case model.MessageTypeChat:
			// 解析聊天消息
			if parsedMsg, err := msg.ParseChatMessage(); err == nil {
				enhanced.ParsedMessage = parsedMsg
			} else {
				enhanced.ParsedMessage = msg.Message // 解析失败时返回原始内容
			}
			enhanced.ParsedAnswer = msg.Answer // 聊天消息的 answer 就是文本

		case model.MessageTypeWorkflow:
			// 解析工作流消息
			if parsedParams, err := msg.ParseWorkflowParameters(); err == nil {
				enhanced.ParsedMessage = parsedParams
			} else {
				enhanced.ParsedMessage = msg.Message // 解析失败时返回原始内容
			}

			if parsedOutput, err := msg.ParseWorkflowOutput(); err == nil {
				enhanced.ParsedAnswer = parsedOutput
			} else {
				enhanced.ParsedAnswer = msg.Answer // 解析失败时返回原始内容
			}
		}

		// 解析RAG统计数据
		if msg.RAGStats != "" {
			if ragStatsData, err := parseRAGStats(msg.RAGStats); err == nil {
				enhanced.RAGStats = ragStatsData
			}
			// 解析失败时RAGStats保持为nil，不影响其他字段
		}

		enhancedMessages[i] = enhanced
	}

	return enhancedMessages
}

func attachProcessRecords(enhancedMessages []*EnhancedMessage, processRecordMap map[int64][]*model.MessageProcessStep) {
	if len(enhancedMessages) == 0 || len(processRecordMap) == 0 {
		return
	}
	for _, enhanced := range enhancedMessages {
		if enhanced == nil || enhanced.Message == nil {
			continue
		}
		if records, exists := processRecordMap[enhanced.Message.ID]; exists {
			enhanced.ProcessRecords = records
		}
	}
}

// attachResearchTriggers 按消息精确派生邮件/Webhook 触发摘要：
// message.ID → agent_runs.message_id → agent_runs.run_id → research_runs.agent_run_id；
// 运行尚未把 agent_run_id 写回 research_runs 时，回退用 messages.request_id 匹配 research_runs.request_id。
// 只查本批消息关联的 run，全部用 GORM 参数绑定，不新增联表迁移。
func attachResearchTriggers(ctx context.Context, enhancedMessages []*EnhancedMessage, eid int64) {
	if model.DB == nil || len(enhancedMessages) == 0 {
		return
	}
	messageIDs := make([]int64, 0, len(enhancedMessages))
	requestIDs := make([]string, 0, len(enhancedMessages))
	for _, em := range enhancedMessages {
		if em == nil || em.Message == nil {
			continue
		}
		if em.ID > 0 {
			messageIDs = append(messageIDs, em.ID)
		}
		if rid := strings.TrimSpace(em.RequestId); rid != "" {
			requestIDs = append(requestIDs, rid)
		}
	}

	runIDByMessage := make(map[int64]string)
	var runs []model.ResearchRunRecord
	if len(messageIDs) > 0 {
		var agentRuns []model.AgentRun
		if err := model.DB.WithContext(ctx).
			Where("eid = ? AND message_id IN ?", eid, messageIDs).Find(&agentRuns).Error; err != nil {
			logger.Warnf(ctx, "attachResearchTriggers query agent_runs failed: %v", err)
		} else {
			agentRunIDs := make([]string, 0, len(agentRuns))
			for _, ar := range agentRuns {
				runIDByMessage[ar.MessageID] = ar.RunID
				agentRunIDs = append(agentRunIDs, ar.RunID)
			}
			if len(agentRunIDs) > 0 {
				var byAgentRun []model.ResearchRunRecord
				if err := model.DB.WithContext(ctx).
					Where("eid = ? AND agent_run_id IN ?", eid, agentRunIDs).Find(&byAgentRun).Error; err != nil {
					logger.Warnf(ctx, "attachResearchTriggers query research_runs failed: %v", err)
				} else {
					runs = append(runs, byAgentRun...)
				}
			}
		}
	}
	if len(requestIDs) > 0 {
		var byRequestID []model.ResearchRunRecord
		if err := model.DB.WithContext(ctx).
			Where("eid = ? AND request_id IN ?", eid, requestIDs).Find(&byRequestID).Error; err != nil {
			logger.Warnf(ctx, "attachResearchTriggers query research_runs by request_id failed: %v", err)
		} else {
			runs = append(runs, byRequestID...)
		}
	}
	if len(runs) == 0 {
		return
	}

	// agentRunID / requestID → run（仅 email/webhook，且只保留每个 message 最新的一条）
	type runInfo struct {
		TriggerType string
		TriggeredAt int64
		TaskID      int64
		Payload     string
	}
	latestByAgentRun := make(map[string]runInfo)
	latestByRequestID := make(map[string]runInfo)
	for _, run := range runs {
		if run.TriggerType != model.ResearchTriggerSourceEmail && run.TriggerType != model.ResearchTriggerSourceWebhook {
			continue
		}
		info := runInfo{
			TriggerType: run.TriggerType,
			TriggeredAt: run.ScheduledAt,
			TaskID:      run.TaskID,
			Payload:     string(run.ContextHint),
		}
		if agentRunID := strings.TrimSpace(run.AgentRunID); agentRunID != "" {
			if prev, ok := latestByAgentRun[agentRunID]; !ok || info.TriggeredAt > prev.TriggeredAt {
				latestByAgentRun[agentRunID] = info
			}
		}
		if requestID := strings.TrimSpace(run.RequestID); requestID != "" {
			if prev, ok := latestByRequestID[requestID]; !ok || info.TriggeredAt > prev.TriggeredAt {
				latestByRequestID[requestID] = info
			}
		}
	}
	if len(latestByAgentRun) == 0 && len(latestByRequestID) == 0 {
		return
	}

	// 批量取任务名
	taskIDs := make([]int64, 0, len(latestByAgentRun)+len(latestByRequestID))
	for _, info := range latestByAgentRun {
		taskIDs = append(taskIDs, info.TaskID)
	}
	for _, info := range latestByRequestID {
		taskIDs = append(taskIDs, info.TaskID)
	}
	taskNameByID := make(map[int64]string)
	taskStringIDByID := make(map[int64]string)
	var tasks []model.ResearchTaskRecord
	if err := model.DB.WithContext(ctx).Select("id, task_id, name").Where("id IN ?", taskIDs).Find(&tasks).Error; err == nil {
		for _, task := range tasks {
			taskNameByID[task.ID] = task.Name
			taskStringIDByID[task.ID] = task.TaskID
		}
	}

	// 邮件入向：按 task 维度批量取留档，补真实发件人。留档无 run 外键，按 task 关联。
	taskStringIDs := make([]string, 0, len(taskStringIDByID))
	for _, tid := range taskStringIDByID {
		taskStringIDs = append(taskStringIDs, tid)
	}
	var inboundRows []model.ResearchInboundMessage
	if len(taskStringIDs) > 0 {
		if err := model.DB.WithContext(ctx).
			Where("eid = ? AND task_id IN ?", eid, taskStringIDs).Find(&inboundRows).Error; err != nil {
			logger.Warnf(ctx, "attachResearchTriggers query inbound messages failed: %v", err)
		}
	}
	inboundByTask := make(map[string][]model.ResearchInboundMessage)
	for _, row := range inboundRows {
		inboundByTask[row.TaskID] = append(inboundByTask[row.TaskID], row)
	}

	for _, em := range enhancedMessages {
		if em == nil || em.Message == nil {
			continue
		}
		info, ok := latestByAgentRun[runIDByMessage[em.ID]]
		if !ok {
			// 运行中 research_runs.agent_run_id 还没回写，用 message.request_id 精确匹配。
			info, ok = latestByRequestID[strings.TrimSpace(em.RequestId)]
		}
		if !ok {
			continue
		}
		trigger := &ResearchTriggerInfo{
			TriggerType:   info.TriggerType,
			TriggeredAt:   info.TriggeredAt,
			TaskName:      taskNameByID[info.TaskID],
			Payload:       info.Payload,
			PayloadFormat: "text",
		}
		if info.TriggerType == model.ResearchTriggerSourceWebhook {
			trigger.PayloadFormat = "json"
		} else {
			// 邮件：ContextHint = subject + "\n" + text，尝试拆出首行作为 subject。
			if idx := strings.Index(info.Payload, "\n"); idx >= 0 {
				trigger.Subject = strings.TrimSpace(info.Payload[:idx])
				trigger.Payload = strings.TrimSpace(info.Payload[idx+1:])
			}
			// 用留档补全真实发件人（同任务下按正文/主题匹配最近一条）
			tid := taskStringIDByID[info.TaskID]
			for _, row := range inboundByTask[tid] {
				if row.Text == model.LongText(trigger.Payload) ||
					(trigger.Subject != "" && strings.HasPrefix(string(row.Text), trigger.Subject)) {
					trigger.Sender = row.SenderEmail
					if trigger.Subject == "" {
						trigger.Subject = row.Subject
					}
					break
				}
			}
		}
		em.ResearchTrigger = trigger
	}
}

func buildEnhancedMessages(messages []*model.Message, fileMap, wikiMap map[int64]string, processRecordMap map[int64][]*model.MessageProcessStep) []*EnhancedMessage {
	enhancedMessages := convertToEnhancedMessages(messages, fileMap, wikiMap)
	attachProcessRecords(enhancedMessages, processRecordMap)
	return enhancedMessages
}

func buildEnhancedMessagesWithTriggers(ctx context.Context, messages []*model.Message, fileMap, wikiMap map[int64]string, processRecordMap map[int64][]*model.MessageProcessStep, eid int64) []*EnhancedMessage {
	enhancedMessages := convertToEnhancedMessages(messages, fileMap, wikiMap)
	attachProcessRecords(enhancedMessages, processRecordMap)
	attachResearchTriggers(ctx, enhancedMessages, eid)
	return enhancedMessages
}

func convertToolCallToProcessRecord(toolCall *model.MessageToolCall) *model.MessageProcessStep {
	if toolCall == nil {
		return nil
	}

	status := toolCall.Status
	if status == "" {
		status = model.ToolCallStatusPending
	}

	stepTimestamp := toolCall.CreatedTime / 1000
	if stepTimestamp <= 0 {
		stepTimestamp = toolCall.UpdatedTime / 1000
	}
	if stepTimestamp <= 0 {
		stepTimestamp = time.Now().Unix()
	}

	stepMessage := fmt.Sprintf("工具 %s 执行状态: %s", toolCall.FunctionName, status)
	if toolCall.FunctionName == "" {
		stepMessage = fmt.Sprintf("工具调用状态: %s", status)
	}

	record := &model.MessageProcessStep{
		Eid:           toolCall.Eid,
		MessageID:     toolCall.MessageID,
		StepCode:      "tool_call",
		Name:          "工具调用",
		Status:        status,
		Message:       stepMessage,
		StepTimestamp: stepTimestamp,
		BaseModel: model.BaseModel{
			CreatedTime: toolCall.CreatedTime,
			UpdatedTime: toolCall.UpdatedTime,
		},
	}

	toolData := map[string]interface{}{
		"message_tool_call_id": toolCall.ID,
		"tool_name":            toolCall.ToolName,
		"tool_call_id":         toolCall.ToolCallID,
		"function_name":        toolCall.FunctionName,
		"arguments":            toolCall.Arguments,
		"status":               toolCall.Status,
		"result":               toolCall.Result,
		"error_msg":            toolCall.ErrorMsg,
		"duration_ms":          toolCall.DurationMs,
		"skill_name":           toolCall.SkillName,
		"turn_number":          toolCall.TurnNumber,
		"channel_id":           toolCall.ChannelID,
		"model_name":           toolCall.ModelName,
	}
	if err := record.SetDataMap(toolData); err != nil {
		record.Data = ""
	}
	return record
}

func mergeProcessRecordsWithToolCalls(processRecordMap map[int64][]*model.MessageProcessStep, toolCallMap map[int64][]*model.MessageToolCall) map[int64][]*model.MessageProcessStep {
	merged := make(map[int64][]*model.MessageProcessStep, len(processRecordMap)+len(toolCallMap))
	for messageID, records := range processRecordMap {
		if len(records) == 0 {
			continue
		}
		merged[messageID] = append(merged[messageID], records...)
	}

	for messageID, toolCalls := range toolCallMap {
		for _, toolCall := range toolCalls {
			record := convertToolCallToProcessRecord(toolCall)
			if record == nil {
				continue
			}
			merged[messageID] = append(merged[messageID], record)
		}
	}

	for messageID := range merged {
		records := merged[messageID]
		sort.SliceStable(records, func(i, j int) bool {
			left := records[i]
			right := records[j]
			if left == nil {
				return false
			}
			if right == nil {
				return true
			}
			if left.StepTimestamp != right.StepTimestamp {
				return left.StepTimestamp < right.StepTimestamp
			}
			if left.CreatedTime != right.CreatedTime {
				return left.CreatedTime < right.CreatedTime
			}
			return left.ID < right.ID
		})
		merged[messageID] = records
	}

	return merged
}

func parseConversationIDParam(rawID string) (int64, error) {
	return hashids.TryParseID(rawID)
}

// @Summary Get messages by agent
// @Description Get messages between user and specific agent with pagination and keyword search. 返回的消息包含RAG检索统计数据（如果存在）
// @Tags Message
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param agent_id path int true "Agent ID"
// @Param keyword query string false "Search keyword"
// @Param file_id query int false "Legacy file ID filter"
// @Param document_type query string false "Document type filter" Enums(file,wiki)
// @Param document_id query int false "Document ID filter"
// @Param offset query int false "Pagination offset" default(0)
// @Param limit query int false "Pagination limit" default(10)
// @Success 200 {object} model.CommonResponse{data=MessagesResponse} "Success"
// @Router /api/agents/{agent_id}/messages [get]
func GetMessagesByUserAndAgent(c *gin.Context) {
	agent_id, err := strconv.ParseInt(c.Param("agent_id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(nil))
		return
	}

	var messageListRequest MessageListRequest
	if err := c.ShouldBindQuery(&messageListRequest); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	userId := config.GetUserId(c)
	eid := config.GetEID(c)
	var count int64
	var messages []*model.Message
	if messageListRequest.DocumentID > 0 && messageListRequest.DocumentType != "" {
		count, messages, err = model.GetMessagesByUserAndAgentWithDocument(
			eid, userId, agent_id,
			messageListRequest.Keyword, messageListRequest.DocumentType, messageListRequest.DocumentID,
			session.GetVisitorID(c), messageListRequest.Limit, messageListRequest.Offset)
	} else {
		count, messages, err = model.GetMessagesByUserAndAgentWithVisitor(
			eid, userId, agent_id,
			messageListRequest.Keyword, messageListRequest.FileID, session.GetVisitorID(c), messageListRequest.Limit, messageListRequest.Offset)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}

	// 批量获取文件名，避免 N+1 查询
	fileMap := make(map[int64]string)
	var targetFileIDs []int64
	for _, msg := range messages {
		if msg.FileID > 0 {
			targetFileIDs = append(targetFileIDs, msg.FileID)
		}
	}
	if len(targetFileIDs) > 0 {
		var files []model.File
		if err := model.DB.Select("id, path").Where("id IN ?", targetFileIDs).Find(&files).Error; err == nil {
			for _, f := range files {
				fileMap[f.ID] = model.ExtractSimpleFileName(f.Path)
			}
		}
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(&MessagesResponse{
		Count:    count,
		Messages: convertToEnhancedMessages(messages, fileMap, nil),
	}))
}

// @Summary Get messages by user and agent
// @Description 普通用户仅可查看自己的消息，企业管理员可查看本企业用户的消息。支持分页和关键词搜索，返回内容包含 RAG 检索统计数据（如果存在）。
// @Tags Message
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param agent_id path int true "Agent ID"
// @Param user_id path int true "User ID"
// @Param keyword query string false "Search keyword"
// @Param file_id query int false "File ID filter"
// @Param offset query int false "Pagination offset" default(0)
// @Param limit query int false "Pagination limit" default(10)
// @Success 200 {object} model.CommonResponse{data=MessagesResponse} "Success"
// @Failure 403 {object} model.CommonResponse "Forbidden"
// @Router /api/users/{user_id}/agents/{agent_id}/messages [get]
func GetUserMessages(c *gin.Context) {
	agent_id, err := strconv.ParseInt(c.Param("agent_id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(nil))
		return
	}

	user_id, err := strconv.ParseInt(c.Param("user_id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(nil))
		return
	}
	user, err := model.GetUserByID(user_id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}

	if user.Eid != config.GetEID(c) || (!model.IsAdmin(config.GetUserRole(c)) && config.GetUserId(c) != user_id) {
		c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(nil))
		return
	}

	var messageListRequest MessageListRequest
	if err := c.ShouldBindQuery(&messageListRequest); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	eid := config.GetEID(c)
	count, messages, err := model.GetMessagesByUserAndAgentWithVisitor(
		eid, user_id, agent_id,
		messageListRequest.Keyword, messageListRequest.FileID, session.GetVisitorID(c), messageListRequest.Limit, messageListRequest.Offset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}

	// 批量获取文件名，避免 N+1 查询
	fileMap := make(map[int64]string)
	var targetFileIDs []int64
	for _, msg := range messages {
		if msg.FileID > 0 {
			targetFileIDs = append(targetFileIDs, msg.FileID)
		}
	}
	if len(targetFileIDs) > 0 {
		var files []model.File
		if err := model.DB.Select("id, path").Where("id IN ?", targetFileIDs).Find(&files).Error; err == nil {
			for _, f := range files {
				fileMap[f.ID] = model.ExtractSimpleFileName(f.Path)
			}
		}
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(&MessagesResponse{
		Count:    count,
		Messages: convertToEnhancedMessages(messages, fileMap, nil),
	}))
}

// @Summary Get messages by conversation ID
// @Description Get message list by conversation ID with pagination and keyword search. 返回的消息包含RAG检索统计数据（如果存在）
// @Tags Message
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param conversation_id path int true "Conversation ID"
// @Param keyword query string false "Search keyword"
// @Param offset query int false "Pagination offset" default(0)
// @Param limit query int false "Pagination limit" default(10)
// @Param direction query string false "Direction (desc=newest first, asc=oldest first)" default(desc)
// @Param before_id query string false "Cursor: 取 id 小于该值的一条（上一条），支持 HashID 或数字，传此参数时忽略 offset/direction" example(ZTSbMU)
// @Param after_id query string false "Cursor: 取 id 大于该值的一条（下一条），支持 HashID 或数字，传此参数时忽略 offset/direction" example(ZTSbMU)
// @Success 200 {object} model.CommonResponse{data=MessagesResponse} "Success"
// @Router /api/conversations/{conversation_id}/messages [get]
func GetMessagesByConversation(c *gin.Context) {
	conversation_id, err := parseConversationIDParam(c.Param("conversation_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	var messageListRequest MessageListRequest
	if err := c.ShouldBindQuery(&messageListRequest); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	// 默认 desc 取最新 N 条（ORDER BY id DESC），返回前反转保证前端收到正序。
	// 注意：反转必须在 fileMap/processRecordMap 等后续处理之前执行，
	// 否则增强消息的顺序会与最终返回不一致。
	if messageListRequest.Direction == "" {
		messageListRequest.Direction = "desc"
	}

	eid := config.GetEID(c)
	var messages []*model.Message
	var count int64

	// 游标模式：按 message id 取会话内相邻消息（上一条 / 下一条）。
	// 详情抽屉翻页只需 1 条，避免前端为了翻页拉取整段会话。
	// HashID 参数已由 middleware.RequestDecoder 解码为数字，这里直接用。
	cursorDirection := ""
	if messageListRequest.BeforeID != nil && *messageListRequest.BeforeID > 0 {
		cursorDirection = "before"
	} else if messageListRequest.AfterID != nil && *messageListRequest.AfterID > 0 {
		cursorDirection = "after"
	}

	// 部分访客/API 提问人的消息存在、但 conversations 表无对应会话记录，
	// 游标翻页若做会话归属校验会误报 404，因此此前跳过校验；但底层查询仅按
	// eid + conversation_id 过滤，导致普通用户可用裸数字 conversation_id 枚举读取他人消息。
	// 修复：非管理员在游标查询中追加 user_id/visitor_id 归属约束（管理员后台翻页放行）。
	// 非游标分支（用户拉取自己的会话历史）保留原有归属校验不变。
	if cursorDirection == "" {
		var getConversation func() error
		if common.IsAdmin(c) {
			getConversation = func() error {
				_, err := model.AdminGetConversationByID(eid, conversation_id)
				return err
			}
		} else {
			getConversation = func() error {
				_, err := model.GetConversationByIDWithVisitor(eid, config.GetUserId(c), conversation_id, session.GetVisitorID(c))
				return err
			}
		}

		if err := getConversation(); err != nil {
			c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
			return
		}
	}

	if cursorDirection != "" {
		cursorLimit := messageListRequest.Limit
		if cursorLimit <= 0 {
			cursorLimit = 1
		}
		var scope []model.MessageOwnerScope
		if !common.IsAdmin(c) {
			scope = append(scope, model.MessageOwnerScope{
				UserID:    config.GetUserId(c),
				VisitorID: session.GetVisitorID(c),
			})
		}
		if cursorDirection == "before" {
			messages, err = model.GetMessagesByConversationIDWithDirectionBefore(eid, conversation_id, *messageListRequest.BeforeID, cursorLimit, "desc", scope...)
		} else {
			messages, err = model.GetMessagesByConversationIDWithDirectionAfter(eid, conversation_id, *messageListRequest.AfterID, cursorLimit, "asc", scope...)
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
			return
		}
		count = int64(len(messages))
	} else {
		// 传递方向参数到模型层
		count, messages, err = model.GetMessagesByConversationIDWithDirectionWithVisitor(
			eid, conversation_id, 0,
			messageListRequest.Keyword, session.GetVisitorID(c), messageListRequest.Limit, messageListRequest.Offset,
			messageListRequest.Direction)

		if err != nil {
			c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
			return
		}

		// desc 取数后反转，前端始终收到正序（最早的消息在前）。
		// 反转必须在增强消息构建之前执行，以保证 fileMap/processRecordMap 与消息顺序一致。
		if messageListRequest.Direction == "desc" {
			for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
				messages[i], messages[j] = messages[j], messages[i]
			}
		}
	}

	// 批量获取文件名，避免 N+1 查询
	fileMap := make(map[int64]string)
	var targetFileIDs []int64
	for _, msg := range messages {
		if msg.FileID > 0 {
			targetFileIDs = append(targetFileIDs, msg.FileID)
		}
	}
	if len(targetFileIDs) > 0 {
		var files []model.File
		if err := model.DB.Select("id, path").Where("id IN ?", targetFileIDs).Find(&files).Error; err == nil {
			for _, f := range files {
				fileMap[f.ID] = model.ExtractSimpleFileName(f.Path)
			}
		}
	}

	messageIDs := make([]int64, 0, len(messages))
	for _, msg := range messages {
		if msg != nil && msg.ID > 0 {
			messageIDs = append(messageIDs, msg.ID)
		}
	}
	processRecordMap := map[int64][]*model.MessageProcessStep{}
	if len(messageIDs) > 0 {
		processRecordMap, err = model.GetMessageProcessStepsByMessageIDs(eid, messageIDs)
		if err != nil {
			logger.Warnf(c.Request.Context(), "GetMessageProcessStepsByMessageIDs failed: %v", err)
			processRecordMap = map[int64][]*model.MessageProcessStep{}
		}
	}
	toolCallMap := map[int64][]*model.MessageToolCall{}
	if len(messageIDs) > 0 {
		toolCallMap, err = model.GetMessageToolCallsByMessageIDs(eid, messageIDs)
		if err != nil {
			logger.Warnf(c.Request.Context(), "GetMessageToolCallsByMessageIDs failed: %v", err)
			toolCallMap = map[int64][]*model.MessageToolCall{}
		}
	}
	processRecordMap = mergeProcessRecordsWithToolCalls(processRecordMap, toolCallMap)

	enhancedMessages := buildEnhancedMessagesWithTriggers(c.Request.Context(), messages, fileMap, nil, processRecordMap, eid)

	c.JSON(http.StatusOK, model.Success.ToResponse(&MessagesResponse{
		Count:    count,
		Messages: enhancedMessages,
	}))
}

// GetMessageByID godoc
// @Summary 获取单条消息记录
// @Description 根据消息ID获取单条消息记录
// @Tags 消息
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "消息ID"
// @Success 200 {object} model.CommonResponse{data=model.Message} "Success"
// @Router /api/messages/{id} [get]
func GetMessageByID(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(nil))
		return
	}

	eid := config.GetEID(c)
	userID := config.GetUserId(c)

	message, err := model.GetMessageByID(eid, id)
	if err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
		return
	}

	// 验证用户权限，确保用户只能访问自己的消息
	if message.UserID != userID && !common.IsAdmin(c) {
		c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(nil))
		return
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(message))
}

// DeleteMessageByID godoc
// @Summary 删除单条消息
// @Description 删除用户自己的一条消息（问题与回答在同一条记录中，一并删除），用于"编辑并重新发送"时先移除原轮次。仅本人或管理员可删。
// @Tags 消息
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "消息ID"
// @Success 200 {object} model.CommonResponse "Success"
// @Router /api/messages/{id} [delete]
func DeleteMessageByID(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(nil))
		return
	}

	eid := config.GetEID(c)
	userID := config.GetUserId(c)

	message, err := model.GetMessageByID(eid, id)
	if err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
		return
	}

	// 只能删除自己的消息，管理员除外
	if message.UserID != userID && !common.IsAdmin(c) {
		c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(nil))
		return
	}

	if err := model.DeleteMessage(eid, id); err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(nil))
}

// MessageStatsRequest 消息统计请求参数
type MessageStatsRequest struct {
	StartDate int64  `json:"start_date" form:"start_date" binding:"required"` // 开始日期时间戳
	EndDate   int64  `json:"end_date" form:"end_date" binding:"required"`     // 结束日期时间戳
	AgentID   *int64 `json:"agent_id" form:"agent_id"`                        // Agent ID 筛选
	Source    string `json:"source" form:"source"`                            // 来源筛选，多选用逗号分隔
}

// GetMessageStatsSum godoc
// @Summary 获取消息统计汇总数据
// @Description 根据日期范围获取消息统计汇总数据
// @Tags Message
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param start_date query int64 true "开始日期时间戳"
// @Param end_date query int64 true "结束日期时间戳"
// @Param source query string false "来源筛选，多选用逗号分隔（如：h5,api,console）"
// @Success 200 {object} model.CommonResponse{data=model.MessageStatsSummary} "Success"
// @Router /api/message_stats/sum [get]
func GetMessageStatsSum(c *gin.Context) {
	var req MessageStatsRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	eid := config.GetEID(c)

	startDate := time.Unix(req.StartDate, 0)
	endDate := time.Unix(req.EndDate, 0)

	var sources []string
	if req.Source != "" {
		for _, s := range strings.Split(req.Source, ",") {
			s = strings.TrimSpace(s)
			if s != "" {
				sources = append(sources, s)
			}
		}
	}

	stats, err := model.SumStatsByAgentDateRangeAndSource(eid, req.AgentID, startDate, endDate, sources)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(stats))
}

// GetMessagesList 获取消息列表
// @Summary 获取消息列表
// @Description 获取消息列表，支持关键词、思考方式、回答状态、知识类型、日期范围、来源筛选，支持排序
// @Tags Message
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param keyword query string false "搜索关键词，仅匹配提问内容"
// @Param uid query string false "提问人 UID（HashID），精确筛选"
// @Param file_keyword query string false "文件名搜索关键词，支持模糊搜索匹配的文件"
// @Param offset query int false "分页偏移量" default(0)
// @Param limit query int false "分页大小" default(10)
// @Param direction query string false "排序方向" Enums(desc,asc) default("desc") "desc=从新到旧，asc=从旧到新"
// @Param thinking_mode query int false "思考方式" Enums(1,2) "1=快速回答，2=深度思考"
// @Param response_status query int false "回答状态" Enums(1,2) "1=正常回答，2=拒答/超纲回复"
// @Param knowledge_type query int false "知识类型，多选用逗号分隔（如 3,4,5）" Enums(1,2,3,4,5,6,7,8,9,10) "1=知识文档(全部知识库)，2=联网搜索，3=指定知识库/空间，4=单文件，5=知识文档+动态知识，6=动态知识(全部Wiki)，7=指定Wiki，8=知识文档+知识图谱，9=知识文档+动态知识+知识图谱，10=其他组合"
// @Param start_date query int64 false "开始日期时间戳（秒或毫秒）"
// @Param end_date query int64 false "结束日期时间戳（秒或毫秒）"
// @Param agent_id query int64 false "Agent ID 筛选"
// @Param source query string false "来源筛选，多选用逗号分隔（如：h5,api,console）"
// @Success 200 {object} model.CommonResponse{data=MessagesResponse} "Success"
// @Router /api/messages/list [get]
func GetMessagesList(c *gin.Context) {
	var messageListRequest MessageListAllRequest
	if err := c.ShouldBindQuery(&messageListRequest); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	// 设置默认方向为从新到旧
	if messageListRequest.Direction == "" {
		messageListRequest.Direction = "desc"
	}

	// 手动解码 agent_id HashID（防止 RequestDecoder 未能正确解码的情况）
	// 同时处理 ShouldBindQuery 解析失败的情况（agent_id 为 HashID 字符串时会导致绑定失败）
	if agentIDStr := c.Query("agent_id"); agentIDStr != "" {
		if id, err := hashids.TryParseID(agentIDStr); err == nil {
			messageListRequest.AgentID = &id
		}
	}
	var userID *int64
	if messageListRequest.UID != "" {
		id, err := hashids.Decode(messageListRequest.UID)
		if err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("invalid uid")))
			return
		}
		userID = &id
	}

	eid := config.GetEID(c)
	var fileIDs []int64
	if messageListRequest.FileKeyword != "" {
		// 执行文件名搜索逻辑
		esClient := elasticsearch.GetGlobalClient()
		if esClient != nil && !esClient.IsDisabled() {
			// 创建文件搜索服务
			esSearchService := elasticsearch.NewFileNameSearchService(esClient, model.DB)
			// 构建搜索请求
			searchReq := &elasticsearch.FileNameSearchRequest{
				Query: messageListRequest.FileKeyword,
				TopK:  1000, // 搜索足够多的文件 ID
			}
			// 执行搜索
			response, err := esSearchService.Search(eid, searchReq)
			if err != nil {
				logger.SysLogf("GetMessagesList 文件名 ES 搜索失败: eid=%d, query=%s, err=%v", eid, messageListRequest.FileKeyword, err)
			} else if len(response.Results) > 0 {
				for _, res := range response.Results {
					fileIDs = append(fileIDs, res.FileID)
				}
			}
		}

		// 如果 ES 没搜到或报错，尝试数据库降级搜索（仅当 fileIDs 为空时）
		if len(fileIDs) == 0 {
			var files []model.File
			// 数据库 LIKE 搜索
			if err := model.DB.Where("eid = ? AND is_deleted = ? AND path LIKE ?", eid, false, "%"+messageListRequest.FileKeyword+"%").Limit(1000).Find(&files).Error; err == nil {
				for _, f := range files {
					fileIDs = append(fileIDs, f.ID)
				}
			}
		}

		// 如果最终还是没搜到匹配的文件，说明该文件名下没有消息，直接返回空
		if len(fileIDs) == 0 {
			c.JSON(http.StatusOK, model.Success.ToResponse(&MessagesResponse{
				Count:    0,
				Messages: []*EnhancedMessage{},
			}))
			return
		}
	}

	// 解析 source 参数（多选，逗号分隔）
	var sources []string
	if messageListRequest.Source != "" {
		for _, s := range strings.Split(messageListRequest.Source, ",") {
			s = strings.TrimSpace(s)
			if s != "" {
				sources = append(sources, s)
			}
		}
	}

	count, messages, err := model.GetMessagesList(
		eid,
		messageListRequest.Keyword,
		messageListRequest.ThinkingMode,
		messageListRequest.ResponseStatus,
		messageListRequest.KnowledgeTypes,
		messageListRequest.StartDate,
		messageListRequest.EndDate,
		messageListRequest.Direction,
		messageListRequest.Limit,
		messageListRequest.Offset,
		messageListRequest.AgentID,
		fileIDs,
		sources,
		userID,
	)

	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}

	// 批量获取文件名，避免 N+1 查询
	fileMap := make(map[int64]string)
	var targetFileIDs []int64
	for _, msg := range messages {
		if msg.DocumentType == model.DocumentTypeFile && msg.DocumentID > 0 {
			targetFileIDs = append(targetFileIDs, msg.DocumentID)
		}
	}
	if len(targetFileIDs) > 0 {
		var files []model.File
		if err := model.DB.Select("id, path").Where("id IN ?", targetFileIDs).Find(&files).Error; err == nil {
			for _, f := range files {
				fileMap[f.ID] = model.ExtractSimpleFileName(f.Path)
			}
		}
	}
	wikiMap := make(map[int64]string)
	var targetWikiPageIDs []int64
	for _, msg := range messages {
		if msg.DocumentType == model.DocumentTypeWiki && msg.DocumentID > 0 {
			targetWikiPageIDs = append(targetWikiPageIDs, msg.DocumentID)
		}
	}
	if len(targetWikiPageIDs) > 0 {
		var pages []model.WikiPage
		if err := model.DB.Select("id, title").Where("eid = ? AND id IN ?", eid, targetWikiPageIDs).Find(&pages).Error; err == nil {
			for _, page := range pages {
				wikiMap[page.ID] = page.Title
			}
		}
	}

	messageIDs := make([]int64, 0, len(messages))
	for _, msg := range messages {
		if msg != nil && msg.ID > 0 {
			messageIDs = append(messageIDs, msg.ID)
		}
	}
	processRecordMap := map[int64][]*model.MessageProcessStep{}
	if len(messageIDs) > 0 {
		processRecordMap, err = model.GetMessageProcessStepsByMessageIDs(eid, messageIDs)
		if err != nil {
			logger.Warnf(c.Request.Context(), "GetMessageProcessStepsByMessageIDs failed: %v", err)
			processRecordMap = map[int64][]*model.MessageProcessStep{}
		}
	}
	toolCallMap := map[int64][]*model.MessageToolCall{}
	if len(messageIDs) > 0 {
		toolCallMap, err = model.GetMessageToolCallsByMessageIDs(eid, messageIDs)
		if err != nil {
			logger.Warnf(c.Request.Context(), "GetMessageToolCallsByMessageIDs failed: %v", err)
			toolCallMap = map[int64][]*model.MessageToolCall{}
		}
	}
	processRecordMap = mergeProcessRecordsWithToolCalls(processRecordMap, toolCallMap)

	enhancedMessages := buildEnhancedMessages(messages, fileMap, wikiMap, processRecordMap)

	c.JSON(http.StatusOK, model.Success.ToResponse(&MessagesResponse{
		Count:    count,
		Messages: enhancedMessages,
	}))
}

// GetMessageAIUploadFiles 获取消息关联的 AI 上传文件列表
// @Summary 获取消息输出文件
// @Description 获取指定消息关联的所有 AI 上传文件列表
// @Tags Message
// @Accept json
// @Produce json
// @Param id path int true "消息ID"
// @Success 200 {object} model.CommonResponse{data=[]model.UploadFile}
// @Router /api/messages/{id}/files [get]
// @Security BearerAuth
func GetMessageAIUploadFiles(c *gin.Context) {
	// 支持 HashID 和整数ID
	idStr := c.Param("id")
	messageID, err := hashids.TryParseID(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("无效的消息ID")))
		return
	}

	// 验证消息归属
	eid := config.GetEID(c)
	message, err := model.GetMessageByID(eid, messageID)
	if err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
		return
	}

	// 检查权限
	userID := config.GetUserId(c)
	if message.UserID != userID {
		c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(nil))
		return
	}

	// 获取文件列表
	files, err := model.GetAIUploadFilesByMessageID(messageID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	originRefIDs := make([]int64, 0, len(files))
	for _, file := range files {
		if file != nil && file.ID > 0 {
			originRefIDs = append(originRefIDs, file.ID)
		}
	}
	associatedFiles, err := model.GetFilesByOriginRefIDs(model.FileOriginTypeAIGenerated, originRefIDs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	fileMap := make(map[int64]model.File, len(associatedFiles))
	for _, file := range associatedFiles {
		fileMap[file.OriginRefID] = file
	}
	for _, outputFile := range files {
		if outputFile == nil {
			continue
		}
		outputFile.DownloadURL = outputFile.GetAIDownloadURL()
		outputFile.SignedDownloadURL = outputFile.GetAISignedDownloadURL(168 * time.Hour)
		if file, ok := fileMap[outputFile.ID]; ok {
			associated := file
			outputFile.File = &associated
		}
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(files))
}

// DownloadAIUploadFile 下载 AI 上传文件
// @Summary 下载 AI 上传文件
// @Description 下载指定的 AI 上传文件内容
// @Tags Message
// @Accept json
// @Produce octet-stream
// @Param id path int true "文件ID"
// @Success 200 {file} binary
// @Router /api/upload-files/{id}/download [get]
// @Security BearerAuth
func DownloadAIUploadFile(c *gin.Context) {
	// 支持 HashID 和整数ID
	idStr := c.Param("id")
	fileID, err := hashids.TryParseID(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("无效的文件ID")))
		return
	}

	// 获取文件记录
	file, err := model.GetAIUploadFileByID(fileID)
	if err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
		return
	}

	// 签名下载（支持无登录态访问或用户 token）
	downloadToken := strings.TrimSpace(c.Query("token"))
	if downloadToken != "" {
		requestedFileName := strings.TrimSpace(c.Param("filename"))
		expectedFileName := path.Base(strings.TrimSpace(file.FileName))
		if requestedFileName == "" {
			requestedFileName = expectedFileName
		}
		if path.Base(requestedFileName) != expectedFileName {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(errors.New("文件名不匹配")))
			return
		}

		// 尝试解析为用户 access token
		userID, userEid, jwtErr := jwt.UserParseJWT(downloadToken)
		if jwtErr == nil && userID > 0 && userEid > 0 {
			user := model.ValidateAccessToken(downloadToken)
			if user != nil && user.UserID == userID && user.Eid == file.Eid {
				serveUploadFile(c, file)
				return
			}
			// 用户存在但企业不匹配，直接拒绝
			if user != nil && user.Eid != file.Eid {
				c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(errors.New("无权访问该文件")))
				return
			}
			// user == nil: token 已失效，继续尝试 sandbox token
		}

		// 尝试解析为临时下载 token
		if err := sandboxdl.ValidateDownloadToken(downloadToken, file.ID, expectedFileName); err != nil {
			c.JSON(http.StatusUnauthorized, model.UnauthorizedError.ToResponse(err))
			return
		}
		serveUploadFile(c, file)
		return
	}

	// Bearer 鉴权下载（兼容旧逻辑）
	token := strings.TrimSpace(c.GetHeader("Authorization"))
	token = strings.TrimSpace(strings.TrimPrefix(token, "Bearer "))
	if token == "" {
		c.JSON(http.StatusUnauthorized, model.UnauthorizedError.ToResponse(nil))
		return
	}
	user, tokenEid, err := middleware.HandleTokenAuth(token, model.RoleGuestUser, c.Request.Context())
	if err != nil {
		c.JSON(http.StatusUnauthorized, model.UnauthorizedError.ToResponse(err))
		return
	}
	message, err := model.GetMessageByID(tokenEid, file.MessageID)
	if err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
		return
	}
	if message.UserID != user.UserID {
		c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(nil))
		return
	}

	serveUploadFile(c, file)
}

func serveUploadFile(c *gin.Context, file *model.UploadFile) {
	content, err := storage.StorageInstance.Load(file.Key)
	if err != nil {
		logger.Errorf(c.Request.Context(), "Failed to read file %s: %v", file.Key, err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
		return
	}

	// 设置下载头
	downloadName := path.Base(strings.TrimSpace(file.FileName))
	if downloadName == "" || downloadName == "." || downloadName == "/" {
		downloadName = "download.bin"
	}
	contentType := normalizeUploadFileContentType(file.MimeType, strings.ToLower(path.Ext(downloadName)))
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", downloadName))
	c.Header("Content-Type", contentType)
	c.Header("Content-Length", strconv.FormatInt(file.Size, 10))
	c.Data(http.StatusOK, contentType, content)
}
