/**
 * ToolkitList 组件单元测试
 *
 * 覆盖范围：按分组渲染标题与卡片、关键词高亮过滤、空状态、
 * 加载骨架屏、点击卡片打开链接（走权限检查）、
 * 移动端/无 hover 场景弹出底部操作面板。
 */

import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import ToolkitList from './List'

const mocks = vi.hoisted(() => ({
  linksStore: {
    categorys: [] as Array<{ group_id: number; group_name: string }>
  },
  shortcutsStore: {
    getShortcut: vi.fn(),
    addShortcut: vi.fn(),
    removeShortcut: vi.fn()
  },
  checkPermissionAsync: vi.fn(),
  useBasicLayout: vi.fn(),
  useMediaQuery: vi.fn(),
  openAccountDialog: vi.fn()
}))

vi.mock('@/stores/modules/links', () => ({
  useLinksStore: () => mocks.linksStore
}))

vi.mock('@/stores/modules/shortcuts', () => ({
  useShortcutsStore: () => mocks.shortcutsStore
}))

vi.mock('@/utils/permission', () => ({
  checkPermissionAsync: mocks.checkPermissionAsync
}))

vi.mock('@/hooks/useBasicLayout', () => ({
  useBasicLayout: () => mocks.useBasicLayout()
}))

vi.mock('@/hooks/useResponsive', () => ({
  useMediaQuery: () => mocks.useMediaQuery()
}))

vi.mock('@km/shared-components-react', () => ({
  Dropdown: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  SvgIcon: ({ name }: { name: string }) => <svg data-testid={`icon-${name}`} />
}))

vi.mock('./AccountDialog', async () => {
  const { forwardRef, useImperativeHandle } = await import('react')
  return {
    default: forwardRef(function AccountDialogMock(_props: unknown, ref: unknown) {
      useImperativeHandle(ref as never, () => ({ open: mocks.openAccountDialog, close: vi.fn() }))
      return <div data-testid="account-dialog" />
    })
  }
})

const openAccountDialog = mocks.openAccountDialog

const makeLink = (id: number, overrides: Record<string, unknown> = {}) => ({
  id,
  name: `工具 ${id}`,
  description: `描述 ${id}`,
  logo: '',
  url: `https://example.com/${id}`,
  group_id: 1,
  has_share_account: false,
  user_group_ids: [] as number[],
  ...overrides
})

const renderList = (props: Partial<React.ComponentProps<typeof ToolkitList>> = {}) =>
  render(<ToolkitList list={[]} {...props} />)

describe('ToolkitList', () => {
  beforeEach(() => {
    mocks.linksStore.categorys = [{ group_id: 1, group_name: '研发' }]
    mocks.shortcutsStore.getShortcut.mockReset()
    mocks.shortcutsStore.addShortcut.mockReset()
    mocks.shortcutsStore.removeShortcut.mockReset()
    mocks.checkPermissionAsync
      .mockReset()
      .mockImplementation(async ({ onClick }: { onClick?: () => void }) => {
        onClick?.()
        return true
      })
    mocks.useBasicLayout.mockReset().mockReturnValue({ isMdScreen: false, isInMobile: false })
    mocks.useMediaQuery.mockReset().mockReturnValue(false)
    openAccountDialog.mockReset()
  })

  describe('分组渲染', () => {
    it('渲染分组标题与组内卡片', () => {
      renderList({
        list: [makeLink(1), makeLink(2)]
      })

      expect(screen.getByRole('heading', { name: '研发' })).toBeInTheDocument()
      expect(screen.getByText('工具 1')).toBeInTheDocument()
      expect(screen.getByText('工具 2')).toBeInTheDocument()
    })

    it('没有内容的分组不渲染标题', () => {
      mocks.linksStore.categorys = [
        { group_id: 1, group_name: '研发' },
        { group_id: 2, group_name: '空分组' }
      ]
      renderList({ list: [makeLink(1, { group_id: 1 })] })

      expect(screen.getByRole('heading', { name: '研发' })).toBeInTheDocument()
      expect(screen.queryByRole('heading', { name: '空分组' })).not.toBeInTheDocument()
    })

    it('onlyAll 模式不渲染分组标题，直接平铺全部链接', () => {
      renderList({
        list: [makeLink(1, { group_id: 1 }), makeLink(2, { group_id: 2 })],
        onlyAll: true
      })

      expect(screen.queryByRole('heading')).not.toBeInTheDocument()
      expect(screen.getByText('工具 1')).toBeInTheDocument()
      expect(screen.getByText('工具 2')).toBeInTheDocument()
    })

    it('无数据时显示空状态', () => {
      renderList({ list: [] })

      expect(screen.getByText(t('common.no_data'))).toBeInTheDocument()
    })

    it('loading 时显示骨架屏且不渲染卡片', () => {
      const { container } = renderList({ list: [makeLink(1)], loading: true })

      expect(container.querySelectorAll('.animate-pulse')).toHaveLength(6)
      expect(screen.queryByText('工具 1')).not.toBeInTheDocument()
    })
  })

  describe('关键词过滤', () => {
    it('按 name 过滤并高亮匹配片段', () => {
      const { container } = renderList({
        list: [makeLink(1, { name: '内部工具' }), makeLink(2, { name: '外部服务' })],
        keyword: '工具'
      })

      // 高亮把文本拆成多个节点，用 textContent 断言
      expect(container.textContent).toContain('内部工具')
      expect(container.textContent).not.toContain('外部服务')
      // 匹配片段落进高亮 span
      expect(container.querySelector('.text-theme')).not.toBeNull()
    })

    it('按 description 过滤', () => {
      const { container } = renderList({
        list: [
          makeLink(1, { name: 'A', description: '可以做总结' }),
          makeLink(2, { name: 'B', description: '无关' })
        ],
        keyword: '总结'
      })

      expect(container.textContent).toContain('可以做总结')
      expect(container.textContent).not.toContain('无关')
    })

    it('关键词大小写不敏感', () => {
      const { container } = renderList({
        list: [makeLink(1, { name: 'ChatGPT Tool' })],
        keyword: 'chatgpt'
      })

      expect(container.textContent).toContain('ChatGPT Tool')
    })

    it('关键词含正则特殊字符时不抛错且不误匹配', () => {
      const { container } = renderList({
        list: [makeLink(1, { name: '工具 (v2)' })],
        keyword: '(v2'
      })

      expect(container.textContent).toContain('工具 (v2)')
    })

    it('关键词无命中时显示空状态', () => {
      renderList({
        list: [makeLink(1, { name: '内部工具' })],
        keyword: '不存在'
      })

      expect(screen.getByText(t('common.no_data'))).toBeInTheDocument()
    })
  })

  describe('访问交互', () => {
    it('点击卡片在 PC 端直接新开链接', async () => {
      const user = userEvent.setup()
      const openSpy = vi.spyOn(window, 'open').mockImplementation(() => null)
      renderList({ list: [makeLink(1)] })

      await user.click(screen.getByText('工具 1'))

      expect(openSpy).toHaveBeenCalledWith('https://example.com/1', '_blank')
      openSpy.mockRestore()
    })

    it('点击卡片走权限检查并带上资源信息', async () => {
      const user = userEvent.setup()
      const openSpy = vi.spyOn(window, 'open').mockImplementation(() => null)
      renderList({ list: [makeLink(1, { user_group_ids: [7] })] })

      await user.click(screen.getByText('工具 1'))

      expect(mocks.checkPermissionAsync).toHaveBeenCalledWith(
        expect.objectContaining({ groupIds: [7], resourceId: 1, resourceType: 'ai_link' })
      )
      openSpy.mockRestore()
    })

    it('权限检查未通过（onClick 未执行）时不打开链接', async () => {
      const user = userEvent.setup()
      const openSpy = vi.spyOn(window, 'open').mockImplementation(() => null)
      mocks.checkPermissionAsync.mockImplementation(async () => false)
      renderList({ list: [makeLink(1)] })

      await user.click(screen.getByText('工具 1'))

      expect(openSpy).not.toHaveBeenCalled()
      openSpy.mockRestore()
    })

    it('移动端且带共享账号时点击卡片弹出底部操作面板', async () => {
      const user = userEvent.setup()
      mocks.useBasicLayout.mockReturnValue({ isMdScreen: true, isInMobile: true })
      const { container } = renderList({ list: [makeLink(1, { has_share_account: true })] })

      await user.click(screen.getByText('工具 1'))

      const sheet = await waitFor(() => {
        const el = container.querySelector<HTMLElement>('.fixed.inset-0')
        expect(el).not.toBeNull()
        return el as HTMLElement
      })
      expect(
        within(sheet).getByRole('button', { name: t('toolbox.direct_access') })
      ).toBeInTheDocument()
      expect(
        within(sheet).getByRole('button', { name: t('toolbox.account_access') })
      ).toBeInTheDocument()
    })

    it('移动端点击直接访问按钮打开链接', async () => {
      const user = userEvent.setup()
      const openSpy = vi.spyOn(window, 'open').mockImplementation(() => null)
      mocks.useBasicLayout.mockReturnValue({ isMdScreen: true, isInMobile: true })
      const { container } = renderList({ list: [makeLink(1, { has_share_account: true })] })

      await user.click(screen.getByText('工具 1'))
      const sheet = await waitFor(() => {
        const el = container.querySelector<HTMLElement>('.fixed.inset-0')
        expect(el).not.toBeNull()
        return el as HTMLElement
      })
      await user.click(within(sheet).getByRole('button', { name: t('toolbox.direct_access') }))

      expect(openSpy).toHaveBeenCalledWith('https://example.com/1', '_blank')
      openSpy.mockRestore()
    })

    it('移动端点击账号访问按钮打开账号弹窗', async () => {
      const user = userEvent.setup()
      mocks.useBasicLayout.mockReturnValue({ isMdScreen: true, isInMobile: true })
      const { container } = renderList({ list: [makeLink(1, { has_share_account: true })] })

      await user.click(screen.getByText('工具 1'))
      const sheet = await waitFor(() => {
        const el = container.querySelector<HTMLElement>('.fixed.inset-0')
        expect(el).not.toBeNull()
        return el as HTMLElement
      })
      await user.click(within(sheet).getByRole('button', { name: t('toolbox.account_access') }))

      expect(openAccountDialog).toHaveBeenCalledWith(expect.objectContaining({ id: 1 }))
    })
  })
})
