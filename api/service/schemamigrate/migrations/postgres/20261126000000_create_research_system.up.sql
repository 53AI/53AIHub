-- 2CEO continuous research: task definitions, execution history, reports and evidence.
CREATE TABLE IF NOT EXISTS research_tasks (
  id BIGSERIAL PRIMARY KEY,
  task_id VARCHAR(64) NOT NULL,
  eid BIGINT NOT NULL,
  user_id BIGINT NOT NULL,
  agent_id BIGINT NOT NULL,
  name VARCHAR(255) NOT NULL,
  description TEXT,
  research_scope TEXT,
  focus_topics TEXT,
  exclusions TEXT,
  skill_name VARCHAR(64) NOT NULL DEFAULT 'continuous-research',
  skill_version VARCHAR(32) NOT NULL DEFAULT '',
  schedule_type VARCHAR(24) NOT NULL,
  schedule_config TEXT,
  timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai',
  next_run_at BIGINT NOT NULL DEFAULT 0,
  time_window_config TEXT,
  context_config TEXT,
  output_config TEXT,
  notification_config TEXT,
  status VARCHAR(24) NOT NULL DEFAULT 'active',
  last_run_at BIGINT NOT NULL DEFAULT 0,
  last_run_status VARCHAR(24) NOT NULL DEFAULT '',
  created_time BIGINT NOT NULL DEFAULT 0,
  updated_time BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_tasks_task_id ON research_tasks (task_id);
CREATE INDEX IF NOT EXISTS idx_research_tasks_owner ON research_tasks (eid, user_id, agent_id);
CREATE INDEX IF NOT EXISTS idx_research_tasks_due ON research_tasks (eid, status, next_run_at);

CREATE TABLE IF NOT EXISTS research_runs (
  id BIGSERIAL PRIMARY KEY,
  run_id VARCHAR(64) NOT NULL,
  task_id BIGINT NOT NULL,
  eid BIGINT NOT NULL,
  user_id BIGINT NOT NULL,
  agent_id BIGINT NOT NULL,
  idempotency_key VARCHAR(128) NOT NULL,
  trigger_type VARCHAR(24) NOT NULL DEFAULT 'scheduled',
  scheduled_at BIGINT NOT NULL DEFAULT 0,
  status VARCHAR(24) NOT NULL,
  attempt INT NOT NULL DEFAULT 0,
  started_at BIGINT NOT NULL DEFAULT 0,
  next_retry_at BIGINT NOT NULL DEFAULT 0,
  completed_at BIGINT NOT NULL DEFAULT 0,
  agent_run_id VARCHAR(64) NOT NULL DEFAULT '',
  conversation_id BIGINT NOT NULL DEFAULT 0,
  request_id VARCHAR(128) NOT NULL DEFAULT '',
  report_id VARCHAR(64) NOT NULL DEFAULT '',
  context_hash VARCHAR(64) NOT NULL DEFAULT '',
  skill_version VARCHAR(32) NOT NULL DEFAULT '',
  duration_ms BIGINT NOT NULL DEFAULT 0,
  token_count BIGINT NOT NULL DEFAULT 0,
  error_code VARCHAR(64) NOT NULL DEFAULT '',
  error_message TEXT,
  created_time BIGINT NOT NULL DEFAULT 0,
  updated_time BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_runs_run_id ON research_runs (run_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_runs_idempotency ON research_runs (task_id, idempotency_key);
CREATE INDEX IF NOT EXISTS idx_research_runs_owner ON research_runs (eid, user_id);
CREATE INDEX IF NOT EXISTS idx_research_runs_queue ON research_runs (status, next_retry_at);

CREATE TABLE IF NOT EXISTS research_reports (
  id BIGSERIAL PRIMARY KEY,
  report_id VARCHAR(64) NOT NULL,
  task_id BIGINT NOT NULL,
  run_id VARCHAR(64) NOT NULL,
  eid BIGINT NOT NULL,
  user_id BIGINT NOT NULL,
  title VARCHAR(255) NOT NULL,
  research_start_at BIGINT NOT NULL DEFAULT 0,
  research_end_at BIGINT NOT NULL DEFAULT 0,
  timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai',
  run_status VARCHAR(24) NOT NULL,
  executive_summary TEXT,
  report_markdown TEXT,
  result_json TEXT,
  created_time BIGINT NOT NULL DEFAULT 0,
  updated_time BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_reports_report_id ON research_reports (report_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_reports_run_id ON research_reports (run_id);
CREATE INDEX IF NOT EXISTS idx_research_reports_task ON research_reports (task_id, eid);

CREATE TABLE IF NOT EXISTS research_events (
  id BIGSERIAL PRIMARY KEY,
  event_id VARCHAR(64) NOT NULL,
  task_id BIGINT NOT NULL,
  eid BIGINT NOT NULL,
  canonical_key VARCHAR(64) NOT NULL,
  event_key VARCHAR(128) NOT NULL,
  update_of_event_key VARCHAR(128) NOT NULL DEFAULT '',
  title VARCHAR(512) NOT NULL,
  entity_names TEXT,
  event_type VARCHAR(64) NOT NULL DEFAULT '',
  event_time BIGINT NOT NULL DEFAULT 0,
  first_seen_at BIGINT NOT NULL DEFAULT 0,
  last_seen_at BIGINT NOT NULL DEFAULT 0,
  change_type VARCHAR(24) NOT NULL DEFAULT 'new',
  fact_status VARCHAR(24) NOT NULL DEFAULT 'unverified',
  importance VARCHAR(16) NOT NULL DEFAULT 'medium',
  fact_summary TEXT,
  impact_analysis TEXT,
  recommended_action TEXT,
  follow_up_signals TEXT,
  last_report_id VARCHAR(64) NOT NULL DEFAULT '',
  status VARCHAR(24) NOT NULL DEFAULT 'active',
  created_time BIGINT NOT NULL DEFAULT 0,
  updated_time BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_events_event_id ON research_events (event_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_events_canonical ON research_events (task_id, canonical_key);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_events_task_event_key ON research_events (task_id, event_key);
CREATE INDEX IF NOT EXISTS idx_research_events_task ON research_events (task_id, eid);

CREATE TABLE IF NOT EXISTS research_evidence (
  id BIGSERIAL PRIMARY KEY,
  evidence_id VARCHAR(64) NOT NULL,
  task_id BIGINT NOT NULL,
  eid BIGINT NOT NULL,
  event_id VARCHAR(64) NOT NULL,
  report_id VARCHAR(64) NOT NULL,
  source_id VARCHAR(32) NOT NULL DEFAULT '',
  url VARCHAR(2048) NOT NULL,
  normalized_url_hash VARCHAR(64) NOT NULL,
  title VARCHAR(512) NOT NULL DEFAULT '',
  publisher VARCHAR(255) NOT NULL DEFAULT '',
  published_at BIGINT NOT NULL DEFAULT 0,
  retrieved_at BIGINT NOT NULL DEFAULT 0,
  source_type VARCHAR(24) NOT NULL DEFAULT 'other',
  evidence_status VARCHAR(24) NOT NULL DEFAULT 'unverified',
  excerpt TEXT,
  created_time BIGINT NOT NULL DEFAULT 0,
  updated_time BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_evidence_evidence_id ON research_evidence (evidence_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_research_evidence_report_url ON research_evidence (task_id, report_id, event_id, normalized_url_hash);
CREATE INDEX IF NOT EXISTS idx_research_evidence_event ON research_evidence (task_id, event_id);
