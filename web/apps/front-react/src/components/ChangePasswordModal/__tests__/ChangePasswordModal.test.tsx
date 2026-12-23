/**
 * 修改密码弹窗（ChangePasswordModal）单元测试
 *
 * 覆盖：事件唤起、四种原因（首次登录/过期/弱密码/临期）的标题与提示、
 * mustChange 时不可关闭且只能「退出登录」、非强制时可稍后再说、
 * 点击「确认修改」提交、改密成功后关闭并触发回调。
 */
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const { mocks } = vi.hoisted(() => ({
  mocks: {
    reset_password: vi.fn(),
    logout: vi.fn(),
    submit: vi.fn(),
    resetForm: vi.fn(),
    resetPasswordMock: vi.fn()
  }
}))

vi.mock('@/stores/modules/user', () => ({
  useUserStore: () => ({ reset_password: mocks.reset_password, logout: mocks.logout })
}))

vi.mock('@/views/profile/components/reset-password', async () => {
  const React = await import('react')
  const ResetPassword = React.forwardRef(function ResetPasswordMock(
    props: { onSuccess?: () => void; onLoadingChange?: (loading: boolean) => void },
    ref: React.Ref<{ resetForm: () => void; submit: () => void }>
  ) {
    React.useImperativeHandle(ref, () => ({
      resetForm: mocks.resetForm,
      submit: mocks.submit
    }))
    return React.createElement(
      'button',
      {
        type: 'button',
        onClick: () => {
          props.onLoadingChange?.(true)
          props.onSuccess?.()
        }
      },
      'mock-reset-submit'
    )
  })
  return { default: ResetPassword }
})

import { ChangePasswordModal, openChangePasswordModal } from '../index'

const openViaEvent = async (detail: Record<string, unknown> = {}) => {
  await act(async () => {
    window.dispatchEvent(new CustomEvent('open-change-password-modal', { detail }))
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  mocks.reset_password.mockResolvedValue(undefined)
  mocks.logout.mockResolvedValue(undefined)
})

describe('ChangePasswordModal', () => {
  it('未收到事件时不渲染', () => {
    render(<ChangePasswordModal />)
    expect(screen.queryByText('修改密码')).not.toBeInTheDocument()
  })

  it('openChangePasswordModal 派发事件后展示默认标题', async () => {
    render(<ChangePasswordModal />)
    act(() => {
      openChangePasswordModal()
    })

    expect(await screen.findByText('修改密码')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '稍后再说' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '确认修改' })).toBeInTheDocument()
  })

  it('reason=first_login 且 mustChange：标题与提示正确，只能退出登录', async () => {
    render(<ChangePasswordModal />)
    await openViaEvent({ mustChange: true, reason: 'first_login' })

    expect(await screen.findByText('首次登录修改密码')).toBeInTheDocument()
    expect(
      screen.getByText('为了保障您的账号安全，根据企业安全策略要求，首次登录系统需要修改初始密码。')
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '稍后再说' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '退出登录' })).toBeInTheDocument()
  })

  it('reason=expired 展示过期提示', async () => {
    render(<ChangePasswordModal />)
    await openViaEvent({ mustChange: true, reason: 'expired' })

    expect(await screen.findByText('密码已过期')).toBeInTheDocument()
    expect(
      screen.getByText(
        '您的密码已超出有效使用期限，根据企业安全策略要求，请立即修改密码后继续使用。'
      )
    ).toBeInTheDocument()
  })

  it('reason=weak 展示弱密码提醒', async () => {
    render(<ChangePasswordModal />)
    await openViaEvent({ reason: 'weak' })

    expect(await screen.findByText('修改密码提醒')).toBeInTheDocument()
    expect(
      screen.getByText(
        '检测到您的密码未达到企业当前密码强度安全标准，建议立即修改以提高账号安全性。'
      )
    ).toBeInTheDocument()
  })

  it('reason=expiring 展示定期更新提醒', async () => {
    render(<ChangePasswordModal />)
    await openViaEvent({ reason: 'expiring' })

    expect(await screen.findByText('定期更新密码提醒')).toBeInTheDocument()
    expect(
      screen.getByText('系统提醒：您的密码已使用较长时间，建议定期更新密码以保障账号安全。')
    ).toBeInTheDocument()
  })

  it('点击「稍后再说」关闭弹窗并重置表单', async () => {
    render(<ChangePasswordModal />)
    await openViaEvent({ reason: 'weak' })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: '稍后再说' }))

    await waitFor(() => expect(mocks.resetForm).toHaveBeenCalled())
    await waitFor(() => expect(screen.queryByText('修改密码提醒')).not.toBeInTheDocument())
  })

  it('强制改密时点击「退出登录」调用登出', async () => {
    render(<ChangePasswordModal />)
    await openViaEvent({ mustChange: true, reason: 'first_login' })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: '退出登录' }))

    await waitFor(() => expect(mocks.logout).toHaveBeenCalled())
  })

  it('点击「确认修改」透传给内部的改密表单提交', async () => {
    render(<ChangePasswordModal />)
    await openViaEvent({ reason: 'weak' })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: '确认修改' }))

    expect(mocks.submit).toHaveBeenCalledTimes(1)
  })

  it('改密成功：关闭弹窗、重置表单并触发 onSuccess', async () => {
    const onSuccess = vi.fn()
    render(<ChangePasswordModal />)
    await openViaEvent({ reason: 'weak', onSuccess })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'mock-reset-submit' }))

    await waitFor(() => expect(onSuccess).toHaveBeenCalled())
    expect(mocks.resetForm).toHaveBeenCalled()
    await waitFor(() => expect(screen.queryByText('修改密码提醒')).not.toBeInTheDocument())
  })
})
