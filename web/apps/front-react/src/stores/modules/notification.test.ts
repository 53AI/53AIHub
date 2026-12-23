import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/api/modules/notifications', () => ({
  default: { stats: vi.fn(), list: vi.fn() },
}))

import notificationsApi from '@/api/modules/notifications'
import { useNotificationStore } from '@/stores/modules/notification'

const stats = notificationsApi.stats as unknown as ReturnType<typeof vi.fn>
const list = notificationsApi.list as unknown as ReturnType<typeof vi.fn>

const emptyList = { list: [], total: 0, offset: 0, limit: 1 }

describe('notification store', () => {
  beforeEach(() => {
    stats.mockReset()
    list.mockReset().mockResolvedValue(emptyList)
    useNotificationStore.setState({ unreadTotal: 0, pendingActionTotal: 0, counts: { system: 0, pending: 0, mention_comment: 0 } })
  })
  it('coalesces concurrent refresh() and loads pending actions independently from unread stats', async () => {
    let resolve!: (v: unknown) => void
    stats.mockImplementation(() => new Promise((r) => { resolve = r }))
    list.mockResolvedValue({ ...emptyList, total: 3 })
    const a = useNotificationStore.getState().refresh()
    const b = useNotificationStore.getState().refresh()
    expect(stats).toHaveBeenCalledTimes(1)
    expect(list).toHaveBeenCalledTimes(1)
    expect(list).toHaveBeenCalledWith({ type: 'pending', handled: 'pending', offset: 0, limit: 1 })
    resolve({ total: 2, counts: { system: 1, pending: 1, mention_comment: 0 } })
    await Promise.all([a, b])
    expect(useNotificationStore.getState()).toMatchObject({ unreadTotal: 2, pendingActionTotal: 3 })
  })

  it('keeps unread stats fresh when the pending-approval query fails', async () => {
    stats.mockResolvedValue({ total: 4, counts: { system: 2, pending: 1, mention_comment: 1 } })
    list.mockRejectedValue(new Error('pending query failed'))
    useNotificationStore.setState({ pendingActionTotal: 7 })

    await useNotificationStore.getState().refresh()

    expect(useNotificationStore.getState()).toMatchObject({ unreadTotal: 4, pendingActionTotal: 7 })
  })

  it('keeps pending approvals fresh when the unread-stats query fails', async () => {
    stats.mockRejectedValue(new Error('stats query failed'))
    list.mockResolvedValue({ ...emptyList, total: 2 })
    useNotificationStore.setState({ unreadTotal: 9, pendingActionTotal: 7 })

    await useNotificationStore.getState().refresh()

    expect(useNotificationStore.getState()).toMatchObject({ unreadTotal: 9, pendingActionTotal: 2 })
  })
  it('decreaseUnread clamps at 0 and updates type count', () => {
    useNotificationStore.setState({ unreadTotal: 1, counts: { system: 1, pending: 0, mention_comment: 0 } })
    useNotificationStore.getState().decreaseUnread('system')
    expect(useNotificationStore.getState()).toMatchObject({ unreadTotal: 0, counts: { system: 0 } })
    useNotificationStore.getState().decreaseUnread('system')
    expect(useNotificationStore.getState().unreadTotal).toBe(0)
  })

  it('keeps pending actions when notifications are marked read', () => {
    useNotificationStore.setState({ unreadTotal: 2, pendingActionTotal: 3, counts: { system: 1, pending: 1, mention_comment: 0 } })
    useNotificationStore.getState().decreaseUnread('pending')
    useNotificationStore.getState().clearUnread()
    expect(useNotificationStore.getState()).toMatchObject({ unreadTotal: 0, pendingActionTotal: 3 })
  })

  it('decreasePendingAction clamps at 0', () => {
    useNotificationStore.setState({ pendingActionTotal: 1 })
    useNotificationStore.getState().decreasePendingAction()
    useNotificationStore.getState().decreasePendingAction()
    expect(useNotificationStore.getState().pendingActionTotal).toBe(0)
  })

  it('refreshDeferred waits for in-flight request then refetches', async () => {
    vi.useFakeTimers()
    let resolveFirst!: (v: unknown) => void
    stats.mockImplementationOnce(() => new Promise((r) => { resolveFirst = r }))
    stats.mockResolvedValue({ total: 0, counts: { system: 0, pending: 0, mention_comment: 0 } })

    const first = useNotificationStore.getState().refresh()
    useNotificationStore.getState().refreshDeferred()
    vi.advanceTimersByTime(1000)
    expect(stats).toHaveBeenCalledTimes(1)

    resolveFirst({ total: 5, counts: { system: 5, pending: 0, mention_comment: 0 } })
    await first
    await Promise.resolve()
    await Promise.resolve()
    expect(stats).toHaveBeenCalledTimes(2)
    expect(list).toHaveBeenCalledTimes(2)
    vi.useRealTimers()
  })
  it('discards response arriving after stop()', async () => {
    let resolve!: (v: unknown) => void
    stats.mockImplementation(() => new Promise((r) => { resolve = r }))
    list.mockResolvedValue({ ...emptyList, total: 9 })
    const p = useNotificationStore.getState().refresh()
    useNotificationStore.getState().stop()
    resolve({ total: 9, counts: { system: 9, pending: 0, mention_comment: 0 } })
    await p
    expect(useNotificationStore.getState()).toMatchObject({ unreadTotal: 0, pendingActionTotal: 0 })
  })

  it('starts a fresh refresh after stop while the previous request is pending', async () => {
    let resolveFirst!: (v: unknown) => void
    stats
      .mockImplementationOnce(() => new Promise((resolve) => { resolveFirst = resolve }))
      .mockResolvedValue({ total: 1, counts: { system: 1, pending: 0, mention_comment: 0 } })
    list.mockResolvedValue({ ...emptyList, total: 2 })

    const first = useNotificationStore.getState().refresh()
    useNotificationStore.getState().stop()
    const second = useNotificationStore.getState().refresh()

    expect(stats).toHaveBeenCalledTimes(2)
    await second
    resolveFirst({ total: 9, counts: { system: 9, pending: 0, mention_comment: 0 } })
    await first
    expect(useNotificationStore.getState().unreadTotal).toBe(1)
  })
})
