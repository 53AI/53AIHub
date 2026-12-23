import { t } from '@/locales'

export type ProviderPreset = {
  smtp_host: string
  smtp_port: number
  smtp_use_tls: boolean
  imap_host: string
  imap_port: number
  imap_use_tls: boolean
}

export const PROVIDER_PRESETS: Record<string, ProviderPreset> = {
  qq: {
    smtp_host: 'smtp.qq.com',
    smtp_port: 587,
    smtp_use_tls: true,
    imap_host: 'imap.qq.com',
    imap_port: 993,
    imap_use_tls: true
  },
  '163': {
    smtp_host: 'smtp.163.com',
    smtp_port: 465,
    smtp_use_tls: true,
    imap_host: 'imap.163.com',
    imap_port: 993,
    imap_use_tls: true
  },
  gmail: {
    smtp_host: 'smtp.gmail.com',
    smtp_port: 587,
    smtp_use_tls: true,
    imap_host: 'imap.gmail.com',
    imap_port: 993,
    imap_use_tls: true
  },
  outlook: {
    smtp_host: 'smtp.outlook.com',
    smtp_port: 587,
    smtp_use_tls: true,
    imap_host: 'imap.outlook.com',
    imap_port: 993,
    imap_use_tls: true
  }
}

const PROVIDER_KEYS = ['qq', '163', 'gmail', 'outlook', 'custom'] as const

export function providerOptions(): Array<{ value: string; label: string }> {
  return PROVIDER_KEYS.map((value) => ({ value, label: t(`email.provider.${value}`) }))
}

export function providerLabel(provider: string): string {
  return t(`email.provider.${provider}`)
}

export function presetForProvider(provider: string): ProviderPreset | undefined {
  return PROVIDER_PRESETS[provider]
}

/** 主流服务商由预设自动兜底服务器参数与账号，高级区字段无需必填。 */
export function isKnownProvider(provider: string): boolean {
  return provider in PROVIDER_PRESETS
}

/** Collapse 未展开时字段可能缺失；提交前对主流预设做一次兜底，避免 undefined 落库。 */
export function withPresetFallback(values: Record<string, unknown>): Record<string, unknown> {
  const preset = PROVIDER_PRESETS[String(values.provider)]
  if (!preset) return values
  const merged = { ...values }
  if (!merged.smtp_host) merged.smtp_host = preset.smtp_host
  if (!merged.smtp_port) merged.smtp_port = preset.smtp_port
  if (merged.smtp_use_tls === undefined) merged.smtp_use_tls = preset.smtp_use_tls
  if (!merged.imap_host) merged.imap_host = preset.imap_host
  if (!merged.imap_port) merged.imap_port = preset.imap_port
  if (merged.imap_use_tls === undefined) merged.imap_use_tls = preset.imap_use_tls
  if (!merged.smtp_user) merged.smtp_user = merged.email_address
  if (!merged.imap_user) merged.imap_user = merged.email_address
  return merged
}
