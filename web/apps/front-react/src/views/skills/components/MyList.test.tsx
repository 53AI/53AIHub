/**
 * 技能库「我的技能」MyList 组件单元测试
 *
 * 覆盖范围：进入时加载我的技能、排序切换透传给 SkillList、
 * 搜索关键词过滤、loading 态透传。
 */

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import MyList from './MyList'

const mocks = vi.hoisted(() => ({
  store: {
    mySkillList: [] as Array<Record<string, unknown>>,
    mySkillLoading: false,
    loadMySkillList: vi.fn()
  }
}))

vi.mock('@/stores/modules/skills', () => ({
  useSkillsStore: () => mocks.store
}))

vi.mock('@/stores/modules/enterprise', () => ({
  useIsSoftStyle: () => false
}))

vi.mock('@km/shared-components-react', () => ({
  Search: ({
    value,
    onDebouncedChange
  }: {
    value: string
    onDebouncedChange?: (v: string) => void
  }) => (
    <input
      data-testid="search-desktop"
      value={value}
      onChange={(e) => onDebouncedChange?.(e.target.value)}
    />
  )
}))

vi.mock('./SkillList', () => ({
  default: ({
    list,
    keyword,
    sort,
    loading
  }: {
    list: Array<Record<string, unknown>>
    keyword?: string
    sort?: string
    loading?: boolean
  }) => (
    <div
      data-testid="skill-list"
      data-keyword={keyword}
      data-sort={sort}
      data-loading={String(loading)}
    >
      {list.length}
    </div>
  )
}))

const makeSkill = (id: string, overrides: Record<string, unknown> = {}) => ({
  id,
  display_name: `技能 ${id}`,
  skill_name: `skill-${id}`,
  description: '描述',
  created_time: 0,
  updated_time: 0,
  ...overrides
})

describe('MyList', () => {
  beforeEach(() => {
    mocks.store.mySkillList = [makeSkill('a')]
    mocks.store.mySkillLoading = false
    mocks.store.loadMySkillList.mockReset().mockResolvedValue([])
  })

  it('进入时强制重新加载我的技能', async () => {
    render(<MyList />)

    await waitFor(() => expect(mocks.store.loadMySkillList).toHaveBeenCalledWith(true))
  })

  it('把 store 的列表传给 SkillList', () => {
    render(<MyList />)

    expect(screen.getByTestId('skill-list')).toHaveTextContent('1')
  })

  it('默认按创建时间排序', () => {
    render(<MyList />)

    expect(screen.getByTestId('skill-list')).toHaveAttribute('data-sort', 'created_time')
  })

  it('loading 态透传给 SkillList', () => {
    mocks.store.mySkillLoading = true
    render(<MyList />)

    expect(screen.getByTestId('skill-list')).toHaveAttribute('data-loading', 'true')
  })

  it('搜索输入更新传给 SkillList 的关键词', async () => {
    const user = userEvent.setup()
    render(<MyList />)

    await user.type(screen.getByTestId('search-desktop'), '会议')

    expect(screen.getByTestId('skill-list')).toHaveAttribute('data-keyword', '会议')
  })

  it('切换排序下拉后更新传给 SkillList 的排序字段', async () => {
    const user = userEvent.setup()
    render(<MyList />)

    // antd 6 Select 的可展开元素是内部的 combobox input
    await user.click(screen.getByRole('combobox'))
    const option = await screen.findByText(t('agent.sort_by_updated_time'))
    await user.click(option)

    expect(screen.getByTestId('skill-list')).toHaveAttribute('data-sort', 'updated_time')
  })
})
