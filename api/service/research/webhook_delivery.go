package research

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
)

// researchFollowupAnchors 从入站 webhook 原始报文中提取公海客户锚点。
// RawMessage 保留原始 JSON 类型：uid/cardid/businessid 可能是数字，也可能是字符串。
type researchFollowupAnchors struct {
	Sender struct {
		GUID   json.RawMessage `json:"guid"`
		UID    json.RawMessage `json:"uid"`
		CardID json.RawMessage `json:"cardid"`
	} `json:"sender"`
	Data struct {
		BusinessID json.RawMessage `json:"businessid"`
	} `json:"data"`
}

func (a researchFollowupAnchors) complete() bool {
	for _, raw := range []json.RawMessage{a.Sender.GUID, a.Sender.UID, a.Sender.CardID, a.Data.BusinessID} {
		text := strings.TrimSpace(string(raw))
		if text == "" || text == "null" || text == `""` {
			return false
		}
	}
	return true
}

// buildResearchFollowupBody 直接用入站锚点 + 完整调研结论构造追加跟进记录的请求体。
// 不再拿出向工具的 example_args 当模板：那是旧的企微 text 消息格式，会截断结论并附带报告ID。
func buildResearchFollowupBody(contextHint, content string) (string, error) {
	var anchors researchFollowupAnchors
	if err := json.Unmarshal([]byte(contextHint), &anchors); err != nil {
		return "", fmt.Errorf("context hint is not a webhook payload: %w", err)
	}
	if !anchors.complete() {
		return "", fmt.Errorf("context hint missing required customer anchors")
	}
	body, err := json.Marshal(map[string]any{
		"guid":       anchors.Sender.GUID,
		"cardid":     anchors.Sender.CardID,
		"businessid": anchors.Data.BusinessID,
		"uid":        anchors.Sender.UID,
		"content":    content,
	})
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// deliverResearchWebhook 研报生成后，按任务的 notification_config.tool 代码层写入公海客户跟进记录。
// 跟进内容用完整结论，客户锚点来自入站 webhook 持久化的 ContextHint。失败只记日志，
// 不影响研究主流程；与站内信/邮件独立并存、故障隔离。
func deliverResearchWebhook(ctx context.Context, task *model.ResearchTaskRecord, contextHint, content string) {
	toolName := researchWebhookToolName(task.NotificationConfig)
	if toolName == "" {
		return
	}
	var tool model.ResearchOutboundTool
	if err := model.DB.WithContext(ctx).
		Where("eid = ? AND user_id = ? AND name = ?", task.Eid, task.UserID, toolName).
		First(&tool).Error; err != nil {
		logger.Warnf(ctx, "【研究跟进】按工具 %s 写入公海客户跟进记录：失败（工具未找到：%v）", toolName, err)
		return
	}
	if err := validateOutboundToolURL(tool.URL); err != nil {
		logger.Warnf(ctx, "【研究跟进】按工具 %s 写入公海客户跟进记录：失败（地址非法：%v）", toolName, err)
		return
	}
	body, err := buildResearchFollowupBody(contextHint, content)
	if err != nil {
		logger.Warnf(ctx, "【研究跟进】按工具 %s 写入公海客户跟进记录：跳过（客户锚点解析失败：%v）", toolName, err)
		return
	}
	headers := map[string]string{"Content-Type": "application/json"}
	headers, body, err = runOutboundRequestScriptForTool(ctx, &tool, task.Eid, task.UserID, task.TaskID, tool.Method, headers, body)
	if err != nil {
		logger.Warnf(ctx, "【研究跟进】按工具 %s 写入公海客户跟进记录：失败（请求前脚本执行失败：%v）", toolName, err)
		return
	}
	if _, err := outboundToolPostFn(ctx, tool.Method, tool.URL, headers, body, tool.TimeoutSec); err != nil {
		logger.Warnf(ctx, "【研究跟进】按工具 %s 写入公海客户跟进记录：失败（POST 错误：%v）", toolName, err)
		return
	}
	logger.Infof(ctx, "【研究跟进】按工具 %s 写入公海客户跟进记录：完成", toolName)
}

// researchWebhookToolName 从 notification_config 解析出向工具名；未配置/损坏返回空。
func researchWebhookToolName(config model.LongText) string {
	raw := strings.TrimSpace(string(config))
	if raw == "" {
		return ""
	}
	var cfg struct {
		Tool string `json:"tool"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return ""
	}
	return strings.TrimSpace(cfg.Tool)
}
