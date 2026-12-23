import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { message } from 'antd'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { EmailAccountResponse, PendingEmailSend } from '@/api/modules/email-account'

const apiMocks = vi.hoisted(() => ({
  list: vi.fn(),
  listPendingSends: vi.fn(),
  resolvePendingSend: vi.fn()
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

const pending: PendingEmailSend = {
  pending_id: 'p-1',
  account_id: 1,
  to: 'boss@example.com',
  subject: '研究报告',
  body: '本周研究摘要',
  status: 'pending',
  expires_at: 0
}

describe('EmailAccountsPanel 待确认发信', () => {
  beforeEach(() => {
    apiMocks.list.mockReset()
    apiMocks.listPendingSends.mockReset()
    apiMocks.resolvePendingSend.mockReset()
    vi.mocked(message.success).mockClear()
    vi.mocked(message.error).mockClear()
  })

  it('renders the pending send list with to/subject/body', async () => {
    apiMocks.list.mockResolvedValue([account])
    apiMocks.listPendingSends.mockResolvedValue([pending])

    render(<EmailAccountsPanel />)

    expect(await screen.findByText('待确认发信')).toBeTruthy()
    expect(screen.getByText('研究报告')).toBeTruthy()
    expect(screen.getByText(/boss@example\.com/)).toBeTruthy()
    expect(screen.getByText('本周研究摘要')).toBeTruthy()
  })

  it('resolves with confirmed and removes the item on 确认发送', async () => {
    apiMocks.list.mockResolvedValue([account])
    apiMocks.listPendingSends.mockResolvedValue([pending])
    apiMocks.resolvePendingSend.mockResolvedValue(true)

    render(<EmailAccountsPanel />)
    await screen.findByText('待确认发信')

    fireEvent.click(screen.getByRole('button', { name: '确认发送' }))

    await waitFor(() =>
      expect(apiMocks.resolvePendingSend).toHaveBeenCalledWith('p-1', 'confirmed')
    )
    expect(message.success).toHaveBeenCalledWith('已确认发送')
    await waitFor(() => expect(screen.queryByText('研究报告')).toBeNull())
  })

  it('resolves with ignored on 忽略', async () => {
    apiMocks.list.mockResolvedValue([account])
    apiMocks.listPendingSends.mockResolvedValue([pending])
    apiMocks.resolvePendingSend.mockResolvedValue(true)

    render(<EmailAccountsPanel />)
    await screen.findByText('待确认发信')

    fireEvent.click(screen.getByRole('button', { name: /忽\s*略/ }))

    await waitFor(() => expect(apiMocks.resolvePendingSend).toHaveBeenCalledWith('p-1', 'ignored'))
    await waitFor(() => expect(screen.queryByText('研究报告')).toBeNull())
  })

  it('hides the section when there are no pending sends', async () => {
    apiMocks.list.mockResolvedValue([account])
    apiMocks.listPendingSends.mockResolvedValue([])

    render(<EmailAccountsPanel />)

    await screen.findByText('工作邮箱')
    expect(screen.queryByText('待确认发信')).toBeNull()
  })
})
