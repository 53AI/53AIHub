import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { getLogLevel, logger, setLogLevel, setLogSink } from './logger'

describe('logger', () => {
  beforeEach(() => {
    vi.spyOn(console, 'debug').mockImplementation(() => {})
    vi.spyOn(console, 'info').mockImplementation(() => {})
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  afterEach(() => {
    setLogLevel('debug')
    setLogSink(null)
    vi.restoreAllMocks()
  })

  it('默认 debug 全开，等价于直接 console', () => {
    expect(getLogLevel()).toBe('debug')
    logger.debug('a')
    logger.warn('b')
    expect(console.debug).toHaveBeenCalledTimes(1)
    expect(console.warn).toHaveBeenCalledTimes(1)
  })

  it("setLogLevel('warn') 后 debug/info 被丢弃，warn/error 保留", () => {
    setLogLevel('warn')
    logger.debug('a')
    logger.info('a')
    logger.warn('b')
    logger.error('c')
    expect(console.debug).not.toHaveBeenCalled()
    expect(console.info).not.toHaveBeenCalled()
    expect(console.warn).toHaveBeenCalledTimes(1)
    expect(console.error).toHaveBeenCalledTimes(1)
  })

  it("setLogLevel('silent') 全关", () => {
    setLogLevel('silent')
    logger.debug('a')
    logger.info('a')
    logger.warn('a')
    logger.error('a')
    expect(console.debug).not.toHaveBeenCalled()
    expect(console.info).not.toHaveBeenCalled()
    expect(console.warn).not.toHaveBeenCalled()
    expect(console.error).not.toHaveBeenCalled()
  })

  it('接了 sink 后不再写 console，改为交给 sink', () => {
    const sink = vi.fn()
    setLogSink(sink)
    logger.error('boom', 42)
    expect(console.error).not.toHaveBeenCalled()
    expect(sink).toHaveBeenCalledWith('error', '', ['boom', 42])
  })

  it('sink 传 null 恢复 console 输出', () => {
    setLogSink(vi.fn())
    setLogSink(null)
    logger.warn('back')
    expect(console.warn).toHaveBeenCalledTimes(1)
  })

  it('createLogger 派生的 scope 输出带前缀且可叠加', () => {
    const sink = vi.fn()
    setLogSink(sink)
    logger.createLogger('wiki').createLogger('queue').warn('x')
    expect(sink).toHaveBeenCalledWith('warn', 'wiki:queue', ['x'])
  })

  it('sink 模式下仍受最低级别约束', () => {
    const sink = vi.fn()
    setLogSink(sink)
    setLogLevel('error')
    logger.debug('skip')
    expect(sink).not.toHaveBeenCalled()
  })
})
