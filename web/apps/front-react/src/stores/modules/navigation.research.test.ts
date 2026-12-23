import { describe, expect, it } from 'vitest'
import { filterNavigationList } from './navigation'

const item = (jump_path: string, extra: Record<string, unknown> = {}) => ({
  jump_path,
  navigation_id: 100,
  name: jump_path,
  config: '{}',
  status: 1,
  ...extra
})

const flags = (overrides: Record<string, boolean> = {}) => ({
  hasKnowledge: true,
  hasAgent: true,
  hasPrompt: true,
  hasToolkit: true,
  hasRecording: true,
  ...overrides
})

describe('navigation list gates /research by the recording feature', () => {
  it('hides /research when the recording feature is disabled', () => {
    const list = [item('/index'), item('/research'), item('/agent')]
    const result = filterNavigationList(list, flags({ hasRecording: false }))
    expect(result.some((nav) => nav.jump_path === '/research')).toBe(false)
  })

  it('keeps /research when the recording feature is enabled', () => {
    const list = [item('/index'), item('/research'), item('/agent')]
    const result = filterNavigationList(list, flags({ hasRecording: true }))
    expect(result.some((nav) => nav.jump_path === '/research')).toBe(true)
  })

  it('keeps /research even when the other version gates are off but recording is on', () => {
    const list = [item('/index'), item('/research')]
    const result = filterNavigationList(
      list,
      flags({
        hasKnowledge: false,
        hasAgent: false,
        hasPrompt: false,
        hasToolkit: false,
        hasRecording: true
      })
    )
    expect(result.some((nav) => nav.jump_path === '/research')).toBe(true)
  })

  it('still gates the other versioned menus independently of recording', () => {
    const list = [
      item('/knowledge'),
      item('/agent'),
      item('/prompt'),
      item('/toolkit'),
      item('/research')
    ]
    const result = filterNavigationList(
      list,
      flags({
        hasKnowledge: false,
        hasAgent: false,
        hasPrompt: false,
        hasToolkit: false,
        hasRecording: true
      })
    )
    expect(result.map((nav) => nav.jump_path)).toEqual(['/research'])
  })

  it('does not inject a duplicate /research when the backend already provides one', () => {
    const list = [item('/research', { name: '定时任务', navigation_id: 55 }), item('/index')]
    const result = filterNavigationList(list, flags())
    const research = result.filter((nav) => nav.jump_path === '/research')
    expect(research).toHaveLength(1)
    expect(research[0].navigation_id).toBe(55)
    expect(research[0].name).toBe('定时任务')
  })
})
