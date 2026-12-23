import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { afterEach, describe, expect, it } from 'vitest'
import { ChatConfigProvider } from '../../i18n'
import type { UserMessage as UserMessageType } from '../../types/message'
import UserMessage from './UserMessage'

describe('UserMessage research trigger card', () => {
  let container: HTMLDivElement
  let root: ReturnType<typeof createRoot>

  const render = (message: UserMessageType) => {
    container = document.createElement('div')
    document.body.append(container)
    root = createRoot(container)
    act(() => {
      root.render(
        <ChatConfigProvider lang="zh-cn">
          <UserMessage message={message} />
        </ChatConfigProvider>
      )
    })
  }

  afterEach(() => {
    act(() => root.unmount())
    container.remove()
  })

  it('renders the email trigger card with sender, subject and a collapsed raw payload', () => {
    render({
      id: 1,
      role: 'user',
      question: '天机计算',
      research_trigger: {
        trigger_type: 'email',
        task_name: '天机计算',
        subject: '回复：研究进展',
        sender: '1206994556@qq.com',
        payload: '帮我核查这条消息真假',
        payload_format: 'text'
      }
    })

    const card = container.querySelector('[data-testid="research-trigger-card"]')
    expect(card).not.toBeNull()
    expect(card?.textContent).toContain('回复：研究进展')
    expect(card?.textContent).toContain('1206994556@qq.com')
    expect(card?.textContent).toContain('收到邮件')
    // 预览为单行摘要；原文 <pre> 默认折叠，未展开时不应存在。
    expect(card?.textContent).toContain('查看原始数据')
    expect(container.querySelector('[data-testid="research-trigger-raw"]')).toBeNull()

    // 点击展开：原文出现，再点收起：原文消失。
    const toggle = container.querySelector(
      '[data-testid="research-trigger-toggle-raw"]'
    ) as HTMLElement
    act(() => toggle.click())
    expect(container.querySelector('[data-testid="research-trigger-raw"]')?.textContent).toContain(
      '帮我核查这条消息真假'
    )
    act(() => toggle.click())
    expect(container.querySelector('[data-testid="research-trigger-raw"]')).toBeNull()
  })

  it('renders webhook chips, trigger time and pretty-printed JSON with highlight', () => {
    render({
      id: 3,
      role: 'user',
      question: 'Wescrm 公海客户调研',
      research_trigger: {
        trigger_type: 'webhook',
        triggered_at: 1700000000000,
        task_name: 'Wescrm公海客户调研',
        payload_format: 'json',
        payload: JSON.stringify({
          guid: 'B3C789A0',
          businessid: 701577,
          seaname: '\u200c无效线索回收',
          businessname: '\u200c北京快手科技有限公司\u200c（测试）',
          ruletxt: '规则：最多持有100个\/领取前可查询详情'
        })
      }
    })

    const card = container.querySelector('[data-testid="research-trigger-card"]')
    expect(card?.textContent).toContain('收到 Webhook')
    expect(card?.textContent).toContain('北京快手科技有限公司（测试）')
    expect(card?.textContent).not.toContain('\u200c')
    expect(card?.textContent).toContain('无效线索回收')
    expect(card?.textContent).toContain('701577')
    // 时间渲染为 YYYY-MM-DD hh:mm（本地时区，断言格式而非固定日期）。
    expect(card?.textContent).toMatch(/\d{4}-\d{2}-\d{2} \d{2}:\d{2}/)

    const toggle = container.querySelector(
      '[data-testid="research-trigger-toggle-raw"]'
    ) as HTMLElement
    act(() => toggle.click())
    const raw = container.querySelector('[data-testid="research-trigger-raw"]')
    // 2 空格缩进 + 保留原文中文，不出现 JSON.stringify 的单行压缩。
    expect(raw?.textContent).toContain('\n  "guid": "B3C789A0"')
    // 语法高亮：键值分色 span。
    expect(raw?.querySelectorAll('span').length).toBeGreaterThan(0)
  })

  it('does not render a trigger card for messages without research_trigger', () => {
    render({ id: 2, role: 'user', question: '普通追问' })
    expect(container.querySelector('[data-testid="research-trigger-card"]')).toBeNull()
  })
})
