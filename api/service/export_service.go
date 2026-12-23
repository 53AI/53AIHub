package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/storage"
	"github.com/53AI/53AIHub/model"
	"github.com/xuri/excelize/v2"
)

// ExportFilters 异步导出任务的筛选条件（数值化契约，存入 ExportTask.Filters）。
// 时间统一为毫秒；0 / 空表示不限。controller 负责把对外的 HashID 解码成数值后再落库。
type ExportFilters struct {
	Keyword        string `json:"keyword"`
	UserID         int64  `json:"user_id"`
	ThinkingMode   int    `json:"thinking_mode"`
	ResponseStatus int    `json:"response_status"`
	KnowledgeType  string `json:"knowledge_type"` // csv，如 "3,4,7"
	Source         string `json:"source"`         // csv
	StartDate      int64  `json:"start_date"`
	EndDate        int64  `json:"end_date"`
	// feedback 专属
	FeedbackType string `json:"feedback_type"`
	Reason       string `json:"reason"`
}

var exportLocation = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("UTC+8", 8*60*60)
	}
	return loc
}()

// exportFileName 生成按建议命名的文件名：问答数据_YYYYMMDD_HHmmss.xlsx / 反馈数据_YYYYMMDD_HHmmss.xlsx。
func exportFileName(taskType string) string {
	prefix := "问答数据"
	if taskType == model.ExportTypeFeedback {
		prefix = "反馈数据"
	}
	return prefix + "_" + time.Now().In(exportLocation).Format("20060102_150405") + ".xlsx"
}

// GenerateExport 拉取筛选后的全量数据并生成 xlsx，上传到统一存储，返回 (fileKey, fileName, 行数)。
// 写 Excel 用 StreamWriter 流式写入，落临时文件后用 SaveFromReader 流式上传，避免整包进内存。
// ctx 取消（优雅关闭）时在分批边界尽快返回，避免关闭期间继续跑完整份导出。
func GenerateExport(ctx context.Context, task *model.ExportTask) (fileKey, fileName string, rowCount int64, err error) {
	checkCtx := func() error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	if err := checkCtx(); err != nil {
		return "", "", 0, err
	}

	var filters ExportFilters
	if err := json.Unmarshal([]byte(task.Filters), &filters); err != nil {
		return "", "", 0, fmt.Errorf("解析导出筛选条件失败: %w", err)
	}

	f := excelize.NewFile()
	defer f.Close()
	sheet := "Sheet1"
	sw, err := f.NewStreamWriter(sheet)
	if err != nil {
		return "", "", 0, fmt.Errorf("创建 Excel 流失败: %w", err)
	}

	if task.Type == model.ExportTypeFeedback {
		rowCount, err = writeFeedbackSheet(ctx, sw, task.EID, task.AgentID, filters)
	} else {
		rowCount, err = writeMessageSheet(ctx, sw, task.EID, task.AgentID, filters)
	}
	if err != nil {
		return "", "", 0, err
	}
	if err := sw.Flush(); err != nil {
		return "", "", 0, fmt.Errorf("刷新 Excel 数据失败: %w", err)
	}
	setExportColumnWidths(f)

	tmp, err := os.CreateTemp("", "export-*.xlsx")
	if err != nil {
		return "", "", 0, fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := f.Write(tmp); err != nil {
		tmp.Close()
		return "", "", 0, fmt.Errorf("写入 Excel 文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", "", 0, fmt.Errorf("关闭临时文件失败: %w", err)
	}

	src, err := os.Open(tmpPath)
	if err != nil {
		return "", "", 0, fmt.Errorf("读取临时文件失败: %w", err)
	}
	defer src.Close()

	fileName = exportFileName(task.Type)
	dateDir := time.Now().In(exportLocation).Format("20060102")
	storageKey := filepath.Join(dateDir, fmt.Sprintf("%d_%s", task.ID, fileName))
	if err := storage.StorageInstance.SaveFromReader(src, storageKey); err != nil {
		return "", "", 0, fmt.Errorf("上传导出文件失败: %w", err)
	}
	return storageKey, fileName, rowCount, nil
}

func setExportColumnWidths(f *excelize.File) {
	widths := []float64{48, 60, 14, 14, 24, 24, 20}
	for i, w := range widths {
		col, _ := excelize.ColumnNumberToName(i + 1)
		f.SetColWidth("Sheet1", col, col, w)
	}
}

// writeMessageSheet 写问答数据页，返回数据行数（不含表头）。
func writeMessageSheet(ctx context.Context, sw *excelize.StreamWriter, eid, agentID int64, filters ExportFilters) (int64, error) {
	headers := []interface{}{"问题", "回答", "提问人", "回答状态", "知识范围", "调用模型", "提问时间"}
	if err := sw.SetRow("A1", headers); err != nil {
		return 0, err
	}

	msgFilter := model.ExportMessageFilter{
		Keyword:        filters.Keyword,
		UserID:         filters.UserID,
		ThinkingMode:   filters.ThinkingMode,
		ResponseStatus: filters.ResponseStatus,
		Sources:        splitCSV(filters.Source),
		StartDate:      filters.StartDate,
		EndDate:        filters.EndDate,
	}
	msgFilter.KnowledgeTypes = parseIntCSV(filters.KnowledgeType)

	userNames := map[int64]string{}
	var row int64 = 1
	beforeTime, beforeID := model.InitialExportCursor()
	for {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		default:
		}
		msgs, err := model.GetMessagesForExport(eid, agentID, msgFilter, beforeTime, beforeID, model.ExportBatchSize)
		if err != nil {
			return 0, fmt.Errorf("查询问答数据失败: %w", err)
		}
		if len(msgs) == 0 {
			break
		}
		loadExportUserNames(eid, msgs, userNames)

		for _, m := range msgs {
			row++
			cells := []interface{}{
				parseOriginalQuestion(m.OriginalQuestion, m.Message),
				m.Answer,
				messageAskerName(m, userNames),
				responseStatusText(m.ResponseStatus),
				knowledgeTypeText(m.KnowledgeType),
				m.ModelName,
				formatExportTime(m.UpdatedTime),
			}
			cell, _ := excelize.CoordinatesToCellName(1, int(row))
			if err := sw.SetRow(cell, cells); err != nil {
				return 0, err
			}
		}
		last := msgs[len(msgs)-1]
		beforeTime, beforeID = last.CreatedTime, last.ID
		if len(msgs) < model.ExportBatchSize {
			break
		}
	}
	return row - 1, nil
}

// writeFeedbackSheet 写反馈数据页，返回数据行数（不含表头）。
func writeFeedbackSheet(ctx context.Context, sw *excelize.StreamWriter, eid, agentID int64, filters ExportFilters) (int64, error) {
	headers := []interface{}{"问题", "回答", "反馈类型", "反馈原因", "描述", "调用模型", "提问人", "时间"}
	if err := sw.SetRow("A1", headers); err != nil {
		return 0, err
	}

	beforeID := int64(math.MaxInt64)
	var row int64 = 1
	for {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		default:
		}
		list, err := model.GetFeedbacksForExport(eid, agentID, filters.StartDate, filters.EndDate, filters.Keyword, filters.FeedbackType, filters.Reason, filters.UserID, beforeID, model.ExportBatchSize)
		if err != nil {
			return 0, fmt.Errorf("查询反馈数据失败: %w", err)
		}
		if len(list) == 0 {
			break
		}
		// 批量补全 user / message。
		userIDs := make([]int64, 0, len(list))
		messageIDs := make([]int64, 0, len(list))
		for _, fb := range list {
			if fb.UserID > 0 {
				userIDs = append(userIDs, fb.UserID)
			}
			if fb.MessageID > 0 {
				messageIDs = append(messageIDs, fb.MessageID)
			}
		}
		userMap := map[int64]string{}
		if len(userIDs) > 0 {
			if users, err := model.GetUsersByIDsAndEid(eid, userIDs); err == nil {
				for _, u := range users {
					userMap[u.UserID] = u.Nickname
				}
			}
		}
		msgMap := map[int64]*model.Message{}
		if msgs, err := model.GetMessagesByIDsForExport(eid, messageIDs); err == nil {
			for _, m := range msgs {
				msgMap[m.ID] = m
			}
		}

		for _, fb := range list {
			row++
			question := fb.Question
			answer := ""
			modelName := ""
			if m, ok := msgMap[fb.MessageID]; ok {
				if q := parseOriginalQuestion(m.OriginalQuestion, m.Message); q != "" {
					question = q
				}
				answer = m.Answer
				modelName = m.ModelName
			}
			nickname := userMap[fb.UserID]
			if nickname == "" {
				nickname = "游客"
			}
			cells := []interface{}{
				question,
				answer,
				feedbackTypeText(fb.FeedbackType),
				fb.Reason,
				fb.Description,
				modelName,
				nickname,
				formatExportTime(fb.UpdatedTime),
			}
			cell, _ := excelize.CoordinatesToCellName(1, int(row))
			if err := sw.SetRow(cell, cells); err != nil {
				return 0, err
			}
		}
		beforeID = list[len(list)-1].ID
		if len(list) < model.ExportBatchSize {
			break
		}
	}
	return row - 1, nil
}

// loadExportUserNames 批量补全本批消息的内部用户昵称。
func loadExportUserNames(eid int64, msgs []*model.Message, out map[int64]string) {
	ids := make([]int64, 0, len(msgs))
	seen := map[int64]bool{}
	for _, m := range msgs {
		if m.UserID > 0 && !seen[m.UserID] {
			if _, ok := out[m.UserID]; !ok {
				seen[m.UserID] = true
				ids = append(ids, m.UserID)
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	users, err := model.GetUsersByIDsAndEid(eid, ids)
	if err != nil {
		return
	}
	for _, u := range users {
		out[u.UserID] = u.Nickname
	}
}

// messageAskerName 与前端 resolveRecordAskerName 对齐：内部用户用昵称，API 访客用 visitor_id 兜底。
func messageAskerName(m *model.Message, userNames map[int64]string) string {
	if m.UserID > 0 {
		if name := userNames[m.UserID]; name != "" {
			return name
		}
	}
	visitor := m.VisitorID
	isAPI := m.RequestSource == "api"
	if visitor != "" && (isAPI || len(visitor) >= 4 && visitor[:4] == "api_") {
		return "API用户（" + visitor + "）"
	}
	if isAPI {
		return "API用户"
	}
	return "游客"
}

// parseOriginalQuestion 复刻前端 transform.ts 的解析：JSON 数组取 type=text 的 content，失败回退 message。
func parseOriginalQuestion(original, message string) string {
	q := original
	var parsed []struct {
		Type    string `json:"type"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(q), &parsed); err == nil {
		for _, p := range parsed {
			if p.Type == "text" {
				return p.Content
			}
		}
		return q
	}
	if q == "" {
		return message
	}
	return q
}

func responseStatusText(status int) string {
	switch status {
	case model.ResponseStatusNormal:
		return "正常"
	case model.ResponseStatusReject:
		return "拒答"
	default:
		return ""
	}
}

func knowledgeTypeText(t int) string {
	switch t {
	case model.KnowledgeTypeDatabase:
		return "知识文档"
	case model.KnowledgeTypeWeb:
		return "联网搜索"
	case model.KnowledgeTypeSpecificKB, model.KnowledgeTypeSingleFile, model.KnowledgeTypeSpecificWiki:
		return "指定内容"
	case model.KnowledgeTypeKBDynamic:
		return "知识文档+Wiki"
	case model.KnowledgeTypeAllWiki:
		// 与前端 search-record 知识范围列（module.dynamic_knowledge）保持一致：显示为 Wiki。
		return "Wiki"
	case model.KnowledgeTypeKBGraph:
		return "知识文档+知识图谱"
	case model.KnowledgeTypeKBDynamicGraph:
		return "知识文档+Wiki+知识图谱"
	case model.KnowledgeTypeOther:
		return "其他组合"
	default:
		return ""
	}
}

func feedbackTypeText(t string) string {
	switch t {
	case model.FeedbackTypeSatisfied:
		return "满意"
	case model.FeedbackTypeUnsatisfied:
		return "不满意"
	default:
		return t
	}
}

func formatExportTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).In(exportLocation).Format("2006-01-02 15:04")
}

func splitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func parseIntCSV(s string) []int {
	var out []int
	for _, v := range splitCSV(s) {
		if n, err := strconv.Atoi(v); err == nil {
			out = append(out, n)
		}
	}
	return out
}
