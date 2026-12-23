package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/tools"
	"gorm.io/gorm"
)

// OutboundToolInput 出向工具配置输入。
type OutboundToolInput struct {
	Name        string            `json:"name"`
	Method      string            `json:"method"`
	URL         string            `json:"url"`
	TimeoutSec  int               `json:"timeout_sec"`
	Description string            `json:"description"`
	ParamSchema string            `json:"param_schema"`
	ExampleArgs string            `json:"example_args"`
	Script      string            `json:"script"`
	ScriptLang  string            `json:"script_lang"`
	Secrets     map[string]string `json:"secrets"`
}

// outboundToolPostFn seam 便于测试真实 HTTP 调用。
var outboundToolPostFn = func(ctx context.Context, method, targetURL string, headers map[string]string, body string, timeoutSec int) (int, error) {
	if timeoutSec <= 0 {
		timeoutSec = 12
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, strings.NewReader(body))
	if err != nil {
		return 0, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: time.Duration(timeoutSec) * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

// validateOutboundToolURL SSRF 防护：仅 http(s) 公网地址，拒绝环回/私有/链路本地。
func validateOutboundToolURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid webhook url")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("webhook url must be http(s)")
	}
	host := u.Hostname()
	lower := strings.ToLower(host)
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") || strings.HasSuffix(lower, ".local") {
		return fmt.Errorf("webhook url points to a private/local address")
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()) {
		return fmt.Errorf("webhook url points to a private/local address")
	}
	return nil
}

func CreateOutboundTool(ctx context.Context, eid, userID int64, in OutboundToolInput) (*model.ResearchOutboundTool, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("tool name is required")
	}
	if err := validateOutboundToolURL(in.URL); err != nil {
		return nil, err
	}
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = "POST"
	}
	if method != "POST" && method != "PUT" {
		return nil, fmt.Errorf("method must be POST or PUT")
	}
	timeout := in.TimeoutSec
	if timeout < 3 || timeout > 30 {
		timeout = 12
	}
	secrets := ""
	if len(in.Secrets) > 0 {
		encoded, _ := json.Marshal(in.Secrets)
		secrets = string(encoded)
	}
	tool := &model.ResearchOutboundTool{
		Eid: eid, UserID: userID, Name: name, Method: method, URL: strings.TrimSpace(in.URL),
		TimeoutSec: timeout, Description: in.Description,
		ParamSchema: model.LongText(in.ParamSchema), ExampleArgs: model.LongText(in.ExampleArgs),
		Script: model.LongText(in.Script), ScriptLang: in.ScriptLang, Secrets: model.LongText(secrets),
	}
	if err := model.DB.WithContext(ctx).Create(tool).Error; err != nil {
		return nil, err
	}
	tool.ToolID = encodeID(tool.ID)
	if err := model.DB.WithContext(ctx).Model(tool).Update("tool_id", tool.ToolID).Error; err != nil {
		return nil, err
	}
	return tool, nil
}

func ListOutboundTools(ctx context.Context, eid, userID int64) ([]model.ResearchOutboundTool, error) {
	var items []model.ResearchOutboundTool
	err := model.DB.WithContext(ctx).Where("eid = ? AND user_id = ?", eid, userID).Order("id ASC").Find(&items).Error
	return items, err
}

func DeleteOutboundTool(ctx context.Context, eid, userID int64, toolID string) error {
	res := model.DB.WithContext(ctx).Where("tool_id = ? AND eid = ? AND user_id = ?", toolID, eid, userID).Delete(&model.ResearchOutboundTool{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrWebhookNotFound
	}
	return nil
}

func TestOutboundTool(ctx context.Context, eid, userID int64, toolID string) (string, error) {
	var tool model.ResearchOutboundTool
	if err := model.DB.WithContext(ctx).Where("tool_id = ? AND eid = ? AND user_id = ?", toolID, eid, userID).First(&tool).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrWebhookNotFound
		}
		return "", err
	}
	if err := validateOutboundToolURL(tool.URL); err != nil {
		return "", err
	}
	headers := map[string]string{"Content-Type": "application/json"}
	body := string(tool.ExampleArgs)
	headers, body, scriptErr := runOutboundRequestScriptForTool(ctx, &tool, eid, userID, tool.ToolID, tool.Method, headers, body)
	if scriptErr != nil {
		_ = model.DB.WithContext(ctx).Model(&tool).Update("last_test_status", "失败："+scriptErr.Error())
		return "", scriptErr
	}
	status, err := outboundToolPostFn(ctx, tool.Method, tool.URL, headers, body, tool.TimeoutSec)
	if err != nil {
		_ = model.DB.WithContext(ctx).Model(&tool).Update("last_test_status", "失败："+err.Error())
		return "", err
	}
	result := fmt.Sprintf("%d OK", status)
	_ = model.DB.WithContext(ctx).Model(&tool).Update("last_test_status", result)
	return result, nil
}

// outboundRequestScriptRunner 请求前脚本执行 seam，便于测试注入。
var outboundRequestScriptRunner = tools.RunOutboundRequestScript

// runOutboundRequestScriptForTool 在发请求前执行工具配置的请求前脚本，返回脚本改写后的 headers/body。
// 工具没配脚本时原样返回；脚本失败/密钥格式错误直接返回 error，由调用方 fail-closed 终止投递。
func runOutboundRequestScriptForTool(ctx context.Context, tool *model.ResearchOutboundTool, eid, userID int64, sessionID, method string, headers map[string]string, body string) (map[string]string, string, error) {
	if strings.TrimSpace(string(tool.Script)) == "" {
		return headers, body, nil
	}
	secrets := map[string]string{}
	if raw := strings.TrimSpace(string(tool.Secrets)); raw != "" {
		if err := json.Unmarshal([]byte(raw), &secrets); err != nil {
			return nil, "", fmt.Errorf("invalid outbound tool secrets: %w", err)
		}
	}
	result, err := outboundRequestScriptRunner(ctx, tools.OutboundRequestScriptInput{
		Eid: eid, UserID: userID, SessionID: sessionID, Language: tool.ScriptLang,
		Script: string(tool.Script), URL: tool.URL, Method: method,
		Headers: headers, Body: json.RawMessage(body), Secrets: secrets, TimeoutSec: int64(tool.TimeoutSec),
	})
	if err != nil {
		return nil, "", fmt.Errorf("outbound request script failed: %w", err)
	}
	if result.Headers != nil {
		headers = result.Headers
	}
	if len(result.Body) > 0 && string(result.Body) != "null" {
		body = string(result.Body)
	}
	return headers, body, nil
}
