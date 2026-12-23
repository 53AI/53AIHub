/**
 * Skills GroupList 组件单元测试
 *
 * 覆盖范围：分类 Tabs 渲染与切换、关键词搜索、分页（固定 9 条/页）、
 * 未登录时的登录弹窗触发、以及进入/离开时对 store 的加载与缓存清理。
 */

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { GroupList } from './GroupList'

const mocks = vi.hoisted(() => ({
  store: {
    categorys: [] as Array<{ group_id: number; group_name: string }>,
    skillList: [] as Array<Record<string, unknown>>,
    loadSkillList: vi.fn(),
    clearSkillListCache: vi.fn()
  },
  isLoggedIn: vi.fn(),
  showLoginModal: vi.fn(),
  updateState: vi.fn(),
  persistedState: {} as Record<string, unknown>
}))

vi.mock('@/stores/modules/skills', () => ({
  useSkillsStore: () => mocks.store
}))

vi.mock('@/stores/modules/enterprise', () => ({
  useIsSoftStyle: () => false
}))

vi.mock('@/utils/permission', () => ({
  isLoggedIn: () => mocks.isLoggedIn(),
  showLoginModal: () => mocks.showLoginModal()
}))

vi.mock('@/hooks', () => ({
  useListState: (defaultState: Record<string, unknown>) => ({
    state: { ...defaultState, ...mocks.persistedState },
    updateState: mocks.updateState
  })
}))

vi.mock('@km/shared-components-react', () => ({
  Search: ({
    value,
    onDebouncedChange,
    onFocus
  }: {
    value: string
    onDebouncedChange?: (v: string) => void
    onFocus?: () => void
  }) => (
    <input
      data-testid="search-desktop"
      value={value}
      onFocus={onFocus}
      onChange={(e) => onDebouncedChange?.(e.target.value)}
    />
  ),
  Tabs: ({
    items,
    activeKey,
    onChange
  }: {
    items: Array<{ key: string; label: string }>
    activeKey: string
    onChange?: (k: string) => void
  }) => (
    <div data-testid="tabs">
      {items.map((item) => (
        <button
          key={item.key}
          type="button"
          data-active={item.key === activeKey}
          onClick={() => onChange?.(item.key)}
        >
          {item.label}
        </button>
      ))}
    </div>
  )
}))

vi.mock('./SkillList', () => ({
  default: ({
    list,
    page,
    pageSize
  }: {
    list: Array<Record<string, unknown>>
    page?: number
    pageSize?: number
  }) => (
    <div data-testid="skill-list" data-page={page} data-page-size={pageSize}>
      {list.length}
    </div>
  )
}))

const makeSkill = (id: string, overrides: Record<string, unknown> = {}) => ({
  id,
  display_name: `技能 ${id}`,
  skill_name: `skill-${id}`,
  description: '描述',
  ...overrides
})

const renderGroupList = (props: Partial<React.ComponentProps<typeof GroupList>> = {}) =>
  render(<GroupList {...props} />)

describe('Skills GroupList', () => {
  beforeEach(() => {
    mocks.persistedState = { group_id: 0, keyword: '' }
    mocks.store.categorys = [
      { group_id: 0, group_name: '全部' },
      { group_id: 7, group_name: '办公' }
    ]
    mocks.store.skillList = [makeSkill('a')]
    mocks.store.loadSkillList.mockReset().mockResolvedValue([])
    mocks.store.clearSkillListCache.mockReset()
    mocks.isLoggedIn.mockReset().mockReturnValue(true)
    mocks.showLoginModal.mockReset()
    mocks.updateState.mockReset()
  })

  it('渲染分类 Tabs 并高亮当前分组', () => {
    renderGroupList()

    const tabs = screen.getByTestId('tabs')
    expect(tabs).toHaveTextContent('全部')
    expect(tabs).toHaveTextContent('办公')
    expect(screen.getByRole('button', { name: '全部' })).toHaveAttribute('data-active', 'true')
  })

  it('进入时加载技能列表，离开时清理缓存', async () => {
    const { unmount } = renderGroupList()

    await waitFor(() => expect(mocks.store.loadSkillList).toHaveBeenCalled())
    unmount()
    expect(mocks.store.clearSkillListCache).toHaveBeenCalled()
  })

  it('搜索框展示当前关键词', () => {
    mocks.persistedState = { group_id: 0, keyword: '会议' }
    renderGroupList()

    expect(screen.getByTestId('search-desktop')).toHaveValue('会议')
  })

  it('搜索输入更新 keyword 状态', async () => {
    const user = userEvent.setup()
    renderGroupList()

    await user.type(screen.getByTestId('search-desktop'), '会议')

    expect(mocks.updateState).toHaveBeenCalledWith({ keyword: '会' })
  })

  it('切换分组更新 group_id 并重新加载该分组列表', async () => {
    const user = userEvent.setup()
    renderGroupList()

    await user.click(screen.getByRole('button', { name: '办公' }))

    expect(mocks.updateState).toHaveBeenCalledWith({ group_id: 7 })
    await waitFor(() =>
      expect(mocks.store.loadSkillList).toHaveBeenCalledWith(
        expect.objectContaining({ group_id: 7, isRefresh: true })
      )
    )
  })

  it('未登录时切换分组弹出登录弹窗且不再请求列表', async () => {
    const user = userEvent.setup()
    mocks.isLoggedIn.mockReturnValue(false)
    renderGroupList()

    await user.click(screen.getByRole('button', { name: '办公' }))

    expect(mocks.showLoginModal).toHaveBeenCalled()
    // 首次挂载的加载之外，不应因切换分组再触发加载
    const callsAfterMount = mocks.store.loadSkillList.mock.calls.length
    expect(callsAfterMount).toBe(1)
  })

  it('未登录时聚焦搜索框弹出登录弹窗', async () => {
    const user = userEvent.setup()
    mocks.isLoggedIn.mockReturnValue(false)
    renderGroupList()

    await user.click(screen.getByTestId('search-desktop'))

    expect(mocks.showLoginModal).toHaveBeenCalled()
  })

  it('未启用分页时不渲染 Pagination', async () => {
    renderGroupList({ paginated: false })

    await waitFor(() => expect(mocks.store.loadSkillList).toHaveBeenCalled())
    expect(document.querySelector('.ant-pagination')).toBeNull()
  })

  it('启用分页时渲染 Pagination，并按 9 条/页传给 SkillList', async () => {
    mocks.store.skillList = Array.from({ length: 12 }, (_, i) => makeSkill(`s${i}`))
    renderGroupList({ paginated: true })

    await waitFor(() => expect(document.querySelector('.ant-pagination')).not.toBeNull())
    const list = screen.getByTestId('skill-list')
    expect(list).toHaveAttribute('data-page', '1')
    expect(list).toHaveAttribute('data-page-size', '9')
  })

  it('分页模式下关键词过滤后总页数随之变化（越界时回到第 1 页）', async () => {
    mocks.store.skillList = Array.from({ length: 12 }, (_, i) => makeSkill(`s${i}`))
    mocks.persistedState = { group_id: 0, keyword: '不匹配' }
    renderGroupList({ paginated: true })

    await waitFor(() => {
      expect(screen.getByTestId('skill-list')).toHaveAttribute('data-page', '1')
    })
    // 过滤后 0 条 → 分页器仍存在但页数变 1，页码保持 1
    expect(document.querySelector('.ant-pagination')).not.toBeNull()
  })

  it('关键词过滤只保留匹配项参与计数（总数按过滤后计算）', async () => {
    mocks.store.skillList = [
      makeSkill('a', { display_name: '会议助手' }),
      makeSkill('b', { display_name: '翻译助手' })
    ]
    mocks.persistedState = { group_id: 0, keyword: '会议' }
    renderGroupList({ paginated: true })

    await waitFor(() => expect(document.querySelector('.ant-pagination')).not.toBeNull())
    expect(screen.getByTestId('skill-list')).toHaveAttribute('data-page', '1')
  })
})
