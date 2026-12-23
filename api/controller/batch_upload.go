package controller

import (
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/utils"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service"
	"github.com/gin-gonic/gin"
)

// BatchUploadController 批量上传控制器
type BatchUploadController struct {
	manager         *service.BatchUploadManager
	progressStorage *service.ProgressStorage
}

// NewBatchUploadController 创建批量上传控制器
func NewBatchUploadController() *BatchUploadController {
	manager := service.GetBatchUploadManagerInstance()
	return &BatchUploadController{
		manager:         manager,
		progressStorage: manager.GetProgressStorage(),
	}
}

// InitBatchUpload 初始化批量上传
// @Summary 初始化批量上传
// @Description 创建批量上传会话，返回批次ID、上传令牌和同名文件列表。请求体可选携带 origin_type / origin_source / origin_ref_id，用于显式标记“我的录音”来源；不传则保持默认来源逻辑。
// @Tags 批量上传
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body service.BatchInitRequest true "批量上传初始化请求"
// @Success 200 {object} model.CommonResponse{data=service.BatchInitResponse} "初始化成功，duplicate_files 包含已存在的同名文件信息"
// @Failure 400 {object} model.CommonResponse "请求参数错误"
// @Failure 403 {object} model.CommonResponse "权限不足"
// @Failure 500 {object} model.CommonResponse "服务器内部错误"
// @Router /api/files/upload/batch/init [post]
func (ctrl *BatchUploadController) InitBatchUpload(c *gin.Context) {
	var req service.BatchInitRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	eid := config.GetEID(c)
	userID := config.GetUserId(c)

	library, err := model.GetLibraryByID(eid, req.LibraryID)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("知识库不存在")))
		return
	}

	basePath := strings.TrimSpace(req.BasePath)
	if basePath == "" || basePath == "/" {
		permission, err := service.GetUserPermission(eid, model.RESOURCE_TYPE_LIBRARY, req.LibraryID, userID)
		if err != nil || permission < model.PERMISSION_EDIT_KNOWLEDGE {
			c.JSON(http.StatusForbidden, model.AuthFailed.ToResponse(errors.New("无权限上传到此知识库")))
			return
		}
	} else {
		basePath = path.Clean("/" + strings.TrimPrefix(basePath, "/"))
		targetFolder, err := model.GetFileByPathAndLibraryNotDeleted(eid, req.LibraryID, basePath)
		if err != nil || targetFolder == nil || targetFolder.Type != model.FILE_TYPE_DIR {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("目标文件夹不存在")))
			return
		}

		permission, err := service.GetUserPermission(eid, model.RESOURCE_TYPE_FILE, targetFolder.ID, userID)
		if err != nil || permission < model.PERMISSION_EDIT_KNOWLEDGE {
			c.JSON(http.StatusForbidden, model.AuthFailed.ToResponse(errors.New("无权限上传到目标文件夹")))
			return
		}
	}

	// 验证文件结构
	if err := validateFileStructure(req.FileStructure); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	if !library.IsPersonalLibrary() {
		// 检查功能是否可用
		params := map[string]interface{}{
			"from": "document",
			"op":   "add",
		}
		_, err := knowledgeBaseFeatureAvailable(c, "knowledge_base", params)
		if err != nil {
			c.JSON(http.StatusForbidden, model.FeatureNotAvailableError.ToResponse(err))
			return
		}
	}

	if err := checkStorageQuotaForLibrary(c, library, req.TotalSize); err != nil {
		if writeStorageQuotaError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
		return
	}

	// 创建批量上传会话
	batch, duplicateFiles, err := ctrl.manager.CreateBatch(eid, userID, &req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
		return
	}

	fileMappings := make(map[string]string)
	for fileID, fileUpload := range batch.GetFilesCopy() {
		fileMappings[fileUpload.RelativePath] = fileID
	}

	response := &service.BatchInitResponse{
		BatchID:        batch.ID,
		UploadToken:    batch.UploadToken,
		MaxConcurrent:  config.BATCH_UPLOAD_MAX_CONCURRENT,
		ChunkSize:      config.BATCH_UPLOAD_CHUNK_SIZE,
		FileMappings:   fileMappings,
		DuplicateFiles: duplicateFiles,
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(response))
}

// UploadFile 上传单个文件
// @Summary 上传单个文件
// @Description 上传批量上传中的单个文件，支持同名文件处理模式：sequence(默认)自动添加序号，replace删除原文件。可选传 hash 参数实现秒传（命中已有文件则跳过实际上传）
// @Tags 批量上传
// @Accept multipart/form-data
// @Produce json
// @Security BearerAuth
// @Param batch_id path string true "批次ID"
// @Param file formData file false "上传文件（秒传时可不传）"
// @Param upload_token formData string true "上传令牌"
// @Param file_upload_id formData string true "文件ID"
// @Param duplicate_mode formData string false "同名文件处理模式: sequence(默认,自动添加序号), replace(删除原文件)"
// @Param hash formData string false "文件哈希值，命中已有文件时跳过实际上传实现秒传"
// @Param client_transcript formData string false "客户端 ASR 转写 JSON，仅用于个人录音文件的回退"
// @Success 200 {object} model.CommonResponse "上传成功"
// @Failure 400 {object} model.CommonResponse "请求参数错误"
// @Failure 401 {object} model.CommonResponse "上传令牌无效"
// @Failure 404 {object} model.CommonResponse "批次不存在"
// @Failure 500 {object} model.CommonResponse "服务器内部错误"
// @Router /api/files/upload/batch/{batch_id}/file [post]
func (ctrl *BatchUploadController) UploadFile(c *gin.Context) {
	batchID := c.Param("batch_id")

	// 验证批次和权限
	batch, err := ctrl.manager.GetBatch(batchID)
	if err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
		return
	}
	// 获取上传参数
	uploadToken := c.PostForm("upload_token")
	fileID := c.PostForm("file_upload_id")
	duplicateMode := service.DuplicateMode(c.PostForm("duplicate_mode"))
	if duplicateMode == "" {
		duplicateMode = service.DuplicateModeSequence
	}

	// 验证file_id是否存在于批次中
	fileUpload, exists := batch.GetFileUpload(fileID)
	if !exists {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("无效的文件ID")))
		return
	}
	relativePath := fileUpload.RelativePath

	// 上传令牌校验后再处理可选客户端候选，避免未授权请求触发 JSON 解析。

	// 验证上传令牌
	if !ctrl.manager.ValidateUploadToken(batchID, uploadToken) {
		c.JSON(http.StatusUnauthorized, model.AuthFailed.ToResponse(errors.New("无效的上传令牌")))
		return
	}

	clientTranscriptJSON, transcriptErr := service.NormalizeClientTranscriptJSON(c.PostForm("client_transcript"))
	if transcriptErr != nil {
		// 候选转写是可选元数据，异常时只丢弃候选，不能阻断原始音频上传。
		logger.SysWarnf("【录音】忽略无效批量上传客户端转写候选: batch_id=%s file_upload_id=%s err=%v", batchID, fileID, transcriptErr)
		clientTranscriptJSON = ""
	}
	if clientTranscriptJSON != "" {
		library, libraryErr := model.GetLibraryByID(batch.EID, batch.LibraryID)
		if libraryErr != nil {
			logger.SysWarnf("【录音】读取知识库失败，忽略客户端转写候选: batch_id=%s file_upload_id=%s err=%v", batchID, fileID, libraryErr)
			clientTranscriptJSON = ""
		} else if !library.IsPersonalLibrary() {
			logger.SysWarnf("【录音】非个人知识库上传忽略客户端转写候选: batch_id=%s file_upload_id=%s", batchID, fileID)
			clientTranscriptJSON = ""
		} else {
			ext := strings.ToLower(path.Ext(relativePath))
			isRecordingAudio := false
			for _, supportedExt := range service.RecordingAudioFormats {
				if ext == supportedExt {
					isRecordingAudio = true
					break
				}
			}
			if !isRecordingAudio {
				logger.SysWarnf("【录音】非录音音频上传忽略客户端转写候选: batch_id=%s file_upload_id=%s ext=%s", batchID, fileID, ext)
				clientTranscriptJSON = ""
			}
		}
	}

	// 秒传：按 hash 查找已存在的上传文件记录
	hash := c.PostForm("hash")
	if hash != "" {
		existingUploadFile, err := model.GetUploadFileByEidHashAndSourceType(batch.EID, hash, model.UploadFileSourceUserUpload)
		if err == nil && existingUploadFile != nil {
			relativePath := existingUploadFile.FileName
			if fileUpload, exists := batch.GetFileUpload(fileID); exists {
				relativePath = fileUpload.RelativePath
			}

			library, libErr := model.GetLibraryByID(batch.EID, batch.LibraryID)
			if libErr != nil {
				c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("知识库不存在")))
				return
			}
			if err := checkStorageQuotaForLibrary(c, library, existingUploadFile.Size); err != nil {
				if writeStorageQuotaError(c, err) {
					return
				}
				c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
				return
			}

			task := &service.UploadTask{
				BatchID:              batchID,
				FileID:               fileID,
				RelativePath:         relativePath,
				UserID:               batch.UserID,
				EID:                  batch.EID,
				LibraryID:            batch.LibraryID,
				BasePath:             batch.BasePath,
				OriginType:           batch.OriginType,
				OriginSource:         batch.OriginSource,
				OriginRefID:          batch.OriginRefID,
				Nickname:             config.GetUserNickname(c),
				IP:                   utils.GetClientIP(c),
				DuplicateMode:        duplicateMode,
				RecordingStartTime:   fileUpload.RecordingStartTime,
				ClientTranscriptJSON: clientTranscriptJSON,
			}
			if err := ctrl.manager.HandleInstantUpload(task, existingUploadFile); err != nil {
				if writeStorageQuotaError(c, err) {
					return
				}
				c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
				return
			}
			c.JSON(http.StatusOK, model.Success.ToResponse(gin.H{
				"file_upload_id": fileID,
				"status":         "completed",
			}))
			return
		}
	}

	// 获取上传文件
	fileHeader, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	if config.DOCUMENT_SINGLE_FILE_MAX_SIZE > 0 {
		if err := c.Request.ParseMultipartForm(64 << 20); err != nil {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(fmt.Errorf("文件上传信息过大: %v", err)))
			return
		}
	}

	if config.DOCUMENT_SINGLE_FILE_MAX_SIZE > 0 && fileHeader.Size > config.DOCUMENT_SINGLE_FILE_MAX_SIZE {
		c.JSON(http.StatusBadRequest, model.FileError.ToResponse(
			fmt.Errorf("文件大小超过限制，最大允许: %dMB", config.DOCUMENT_SINGLE_FILE_MAX_SIZE/(1024*1024))))
		return
	}

	library, err := model.GetLibraryByID(batch.EID, batch.LibraryID)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("知识库不存在")))
		return
	}
	if err := checkStorageQuotaForLibrary(c, library, fileHeader.Size); err != nil {
		if writeStorageQuotaError(c, err) {
			return
		}
		c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
		return
	}

	// 提交上传任务
	task := &service.UploadTask{
		BatchID:              batchID,
		FileID:               fileID,
		RelativePath:         relativePath,
		FileHeader:           fileHeader,
		UserID:               batch.UserID,
		EID:                  batch.EID,
		LibraryID:            batch.LibraryID,
		BasePath:             batch.BasePath,
		OriginType:           batch.OriginType,
		OriginSource:         batch.OriginSource,
		OriginRefID:          batch.OriginRefID,
		GroupID:              batch.GroupID,
		Nickname:             config.GetUserNickname(c),
		IP:                   utils.GetClientIP(c),
		DuplicateMode:        duplicateMode,
		RecordingStartTime:   fileUpload.RecordingStartTime,
		ClientTranscriptJSON: clientTranscriptJSON,
	}

	err = ctrl.manager.SubmitUploadTask(task)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
		return
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(gin.H{
		"file_upload_id": fileID,
		"status":         "queued",
	}))
}

// GetProgress 获取上传进度（轮询方式）
// @Summary 获取上传进度
// @Description 获取批量上传的进度信息
// @Tags 批量上传
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param batch_id path string true "批次ID"
// @Param detail query bool false "是否返回详细信息"
// @Param file_upload_id query string false "查询特定文件"
// @Param since query int false "增量查询时间戳"
// @Success 200 {object} model.CommonResponse{data=service.BatchProgressResponse} "查询成功"
// @Failure 400 {object} model.CommonResponse "请求参数错误"
// @Failure 403 {object} model.CommonResponse "权限不足"
// @Failure 404 {object} model.CommonResponse "批次不存在"
// @Failure 500 {object} model.CommonResponse "服务器内部错误"
// @Router /api/files/upload/batch/{batch_id}/progress [get]
func (ctrl *BatchUploadController) GetProgress(c *gin.Context) {
	batchID := c.Param("batch_id")

	var params service.ProgressQueryParams
	if err := c.ShouldBindQuery(&params); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}

	// 验证权限
	batch, err := ctrl.manager.GetBatch(batchID)
	if err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
		return
	}

	eid := config.GetEID(c)
	userID := config.GetUserId(c)

	if batch.GetEID() != eid || batch.GetUserID() != userID {
		c.JSON(http.StatusForbidden, model.AuthFailed.ToResponse(errors.New("无权限查看此批次")))
		return
	}

	// 获取进度信息
	progress, err := ctrl.progressStorage.GetBatchProgress(batchID, &params)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
		return
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(progress))
}

// CancelBatch 取消批量上传
// @Summary 取消批量上传
// @Description 取消批量上传并清理资源
// @Tags 批量上传
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param batch_id path string true "批次ID"
// @Success 200 {object} model.CommonResponse "取消成功"
// @Failure 404 {object} model.CommonResponse "批次不存在"
// @Failure 500 {object} model.CommonResponse "服务器内部错误"
// @Router /api/files/upload/batch/{batch_id} [delete]
func (ctrl *BatchUploadController) CancelBatch(c *gin.Context) {
	batchID := c.Param("batch_id")

	// 取消批量上传
	err := ctrl.manager.CancelBatch(batchID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.SystemError.ToResponse(err))
		return
	}

	c.JSON(http.StatusOK, model.Success.ToResponse(gin.H{
		"batch_id": batchID,
		"status":   "cancelled",
	}))
}

// validateFileStructure 验证文件结构
func validateFileStructure(structure []service.FileStructureItem) error {
	if len(structure) == 0 {
		return fmt.Errorf("文件结构不能为空")
	}

	// 使用目录管理器验证结构
	dirManager := service.NewDirectoryManager()
	if err := dirManager.ValidateDirectoryStructure(structure); err != nil {
		return err
	}

	// 使用文件处理器验证文件格式和大小
	fileProcessor := service.NewFileProcessor()
	var totalSize int64

	for _, item := range structure {
		if !item.IsDirectory {
			// 验证文件格式
			if !fileProcessor.ValidateFileFormat(item.RelativePath) {
				return fmt.Errorf("不支持的文件格式: %s", item.RelativePath)
			}

			// 验证文件大小
			if !fileProcessor.ValidateFileSize(item.Size) {
				return fmt.Errorf("文件 %s 大小超过限制", item.RelativePath)
			}

			totalSize += item.Size
		}
	}

	// 文件夹上传暂不做总大小限制，根据用户反馈
	// 如果需要限制，可以在这里添加配置项

	return nil
}
