import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ErrorReporterOptions } from './error-reporter'
import {
  flushErrorReporter,
  initErrorReporter,
  reportApiError,
  reportError,
  reportReactError,
  resetErrorReporterForTest
} from './error-reporter'
import { setLogLevel, setLogSink } from './logger'
import { handleChunkLoadError } from './chunk-error'

type SentBody = { app: string; events: Array<Record<string, unknown>> }

function baseOptions(overrides: Partial<ErrorReporterOptions> = {}): ErrorReporterOptions {
  return {
    app: 'front',
    endpoint: '/api/client-errors',
    dev: false,
    sampling: { crash: 1, default: 1 },
    flushIntervalMs: 60_000,
    getUser: () => ({
      userId: 'u1',
      username: 'alice',
      nickname: 'Alice',
      eid: '7',
      role: '1'
    }),
    getRoute: () => '/user/internal',
    ...overrides
  }
}

function sentBodies(fetchMock: ReturnType<typeof vi.fn>): SentBody[] {
  return fetchMock.mock.calls.map((call) => JSON.parse(String(call[1]?.body)) as SentBody)
}

describe('error-reporter', () => {
  let fetchMock: ReturnType<typeof vi.fn>

  beforeEach(() => {
    fetchMock = vi.fn().mockResolvedValue(new Response('{}'))
    vi.stubGlobal('fetch', fetchMock)
    setLogLevel('debug')
  })

  afterEach(() => {
    resetErrorReporterForTest()
    setLogSink(null)
    setLogLevel('debug')
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  it('上报后 flush 会 POST 到 endpoint，带上基础字段', () => {
    initErrorReporter(baseOptions())
    reportError({ message: 'boom' })
    flushErrorReporter()
    const bodies = sentBodies(fetchMock)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock.mock.calls[0][0]).toBe('/api/client-errors')
    expect(bodies[0].app).toBe('front')
    expect(bodies[0].events).toHaveLength(1)
    const event = bodies[0].events[0]
    expect(event.message).toBe('boom')
    expect(event.kind).toBe('manual')
    expect(event.route).toBe('/user/internal')
    expect(event.operator).toMatchObject({ userId: 'u1', username: 'alice' })
    expect(event.pageUrl).not.toContain('access_token')
  })

  it('endpoint 为空时不发送请求', () => {
    initErrorReporter(baseOptions({ endpoint: undefined }))
    reportError({ message: 'boom' })
    flushErrorReporter()
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('从 Error / 字符串 / 对象中提取 message 与 stack', () => {
    initErrorReporter(baseOptions())
    const err = new Error('broken')
    reportError({ error: err })
    reportError({ error: 'plain string' })
    reportError({ error: { message: 'obj msg' } })
    flushErrorReporter()
    const events = sentBodies(fetchMock)[0].events
    expect(events[0].message).toBe('broken')
    expect(String(events[0].stack)).toContain('broken')
    expect(events[1].message).toBe('plain string')
    expect(events[2].message).toBe('obj msg')
  })

  it('URL query 中的敏感参数与文本中的 token 被脱敏', () => {
    initErrorReporter(baseOptions())
    reportError({
      message: 'failed Authorization: Bearer abc.def.ghi access_token=secret123',
      stack: 'Error: x\n at foo?token=abcdef'
    })
    flushErrorReporter()
    const event = sentBodies(fetchMock)[0].events[0]
    expect(event.message).not.toContain('secret123')
    expect(event.message).not.toContain('Bearer abc.def.ghi')
    expect(String(event.stack)).not.toContain('token=abcdef')
    expect(String(event.message)).toContain('[REDACTED]')
  })

  it('api 响应体中的敏感字段被递归脱敏并截断', () => {
    initErrorReporter(baseOptions())
    reportApiError({
      method: 'post',
      url: '/api/users/12345/profile?access_token=x',
      status: 500,
      bizCode: 1001,
      requestId: 'req-1',
      responseBody: { token: 'abc', password: 'pwd', nested: { cookie: 'c' }, ok: true }
    })
    flushErrorReporter()
    const event = sentBodies(fetchMock)[0].events[0]
    const api = event.api as Record<string, unknown>
    expect(api.method).toBe('POST')
    expect(api.urlTemplate).toBe('/api/users/:id/profile')
    expect(api.responseBody).not.toContain('pwd')
    expect(api.responseBody).not.toContain('abc')
    expect(api.responseBody).toContain('[REDACTED]')
  })

  it('超长的 message / stack / responseBody 被截断', () => {
    initErrorReporter(baseOptions())
    const longStack = `at frame ${'x'.repeat(4000)}`
    const longBody = 'y'.repeat(4000)
    reportError({ message: 'm'.repeat(2000), stack: longStack })
    reportApiError({ method: 'GET', url: '/api/x', status: 500, responseBody: longBody })
    flushErrorReporter()
    const events = sentBodies(fetchMock)[0].events
    expect(String(events[0].message).length).toBeLessThanOrEqual(512)
    expect(String(events[0].stack).length).toBeLessThanOrEqual(2048)
    const api = events[1].api as Record<string, unknown>
    expect(String(api.responseBody).length).toBeLessThanOrEqual(1024)
  })

  it('同窗口内重复错误合并 repeatCount，flush 后只发一条', () => {
    initErrorReporter(baseOptions({ dedupeWindowMs: 5000 }))
    const make = () => {
      const err = new Error('same')
      err.stack = 'Error: same\n at same'
      return err
    }
    reportError({ error: make() })
    reportError({ error: make() })
    reportError({ error: make() })
    flushErrorReporter()
    const events = sentBodies(fetchMock)[0].events
    expect(events).toHaveLength(1)
    expect(events[0].repeatCount).toBe(3)
  })

  it('超过每页每分钟限流的事件被丢弃', () => {
    initErrorReporter(baseOptions({ rateLimitPerMinute: 3 }))
    for (let i = 0; i < 6; i++) {
      reportError({ message: `err-${i}` })
    }
    flushErrorReporter()
    expect(sentBodies(fetchMock)[0].events).toHaveLength(3)
  })

  it('采样：非关键事件按 default 丢弃，崩溃与 5xx 仍保留', () => {
    initErrorReporter(baseOptions({ sampling: { crash: 1, default: 0 } }))
    reportError({ message: 'manual dropped' })
    reportError({ kind: 'window', message: 'crash kept' })
    reportApiError({ method: 'GET', url: '/api/x', status: 500 })
    reportApiError({ method: 'GET', url: '/api/x', status: 404 })
    flushErrorReporter()
    const events = sentBodies(fetchMock)[0].events
    const messages = events.map((e) => String(e.message))
    expect(messages).toContain('crash kept')
    expect(messages.some((m) => m.includes('status=500'))).toBe(true)
    expect(messages.some((m) => m.includes('status=404'))).toBe(false)
    expect(messages.some((m) => m.includes('manual dropped'))).toBe(false)
  })

  it('init 之前的 reportError 进入早期缓冲，init 后补上上下文', () => {
    reportError({ message: 'early' })
    initErrorReporter(baseOptions())
    flushErrorReporter()
    const events = sentBodies(fetchMock)[0].events
    expect(events).toHaveLength(1)
    expect(events[0].message).toBe('early')
    expect(events[0].route).toBe('/user/internal')
    expect(events[0].operator).toMatchObject({ userId: 'u1' })
  })

  it('超条数上限时按 maxBatchItems 分批发送', () => {
    initErrorReporter(baseOptions({ maxBatchItems: 2 }))
    reportError({ message: 'a' })
    reportError({ message: 'b' })
    reportError({ message: 'c' })
    flushErrorReporter()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    const bodies = sentBodies(fetchMock)
    expect(bodies[0].events).toHaveLength(2)
    expect(bodies[1].events).toHaveLength(1)
  })

  it('开发模式只打日志，不发请求', () => {
    const sink = vi.fn()
    setLogSink(sink)
    initErrorReporter(baseOptions({ dev: true }))
    reportError({ message: 'dev only' })
    flushErrorReporter()
    expect(fetchMock).not.toHaveBeenCalled()
    expect(sink).toHaveBeenCalled()
    expect(sink.mock.calls[0][0]).toBe('error')
  })

  it('React 错误边界上报包含 componentStack', () => {
    initErrorReporter(baseOptions())
    reportReactError(new Error('render fail'), '\n    at Child')
    flushErrorReporter()
    const event = sentBodies(fetchMock)[0].events[0]
    expect(event.kind).toBe('react')
    expect(String(event.stack)).toContain('Component stack:')
    expect(String(event.stack)).toContain('at Child')
  })

  it('window error 事件被捕获并上报', () => {
    initErrorReporter(baseOptions())
    window.dispatchEvent(
      new ErrorEvent('error', { error: new Error('window boom'), message: 'window boom' })
    )
    flushErrorReporter()
    const events = sentBodies(fetchMock)[0].events
    expect(events).toHaveLength(1)
    expect(events[0].kind).toBe('window')
    expect(events[0].message).toBe('window boom')
  })

  it('unhandledrejection 事件被捕获并上报', () => {
    initErrorReporter(baseOptions())
    const e = new Event('unhandledrejection') as Event & { reason?: unknown }
    e.reason = new Error('reject boom')
    window.dispatchEvent(e)
    flushErrorReporter()
    const events = sentBodies(fetchMock)[0].events
    expect(events).toHaveLength(1)
    expect(events[0].kind).toBe('unhandledrejection')
    expect(events[0].message).toBe('reject boom')
  })

  it('有 access_token 时带上 Authorization 头，没有时不带', async () => {
    initErrorReporter(baseOptions())
    const store = new Map<string, string>()
    vi.stubGlobal('localStorage', {
      getItem: (k: string) => store.get(k) ?? null
    })
    store.set('access_token', 'token-123')
    reportError({ kind: 'manual', message: 'with token' })
    flushErrorReporter()
    expect(fetchMock.mock.calls[0][1]?.headers).toEqual({
      'Content-Type': 'application/json',
      Authorization: 'Bearer token-123'
    })

    store.delete('access_token')
    reportError({ kind: 'manual', message: 'without token' })
    flushErrorReporter()
    expect(fetchMock.mock.calls[1][1]?.headers).toEqual({
      'Content-Type': 'application/json'
    })
  })

  it('发送失败（fetch reject）不递归产生新上报', async () => {
    fetchMock.mockRejectedValue(new Error('network'))
    initErrorReporter(baseOptions())
    reportError({ message: 'x' })
    flushErrorReporter()
    await Promise.resolve()
    await Promise.resolve()
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('chunk 加载失败经 chunk-error 通道上报并在刷新前立即 flush', () => {
    initErrorReporter(baseOptions())
    const err = new Error('Failed to fetch dynamically imported module: /assets/x.js')
    vi.useFakeTimers()
    try {
      handleChunkLoadError(err)
    } finally {
      vi.useRealTimers()
    }
    const bodies = sentBodies(fetchMock)
    expect(bodies).toHaveLength(1)
    expect(bodies[0].events).toHaveLength(1)
    expect(bodies[0].events[0].kind).toBe('chunk')
    expect(String(bodies[0].events[0].message)).toContain('dynamically imported module')
  })

  it('chunk 加载失败的 window error 不重复上报', () => {
    initErrorReporter(baseOptions())
    const err = new Error('Loading chunk 3 failed.')
    vi.useFakeTimers()
    try {
      // 全局 error 监听会跳过 chunk 错误；真正的上报由 chunk-error 通道完成一次
      window.dispatchEvent(new ErrorEvent('error', { error: err, message: err.message }))
      handleChunkLoadError(err)
    } finally {
      vi.useRealTimers()
    }
    flushErrorReporter()
    const events = sentBodies(fetchMock).flatMap((b) => b.events)
    expect(events).toHaveLength(1)
    expect(events[0].kind).toBe('chunk')
  })

  it('operator 不会带出额外字段（如 access_token）', () => {
    initErrorReporter(
      baseOptions({
        getUser: () =>
          ({
            userId: 'u1',
            username: 'alice',
            nickname: 'Alice',
            eid: '7',
            role: '1',
            access_token: 'leak'
          }) as unknown as ReturnType<NonNullable<ErrorReporterOptions['getUser']>>
      })
    )
    reportError({ message: 'x' })
    flushErrorReporter()
    const event = sentBodies(fetchMock)[0].events[0]
    expect(JSON.stringify(event)).not.toContain('leak')
    expect(Object.keys(event.operator as object).sort()).toEqual(
      ['eid', 'nickname', 'role', 'userId', 'username'].sort()
    )
  })
})
