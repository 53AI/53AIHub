package model

import (
	"time"

	"gorm.io/gorm"
)

// ExportTask 异步导出任务：问答数据(data) / 反馈数据(feedback)。
// 创建后由后台 worker 领取、分批全量拉取数据、流式写 xlsx、上传统一存储，前端轮询状态后下载。
type ExportTask struct {
	ID            int64  `gorm:"column:id;primaryKey;autoIncrement"`
	EID           int64  `gorm:"column:eid;not null;index:idx_eid_user"`
	UserID        int64  `gorm:"column:user_id;not null;index:idx_eid_user"`
	AgentID       int64  `gorm:"column:agent_id;not null;index"`
	Type          string `gorm:"column:type;size:16;not null;index"`                     // data / feedback
	Status        string `gorm:"column:status;size:16;not null;default:'pending';index"` // pending/processing/success/failed
	OwnerInstance string `gorm:"column:owner_instance;size:128;not null;default:''"`
	Filters       string `gorm:"column:filters;type:text;not null"`            // JSON，逐字段契约见 controller/export.go
	FileKey       string `gorm:"column:file_key;size:512;not null;default:''"` // 统一存储的 file_key
	FileName      string `gorm:"column:file_name;size:256;not null;default:''"`
	RowCount      int64  `gorm:"column:row_count;not null;default:0"`
	// TEXT 列在 MySQL 中不能带 DEFAULT，默认空串由 Go 零值保证。
	ErrorMsg      string `gorm:"column:error_msg;type:text;not null"`
	BaseModel
}

// TableName 显式声明表名，避免依赖 GORM 默认复数化规则。
func (ExportTask) TableName() string { return "export_tasks" }

// 导出任务类型与状态
const (
	ExportTypeData     = "data"
	ExportTypeFeedback = "feedback"

	ExportStatusPending    = "pending"
	ExportStatusProcessing = "processing"
	ExportStatusSuccess    = "success"
	ExportStatusFailed     = "failed"

	// ExportErrorGeneric 写入任务详情对外展示的通用失败文案。
	// 原始错误（可能含临时路径 / OSS bucket）只写日志，不落库不外泄。
	ExportErrorGeneric = "导出失败，请稍后重试或联系管理员"

	// 孤儿回收阈值：processing 超过此时长未心跳（updated_time 未刷新）视为实例崩溃遗留，置回 pending。
	ExportStuckTimeout = 10 * time.Minute
	// 终态文件保留时长：超过此时长的 success/failed 任务连同文件清理。
	ExportExpireDuration = 24 * time.Hour
)

// CreateExportTask 创建导出任务。
func CreateExportTask(task *ExportTask) error {
	return DB.Create(task).Error
}

// GetExportTask 按主键读取。
func GetExportTask(id int64) (*ExportTask, error) {
	var task ExportTask
	if err := DB.First(&task, id).Error; err != nil {
		return nil, err
	}
	return &task, nil
}

// ListExportTasks 列出指定 eid/user 的导出任务（倒序，limit 上限防膨胀）。
func ListExportTasks(eid, userID int64, agentID int64, taskType string, limit int) ([]*ExportTask, error) {
	q := DB.Model(&ExportTask{}).Where("eid = ? AND user_id = ?", eid, userID)
	if agentID > 0 {
		q = q.Where("agent_id = ?", agentID)
	}
	if taskType != "" {
		q = q.Where("type = ?", taskType)
	}
	if limit <= 0 {
		limit = 20
	} else if limit > 50 {
		limit = 50
	}
	var tasks []*ExportTask
	err := q.Order("id DESC").Limit(limit).Find(&tasks).Error
	return tasks, err
}

// CountActiveExportTasks 统计当前用户在指定企业的活跃（pending/processing）任务数。
// 用于创建接口的 per-user 活跃上限，防止刷接口堆积任务与导出文件。
func CountActiveExportTasks(eid, userID int64) (int64, error) {
	var n int64
	err := DB.Model(&ExportTask{}).
		Where("eid = ? AND user_id = ? AND status IN ?", eid, userID, []string{ExportStatusPending, ExportStatusProcessing}).
		Count(&n).Error
	return n, err
}

// nowMillis 返回当前毫秒时间戳，与 BaseModel 的时间口径一致。
//
// 注意：BaseModel.BeforeUpdate 只有在"传结构体"更新时才会把它的赋值带进 SET 子句；
// 本文件用的都是 map 形式 Updates（为了只更新指定列），hook 的赋值不会生效。
// 因此凡是会改变任务状态/心跳的写操作都必须显式带上 updated_time，否则：
//   - ClaimExportTask 不刷时间 → 排队久的任务刚领取就被 RecoverStuckExportTasks 判为孤儿重置，反复重做；
//   - MarkExportTaskSuccess 不刷时间 → 24h 过期判断用的是旧时间，刚生成的文件会被立刻清理。
func nowMillis() int64 {
	return time.Now().UTC().UnixMilli()
}

// ClaimExportTask 领取一个待处理任务（CAS pending→processing 防并发重复）。
// 每个 worker 循环调用；ownerInstance 标识领取实例，便于孤儿回收与优雅关闭。
func ClaimExportTask(ownerInstance string) (*ExportTask, bool, error) {
	var (
		task    ExportTask
		claimed bool
	)
	err := DB.Transaction(func(tx *gorm.DB) error {
		var id int64
		if err := tx.Model(&ExportTask{}).
			Where("status = ?", ExportStatusPending).
			Order("id ASC").Limit(1).Pluck("id", &id).Error; err != nil {
			return err
		}
		if id == 0 {
			return nil
		}
		res := tx.Model(&ExportTask{}).
			Where("id = ? AND status = ?", id, ExportStatusPending).
			Updates(map[string]any{
				"status":         ExportStatusProcessing,
				"owner_instance": ownerInstance,
				"updated_time":   nowMillis(),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return nil
		}
		if err := tx.First(&task, id).Error; err != nil {
			return err
		}
		claimed = true
		return nil
	})
	if err != nil || !claimed {
		return nil, false, err
	}
	return &task, true, nil
}

// TouchExportTask 长任务心跳：仅当任务仍由本实例持有时刷新 updated_time，避免被孤儿回收误抢。
// owner 守卫确保被 Recover/Reset 接管后旧实例的心跳不会刷到别人的任务上。
func TouchExportTask(id int64, ownerInstance string) error {
	return DB.Model(&ExportTask{}).
		Where("id = ? AND status = ? AND owner_instance = ?", id, ExportStatusProcessing, ownerInstance).
		Update("updated_time", nowMillis()).Error
}

// MarkExportTaskSuccess 标记成功并写入产物信息。
// 仅当任务仍由 ownerInstance 持有且状态为 processing 时写入；返回是否写成功。
// 写失败（RowsAffected=0）说明任务已被 Recover/Reset 接管，调用方须删除刚上传的文件避免孤儿。
func MarkExportTaskSuccess(id int64, ownerInstance, fileKey, fileName string, rowCount int64) (bool, error) {
	res := DB.Model(&ExportTask{}).
		Where("id = ? AND status = ? AND owner_instance = ?", id, ExportStatusProcessing, ownerInstance).
		Updates(map[string]any{
			"status":         ExportStatusSuccess,
			"owner_instance": "",
			"file_key":       fileKey,
			"file_name":      fileName,
			"row_count":      rowCount,
			"error_msg":      "",
			"updated_time":   nowMillis(),
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// MarkExportTaskFailed 标记失败并写入错误原因（errMsg 由调用方传通用文案，不含敏感信息）。
// 同样带 owner 守卫；返回是否写成功。
func MarkExportTaskFailed(id int64, ownerInstance, errMsg string) (bool, error) {
	if len(errMsg) > 2000 {
		errMsg = errMsg[:2000]
	}
	res := DB.Model(&ExportTask{}).
		Where("id = ? AND status = ? AND owner_instance = ?", id, ExportStatusProcessing, ownerInstance).
		Updates(map[string]any{
			"status":         ExportStatusFailed,
			"owner_instance": "",
			"error_msg":      errMsg,
			"updated_time":   nowMillis(),
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// recoverProcessingBefore 把 updated_time 早于指定时刻的 processing 任务复位为 pending，
// 并清空 owner_instance，确保旧实例残留的终态写入因 owner 守卫失配而被拒绝。
// 两个恢复入口（运行时按超时、启动时按实例启动时刻）共用此实现，口径一致。
func recoverProcessingBefore(deadlineMillis int64) (int64, error) {
	res := DB.Model(&ExportTask{}).
		Where("status = ? AND updated_time < ?", ExportStatusProcessing, deadlineMillis).
		Updates(map[string]any{
			"status":         ExportStatusPending,
			"owner_instance": "",
			"updated_time":   nowMillis(),
		})
	return res.RowsAffected, res.Error
}

// RecoverStuckExportTasks 运行时兜底：回收超过 timeout 未心跳的 processing 任务（崩溃实例遗留）。
func RecoverStuckExportTasks(timeout time.Duration) (int64, error) {
	return recoverProcessingBefore(time.Now().UTC().Add(-timeout).UnixMilli())
}

// RecoverExportTasksBefore 启动即恢复：复位所有在本实例启动之前就处于 processing 的任务。
// 对齐 RAG 引擎 RecoverStuckJobs 的 Phase 1a（engineStartTime 语义）：
//   - 新实例启动瞬间不可能领取过任何任务，故 updated_time < startTime 的 processing 必为旧实例遗留，立即复活；
//   - 用 startTime 而非绝对超时，使"重启即可自愈"，不必再等 ExportStuckTimeout；
//   - export 无 Redis 队列，pending 任务每轮 poll 必被领取，故无需 RAG Phase 1b（孤儿 pending 重新入队）。
//
// 多副本说明：若两个实例几乎同时启动，后启动者可能复位先启动者刚领取的任务。
// 这是安全降级而非数据错乱——owner 守卫会让旧实例的心跳/终态写入全部失配（重复导出一次，
// 不会覆盖结果），任务回到 pending 由任一实例重新领取。RAG 靠 Redis 锁避免此竞态，
// export 不依赖 Redis，故以 owner 守卫作为最终安全网。
func RecoverExportTasksBefore(startTime time.Time) (int64, error) {
	return recoverProcessingBefore(startTime.UTC().UnixMilli())
}

// ResetInstanceExportTasks 优雅关闭时把本实例持有的 processing 任务重置为 pending，重启后可由任意实例接手。
// 同样清空 owner_instance，让本实例残留的终态写入失配。
func ResetInstanceExportTasks(ownerInstance string) error {
	return DB.Model(&ExportTask{}).
		Where("status = ? AND owner_instance = ?", ExportStatusProcessing, ownerInstance).
		Updates(map[string]any{
			"status":         ExportStatusPending,
			"owner_instance": "",
			"updated_time":   nowMillis(),
		}).Error
}

// ListExpiredExportTasks 列出已过期的终态任务（只含 success/failed，绝不碰执行中/恢复中的任务）。
func ListExpiredExportTasks(before time.Time) ([]*ExportTask, error) {
	var tasks []*ExportTask
	err := DB.Model(&ExportTask{}).
		Where("status IN ? AND updated_time < ?", []string{ExportStatusSuccess, ExportStatusFailed}, before.UnixMilli()).
		Find(&tasks).Error
	return tasks, err
}

// DeleteExportTask 删除任务记录（文件由上层按 file_key 清理）。
func DeleteExportTask(id int64) error {
	return DB.Delete(&ExportTask{}, id).Error
}
