import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resetQueueCountCache } from '../useQueueCount'
import QueueView from './QueueView'

const feedback = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }))
vi.mock('antd', async (importActual) => ({
  ...(await importActual<typeof import('antd')>()),
  message: feedback
}))
const api = vi.hoisted(() => ({
  queueDocuments: vi.fn(),
  queueDocumentCount: vi.fn(),
  documentPages: vi.fn(),
  retryQueueTasks: vi.fn()
}))
const space = vi.hoisted(() => ({ spaceId: 'space-hash' }))
const computedStyle = window.getComputedStyle
vi.spyOn(window, 'getComputedStyle').mockImplementation((element) => computedStyle(element))
vi.mock('@/api/modules/wiki', () => ({
  default: {
    ...api
  }
}))
vi.mock('@/stores/modules/space', () => ({
  useSpaceStore: (selector: (state: typeof space) => unknown) => selector(space)
}))
vi.mock('@/hooks/useResponsive', () => ({ useResponsive: () => ({ isMobile: false }) }))
vi.mock('@/locales', () => ({
  t: (key: string, params?: { count?: number }) =>
    params?.count === undefined ? key : `${key}:${params.count}`
}))
vi.mock('@km/shared-utils', () => ({ getFormatTimeStamp: () => 'formatted-time' }))
vi.mock('@km/shared-components-react', () => ({
  SvgIcon: () => <svg />,
  Search: ({ onDebouncedChange }: { onDebouncedChange: (value: string) => void }) => (
    <input aria-label="search" onChange={(event) => onDebouncedChange(event.target.value)} />
  ),
  Tabs: ({
    items,
    onChange
  }: {
    items: { key: string; label: React.ReactNode }[]
    onChange: (key: string) => void
  }) => (
    <div>
      {items.map((item) => (
        <button key={item.key} onClick={() => onChange(item.key)}>
          {item.label}
        </button>
      ))}
    </div>
  )
}))
const document = (file_id: string, retry_task_ids = ['shared-task']) => ({
  file_id,
  title: file_id,
  library_id: 'library',
  library_name: 'Library',
  status: 'failed',
  generation_status: 'success',
  page_counts: {
    total: 12,
    success: 11,
    failed: 1,
    processing: 0,
    pending: 0,
    waiting: 0,
    not_required: 0
  },
  retry_eligible: true,
  retry_task_ids,
  failure_summary: 'index failed',
  updated_time: 1
})
const response = (items = [document('doc-a'), document('doc-b')]) => ({
  items,
  total: items.length,
  status_counts: { failed: items.length, pending: 0, processing: 0, success: 0, waiting: 1 },
  page: 1,
  size: 10
})
// 该套件用例走 userEvent + antd Table/Tabs 渲染，在 CI/本地冷启动下常超过默认 5s，
// 逻辑无问题（放宽到 25s 后全部通过），这里统一放宽超时避免误报。
vi.setConfig({ testTimeout: 25_000 })

describe('document queue', () => {
  it('read-only documents cannot be selected or retried', async () => {
    api.queueDocuments.mockResolvedValue(
      response([{ ...document('readonly'), retry_eligible: false, retry_task_ids: [] }])
    )
    render(<QueueView canViewStats />)
    await screen.findByRole('button', { name: 'readonly' })
    expect(screen.getByRole('button', { name: /action\.retry/ })).toBeDisabled()
    expect(screen.getAllByRole('checkbox').every((input) => input.hasAttribute('disabled'))).toBe(
      true
    )
  })
  it('search and status changes reset pagination and ignore older searches', async () => {
    let finish: (value: unknown) => void = () => {}
    render(<QueueView canViewStats />)
    await screen.findByRole('button', { name: 'doc-a' })
    api.queueDocuments.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = resolve
        })
    )
    await userEvent.type(screen.getByRole('textbox', { name: 'search' }), 'x')
    await userEvent.click(screen.getByRole('button', { name: /wiki\.queue\.filter_waiting/ }))
    await waitFor(() =>
      expect(api.queueDocuments).toHaveBeenLastCalledWith(
        expect.objectContaining({ keyword: 'x', status: 'waiting', page: 1 })
      )
    )
    await act(async () => finish(response([document('old-search')])))
    expect(screen.queryByRole('button', { name: 'old-search' })).not.toBeInTheDocument()
  })
  it('keeps later batches retryable when one request fails', async () => {
    api.queueDocuments.mockResolvedValue(
      response([
        document(
          'doc-a',
          Array.from({ length: 101 }, (_, i) => `task-${i}`)
        )
      ])
    )
    api.retryQueueTasks.mockRejectedValueOnce(new Error('retry unavailable'))
    render(<QueueView canViewStats />)
    await screen.findByRole('button', { name: 'doc-a' })
    await userEvent.click(screen.getByRole('button', { name: /action\.retry/ }))
    await waitFor(() => expect(api.retryQueueTasks).toHaveBeenCalledTimes(2))
    expect(api.retryQueueTasks.mock.calls[1][0]).toEqual(['task-100'])
    await waitFor(() => expect(api.queueDocuments).toHaveBeenCalledTimes(2))
  })

  beforeEach(() => {
    vi.clearAllMocks()
    resetQueueCountCache()
    space.spaceId = 'space-hash'
    api.queueDocuments.mockResolvedValue(response())
    api.queueDocumentCount.mockResolvedValue({
      total: 3,
      status_counts: { failed: 2, pending: 0, processing: 0, success: 0, waiting: 1 }
    })
    api.documentPages.mockResolvedValue({ document: document('doc-a'), items: [], total: 0 })
    api.retryQueueTasks.mockImplementation(async (ids: string[]) => ({
      results: ids.map((id) => ({ id, success: true }))
    }))
  })
  it('opens document pages without linking to the source and counts documents', async () => {
    render(<QueueView canViewStats />)
    await screen.findByRole('button', { name: 'doc-a' })
    expect(screen.getAllByText('wiki.queue.document_status').length).toBeGreaterThan(0)
    expect(screen.queryByText('wiki.queue.related_pages')).not.toBeInTheDocument()
    expect(screen.queryByText('wiki.queue.generation_status')).not.toBeInTheDocument()
    expect(screen.queryByText('wiki.queue.page_summary')).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'doc-a' }))
    await waitFor(() =>
      expect(api.documentPages).toHaveBeenCalledWith('doc-a', {
        space_id: 'space-hash',
        page: 1,
        size: 10
      })
    )
    expect(screen.queryByRole('link', { name: 'doc-a' })).not.toBeInTheDocument()
    expect(screen.getByText('wiki.queue.summary_all').parentElement?.textContent).toContain('3')
    // 卡片与 tab 一一对应：排队中只统计 pending，已暂停单独统计 waiting，不再合并展示。
    // 用 within 精确匹配数值节点：toContain("0") 在「10」上也会通过，断言等于没写。
    const summaryValue = (label: string): HTMLElement | null => {
      const card = screen.getByText(label).parentElement?.parentElement
      return card ? within(card).getByText(/^\d+$/).closest('span') : null
    }
    expect(summaryValue('wiki.queue.summary_pending')?.textContent).toBe('0')
    expect(summaryValue('wiki.queue.summary_waiting')?.textContent).toBe('1')
  })
  it('loads document count once and exposes no manual refresh button', async () => {
    render(<QueueView canViewStats />)
    await screen.findByRole('button', { name: 'doc-a' })
    await waitFor(() => expect(api.queueDocumentCount).toHaveBeenCalledTimes(1))
    expect(api.queueDocumentCount).toHaveBeenCalledWith({
      space_id: 'space-hash',
      keyword: undefined
    })
    expect(screen.queryByRole('button', { name: /action\.refresh/ })).not.toBeInTheDocument()
    expect(api.queueDocuments).toHaveBeenCalledTimes(1)
  })
  it('无统计权限时保留队列列表但不渲染统计、不请求统计数据', async () => {
    render(<QueueView canViewStats={false} />)
    await screen.findByRole('button', { name: 'doc-a' })

    expect(screen.queryByText('wiki.queue.stats_title')).not.toBeInTheDocument()
    expect(screen.queryByText('wiki.queue.summary_all')).not.toBeInTheDocument()
    expect(screen.queryByText(/wiki\.queue\.filter_failed\d/)).not.toBeInTheDocument()
    expect(api.queueDocumentCount).not.toHaveBeenCalled()
  })
  it('deduplicates shared tasks across selected documents and retains server aggregation', async () => {
    render(<QueueView canViewStats />)
    await screen.findByRole('button', { name: 'doc-a' })
    await userEvent.click(screen.getAllByRole('checkbox')[0])
    await userEvent.click(screen.getByRole('button', { name: /wiki\.queue\.retry_selected:2/ }))
    await waitFor(() =>
      expect(api.retryQueueTasks).toHaveBeenCalledWith(['shared-task'], 'space-hash')
    )
    await waitFor(() => expect(api.queueDocuments).toHaveBeenCalledTimes(2))
    expect(screen.getAllByText('index failed')).toHaveLength(2)
  })
  it('batches 101 tasks in requests of at most 100', async () => {
    api.queueDocuments.mockResolvedValue(
      response([
        document(
          'doc-a',
          Array.from({ length: 101 }, (_, i) => `task-${i}`)
        )
      ])
    )
    render(<QueueView canViewStats />)
    await screen.findByRole('button', { name: 'doc-a' })
    await userEvent.click(screen.getByRole('button', { name: /action\.retry/ }))
    await waitFor(() => expect(api.retryQueueTasks).toHaveBeenCalledTimes(2))
    expect(api.retryQueueTasks.mock.calls.map((call) => call[0].length)).toEqual([100, 1])
  })
  it('shows one success toast for all retried tasks', async () => {
    api.queueDocuments.mockResolvedValue(
      response([
        document(
          'doc-a',
          Array.from({ length: 101 }, (_, i) => `task-${i}`)
        )
      ])
    )
    render(<QueueView canViewStats />)
    await screen.findByRole('button', { name: 'doc-a' })
    await userEvent.click(screen.getByRole('button', { name: /action\.retry/ }))
    await waitFor(() => expect(feedback.success).toHaveBeenCalledTimes(1))
    expect(feedback.success).toHaveBeenCalledWith('wiki.queue.retry_success:101')
    expect(feedback.error).not.toHaveBeenCalled()
  })
  it('shows one partial failure toast for failed retries', async () => {
    api.retryQueueTasks.mockResolvedValueOnce({
      results: [
        { id: 'task-a', success: true },
        { id: 'task-b', success: false, error: 'boom' }
      ]
    })
    render(<QueueView canViewStats />)
    await screen.findByRole('button', { name: 'doc-a' })
    await userEvent.click(screen.getAllByRole('button', { name: /action\.retry/ })[0])
    await waitFor(() => expect(feedback.error).toHaveBeenCalledTimes(1))
    expect(feedback.error).toHaveBeenCalledWith('wiki.queue.retry_partial_failed:1')
    expect(feedback.success).toHaveBeenCalledTimes(1)
  })
  it('shows load errors and supports retry', async () => {
    api.queueDocuments.mockRejectedValueOnce(new Error('unavailable'))
    render(<QueueView canViewStats />)
    await screen.findByText('unavailable')
    await userEvent.click(screen.getByRole('button', { name: /action\.retry/ }))
    await screen.findByRole('button', { name: 'doc-a' })
  })
  it('ignores old space results and retry completion', async () => {
    let finish: (value: unknown) => void = () => {}
    api.retryQueueTasks.mockImplementation(
      () =>
        new Promise((resolve) => {
          finish = resolve
        })
    )
    const view = render(<QueueView canViewStats />)
    await screen.findByRole('button', { name: 'doc-a' })
    await userEvent.click(screen.getAllByRole('button', { name: /action\.retry/ })[0])
    space.spaceId = 'new-space'
    api.queueDocuments.mockResolvedValue(response([document('new-doc')]))
    view.rerender(<QueueView canViewStats />)
    await screen.findByRole('button', { name: 'new-doc' })
    const calls = api.queueDocuments.mock.calls.length
    await act(async () => finish({ results: [{ id: 'shared-task', success: true }] }))
    expect(api.queueDocuments).toHaveBeenCalledTimes(calls)
    expect(screen.queryByRole('button', { name: 'doc-a' })).not.toBeInTheDocument()
  })
})
