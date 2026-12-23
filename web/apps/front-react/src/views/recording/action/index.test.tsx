import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type {
  ActionItem,
  ActionItemPage,
  ActionResultAsset,
  ActionResultAssetPage,
} from '@/api/modules/recording/action'
import { RecordingActionView } from './index'

// 重量级依赖全部 mock，只验证页面行为（tab 切换 / 行点击 URL / 批量分派）。
const listActionItems = vi.fn()
const listActionResultAssetPage = vi.fn()
const listActionResultCategories = vi.fn()
const trashActionItem = vi.fn()
const restoreActionItem = vi.fn()
const deleteActionItem = vi.fn()

vi.mock('@/api/modules/recording/action', async () => {
  const actual = await vi.importActual<typeof import('@/api/modules/recording/action')>(
    '@/api/modules/recording/action',
  )
  return {
    ...actual,
    default: {
      listActionItems: (...args: unknown[]) => listActionItems(...args),
      listActionResultAssetPage: (...args: unknown[]) => listActionResultAssetPage(...args),
      listActionResultCategories: (...args: unknown[]) => listActionResultCategories(...args),
      trashActionItem: (...args: unknown[]) => trashActionItem(...args),
      restoreActionItem: (...args: unknown[]) => restoreActionItem(...args),
      deleteActionItem: (...args: unknown[]) => deleteActionItem(...args),
    },
  }
})

const openFlutterPanel = vi.fn()
vi.mock('@/stores/modules/recording-flutter-panel', () => ({
  useRecordingFlutterPanel: (selector: (s: { open: typeof openFlutterPanel }) => unknown) =>
    selector({ open: openFlutterPanel }),
}))

vi.mock('@/views/recording/components/flutter-panel/flutterUrl', () => ({
  buildFlutterWebUrl: (path: string, params?: Record<string, string | number>) => {
    const search = params
      ? `?${Object.entries(params)
          .map(([k, v]) => `${k}=${v}`)
          .join('&')}`
      : ''
    return `http://flutter.test/#${path}${search}`
  },
}))

vi.mock('@/views/recording/components/flutter-panel/useFlutterPanelClosed', () => ({
  useFlutterPanelClosed: () => undefined,
}))

// 捕获 host mutation 回调，由用例手动触发（模拟 Flutter 面板发来消息）。
let mutationHandler: ((m: unknown) => void) | null = null
vi.mock('@/views/recording/components/flutter-panel/useFlutterPanelMutation', () => ({
  useFlutterPanelMutation: (handler: (m: unknown) => void) => {
    mutationHandler = handler
  },
}))

vi.mock('@km/shared-utils', async () => {
  const actual = await vi.importActual<typeof import('@km/shared-utils')>('@km/shared-utils')
  return { ...actual, getSimpleDateFormatString: () => '2026-11-12 10:00' }
})

function makeItem(overrides: Partial<ActionItem>): ActionItem {
  return {
    item_id: 'item-1',
    opportunity_id: 'op-1',
    title: '推进交付验证',
    type: 'analysis',
    type_label: '分析测算',
    stage: 'proposal',
    progress_status: 'candidate',
    is_read: false,
    is_trashed: false,
    source_type: 'insight',
    source_id: 'src-1',
    source_insight_id: 'insight-1',
    source_meeting_id: 'file-1',
    created_time: 1,
    updated_time: 2,
    ...overrides,
  }
}

function makeAsset(overrides: Partial<ActionResultAsset>): ActionResultAsset {
  return {
    result_asset_id: 'asset-1',
    plan_id: 'plan-1',
    action_id: 'action-1',
    run_id: 'run-1',
    opportunity_id: 'op-1',
    source_insight_id: 'insight-1',
    source_meeting_id: 'file-1',
    source_refs: [],
    title: '交付成果',
    result_type: 'analysis',
    summary: '',
    status: 'active',
    artifacts: [],
    created_time: 1,
    updated_time: 2,
    ...overrides,
  }
}

function makeResultPage(items: ActionResultAsset[]): ActionResultAssetPage {
  return { items, total: items.length, page: 1, page_size: 10 }
}

function makePage(items: ActionItem[], counts?: Partial<ActionItemPage['counts']>): ActionItemPage {
  return {
    items,
    total: items.length,
    page: 1,
    page_size: 10,
    counts: { proposal: 0, action: 0, result: 0, trash: 0, ...counts },
  }
}

describe('RecordingActionView', () => {
  beforeEach(() => {
    // t() 按 localStorage / navigator.language 选语言；jsdom 默认 en-US 会让
    // 断言里的中文对不上，这里固定成 zh-cn。
    localStorage.setItem('default_lang', 'zh-cn')
    listActionItems.mockReset()
    listActionResultAssetPage.mockReset()
    listActionResultCategories.mockReset()
    listActionResultCategories.mockResolvedValue([])
    openFlutterPanel.mockReset()
    trashActionItem.mockReset()
    restoreActionItem.mockReset()
    deleteActionItem.mockReset()
    mutationHandler = null
  })

  it('tab 文案带三阶段计数', async () => {
    listActionItems.mockResolvedValue(
      makePage([makeItem({})], { proposal: 7, action: 3, result: 8, trash: 1 }),
    )
    render(<RecordingActionView />)

    expect(await screen.findByText('7')).toBeInTheDocument()
    expect(screen.getByText('3')).toBeInTheDocument()
    expect(screen.getByText('8')).toBeInTheDocument()
  })

  it('切到行动 tab 时按 stage=action 重新请求', async () => {
    listActionItems.mockResolvedValue(makePage([makeItem({})]))
    // 页面 h1 也叫「行动」，用不同标题区分 tab 文案与页面标题
    render(<RecordingActionView title="行动管理" />)
    // refreshCounts 也会打 listActionItems（page_size=1 取 counts），用 >=1
    await waitFor(() => expect(listActionItems).toHaveBeenCalled())

    await userEvent.click(screen.getByText('行动'))
    // refreshCounts 也会打 listActionItems（page_size=1 取 counts），
    // 因此断言「出现过带 stage=action 且 page_size 正常的那次请求」。
    await waitFor(() =>
      expect(listActionItems).toHaveBeenCalledWith(
        expect.objectContaining({ stage: 'action', page: 1, page_size: 10 }),
      ),
    )
  })

  it('提议行点击走行动模块深链，精确带 item_id', async () => {
    listActionItems.mockResolvedValue(makePage([makeItem({})]))
    render(<RecordingActionView title="行动管理" />)

    await userEvent.click(await screen.findByText('推进交付验证'))

    expect(openFlutterPanel).toHaveBeenCalledTimes(1)
    const url = openFlutterPanel.mock.calls[0][0] as string
    // 不再借道录音详情页
    expect(url).not.toContain('/recording/detail/')
    expect(url).toContain('/?')
    expect(url).toContain('tab=action')
    expect(url).toContain('sub=proposal')
    expect(url).toContain('item_id=item-1')
  })

  it('成果行点击打开 Flutter 成果详情（精确定位到该条）', async () => {
    listActionItems.mockResolvedValue(makePage([]))
    listActionResultAssetPage.mockResolvedValue(
      makeResultPage([makeAsset({ result_asset_id: 'asset-9', title: '交付报告' })]),
    )
    render(<RecordingActionView title="行动管理" />)

    await userEvent.click(screen.getByText('成果'))
    await userEvent.click(await screen.findByText('交付报告'))

    const url = openFlutterPanel.mock.calls[0][0] as string
    expect(url).toContain('/action/result/asset-9')
  })

  it('非录音来源（source_meeting_id 为空）的提议仍可点 —— 深链用 item_id', async () => {
    listActionItems.mockResolvedValue(
      makePage([makeItem({ source_meeting_id: '', source_type: 'manual', title: '手动提议' })]),
    )
    render(<RecordingActionView title="行动管理" />)

    await userEvent.click(await screen.findByText('手动提议'))

    const url = openFlutterPanel.mock.calls[0][0] as string
    expect(url).toContain('item_id=item-1')
  })

  it('成果行缺 result_asset_id 时不可点', async () => {
    listActionItems.mockResolvedValue(makePage([]))
    listActionResultAssetPage.mockResolvedValue(
      makeResultPage([makeAsset({ result_asset_id: '', title: '无 id 成果' })]),
    )
    render(<RecordingActionView title="行动管理" />)

    await userEvent.click(screen.getByText('成果'))
    await userEvent.click(await screen.findByText('无 id 成果'))
    expect(openFlutterPanel).not.toHaveBeenCalled()
  })

  it('成果 tab 只有「场景 + 时间」两个筛选，没有状态筛选', async () => {
    listActionItems.mockResolvedValue(makePage([]))
    listActionResultAssetPage.mockResolvedValue(makeResultPage([makeAsset({})]))
    listActionResultCategories.mockResolvedValue([
      { type: 'deep_research', count: 3 },
      { type: 'analysis', count: 1 },
    ])
    render(<RecordingActionView title="行动管理" />)

    await userEvent.click(screen.getByText('成果'))

    // 场景筛选与时间筛选都在
    expect(await screen.findByRole('button', { name: /全部场景/ })).toBeInTheDocument()
    expect(await screen.findByRole('button', { name: /创建时间/ })).toBeInTheDocument()
    // 状态筛选不出现
    expect(screen.queryByText('全部状态')).not.toBeInTheDocument()
    // 批量操作仍在
    expect(screen.getByText(/批量操作/)).toBeInTheDocument()
  })

  /**
   * 回归：场景下拉曾经被 `categories.length > 0` 兜着，成果阶段还没有成果时
   * categories 是空数组 → 整个筛选入口消失，用户以为功能没做。
   */
  it('成果阶段 categories 为空时仍渲染场景筛选（只有「全部场景」）', async () => {
    listActionItems.mockResolvedValue(makePage([]))
    listActionResultAssetPage.mockResolvedValue(makeResultPage([]))
    listActionResultCategories.mockResolvedValue([])
    render(<RecordingActionView title="行动管理" />)

    await userEvent.click(screen.getByText('成果'))

    expect(await screen.findByRole('button', { name: /全部场景/ })).toBeInTheDocument()
  })

  it('切换成果时间筛选按 sort_by 重新请求', async () => {
    listActionItems.mockResolvedValue(makePage([]))
    listActionResultAssetPage.mockResolvedValue(makeResultPage([makeAsset({})]))
    render(<RecordingActionView title="行动管理" />)

    await userEvent.click(screen.getByText('成果'))
    await waitFor(() => expect(listActionResultAssetPage).toHaveBeenCalled())
    expect(listActionResultAssetPage).toHaveBeenLastCalledWith(
      expect.objectContaining({ sort_by: 'created_time' }),
    )

    // 「创建时间」同时是时间筛选按钮与表格列头，这里点按钮
    await userEvent.click(await screen.findByRole('button', { name: /创建时间/ }))
    await userEvent.click(await screen.findByText('更新时间'))

    await waitFor(() =>
      expect(listActionResultAssetPage).toHaveBeenLastCalledWith(
        expect.objectContaining({ sort_by: 'updated_time' }),
      ),
    )
  })

  /**
   * 回归：成果角标曾与列表对不上（角标 3、列表 0）。
   *
   * 根因在后端：counts.result 数 action_opportunities.stage='result' 的事项，
   * 而成果列表读 action_result_assets 并排除 archived；成果软删后事项 stage
   * 不回退，角标虚高。后端已改为同表同口径统计，前端只需正确展示 counts。
   */
  it('成果 tab 角标直接展示后端 counts.result（口径已与列表对齐）', async () => {
    listActionItems.mockResolvedValue(
      makePage([makeItem({})], { proposal: 1, action: 0, result: 2, trash: 0 }),
    )
    listActionResultAssetPage.mockResolvedValue(makeResultPage([makeAsset({}), makeAsset({ result_asset_id: 'asset-2' })]))
    render(<RecordingActionView title="行动管理" />)

    await waitFor(() => expect(screen.getByText('2')).toBeInTheDocument())

    await userEvent.click(screen.getByText('成果'))
    await waitFor(() => expect(listActionResultAssetPage).toHaveBeenCalled())

    // 角标保持 2（后端 counts 与成果列表同口径，不再需要前端覆盖）
    expect(screen.getByText('2')).toBeInTheDocument()
  })

  it('成果批量菜单只有「删除」，没有回收站 / 恢复', async () => {
    listActionItems.mockResolvedValue(makePage([]))
    listActionResultAssetPage.mockResolvedValue(makeResultPage([makeAsset({})]))
    render(<RecordingActionView title="行动管理" />)

    await userEvent.click(screen.getByText('成果'))
    await waitFor(() => expect(listActionResultAssetPage).toHaveBeenCalled())

    const checkboxes = screen.getAllByRole('checkbox')
    await userEvent.click(checkboxes[1])
    await userEvent.click(screen.getByText(/批量操作/))

    expect(await screen.findByText('删除')).toBeInTheDocument()
    expect(screen.queryByText('移入回收站')).not.toBeInTheDocument()
    expect(screen.queryByText('恢复')).not.toBeInTheDocument()
  })

  it('成果 tab 多出「创建时间」列', async () => {
    listActionItems.mockResolvedValue(makePage([]))
    listActionResultAssetPage.mockResolvedValue(makeResultPage([makeAsset({})]))
    render(<RecordingActionView title="行动管理" />)

    // 提议阶段没有创建时间列
    expect(screen.queryAllByRole('columnheader', { name: '创建时间' })).toHaveLength(0)

    await userEvent.click(screen.getByText('成果'))
    await waitFor(() =>
      expect(screen.getAllByRole('columnheader', { name: '创建时间' }).length).toBeGreaterThan(0),
    )
  })

  /**
   * 回归：防止「执行中」这类状态触发循环刷新。
   *
   * 页面没有轮询，但 loadItems 的 useCallback 依赖里有 stage/statusKey/typeKey/
   * sortBy/currentPage/pageSize —— 任何一个被误写进 setState 的结果里都会导致
   * 「请求 → setState → 依赖变 → 再请求」的死循环。这条用例静置一段时间后
   * 断言请求次数不增长。
   */
  it('执行中的行动不会触发循环刷新', async () => {
    listActionItems.mockResolvedValue(
      makePage([makeItem({ stage: 'action', progress_status: 'running', title: '跑着的行动' })]),
    )
    render(<RecordingActionView title="行动管理" />)

    await waitFor(() => expect(screen.getByText('跑着的行动')).toBeInTheDocument())

    const afterMount = listActionItems.mock.calls.length
    await new Promise((resolve) => setTimeout(resolve, 1200))
    // 静置期间不应该再多发请求
    expect(listActionItems.mock.calls.length).toBe(afterMount)
    // 挂载时也只发一次（loadItems）；成果 tab 才额外调 refreshCounts
    expect(afterMount).toBe(1)
  })

  it('列表加载失败时显示可重试的错误态，而不是空表', async () => {
    listActionItems.mockRejectedValueOnce(new Error('boom'))
    render(<RecordingActionView />)

    // extractActionErrorMessage 优先用后端 message，所以展示的是 'boom'
    expect(await screen.findByText('boom')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重新加载' })).toBeInTheDocument()
  })

  it('回收站视图下的批量菜单是 恢复 / 彻底删除', async () => {
    listActionItems.mockResolvedValue(makePage([makeItem({})]))
    render(<RecordingActionView />)
    // refreshCounts 也会打 listActionItems（page_size=1 取 counts），用 >=1
    await waitFor(() => expect(listActionItems).toHaveBeenCalled())

    await userEvent.click(screen.getByText('全部状态'))
    await userEvent.click(await screen.findByText('回收站'))

    // 勾选行后批量菜单可用
    const checkboxes = screen.getAllByRole('checkbox')
    await userEvent.click(checkboxes[1])
    await userEvent.click(screen.getByText(/批量操作/))

    expect(await screen.findByText('恢复')).toBeInTheDocument()
    expect(await screen.findByText('彻底删除')).toBeInTheDocument()
  })

  describe('Flutter 面板行动中心计数同步', () => {
    // Flutter 侧 action_center_host_notifier.dart 发的是「不带 fileId 的
    // scope=action_items」消息；带 fileId 的是录音详情页维度，由预览页消费。
    const countsMessage = {
      type: 'km-recording-mutation',
      module: 'recording',
      action: 'update',
      scope: 'action_items',
    }

    it('收到聚合计数变更后重拉列表与 tab 角标', async () => {
      listActionItems.mockResolvedValue(makePage([makeItem({})], { proposal: 2 }))
      render(<RecordingActionView />)
      await waitFor(() => expect(listActionItems).toHaveBeenCalledTimes(1))

      // 模拟 Flutter 侧计数变化：后端已更新为 5
      listActionItems.mockResolvedValue(makePage([makeItem({})], { proposal: 5 }))
      mutationHandler?.(countsMessage)

      // loadItems 顺带更新 counts，所以 tab 角标跟列表一起刷新
      expect(await screen.findByText('5')).toBeInTheDocument()
      await waitFor(() => expect(listActionItems).toHaveBeenCalledTimes(2))
    })

    it('带 fileId 的消息（录音详情页维度）不触发重拉', async () => {
      listActionItems.mockResolvedValue(makePage([makeItem({})]))
      render(<RecordingActionView />)
      await waitFor(() => expect(listActionItems).toHaveBeenCalledTimes(1))

      mutationHandler?.({ ...countsMessage, fileId: 'file-1' })

      // 给事件循环一个 tick，确认没有额外请求
      await new Promise((resolve) => setTimeout(resolve, 50))
      expect(listActionItems).toHaveBeenCalledTimes(1)
    })

    it('非 action_items 的 update（如关联发言人）不触发重拉', async () => {
      listActionItems.mockResolvedValue(makePage([makeItem({})]))
      render(<RecordingActionView />)
      await waitFor(() => expect(listActionItems).toHaveBeenCalledTimes(1))

      mutationHandler?.({ ...countsMessage, scope: 'transcript' })

      await new Promise((resolve) => setTimeout(resolve, 50))
      expect(listActionItems).toHaveBeenCalledTimes(1)
    })
  })
})
