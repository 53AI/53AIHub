import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<Record<string, unknown>>()
  return { ...actual, Dropdown: ({ children }: { children?: ReactNode }) => <div>{children}</div> }
})

const pendingApi = vi.hoisted(() => ({
  listPendingActions: vi.fn(async () => []),
  confirmPendingAction: vi.fn(async () => {}),
  ignorePendingAction: vi.fn(async () => {})
}))

vi.mock('@/api/modules/research', () => ({
  researchApi: {
    listTasks: vi.fn(async () => ({ items: [], count: 0 })),
    listRuns: vi.fn(async () => ({ items: [], count: 0 })),
    getReport: vi.fn(),
    pauseTask: vi.fn(),
    resumeTask: vi.fn(),
    deleteTask: vi.fn(),
    runTask: vi.fn(),
    ...pendingApi
  }
}))
vi.mock('@/locales', () => ({ t: (key: string) => key }))
vi.mock('./components/ResearchTaskDrawer', () => ({ ResearchTaskDrawer: () => null }))
vi.mock('./components/ResearchConversationPanel', () => ({
  ResearchConversationPanel: () => <div data-testid="embedded-conversation" />
}))

import { researchApi } from '@/api/modules/research'
import { ResearchCenterView } from './ResearchCenterView'

describe('ResearchCenterView pending actions', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(researchApi.listTasks).mockResolvedValue({ items: [], count: 0 })
    vi.mocked(researchApi.listRuns).mockResolvedValue({ items: [], count: 0 })
    pendingApi.listPendingActions.mockResolvedValue([])
  })

  it('loads and shows pending actions, calling confirm then reloading', async () => {
    pendingApi.listPendingActions.mockResolvedValueOnce([
      {
        action_id: 'pa-9',
        category: 'deep_dive',
        text: '建议跟进一次',
        confidence: 'high',
        status: 'pending',
        expires_at: 0,
        created_time: 0,
        task_id: 1,
        run_id: 'r',
        report_id: 'rp'
      }
    ])

    render(<ResearchCenterView />)
    await waitFor(() => expect(pendingApi.listPendingActions).toHaveBeenCalled())
    expect(await screen.findByText('建议跟进一次')).toBeTruthy()

    fireEvent.click(screen.getByTestId('pending-confirm-pa-9'))
    await waitFor(() => expect(pendingApi.confirmPendingAction).toHaveBeenCalledWith('pa-9'))
    await waitFor(() => expect(pendingApi.listPendingActions).toHaveBeenCalledTimes(2))
  })

  it('ignores a pending action', async () => {
    pendingApi.listPendingActions.mockResolvedValueOnce([
      {
        action_id: 'pa-10',
        category: 'verify',
        text: '需确认配置',
        confidence: 'high',
        status: 'pending',
        expires_at: 0,
        created_time: 0,
        task_id: 1,
        run_id: 'r',
        report_id: 'rp'
      }
    ])
    render(<ResearchCenterView />)
    await screen.findByText('需确认配置')
    fireEvent.click(screen.getByTestId('pending-ignore-pa-10'))
    await waitFor(() => expect(pendingApi.ignorePendingAction).toHaveBeenCalledWith('pa-10'))
  })
})
