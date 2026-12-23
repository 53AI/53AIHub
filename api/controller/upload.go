package controller

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/storage"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service"
	"github.com/53AI/53AIHub/service/normalize"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// CheckUploadHash 秒传预检：前端先算 hash 查询，命中则跳过文件传输
// @Summary      Check upload hash
// @Description  Check if a file with the given SHA256 hash already exists in the enterprise or an optional knowledge base.
// @Tags         Upload
// @Accept       json
// @Produce      json
// @Param        hash  query  string  true  "file SHA256 hash"
// @Param        library_id  query  string  false  "Knowledge base ID (Hashid or integer); omitted checks the whole enterprise"
// @Security BearerAuth
// @Success      200  {object}  model.CommonResponse{data=object}  "exists=true with file, or exists=false"
// @Failure      400  {object}  model.CommonResponse  "invalid library ID or library not found"
// @Failure      403  {object}  model.CommonResponse  "insufficient library permission"
// @Failure      500  {object}  model.CommonResponse  "database or permission lookup failure"
// @Router       /api/upload/check [get]
func CheckUploadHash(c *gin.Context) {
	hash := c.Query("hash")
	eid := config.GetEID(c)
	if eid == 0 || hash == "" {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(nil))
		return
	}
	var libraryID *int64
	if value := strings.TrimSpace(c.Query("library_id")); value != "" {
		id, err := hashids.TryParseID(value)
		if err != nil {
			id, err = strconv.ParseInt(value, 10, 64)
		}
		if err != nil || id <= 0 {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse("无效的知识库 ID"))
			return
		}
		library, err := model.GetLibraryByID(eid, id, c.Request.Context())
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse("知识库不存在"))
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
			return
		}
		permission, err := service.GetUserPermission(eid, model.RESOURCE_TYPE_LIBRARY, library.ID, config.GetUserId(c), c.Request.Context())
		if err != nil {
			c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
			return
		}
		if permission < model.PERMISSION_VIEW_ONLY {
			c.JSON(http.StatusForbidden, model.AuthFailed.ToResponse(nil))
			return
		}
		libraryID = &id
	}
	var existing *model.UploadFile
	var err error
	if libraryID == nil {
		existing, err = model.GetUploadFileByEidHashAndSourceType(eid, hash, model.UploadFileSourceUserUpload)
	} else {
		existing, err = model.GetUploadFileByEidHashSourceTypeAndLibraryID(eid, hash, model.UploadFileSourceUserUpload, *libraryID)
	}
	if errors.Is(err, gorm.ErrRecordNotFound) || existing == nil {
		c.JSON(http.StatusOK, model.Success.ToResponse(map[string]bool{"exists": false}))
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	if !storage.StorageInstance.Exists(existing.Key) {
		c.JSON(http.StatusOK, model.Success.ToResponse(map[string]bool{"exists": false}))
		return
	}
	logger.Infof(c.Request.Context(), "秒传命中(hash查询)：eid=%d, hash=%s, upload_file_id=%d", eid, hash, existing.ID)
	c.JSON(http.StatusOK, model.Success.ToResponse(map[string]interface{}{
		"exists": true,
		"file":   existing,
	}))
}

// Upload
// @Summary      Upload a file
// @Description  Upload a file. Server-side SHA256 hash deduplication: skips storage write if the same file already exists in the enterprise.
// @Tags         Upload
// @Accept       mpfd
// @Produce      json
// @Param        file  formData  file  false  "file"
// @Param        upload_target formData string false "上传目标，attachment=附件上传，my_uploads=同步到我的上传"
// @Security BearerAuth
// @Success      200  {object}  model.CommonResponse{data=model.UploadFile}  "success"
// @Success      404  {object}  model.CommonResponse  "hash not found (quick-upload miss)"
// @Router       /api/upload [post]
func Upload(c *gin.Context) {
	eid := config.GetEID(c)
	user_id := config.GetUserId(c)
	if eid == 0 || user_id == 0 {
		c.JSON(http.StatusBadRequest, model.AuthFailed.ToResponse(nil))
		return
	}

	// 无文件但带 hash 时执行秒传引用，供前端在已上传文件上复用记录。
	if hashStr := strings.TrimSpace(c.Query("hash")); hashStr != "" {
		existingUploadFile, err := model.GetUploadFileByEidHashAndSourceType(eid, hashStr, model.UploadFileSourceUserUpload)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
			return
		}
		if existingUploadFile == nil || existingUploadFile.Status == model.UploadStatusExpired || !storage.StorageInstance.Exists(existingUploadFile.Key) {
			c.JSON(http.StatusNotFound, model.NotFound.ToResponse(nil))
			return
		}
		normalize.EnqueueFile(existingUploadFile)
		if err := syncUploadToMyUploads(c, eid, user_id, existingUploadFile); err != nil {
			if errors.Is(err, service.ErrPersonalWorkspaceInitializing) {
				c.JSON(http.StatusTooManyRequests, model.OperateTooFast.ToResponse(err))
				return
			}
			c.JSON(http.StatusInternalServerError, model.FileError.ToResponse(err))
			return
		}
		c.JSON(http.StatusOK, model.Success.ToResponse(existingUploadFile))
		return
	}

	// upload file
	fileHeader, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	if fileHeader.Size > config.MAX_UPLOAD_FILE_SIZE {
		c.JSON(http.StatusBadRequest, model.FileError.ToResponse(errors.New("The maximum allowed size for file uploads is "+config.MAX_UPLOAD_FILE_SIZE_STRING+".")))
		return
	}

	uploadTarget := strings.ToLower(strings.TrimSpace(c.PostForm("upload_target")))
	if uploadTarget == "" {
		uploadTarget = "attachment"
	}

	file, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, model.FileError.ToResponse(err))
		return
	}
	defer file.Close()

	// 计算文件 hash
	hashStr, err := storage.GetFileHash(file)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.FileError.ToResponse(err))
		return
	}

	// 秒传：同企业跨用户查重，命中且未过期则跳过存储写入
	if existingUploadFile, err := model.GetUploadFileByEidHashAndSourceType(eid, hashStr, model.UploadFileSourceUserUpload); err == nil && existingUploadFile != nil && existingUploadFile.Status != model.UploadStatusExpired && storage.StorageInstance.Exists(existingUploadFile.Key) {
		logger.Infof(c.Request.Context(), "秒传命中：eid=%d, hash=%s, upload_file_id=%d", eid, hashStr, existingUploadFile.ID)
		normalize.EnqueueFile(existingUploadFile)
		syncUploadToMyUploads(c, eid, user_id, existingUploadFile)
		c.JSON(http.StatusOK, model.Success.ToResponse(existingUploadFile))
		return
	}

	// 读取文件内容
	fileContent, err := io.ReadAll(file)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.FileError.ToResponse(err))
		return
	}

	extension := path.Ext(fileHeader.Filename)
	PreviewKey, err := model.GetPreviewKey(hashStr, extension, eid)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.FileError.ToResponse(err))
		return
	}

	// 聊天/agent 临时附件走独立前缀，由 OSS Lifecycle 按 30 天自动过期；
	// 保存到知识库（my_uploads）的走正式路径，永久保留。
	key := model.GetFileKey(PreviewKey, eid, user_id)
	if uploadTarget == "attachment" {
		key = model.GetChatTempFileKey(PreviewKey, eid, user_id)
	}
	err = storage.StorageInstance.Save(fileContent, key)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.FileError.ToResponse(err))
		return
	}

	uploadFileExists := false
	if _, err := model.GetUploadFileByEidUserHashAndSourceType(eid, user_id, hashStr, model.UploadFileSourceUserUpload); err == nil {
		uploadFileExists = true
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusBadRequest, model.FileError.ToResponse(err))
		return
	}

	uploadFile := &model.UploadFile{
		FileName:   fileHeader.Filename,
		Key:        key,
		Eid:        eid,
		UserID:     user_id,
		Size:       fileHeader.Size,
		Extension:  extension,
		MimeType:   fileHeader.Header.Get("Content-Type"),
		Hash:       hashStr,
		PreviewKey: PreviewKey,
		Status:     model.UploadStatusUploaded,
	}

	err = uploadFile.Save()
	if err != nil {
		c.JSON(http.StatusBadRequest, model.FileError.ToResponse(err))
		return
	}

	if uploadTarget == "my_uploads" {
		if err := syncUploadToMyUploads(c, eid, user_id, uploadFile); err != nil {
			if !uploadFileExists {
				_ = storage.StorageInstance.Delete(key)
				_ = model.DB.Delete(&model.UploadFile{}, uploadFile.ID).Error
			}
			if errors.Is(err, service.ErrPersonalWorkspaceInitializing) {
				c.JSON(http.StatusTooManyRequests, model.OperateTooFast.ToResponse(err))
				return
			}
			c.JSON(http.StatusInternalServerError, model.FileError.ToResponse(err))
			return
		}
	}

	// 入库压缩在响应之后异步进行：预览与解析优先使用更小的变体，下载仍用原件。
	normalize.EnqueueFile(uploadFile)

	c.JSON(http.StatusOK, model.Success.ToResponse(uploadFile))
}

// syncUploadToMyUploads 将上传文件同步到个人知识库"我的上传"。
// sync失败时返回 error，由调用者决定如何处理（秒传场景静默忽略，普通上传场景回滚清理）。
func syncUploadToMyUploads(c *gin.Context, eid, userID int64, uploadFile *model.UploadFile) error {
	uploadTarget := strings.ToLower(strings.TrimSpace(c.PostForm("upload_target")))
	if uploadTarget == "" {
		uploadTarget = strings.ToLower(strings.TrimSpace(c.Query("upload_target")))
	}
	if uploadTarget != "my_uploads" {
		return nil
	}
	syncSvc := service.NewPersonalUploadSyncService(eid)
	_, err := syncSvc.SyncUploadedFile(c.Request.Context(), userID, uploadFile)
	return err
}

// PreviewFile
// @Summary      Preview a file
// @Description  Preview a file
// @Tags         Upload
// @Accept       json
// @Produce      octet-stream
// @Param        key  path  string  true  "file key"
// @Success      200  {object}  []byte  "file content"
// 修改路由定义，使用路径参数
// @Router       /api/preview/{key} [get]
func PreviewFile(c *gin.Context) {
	// 从路径参数中获取 key
	key := c.Param("key")
	if key == "" {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(nil))
		return
	}

	// uploadFile, err := model.GetUploadFileByEidAndPreviewKey(config.GetEID(c), key)
	// if err != nil {
	// 	c.JSON(http.StatusBadRequest, model.NotFound.ToResponse(err))
	// 	return
	// }
	uploadFile, err := model.GetNoAuthUploadFileByEidAndPreviewKey(key)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.NotFound.ToResponse(err))
		return
	}

	// 预览优先使用入库压缩后的变体，变体被清理时自动回退原件。
	objectKey, objectSize := uploadFile.ReadableObject()

	filename := uploadFile.FileName
	encodedFilename := url.QueryEscape(filename)

	c.Header("Content-Disposition", `inline; filename="`+filename+`"; filename*=UTF-8''`+encodedFilename)
	c.Header("Content-Type", uploadFile.MimeType)
	c.Header("Content-Length", fmt.Sprintf("%d", objectSize))

	if _, ok := storage.StorageInstance.(*storage.LocalStorage); ok {
		file, err := os.Open(objectKey)
		if err != nil {
			c.JSON(http.StatusBadRequest, model.FileError.ToResponse(err))
			return
		}
		defer file.Close()
		c.Status(http.StatusOK)
		_, _ = io.Copy(c.Writer, file)
		return
	}

	fileContent, err := storage.StorageInstance.Load(objectKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.FileError.ToResponse(err))
		return
	}
	c.Data(http.StatusOK, uploadFile.MimeType, fileContent)
}
