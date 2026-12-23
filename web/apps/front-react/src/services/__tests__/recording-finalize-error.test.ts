import { describe, expect, it, vi } from 'vitest'

import {
  classifyFinalizeError,
  getFinalizeErrorMessage,
  runFinalizeWithRetry,
} from '../recording-finalize-error'

const err = (status?: number, code?: number, msg?: string) => ({
  response: status === undefined ? undefined : { status, data: { code, message: msg } },
  message: msg,
})

describe('classifyFinalizeError', () => {
  it('treats 409 and processing codes/messages as processing (idempotent accepted)', () => {
    expect(classifyFinalizeError(err(409))).toBe('processing')
    expect(classifyFinalizeError(err(200, 14))).toBe('processing')
    expect(classifyFinalizeError(err(200, 100401))).toBe('processing')
    expect(classifyFinalizeError(err(200, undefined, '分段处理中'))).toBe('processing')
    expect(classifyFinalizeError(err(200, undefined, 'still finalizing'))).toBe('processing')
  })

  it('treats network errors and 5xx as transient', () => {
    expect(classifyFinalizeError({ message: 'Network Error' })).toBe('transient')
    expect(classifyFinalizeError(err(503))).toBe('transient')
    expect(classifyFinalizeError(err(500))).toBe('transient')
    expect(classifyFinalizeError(err(502))).toBe('transient')
    expect(classifyFinalizeError(err(504))).toBe('transient')
  })

  it('treats 4xx and explicit fatal errors as fatal', () => {
    expect(classifyFinalizeError(err(400, 1001, 'bad param'))).toBe('fatal')
    expect(classifyFinalizeError(err(500, undefined, '聚合状态不支持收口'))).toBe('fatal')
    expect(classifyFinalizeError(err(200, 100407))).toBe('fatal')
    expect(classifyFinalizeError({ message: '友好文案', __finalizeFatal: true })).toBe('fatal')
  })

  it('extracts a readable message', () => {
    expect(getFinalizeErrorMessage(err(400, 1001, '参数错误'), 'fallback')).toBe('参数错误')
    expect(getFinalizeErrorMessage({ message: 'Network Error' }, 'fallback')).toBe('Network Error')
    expect(getFinalizeErrorMessage({}, 'fallback')).toBe('fallback')
  })
})

describe('runFinalizeWithRetry', () => {
  it('returns null on first success without retrying', async () => {
    const call = vi.fn().mockResolvedValue(undefined)
    const result = await runFinalizeWithRetry(call)
    expect(result.kind).toBeNull()
    expect(call).toHaveBeenCalledTimes(1)
  })

  it('retries transient errors with backoff then succeeds', async () => {
    const call = vi
      .fn()
      .mockRejectedValueOnce(err(503))
      .mockRejectedValueOnce({ message: 'Network Error' })
      .mockResolvedValue(undefined)
    const onTransient = vi.fn()
    const result = await runFinalizeWithRetry(call, { baseDelayMs: 1, onTransient })
    expect(result.kind).toBeNull()
    expect(call).toHaveBeenCalledTimes(3)
    expect(onTransient).toHaveBeenCalledTimes(2)
  })

  it('stops retrying a processing error immediately', async () => {
    const call = vi.fn().mockRejectedValue(err(409))
    const result = await runFinalizeWithRetry(call, { baseDelayMs: 1 })
    expect(result.kind).toBe('processing')
    expect(call).toHaveBeenCalledTimes(1)
  })

  it('stops retrying a fatal error immediately', async () => {
    const call = vi.fn().mockRejectedValue(err(400, 1001, 'bad param'))
    const result = await runFinalizeWithRetry(call, { baseDelayMs: 1 })
    expect(result.kind).toBe('fatal')
    expect(call).toHaveBeenCalledTimes(1)
  })

  it('returns transient after exhausting retries for persistent network errors', async () => {
    const call = vi.fn().mockRejectedValue({ message: 'Network Error' })
    const result = await runFinalizeWithRetry(call, { baseDelayMs: 1 })
    expect(result.kind).toBe('transient')
    expect(call).toHaveBeenCalledTimes(3)
    expect(result.error).toBeDefined()
  })
})
