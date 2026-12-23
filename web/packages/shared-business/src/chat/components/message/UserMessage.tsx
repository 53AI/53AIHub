// packages/shared-business/src/chat/components/message/UserMessage.tsx

import { BubbleUser } from '@km/hub-ui-x-react'
import { copyToClip, getSimpleDateFormatString } from '@km/shared-utils'
import { message as antdMessage, Button, Checkbox, Input } from 'antd'
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from '../../i18n'
import type { ChatMessagesFeatures, Message, ResearchTriggerInfo } from '../../types/message'
import type {
  ChatMessagesSlots,
  FileActionFeature,
  MessageActionFeature
} from '../ChatMessages/types'
import { MessageMenu } from '../MessageMenu'
import { SpecifiedFiles } from '../source'
import { bubbleAvatarSlot } from './bubbleAvatarSlot'

// === Main Props ===

export interface UserMessageProps {
  // === 核心 ===
  /** 消息数据 */
  message: Message
  /** 用户头像 URL（与 agent 头像不同来源） */
  userAvatar?: string
  /** 功能开关 */
  features?: ChatMessagesFeatures

  // === 功能分组 ===
  /** 分享模式 */
  isShareMode?: boolean
  /** 是否被选中（分享模式） */
  isSelected?: boolean
  /** 该条是否处于编辑态（由 ChatMessages 按 editingMessageId 逐条派生，避免全列表重渲染） */
  isEditing?: boolean
  /** 是否为最后一条消息（编辑重发仅允许在最后一条问答上进行） */
  isLastMessage?: boolean

  // === 回调分组 ===
  /** 文件操作回调 */
  fileAction?: FileActionFeature
  /** 消息操作回调（分享模式选择消息） */
  messageAction?: MessageActionFeature

  // === UI 插槽 ===
  slots?: ChatMessagesSlots

  // === 其他 ===
  /** 自定义类名 */
  className?: string
  /** 自定义样式 */
  style?: React.CSSProperties
}

/**
 * 解析消息内容
 * 支持 JSON 格式的 question (如 [{type: "text", content: "..."}])
 * 支持技能前缀移除 (如 "/skill_name actual_question")
 */
function parseMessageContent(msg: Message): string {
  let content = ''
  const rawContent = msg.original_question || msg.question || ''

  // 尝试解析 JSON 格式
  try {
    const question = JSON.parse(rawContent)
    if (question && Array.isArray(question)) {
      const textItem = question.find((item: any) => item.type === 'text')
      if (textItem?.content) {
        content = textItem.content
      }
    } else {
      content = rawContent
    }
  } catch {
    // Not JSON format, use raw string
    content = rawContent
  }

  // Strip skill prefix if skill info is available
  // Format: "/skill_name actual_question"
  if (msg.skill?.skill_name && content.startsWith(`/${msg.skill.skill_name} `)) {
    content = content.substring(msg.skill.skill_name.length + 2)
  }

  return content
}

/** 清理展示文本里的零宽字符与不可见控制符（入向 webhook 里有 \u200c）。 */
function cleanTriggerText(value?: string): string {
  return (value || '').replace(/[\u200b-\u200f\u2028-\u202f\ufeff]/g, '').trim()
}

type WebhookField = { label: string; value: string; mono?: boolean }

/** 从 webhook JSON 原文提取原型里的键值 chips（客户 / 线索池 / businessid）。 */
function extractWebhookFields(payload?: string): WebhookField[] {
  if (!payload) return []
  try {
    const parsed = JSON.parse(payload)
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return []
    const fields: WebhookField[] = []
    const push = (label: string, key: string, mono = false) => {
      const raw = parsed[key]
      if (raw === undefined || raw === null) return
      const value = cleanTriggerText(String(raw))
      if (!value) return
      fields.push({ label, value, mono })
    }
    push('客户', 'businessname')
    push('线索池', 'seaname')
    push('businessid', 'businessid', true)
    push('创建时间', 'createtime')
    push('操作记录', 'oplog')
    if (fields.length === 0) {
      push('来源', 'source')
    }
    return fields
  } catch {
    return []
  }
}

/** 解析 payload 为 JSON 值；解析失败返回 undefined。 */
function parseJsonPayload(payload?: string): unknown {
  if (!payload) return undefined
  try {
    return JSON.parse(payload)
  } catch {
    return undefined
  }
}

/** 2 空格缩进或压缩单行，取消 \/ 转义并统一左对齐展示。 */
function formatJsonPayload(payload: string | undefined, pretty = true): string {
  if (!payload) return ''
  const parsed = parseJsonPayload(payload)
  if (parsed === undefined) return payload
  return pretty ? JSON.stringify(parsed, null, 2) : JSON.stringify(parsed)
}

const JSON_TOKEN_RE =
  /("(?:\\.|[^"\\])*"(?:\s*:)?|\b-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?\b|\b(?:true|false|null)\b)/g

/** 给格式化后的 JSON 上语法色：键/字符串/数字/字面量，避免一坨灰字。 */
function renderJsonHighlight(text: string) {
  if (!text) return null
  const tokens: React.ReactNode[] = []
  let last = 0
  JSON_TOKEN_RE.lastIndex = 0
  for (let match = JSON_TOKEN_RE.exec(text); match; match = JSON_TOKEN_RE.exec(text)) {
    if (match.index > last) {
      tokens.push(text.slice(last, match.index))
    }
    const raw = match[0]
    let cls = 'text-[#3F6212]'
    if (raw.endsWith(':')) {
      cls = 'text-[#52525B]'
    } else if (/^-?\d/.test(raw)) {
      cls = 'text-[#9A3412]'
    } else if (raw === 'true' || raw === 'false' || raw === 'null') {
      cls = 'text-[#6D28D9]'
    }
    tokens.push(
      <span key={`${match.index}:${raw.length}`} className={cls}>
        {raw}
      </span>
    )
    last = match.index + raw.length
  }
  if (last < text.length) {
    tokens.push(text.slice(last))
  }
  return tokens
}

function formatTriggerTime(value?: number): string {
  if (!value) return ''
  return getSimpleDateFormatString({
    date: value > 1e12 ? value : value * 1000,
    format: 'YYYY-MM-DD hh:mm'
  })
}

/**
 * 研究任务触发来源卡片（收到邮件 / Webhook）。
 * 仅当消息携带 research_trigger 元数据时按需渲染，对齐原型克制灰阶语汇：
 * 来源图标+标签+时间、标题、键值 chips、一行摘要、可折叠格式化原文（带复制）。
 */
function ResearchTriggerCard({
  trigger,
  t
}: {
  trigger: ResearchTriggerInfo
  t: (key: string, params?: Record<string, string | number>) => string
}) {
  const [rawOpen, setRawOpen] = useState(false)
  const [copied, setCopied] = useState(false)
  const [pretty, setPretty] = useState(true)
  const isEmail = trigger.trigger_type === 'email'
  const sourceLabel = isEmail ? t('research.trigger_email') : t('research.trigger_webhook')
  const title = cleanTriggerText(trigger.subject || trigger.task_name) || sourceLabel
  const isJson = trigger.payload_format === 'json'
  const formattedPayload = isJson
    ? formatJsonPayload(trigger.payload, pretty)
    : cleanTriggerText(trigger.payload)
  const fields = isJson
    ? extractWebhookFields(trigger.payload)
    : trigger.sender
      ? [{ label: t('research.trigger_sender'), value: cleanTriggerText(trigger.sender) }]
      : []
  const preview = isJson ? title : cleanTriggerText(trigger.payload).replace(/\s*\n+\s*/g, ' ')

  const handleCopyRaw = useCallback(() => {
    copyToClip(formattedPayload).then((ok) => {
      if (!ok) return
      setCopied(true)
      antdMessage.success(t('research.trigger_copied'))
      setTimeout(() => setCopied(false), 1600)
    })
  }, [formattedPayload, t])

  return (
    <div
      data-testid="research-trigger-card"
      className={`min-w-0 w-full text-left rounded-[12px] border border-[#E5E7EB] p-4 text-[#111827] sm:p-5 ${
        isEmail ? 'bg-white shadow-[0_1px_2px_rgba(0,0,0,0.02)]' : 'bg-[#F3F6FA]'
      }`}
    >
      <div className="mb-3 flex items-center gap-1.5 text-[12px] font-medium leading-none text-[#4B5563]">
        {isEmail ? (
          <svg
            className="h-3.5 w-3.5 text-[#6B7280]"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            aria-hidden="true"
          >
            <rect x="2" y="4" width="20" height="16" rx="2" />
            <path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7" />
          </svg>
        ) : (
          <svg
            className="h-3.5 w-3.5 text-[#6B7280]"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            aria-hidden="true"
          >
            <path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71" />
            <path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71" />
          </svg>
        )}
        <span>{sourceLabel}</span>
        {trigger.triggered_at ? (
          <span className="ml-auto font-mono text-[12px] font-normal text-[#9CA3AF]">
            {formatTriggerTime(trigger.triggered_at)}
          </span>
        ) : null}
      </div>
      <div
        className={`break-words font-semibold leading-snug text-[#111827] ${
          isEmail
            ? 'mb-3 text-[16px] tracking-[-0.015em] sm:text-[17px]'
            : 'mb-3 text-[15px] tracking-[-0.01em] sm:text-[16px]'
        }`}
      >
        {title}
      </div>
      {fields.length > 0 ? (
        isEmail ? (
          <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-1.5 border-b border-[#F3F4F6] pb-3 text-[12.5px] text-[#6B7280]">
            {fields.map((field) => (
              <span
                key={`${field.label}:${field.value}`}
                className="inline-flex items-center gap-1"
              >
                <span className="text-[#9CA3AF]">{field.label}</span>
                <span className="break-all font-mono text-[#374151]">{field.value}</span>
              </span>
            ))}
          </div>
        ) : (
          <div className="mb-3 overflow-hidden rounded-lg border border-[#E5E7EB] bg-white">
            <div className="divide-y divide-[#F3F4F6]">
              {fields.map((field) => (
                <div
                  key={`${field.label}:${field.value}`}
                  className="flex min-w-0 items-start gap-3 px-3 py-1.5 text-[12.5px] leading-relaxed"
                >
                  <span className="w-16 flex-none text-[#6B7280]">{field.label}</span>
                  <span
                    className={
                      field.mono
                        ? 'min-w-0 flex-1 break-all font-mono text-[12px] font-medium text-[#111827]'
                        : 'min-w-0 flex-1 break-all font-medium text-[#111827]'
                    }
                  >
                    {field.value}
                  </span>
                </div>
              ))}
            </div>
          </div>
        )
      ) : null}
      {preview && !isJson ? (
        <div className="truncate text-[13.5px] leading-relaxed text-[#4B5563]" title={preview}>
          {preview}
        </div>
      ) : null}
      {trigger.payload ? (
        <div className={preview || fields.length > 0 ? 'mt-2.5' : ''}>
          <button
            type="button"
            data-testid="research-trigger-toggle-raw"
            aria-expanded={rawOpen}
            onClick={() => setRawOpen((open) => !open)}
            className="inline-flex cursor-pointer select-none items-center gap-1.5 py-1 text-[12px] font-medium text-[#4B5563] transition-colors hover:text-[#111827]"
          >
            <svg
              className={`h-3.5 w-3.5 text-[#6B7280] transition-transform ${rawOpen ? 'rotate-90' : ''}`}
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              aria-hidden="true"
            >
              <polyline points="9 18 15 12 9 6" />
            </svg>
            {rawOpen ? t('research.trigger_hide_raw') : t('research.trigger_view_raw')}
          </button>
          {rawOpen ? (
            <div
              data-testid="research-trigger-raw-wrap"
              className="mt-2 overflow-hidden rounded-lg border border-[#E5E7EB] bg-white"
            >
              <div className="flex items-center justify-between gap-2 border-b border-[#E5E7EB] bg-[#F9FAFB] px-3 py-1.5">
                <span className="min-w-0 truncate font-mono text-[11px] text-[#6B7280]">
                  {isJson ? 'payload.json' : 'message.txt'}
                </span>
                <span className="flex flex-none items-center gap-3">
                  {isJson ? (
                    <button
                      type="button"
                      data-testid="research-trigger-format-toggle"
                      onClick={() => setPretty((value) => !value)}
                      className="inline-flex cursor-pointer items-center gap-1 text-[11px] text-[#6B7280] transition-colors hover:text-[#111827]"
                    >
                      {pretty ? t('research.trigger_compact') : t('research.trigger_pretty')}
                    </button>
                  ) : null}
                  <button
                    type="button"
                    data-testid="research-trigger-copy"
                    onClick={handleCopyRaw}
                    className="inline-flex cursor-pointer items-center gap-1 text-[11px] text-[#6B7280] transition-colors hover:text-[#111827]"
                  >
                    <svg
                      className="h-3 w-3"
                      viewBox="0 0 24 24"
                      fill="none"
                      stroke="currentColor"
                      strokeWidth="2"
                      aria-hidden="true"
                    >
                      <rect x="9" y="9" width="13" height="13" rx="2" />
                      <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
                    </svg>
                    {copied ? t('action.copied') : t('action.copy')}
                  </button>
                </span>
              </div>
              <pre
                data-testid="research-trigger-raw"
                className="m-0 w-full max-w-full overflow-x-auto whitespace-pre p-3.5 text-left font-mono text-[12px] leading-[1.6] text-[#52525B]"
                style={{ fontFamily: '"JetBrains Mono", SFMono-Regular, Menlo, monospace' }}
              >
                {isJson ? renderJsonHighlight(formattedPayload) : formattedPayload}
              </pre>
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}

function UserMessageInner({
  message,
  userAvatar,
  features,
  isShareMode = false,
  isSelected = false,
  isEditing = false,
  isLastMessage = false,
  messageAction,
  slots,
  className,
  style
}: UserMessageProps) {
  const { t } = useTranslation()

  // 解析后的内容
  const parsedContent = useMemo(() => parseMessageContent(message), [message])

  // 研究任务触发来源元数据（邮件 / Webhook）。仅在消息携带时按需渲染触发卡片。
  const researchTrigger = message.role === 'user' ? message.research_trigger : undefined

  const { onEditingChange } = messageAction ?? {}
  // 是否允许编辑：分享模式关闭，必须是最后一条问答，且最后一条问答的 loading 已结束，
  // 并且必须配置 features.menu.edit 与 onEditResend 回调。
  // 流式输出 / OpenClaw 模式由 ChatView 层通过 features.menu.edit 关闭。
  // message.loading 表示同一条问答的 assistant 回答仍在流式生成/等待中；未结束时不允许编辑重发，
  // 否则删除原消息会中断在途回答。
  const canEdit =
    !isShareMode &&
    isLastMessage &&
    !message.loading &&
    features?.menu?.edit === true &&
    !!messageAction?.onEditResend

  // 编辑态由 ChatView 通过 isEditing 逐条受控（保证全局唯一、与主输入框互斥），
  // draft 仍是气泡内部临时态，不污染 Message 数据结构。
  // 叠加 canEdit：一旦进入流式 / 分享 / OpenClaw（canEdit 变 false），编辑框自动收起，
  // 避免用户提交被 sendBlockedRef 吞掉后 draft 卡在已失效的编辑态里。
  const effectiveIsEditing = isEditing && canEdit
  const [draft, setDraft] = useState('')
  // 编辑重发在途：删除后端原消息是异步的，期间禁用提交，避免重复点击造成双发。
  const [submitting, setSubmitting] = useState(false)

  // 编辑框延迟一帧聚焦：不在挂载瞬间用 autoFocus 抢焦点。
  // autoFocus 会让主输入框 Sender 的 contentEditable 立刻失焦，触发其 handleBlur →
  // editor.handleInput() → syncEditorHeight()，在 0.2s transition 下表现为输入框"变矮一点"，
  // 同时 onChange 还会把刚打开的编辑态置空。延迟到下一帧聚焦可避开这条副作用链。
  const editContainerRef = useRef<HTMLDivElement | null>(null)
  useEffect(() => {
    if (!effectiveIsEditing) return
    const frame = requestAnimationFrame(() => {
      editContainerRef.current?.querySelector('textarea')?.focus()
    })
    return () => cancelAnimationFrame(frame)
  }, [effectiveIsEditing])

  const handleStartEdit = useCallback(() => {
    setDraft(parsedContent)
    onEditingChange?.(message.id)
  }, [parsedContent, onEditingChange, message.id])

  const handleCancelEdit = useCallback(() => {
    onEditingChange?.(null)
    setDraft('')
  }, [onEditingChange])

  const handleSubmitEdit = useCallback(async () => {
    const next = draft.trim()
    if (!next || submitting) return
    // 不在这里关闭编辑态：由 ChatView.handleSend 在消息真正受理后统一清空 editingMessageId。
    // 若发送早退（空内容/防重/权限/会话创建失败），editingMessageId 不变、draft 也保留，
    // 用户能看到刚才输入的内容并重试，不会被"吞掉"。
    setSubmitting(true)
    try {
      await messageAction?.onEditResend?.(message, next)
    } finally {
      setSubmitting(false)
    }
  }, [draft, message, messageAction, submitting])

  const handleSelect = useCallback(() => {
    if (isShareMode && messageAction?.onSelect) {
      messageAction.onSelect(message)
    }
  }, [isShareMode, messageAction, message])

  // 合并 specified_files 和 uploaded_files
  const specifiedFiles = useMemo(() => {
    const specified_files = message.specified_files || []

    return specified_files
  }, [message.specified_files])

  const uploadedFiles = useMemo(() => {
    const specified_files = message.specified_files || []
    const uploaded_files = (message.uploaded_files || []).filter((item) => {
      return !specified_files.find((file) => file.id === item.id)
    })
    return uploaded_files
  }, [message.specified_files, message.uploaded_files])

  // 渲染技能标签（数据驱动：有 skill 数据就显示）
  const renderSkillTag = () => {
    if (!message.skill?.display_name) return null
    return (
      <span className="bg-[#e6e9f2] rounded py-1 px-2 text-sm mr-2">
        {message.skill.display_name}
      </span>
    )
  }

  // 渲染指定文件头部（数据驱动：有文件数据就显示）
  // SpecifiedFiles 会根据 renderLink 和 fileLink adapter 自动推断跳转模式
  const renderSpecifiedFilesHeader = () => {
    if (!specifiedFiles.length) return undefined

    return (
      <SpecifiedFiles
        files={specifiedFiles}
        renderLink={
          slots?.fileLink ? (file, children) => slots.fileLink!({ file, children }) : undefined
        }
      />
    )
  }

  // 格式化时间显示
  const formattedTime = useMemo(() => {
    if (!message.showTime || !message.created_time) return null
    return getSimpleDateFormatString({
      date: message.created_time,
      format: 'YYYY-MM-DD hh:mm:ss'
    })
  }, [message.showTime, message.created_time])

  return (
    <div
      className={`flex items-center gap-5 rounded-xl ${isShareMode ? 'mb-4 px-3 py-4 bg-[#F5F5F5]' : ''}`}
      onClick={handleSelect}
    >
      {isShareMode && <Checkbox checked={isSelected} />}

      <div className="flex-1 overflow-hidden">
        {/* 时间显示（仅历史数据显示） */}
        {formattedTime && (
          <div className="flex items-center justify-center mb-2">
            <span className="text-xs text-gray-400">{formattedTime}</span>
          </div>
        )}

        <BubbleUser
          content={parsedContent}
          files={uploadedFiles}
          avatar={userAvatar}
          avatarSlot={bubbleAvatarSlot(userAvatar)}
          className={className}
          style={
            {
              '--hubx-color-bg-message': '#EBF1FF',
              ...style
            } as React.CSSProperties
          }
          header={renderSpecifiedFilesHeader()}
          contentBefore={renderSkillTag()}
          contentSlot={
            researchTrigger && !effectiveIsEditing ? (
              <ResearchTriggerCard trigger={researchTrigger} t={t} />
            ) : effectiveIsEditing ? (
              <div
                ref={editContainerRef}
                style={{
                  // 不能用 w-full / max-w-[28rem]：BubbleUser 的 .x-bubble__container 是
                  // shrink-to-fit 的 flex item（user.css 只有 max-width:100%、无显式 width），
                  // width:100% 相对同样由内容撑开的父级会形成循环，最终回落到文案宽度，
                  // 气泡又变成贴合文字的窄条。必须给一个不依赖父级的视口绝对宽度。
                  width: 'min(28rem, calc(100vw - 200px))',
                  padding: '9px 13px',
                  borderRadius: 12,
                  background: 'var(--hubx-color-bg-message, #EBF1FF)'
                }}
              >
                <Input.TextArea
                  value={draft}
                  onChange={(e) => setDraft(e.target.value)}
                  autoSize={{ minRows: 1, maxRows: 8 }}
                  placeholder={t('chat.edit_placeholder')}
                  variant="borderless"
                  style={{
                    background: 'transparent',
                    border: 'none',
                    boxShadow: 'none',
                    outline: 'none',
                    resize: 'none',
                    padding: 0,
                    fontSize: 15,
                    lineHeight: '24px',
                    color: 'var(--hubx-color-text-message, #1D1E1F)'
                  }}
                  onKeyDown={(e) => {
                    // 中文/日文输入法组合中的回车/Esc 属于候选词操作，不拦截，
                    // 否则会在选词时误提交/误取消并丢草稿。
                    if (e.nativeEvent.isComposing) return
                    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
                      e.preventDefault()
                      handleSubmitEdit()
                    } else if (e.key === 'Escape') {
                      e.preventDefault()
                      handleCancelEdit()
                    }
                  }}
                />
                <div className="mt-2 flex justify-end gap-2">
                  <Button
                    type="default"
                    size="small"
                    shape="round"
                    disabled={submitting}
                    onClick={handleCancelEdit}
                  >
                    {t('action.cancel')}
                  </Button>
                  <Button
                    type="primary"
                    size="small"
                    shape="round"
                    loading={submitting}
                    disabled={submitting}
                    onClick={handleSubmitEdit}
                  >
                    {t('chat.send')}
                  </Button>
                </div>
              </div>
            ) : undefined
          }
          menu={
            !isShareMode && !effectiveIsEditing && (features?.menu?.copy !== false || canEdit) ? (
              <MessageMenu
                type="user"
                content={parsedContent}
                features={{
                  copy: features?.menu?.copy ?? true,
                  edit: canEdit
                }}
                onEditResend={canEdit ? handleStartEdit : undefined}
              />
            ) : undefined
          }
        />
      </div>
    </div>
  )
}

const UserMessage = memo(UserMessageInner)
UserMessage.displayName = 'UserMessage'

export default UserMessage
