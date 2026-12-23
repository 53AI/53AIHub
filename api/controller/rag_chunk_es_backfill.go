package controller

import (
	"net/http"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/utils/helper"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service"
	"github.com/gin-gonic/gin"
)

// RAGChunkESBackfillRequest creates one cursor-based batch of indexing jobs.
// With a missing eid, the authenticated current enterprise is used.
type RAGChunkESBackfillRequest struct {
	EID         int64 `json:"eid"`
	LibraryID   int64 `json:"library_id" binding:"required,gt=0"`
	AfterFileID int64 `json:"after_file_id"`
	Limit       int   `json:"limit"`
	DryRun      bool  `json:"dry_run"`
}

// CreateRAGChunkESBackfill godoc
// @Summary 对企业知识库历史文件提交 ES 分片索引回填任务（每次最多 100 个文件）
// @Description 管理员只能处理自己的企业，平台超级管理员可指定其他企业。dry_run=true 仅预览不入队；使用返回的 next_after_file_id 和 has_more 手动分页，任务由现有 RAG Job 引擎异步处理。需要配置 RAG_CHUNK_ES_INDEX_WRITE 和白名单；ES 分片索引与读写别名不存在时会幂等创建。
// @Tags Elasticsearch管理
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body RAGChunkESBackfillRequest true "企业、知识库与游标参数"
// @Success 200 {object} model.CommonResponse "预览或回填任务已登记"
// @Failure 400 {object} model.CommonResponse "参数不正确"
// @Failure 403 {object} model.CommonResponse "无权回填此企业或知识库"
// @Failure 503 {object} model.CommonResponse "索引未准备好或提交回填任务失败"
// @Router /api/admin/rag/chunk-es-backfills [post]
func CreateRAGChunkESBackfill(c *gin.Context) {
	if config.GetUserRole(c) < model.RoleAdminUser || config.GetUserId(c) <= 0 {
		c.JSON(http.StatusForbidden, model.AuthFailed.ToResponse(nil))
		return
	}
	var req RAGChunkESBackfillRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse("知识库 ID 必填且必须有效"))
		return
	}
	if req.AfterFileID < 0 || req.Limit < 0 || req.Limit > 100 || req.EID < 0 {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse("游标、企业 ID 或批次大小无效；limit 最大为 100"))
		return
	}
	if req.Limit == 0 {
		req.Limit = 25
	}
	tenantEID := config.GetEID(c)
	if req.EID == 0 {
		req.EID = tenantEID
	}
	if req.EID <= 0 || (req.EID != tenantEID && config.GetUserRole(c) < model.RoleRootUser) {
		c.JSON(http.StatusForbidden, model.AuthFailed.ToResponse("不允许跨企业提交索引任务"))
		return
	}
	if config.GetUserRole(c) < model.RoleRootUser {
		if _, ok := requireLibraryPermission(c, req.EID, config.GetUserId(c), req.LibraryID, model.PERMISSION_MANAGE, "缺少知识库管理权限", c.Request.Context()); !ok {
			return
		}
	}
	result, err := service.EnqueueRAGChunkESLibraryBackfillPage(c.Request.Context(), req.EID, req.LibraryID, req.AfterFileID, req.Limit, req.DryRun)
	if err != nil {
		logger.Warnf(c.Request.Context(), "【RAG分片回填】企业%d知识库%d提交失败：已受理%d个文件，错误=%v", req.EID, req.LibraryID, result.SubmittedCount, err)
		c.JSON(http.StatusServiceUnavailable, model.CommonResponse{Code: int(model.SystemError), Message: "ES 分片回填准备或任务提交失败，请检查服务器日志", Data: result})
		return
	}
	logger.Infof(c.Request.Context(), "【RAG分片回填】企业%d知识库%d：预览=%v，本批匹配%d个文件，提交%d个任务，后续页=%v", req.EID, req.LibraryID, req.DryRun, result.MatchedCount, result.SubmittedCount, result.HasMore)
	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(result, c.GetString(helper.RequestIdKey)))
}
