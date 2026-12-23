package research

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"

	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
)

var (
	ErrWebhookNotFound      = errors.New("webhook not found")
	ErrWebhookTaskConflict  = errors.New("webhook already bound to another task")
	ErrWebhookTokenMismatch = errors.New("webhook token mismatch")
)

func encodeID(id int64) string {
	s, err := hashids.Encode(id)
	if err != nil {
		return ""
	}
	return s
}

// ---- 入向 Hook ----

func ListInboundWebhooks(ctx context.Context, eid, userID int64) ([]model.ResearchInboundWebhook, error) {
	var items []model.ResearchInboundWebhook
	err := model.DB.WithContext(ctx).Where("eid = ? AND user_id = ?", eid, userID).Order("id ASC").Find(&items).Error
	return items, err
}

func CreateInboundWebhook(ctx context.Context, eid, userID int64, name string) (*model.ResearchInboundWebhook, error) {
	hook := &model.ResearchInboundWebhook{
		Eid: eid, UserID: userID, Name: strings.TrimSpace(name),
		HookKey: newInboundHookKey(), Token: newInboundHookToken(),
		PayloadExample: model.LongText(defaultWebhookPayloadExample),
	}
	if hook.Name == "" {
		hook.Name = "入向事件 Hook"
	}
	if err := model.DB.WithContext(ctx).Create(hook).Error; err != nil {
		return nil, err
	}
	hook.HookID = encodeID(hook.ID)
	if err := model.DB.WithContext(ctx).Model(hook).Update("hook_id", hook.HookID).Error; err != nil {
		return nil, err
	}
	return hook, nil
}

const defaultWebhookPayloadExample = `{
  "event_type": "external_event",
  "title": "事件标题",
  "content": "事件正文摘要",
  "source": "custom-system"
}`

// BindInboundWebhook 1:1 绑定：先解绑该任务现有的 Hook，再绑定目标 Hook（目标必须空闲或属于本任务）。
func BindInboundWebhook(ctx context.Context, eid, userID int64, hookID, taskID string) error {
	var hook model.ResearchInboundWebhook
	if err := model.DB.WithContext(ctx).Where("hook_id = ? AND eid = ? AND user_id = ?", hookID, eid, userID).First(&hook).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrWebhookNotFound
		}
		return err
	}
	if hook.BoundTaskID != "" && hook.BoundTaskID != taskID {
		return ErrWebhookTaskConflict
	}
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.ResearchInboundWebhook{}).
			Where("eid = ? AND user_id = ? AND bound_task_id = ?", eid, userID, taskID).
			Update("bound_task_id", "").Error; err != nil {
			return err
		}
		return tx.Model(&model.ResearchInboundWebhook{}).
			Where("id = ?", hook.ID).
			Update("bound_task_id", taskID).Error
	})
}

func ResetInboundHookToken(ctx context.Context, eid, userID int64, hookID string) (string, error) {
	var hook model.ResearchInboundWebhook
	if err := model.DB.WithContext(ctx).Where("hook_id = ? AND eid = ? AND user_id = ?", hookID, eid, userID).First(&hook).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrWebhookNotFound
		}
		return "", err
	}
	token := newInboundHookToken()
	if err := model.DB.WithContext(ctx).Model(&hook).Update("token", token).Error; err != nil {
		return "", err
	}
	return token, nil
}

func DeleteInboundWebhook(ctx context.Context, eid, userID int64, hookID string) error {
	res := model.DB.WithContext(ctx).Where("hook_id = ? AND eid = ? AND user_id = ?", hookID, eid, userID).Delete(&model.ResearchInboundWebhook{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrWebhookNotFound
	}
	return nil
}

// ResolveWebhookByKey 公开端点：按 hook_key + token 精确解析绑定任务。
func ResolveWebhookByKey(ctx context.Context, hookKey, token string) (*model.ResearchInboundWebhook, error) {
	hook, err := resolveInboundWebhookTask(ctx, hookKey)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWebhookNotFound
		}
		return nil, err
	}
	if subtleTokenMismatch(hook.Token, token) {
		return nil, ErrWebhookTokenMismatch
	}
	if hook.BoundTaskID == "" {
		return nil, fmt.Errorf("%w: hook not bound to any task", ErrWebhookNotFound)
	}
	return hook, nil
}

func subtleTokenMismatch(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(a)), []byte(strings.TrimSpace(b))) != 1
}
