package research

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm/clause"
)

var ErrResearchPendingActionNotFound = errors.New("research pending action not found")

// PendingAction 从研究报告正文提取的待确认行动建议。
// 兼容旧版四节契约（「### 去重与跟进判断」节）与自由格式报告（行动建议直接写在正文里）。
type PendingAction struct {
	Category   string `json:"category"`
	Text       string `json:"text"`
	Confidence string `json:"confidence"`
}

// extractResearchPendingAction 提取单条最高置信行动建议。
// no_change 运行、无跟进节、仅含重复信号的报告返回 nil。
func extractResearchPendingAction(markdown, runStatus string) *PendingAction {
	if runStatus == "no_change" {
		return nil
	}
	section := followupSection(markdown)
	if section == "" {
		return nil
	}
	lines := strings.Split(section, "\n")
	// 优先级：深度跟进 > 人工核实 > 后续观察，单份报告只出一条。
	if line := findFollowupLine(lines, "具体可行动项", "跟进一次", "建议内部跟进"); line != "" {
		return &PendingAction{Category: "deep_dive", Text: truncateActionText(line), Confidence: "high"}
	}
	if line := findFollowupLine(lines, "需确认", "需要确认", "待确认"); line != "" {
		return &PendingAction{Category: "verify", Text: truncateActionText(line), Confidence: "medium"}
	}
	if line := findFollowupLine(lines, "后续观察信号", "观察信号"); line != "" {
		return &PendingAction{Category: "observe", Text: truncateActionText(line), Confidence: "medium"}
	}
	return nil
}

// followupSection 截取报告的跟进建议正文：
// 旧版四节契约取「### 去重与跟进判断」到下一个三级标题之间的内容；
// 自由格式报告没有该节时回退整篇正文，由关键词按行提取行动建议。
func followupSection(markdown string) string {
	const heading = "### 去重与跟进判断"
	if start := strings.Index(markdown, heading); start >= 0 {
		rest := markdown[start+len(heading):]
		if idx := strings.Index(rest, "### "); idx >= 0 {
			rest = rest[:idx]
		}
		return strings.TrimSpace(rest)
	}
	return strings.TrimSpace(markdown)
}

// findFollowupLine 按关键词优先级找第一行行动信号，去掉列表符号。
func findFollowupLine(lines []string, keywords ...string) string {
	for _, kw := range keywords {
		for _, line := range lines {
			if strings.Contains(line, kw) {
				return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
			}
		}
	}
	return ""
}

func truncateActionText(text string) string {
	runes := []rune(text)
	if len(runes) > 300 {
		return string(runes[:300]) + "…"
	}
	return text
}

const pendingActionExpiry = 7 * 24 * time.Hour

func buildPendingActionID(eid, taskID int64, runID string) string {
	sum := sha256.Sum256([]byte(runID))
	return "pa-" + hex.EncodeToString(sum[:16])
}

// persistResearchPendingAction 提取并落库单条待确认建议；失败只记日志，不影响研究主流程。
func persistResearchPendingAction(ctx context.Context, eid int64, task *model.ResearchTaskRecord, runID, reportID, markdown, runStatus string) error {
	action := extractResearchPendingAction(markdown, runStatus)
	if action == nil {
		return nil
	}
	now := time.Now().UTC()
	record := &model.ResearchPendingActionRecord{
		ActionID:   buildPendingActionID(eid, task.ID, runID),
		TaskID:     task.ID,
		RunID:      runID,
		ReportID:   reportID,
		Eid:        eid,
		UserID:     task.UserID,
		Category:   action.Category,
		Text:       model.LongText(action.Text),
		Confidence: action.Confidence,
		Status:     "pending",
		ExpiresAt:  now.Add(pendingActionExpiry).UnixMilli(),
	}
	if err := model.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "action_id"}},
		DoNothing: true,
	}).Create(record).Error; err != nil {
		logger.Warnf(ctx, "【研究建议】待确认建议落库失败 task_id=%s run_id=%s: %v", task.TaskID, runID, err)
		return err
	}
	return nil
}

// ListPendingResearchActions 取当前用户未确认建议；顺带把过期项归档（7 天）。
func ListPendingResearchActions(ctx context.Context, eid, userID int64) ([]model.ResearchPendingActionRecord, error) {
	db := model.DB.WithContext(ctx)
	now := time.Now().UTC().UnixMilli()
	if err := db.Model(&model.ResearchPendingActionRecord{}).
		Where("status = ? AND expires_at < ?", "pending", now).
		Update("status", "archived").Error; err != nil {
		return nil, err
	}
	var items []model.ResearchPendingActionRecord
	if err := db.Where("eid = ? AND user_id = ? AND status = ?", eid, userID, "pending").
		Order("created_time DESC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func setResearchPendingActionStatus(ctx context.Context, eid, userID int64, actionID, status string) error {
	result := model.DB.WithContext(ctx).Model(&model.ResearchPendingActionRecord{}).
		Where("action_id = ? AND eid = ? AND user_id = ? AND status = ?", actionID, eid, userID, "pending").
		Update("status", status)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrResearchPendingActionNotFound
	}
	return nil
}

func ConfirmResearchPendingAction(ctx context.Context, eid, userID int64, actionID string) error {
	return setResearchPendingActionStatus(ctx, eid, userID, actionID, "confirmed")
}

func IgnoreResearchPendingAction(ctx context.Context, eid, userID int64, actionID string) error {
	return setResearchPendingActionStatus(ctx, eid, userID, actionID, "ignored")
}
