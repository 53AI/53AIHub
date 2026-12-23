package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type storageOverviewResponse struct {
	Mode               string                      `json:"mode"`
	EnforcementEnabled bool                        `json:"enforcement_enabled"`
	Quota              service.StorageQuota        `json:"quota"`
	Usage              service.StorageUsageSummary `json:"usage"`
	TempChat           service.TempChatUsage       `json:"temp_chat"`
	Trend              []service.StorageTrendPoint `json:"trend"`
}

type storageRuleRequest struct {
	Name       string   `json:"name"`
	Scope      string   `json:"scope" binding:"required"`
	Mode       string   `json:"mode" binding:"required"`
	QuotaGB    float64  `json:"quota_gb"`
	Status     *int     `json:"status"`
	Priority   int      `json:"priority"`
	LibraryIDs []string `json:"library_ids"`
}

// GetStorageOverview 获取企业容量概览。
func GetStorageOverview(c *gin.Context) {
	if !requireStorageAdmin(c) {
		return
	}
	eid := config.GetEID(c)
	usage, tempChat, err := service.GetStorageUsageForDisplay(c.Request.Context(), eid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	trend, err := service.GetStorageTrend(c.Request.Context(), eid, 30)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(storageOverviewResponse{
		Mode:               storageMode(),
		EnforcementEnabled: service.StorageEnforcementEnabled(),
		Quota:              currentEnterpriseStorageQuota(c),
		Usage:              usage,
		TempChat:           tempChat,
		Trend:              trend,
	}, c.GetString("request_id")))
}

// parseTempFilePagination 解析临时文件分页参数：offset>=0，limit 1..200，非法值返回 error。
func parseTempFilePagination(offsetStr, limitStr string) (int, int, error) {
	offset, err := strconv.Atoi(offsetStr)
	if err != nil || offset < 0 {
		return 0, 0, errors.New("无效的 offset")
	}
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit <= 0 || limit > 200 {
		return 0, 0, errors.New("无效的 limit（范围 1..200）")
	}
	return offset, limit, nil
}

// GetTempChatFiles 获取聊天临时文件明细（分页）。
func GetTempChatFiles(c *gin.Context) {
	if !requireStorageAdmin(c) {
		return
	}
	offset, limit, err := parseTempFilePagination(c.DefaultQuery("offset", "0"), c.DefaultQuery("limit", "20"))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	items, total, err := service.ListTempChatFiles(c.Request.Context(), config.GetEID(c), offset, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(map[string]interface{}{
		"items": items,
		"total": total,
	}, c.GetString("request_id")))
}

// GetStorageLibraries 获取企业下所有知识库的容量使用情况。
func GetStorageLibraries(c *gin.Context) {
	if !requireStorageAdmin(c) {
		return
	}
	items, err := service.ListStorageLibraries(c.Request.Context(), config.GetEID(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(items, c.GetString("request_id")))
}

// GetStorageLibrary 获取单个知识库的容量详情，知识库管理员可访问。
func GetStorageLibrary(c *gin.Context) {
	eid := config.GetEID(c)
	libraryID, err := strconv.ParseInt(c.Param("library_id"), 10, 64)
	if err != nil || libraryID <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("无效的知识库ID")))
		return
	}
	library, err := model.GetLibraryByID(eid, libraryID, c.Request.Context())
	if err != nil {
		c.JSON(http.StatusNotFound, model.NotFound.ToResponse(errors.New("知识库不存在")))
		return
	}
	if !common.IsAdmin(c) {
		permission, permErr := service.NewLibraryPermissionService(eid).GetUserLibraryPermission(config.GetUserId(c), libraryID)
		if permErr != nil || permission < model.PERMISSION_MANAGE {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(errors.New("无权查看该知识库容量")))
			return
		}
	}
	offset, limit := storagePagination(c)
	detail, err := service.GetStorageLibraryDetail(c.Request.Context(), eid, library.ID, offset, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(detail, c.GetString("request_id")))
}

// GetStorageLibraryTrend 获取单个知识库的容量趋势。
func GetStorageLibraryTrend(c *gin.Context) {
	eid := config.GetEID(c)
	libraryID, err := strconv.ParseInt(c.Param("library_id"), 10, 64)
	if err != nil || libraryID <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("无效的知识库ID")))
		return
	}
	if !common.IsAdmin(c) {
		permission, permErr := service.NewLibraryPermissionService(eid).GetUserLibraryPermission(config.GetUserId(c), libraryID)
		if permErr != nil || permission < model.PERMISSION_MANAGE {
			c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(errors.New("无权查看该知识库容量")))
			return
		}
	}
	points, err := service.GetLibraryStorageTrend(c.Request.Context(), eid, libraryID, storageDays(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(points, c.GetString("request_id")))
}

// GetStorageTrend 获取企业容量趋势。
func GetStorageTrend(c *gin.Context) {
	if !requireStorageAdmin(c) {
		return
	}
	points, err := service.GetStorageTrend(c.Request.Context(), config.GetEID(c), storageDays(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(points, c.GetString("request_id")))
}

// GetStorageRules 获取企业容量规则。
func GetStorageRules(c *gin.Context) {
	if !requireStorageAdmin(c) {
		return
	}
	rules, err := service.ListStorageRules(c.Request.Context(), config.GetEID(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(rules, c.GetString("request_id")))
}

// CreateStorageRule 新建容量规则。
func CreateStorageRule(c *gin.Context) {
	if !requireStorageAdmin(c) {
		return
	}
	input, ok := bindStorageRule(c)
	if !ok {
		return
	}
	ruleID, err := service.CreateStorageRule(c.Request.Context(), config.GetEID(c), config.GetUserId(c), c.GetString("nickname"), input)
	if err != nil {
		writeStorageRuleError(c, err)
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(gin.H{"id": ruleID}, c.GetString("request_id")))
}

// UpdateStorageRule 更新容量规则。
func UpdateStorageRule(c *gin.Context) {
	if !requireStorageAdmin(c) {
		return
	}
	ruleID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || ruleID <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("无效的规则ID")))
		return
	}
	input, ok := bindStorageRule(c)
	if !ok {
		return
	}
	if err = service.UpdateStorageRule(c.Request.Context(), config.GetEID(c), ruleID, config.GetUserId(c), c.GetString("nickname"), input); err != nil {
		writeStorageRuleError(c, err)
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(gin.H{"id": ruleID}, c.GetString("request_id")))
}

// DeleteStorageRule 删除容量规则。
func DeleteStorageRule(c *gin.Context) {
	if !requireStorageAdmin(c) {
		return
	}
	ruleID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || ruleID <= 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(errors.New("无效的规则ID")))
		return
	}
	if err = service.DeleteStorageRule(c.Request.Context(), config.GetEID(c), ruleID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, model.NotFound.ToResponse(errors.New("规则不存在")))
			return
		}
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(gin.H{"id": ruleID}, c.GetString("request_id")))
}

// CreateStorageSnapshot 手动触发当日快照，供运维和联调使用。
func CreateStorageSnapshot(c *gin.Context) {
	if !requireStorageAdmin(c) {
		return
	}
	date := strings.TrimSpace(c.Query("date"))
	if err := service.SnapshotStorageUsage(c.Request.Context(), config.GetEID(c), date, model.StorageSnapshotSourceManual); err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(gin.H{"ok": true}, c.GetString("request_id")))
}

func bindStorageRule(c *gin.Context) (service.StorageRuleInput, bool) {
	var req storageRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return service.StorageRuleInput{}, false
	}
	libraryIDs, err := parseStorageIDs(req.LibraryIDs)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return service.StorageRuleInput{}, false
	}
	return service.StorageRuleInput{
		Name: req.Name, Scope: req.Scope, Mode: req.Mode, QuotaGB: req.QuotaGB,
		Status: req.Status, Priority: req.Priority, LibraryIDs: libraryIDs,
	}, true
}

func writeStorageRuleError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrStorageRuleConflict):
		c.JSON(http.StatusConflict, model.ParamError.ToResponse(err))
	case errors.Is(err, service.ErrStorageRuleInvalid), errors.Is(err, service.ErrStorageLibraryInvalid):
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
	default:
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, model.NotFound.ToResponse(err))
			return
		}
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
	}
}

func requireStorageAdmin(c *gin.Context) bool {
	if common.IsAdmin(c) {
		return true
	}
	c.JSON(http.StatusForbidden, model.ForbiddenError.ToResponse(errors.New("需要企业管理员权限")))
	return false
}

func currentEnterpriseStorageQuota(c *gin.Context) service.StorageQuota {
	limits, err := service.GetEnterpriseFeatureLimits(c)
	if err != nil {
		return service.StorageQuota{Unlimited: true, Source: "error", Enforce: service.StorageEnforcementEnabled()}
	}
	for _, limit := range limits {
		if limit.FeatureKey != "storage_capacity" {
			continue
		}
		if value, ok := limit.Value.(int64); ok {
			return service.NewEnterpriseStorageQuota(value)
		}
	}
	return service.NewEnterpriseStorageQuota(-1)
}

func checkStorageQuotaForLibrary(c *gin.Context, library *model.Library, requestBytes int64) error {
	if library == nil {
		return nil
	}
	return service.CheckStorageQuota(c.Request.Context(), library.Eid, library.ID, library.IsPersonalLibrary(), requestBytes, currentEnterpriseStorageQuota(c))
}

func writeStorageQuotaError(c *gin.Context, err error) bool {
	if !errors.Is(err, service.ErrStorageQuotaExceeded) {
		return false
	}
	// 区分超限来源：企业总额度（版本权益不足）保留“联系管理员扩容”，
	// 管理员手动设置的知识库规则超限使用不提扩容的文案。
	errorCode := "storage_quota_exceeded"
	message := "feature not available: storage quota exceeded"
	var quotaErr *service.StorageQuotaExceededError
	if errors.As(err, &quotaErr) && quotaErr.Source == "rule" {
		errorCode = "storage_rule_quota_exceeded"
		message = "feature not available: storage rule quota exceeded"
	}
	c.JSON(http.StatusForbidden, model.CommonResponse{
		Code:      int(model.FeatureNotAvailableError),
		Message:   message,
		RequestID: c.GetString("request_id"),
		Data: gin.H{
			"error_code": errorCode,
		},
	})
	return true
}

func storageMode() string {
	if config.IS_SAAS {
		return "saas"
	}
	return "local"
}

func storageDays(c *gin.Context) int {
	days, err := strconv.Atoi(c.DefaultQuery("days", "30"))
	if err != nil || days <= 0 {
		return 30
	}
	if days > 365 {
		return 365
	}
	return days
}

func storagePagination(c *gin.Context) (int, int) {
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return offset, limit
}

func parseStorageIDs(values []string) ([]int64, error) {
	ids := make([]int64, 0, len(values))
	for _, value := range values {
		id, err := hashids.TryParseID(value)
		if err != nil || id <= 0 {
			return nil, errors.New("无效的知识库ID")
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func encodeStorageIDs(ids []int64) []string {
	result := make([]string, 0, len(ids))
	for _, id := range ids {
		encoded, err := hashids.Encode(id)
		if err == nil {
			result = append(result, encoded)
		}
	}
	return result
}
