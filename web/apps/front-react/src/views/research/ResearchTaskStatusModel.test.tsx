import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<any>()
  return {
    ...actual,
    Dropdown: ({ children, menu }: any) => (
      <div data-testid="task-dropdown">
        {menu.items.map((item: any) => (
          <button key={item.key} onClick={() => menu.onClick({ key: item.key })}>{item.label}</button>
        ))}
        {children}
      </div>
    ),
    Modal: { ...actual.Modal, confirm: (opts: any) => opts.onOk() },
  }
})

vi.mock('@/api/modules/research', () => ({
  researchApi: {
    listTasks: vi.fn(async () => ({ items: [], count: 0 })),
    listRuns: vi.fn(async () => ({ items: [], count: 0 })),
    getReport: vi.fn(),
    pauseTask: vi.fn(async () => {}),
    resumeTask: vi.fn(async () => {}),
    deleteTask: vi.fn(async () => {}),
    runTask: vi.fn(async () => ({})),
  },
}))
vi.mock('@/locales', () => ({ t: (key: string) => key }))
vi.mock('./components/ResearchTaskDrawer', () => ({ ResearchTaskDrawer: () => null }))
vi.mock('./components/ResearchConversationPanel', () => ({ ResearchConversationPanel: () => null }))

import { researchApi, type ResearchTask } from '@/api/modules/research'
import { ResearchCenterView } from './ResearchCenterView'

const makeTask = (status: string): ResearchTask => ({
  task_id: 'task-1', name: 'Research task', description: 'Research brief', status,
  schedule_type: 'daily', schedule_config: { time: '09:00' }, next_run_at: 1,
} as ResearchTask)

describe('ResearchCenterView task status model', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(researchApi.listTasks).mockResolvedValue({ items: [], count: 0 })
    vi.mocked(researchApi.listRuns).mockResolvedValue({ items: [], count: 0 })
  })

  it('offers 删除 instead of 归档 in the task menu', async () => {
    vi.mocked(researchApi.listTasks).mockResolvedValue({ items: [makeTask('active')], count: 1 })
    render(<ResearchCenterView />)
    await waitFor(() => expect(screen.getAllByText('research.delete').length).toBeGreaterThan(0))
    expect(screen.queryByText('research.archive')).toBeNull()
  })

  it('deletes a task through the delete API', async () => {
    vi.mocked(researchApi.listTasks).mockResolvedValue({ items: [makeTask('active')], count: 1 })
    render(<ResearchCenterView />)
    await waitFor(() => expect(screen.getAllByText('research.delete').length).toBeGreaterThan(0))
    fireEvent.click(screen.getAllByText('research.delete')[0])
    await waitFor(() => expect(researchApi.deleteTask).toHaveBeenCalledWith('task-1'))
  })

  it('shows a 已完成 group when a completed task exists', async () => {
    vi.mocked(researchApi.listTasks).mockResolvedValue({ items: [makeTask('completed')], count: 1 })
    render(<ResearchCenterView />)
    await waitFor(() => expect(screen.getByText('research.status_completed')).toBeTruthy())
  })

  it('offers 重新开启 (not 恢复) in the menu of a completed task', async () => {
    vi.mocked(researchApi.listTasks).mockResolvedValue({ items: [makeTask('completed')], count: 1 })
    render(<ResearchCenterView />)
    await waitFor(() => expect(screen.getByText('research.reopen')).toBeTruthy())
    expect(screen.queryByText('research.resume')).toBeNull()
  })

  it('still offers 恢复 (not 重新开启) in the menu of a paused task', async () => {
    vi.mocked(researchApi.listTasks).mockResolvedValue({ items: [makeTask('paused')], count: 1 })
    render(<ResearchCenterView />)
    await waitFor(() => expect(screen.getByText('research.resume')).toBeTruthy())
    expect(screen.queryByText('research.reopen')).toBeNull()
  })
})
