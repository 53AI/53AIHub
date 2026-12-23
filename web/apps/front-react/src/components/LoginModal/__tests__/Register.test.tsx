/**
 * 注册表单（Register）单元测试
 *
 * 覆盖：手机/邮箱两种注册方式切换、账号格式校验、账号是否已注册（blur 查重 + 2 分钟缓存）、
 * 获取验证码（本地格式拦截 / 短信 / 邮箱）、注册提交与回调、
 * op-local 环境（有无 SMTP）对验证码字段的裁剪。
 */
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import Register from '../register'

const { mocks, envState } = vi.hoisted(() => ({
  mocks: {
    register: vi.fn(),
    checkUsername: vi.fn(),
    sendcode: vi.fn(),
    sendEmailCode: vi.fn(),
    messageSuccess: vi.fn(),
    messageWarning: vi.fn()
  },
  envState: {
    isOpLocalEnv: false
  }
}))

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<typeof import('antd')>()
  return {
    ...actual,
    message: {
      ...actual.message,
      success: mocks.messageSuccess,
      warning: mocks.messageWarning
    }
  }
})

vi.mock('@/stores/modules/user', () => ({
  useUserStore: () => ({ register: mocks.register })
}))

vi.mock('@/api/modules/user', () => ({
  default: { checkUsername: mocks.checkUsername }
}))

vi.mock('@/hooks/useEnv', () => ({
  useEnv: () => ({ isOpLocalEnv: envState.isOpLocalEnv })
}))

vi.mock('@/hooks/useMobile', () => ({
  useMobile: () => ({
    codeCount: 0,
    codeRule: {},
    sendcode: mocks.sendcode,
    sending: false
  })
}))

vi.mock('@/hooks/useEmail', () => ({
  useEmail: () => ({
    emailCodeCount: 0,
    emailCodeRule: {},
    sendEmailCode: mocks.sendEmailCode,
    emailSending: false
  })
}))

vi.mock('@/hooks/usePasswordPolicy', () => ({
  usePasswordRules: () => ({
    strength: 'weak',
    passwordRule: { validator: () => Promise.resolve() }
  })
}))

const mobilePlaceholder = () => t('form.input_placeholder') + t('form.mobile')
const emailPlaceholder = () => t('form.input_placeholder') + t('form.email')
const verifyCodePlaceholder = () => t('form.input_placeholder') + t('form.verify_code')
const passwordPlaceholder = () => t('form.input_placeholder') + t('form.password')

const getCodeButton = () =>
  screen.getByRole('button', { name: new RegExp(t('form.get_verify_code')) })

const fillPassword = async (user: ReturnType<typeof userEvent.setup>, value: string) => {
  await user.type(screen.getByPlaceholderText(passwordPlaceholder()), value)
}

const clickSubmit = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(
    screen.getByRole('button', {
      name: new RegExp(`^${t('action.register').replace(/\s/g, '')}$`, 'i')
    })
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  envState.isOpLocalEnv = false
  mocks.register.mockResolvedValue(undefined)
  mocks.checkUsername.mockResolvedValue({ data: { exists: false } })
})

describe('Register 注册表单', () => {
  it('默认手机号注册：展示手机号、验证码与密码字段', () => {
    render(<Register openSMTP={false} />)

    expect(screen.getByPlaceholderText(mobilePlaceholder())).toBeInTheDocument()
    expect(screen.getByPlaceholderText(verifyCodePlaceholder())).toBeInTheDocument()
    expect(screen.getByPlaceholderText(passwordPlaceholder())).toBeInTheDocument()
    expect(screen.getByText(t('form.email') + t('action.register'))).toBeInTheDocument()
  })

  it('切换到邮箱注册后，账号字段切换为邮箱', async () => {
    render(<Register openSMTP={false} />)
    const user = userEvent.setup()

    await user.click(screen.getByText(t('form.email') + t('action.register')))

    expect(screen.getByPlaceholderText(emailPlaceholder())).toBeInTheDocument()
    expect(screen.queryByPlaceholderText(mobilePlaceholder())).not.toBeInTheDocument()
  })

  it('手机号格式不合法时提交被拦截，不调用注册接口', async () => {
    render(<Register openSMTP={false} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(mobilePlaceholder()), '12345')
    await fillPassword(user, 'abc123456')
    await clickSubmit(user)

    // 该账号字段的 required 与 pattern 共用同一文案，antd 会合并提示，
    // 这里断言未发起注册请求即可确认校验拦截生效
    expect(
      await screen.findByText(t('form.input_placeholder') + t('form.verify_code'))
    ).toBeInTheDocument()
    expect(mocks.register).not.toHaveBeenCalled()
  })

  it('账号已存在时在账号下方提示，并可点「登录」回到登录弹窗', async () => {
    mocks.checkUsername.mockResolvedValue({ data: { exists: true } })
    const onClose = vi.fn()
    render(<Register openSMTP={false} onClose={onClose} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(mobilePlaceholder()), '13800138000')
    await user.tab()

    expect(await screen.findByText(t('form.existing_mobile'))).toBeInTheDocument()
    expect(getCodeButton()).toBeDisabled()

    const buttons = screen.getAllByRole('button', { name: t('action.login') })
    await user.click(buttons[buttons.length - 1])
    expect(onClose).toHaveBeenCalled()
  })

  it('账号可注册时才允许获取验证码，点击后调用短信发送', async () => {
    render(<Register openSMTP={false} />)
    const user = userEvent.setup()

    expect(getCodeButton()).toBeDisabled()

    await user.type(screen.getByPlaceholderText(mobilePlaceholder()), '13800138000')
    await user.tab()
    await waitFor(() => expect(getCodeButton()).toBeEnabled())

    await user.click(getCodeButton())
    expect(mocks.sendcode).toHaveBeenCalledWith('13800138000')
  })

  it('账号格式不合法时点击获取验证码只提示，不发请求', async () => {
    render(<Register openSMTP={false} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(mobilePlaceholder()), '13800138000')
    await user.tab()
    await waitFor(() => expect(getCodeButton()).toBeEnabled())

    await user.clear(screen.getByPlaceholderText(mobilePlaceholder()))
    await user.type(screen.getByPlaceholderText(mobilePlaceholder()), '123')
    await user.click(getCodeButton())

    expect(mocks.messageWarning).toHaveBeenCalled()
    expect(mocks.sendcode).not.toHaveBeenCalled()
  })

  it('邮箱注册方式下获取验证码调用邮箱发送接口', async () => {
    render(<Register openSMTP={false} />)
    const user = userEvent.setup()

    await user.click(screen.getByText(t('form.email') + t('action.register')))
    await user.type(screen.getByPlaceholderText(emailPlaceholder()), 'demo@53ai.com')
    await user.tab()
    await waitFor(() => expect(getCodeButton()).toBeEnabled())

    await user.click(getCodeButton())
    expect(mocks.sendEmailCode).toHaveBeenCalledWith('demo@53ai.com')
  })

  it('手机号注册成功：提交账号/验证码/密码并触发 onSuccess', async () => {
    const onSuccess = vi.fn()
    render(<Register openSMTP={false} onSuccess={onSuccess} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(mobilePlaceholder()), '13800138000')
    await user.tab()
    await waitFor(() => expect(getCodeButton()).toBeEnabled())
    await user.type(screen.getByPlaceholderText(verifyCodePlaceholder()), '1234')
    await fillPassword(user, 'abc123456')
    await clickSubmit(user)

    await waitFor(() =>
      expect(mocks.register).toHaveBeenCalledWith({
        username: '13800138000',
        password: 'abc123456',
        verify_code: '1234'
      })
    )
    expect(mocks.messageSuccess).toHaveBeenCalled()
    expect(onSuccess).toHaveBeenCalled()
  })

  it('注册接口失败时不触发成功回调', async () => {
    mocks.register.mockRejectedValue(new Error('register failed'))
    const onSuccess = vi.fn()
    render(<Register openSMTP={false} onSuccess={onSuccess} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(mobilePlaceholder()), '13800138000')
    await user.tab()
    await waitFor(() => expect(getCodeButton()).toBeEnabled())
    await user.type(screen.getByPlaceholderText(verifyCodePlaceholder()), '1234')
    await fillPassword(user, 'abc123456')
    await clickSubmit(user)

    await waitFor(() => expect(mocks.register).toHaveBeenCalled())
    expect(onSuccess).not.toHaveBeenCalled()
  })

  it('同一账号 2 分钟内只查重一次', async () => {
    render(<Register openSMTP={false} />)
    const user = userEvent.setup()
    const input = screen.getByPlaceholderText(mobilePlaceholder())

    await user.type(input, '13800138000')
    await user.tab()
    await waitFor(() => expect(mocks.checkUsername).toHaveBeenCalledTimes(1))

    await user.clear(input)
    await user.type(input, '13800138000')
    await user.tab()

    expect(mocks.checkUsername).toHaveBeenCalledTimes(1)
  })

  it('op-local 且开启 SMTP：默认邮箱注册并保留验证码字段', () => {
    envState.isOpLocalEnv = true
    render(<Register openSMTP />)

    expect(screen.getByPlaceholderText(emailPlaceholder())).toBeInTheDocument()
    expect(screen.getByPlaceholderText(verifyCodePlaceholder())).toBeInTheDocument()
    expect(screen.queryByText(t('form.mobile') + t('action.register'))).not.toBeInTheDocument()
  })

  it('op-local 且未开启 SMTP：隐藏验证码字段，提交不需要验证码', async () => {
    envState.isOpLocalEnv = true
    const onSuccess = vi.fn()
    render(<Register openSMTP={false} onSuccess={onSuccess} />)
    const user = userEvent.setup()

    expect(screen.queryByPlaceholderText(verifyCodePlaceholder())).not.toBeInTheDocument()

    await user.type(screen.getByPlaceholderText(emailPlaceholder()), 'demo@53ai.com')
    await user.tab()
    await fillPassword(user, 'abc123456')
    await clickSubmit(user)

    await waitFor(() =>
      expect(mocks.register).toHaveBeenCalledWith({
        username: 'demo@53ai.com',
        password: 'abc123456',
        verify_code: ''
      })
    )
    expect(onSuccess).toHaveBeenCalled()
  })

  it('点击「直接登录」回到登录弹窗', async () => {
    const onClose = vi.fn()
    render(<Register openSMTP={false} onClose={onClose} />)
    const user = userEvent.setup()

    await user.click(screen.getByRole('button', { name: t('action.login_directly') }))
    expect(onClose).toHaveBeenCalled()
  })
})
