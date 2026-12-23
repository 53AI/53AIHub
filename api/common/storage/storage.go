package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/config"
	"github.com/aliyun/aliyun-oss-go-sdk/oss"
)

var StorageInstance Storage = NewStorage()

type Storage interface {
	Save(file []byte, fileName string) error
	SaveFile(srcPath string, fileName string) error
	SaveFromReader(r io.Reader, fileName string) error
	Exists(fileName string) bool
	Delete(fileName string) error
	Load(fileName string) ([]byte, error)
	GetBasePath() string
}

// StorageStat 是可选的容量统计能力；未实现时调用方应跳过修复。
type StorageStat interface {
	Stat(fileName string) (int64, error)
}

// ObjectMover 是可选的对象搬运能力：把对象从 srcObjectKey 搬到 destObjectKey（复制后删除源）。
// 用于聊天临时文件转正；LocalStorage 不实现，调用方应按「无需搬运」处理。
type ObjectMover interface {
	MoveObject(srcObjectKey, destObjectKey string) error
}

type LocalStorage struct {
	BasePath string
	mu       sync.RWMutex
}

type AliyunOSSStorage struct {
	client          *oss.Client
	bucket          *oss.Bucket
	Endpoint        string
	AccessKeyID     string
	AccessKeySecret string
	BucketName      string
	BasePath        string
}

// GetBucket returns the OSS bucket instance for advanced operations
func (a *AliyunOSSStorage) GetBucket() *oss.Bucket {
	return a.bucket
}

func NewStorage() Storage {
	storage, initMessage := newStorageFromConfig(
		config.StorageType,
		config.StorageBasePath,
		config.AliyunOssEndpoint,
		config.AliyunOssAccessKeyID,
		config.AliyunOssAccessKeySecret,
		config.AliyunOssBucketName,
	)
	logger.SysLogf("Storage init: %s", initMessage)
	return storage
}

func newStorageFromConfig(storageType, basePath, endpoint, accessKeyID, accessKeySecret, bucketName string) (Storage, string) {
	switch storageType {
	case "aliyun_oss":
		client, err := oss.New(endpoint, accessKeyID, accessKeySecret)
		if err != nil {
			// OSS 客户端创建失败，记录错误并降级到本地存储
			logger.SysWarnf("Failed to create OSS client: %v, falling back to local storage", err)
			return &LocalStorage{BasePath: basePath}, describeStorageInitMessage(storageType, "local", basePath, fmt.Sprintf("oss client init failed: %v", err))
		}
		bucket, err := client.Bucket(bucketName)
		if err != nil {
			// OSS 存储桶获取失败，记录错误并降级到本地存储
			logger.SysWarnf("Failed to get OSS bucket: %v, falling back to local storage", err)
			return &LocalStorage{BasePath: basePath}, describeStorageInitMessage(storageType, "local", basePath, fmt.Sprintf("oss bucket init failed: %v", err))
		}
		return &AliyunOSSStorage{
			client:          client,
			bucket:          bucket,
			Endpoint:        endpoint,
			AccessKeyID:     accessKeyID,
			AccessKeySecret: accessKeySecret,
			BucketName:      bucketName,
			BasePath:        basePath,
		}, describeStorageInitMessage(storageType, "aliyun_oss", basePath, fmt.Sprintf("endpoint=%s bucket=%s", endpoint, bucketName))
	default:
		return &LocalStorage{BasePath: basePath}, describeStorageInitMessage(storageType, "local", basePath, "default local storage")
	}
}

func describeStorageInitMessage(requestedType, backend, basePath, detail string) string {
	if detail == "" {
		detail = "no detail"
	}
	return fmt.Sprintf("requested=%s, backend=%s, base_path=%s, detail=%s", requestedType, backend, basePath, detail)
}

func (l *LocalStorage) Save(file []byte, fileName string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	fullPath, err := l.resolvePath(fileName)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(path.Dir(fullPath), 0755); err != nil {
		return fmt.Errorf("create dir error: %w", err)
	}

	if err := os.WriteFile(fullPath, file, 0666); err != nil {
		return fmt.Errorf("write file error: %w", err)
	}

	return nil
}

func (l *LocalStorage) SaveFile(srcPath string, fileName string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	srcFile, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("open source file error: %w", err)
	}
	defer srcFile.Close()

	fullPath, err := l.resolvePath(fileName)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(path.Dir(fullPath), 0o755); err != nil {
		return fmt.Errorf("create dir error: %w", err)
	}

	dstFile, err := os.Create(fullPath)
	if err != nil {
		return fmt.Errorf("create file error: %w", err)
	}
	defer func() {
		_ = dstFile.Close()
	}()

	if _, err := io.Copy(dstFile, srcFile); err != nil {
		_ = os.Remove(fullPath)
		return fmt.Errorf("copy file error: %w", err)
	}
	if err := dstFile.Sync(); err != nil {
		_ = os.Remove(fullPath)
		return fmt.Errorf("sync file error: %w", err)
	}
	return nil
}

func (l *LocalStorage) SaveFromReader(r io.Reader, fileName string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	fullPath, err := l.resolvePath(fileName)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(path.Dir(fullPath), 0755); err != nil {
		return fmt.Errorf("create dir error: %w", err)
	}

	dstFile, err := os.Create(fullPath)
	if err != nil {
		return fmt.Errorf("create file error: %w", err)
	}
	defer dstFile.Close()

	if _, err := io.Copy(dstFile, r); err != nil {
		_ = os.Remove(fullPath)
		return fmt.Errorf("copy file error: %w", err)
	}
	if err := dstFile.Sync(); err != nil {
		_ = os.Remove(fullPath)
		return fmt.Errorf("sync file error: %w", err)
	}
	return nil
}

func (l *LocalStorage) Exists(fileName string) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	fullPath, err := l.resolvePath(fileName)
	if err != nil {
		return false
	}
	_, err = os.Stat(fullPath)
	return err == nil
}

func (l *LocalStorage) Delete(fileName string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	fullPath, err := l.resolvePath(fileName)
	if err != nil {
		return err
	}
	err = os.Remove(fullPath)
	if err != nil {
		return fmt.Errorf("remove file error: %w", err)
	}
	return nil
}

func (l *LocalStorage) Load(fileName string) ([]byte, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	fullPath, err := l.resolvePath(fileName)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, fmt.Errorf("read file error: %w", err)
	}
	return data, nil
}

func GetFileHash(file multipart.File) (string, error) {
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}

	if seeker, ok := file.(io.Seeker); ok {
		if _, err := seeker.Seek(0, io.SeekStart); err != nil {
			return "", fmt.Errorf("file seek error: %w", err)
		}
	}

	hashInBytes := hash.Sum(nil)
	return hex.EncodeToString(hashInBytes), nil
}

func (l *LocalStorage) Stat(fileName string) (int64, error) {
	fullPath, err := l.resolvePath(fileName)
	if err != nil {
		return 0, err
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func (l *LocalStorage) GetBasePath() string {
	return l.BasePath
}

// Size 返回本地对象字节数。
func (l *LocalStorage) Size(fileName string) (int64, error) {
	fullPath, err := l.resolvePath(fileName)
	if err != nil {
		return 0, err
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func (l *LocalStorage) resolvePath(fileName string) (string, error) {
	name := strings.TrimSpace(fileName)
	if name == "" || strings.TrimSpace(l.BasePath) == "" {
		return "", fmt.Errorf("invalid local storage path")
	}
	base, err := filepath.Abs(l.BasePath)
	if err != nil {
		return "", err
	}
	clean := filepath.Clean(name)
	var full string
	if filepath.IsAbs(clean) {
		full = clean
	} else {
		baseRelative := filepath.Clean(l.BasePath)
		if clean == baseRelative || strings.HasPrefix(clean, baseRelative+string(os.PathSeparator)) {
			full, err = filepath.Abs(clean)
		} else {
			full = filepath.Join(base, clean)
		}
	}
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(base, full)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("invalid local storage path")
	}
	return full, nil
}

func (a *AliyunOSSStorage) Save(file []byte, fileName string) error {
	objectName := filepath.ToSlash(fileName)
	reader := bytes.NewReader(file)

	err := a.bucket.PutObject(objectName, reader)
	if err != nil {
		return fmt.Errorf("oss upload error: %w", err)
	}
	return nil
}

func (a *AliyunOSSStorage) SaveFile(srcPath string, fileName string) error {
	objectName := filepath.ToSlash(fileName)
	srcFile, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("open source file error: %w", err)
	}
	defer srcFile.Close()

	if err := a.bucket.PutObject(objectName, srcFile); err != nil {
		return fmt.Errorf("oss upload error: %w", err)
	}
	return nil
}

func (a *AliyunOSSStorage) SaveFromReader(r io.Reader, fileName string) error {
	objectName := filepath.ToSlash(fileName)
	if err := a.bucket.PutObject(objectName, r); err != nil {
		return fmt.Errorf("oss upload error: %w", err)
	}
	return nil
}

func (a *AliyunOSSStorage) Load(fileName string) ([]byte, error) {
	objectName := filepath.ToSlash(fileName)
	reader, err := a.bucket.GetObject(objectName)
	if err != nil {
		return nil, fmt.Errorf("oss file download error: %w", err)
	}
	defer reader.Close()
	return io.ReadAll(reader)
}

func (a *AliyunOSSStorage) Exists(fileName string) bool {
	objectName := filepath.ToSlash(fileName)
	exist, err := a.bucket.IsObjectExist(objectName)
	return err == nil && exist
}

func (a *AliyunOSSStorage) Delete(fileName string) error {
	objectName := filepath.ToSlash(fileName)
	if err := a.bucket.DeleteObject(objectName); err != nil {
		return fmt.Errorf("oss file delete error: %w", err)
	}
	return nil
}

// MoveObject 通过 CopyObject + DeleteObject 把临时对象搬到正式路径。
func (a *AliyunOSSStorage) MoveObject(srcObjectKey, destObjectKey string) error {
	src := filepath.ToSlash(srcObjectKey)
	dest := filepath.ToSlash(destObjectKey)
	if _, err := a.bucket.CopyObject(src, dest); err != nil {
		return fmt.Errorf("oss copy object error: %w", err)
	}
	if err := a.bucket.DeleteObject(src); err != nil {
		return fmt.Errorf("oss delete source object error: %w", err)
	}
	return nil
}

func (a *AliyunOSSStorage) Stat(fileName string) (int64, error) {
	return a.Size(fileName)
}

// Size 返回对象字节数。
func (a *AliyunOSSStorage) Size(fileName string) (int64, error) {
	props, err := a.bucket.GetObjectMeta(filepath.ToSlash(fileName))
	if err != nil {
		return 0, err
	}
	size, err := strconv.ParseInt(props.Get("Content-Length"), 10, 64)
	if err != nil {
		return 0, err
	}
	return size, nil
}

func (a *AliyunOSSStorage) GetBasePath() string {
	return a.BasePath
}

// SignedPutURL 生成对象的临时写入地址，供外部服务（如文档压缩器）直接上传结果，
// 避免大文件在 KM 进程内中转。仅对象存储实现支持。
func (a *AliyunOSSStorage) SignedPutURL(fileName string, expire time.Duration) (string, error) {
	return a.bucket.SignURL(filepath.ToSlash(fileName), oss.HTTPPut, int64(expire.Seconds()))
}

// SignedURL 生成对象的临时读取地址，供 ffmpeg 按需 Range 读取而不必整段下载。
func (a *AliyunOSSStorage) SignedURL(fileName string, expire time.Duration) (string, error) {
	return a.bucket.SignURL(filepath.ToSlash(fileName), oss.HTTPGet, int64(expire.Seconds()))
}

const chatTempLifecycleRuleID = "53aihub-chat-temp-expire"

// EnsurePrefixLifecycle 幂等确保 OSS Bucket 对指定前缀配置了自动过期 Lifecycle 规则。
// 若 AccessKey 缺少 PutBucketLifecycle/GetBucketLifecycle 权限会返回 error，由调用方降级为 Warn 日志。
func (a *AliyunOSSStorage) EnsurePrefixLifecycle(prefix string, expireDays int) error {
	if a == nil || a.client == nil || strings.TrimSpace(a.BucketName) == "" {
		return fmt.Errorf("oss client or bucket not initialized")
	}
	if expireDays <= 0 {
		expireDays = 7
	}
	normalizedPrefix := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(prefix)), "/")
	if normalizedPrefix == "" {
		return fmt.Errorf("lifecycle prefix is empty")
	}
	if !strings.HasSuffix(normalizedPrefix, "/") {
		normalizedPrefix += "/"
	}

	var existingRules []oss.LifecycleRule
	res, err := a.client.GetBucketLifecycle(a.BucketName)
	if err != nil {
		var srvErr oss.ServiceError
		if !(strings.Contains(err.Error(), "NoSuchLifecycle") || (srvErr.StatusCode == 404)) {
			// 仅忽略 404 NoSuchLifecycle，其余权限/网络错误向上返回
			if ossErr, ok := err.(oss.ServiceError); !ok || ossErr.StatusCode != 404 {
				return fmt.Errorf("get oss lifecycle failed: %w", err)
			}
		}
	} else {
		existingRules = res.Rules
	}

	targetRule := oss.BuildLifecycleRuleByDays(chatTempLifecycleRuleID, normalizedPrefix, true, expireDays)
	updated := false
	for i := range existingRules {
		if existingRules[i].ID == chatTempLifecycleRuleID || existingRules[i].Prefix == normalizedPrefix {
			if existingRules[i].Prefix == normalizedPrefix &&
				existingRules[i].Status == "Enabled" &&
				existingRules[i].Expiration != nil &&
				existingRules[i].Expiration.Days == expireDays {
				return nil
			}
			existingRules[i] = targetRule
			updated = true
			break
		}
	}
	if !updated {
		existingRules = append(existingRules, targetRule)
	}
	if err := a.client.SetBucketLifecycle(a.BucketName, existingRules); err != nil {
		return fmt.Errorf("set oss lifecycle failed: %w", err)
	}
	return nil
}
