package controller

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/research"
	"github.com/gin-gonic/gin"
)

const (
	researchInboundMaxBody = 1 << 20  // 1 MiB
	researchInboundMaxSkew = 5 * time.Minute
)

// ResearchInboundWebhook 入向事件入口（公开路由，无登录态）。
// 安全三件套：HMAC 验签（基于原始 body）、时间戳防重放、report_id 归属校验（service 层）。
func ResearchInboundWebhook(c *gin.Context) {
	secret := os.Getenv("RESEARCH_INBOUND_WEBHOOK_SECRET")
	if secret == "" {
		c.JSON(http.StatusServiceUnavailable, model.ParamError.ToResponse(nil))
		return
	}
	ts := strings.TrimSpace(c.GetHeader("X-Webhook-Timestamp"))
	tsNum, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || time.Since(time.Unix(tsNum, 0)) > researchInboundMaxSkew || time.Until(time.Unix(tsNum, 0)) > researchInboundMaxSkew {
		c.JSON(http.StatusUnauthorized, model.ParamError.ToResponse(nil))
		return
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, researchInboundMaxBody))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	sig := strings.TrimPrefix(strings.TrimSpace(c.GetHeader("X-Webhook-Signature-256")), "sha256=")
	if sig == "" || !verifyResearchInboundSignature(secret, ts, raw, sig) {
		c.JSON(http.StatusUnauthorized, model.ParamError.ToResponse(nil))
		return
	}
	// L1 防套娃：系统自发通知（指纹头）在验签之后、业务之前硬拦截。
	if strings.TrimSpace(c.GetHeader("X-53AIHub-Source")) == "auto-report" ||
		strings.TrimSpace(c.GetHeader("X-53AIHub-Auto-Report")) == "1" {
		c.JSON(http.StatusOK, model.Success.ToResponse(true)) // 静默丢弃，不回错误
		return
	}
	var ev research.InboundEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	if ev.DeliveryID == "" {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(nil))
		return
	}
	// L4 幂等：优先 Event-ID，其次请求体哈希，兜底 DeliveryID。
	if eventID := strings.TrimSpace(c.GetHeader("X-Event-ID")); eventID != "" {
		ev.EventID = eventID
	}
	if ev.EventID == "" {
		sum := sha256.Sum256(raw)
		ev.EventID = "wh-" + hex.EncodeToString(sum[:16])
	}
	if err := research.HandleInboundResearchEvent(c.Request.Context(), ev); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(true))
}

func verifyResearchInboundSignature(secret, timestamp string, body []byte, sig string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "."))
	mac.Write(body)
	want := mac.Sum(nil)
	got, err := hex.DecodeString(sig)
	if err != nil || len(got) != len(want) {
		return false
	}
	return hmac.Equal(got, want)
}
