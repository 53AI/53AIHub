package research

import (
	"context"
	"encoding/json"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	servicepkg "github.com/53AI/53AIHub/service"
)

// shouldNotifyResearch 是 P0 主动推送的硬门槛：
// - no_change（skill 已判定无实质变化）永远静默，避免跨报告语义重复打扰用户；
// - 结构化事件模式按「跨报告去重后新增有效事件数 >= 1」判定；
// - 直出 Markdown 模式（v1.2.0 契约无结构化事件）以「非 no_change」作为有新进展的信号。
func shouldNotifyResearch(runStatus string, newEventCount int, directMarkdown bool) bool {
	if runStatus == "no_change" {
		return false
	}
	if directMarkdown {
		return true
	}
	return newEventCount >= 1
}

// researchNotificationEnabled 解析任务的 notification_config，判断是否开启站内信推送。
// opt-in：存量任务配置为空/损坏一律不推送，避免新功能突然打扰。
func researchNotificationEnabled(config model.LongText) bool {
	raw := string(config)
	if raw == "" {
		return false
	}
	var cfg struct {
		InApp struct {
			Enabled bool `json:"enabled"`
		} `json:"in_app"`
		InAppEnabled bool `json:"in_app_enabled"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return false
	}
	return cfg.InApp.Enabled || cfg.InAppEnabled
}

// deliverResearchInAppNotification 给任务创建人投递一条 research 类型站内信。
// senderUserID=0 表示系统发送；失败只记日志不影响研究任务主流程。
func deliverResearchInAppNotification(ctx context.Context, eid, receiverUserID int64, content string) {
	if receiverUserID <= 0 {
		return
	}
	if _, err := servicepkg.NewNotificationService(model.DB).AddBatchRaw(
		ctx, eid, 0, []int64{receiverUserID}, model.NotificationTypeResearch, content,
	); err != nil {
		logger.Warnf(ctx, "【研究通知】站内信投递失败 eid=%d user_id=%d: %v", eid, receiverUserID, err)
	}
}
