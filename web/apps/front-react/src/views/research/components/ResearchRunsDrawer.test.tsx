import { fireEvent, render } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

const captured = vi.hoisted(() => ({
  columns: [] as any[],
  onOpenRunChat: vi.fn(),
}))

vi.mock('antd', async (importOriginal) => {
  const actual = await importOriginal<any>()
  return {
    ...actual,
    Table: (props: any) => {
      captured.columns = props.columns
      return null
    },
  }
})
vi.mock('@/api/modules/research', () => ({
  researchApi: { listRuns: vi.fn(async () => ({ items: [], count: 0 })) },
}))
vi.mock('@/locales', () => ({ t: (key: string) => key }))
vi.mock('./ResearchRunDetailDrawer', () => ({ ResearchRunDetailDrawer: () => null }))

import { ResearchRunsDrawer } from './ResearchRunsDrawer'
import type { ResearchRun, ResearchTask } from '@/api/modules/research'

const failedRun = {
  run_id: 'run-1',
  status: 'failed',
  report_id: '',
  conversation_id: 123,
  error_code: 'upstream_rejected',
  error_message: 'IP access denied',
} as unknown as ResearchRun

describe('ResearchRunsDrawer failed run chat', () => {
  it('offers an Open chat action for a failed run with a conversation but no report', () => {
    const onOpenReport = vi.fn()
    render(
      <ResearchRunsDrawer
        open
        task={{ task_id: 't1' } as ResearchTask}
        onClose={vi.fn()}
        onOpenReport={onOpenReport}
        onOpenRunChat={captured.onOpenRunChat}
      />,
    )

    const reportColumn = captured.columns.find((column: any) => column.dataIndex === 'report_id')
    const { container } = render(<>{reportColumn.render('', failedRun)}</>)
    const chatButton = Array.from(container.querySelectorAll('button')).find((button) =>
      button.textContent?.includes('research.open_report'),
    )
    expect(chatButton).toBeDefined()
    fireEvent.click(chatButton!)
    expect(captured.onOpenRunChat).toHaveBeenCalledWith(failedRun)
  })

  it('shows a mapped failure reason and keeps raw error values out of the visible column', () => {
    render(<ResearchRunsDrawer open task={{ task_id: 't1' } as ResearchTask} onClose={vi.fn()} onOpenReport={vi.fn()} onOpenRunChat={vi.fn()} />)
    const failureColumn = captured.columns.find((column: any) => column.dataIndex === 'error_code')
    const { container } = render(<>{failureColumn.render('', failedRun)}</>)
    expect(container.textContent).toBe('research.failure_external')
    expect(container.textContent).not.toContain('IP access denied')
    expect(container.textContent).not.toContain('upstream_rejected')
  })
})
