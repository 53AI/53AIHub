import { beforeEach, describe, expect, it, vi } from 'vitest'
import { del, get, patch } from '../../config'
import {
  deleteActionItem,
  listActionResultCategories,
  restoreActionItem,
  trashActionItem,
} from './action'
import type { ActionItem } from './action'

vi.mock('../../index', () => ({ default: {} }))
vi.mock('../../config', () => ({ get: vi.fn(), post: vi.fn(), patch: vi.fn(), del: vi.fn() }))
vi.mock('../../errorHandler', () => ({
  handleError: (error: unknown) => Promise.reject(error),
}))

const mockGet = vi.mocked(get)
const mockPatch = vi.mocked(patch)
const mockDel = vi.mocked(del)

function item(overrides: Partial<ActionItem>): ActionItem {
  return {
    item_id: 'item-1',
    opportunity_id: 'op-1',
    title: 't',
    type: 'analysis',
    type_label: '分析测算',
    stage: 'proposal',
    progress_status: 'candidate',
    is_read: false,
    is_trashed: false,
    source_type: 'insight',
    source_id: 's',
    source_insight_id: 'i',
    source_meeting_id: 'file-1',
    created_time: 0,
    updated_time: 0,
    ...overrides,
  }
}

/**
 * 三阶段的后端回收站契约不同（见 KM-Record http_action_repository）：
 * 提议复用 PATCH opportunities 的 status 字段，行动走 plans/:id/state，
 * 成果没有软删。这里锁死分派结果，避免以后"统一成一条路径"时静默打错端点。
 */
describe('行动事项回收站 / 删除分派', () => {
  beforeEach(() => {
    mockGet.mockReset()
    mockPatch.mockReset()
    mockDel.mockReset()
  })

  it('提议：移入回收站复用 opportunities 的 status=dismissed', async () => {
    mockPatch.mockResolvedValueOnce({})
    await trashActionItem(item({ stage: 'proposal', opportunity_id: 'op-9' }) as never)
    expect(mockPatch).toHaveBeenCalledWith('/api/actions/opportunities/op-9', {
      status: 'dismissed',
    })
  })

  it('提议：恢复复用 opportunities 的 status=restore', async () => {
    mockPatch.mockResolvedValueOnce({})
    await restoreActionItem(item({ stage: 'proposal', opportunity_id: 'op-9' }) as never)
    expect(mockPatch).toHaveBeenCalledWith('/api/actions/opportunities/op-9', {
      status: 'restore',
    })
  })

  it('提议：彻底删除 DELETE opportunities', async () => {
    mockDel.mockResolvedValueOnce({})
    await deleteActionItem(item({ stage: 'proposal', opportunity_id: 'op-9' }))
    expect(mockDel).toHaveBeenCalledWith('/api/actions/opportunities/op-9')
  })

  it('行动：回收站 / 恢复走 plans/:id/state', async () => {
    mockPatch.mockResolvedValue({})
    const plan = item({ stage: 'action', plan_id: 'plan-9' })
    await trashActionItem(plan as never)
    expect(mockPatch).toHaveBeenCalledWith('/api/actions/plans/plan-9/state', { status: 'trash' })
    await restoreActionItem(plan as never)
    expect(mockPatch).toHaveBeenLastCalledWith('/api/actions/plans/plan-9/state', { status: 'restore' })
  })

  it('行动：彻底删除 DELETE plans', async () => {
    mockDel.mockResolvedValueOnce({})
    await deleteActionItem(item({ stage: 'action', plan_id: 'plan-9' }))
    expect(mockDel).toHaveBeenCalledWith('/api/actions/plans/plan-9')
  })

  it('成果：DELETE results（无软删，不存在回收站端点）', async () => {
    mockDel.mockResolvedValueOnce({})
    await deleteActionItem(item({ stage: 'result', result_asset_id: 'asset-9' }))
    expect(mockDel).toHaveBeenCalledWith('/api/actions/results/asset-9')
  })

  it('场景词表按 stage 查询', async () => {
    mockGet.mockResolvedValueOnce([{ type: 'analysis', count: 2 }])
    expect(await listActionResultCategories('proposal')).toEqual([{ type: 'analysis', count: 2 }])
    expect(mockGet).toHaveBeenCalledWith('/api/actions/results/categories', {
      params: { stage: 'proposal' },
    })
  })
})
