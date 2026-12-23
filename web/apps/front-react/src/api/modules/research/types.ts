export type ResearchScheduleType = 'daily' | 'weekly' | 'once'

export type ResearchTaskStatus = 'active' | 'paused' | 'completed' | 'deleted'

export type ResearchRunStatus =
  | 'queued'
  | 'running'
  | 'succeeded'
  | 'success'
  | 'partial'
  | 'no_change'
  | 'failed'
  | 'cancelled'

export type ResearchScheduleConfig = {
  time?: string
  weekday?: number
  at?: string
}

export type ResearchTask = {
  task_id: string
  agent_id: number
  name: string
  description: string
  research_scope: string
  focus_topics: string[]
  exclusions: string[]
  skill_name: string
  skill_version: string
  schedule_type: ResearchScheduleType
  schedule_config: ResearchScheduleConfig
  timezone: string
  next_run_at: number
  time_window_config: { lookback_hours?: number }
  context_config: Record<string, unknown>
  output_config: Record<string, unknown>
  notification_config: Record<string, unknown>
  trigger_source?: 'schedule' | 'email' | 'webhook'
  trigger_config?: Record<string, unknown>
  trigger_binding_label?: string
  status: ResearchTaskStatus
  last_run_at: number
  last_run_status: ResearchRunStatus | ''
  created_time: number
  updated_time: number
}

export type ResearchRun = {
  run_id: string
  agent_id: number
  trigger_type: 'scheduled' | 'manual' | 'email' | 'webhook'
  scheduled_at: number
  status: ResearchRunStatus
  attempt: number
  started_at: number
  next_retry_at: number
  completed_at: number
  agent_run_id: string
  conversation_id: number
  request_id: string
  report_id: string
  context_hash: string
  skill_version: string
  duration_ms: number
  token_count: number
  error_code: string
  error_message: string
  created_time: number
  updated_time: number
}

export type ResearchReport = {
  report_id: string
  run_id: string
  title: string
  research_start_at: number
  research_end_at: number
  timezone: string
  run_status: ResearchRunStatus
  executive_summary: string
  report_markdown: string
  created_time: number
  updated_time: number
}

export type ResearchEvent = {
  event_key: string
  title: string
  entity_names: string[]
  event_type: string
  event_time: string | null
  change_type: string
  update_of_event_key: string | null
  fact_status: string
  importance: string
  fact_summary: string
  impact_analysis: string
  recommended_action: string
  follow_up_signals: string[]
  source_ids: string[]
}

export type ResearchEvidence = {
  evidence_id: string
  event_id: string
  report_id: string
  source_id: string
  url: string
  title: string
  publisher: string
  published_at: number
  retrieved_at: number
  source_type: string
  evidence_status: string
  excerpt: string
}

export type ResearchEmailDelivery = {
  delivery_id: string
  report_id: string
  recipient: string
  status: 'sent' | 'failed' | 'skipped'
  reason: string
  sent_at: number
}

export type ResearchReportDetail = {
  conversation_id: string
  report: ResearchReport
  events: ResearchEvent[]
  evidence: ResearchEvidence[]
  notification_recommendation: {
    notify: boolean
    reason: string
  }
  search_summary: {
    queries: string[]
    sources_checked: number
    limitations: string[]
  }
  email_deliveries?: ResearchEmailDelivery[]
  trigger_type?: 'scheduled' | 'manual' | 'email' | 'webhook'
  trigger_hint?: string
}

export type ResearchTaskListResponse = {
  count: number
  items: ResearchTask[]
}

export type ResearchRunListResponse = {
  count: number
  items: ResearchRun[]
}

export type ResearchTaskPayload = {
  name: string
  description: string
  research_scope: string
  focus_topics: string[]
  exclusions: string[]
  schedule_type: ResearchScheduleType
  schedule_config: ResearchScheduleConfig
  timezone: string
  time_window_config: { lookback_hours: number }
  context_config: Record<string, unknown>
  output_config: Record<string, unknown>
  notification_config: Record<string, unknown>
  trigger_source?: 'schedule' | 'email' | 'webhook'
  trigger_config?: Record<string, unknown>
}

export type ResearchTaskListParams = {
  offset?: number
  limit?: number
  agent_id?: number
  status?: ResearchTaskStatus
}

export type ResearchPendingAction = {
  action_id: string
  task_id: number
  run_id: string
  report_id: string
  category: 'deep_dive' | 'verify' | 'observe' | string
  text: string
  confidence: string
  status: string
  expires_at: number
  created_time: number
}

export type InboundWebhook = {
  hook_id: string
  name: string
  hook_key: string
  token: string
  bound_task_id: string
  endpoint: string
  payload_example: string
}

export type OutboundToolMethod = 'POST' | 'PUT'

export type RequestScriptLang = 'python' | 'nodejs' | 'bash'

export type OutboundTool = {
  tool_id: string
  name: string
  method: OutboundToolMethod
  url: string
  timeout_sec: number
  description: string
  param_schema: string
  example_args: string
  script_lang?: string
  last_test_status: string
}

export type OutboundToolPayload = Omit<OutboundTool, 'tool_id' | 'last_test_status'> & {
  script?: string
  secrets?: Record<string, string>
}

export type OutboundToolTestResult = {
  ok: boolean
  status?: string
  error?: string
}
