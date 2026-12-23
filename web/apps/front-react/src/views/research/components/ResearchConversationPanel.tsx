import {
  AGENT_RUN_TERMINAL_EVENTS,
  type AgentRunMessageProjection,
  applyAgentRunProjectionEvents,
  ChatConfigProvider,
  ChatInput,
  ChatMessages,
  formatRagStats,
  type Message,
  mergeAgentRunProjectionIntoMessage,
  processStreamDataItem,
  useAgentRun
} from '@km/shared-business/chat'
import { message } from 'antd'
import { useEffect, useMemo, useRef, useState } from 'react'
import { chatAdapters } from '@/adapters/chat-adapters'
import chatApi from '@/api/modules/chat'
import conversationApi from '@/api/modules/conversation'
import {
  type ResearchEmailDelivery,
  type ResearchReportDetail,
  researchApi
} from '@/api/modules/research'
import { t } from '@/locales'
import { useEnterpriseStore } from '@/stores/modules/enterprise'
import './research-conversation.css'

type Props = {
  reportId?: string
  conversationId?: string
  failureMessage?: string
  pendingQuestion?: string
}

const RESEARCH_SKILL_MARKER = '/continuous-research'

// LLM 偶发把研究 JSON 包进 <system_doc> + ```json 围栏，这里剥离包装取出 JSON 文本。
const stripResearchAnswerWrapper = (answer: string): string => {
  let text = answer.replace(/<\/?system_?doc>/gi, '').trim()
  const fence = text.match(/```(?:json)?\s*([\s\S]*?)```/i)
  if (fence) return fence[1].trim()
  return text
    .replace(/^```(?:json)?\s*/i, '')
    .replace(/```\s*$/i, '')
    .trim()
}

const asText = (value: unknown): string => (typeof value === 'string' ? value.trim() : '')

const asRecord = (value: unknown): Record<string, unknown> | null =>
  value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null

// 兼容新契约（evidence[{title,url}]）与旧契约（sources[string]）的来源链接。
const formatFactSources = (fact: Record<string, unknown>): string => {
  const evidence = Array.isArray(fact.evidence) ? fact.evidence : []
  const links = evidence
    .map((item) => {
      const e = asRecord(item)
      if (!e) return ''
      const url = asText(e.url)
      if (!url) return ''
      return `[${asText(e.title) || url}](${url})`
    })
    .filter(Boolean)
  if (!links.length && Array.isArray(fact.sources)) {
    for (const source of fact.sources) {
      const url = asText(typeof source === 'string' ? source : asRecord(source)?.url)
      if (url) links.push(`[${url}](${url})`)
    }
  }
  return links.join('、')
}

// 报告正文里的「核心结论」卡片（原型灰底 + 左侧强调线，由 blockquote 样式承载）。
// 有 executive_summary 且正文尚未包含时，插到首个标题之后，避免重复又保证结论可见。
const appendConclusionCard = (markdown: string, summary: string): string => {
  if (!summary) return markdown
  const probe = summary.slice(0, 20)
  if (probe && markdown.includes(probe)) return markdown
  const card = `> **${t('research.panel_conclusion')}**\n>\n> ${summary}`
  const lines = markdown.split('\n')
  const headingIdx = lines.findIndex((line) => /^#{1,6}\s/.test(line.trim()))
  if (headingIdx < 0) return `${card}\n\n${markdown}`
  lines.splice(headingIdx + 1, 0, '', card)
  return lines.join('\n')
}

// 与研究结果落库口径（service/research/result.go buildResearchResult）一致的可读 Markdown。
export const formatResearchAnswerForChat = (answer: string): string => {
  const raw = stripResearchAnswerWrapper(answer)
  let parsed: unknown
  try {
    parsed = JSON.parse(raw)
  } catch {
    return answer // 普通对话消息保持原文。
  }
  const report = asRecord(parsed)
  if (!report) return answer
  const markdown = asText(report.report_markdown)
  const summary = asText(report.executive_summary)
  if (markdown) {
    return appendConclusionCard(markdown, summary)
  }
  const facts = Array.isArray(report.facts)
    ? report.facts.map(asRecord).filter((fact): fact is Record<string, unknown> => fact !== null)
    : []
  // 不认识的结构（既无摘要也无事实）原样返回，避免拼出空报告。
  if (!summary && !facts.length) return answer
  const lines: string[] = [`# ${t('research.panel_title')}`, '']
  if (summary) lines.push(summary, '')
  for (const fact of facts) {
    const title = asText(fact.title)
    if (title) lines.push(`## ${title}`, '')
    const body = asText(fact.fact_summary) || asText(fact.claim)
    if (body) lines.push(body, '')
    const impact = asText(fact.impact_analysis)
    if (impact) lines.push(`**${t('research.panel_impact')}** ${impact}`, '')
    const action = asText(fact.recommended_action)
    if (action) lines.push(`**${t('research.panel_recommendation')}** ${action}`, '')
    const note = asText(fact.note)
    if (note) lines.push(`> ${note}`, '')
    const sources = formatFactSources(fact)
    if (sources) lines.push(t('research.panel_sources') + ' ' + sources, '')
  }
  return lines.join('\n').trim()
}

const RESEARCH_HINT_MARKER = '## 用户追问'
const RESEARCH_HINT_TRAILER = '请在本次研究中优先回应上述追问'
const RESEARCH_HINT_MAX = 120

// 后端把邮件/Webhook 触发正文锚定在 prompt JSON 之后（见 appendResearchHintToPrompt）。
// 这里按标记切出每条消息各自的触发内容，和任务名一起作为该条气泡的文案，
// 让多轮对话里每条「执行结果」都能对上是哪封邮件/哪个 Webhook 触发的。
const extractTriggerHint = (rest: string, from: number): string => {
  const hintIndex = rest.indexOf(RESEARCH_HINT_MARKER, from)
  if (hintIndex < 0) return ''
  let hint = rest
    .slice(hintIndex + RESEARCH_HINT_MARKER.length)
    .replace(/^[（(]本次优先回应[）)]\s*/, '')
    .trim()
  const trailerIndex = hint.indexOf(RESEARCH_HINT_TRAILER)
  if (trailerIndex >= 0) hint = hint.slice(0, trailerIndex).trim()
  hint = hint.replace(/\s*\n+\s*/g, ' ').trim()
  if (!hint) return ''
  return hint.length > RESEARCH_HINT_MAX ? `${hint.slice(0, RESEARCH_HINT_MAX)}…` : hint
}

// 从 /continuous-research 触发 prompt 中取出任务名与（若有）触发摘要，作为用户消息文案。
export const extractResearchTaskDescription = (question: string, fallback: string): string => {
  const markerIndex = question.indexOf(RESEARCH_SKILL_MARKER)
  if (markerIndex < 0) return question
  const rest = question.slice(markerIndex + RESEARCH_SKILL_MARKER.length)
  const brace = rest.indexOf('{')
  if (brace < 0) return fallback

  // JSON 后面可能拼着纯文本追问段，先按标记切开，避免 JSON.parse 整段失败回退到兜底文案。
  const hintIndex = rest.indexOf(RESEARCH_HINT_MARKER, brace)
  const jsonPart = hintIndex >= 0 ? rest.slice(brace, hintIndex) : rest.slice(brace)
  let taskName = fallback
  try {
    const payload = JSON.parse(jsonPart)
    const task = payload?.research_task
    const description = typeof task?.description === 'string' ? task.description.trim() : ''
    const name = typeof task?.name === 'string' ? task.name.trim() : ''
    taskName = name || description || fallback
  } catch {
    // 解析不出任务结构时保留兜底文案，仍尽量展示触发摘要。
  }

  // 没有触发正文（定时/手动任务）时保持既有行为：只显示任务说明。
  if (hintIndex < 0) return taskName
  const hint = extractTriggerHint(rest, brace)
  return hint ? `${taskName}\n${hint}` : taskName
}

export const toResearchChatMessages = (
  rows: any[],
  reportLabel = t('research.panel_default_report')
): Message[] =>
  rows.flatMap((row) => {
    let question = ''
    try {
      const items = JSON.parse(row.message || '[]')
      const content = items.find((item: any) => item.role === 'user')?.content || ''
      question = Array.isArray(content)
        ? content
            .filter((part: any) => part?.type === 'text')
            .map((part: any) => part.content || '')
            .join('')
        : typeof content === 'string'
          ? content
          : content?.text || ''
    } catch {
      question = row.message || ''
    }
    const answer = formatResearchAnswerForChat(row.answer || '')
    if (question.startsWith(RESEARCH_SKILL_MARKER)) {
      return [
        {
          id: row.id,
          role: 'user' as const,
          question: extractResearchTaskDescription(question, reportLabel),
          answer,
          loading: false,
          process_records: row.process_records,
          research_trigger: row.research_trigger
        }
      ]
    }
    return [
      {
        id: row.id,
        role: 'user' as const,
        question,
        answer,
        loading: false,
        process_records: row.process_records,
        research_trigger: row.research_trigger
      }
    ]
  })

// 把结果邮件的投递记录折叠成一句人可读的状态，避免整表原文刷屏。
export const formatResearchEmailDeliverySummary = (rows: ResearchEmailDelivery[] = []): string => {
  if (!rows.length) return ''
  const sent = rows.filter((r) => r.status === 'sent').length
  const failed = rows.filter((r) => r.status === 'failed')
  const parts = [t('research.panel_email_sent', { count: sent })]
  if (failed.length)
    parts.push(
      t('research.panel_email_failed', {
        count: failed.length,
        recipients: failed.map((r) => r.recipient).join('、')
      })
    )
  return parts.join('，')
}

export const extractResearchConversationRows = (response: any): any[] => {
  const payload = response?.data?.data ?? response?.data
  const rows = Array.isArray(payload) ? payload : (payload?.messages ?? payload?.items ?? [])
  return Array.isArray(rows) ? rows : []
}

const ResearchConversationPanelInner = ({
  reportId,
  conversationId: incomingConversationId,
  failureMessage,
  pendingQuestion
}: Props) => {
  const [detail, setDetail] = useState<ResearchReportDetail>()
  const [conversationId, setConversationId] = useState('')
  const [agentId, setAgentId] = useState('')
  const [messages, setMessages] = useState<Message[]>([])
  const [messagesLoaded, setMessagesLoaded] = useState(false)
  const [input, setInput] = useState('')
  const [streaming, setStreaming] = useState(false)
  const scrollRef = useRef<HTMLDivElement>(null)
  const abortRef = useRef<AbortController>()
  const loadSequence = useRef(0)
  const agentRun = useAgentRun()
  const projectionRef = useRef<AgentRunMessageProjection | null>(null)
  const runMessageIdRef = useRef('')
  const recoveredConversationRef = useRef('')
  const terminalHandledRef = useRef(false)
  const processedChunkCount = useRef(0)

  const loadConversation = async (id: string, sequence: number) => {
    const response: any = await conversationApi.messasges(id, {
      offset: 0,
      limit: 100,
      direction: 'asc'
    } as any)
    if (sequence !== loadSequence.current) return
    const rows = extractResearchConversationRows(response)
    setAgentId(String(rows[0]?.agent_id || ''))
    if (rows[0]?.answer) {
      try {
        const parsed: unknown = JSON.parse(stripResearchAnswerWrapper(rows[0].answer))
        if (typeof parsed === 'object' && parsed !== null && !Array.isArray(parsed)) {
          const report = parsed as Record<string, unknown>
          setDetail((current) => ({
            conversation_id: id,
            report: {
              report_id: current?.report.report_id || '',
              run_id: current?.report.run_id || '',
              title: current?.report.title || '',
              research_start_at: current?.report.research_start_at || 0,
              research_end_at: current?.report.research_end_at || 0,
              timezone: current?.report.timezone || '',
              run_status: current?.report.run_status || 'succeeded',
              executive_summary:
                current?.report.executive_summary ||
                (typeof report.executive_summary === 'string' ? report.executive_summary : ''),
              report_markdown:
                current?.report.report_markdown ||
                (typeof report.report_markdown === 'string' ? report.report_markdown : ''),
              created_time: current?.report.created_time || 0,
              updated_time: current?.report.updated_time || 0
            },
            events: current?.events || [],
            evidence: current?.evidence || [],
            notification_recommendation: current?.notification_recommendation || {
              notify: false,
              reason: ''
            },
            search_summary: current?.search_summary || {
              queries: [],
              sources_checked: 0,
              limitations: []
            }
          }))
        }
      } catch {
        // Plain assistant answers are rendered from the conversation below.
      }
    }
    setMessages(toResearchChatMessages(rows, t('research.report')))
    setMessagesLoaded(true)
  }

  const load = async (sequence: number) => {
    try {
      let conversation = incomingConversationId || ''
      if (reportId) {
        const report = await researchApi.getReport(reportId)
        if (sequence !== loadSequence.current) return
        setDetail(report)
        conversation = report.conversation_id
      }
      setConversationId(conversation)
      if (conversation && sequence === loadSequence.current)
        await loadConversation(conversation, sequence)
      else if (sequence === loadSequence.current) setMessagesLoaded(true)
    } catch {
      if (sequence === loadSequence.current) {
        setDetail(undefined)
        setMessagesLoaded(true)
      }
    }
  }

  useEffect(() => {
    const sequence = ++loadSequence.current
    setMessages([])
    setMessagesLoaded(false)
    setConversationId('')
    if (reportId || incomingConversationId) void load(sequence)
    return () => {
      loadSequence.current += 1
      abortRef.current?.abort()
    }
  }, [reportId, incomingConversationId])

  // 恢复运行中的 agent run：onMessage 必须等消息列表加载完，否则 replay 事件会被丢弃。
  useEffect(() => {
    if (!conversationId || recoveredConversationRef.current === conversationId) return
    recoveredConversationRef.current = conversationId
    projectionRef.current = null
    runMessageIdRef.current = ''
    terminalHandledRef.current = false
    let cancelled = false
    const recoverWithRetry = async () => {
      // 立即运行时后端先写 conversation_id，稍后才在 Relay 建 agent_run；
      // 过早 recover 会拿 null 并早退，导致 SSE 永不订阅（右侧无流式）。
      // 仅此场景有限次重试；浏览历史会话仍只调一次。
      const maxAttempts = pendingQuestion ? 8 : 1
      for (let attempt = 0; attempt < maxAttempts; attempt += 1) {
        if (cancelled) return
        const result = await agentRun.recover(conversationId, {
          onMessage: async (isRunning, messageId) => {
            if (!isRunning) return
            runMessageIdRef.current = String(messageId || '')
            await loadConversation(conversationId, loadSequence.current)
          }
        })
        if (cancelled || result?.isrunning) return
        if (attempt + 1 < maxAttempts) {
          await new Promise((resolve) => setTimeout(resolve, 500))
        }
      }
    }
    void recoverWithRetry()
    return () => {
      cancelled = true
      agentRun.disconnect()
      recoveredConversationRef.current = ''
    }
  }, [conversationId])

  // 把 agent run 事件增量投影回对应消息，过程记录由 projection 独占。
  useEffect(() => {
    const messageId = runMessageIdRef.current
    if (!messageId || !agentRun.events.length) return
    projectionRef.current = applyAgentRunProjectionEvents(
      projectionRef.current,
      agentRun.events,
      messageId,
      formatRagStats
    )
    const projected = projectionRef.current.message
    setMessages((current) =>
      current.map((item) =>
        String(item.id) === messageId
          ? mergeAgentRunProjectionIntoMessage(item, projected, { projectionOwnsLiveState: true })
          : item
      )
    )
  }, [agentRun.events])

  // 运行进入终态后回源拉一次报告与对话。
  useEffect(() => {
    if (!conversationId || !agentRun.events.length || terminalHandledRef.current) return
    if (!agentRun.events.some((event) => AGENT_RUN_TERMINAL_EVENTS.includes(event.type))) return
    terminalHandledRef.current = true
    void load(loadSequence.current)
  }, [agentRun.events, conversationId])

  const agentInfo = useMemo(
    () => ({ agent_id: agentId, name: detail?.report?.title || t('research.report') }),
    [agentId, detail?.report?.title]
  )

  const handleSend = async (value = input): Promise<void> => {
    const question = value.trim()
    if (!question || !conversationId || streaming) return
    const sequence = loadSequence.current
    setStreaming(true)
    setMessages((current) => [
      ...current,
      { id: `user-${Date.now()}`, role: 'user', question },
      { id: `assistant-${Date.now()}`, role: 'assistant', answer: '', loading: true }
    ])
    abortRef.current = new AbortController()
    processedChunkCount.current = 0
    try {
      await chatApi.completions(
        {
          model: `agent-${agentId}`,
          conversation_id: conversationId,
          messages: [{ role: 'user', content: question }],
          stream: true,
          source: 'web',
          enable_process_steps: true,
          frequency_penalty: 0,
          presence_penalty: 0,
          temperature: 0.5,
          top_p: 1
        } as any,
        {
          responseType: 'stream',
          isStream: true,
          signal: abortRef.current.signal,
          onDownloadProgress: ({ chunks = [] }: { chunks?: any[] } = {}) => {
            if (sequence !== loadSequence.current) return
            const pending = chunks.slice(processedChunkCount.current)
            processedChunkCount.current = chunks.length
            if (!pending.length) return
            setMessages((current) => {
              const next = [...current]
              const last = next[next.length - 1]
              const target = {
                ...last,
                process_records: [...(last.process_records || [])],
                rag_temp: { ...(last.rag_temp || {}) }
              } as Message
              pending.forEach((chunk) => processStreamDataItem(chunk, target, formatRagStats))
              next[next.length - 1] = target
              return next
            })
          }
        } as any
      )
      if (sequence === loadSequence.current) {
        setInput('')
        await loadConversation(conversationId, sequence)
      }
    } catch {
      if (sequence === loadSequence.current) message.error(t('research.report_follow_up_failed'))
    } finally {
      if (sequence === loadSequence.current) {
        setStreaming(false)
        abortRef.current = undefined
      }
    }
  }

  // 和普通 agent 一样：报告与追问都作为同一条会话的消息呈现，不再区隔出独立的报告区。
  const baseMessages = useMemo<Message[]>(() => {
    if (!failureMessage || !messagesLoaded || messages.some((item) => item.answer)) return messages
    return [
      ...messages,
      {
        id: `research-failure-${failureMessage}`,
        role: 'assistant',
        answer: failureMessage,
        error: true
      }
    ]
  }, [messages, messagesLoaded, failureMessage])

  // 立即运行后真实会话还没建好：先显示任务说明 + 等待气泡，消息加载完成后平滑让位给报告。
  const displayMessages = useMemo<Message[]>(() => {
    if (!pendingQuestion || messagesLoaded) return baseMessages
    return [
      {
        id: 'pending-question',
        role: 'user',
        question: pendingQuestion,
        answer: '',
        loading: false
      },
      { id: 'pending-waiting', role: 'assistant', answer: '', loading: true }
    ]
  }, [pendingQuestion, messagesLoaded, baseMessages])

  // 面板自身的滚动容器在 BubbleList 外部，BubbleList 内部的 scrollToBottom 不生效，
  // 这里在消息加载/切换会话/新消息到达时把外层容器滚到最新结果。
  useEffect(() => {
    const el = scrollRef.current
    if (!el) return
    const scrollToLatest = () => {
      el.scrollTop = el.scrollHeight
    }
    scrollToLatest()
    const frame = requestAnimationFrame(scrollToLatest)
    const timer = window.setTimeout(scrollToLatest, 50)
    return () => {
      cancelAnimationFrame(frame)
      window.clearTimeout(timer)
    }
  }, [
    conversationId,
    messagesLoaded,
    displayMessages.length,
    displayMessages[displayMessages.length - 1]?.id
  ])

  return (
    <div className="flex h-full min-h-0 min-w-0 flex-col bg-white">
      <div ref={scrollRef} className="min-h-0 min-w-0 flex-1 overflow-y-auto px-6 py-6">
        <div className="research-report-body mx-auto w-full min-w-0 max-w-[880px]">
          <ChatMessages
            messageList={displayMessages}
            agentInfo={agentInfo}
            isStreaming={streaming}
            welcome={{ show: false }}
            autoScroll
          />
        </div>
      </div>
      {(() => {
        const emailSummary = formatResearchEmailDeliverySummary(detail?.email_deliveries)
        const hasNotification = detail?.notification_recommendation?.notify || Boolean(emailSummary)
        return hasNotification ? (
          <div
            className="flex flex-none items-center justify-between gap-3 border-t border-gray-100 px-6 py-2 text-[13px] text-gray-500"
            data-testid="research-delivery-strip"
          >
            <span className="min-w-0 truncate">
              {detail?.notification_recommendation?.notify
                ? `${t('research.delivery_strip_inapp')}${emailSummary ? ` · ${emailSummary}` : ''}`
                : emailSummary}
            </span>
          </div>
        ) : null
      })()}
      <div className="research-follow-up flex-none bg-white px-6 pb-5 pt-0">
        <ChatInput
          inputValue={input}
          onChange={setInput}
          onSend={(value) => {
            void handleSend(
              typeof value === 'string' ? value : value.textContent || value.pureTextContent || ''
            )
          }}
          onStop={() => abortRef.current?.abort()}
          isStreaming={streaming}
          history={{ enabled: false }}
          newConversation={{ enabled: false }}
          fileUpload={{ enabled: false }}
          senderPlaceholder={t('research.report_follow_up_placeholder')}
          inputState={{ disabled: !conversationId, stopDisabled: false }}
          boxClassName="w-full max-w-[880px] !pb-0"
        />
      </div>
    </div>
  )
}

export const ResearchConversationPanel = (props: Props) => {
  const locale = useEnterpriseStore((state) => state.language)
  return (
    <ChatConfigProvider lang={locale as any} adapters={chatAdapters}>
      <ResearchConversationPanelInner {...props} />
    </ChatConfigProvider>
  )
}
