package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/middleware"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service"
	"github.com/53AI/53AIHub/service/rag"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type FFmpegHealthResponse struct {
	Available bool   `json:"available"`
	Error     string `json:"error,omitempty"`
}

type RecordingSystemStatusResponse struct {
	FFmpegAvailable bool   `json:"ffmpeg_available"`
	FFmpegError     string `json:"ffmpeg_error,omitempty"`
	MaxTotalSizeMB  int    `json:"max_total_size_mb"`
	SourceFormat    string `json:"source_format"`
	DefaultFormat   string `json:"default_format"`
}

var checkFFmpegCapabilities = service.CheckFFmpegCapabilities

const recordingSourceFormat = "webm"

// GetRecordingSystemStatus godoc
// @Summary 录音系统完整状态
// @Description 返回 FFmpeg 状态及系统限制配置，用于运维诊断（无需登录）
// @Tags 录音
// @Produce json
// @Success 200 {object} model.CommonResponse{data=controller.RecordingSystemStatusResponse}
// @Router /api/recordings/system-status [get]
func GetRecordingSystemStatus(c *gin.Context) {
	ffmpegResult := checkFFmpegCapabilities()
	logger.Infof(nil, "【录音系统状态】FFmpeg 路径: %s, 版本: %s, 可用: %v, AAC: %v, Opus: %v, WebM: %v",
		ffmpegResult.Path, ffmpegResult.Version, ffmpegResult.Available, ffmpegResult.HasAAC, ffmpegResult.HasLibOpus, ffmpegResult.HasWebMDemux)
	if ffmpegResult.Error != "" {
		logger.Errorf(nil, "【录音系统状态】FFmpeg 错误: %s", ffmpegResult.Error)
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(RecordingSystemStatusResponse{
		FFmpegAvailable: ffmpegResult.Available,
		FFmpegError:     ffmpegResult.Error,
		MaxTotalSizeMB:  (3 << 30) / 1024 / 1024,
		SourceFormat:    recordingSourceFormat,
		DefaultFormat:   "m4a",
	}))
}

// GetFFmpegHealth godoc
// @Summary 检查 FFmpeg 健康状态
// @Description 检查 FFmpeg 是否安装及其编解码器支持情况，用于运维监控（无需登录）
// @Tags 录音
// @Produce json
// @Success 200 {object} model.CommonResponse{data=controller.FFmpegHealthResponse}
// @Router /api/recordings/ffmpeg-health [get]
func GetFFmpegHealth(c *gin.Context) {
	c.JSON(http.StatusOK, model.Success.ToResponse(toFFmpegHealthResponse(checkFFmpegCapabilities())))
}

func toFFmpegHealthResponse(result service.FFmpegCheckResult) FFmpegHealthResponse {
	logger.Infof(nil, "【FFmpeg 健康检查】路径: %s, 版本: %s, 可用: %v, AAC: %v, Opus: %v, WebM: %v",
		result.Path, result.Version, result.Available, result.HasAAC, result.HasLibOpus, result.HasWebMDemux)
	if result.Error != "" {
		logger.Errorf(nil, "【FFmpeg 健康检查】错误: %s", result.Error)
	}
	return FFmpegHealthResponse{
		Available: result.Available,
		Error:     result.Error,
	}
}

// GetRecordingConfigForUser godoc
// @Summary 获取录音配置（前台）
// @Description 获取录音功能开关、解析平台选择和行动建议自动发现开关，供前台判断录音功能是否可用
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Success 200 {object} model.CommonResponse{data=service.RecordingConfigResult}
// @Router /api/recordings/config [get]
func GetRecordingConfigForUser(c *gin.Context) {
	eid := config.GetEID(c)
	svc := service.NewRecordingAdminService(eid)

	result, err := svc.GetRecordingConfig(c)
	if err != nil {
		logger.SysErrorf("【录音配置】前台获取失败: eid=%d err=%v", eid, err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		return
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(result))
}

type CreateRecordingJobRequest struct {
	LibraryID               int64  `json:"library_id" binding:"required"`
	DestinationFolderFileID int64  `json:"destination_folder_file_id"`
	Title                   string `json:"title"`
	TargetFormat            string `json:"target_format"`
	SourceMimeType          string `json:"source_mime_type"`
	UploadIntervalMs        int64  `json:"upload_interval_ms"`
	MaxDurationMs           int64  `json:"max_duration_ms"`
	GroupID                 *int64 `json:"group_id"`
	InsightPerspective      string `json:"insight_perspective"`
}

type UpdateRecordingJobStateRequest struct {
	Action string `json:"action" binding:"required"`
}

type UpdateFileInsightPerspectiveRequest struct {
	Perspective string `json:"perspective"`
	Scene       string `json:"scene"`
	SceneMode   string `json:"scene_mode"`
}

type RetranscribeRecordingFileRequest struct {
	ForceReparse bool `json:"force_reparse"` // 是否强制重新转写（绕过转写复用与秒解析缓存），默认 false 保持复用
}

type UploadRecordingSegmentRequest struct {
	SegmentIndex   *int64 `form:"segment_index" binding:"required"`
	DurationMs     int64  `form:"duration_ms"`
	StartOffsetMs  int64  `form:"start_offset_ms"`
	EndOffsetMs    int64  `form:"end_offset_ms"`
	ClientTime     int64  `form:"client_time"`
	IsFinalSegment bool   `form:"is_final_segment"`
}

type UserAddFileTemplateRequest struct {
	TemplateID string `json:"template_id" binding:"required"`
}

type RecordingJobResponse struct {
	Job *model.RecordingJobPublicView `json:"job"`
}

type RecordingSegmentResponse struct {
	Segment *model.RecordingJobSegmentPublicView `json:"segment"`
}

type RecordingSegmentManifestResponse struct {
	Job             *model.RecordingJobPublicView          `json:"job"`
	Segments        []*model.RecordingJobSegmentPublicView `json:"segments"`
	MissingSegments []int64                                `json:"missing_segments"`
	SegmentCount    int                                    `json:"segment_count"`
	MissingCount    int                                    `json:"missing_count"`
}

// GetInsightPerspectives godoc
// @Summary 获取内置洞察视角
// @Description 返回录音/材料生成决策洞察时可选择的内置视角
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Success 200 {object} model.CommonResponse{data=[]model.InsightPerspectiveOption}
// @Router /api/recordings/insight-perspectives [get]
func GetInsightPerspectives(c *gin.Context) {
	c.JSON(http.StatusOK, model.Success.ToResponse(model.InsightPerspectiveOptions()))
}

// GetScenes godoc
// @Summary 获取会议场景
// @Description 返回内置的一级经营场景（7 个）
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Success 200 {object} model.CommonResponse{data=[]model.RecordingSceneOption}
// @Router /api/recordings/scenes [get]
func GetScenes(c *gin.Context) {
	c.JSON(http.StatusOK, model.Success.ToResponse(model.SceneOptions()))
}

// GetSceneModes godoc
// @Summary 获取会议模式
// @Description 返回内置的会议模式（6 个）
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Success 200 {object} model.CommonResponse{data=[]model.RecordingSceneOption}
// @Router /api/recordings/scene-modes [get]
func GetSceneModes(c *gin.Context) {
	c.JSON(http.StatusOK, model.Success.ToResponse(model.SceneModeOptions()))
}

// UpdateFileInsightPerspective godoc
// @Summary 修改文件洞察视角
// @Description 修改文件后续生成决策洞察时采用的视角，不会自动触发重新生成
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Param request body controller.UpdateFileInsightPerspectiveRequest true "洞察视角"
// @Success 200 {object} model.CommonResponse{data=object}
// @Router /api/recordings/files/{file_id}/insight-perspective [patch]
func UpdateFileInsightPerspective(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	var req UpdateFileInsightPerspectiveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	rawScene := strings.TrimSpace(req.Scene)
	if rawScene == "" {
		rawScene = strings.TrimSpace(req.Perspective)
	}
	perspective, scene, mode, err := service.SetFileSceneAndMode(
		c.Request.Context(), config.GetEID(c), config.GetUserId(c), fileID, rawScene, req.SceneMode,
	)
	if err != nil {
		if errors.Is(err, service.ErrInsightPerspectiveForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse(err.Error()))
			return
		}
		if errors.Is(err, service.ErrInvalidInsightPerspective) {
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("不支持的场景或会议模式"))
			return
		}
		logger.SysErrorf("【洞察】修改场景失败: file_id=%d err=%v", fileID, err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToNewErrorResponse("修改场景失败"))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(gin.H{
		"file_id":             fileID,
		"insight_perspective": perspective,
		"scene":               displayScene(scene, string(perspective)),
		"scene_mode":          mode,
	}))
}

// displayScene 返回展示用场景：优先生效场景，历史行按旧视角码映射兜底。
func displayScene(scene, insightPerspective string) string {
	if strings.TrimSpace(scene) != "" {
		return scene
	}
	return string(model.ResolveSceneFromCode(insightPerspective))
}

// CreateRecordingJob godoc
// @Summary 创建录音任务
// @Description 为当前用户创建一个可恢复的录音任务，后续分段上传与 finalize 都围绕该任务进行
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body controller.CreateRecordingJobRequest true "创建录音任务请求"
// @Success 200 {object} model.CommonResponse{data=controller.RecordingJobResponse}
// @Failure 400 {object} model.CommonResponse
// @Failure 500 {object} model.CommonResponse
// @Router /api/recordings [post]
func CreateRecordingJob(c *gin.Context) {
	eid := config.GetEID(c)

	recordingConfig, err := model.ValidateOrCreateRecordingConfig(eid)
	if err != nil {
		logger.SysErrorf("【录音】检查配置失败: eid=%d err=%v", eid, err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		return
	}

	if !recordingConfig.Enabled {
		logger.Infof(c, "【录音】功能已禁用: eid=%d", eid)
		c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("recording feature is disabled"))
		return
	}

	var req CreateRecordingJobRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	userID := config.GetUserId(c)
	svc := service.NewRecordingService(eid)

	groupID := int64(0)
	if req.GroupID != nil {
		groupID = *req.GroupID
		if err := validateRecordingGroupID(c, eid, userID, groupID); err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
	}

	job, err := svc.CreateJob(c.Request.Context(), userID, &service.CreateRecordingJobRequest{
		LibraryID:               req.LibraryID,
		DestinationFolderFileID: req.DestinationFolderFileID,
		Title:                   req.Title,
		TargetFormat:            req.TargetFormat,
		SourceMimeType:          req.SourceMimeType,
		UploadIntervalMs:        req.UploadIntervalMs,
		MaxDurationMs:           req.MaxDurationMs,
		GroupID:                 groupID,
		InsightPerspective:      req.InsightPerspective,
	})
	if err != nil {
		logger.SysErrorf("【录音】创建录音任务失败: eid=%d user_id=%d library_id=%d err=%v", eid, userID, req.LibraryID, err)
		respondRecordingError(c, err)
		return
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(RecordingJobResponse{Job: job.PublicView()}))
}

// GetActiveRecordingJob godoc
// @Summary 获取当前活跃录音任务
// @Description 获取当前用户最近的活跃录音任务，用于页面恢复与任务接管
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Success 200 {object} model.CommonResponse{data=controller.RecordingJobResponse}
// @Failure 500 {object} model.CommonResponse
// @Router /api/recordings/active [get]
func GetActiveRecordingJob(c *gin.Context) {
	eid := config.GetEID(c)
	userID := config.GetUserId(c)
	svc := service.NewRecordingService(eid)
	job, err := svc.GetActiveJob(c.Request.Context(), userID)
	if err != nil {
		logger.SysErrorf("【录音】获取活跃录音任务失败: eid=%d user_id=%d err=%v", eid, userID, err)
		respondRecordingError(c, err)
		return
	}
	if job == nil {
		c.JSON(http.StatusOK, model.Success.ToResponse(RecordingJobResponse{Job: nil}))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(RecordingJobResponse{Job: job.PublicView()}))
}

// GetRecordingJob godoc
// @Summary 获取录音任务详情
// @Description 根据任务ID获取录音任务详情
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param job_id path int true "录音任务ID"
// @Success 200 {object} model.CommonResponse{data=controller.RecordingJobResponse}
// @Failure 404 {object} model.CommonResponse
// @Failure 500 {object} model.CommonResponse
// @Router /api/recordings/{job_id} [get]
func GetRecordingJob(c *gin.Context) {
	eid := config.GetEID(c)
	userID := config.GetUserId(c)
	jobID, ok := parseInt64Param(c, "job_id")
	if !ok {
		return
	}
	svc := service.NewRecordingService(eid)
	job, err := svc.GetJob(c.Request.Context(), userID, jobID)
	if err != nil {
		logger.SysErrorf("【录音】获取录音任务失败: eid=%d user_id=%d job_id=%d err=%v", eid, userID, jobID, err)
		respondRecordingError(c, err)
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(RecordingJobResponse{Job: job.PublicView()}))
}

// UpdateRecordingJobState godoc
// @Summary 更新录音任务状态
// @Description 支持暂停、继续、中断和停止等状态切换
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param job_id path int true "录音任务ID"
// @Param request body controller.UpdateRecordingJobStateRequest true "状态更新请求"
// @Success 200 {object} model.CommonResponse{data=controller.RecordingJobResponse}
// @Failure 400 {object} model.CommonResponse
// @Failure 500 {object} model.CommonResponse
// @Router /api/recordings/{job_id}/state [patch]
func UpdateRecordingJobState(c *gin.Context) {
	eid := config.GetEID(c)
	userID := config.GetUserId(c)
	jobID, ok := parseInt64Param(c, "job_id")
	if !ok {
		return
	}

	var req UpdateRecordingJobStateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	svc := service.NewRecordingService(eid)
	job, err := svc.UpdateJobState(c.Request.Context(), userID, jobID, req.Action)
	if err != nil {
		logger.SysErrorf("【录音】更新录音任务状态失败: eid=%d user_id=%d job_id=%d action=%s err=%v", eid, userID, jobID, req.Action, err)
		respondRecordingError(c, err)
		return
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(RecordingJobResponse{Job: job.PublicView()}))
}

// HeartbeatRecordingJob godoc
// @Summary 更新录音任务心跳
// @Description 用于刷新录音任务的活跃时间，避免长录音状态失联
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param job_id path int true "录音任务ID"
// @Success 200 {object} model.CommonResponse
// @Failure 500 {object} model.CommonResponse
// @Router /api/recordings/{job_id}/heartbeat [post]
func HeartbeatRecordingJob(c *gin.Context) {
	eid := config.GetEID(c)
	userID := config.GetUserId(c)
	jobID, ok := parseInt64Param(c, "job_id")
	if !ok {
		return
	}
	svc := service.NewRecordingService(eid)
	if err := svc.Heartbeat(c.Request.Context(), userID, jobID); err != nil {
		logger.SysErrorf("【录音】录音任务心跳失败: eid=%d user_id=%d job_id=%d err=%v", eid, userID, jobID, err)
		respondRecordingError(c, err)
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(gin.H{"ok": true}))
}

// UploadRecordingSegment godoc
// @Summary 上传录音分段
// @Description 将前端采集到的音频分段写入对象存储并登记到录音任务中
// @Tags 录音
// @Accept multipart/form-data
// @Produce json
// @Security BearerAuth
// @Param job_id path int true "录音任务ID"
// @Param segment formData file true "录音分段文件"
// @Param segment_index formData int true "分段序号"
// @Param duration_ms formData int false "分段时长"
// @Param start_offset_ms formData int false "起始偏移毫秒"
// @Param end_offset_ms formData int false "结束偏移毫秒"
// @Param client_time formData int false "前端时间戳"
// @Success 200 {object} model.CommonResponse{data=controller.RecordingSegmentResponse}
// @Failure 400 {object} model.CommonResponse
// @Failure 500 {object} model.CommonResponse
// @Router /api/recordings/{job_id}/segments [post]
func UploadRecordingSegment(c *gin.Context) {
	eid := config.GetEID(c)
	userID := config.GetUserId(c)
	jobID, ok := parseInt64Param(c, "job_id")
	if !ok {
		return
	}

	var req UploadRecordingSegmentRequest
	if err := c.ShouldBind(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	if req.SegmentIndex == nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse("segment_index is required"))
		return
	}
	fileHeader, err := c.FormFile("segment")
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	svc := service.NewRecordingService(eid)
	segment, err := svc.UploadSegment(c.Request.Context(), userID, jobID, &service.UploadRecordingSegmentRequest{
		SegmentIndex:   *req.SegmentIndex,
		DurationMs:     req.DurationMs,
		StartOffsetMs:  req.StartOffsetMs,
		EndOffsetMs:    req.EndOffsetMs,
		MimeType:       fileHeader.Header.Get("Content-Type"),
		ClientTime:     req.ClientTime,
		IsFinalSegment: req.IsFinalSegment,
		FileHeader:     fileHeader,
	})
	if err != nil {
		logger.SysErrorf("【录音】上传录音分段失败: eid=%d user_id=%d job_id=%d segment_index=%d err=%v", eid, userID, jobID, *req.SegmentIndex, err)
		if errors.Is(err, service.ErrRecordingAssemblyDuplicateSegmentConflict) {
			c.JSON(http.StatusConflict, model.OperateTooFast.ToResponse(err))
			return
		}
		respondRecordingError(c, err)
		return
	}

	var responseSegment *model.RecordingJobSegmentPublicView
	if segment != nil {
		responseSegment = segment.PublicView()
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(RecordingSegmentResponse{Segment: responseSegment}))
}

// GetRecordingSegmentManifest godoc
// @Summary 获取录音分片清单
// @Description 查询录音任务已接收的分片清单及缺失片段信息，用于排查录音异常和恢复任务
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param job_id path int true "录音任务ID"
// @Success 200 {object} model.CommonResponse{data=controller.RecordingSegmentManifestResponse}
// @Failure 400 {object} model.CommonResponse
// @Failure 404 {object} model.CommonResponse
// @Failure 500 {object} model.CommonResponse
// @Router /api/recordings/{job_id}/segments [get]
func GetRecordingSegmentManifest(c *gin.Context) {
	eid := config.GetEID(c)
	userID := config.GetUserId(c)
	jobID, ok := parseInt64Param(c, "job_id")
	if !ok {
		return
	}

	svc := service.NewRecordingService(eid)
	manifest, err := svc.GetSegmentManifest(c.Request.Context(), userID, jobID)
	if err != nil {
		logger.SysErrorf("【录音】获取录音分片清单失败: eid=%d user_id=%d job_id=%d err=%v", eid, userID, jobID, err)
		respondRecordingError(c, err)
		return
	}
	segmentViews := make([]*model.RecordingJobSegmentPublicView, 0, len(manifest.Segments))
	for i := range manifest.Segments {
		segmentViews = append(segmentViews, manifest.Segments[i].PublicView())
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(RecordingSegmentManifestResponse{
		Job:             manifest.Job.PublicView(),
		Segments:        segmentViews,
		MissingSegments: manifest.MissingSegments,
		SegmentCount:    len(segmentViews),
		MissingCount:    len(manifest.MissingSegments),
	}))
}

// GetRecordingMissingSegments godoc
// @Summary 获取录音任务缺失分段
// @Description 查询当前录音任务缺失的分段索引，用于恢复与 finalize 前校验
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param job_id path int true "录音任务ID"
// @Success 200 {object} model.CommonResponse
// @Failure 500 {object} model.CommonResponse
// @Router /api/recordings/{job_id}/segments/missing [get]
func GetRecordingMissingSegments(c *gin.Context) {
	eid := config.GetEID(c)
	userID := config.GetUserId(c)
	jobID, ok := parseInt64Param(c, "job_id")
	if !ok {
		return
	}
	svc := service.NewRecordingService(eid)
	missing, err := svc.GetMissingSegmentIndices(c.Request.Context(), userID, jobID)
	if err != nil {
		logger.SysErrorf("【录音】获取缺失分段失败: eid=%d user_id=%d job_id=%d err=%v", eid, userID, jobID, err)
		respondRecordingError(c, err)
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(gin.H{
		"job_id":           jobID,
		"missing_segments": missing,
		"missing_count":    len(missing),
	}))
}

// FinalizeRecordingJob godoc
// @Summary 提交录音结束生成任务
// @Description 提交录音结束生成任务，服务端后台完成分段合成、校验和落库
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param job_id path int true "录音任务ID"
// @Param request body service.ClientTranscriptPayload false "可选的客户端 ASR 转写回退内容"
// @Success 200 {object} model.CommonResponse{data=controller.RecordingJobResponse}
// @Failure 400 {object} model.CommonResponse
// @Failure 500 {object} model.CommonResponse
// @Router /api/recordings/{job_id}/finalize [post]
func FinalizeRecordingJob(c *gin.Context) {
	eid := config.GetEID(c)
	userID := config.GetUserId(c)
	jobID, ok := parseInt64Param(c, "job_id")
	if !ok {
		return
	}

	var payload service.ClientTranscriptPayload
	if c.Request.ContentLength != 0 {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 5<<20)
		if bindErr := c.ShouldBindJSON(&payload); bindErr != nil && !errors.Is(bindErr, io.EOF) {
			// 客户端转写只是可选回退候选；格式/体积异常不能阻断原始录音 finalize。
			logger.SysWarnf("【录音】忽略无效客户端转写请求体，继续 finalize: eid=%d user_id=%d job_id=%d err=%v", eid, userID, jobID, bindErr)
			payload = service.ClientTranscriptPayload{}
		}
	}
	clientTranscriptJSON, normalizeErr := service.NormalizeClientTranscriptPayload(payload)
	if normalizeErr != nil {
		logger.SysWarnf("【录音】忽略无效客户端转写候选，继续 finalize: eid=%d user_id=%d job_id=%d err=%v", eid, userID, jobID, normalizeErr)
		clientTranscriptJSON = ""
	}

	svc := service.NewRecordingService(eid)
	job, err := svc.RequestFinalize(c.Request.Context(), userID, jobID, clientTranscriptJSON)
	if err != nil {
		logger.SysErrorf("【录音】结束录音任务失败: eid=%d user_id=%d job_id=%d err=%v", eid, userID, jobID, err)
		if errors.Is(err, service.ErrFFmpegNotAvailable) {
			c.JSON(http.StatusServiceUnavailable, model.SystemError.ToErrorResponse(err))
			return
		}
		respondRecordingError(c, err)
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(RecordingJobResponse{Job: job.PublicView()}))
}
func parseInt64Param(c *gin.Context, key string) (int64, bool) {
	if decoded, ok := middleware.GetDecodedID(c, key); ok {
		return decoded, true
	}

	value, err := hashids.TryParseID(c.Param(key))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return 0, false
	}
	return value, true
}

func respondRecordingError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound), errors.Is(err, service.ErrRecordingJobNotFound):
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
	case errors.Is(err, service.ErrRecordingJobForbidden):
		c.JSON(http.StatusForbidden, model.AuthFailed.ToResponse(err))
	case errors.Is(err, service.ErrRecordingJobInvalidAction):
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
	case errors.Is(err, service.ErrRecordingJobAlreadyActive),
		errors.Is(err, service.ErrRecordingJobFinalizeInProgress),
		errors.Is(err, service.ErrRecordingSegmentMissing),
		errors.Is(err, service.ErrRecordingJobStateNotSupported):
		c.JSON(http.StatusConflict, model.OperateTooFast.ToResponse(err))
	default:
		c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
	}
}

// validateRecordingGroupID 校验录音分组归属（CreateRecordingJob 与移动分组共用）。
// 分组必须属于当前企业、类型为录音文件分组（type=8）且为当前用户创建；
// groupID=0 表示未分组，合法。返回 nil 表示通过。
func validateRecordingGroupID(c *gin.Context, eid, userID, groupID int64) error {
	if groupID < 0 {
		logger.SysErrorf("【录音】分组ID无效: eid=%d group_id=%d", eid, groupID)
		return fmt.Errorf("分组不存在")
	}
	if groupID == 0 {
		return nil
	}
	g, err := model.GetGroupByID(groupID)
	if err != nil {
		logger.SysErrorf("【录音】分组不存在: eid=%d group_id=%d err=%v", eid, groupID, err)
		return fmt.Errorf("分组不存在")
	}
	if g.Eid != eid {
		logger.SysErrorf("【录音】分组不属于当前企业: eid=%d group_id=%d group_eid=%d", eid, groupID, g.Eid)
		return fmt.Errorf("分组不存在")
	}
	if g.GroupType != model.RECORDING_FILE_GROUP_TYPE {
		logger.SysErrorf("【录音】分组类型不匹配: eid=%d group_id=%d group_type=%d want=%d", eid, groupID, g.GroupType, model.RECORDING_FILE_GROUP_TYPE)
		return fmt.Errorf("分组类型不匹配")
	}
	if g.CreatedBy != userID {
		logger.SysErrorf("【录音】分组不属于当前用户: eid=%d user_id=%d group_created_by=%d", eid, userID, g.CreatedBy)
		return fmt.Errorf("分组不存在")
	}
	return nil
}

// GetAvailableTemplates godoc
// @Summary 获取可用总结模板列表
// @Description 获取当前企业可用于录音总结的模板列表
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Success 200 {object} model.CommonResponse{data=[]model.RecordingSummaryTemplate}
// @Router /api/recordings/templates [get]
func GetAvailableTemplates(c *gin.Context) {
	eid := config.GetEID(c)
	svc := service.NewRecordingAdminService(eid)
	templates, err := svc.ListAvailableSummaryTemplates(c)
	if err != nil {
		logger.SysErrorf("【录音】获取可用模板列表失败: eid=%d err=%v", eid, err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(templates))
}

// UserFileSummarize godoc
// @Summary 对已解析文件创建总结
// @Description 前台用户对已解析文件创建总结
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Param file_id path int true "文件ID"
// @Param template_id query int true "模板ID"
// @Success 200 {object} model.CommonResponse{data=model.RecordingFileSummary}
// @Router /api/recordings/files/{file_id}/summarize [post]
func UserFileSummarize(c *gin.Context) {
	eid := config.GetEID(c)
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	templateID, err := hashids.TryParseID(c.Query("template_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("缺少 template_id 参数")))
		return
	}

	svc := service.NewRecordingAdminService(eid)
	summary, err := svc.CreateFileSummary(c, fileID, templateID)
	if err != nil {
		logger.SysErrorf("【录音】创建总结失败: eid=%d file_id=%d err=%v", eid, fileID, err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(summary))
}

// UserGetFileSummaries godoc
// @Summary 获取文件的所有总结
// @Description 获取文件的所有总结
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Param file_id path int true "文件ID"
// @Success 200 {object} model.CommonResponse{data=[]model.RecordingFileSummary}
// @Router /api/recordings/files/{file_id}/summaries [get]
func UserGetFileSummaries(c *gin.Context) {
	eid := config.GetEID(c)
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	svc := service.NewRecordingAdminService(eid)
	summaries, err := svc.ListFileSummaries(c, fileID)
	if err != nil {
		logger.SysErrorf("【录音】获取总结列表失败: eid=%d file_id=%d err=%v", eid, fileID, err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(summaries))
}

// UserGetFileSummaryDetail godoc
// @Summary 获取单条总结详情
// @Description 获取单条总结详情
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Param summary_id path int true "总结ID"
// @Success 200 {object} model.CommonResponse{data=model.RecordingFileSummary}
// @Router /api/recordings/summaries/{summary_id} [get]
func UserGetFileSummaryDetail(c *gin.Context) {
	eid := config.GetEID(c)
	summaryID, err := hashids.TryParseID(c.Param("summary_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	summary, err := model.GetRecordingFileSummaryByID(summaryID)
	if err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(nil))
		return
	}

	// 负数模板属于系统内部 ASR/缓存/快照，不能通过总结详情接口读取。
	if summary.TemplateID < 0 {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(nil))
		return
	}
	if _, err := service.GetViewableRecordingFile(c.Request.Context(), eid, config.GetUserId(c), summary.FileID); err != nil {
		if errors.Is(err, service.ErrRecordingFileForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权查看该会议纪要"))
			return
		}
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(nil))
		return
	}

	// 纪要（template_id=0）渲染为 Markdown，兼容旧数据
	if summary.TemplateID == 0 {
		summary.SummaryContent = model.LongText(service.BuildMinutesMarkdown(string(summary.SummaryContent)))
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(summary))
}

// UserDeleteFileSummary godoc
// @Summary 删除总结
// @Description 删除总结
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Param summary_id path int true "总结ID"
// @Success 200 {object} model.CommonResponse
// @Router /api/recordings/summaries/{summary_id} [delete]
func UserDeleteFileSummary(c *gin.Context) {
	eid := config.GetEID(c)
	summaryID, err := hashids.TryParseID(c.Param("summary_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	svc := service.NewRecordingAdminService(eid)
	if err := svc.DeleteFileSummary(c, config.GetUserId(c), summaryID); err != nil {
		if errors.Is(err, service.ErrRecordingFileForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权删除该会议纪要"))
			return
		}
		logger.SysErrorf("【录音】删除总结失败: eid=%d summary_id=%d err=%v", eid, summaryID, err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(gin.H{"ok": true}))
}

// UserAddFileTemplate godoc
// @Summary 为用户录音详情页添加模板
// @Description 为用户录音详情页添加总结模板
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path int true "文件ID"
// @Param request body controller.UserAddFileTemplateRequest true "模板添加请求"
// @Success 200 {object} model.CommonResponse{data=model.RecordingFileSummary}
// @Router /api/recordings/files/{file_id}/templates [post]
func UserAddFileTemplate(c *gin.Context) {
	eid := config.GetEID(c)
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	var req struct {
		TemplateID string `json:"template_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	templateID, err := hashids.TryParseID(req.TemplateID)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	svc := service.NewRecordingAdminService(eid)
	summary, err := svc.CreateFileSummary(c, fileID, templateID)
	if err != nil {
		logger.SysErrorf("【录音】添加模板失败: eid=%d file_id=%d err=%v", eid, fileID, err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(summary))
}

// UserGetFileTemplates godoc
// @Summary 获取用户录音详情页已添加的模板列表
// @Description 获取用户录音详情页已添加的模板列表
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Param file_id path int true "文件ID"
// @Success 200 {object} model.CommonResponse{data=[]model.RecordingFileSummary}
// @Router /api/recordings/files/{file_id}/templates [get]
func UserGetFileTemplates(c *gin.Context) {
	eid := config.GetEID(c)
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	if _, err := service.GetViewableRecordingFile(c.Request.Context(), eid, config.GetUserId(c), fileID); err != nil {
		if errors.Is(err, service.ErrRecordingFileForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权查看该录音文件"))
			return
		}
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
		return
	}

	svc := service.NewRecordingAdminService(eid)
	summaries, err := svc.ListFileSummaries(c, fileID)
	if err != nil {
		logger.SysErrorf("【录音】获取文件模板列表失败: eid=%d file_id=%d err=%v", eid, fileID, err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(summaries))
}

// GetFileParseStatus godoc
// @Summary 获取文件解析状态（转写/纪要/洞察）
// @Description 返回文件的三阶段解析状态：转写、纪要、洞察
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Success 200 {object} model.CommonResponse{data=object} "解析状态"
// @Router /api/recordings/files/{file_id}/parse-status [get]
func GetFileParseStatus(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	eid := config.GetEID(c)
	// 权限放开：parse-status 供其他知识库（团队/共享库）使用，只要求用户对文件所在知识库有查看权限，
	// 不再要求文件创建者是当前用户（GetViewableRecordingFile vs GetAccessibleRecordingFile）。
	if _, err := service.GetViewableRecordingFile(c.Request.Context(), eid, config.GetUserId(c), fileID); err != nil {
		if errors.Is(err, service.ErrRecordingFileForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权查看该录音文件"))
			return
		}
		c.JSON(http.StatusOK, model.Success.ToResponse(nil))
		return
	}

	result := service.GetFileParseStatus(eid, fileID)
	c.JSON(http.StatusOK, model.Success.ToResponse(result))
}

// RetranscribeRecordingFile godoc
// @Summary 补触发转写
// @Description 对指定录音文件重新触发转写任务（document_parsing）。force_reparse=true 时绕过转写复用与秒解析缓存，真正重跑 ASR；缺省复用已有转写
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Param request body controller.RetranscribeRecordingFileRequest false "补触发参数"
// @Success 200 {object} model.CommonResponse{data=object} "补触发结果"
// @Router /api/recordings/files/{file_id}/retranscribe [post]
func RetranscribeRecordingFile(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	eid := config.GetEID(c)
	if _, err := service.GetViewableRecordingFile(c.Request.Context(), eid, config.GetUserId(c), fileID); err != nil {
		if errors.Is(err, service.ErrRecordingFileForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权操作该录音文件"))
			return
		}
		c.JSON(http.StatusOK, model.Success.ToResponse(nil))
		return
	}

	// 鉴权通过后再解析可选 body（空 body 按缺省 false，保持复用）
	var req RetranscribeRecordingFileRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	if err := service.RetranscribeRecordingFile(c.Request.Context(), eid, fileID, req.ForceReparse); err != nil {
		if errors.Is(err, service.ErrRetranscribeAlreadyProcessing) {
			c.JSON(http.StatusOK, model.Success.ToResponse(map[string]interface{}{"status": "processing", "message": err.Error()}))
			return
		}
		c.JSON(http.StatusInternalServerError, model.SystemError.ToNewErrorResponse(err.Error()))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(map[string]interface{}{"status": "pending"}))
}

// GetFileInsightPage godoc
// @Summary 获取录音文件的决策页面编排结果
// @Description 返回 Prompt 5 编排后的页面 JSON，没有则返回 404
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Success 200 {object} model.CommonResponse{data=object} "页面数据"
// @Router /api/recordings/files/{file_id}/insight-page [get]
func GetFileInsightPage(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	eid := config.GetEID(c)

	if _, err := service.GetViewableRecordingFile(c.Request.Context(), eid, config.GetUserId(c), fileID); err != nil {
		if errors.Is(err, service.ErrRecordingFileForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权查看该录音文件"))
			return
		}
		c.JSON(http.StatusOK, model.Success.ToResponse(nil))
		return
	}

	page, err := model.GetRecordingFileInsightPageByFileID(fileID)
	if err != nil {
		c.JSON(http.StatusOK, model.Success.ToResponse(nil))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(page))
}

// GetFileInsightBackground godoc
// @Summary 获取洞察协同研讨背景
// @Description 返回本次洞察生成使用的个人、企业、历史和纪要背景快照
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Success 200 {object} model.CommonResponse{data=service.InsightBackground}
// @Router /api/recordings/files/{file_id}/insight-context [get]
func GetFileInsightBackground(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	background, err := service.GetInsightBackground(c.Request.Context(), config.GetEID(c), config.GetUserId(c), fileID)
	if err != nil {
		if errors.Is(err, service.ErrInsightContextForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权查看该洞察背景"))
			return
		}
		logger.SysErrorf("【洞察】读取协同背景失败 fileID=%d err=%v", fileID, err)
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("读取洞察背景失败"))
		return
	}
	background.Scene = displayScene(background.Scene, background.InsightPerspective)
	c.JSON(http.StatusOK, model.Success.ToResponse(background))
}

// PromoteFileInsightExternalConstraints godoc
// @Summary 将当前洞察补充背景保存为长期记忆
// @Description 只有用户明确确认已保存的当前文件补充背景后，才升级为可跨会议召回的用户确认记忆
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Param request body service.PromoteInsightExternalConstraintsRequest true "待升级的补充背景"
// @Success 200 {object} model.CommonResponse
// @Router /api/recordings/files/{file_id}/memory-promotions [post]
func PromoteFileInsightExternalConstraints(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	var req service.PromoteInsightExternalConstraintsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	err = service.PromoteInsightExternalConstraints(c.Request.Context(), config.GetEID(c), config.GetUserId(c), fileID, req.ExternalConstraints)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInsightContextForbidden):
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权操作该洞察背景"))
		case errors.Is(err, service.ErrInsightContextEmpty), errors.Is(err, service.ErrInsightContextNotSaved):
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse(err.Error()))
		default:
			logger.SysErrorf("【洞察】升级补充背景记忆失败 fileID=%d err=%v", fileID, err)
			c.JSON(http.StatusInternalServerError, model.SystemError.ToNewErrorResponse("保存洞察补充背景失败"))
		}
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(gin.H{"ok": true}))
}

// ChatFileInsightWorkshop godoc
// @Summary 洞察背景协同对话
// @Description 基于当前背景与纪要进行补充说明对话，不直接覆盖洞察结果
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Param request body service.InsightWorkshopChatRequest true "协同对话请求"
// @Success 200 {object} model.CommonResponse{data=service.InsightWorkshopChatResponse}
// @Router /api/recordings/files/{file_id}/insight-context/chat [post]
func ChatFileInsightWorkshop(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	var req service.InsightWorkshopChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	response, err := service.ChatInsightWorkshop(c.Request.Context(), config.GetEID(c), config.GetUserId(c), fileID, req)
	if err != nil {
		if errors.Is(err, service.ErrInsightContextForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权使用该洞察协同对话"))
			return
		}
		if errors.Is(err, service.ErrInsightContextEmpty) {
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("补充说明不能为空"))
			return
		}
		logger.SysErrorf("【洞察】协同对话失败 fileID=%d err=%v", fileID, err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToNewErrorResponse("洞察协同对话失败"))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(response))
}

// GetMyQueuedCount godoc
// @Summary 获取当前用户排队中的录音文件数
// @Description 返回当前用户排队等待解析的录音文件数量（parsing_status=pending）
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Success 200 {object} model.CommonResponse{data=object} "排队数量"
// @Router /api/recordings/my-queued-count [get]
func GetMyQueuedCount(c *gin.Context) {
	eid := config.GetEID(c)
	userID := config.GetUserId(c)
	count := service.CountMyQueuedFiles(eid, userID)
	c.JSON(http.StatusOK, model.Success.ToResponse(map[string]int64{
		"queued_count": count,
	}))
}

// GetFileTranscription godoc
// @Summary 获取录音文件的转写 Markdown
// @Description 返回带说话人/时间戳的转写 Markdown（复用导出渲染逻辑）；原始 JSON 通过文件摘要接口获取
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// GetFileTranscription godoc
// @Summary 获取转写详情 Markdown
// @Description 获取转写 Markdown（不处理注释内容，完整保留隐藏注释供前端/页面富文本渲染）
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Success 200 {object} model.CommonResponse{data=object}
// @Router /api/recordings/files/{file_id}/transcription [get]
func GetFileTranscription(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	eid := config.GetEID(c)

	viewFile, err := service.GetViewableRecordingFile(c.Request.Context(), eid, config.GetUserId(c), fileID)
	if err != nil {
		if errors.Is(err, service.ErrRecordingFileForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权查看该录音文件"))
			return
		}
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
		return
	}

	// 获取转写详情：stripComments = false 不处理注释，完整保留供前端富文本渲染
	md, fileName, err := service.GetTranscriptMarkdown(c.Request.Context(), eid, fileID, false)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
		} else {
			logger.SysErrorf("【录音】获取转写失败: eid=%d file_id=%d err=%v", eid, fileID, err)
			c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		}
		return
	}

	stats := service.CalculateTranscriptSpeakerStats(md)

	// 下发转写来源，供前端/移动端把端侧临时候选（client_provisional/client_fallback）
	// 标注为「本地候选、服务端转写待完成」，不误导成正式识别结果。
	transcriptionSource := ""
	if viewFile != nil {
		transcriptionSource = model.ParseFileTranscriptionSource(viewFile.CleaningRuleInfo)
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(map[string]interface{}{
		"file_id":              fileID,
		"content":              md,
		"file_name":            fileName,
		"speaker_stats":        stats,
		"transcription_source": transcriptionSource,
	}))
}

// ExportTranscript godoc
// @Summary 获取转写导出 Markdown
// @Description 将转写转换为带说话人/时间/内容的纯净 Markdown 返回（处理注释内容，100% 剥离隐藏注释）
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Success 200 {object} model.CommonResponse{data=object}
// @Router /api/recordings/files/{file_id}/transcription/export [get]
func ExportTranscript(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	eid := config.GetEID(c)
	if _, err := service.GetViewableRecordingFile(c.Request.Context(), eid, config.GetUserId(c), fileID); err != nil {
		if errors.Is(err, service.ErrRecordingFileForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权查看该录音文件"))
			return
		}
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
		return
	}

	// 导出转写：stripComments = true 剥离全部隐藏注释，向用户交付纯净 Markdown
	md, fileName, err := service.GetTranscriptMarkdown(c.Request.Context(), eid, fileID, true)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
		} else {
			logger.SysErrorf("【录音】导出转写失败: eid=%d file_id=%d err=%v", eid, fileID, err)
			c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		}
		return
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(map[string]interface{}{
		"file_id":   fileID,
		"markdown":  md,
		"file_name": fileName,
	}))
}

// BindTranscriptSpeakerRequest 说话人绑定人员请求
type BindTranscriptSpeakerRequest struct {
	// SelectedSpeaker 全文替换模式必填；片段模式可省略（取选中片段自身的说话人）
	SelectedSpeaker string `json:"selected_speaker"`
	ContactID       string `json:"contact_id" binding:"required"`
	// Segments 为空表示全文替换该说话人（兼容旧前端）；非空表示只关联选中片段
	Segments []service.SpeakerSegmentRef `json:"segments"`
	// Baseline 出现即表示同时记录一段该人员的声音基准；起止时间必传，区间可落在录音任意位置（与选中片段无关）
	Baseline *service.BindSpeakerBaselineInput `json:"baseline"`
}

// BindTranscriptSpeaker godoc
// @Summary 音频转写说话人绑定人员
// @Description 把选中片段（或整段转写）的说话人关联到指定人员，在转写中内嵌隐藏元数据注释并保持双源同步；可选同时记录一段该人员的声音基准（起止时间必传，区间可落在录音任意位置、与选中片段无关；先落一条待切片基准，由后台切片，响应不再返回基准，前端从人员基准列表获取成品）
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Param request body BindTranscriptSpeakerRequest true "绑定参数"
// @Success 200 {object} model.CommonResponse{data=service.BindTranscriptSpeakerResult}
// @Router /api/recordings/files/{file_id}/transcription/bind-speaker [post]
func BindTranscriptSpeaker(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	var req BindTranscriptSpeakerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	eid := config.GetEID(c)
	userID := config.GetUserId(c)

	res, err := service.BindTranscriptSpeakerToContact(c.Request.Context(), service.BindTranscriptSpeakerInput{
		Eid:             eid,
		FileID:          fileID,
		UserID:          userID,
		SelectedSpeaker: req.SelectedSpeaker,
		ContactHashID:   req.ContactID,
		Segments:        req.Segments,
		Baseline:        req.Baseline,
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrRecordingFileForbidden):
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权操作该录音文件"))
		case errors.Is(err, service.ErrRecordingSpeakerRequired):
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("说话人不能为空"))
		case errors.Is(err, service.ErrRecordingContactNotFound):
			c.JSON(http.StatusNotFound, model.NotFound.ToNewErrorResponse("人员不存在或已删除"))
		case errors.Is(err, service.ErrRecordingTranscriptEmpty):
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("转写内容为空"))
		case errors.Is(err, service.ErrTranscriptChanged):
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("转写已变更，请刷新后重选片段"))
		case errors.Is(err, service.ErrSpeakerBaselineRangeInvalid):
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse(service.ErrSpeakerBaselineRangeInvalid.Error()))
		case errors.Is(err, service.ErrSpeakerBaselineSilentClip):
			// 用户框选的区间基本是静音：这是可纠正的输入问题，不是系统故障。
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse(service.ErrSpeakerBaselineSilentClip.Error()))
		case errors.Is(err, service.ErrSpeakerBaselineAudioMissing):
			c.JSON(http.StatusNotFound, model.NotFound.ToNewErrorResponse("原音频不可用，无法生成基准片段"))
		case errors.Is(err, gorm.ErrRecordNotFound):
			c.JSON(http.StatusNotFound, model.NotFound.ToNewErrorResponse("文件不存在"))
		default:
			logger.SysErrorf("【人员绑定】用户%d（企业%d）把录音%d的片段关联到人员%s：失败（%v）", userID, eid, fileID, req.ContactID, err)
			c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		}
		return
	}

	baselineNote := "未记录"
	if req.Baseline != nil {
		baselineNote = "已排队（后台切片）"
	}
	logger.Infof(c.Request.Context(), "【人员绑定】用户%d（企业%d）把录音%d的片段%s关联到人员%s：完成（替换 %d 段，基准片段%s）",
		userID, eid, fileID, speakerSegmentsOf(req.Segments), req.ContactID, res.ReplacedCount, baselineNote)

	c.JSON(http.StatusOK, model.Success.ToResponse(res))
}

// ListSpeakerBaselines godoc
// @Summary 按人员列出语音基准片段
// @Description 跨录音列出该人员的基准片段（含台词快照与来源文件），不可见录音自动过滤
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Param contact_id query string true "人员ID（HashID）"
// @Param limit query int false "每页条数，默认 20，最大 100"
// @Param offset query int false "偏移量，默认 0"
// @Success 200 {object} model.CommonResponse{data=object}
// @Router /api/recordings/speaker-baselines [get]
func ListSpeakerBaselines(c *gin.Context) {
	contactID, err := hashids.TryParseID(strings.TrimSpace(c.Query("contact_id")))
	if err != nil || contactID <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("contact_id 不能为空"))
		return
	}
	limit, offset := 20, 0
	if v := strings.TrimSpace(c.Query("limit")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 && n <= 100 {
			limit = n
		}
	}
	if v := strings.TrimSpace(c.Query("offset")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n >= 0 {
			offset = n
		}
	}

	items, total, err := service.ListSpeakerBaselines(c.Request.Context(), config.GetEID(c), config.GetUserId(c), contactID, limit, offset)
	if err != nil {
		logger.SysErrorf("【基准片段】列出人员%s的基准失败: %v", c.Query("contact_id"), err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		return
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(map[string]interface{}{
		"contact_id": c.Query("contact_id"),
		"items":      items,
		"total":      total,
	}))
}

// CreateSpeakerBaseline godoc
// @Summary 手动录制一条人员声音基准
// @Description 把一段用户跟着固定文案录下的音频直接存成该人员的声音基准（同步提纯 + 去前后静音 + 编码，不依赖任何录音）。不需要新增表字段：这类基准以 file_id=0 标识。
// @Tags 录音
// @Accept multipart/form-data
// @Produce json
// @Security BearerAuth
// @Param contact_id formData string true "人员ID（HashID）"
// @Param transcript_text formData string false "用户当时跟读的文案快照"
// @Param audio formData file true "录音文件（wav 等）"
// @Success 200 {object} model.CommonResponse{data=service.SpeakerBaselineItem}
// @Router /api/recordings/speaker-baselines [post]
func CreateSpeakerBaseline(c *gin.Context) {
	contactID, err := hashids.TryParseID(strings.TrimSpace(c.PostForm("contact_id")))
	if err != nil || contactID <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("contact_id 不能为空"))
		return
	}
	fileHeader, err := c.FormFile("audio")
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("请提供录音文件"))
		return
	}
	// 15 秒 16k 单声道 wav ≈ 480KB，留 8MB 给直接打接口的其它格式。
	// 太小会在解 multipart 时就失败，不便于用户看清原因。
	if fileHeader.Size <= 0 || fileHeader.Size > 8<<20 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("录音文件为空或过大"))
		return
	}
	file, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("读取录音文件失败"))
		return
	}
	defer file.Close()
	audioBytes, err := io.ReadAll(io.LimitReader(file, 8<<20))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("读取录音文件失败"))
		return
	}

	eid := config.GetEID(c)
	userID := config.GetUserId(c)
	item, err := service.CreateManualSpeakerBaseline(c.Request.Context(), service.CreateManualSpeakerBaselineInput{
		Eid:            eid,
		UserID:         userID,
		ContactID:      contactID,
		AudioBytes:     audioBytes,
		TranscriptText: c.PostForm("transcript_text"),
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrRecordingContactNotFound):
			c.JSON(http.StatusNotFound, model.NotFound.ToNewErrorResponse("人员不存在或已删除"))
		case errors.Is(err, service.ErrSpeakerBaselineManualAudioInvalid),
			errors.Is(err, service.ErrSpeakerBaselineManualTooLong),
			errors.Is(err, service.ErrSpeakerBaselineManualTooShort),
			errors.Is(err, service.ErrSpeakerBaselineManualTooFewWords),
			errors.Is(err, service.ErrSpeakerBaselineSilentClip):
			// 都是「用户录的东西不能用」，是可纠正的输入问题，不是故障。
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse(err.Error()))
		case errors.Is(err, service.ErrSpeakerBaselineManualQuotaExceeded):
			// 配额满了也是可纠正的（删一条再录），用 409 而不是 400：
			// 请求本身没问题，是当前资源状态不允许。code 用 ParamError 与
			// 项目里其它 409 场景（action_runtime.go）保持一致。
			c.JSON(http.StatusConflict, model.ParamError.ToNewErrorResponse(err.Error()))
		case errors.Is(err, service.ErrFFmpegNotAvailable),
			errors.Is(err, service.ErrSpeakerBaselineStorageUnavailable),
			errors.Is(err, service.ErrSpeakerBaselineTimeout):
			logger.SysErrorf("【基准片段】用户%d（企业%d）手动录制人员%d的样本：暂不可用（%v）", userID, eid, contactID, err)
			c.JSON(http.StatusServiceUnavailable, model.SystemError.ToNewErrorResponse("语音处理服务暂不可用，请稍后重试"))
		default:
			logger.SysErrorf("【基准片段】用户%d（企业%d）手动录制人员%d的样本：失败（%v）", userID, eid, contactID, err)
			c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		}
		return
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(item))
}

// DeleteSpeakerBaseline godoc
// @Summary 删除语音基准片段
// @Description 软删基准片段并清理切片音频
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Param baseline_id path string true "基准片段ID（HashID）"
// @Success 200 {object} model.CommonResponse
// @Router /api/recordings/speaker-baselines/{baseline_id} [delete]
func DeleteSpeakerBaseline(c *gin.Context) {
	baselineID, err := hashids.TryParseID(c.Param("baseline_id"))
	if err != nil || baselineID <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("基准片段ID不合法"))
		return
	}
	if err := service.DeleteSpeakerBaseline(c.Request.Context(), config.GetEID(c), config.GetUserId(c), baselineID); err != nil {
		switch {
		case errors.Is(err, service.ErrSpeakerBaselineNotFound):
			c.JSON(http.StatusNotFound, model.NotFound.ToNewErrorResponse("基准片段不存在"))
		case errors.Is(err, service.ErrSpeakerBaselineManualNotOwner):
			// 看得见但不能删：说清原因，别让他以为功能坏了。
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse(err.Error()))
		case errors.Is(err, service.ErrRecordingFileForbidden):
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权操作该基准片段"))
		default:
			logger.SysErrorf("【基准片段】用户%d（企业%d）删除基准%s：失败（%v）", config.GetUserId(c), config.GetEID(c), c.Param("baseline_id"), err)
			c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		}
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(nil))
}

// PlaySpeakerBaselineAudio godoc
// @Summary 播放语音基准片段
// @Description 返回基准片段音频（支持 Range，可拖动进度）
// @Tags 录音
// @Produce audio/mpeg
// @Security BearerAuth
// @Param baseline_id path string true "基准片段ID（HashID）"
// @Success 200 {file} binary
// @Router /api/recordings/speaker-baselines/{baseline_id}/audio [get]
func PlaySpeakerBaselineAudio(c *gin.Context) {
	baselineID, err := hashids.TryParseID(c.Param("baseline_id"))
	if err != nil || baselineID <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("基准片段ID不合法"))
		return
	}
	// 端侧声纹库要的是模型能吃的采样格式，不是播放格式；两者共用同一套权限校验。
	pcm16k := strings.EqualFold(strings.TrimSpace(c.Query("format")), "pcm16k")

	startedAt := time.Now()
	var (
		data []byte
		mime string
	)
	if pcm16k {
		data, mime, err = service.OpenSpeakerBaselinePCM(c.Request.Context(), config.GetEID(c), config.GetUserId(c), baselineID)
	} else {
		data, mime, err = service.OpenSpeakerBaselineAudio(c.Request.Context(), config.GetEID(c), config.GetUserId(c), baselineID)
	}
	if err != nil {
		switch {
		case errors.Is(err, service.ErrSpeakerBaselineNotFound), errors.Is(err, service.ErrSpeakerBaselineAudioMissing):
			c.JSON(http.StatusNotFound, model.NotFound.ToNewErrorResponse("基准片段音频不存在"))
		case errors.Is(err, service.ErrRecordingFileForbidden):
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权播放该基准片段"))
		case errors.Is(err, service.ErrSpeakerBaselinePCMUnavailable), errors.Is(err, service.ErrSpeakerBaselineSoundUnknown), errors.Is(err, service.ErrFFmpegNotAvailable), errors.Is(err, service.ErrSpeakerBaselineTimeout), errors.Is(err, service.ErrSpeakerBaselineBusy):
			// 切片在、但转不出可用的 PCM（或转码/排队超时）：对端来说等价于
			// 「还没准备好」，让他过一会儿再试。用 404 而不是 5xx 是因为
			// 端侧同步按「这条暂时取不到，跳过」处理，不该触发重试风暴。
			logger.SysErrorf("【基准片段】用户%d（企业%d）取基准%s的 PCM：失败（%v）", config.GetUserId(c), config.GetEID(c), c.Param("baseline_id"), err)
			c.JSON(http.StatusNotFound, model.NotFound.ToNewErrorResponse("基准片段暂不可用"))
		default:
			logger.SysErrorf("【基准片段】用户%d（企业%d）播放基准%s：失败（%v）", config.GetUserId(c), config.GetEID(c), c.Param("baseline_id"), err)
			c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		}
		return
	}

	if pcm16k {
		// 转码是秒级操作，端侧同步会连续拉几十条：没有成功日志就无法判断
		// 「慢」和「失败」哪个在拖时间（失败日志只有出错时才打）。
		logger.SysLogf("【基准片段】用户%d（企业%d）取基准%d的 PCM：成功（%d 字节，耗时%s）",
			config.GetUserId(c), config.GetEID(c), baselineID, len(data), time.Since(startedAt).Round(time.Millisecond))
	}
	c.Header("Content-Type", mime)
	c.Header("Content-Disposition", "inline")
	c.Header("Cache-Control", "private, max-age=3600")
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, bytes.NewReader(data))
}

// ListSpeakerBaselineRegistry godoc
// @Summary 声纹库增量同步：列出已完成的语音基准
// @Description 按游标翻页给出本企业已切片完成的基准（不按人员过滤），供端侧声纹库增量拉取。
// @Tags 录音
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "游标（上一页返回的 next_cursor）；不传从头开始"
// @Param limit query int false "每页条数，默认 50，最大 100；越界值静默收敛到默认值"
// @Success 200 {object} model.CommonResponse{data=service.SpeakerBaselineRegistryPage}
// @Failure 401 {object} model.CommonResponse "未登录或 token 失效"
// @Failure 500 {object} model.CommonResponse "查询失败"
// @Router /api/recordings/speaker-baseline-registry [get]
func ListSpeakerBaselineRegistry(c *gin.Context) {
	limit := 50
	if v := strings.TrimSpace(c.Query("limit")); v != "" {
		if n, perr := strconv.Atoi(v); perr == nil && n > 0 && n <= 100 {
			limit = n
		}
	}
	cursor := service.DecodeSpeakerBaselineRegistryCursor(strings.TrimSpace(c.Query("cursor")))

	page, err := service.ListSpeakerBaselineRegistry(c.Request.Context(), config.GetEID(c), config.GetUserId(c), cursor, limit)
	if err != nil {
		logger.SysErrorf("【声纹库】用户%d（企业%d）拉基准注册表：失败（%v）", config.GetUserId(c), config.GetEID(c), err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(page))
}

// GetTranscriptSegmentAudio godoc
// @Summary 取转写某一段的音频（16k 单声道 wav）
// @Description 上传后自动认人用：按云端转写的段号切出该段音频，供端侧算声纹向量。段号与 bind-speaker 的 segments[].index 同源。
// @Tags 录音
// @Produce audio/wav
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Param segment_index path int true "段号（1 基，与转写渲染的段落一致）"
// @Success 200 {file} binary
// @Router /api/recordings/files/{file_id}/transcription/segments/{segment_index}/audio [get]
func GetTranscriptSegmentAudio(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil || fileID <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("文件ID不合法"))
		return
	}
	segmentIndex, err := strconv.Atoi(strings.TrimSpace(c.Param("segment_index")))
	if err != nil || segmentIndex <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("段号不合法"))
		return
	}

	res, err := service.OpenTranscriptSegmentPCM(
		c.Request.Context(), config.GetEID(c), config.GetUserId(c), fileID, segmentIndex,
	)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrSpeakerBaselineSegmentInvalid):
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse(service.ErrSpeakerBaselineSegmentInvalid.Error()))
		case errors.Is(err, service.ErrSpeakerBaselineSegmentTooShort):
			// 太短不是错误：端侧据此跳过这段即可，用 404 语义上更贴近
			// 「这段没有可用的声音样本」，且不会让端侧把它当成需要重试的故障。
			c.JSON(http.StatusNotFound, model.NotFound.ToNewErrorResponse(service.ErrSpeakerBaselineSegmentTooShort.Error()))
		case errors.Is(err, service.ErrRecordingTranscriptEmpty):
			c.JSON(http.StatusNotFound, model.NotFound.ToNewErrorResponse("转写尚未完成"))
		case errors.Is(err, service.ErrSpeakerBaselineAudioMissing):
			c.JSON(http.StatusNotFound, model.NotFound.ToNewErrorResponse("原音频不可用"))
		case errors.Is(err, service.ErrRecordingFileForbidden):
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权访问该录音"))
		case errors.Is(err, service.ErrSpeakerBaselinePCMUnavailable),
			errors.Is(err, service.ErrSpeakerBaselineSoundUnknown),
			errors.Is(err, service.ErrFFmpegNotAvailable),
			errors.Is(err, service.ErrSpeakerBaselineTimeout):
			logger.SysErrorf("【段音频】用户%d（企业%d）取文件%d第%d段音频：失败（%v）",
				config.GetUserId(c), config.GetEID(c), fileID, segmentIndex, err)
			c.JSON(http.StatusNotFound, model.NotFound.ToNewErrorResponse("该段音频暂不可用"))
		default:
			logger.SysErrorf("【段音频】用户%d（企业%d）取文件%d第%d段音频：失败（%v）",
				config.GetUserId(c), config.GetEID(c), fileID, segmentIndex, err)
			c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		}
		return
	}

	// 只回音频字节。段号 / 说话人标签 / 区间**不放响应头**：
	// 端侧本来就有完整转写（段号与标签都来自它自己解析的那份），
	// 再回一遍是冗余，而且中文标签要 URL 编码、客户端还得记得解码，
	// 多一个容易用错的约定。需要这些元信息请直接查转写接口。
	c.Header("Content-Type", res.Mime)
	c.Header("Content-Disposition", "inline")
	c.Header("Cache-Control", "private, max-age=3600")
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, bytes.NewReader(res.Data))
}

// speakerSegmentsOf 拼接选中段号用于日志（全文替换记为 all）。
func speakerSegmentsOf(refs []service.SpeakerSegmentRef) string {
	if len(refs) == 0 {
		return "all"
	}
	indexes := make([]string, 0, len(refs))
	for _, ref := range refs {
		indexes = append(indexes, strconv.Itoa(ref.Index))
	}
	return strings.Join(indexes, ",")
}

// RunRecordingPipeline godoc
// @Summary 继续生成录音管线
// @Description 检查纪要/洞察/页面状态，缺什么补什么。不重新转写，只填补缺失步骤。异步执行，前端轮询 parse-status 获取进度。
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Success 200 {object} model.CommonResponse "所有步骤已完成，无需处理"
// @Success 202 {object} model.CommonResponse "已触发继续生成"
// @Failure 400 {object} model.CommonResponse "参数错误或文件不存在"
// @Router /api/recordings/files/{file_id}/pipeline [post]
func RunRecordingPipeline(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	eid := config.GetEID(c)
	userID := config.GetUserId(c)

	result, err := service.RunRecordingPipeline(c.Request.Context(), eid, fileID, userID)
	if err != nil {
		if errors.Is(err, service.ErrRecordingFileForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权操作该录音文件"))
			return
		}
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse(err.Error()))
		return
	}

	if result.MeetingMinutes == service.PipelineStepSkipped &&
		result.Insights == service.PipelineStepSkipped &&
		result.InsightPage == service.PipelineStepSkipped {
		c.JSON(http.StatusOK, model.Success.ToResponse(result))
	} else {
		c.JSON(http.StatusAccepted, model.Success.ToResponse(result))
	}
}

// RegenerateInsights godoc
// @Summary 重新生成洞察
// @Description 默认仅重新生成洞察；请求体显式设置 regenerate_from_minutes=true 时先重新生成纪要再生成洞察（不重新转写）。异步执行，前端轮询 parse-status。
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Param request body service.InsightRegenerationRequest true "洞察重生成请求（regenerate_from_minutes 可选，默认 false；兼容 scene/mode）"
// @Success 202 {object} model.CommonResponse "已触发洞察重新生成"
// @Failure 400 {object} model.CommonResponse "参数错误或文件不存在"
// @Router /api/recordings/files/{file_id}/insights/regenerate [post]
func RegenerateInsights(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	eid := config.GetEID(c)
	userID := config.GetUserId(c)
	var req service.InsightRegenerationRequest
	var request *service.InsightRegenerationRequest
	if err := c.ShouldBindJSON(&req); err == nil {
		request = &req
	} else if !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	if err := service.RegenerateInsightsWithContext(c.Request.Context(), eid, userID, fileID, request); err != nil {
		if errors.Is(err, service.ErrInsightContextForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权操作该文件"))
			return
		}
		if errors.Is(err, service.ErrInvalidInsightPerspective) {
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("不支持的洞察场景"))
			return
		}
		if errors.Is(err, service.ErrInsightContextEmpty) {
			c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("洞察背景不能为空"))
			return
		}
		logger.SysErrorf("【洞察】触发重新生成失败 fileID=%d err=%v", fileID, err)
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("重新生成洞察失败"))
		return
	}

	logger.Infof(c, "【洞察】触发重新生成: fileID=%d eid=%d userID=%d", fileID, eid, userID)
	c.JSON(http.StatusAccepted, model.Success.ToResponse(gin.H{"ok": true}))
}

// ReExtractEntities godoc
// @Summary 重新抽取实体
// @Description 根据录音配置中的历史记忆设置，重新抽取文件的实体。不重新转写和纪要，依赖文件已有内容。
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Success 202 {object} model.CommonResponse "已触发实体抽取"
// @Failure 400 {object} model.CommonResponse "参数错误或文件不存在"
// @Router /api/recordings/files/{file_id}/entities/extract [post]
func ReExtractEntities(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	eid := config.GetEID(c)

	// 重新抽取会写入通用实体与会议记忆，必须由该个人录音创建者发起。
	if _, err := service.GetAccessibleRecordingFile(c.Request.Context(), eid, config.GetUserId(c), fileID, true); err != nil {
		if errors.Is(err, service.ErrRecordingFileForbidden) {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToNewErrorResponse("无权操作该录音文件"))
			return
		}
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("文件不存在"))
		return
	}

	// 读取录音配置获取历史记忆设置
	cfg, err := model.ValidateOrCreateRecordingConfig(eid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.SystemError.ToErrorResponse(err))
		return
	}

	memCfg := cfg.MemoryExtraction
	if memCfg == nil {
		memCfg = &model.MemoryExtractionConfig{Enabled: true, Types: []string{model.EntityTypePerson, model.EntityTypeMatter, model.EntityTypeCommitment}}
	}

	// 异步执行实体抽取
	go func() {
		ctx := context.Background()
		extractor := rag.NewEntityExtractionService(model.DB)

		if memCfg.IsEffectivelyEnabled() {
			var file model.File
			if err := model.DB.Where("id = ?", fileID).First(&file).Error; err != nil {
				logger.SysErrorf("【实体抽取】查询文件失败: fileID=%d err=%v", fileID, err)
				return
			}
			body, err := model.GetLastFileBodyByFileID(eid, fileID)
			if err != nil {
				logger.SysErrorf("【实体抽取】读取文件内容失败: fileID=%d err=%v", fileID, err)
				return
			}
			content, err := body.GetContent()
			if err != nil {
				logger.SysErrorf("【实体抽取】解析文件内容失败: fileID=%d err=%v", fileID, err)
				return
			}

			if err := extractor.ExtractAndStoreForFileContentWithTypes(ctx, eid, fileID, content, memCfg.Types); err != nil {
				logger.SysErrorf("【实体抽取】按配置类型抽取失败: fileID=%d err=%v", fileID, err)
			} else {
				logger.Infof(ctx, "【实体抽取】按配置类型完成: fileID=%d types=%v", fileID, memCfg.Types)
			}

			// 元信息实体抽取（文件名、知识库名、空间名），仅当配置类型包含 Document 时执行
			if model.ContainsString(memCfg.Types, model.EntityTypeDocument) {
				if err := extractor.ExtractAndStoreForFileMeta(ctx, eid, fileID); err != nil {
					logger.SysErrorf("【实体抽取】元信息抽取失败: fileID=%d err=%v", fileID, err)
				}
			}

			// 安心录专属实体属性记忆从已有纪要的 memory_entities 编译，
			// 不修改通用 RAG 实体模型；旧纪要没有该字段时安全返回空结果。
			if _, err := service.CompileRecordingEntityMemory(ctx, eid, fileID, file.UserID); err != nil {
				logger.SysErrorf("【实体记忆】重新编译失败: fileID=%d err=%v", fileID, err)
			}
		}
	}()

	logger.Infof(c, "【实体抽取】触发重新抽取: fileID=%d eid=%d", fileID, eid)
	c.JSON(http.StatusAccepted, model.Success.ToResponse(gin.H{"ok": true}))
}

// MoveRecordingFileToGroup godoc
// @Summary 移动录音文件至分组
// @Description 修改录音文件的 group_id；group_id=0 表示移出分组（未分组）。分组必须为当前用户创建的录音文件分组（type=8）
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Param request body object true "请求体" {"group_id":0}
// @Success 200 {object} model.CommonResponse{data=object}
// @Failure 400 {object} model.CommonResponse
// @Failure 403 {object} model.CommonResponse
// @Failure 404 {object} model.CommonResponse
// @Failure 500 {object} model.CommonResponse
// @Router /api/recordings/files/{file_id}/group [put]
func MoveRecordingFileToGroup(c *gin.Context) {
	eid := config.GetEID(c)
	userID := config.GetUserId(c)
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	// group_id 用指针区分"缺参"与 0（0 = 移出分组，合法值，不能用 binding:"required"）
	var req struct {
		GroupID *int64 `json:"group_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	if req.GroupID == nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("缺少 group_id 参数"))
		return
	}
	if err := validateRecordingGroupID(c, eid, userID, *req.GroupID); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	// 文件归属校验：存在、未删除、属于当前用户、是录音文件（与"我的录音"列表过滤一致）
	var file model.File
	if err := model.DB.Where("eid = ? AND id = ? AND is_deleted = ?", eid, fileID, false).First(&file).Error; err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(nil))
		return
	}
	if file.UserID != userID {
		c.JSON(http.StatusForbidden, model.AuthFailed.ToResponse(nil))
		return
	}
	if !file.IsRecordingOriginType() {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("仅支持移动录音文件"))
		return
	}

	if err := model.DB.Model(&model.File{}).Where("id = ?", fileID).Update("group_id", *req.GroupID).Error; err != nil {
		logger.SysErrorf("【录音】移动文件分组失败: eid=%d file_id=%d err=%v", eid, fileID, err)
		c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(map[string]interface{}{
		"file_id":  fileID,
		"group_id": *req.GroupID,
	}))
}

// CreateRecordingShare godoc
// @Summary 创建录音分享链接
// @Description 生成分享链接（share_id），无有效期，参考 /api/shares 智能体分享模式
// @Tags 录音
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param file_id path string true "文件ID（HashID）"
// @Success 200 {object} model.CommonResponse{data=object}
// @Router /api/recordings/files/{file_id}/share [post]
func CreateRecordingShareHandler(c *gin.Context) {
	fileID, err := hashids.TryParseID(c.Param("file_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	eid := config.GetEID(c)
	userID := config.GetUserId(c)

	shareID, err := service.CreateRecordingShare(c.Request.Context(), eid, fileID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(map[string]interface{}{"share_id": shareID}))
}

// GetSharedRecording godoc
// @Summary 匿名访问分享的录音内容
// @Description 通过 share_id 匿名访问录音的转写、纪要、洞察、总结内容（无需登录）
// @Tags 录音
// @Produce json
// @Param share_id path string true "分享ID"
// @Success 200 {object} model.CommonResponse{data=object}
// @Router /api/recordings/shared/{share_id} [get]
func GetSharedRecording(c *gin.Context) {
	shareID := strings.TrimSpace(c.Param("share_id"))
	if shareID == "" {
		c.JSON(http.StatusBadRequest, model.ParamError.ToNewErrorResponse("empty share_id"))
		return
	}

	data, err := service.GetSharedRecordingContent(c.Request.Context(), shareID)
	if err != nil {
		c.JSON(http.StatusOK, model.NotFound.ToNewErrorResponse("分享不存在"))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(data))
}
