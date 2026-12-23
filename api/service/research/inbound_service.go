package research

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
)

// InboundEvent 是入向 Webhook / IMAP 监听统一产出的事件。
type InboundEvent struct {
	DeliveryID  string `json:"delivery_id"`
	ReportID    string `json:"report_id"`
	SenderEmail string `json:"sender_email"`
	Subject     string `json:"subject"`
	Text        string `json:"text"` // 纯文本正文快照（邮件入向留档）
	Hint        string `json:"hint"`
	// 防套娃/匹配字段（新方案 P0）。
	EventID     string `json:"event_id"`     // Webhook Event-ID，幂等优先
	MessageID   string `json:"message_id"`   // 邮件 Message-ID，幂等次选
	AutoReport  bool   `json:"auto_report"`  // 系统自发通知，L1 硬拦截
	Source      string `json:"source"`       // source=auto-report 亦视为自动通知
	ChainDepth  int    `json:"chain_depth"`  // 事件链深度，>=2 熔断
	MatchSource string `json:"match_source"` // 无 [R-id] 时按 email/webhook 源做 First-Match
	BindingKey  string `json:"binding_key"`  // 绑定邮箱账号 ID / Webhook key
	Eid         int64  `json:"eid"`          // 入向事件的企业（Webhook 从 token 反查）
	UserID      int64  `json:"user_id"`      // 命中后回填的报告归属用户（留档用）
	// Webhook 1:1 直达绑定：由公开端点按 hook_key+token 解析后注入，不走 First-Match。
	DirectTaskID string `json:"direct_task_id"`
	DirectEid    int64  `json:"direct_eid"`
	DirectUserID int64  `json:"direct_user_id"`
}

// 可注入 seam，便于测试且不依赖真实调度器/Redis。
var inboundSetNX = func(key string) (bool, error) {
	return common.RedisSetNX(key, "1", 24*time.Hour)
}

var inboundReportLookup = func(ctx context.Context, reportID string) (int64, int64, string, error) {
	var report model.ResearchReportRecord
	if err := model.DB.WithContext(ctx).Where("report_id = ?", reportID).First(&report).Error; err != nil {
		return 0, 0, "", err
	}
	var task model.ResearchTaskRecord
	if err := model.DB.WithContext(ctx).Where("id = ?", report.TaskID).First(&task).Error; err != nil {
		return 0, 0, "", err
	}
	return report.Eid, report.UserID, task.TaskID, nil
}

var inboundTriggerFn = func(ctx context.Context, eid, userID int64, taskID, hint, triggerType string) error {
	_, err := TriggerTaskNowFromSource(ctx, eid, userID, taskID, hint, triggerType)
	return err
}

// inboundTriggerType 按入向事件来源区分执行记录的触发方式。
func inboundTriggerType(ev InboundEvent) string {
	if ev.Source == "webhook" || ev.DirectTaskID != "" {
		return "webhook"
	}
	return "email"
}

// recordInboundMessageFn 命中并成功触发后落留档；默认写 research_inbound_messages。
var recordInboundMessageFn = func(ctx context.Context, ev InboundEvent, taskID string) error {
	if model.DB == nil {
		return nil // 无 DB（如单元测试未初始化）时跳过留档
	}
	row := &model.ResearchInboundMessage{
		MessageID: ev.DeliveryID, Eid: ev.Eid, UserID: ev.UserID, TaskID: taskID,
		SenderEmail: ev.SenderEmail, Subject: ev.Subject, Text: model.LongText(ev.Text),
	}
	return model.DB.WithContext(ctx).Create(row).Error
}

// 发件人不再限制为绑定邮箱：绑定账号既能发也能收，报告收件人回信同样可触发追问；
// 防套娃由系统指纹（isAutoReportEvent）、chain_depth、幂等三层兜底；
// 不再按任务做冷却，避免同任务的新邮件/新 Webhook 事件被静默吞掉导致漏消息。

// HandleInboundResearchEvent 处理入向事件：依赖 report_id 反查归属（无登录态场景的安全关键），
// Redis 幂等防重复，触发一次即时深研（复用原任务，绝不创建永久定时任务）。
func HandleInboundResearchEvent(ctx context.Context, ev InboundEvent) error {
	// L1 指纹硬拦截：系统自发通知（邮件/Webhook）绝不回流触发，人工追问（无指纹头）除外。
	if isAutoReportEvent(ev) {
		return nil
	}
	// Webhook 1:1 直达是独立业务事件（客户流入/联系人变更），自激已由 L1 指纹硬拦截，
	// 不受 chain-depth 约束——否则按任务累加的深度会把正常业务事件永久熔断。
	directWebhook := ev.DirectTaskID != ""
	// L3 chain_depth 熔断（仅邮件追问链）：事件显式携带深度时先拦一道；精准深度在解析出 taskID 后按 Redis 续接。
	if !directWebhook && ev.ChainDepth >= maxResearchChainDepth {
		return fmt.Errorf("inbound research chain depth %d exceeds max %d", ev.ChainDepth, maxResearchChainDepth)
	}
	var eid, userID int64
	var taskID string
	var err error
	reportID := strings.TrimSpace(ev.ReportID)
	if reportID == "" {
		reportID = extractReplyReportID(ev.Subject)
	}
	if reportID != "" {
		eid, userID, taskID, err = inboundReportLookup(ctx, reportID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("report %q not found", reportID)
			}
			return fmt.Errorf("lookup report owner: %w", err)
		}
	} else if ev.DirectTaskID != "" {
		// Webhook 1:1 直达：由公开端点按 hook_key+token 精确解析，不经 First-Match。
		eid, userID, taskID = ev.DirectEid, ev.DirectUserID, ev.DirectTaskID
	} else if ev.MatchSource != "" {
		// 无 [R-id]：邮件入向保留按绑定邮箱 + 名称/说明关键词 First-Match 解析任务；
		// Webhook 入向已改为 1:1 直达，不应带 MatchSource 走此分支。
		matched, err := resolveInboundTask(ctx, ev.Eid, ev.MatchSource, ev.BindingKey, ev.Subject+" "+ev.Hint)
		if err != nil {
			return fmt.Errorf("match inbound task: %w", err)
		}
		if matched == nil {
			return nil // 未命中，记日志由调用方负责，静默跳过不建 run
		}
		eid, userID, taskID = matched.Eid, matched.UserID, matched.TaskID
	} else {
		return errors.New("inbound research event has no [R-report_id] marker and no match source")
	}
	ev.Eid, ev.UserID = eid, userID // 留档用：回填解析出的归属
	// L3 深度续接（仅邮件追问链）：事件未显式携带 chain_depth 时，按任务从 Redis 续接上次深度再熔断。
	if !directWebhook {
		if ev.ChainDepth <= 0 {
			ev.ChainDepth = chainDepthGetFn(ctx, taskID)
		}
		if ev.ChainDepth >= maxResearchChainDepth {
			return fmt.Errorf("inbound research chain depth %d exceeds max %d", ev.ChainDepth, maxResearchChainDepth)
		}
	}
	// L4 幂等放在精准熔断之后：被熔断/未命中的事件不消费幂等键，
	// 避免临时性拒绝被永久固化为「重复投递」（Bug A）。
	ok, err := inboundSetNX(inboundDedupKey(ev))
	if err != nil {
		return fmt.Errorf("inbound dedup: %w", err)
	}
	if !ok {
		return nil // 重复投递，静默忽略
	}
	// 不再按任务做 10 分钟冷却：不同邮件/不同 Webhook 事件各自唯一 ID，
	// 重复投递由 L4 幂等拦截，防套娃由 L1 指纹 + chain-depth 兜底。
	// 按任务冷却会静默吞掉同任务的新消息（如先后流入的两个客户、间隔 5 分钟的两封追问），属漏消息缺陷。
	// 触发成功后按任务把链深度 +1（出站通知会携带，下次入站续接）；Webhook 直达不累加。
	if !directWebhook {
		chainDepthSetFn(ctx, taskID, ev.ChainDepth+1)
	}
	if err := inboundTriggerFn(ctx, eid, userID, taskID, ev.Hint, inboundTriggerType(ev)); err != nil {
		return fmt.Errorf("trigger research task: %w", err)
	}
	// 命中并成功触发：留档入向邮件/Webhook 核心字段（失败只记日志，不影响已触发的任务）。
	if err := recordInboundMessageFn(ctx, ev, taskID); err != nil {
		logger.Warnf(ctx, "【研究入向】邮件留档失败: %v", err)
	}
	return nil
}
