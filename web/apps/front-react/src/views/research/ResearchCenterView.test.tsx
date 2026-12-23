import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<any>()
  return {
    ...actual,
    // 暴露菜单 onClick，让测试能直接触发「立即运行」，不必开 portal。
    Dropdown: ({ children, menu }: any) => (
      <div data-testid="task-dropdown" onClick={() => menu.onClick({ key: 'run' })}>
        {children}
      </div>
    )
  }
})

vi.mock('@/api/modules/research', () => ({
  researchApi: {
    listTasks: vi.fn(async () => ({ items: [], count: 0 })),
    listRuns: vi.fn(async () => ({ items: [], count: 0 })),
    getReport: vi.fn(),
    pauseTask: vi.fn(),
    resumeTask: vi.fn(),
    deleteTask: vi.fn(),
    runTask: vi.fn()
  }
}))
vi.mock('@/locales', () => ({ t: (key: string) => key }))
vi.mock('./components/ResearchTaskDrawer', () => ({ ResearchTaskDrawer: () => null }))
vi.mock('./components/ResearchConversationPanel', () => ({
  ResearchConversationPanel: ({ conversationId, reportId, pendingQuestion }: any) => (
    <div data-testid="embedded-conversation">
      {pendingQuestion ? `pending:${pendingQuestion}` : conversationId || reportId || 'empty'}
    </div>
  )
}))

import { type ResearchRun, type ResearchTask, researchApi } from '@/api/modules/research'
import { ResearchCenterView } from './ResearchCenterView'

describe('ResearchCenterView task list', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(researchApi.listTasks).mockResolvedValue({ items: [], count: 0 })
    vi.mocked(researchApi.listRuns).mockResolvedValue({ items: [], count: 0 })
  })

  it('loads the combined task list for the enabled and paused groups', async () => {
    render(<ResearchCenterView />)
    await waitFor(() => expect(researchApi.listTasks).toHaveBeenCalled())
    expect(vi.mocked(researchApi.listTasks).mock.calls[0][0]).toMatchObject({
      offset: 0,
      limit: 20
    })
    expect(vi.mocked(researchApi.listTasks).mock.calls[0][0]).not.toHaveProperty('status')
  })

  it('does not flash the empty example page while tasks are still loading', async () => {
    let resolveTasks!: (value: any) => void
    vi.mocked(researchApi.listTasks).mockReturnValueOnce(
      new Promise((resolve) => {
        resolveTasks = resolve
      })
    )

    render(<ResearchCenterView />)

    // 首帧数据未就绪：右侧不应渲染示例引导页（arrange_tasks + 6 个框框），否则刷新时会闪一下。
    expect(screen.queryByText('research.arrange_tasks')).toBeNull()
    expect(screen.queryByText('research.example_competitor')).toBeNull()

    resolveTasks({ items: [], count: 0 })
    await waitFor(() => expect(screen.queryByText('research.arrange_tasks')).toBeTruthy())
  })

  it('renders the latest report conclusion in the right pane for the selected task', async () => {
    const task = {
      task_id: 'task-1',
      name: 'Research task',
      description: 'Research brief',
      status: 'active',
      schedule_type: 'daily',
      schedule_config: { time: '09:00' },
      next_run_at: 1
    } as ResearchTask
    vi.mocked(researchApi.listTasks).mockResolvedValueOnce({ items: [task], count: 1 })
    vi.mocked(researchApi.listRuns).mockResolvedValueOnce({
      items: [
        { run_id: 'run-1', report_id: 'report-1', conversation_id: 42, status: 'succeeded' } as any
      ],
      count: 1
    })
    vi.mocked(researchApi.getReport).mockResolvedValueOnce({
      conversation_id: 'conversation-1',
      report: {
        report_id: 'report-1',
        executive_summary: 'Latest conclusion',
        report_markdown: ''
      },
      events: [],
      evidence: [],
      notification_recommendation: { notify: false, reason: '' },
      search_summary: { queries: [], sources_checked: 0, limitations: [] }
    } as any)

    render(<ResearchCenterView />)

    // 右栏直接内嵌该任务最新 run 的对话（含报告与追问），不再需要额外点击打开报告。
    expect(await screen.findByTestId('embedded-conversation')).toBeTruthy()
    expect(screen.getByTestId('embedded-conversation').textContent).toContain('42')
    expect(screen.queryByRole('button', { name: /research.open_full_report/ })).toBeNull()
    expect(screen.queryByRole('button', { name: /research.run_history/ })).toBeNull()
  })

  it('renders each task like an agent entry: avatar, title, next-run caption and an idle chat surface', async () => {
    const task = {
      task_id: 'task-1',
      name: 'Research task',
      description: 'Research brief',
      status: 'active',
      schedule_type: 'daily',
      schedule_config: { time: '09:00' },
      next_run_at: 1
    } as ResearchTask
    vi.mocked(researchApi.listTasks).mockResolvedValueOnce({ items: [task], count: 1 })

    const { container } = render(<ResearchCenterView />)

    // 列表项像 agent 条目：圆角方形头像 + 标题 + 下次执行副标。
    const item = await screen.findByTestId('research-task-item')
    expect(item.querySelector('.rounded-lg')).toBeTruthy()
    expect(item.textContent).toContain('Research task')
    // 右栏是白底整列聊天面，标题栏与消息面分离。
    expect(container.querySelector('.bg-white')).toBeTruthy()
    expect(container.querySelector('header')).toBeTruthy()
  })

  it('keeps the conversation visible while 「立即运行」 refreshes the task list', async () => {
    const task = {
      task_id: 'task-1',
      name: 'Research task',
      description: 'Research brief',
      status: 'active',
      schedule_type: 'daily',
      schedule_config: { time: '09:00' },
      next_run_at: 1
    } as ResearchTask
    vi.mocked(researchApi.listTasks).mockResolvedValue({ items: [task], count: 1 })
    vi.mocked(researchApi.listRuns).mockResolvedValue({
      items: [{ run_id: 'run-1', conversation_id: 42, status: 'succeeded' } as any],
      count: 1
    })
    vi.mocked(researchApi.runTask).mockResolvedValue({ run_id: 'new-run' } as any)
    let resolveRefresh!: (value: any) => void
    vi.mocked(researchApi.listTasks)
      .mockImplementationOnce(async () => ({ items: [task], count: 1 }))
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolveRefresh = resolve
          })
      )

    render(<ResearchCenterView />)
    await screen.findByTestId('embedded-conversation')

    fireEvent.click(screen.getAllByTestId('task-dropdown')[0])
    await waitFor(() => expect(researchApi.runTask).toHaveBeenCalled())

    // 刷新任务列表期间右栏对话不应被 Spin 替换（用户看到的「白屏」）。
    expect(screen.getByTestId('embedded-conversation')).toBeTruthy()
    resolveRefresh({ items: [task], count: 1 })
  })

  it('keeps the conversation visible while the new run is being fetched', async () => {
    const task = {
      task_id: 'task-1',
      name: 'Research task',
      description: 'Research brief',
      status: 'active',
      schedule_type: 'daily',
      schedule_config: { time: '09:00' },
      next_run_at: 1
    } as ResearchTask
    vi.mocked(researchApi.listTasks).mockResolvedValue({ items: [task], count: 1 })
    vi.mocked(researchApi.listRuns).mockResolvedValueOnce({
      items: [{ run_id: 'old-run', conversation_id: 42, status: 'succeeded' } as any],
      count: 1
    })
    let resolveRuns!: (value: any) => void
    vi.mocked(researchApi.listRuns).mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveRuns = resolve
        })
    )
    vi.mocked(researchApi.runTask).mockResolvedValue({ run_id: 'new-run' } as any)

    render(<ResearchCenterView />)
    await screen.findByTestId('embedded-conversation')

    fireEvent.click(screen.getAllByTestId('task-dropdown')[0])
    await waitFor(() => expect(researchApi.runTask).toHaveBeenCalled())

    // 拉取新 run 期间右栏对话不应被 Spin 替换（用户看到的「白屏」）。
    expect(screen.getByTestId('embedded-conversation')).toBeTruthy()
    resolveRuns({
      items: [{ run_id: 'new-run', conversation_id: 42, status: 'queued' } as any],
      count: 1
    })
  })

  it('passes the task description as a pending question right after 立即运行', async () => {
    const task = {
      task_id: 'task-1',
      name: 'Research task',
      description: '检查竞品动态',
      status: 'active',
      schedule_type: 'daily',
      schedule_config: { time: '09:00' },
      next_run_at: 1
    } as ResearchTask
    vi.mocked(researchApi.listTasks).mockResolvedValue({ items: [task], count: 1 })
    vi.mocked(researchApi.listRuns).mockResolvedValue({
      items: [{ run_id: 'old-run', conversation_id: 42, status: 'succeeded' } as any],
      count: 1
    })
    vi.mocked(researchApi.runTask).mockResolvedValue({ run_id: 'new-run' } as any)

    render(<ResearchCenterView />)
    await screen.findByTestId('embedded-conversation')

    fireEvent.click(screen.getAllByTestId('task-dropdown')[0])
    // 点击后立即把任务说明作为乐观消息传给对话面板，不等新 run 的会话号轮询回来。
    await waitFor(() =>
      expect(screen.getByTestId('embedded-conversation').textContent).toBe('pending:检查竞品动态')
    )
  })

  it('switches the right pane to the task that was run from an idle page', async () => {
    const first = {
      task_id: 'task-1',
      name: 'First task',
      description: '第一个任务',
      status: 'active',
      schedule_type: 'daily',
      schedule_config: { time: '09:00' },
      next_run_at: 1
    } as ResearchTask
    const second = {
      task_id: 'task-2',
      name: 'Second task',
      description: '第二个任务竞品研究',
      status: 'active',
      schedule_type: 'daily',
      schedule_config: { time: '09:00' },
      next_run_at: 1
    } as ResearchTask
    vi.mocked(researchApi.listTasks).mockResolvedValue({ items: [first, second], count: 2 })
    vi.mocked(researchApi.listRuns).mockResolvedValue({
      items: [{ run_id: 'old-run', conversation_id: 42, status: 'succeeded' } as ResearchRun],
      count: 1
    })
    vi.mocked(researchApi.runTask).mockResolvedValue({ run_id: 'new-run' } as ResearchRun)

    render(<ResearchCenterView />)
    await screen.findByTestId('embedded-conversation')

    // 空闲页上直接对第二个任务点「立即执行」：右栏应切到该任务并显示它的乐观消息，
    // 而不是空白（当前 handleRunNow 不改选中任务，latestRun.taskId 与选中任务不匹配 → 空白）。
    fireEvent.click(screen.getAllByTestId('task-dropdown')[1])
    await waitFor(() => expect(researchApi.runTask).toHaveBeenCalledWith('task-2'))
    await waitFor(() =>
      expect(screen.getByTestId('embedded-conversation').textContent).toBe(
        'pending:第二个任务竞品研究'
      )
    )
  })

  it('never prints undefined in the webhook receive url when endpoint is missing', async () => {
    const task = {
      task_id: 'task-1',
      name: 'Webhook task',
      description: 'Webhook brief',
      status: 'active',
      trigger_source: 'webhook',
      trigger_config: {},
      schedule_type: 'daily',
      schedule_config: { time: '09:00' },
      next_run_at: 1
    } as ResearchTask
    vi.mocked(researchApi.listTasks).mockResolvedValueOnce({ items: [task], count: 1 })

    const { container } = render(<ResearchCenterView />)
    await screen.findByTestId('research-task-item')

    expect(container.querySelector('header')?.textContent || '').not.toContain('undefined')
  })

  it('keeps the header free of action buttons so the chat surface stays clean', async () => {
    const task = {
      task_id: 'task-1',
      name: 'Research task',
      description: 'Research brief',
      status: 'active',
      schedule_type: 'daily',
      schedule_config: { time: '09:00' },
      next_run_at: 1
    } as ResearchTask
    vi.mocked(researchApi.listTasks).mockResolvedValueOnce({ items: [task], count: 1 })

    const { container } = render(<ResearchCenterView />)
    await screen.findByTestId('research-task-item')

    // 头部只保留头像、标题与下次执行时间；编辑与立即执行都收进列表项的「⋯」菜单。
    const header = container.querySelector('header')
    expect(header?.textContent).not.toContain('research.edit_task')
    expect(header?.textContent).not.toContain('research.run_now')
  })
})
