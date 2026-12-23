import type { ResearchTask } from '@/api/modules/research'

export type ResearchTaskFormValues = {
  name: string
  description: string
  research_scope: string
  focus_topics_text: string
  exclusions_text: string
  schedule_type: 'daily' | 'weekly' | 'once'
  schedule_time: string
  schedule_weekday: number
  schedule_at: string
  lookback_hours: number
  timezone?: string
  notify_in_app?: boolean
  notify_email?: boolean
  email_account_id?: string
  email_recipients_text?: string
  webhook_tool_hint_enabled?: boolean
  /** 单选出向工具；提交时包装为 tool_ids 数组。 */
  webhook_tool_hint_tools?: string
  trigger_source?: 'schedule' | 'email' | 'webhook'
  /** email 源：选中的接收账号 Hashids id（兼容旧 binding_key）；webhook 源：选中的 hook_id。 */
  trigger_binding_key?: string
}

export type ResearchTaskDrawerProps = {
  open: boolean
  task?: ResearchTask
  initialDescription?: string
  onClose: () => void
  onSaved: (taskId?: string) => void
}
