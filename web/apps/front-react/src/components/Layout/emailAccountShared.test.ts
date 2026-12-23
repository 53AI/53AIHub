import { describe, expect, it } from 'vitest'
import { presetForProvider, withPresetFallback } from './emailAccountShared'

// 主流服务商只需邮箱地址 + 授权码，其余服务器参数/账号应自动兜底，
// 否则折叠的高级区里必填校验会让用户以为「无法添加」（BUG1/BUG2）。
describe('withPresetFallback 主流服务商自动兜底', () => {
  it('qq 只填邮箱地址也能得到完整的 smtp/imap 参数与账号', () => {
    const merged = withPresetFallback({ provider: 'qq', email_address: 'me@qq.com' })
    const preset = presetForProvider('qq')!

    expect(merged.smtp_host).toBe(preset.smtp_host)
    expect(merged.smtp_port).toBe(preset.smtp_port)
    expect(merged.imap_host).toBe(preset.imap_host)
    expect(merged.imap_port).toBe(preset.imap_port)
    // 发信/收信账号 = 邮箱地址本身，无需用户重复填写
    expect(merged.smtp_user).toBe('me@qq.com')
    expect(merged.imap_user).toBe('me@qq.com')
  })

  it('显式填写的发信账号不被覆盖', () => {
    const merged = withPresetFallback({
      provider: 'qq',
      email_address: 'me@qq.com',
      smtp_user: 'custom@qq.com'
    })
    expect(merged.smtp_user).toBe('custom@qq.com')
  })

  it('custom 服务商无预设时保持原样，不伪造主机', () => {
    const merged = withPresetFallback({ provider: 'custom', email_address: 'me@mycorp.com' })
    expect(merged.smtp_host).toBeUndefined()
  })
})

import { isKnownProvider } from './emailAccountShared'

// 主流服务商由预设兜底服务器参数，高级区字段不应必填；
// 否则折叠状态下 validateFields 失败、错误提示又藏在折叠区里，用户以为无法添加（BUG1）。
describe('isKnownProvider 高级区必填豁免', () => {
  it('主流服务商跳过必填校验', () => {
    expect(isKnownProvider('qq')).toBe(true)
    expect(isKnownProvider('163')).toBe(true)
    expect(isKnownProvider('gmail')).toBe(true)
    expect(isKnownProvider('outlook')).toBe(true)
  })

  it('自定义服务商仍需手动填写服务器参数', () => {
    expect(isKnownProvider('custom')).toBe(false)
    expect(isKnownProvider('')).toBe(false)
  })
})
