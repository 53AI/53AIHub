import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { message } from 'antd'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { EmailAccountResponse } from '@/api/modules/email-account'

const apiMocks = vi.hoisted(() => ({
  list: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  remove: vi.fn(),
  test: vi.fn()
}))

vi.mock('@/api/modules/email-account', () => ({ emailAccountApi: apiMocks }))

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<typeof import('antd')>()
  return {
    ...actual,
    message: { ...actual.message, success: vi.fn(), error: vi.fn() }
  }
})

import { EmailAccountsPanel } from './EmailAccountsPanel'

localStorage.setItem('default_lang', 'zh-cn')

const account: EmailAccountResponse = {
  id: 'JgaEBg',
  name: '工作邮箱',
  email_address: 'me@example.com',
  provider: 'qq',
  from_name: '我',
  is_default: true,
  send_enabled: true,
  receive_enabled: true
}

describe('EmailAccountsPanel', () => {
  beforeEach(() => {
    apiMocks.list.mockReset()
    apiMocks.test.mockReset()
    vi.mocked(message.success).mockClear()
    vi.mocked(message.error).mockClear()
  })

  it('renders the account list with the email address', async () => {
    apiMocks.list.mockResolvedValue([account])

    render(<EmailAccountsPanel />)

    expect(await screen.findByText(/me@example\.com/)).toBeTruthy()
    expect(screen.getByText('工作邮箱')).toBeTruthy()
  })

  it('calls the test API when 测试连接 is clicked', async () => {
    apiMocks.list.mockResolvedValue([account])
    apiMocks.test.mockResolvedValue(true)

    render(<EmailAccountsPanel />)
    fireEvent.click(await screen.findByRole('button', { name: '测试连接' }))

    await waitFor(() => expect(apiMocks.test).toHaveBeenCalledWith(account.id))
    expect(message.success).toHaveBeenCalledWith('连接测试成功')
  })
})
