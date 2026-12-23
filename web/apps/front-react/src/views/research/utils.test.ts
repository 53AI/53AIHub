import { describe, expect, it } from 'vitest'
import type { ResearchTask } from '@/api/modules/research'
import {
  formatResearchDateTimeInput,
  getResearchFailureMessage,
  getResearchLookbackHours,
  getResearchNextRunLabel,
  getResearchTriggerBadge,
  isResearchFutureDateTime,
  parseResearchObject,
  parseResearchStringArray,
  splitResearchLines
} from './utils'

describe('research utilities', () => {
  it('formats scheduled task relative times and hides archived timestamps', () => {
    const now = new Date(2026, 11, 8, 12)
    const task = {
      status: 'active',
      schedule_type: 'daily',
      schedule_config: { time: '07:30' },
      next_run_at: new Date(2026, 11, 9, 7, 30).getTime()
    } as unknown as ResearchTask
    expect(getResearchNextRunLabel(task, now)).toContain('Tomorrow')
    // 兼容按秒返回 next_run_at 的历史数据。
    expect(
      getResearchNextRunLabel(
        { ...task, next_run_at: new Date(2026, 11, 9, 7, 30).getTime() / 1000 } as ResearchTask,
        now
      )
    ).toContain('Tomorrow')
    expect(getResearchNextRunLabel({ ...task, status: 'paused' } as ResearchTask, now)).toContain(
      'Paused'
    )
    expect(getResearchNextRunLabel({ ...task, status: 'paused' } as ResearchTask, now)).toContain(
      '07:30'
    )
    expect(
      getResearchNextRunLabel(
        {
          ...task,
          status: 'paused',
          schedule_type: 'once',
          schedule_config: { at: '2026-12-09T07:36:00' }
        } as ResearchTask,
        now
      )
    ).toContain('2026-12-09 07:36')
    expect(getResearchNextRunLabel({ ...task, next_run_at: 0 } as ResearchTask, now)).toMatch(
      /not set|—|research.schedule_unknown/
    )
  })

  it('describes email and webhook trigger sources as badges', () => {
    const emailBadge = getResearchTriggerBadge({
      trigger_source: 'email',
      trigger_config: { account_id: 'abc123' }
    } as unknown as ResearchTask)
    expect(emailBadge).toContain('Email')

    const webhookBadge = getResearchTriggerBadge({
      trigger_source: 'webhook',
      trigger_config: { webhook_key: 'hk_abc123' }
    } as unknown as ResearchTask)
    expect(webhookBadge).toContain('hk_abc123')

    const scheduleBadge = getResearchTriggerBadge({
      trigger_source: 'schedule'
    } as unknown as ResearchTask)
    expect(scheduleBadge).toBe('')
  })

  it('prefers the human-readable binding label over the raw hashids identifier', () => {
    const emailBadge = getResearchTriggerBadge({
      trigger_source: 'email',
      trigger_config: { account_id: 'UkLWZg', binding_key: 'UkLWZg' },
      trigger_binding_label: '3775416476@qq.com'
    } as unknown as ResearchTask)
    expect(emailBadge).toContain('3775416476@qq.com')
    expect(emailBadge).not.toContain('UkLWZg')

    const webhookBadge = getResearchTriggerBadge({
      trigger_source: 'webhook',
      trigger_config: { webhook_key: 'UkLWZg' },
      trigger_binding_label: '测试 Hook'
    } as unknown as ResearchTask)
    expect(webhookBadge).toContain('测试 Hook')
    expect(webhookBadge).not.toContain('UkLWZg')
  })

  it('maps known research failures to human text without exposing raw details', () => {
    expect(getResearchFailureMessage('result_validation_failed', 'raw stack')).toContain('format')
    expect(getResearchFailureMessage('duplicate_event_key')).toContain('conflict')
    expect(getResearchFailureMessage('unknown_code', 'secret stack')).toContain('unknown_code')
    expect(getResearchFailureMessage('unknown_code', 'secret stack')).not.toContain('secret stack')
  })
  it('parses object JSON and rejects non-object values', () => {
    expect(parseResearchObject('{"lookback_hours":24}')).toEqual({ lookback_hours: 24 })
    expect(parseResearchObject('[]')).toEqual({})
    expect(parseResearchObject('invalid')).toEqual({})
  })

  it('parses topic arrays from JSON or line-separated text', () => {
    expect(parseResearchStringArray('["AI","企业经营"]')).toEqual(['AI', '企业经营'])
    expect(parseResearchStringArray('AI\n 企业经营 \n')).toEqual(['AI', '企业经营'])
    expect(parseResearchStringArray([' AI ', 3, 'GEO'])).toEqual(['AI', 'GEO'])
  })

  it('trims blank lines when preparing focus topics', () => {
    expect(splitResearchLines('AI\n\n GEO \n')).toEqual(['AI', 'GEO'])
  })

  it('formats RFC3339 values for a local datetime input', () => {
    const formatted = formatResearchDateTimeInput('2026-11-28T04:34:00Z')
    expect(formatted).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/)
    expect(formatResearchDateTimeInput('invalid')).toBe('')
  })

  it('treats only strictly future datetimes as a valid once schedule', () => {
    const now = new Date(2026, 11, 15, 14, 3, 30).getTime()
    expect(isResearchFutureDateTime('2026-12-15T14:04', now)).toBe(true)
    expect(isResearchFutureDateTime('2026-12-15T15:00', now)).toBe(true)
    // 当前分钟（秒=0）严格早于 now，后端 time.Now() 会判为过去。
    expect(isResearchFutureDateTime('2026-12-15T14:03', now)).toBe(false)
    expect(isResearchFutureDateTime('2026-12-15T14:02', now)).toBe(false)
    expect(isResearchFutureDateTime('invalid', now)).toBe(false)
    expect(isResearchFutureDateTime('', now)).toBe(false)
  })

  it('uses schedule-aware defaults for a missing lookback window and preserves explicit zero', () => {
    expect(getResearchLookbackHours({ schedule_type: 'daily', time_window_config: {} })).toBe(24)
    expect(getResearchLookbackHours({ schedule_type: 'weekly', time_window_config: {} })).toBe(168)
    expect(
      getResearchLookbackHours({
        schedule_type: 'weekly',
        time_window_config: { lookback_hours: 0 }
      })
    ).toBe(0)
  })
})
