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

func (l *LocalStorage) GetBasePath() string {
	return l.BasePath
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

func (a *AliyunOSSStorage) GetBasePath() string {
	return a.BasePath
}

// SignedURL 生成对象的临时读取地址，供 ffmpeg 按需 Range 读取而不必整段下载。
func (a *AliyunOSSStorage) SignedURL(fileName string, expire time.Duration) (string, error) {
	return a.bucket.SignURL(filepath.ToSlash(fileName), oss.HTTPGet, int64(expire.Seconds()))
}
