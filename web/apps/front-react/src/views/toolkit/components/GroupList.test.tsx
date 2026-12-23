/**
 * Toolkit GroupList 组件单元测试
 *
 * 覆盖范围：分类 Tabs、分组过滤联动 ListView、关键词搜索、切换分组后的
 * 滚动定位、未登录时弹登录框、进入时并行加载分类与链接。
 */

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { GroupList } from './GroupList'

const mocks = vi.hoisted(() => ({
  store: {
    categorys: [] as Array<{ group_id: number; group_name: string }>,
    links: [] as Array<Record<string, unknown>>,
    loadCategorys: vi.fn(),
    loadLinks: vi.fn()
  },
  isLoggedIn: vi.fn(),
  showLoginModal: vi.fn(),
  updateState: vi.fn(),
  scrollToElement: vi.fn(),
  persistedState: {} as Record<string, unknown>
}))

vi.mock('@/stores/modules/links', () => ({
  useLinksStore: () => mocks.store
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

vi.mock('@/hooks/useBasicLayout', () => ({
  useBasicLayout: () => ({ isMdScreen: false, isInMobile: false })
}))

vi.mock('@km/shared-utils', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@km/shared-utils')>()
  return { ...actual, scrollToElement: mocks.scrollToElement }
})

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

vi.mock('./List', () => ({
  default: ({ list, keyword }: { list: Array<{ id: number; name: string }>; keyword?: string }) => (
    <div data-testid="toolkit-list" data-keyword={keyword}>
      {list.map((item) => item.name).join(',')}
    </div>
  )
}))

const makeLink = (id: number, overrides: Record<string, unknown> = {}) => ({
  id,
  name: `工具 ${id}`,
  description: '描述',
  url: `https://example.com/${id}`,
  group_id: 1,
  ...overrides
})

const renderGroupList = () => render(<GroupList enableUrlSync />)

describe('Toolkit GroupList', () => {
  beforeEach(() => {
    mocks.persistedState = { group_id: 0, keyword: '' }
    mocks.store.categorys = [
      { group_id: 0, group_name: '全部' },
      { group_id: 1, group_name: '研发' },
      { group_id: 2, group_name: '运营' }
    ]
    mocks.store.links = [makeLink(1, { group_id: 1 }), makeLink(2, { group_id: 2 })]
    mocks.store.loadCategorys.mockReset().mockResolvedValue(undefined)
    mocks.store.loadLinks.mockReset().mockResolvedValue(undefined)
    mocks.isLoggedIn.mockReset().mockReturnValue(true)
    mocks.showLoginModal.mockReset()
    mocks.updateState.mockReset()
    mocks.scrollToElement.mockReset()
  })

  it('进入时并行加载分类与链接', async () => {
    renderGroupList()

    await waitFor(() => {
      expect(mocks.store.loadCategorys).toHaveBeenCalled()
      expect(mocks.store.loadLinks).toHaveBeenCalled()
    })
  })

  it('分类 Tabs 来自 store 的 categorys', () => {
    renderGroupList()

    const tabs = screen.getByTestId('tabs')
    expect(tabs).toHaveTextContent('全部')
    expect(tabs).toHaveTextContent('研发')
    expect(tabs).toHaveTextContent('运营')
  })

  it('group_id=0 时把全部链接传给列表', () => {
    renderGroupList()

    expect(screen.getByTestId('toolkit-list')).toHaveTextContent('工具 1,工具 2')
  })

  it('选择分组后只把该分组的链接传给列表', () => {
    mocks.persistedState = { group_id: 1, keyword: '' }
    renderGroupList()

    expect(screen.getByTestId('toolkit-list')).toHaveTextContent('工具 1')
    expect(screen.getByTestId('toolkit-list')).not.toHaveTextContent('工具 2')
  })

  it('切换分组更新 group_id 并按分组锚点滚动定位', async () => {
    const user = userEvent.setup()
    renderGroupList()

    await user.click(screen.getByRole('button', { name: '研发' }))

    expect(mocks.updateState).toHaveBeenCalledWith({ group_id: 1 })
    expect(mocks.scrollToElement).toHaveBeenCalledWith('#group_1', expect.any(Number))
  })

  it('未登录时切换分组弹登录框但仍更新状态', async () => {
    const user = userEvent.setup()
    mocks.isLoggedIn.mockReturnValue(false)
    renderGroupList()

    await user.click(screen.getByRole('button', { name: '研发' }))

    expect(mocks.showLoginModal).toHaveBeenCalled()
    expect(mocks.updateState).toHaveBeenCalledWith({ group_id: 1 })
  })

  it('未登录时聚焦搜索框弹登录框', async () => {
    const user = userEvent.setup()
    mocks.isLoggedIn.mockReturnValue(false)
    renderGroupList()

    await user.click(screen.getByTestId('search-desktop'))

    expect(mocks.showLoginModal).toHaveBeenCalled()
  })

  it('搜索框展示当前关键词并把关键词透传给列表', () => {
    mocks.persistedState = { group_id: 0, keyword: '研发' }
    renderGroupList()

    expect(screen.getByTestId('search-desktop')).toHaveValue('研发')
    expect(screen.getByTestId('toolkit-list')).toHaveAttribute('data-keyword', '研发')
  })

  it('搜索输入更新 keyword 状态', async () => {
    const user = userEvent.setup()
    renderGroupList()

    await user.type(screen.getByTestId('search-desktop'), 'x')

    expect(mocks.updateState).toHaveBeenCalledWith({ keyword: 'x' })
  })
})
