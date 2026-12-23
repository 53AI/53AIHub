package model

import (
	"crypto/md5"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/storage"
	"github.com/53AI/53AIHub/config"
	"gorm.io/gorm"
)

type UploadFile struct {
	ID                int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	MessageID         int64  `json:"message_id" gorm:"not null;default:0;index"`
	SourceType        string `json:"source_type" gorm:"size:32;not null;default:'user_upload';index"`
	FileName          string `json:"file_name" gorm:"not null;size:512;default:''"`
	Key               string `json:"key" gorm:"not null;size:512"`
	Eid               int64  `json:"eid" gorm:"not null;index" example:"1"`
	UserID            int64  `json:"user_id" gorm:"not null;index" example:"1"`
	Size              int64  `json:"size" gorm:"not null;default:0" example:"0"`
	Extension         string `json:"extension" gorm:"not null;size:100;default:''" example:""`
	MimeType          string `json:"mime_type" gorm:"not null;size:512;default:''" example:""`
	Hash              string `json:"hash" gorm:"not null;size:512;default:''" example:""`
	PreviewKey        string `json:"preview_key" gorm:"not null;size:100;index;default:''" example:""`
	CleanupRetryCount int64  `json:"cleanup_retry_count" gorm:"not null;default:0;index"`
	Status            string `json:"status" gorm:"size:20;default:'none'"`
	Error             string `json:"error" gorm:"type:text"`
	ProcessedTime     int64  `json:"processed_time"`
	// OptimizedKey 指向入库压缩后生成的变体对象；为空表示尚未生成或已清理。
	OptimizedKey      string `json:"optimized_key" gorm:"not null;size:512;default:''"`
	OptimizedSize     int64  `json:"optimized_size" gorm:"not null;default:0"`
	OptimizeStatus    string `json:"optimize_status" gorm:"not null;size:20;default:''"`
	OptimizeStrategy  string `json:"optimize_strategy" gorm:"not null;size:40;default:''"`
	OptimizeVersion   int    `json:"optimize_version" gorm:"not null;default:0"`
	OptimizeReason    string `json:"optimize_reason" gorm:"not null;size:100;default:''"`
	DownloadURL       string `json:"download_url" gorm:"-"`
	SignedDownloadURL string `json:"signed_download_url" gorm:"-"`
	File              *File  `json:"file,omitempty" gorm:"-"`
	BaseModel
}

// OptimizeStatus* 是入库压缩状态机的取值。
const (
	OptimizeStatusPending = "pending"
	OptimizeStatusReady   = "ready"
	OptimizeStatusSkipped = "skipped"
	OptimizeStatusFailed  = "failed"
)

// OptimizeVersionCurrent 是当前压缩策略版本，策略变化时递增即可让旧变体自然失效。
const OptimizeVersionCurrent = 1

// OptimizeSupportedExtensions 只压缩收益明确的格式：Office OOXML 与扫描型 PDF。
var OptimizeSupportedExtensions = map[string]bool{
	".docx": true,
	".pptx": true,
	".xlsx": true,
	".pdf":  true,
}

// SupportsOptimize 判断该文件是否属于会做入库压缩的格式。
func (uploadFile *UploadFile) SupportsOptimize() bool {
	ext := strings.ToLower(uploadFile.Extension)
	if ext == "" {
		ext = strings.ToLower(path.Ext(uploadFile.FileName))
	}
	return OptimizeSupportedExtensions[ext]
}

// OptimizedObjectKey 返回压缩变体的对象键，内容寻址、与租户无关，便于清理后重建和跨租户复用。
func (uploadFile *UploadFile) OptimizedObjectKey() string {
	if uploadFile.Hash == "" || storage.StorageInstance == nil {
		return ""
	}
	ext := strings.ToLower(uploadFile.Extension)
	if ext == "" {
		ext = strings.ToLower(path.Ext(uploadFile.FileName))
	}
	short := uploadFile.Hash
	if len(short) > 16 {
		short = short[:16]
	}
	version := uploadFile.OptimizeVersion
	if version <= 0 {
		version = OptimizeVersionCurrent
	}
	return storage.StorageInstance.GetBasePath() + "/" + path.Join("optimized", uploadFile.Hash, strconv.Itoa(version), short+".opt"+ext)
}

// OptimizedAvailable 判断压缩变体是否可用；对象被清理时这里会返回 false，调用方自动回退原件。
func (uploadFile *UploadFile) OptimizedAvailable() bool {
	if uploadFile.OptimizeStatus != OptimizeStatusReady || uploadFile.OptimizedKey == "" {
		return false
	}
	return storage.StorageInstance.Exists(uploadFile.OptimizedKey)
}

// ReadableObject 返回预览/解析应当读取的对象键与大小：优先压缩变体，缺失时回退原件。
func (uploadFile *UploadFile) ReadableObject() (objectKey string, objectSize int64) {
	if uploadFile.OptimizedAvailable() {
		size := uploadFile.OptimizedSize
		if size <= 0 {
			size = uploadFile.Size
		}
		return uploadFile.OptimizedKey, size
	}
	return uploadFile.Key, uploadFile.Size
}

func GetFileKey(fileName string, Eid int64, UserId int64) string {
	eidStr := strconv.FormatInt(Eid, 10)
	userIdStr := strconv.FormatInt(UserId, 10)

	return storage.StorageInstance.GetBasePath() + "/" + path.Join(eidStr, userIdStr, fileName)
}

// ChatTempKeyPrefix 是聊天/agent 对话临时文件在对象存储中的目录片段。
// OSS Lifecycle 按该前缀设置 30 天过期；转正时对象会被 Copy 回正式路径。
const ChatTempKeyPrefix = "agent/chat"

// GetChatTempFileKey 返回聊天临时文件的对象键：{BASE_PATH}/agent/chat/{eid}/{userID}/{fileName}。
func GetChatTempFileKey(fileName string, Eid int64, UserId int64) string {
	eidStr := strconv.FormatInt(Eid, 10)
	userIdStr := strconv.FormatInt(UserId, 10)
	return storage.StorageInstance.GetBasePath() + "/" + path.Join(ChatTempKeyPrefix, eidStr, userIdStr, fileName)
}

// IsChatTempKey 判断对象键是否位于聊天临时目录（带前导斜杠兼容）。
func IsChatTempKey(key string) bool {
	key = strings.TrimPrefix(strings.TrimSpace(key), "/")
	base := strings.TrimPrefix(strings.TrimSpace(storage.StorageInstance.GetBasePath()), "/")
	if base != "" {
		prefix := strings.TrimPrefix(base+"/"+ChatTempKeyPrefix, "/")
		return strings.HasPrefix(key, prefix+"/")
	}
	return strings.HasPrefix(key, ChatTempKeyPrefix+"/")
}

func (uploadFile *UploadFile) Save() error {
	if strings.TrimSpace(uploadFile.SourceType) == "" {
		uploadFile.SourceType = UploadFileSourceUserUpload
	}
	var oldUploadFile UploadFile
	query := DB.Where("eid = ? AND user_id = ? AND hash = ?", uploadFile.Eid, uploadFile.UserID, uploadFile.Hash)
	if uploadFile.SourceType == UploadFileSourceUserUpload {
		query = query.Where("(source_type = ? OR source_type = '' OR source_type IS NULL)", UploadFileSourceUserUpload)
	} else {
		query = query.Where("source_type = ?", uploadFile.SourceType)
	}
	if err := query.First(&oldUploadFile).Error; err != nil {
		if err.Error() == "record not found" {
			result := DB.Create(uploadFile)
			if result.Error != nil {
				return result.Error
			}

			return nil
		}
		return err
	}
	if oldUploadFile.Status == UploadStatusExpired {
		if strings.TrimSpace(uploadFile.Status) == "" || uploadFile.Status == UploadStatusExpired {
			uploadFile.Status = UploadStatusUploaded
		}
		nowMs := time.Now().UTC().UnixMilli()
		uploadFile.CreatedTime = nowMs
		uploadFile.UpdatedTime = nowMs
	}
	result := DB.Model(&oldUploadFile).Updates(uploadFile)
	if result.Error != nil {
		return result.Error
	}
	*uploadFile = oldUploadFile
	return nil
}

func GetPreviewKey(hashStr string, extension string, eid ...int64) (string, error) {
	// md5 hash str + extension
	combined := hashStr
	if len(eid) > 0 {
		combined += strconv.FormatInt(eid[0], 10)
	}
	hash := md5.Sum([]byte(combined))
	return fmt.Sprintf("%x", hash) + extension, nil
}

func GetUploadFileByEidAndPreviewKey(Eid int64, PreviewKey string) (uploadFile UploadFile, err error) {
	if len(PreviewKey) > 0 && PreviewKey[0] == '/' {
		PreviewKey = PreviewKey[1:]
	}
	err = DB.Where("eid = ?", Eid).Where("preview_key = ?", PreviewKey).First(&uploadFile).Error
	return uploadFile, err
}

func GetNoAuthUploadFileByEidAndPreviewKey(PreviewKey string) (uploadFile UploadFile, err error) {
	if len(PreviewKey) > 0 && PreviewKey[0] == '/' {
		PreviewKey = PreviewKey[1:]
	}
	err = previewKeyQuery(DB, PreviewKey).First(&uploadFile).Error
	return uploadFile, err
}

func previewKeyQuery(db *gorm.DB, previewKey string) *gorm.DB {
	return db.Model(&UploadFile{}).Where("preview_key = ?", previewKey)
}

func GetUploadFileByID(id int64) (uploadFile *UploadFile, err error) {
	err = DB.Model(&UploadFile{}).Where("id =?", id).First(&uploadFile).Error
	return uploadFile, err
}

const (
	UploadStatusNone          = "none"
	UploadStatusPending       = "pending"
	UploadStatusUploading     = "uploading"
	UploadStatusUploaded      = "uploaded"
	UploadStatusConverting    = "converting"
	UploadStatusConvertFailed = "convert_failed"
	UploadStatusCompleted     = "completed"
	UploadStatusFailed        = "failed"
	UploadStatusExpired       = "expired"
)

func GetUploadFilesByMessageID(messageID int64) ([]*UploadFile, error) {
	var files []*UploadFile
	err := DB.Where("message_id = ?", messageID).Order("id asc").Find(&files).Error
	return files, err
}

func GetUploadFilesByMessageIDAndSourceType(messageID int64, sourceType string) ([]*UploadFile, error) {
	var files []*UploadFile
	err := DB.Where("message_id = ? AND source_type = ?", messageID, sourceType).Order("id asc").Find(&files).Error
	return files, err
}

func GetUploadFileByEidHashAndSourceType(eid int64, hash, sourceType string) (*UploadFile, error) {
	var file UploadFile
	err := DB.Where("eid = ? AND hash = ? AND source_type = ?", eid, hash, sourceType).First(&file).Error
	return &file, err
}

func GetUploadFileByEidHashSourceTypeAndLibraryID(eid int64, hash, sourceType string, libraryID int64) (*UploadFile, error) {
	var file UploadFile
	err := DB.Model(&UploadFile{}).
		Joins("JOIN files ON files.upload_file_id = upload_files.id").
		Where("upload_files.eid = ? AND upload_files.hash = ? AND upload_files.source_type = ?", eid, hash, sourceType).
		Where("files.eid = ? AND files.library_id = ? AND files.type = ? AND files.is_deleted = ?", eid, libraryID, FILE_TYPE_FILE, false).
		First(&file).Error
	return &file, err
}

func GetUploadFileByIDAndEid(id, eid int64) (*UploadFile, error) {
	var file UploadFile
	err := DB.Where("id = ? AND eid = ?", id, eid).First(&file).Error
	return &file, err
}

func GetUploadFileByEidUserHashAndSourceType(eid, userID int64, hash, sourceType string) (*UploadFile, error) {
	var file UploadFile
	err := DB.Where("eid = ? AND user_id = ? AND hash = ? AND source_type = ?", eid, userID, hash, sourceType).First(&file).Error
	return &file, err
}

func GetUploadFilesByStatus(status string) ([]*UploadFile, error) {
	var files []*UploadFile
	err := DB.Where("status = ?", status).Find(&files).Error
	return files, err
}

func DeleteUploadFileByID(id int64) error {
	return DB.Where("id = ?", id).Delete(&UploadFile{}).Error
}

func (uf *UploadFile) MarkAsCompleted() error {
	uf.Status = UploadStatusCompleted
	uf.ProcessedTime = time.Now().UTC().UnixMilli()
	return DB.Model(uf).Updates(map[string]interface{}{"status": uf.Status, "processed_time": uf.ProcessedTime}).Error
}

func (uf *UploadFile) MarkAsUploaded() error {
	uf.Status = UploadStatusUploaded
	return DB.Model(uf).Updates(map[string]interface{}{"status": uf.Status}).Error
}

func (uf *UploadFile) MarkAsFailed(errorMsg string) error {
	now := time.Now().UTC().UnixMilli()
	uf.Status = UploadStatusFailed
	uf.Error = errorMsg
	uf.ProcessedTime = now
	return DB.Model(uf).Updates(map[string]interface{}{
		"status":         uf.Status,
		"error":          uf.Error,
		"processed_time": uf.ProcessedTime,
	}).Error
}

func (uf *UploadFile) UpdateSizeAndMimeType(size int64, contentType string) error {
	uf.Size = size
	updates := map[string]interface{}{"size": uf.Size}
	if contentType != "" {
		uf.MimeType = contentType
		updates["mime_type"] = uf.MimeType
	}
	return DB.Model(uf).Updates(updates).Error
}

func (uploadFile *UploadFile) GetChannelFileMapping(channelId int, model string) *ChannelFileMapping {
	var channelFileMapping ChannelFileMapping
	err := DB.Model(&ChannelFileMapping{}).Where("channel_id =? AND file_id =? AND model =?", channelId, uploadFile.ID, model).First(&channelFileMapping).Error
	if err != nil {
		return nil
	}
	return &channelFileMapping
}

func (uploadFile *UploadFile) GetPreviewFullUrl() string {
	if uploadFile.PreviewKey == "" {
		return ""
	}

	return config.GetApiHost() + "api/preview/" + uploadFile.PreviewKey
}

func (uploadFile *UploadFile) GetOssDownloadUrl() string {
	return "https://" + config.AliyunOssEndpoint + "/" + config.AliyunOssBucketName + "/" + uploadFile.Key
}

// ParseSourceURL 返回解析器可直接抓取的地址：优先压缩变体，变体缺失时回退原件。
func (uploadFile *UploadFile) ParseSourceURL() string {
	if uploadFile.OptimizedAvailable() {
		key := uploadFile.OptimizedKey
		if signer, ok := storage.StorageInstance.(interface {
			SignedURL(string, time.Duration) (string, error)
		}); ok {
			if signed, err := signer.SignedURL(key, 30*time.Minute); err == nil && signed != "" {
				return signed
			}
		}
		if config.StorageType == "aliyun_oss" {
			return "https://" + config.AliyunOssEndpoint + "/" + config.AliyunOssBucketName + "/" + key
		}
		return config.GetApiHost() + "api/preview/" + uploadFile.PreviewKey
	}
	return uploadFile.GetPreviewOrOssDownloadUrl()
}

func (uploadFile *UploadFile) GetPreviewOrOssDownloadUrl() string {
	var url string
	if config.StorageType == "aliyun_oss" {
		url = uploadFile.GetOssDownloadUrl()
	} else {
		url = uploadFile.GetPreviewFullUrl()
	}
	logger.SysLogf("GetPreviewOrOssDownloadUrl: %s", url)
	return url
}
