/**
 * 个人信息页（views/profile/userInfo）单元测试
 *
 * 覆盖：「退出登录」入口调用 store.logout 并提示成功、企业信息刷新、
 * 用户信息子组件懒加载渲染。
 */
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

const { mocks } = vi.hoisted(() => ({
  mocks: {
    logout: vi.fn(),
    loadInfo: vi.fn(),
    messageSuccess: vi.fn()
  }
}))

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<typeof import('antd')>()
  return {
    ...actual,
    message: { ...actual.message, success: mocks.messageSuccess }
  }
})

vi.mock('@/stores/modules/user', () => ({
  useUserStore: () => ({ logout: mocks.logout })
}))

vi.mock('@/stores/modules/enterprise', () => ({
  useEnterpriseStore: () => ({ loadInfo: mocks.loadInfo })
}))

// 懒加载子组件较重（含账号绑定区），这里只验证它被挂载
vi.mock('../../components/userinfo', async () => {
  const React = await import('react')
  return {
    default: () => React.createElement('div', { 'data-testid': 'userinfo-mock' })
  }
})

import { ProfileView } from '../index'

beforeEach(() => {
  vi.clearAllMocks()
  mocks.logout.mockResolvedValue(undefined)
})

describe('ProfileView', () => {
  it('挂载时刷新企业信息并渲染用户信息子组件', async () => {
    render(<ProfileView />)

    expect(await screen.findByTestId('userinfo-mock')).toBeInTheDocument()
    expect(mocks.loadInfo).toHaveBeenCalledTimes(1)
    expect(screen.getByText(t('profile.user_info'))).toBeInTheDocument()
  })

  it('点击「退出登录」调用 store.logout 并提示已退出', async () => {
    render(<ProfileView />)
    const user = userEvent.setup()

    await user.click(screen.getByText(t('action.logout')))

    await waitFor(() => expect(mocks.logout).toHaveBeenCalledTimes(1))
    expect(mocks.messageSuccess).toHaveBeenCalledWith(t('status.logout_success'))
  })
})
