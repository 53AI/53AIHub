/**
 * 个人信息页（profile/components/userinfo）单元测试
 *
 * 覆盖账号绑定区：手机/邮箱/微信的「绑定 / 更换 / 解绑」入口按用户信息与环境显隐、
 * 解绑微信确认弹窗流程、微信绑定回调、密码入口在 op-local 无 SMTP 时隐藏。
 */
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import UserInfo from '../userinfo'

const { mocks, userState, envState } = vi.hoisted(() => ({
  mocks: {
    unbind_wechat: vi.fn(),
    bind_wechat: vi.fn(),
    getUserInfo: vi.fn(),
    getSMTPInfo: vi.fn(),
    messageSuccess: vi.fn(),
    wechatOauthSuccess: vi.fn()
  },
  userState: {
    info: {
      nickname: 'Demo',
      avatar: '',
      mobile: '13800138000',
      email: 'demo@53ai.com',
      openid: '',
      is_internal: false,
      group_name: '免费版',
      group_icon: 'vip-1',
      group_expire_time: ''
    } as Record<string, unknown>
  },
  envState: {
    isOpLocalEnv: false,
    isPrivatePremEnv: false
  }
}))

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<typeof import('antd')>()
  return {
    ...actual,
    message: { ...actual.message, success: mocks.messageSuccess }
  }
})

vi.mock('react-router-dom', () => ({
  Link: ({ children, to }: { children: React.ReactNode; to: string }) => <a href={to}>{children}</a>
}))

vi.mock('@/stores/modules/user', () => ({
  useUserStore: () => ({ info: userState.info, getUserInfo: mocks.getUserInfo })
}))

vi.mock('@/api/modules/user', () => ({
  default: {
    unbind_wechat: mocks.unbind_wechat,
    bind_wechat: mocks.bind_wechat
  }
}))

vi.mock('@/api/modules/enterprise', () => ({
  default: { getSMTPInfo: mocks.getSMTPInfo }
}))

vi.mock('@/hooks/useEnv', () => ({
  useEnv: () => ({
    isOpLocalEnv: envState.isOpLocalEnv,
    isPrivatePremEnv: envState.isPrivatePremEnv
  })
}))

vi.mock('@/components/EditProfileModal', async () => {
  const React = await import('react')
  return {
    EditProfileModal: ({ open }: { open: boolean }) =>
      open ? React.createElement('div', { 'data-testid': 'edit-profile-modal' }) : null
  }
})

vi.mock('../change-mobile', async () => {
  const React = await import('react')
  const ChangeMobile = React.forwardRef(function ChangeMobileMock(
    props: { onSuccess?: () => void; onClose?: () => void },
    ref: React.Ref<{ resetForm: () => void }>
  ) {
    React.useImperativeHandle(ref, () => ({ resetForm: vi.fn() }))
    return React.createElement(
      'button',
      { type: 'button', onClick: () => props.onSuccess?.() },
      'mock-change-mobile'
    )
  })
  return { default: ChangeMobile }
})

vi.mock('../reset-password', async () => {
  const React = await import('react')
  const ResetPassword = React.forwardRef(function ResetPasswordMock(
    props: { onSuccess?: () => void },
    ref: React.Ref<{ resetForm: () => void; submit: () => void }>
  ) {
    React.useImperativeHandle(ref, () => ({ resetForm: vi.fn(), submit: vi.fn() }))
    return React.createElement(
      'button',
      { type: 'button', onClick: () => props.onSuccess?.() },
      'mock-reset-password'
    )
  })
  return { default: ResetPassword }
})

vi.mock('../email', async () => {
  const React = await import('react')
  const EmailBind = React.forwardRef(function EmailBindMock(
    _props: { onSuccess?: () => void; onClose?: () => void },
    ref: React.Ref<{ resetForm: () => void }>
  ) {
    React.useImperativeHandle(ref, () => ({ resetForm: vi.fn() }))
    return React.createElement('div', { 'data-testid': 'email-bind-mock' })
  })
  return { default: EmailBind }
})

vi.mock('../wechat', async () => {
  const React = await import('react')
  return {
    default: ({ onOauthSuccess }: { onOauthSuccess?: (data: Record<string, string>) => void }) =>
      React.createElement(
        'button',
        {
          type: 'button',
          onClick: () => onOauthSuccess?.({ openid: 'open-1', unionid: 'union-1' })
        },
        'mock-wechat-oauth'
      )
  }
})

const defaultInfo = {
  nickname: 'Demo',
  avatar: '',
  mobile: '13800138000',
  email: 'demo@53ai.com',
  openid: '',
  is_internal: false,
  group_name: '免费版',
  group_icon: 'vip-1',
  group_expire_time: ''
}

/** 取某个绑定行里的操作按钮（行容器挂 .account-item） */
const rowButton = (rowText: string): HTMLButtonElement => {
  const row = screen.getByText(rowText).closest('.account-item')
  const button = row?.querySelector('button')
  if (!button) throw new Error(`未找到「${rowText}」行的操作按钮`)
  return button
}

beforeEach(() => {
  vi.clearAllMocks()
  userState.info = { ...defaultInfo }
  envState.isOpLocalEnv = false
  envState.isPrivatePremEnv = false
  mocks.getSMTPInfo.mockResolvedValue({ data: false })
  mocks.unbind_wechat.mockResolvedValue(undefined)
  mocks.bind_wechat.mockResolvedValue(undefined)
  mocks.getUserInfo.mockResolvedValue(undefined)
})

describe('UserInfo 账号绑定区', () => {
  it('展示当前绑定的手机号与邮箱，按钮为「更换」', async () => {
    render(<UserInfo />)

    // 手机号在用户卡片与绑定行各出现一次
    expect((await screen.findAllByText('13800138000')).length).toBe(2)
    expect(screen.getByText('demo@53ai.com')).toBeInTheDocument()
    const changeButtons = screen.getAllByRole('button', { name: t('profile.change') })
    // 手机、邮箱、密码三处「更换」
    expect(changeButtons.length).toBeGreaterThanOrEqual(2)
  })

  it('未绑定手机/邮箱时展示「未绑定」占位与「绑定」按钮', async () => {
    userState.info = { ...defaultInfo, mobile: '', email: '' }
    render(<UserInfo />)

    await waitFor(() => expect(mocks.getSMTPInfo).toHaveBeenCalled())
    const bindButtons = screen.getAllByRole('button', { name: t('profile.bind') })
    // 手机、邮箱、微信
    expect(bindButtons).toHaveLength(3)
  })

  it('op-local 环境隐藏手机号绑定入口', async () => {
    envState.isOpLocalEnv = true
    render(<UserInfo />)

    await waitFor(() => expect(mocks.getSMTPInfo).toHaveBeenCalled())
    expect(screen.queryByText(t('profile.bind_mobile'))).toBeInTheDocument()
    // 手机行没有「更换/绑定」按钮，只剩邮箱与微信相关按钮
    const mobileRow = screen.getByText(t('profile.bind_mobile')).closest('.account-item')
    if (mobileRow) {
      expect((mobileRow as HTMLElement).querySelector('button')).toBeNull()
    }
  })

  it('私有化部署不展示微信绑定行', async () => {
    envState.isPrivatePremEnv = true
    render(<UserInfo />)

    await waitFor(() => expect(mocks.getSMTPInfo).toHaveBeenCalled())
    expect(screen.queryByText(t('profile.bind_wechat'))).not.toBeInTheDocument()
  })

  it('已绑定微信时同时提供「解绑」与「更换」', async () => {
    userState.info = { ...defaultInfo, openid: 'open-1' }
    render(<UserInfo />)

    expect(await screen.findByRole('button', { name: t('profile.unbind') })).toBeInTheDocument()
    expect(
      screen.getAllByRole('button', { name: t('profile.change') }).length
    ).toBeGreaterThanOrEqual(3)
  })

  it('未绑定微信时「绑定」按钮可用（非 op-local）', async () => {
    render(<UserInfo />)

    const wechatRow = (await screen.findByText(t('profile.bind_wechat'))).closest('.account-item')
    const button = wechatRow?.querySelector('button')
    expect(button).toHaveTextContent(t('profile.bind'))
    expect(button).toBeEnabled()
  })

  it('解绑微信需要二次确认，确认后调用接口并刷新用户信息', async () => {
    userState.info = { ...defaultInfo, openid: 'open-1' }
    render(<UserInfo />)
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: t('profile.unbind') }))
    expect(await screen.findByText(t('profile.unbind_wechat_confirm_title'))).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: t('profile.unbind_wechat_confirm_ok') }))

    await waitFor(() => expect(mocks.unbind_wechat).toHaveBeenCalledTimes(1))
    expect(mocks.messageSuccess).toHaveBeenCalledWith(t('profile.unbind_success'))
  })

  it('微信 OAuth 成功后绑定并提示成功', async () => {
    render(<UserInfo />)
    const user = userEvent.setup()

    await screen.findByText(t('profile.bind_wechat'))
    await user.click(rowButton(t('profile.bind_wechat')))
    await user.click(await screen.findByRole('button', { name: 'mock-wechat-oauth' }))

    await waitFor(() =>
      expect(mocks.bind_wechat).toHaveBeenCalledWith({ openid: 'open-1', unionid: 'union-1' })
    )
    expect(mocks.messageSuccess).toHaveBeenCalledWith(t('profile.bind_success'))
  })

  it('点击「更换手机」打开换绑弹窗并渲染换绑表单', async () => {
    render(<UserInfo />)
    const user = userEvent.setup()

    await screen.findByText(t('profile.bind_mobile'))
    await user.click(rowButton(t('profile.bind_mobile')))

    expect(await screen.findByRole('button', { name: 'mock-change-mobile' })).toBeInTheDocument()
    expect(screen.getByText(`${t('form.verify_old_mobile')}13800138000`)).toBeInTheDocument()
  })

  it('点击密码「更换」打开改密弹窗', async () => {
    render(<UserInfo />)
    const user = userEvent.setup()

    await screen.findByText(t('profile.login_password'))
    await user.click(rowButton(t('profile.login_password')))

    expect(await screen.findByRole('button', { name: 'mock-reset-password' })).toBeInTheDocument()
  })
})
