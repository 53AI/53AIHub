package service

import (
	"context"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
)

// 声音基准的**文件级**清理。
//
// ## 为什么不只是软删
//
// 基准记录和它的 mp3 切片是两处状态：DB 里一行，对象存储里一个文件。
// 只把 is_deleted 置 true 会让音频永久留在存储桶里 —— 实测确认过：
// 删除人员后文件数不变，而全仓库没有任何后台任务会回头清这些孤儿。
//
// ## 为什么分成「事务内标记 + 事务外删文件」
//
// 对象存储的 Delete 是网络 IO（几十到几百毫秒，还可能超时）。放进业务事务里
// 会让「删一个人员」这种轻操作被存储抖动拖住，甚至因为超时把整个事务回滚。
// 所以：事务内只做 DB 标记（快、可回滚），提交后再逐个删文件。
//
// 删文件失败**不影响** DB 结果：记录已经软删，用户视角这件事已成功；
// 残留的文件由 [PurgeDeletedSpeakerBaselineFiles] 兜底扫掉。

// speakerBaselinePurgeResult 一次清理拿到的待删文件 key（事务内收集，事务外消费）。
type speakerBaselinePurgeResult struct {
	storageKeys []string
}

// markSpeakerBaselinesDeleted 在**调用方的事务内**软删符合条件的基准，
// 并把待清理的切片 key 收集出来交给 [speakerBaselinePurgeResult.PurgeFiles]。
//
// [scope] 必填（Where 条件），避免误传空条件把整表清掉。
func markSpeakerBaselinesDeleted(tx *gorm.DB, scope *gorm.DB) (*speakerBaselinePurgeResult, error) {
	var rows []model.RecordingSpeakerBaseline
	if err := scope.Select("id, storage_key").Find(&rows).Error; err != nil {
		return nil, err
	}
	result := &speakerBaselinePurgeResult{}
	if len(rows) == 0 {
		return result, nil
	}
	ids := make([]int64, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].ID)
		// 只有「已完成」的 key 才指向真实文件；pending@ / retry@ / failed@ 是
		// 任务状态标记，Delete 它们只会白跑一次存储调用。
		if key := rows[i].StorageKey; model.IsSpeakerBaselineFinished(key) {
			result.storageKeys = append(result.storageKeys, key)
		}
	}
	if err := tx.Model(&model.RecordingSpeakerBaseline{}).
		Where("id IN ? AND is_deleted = ?", ids, false).
		Updates(map[string]interface{}{"is_deleted": true}).Error; err != nil {
		return nil, err
	}
	return result, nil
}

// PurgeFiles 删除事务内收集到的切片文件。
//
// 必须在事务**提交之后**调用：事务回滚了就不该删文件（记录还在）。
// 失败只记日志 —— 记录已软删，用户视角已完成，别把存储抖动升级成业务失败。
func (r *speakerBaselinePurgeResult) PurgeFiles(ctx context.Context) {
	if r == nil {
		return
	}
	for _, key := range r.storageKeys {
		if err := speakerBaselineDeleteFile(key); err != nil {
			logger.Warnf(ctx, "【基准片段】清理切片文件失败（留待兜底任务）: %s err=%v", key, err)
		}
	}
	r.storageKeys = nil
}

// PurgeDeletedSpeakerBaselineFiles 兜底清理：扫出「已软删但 storage_key 仍指向
// 成品」的行，删文件并把 key 置空。
//
// 为什么必须有这道兜底：
//   - 上面两条主动路径（删人员 / 删录音）之外还有历史遗漏；
//   - Delete 失败只记日志，没有重试就会永久残留；
//   - 任何异常退出（进程被杀）都可能留下「已软删 + 文件还在」的组合。
//
// 幂等：删完把 storage_key 清空，下次扫描不会重复处理同一行。
// 返回处理的条数。
func PurgeDeletedSpeakerBaselineFiles(ctx context.Context, batch int) (int, error) {
	if batch <= 0 {
		batch = 200
	}
	var rows []model.RecordingSpeakerBaseline
	if err := model.DB.WithContext(ctx).
		Select("id, storage_key").
		Where("is_deleted = ? AND storage_key <> ?", true, "").
		Order("id ASC").
		Limit(batch).
		Find(&rows).Error; err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}

	handled := 0
	for i := range rows {
		key := rows[i].StorageKey
		// 任务状态标记（pending@ / retry@ / failed@）不指向文件，直接清字段。
		if model.IsSpeakerBaselineFinished(key) {
			if err := speakerBaselineDeleteFile(key); err != nil {
				// 单个失败不阻塞整批：留给下一轮再试。
				logger.Warnf(ctx, "【基准片段】兜底清理切片失败: id=%d key=%s err=%v", rows[i].ID, key, err)
				continue
			}
		}
		if err := model.DB.WithContext(ctx).
			Model(&model.RecordingSpeakerBaseline{}).
			Where("id = ?", rows[i].ID).
			Update("storage_key", "").Error; err != nil {
			logger.Warnf(ctx, "【基准片段】兜底清理后清空 key 失败: id=%d err=%v", rows[i].ID, err)
			continue
		}
		handled++
	}
	return handled, nil
}

// purgeSpeakerBaselinesByFileIDs 软删这些录音下的所有基准并清文件（事务外执行）。
//
// 供「删除录音（含目录批量）」使用：基准是从那段录音里切出来的，录音没了
// 它的样本也就不存在了 —— 而且列表 / 播放都会因为拿不到来源录音而失败，
// 留着只会变成「听不了也删不掉」的僵尸条目。
func purgeSpeakerBaselinesByFileIDs(ctx context.Context, eid int64, fileIDs []int64) error {
	if len(fileIDs) == 0 {
		return nil
	}
	var result *speakerBaselinePurgeResult
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scope := tx.Model(&model.RecordingSpeakerBaseline{}).
			Where("eid = ? AND file_id IN ? AND is_deleted = ?", eid, fileIDs, false)
		r, mErr := markSpeakerBaselinesDeleted(tx, scope)
		result = r
		return mErr
	})
	if err != nil {
		return err
	}
	result.PurgeFiles(ctx)
	return nil
}

// StartSpeakerBaselinePurgeWorker 启动「已软删基准确认切片已删」的兜底清理。
//
// ## 为什么需要后台扫，而不是只在删除路径里删
//
// 主动路径（删人员 / 删录音）已经会清文件，但它们覆盖不到：
//   - 历史遗漏（这功能加上清理之前删掉的数据）；
//   - Delete 时对象存储抖动（只记了日志）；
//   - 进程被杀导致的「记录已软删、文件还在」。
//
// 不扫的话这些 mp3 会永久占存储，且没有任何入口能发现它们。
//
// 频率取 30 分钟：这是纯粹的存储回收，不影响用户体验，没必要更勤；
// 每轮 batch 200 条，避免一次扫太多把对象存储打满。
func StartSpeakerBaselinePurgeWorker(ctx context.Context) {
	const (
		interval     = 30 * time.Minute
		firstDelay   = 2 * time.Minute // 启动时错开，别和切片 Worker 抢
		batchPerTick = 200
	)
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(firstDelay):
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			handled, err := PurgeDeletedSpeakerBaselineFiles(ctx, batchPerTick)
			if err != nil {
				logger.SysErrorf("【基准片段】兜底清理失败：%v", err)
			} else if handled > 0 {
				logger.SysLogf("【基准片段】兜底清理完成：回收 %d 个切片文件", handled)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
