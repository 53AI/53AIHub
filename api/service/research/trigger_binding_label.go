package research

import (
	"context"
	"strconv"

	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/model"
)

// ResolveTriggerBindingLabel 把任务触发配置里的机器标识（hashids/数字/hook key）
// 解析成人类可读标签（邮箱地址 / Webhook 名称），供列表与详情展示。
// 解析失败返回空串，调用方回退显示原始标识。
func ResolveTriggerBindingLabel(ctx context.Context, task *model.ResearchTaskRecord) string {
	if task == nil || model.DB == nil {
		return ""
	}
	switch task.TriggerSource {
	case model.ResearchTriggerSourceEmail:
		raw := triggerConfigBinding(task.TriggerConfig, "account_id")
		if raw == "" {
			raw = triggerConfigBinding(task.TriggerConfig, "binding_key")
		}
		id := decodeBindingAccountID(raw)
		if id <= 0 {
			return ""
		}
		var acc model.UserEmailAccount
		if err := model.DB.WithContext(ctx).Where("id = ? AND user_id = ?", id, task.UserID).First(&acc).Error; err != nil {
			return ""
		}
		return acc.EmailAddress
	case model.ResearchTriggerSourceWebhook:
		key := triggerConfigBinding(task.TriggerConfig, "webhook_key")
		if key == "" {
			key = triggerConfigBinding(task.TriggerConfig, "binding_key")
		}
		if key == "" {
			return ""
		}
		var hook model.ResearchInboundWebhook
		if err := model.DB.WithContext(ctx).Where("hook_key = ? AND eid = ? AND user_id = ?", key, task.Eid, task.UserID).First(&hook).Error; err != nil {
			return ""
		}
		return hook.Name
	}
	return ""
}

// decodeBindingAccountID 兼容三种历史取值：纯数字、Hashids 串、legacy 数字字符串。
func decodeBindingAccountID(raw string) int64 {
	if raw == "" {
		return 0
	}
	if id, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return id
	}
	if id, err := hashids.Decode(raw); err == nil {
		return id
	}
	return 0
}
