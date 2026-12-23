/**
 * 回归测试：覆盖 useChatSend 修复的两个缺失调用
 *
 * 1. 发送时调用 recentUsed.save 保存 @ 文件/知识库/空间的最近使用记录
 * 2. 发送后异步同步 agentRun.currentRun，让 handleStop 时 cancel() 能调用关闭接口
 *
 * 旧版实现位于 apps/front-react/src/useChatSend.ts，新版位于
 * packages/shared-business/src/chat/hooks/useChatSend.ts。
 */

import { ChatConfigProvider, type IConversationApi, useChatSend } from '@km/shared-business/chat'
import { act, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

function makeConversationApi() {
  const completions = vi.fn(async (_payload: any, _options: any) => {
    // 模拟立即结束，不发任何流式数据
  })
  return {
    create: vi.fn(),
    list: vi.fn(),
    messages: vi.fn(),
    edit: vi.fn(),
    del: vi.fn(),
    completions
  } as unknown as IConversationApi
}

function wrapWithAdapters(adapters: Record<string, unknown>) {
  return ({ children }: { children: ReactNode }) => (
    <ChatConfigProvider adapters={adapters as any}>{children}</ChatConfigProvider>
  )
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('useChatSend fixes: recentUsed + agentRun cancel', () => {
  it('calls recentUsed.save when links are present in non-agent mode', async () => {
    const conversationApi = makeConversationApi()
    const recentUsedSave = vi.fn().mockResolvedValue(undefined)

    const { result } = renderHook(() => useChatSend(), {
      wrapper: wrapWithAdapters({
        conversationApi,
        recentUsed: { save: recentUsedSave },
        agentApi: { detail: vi.fn(), list: vi.fn(), myDetail: vi.fn(), myList: vi.fn() },
        workflowApi: { run: vi.fn() }
      })
    })

    const links = [
      { id: 'lib-1', islibrary: true }, // 知识库
      { id: 'file-1', islibrary: false }, // 文件
      { id: 'space-1', isspace: true } // 空间
    ]

    await act(async () => {
      await result.current.sendMessage({
        question: 'test',
        agent_id: '1',
        conversation_id: 'conv-1',
        links,
        type: 'knowledge', // 非 agent 模式
        minimalParams: false,
        onMessageListChange: () => {}
      })
    })

    expect(recentUsedSave).toHaveBeenCalledTimes(1)
    const savedItems = recentUsedSave.mock.calls[0][0]
    expect(savedItems).toHaveLength(3)
    expect(savedItems).toEqual([
      { resource_type: 1, resource_id: 'lib-1' },
      { resource_type: 2, resource_id: 'file-1' },
      { resource_type: 0, resource_id: 'space-1' }
    ])
  })

  it("does NOT call recentUsed.save in agent mode (minimalParams + type='agent')", async () => {
    const conversationApi = makeConversationApi()
    const recentUsedSave = vi.fn()

    const { result } = renderHook(() => useChatSend(), {
      wrapper: wrapWithAdapters({
        conversationApi,
        recentUsed: { save: recentUsedSave },
        agentApi: { detail: vi.fn(), list: vi.fn(), myDetail: vi.fn(), myList: vi.fn() },
        workflowApi: { run: vi.fn() }
      })
    })

    await act(async () => {
      await result.current.sendMessage({
        question: 'test',
        agent_id: '1',
        conversation_id: 'conv-1',
        links: [{ id: 'file-1' }],
        type: 'agent',
        minimalParams: true,
        onMessageListChange: () => {}
      })
    })

    expect(recentUsedSave).not.toHaveBeenCalled()
  })

  it('calls agentRun.cancel with the run_id synced from latest after the server message id arrives', async () => {
    // 2026-07-07 86df4f45 起：latest() 不在发送前调用，而是在流式 chunk 里 message.id 被
    // server 真实 id 覆盖后才补拉（避免 cancel 定位到错误的 run）。
    // 这里让 completions 通过 onDownloadProgress 吐一帧带 server message_id 的数据来触发它。
    const runInfo = {
      id: 'run-uuid',
      run_id: 'run-uuid',
      conversation_id: 'conv-1',
      message_id: 'msg-1',
      status: 'running' as const,
      created_at: '',
      updated_at: ''
    }
    const latest = vi.fn().mockResolvedValue({ run: runInfo, isrunning: true })
    const cancel = vi.fn().mockResolvedValue(undefined)
    const recover = vi.fn()
    const subscribe = vi.fn()

    const completions = vi.fn(
      async (
        _payload: Record<string, unknown>,
        options: {
          onDownloadProgress?: (e: {
            event: { target: { response: string; responseText: string } }
          }) => void
        }
      ) => {
        // 模拟服务端返回的 message_id 帧，触发 onDownloadProgress 里的 ensureLatestRunFetched
        const chunk = JSON.stringify({
          message_id: 'server-message-id',
          conversation_id: 'conv-1',
          delta: { content: 'hi' },
          choices: [{ delta: { content: 'hi' } }]
        })
        // processStreamData 读的是 event.target.response（累计全文），不是 responseText
        const response = `data: ${chunk}\n\n`
        options?.onDownloadProgress?.({
          event: { target: { response, responseText: response } }
        })
      }
    )
    const conversationApi = {
      ...makeConversationApi(),
      completions
    } as unknown as IConversationApi

    const { result } = renderHook(() => useChatSend(), {
      wrapper: wrapWithAdapters({
        conversationApi,
        agentRun: { latest, cancel, recover, subscribe },
        agentApi: { detail: vi.fn(), list: vi.fn(), myDetail: vi.fn(), myList: vi.fn() },
        workflowApi: { run: vi.fn() }
      })
    })

    await act(async () => {
      await result.current.sendMessage({
        question: 'test',
        agent_id: '1',
        conversation_id: 'conv-1',
        links: [],
        type: 'agent',
        minimalParams: true,
        onMessageListChange: () => {}
      })
      // 让 latest().then(...) 的 microtask 执行
      await Promise.resolve()
      await Promise.resolve()
    })

    expect(latest).toHaveBeenCalledWith('conv-1')

    // handleStop 应触发 agentRun.cancel(run_id)
    act(() => {
      result.current.handleStop()
    })

    expect(cancel).toHaveBeenCalledWith('run-uuid')
  })

  it('does not call cancel when no run was found via latest', async () => {
    const conversationApi = makeConversationApi()
    const latest = vi.fn().mockResolvedValue({ run: null, isrunning: false })
    const cancel = vi.fn()

    const { result } = renderHook(() => useChatSend(), {
      wrapper: wrapWithAdapters({
        conversationApi,
        agentRun: { latest, cancel, recover: vi.fn(), subscribe: vi.fn() },
        agentApi: { detail: vi.fn(), list: vi.fn(), myDetail: vi.fn(), myList: vi.fn() },
        workflowApi: { run: vi.fn() }
      })
    })

    await act(async () => {
      await result.current.sendMessage({
        question: 'test',
        agent_id: '1',
        conversation_id: 'conv-1',
        links: [],
        type: 'agent',
        minimalParams: true,
        onMessageListChange: () => {}
      })
      await Promise.resolve()
      await Promise.resolve()
    })

    act(() => {
      result.current.handleStop()
    })

    expect(cancel).not.toHaveBeenCalled()
  })
})
