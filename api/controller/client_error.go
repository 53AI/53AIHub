package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/tracing"
	"github.com/53AI/53AIHub/common/utils/helper"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"github.com/gin-gonic/gin"
)

// 前端错误上报的接收上限：与前端 error-reporter.ts 的截断口径一致。
const (
	clientErrorMaxBodyBytes = 1 << 20 // 1MB
	clientErrorMaxEvents    = 50
	clientErrorMaxMessage   = 512
	clientErrorMaxStack     = 2048
	clientErrorMaxURL       = 2048
	clientErrorMaxBody      = 1024
	clientErrorMaxField     = 128
	clientErrorMaxUA        = 256
)

type clientErrorOperator struct {
	UserID   string `json:"userId"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	EID      string `json:"eid"`
	Role     string `json:"role"`
}

type clientErrorAPI struct {
	Method       string          `json:"method"`
	URLTemplate  string          `json:"urlTemplate"`
	Status       int             `json:"status"`
	BizCode      json.RawMessage `json:"bizCode"`
	RequestID    string          `json:"requestId"`
	DurationMs   float64         `json:"durationMs"`
	ResponseBody string          `json:"responseBody"`
}

type clientErrorEvent struct {
	EventID     string              `json:"eventId"`
	Kind        string              `json:"kind"`
	Level       string              `json:"level"`
	App         string              `json:"app"`
	Route       string              `json:"route"`
	PageURL     string              `json:"pageUrl"`
	Operator    clientErrorOperator `json:"operator"`
	Message     string              `json:"message"`
	Stack       string              `json:"stack"`
	RepeatCount int                 `json:"repeatCount"`
	API         *clientErrorAPI     `json:"api"`
	UserAgent   string              `json:"userAgent"`
	AppVersion  string              `json:"appVersion"`
	Timestamp   int64               `json:"timestamp"`
}

type clientErrorPayload struct {
	App    string             `json:"app"`
	Events []clientErrorEvent `json:"events"`
}

// ClientErrors 接收前端错误上报（POST /api/client-errors），写入与后端 trace 相同的 SLS logstore。
// 入口在引擎级注册：可选 token 解析用户（匿名/失效 token 也照常接收），
// 不经过 RequestDecoder/ResponseEncoder，避免改写 body 与二次包装响应。
func ClientErrors(c *gin.Context) {
	requestID := c.GetString(helper.RequestIdKey)
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, clientErrorMaxBodyBytes+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponseWithRequestID(errors.New("invalid body"), requestID))
		return
	}
	if len(body) > clientErrorMaxBodyBytes {
		c.JSON(http.StatusRequestEntityTooLarge, model.ParamError.ToResponseWithRequestID(errors.New("body too large"), requestID))
		return
	}

	var payload clientErrorPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponseWithRequestID(errors.New("invalid json"), requestID))
		return
	}
	if payload.App != "front" && payload.App != "console" {
		c.JSON(http.StatusBadRequest, model.ParamError.ToResponseWithRequestID(errors.New("invalid app"), requestID))
		return
	}
	if len(payload.Events) == 0 {
		c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(nil, requestID))
		return
	}
	if len(payload.Events) > clientErrorMaxEvents {
		payload.Events = payload.Events[:clientErrorMaxEvents]
	}

	authUserID := config.GetUserId(c)
	authNickname := config.GetUserNickname(c)
	authRole := ""
	if authUserID > 0 {
		authRole = strconv.FormatInt(config.GetUserRole(c), 10)
	}
	authEID := ""
	if authUserID > 0 {
		authEID = strconv.FormatInt(config.GetEID(c), 10)
	}

	logs := make([]tracing.ClientErrorLog, 0, len(payload.Events))
	for _, ev := range payload.Events {
		if strings.TrimSpace(ev.Message) == "" && strings.TrimSpace(ev.Stack) == "" {
			continue
		}
		entry := tracing.ClientErrorLog{
			EventID:        truncate(ev.EventID, clientErrorMaxField),
			Kind:           truncate(ev.Kind, clientErrorMaxField),
			Level:          truncate(ev.Level, clientErrorMaxField),
			App:            payload.App,
			Route:          truncate(ev.Route, clientErrorMaxURL),
			PageURL:        truncate(ev.PageURL, clientErrorMaxURL),
			OperatorUserID: truncate(ev.Operator.UserID, clientErrorMaxField),
			OperatorUser:   truncate(ev.Operator.Username, clientErrorMaxField),
			OperatorNick:   truncate(ev.Operator.Nickname, clientErrorMaxField),
			OperatorEID:    truncate(ev.Operator.EID, clientErrorMaxField),
			OperatorRole:   truncate(ev.Operator.Role, clientErrorMaxField),
			Message:        truncate(ev.Message, clientErrorMaxMessage),
			Stack:          truncate(ev.Stack, clientErrorMaxStack),
			RepeatCount:    ev.RepeatCount,
			UserAgent:      truncate(ev.UserAgent, clientErrorMaxUA),
			AppVersion:     truncate(ev.AppVersion, clientErrorMaxField),
			TimestampMs:    ev.Timestamp,
		}
		if authUserID > 0 {
			entry.AuthUserID = strconv.FormatInt(authUserID, 10)
			entry.AuthNickname = truncate(authNickname, clientErrorMaxField)
			entry.AuthRole = authRole
			entry.AuthEID = authEID
		}
		if ev.API != nil {
			entry.API = &tracing.ClientErrorAPI{
				Method:       truncate(ev.API.Method, clientErrorMaxField),
				URLTemplate:  truncate(ev.API.URLTemplate, clientErrorMaxURL),
				Status:       ev.API.Status,
				BizCode:      truncate(rawJSONToText(ev.API.BizCode), clientErrorMaxField),
				RequestID:    truncate(ev.API.RequestID, clientErrorMaxField),
				DurationMs:   ev.API.DurationMs,
				ResponseBody: truncate(ev.API.ResponseBody, clientErrorMaxBody),
			}
		}
		logs = append(logs, entry)
	}

	if len(logs) > 0 {
		// 异步写 SLS：上报请求立即返回，避免 PutLogs 网络耗时拖慢前端。
		// 请求已结束时不能用 request context，改用 Background。
		go func(events []tracing.ClientErrorLog) {
			if err := tracing.WriteClientErrorLogs(events); err != nil {
				logger.Errorf(context.Background(), "前端错误上报写入 SLS 失败: count=%d err=%v", len(events), err)
			}
		}(logs)
	}

	c.JSON(http.StatusOK, model.Success.ToResponseWithRequestID(gin.H{"accepted": len(logs)}, requestID))
}

func rawJSONToText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return s
		}
	}
	return string(trimmed)
}

// truncate 按字节预算 max 截断，并回退到完整 UTF-8 边界，避免半个汉字产生非法编码。
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
