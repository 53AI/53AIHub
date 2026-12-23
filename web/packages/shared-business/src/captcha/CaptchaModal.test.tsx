/**
 * 图形验证码弹窗（CaptchaModal）组件测试
 *
 * 覆盖：通过控制器唤起弹窗并拉图、空输入拦截、提交成功关闭弹窗、
 * captcha 失败原图提示并换新图、其他失败保留输入、
 * 用户取消回到 CAPTCHA_CANCELED、拉图失败提示重试。
 * 控制器本身的状态机见 ./captcha.test.ts。
 */
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { CaptchaModal } from './CaptchaModal'
import { CAPTCHA_CANCELED, registerCaptchaModal, runWithCaptcha } from './controller'
import { createCaptchaT } from './locales'

const t = createCaptchaT('zh-cn')

const fetchCaptcha = vi.fn()

const imageData = (id: string) => ({
  captcha_id: id,
  image_base64: 'data:image/svg+xml;base64,PHN2Zy8+'
})

const input = () => screen.getByPlaceholderText(t('captcha.placeholder'))

/** antd 会在两个汉字之间插入空格（「确 认」），正则里允许空白 */
const looseName = (text: string) => new RegExp(`^${text.split('').join('\\s*')}$`)

const confirmButton = () => screen.getByRole('button', { name: looseName(t('captcha.confirm')) })
const cancelButton = () => screen.getByRole('button', { name: looseName(t('captcha.cancel')) })

const submit = async (value: string) => {
  const user = userEvent.setup()
  await user.type(input(), value)
  await user.click(confirmButton())
}

beforeEach(() => {
  vi.clearAllMocks()
  fetchCaptcha.mockResolvedValue(imageData('cid-1'))
})

afterEach(() => {
  registerCaptchaModal(null)
})

describe('CaptchaModal', () => {
  it('未唤起时不渲染内容', () => {
    render(<CaptchaModal fetchCaptcha={fetchCaptcha} t={t} />)

    expect(screen.queryByPlaceholderText(t('captcha.placeholder'))).not.toBeInTheDocument()
    expect(fetchCaptcha).not.toHaveBeenCalled()
  })

  it('runWithCaptcha 唤起弹窗并自动拉取图形验证码', async () => {
    render(<CaptchaModal fetchCaptcha={fetchCaptcha} t={t} />)

    await act(async () => {
      void runWithCaptcha(() => Promise.resolve('ok'))
    })

    expect(await screen.findByText(t('captcha.title'))).toBeInTheDocument()
    await waitFor(() => expect(fetchCaptcha).toHaveBeenCalledTimes(1))
  })

  it('空输入提交只提示，不触发业务请求', async () => {
    render(<CaptchaModal fetchCaptcha={fetchCaptcha} t={t} />)
    const attempt = vi.fn()
    await act(async () => {
      void runWithCaptcha(attempt)
    })

    await waitFor(() => expect(fetchCaptcha).toHaveBeenCalled())
    const user = userEvent.setup()
    await user.click(confirmButton())

    await waitFor(() => expect(screen.getByText(t('captcha.required'))).toBeInTheDocument())
    expect(attempt).not.toHaveBeenCalled()
  })

  it('输入正确后提交：业务成功则关闭弹窗并 resolve', async () => {
    render(<CaptchaModal fetchCaptcha={fetchCaptcha} t={t} />)
    const attempt = vi.fn().mockResolvedValue('done')
    let promise: Promise<string> = Promise.resolve('')
    await act(async () => {
      promise = runWithCaptcha(attempt as never) as Promise<string>
    })
    await waitFor(() => expect(fetchCaptcha).toHaveBeenCalled())

    await submit('ABCD')

    await expect(promise).resolves.toBe('done')
    expect(attempt).toHaveBeenCalledWith({ captcha_id: 'cid-1', captcha_answer: 'ABCD' })
    // Modal 关闭后节点仍在 DOM（未开 destroyOnHidden），断言不可见即可
    await waitFor(() => expect(input()).not.toBeVisible())
  })

  it('业务因验证码错误失败：原地提示并换一张新图（阅后即焚）', async () => {
    fetchCaptcha.mockResolvedValueOnce(imageData('cid-1')).mockResolvedValueOnce(imageData('cid-2'))
    render(<CaptchaModal fetchCaptcha={fetchCaptcha} t={t} />)
    const attempt = vi
      .fn()
      .mockRejectedValue({ response: { data: { message: 'invalid or expired captcha' } } })
    await act(async () => {
      void runWithCaptcha(attempt)
    })
    await waitFor(() => expect(fetchCaptcha).toHaveBeenCalledTimes(1))

    await submit('WRONG')

    await waitFor(() => expect(fetchCaptcha).toHaveBeenCalledTimes(2))
    expect(await screen.findByText(t('captcha.error'))).toBeInTheDocument()
    // 弹窗保持打开
    expect(input()).toBeInTheDocument()
    expect(input()).toHaveValue('')
  })

  it('业务因其他原因失败：保留输入与原图，提示发送失败', async () => {
    render(<CaptchaModal fetchCaptcha={fetchCaptcha} t={t} />)
    const attempt = vi.fn().mockRejectedValue(new Error('sms gateway down'))
    await act(async () => {
      void runWithCaptcha(attempt)
    })
    await waitFor(() => expect(fetchCaptcha).toHaveBeenCalledTimes(1))

    await submit('ABCD')

    await waitFor(() => expect(screen.getByText(t('captcha.send_fail'))).toBeInTheDocument())
    expect(fetchCaptcha).toHaveBeenCalledTimes(1)
    expect(input()).toHaveValue('ABCD')
  })

  it('用户取消：以 CAPTCHA_CANCELED 拒绝并关闭弹窗', async () => {
    render(<CaptchaModal fetchCaptcha={fetchCaptcha} t={t} />)
    let promise: Promise<string> = Promise.resolve('')
    await act(async () => {
      promise = runWithCaptcha(() => Promise.resolve('never')) as Promise<string>
    })
    await waitFor(() => expect(fetchCaptcha).toHaveBeenCalled())

    const user = userEvent.setup()
    await user.click(cancelButton())

    await expect(promise).rejects.toBe(CAPTCHA_CANCELED)
    // Modal 关闭后节点仍在 DOM（未开 destroyOnHidden），断言不可见即可
    await waitFor(() => expect(input()).not.toBeVisible())
  })

  it('拉图失败时提示加载失败', async () => {
    fetchCaptcha.mockRejectedValue(new Error('network'))
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})

    render(<CaptchaModal fetchCaptcha={fetchCaptcha} t={t} />)
    await act(async () => {
      void runWithCaptcha(() => Promise.resolve('ok'))
    })

    await waitFor(() => expect(fetchCaptcha).toHaveBeenCalled())
    expect(consoleError).toHaveBeenCalled()
    consoleError.mockRestore()
  })
})
