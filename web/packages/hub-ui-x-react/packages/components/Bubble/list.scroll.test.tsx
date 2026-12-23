/**
 * BubbleList 自动滚动行为单元测试
 *
 * 覆盖：追加消息滚到底、用户上滚后不跟随、加载历史（prepend）时保持视口位置、
 * autoScroll=false 时完全不滚动。
 *
 * 这些行为原本在 apps/front-react 的 ChatMessages.scroll.test.tsx 中断言
 * （旧版 ChatMessages 自己调 scrollToBottom），2026-07-03 9c8e7a6d 把强制滚动
 * 从 ChatMessages 移除，滚动全部下沉到 BubbleList 内部，因此断言迁到这里。
 */

import { act, render } from '@testing-library/react'
import { createRef } from 'react'
import { describe, expect, it } from 'vitest'
import type { BubbleListRef } from './list'
import BubbleList from './list'

const defineScroll = (
  el: HTMLElement,
  { scrollTop = 0, scrollHeight = 1000, clientHeight = 400 } = {}
) => {
  Object.defineProperty(el, 'scrollHeight', { configurable: true, value: scrollHeight })
  Object.defineProperty(el, 'clientHeight', { configurable: true, value: clientHeight })
  Object.defineProperty(el, 'scrollTop', { configurable: true, writable: true, value: scrollTop })
}

const msg = (id: string) => ({ id })

/**
 * 等 setTimeout(0) + rAF 两帧都跑完。
 * BubbleList 的 scrollToBottom 是「setTimeout(0) 后再 requestAnimationFrame 再设一次」，
 * 间隔太短会漏掉最后那次 RAF，导致同文件内后续用例被上一用例的残留滚动干扰。
 */
const flush = async () => {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 60))
  })
}

describe('BubbleList autoScroll', () => {
  it('追加新消息时滚动到底部', async () => {
    const ref = createRef<BubbleListRef>()
    const { rerender } = render(
      <BubbleList ref={ref} messages={[msg('a')]}>
        body
      </BubbleList>
    )
    // 先等挂载 effect 完成（初始化 lastMessageLength / 注册监听），再设滚动位置
    await flush()
    const wrapper = ref.current?.getWrapperElement() as HTMLElement
    defineScroll(wrapper, { scrollTop: 600 })

    rerender(
      <BubbleList ref={ref} messages={[msg('a'), msg('b')]}>
        body
      </BubbleList>
    )
    await flush()

    expect(wrapper.scrollTop).toBe(1000)
  })

  it('用户上滚后流式内容变化不再跟随（MutationObserver 路径尊重 userScrolled）', async () => {
    const ref = createRef<BubbleListRef>()
    const { container } = render(
      <BubbleList ref={ref} messages={[msg('a')]}>
        <span data-testid="content">body</span>
      </BubbleList>
    )
    await flush()
    const wrapper = ref.current?.getWrapperElement() as HTMLElement
    // 停在距底部 > 50px 的位置，并触发 wheel 标记用户已上滚
    defineScroll(wrapper, { scrollTop: 100 })
    act(() => {
      wrapper.dispatchEvent(new Event('wheel'))
    })

    // 触发 MutationObserver（内容变化）→ 走 RAF 节流滚动分支
    act(() => {
      const node = container.querySelector('[data-testid="content"]') as HTMLElement
      node.textContent = 'body + streamed'
    })
    await flush()

    expect(wrapper.scrollTop).toBe(100)
  })

  it('加载历史（prepend）时保持视口位置而不是跳到新底部', async () => {
    const ref = createRef<BubbleListRef>()
    const onPullUp = (done: () => void) => done()
    const { rerender } = render(
      <BubbleList ref={ref} enablePullUp onPullUp={onPullUp} messages={[msg('c'), msg('d')]}>
        body
      </BubbleList>
    )
    await flush()
    const wrapper = ref.current?.getWrapperElement() as HTMLElement
    defineScroll(wrapper, { scrollTop: 0, scrollHeight: 1000 })
    // 滚到顶部触发上拉加载（内部记录 savedScrollHeight）
    act(() => {
      wrapper.dispatchEvent(new Event('scroll'))
    })

    // prepend 更早的消息（最后一条 id 不变）
    Object.defineProperty(wrapper, 'scrollHeight', { configurable: true, value: 1600 })
    rerender(
      <BubbleList
        ref={ref}
        enablePullUp
        onPullUp={onPullUp}
        messages={[msg('a'), msg('b'), msg('c'), msg('d')]}
      >
        body
      </BubbleList>
    )
    await flush()

    // 新 scrollTop = newScrollHeight - prevScrollHeight = 1600 - 1000 = 600
    expect(wrapper.scrollTop).toBe(600)
  })

  it('autoScroll=false 时追加消息不滚动', async () => {
    const ref = createRef<BubbleListRef>()
    const { rerender } = render(
      <BubbleList ref={ref} autoScroll={false} messages={[msg('a')]}>
        body
      </BubbleList>
    )
    await flush()
    const wrapper = ref.current?.getWrapperElement() as HTMLElement
    defineScroll(wrapper, { scrollTop: 120 })

    rerender(
      <BubbleList ref={ref} autoScroll={false} messages={[msg('a'), msg('b')]}>
        body
      </BubbleList>
    )
    await flush()

    expect(wrapper.scrollTop).toBe(120)
  })
})
