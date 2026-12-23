/**
 * ChatMessages 向下传递滚动职责的单元测试
 *
 * 背景：2026-07-03 9c8e7a6d 把「消息列表长度变化时强制滚动到底部」从 ChatMessages 移除，
 * 滚动完全交由 hub-ui-x 的 BubbleList 内部处理（见
 * packages/hub-ui-x-react/packages/components/Bubble/list.scroll.test.tsx）。
 * 因此这里不再断言 scrollToBottom 调用，只锁 ChatMessages 的契约：
 * - autoScroll 透传给 BubbleList；
 * - 消息列表变化时不自己调 scrollToBottom（避免历史回归）。
 */
import { act, render } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  scrollToBottom: vi.fn(),
  bubbleListProps: null as any
}))

vi.mock('@km/hub-ui-x-react', async (importOriginal) => {
  const actual = await importOriginal<any>()
  const React = await vi.importActual<typeof import('react')>('react')

  return {
    ...actual,
    BubbleList: React.forwardRef((props: any, ref: any) => {
      mocks.bubbleListProps = props
      React.useImperativeHandle(ref, () => ({
        scrollToBottom: mocks.scrollToBottom,
        getWrapperElement: () => null
      }))
      return React.createElement('div', { 'data-testid': 'bubble-list' }, props.children)
    })
  }
})

import { ChatMessages, type Message } from '@km/shared-business/chat'

const agentInfo = {
  agent_id: 2,
  name: 'OpenClaw',
  logo: '',
  custom_config_obj: {},
  settings_obj: {}
} as any

const createMessage = (id: string): Message =>
  ({ id, role: 'assistant', question: `question ${id}`, answer: `answer ${id}` }) as Message

const renderMessages = (ids: string[], autoScroll?: boolean) => (
  <ChatMessages
    openclaw
    messageList={ids.map(createMessage)}
    agentInfo={agentInfo}
    isStreaming={false}
    features={{ menu: { copy: false } }}
    autoScroll={autoScroll}
  />
)

beforeEach(() => {
  mocks.scrollToBottom.mockReset()
  mocks.bubbleListProps = null
})

describe('ChatMessages auto scroll 契约', () => {
  it('默认把 autoScroll=true 透传给 BubbleList', () => {
    render(renderMessages(['a']))

    expect(mocks.bubbleListProps?.autoScroll).toBe(true)
  })

  it('调用方传 autoScroll=false 时透传 false', () => {
    render(renderMessages(['a'], false))

    expect(mocks.bubbleListProps?.autoScroll).toBe(false)
  })

  it('追加消息时 ChatMessages 不再自己调 scrollToBottom（滚动由 BubbleList 负责）', async () => {
    const { rerender } = render(renderMessages(['a']))
    expect(mocks.scrollToBottom).not.toHaveBeenCalled()

    await act(async () => {
      rerender(renderMessages(['a', 'b']))
      await Promise.resolve()
    })

    expect(mocks.bubbleListProps?.messages?.length).toBe(2)
    expect(mocks.scrollToBottom).not.toHaveBeenCalled()
  })

  it('prepend 历史消息时也不自己调 scrollToBottom（视口锚定由 BubbleList 负责）', async () => {
    const { rerender } = render(renderMessages(['c', 'd']))
    expect(mocks.scrollToBottom).not.toHaveBeenCalled()

    await act(async () => {
      rerender(renderMessages(['a', 'b', 'c', 'd']))
      await Promise.resolve()
    })

    expect(mocks.bubbleListProps?.messages?.length).toBe(4)
    expect(mocks.scrollToBottom).not.toHaveBeenCalled()
  })
})
