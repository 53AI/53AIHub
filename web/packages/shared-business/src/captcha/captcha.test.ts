/**
 * 图形验证码（captcha）控制器单元测试
 *
 * 覆盖 runWithCaptcha 状态机：未挂载弹窗直接拒绝、正常提交、用户取消、
 * 业务失败按原因区分（captcha 需换图 / 其他保留原地重试）、并发请求覆盖、
 * 弹窗卸载时挂起 Promise 被拒绝。
 */
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  CAPTCHA_CANCELED,
  type CaptchaModalHandlers,
  isCaptchaCanceled,
  isCaptchaError,
  registerCaptchaModal,
  rejectPendingCaptcha,
  runWithCaptcha,
  submitCaptcha
} from './controller'

function makeHandlers(): CaptchaModalHandlers & {
  open: ReturnType<typeof vi.fn>
  close: ReturnType<typeof vi.fn>
  fail: ReturnType<typeof vi.fn>
  setSubmitting: ReturnType<typeof vi.fn>
} {
  return {
    open: vi.fn(),
    close: vi.fn(),
    fail: vi.fn(),
    setSubmitting: vi.fn()
  }
}

afterEach(() => {
  registerCaptchaModal(null)
  rejectPendingCaptcha()
})

describe('runWithCaptcha', () => {
  it('弹窗未挂载时直接拒绝，不执行尝试回调', async () => {
    const attempt = vi.fn()

    await expect(runWithCaptcha(attempt)).rejects.toBe(CAPTCHA_CANCELED)
    expect(attempt).not.toHaveBeenCalled()
  })

  it('正常流程：打开弹窗 → 提交成功 → 关闭弹窗并返回结果', async () => {
    const handlers = makeHandlers()
    registerCaptchaModal(handlers)
    const attempt = vi.fn().mockResolvedValue('done')

    const promise = runWithCaptcha(attempt)
    expect(handlers.open).toHaveBeenCalledTimes(1)

    submitCaptcha({ captcha_id: 'cid-1', captcha_answer: 'ABCD' })

    await expect(promise).resolves.toBe('done')
    expect(attempt).toHaveBeenCalledWith({ captcha_id: 'cid-1', captcha_answer: 'ABCD' })
    expect(handlers.setSubmitting).toHaveBeenCalledWith(true)
    expect(handlers.close).toHaveBeenCalledTimes(1)
    // 成功时不会额外把 loading 复位（弹窗直接关闭）；失败时才原地复位
  })

  it('用户取消：以 CAPTCHA_CANCELED 拒绝，可用 isCaptchaCanceled 识别', async () => {
    const handlers = makeHandlers()
    registerCaptchaModal(handlers)

    const promise = runWithCaptcha(vi.fn())
    rejectPendingCaptcha()

    await expect(promise).rejects.toBe(CAPTCHA_CANCELED)
    await expect(promise.catch((error) => isCaptchaCanceled(error))).resolves.toBe(true)
    // 取消由弹窗自身收尾（close 内部完成），控制器只负责拒绝 Promise
    expect(handlers.close).not.toHaveBeenCalled()
  })

  it('业务失败且错误信息含 captcha：提示更换图形验证码并保持弹窗', async () => {
    const handlers = makeHandlers()
    registerCaptchaModal(handlers)
    const attempt = vi.fn().mockRejectedValue({
      response: { data: { message: 'invalid or expired captcha' } }
    })

    const promise = runWithCaptcha(attempt)
    // 失败时 Promise 不会 settle（弹窗保持打开等用户重试），这里只推进提交
    const submitted = submitCaptcha({ captcha_id: 'cid-1', captcha_answer: 'WRONG' })
    void promise.catch(() => {})

    await submitted
    expect(handlers.fail).toHaveBeenCalledWith('captcha')
    expect(handlers.close).not.toHaveBeenCalled()
    expect(handlers.setSubmitting).toHaveBeenLastCalledWith(false)
  })

  it('业务失败（非验证码原因）：原地重试，不换图', async () => {
    const handlers = makeHandlers()
    registerCaptchaModal(handlers)
    const attempt = vi.fn().mockRejectedValue(new Error('sms gateway down'))

    const promise = runWithCaptcha(attempt)
    const submitted = submitCaptcha({ captcha_id: 'cid-1', captcha_answer: 'ABCD' })
    void promise.catch(() => {})

    await submitted
    expect(handlers.fail).toHaveBeenCalledWith('other')
    expect(handlers.close).not.toHaveBeenCalled()
  })

  it('新请求覆盖旧请求：旧 Promise 被拒绝', async () => {
    const handlers = makeHandlers()
    registerCaptchaModal(handlers)

    const first = runWithCaptcha(vi.fn())
    const second = runWithCaptcha(vi.fn().mockResolvedValue('second'))

    await expect(first).rejects.toBe(CAPTCHA_CANCELED)

    submitCaptcha({ captcha_id: 'cid-2', captcha_answer: 'WXYZ' })
    await expect(second).resolves.toBe('second')
  })

  it('提交中没有挂起任务时为空操作', () => {
    const handlers = makeHandlers()
    registerCaptchaModal(handlers)

    expect(() => submitCaptcha({ captcha_id: 'x', captcha_answer: 'y' })).not.toThrow()
    expect(handlers.close).not.toHaveBeenCalled()
  })

  it('弹窗卸载时由组件调用 rejectPendingCaptcha 结束挂起的 Promise', async () => {
    const handlers = makeHandlers()
    registerCaptchaModal(handlers)

    const promise = runWithCaptcha(vi.fn())
    registerCaptchaModal(null)
    rejectPendingCaptcha()

    await expect(promise).rejects.toBe(CAPTCHA_CANCELED)
  })
})

describe('isCaptchaError', () => {
  it('错误信息含 captcha（不区分大小写）判定为验证码错误', () => {
    expect(isCaptchaError({ response: { data: { message: 'Invalid Captcha' } } })).toBe(true)
    expect(isCaptchaError({ message: 'captcha expired' })).toBe(true)
  })

  it('其他错误判定为非验证码错误', () => {
    expect(isCaptchaError({ response: { data: { message: 'too many requests' } } })).toBe(false)
    expect(isCaptchaError(new Error('network'))).toBe(false)
    expect(isCaptchaError(undefined)).toBe(false)
  })
})
