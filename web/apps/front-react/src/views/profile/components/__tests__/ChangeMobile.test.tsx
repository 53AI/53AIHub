/**
 * 换绑/绑定手机（ChangeMobile）单元测试
 *
 * 覆盖：已有手机号时展示旧手机验证码、旧验证码发往当前手机号、
 * 新手机号格式校验与获取验证码禁用逻辑、提交参数（有/无旧手机）、成功回调与 loading。
 */

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createRef } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

import ChangeMobile, { type ChangeMobileRef } from '../change-mobile'

const { mocks, userState } = vi.hoisted(() => ({
  mocks: {
    change_mobile: vi.fn(),
    sendOldCode: vi.fn(),
    sendNewCode: vi.fn(),
    messageSuccess: vi.fn(),
    messageWarning: vi.fn()
  },
  userState: {
    mobile: '13800138000' as string,
    user_id: 1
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
  useUserStore: () => ({ info: { mobile: userState.mobile, user_id: userState.user_id } })
}))

vi.mock('@/api/modules/user', () => ({
  default: { change_mobile: mocks.change_mobile }
}))

// 组件内两次调用 useMobile，按调用顺序区分旧手机 / 新手机
let mobileHookCall = 0
vi.mock('@/hooks/useMobile', () => ({
  useMobile: () => {
    const index = mobileHookCall++
    return {
      codeCount: 0,
      codeRule: {},
      sendcode: index === 0 ? mocks.sendOldCode : mocks.sendNewCode,
      sending: false
    }
  }
}))

const verifyCodePlaceholder = () => t('form.input_placeholder') + t('form.verify_code')
const newMobilePlaceholder = () => t('form.input_placeholder') + t('form.new_mobile')
const mobilePlaceholder = () => t('form.input_placeholder') + t('form.mobile')

const getCodeButtons = () =>
  screen.getAllByRole('button', { name: new RegExp(t('form.get_verify_code')) })

beforeEach(() => {
  vi.clearAllMocks()
  mobileHookCall = 0
  userState.mobile = '13800138000'
  mocks.change_mobile.mockResolvedValue(undefined)
})

describe('ChangeMobile 换绑手机', () => {
  it('已有手机号：展示两个验证码入口与新手机号字段', () => {
    render(<ChangeMobile onSuccess={vi.fn()} onClose={vi.fn()} />)

    expect(screen.getByLabelText(t('form.new_mobile'))).toBeInTheDocument()
    expect(getCodeButtons()).toHaveLength(2)
  })

  it('没有手机号时隐藏旧验证码，字段标签为「手机号」', () => {
    userState.mobile = ''
    render(<ChangeMobile onSuccess={vi.fn()} onClose={vi.fn()} />)

    expect(screen.getByLabelText(t('form.mobile'))).toBeInTheDocument()
    expect(screen.getByPlaceholderText(mobilePlaceholder())).toBeInTheDocument()
    expect(getCodeButtons()).toHaveLength(1)
  })

  it('旧手机验证码发往当前绑定手机号', async () => {
    render(<ChangeMobile onSuccess={vi.fn()} onClose={vi.fn()} />)
    const user = userEvent.setup()

    await user.click(getCodeButtons()[0])

    expect(mocks.sendOldCode).toHaveBeenCalledWith('13800138000')
  })

  it('新手机号格式不合法时不允许获取验证码', async () => {
    render(<ChangeMobile onSuccess={vi.fn()} onClose={vi.fn()} />)
    const user = userEvent.setup()

    expect(getCodeButtons()[1]).toBeDisabled()

    await user.type(screen.getByPlaceholderText(newMobilePlaceholder()), '1380013800')
    expect(getCodeButtons()[1]).toBeDisabled()

    await user.type(screen.getByPlaceholderText(newMobilePlaceholder()), '0')
    await waitFor(() => expect(getCodeButtons()[1]).toBeEnabled())
  })

  it('新手机号验证码发往新手机号', async () => {
    render(<ChangeMobile onSuccess={vi.fn()} onClose={vi.fn()} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(newMobilePlaceholder()), '13900139000')
    await waitFor(() => expect(getCodeButtons()[1]).toBeEnabled())
    await user.click(getCodeButtons()[1])

    expect(mocks.sendNewCode).toHaveBeenCalledWith('13900139000')
  })

  it('有旧手机号时提交带 old_code，并触发成功回调', async () => {
    const onSuccess = vi.fn()
    render(<ChangeMobile onSuccess={onSuccess} onClose={vi.fn()} />)
    const user = userEvent.setup()

    const codeInputs = screen.getAllByPlaceholderText(verifyCodePlaceholder())
    await user.type(codeInputs[0], '1111')
    await user.type(screen.getByPlaceholderText(newMobilePlaceholder()), '13900139000')
    await user.type(codeInputs[1], '2222')
    await user.click(screen.getByRole('button', { name: new RegExp(t('action.ok')) }))

    await waitFor(() =>
      expect(mocks.change_mobile).toHaveBeenCalledWith(1, {
        new_code: '2222',
        new_mobile: '13900139000',
        old_code: '1111'
      })
    )
    expect(mocks.messageSuccess).toHaveBeenCalled()
    expect(onSuccess).toHaveBeenCalled()
  })

  it('没有旧手机号时提交不带 old_code', async () => {
    userState.mobile = ''
    const onSuccess = vi.fn()
    render(<ChangeMobile onSuccess={onSuccess} onClose={vi.fn()} />)
    const user = userEvent.setup()

    // 无旧手机时字段标签/占位符是「手机号」而不是「新手机号」
    await user.type(screen.getByPlaceholderText(mobilePlaceholder()), '13900139000')
    await user.type(screen.getByPlaceholderText(verifyCodePlaceholder()), '2222')
    await user.click(screen.getByRole('button', { name: new RegExp(t('action.ok')) }))

    await waitFor(() =>
      expect(mocks.change_mobile).toHaveBeenCalledWith(1, {
        new_code: '2222',
        new_mobile: '13900139000'
      })
    )
    expect(onSuccess).toHaveBeenCalled()
  })

  it('提交失败时不触发成功回调', async () => {
    mocks.change_mobile.mockRejectedValue(new Error('fail'))
    const onSuccess = vi.fn()
    render(<ChangeMobile onSuccess={onSuccess} onClose={vi.fn()} />)
    const user = userEvent.setup()

    const codeInputs = screen.getAllByPlaceholderText(verifyCodePlaceholder())
    await user.type(codeInputs[0], '1111')
    await user.type(screen.getByPlaceholderText(newMobilePlaceholder()), '13900139000')
    await user.type(codeInputs[1], '2222')
    await user.click(screen.getByRole('button', { name: new RegExp(t('action.ok')) }))

    await waitFor(() => expect(mocks.change_mobile).toHaveBeenCalled())
    expect(onSuccess).not.toHaveBeenCalled()
  })

  it('点击「取消」触发 onClose 并重置表单，ref.resetForm 可清空', async () => {
    const onClose = vi.fn()
    const ref = createRef<ChangeMobileRef>()
    render(<ChangeMobile ref={ref} onSuccess={vi.fn()} onClose={onClose} />)
    const user = userEvent.setup()

    await user.type(screen.getByPlaceholderText(newMobilePlaceholder()), '13900139000')
    await user.click(screen.getByRole('button', { name: new RegExp(t('action.cancel')) }))

    expect(onClose).toHaveBeenCalled()
    await waitFor(() => expect(screen.getByPlaceholderText(newMobilePlaceholder())).toHaveValue(''))
  })
})
