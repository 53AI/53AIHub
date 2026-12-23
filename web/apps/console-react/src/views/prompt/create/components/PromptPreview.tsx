import { Sender } from '@km/hub-ui-x-react'
import type { SenderSendData } from '@km/hub-ui-x-react'
import { Button, Input, Typography, message } from 'antd'
import { useEffect, useMemo, useRef, useState } from 'react'
import { copyToClip } from '@km/shared-utils'
import { SafeImage, SvgIcon } from '@km/shared-components-react'
import { t } from '@/locales'
import { usePromptFormDataStore } from '../store'

const { Text } = Typography

/** 匹配 {#变量名#} 占位符 */
const VARIABLE_RE = /{#([^#]+)#}/g

/** 从提示词内容中提取变量名（去重保序） */
function extractVariables(content: string): string[] {
  const names: string[] = []
  const re = new RegExp(VARIABLE_RE.source, 'g')
  let match = re.exec(content)
  while (match !== null) {
    const name = match[1].trim()
    if (name && !names.includes(name)) names.push(name)
    match = re.exec(content)
  }
  return names
}

/** 根据提示词内容判断角色，选择贴近的模拟回答模板 */
function pickSimulateKey(prompt: string): string {
  const text = prompt.toLowerCase()
  const has = (...words: string[]) => words.some((w) => text.includes(w))
  if (has('翻译', '譯', 'translate', 'translation')) return 'prompt.simulate_translate'
  if (has('html', '代码', '代碼', '片段', '输出格式', '輸出格式', 'code')) return 'prompt.simulate_code'
  if (has('总结', '總結', '摘要', '提炼', '提煉', '要点', '要點', 'summary')) return 'prompt.simulate_summary'
  if (has('标题', '標題', 'seo', '商品', '卖点', '賣點', '文案', 'title')) return 'prompt.simulate_title'
  return 'prompt.simulate_general'
}

interface SimMessage {
  question: string
  answer: string
}

export function PromptPreview() {
  const formData = usePromptFormDataStore((state) => state.formData)
  const content = formData.content || ''

  // 变量名列表随内容变化；填值状态保留同名变量的值，去掉已删除的变量
  const variables = useMemo(() => extractVariables(content), [content])
  const [varValues, setVarValues] = useState<Record<string, string>>({})
  useEffect(() => {
    setVarValues((prev) => {
      const next: Record<string, string> = {}
      variables.forEach((name) => {
        next[name] = prev[name] ?? ''
      })
      return next
    })
  }, [variables])

  // 渲染后的 system prompt：未填值的变量保留原占位符
  const renderedPrompt = useMemo(
    () =>
      content.replace(VARIABLE_RE, (_full, rawName: string) => {
        const name = rawName.trim()
        const value = varValues[name]
        return value !== undefined && value !== '' ? value : `{#${name}#}`
      }),
    [content, varValues],
  )

  const handleCopy = async () => {
    await copyToClip(renderedPrompt)
    message.success(t('action.copy_success'))
  }

  // 模拟调试：前端逐字输出，不调用模型
  const [input, setInput] = useState('')
  const [simMessages, setSimMessages] = useState<SimMessage[]>([])
  const [streaming, setStreaming] = useState(false)
  const timerRef = useRef<ReturnType<typeof setInterval> | null>(null)

  const clearTimer = () => {
    if (timerRef.current) {
      clearInterval(timerRef.current)
      timerRef.current = null
    }
  }
  useEffect(() => () => clearTimer(), [])

  const handleSend = (data: SenderSendData) => {
    const question = (data.textContent || '').trim()
    if (!question || streaming) return
    setInput('')
    setStreaming(true)
    setSimMessages((prev) => [...prev, { question, answer: '' }])

    // 主题：优先用填过的变量值（让变量效果可见），否则用用户输入
    const filled = variables.map((name) => (varValues[name] ?? '').trim()).filter(Boolean)
    const topic = filled.join('、') || question
    const fullAnswer = t(pickSimulateKey(renderedPrompt), { topic })
    let pos = 0
    timerRef.current = setInterval(() => {
      pos += 1
      const slice = fullAnswer.slice(0, pos)
      setSimMessages((prev) => {
        if (prev.length === 0) return prev
        const last = prev.length - 1
        return prev.map((m, i) => (i === last ? { ...m, answer: slice } : m))
      })
      if (pos >= fullAnswer.length) {
        clearTimer()
        setStreaming(false)
      }
    }, 30)
  }

  const handleStop = () => {
    clearTimer()
    setStreaming(false)
  }

  return (
    <div className="h-full flex flex-col bg-white">
      {/* 变量填值 */}
      <div className="px-4 py-3 border-b border-[var(--color-border)]">
        <div className="text-sm text-primary mb-2">{t('prompt.variable_title')}</div>
        {variables.length === 0 ? (
          <div className="text-xs text-placeholder">{t('prompt.variable_empty')}</div>
        ) : (
          <div className="flex flex-col gap-2">
            {variables.map((name) => (
              <div key={name} className="flex items-center gap-2">
                <Text className="!text-xs text-secondary flex-none w-20" ellipsis={{ tooltip: name }}>
                  {name}
                </Text>
                <Input
                  size="small"
                  value={varValues[name] ?? ''}
                  onChange={(e) => setVarValues((prev) => ({ ...prev, [name]: e.target.value }))}
                  placeholder={name}
                />
              </div>
            ))}
          </div>
        )}
      </div>

      {/* 渲染后的 system prompt + 复制 */}
      <div className="px-4 py-3 border-b border-[var(--color-border)]">
        <div className="flex items-center justify-between mb-2">
          <div className="text-sm text-primary">{t('prompt.rendered_title')}</div>
          <Button type="link" size="small" onClick={handleCopy}>
            <SvgIcon name="copy" className="inline-block w-4 h-4" />
            {t('action_copy')}
          </Button>
        </div>
        <div className="text-xs text-secondary whitespace-pre-wrap break-words max-h-40 overflow-y-auto rounded p-2 bg-[var(--color-bg-muted)]">
          {renderedPrompt || '--'}
        </div>
      </div>

      {/* 模拟标记 */}
      <div className="px-4 pt-2">
        <span className="text-xs text-placeholder">{t('prompt.simulate_badge')}</span>
      </div>

      {/* 对话区 */}
      <div className="flex-1 overflow-y-auto px-4 py-3 flex flex-col gap-3">
        {simMessages.length === 0 && (
          <div className="flex-1 flex flex-col items-center justify-center gap-3">
            {formData.logo && (
              <SafeImage
                src={formData.logo}
                alt={formData.name || 'Prompt'}
                className="w-14 h-14 rounded-xl object-cover"
              />
            )}
            {formData.name && <span className="text-lg text-primary">{formData.name}</span>}
            <span className="text-xs text-placeholder">{t('chat.empty_desc')}</span>
          </div>
        )}
        {simMessages.map((m, i) => (
          <div key={i} className="flex flex-col gap-2">
            <div className="self-end max-w-[85%] rounded-lg px-3 py-2 text-sm text-primary whitespace-pre-wrap break-words bg-[var(--color-bg-active)]">
              {m.question}
            </div>
            <div className="self-start max-w-[85%] rounded-lg px-3 py-2 text-sm text-primary whitespace-pre-wrap break-words bg-[var(--color-bg-muted)]">
              {m.answer || (streaming && i === simMessages.length - 1 ? '…' : '')}
            </div>
          </div>
        ))}
      </div>

      {/* 发送区 */}
      <div className="px-4 py-3">
        <Sender
          value={input}
          onChange={setInput}
          onSend={handleSend}
          onStop={handleStop}
          loading={streaming}
          placeholder={t('prompt.input_placeholder')}
          sendOnEnter
        />
      </div>
    </div>
  )
}

export default PromptPreview
