package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/middleware"
	"github.com/53AI/53AIHub/model"
	service "github.com/53AI/53AIHub/service/research"
	"github.com/gin-gonic/gin"
)

type inboundWebhookRequest struct {
	Name string `json:"name"`
}

type inboundHookBindRequest struct {
	HookID string `json:"hook_id"`
	TaskID string `json:"task_id"`
}

type inboundWebhookResponse struct {
	HookID         string `json:"hook_id"`
	Name           string `json:"name"`
	HookKey        string `json:"hook_key"`
	Token          string `json:"token"`
	BoundTaskID    string `json:"bound_task_id"`
	Endpoint       string `json:"endpoint"`
	PayloadExample string `json:"payload_example"`
}

func inboundWebhookToResponse(h *model.ResearchInboundWebhook) inboundWebhookResponse {
	return inboundWebhookResponse{
		HookID: h.HookID, Name: h.Name, HookKey: h.HookKey, Token: h.Token,
		BoundTaskID: h.BoundTaskID,
		Endpoint:    "/api/research/webhooks/in/" + h.HookKey,
		PayloadExample: string(h.PayloadExample),
	}
}

func ListInboundWebhooks(c *gin.Context) {
	eid, userID := config.GetEID(c), config.GetUserId(c)
	items, err := service.ListInboundWebhooks(c.Request.Context(), eid, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	out := make([]inboundWebhookResponse, 0, len(items))
	for i := range items {
		out = append(out, inboundWebhookToResponse(&items[i]))
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(out))
}

func CreateInboundWebhook(c *gin.Context) {
	eid, userID := config.GetEID(c), config.GetUserId(c)
	var req inboundWebhookRequest
	_ = c.ShouldBindJSON(&req)
	hook, err := service.CreateInboundWebhook(c.Request.Context(), eid, userID, req.Name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(inboundWebhookToResponse(hook)))
}

func BindInboundWebhook(c *gin.Context) {
	eid, userID := config.GetEID(c), config.GetUserId(c)
	var req inboundHookBindRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.HookID == "" || req.TaskID == "" {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(nil))
		return
	}
	if err := service.BindInboundWebhook(c.Request.Context(), eid, userID, req.HookID, req.TaskID); err != nil {
		if errors.Is(err, service.ErrWebhookNotFound) || errors.Is(err, service.ErrWebhookTaskConflict) {
			c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
			return
		}
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(true))
}

func ResetInboundHookToken(c *gin.Context) {
	eid, userID := config.GetEID(c), config.GetUserId(c)
	token, err := service.ResetInboundHookToken(c.Request.Context(), eid, userID, researchSelfEncodedPathID(c))
	if err != nil {
		if errors.Is(err, service.ErrWebhookNotFound) {
			c.JSON(http.StatusNotFound, model.ParamError.ToResponse(err))
			return
		}
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(gin.H{"token": token}))
}

func DeleteInboundWebhook(c *gin.Context) {
	eid, userID := config.GetEID(c), config.GetUserId(c)
	if err := service.DeleteInboundWebhook(c.Request.Context(), eid, userID, researchSelfEncodedPathID(c)); err != nil {
		if errors.Is(err, service.ErrWebhookNotFound) {
			c.JSON(http.StatusNotFound, model.ParamError.ToResponse(err))
			return
		}
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(true))
}

// researchSelfEncodedPathID 返回路由中应用自生成的 Hashids ID 原始串。
// HashidsDecoder 保存原始串，RequestDecoder 会把 c.Params 的 "id" 二次解码成数字，
// 直接用 c.Param("id") 会拿不到库里存的编码值。
func researchSelfEncodedPathID(c *gin.Context) string {
	if original, ok := middleware.GetOriginalID(c, "id"); ok && original != "" {
		return original
	}
	return c.Param("id")
}

// ResearchInboundHookTrigger 公开 1:1 Webhook 触发端点：hook_key + X-Webhook-Token 精确匹配。
func ResearchInboundHookTrigger(c *gin.Context) {
	hookKey := strings.TrimSpace(c.Param("hook_key"))
	token := strings.TrimSpace(c.GetHeader("X-Webhook-Token"))
	hook, err := service.ResolveWebhookByKey(c.Request.Context(), hookKey, token)
	if err != nil {
		if errors.Is(err, service.ErrWebhookTokenMismatch) || errors.Is(err, service.ErrWebhookNotFound) {
			c.JSON(http.StatusUnauthorized, model.ParamError.ToResponse(err))
			return
		}
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	// L1 指纹硬拦截：系统自发报告回流直接静默丢弃。
	if strings.TrimSpace(c.GetHeader("X-53AIHub-Source")) == "auto-report" ||
		strings.TrimSpace(c.GetHeader("X-53AIHub-Auto-Report")) == "1" {
		c.JSON(http.StatusOK, model.Success.ToResponse(true))
		return
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, researchInboundMaxBody))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	ev := service.InboundEvent{
		DeliveryID:     "whook:" + hook.HookKey + ":" + sha256hex(raw),
		EventID:        firstNonEmpty(c.GetHeader("X-Event-ID"), "whook:"+sha256hex(raw)),
		DirectTaskID:   hook.BoundTaskID,
		DirectEid:      hook.Eid,
		DirectUserID:   hook.UserID,
		Hint:           string(raw),
		Source:         "webhook",
	}
	if depth := c.GetHeader("X-53AIHub-Chain-Depth"); depth != "" {
		ev.ChainDepth, _ = strconv.Atoi(depth)
	}
	if err := service.HandleInboundResearchEvent(c.Request.Context(), ev); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(true))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func sha256hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}
