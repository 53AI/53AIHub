import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { t } from '@/locales'

const agentRun = vi.hoisted(() => ({
  enabled: true,
  recover: vi.fn(async () => ({ run: null, isrunning: false })),
  cancel: vi.fn(async () => {}),
  disconnect: vi.fn(),
  events: [] as any[],
  currentRun: null as any,
  setCurrentRun: vi.fn(),
  connectionStatus: 'connected'
}))

vi.mock('@km/shared-business/chat', () => ({
  ChatConfigProvider: ({ children }: any) => <div>{children}</div>,
  ChatMessages: ({ messageList }: any) => (
    <div data-testid="chat-messages">
      {messageList?.map((m: any) => (
        <div key={m.id}>
          {m.question}
          {m.answer}
          {m.loading ? <span data-testid="chat-waiting-bubble">waiting</span> : null}
        </div>
      ))}
      {messageList?.some((m: any) => m.error) ? (
        <span data-testid="agent-error-bubble">error</span>
      ) : null}
    </div>
  ),
  ChatInput: ({ onSend }: any) => (
    <div data-testid="chat-input">
      <button data-testid="chat-send" onClick={() => onSend?.('帮我分析竞品')}>
        send
      </button>
    </div>
  ),
  useAgentRun: () => agentRun,
  AGENT_RUN_RUNNING_STATUSES: ['queued', 'running', 'requires_action'],
  AGENT_RUN_TERMINAL_EVENTS: ['run.completed', 'run.failed', 'run.cancelled'],
  applyAgentRunProjectionEvents: vi.fn(
    (current: any) =>
      current || {
        messageId: '42',
        scopeId: '42',
        lastSeq: 1,
        message: {
          id: '42',
          role: 'assistant',
          answer: '',
          loading: true,
          process_records: [{ step_code: 'tool_execution', status: 'completed' }]
        }
      }
  ),
  mergeAgentRunProjectionIntoMessage: vi.fn((_current: any, projected: any) => projected),
  processStreamDataItem: vi.fn(),
  formatRagStats: vi.fn()
}))
vi.mock('@/api/modules/research', () => ({ researchApi: { getReport: vi.fn() } }))
vi.mock('@/api/modules/chat', () => ({ default: { completions: vi.fn(async () => ({})) } }))
vi.mock('@/api/modules/conversation', () => ({
  default: { messasges: vi.fn(async () => ({ data: { data: { messages: [] } } })) }
}))
vi.mock('@/adapters/chat-adapters', () => ({ chatAdapters: {} }))
vi.mock('@/stores/modules/enterprise', () => ({
  useEnterpriseStore: (selector: any) => selector({ language: 'zh-cn' })
}))
vi.mock('@/locales', () => ({ t: (key: string) => key }))
vi.mock('./ResearchReportView', () => ({
  ResearchReportView: () => <div data-testid="report-view" />
}))

import {
  formatResearchEmailDeliverySummary,
  ResearchConversationPanel,
  toResearchChatMessages
} from './ResearchConversationPanel'

describe('toResearchChatMessages', () => {
  it('keeps the stored process records so the skill run stays visible', () => {
    const messages = toResearchChatMessages(
      [
        {
          id: 7,
          message: JSON.stringify([{ role: 'user', content: '/continuous-research 竞品动态' }]),
          answer: '报告正文',
          process_records: [{ step_code: 'knowledge_search', status: 'completed' }]
        }
      ],
      '执行结果'
    )

    expect(messages).toHaveLength(1)
    expect(messages[0].id).toBe(7)
    expect(messages[0].question).toBe('执行结果')
    expect(messages[0].process_records).toEqual([
      { step_code: 'knowledge_search', status: 'completed' }
    ])
    expect(messages[0].loading).toBe(false)
  })

  it('formats an initial JSON report answer as readable Markdown', () => {
    const result = toResearchChatMessages([
      {
        id: 'message-1',
        message: '[{"role":"user","content":"/continuous-research 执行研究"}]',
        answer: '{"executive_summary":"总体结论","report_markdown":"# 可读报告"}'
      }
    ])

    expect(result[0]?.answer).toContain('# 可读报告')
    expect(result[0]?.answer).toContain('> **research.panel_conclusion**')
    expect(result[0]?.answer).toContain('> 总体结论')
  })

  it('does not duplicate the conclusion card when the report already contains the summary', () => {
    const result = toResearchChatMessages([
      {
        id: 'message-2',
        message: '[{"role":"user","content":"/continuous-research 执行研究"}]',
        answer:
          '{"executive_summary":"总体结论已写入正文","report_markdown":"# 可读报告\\n\\n总体结论已写入正文"}'
      }
    ])

    expect(result[0]?.answer).toBe('# 可读报告\n\n总体结论已写入正文')
  })

  it('renders a legacy fact-contract JSON answer without empty headings', () => {
    const legacy = JSON.stringify({
      executive_summary: '本窗口最重要的变化。',
      facts: [
        {
          claim: '火山引擎发布托管 Agent 平台',
          event_date: '2026-12-16',
          evidence_level: 'corroborated',
          sources: ['https://example.com/a', 'https://example.com/b'],
          note: '厂商自述口径'
        }
      ]
    })
    const result = toResearchChatMessages([
      {
        id: 'message-legacy',
        message: '[{"role":"user","content":"/continuous-research go"}]',
        answer: legacy
      }
    ])

    expect(result[0]?.answer).toContain('本窗口最重要的变化。')
    expect(result[0]?.answer).toContain('火山引擎发布托管 Agent 平台')
    expect(result[0]?.answer).toContain('https://example.com/a')
    expect(result[0]?.answer).not.toMatch(/^##\s*$/m)
  })

  it('keeps an unrecognized JSON answer as raw text', () => {
    const raw = '{"foo":"bar"}'
    const result = toResearchChatMessages([
      {
        id: 'message-unknown',
        message: '[{"role":"user","content":"/continuous-research go"}]',
        answer: raw
      }
    ])

    expect(result[0]?.answer).toBe(raw)
  })

  it('shows the task description instead of the generic report label', () => {
    const prompt =
      '/continuous-research\n\n请执行以下持续研究任务。以下 JSON 是本次任务的权威上下文。\n\n' +
      JSON.stringify({
        research_task: {
          description: '检查 DeepSeek Harness 官方 Releases 的实质变化',
          research_scope: 'x'
        },
        research_window: {}
      })
    const result = toResearchChatMessages(
      [
        {
          id: 'message-2',
          message: JSON.stringify([{ role: 'user', content: prompt }]),
          answer: '报告正文'
        }
      ],
      '执行结果'
    )

    expect(result[0]?.question).toBe('检查 DeepSeek Harness 官方 Releases 的实质变化')
  })

  const buildTriggerPrompt = (name: string, hint: string) => {
    const payload = JSON.stringify(
      { research_task: { name, description: '统一的研究任务说明' }, research_window: {} },
      null,
      2
    )
    return (
      `/continuous-research\n\n请执行以下持续研究任务。以下 JSON 是本次任务的权威上下文。\n\n` +
      `${payload}\n\n## 用户追问（本次优先回应）\n${hint}\n\n` +
      '请在本次研究中优先回应上述追问，并结合下方权威上下文给出有来源的结论。'
    )
  }

  it('shows each email trigger on its own message instead of a generic label', () => {
    const emailA = '官网价格调整通知\n\nhttps://example.com/a 帮我核查真假'
    const emailB = '竞争对手融资消息\n\nhttps://example.com/b 帮我确认'
    const result = toResearchChatMessages(
      [
        {
          id: 1,
          message: JSON.stringify([
            { role: 'user', content: buildTriggerPrompt('任务甲', emailA) }
          ]),
          answer: '报告A'
        },
        {
          id: 2,
          message: JSON.stringify([
            { role: 'user', content: buildTriggerPrompt('任务乙', emailB) }
          ]),
          answer: '报告B'
        }
      ],
      '执行结果'
    )

    expect(result[0]?.question).toContain('任务甲')
    expect(result[0]?.question).toContain('官网价格调整通知')
    expect(result[0]?.question).not.toContain('竞争对手融资消息')
    expect(result[1]?.question).toContain('任务乙')
    expect(result[1]?.question).toContain('竞争对手融资消息')
    expect(result[1]?.question).not.toContain('官网价格调整通知')
    expect(result[0]?.question).not.toBe('执行结果')
  })

  it('shows a webhook trigger payload on its own message', () => {
    const hint = '{"businessname": "重点客户甲", "guid": "GUID-123"}'
    const result = toResearchChatMessages(
      [
        {
          id: 3,
          message: JSON.stringify([
            { role: 'user', content: buildTriggerPrompt('客户调研', hint) }
          ]),
          answer: '报告C'
        }
      ],
      '执行结果'
    )

    expect(result[0]?.question).toContain('客户调研')
    expect(result[0]?.question).toContain('重点客户甲')
  })

  it('truncates a long trigger hint to a short summary', () => {
    const result = toResearchChatMessages(
      [
        {
          id: 4,
          message: JSON.stringify([
            { role: 'user', content: buildTriggerPrompt('长邮件任务', 'x'.repeat(500)) }
          ]),
          answer: '报告D'
        }
      ],
      '执行结果'
    )

    expect(result[0]?.question.length).toBeLessThan(220)
    expect(result[0]?.question).toContain('…')
  })

  it('passes the structured research_trigger through to each message', () => {
    const trigger = {
      trigger_type: 'email',
      triggered_at: 1700000000000,
      task_name: '天机计算',
      subject: '回复：研究进展',
      sender: '1206994556@qq.com',
      payload: '帮我核查这条消息真假',
      payload_format: 'text'
    }
    const result = toResearchChatMessages([
      {
        id: 5,
        message: JSON.stringify([
          { role: 'user', content: buildTriggerPrompt('天机计算', trigger.payload) }
        ]),
        answer: '报告E',
        research_trigger: trigger
      }
    ])

    expect(result[0]?.research_trigger).toEqual(trigger)
  })

  it('renders a system_doc-wrapped JSON answer as a readable report', () => {
    const wrapped =
      '<system_doc>\n```json\n' +
      JSON.stringify({
        executive_summary: '窗口内无新发布。',
        facts: [
          {
            title: 'Environment 插件体系成形',
            fact_summary: '工具执行宿主可切换为 SSH。',
            impact_analysis: '提升灵活性',
            recommended_action: '跟进文档',
            evidence: [{ title: 'Release notes', url: 'https://example.com' }]
          }
        ]
      }) +
      '\n```'
    const result = toResearchChatMessages([
      {
        id: 'message-3',
        message: '[{"role":"user","content":"/continuous-research go"}]',
        answer: wrapped
      }
    ])

    expect(result[0]?.answer).toContain('窗口内无新发布。')
    expect(result[0]?.answer).toContain('Environment 插件体系成形')
    expect(result[0]?.answer).toContain('[Release notes](https://example.com)')
    expect(result[0]?.answer).not.toContain('<system_doc>')
    expect(result[0]?.answer).not.toContain('```json')
  })
})

describe('formatResearchEmailDeliverySummary', () => {
  it('reports sent and failed recipients', () => {
    expect(
      formatResearchEmailDeliverySummary([
        {
          delivery_id: 'd1',
          report_id: 'r1',
          recipient: 'a@x.com',
          status: 'sent',
          reason: '',
          sent_at: 1
        },
        {
          delivery_id: 'd2',
          report_id: 'r1',
          recipient: 'b@x.com',
          status: 'sent',
          reason: '',
          sent_at: 1
        },
        {
          delivery_id: 'd3',
          report_id: 'r1',
          recipient: 'c@x.com',
          status: 'failed',
          reason: 'smtp rejected',
          sent_at: 1
        }
      ])
    ).toBe(
      `${t('research.panel_email_sent', { count: 2 })}，${t('research.panel_email_failed', { count: 1, recipients: 'c@x.com' })}`
    )
  })

  it('stays silent when no email was delivered', () => {
    expect(formatResearchEmailDeliverySummary([])).toBe('')
    expect(formatResearchEmailDeliverySummary()).toBe('')
  })
})

describe('ResearchConversationPanel as a normal agent chat', () => {
  beforeEach(() => {
    agentRun.cancel.mockClear()
    agentRun.recover.mockClear()
    agentRun.events = []
    agentRun.currentRun = null
    agentRun.connectionStatus = 'connected'
  })

  it('renders the chat input and messages from the first render without a report', async () => {
    render(<ResearchConversationPanel conversationId="42" />)

    expect(screen.getByTestId('chat-input')).toBeTruthy()
    expect(screen.getByTestId('chat-messages')).toBeTruthy()
    expect(screen.queryByText('research.report_load_failed')).toBeNull()
    await waitFor(() => expect(agentRun.recover).toHaveBeenCalledWith('42', expect.anything()))
  })

  it('shows the task description and a waiting bubble immediately after 立即运行', async () => {
    const conversationApi = (await import('@/api/modules/conversation')).default
    let resolveMessages!: (value: any) => void
    vi.mocked(conversationApi.messasges).mockReturnValueOnce(
      new Promise((resolve) => {
        resolveMessages = resolve
      })
    )

    render(<ResearchConversationPanel conversationId="42" pendingQuestion="检查竞品动态" />)

    // 会话还没拉回来，但用户点击后立即看到任务说明与等待气泡，而不是空态/闪一下。
    const messages = screen.getByTestId('chat-messages')
    expect(messages.textContent).toContain('检查竞品动态')
    expect(screen.getByTestId('chat-waiting-bubble')).toBeTruthy()

    // 真实消息加载后让位给报告，不残留乐观消息。
    resolveMessages({
      data: {
        data: {
          messages: [
            {
              id: 1,
              agent_id: 5,
              message: '[{"role":"user","content":"/continuous-research 检查竞品动态"}]',
              answer: '{"report_markdown":"# 报告"}'
            }
          ]
        }
      }
    })
    await waitFor(() => expect(screen.getByTestId('chat-messages').textContent).toContain('# 报告'))
    expect(screen.queryByTestId('chat-waiting-bubble')).toBeNull()
  })

  it('does not flash an agent-error bubble before the conversation messages finish loading', async () => {
    const conversationApi = (await import('@/api/modules/conversation')).default
    let resolveMessages!: (value: any) => void
    vi.mocked(conversationApi.messasges).mockReturnValueOnce(
      new Promise((resolve) => {
        resolveMessages = resolve
      })
    )

    render(
      <ResearchConversationPanel conversationId="42" failureMessage="result_validation_failed" />
    )

    // 消息还没拉回来时不应抢先渲染「智能体报错」气泡，刷新时会闪一下。
    expect(screen.queryByTestId('agent-error-bubble')).toBeNull()

    resolveMessages({
      data: {
        data: {
          messages: [
            {
              id: 1,
              agent_id: 5,
              message: '[{"role":"user","content":"hi"}]',
              answer: '{"report_markdown":"# 报告"}'
            }
          ]
        }
      }
    })
    await waitFor(() => expect(screen.getByTestId('chat-messages')).toBeTruthy())
    expect(screen.queryByTestId('agent-error-bubble')).toBeNull()
  })

  it('retries recover when agent_run is created slightly after 立即运行', async () => {
    agentRun.recover
      .mockReset()
      .mockResolvedValueOnce({ run: null, isrunning: false })
      .mockResolvedValue({
        run: { run_id: 'run-1', status: 'running', message_id: 'm-1' },
        isrunning: true
      })

    render(<ResearchConversationPanel conversationId="42" pendingQuestion="检查竞品动态" />)

    // 立即运行时后端先写 conversation_id、稍后才建 agent_run；第一次 recover
    // 拿 null 不能永久早退，否则 SSE 永不订阅、右侧没有流式输出。
    await waitFor(() => expect(agentRun.recover).toHaveBeenCalledTimes(2), { timeout: 3000 })
  })

  it('stops retrying recover after the bounded attempts', async () => {
    agentRun.recover.mockReset().mockResolvedValue({ run: null, isrunning: false })

    render(<ResearchConversationPanel conversationId="42" pendingQuestion="检查竞品动态" />)

    await waitFor(() => expect(agentRun.recover).toHaveBeenCalledTimes(8), { timeout: 8000 })
    await new Promise((resolve) => setTimeout(resolve, 700))
    expect(agentRun.recover).toHaveBeenCalledTimes(8)
  })

  it('does not retry recover when browsing a past conversation', async () => {
    agentRun.recover.mockReset().mockResolvedValue({ run: null, isrunning: false })

    render(<ResearchConversationPanel conversationId="42" />)

    await waitFor(() => expect(agentRun.recover).toHaveBeenCalledTimes(1))
    await new Promise((resolve) => setTimeout(resolve, 700))
    expect(agentRun.recover).toHaveBeenCalledTimes(1)
  })

  it('does not show the special running banner or stop button', async () => {
    agentRun.currentRun = { run_id: 'run-1', status: 'running' }

    render(<ResearchConversationPanel conversationId="42" />)

    expect(screen.queryByText('research.run_in_progress')).toBeNull()
    expect(screen.queryByRole('button', { name: 'research.stop_run' })).toBeNull()
    await waitFor(() => expect(agentRun.recover).toHaveBeenCalled())
  })

  it('shows the live process instead of the report-load-failed empty state while running', async () => {
    agentRun.currentRun = { run_id: 'run-1', status: 'running' }
    agentRun.events = [{ seq: 1, type: 'process.step', payload: {} }]

    render(<ResearchConversationPanel conversationId="42" />)

    await waitFor(() => expect(screen.getByTestId('chat-messages')).toBeTruthy())
    expect(screen.queryByText('research.report_load_failed')).toBeNull()
  })

  it('sends a typed message through the normal chat completion path', async () => {
    const chatApi = (await import('@/api/modules/chat')).default

    render(<ResearchConversationPanel conversationId="42" />)
    await waitFor(() => expect(agentRun.recover).toHaveBeenCalled())
    fireEvent.click(screen.getByTestId('chat-send'))

    await waitFor(() =>
      expect(chatApi.completions).toHaveBeenCalledWith(
        expect.objectContaining({ stream: true, enable_process_steps: true }),
        expect.anything()
      )
    )
  })

  it('does not render the quote-report follow-up button in report detail', async () => {
    const researchApi = (await import('@/api/modules/research')).researchApi
    const conversationApi = (await import('@/api/modules/conversation')).default
    vi.mocked(researchApi.getReport).mockResolvedValueOnce({
      conversation_id: '42',
      report: {
        report_id: 'report-1',
        run_id: 'run-1',
        title: '',
        research_start_at: 0,
        research_end_at: 0,
        timezone: '',
        run_status: 'succeeded',
        executive_summary: '',
        report_markdown: '',
        created_time: 0,
        updated_time: 0
      },
      events: [],
      evidence: [],
      notification_recommendation: { notify: true, reason: '建议追问' },
      search_summary: { queries: [], sources_checked: 0, limitations: [] }
    })
    vi.mocked(conversationApi.messasges).mockResolvedValueOnce({
      data: {
        data: {
          messages: [
            {
              id: 1,
              agent_id: 5,
              message: '[{"role":"user","content":"/continuous-research 检查竞品动态"}]',
              answer: '{"report_markdown":"# 报告"}'
            }
          ]
        }
      }
    } as Awaited<ReturnType<typeof conversationApi.messasges>>)

    render(<ResearchConversationPanel reportId="report-1" />)

    // 报告详情加载后通知条渲染出来，但不再显示「引用此报告追问」按钮。
    await waitFor(() => expect(screen.getByTestId('research-delivery-strip')).toBeTruthy())
    expect(screen.queryByTestId('research-followup-with-report-id')).toBeNull()
  })

  it('does not render a global trigger strip below the messages', async () => {
    const researchApi = (await import('@/api/modules/research')).researchApi
    const conversationApi = (await import('@/api/modules/conversation')).default
    vi.mocked(researchApi.getReport).mockResolvedValueOnce({
      conversation_id: '42',
      report: {
        report_id: 'report-trigger',
        run_id: 'run-trigger',
        title: '',
        research_start_at: 0,
        research_end_at: 0,
        timezone: '',
        run_status: 'succeeded',
        executive_summary: '',
        report_markdown: '',
        created_time: 0,
        updated_time: 0
      },
      events: [],
      evidence: [],
      notification_recommendation: { notify: false, reason: '' },
      search_summary: { queries: [], sources_checked: 0, limitations: [] },
      trigger_type: 'email',
      trigger_hint: '来自 1206994556@qq.com 的回复：帮我核查这条消息真假'
    })
    vi.mocked(conversationApi.messasges).mockResolvedValueOnce({
      data: {
        data: {
          messages: [
            {
              id: 1,
              agent_id: 5,
              message: '[{"role":"user","content":"/continuous-research 检查竞品动态"}]',
              answer: '{"report_markdown":"# 报告"}'
            }
          ]
        }
      }
    } as Awaited<ReturnType<typeof conversationApi.messasges>>)

    render(<ResearchConversationPanel reportId="report-trigger" />)

    await waitFor(() => expect(screen.getByTestId('chat-messages').textContent).toContain('# 报告'))
    expect(screen.queryByTestId('research-trigger-strip')).toBeNull()
  })
})
