import { render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { getResearchFailureMessage } from '../utils'
import { extractResearchToolCalls, ResearchRunDetailDrawer } from './ResearchRunDetailDrawer'

const { messages } = vi.hoisted(() => ({ messages: vi.fn() }))

vi.mock('antd', async (importOriginal) => ({
  ...(await importOriginal<typeof import('antd')>()),
  Drawer: ({ children, open }: any) => (open ? <div>{children}</div> : null),
  Alert: ({ message, description }: any) => (
    <div data-testid="run-error">
      {message}
      {description}
    </div>
  ),
  Empty: ({ description }: any) => <div>{description}</div>,
  Spin: () => <div>loading</div>,
  Tag: ({ children }: any) => <span>{children}</span>
}))

vi.mock('@/api/modules/conversation', () => ({ default: { messasges: messages } }))

const failedRun: any = {
  run_id: 'run-hash',
  status: 'failed',
  error_code: 'result_delivery_missing',
  error_message: 'research Agent completed without a sandbox result delivery',
  conversation_id: 'conversation-hash',
  duration_ms: 348799,
  attempt: 1
}

describe('extractResearchToolCalls', () => {
  it('extracts only tool_call records and parses stringified data', () => {
    const calls = extractResearchToolCalls([
      {
        process_records: [
          { step_code: 'skill_load', status: 'completed', message: '技能加载' },
          {
            step_code: 'tool_call',
            status: 'failed',
            message: '工具 web_fetch 执行状态: failed',
            data: JSON.stringify({
              tool_name: 'web_fetch',
              function_name: 'web_fetch',
              status: 'failed',
              turn_number: 21,
              duration_ms: 5000,
              error_msg: 'dial tcp i/o timeout',
              arguments: '{"url":"https://learn.chatgpt.com"}'
            })
          }
        ]
      }
    ])

    expect(calls).toHaveLength(1)
    expect(calls[0]).toMatchObject({
      toolName: 'web_fetch',
      status: 'failed',
      turnNumber: 21,
      durationMs: 5000,
      errorMsg: 'dial tcp i/o timeout'
    })
  })

  it('returns an empty list when there are no tool_call records', () => {
    expect(extractResearchToolCalls([{ process_records: [{ step_code: 'skill_load' }] }])).toEqual(
      []
    )
    expect(extractResearchToolCalls(undefined as any)).toEqual([])
  })
})

describe('ResearchRunDetailDrawer', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    messages.mockResolvedValue({
      data: {
        messages: [
          {
            id: 'message-1',
            process_records: [
              {
                step_code: 'tool_call',
                status: 'success',
                message: '工具 web-search 执行状态: success',
                data: {
                  tool_name: 'web-search',
                  status: 'success',
                  turn_number: 20,
                  duration_ms: 800,
                  error_msg: ''
                }
              },
              {
                step_code: 'tool_call',
                status: 'failed',
                message: '工具 web_fetch 执行状态: failed',
                data: {
                  tool_name: 'web_fetch',
                  status: 'failed',
                  turn_number: 21,
                  duration_ms: 5000,
                  error_msg: 'dial tcp i/o timeout'
                }
              }
            ]
          }
        ]
      }
    })
  })

  it('shows the error code and message clearly, then renders the tool call chain with failures highlighted', async () => {
    render(<ResearchRunDetailDrawer open run={failedRun} onClose={vi.fn()} />)

    expect(screen.getByTestId('run-error').textContent).toContain('result_delivery_missing')
    expect(screen.getByTestId('run-error').textContent).toContain(
      getResearchFailureMessage(failedRun.error_code, failedRun.error_message, 0)
    )

    await waitFor(() =>
      expect(messages).toHaveBeenCalledWith(
        'conversation-hash',
        expect.objectContaining({ direction: 'asc' })
      )
    )
    await waitFor(() => expect(screen.getByText(/web_fetch/)).toBeTruthy())
    expect(screen.getByTestId('tool-failed-1').textContent).toContain('dial tcp i/o timeout')
  })
})
