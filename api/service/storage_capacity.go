package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/storage"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	storageGBBytes      = int64(1024 * 1024 * 1024)
	storageMinQuotaGB   = 0.01
	storageMaxQuotaGB   = 10240.0
	storageDefaultTrend = 30
	storageMaxTrend     = 365

	// chatTempDefaultRetentionHours 聊天/agent 临时附件默认保留时长（7 天，可通过 CHAT_TEMP_ATTACHMENT_TTL_HOURS 覆盖）。
	chatTempDefaultRetentionHours = 7 * 24
	// storageUsageCacheTTL 是展示口径容量的缓存时间；拦截链路不读缓存。
	storageUsageCacheTTL = 60 * time.Second
)

// ChatTempRetentionDuration 返回聊天/agent 临时附件的保留时长（默认 7 天，受 CHAT_TEMP_ATTACHMENT_TTL_HOURS 控制）。
func ChatTempRetentionDuration() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("CHAT_TEMP_ATTACHMENT_TTL_HOURS")); raw != "" {
		if hours, err := strconv.Atoi(raw); err == nil && hours > 0 {
			return time.Duration(hours) * time.Hour
		}
	}
	return time.Duration(chatTempDefaultRetentionHours) * time.Hour
}

// ChatTempRetentionDays 返回用于展示与 OSS Lifecycle 同步的整天过期天数（向上取整，至少 1 天）。
func ChatTempRetentionDays() int {
	hours := int(ChatTempRetentionDuration() / time.Hour)
	if hours <= 0 {
		return 7
	}
	days := (hours + 23) / 24
	if days < 1 {
		return 1
	}
	return days
}

var (
	ErrStorageRuleInvalid    = errors.New("storage rule invalid")
	ErrStorageRuleConflict   = errors.New("storage rule conflict")
	ErrStorageQuotaExceeded  = errors.New("storage quota exceeded")
	ErrStorageLibraryInvalid = errors.New("storage library invalid")
)

// StorageQuotaExceededError 携带超限来源，供上层区分提示文案。
// Source: "enterprise"（企业总额度/版本权益不足）或 "rule"（管理员手动规则限制）。
type StorageQuotaExceededError struct {
	Source string
}

func (e *StorageQuotaExceededError) Error() string { return ErrStorageQuotaExceeded.Error() }
func (e *StorageQuotaExceededError) Unwrap() error { return ErrStorageQuotaExceeded }

func quotaExceeded(source string) error { return &StorageQuotaExceededError{Source: source} }

// StorageQuota 是一次容量校验使用的企业/知识库额度。
type StorageQuota struct {
	Bytes        int64  `json:"bytes"`
	Unlimited    bool   `json:"unlimited"`
	Source       string `json:"source"`
	Enforce      bool   `json:"enforce"`
	LicenseBytes int64  `json:"license_bytes,omitempty"`
}

// StorageUsageSummary 企业或知识库的逻辑占用。按 File 关联统计，含回收站，不去重。
type StorageUsageSummary struct {
	UsedBytes    int64 `json:"used_bytes"`
	FileCount    int64 `json:"file_count"`
	LibraryCount int64 `json:"library_count"`
}

// TempChatUsage 是聊天/agent 对话临时文件（attachment、未入库 File）的占用。
type TempChatUsage struct {
	UsedBytes       int64 `json:"used_bytes"`
	FileCount       int64 `json:"file_count"`
	OldestCreatedMs int64 `json:"oldest_created_time"`
	ExpireDays      int   `json:"expire_days"`
	// AutoCleanupCount 是其中走 OSS Lifecycle 30 天自动清理的新文件数（agent/chat 前缀）。
	// 历史文件（老 key 格式）计入总量但不自动清理。
	AutoCleanupCount int64 `json:"auto_cleanup_count"`
}

// TempChatFileItem 是单个聊天临时文件明细。
type TempChatFileItem struct {
	ID            int64  `json:"id"`
	FileName      string `json:"file_name"`
	Size          int64  `json:"size"`
	CreatedTime   int64  `json:"created_time"`
	RemainingDays int    `json:"remaining_days"`
	// AutoCleanup 标识该文件是否走 OSS Lifecycle 自动清理（agent/chat 前缀的新文件）。
	AutoCleanup bool `json:"auto_cleanup"`
}

type StorageLibraryUsage struct {
	LibraryID    int64  `json:"library_id"`
	Name         string `json:"name"`
	SpaceID      int64  `json:"space_id"`
	SpaceName    string `json:"space_name"`
	LibraryKind  string `json:"library_kind"`
	IsPersonal   bool   `json:"is_personal"`
	UsedBytes    int64  `json:"used_bytes"`
	FileCount    int64  `json:"file_count"`
	QuotaBytes   int64  `json:"quota_bytes"`
	Unlimited    bool   `json:"unlimited"`
	RuleID       int64  `json:"rule_id"`
	RuleName     string `json:"rule_name"`
	RuleScope    string `json:"rule_scope"`
	UsagePercent int    `json:"usage_percent"`
}

type StorageFileItem struct {
	ID          int64  `json:"id"`
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	CreatorID   int64  `json:"creator_id"`
	CreatedTime int64  `json:"created_time"`
	UpdatedTime int64  `json:"updated_time"`
}

type StorageLibraryDetail struct {
	StorageLibraryUsage
	Files []StorageFileItem `json:"files"`
	Total int64             `json:"total"`
}

type StorageTrendPoint struct {
	StatDate  string `json:"stat_date"`
	UsedBytes int64  `json:"used_bytes"`
	FileCount int64  `json:"file_count"`
}

type StorageRuleInput struct {
	Name       string  `json:"name"`
	Scope      string  `json:"scope"`
	Mode       string  `json:"mode"`
	QuotaGB    float64 `json:"quota_gb"`
	QuotaBytes int64   `json:"-"`
	Status     *int    `json:"status"`
	Priority   int     `json:"priority"`
	LibraryIDs []int64 `json:"library_ids"`
}

type StorageRuleDetail struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Scope       string   `json:"scope"`
	Mode        string   `json:"mode"`
	QuotaBytes  int64    `json:"quota_bytes"`
	QuotaGB     float64  `json:"quota_gb"`
	Status      int      `json:"status"`
	Priority    int      `json:"priority"`
	LibraryIDs  []string `json:"library_ids"`
	UpdaterName string   `json:"updater_name"`
	UpdatedTime int64    `json:"updated_time"`
}

func StorageEnforcementEnabled() bool {
	return config.IS_SAAS || config.StorageEnforcementEnabled
}

// NewEnterpriseStorageQuota 把版本/企业配置中的 MB 数值转成统一额度。
func NewEnterpriseStorageQuota(featureMB int64) StorageQuota {
	if !config.IS_SAAS {
		return StorageQuota{Unlimited: true, Source: "local", Enforce: false, LicenseBytes: featureMB}
	}
	if featureMB < 0 {
		return StorageQuota{Unlimited: true, Source: "license", Enforce: true}
	}
	return StorageQuota{Bytes: featureMB * 1024 * 1024, Source: "license", Enforce: true}
}

// chatTempUsageCacheKey 是展示口径缓存键（真实统计 + 临时文件一起缓存）。
func chatTempUsageCacheKey(eid int64) string {
	return fmt.Sprintf("Cache:storage:usage:display:eid:%d", eid)
}

// invalidateStorageDisplayCache 清除展示口径缓存：规则/额度变化后让总览立刻反映新值。
func invalidateStorageDisplayCache(ctx context.Context, eid int64) {
	if !common.IsRedisEnabled() {
		return
	}
	if err := common.RedisDel(chatTempUsageCacheKey(eid)); err != nil {
		logger.SysWarnf("清除容量展示缓存失败: eid=%d err=%v", eid, err)
	}
}

type storageDisplayUsage struct {
	Usage StorageUsageSummary `json:"usage"`
	Temp  TempChatUsage       `json:"temp"`
}

// GetStorageUsageForDisplay 返回展示用容量：永久占用 + 聊天临时占用，带 60s TTL 缓存。
// 注意：拦截链路请直接用 GetStorageUsage（实时），切勿读此缓存。
func GetStorageUsageForDisplay(ctx context.Context, eid int64) (StorageUsageSummary, TempChatUsage, error) {
	cacheKey := chatTempUsageCacheKey(eid)
	if common.IsRedisEnabled() {
		if raw, err := common.RedisGetWithCtx(ctx, cacheKey); err == nil && raw != "" {
			var cached storageDisplayUsage
			if json.Unmarshal([]byte(raw), &cached) == nil {
				return cached.Usage, cached.Temp, nil
			}
		}
	}

	usage, err := GetStorageUsage(ctx, eid)
	if err != nil {
		return StorageUsageSummary{}, TempChatUsage{}, err
	}
	temp, err := GetTempChatUsage(ctx, eid)
	if err != nil {
		return StorageUsageSummary{}, TempChatUsage{}, err
	}

	if common.IsRedisEnabled() {
		payload, jsonErr := json.Marshal(storageDisplayUsage{Usage: usage, Temp: temp})
		if jsonErr == nil {
			if setErr := common.RedisSetWithCtx(ctx, cacheKey, string(payload), storageUsageCacheTTL); setErr != nil {
				logger.SysWarnf("缓存容量展示数据失败: eid=%d err=%v", eid, setErr)
			}
		}
	}
	return usage, temp, nil
}

// tempChatQuery 构造聊天临时文件查询：未入库 File 的 user_upload 文件（含历史数据）。
// 口径与容量拦截一致，都排除失败态；不按 key 前缀过滤，历史老 key 也计入。
func tempChatQuery(ctx context.Context, eid int64) *gorm.DB {
	return model.DB.WithContext(ctx).Model(&model.UploadFile{}).
		Where("eid = ?", eid).
		Where("source_type = ?", model.UploadFileSourceUserUpload).
		Where("status NOT IN ?", []string{model.UploadStatusConvertFailed, model.UploadStatusFailed, "expired"}).
		Where("NOT EXISTS (SELECT 1 FROM files WHERE files.upload_file_id = upload_files.id)")
}

// GetTempChatUsage 统计聊天/agent 对话临时文件占用（所有未入库 File 的 user_upload 文件）。
// 口径：source_type=user_upload、未被任何 files 引用、排除失败/过期态；含历史数据（不限 key 前缀）。
func GetTempChatUsage(ctx context.Context, eid int64) (TempChatUsage, error) {
	var row struct {
		UsedBytes       int64
		FileCount       int64
		OldestCreatedMs int64
	}
	err := tempChatQuery(ctx, eid).
		Select("COALESCE(SUM(size),0) AS used_bytes, COUNT(id) AS file_count, COALESCE(MIN(created_time),0) AS oldest_created_ms").
		Scan(&row).Error
	if err != nil {
		return TempChatUsage{}, err
	}
	// 其中走 OSS Lifecycle 自动清理的新文件数（agent/chat 前缀）。
	var autoCount int64
	if err := tempChatQuery(ctx, eid).
		Where(clause.Like{Column: clause.Column{Name: "key"}, Value: "%/" + model.ChatTempKeyPrefix + "/%"}).
		Count(&autoCount).Error; err != nil {
		return TempChatUsage{}, err
	}
	return TempChatUsage{UsedBytes: row.UsedBytes, FileCount: row.FileCount, OldestCreatedMs: row.OldestCreatedMs, ExpireDays: ChatTempRetentionDays(), AutoCleanupCount: autoCount}, nil
}

// ListTempChatFiles 返回聊天临时文件明细分页列表。
func ListTempChatFiles(ctx context.Context, eid int64, offset, limit int) ([]TempChatFileItem, int64, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	var total int64
	if err := tempChatQuery(ctx, eid).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.UploadFile
	if err := tempChatQuery(ctx, eid).
		Order("created_time DESC").Offset(offset).Limit(limit).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	nowMs := time.Now().UnixMilli()
	retentionMs := ChatTempRetentionDuration().Milliseconds()
	items := make([]TempChatFileItem, 0, len(rows))
	for _, row := range rows {
		remaining := 0
		if retentionMs > 0 && row.CreatedTime > 0 {
			left := (row.CreatedTime + retentionMs - nowMs) / (24 * 60 * 60 * 1000)
			if left > 0 {
				remaining = int(left)
			}
		}
		items = append(items, TempChatFileItem{ID: row.ID, FileName: row.FileName, Size: row.Size, CreatedTime: row.CreatedTime, RemainingDays: remaining, AutoCleanup: model.IsChatTempKey(row.Key)})
	}
	return items, total, nil
}

func GetStorageUsage(ctx context.Context, eid int64) (StorageUsageSummary, error) {
	var row struct {
		UsedBytes int64
		FileCount int64
	}
	err := model.DB.WithContext(ctx).Table("files").
		Select("COALESCE(SUM(upload_files.size), 0) AS used_bytes, COUNT(files.id) AS file_count").
		Joins("JOIN upload_files ON upload_files.id = files.upload_file_id").
		Where("files.eid = ?", eid).
		Scan(&row).Error
	if err != nil {
		return StorageUsageSummary{}, err
	}
	var libraryCount int64
	if err = model.DB.WithContext(ctx).Model(&model.Library{}).Where("eid = ?", eid).Count(&libraryCount).Error; err != nil {
		return StorageUsageSummary{}, err
	}
	return StorageUsageSummary{UsedBytes: row.UsedBytes, FileCount: row.FileCount, LibraryCount: libraryCount}, nil
}

func GetLibraryStorageUsage(ctx context.Context, eid, libraryID int64) (StorageUsageSummary, error) {
	var row struct {
		UsedBytes int64
		FileCount int64
	}
	err := model.DB.WithContext(ctx).Table("files").
		Select("COALESCE(SUM(upload_files.size), 0) AS used_bytes, COUNT(files.id) AS file_count").
		Joins("JOIN upload_files ON upload_files.id = files.upload_file_id").
		Where("files.eid = ? AND files.library_id = ?", eid, libraryID).
		Scan(&row).Error
	return StorageUsageSummary{UsedBytes: row.UsedBytes, FileCount: row.FileCount}, err
}

func ListStorageLibraries(ctx context.Context, eid int64) ([]StorageLibraryUsage, error) {
	type usageRow struct {
		LibraryID int64
		UsedBytes int64
		FileCount int64
	}
	var rows []usageRow
	if err := model.DB.WithContext(ctx).Table("files").
		Select("files.library_id AS library_id, COALESCE(SUM(upload_files.size), 0) AS used_bytes, COUNT(files.id) AS file_count").
		Joins("JOIN upload_files ON upload_files.id = files.upload_file_id").
		Where("files.eid = ?", eid).
		Group("files.library_id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	usage := make(map[int64]usageRow, len(rows))
	for _, row := range rows {
		usage[row.LibraryID] = row
	}

	var libraries []model.Library
	if err := model.DB.WithContext(ctx).Where("eid = ?", eid).Order("sort DESC, id ASC").Find(&libraries).Error; err != nil {
		return nil, err
	}
	rules, err := loadEnabledStorageRules(ctx, eid)
	if err != nil {
		return nil, err
	}
	// 批量加载空间名，供前端按空间分组展示（一次查询，避免逐条查库）。
	spaceNames := make(map[int64]string)
	if spaces, spaceErr := model.GetSpacesByEid(eid, nil); spaceErr == nil {
		for _, space := range spaces {
			spaceNames[space.ID] = space.Name
		}
	} else {
		logger.SysWarnf("获取空间列表失败(容量统计空间名降级): eid=%d err=%v", eid, spaceErr)
	}
	result := make([]StorageLibraryUsage, 0, len(libraries))
	for _, library := range libraries {
		item := StorageLibraryUsage{
			LibraryID:   library.ID,
			Name:        storageLibraryDisplayName(ctx, &library),
			SpaceID:     library.SpaceID,
			SpaceName:   spaceNames[library.SpaceID],
			LibraryKind: library.LibraryKind,
			IsPersonal:  library.IsPersonalLibrary(),
			UsedBytes:   usage[library.ID].UsedBytes,
			FileCount:   usage[library.ID].FileCount,
			Unlimited:   true,
		}
		applyStorageRule(&item, rules)
		if !item.Unlimited && item.QuotaBytes > 0 {
			item.UsagePercent = int(item.UsedBytes * 100 / item.QuotaBytes)
		}
		result = append(result, item)
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].UsedBytes > result[j].UsedBytes
	})
	return result, nil
}

func storageLibraryDisplayName(ctx context.Context, library *model.Library) string {
	if library == nil || !library.IsPersonalLibrary() {
		if library == nil {
			return ""
		}
		return library.Name
	}
	userID := library.CreatorID
	var parsedID int64
	if _, err := fmt.Sscanf(library.Name, model.PersonalLibraryNamePattern, &parsedID); err == nil && parsedID > 0 {
		userID = parsedID
	}
	if userID > 0 {
		if user, err := model.GetUserByID(userID, ctx); err == nil && user != nil {
			name := strings.TrimSpace(user.Nickname)
			if name == "" {
				name = strings.TrimSpace(user.Username)
			}
			if name != "" {
				return name + "的个人知识库"
			}
		}
	}
	return "个人知识库"
}

func GetStorageLibraryDetail(ctx context.Context, eid, libraryID int64, offset, limit int) (*StorageLibraryDetail, error) {
	library, err := model.GetLibraryByID(eid, libraryID, ctx)
	if err != nil {
		return nil, err
	}
	usage, err := GetLibraryStorageUsage(ctx, eid, libraryID)
	if err != nil {
		return nil, err
	}
	item := StorageLibraryUsage{
		LibraryID:   library.ID,
		Name:        storageLibraryDisplayName(ctx, library),
		SpaceID:     library.SpaceID,
		LibraryKind: library.LibraryKind,
		IsPersonal:  library.IsPersonalLibrary(),
		UsedBytes:   usage.UsedBytes,
		FileCount:   usage.FileCount,
		Unlimited:   true,
	}
	rules, err := loadEnabledStorageRules(ctx, eid)
	if err != nil {
		return nil, err
	}
	applyStorageRule(&item, rules)
	if !item.Unlimited && item.QuotaBytes > 0 {
		item.UsagePercent = int(item.UsedBytes * 100 / item.QuotaBytes)
	}

	var files []StorageFileItem
	if err := model.DB.WithContext(ctx).Table("files").
		Select("files.id AS id, files.path AS path, upload_files.size AS size, files.user_id AS creator_id, files.created_time AS created_time, files.updated_time AS updated_time").
		Joins("JOIN upload_files ON upload_files.id = files.upload_file_id").
		Where("files.eid = ? AND files.library_id = ?", eid, libraryID).
		Order("files.created_time DESC, files.id DESC").
		Offset(offset).Limit(limit).
		Scan(&files).Error; err != nil {
		return nil, err
	}
	return &StorageLibraryDetail{StorageLibraryUsage: item, Files: files, Total: usage.FileCount}, nil
}

func GetStorageTrend(ctx context.Context, eid int64, days int) ([]StorageTrendPoint, error) {
	if days <= 0 {
		days = storageDefaultTrend
	}
	if days > storageMaxTrend {
		days = storageMaxTrend
	}
	since := time.Now().In(storageLocation()).AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	var rows []model.StorageUsageDaily
	if err := model.DB.WithContext(ctx).
		Where("eid = ? AND stat_date >= ?", eid, since).
		Order("stat_date ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	points := make([]StorageTrendPoint, 0, len(rows))
	for _, row := range rows {
		points = append(points, StorageTrendPoint{StatDate: row.StatDate, UsedBytes: row.UsedBytes, FileCount: row.FileCount})
	}
	return points, nil
}

func GetLibraryStorageTrend(ctx context.Context, eid, libraryID int64, days int) ([]StorageTrendPoint, error) {
	if days <= 0 {
		days = storageDefaultTrend
	}
	if days > storageMaxTrend {
		days = storageMaxTrend
	}
	since := time.Now().In(storageLocation()).AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	var rows []model.StorageLibraryUsageDaily
	if err := model.DB.WithContext(ctx).
		Where("eid = ? AND library_id = ? AND stat_date >= ?", eid, libraryID, since).
		Order("stat_date ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	points := make([]StorageTrendPoint, 0, len(rows))
	for _, row := range rows {
		points = append(points, StorageTrendPoint{StatDate: row.StatDate, UsedBytes: row.UsedBytes, FileCount: row.FileCount})
	}
	return points, nil
}

// ResolveLibraryQuota 按 指定库 > 个人库 > 全部库 的顺序找第一条命中规则。
func ResolveLibraryQuota(ctx context.Context, eid, libraryID int64, isPersonal bool) (StorageQuota, error) {
	rules, err := loadEnabledStorageRules(ctx, eid)
	if err != nil {
		return StorageQuota{}, err
	}
	for _, rule := range rules {
		if rule.Scope == model.StorageScopeLibraries && storageContainsInt64(rule.LibraryIDs, libraryID) {
			return storageQuotaFromRule(rule), nil
		}
	}
	for _, rule := range rules {
		if rule.Scope == model.StorageScopePersonal && isPersonal {
			return storageQuotaFromRule(rule), nil
		}
	}
	for _, rule := range rules {
		if rule.Scope == model.StorageScopeAll {
			return storageQuotaFromRule(rule), nil
		}
	}
	return StorageQuota{Unlimited: true, Source: "none", Enforce: StorageEnforcementEnabled()}, nil
}

// CheckStorageQuota 返回 nil 表示放行；额度为 0 时任何新增都会被拒绝。
func CheckStorageQuota(ctx context.Context, eid, libraryID int64, isPersonal bool, requestBytes int64, enterprise StorageQuota) error {
	if !storageEnforcementEnabledForQuota(enterprise) {
		return nil
	}
	if !enterprise.Unlimited {
		used, err := GetStorageUsage(ctx, eid)
		if err != nil {
			return err
		}
		if used.UsedBytes+requestBytes > enterprise.Bytes {
			return quotaExceeded("enterprise")
		}
	}
	quota, err := ResolveLibraryQuota(ctx, eid, libraryID, isPersonal)
	if err != nil {
		return err
	}
	if quota.Unlimited {
		return nil
	}
	used, err := GetLibraryStorageUsage(ctx, eid, libraryID)
	if err != nil {
		return err
	}
	if used.UsedBytes+requestBytes > quota.Bytes {
		return quotaExceeded("rule")
	}
	return nil
}

func storageEnforcementEnabledForQuota(quota StorageQuota) bool {
	if config.IS_SAAS {
		return true
	}
	return quota.Enforce && config.StorageEnforcementEnabled
}

func ListStorageRules(ctx context.Context, eid int64) ([]StorageRuleDetail, error) {
	var rules []model.StorageRule
	if err := model.DB.WithContext(ctx).Where("eid = ?", eid).Order("priority DESC, updated_time DESC, id DESC").Find(&rules).Error; err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(rules))
	for _, rule := range rules {
		ids = append(ids, rule.ID)
	}
	links := make(map[int64][]int64)
	if len(ids) > 0 {
		var rows []model.StorageRuleLibrary
		if err := model.DB.WithContext(ctx).Where("rule_id IN ?", ids).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			links[row.RuleID] = append(links[row.RuleID], row.LibraryID)
		}
	}
	result := make([]StorageRuleDetail, 0, len(rules))
	for _, rule := range rules {
		result = append(result, storageRuleDetail(rule, links[rule.ID]))
	}
	return result, nil
}

func CreateStorageRule(ctx context.Context, eid, userID int64, userName string, input StorageRuleInput) (int64, error) {
	normalized, libraryIDs, err := normalizeStorageRuleInput(input)
	if err != nil {
		return 0, err
	}
	if err = ensureStorageRuleScopeAvailable(ctx, eid, normalized.Scope, 0); err != nil {
		return 0, err
	}
	if err = validateRuleLibraries(ctx, eid, libraryIDs); err != nil {
		return 0, err
	}
	rule := &model.StorageRule{
		Eid: eid, Name: normalized.Name, Scope: normalized.Scope, Mode: normalized.Mode,
		QuotaBytes: normalized.QuotaBytes, Status: *normalized.Status, Priority: normalized.Priority,
		CreatorID: userID, UpdaterID: userID, UpdaterName: userName,
	}
	err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(rule).Error; err != nil {
			return err
		}
		return replaceRuleLibraries(tx, eid, rule.ID, libraryIDs)
	})
	if err != nil {
		return 0, err
	}
	invalidateStorageDisplayCache(ctx, eid)
	return rule.ID, nil
}

func UpdateStorageRule(ctx context.Context, eid, ruleID, userID int64, userName string, input StorageRuleInput) error {
	normalized, libraryIDs, err := normalizeStorageRuleInput(input)
	if err != nil {
		return err
	}
	var rule model.StorageRule
	if err = model.DB.WithContext(ctx).Where("id = ? AND eid = ?", ruleID, eid).First(&rule).Error; err != nil {
		return err
	}
	if err = ensureStorageRuleScopeAvailable(ctx, eid, normalized.Scope, ruleID); err != nil {
		return err
	}
	if err = validateRuleLibraries(ctx, eid, libraryIDs); err != nil {
		return err
	}
	rule.Name = normalized.Name
	rule.Scope = normalized.Scope
	rule.Mode = normalized.Mode
	rule.QuotaBytes = normalized.QuotaBytes
	rule.Status = *normalized.Status
	rule.Priority = normalized.Priority
	rule.UpdaterID = userID
	rule.UpdaterName = userName
	if err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&rule).Error; err != nil {
			return err
		}
		return replaceRuleLibraries(tx, eid, rule.ID, libraryIDs)
	}); err != nil {
		return err
	}
	invalidateStorageDisplayCache(ctx, eid)
	return nil
}

func DeleteStorageRule(ctx context.Context, eid, ruleID int64) error {
	if err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("rule_id = ?", ruleID).Delete(&model.StorageRuleLibrary{}).Error; err != nil {
			return err
		}
		result := tx.Where("id = ? AND eid = ?", ruleID, eid).Delete(&model.StorageRule{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	}); err != nil {
		return err
	}
	invalidateStorageDisplayCache(ctx, eid)
	return nil
}

func SnapshotStorageUsage(ctx context.Context, eid int64, date, source string) error {
	if date == "" {
		date = time.Now().In(storageLocation()).Format("2006-01-02")
	}
	if source == "" {
		source = model.StorageSnapshotSourceManual
	}
	usage, err := GetStorageUsage(ctx, eid)
	if err != nil {
		return err
	}
	libraries, err := ListStorageLibraries(ctx, eid)
	if err != nil {
		return err
	}
	now := time.Now().UTC().UnixMilli()
	enterpriseRow := model.StorageUsageDaily{
		Eid: eid, StatDate: date, UsedBytes: usage.UsedBytes, LibraryCount: usage.LibraryCount,
		FileCount: usage.FileCount, SnapshotAt: now, Source: source,
	}
	libraryRows := make([]model.StorageLibraryUsageDaily, 0, len(libraries))
	for _, library := range libraries {
		libraryRows = append(libraryRows, model.StorageLibraryUsageDaily{
			Eid: eid, LibraryID: library.LibraryID, StatDate: date, UsedBytes: library.UsedBytes,
			FileCount: library.FileCount, SnapshotAt: now, Source: source,
		})
	}
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "eid"}, {Name: "stat_date"}},
			DoUpdates: clause.AssignmentColumns([]string{"used_bytes", "library_count", "file_count", "snapshot_at", "source", "updated_time"}),
		}).Create(&enterpriseRow).Error; err != nil {
			return err
		}
		if err := tx.Where("eid = ? AND stat_date = ?", eid, date).Delete(&model.StorageLibraryUsageDaily{}).Error; err != nil {
			return err
		}
		if len(libraryRows) == 0 {
			return nil
		}
		return tx.CreateInBatches(&libraryRows, 200).Error
	})
}

func SnapshotAllEnterprises(ctx context.Context, date, source string) error {
	var eids []int64
	if err := model.DB.WithContext(ctx).Model(&model.Enterprise{}).Pluck("eid", &eids).Error; err != nil {
		return err
	}
	for _, eid := range eids {
		if err := SnapshotStorageUsage(ctx, eid, date, source); err != nil {
			return fmt.Errorf("snapshot enterprise %d: %w", eid, err)
		}
	}
	return nil
}

func StartStorageSnapshotWorker(ctx context.Context) {
	go func() {
		timer := time.NewTimer(durationUntilNextStorageSnapshot())
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				date := time.Now().In(storageLocation()).AddDate(0, 0, -1).Format("2006-01-02")
				if err := SnapshotAllEnterprises(ctx, date, model.StorageSnapshotSourceScheduled); err != nil {
					logger.SysErrorf("【容量快照】定时快照失败：%v", err)
				}
				timer.Reset(durationUntilNextStorageSnapshot())
			}
		}
	}()
}

// chatTempReconcileInterval 是对账 worker 轮询间隔：标记已被 OSS Lifecycle 删除的临时文件。
const chatTempReconcileInterval = 30 * time.Minute

// StartChatTempReconcileWorker 启动聊天临时附件清理与对账 worker（同时覆盖阿里云 OSS 与私有化本地存储）：
// 1. 若存储后端为阿里云 OSS 且未显式关闭 CHAT_TEMP_OSS_LIFECYCLE_SYNC，启动时幂等尝试同步 agent/chat/ 前缀 Lifecycle 规则（遇 403 仅打 Warn 不阻塞）；
// 2. 定期主动清理超过 TTL 且未被任何 files 记录引用的临时附件物理文件（含压缩变体），并将 DB 记录标记为 expired（保留审计）；
// 3. 在 OSS 模式下同步对账已被 OSS Lifecycle 异步删除的记录并标记 expired。
func StartChatTempReconcileWorker(ctx context.Context) {
	if ossStorage, ok := storage.StorageInstance.(*storage.AliyunOSSStorage); ok && !strings.EqualFold(strings.TrimSpace(os.Getenv("CHAT_TEMP_OSS_LIFECYCLE_SYNC")), "false") {
		base := strings.TrimPrefix(strings.TrimSpace(ossStorage.GetBasePath()), "/")
		prefix := path.Join(base, model.ChatTempKeyPrefix) + "/"
		days := ChatTempRetentionDays()
		if err := ossStorage.EnsurePrefixLifecycle(prefix, days); err != nil {
			logger.SysWarnf("【聊天临时文件】同步 OSS Lifecycle 规则失败（已降级由应用层定时清理）: prefix=%s days=%d err=%v", prefix, days, err)
		} else {
			logger.SysLogf("【聊天临时文件】OSS Lifecycle 规则已同步: prefix=%s days=%d", prefix, days)
		}
	}

	runOnce := func() {
		if deleted, err := cleanupExpiredChatTempObjects(ctx, ChatTempRetentionDuration()); err != nil {
			logger.SysWarnf("【聊天临时文件】过期临时附件清理失败: err=%v", err)
		} else if deleted > 0 {
			logger.SysLogf("【聊天临时文件】已完成过期临时附件清理: count=%d", deleted)
		}
		if _, isOSS := storage.StorageInstance.(storage.ObjectMover); isOSS {
			if err := reconcileChatTempObjects(ctx); err != nil {
				logger.SysWarnf("【聊天临时文件】OSS 对账失败: err=%v", err)
			}
		}
	}

	go func() {
		runOnce()
		ticker := time.NewTicker(chatTempReconcileInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runOnce()
			}
		}
	}()
}

const chatTempReconcileBatchSize = 200

// cleanupExpiredChatTempObjects 主动删除超过保留时长且未被知识库 files 表引用的临时聊天附件（OSS 与本地存储通用），
// 并将对应 upload_files 记录标记为 expired 保留审计。
func cleanupExpiredChatTempObjects(ctx context.Context, ttl time.Duration) (int, error) {
	if ttl <= 0 {
		ttl = ChatTempRetentionDuration()
	}
	cutoffMs := time.Now().Add(-ttl).UnixMilli()
	var rows []model.UploadFile
	if err := model.DB.WithContext(ctx).
		Where("source_type = ?", model.UploadFileSourceUserUpload).
		Where("status NOT IN ?", []string{model.UploadStatusExpired}).
		Where("created_time > 0 AND created_time < ?", cutoffMs).
		Where(clause.Like{Column: clause.Column{Name: "key"}, Value: "%/" + model.ChatTempKeyPrefix + "/%"}).
		Where("NOT EXISTS (SELECT 1 FROM files WHERE files.upload_file_id = upload_files.id)").
		Limit(chatTempReconcileBatchSize).Find(&rows).Error; err != nil {
		return 0, err
	}

	cleaned := 0
	for _, row := range rows {
		if row.Key != "" && storage.StorageInstance.Exists(row.Key) {
			if err := storage.StorageInstance.Delete(row.Key); err != nil {
				logger.SysWarnf("【聊天临时文件】删除过期原文件失败: id=%d key=%s err=%v", row.ID, row.Key, err)
				continue
			}
		}
		if row.OptimizedKey != "" && row.OptimizedKey != row.Key && storage.StorageInstance.Exists(row.OptimizedKey) {
			if err := storage.StorageInstance.Delete(row.OptimizedKey); err != nil {
				logger.SysWarnf("【聊天临时文件】删除过期压缩变体失败: id=%d key=%s err=%v", row.ID, row.OptimizedKey, err)
			}
		}
		if err := model.DB.WithContext(ctx).Model(&model.UploadFile{}).
			Where("id = ?", row.ID).Update("status", model.UploadStatusExpired).Error; err != nil {
			logger.SysWarnf("【聊天临时文件】标记过期失败: id=%d err=%v", row.ID, err)
			continue
		}
		cleaned++
	}
	return cleaned, nil
}

func reconcileChatTempObjects(ctx context.Context) error {
	var rows []model.UploadFile
	if err := model.DB.WithContext(ctx).
		Where("source_type = ?", model.UploadFileSourceUserUpload).
		Where("status NOT IN ?", []string{"expired"}).
		Where(clause.Like{Column: clause.Column{Name: "key"}, Value: "%/" + model.ChatTempKeyPrefix + "/%"}).
		Limit(chatTempReconcileBatchSize).Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		if row.Key == "" || storage.StorageInstance.Exists(row.Key) {
			continue
		}
		if err := model.DB.WithContext(ctx).Model(&model.UploadFile{}).
			Where("id = ?", row.ID).Update("status", "expired").Error; err != nil {
			logger.SysWarnf("【聊天临时文件】标记过期失败: id=%d err=%v", row.ID, err)
		}
	}
	return nil
}

func durationUntilNextStorageSnapshot() time.Duration {
	now := time.Now().In(storageLocation())
	next := time.Date(now.Year(), now.Month(), now.Day(), 0, 10, 0, 0, storageLocation())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next.Sub(now)
}

func storageLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*3600)
	}
	return loc
}

type loadedStorageRule struct {
	model.StorageRule
	LibraryIDs []int64
}

func loadEnabledStorageRules(ctx context.Context, eid int64) ([]loadedStorageRule, error) {
	var rules []model.StorageRule
	if err := model.DB.WithContext(ctx).
		Where("eid = ? AND status = ?", eid, model.StorageRuleEnabled).
		Order("priority DESC, updated_time DESC, id DESC").Find(&rules).Error; err != nil {
		return nil, err
	}
	if len(rules) == 0 {
		return nil, nil
	}
	ids := make([]int64, 0, len(rules))
	for _, rule := range rules {
		ids = append(ids, rule.ID)
	}
	var links []model.StorageRuleLibrary
	if err := model.DB.WithContext(ctx).Where("rule_id IN ?", ids).Find(&links).Error; err != nil {
		return nil, err
	}
	byRule := make(map[int64][]int64, len(rules))
	for _, link := range links {
		byRule[link.RuleID] = append(byRule[link.RuleID], link.LibraryID)
	}
	result := make([]loadedStorageRule, 0, len(rules))
	for _, rule := range rules {
		result = append(result, loadedStorageRule{StorageRule: rule, LibraryIDs: byRule[rule.ID]})
	}
	return result, nil
}

func applyStorageRule(item *StorageLibraryUsage, rules []loadedStorageRule) {
	for _, rule := range rules {
		if rule.Scope == model.StorageScopeLibraries && storageContainsInt64(rule.LibraryIDs, item.LibraryID) {
			setStorageRuleUsage(item, rule)
			return
		}
	}
	for _, rule := range rules {
		if rule.Scope == model.StorageScopePersonal && item.IsPersonal {
			setStorageRuleUsage(item, rule)
			return
		}
	}
	for _, rule := range rules {
		if rule.Scope == model.StorageScopeAll {
			setStorageRuleUsage(item, rule)
			return
		}
	}
}

func setStorageRuleUsage(item *StorageLibraryUsage, rule loadedStorageRule) {
	item.RuleID = rule.ID
	item.RuleName = rule.Name
	item.RuleScope = rule.Scope
	if rule.Mode == model.StorageModeUnlimited {
		item.Unlimited = true
		item.QuotaBytes = 0
		return
	}
	item.Unlimited = false
	item.QuotaBytes = rule.QuotaBytes
}

func storageQuotaFromRule(rule loadedStorageRule) StorageQuota {
	if rule.Mode == model.StorageModeUnlimited {
		return StorageQuota{Unlimited: true, Source: "rule", Enforce: StorageEnforcementEnabled()}
	}
	return StorageQuota{Bytes: rule.QuotaBytes, Source: "rule", Enforce: StorageEnforcementEnabled()}
}

func normalizeStorageRuleInput(input StorageRuleInput) (StorageRuleInput, []int64, error) {
	input.Scope = strings.TrimSpace(input.Scope)
	input.Mode = strings.TrimSpace(input.Mode)
	input.Name = strings.TrimSpace(input.Name)
	switch input.Scope {
	case model.StorageScopeAll, model.StorageScopePersonal, model.StorageScopeLibraries:
	default:
		return input, nil, fmt.Errorf("%w: invalid scope", ErrStorageRuleInvalid)
	}
	switch input.Mode {
	case model.StorageModeLimit, model.StorageModeUnlimited:
	default:
		return input, nil, fmt.Errorf("%w: invalid mode", ErrStorageRuleInvalid)
	}
	if input.Status == nil {
		status := model.StorageRuleEnabled
		input.Status = &status
	}
	if *input.Status != model.StorageRuleEnabled && *input.Status != model.StorageRuleDisabled {
		return input, nil, fmt.Errorf("%w: invalid status", ErrStorageRuleInvalid)
	}
	if input.Mode == model.StorageModeLimit {
		if input.QuotaGB < storageMinQuotaGB || input.QuotaGB > storageMaxQuotaGB {
			return input, nil, fmt.Errorf("%w: quota_gb must be 0.01..10240", ErrStorageRuleInvalid)
		}
		centi := input.QuotaGB * 100
		if math.Abs(centi-math.Round(centi)) > 1e-6 {
			return input, nil, fmt.Errorf("%w: quota_gb supports at most 2 decimal places", ErrStorageRuleInvalid)
		}
		input.QuotaBytes = int64(math.Round(input.QuotaGB * float64(storageGBBytes)))
	} else {
		input.QuotaGB = 0
		input.QuotaBytes = 0
	}
	if input.Name == "" {
		switch input.Scope {
		case model.StorageScopeAll:
			input.Name = "全部知识库"
		case model.StorageScopePersonal:
			input.Name = "个人知识库"
		default:
			input.Name = "指定知识库"
		}
	}
	if input.Scope != model.StorageScopeLibraries {
		input.LibraryIDs = nil
	}
	if input.Scope == model.StorageScopeLibraries && len(input.LibraryIDs) == 0 {
		return input, nil, fmt.Errorf("%w: library_ids required", ErrStorageRuleInvalid)
	}
	return input, uniqueInt64(input.LibraryIDs), nil
}

func ensureStorageRuleScopeAvailable(ctx context.Context, eid int64, scope string, excludeID int64) error {
	if scope == model.StorageScopeLibraries {
		return nil
	}
	var count int64
	query := model.DB.WithContext(ctx).Model(&model.StorageRule{}).
		Where("eid = ? AND scope = ? AND status = ?", eid, scope, model.StorageRuleEnabled)
	if excludeID > 0 {
		query = query.Where("id <> ?", excludeID)
	}
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrStorageRuleConflict
	}
	return nil
}

func validateRuleLibraries(ctx context.Context, eid int64, libraryIDs []int64) error {
	if len(libraryIDs) == 0 {
		return nil
	}
	var count int64
	if err := model.DB.WithContext(ctx).Model(&model.Library{}).
		Where("eid = ? AND id IN ?", eid, libraryIDs).Count(&count).Error; err != nil {
		return err
	}
	if count != int64(len(libraryIDs)) {
		return ErrStorageLibraryInvalid
	}
	return nil
}

func replaceRuleLibraries(tx *gorm.DB, eid, ruleID int64, libraryIDs []int64) error {
	if err := tx.Where("rule_id = ?", ruleID).Delete(&model.StorageRuleLibrary{}).Error; err != nil {
		return err
	}
	rows := make([]model.StorageRuleLibrary, 0, len(libraryIDs))
	for _, libraryID := range libraryIDs {
		rows = append(rows, model.StorageRuleLibrary{Eid: eid, RuleID: ruleID, LibraryID: libraryID})
	}
	if len(rows) == 0 {
		return nil
	}
	return tx.CreateInBatches(&rows, 200).Error
}

func storageRuleDetail(rule model.StorageRule, libraryIDs []int64) StorageRuleDetail {
	encoded := make([]string, 0, len(libraryIDs))
	for _, libraryID := range libraryIDs {
		if value, err := hashids.Encode(libraryID); err == nil {
			encoded = append(encoded, value)
		}
	}
	return StorageRuleDetail{
		ID: rule.ID, Name: rule.Name, Scope: rule.Scope, Mode: rule.Mode,
		QuotaBytes: rule.QuotaBytes, QuotaGB: math.Round(float64(rule.QuotaBytes)/float64(storageGBBytes)*100) / 100,
		Status: rule.Status, Priority: rule.Priority, LibraryIDs: encoded,
		UpdaterName: rule.UpdaterName, UpdatedTime: rule.UpdatedTime,
	}
}

func storageContainsInt64(values []int64, target int64) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func uniqueInt64(values []int64) []int64 {
	result := make([]int64, 0, len(values))
	seen := make(map[int64]struct{}, len(values))
	for _, value := range values {
		if value <= 0 {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
