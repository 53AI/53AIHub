-- 2CEO continuous research: task definitions, execution history, reports and evidence.
CREATE TABLE IF NOT EXISTS research_tasks (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id TEXT NOT NULL,
  eid INTEGER NOT NULL,
  user_id INTEGER NOT NULL,
  agent_id INTEGER NOT NULL,
  name TEXT NOT NULL,
  description TEXT,
  research_scope TEXT,
  focus_topics TEXT,
  exclusions TEXT,
  skill_name TEXT NOT NULL DEFAULT 'continuous-research',
  skill_version TEXT NOT NULL DEFAULT '',
  schedule_type TEXT NOT NULL,
  schedule_config TEXT,
  timezone TEXT NOT NULL DEFAULT 'Asia/Shanghai',
  next_run_at INTEGER NOT NULL DEFAULT 0,
  time_window_config TEXT,
  context_config TEXT,
  output_config TEXT,
  notification_config TEXT,
  status TEXT NOT NULL DEFAULT 'active',
  last_run_at INTEGER NOT NULL DEFAULT 0,
  last_run_status TEXT NOT NULL DEFAULT '',
  created_time INTEGER NOT NULL DEFAULT 0,
  updated_time INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_tasks_task_id ON research_tasks (task_id);
CREATE INDEX IF NOT EXISTS idx_research_tasks_owner ON research_tasks (eid, user_id, agent_id);
CREATE INDEX IF NOT EXISTS idx_research_tasks_due ON research_tasks (eid, status, next_run_at);

CREATE TABLE IF NOT EXISTS research_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  run_id TEXT NOT NULL,
  task_id INTEGER NOT NULL,
  eid INTEGER NOT NULL,
  user_id INTEGER NOT NULL,
  agent_id INTEGER NOT NULL,
  idempotency_key TEXT NOT NULL,
  trigger_type TEXT NOT NULL DEFAULT 'scheduled',
  scheduled_at INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL,
  attempt INTEGER NOT NULL DEFAULT 0,
  started_at INTEGER NOT NULL DEFAULT 0,
  next_retry_at INTEGER NOT NULL DEFAULT 0,
  completed_at INTEGER NOT NULL DEFAULT 0,
  agent_run_id TEXT NOT NULL DEFAULT '',
  conversation_id INTEGER NOT NULL DEFAULT 0,
  request_id TEXT NOT NULL DEFAULT '',
  report_id TEXT NOT NULL DEFAULT '',
  context_hash TEXT NOT NULL DEFAULT '',
  skill_version TEXT NOT NULL DEFAULT '',
  duration_ms INTEGER NOT NULL DEFAULT 0,
  token_count INTEGER NOT NULL DEFAULT 0,
  error_code TEXT NOT NULL DEFAULT '',
  error_message TEXT,
  created_time INTEGER NOT NULL DEFAULT 0,
  updated_time INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_runs_run_id ON research_runs (run_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_runs_idempotency ON research_runs (task_id, idempotency_key);
CREATE INDEX IF NOT EXISTS idx_research_runs_owner ON research_runs (eid, user_id);
CREATE INDEX IF NOT EXISTS idx_research_runs_queue ON research_runs (status, next_retry_at);

CREATE TABLE IF NOT EXISTS research_reports (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  report_id TEXT NOT NULL,
  task_id INTEGER NOT NULL,
  run_id TEXT NOT NULL,
  eid INTEGER NOT NULL,
  user_id INTEGER NOT NULL,
  title TEXT NOT NULL,
  research_start_at INTEGER NOT NULL DEFAULT 0,
  research_end_at INTEGER NOT NULL DEFAULT 0,
  timezone TEXT NOT NULL DEFAULT 'Asia/Shanghai',
  run_status TEXT NOT NULL,
  executive_summary TEXT,
  report_markdown TEXT,
  result_json TEXT,
  created_time INTEGER NOT NULL DEFAULT 0,
  updated_time INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_reports_report_id ON research_reports (report_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_reports_run_id ON research_reports (run_id);
CREATE INDEX IF NOT EXISTS idx_research_reports_task ON research_reports (task_id, eid);

CREATE TABLE IF NOT EXISTS research_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  event_id TEXT NOT NULL,
  task_id INTEGER NOT NULL,
  eid INTEGER NOT NULL,
  canonical_key TEXT NOT NULL,
  event_key TEXT NOT NULL,
  update_of_event_key TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  entity_names TEXT,
  event_type TEXT NOT NULL DEFAULT '',
  event_time INTEGER NOT NULL DEFAULT 0,
  first_seen_at INTEGER NOT NULL DEFAULT 0,
  last_seen_at INTEGER NOT NULL DEFAULT 0,
  change_type TEXT NOT NULL DEFAULT 'new',
  fact_status TEXT NOT NULL DEFAULT 'unverified',
  importance TEXT NOT NULL DEFAULT 'medium',
  fact_summary TEXT,
  impact_analysis TEXT,
  recommended_action TEXT,
  follow_up_signals TEXT,
  last_report_id TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'active',
  created_time INTEGER NOT NULL DEFAULT 0,
  updated_time INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_events_event_id ON research_events (event_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_events_canonical ON research_events (task_id, canonical_key);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_events_task_event_key ON research_events (task_id, event_key);
CREATE INDEX IF NOT EXISTS idx_research_events_task ON research_events (task_id, eid);

CREATE TABLE IF NOT EXISTS research_evidence (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  evidence_id TEXT NOT NULL,
  task_id INTEGER NOT NULL,
  eid INTEGER NOT NULL,
  event_id TEXT NOT NULL,
  report_id TEXT NOT NULL,
  source_id TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL,
  normalized_url_hash TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  publisher TEXT NOT NULL DEFAULT '',
  published_at INTEGER NOT NULL DEFAULT 0,
  retrieved_at INTEGER NOT NULL DEFAULT 0,
  source_type TEXT NOT NULL DEFAULT 'other',
  evidence_status TEXT NOT NULL DEFAULT 'unverified',
  excerpt TEXT,
  created_time INTEGER NOT NULL DEFAULT 0,
  updated_time INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_evidence_evidence_id ON research_evidence (evidence_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_evidence_report_url ON research_evidence (task_id, report_id, event_id, normalized_url_hash);
CREATE INDEX IF NOT EXISTS idx_research_evidence_event ON research_evidence (task_id, event_id);
