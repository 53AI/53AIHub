package controller

import (
	"errors"
	"net/http"

	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	service "github.com/53AI/53AIHub/service/research"
	"github.com/gin-gonic/gin"
)

type outboundToolResponse struct {
	ToolID         string `json:"tool_id"`
	Name           string `json:"name"`
	Method         string `json:"method"`
	URL            string `json:"url"`
	TimeoutSec     int    `json:"timeout_sec"`
	Description    string `json:"description"`
	ParamSchema    string `json:"param_schema"`
	ExampleArgs    string `json:"example_args"`
	ScriptLang     string `json:"script_lang"`
	LastTestStatus string `json:"last_test_status"`
}

func outboundToolToResponse(t *model.ResearchOutboundTool) outboundToolResponse {
	return outboundToolResponse{
		ToolID: t.ToolID, Name: t.Name, Method: t.Method, URL: t.URL,
		TimeoutSec: t.TimeoutSec, Description: t.Description,
		ParamSchema: string(t.ParamSchema), ExampleArgs: string(t.ExampleArgs),
		ScriptLang: t.ScriptLang,
		// 脚本正文与密钥均不回显：列表接口仅用于展示，回显只会泄露凭据。
		LastTestStatus: t.LastTestStatus,
	}
}

func ListOutboundTools(c *gin.Context) {
	eid, userID := config.GetEID(c), config.GetUserId(c)
	items, err := service.ListOutboundTools(c.Request.Context(), eid, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	out := make([]outboundToolResponse, 0, len(items))
	for i := range items {
		out = append(out, outboundToolToResponse(&items[i]))
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(out))
}

func CreateOutboundTool(c *gin.Context) {
	eid, userID := config.GetEID(c), config.GetUserId(c)
	var in service.OutboundToolInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	tool, err := service.CreateOutboundTool(c.Request.Context(), eid, userID, in)
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(outboundToolToResponse(tool)))
}

func DeleteOutboundTool(c *gin.Context) {
	eid, userID := config.GetEID(c), config.GetUserId(c)
	if err := service.DeleteOutboundTool(c.Request.Context(), eid, userID, researchSelfEncodedPathID(c)); err != nil {
		if errors.Is(err, service.ErrWebhookNotFound) {
			c.JSON(http.StatusNotFound, model.ParamError.ToResponse(err))
			return
		}
		c.JSON(http.StatusInternalServerError, model.DBError.ToResponse(err))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(true))
}

func TestOutboundTool(c *gin.Context) {
	eid, userID := config.GetEID(c), config.GetUserId(c)
	status, err := service.TestOutboundTool(c.Request.Context(), eid, userID, researchSelfEncodedPathID(c))
	if err != nil {
		if errors.Is(err, service.ErrWebhookNotFound) {
			c.JSON(http.StatusNotFound, model.ParamError.ToResponse(err))
			return
		}
		c.JSON(http.StatusOK, model.Success.ToResponse(gin.H{"ok": false, "error": err.Error()}))
		return
	}
	c.JSON(http.StatusOK, model.Success.ToResponse(gin.H{"ok": true, "status": status}))
}
