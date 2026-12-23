package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/storage"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/common/utils/helper"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service"
	"github.com/gin-gonic/gin"
)

// maxActiveExportTasks 单用户单企业允许的活跃（pending/processing）导出任务上限。
// 防止反复点击/脚本刷接口堆积任务与导出文件。
const maxActiveExportTasks int64 = 3

// createExportTaskRequest 创建导出任务的请求体。
// agent_id 已在白名单内（common/utils/hashids/field_matcher.go），RequestDecoder 会把它
// 从 HashID 字符串改写为 JSON number 后重写请求体，因此这里必须用 int64 接收；
// 若声明为 string，ShouldBindJSON 会因 "cannot unmarshal number into Go struct field" 直接 400。
// uid 不在白名单（不会自动解码），保持 string 由 handler 手动 TryParseID 兼容 HashID 与数值。
type createExportTaskRequest struct {
	Type    string                `json:"type"`
	AgentID int64                 `json:"agent_id"`
	UID     string                `json:"uid"`
	Filters service.ExportFilters `json:"filters"`
}

// CreateExportTask POST /api/export/tasks
// 创建异步导出任务，立即返回任务 id，前端轮询状态。
// @Summary 创建异步导出任务
// @Description 按 agent 维度导出问答数据或反馈数据为 Excel，仅管理员可用；立即返回任务 id，前端轮询状态后下载。
// @Tags ExportTask
// @Produce json
// @Security BearerAuth
// @Param body body createExportTaskRequest true "导出请求（type=data|feedback，agent_id 必填）"
// @Success 200 {object} model.CommonResponse "成功返回任务信息"
// @Failure 400 {object} model.CommonResponse "参数错误"
// @Failure 401 {object} model.CommonResponse "未授权"
// @Failure 403 {object} model.CommonResponse "非管理员或 agent 不属于本企业"
// @Failure 429 {object} model.CommonResponse "活跃任务数超限"
// @Failure 500 {object} model.CommonResponse "服务器错误"
// @Router /api/export/tasks [post]
func CreateExportTask(c *gin.Context) {
	eid := config.GetEID(c)
	userID := config.GetUserId(c)

	var req createExportTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	if req.Type != model.ExportTypeData && req.Type != model.ExportTypeFeedback {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("invalid export type")))
		return
	}
	// 导出仅管理员可用：问答数据与反馈数据均要求管理员权限。
	if config.GetUserRole(c) < model.RoleAdminUser {
		c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(nil))
		return
	}

	// agent_id 已由 RequestDecoder 解码为数值（见 createExportTaskRequest 注释）。
	agentID := req.AgentID
	if agentID <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("invalid agent_id")))
		return
	}
	// 归属校验：agent 必须属于当前 eid，不信前端传值。
	if _, err := model.GetAgentByID(eid, agentID); err != nil {
		c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(nil))
		return
	}

	// 提问人筛选兼容 HashID（data）与数值（feedback）。
	if req.UID != "" {
		uid, err := hashids.TryParseID(req.UID)
		if err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("invalid uid")))
			return
		}
		req.Filters.UserID = uid
	}

	// 防滥用：限制单用户活跃任务数。计数失败按"放行"处理（不因统计故障阻断导出），仅记日志。
	if active, err := model.CountActiveExportTasks(eid, userID); err != nil {
		logger.SysErrorf("统计导出任务数失败 eid=%d user=%d: %v", eid, userID, err)
	} else if active >= maxActiveExportTasks {
		c.JSON(http.StatusTooManyRequests, model.OperateTooFast.ToResponse(nil))
		return
	}

	filtersJSON, err := json.Marshal(req.Filters)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
		return
	}

	task := &model.ExportTask{
		EID:     eid,
		UserID:  userID,
		AgentID: agentID,
		Type:    req.Type,
		Status:  model.ExportStatusPending,
		Filters: string(filtersJSON),
	}
	if err := model.CreateExportTask(task); err != nil {
		c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(exportTaskView(task), c.GetString(helper.RequestIdKey)))
}

// GetExportTask GET /api/export/tasks/:id
// 返回单个任务状态；校验 eid+user 归属防越权。
// @Summary 查询导出任务状态
// @Description 返回单个导出任务的状态与结果信息；校验 eid+user 归属防越权。
// @Tags ExportTask
// @Produce json
// @Security BearerAuth
// @Param id path string true "导出任务 ID（HashID）"
// @Success 200 {object} model.CommonResponse "成功返回任务信息"
// @Failure 400 {object} model.CommonResponse "参数错误"
// @Failure 401 {object} model.CommonResponse "未授权"
// @Failure 403 {object} model.CommonResponse "无权访问"
// @Failure 404 {object} model.CommonResponse "任务不存在"
// @Router /api/export/tasks/{id} [get]
func GetExportTask(c *gin.Context) {
	id, ok := parseExportTaskID(c)
	if !ok {
		return
	}
	task, err := model.GetExportTask(id)
	if err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(fmt.Errorf("task not found")))
		return
	}
	if !exportTaskOwnedByCurrent(c, task) {
		c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(nil))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(exportTaskView(task), c.GetString(helper.RequestIdKey)))
}

// ListExportTasks GET /api/export/tasks
// 列出当前 eid/user 的任务（倒序），用于刷新后找回下载。
// @Summary 导出任务列表
// @Description 列出当前用户在本企业的导出任务（倒序），用于刷新后找回下载；可按 agent/类型/limit 过滤。
// @Tags ExportTask
// @Produce json
// @Security BearerAuth
// @Param agent_id query string false "智能体 ID（HashID）"
// @Param type query string false "任务类型：data|feedback"
// @Param limit query int false "每页条数（1-50）"
// @Success 200 {object} model.CommonResponse "成功返回任务列表"
// @Failure 400 {object} model.CommonResponse "参数错误"
// @Failure 401 {object} model.CommonResponse "未授权"
// @Router /api/export/tasks [get]
func ListExportTasks(c *gin.Context) {
	eid := config.GetEID(c)
	userID := config.GetUserId(c)

	// agent_id 为 query 参数，RequestDecoder 已按白名单解码为数值字符串；非法值不应被静默忽略，
	// 否则会退化成"不过滤 agent"，返回超出预期的任务。
	var agentID int64
	if raw := c.Query("agent_id"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= 0 {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("invalid agent_id")))
			return
		}
		agentID = parsed
	}
	taskType := c.Query("type")
	if taskType != "" && taskType != model.ExportTypeData && taskType != model.ExportTypeFeedback {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("invalid type")))
		return
	}
	limit := 0
	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("invalid limit")))
			return
		}
		limit = parsed
	}

	tasks, err := model.ListExportTasks(eid, userID, agentID, taskType, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
		return
	}
	views := make([]gin.H, 0, len(tasks))
	for _, t := range tasks {
		views = append(views, exportTaskView(t))
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(gin.H{"list": views}, c.GetString(helper.RequestIdKey)))
}

// DownloadExportTask GET /api/export/tasks/:id/download
// 校验归属后从统一存储读取文件并以下载响应返回。
// @Summary 下载导出文件
// @Description 校验任务归属后从统一存储读取 Excel 文件并以下载响应返回。
// @Tags ExportTask
// @Produce application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
// @Security BearerAuth
// @Param id path string true "导出任务 ID（HashID）"
// @Success 200 {file} file "Excel 文件"
// @Failure 400 {object} model.CommonResponse "文件未就绪"
// @Failure 401 {object} model.CommonResponse "未授权"
// @Failure 403 {object} model.CommonResponse "无权访问"
// @Failure 404 {object} model.CommonResponse "任务不存在或文件已过期"
// @Router /api/export/tasks/{id}/download [get]
func DownloadExportTask(c *gin.Context) {
	id, ok := parseExportTaskID(c)
	if !ok {
		return
	}
	task, err := model.GetExportTask(id)
	if err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(fmt.Errorf("task not found")))
		return
	}
	if !exportTaskOwnedByCurrent(c, task) {
		c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(nil))
		return
	}
	if task.Status != model.ExportStatusSuccess || task.FileKey == "" {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("file not ready")))
		return
	}
	content, err := storage.StorageInstance.Load(task.FileKey)
	if err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(fmt.Errorf("file expired")))
		return
	}
	fileName := path.Base(task.FileName)
	if fileName == "" || fileName == "." || fileName == "/" {
		fileName = "export.xlsx"
	}
	// RFC 5987：filename* 用 UTF-8 百分号编码，空格须为 %20（QueryEscape 会编成 +）。
	encodedName := strings.ReplaceAll(url.QueryEscape(fileName), "+", "%20")
	disposition := fmt.Sprintf("attachment; filename=\"export.xlsx\"; filename*=UTF-8''%s", encodedName)
	c.Header("Content-Disposition", disposition)
	c.Data(http.StatusOK, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", content)
}

// parseExportTaskID 解析路由 :id。RequestDecoder 已自动解码 HashID，TryParseID 幂等兜底。
func parseExportTaskID(c *gin.Context) (int64, bool) {
	id, err := hashids.TryParseID(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("invalid id")))
		return 0, false
	}
	return id, true
}

// exportTaskOwnedByCurrent 校验任务属于当前企业且属于当前用户。
// userID <= 0 说明会话里没有有效的用户身份，直接拒绝，避免退化成"同企业即可访问他人导出文件"。
func exportTaskOwnedByCurrent(c *gin.Context, task *model.ExportTask) bool {
	if task.EID != config.GetEID(c) {
		return false
	}
	userID := config.GetUserId(c)
	if userID <= 0 || task.UserID != userID {
		return false
	}
	return true
}

// exportTaskView 输出给前端的任务视图（id 交给 ResponseEncoder 统一编码 HashID）。
func exportTaskView(t *model.ExportTask) gin.H {
	return gin.H{
		"id":         t.ID,
		"type":       t.Type,
		"status":     t.Status,
		"file_name":  t.FileName,
		"row_count":  t.RowCount,
		"error_msg":  t.ErrorMsg,
		"created_at": t.CreatedTime,
		"updated_at": t.UpdatedTime,
	}
}
