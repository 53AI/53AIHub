/**
 * 前台登录弹窗（LoginModal）单元测试
 *
 * 覆盖范围：弹窗开关、密码登录 / 短信登录 / 微信绑定手机号三条提交路径、
 * 表单校验、登录错误分支（403 锁定 / 账号不存在）、密码安全策略弹窗、
 * 以及按环境（op-local / 私有化 / 企微安装）过滤登录方式。
 */

import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import LoginModal, { type LoginModalRef } from '../index'

const { mocks, envState } = vi.hoisted(() => ({
  mocks: {
    login: vi.fn(),
    smsLogin: vi.fn(),
    bindWechat: vi.fn(),
    wechatLogin: vi.fn(),
    register: vi.fn(),
    loadAgentList: vi.fn(),
    openChangePasswordModal: vi.fn(),
    getSMTPInfo: vi.fn(),
    sendcode: vi.fn(),
    messageSuccess: vi.fn(),
    messageError: vi.fn(),
    messageWarning: vi.fn()
  },
  envState: {
    isOpLocalEnv: false,
    isPrivatePremEnv: false,
    isInstallWecom: false,
    isEnterprise: false,
    codeCount: 0,
    sending: false
  }
}))

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<typeof import('antd')>()
  return {
    ...actual,
    message: {
      ...actual.message,
      success: mocks.messageSuccess,
      error: mocks.messageError,
      warning: mocks.messageWarning
    }
  }
})

vi.mock('@/stores/modules/user', () => ({
  useUserStore: () => ({
    login: mocks.login,
    sms_login: mocks.smsLogin,
    bind_wechat: mocks.bindWechat,
    wechat_login: mocks.wechatLogin,
    register: mocks.register
  })
}))

vi.mock('@/stores/modules/agent', () => ({
  useAgentStore: () => ({ loadAgentList: mocks.loadAgentList })
}))

vi.mock('@/stores/modules/enterprise', () => ({
  useEnterpriseStore: () => ({
    is_install_wecom: envState.isInstallWecom,
    is_enterprise: envState.isEnterprise
  })
}))

vi.mock('@/hooks/useEnv', () => ({
  useEnv: () => ({
    isOpLocalEnv: envState.isOpLocalEnv,
    isPrivatePremEnv: envState.isPrivatePremEnv
  })
}))

vi.mock('@/hooks/useMobile', () => ({
  useMobile: () => ({
    sendcode: mocks.sendcode,
    codeRule: {},
    codeCount: envState.codeCount,
    sending: envState.sending,
    code: ''
  })
}))

vi.mock('@/utils/config', () => ({
  getPublicPath: (path: string) => path
}))

vi.mock('@/utils/version', () => ({
  checkVersion: () => true
}))

vi.mock('@/api/modules/enterprise', () => ({
  default: { getSMTPInfo: mocks.getSMTPInfo }
}))

vi.mock('@/components/ChangePasswordModal', () => ({
  openChangePasswordModal: mocks.openChangePasswordModal
}))

vi.mock('../register', async () => {
  const React = await import('react')
  return {
    default: () => React.createElement('div', { 'data-testid': 'register-mock' })
  }
})

vi.mock('../forgetPassword', async () => {
  const React = await import('react')
  const ForgetPassword = React.forwardRef(function ForgetPasswordMock(_props, ref) {
    React.useImperativeHandle(ref, () => ({ sendCode: vi.fn() }))
    return React.createElement('div', { 'data-testid': 'forget-password-mock' })
  })
  return { default: ForgetPassword }
})

vi.mock('../wechat', async () => {
  const React = await import('react')
  return {
    default: ({
      onSuccess
    }: {
      onSuccess?: (data: { openid: string; unionid: string; nickname: string }) => void
    }) =>
      React.createElement(
        'button',
        {
          type: 'button',
          onClick: () => onSuccess?.({ openid: 'open-1', unionid: 'union-1', nickname: 'wx' })
        },
        'wechat-oauth-success'
      )
  }
})

vi.mock('../wecom', async () => {
  const React = await import('react')
  return {
    default: () => React.createElement('div', { 'data-testid': 'wecom-login-mock' })
  }
})

vi.mock('../policy', async () => {
  const React = await import('react')
  return {
    default: () => React.createElement('span', { 'data-testid': 'policy-mock' })
  }
})

function setup(props: { onLogin?: () => void; onClose?: () => void } = {}) {
  const ref = createRef<LoginModalRef>()
  render(<LoginModal ref={ref} {...props} />)
  return { ref }
}

async function openModal(
  ref: React.RefObject<LoginModalRef>,
  data?: {
    way?: 'password_login' | 'message_login' | 'wechat_login' | 'wecom_login' | 'bind_mobile'
    openid?: string
    unionid?: string
  }
): Promise<void> {
  await act(async () => {
    ref.current?.open(data)
  })
}

const submitButtonName = (key: 'action.login' | 'action.ok') =>
  new RegExp(`^${t(key).replace(/\s/g, '')}$`, 'i')

/** VerifyCodeField 的 label 关联到 Space.Compact（非可标注元素），改用 placeholder 定位输入框 */
const verifyCodePlaceholder = () => t('form.input_placeholder') + t('form.verify_code')

const findLoginTitle = (way: 'password_login' | 'message_login') =>
  screen.findByRole('heading', { name: t(`login.${way}_title`) })

async function fillAndSubmitPassword(username: string, password: string): Promise<void> {
  const user = userEvent.setup()
  await user.type(await screen.findByLabelText(t('form.account')), username)
  await user.type(screen.getByLabelText(t('form.password')), password)
  await user.click(screen.getByRole('button', { name: submitButtonName('action.login') }))
}

beforeEach(() => {
  vi.clearAllMocks()
  envState.isOpLocalEnv = false
  envState.isPrivatePremEnv = false
  envState.isInstallWecom = false
  envState.isEnterprise = false
  envState.codeCount = 0
  envState.sending = false
  mocks.login.mockResolvedValue({})
  mocks.smsLogin.mockResolvedValue(undefined)
  mocks.bindWechat.mockResolvedValue(undefined)
  mocks.wechatLogin.mockResolvedValue({})
  mocks.getSMTPInfo.mockResolvedValue({ data: false })
  localStorage.clear()
})

describe('LoginModal', () => {
  it('未调用 open 时不渲染登录表单', () => {
    setup()
    expect(screen.queryByLabelText(t('form.password'))).not.toBeInTheDocument()
  })

  it('open 后展示密码登录表单与标题', async () => {
    const { ref } = setup()
    await openModal(ref)

    expect(await findLoginTitle('password_login')).toBeInTheDocument()
    expect(screen.getByLabelText(t('form.account'))).toBeInTheDocument()
    expect(screen.getByLabelText(t('form.password'))).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: submitButtonName('action.login') })
    ).toBeInTheDocument()
  })

  it('空表单提交只提示必填，不发起登录请求', async () => {
    const { ref } = setup()
    await openModal(ref)
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: submitButtonName('action.login') }))

    expect(
      await screen.findByText(t('form.input_placeholder') + t('form.account'))
    ).toBeInTheDocument()
    expect(mocks.login).not.toHaveBeenCalled()
  })

  it('密码登录成功：调用 login、加载 agent 列表并触发 onLogin', async () => {
    const onLogin = vi.fn()
    const { ref } = setup({ onLogin })
    await openModal(ref)
    await fillAndSubmitPassword('demo@53ai.com', 'secret')

    await waitFor(() =>
      expect(mocks.login).toHaveBeenCalledWith({ username: 'demo@53ai.com', password: 'secret' })
    )
    expect(mocks.loadAgentList).toHaveBeenCalledTimes(1)
    expect(onLogin).toHaveBeenCalledTimes(1)
  })

  it('返回 must_change_password 时弹出强制修改密码（带原因）', async () => {
    mocks.login.mockResolvedValue({ must_change_password: true, change_reason: 'first_login' })
    const { ref } = setup()
    await openModal(ref)
    await fillAndSubmitPassword('demo@53ai.com', 'secret')

    await waitFor(() =>
      expect(mocks.openChangePasswordModal).toHaveBeenCalledWith({
        mustChange: true,
        reason: 'first_login'
      })
    )
  })

  it('返回 need_change_password_tip 时弹出到期提醒', async () => {
    mocks.login.mockResolvedValue({ need_change_password_tip: true })
    const { ref } = setup()
    await openModal(ref)
    await fillAndSubmitPassword('demo@53ai.com', 'secret')

    await waitFor(() =>
      expect(mocks.openChangePasswordModal).toHaveBeenCalledWith({
        mustChange: false,
        reason: 'expiring'
      })
    )
  })

  it('返回 weak_password_tip 时弹出弱密码提醒', async () => {
    mocks.login.mockResolvedValue({ weak_password_tip: true })
    const { ref } = setup()
    await openModal(ref)
    await fillAndSubmitPassword('demo@53ai.com', 'secret')

    await waitFor(() =>
      expect(mocks.openChangePasswordModal).toHaveBeenCalledWith({
        mustChange: false,
        reason: 'weak'
      })
    )
  })

  it('403 错误提示账号已锁定', async () => {
    mocks.login.mockRejectedValue({ response: { status: 403, data: { message: '' } } })
    const { ref } = setup()
    await openModal(ref)
    await fillAndSubmitPassword('demo@53ai.com', 'secret')

    await waitFor(() =>
      expect(mocks.messageError).toHaveBeenCalledWith('密码错误次数过多，账号已被锁定')
    )
  })

  it('账号不存在（record not found）时提示先注册', async () => {
    mocks.login.mockRejectedValue({
      response: { status: 400, data: { message: 'record not found' } }
    })
    const { ref } = setup()
    await openModal(ref)
    await fillAndSubmitPassword('demo@53ai.com', 'secret')

    await waitFor(() =>
      expect(mocks.messageWarning).toHaveBeenCalledWith(t('status.not_found_account'))
    )
  })

  it('op-local 且未开 SMTP：账号不存在时自动注册并直接登录', async () => {
    envState.isOpLocalEnv = true
    mocks.login.mockRejectedValue({
      response: { status: 400, data: { message: 'record not found' } }
    })
    mocks.getSMTPInfo.mockResolvedValue({ data: false })
    const { ref } = setup()
    await openModal(ref)
    await fillAndSubmitPassword('newuser@53ai.com', 'secret')

    await waitFor(() =>
      expect(mocks.register).toHaveBeenCalledWith({
        username: 'newuser@53ai.com',
        password: 'secret'
      })
    )
    expect(mocks.messageSuccess).toHaveBeenCalledWith(t('status.login_success'))
    expect(mocks.loadAgentList).toHaveBeenCalled()
  })

  it('op-local 但已开 SMTP：账号不存在时仍提示先注册（不自动注册）', async () => {
    envState.isOpLocalEnv = true
    mocks.login.mockRejectedValue({
      response: { status: 400, data: { message: 'record not found' } }
    })
    mocks.getSMTPInfo.mockResolvedValue({ data: true })
    const { ref } = setup()
    await openModal(ref)
    await fillAndSubmitPassword('newuser@53ai.com', 'secret')

    await waitFor(() =>
      expect(mocks.messageWarning).toHaveBeenCalledWith(t('status.not_found_account'))
    )
    expect(mocks.register).not.toHaveBeenCalled()
  })

  it('切换到短信登录：隐藏密码框、展示手机号与验证码，提交走 sms_login', async () => {
    const { ref } = setup()
    await openModal(ref)
    const user = userEvent.setup()

    await user.click(await screen.findByText(t('login.message_login')))

    expect(await findLoginTitle('message_login')).toBeInTheDocument()
    expect(screen.queryByLabelText(t('form.password'))).not.toBeInTheDocument()
    await user.type(screen.getByLabelText(t('form.mobile')), '13800138000')
    await user.type(screen.getByPlaceholderText(verifyCodePlaceholder()), '1234')
    await user.click(screen.getByRole('button', { name: submitButtonName('action.login') }))

    await waitFor(() =>
      expect(mocks.smsLogin).toHaveBeenCalledWith({ mobile: '13800138000', verify_code: '1234' })
    )
  })

  it('op-local 环境只保留密码登录且不展示其他登录方式', async () => {
    envState.isOpLocalEnv = true
    const { ref } = setup()
    await openModal(ref)

    expect(await screen.findByLabelText(t('form.password'))).toBeInTheDocument()
    expect(screen.queryByText(t('login.other_login_way'))).not.toBeInTheDocument()
  })

  it('私有化环境只提供密码登录与短信登录', async () => {
    envState.isPrivatePremEnv = true
    const { ref } = setup()
    await openModal(ref)

    // 标题与底部登录方式列表都会出现同一文案，这里只断言存在/不存在
    expect((await screen.findAllByText(t('login.password_login_title'))).length).toBeGreaterThan(0)
    expect(screen.getAllByText(t('login.message_login')).length).toBeGreaterThan(0)
    expect(screen.queryByText(t('login.wechat_login'))).not.toBeInTheDocument()
  })

  it('未安装企微时不展示企微登录入口', async () => {
    const { ref } = setup()
    await openModal(ref)

    expect(await screen.findByText(t('login.wechat_login'))).toBeInTheDocument()
    expect(screen.queryByText(t('login.wecom_login'))).not.toBeInTheDocument()
  })

  it('安装企微后展示企微登录入口', async () => {
    envState.isInstallWecom = true
    const { ref } = setup()
    await openModal(ref)

    expect(await screen.findByText(t('login.wecom_login'))).toBeInTheDocument()
  })

  it('微信回调成功时调用 wechat_login 并提示已登录', async () => {
    mocks.wechatLogin.mockResolvedValue({})
    const { ref } = setup()
    await openModal(ref)
    const user = userEvent.setup()

    await user.click(await screen.findByText(t('login.wechat_login')))
    await user.click(screen.getByRole('button', { name: 'wechat-oauth-success' }))

    await waitFor(() => expect(mocks.wechatLogin).toHaveBeenCalledWith({ unionid: 'union-1' }))
    expect(mocks.loadAgentList).toHaveBeenCalledTimes(1)
  })

  it('微信登录失败时进入绑定手机号流程并提交 bind_wechat', async () => {
    mocks.wechatLogin.mockRejectedValue(new Error('not bound'))
    const { ref } = setup()
    await openModal(ref, { way: 'wechat_login', openid: 'open-1', unionid: 'union-1' })
    const user = userEvent.setup()

    expect(await screen.findByText(t('login.bind_mobile'))).toBeInTheDocument()
    await user.type(screen.getByLabelText(t('form.mobile')), '13800138000')
    await user.type(screen.getByPlaceholderText(verifyCodePlaceholder()), '1234')
    await user.click(screen.getByRole('button', { name: submitButtonName('action.ok') }))

    await waitFor(() =>
      expect(mocks.bindWechat).toHaveBeenCalledWith({
        mobile: '13800138000',
        verify_code: '1234',
        openid: 'open-1',
        unionid: 'union-1',
        nickname: undefined
      })
    )
  })

  it('监听 open-login-modal 事件打开弹窗', async () => {
    setup()
    await act(async () => {
      window.dispatchEvent(new CustomEvent('open-login-modal'))
    })

    expect(await screen.findByLabelText(t('form.password'))).toBeInTheDocument()
  })

  it('非企业版展示注册与忘记密码入口', async () => {
    const { ref } = setup()
    await openModal(ref)

    expect(
      await screen.findByRole('button', { name: t('action.user_register') })
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: t('action.forget_password') })).toBeInTheDocument()
  })
})
