package model

const (
	ResearchTaskStatusActive    = "active"
	ResearchTaskStatusPaused    = "paused"
	ResearchTaskStatusCompleted = "completed"
	ResearchTaskStatusDeleted   = "deleted"

	// ResearchTaskStatusArchived 是旧状态，读兼容映射到 paused，写操作不再产出。
	ResearchTaskStatusArchived = "archived"

	ResearchScheduleDaily  = "daily"
	ResearchScheduleWeekly = "weekly"
	ResearchScheduleOnce   = "once"

	// 触发源三选一：定时任务 / 邮件接收 / Webhook 接收；手动立即执行是run级能力，不占字段。
	ResearchTriggerSourceSchedule = "schedule"
	ResearchTriggerSourceEmail    = "email"
	ResearchTriggerSourceWebhook  = "webhook"

	ResearchRunStatusQueued    = "queued"
	ResearchRunStatusRunning   = "running"
	ResearchRunStatusSucceeded = "succeeded"
	ResearchRunStatusPartial   = "partial"
	ResearchRunStatusNoChange  = "no_change"
	ResearchRunStatusFailed    = "failed"
	ResearchRunStatusCancelled = "cancelled"
)

type ResearchTaskRecord struct {
	ID                 int64    `json:"-" gorm:"primaryKey;autoIncrement"`
	TaskID             string   `json:"task_id" gorm:"size:64;not null;uniqueIndex:uk_research_tasks_task_id"`
	Eid                int64    `json:"-" gorm:"not null;index:idx_research_tasks_owner,priority:1;index:idx_research_tasks_due,priority:1"`
	UserID             int64    `json:"-" gorm:"not null;index:idx_research_tasks_owner,priority:2"`
	AgentID            int64    `json:"agent_id" gorm:"not null;index:idx_research_tasks_owner,priority:3"`
	Name               string   `json:"name" gorm:"size:255;not null"`
	Description        LongText `json:"description" gorm:""`
	ResearchScope      LongText `json:"research_scope" gorm:""`
	FocusTopics        LongText `json:"focus_topics" gorm:""`
	Exclusions         LongText `json:"exclusions" gorm:""`
	SkillName          string   `json:"skill_name" gorm:"size:64;not null;default:'continuous-research'"`
	SkillVersion       string   `json:"skill_version" gorm:"size:32;not null;default:''"`
	ScheduleType       string   `json:"schedule_type" gorm:"size:24;not null;index:idx_research_tasks_due,priority:2"`
	ScheduleConfig     LongText `json:"schedule_config" gorm:""`
	TriggerSource      string   `json:"trigger_source" gorm:"size:24;not null;default:'schedule'"`
	TriggerConfig      LongText `json:"trigger_config" gorm:""`
	Timezone           string   `json:"timezone" gorm:"size:64;not null;default:'Asia/Shanghai'"`
	NextRunAt          int64    `json:"next_run_at" gorm:"not null;default:0;index:idx_research_tasks_due,priority:3"`
	TimeWindowConfig   LongText `json:"time_window_config" gorm:""`
	ContextConfig      LongText `json:"context_config" gorm:""`
	OutputConfig       LongText `json:"output_config" gorm:""`
	NotificationConfig LongText `json:"notification_config" gorm:""`
	Status             string   `json:"status" gorm:"size:24;not null;default:'active'"`
	LastRunAt          int64    `json:"last_run_at" gorm:"not null;default:0"`
	LastRunStatus      string   `json:"last_run_status" gorm:"size:24;not null;default:''"`
	BaseModel
}

func (ResearchTaskRecord) TableName() string { return "research_tasks" }

type ResearchRunRecord struct {
	ID             int64    `json:"-" gorm:"primaryKey;autoIncrement"`
	RunID          string   `json:"run_id" gorm:"size:64;not null;uniqueIndex:uk_research_runs_run_id"`
	TaskID         int64    `json:"-" gorm:"not null;uniqueIndex:uk_research_runs_idempotency,priority:1"`
	Eid            int64    `json:"-" gorm:"not null;index:idx_research_runs_owner,priority:1"`
	UserID         int64    `json:"-" gorm:"not null;index:idx_research_runs_owner,priority:2"`
	AgentID        int64    `json:"agent_id" gorm:"not null"`
	IdempotencyKey string   `json:"-" gorm:"size:128;not null;uniqueIndex:uk_research_runs_idempotency,priority:2"`
	TriggerType    string   `json:"trigger_type" gorm:"size:24;not null;default:'scheduled'"`
	ScheduledAt    int64    `json:"scheduled_at" gorm:"not null;default:0"`
	Status         string   `json:"status" gorm:"size:24;not null;index:idx_research_runs_queue,priority:1"`
	Attempt        int      `json:"attempt" gorm:"not null;default:0"`
	StartedAt      int64    `json:"started_at" gorm:"not null;default:0"`
	NextRetryAt    int64    `json:"next_retry_at" gorm:"not null;default:0;index:idx_research_runs_queue,priority:2"`
	CompletedAt    int64    `json:"completed_at" gorm:"not null;default:0"`
	AgentRunID     string   `json:"agent_run_id" gorm:"size:64;not null;default:''"`
	ConversationID int64    `json:"conversation_id" gorm:"not null;default:0"`
	RequestID      string   `json:"request_id" gorm:"size:128;not null;default:''"`
	ReportID       string   `json:"report_id" gorm:"size:64;not null;default:''"`
	ContextHint    LongText `json:"-" gorm:""`
	ContextHash    string   `json:"context_hash" gorm:"size:64;not null;default:''"`
	SkillVersion   string   `json:"skill_version" gorm:"size:32;not null;default:''"`
	DurationMs     int64    `json:"duration_ms" gorm:"not null;default:0"`
	TokenCount     int64    `json:"token_count" gorm:"not null;default:0"`
	ErrorCode      string   `json:"error_code" gorm:"size:64;not null;default:''"`
	ErrorMessage   LongText `json:"error_message" gorm:""`
	BaseModel
}

func (ResearchRunRecord) TableName() string { return "research_runs" }

type ResearchReportRecord struct {
	ID               int64    `json:"-" gorm:"primaryKey;autoIncrement"`
	ReportID         string   `json:"report_id" gorm:"size:64;not null;uniqueIndex:uk_research_reports_report_id"`
	TaskID           int64    `json:"-" gorm:"not null;index:idx_research_reports_task,priority:1"`
	RunID            string   `json:"run_id" gorm:"size:64;not null;uniqueIndex:uk_research_reports_run_id"`
	Eid              int64    `json:"-" gorm:"not null;index:idx_research_reports_task,priority:2"`
	UserID           int64    `json:"-" gorm:"not null"`
	Title            string   `json:"title" gorm:"size:255;not null"`
	ResearchStartAt  int64    `json:"research_start_at" gorm:"not null;default:0"`
	ResearchEndAt    int64    `json:"research_end_at" gorm:"not null;default:0"`
	Timezone         string   `json:"timezone" gorm:"size:64;not null;default:'Asia/Shanghai'"`
	RunStatus        string   `json:"run_status" gorm:"size:24;not null"`
	ExecutiveSummary LongText `json:"executive_summary" gorm:""`
	ReportMarkdown   LongText `json:"report_markdown" gorm:""`
	ResultJSON       LongText `json:"-" gorm:""`
	BaseModel
}

func (ResearchReportRecord) TableName() string { return "research_reports" }

// ResearchPendingActionRecord 从报告跟进节提取的待确认行动建议，7 天未确认自动归档。
type ResearchPendingActionRecord struct {
	ID         int64    `json:"-" gorm:"primaryKey;autoIncrement"`
	ActionID   string   `json:"action_id" gorm:"size:64;not null;uniqueIndex:uk_research_pending_actions_action_id"`
	TaskID     int64    `json:"-" gorm:"not null;index:idx_research_pending_actions_owner,priority:1"`
	RunID      string   `json:"run_id" gorm:"size:64;not null"`
	ReportID   string   `json:"report_id" gorm:"size:64;not null"`
	Eid        int64    `json:"-" gorm:"not null;index:idx_research_pending_actions_owner,priority:2"`
	UserID     int64    `json:"-" gorm:"not null"`
	Category   string   `json:"category" gorm:"size:32;not null"`
	Text       LongText `json:"text" gorm:""`
	Confidence string   `json:"confidence" gorm:"size:16;not null;default:'medium'"`
	Status     string   `json:"status" gorm:"size:24;not null;default:'pending'"`
	ExpiresAt  int64    `json:"expires_at" gorm:"not null;default:0"`
	BaseModel
}

func (ResearchPendingActionRecord) TableName() string { return "research_pending_actions" }

type ResearchEventRecord struct {
	ID                int64    `json:"-" gorm:"primaryKey;autoIncrement"`
	EventID           string   `json:"event_id" gorm:"size:64;not null;uniqueIndex:uk_research_events_event_id"`
	TaskID            int64    `json:"-" gorm:"not null;uniqueIndex:uk_research_events_canonical,priority:1;uniqueIndex:uk_research_events_task_event_key,priority:1;index:idx_research_events_task,priority:1"`
	Eid               int64    `json:"-" gorm:"not null;index:idx_research_events_task,priority:2"`
	CanonicalKey      string   `json:"-" gorm:"size:64;not null;uniqueIndex:uk_research_events_canonical,priority:2"`
	EventKey          string   `json:"event_key" gorm:"size:128;not null;uniqueIndex:uk_research_events_task_event_key,priority:2"`
	UpdateOfEventKey  string   `json:"update_of_event_key" gorm:"size:128;not null;default:''"`
	Title             string   `json:"title" gorm:"size:512;not null"`
	EntityNames       LongText `json:"entity_names" gorm:""`
	EventType         string   `json:"event_type" gorm:"size:64;not null;default:''"`
	EventTime         int64    `json:"event_time" gorm:"not null;default:0"`
	FirstSeenAt       int64    `json:"first_seen_at" gorm:"not null;default:0"`
	LastSeenAt        int64    `json:"last_seen_at" gorm:"not null;default:0"`
	ChangeType        string   `json:"change_type" gorm:"size:24;not null;default:'new'"`
	FactStatus        string   `json:"fact_status" gorm:"size:24;not null;default:'unverified'"`
	Importance        string   `json:"importance" gorm:"size:16;not null;default:'medium'"`
	FactSummary       LongText `json:"fact_summary" gorm:""`
	ImpactAnalysis    LongText `json:"impact_analysis" gorm:""`
	RecommendedAction LongText `json:"recommended_action" gorm:""`
	FollowUpSignals   LongText `json:"follow_up_signals" gorm:""`
	LastReportID      string   `json:"last_report_id" gorm:"size:64;not null;default:''"`
	Status            string   `json:"status" gorm:"size:24;not null;default:'active'"`
	BaseModel
}

func (ResearchEventRecord) TableName() string { return "research_events" }

type ResearchEvidenceRecord struct {
	ID                int64    `json:"-" gorm:"primaryKey;autoIncrement"`
	EvidenceID        string   `json:"evidence_id" gorm:"size:64;not null;uniqueIndex:uk_research_evidence_evidence_id"`
	TaskID            int64    `json:"-" gorm:"not null;index:idx_research_evidence_event,priority:1;uniqueIndex:uk_research_evidence_report_url,priority:1"`
	Eid               int64    `json:"-" gorm:"not null"`
	EventID           string   `json:"event_id" gorm:"size:64;not null;index:idx_research_evidence_event,priority:2;uniqueIndex:uk_research_evidence_report_url,priority:3"`
	ReportID          string   `json:"report_id" gorm:"size:64;not null;uniqueIndex:uk_research_evidence_report_url,priority:2"`
	SourceID          string   `json:"source_id" gorm:"size:32;not null;default:''"`
	URL               string   `json:"url" gorm:"size:2048;not null"`
	NormalizedURLHash string   `json:"-" gorm:"size:64;not null;uniqueIndex:uk_research_evidence_report_url,priority:4"`
	Title             string   `json:"title" gorm:"size:512;not null;default:''"`
	Publisher         string   `json:"publisher" gorm:"size:255;not null;default:''"`
	PublishedAt       int64    `json:"published_at" gorm:"not null;default:0"`
	RetrievedAt       int64    `json:"retrieved_at" gorm:"not null;default:0"`
	SourceType        string   `json:"source_type" gorm:"size:24;not null;default:'other'"`
	EvidenceStatus    string   `json:"evidence_status" gorm:"size:24;not null;default:'unverified'"`
	Excerpt           LongText `json:"excerpt" gorm:""`
	BaseModel
}

func (ResearchEvidenceRecord) TableName() string { return "research_evidence" }


// ResearchInboundMessage 留档命中并成功触发研究任务的入向邮件/Webhook 核心字段，供任务追溯。
type ResearchInboundMessage struct {
	ID          int64    `json:"-" gorm:"primaryKey;autoIncrement"`
	MessageID   string   `json:"message_id" gorm:"size:128;not null;index:idx_research_inbound_messages_task,priority:1"`
	Eid         int64    `json:"-" gorm:"not null"`
	UserID      int64    `json:"-" gorm:"not null"`
	TaskID      string   `json:"task_id" gorm:"size:64;not null;index:idx_research_inbound_messages_task,priority:2"`
	SenderEmail string   `json:"sender_email" gorm:"size:255;not null;default:''"`
	Subject     string   `json:"subject" gorm:"size:512;not null;default:''"`
	Text        LongText `json:"text" gorm:""`
	BaseModel
}

func (ResearchInboundMessage) TableName() string { return "research_inbound_messages" }
