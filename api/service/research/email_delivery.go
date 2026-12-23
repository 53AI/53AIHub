package research

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/emailaccount"
	"github.com/google/uuid"
)

// seam for tests; production sends through the personal email account service.
var sendResearchEmailFn = func(ctx context.Context, acc *model.UserEmailAccount, to, subject, body string, headers map[string]string) error {
	return emailaccount.NewService().SendWithHeaders(ctx, acc, to, subject, body, headers)
}

// researchEmailHeaders 生成防套娃指纹头 + 确定性 Message-Id。
// QQ 465 特殊路径不调用库自带 msgHeaders，不会自动生成 Message-Id，必须显式设置。
func researchEmailHeaders(task *model.ResearchTaskRecord, reportID string) map[string]string {
	return map[string]string{
		"X-53AIHub-Auto-Report": "1",
		"X-53AIHub-Task-ID":     task.TaskID,
		"X-53AIHub-Chain-Depth": strconv.Itoa(chainDepthGetFn(context.Background(), task.TaskID)),
		"Message-Id":            fmt.Sprintf("<research-%s-%s@53aihub.auto>", task.TaskID, reportID),
	}
}

// researchEmailEnabled 解析 notification_config 的 email 渠道（opt-in）。
// 兼容嵌套 {"email":{"enabled":true,"account_id":7,"recipients":[...]}} 与扁平 legacy 两种格式。
// 返回 (是否启用, 发信账号ID, 额外收件人列表)。
func researchEmailEnabled(config model.LongText) (bool, int64, []string) {
	raw := string(config)
	if raw == "" {
		return false, 0, nil
	}
	var cfg struct {
		Email struct {
			Enabled    bool            `json:"enabled"`
			AccountID  json.RawMessage `json:"account_id"`
			Recipients []string        `json:"recipients"`
		} `json:"email"`
		LegacyEnabled    bool            `json:"email_enabled"`
		LegacyAccountID  json.RawMessage `json:"email_account_id"`
		LegacyRecipients []string        `json:"email_recipients"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return false, 0, nil
	}
	accountID := parseResearchAccountID(cfg.Email.AccountID)
	if cfg.Email.Enabled && accountID > 0 {
		return true, accountID, cfg.Email.Recipients
	}
	legacyAccountID := parseResearchAccountID(cfg.LegacyAccountID)
	if cfg.LegacyEnabled && legacyAccountID > 0 {
		return true, legacyAccountID, cfg.LegacyRecipients
	}
	return false, 0, nil
}

// parseResearchAccountID 兼容三种历史/现状取值：Hashids 串（当前前端）、纯数字 JSON（老数据/测试）、数字字符串。
// 非法或 0 返回 0，调用方据此视为未配置。
func parseResearchAccountID(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		if asString == "" {
			return 0
		}
		if id, err := strconv.ParseInt(asString, 10, 64); err == nil {
			return id
		}
		if id, err := hashids.Decode(asString); err == nil {
			return id
		}
		return 0
	}
	var asNumber int64
	if err := json.Unmarshal(raw, &asNumber); err == nil {
		return asNumber
	}
	return 0
}

// deliverResearchEmail 把研究报告邮件送达任务创建人。
// reportMarkdown 为 "" 或表示无变化的内容时静默，避免打扰。
// 投递失败只记日志，不影响研究任务主流程。
// ListResearchEmailDeliveries 返回某报告的结果邮件投递记录（按用户隔离，最新在前）。
func ListResearchEmailDeliveries(ctx context.Context, eid, userID int64, reportID string) ([]model.ResearchEmailDelivery, error) {
	var rows []model.ResearchEmailDelivery
	err := model.DB.WithContext(ctx).
		Where("eid = ? AND user_id = ? AND report_id = ?", eid, userID, reportID).
		Order("id DESC").Find(&rows).Error
	return rows, err
}

func deliverResearchEmail(ctx context.Context, task *model.ResearchTaskRecord, config model.LongText, reportMarkdown, runStatus, reportID string) error {
	if reportMarkdown == "" || runStatus == model.ResearchRunStatusNoChange {
		return nil
	}
	enabled, accountID, recipients := researchEmailEnabled(config)
	if !enabled || task.UserID <= 0 {
		return nil
	}
	acc, err := emailaccount.NewService().GetAccount(ctx, task.UserID, accountID)
	if err != nil {
		logger.Warnf(ctx, "【研究邮件】获取邮箱账号失败 user_id=%d account_id=%d: %v", task.UserID, accountID, err)
		return nil
	}
	subject := fmt.Sprintf("[研究进展] %s", task.Name)
	// [R-<report_id>] 是回信闭环标识，IMAP 监听据此反查任务/用户归属并支持追问。
	replyMarker := ""
	if reportID != "" {
		replyMarker = fmt.Sprintf("\n\n回信请保留主题或正文中的 [R-%s] 标识，可直接追问本次研究。", reportID)
	}
	body := fmt.Sprintf("%s\n\n—— 由定时任务自动发送%s", reportMarkdown, replyMarker)
	// 收件人完全由配置驱动：只有用户把本人邮箱填进列表才会发给本人，不隐式添加。
	// 列表为空时静默（不发任何人），避免"开了通知就必然发自己一封"。
	toList := make([]string, 0, len(recipients))
	seen := map[string]bool{}
	add := func(addr string) {
		addr = strings.TrimSpace(addr)
		if addr == "" || seen[strings.ToLower(addr)] {
			return
		}
		seen[strings.ToLower(addr)] = true
		toList = append(toList, addr)
	}
	for _, r := range recipients {
		add(r)
	}
	headers := researchEmailHeaders(task, reportID)
	for _, to := range toList {
		status, reason := "sent", ""
		if err := sendResearchEmailFn(ctx, acc, to, subject, body, headers); err != nil {
			status, reason = "failed", err.Error()
			logger.Warnf(ctx, "【研究邮件】投递失败 user_id=%d account_id=%d to=%s: %v", task.UserID, accountID, to, err)
		}
		record := &model.ResearchEmailDelivery{
			DeliveryID: uuid.NewString(), ReportID: reportID, TaskID: task.ID,
			Eid: task.Eid, UserID: task.UserID, Recipient: to,
			Status: status, Reason: model.LongText(reason), SentAt: time.Now().UnixMilli(),
		}
		if err := model.DB.WithContext(ctx).Create(record).Error; err != nil {
			logger.Warnf(ctx, "【研究邮件】投递状态落库失败 report_id=%s to=%s: %v", reportID, to, err)
		}
	}
	return nil
}
