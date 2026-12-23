import { render, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

const captured = vi.hoisted(() => ({ columns: [] as any[], dropdownItems: [] as any[] }))

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<any>()
  return {
    ...actual,
    Table: (props: any) => {
      captured.columns = props.columns
      return null
    },
    Dropdown: (props: any) => {
      captured.dropdownItems = props.menu?.items ?? []
      return null
    },
  }
})
vi.mock('@/api/modules/research', () => ({
  researchApi: {
    listTasks: vi.fn(async () => ({ items: [], count: 0 })),
    pauseTask: vi.fn(),
    resumeTask: vi.fn(),
    deleteTask: vi.fn(),
    runTaskNow: vi.fn(),
  },
}))
vi.mock('@/locales', () => ({ t: (key: string) => key }))
vi.mock('./components/ResearchTaskDrawer', () => ({ ResearchTaskDrawer: () => null }))
vi.mock('./components/ResearchConversationPanel', () => ({ ResearchConversationPanel: () => null }))

import { researchApi, type ResearchTask } from '@/api/modules/research'
import { ResearchCenterView } from './ResearchCenterView'

describe('ResearchCenterView task actions', () => {
  it('keeps the existing delete action available in the task menu', async () => {
    const activeTask = { task_id: 'active-1', status: 'active', name: '任务', description: '说明', schedule_type: 'daily', schedule_config: { time: '09:00' }, next_run_at: 1 } as ResearchTask
    vi.mocked(researchApi.listTasks).mockResolvedValueOnce({ items: [activeTask], count: 1 } as any)

    render(<ResearchCenterView />)
    await waitFor(() => expect(captured.dropdownItems.length).toBeGreaterThan(0))

    const toggle = captured.dropdownItems.find((item: any) => item.key === 'toggle')
    expect(toggle).toBeDefined()
    expect(captured.dropdownItems.find((item: any) => item.key === 'delete')).toBeDefined()
  })
})
