import { message } from 'antd'
import { useCallback, useEffect, useRef, useState } from 'react'
import exportApi, {
  type CreateExportTaskParams,
  type ExportTask,
} from '@/api/modules/export'
import { t } from '@/locales'

/** 轮询指数退避：起始 1s，每次 ×1.3，封顶 10s —— 短任务快速感知，长任务减少请求 */
const POLL_INITIAL_INTERVAL = 1000
const POLL_MAX_INTERVAL = 10000
const POLL_BACKOFF_FACTOR = 1.3
/** 总轮询时长上限 5 分钟，避免无限轮询 */
const MAX_POLL_DURATION = 5 * 60 * 1000

function nextPollDelay(attempt: number): number {
  return Math.min(POLL_INITIAL_INTERVAL * POLL_BACKOFF_FACTOR ** attempt, POLL_MAX_INTERVAL)
}

/** 触发浏览器下载 Blob */
function downloadBlob(blob: Blob, filename?: string) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename || 'export.xlsx'
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  URL.revokeObjectURL(url)
}

/** 下载接口在 responseType=blob 下可能返回 Blob 本身或 axios response，统一取 Blob */
function resolveBlob(res: unknown): Blob {
  if (res instanceof Blob) return res
  const data = (res as { data?: unknown })?.data ?? res
  return data instanceof Blob ? data : new Blob([data as BlobPart])
}

/**
 * 异步导出任务 hook：创建任务 → 轮询状态 → 成功后自动下载。
 * 两个页面（问答记录 / 反馈）共用，屏蔽轮询细节。
 */
export function useExportTask() {
  const [exporting, setExporting] = useState(false)
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const disposedRef = useRef(false)
  // 并发锁用 ref：state 在同一 tick 内不会更新，连续调用会都读到 false
  const exportingRef = useRef(false)

  const setBusy = useCallback((busy: boolean) => {
    // ref 总是更新，保证并发语义正确；卸载后不再 setState（F1/F3）。
    exportingRef.current = busy
    if (!disposedRef.current) setExporting(busy)
  }, [])

  const clearTimer = useCallback(() => {
    if (timerRef.current) {
      clearTimeout(timerRef.current)
      timerRef.current = null
    }
  }, [])

  useEffect(() => {
    disposedRef.current = false
    return () => {
      disposedRef.current = true
      clearTimer()
    }
  }, [clearTimer])

  const pollTask = useCallback(
    async (taskId: string, startedAt = Date.now(), attempt = 0) => {
      if (disposedRef.current) {
        setBusy(false)
        return
      }
      if (Date.now() - startedAt >= MAX_POLL_DURATION) {
        setBusy(false)
        message.error(t('search-export.failed'))
        return
      }
      try {
        const task: ExportTask = await exportApi.getTask(taskId)
        if (disposedRef.current) {
          setBusy(false)
          return
        }

        if (task.status === 'success') {
          // 下载完成后再释放锁，避免下载期间重复触发创建第二个任务
          try {
            const blob = await exportApi.downloadTask(task.id)
            if (disposedRef.current) {
              setBusy(false)
              return
            }
            downloadBlob(resolveBlob(blob), task.file_name)
            message.success(t('search-export.success'))
          } finally {
            // setBusy 内部已判断 disposed，卸载后不会 setState（F1）
            setBusy(false)
          }
          return
        }
        if (task.status === 'failed') {
          setBusy(false)
          message.error(`${t('search-export.failed')}${task.error_msg ? `: ${task.error_msg}` : ''}`)
          return
        }
        // pending / processing：按指数退避间隔继续轮询
        timerRef.current = setTimeout(
          () => pollTask(taskId, startedAt, attempt + 1),
          nextPollDelay(attempt),
        )
      } catch {
        // api 层各方法均已 .catch(handleError)，下载失败也会提示（F2）
        setBusy(false)
      }
    },
    [setBusy],
  )

  const startExport = useCallback(
    async (params: CreateExportTaskParams) => {
      if (exportingRef.current) return
      clearTimer()
      setBusy(true)
      try {
        const task = await exportApi.createTask(params)
        if (disposedRef.current) {
          setBusy(false)
          return
        }
        message.success(t('search-export.queued'))
        timerRef.current = setTimeout(() => pollTask(task.id, Date.now(), 0), nextPollDelay(0))
      } catch {
        setBusy(false)
        // api 层 handleError 已提示过错误
      }
    },
    [setBusy, clearTimer, pollTask],
  )

  return { exporting, startExport }
}

export default useExportTask
