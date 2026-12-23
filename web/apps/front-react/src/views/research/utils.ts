import { getSimpleDateFormatString } from '@km/shared-utils'
import type { ResearchTask } from '@/api/modules/research'
import { t } from '@/locales'

type RecordValue = Record<string, unknown>

const isRecord = (value: unknown): value is RecordValue =>
  typeof value === 'object' && value !== null && !Array.isArray(value)

export const parseResearchObject = (value: unknown): RecordValue => {
  if (isRecord(value)) return value
  if (typeof value !== 'string' || !value.trim()) return {}
  try {
    const parsed: unknown = JSON.parse(value)
    return isRecord(parsed) ? parsed : {}
  } catch {
    return {}
  }
}

export const parseResearchStringArray = (value: unknown): string[] => {
  if (Array.isArray(value)) {
    return value
      .filter((item): item is string => typeof item === 'string')
      .map((item) => item.trim())
      .filter(Boolean)
  }
  if (typeof value !== 'string' || !value.trim()) return []
  try {
    const parsed: unknown = JSON.parse(value)
    if (Array.isArray(parsed)) {
      return parsed
        .filter((item): item is string => typeof item === 'string')
        .map((item) => item.trim())
        .filter(Boolean)
    }
  } catch {
    // Treat non-JSON input as line-separated text.
  }
  return value
    .split(/\r?\n/)
    .map((item) => item.trim())
    .filter(Boolean)
}

export const splitResearchLines = (value: string): string[] =>
  value
    .split(/\r?\n/)
    .map((item) => item.trim())
    .filter(Boolean)

export const formatResearchTimestamp = (timestamp: number): string => {
  if (!Number.isFinite(timestamp) || timestamp <= 0) return '—'
  return getSimpleDateFormatString({ date: timestamp, format: 'YYYY-MM-DD hh:mm' })
}

export const formatResearchDateTimeInput = (value: string): string => {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  const pad = (part: number): string => String(part).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}

// once 任务要求执行时间严格晚于当前时刻（后端 schedule.go 用 !next.After(now) 拒绝过去时间）。
// datetime-local 只有分钟精度，用户选"当前分钟"时秒=0，会被判为过去，故在前端提前拦截并给清晰提示。
export const isResearchFutureDateTime = (value: string, now: number = Date.now()): boolean => {
  if (!value) return false
  const timestamp = new Date(value).getTime()
  return Number.isFinite(timestamp) && timestamp > now
}

export const getResearchScheduleConfig = (task: ResearchTask): RecordValue =>
  parseResearchObject(task.schedule_config)

export const getResearchLookbackHours = (
  task: Pick<ResearchTask, 'schedule_type' | 'time_window_config'>
): number => {
  const config = parseResearchObject(task.time_window_config)
  const value = Number(config.lookback_hours)
  const defaultHours = task.schedule_type === 'weekly' ? 24 * 7 : 24
  return Number.isFinite(value) && value >= 0 ? value : defaultHours
}

export const getBrowserTimeZone = (): string => {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'Asia/Shanghai'
  } catch {
    return 'Asia/Shanghai'
  }
}

export const getResearchFailureMessage = (
  code?: string,
  message?: string,
  attempts = 0
): string => {
  const normalized = `${code ?? ''} ${message ?? ''}`.toLowerCase()
  const retry = attempts > 0 ? t('research.failure_retry_suffix', { count: attempts }) : ''
  if (/validat|json|format|parse|character/.test(normalized))
    return t('research.failure_format', { retry })
  if (/duplicate|conflict|1062|event_key/.test(normalized))
    return t('research.failure_conflict', { retry })
  if (/upstream|channel|search|model|unavailable|timeout|ip access/.test(normalized))
    return t('research.failure_external')
  return code ? t('research.failure_unknown', { code }) : t('research.failure_unknown_no_code')
}

// 触发方式 badge：邮件/Webhook 任务展示绑定标识，定时计划交由 getResearchNextRunLabel 展示时间。
export const getResearchTriggerBadge = (task: ResearchTask): string => {
  const config = parseResearchObject(task.trigger_config)
  const label = String(task.trigger_binding_label ?? '').trim()
  if (task.trigger_source === 'email') {
    const binding =
      label || String(config.account_id ?? config.binding_key ?? config.email ?? '').trim()
    return t('research.trigger_badge_email', { value: binding || '—' })
  }
  if (task.trigger_source === 'webhook') {
    const key = label || String(config.webhook_key ?? config.binding_key ?? '').trim()
    return t('research.trigger_badge_webhook', { value: key || '—' })
  }
  return ''
}

export const getResearchNextRunLabel = (task: ResearchTask, now = new Date()): string => {
  const config = parseResearchObject(task.schedule_config)
  const time = typeof config.time === 'string' ? config.time : ''
  if (task.trigger_source && task.trigger_source !== 'schedule')
    return task.trigger_source === 'email'
      ? t('research.trigger_source_email')
      : t('research.trigger_source_webhook')
  if (task.status === 'paused') {
    const at = typeof config.at === 'string' ? config.at : ''
    const label = time || (at ? formatResearchDateTimeInput(at).replace('T', ' ') : '')
    return label ? t('research.paused_schedule', { time: label }) : t('research.status_paused')
  }
  if (!task.next_run_at) return t('research.schedule_unknown')
  // 后端 next_run_at 为毫秒时间戳；兼容早期按秒返回的数据。
  const nextRunMs = task.next_run_at < 1e12 ? task.next_run_at * 1000 : task.next_run_at
  const next = new Date(nextRunMs)
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate())
  const day = new Date(next.getFullYear(), next.getMonth(), next.getDate())
  const difference = Math.round((day.getTime() - today.getTime()) / 86400000)
  const timeLabel = time || `${next.getHours()}:${String(next.getMinutes()).padStart(2, '0')}`
  if (task.schedule_type === 'daily')
    return t('research.relative_daily', {
      day:
        difference === 0
          ? t('research.today')
          : difference === 1
            ? t('research.tomorrow')
            : t('research.month_day', { month: next.getMonth() + 1, day: next.getDate() }),
      time: timeLabel
    })
  if (task.schedule_type === 'weekly') {
    const weekStart = new Date(today)
    weekStart.setDate(today.getDate() - ((today.getDay() + 6) % 7))
    const nextWeekStart = new Date(weekStart)
    nextWeekStart.setDate(weekStart.getDate() + 7)
    const prefix =
      day >= nextWeekStart
        ? t('research.next_week')
        : difference === 0
          ? t('research.today')
          : t('research.this_week')
    const weekdays = [
      'research.weekday_sunday',
      'research.weekday_monday',
      'research.weekday_tuesday',
      'research.weekday_wednesday',
      'research.weekday_thursday',
      'research.weekday_friday',
      'research.weekday_saturday'
    ]
    return t('research.relative_weekly', {
      day: prefix === t('research.today') ? prefix : `${prefix} ${t(weekdays[next.getDay()])}`,
      time: timeLabel
    })
  }
  if (task.schedule_type === 'once')
    return t('research.relative_once', {
      day: t('research.month_day', { month: next.getMonth() + 1, day: next.getDate() }),
      time: timeLabel
    })
  return t('research.schedule_unknown')
}
