package research

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/emailaccount"
)

const (
	imapPollInterval = 60 * time.Second
	imapLastUIDTTL   = 30 * 24 * time.Hour
	imapMaxPerPoll   = 20
)

// referencedTriggerAccountIDs 从 email 触发任务（含 once 执行后自动 paused 的任务）里提取被引用的账号 ID（含 legacy 数字/Hashids，过滤 0）。
func referencedTriggerAccountIDs(tasks []model.ResearchTaskRecord) map[int64]bool {
	ids := map[int64]bool{}
	for _, task := range tasks {
		if task.TriggerSource != model.ResearchTriggerSourceEmail || task.Status == model.ResearchTaskStatusDeleted {
			continue
		}
		var cfg struct {
			AccountID json.RawMessage `json:"account_id"`
		}
		if json.Unmarshal([]byte(task.TriggerConfig), &cfg) != nil {
			continue
		}
		if id := parseResearchAccountID(cfg.AccountID); id > 0 {
			ids[id] = true
		}
	}
	return ids
}

// 可注入 seam：只返回被 email 触发任务（paused 的 once 任务也要能继续收追问回信）引用的收信账号，避免空转轮询。
var imapListAccounts = func(ctx context.Context) ([]model.UserEmailAccount, error) {
	var tasks []model.ResearchTaskRecord
	if err := model.DB.WithContext(ctx).
		Where("trigger_source = ? AND status <> ?", model.ResearchTriggerSourceEmail, model.ResearchTaskStatusDeleted).
		Find(&tasks).Error; err != nil {
		return nil, err
	}
	referenced := referencedTriggerAccountIDs(tasks)
	if len(referenced) == 0 {
		return []model.UserEmailAccount{}, nil
	}
	ids := make([]int64, 0, len(referenced))
	for id := range referenced {
		ids = append(ids, id)
	}
	var accs []model.UserEmailAccount
	if err := model.DB.WithContext(ctx).
		Where("receive_enabled = ? AND id IN ?", true, ids).Find(&accs).Error; err != nil {
		return nil, err
	}
	return accs, nil
}
var imapListRecent = func(ctx context.Context, acc *model.UserEmailAccount, keyword string, limit int) ([]*emailaccount.EmailMessage, error) {
	return emailaccount.NewService().ListRecentMessages(ctx, acc, keyword, limit)
}

// imapListNewUIDs 只做 UID SEARCH（零 FETCH），返回 UID > sinceUID 的升序列表。
var imapListNewUIDs = func(ctx context.Context, acc *model.UserEmailAccount, sinceUID uint32) ([]uint32, error) {
	return emailaccount.NewService().ListNewUIDs(ctx, acc, sinceUID)
}

// imapFetchByUIDs 按给定 UID 列表 FETCH 正文并解析。
var imapFetchByUIDs = func(ctx context.Context, acc *model.UserEmailAccount, uids []uint32) ([]*emailaccount.EmailMessage, error) {
	return emailaccount.NewService().FetchByUIDs(ctx, acc, uids)
}
var imapHandleMessage = func(ctx context.Context, acc *model.UserEmailAccount, msg *emailaccount.EmailMessage) error {
	if msg.AutoReport {
		return nil // L1：系统自发通知（指纹头），硬拦截
	}
	reportID := extractReplyReportID(msg.Subject)
	if reportID == "" {
		reportID = extractReplyReportID(msg.Text)
	}
	sender := ""
	if len(msg.From) > 0 {
		sender = msg.From[0]
	}
	return HandleInboundResearchEvent(ctx, InboundEvent{
		DeliveryID:  "imap:" + strconv.FormatInt(acc.ID, 10) + ":" + strconv.FormatUint(uint64(msg.UID), 10),
		ReportID:    reportID,
		SenderEmail: sender,
		Subject:     msg.Subject,
		Text:        msg.Text,
		MessageID:   msg.MessageID,
		Hint:        msg.Subject + "\n" + msg.Text,
		MatchSource: model.ResearchTriggerSourceEmail,
		BindingKey:  encodeID(acc.ID),
		Eid:         acc.Eid,
	})
}
var imapGetLastUID = func(ctx context.Context, accID int64) (uint32, error) {
	val, err := common.RedisGetWithCtx(ctx, imapLastUIDKey(accID))
	if err != nil || val == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(strings.TrimSpace(val), 10, 32)
	if err != nil {
		return 0, nil
	}
	return uint32(n), nil
}
var imapSetLastUID = func(ctx context.Context, accID int64, uid uint32) error {
	return common.RedisSetWithCtx(ctx, imapLastUIDKey(accID), strconv.FormatUint(uint64(uid), 10), imapLastUIDTTL)
}

func imapLastUIDKey(accID int64) string {
	return "research:imap:lastuid:" + strconv.FormatInt(accID, 10)
}

// StartIMAPListener 常驻轮询所有开启收信的个人邮箱，处理带 [R-report_id] 的回信。
func StartIMAPListener(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(imapPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pollIMAPAccounts(ctx)
			}
		}
	}()
}

func pollIMAPAccounts(ctx context.Context) {
	accs, err := imapListAccounts(ctx)
	if err != nil {
		return
	}
	for _, acc := range accs {
		pollOneAccount(ctx, &acc)
	}
}

func pollOneAccount(ctx context.Context, acc *model.UserEmailAccount) {
	lastUID, err := imapGetLastUID(ctx, acc.ID)
	if err != nil {
		return
	}
	// 1) 先只做 UID SEARCH，零 FETCH；无新邮件直接返回。
	uids, err := imapListNewUIDs(ctx, acc, lastUID)
	if err != nil || len(uids) == 0 {
		return
	}
	// 2) UID 升序、只取前 imapMaxPerPoll 封 FETCH；剩余留到下一轮。
	if len(uids) > imapMaxPerPoll {
		uids = uids[:imapMaxPerPoll]
	}
	msgs, err := imapFetchByUIDs(ctx, acc, uids)
	if err != nil {
		return
	}
	// 3) 按 UID 升序逐封处理，每成功一封才推进水位；
	// 单封失败（如熔断）冻结水位（该 UID 及之后留待下一轮重试），但仍继续处理后续邮件，
	// 避免一封问题邮件既吞掉水位、又卡住其余正常邮件（Bug B）；
	// 已成功的后续邮件靠幂等键防止下一轮重复触发。
	blocked := false
	for _, msg := range msgs {
		if msg.UID <= lastUID {
			continue
		}
		if err := imapHandleMessage(ctx, acc, msg); err != nil {
			logger.Warnf(ctx, "【研究邮件】账号%d的UID%d处理失败，水位冻结留待重试: %v", acc.ID, msg.UID, err)
			blocked = true
			continue
		}
		if blocked {
			continue // 已处理但水位不越过失败 UID，留待下一轮
		}
		if err := imapSetLastUID(ctx, acc.ID, msg.UID); err != nil {
			return
		}
		lastUID = msg.UID
	}
}
