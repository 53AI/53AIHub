import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

localStorage.setItem('default_lang', 'zh-cn')

import { EmailAccountFormModal } from './EmailAccountFormModal'

const noop = () => {}

// 主流服务商（qq）只填邮箱地址+授权码+别名，高级服务器配置保持折叠，
// 点「添加邮箱」应能提交成功——折叠区里的必填项不应阻挡（BUG1）。
describe('EmailAccountFormModal 主流服务商提交', () => {
  it('qq 不展开高级区也能提交，且服务器参数由预设兜底', async () => {
    const onSubmit = vi.fn()
    render(
      <EmailAccountFormModal
        open
        editing={null}
        initialValues={{
          provider: 'qq',
          smtp_port: 587,
          smtp_use_tls: true,
          imap_port: 993,
          imap_use_tls: true,
          send_enabled: true,
          receive_enabled: true
        }}
        submitting={false}
        onCancel={noop}
        onSubmit={onSubmit}
      />
    )

    fireEvent.change(screen.getByPlaceholderText('例如：工作邮箱'), {
      target: { value: '工作邮箱' }
    })
    fireEvent.change(screen.getByPlaceholderText('you@example.com'), {
      target: { value: 'me@qq.com' }
    })
    const authInputs = document.querySelectorAll('input[type="password"]')
    fireEvent.change(authInputs[0], { target: { value: 'app-password' } })

    const okButton = screen
      .getAllByRole('button')
      .find((b) => (b.textContent ?? '').replace(/\s/g, '').includes('添加'))!
    fireEvent.click(okButton)

    await waitFor(() => {
      expect(onSubmit).toHaveBeenCalledTimes(1)
    })
    const values = onSubmit.mock.calls[0][0]
    expect(values.email_address).toBe('me@qq.com')
    expect(values.smtp_host).toBe('smtp.qq.com')
    expect(values.smtp_user).toBe('me@qq.com')
  })

  it('qq 隐藏冗余的发信/收信账号字段（账号即邮箱地址）', () => {
    render(
      <EmailAccountFormModal
        open
        editing={null}
        initialValues={{
          provider: 'qq',
          smtp_port: 587,
          imap_port: 993,
          send_enabled: true,
          receive_enabled: true
        }}
        submitting={false}
        onCancel={noop}
        onSubmit={noop}
      />
    )
    // 发信账号/收信账号标签只在 custom 显示，qq 不应出现
    expect(screen.queryByText('发信账号')).toBeNull()
    expect(screen.queryByText(/收信账号/)).toBeNull()
  })

  it('custom 仍显示发信/收信账号字段供手动填写', () => {
    render(
      <EmailAccountFormModal
        open
        editing={null}
        initialValues={{ provider: 'custom', send_enabled: true, receive_enabled: true }}
        submitting={false}
        onCancel={noop}
        onSubmit={noop}
      />
    )
    expect(screen.getByText('发信账号')).toBeTruthy()
    expect(screen.getByText(/收信账号/)).toBeTruthy()
  })
})
