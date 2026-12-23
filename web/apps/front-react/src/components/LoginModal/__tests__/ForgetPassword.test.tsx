/**
 * 忘记密码（ForgetPassword）单元测试
 *
 * 覆盖：邮箱/手机找回方式切换、账号是否存在校验、获取验证码、两次密码一致性校验、
 * 重置成功/失败提示、ref.resetForm 重置，以及 op-local 环境隐藏方式切换。
 */

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import ForgetPassword, { type ForgetPasswordRef } from '../forgetPassword'

const { mocks, envState } = vi.hoisted(() => ({
  mocks: {
    reset_password: vi.fn(),
    checkUsername: vi.fn(),
    sendcode: vi.fn(),
    sendEmailCode: vi.fn(),
    messageSuccess: vi.fn(),
    messageError: vi.fn(),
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
      error: mocks.messageError,
      warning: mocks.messageWarning
    }
  }
})

vi.mock('@/stores/modules/user', () => ({
  useUserStore: () => ({ reset_password: mocks.reset_password })
}))

vi.mock('@/api/modules/user', () => ({
  default: { checkUsername: mocks.checkUsername }
}))

vi.mock('@/hooks/useEnv', () => ({
  useEnv: () => ({ isOpLocalEnv: envState.isOpLocalEnv })
}))

vi.mock('@/hooks/useMobile', () => ({
  useMobile: () => ({ codeCount: 0, codeRule: {}, sendcode: mocks.sendcode, sending: false })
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

const emailPlaceholder = () => t('form.input_placeholder') + t('form.email')
const mobilePlaceholder = () => t('form.input_placeholder') + t('form.mobile')
const verifyCodePlaceholder = () => t('form.input_placeholder') + t('form.verify_code')
const newPasswordPlaceholder = () => t('form.new_password_placeholder')
const confirmPasswordPlaceholder = () => t('form.new_password_confirm_placeholder')

// 按钮文案可能被 antd 插入空格（中英/多词），统一按「忽略空白」匹配
const submitButtonName = () =>
  new RegExp(`^${t('action.update_password').replace(/\s+/g, '\\s*')}$`, 'i')

const fillPasswords = async (
  user: ReturnType<typeof userEvent.setup>,
  password: string,
  confirm: string
) => {
  await user.type(screen.getByPlaceholderText(newPasswordPlaceholder()), password)
  await user.type(screen.getByPlaceholderText(confirmPasswordPlaceholder()), confirm)
}

const fillValidEmailFlow = async (user: ReturnType<typeof userEvent.setup>) => {
  const input = screen.getByPlaceholderText(emailPlaceholder())
  await user.type(input, 'demo@53ai.com')
  await user.tab()
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: new RegExp(t('form.get_verify_code')) })
    ).toBeEnabled()
  )
  await user.type(screen.getByPlaceholderText(verifyCodePlaceholder()), '1234')
}

beforeEach(() => {
  vi.clearAllMocks()
  envState.isOpLocalEnv = false
  mocks.checkUsername.mockResolvedValue({ data: { exists: true } })
  mocks.reset_password.mockResolvedValue(undefined)
})

describe('ForgetPassword 忘记密码', () => {
  it('默认邮箱找回：展示邮箱、验证码与两次新密码输入', () => {
    render(<ForgetPassword />)

    expect(screen.getByText(t('form.reset_password_method'))).toBeInTheDocument()
    expect(screen.getByPlaceholderText(emailPlaceholder())).toBeInTheDocument()
    expect(screen.getByPlaceholderText(verifyCodePlaceholder())).toBeInTheDocument()
    expect(screen.getByPlaceholderText(newPasswordPlaceholder())).toBeInTheDocument()
    expect(screen.getByPlaceholderText(confirmPasswordPlaceholder())).toBeInTheDocument()
  })

  it('切换到手机验证后，账号字段切换为手机号', async () => {
    render(<ForgetPassword />)
    const user = userEvent.setup()

    await user.click(screen.getByRole('radio', { name: t('form.mobile_verify') }))

    expect(screen.getByPlaceholderText(mobilePlaceholder())).toBeInTheDocument()
    expect(screen.queryByPlaceholderText(emailPlaceholder())).not.toBeInTheDocument()
  })

  it('账号不存在时提示并给出注册入口', async () => {
    mocks.checkUsername.mockResolvedValue({ data: { exists: false } })
    const onClose = vi.fn()
    render(<ForgetPassword onClose={onClose} />)
    const user = userEvent.setup()

    const input = screen.getByPlaceholderText(emailPlaceholder())
    await user.type(input, 'nobody@53ai.com')
    await user.tab()

    expect(await screen.findByText(t('status.not_found_account'))).toBeInTheDocument()

    const registerButtons = screen.getAllByRole('button', { name: t('action.register') })
    await user.click(registerButtons[registerButtons.length - 1])
    expect(onClose).toHaveBeenCalled()
  })

  it('账号存在时才允许获取验证码', async () => {
    render(<ForgetPassword />)
    const user = userEvent.setup()
    const getCodeButton = screen.getByRole('button', {
      name: new RegExp(t('form.get_verify_code'))
    })

    expect(getCodeButton).toBeDisabled()

    const input = screen.getByPlaceholderText(emailPlaceholder())
    await user.type(input, 'demo@53ai.com')
    await user.tab()

    await waitFor(() => expect(getCodeButton).toBeEnabled())
    await user.click(getCodeButton)
    expect(mocks.sendEmailCode).toHaveBeenCalledWith('demo@53ai.com')
  })

  it('手机验证方式下获取验证码调用短信接口', async () => {
    render(<ForgetPassword />)
    const user = userEvent.setup()

    await user.click(screen.getByRole('radio', { name: t('form.mobile_verify') }))
    const input = screen.getByPlaceholderText(mobilePlaceholder())
    await user.type(input, '13800138000')
    await user.tab()

    const getCodeButton = screen.getByRole('button', {
      name: new RegExp(t('form.get_verify_code'))
    })
    await waitFor(() => expect(getCodeButton).toBeEnabled())
    await user.click(getCodeButton)

    expect(mocks.sendcode).toHaveBeenCalledWith('13800138000')
  })

  it('两次密码不一致时提交被拦截', async () => {
    render(<ForgetPassword />)
    const user = userEvent.setup()

    await fillValidEmailFlow(user)
    await fillPasswords(user, 'abc123456', 'abc654321')
    await user.click(screen.getByRole('button', { name: submitButtonName() }))

    expect(await screen.findByText(t('form.password_not_match'))).toBeInTheDocument()
    expect(mocks.reset_password).not.toHaveBeenCalled()
  })

  it('邮箱重置成功：提交邮箱/验证码/新密码并触发 onSuccess', async () => {
    const onSuccess = vi.fn()
    render(<ForgetPassword onSuccess={onSuccess} />)
    const user = userEvent.setup()

    await fillValidEmailFlow(user)
    await fillPasswords(user, 'abc123456', 'abc123456')
    await user.click(screen.getByRole('button', { name: submitButtonName() }))

    await waitFor(() =>
      expect(mocks.reset_password).toHaveBeenCalledWith({
        email: 'demo@53ai.com',
        verify_code: '1234',
        new_password: 'abc123456',
        confirm_password: 'abc123456'
      })
    )
    expect(mocks.messageSuccess).toHaveBeenCalledWith(t('status.update_success'))
    expect(onSuccess).toHaveBeenCalled()
  })

  it('手机重置成功：提交 mobile 字段', async () => {
    render(<ForgetPassword />)
    const user = userEvent.setup()

    await user.click(screen.getByRole('radio', { name: t('form.mobile_verify') }))
    await user.type(screen.getByPlaceholderText(mobilePlaceholder()), '13800138000')
    await user.tab()
    const getCodeButton = screen.getByRole('button', {
      name: new RegExp(t('form.get_verify_code'))
    })
    await waitFor(() => expect(getCodeButton).toBeEnabled())
    await user.type(screen.getByPlaceholderText(verifyCodePlaceholder()), '1234')
    await fillPasswords(user, 'abc123456', 'abc123456')
    await user.click(screen.getByRole('button', { name: submitButtonName() }))

    await waitFor(() =>
      expect(mocks.reset_password).toHaveBeenCalledWith({
        mobile: '13800138000',
        verify_code: '1234',
        new_password: 'abc123456',
        confirm_password: 'abc123456'
      })
    )
  })

  it('重置失败时提示后端返回的错误信息', async () => {
    mocks.reset_password.mockRejectedValue({
      response: { data: { message: '验证码错误' } }
    })
    const onSuccess = vi.fn()
    render(<ForgetPassword onSuccess={onSuccess} />)
    const user = userEvent.setup()

    await fillValidEmailFlow(user)
    await fillPasswords(user, 'abc123456', 'abc123456')
    await user.click(screen.getByRole('button', { name: submitButtonName() }))

    await waitFor(() => expect(mocks.messageError).toHaveBeenCalledWith('验证码错误'))
    expect(onSuccess).not.toHaveBeenCalled()
  })

  it('重置失败且无后端信息时提示通用失败文案', async () => {
    mocks.reset_password.mockRejectedValue(new Error('network'))
    render(<ForgetPassword />)
    const user = userEvent.setup()

    await fillValidEmailFlow(user)
    await fillPasswords(user, 'abc123456', 'abc123456')
    await user.click(screen.getByRole('button', { name: submitButtonName() }))

    await waitFor(() => expect(mocks.messageError).toHaveBeenCalledWith(t('status.update_fail')))
  })

  it('ref.resetForm 清空表单并恢复默认校验状态', async () => {
    const ref = createRef<ForgetPasswordRef>()
    render(<ForgetPassword ref={ref} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(emailPlaceholder()), 'demo@53ai.com')
    await user.type(screen.getByPlaceholderText(newPasswordPlaceholder()), 'abc123456')

    expect(screen.getByPlaceholderText(emailPlaceholder())).toHaveValue('demo@53ai.com')

    ref.current?.resetForm()

    await waitFor(() => expect(screen.getByPlaceholderText(emailPlaceholder())).toHaveValue(''))
    expect(screen.getByPlaceholderText(newPasswordPlaceholder())).toHaveValue('')
  })

  it('op-local 环境不展示找回方式切换', () => {
    envState.isOpLocalEnv = true
    render(<ForgetPassword />)

    expect(screen.queryByText(t('form.reset_password_method'))).not.toBeInTheDocument()
    expect(screen.queryByRole('radio', { name: t('form.mobile_verify') })).not.toBeInTheDocument()
  })
})
