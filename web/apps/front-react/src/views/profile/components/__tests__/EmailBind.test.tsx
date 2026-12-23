/**
 * 绑定邮箱（profile/components/email）单元测试
 *
 * 覆盖：邮箱格式校验、未填/格式错时不发验证码、格式正确时发送验证码、
 * 提交调用 verifyEmailcode 并携带用户 id、成功回调、失败不回调、ref.resetForm。
 */

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import EmailBind, { type EmailBindRef } from '../email'

const { mocks } = vi.hoisted(() => ({
  mocks: {
    verifyEmailcode: vi.fn(),
    sendEmailCode: vi.fn(),
    messageSuccess: vi.fn(),
    messageWarning: vi.fn()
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
  useUserStore: () => ({ info: { user_id: 12 } })
}))

vi.mock('@/api/modules/common', () => ({
  default: { verifyEmailcode: mocks.verifyEmailcode }
}))

vi.mock('@/hooks/useEmail', () => ({
  useEmail: () => ({
    emailCodeCount: 0,
    emailCodeRule: {},
    sendEmailCode: mocks.sendEmailCode,
    emailSending: false
  })
}))

const emailPlaceholder = () => t('form.input_placeholder') + t('form.email')
const verifyCodePlaceholder = () => t('form.input_placeholder') + t('form.verify_code')

const getCodeButton = () =>
  screen.getByRole('button', { name: new RegExp(t('form.get_verify_code')) })

beforeEach(() => {
  vi.clearAllMocks()
  mocks.verifyEmailcode.mockResolvedValue({})
})

describe('EmailBind 绑定邮箱', () => {
  it('邮箱为空时获取验证码按钮禁用', () => {
    render(<EmailBind onSuccess={vi.fn()} onClose={vi.fn()} />)

    expect(getCodeButton()).toBeDisabled()
  })

  it('邮箱格式不合法时获取验证码按钮禁用', async () => {
    render(<EmailBind onSuccess={vi.fn()} onClose={vi.fn()} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(emailPlaceholder()), 'demo@53ai')

    expect(getCodeButton()).toBeDisabled()
  })

  it('邮箱格式合法后点击获取验证码，调用邮箱发送接口', async () => {
    render(<EmailBind onSuccess={vi.fn()} onClose={vi.fn()} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(emailPlaceholder()), 'demo@53ai.com')
    await waitFor(() => expect(getCodeButton()).toBeEnabled())
    await user.click(getCodeButton())

    expect(mocks.sendEmailCode).toHaveBeenCalledWith('demo@53ai.com')
  })

  it('验证码为空时提交被拦截', async () => {
    render(<EmailBind onSuccess={vi.fn()} onClose={vi.fn()} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(emailPlaceholder()), 'demo@53ai.com')
    await user.click(screen.getByRole('button', { name: new RegExp(t('action.ok')) }))

    expect(
      await screen.findByText(t('form.input_placeholder') + t('form.verify_code'))
    ).toBeInTheDocument()
    expect(mocks.verifyEmailcode).not.toHaveBeenCalled()
  })

  it('提交成功：携带用户 id 校验并触发 onSuccess', async () => {
    const onSuccess = vi.fn()
    render(<EmailBind onSuccess={onSuccess} onClose={vi.fn()} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(emailPlaceholder()), 'demo@53ai.com')
    await user.type(screen.getByPlaceholderText(verifyCodePlaceholder()), '123456')
    await user.click(screen.getByRole('button', { name: new RegExp(t('action.ok')) }))

    await waitFor(() =>
      expect(mocks.verifyEmailcode).toHaveBeenCalledWith(
        { email: 'demo@53ai.com', code: '123456' },
        '12'
      )
    )
    expect(mocks.messageSuccess).toHaveBeenCalledWith(t('status.save_success'))
    expect(onSuccess).toHaveBeenCalled()
  })

  it('提交失败时不触发成功回调', async () => {
    mocks.verifyEmailcode.mockRejectedValue(new Error('code invalid'))
    const onSuccess = vi.fn()
    render(<EmailBind onSuccess={onSuccess} onClose={vi.fn()} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(emailPlaceholder()), 'demo@53ai.com')
    await user.type(screen.getByPlaceholderText(verifyCodePlaceholder()), '000000')
    await user.click(screen.getByRole('button', { name: new RegExp(t('action.ok')) }))

    await waitFor(() => expect(mocks.verifyEmailcode).toHaveBeenCalled())
    expect(onSuccess).not.toHaveBeenCalled()
  })

  it('点击「取消」触发 onClose，ref.resetForm 清空表单', async () => {
    const onClose = vi.fn()
    const ref = createRef<EmailBindRef>()
    render(<EmailBind ref={ref} onSuccess={vi.fn()} onClose={onClose} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(emailPlaceholder()), 'demo@53ai.com')
    await user.click(screen.getByRole('button', { name: new RegExp(t('action.cancel')) }))
    expect(onClose).toHaveBeenCalled()

    ref.current?.resetForm()
    await waitFor(() => expect(screen.getByPlaceholderText(emailPlaceholder())).toHaveValue(''))
  })
})
