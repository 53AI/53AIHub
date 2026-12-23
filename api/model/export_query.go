package model

import "math"

// 导出分批大小：全量拉取时每批的行数，兼顾查询效率与内存占用。
const ExportBatchSize = 500

// ExportMessageFilter 问答数据导出的筛选条件（数值化后的契约，时间单位毫秒）。
// 字段语义与前端 Record 页保持一致；0 / 空表示不限。
type ExportMessageFilter struct {
	Keyword        string
	UserID         int64
	ThinkingMode   int
	ResponseStatus int
	KnowledgeTypes []int
	Sources        []string
	StartDate      int64
	EndDate        int64
}

// GetMessagesForExport 用 (created_time, id) 复合游标分批拉取问答数据。
// 现有 GetMessagesList 只按 created_time 单字段排序，同一毫秒的多条会重复/漏行；
// 这里用复合游标做 keyset 分页，保证全量导出不重不漏。
// beforeTime/beforeID 传 math.MaxInt64 表示从最新一条开始。
func GetMessagesForExport(eid, agentID int64, f ExportMessageFilter, beforeTime, beforeID int64, limit int) ([]*Message, error) {
	q := DB.Model(&Message{}).Where("eid = ?", eid)
	if agentID > 0 {
		q = q.Where("agent_id = ?", agentID)
	}
	if f.Keyword != "" {
		q = q.Where("message LIKE ?", "%"+f.Keyword+"%")
	}
	if f.UserID > 0 {
		q = q.Where("user_id = ?", f.UserID)
	}
	if f.ThinkingMode > 0 {
		q = q.Where("thinking_mode = ?", f.ThinkingMode)
	}
	if f.ResponseStatus > 0 {
		q = q.Where("response_status = ?", f.ResponseStatus)
	}
	if len(f.KnowledgeTypes) > 0 {
		q = q.Where("knowledge_type IN ?", f.KnowledgeTypes)
	}
	if len(f.Sources) > 0 {
		q = q.Where("request_source IN ?", f.Sources)
	}
	if f.StartDate > 0 {
		q = q.Where("created_time >= ?", f.StartDate)
	}
	if f.EndDate > 0 {
		q = q.Where("created_time <= ?", f.EndDate)
	}
	// keyset 游标：严格小于上一批的 (created_time, id)。
	// 行值比较比 (a < x OR a = x AND b < y) 对优化器更友好；
	// 若 messages 表建了 (eid, created_time, id) 复合索引则可走范围扫描（该索引需 migration，本次未加）。
	if beforeID != math.MaxInt64 {
		q = q.Where("(created_time, id) < (?, ?)", beforeTime, beforeID)
	}
	if limit <= 0 {
		limit = ExportBatchSize
	}
	// 只取导出实际使用的列，避免大表宽行（content / embedding 等）无谓传输。
	// 返回对象仅下列字段有效，调用方不要依赖其他字段。
	q = q.Select("id, user_id, message, answer, model_name, response_status, thinking_mode, knowledge_type, request_source, visitor_id, original_question, created_time, updated_time")
	var messages []*Message
	err := q.Order("created_time DESC").Order("id DESC").Limit(limit).Find(&messages).Error
	return messages, err
}

// GetMessagesByIDsForExport 按 id 批量补全反馈导出所需的问题/回答/模型名，避免拉整行宽字段。
// 返回对象仅 id / original_question / message / answer / model_name 有效。
func GetMessagesByIDsForExport(eid int64, ids []int64) ([]*Message, error) {
	if len(ids) == 0 {
		return []*Message{}, nil
	}
	var msgs []*Message
	err := DB.Model(&Message{}).
		Where("eid = ? AND id IN ?", eid, ids).
		Select("id, original_question, message, answer, model_name").
		Find(&msgs).Error
	return msgs, err
}

// InitialExportCursor 返回 keyset 分页的初始游标（从最新开始）。
func InitialExportCursor() (int64, int64) {
	return math.MaxInt64, math.MaxInt64
}

// GetFeedbacksForExport 用 id 游标分批拉取反馈数据。
// 过滤条件与 model.GetFeedbackList 保持一致（含 endTime 的按秒归一化），
// 确保「页面筛选出的条数」与「导出条数」一致；id DESC 天然支持 keyset。
func GetFeedbacksForExport(eid, agentID int64, startTime, endTime int64, question, feedbackType, reason string, userID, beforeID int64, limit int) ([]*Feedback, error) {
	q := DB.Model(&Feedback{}).Where("eid = ?", eid)
	if agentID > 0 {
		q = q.Where("agent_id = ?", agentID)
	}
	if startTime > 0 {
		q = q.Where("created_time >= ?", startTime)
	}
	if endTime > 0 {
		// 与 GetFeedbackList 相同的归一化，避免导出与列表结果不一致。
		endTime = ((endTime/86400)*86400 + 86399)
		q = q.Where("created_time <= ?", endTime)
	}
	if question != "" {
		q = q.Where("question LIKE ?", "%"+question+"%")
	}
	if feedbackType != "" {
		q = q.Where("feedback_type = ?", feedbackType)
	}
	if reason != "" {
		q = q.Where("reason LIKE ?", "%"+reason+"%")
	}
	if userID > 0 {
		q = q.Where("user_id = ?", userID)
	}
	if beforeID != math.MaxInt64 {
		q = q.Where("id < ?", beforeID)
	}
	if limit <= 0 {
		limit = ExportBatchSize
	}
	// 只取导出实际使用的列，避免大表宽行无谓传输。
	// 返回对象仅下列字段有效，调用方不要依赖其他字段。
	q = q.Select("id, user_id, message_id, feedback_type, question, reason, description, created_time, updated_time")
	var feedbacks []*Feedback
	err := q.Order("id DESC").Limit(limit).Find(&feedbacks).Error
	return feedbacks, err
}
