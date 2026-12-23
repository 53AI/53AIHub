/**
 * PromptList 组件单元测试
 *
 * 覆盖范围：列表渲染、分组标签、浏览量、关键词高亮、空状态、
 * 加载骨架屏、点击跳转详情（带 group_id）、复制按钮按分组权限显示与复制内容。
 */

import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import PromptList from './List'

const mocks = vi.hoisted(() => ({
  navigate: vi.fn(),
  userGroupIds: [] as number[],
  checkPermissionAsync: vi.fn(),
  copyToClip: vi.fn(),
  messageSuccess: vi.fn()
}))

vi.mock('react-router-dom', async () => {
  const actual = await vi.importActual<typeof import('react-router-dom')>('react-router-dom')
  return {
    ...actual,
    useNavigate: () => mocks.navigate
  }
})

vi.mock('@/stores/modules/user', () => ({
  useUserStore: (selector?: (s: { info: { group_ids: number[] } }) => unknown) => {
    const state = { info: { group_ids: mocks.userGroupIds } }
    return selector ? selector(state) : state
  }
}))

vi.mock('@/utils/permission', () => ({
  checkPermissionAsync: mocks.checkPermissionAsync
}))

vi.mock('@km/shared-utils', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@km/shared-utils')>()
  return {
    ...actual,
    copyToClip: mocks.copyToClip
  }
})

vi.mock('antd', async () => {
  const actual = await vi.importActual<typeof import('antd')>('antd')
  return {
    ...actual,
    message: { ...actual.message, success: mocks.messageSuccess }
  }
})

vi.mock('@km/shared-components-react', () => ({
  SvgIcon: ({ name }: { name: string }) => <svg data-testid={`icon-${name}`} />,
  SafeImage: ({ alt }: { alt?: string }) => <div data-testid="safe-image">{alt}</div>
}))

const makePrompt = (overrides: Record<string, unknown> = {}) => ({
  prompt_id: 'p1',
  name: '代码审查',
  logo: '',
  content: '你是资深工程师，请审查下面的代码',
  description: '审查代码最佳实践',
  group_ids: [7],
  group_names: ['研发'],
  views: 12,
  ...overrides
})

const renderList = (props: Partial<React.ComponentProps<typeof PromptList>> = {}) =>
  render(<PromptList list={[]} {...props} />)

describe('PromptList', () => {
  beforeEach(() => {
    mocks.navigate.mockReset()
    mocks.userGroupIds = []
    mocks.checkPermissionAsync
      .mockReset()
      .mockImplementation(async ({ onClick }: { onClick?: () => void | Promise<void> }) => {
        await onClick?.()
        return true
      })
    mocks.copyToClip.mockReset().mockResolvedValue(true)
    mocks.messageSuccess.mockReset()
  })

  describe('渲染', () => {
    it('渲染名称、描述、分组标签和浏览量', () => {
      renderList({ list: [makePrompt()] })

      // 名称也出现在 title 属性上，用 heading 定位卡片标题元素
      expect(screen.getByRole('heading', { name: '代码审查' })).toBeInTheDocument()
      expect(screen.getByText('审查代码最佳实践')).toBeInTheDocument()
      expect(screen.getByText('研发')).toBeInTheDocument()
      expect(screen.getByText('12人浏览')).toBeInTheDocument()
    })

    it('views 缺失时显示 0 人浏览', () => {
      renderList({ list: [makePrompt({ views: undefined })] })

      expect(screen.getByText('0人浏览')).toBeInTheDocument()
    })

    it('无 group_names 时不渲染分组标签', () => {
      renderList({ list: [makePrompt({ group_names: [] })] })

      expect(screen.queryByText('研发')).not.toBeInTheDocument()
    })

    it('无数据时显示空状态', () => {
      renderList({ list: [] })

      expect(screen.getByText(t('common.no_data'))).toBeInTheDocument()
    })

    it('loading 时显示 6 个骨架屏且不渲染卡片', () => {
      const { container } = renderList({ list: [makePrompt()], loading: true })

      expect(container.querySelectorAll('.animate-pulse')).toHaveLength(6)
      expect(screen.queryByText('代码审查')).not.toBeInTheDocument()
    })
  })

  describe('关键词高亮', () => {
    it('关键词被包裹进高亮 span', () => {
      const { container } = renderList({
        list: [makePrompt({ name: '代码审查助手' })],
        keyword: '审查'
      })

      const highlighted = container.querySelector('.text-theme')
      expect(highlighted).not.toBeNull()
      expect(container.textContent).toContain('代码审查助手')
    })

    it('关键词含正则特殊字符时不抛错', () => {
      expect(() =>
        renderList({
          list: [makePrompt({ name: '工具 (v2)' })],
          keyword: '('
        })
      ).not.toThrow()
    })
  })

  describe('跳转详情', () => {
    it('点击卡片跳转 /prompt/:id', async () => {
      const user = userEvent.setup()
      renderList({ list: [makePrompt()] })

      await user.click(screen.getByRole('heading', { name: '代码审查' }))

      expect(mocks.navigate).toHaveBeenCalledWith('/prompt/p1')
    })

    it('groupId > 0 时跳转带上 group_id 查询参数', async () => {
      const user = userEvent.setup()
      renderList({ list: [makePrompt()], groupId: 7 })

      await user.click(screen.getByRole('heading', { name: '代码审查' }))

      expect(mocks.navigate).toHaveBeenCalledWith('/prompt/p1?group_id=7')
    })

    it('groupId 为 0 时跳转不带查询参数', async () => {
      const user = userEvent.setup()
      renderList({ list: [makePrompt()], groupId: 0 })

      await user.click(screen.getByRole('heading', { name: '代码审查' }))

      expect(mocks.navigate).toHaveBeenCalledWith('/prompt/p1')
    })
  })

  describe('复制按钮', () => {
    it('用户分组与提示词分组有交集时显示复制按钮', () => {
      mocks.userGroupIds = [7, 8]
      renderList({ list: [makePrompt()] })

      expect(screen.getByRole('button', { name: t('action.copy') })).toBeInTheDocument()
    })

    it('用户分组与提示词分组无交集时不显示复制按钮', () => {
      mocks.userGroupIds = [99]
      renderList({ list: [makePrompt()] })

      expect(screen.queryByRole('button', { name: t('action.copy') })).not.toBeInTheDocument()
    })

    it('用户未加入任何分组时不显示复制按钮', () => {
      mocks.userGroupIds = []
      renderList({ list: [makePrompt()] })

      expect(screen.queryByRole('button', { name: t('action.copy') })).not.toBeInTheDocument()
    })

    it('点击复制走权限检查并复制 content 内容，成功后提示', async () => {
      const user = userEvent.setup()
      mocks.userGroupIds = [7]
      renderList({ list: [makePrompt()] })

      await user.click(screen.getByRole('button', { name: t('action.copy') }))

      await waitFor(() => {
        expect(mocks.copyToClip).toHaveBeenCalledWith('你是资深工程师，请审查下面的代码')
      })
      expect(mocks.messageSuccess).toHaveBeenCalledWith(t('common.copied'))
      expect(mocks.checkPermissionAsync).toHaveBeenCalledWith(
        expect.objectContaining({ resourceId: 'p1', resourceType: 'prompt' })
      )
    })

    it('复制按钮不触发卡片跳转', async () => {
      const user = userEvent.setup()
      mocks.userGroupIds = [7]
      renderList({ list: [makePrompt()] })

      await user.click(screen.getByRole('button', { name: t('action.copy') }))

      await waitFor(() => expect(mocks.copyToClip).toHaveBeenCalled())
      expect(mocks.navigate).not.toHaveBeenCalled()
    })

    it('复制失败时不提示成功', async () => {
      const user = userEvent.setup()
      mocks.userGroupIds = [7]
      mocks.copyToClip.mockResolvedValue(false)
      renderList({ list: [makePrompt()] })

      await user.click(screen.getByRole('button', { name: t('action.copy') }))

      await waitFor(() => expect(mocks.copyToClip).toHaveBeenCalled())
      expect(mocks.messageSuccess).not.toHaveBeenCalled()
    })
  })

  describe('多卡片', () => {
    it('渲染多条并各自绑定自己的复制按钮', () => {
      mocks.userGroupIds = [7]
      renderList({
        list: [
          makePrompt({ prompt_id: 'p1', name: '提示词 A', group_ids: [7] }),
          makePrompt({ prompt_id: 'p2', name: '提示词 B', group_ids: [99] })
        ]
      })

      const cards = screen
        .getAllByRole('heading', { name: /^提示词 [AB]$/ })
        .map((el) => el.closest('.group') as HTMLElement)
      expect(cards).toHaveLength(2)
      // A 有权限显示复制，B 无权限不显示
      expect(within(cards[0]).getByRole('button', { name: t('action.copy') })).toBeInTheDocument()
      expect(
        within(cards[1]).queryByRole('button', { name: t('action.copy') })
      ).not.toBeInTheDocument()
    })
  })
})
