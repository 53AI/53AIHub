export type EmailAccountResponse = {
  id: string
  name: string
  email_address: string
  provider: string
  from_name: string
  is_default: boolean
  send_enabled: boolean
  receive_enabled: boolean
  has_auth_code?: boolean
}

export type EmailAccountPayload = {
  name: string
  email_address: string
  provider: string
  from_name: string
  smtp_host: string
  smtp_port: number
  smtp_user: string
  smtp_use_tls: boolean
  imap_host: string
  imap_port: number
  imap_user: string
  imap_use_tls: boolean
  auth_code: string
  is_default: boolean
  send_enabled: boolean
  receive_enabled: boolean
}

export type PendingEmailSend = {
  pending_id: string
  account_id: number
  to: string
  subject: string
  body: string
  status: string
  expires_at: number
}

export type PendingSendDecision = 'confirmed' | 'ignored'

export type EmailContact = {
  id: number
  email: string
  created_at: number
}
