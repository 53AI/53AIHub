package controller

import (
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/service"
	"github.com/gin-gonic/gin"
)

// Keep a successful primary edit successful even if optional lexical indexing
// is degraded. The durable job system and operator diagnostics own retries.
func scheduleRAGChunkESReconcile(c *gin.Context, eid, fileID int64, reason string) {
	if c == nil || fileID <= 0 || eid <= 0 {
		return
	}
	if err := service.EnqueueRAGChunkESReconcile(c.Request.Context(), eid, fileID, reason); err != nil {
		logger.Warnf(c.Request.Context(), "【RAG分片索引】内容已保存，但索引同步任务提交失败：企业%d，文件%d，原因%v", eid, fileID, err)
	}
}
