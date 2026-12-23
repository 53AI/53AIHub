/**
 * 重置密码（profile/components/reset-password）单元测试
 *
 * 覆盖：按用户信息决定默认验证方式与可选项禁用、获取验证码、
 * 两次密码一致性校验、提交成功/失败、ref.submit & ref.resetForm、
 * showSubmitButton=false（弹窗 footer 模式）与 onLoadingChange 回调。
 */

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import ResetPassword, { type ResetPasswordRef } from '../reset-password'

const { mocks, userState } = vi.hoisted(() => ({
  mocks: {
    reset_password: vi.fn(),
    sendcode: vi.fn(),
    sendEmailCode: vi.fn(),
    messageSuccess: vi.fn(),
    messageError: vi.fn()
  },
  userState: {
    email: 'demo@53ai.com' as string,
    mobile: '13800138000' as string
  }
}))

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<typeof import('antd')>()
  return {
    ...actual,
    message: {
      ...actual.message,
      success: mocks.messageSuccess,
      error: mocks.messageError
    }
  }
})

vi.mock('@/stores/modules/user', () => ({
  useUserStore: () => ({
    info: { email: userState.email, mobile: userState.mobile },
    reset_password: mocks.reset_password
  })
}))

vi.mock('@/api/modules/user', () => ({
  default: { reset_password: mocks.reset_password }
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

const verifyCodePlaceholder = () => t('form.input_placeholder') + t('form.verify_code')
const newPasswordPlaceholder = () => t('form.new_password_placeholder')
const confirmPasswordPlaceholder = () => t('form.new_password_confirm_placeholder')
const submitButtonName = () =>
  new RegExp(`^${t('action.update_password').replace(/\s+/g, '\\s*')}$`, 'i')

const fillForm = async (
  user: ReturnType<typeof userEvent.setup>,
  password: string,
  confirm: string
) => {
  await user.type(screen.getByPlaceholderText(verifyCodePlaceholder()), '1234')
  await user.type(screen.getByPlaceholderText(newPasswordPlaceholder()), password)
  await user.type(screen.getByPlaceholderText(confirmPasswordPlaceholder()), confirm)
}

beforeEach(() => {
  vi.clearAllMocks()
  userState.email = 'demo@53ai.com'
  userState.mobile = '13800138000'
  mocks.reset_password.mockResolvedValue(undefined)
})

describe('ResetPassword 个人中心改密', () => {
  it('用户有邮箱时默认邮箱验证，获取验证码发给邮箱', async () => {
    render(<ResetPassword onSuccess={vi.fn()} />)
    const user = userEvent.setup()

    expect(screen.getByRole('radio', { name: t('form.email_verify') })).toBeChecked()
    await user.click(screen.getByRole('button', { name: new RegExp(t('form.get_verify_code')) }))

    expect(mocks.sendEmailCode).toHaveBeenCalledWith('demo@53ai.com')
    expect(mocks.sendcode).not.toHaveBeenCalled()
  })

  it('用户没有邮箱时默认手机验证，获取验证码发给手机', async () => {
    userState.email = ''
    render(<ResetPassword onSuccess={vi.fn()} />)
    const user = userEvent.setup()

    expect(screen.getByRole('radio', { name: t('form.mobile_verify') })).toBeChecked()
    await user.click(screen.getByRole('button', { name: new RegExp(t('form.get_verify_code')) }))

    expect(mocks.sendcode).toHaveBeenCalledWith('13800138000')
  })

  it('缺少邮箱/手机时对应验证方式不可选', () => {
    userState.email = ''
    userState.mobile = ''
    render(<ResetPassword onSuccess={vi.fn()} />)

    expect(screen.getByRole('radio', { name: t('form.email_verify') })).toBeDisabled()
    expect(screen.getByRole('radio', { name: t('form.mobile_verify') })).toBeDisabled()
  })

  it('两次密码不一致时提交被拦截', async () => {
    render(<ResetPassword onSuccess={vi.fn()} />)
    const user = userEvent.setup()

    await fillForm(user, 'abc123456', 'abc654321')
    await user.click(screen.getByRole('button', { name: submitButtonName() }))

    expect(await screen.findByText(t('form.password_not_match'))).toBeInTheDocument()
    expect(mocks.reset_password).not.toHaveBeenCalled()
  })

  it('提交成功：按当前验证方式提交并回调 onSuccess', async () => {
    const onSuccess = vi.fn()
    render(<ResetPassword onSuccess={onSuccess} />)
    const user = userEvent.setup()

    await fillForm(user, 'abc123456', 'abc123456')
    await user.click(screen.getByRole('button', { name: submitButtonName() }))

    await waitFor(() =>
      expect(mocks.reset_password).toHaveBeenCalledWith({
        email: 'demo@53ai.com',
        verify_code: '1234',
        new_password: 'abc123456',
        confirm_password: 'abc123456'
      })
    )
    expect(mocks.messageSuccess).toHaveBeenCalledWith(t('status.save_success'))
    expect(onSuccess).toHaveBeenCalled()
  })

  it('切换为手机验证后提交 mobile 字段', async () => {
    render(<ResetPassword onSuccess={vi.fn()} />)
    const user = userEvent.setup()

    await user.click(screen.getByRole('radio', { name: t('form.mobile_verify') }))
    await fillForm(user, 'abc123456', 'abc123456')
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

  it('提交失败时不触发 onSuccess', async () => {
    mocks.reset_password.mockRejectedValue(new Error('fail'))
    const onSuccess = vi.fn()
    render(<ResetPassword onSuccess={onSuccess} />)
    const user = userEvent.setup()

    await fillForm(user, 'abc123456', 'abc123456')
    await user.click(screen.getByRole('button', { name: submitButtonName() }))

    await waitFor(() => expect(mocks.reset_password).toHaveBeenCalled())
    expect(onSuccess).not.toHaveBeenCalled()
  })

  it('ref.submit 可触发校验提交，ref.resetForm 清空表单', async () => {
    const ref = createRef<ResetPasswordRef>()
    render(<ResetPassword ref={ref} onSuccess={vi.fn()} />)
    const user = userEvent.setup()

    await fillForm(user, 'abc123456', 'abc123456')
    ref.current?.submit()

    await waitFor(() => expect(mocks.reset_password).toHaveBeenCalled())

    ref.current?.resetForm()
    await waitFor(() =>
      expect(screen.getByPlaceholderText(newPasswordPlaceholder())).toHaveValue('')
    )
  })

  it('showSubmitButton=false 时不渲染表单内提交按钮（弹窗 footer 模式）', () => {
    render(<ResetPassword onSuccess={vi.fn()} showSubmitButton={false} />)

    expect(screen.queryByRole('button', { name: submitButtonName() })).not.toBeInTheDocument()
  })

  it('提交过程中把 loading 状态同步给外部按钮', async () => {
    const ref = createRef<ResetPasswordRef>()
    const onLoadingChange = vi.fn()
    let resolveRequest: () => void = () => {}
    mocks.reset_password.mockImplementation(
      () =>
        new Promise<void>((resolve) => {
          resolveRequest = resolve
        })
    )
    render(
      <ResetPassword
        ref={ref}
        onSuccess={vi.fn()}
        showSubmitButton={false}
        onLoadingChange={onLoadingChange}
      />
    )
    const user = userEvent.setup()

    await fillForm(user, 'abc123456', 'abc123456')
    ref.current?.submit()

    await waitFor(() => expect(onLoadingChange).toHaveBeenCalledWith(true))
    resolveRequest()
    await waitFor(() => expect(onLoadingChange).toHaveBeenLastCalledWith(false))
  })
})
