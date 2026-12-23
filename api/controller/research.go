package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	researchsvc "github.com/53AI/53AIHub/service/research"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type ResearchTaskCreateRequest struct {
	AgentID             int64           `json:"agent_id"`
	Name                string          `json:"name" binding:"required"`
	Description         string          `json:"description"`
	ResearchScope       string          `json:"research_scope"`
	FocusTopics         []string        `json:"focus_topics"`
	Exclusions          []string        `json:"exclusions"`
	SkillName           string          `json:"skill_name"`
	TriggerSource       string          `json:"trigger_source"`
	TriggerConfig       json.RawMessage `json:"trigger_config"`
	TriggerBindingLabel string          `json:"trigger_binding_label,omitempty"`
	ScheduleType        string          `json:"schedule_type"`
	ScheduleConfig      json.RawMessage `json:"schedule_config"`
	Timezone            string          `json:"timezone"`
	TimeWindowConfig    json.RawMessage `json:"time_window_config"`
	ContextConfig       json.RawMessage `json:"context_config"`
	OutputConfig        json.RawMessage `json:"output_config"`
	NotificationConfig  json.RawMessage `json:"notification_config"`
}

type ResearchTaskUpdateRequest struct {
	AgentID            *int64           `json:"agent_id"`
	Name               *string          `json:"name"`
	Description        *string          `json:"description"`
	ResearchScope      *string          `json:"research_scope"`
	FocusTopics        *[]string        `json:"focus_topics"`
	Exclusions         *[]string        `json:"exclusions"`
	SkillName          *string          `json:"skill_name"`
	TriggerSource      *string          `json:"trigger_source"`
	TriggerConfig      *json.RawMessage `json:"trigger_config"`
	ScheduleType       *string          `json:"schedule_type"`
	ScheduleConfig     *json.RawMessage `json:"schedule_config"`
	Timezone           *string          `json:"timezone"`
	TimeWindowConfig   *json.RawMessage `json:"time_window_config"`
	ContextConfig      *json.RawMessage `json:"context_config"`
	OutputConfig       *json.RawMessage `json:"output_config"`
	NotificationConfig *json.RawMessage `json:"notification_config"`
}

type ResearchTaskResponse struct {
	TaskID              string          `json:"task_id"`
	AgentID             int64           `json:"agent_id"`
	Name                string          `json:"name"`
	Description         string          `json:"description"`
	ResearchScope       string          `json:"research_scope"`
	FocusTopics         json.RawMessage `json:"focus_topics"`
	Exclusions          json.RawMessage `json:"exclusions"`
	SkillName           string          `json:"skill_name"`
	SkillVersion        string          `json:"skill_version"`
	TriggerSource       string          `json:"trigger_source"`
	TriggerConfig       json.RawMessage `json:"trigger_config"`
	TriggerBindingLabel string          `json:"trigger_binding_label,omitempty"`
	ScheduleType        string          `json:"schedule_type"`
	ScheduleConfig      json.RawMessage `json:"schedule_config"`
	Timezone            string          `json:"timezone"`
	NextRunAt           int64           `json:"next_run_at"`
	TimeWindowConfig    json.RawMessage `json:"time_window_config"`
	ContextConfig       json.RawMessage `json:"context_config"`
	OutputConfig        json.RawMessage `json:"output_config"`
	NotificationConfig  json.RawMessage `json:"notification_config"`
	Status              string          `json:"status"`
	LastRunAt           int64           `json:"last_run_at"`
	LastRunStatus       string          `json:"last_run_status"`
	CreatedTime         int64           `json:"created_time"`
	UpdatedTime         int64           `json:"updated_time"`
}

type ResearchTaskListResponse struct {
	Count int64                   `json:"count"`
	Items []*ResearchTaskResponse `json:"items"`
}

type ResearchRunListResponse struct {
	Count int64                      `json:"count"`
	Items []*model.ResearchRunRecord `json:"items"`
}

type ResearchReportDetail struct {
	ConversationID  int64                             `json:"conversation_id"`
	Report          *model.ResearchReportRecord       `json:"report"`
	Events          []researchsvc.ResearchEvent       `json:"events"`
	Evidence        []*model.ResearchEvidenceRecord   `json:"evidence"`
	Notification    researchsvc.NotificationAdvice    `json:"notification_recommendation"`
	SearchSummary   researchsvc.ResearchSearchSummary `json:"search_summary"`
	EmailDeliveries []model.ResearchEmailDelivery     `json:"email_deliveries"`
	TriggerType     string                            `json:"trigger_type"`
	TriggerHint     string                            `json:"trigger_hint"`
}

func ListResearchTasks(c *gin.Context) {
	eid, userID := config.GetEID(c), config.GetUserId(c)
	offset, limit := parseResearchPage(c)
	filter := researchsvc.ResearchTaskFilter{Offset: offset, Limit: limit}
	if agentID := strings.TrimSpace(c.Query("agent_id")); agentID != "" {
		parsed, err := strconv.ParseInt(agentID, 10, 64)
		if err != nil || parsed <= 0 {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("invalid agent_id")))
			return
		}
		filter.AgentID = parsed
	}
	filter.Status = strings.TrimSpace(c.Query("status"))
	count, items, err := researchsvc.ListResearchTasks(c.Request.Context(), eid, userID, filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	responses := make([]*ResearchTaskResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, researchTaskToResponse(item, c.Request.Context()))
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(&ResearchTaskListResponse{Count: count, Items: responses}))
}
func CreateResearchTask(c *gin.Context) {
	var req ResearchTaskCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	eid, userID := config.GetEID(c), config.GetUserId(c)
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > 255 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("name is required and must not exceed 255 characters")))
		return
	}
	agentID := req.AgentID
	if agentID <= 0 {
		defaultAgent, err := researchsvc.ResolveDefaultResearchAgent(c.Request.Context(), eid)
		if err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("no enabled research Agent configured for this enterprise: %w", err)))
			return
		}
		agentID = defaultAgent.AgentID
	}
	user, agent, skillInfo, err := resolveResearchTaskRuntime(c, eid, userID, agentID, req.SkillName)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	timezone := strings.TrimSpace(req.Timezone)
	if timezone == "" {
		timezone = "Asia/Shanghai"
	}
	triggerSource, err := normalizeResearchTriggerSource(req.TriggerSource)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	triggerConfig, err := normalizeResearchJSON(req.TriggerConfig, "{}")
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	scheduleConfig, err := normalizeResearchJSON(req.ScheduleConfig, "")
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	// 三选一：仅定时任务源需要合法的 schedule 配置；邮件/Webhook 源由入向事件驱动。
	scheduleType := req.ScheduleType
	if triggerSource == model.ResearchTriggerSourceSchedule {
		if scheduleType == "" {
			scheduleType = model.ResearchScheduleDaily
		}
		if _, err := researchsvc.NextScheduledTime(scheduleType, scheduleConfig, timezone, time.Now()); err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
	}
	timeWindowConfig, err := normalizeResearchJSON(req.TimeWindowConfig, "{}")
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	if err := researchsvc.ValidateResearchTimeWindowConfig(timeWindowConfig); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	contextConfig, err := normalizeResearchJSON(req.ContextConfig, "{}")
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	outputConfig, err := normalizeResearchJSON(req.OutputConfig, "{}")
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	notificationConfig, err := normalizeResearchJSON(req.NotificationConfig, "{}")
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	if req.FocusTopics == nil {
		req.FocusTopics = []string{}
	}
	if req.Exclusions == nil {
		req.Exclusions = []string{}
	}
	focusTopics, _ := json.Marshal(req.FocusTopics)
	exclusions, _ := json.Marshal(req.Exclusions)
	var nextRunAt int64
	if triggerSource == model.ResearchTriggerSourceSchedule {
		next, err := researchsvc.NextScheduledTime(scheduleType, scheduleConfig, timezone, time.Now())
		if err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
		nextRunAt = next.UTC().UnixMilli()
	}
	skillName := strings.TrimSpace(req.SkillName)
	if skillName == "" {
		skillName = "continuous-research"
	}
	task := &model.ResearchTaskRecord{
		TaskID:             uuid.NewString(),
		Eid:                eid,
		UserID:             user.UserID,
		AgentID:            agent.AgentID,
		Name:               name,
		Description:        model.LongText(strings.TrimSpace(req.Description)),
		ResearchScope:      model.LongText(strings.TrimSpace(req.ResearchScope)),
		FocusTopics:        model.LongText(focusTopics),
		Exclusions:         model.LongText(exclusions),
		SkillName:          skillName,
		SkillVersion:       skillInfo.Version,
		TriggerSource:      triggerSource,
		TriggerConfig:      model.LongText(triggerConfig),
		ScheduleType:       scheduleType,
		ScheduleConfig:     model.LongText(scheduleConfig),
		Timezone:           timezone,
		NextRunAt:          nextRunAt,
		TimeWindowConfig:   model.LongText(timeWindowConfig),
		ContextConfig:      model.LongText(contextConfig),
		OutputConfig:       model.LongText(outputConfig),
		NotificationConfig: model.LongText(notificationConfig),
		Status:             model.ResearchTaskStatusActive,
	}
	if err := researchsvc.CreateResearchTask(c.Request.Context(), task); err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusCreated, model.Success.ToResponse(researchTaskToResponse(task, c.Request.Context())))
}

func GetResearchTask(c *gin.Context) {
	task, err := getResearchTaskForCurrentUser(c, c.Param("task_key"))
	if err != nil {
		writeResearchLookupError(c, err)
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(researchTaskToResponse(task, c.Request.Context())))
}

func UpdateResearchTask(c *gin.Context) {
	task, err := getResearchTaskForCurrentUser(c, c.Param("task_key"))
	if err != nil {
		writeResearchLookupError(c, err)
		return
	}
	if task.Status == model.ResearchTaskStatusArchived || task.Status == model.ResearchTaskStatusCompleted || task.Status == model.ResearchTaskStatusDeleted {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("finished task cannot be updated")))
		return
	}
	var req ResearchTaskUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	eid, userID := config.GetEID(c), config.GetUserId(c)
	agentID := task.AgentID
	if req.AgentID != nil {
		agentID = *req.AgentID
	}
	skillName := task.SkillName
	if req.SkillName != nil {
		skillName = strings.TrimSpace(*req.SkillName)
		if skillName == "" {
			skillName = "continuous-research"
		}
	}
	_, agent, skillInfo, err := resolveResearchTaskRuntime(c, eid, userID, agentID, skillName)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	task.AgentID = agent.AgentID
	task.SkillName = skillName
	task.SkillVersion = skillInfo.Version

	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" || utf8.RuneCountInString(name) > 255 {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("name is required and must not exceed 255 characters")))
			return
		}
		task.Name = name
	}
	if req.Description != nil {
		task.Description = model.LongText(strings.TrimSpace(*req.Description))
	}
	if req.ResearchScope != nil {
		task.ResearchScope = model.LongText(strings.TrimSpace(*req.ResearchScope))
	}
	if req.FocusTopics != nil {
		items := *req.FocusTopics
		if items == nil {
			items = []string{}
		}
		value, _ := json.Marshal(items)
		task.FocusTopics = model.LongText(value)
	}
	if req.Exclusions != nil {
		items := *req.Exclusions
		if items == nil {
			items = []string{}
		}
		value, _ := json.Marshal(items)
		task.Exclusions = model.LongText(value)
	}
	if req.TimeWindowConfig != nil {
		value, err := normalizeResearchJSON(*req.TimeWindowConfig, "{}")
		if err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
		task.TimeWindowConfig = model.LongText(value)
		if err := researchsvc.ValidateResearchTimeWindowConfig(value); err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
	}
	if req.ContextConfig != nil {
		value, err := normalizeResearchJSON(*req.ContextConfig, "{}")
		if err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
		task.ContextConfig = model.LongText(value)
	}
	if req.OutputConfig != nil {
		value, err := normalizeResearchJSON(*req.OutputConfig, "{}")
		if err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
		task.OutputConfig = model.LongText(value)
	}
	if req.NotificationConfig != nil {
		value, err := normalizeResearchJSON(*req.NotificationConfig, "{}")
		if err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
		task.NotificationConfig = model.LongText(value)
	}

	if req.TriggerSource != nil {
		source, err := normalizeResearchTriggerSource(*req.TriggerSource)
		if err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
		task.TriggerSource = source
	}
	if req.TriggerConfig != nil {
		value, err := normalizeResearchJSON(*req.TriggerConfig, "{}")
		if err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
		task.TriggerConfig = model.LongText(value)
	}
	// 存量任务 TriggerSource 为空时按定时任务处理。
	if strings.TrimSpace(task.TriggerSource) == "" {
		task.TriggerSource = model.ResearchTriggerSourceSchedule
	}

	scheduleChanged := false
	if req.ScheduleType != nil {
		task.ScheduleType = strings.TrimSpace(*req.ScheduleType)
		scheduleChanged = true
	}
	if req.ScheduleConfig != nil {
		value, err := normalizeResearchJSON(*req.ScheduleConfig, "")
		if err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
		task.ScheduleConfig = model.LongText(value)
		scheduleChanged = true
	}
	if req.Timezone != nil {
		task.Timezone = strings.TrimSpace(*req.Timezone)
		if task.Timezone == "" {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("timezone must not be empty")))
			return
		}
		scheduleChanged = true
	}
	if scheduleChanged && task.TriggerSource == model.ResearchTriggerSourceSchedule {
		next, err := researchsvc.NextScheduledTime(task.ScheduleType, string(task.ScheduleConfig), task.Timezone, time.Now())
		if err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
		if task.Status == model.ResearchTaskStatusActive {
			task.NextRunAt = next.UTC().UnixMilli()
		}
	}

	if err := researchsvc.SaveResearchTask(c.Request.Context(), task); err != nil {
		if errors.Is(err, researchsvc.ErrResearchTaskConflict) {
			c.JSON(http.StatusConflict, model.ParamError.ToResponse(err))
			return
		}
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(researchTaskToResponse(task, c.Request.Context())))
}
func PauseResearchTask(c *gin.Context) {
	updateResearchTaskStatus(c, model.ResearchTaskStatusPaused)
}

func ResumeResearchTask(c *gin.Context) {
	task, err := getResearchTaskForCurrentUser(c, c.Param("task_key"))
	if err != nil {
		writeResearchLookupError(c, err)
		return
	}
	next, err := researchsvc.NextScheduledTime(task.ScheduleType, string(task.ScheduleConfig), task.Timezone, time.Now())
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	if err := researchsvc.ResumeResearchTask(c.Request.Context(), task, next.UTC().UnixMilli()); err != nil {
		if errors.Is(err, researchsvc.ErrResearchTaskConflict) {
			c.JSON(http.StatusConflict, model.ParamError.ToResponse(err))
			return
		}
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(researchTaskToResponse(task, c.Request.Context())))
}
func ArchiveResearchTask(c *gin.Context) {
	updateResearchTaskStatus(c, model.ResearchTaskStatusArchived)
}

func CompleteResearchTask(c *gin.Context) {
	updateResearchTaskStatus(c, model.ResearchTaskStatusCompleted)
}

func DeleteResearchTask(c *gin.Context) {
	updateResearchTaskStatus(c, model.ResearchTaskStatusDeleted)
}

func updateResearchTaskStatus(c *gin.Context, status string) {
	task, err := getResearchTaskForCurrentUser(c, c.Param("task_key"))
	if err != nil {
		writeResearchLookupError(c, err)
		return
	}
	if task.Status == model.ResearchTaskStatusDeleted {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("deleted task cannot be changed")))
		return
	}
	if (task.Status == model.ResearchTaskStatusArchived || task.Status == model.ResearchTaskStatusCompleted) && status == model.ResearchTaskStatusPaused {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("finished task cannot be paused")))
		return
	}
	if err := researchsvc.UpdateResearchTaskStatus(c.Request.Context(), task, status); err != nil {
		if errors.Is(err, researchsvc.ErrResearchTaskConflict) {
			c.JSON(http.StatusConflict, model.ParamError.ToResponse(err))
			return
		}
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(researchTaskToResponse(task, c.Request.Context())))
}
func RunResearchTaskNow(c *gin.Context) {
	task, err := getResearchTaskForCurrentUser(c, c.Param("task_key"))
	if err != nil {
		writeResearchLookupError(c, err)
		return
	}
	run, err := researchsvc.TriggerTaskNow(c.Request.Context(), task.Eid, task.UserID, task.TaskID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusAccepted, model.Success.ToResponse(run))
}

func ListResearchTaskRuns(c *gin.Context) {
	task, err := getResearchTaskForCurrentUser(c, c.Param("task_key"))
	if err != nil {
		writeResearchLookupError(c, err)
		return
	}
	offset, limit := parseResearchPage(c)
	count, items, err := researchsvc.ListResearchTaskRuns(c.Request.Context(), task, offset, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(&ResearchRunListResponse{Count: count, Items: items}))
}
func GetResearchRun(c *gin.Context) {
	run, err := researchsvc.GetResearchRun(c.Request.Context(), config.GetEID(c), config.GetUserId(c), c.Param("run_key"))
	if err != nil {
		writeResearchLookupError(c, err)
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(run))
}
func GetResearchReport(c *gin.Context) {
	report, err := researchsvc.GetResearchReport(c.Request.Context(), config.GetEID(c), config.GetUserId(c), c.Param("report_key"))
	if err != nil {
		writeResearchLookupError(c, err)
		return
	}
	run, err := researchsvc.GetResearchRun(c.Request.Context(), config.GetEID(c), config.GetUserId(c), report.RunID)
	if err != nil {
		writeResearchLookupError(c, err)
		return
	}
	result, err := researchsvc.ParseResearchResult(c.Request.Context(), string(report.ResultJSON))
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(fmt.Errorf("decode saved research report: %w", err)))
		return
	}
	evidence, err := researchsvc.ListResearchEvidence(c.Request.Context(), report)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	emailDeliveries, err := researchsvc.ListResearchEmailDeliveries(c.Request.Context(), config.GetEID(c), config.GetUserId(c), report.ReportID)
	if err != nil {
		logger.Warnf(c.Request.Context(), "【研究邮件】读取投递记录失败 report_id=%s: %v", report.ReportID, err)
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(&ResearchReportDetail{
		ConversationID: run.ConversationID,
		Report:         report, Events: result.Events, Evidence: evidence,
		Notification: result.Notification, SearchSummary: result.SearchSummary,
		EmailDeliveries: emailDeliveries,
		TriggerType:     run.TriggerType, TriggerHint: string(run.ContextHint),
	}))
}

func ListPendingResearchActions(c *gin.Context) {
	items, err := researchsvc.ListPendingResearchActions(c.Request.Context(), config.GetEID(c), config.GetUserId(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(items))
}

func researchPendingActionDecision(c *gin.Context, confirm bool) {
	eid, userID := config.GetEID(c), config.GetUserId(c)
	actionID := strings.TrimSpace(c.Param("action_id"))
	var err error
	if confirm {
		err = researchsvc.ConfirmResearchPendingAction(c.Request.Context(), eid, userID, actionID)
	} else {
		err = researchsvc.IgnoreResearchPendingAction(c.Request.Context(), eid, userID, actionID)
	}
	if errors.Is(err, researchsvc.ErrResearchPendingActionNotFound) {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(nil))
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(nil))
}

func ConfirmResearchPendingAction(c *gin.Context) { researchPendingActionDecision(c, true) }
func IgnoreResearchPendingAction(c *gin.Context)  { researchPendingActionDecision(c, false) }

func resolveResearchTaskRuntime(c *gin.Context, eid, userID, agentID int64, skillName string) (*model.User, *model.Agent, *structSkillInfo, error) {
	user, agent, skillInfo, err := researchsvc.ResolveResearchTaskRuntime(c.Request.Context(), eid, userID, agentID, skillName)
	if err != nil {
		return nil, nil, nil, err
	}
	return user, agent, &structSkillInfo{Version: skillInfo.Version}, nil
}

type structSkillInfo struct {
	Version string
}

// normalizeResearchTriggerSource 校验触发源三选一，空值兼容老任务按定时任务处理。
func normalizeResearchTriggerSource(value string) (string, error) {
	source := strings.TrimSpace(value)
	if source == "" {
		return model.ResearchTriggerSourceSchedule, nil
	}
	switch source {
	case model.ResearchTriggerSourceSchedule, model.ResearchTriggerSourceEmail, model.ResearchTriggerSourceWebhook:
		return source, nil
	default:
		return "", fmt.Errorf("trigger_source must be one of schedule/email/webhook")
	}
}

func normalizeResearchJSON(raw json.RawMessage, fallback string) (string, error) {
	if len(raw) == 0 {
		return fallback, nil
	}
	value := strings.TrimSpace(string(raw))
	if !json.Valid([]byte(value)) {
		return "", fmt.Errorf("configuration must be valid JSON")
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal([]byte(value), &object); err != nil || object == nil {
		return "", fmt.Errorf("configuration must be a JSON object")
	}
	return value, nil
}

// researchTaskToResponse 组装任务响应；lazy: variadic-ctx 兼容无 ctx 老调用点。
func researchTaskToResponse(task *model.ResearchTaskRecord, ctxs ...context.Context) *ResearchTaskResponse {
	if task == nil {
		return nil
	}
	// 存量 archived 在状态模型切换后对外统一显示为 paused。
	status := task.Status
	if status == model.ResearchTaskStatusArchived {
		status = model.ResearchTaskStatusPaused
	}
	ctx := context.Background()
	if len(ctxs) > 0 && ctxs[0] != nil {
		ctx = ctxs[0]
	}
	label := researchsvc.ResolveTriggerBindingLabel(ctx, task)
	return &ResearchTaskResponse{
		TriggerBindingLabel: label,
		TaskID:              task.TaskID, AgentID: task.AgentID, Name: task.Name,
		Description: string(task.Description), ResearchScope: string(task.ResearchScope),
		FocusTopics: researchTaskJSON(task.FocusTopics, "[]"),
		Exclusions:  researchTaskJSON(task.Exclusions, "[]"),
		SkillName:   task.SkillName, SkillVersion: task.SkillVersion,
		TriggerSource: task.TriggerSource, TriggerConfig: researchTaskJSON(task.TriggerConfig, "{}"),
		ScheduleType: task.ScheduleType, ScheduleConfig: researchTaskJSON(task.ScheduleConfig, "{}"),
		Timezone: task.Timezone, NextRunAt: task.NextRunAt,
		TimeWindowConfig:   researchTaskJSON(task.TimeWindowConfig, "{}"),
		ContextConfig:      researchTaskJSON(task.ContextConfig, "{}"),
		OutputConfig:       researchTaskJSON(task.OutputConfig, "{}"),
		NotificationConfig: researchTaskJSON(task.NotificationConfig, "{}"),
		Status:             status, LastRunAt: task.LastRunAt, LastRunStatus: task.LastRunStatus,
		CreatedTime: task.CreatedTime, UpdatedTime: task.UpdatedTime,
	}
}

func researchTaskJSON(value model.LongText, fallback string) json.RawMessage {
	content := strings.TrimSpace(string(value))
	if content == "" || content == "null" || !json.Valid([]byte(content)) {
		content = fallback
	}
	return json.RawMessage(content)
}

func getResearchTaskForCurrentUser(c *gin.Context, taskID string) (*model.ResearchTaskRecord, error) {
	return researchsvc.GetResearchTask(c.Request.Context(), config.GetEID(c), config.GetUserId(c), strings.TrimSpace(taskID))
}
func writeResearchLookupError(c *gin.Context, err error) {
	if err == nil {
		return
	}
	if err == gorm.ErrRecordNotFound {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(nil))
		return
	}
	c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
}

func parseResearchPage(c *gin.Context) (int, int) {
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	return offset, limit
}
