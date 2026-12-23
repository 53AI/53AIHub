package service

import (
	"context"
	"sync"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/storage"
	"github.com/53AI/53AIHub/model"
	"github.com/google/uuid"
)

const (
	exportPollInterval   = 3 * time.Second  // 扫描待处理任务的间隔
	exportHeartbeatEvery = 3 * time.Minute  // 长任务心跳间隔（须 < ExportStuckTimeout）
	exportCleanupEvery   = time.Hour        // 过期文件清理间隔
	exportStopWait       = 30 * time.Second // 优雅关闭等待当前任务的最长时间

	// exportTaskTimeout 单任务处理硬超时。
	// 到点后掐断心跳（updated_time 停止刷新）并强制写失败态，避免「心跳续命 → Recover 永不复位
	// → 串行 worker 卡死 → 后续任务全部 pending」的死锁。
	exportTaskTimeout = 30 * time.Minute

	// maxConcurrentExportTasks 同时处理的任务数上限。
	// 并发领取后单任务卡住不再拖垮整条队列；上限防止大导出把 DB/内存打满。
	maxConcurrentExportTasks = 3
)

// StartExportWorker 启动导出任务后台 worker，返回停止函数供优雅关闭调用。
// 不依赖 Redis/RAG，仅依赖 DB；启动时先复活孤儿任务。
// 领取与主循环串行（ClaimExportTask 本身 CAS 安全），处理并发派发到固定大小的 worker 池。
func StartExportWorker() func() {
	instanceID := uuid.NewString()
	ctx, cancel := context.WithCancel(context.Background())

	var wg sync.WaitGroup
	sem := make(chan struct{}, maxConcurrentExportTasks) // 并发槽位

	// startTime 必须在领取任何任务之前取，保证启动恢复只针对旧实例遗留。
	startTime := time.Now().UTC()

	wg.Add(1)
	go func() {
		defer wg.Done()
		// 恢复逻辑集中在主循环这个 goroutine 里，统一管理，两个时机：
		// 1) 启动即恢复（RAG Phase 1a 语义）：复位启动前遗留的 processing，重启即自愈，无需等 ExportStuckTimeout；
		// 2) 周期兜底（下方 poll 内）：按绝对超时回收运行中途崩溃的实例遗留。
		if n, err := model.RecoverExportTasksBefore(startTime); err != nil {
			logger.SysErrorf("导出 worker 启动恢复 processing 任务失败: %v", err)
		} else if n > 0 {
			logger.SysLogf("导出 worker 启动恢复 processing 任务: %d", n)
		}
		logger.SysLogf("【导出worker】导出任务 worker 启动：完成（实例 %s，并发上限 %d）", instanceID, maxConcurrentExportTasks)

		poll := time.NewTicker(exportPollInterval)
		cleanup := time.NewTicker(exportCleanupEvery)
		defer poll.Stop()
		defer cleanup.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-cleanup.C:
				cleanupExpiredExports()
			case <-poll.C:
				if _, err := model.RecoverStuckExportTasks(model.ExportStuckTimeout); err != nil {
					logger.SysErrorf("导出 worker 复活孤儿任务失败: %v", err)
				}
				// 连续领取直到拿不到任务；每个任务交给独立 goroutine 处理，主循环不被卡住。
				for {
					select {
					case <-ctx.Done():
						return
					default:
					}
					// 先占并发槽位（无空位时阻塞等待，直到有任务结束或收到停止信号）
					select {
					case sem <- struct{}{}:
					case <-ctx.Done():
						return
					}

					task, ok, err := model.ClaimExportTask(instanceID)
					if err != nil {
						<-sem
						logger.SysErrorf("导出 worker 领取任务失败: %v", err)
						break
					}
					if !ok {
						<-sem
						break
					}
					wg.Add(1)
					go func(t *model.ExportTask) {
						defer wg.Done()
						defer func() { <-sem }() // 释放并发槽位
						processExportTask(ctx, t)
					}(task)
				}
			}
		}
	}()

	stop := func() {
		cancel()
		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(exportStopWait):
			logger.SysErrorf("导出 worker 停止超时，仍有任务在处理")
		}
		// 兜底：把本实例残留 processing 重置为 pending，重启后由任意实例接手。
		// 清空 owner_instance，使本实例残留的终态写入因 owner 守卫失配而被拒绝，
		// 避免旧 worker 覆盖新实例结果（优雅关闭超时后的滚动重启竞态）。
		if err := model.ResetInstanceExportTasks(instanceID); err != nil {
			logger.SysErrorf("导出 worker 重置本实例任务失败: %v", err)
		}
	}
	return stop
}

// processExportTask 处理单个任务：带心跳防止被孤儿回收，完成后回写成功/失败。
// 所有终态写入都带 owner 守卫：任务若被 Recover/Reset 接管，写入会失配返回 false，
// 旧实例不会覆盖新实例的结果。
// 单任务硬超时（exportTaskTimeout）：到点掐断心跳并强制写失败，杜绝心跳续命死锁。
func processExportTask(parentCtx context.Context, task *model.ExportTask) {
	taskCtx, taskCancel := context.WithTimeout(parentCtx, exportTaskTimeout)
	done := make(chan struct{}) // 正常路径结束时关闭，通知超时守护退出

	var hbWg sync.WaitGroup
	hbWg.Add(1)
	// 心跳 goroutine：随 taskCtx 结束（含超时/父取消）而停止刷新 updated_time。
	// 一旦停止刷新，超过 ExportStuckTimeout 后该任务会被 Recover 复位，成为兜底第二道防线。
	go func() {
		defer hbWg.Done()
		ticker := time.NewTicker(exportHeartbeatEvery)
		defer ticker.Stop()
		for {
			select {
			case <-taskCtx.Done():
				return
			case <-ticker.C:
				if err := model.TouchExportTask(task.ID, task.OwnerInstance); err != nil {
					logger.SysErrorf("导出任务心跳失败 id=%d: %v", task.ID, err)
				}
			}
		}
	}()

	// 超时守护：taskCtx 因超时结束时，立即强制写失败态、解除 owner。
	// 这样即便 GenerateExport 卡在单个批次内部、ctx 在边界检查来不及生效，
	// 任务也不会靠心跳无限续命而永久占据 processing。
	// 终态写入带 owner+status 守卫，与正常完成路径天然互斥（先写者生效，后者失配不覆盖）。
	go func() {
		select {
		case <-taskCtx.Done():
			// 父 ctx 取消（优雅关闭）不在此写失败——那条路径由 ResetInstanceExportTasks 统一处理。
			// 只有真正的单任务超时才强制失败。
			if taskCtx.Err() == context.DeadlineExceeded {
				if ok, e := model.MarkExportTaskFailed(task.ID, task.OwnerInstance, model.ExportErrorGeneric); e != nil {
					logger.SysErrorf("导出任务超时回写失败出错 id=%d: %v", task.ID, e)
				} else if !ok {
					logger.SysLogf("导出任务 id=%d 超时但已被接管，跳过回写", task.ID)
				} else {
					logger.SysLogf("导出任务 id=%d 处理超时，已强制标记失败", task.ID)
				}
			}
		case <-done:
		}
	}()

	// 注意 defer 顺序（LIFO）：先关 done 停守护，再 cancel 停心跳，最后等心跳退出。
	// 不能只 defer taskCancel 再 defer hbWg.Wait，否则心跳等 cancel、cancel 等 wait 会死锁。
	defer func() {
		close(done)
		taskCancel()
		hbWg.Wait()
	}()

	fileKey, fileName, rowCount, err := GenerateExport(taskCtx, task)
	if err != nil {
		logger.SysErrorf("导出任务失败 id=%d: %v", task.ID, err)
		// 对外只写通用文案，原始错误仅进日志，避免临时路径 / bucket 泄露。
		// 若超时守护已抢先判失败，这里因 owner 守卫失配不会覆盖。
		if ok, e := model.MarkExportTaskFailed(task.ID, task.OwnerInstance, model.ExportErrorGeneric); e != nil {
			logger.SysErrorf("导出任务回写失败状态出错 id=%d: %v", task.ID, e)
		} else if !ok {
			logger.SysLogf("导出任务 id=%d 已被其他实例接管，跳过失败回写", task.ID)
		}
		return
	}
	ok, err := model.MarkExportTaskSuccess(task.ID, task.OwnerInstance, fileKey, fileName, rowCount)
	if err != nil {
		logger.SysErrorf("导出任务回写成功状态出错 id=%d: %v", task.ID, err)
		return
	}
	if !ok {
		// 明确是任务已被 Recover/Reset/超时守护接管（RowsAffected=0，非 DB 错误）：
		// 刚上传的文件无人认领，主动删除避免 storage 孤儿。
		if e := storage.StorageInstance.Delete(fileKey); e != nil {
			logger.SysErrorf("删除失控导出文件失败 id=%d key=%s: %v", task.ID, fileKey, e)
		}
	}
}

// cleanupExpiredExports 清理过期的终态任务（只清 success/failed）及其文件。
func cleanupExpiredExports() {
	tasks, err := model.ListExpiredExportTasks(time.Now().Add(-model.ExportExpireDuration))
	if err != nil {
		logger.SysErrorf("列出过期导出任务失败: %v", err)
		return
	}
	for _, t := range tasks {
		// 先删记录再删文件：即便删文件失败，最多留下一个孤儿文件（下次无记录可清，但不会误删正在使用的文件）；
		// 若先删文件再删记录失败，则出现"success 但文件已不存在"的任务，用户下载直接 404，更糟。
		if err := model.DeleteExportTask(t.ID); err != nil {
			logger.SysErrorf("删除过期导出任务记录失败 id=%d: %v", t.ID, err)
			continue
		}
		if t.FileKey != "" {
			if err := storage.StorageInstance.Delete(t.FileKey); err != nil {
				logger.SysErrorf("删除过期导出文件失败 id=%d: %v", t.ID, err)
			}
		}
	}
}
