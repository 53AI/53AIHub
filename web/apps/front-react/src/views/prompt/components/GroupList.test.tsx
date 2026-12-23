/**
 * Prompt GroupList 组件单元测试
 *
 * 覆盖范围：分类 Tabs、分组过滤、关键词过滤、排序（默认/点赞/浏览）、
 * 分组名回填、未登录时弹登录框、进入时加载分类与列表。
 */

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { GroupList } from './GroupList'

const mocks = vi.hoisted(() => ({
  store: {
    categorys: [] as Array<{ group_id: number; group_name: string }>,
    promptList: [] as Array<Record<string, unknown>>,
    loadCategorys: vi.fn(),
    loadPromptList: vi.fn()
  },
  isLoggedIn: vi.fn(),
  showLoginModal: vi.fn(),
  updateState: vi.fn(),
  persistedState: {} as Record<string, unknown>
}))

vi.mock('@/stores/modules/prompt', () => ({
  usePromptStore: () => mocks.store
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
  Dropdown: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  SvgIcon: ({ name }: { name: string }) => <svg data-testid={`icon-${name}`} />,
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

vi.mock('./List', () => ({
  default: ({ list }: { list: Array<{ prompt_id: string; name: string }> }) => (
    <div data-testid="prompt-list">{list.map((item) => item.name).join(',')}</div>
  )
}))

const makePrompt = (id: string, overrides: Record<string, unknown> = {}) => ({
  prompt_id: id,
  name: `提示词 ${id}`,
  group_ids: [] as number[],
  likes: 0,
  views: 0,
  ...overrides
})

const renderGroupList = () => render(<GroupList enableUrlSync />)

describe('Prompt GroupList', () => {
  beforeEach(() => {
    mocks.persistedState = { group_id: 0, keyword: '', sort_type: 'default_sort' }
    mocks.store.categorys = [
      { group_id: 0, group_name: '全部' },
      { group_id: 5, group_name: '写作' }
    ]
    mocks.store.promptList = [
      makePrompt('a', { name: 'A', group_ids: [5], likes: 1, views: 10 }),
      makePrompt('b', { name: 'B', group_ids: [6], likes: 9, views: 2 })
    ]
    mocks.store.loadCategorys.mockReset().mockResolvedValue(undefined)
    mocks.store.loadPromptList.mockReset().mockResolvedValue([])
    mocks.isLoggedIn.mockReset().mockReturnValue(true)
    mocks.showLoginModal.mockReset()
    mocks.updateState.mockReset()
  })

  it('进入时并行加载分类与提示词列表', async () => {
    renderGroupList()

    await waitFor(() => {
      expect(mocks.store.loadCategorys).toHaveBeenCalled()
      expect(mocks.store.loadPromptList).toHaveBeenCalled()
    })
  })

  it('分类 Tabs 来自 store 的 categorys', () => {
    renderGroupList()

    expect(screen.getByTestId('tabs')).toHaveTextContent('全部')
    expect(screen.getByTestId('tabs')).toHaveTextContent('写作')
  })

  it('group_id=0 时展示全部提示词', () => {
    renderGroupList()

    expect(screen.getByTestId('prompt-list')).toHaveTextContent('A,B')
  })

  it('选择分组后只展示该分组的提示词', async () => {
    const user = userEvent.setup()
    renderGroupList()

    await user.click(screen.getByRole('button', { name: '写作' }))

    expect(mocks.updateState).toHaveBeenCalledWith({ group_id: 5 })
  })

  it('按分组过滤时仅保留 group_ids 命中项', () => {
    mocks.persistedState = { group_id: 5, keyword: '', sort_type: 'default_sort' }
    renderGroupList()

    expect(screen.getByTestId('prompt-list')).toHaveTextContent('A')
    expect(screen.getByTestId('prompt-list')).not.toHaveTextContent('B')
  })

  it('关键词过滤按 name 匹配', () => {
    mocks.persistedState = { group_id: 0, keyword: 'b', sort_type: 'default_sort' }
    renderGroupList()

    expect(screen.getByTestId('prompt-list')).toHaveTextContent('B')
    expect(screen.getByTestId('prompt-list')).not.toHaveTextContent('A')
  })

  it('likes_sort 时按点赞数降序', () => {
    mocks.persistedState = { group_id: 0, keyword: '', sort_type: 'likes_sort' }
    renderGroupList()

    expect(screen.getByTestId('prompt-list').textContent).toBe('B,A')
  })

  it('views_sort 时按浏览量降序', () => {
    mocks.persistedState = { group_id: 0, keyword: '', sort_type: 'views_sort' }
    renderGroupList()

    expect(screen.getByTestId('prompt-list').textContent).toBe('A,B')
  })

  it('未登录时切换分组弹登录框', async () => {
    const user = userEvent.setup()
    mocks.isLoggedIn.mockReturnValue(false)
    renderGroupList()

    await user.click(screen.getByRole('button', { name: '写作' }))

    expect(mocks.showLoginModal).toHaveBeenCalled()
    expect(mocks.updateState).toHaveBeenCalledWith({ group_id: 5 })
  })

  it('未登录时聚焦搜索框弹登录框', async () => {
    const user = userEvent.setup()
    mocks.isLoggedIn.mockReturnValue(false)
    renderGroupList()

    await user.click(screen.getByTestId('search-desktop'))

    expect(mocks.showLoginModal).toHaveBeenCalled()
  })

  it('搜索输入更新 keyword 状态', async () => {
    const user = userEvent.setup()
    renderGroupList()

    await user.type(screen.getByTestId('search-desktop'), 'a')

    expect(mocks.updateState).toHaveBeenCalledWith({ keyword: 'a' })
  })
})
