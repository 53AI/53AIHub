package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
)

// validateOutboundToolURL rejects non-HTTP schemes and loopback/private hosts (SSRF).
func validateOutboundToolURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid outbound webhook URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("outbound webhook URL must be http(s)")
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(host, ".localhost") {
		return fmt.Errorf("outbound webhook URL host is not allowed")
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
		return fmt.Errorf("outbound webhook URL host is not allowed")
	}
	return nil
}

// Outbound webhook tools are user-configured at runtime, so the generic tool
// package resolves them by name from the model and posts their args. Relay only
// needs to inject the generic `outbound_webhook` tool; the owner eid/userID are
// already carried in the tool context by buildSkillToolContext.

var outboundWebhookGet = func(ctx context.Context, eid, userID int64, name string) (*model.ResearchOutboundTool, error) {
	var tool model.ResearchOutboundTool
	err := model.DB.WithContext(ctx).
		Where("eid = ? AND user_id = ? AND name = ?", eid, userID, name).
		First(&tool).Error
	if err != nil {
		return nil, err
	}
	return &tool, nil
}

var outboundWebhookPost = func(ctx context.Context, method, targetURL string, headers map[string]string, body string, timeoutSec int) (int, error) {
	if timeoutSec <= 0 || timeoutSec > 30 {
		timeoutSec = 12
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bytes.NewBufferString(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: time.Duration(timeoutSec) * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

func executeOutboundWebhook(ctx context.Context, args map[string]interface{}) (*ToolResult, error) {
	toolName, _ := args["tool_name"].(string)
	if strings.TrimSpace(toolName) == "" {
		return nil, fmt.Errorf("missing tool_name argument")
	}
	eid, _ := ctx.Value(ToolEIDKey).(int64)
	userID, _ := ctx.Value(ToolUserIDKey).(int64)
	if eid <= 0 || userID <= 0 {
		return nil, fmt.Errorf("outbound webhook requires an authenticated agent owner")
	}
	tool, err := outboundWebhookGet(ctx, eid, userID, toolName)
	if err != nil {
		return nil, fmt.Errorf("outbound webhook tool %q not found: %w", toolName, err)
	}
	if err := validateOutboundToolURL(tool.URL); err != nil {
		return nil, err
	}

	payload, _ := args["args"].(map[string]interface{})
	if payload == nil {
		payload = map[string]interface{}{}
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{
		"X-53AIHub-Source": "auto-report",
		"X-53AIHub-Tool":   tool.ToolID,
	}
	status, err := outboundWebhookPost(ctx, tool.Method, tool.URL, headers, string(bodyBytes), tool.TimeoutSec)
	if err != nil {
		return nil, fmt.Errorf("outbound webhook call failed: %w", err)
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("outbound webhook returned HTTP %d", status)
	}
	logger.Infof(ctx, "【出站Webhook】工具调用成功: tool=%s status=%d", toolName, status)
	return &ToolResult{Output: fmt.Sprintf("Webhook %s 调用成功（HTTP %d）", toolName, status), ExitCode: 0}, nil
}
