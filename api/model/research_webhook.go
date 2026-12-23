package model

// ResearchInboundWebhook 1:1 入向 Webhook：每个 Hook 只能绑定一个研究任务。
type ResearchInboundWebhook struct {
	ID             int64    `json:"-" gorm:"primaryKey;autoIncrement"`
	HookID         string   `json:"hook_id" gorm:"size:64;not null;uniqueIndex:uk_research_inbound_webhooks_hook_id"`
	Eid            int64    `json:"-" gorm:"not null;index:idx_research_inbound_webhooks_owner,priority:1"`
	UserID         int64    `json:"-" gorm:"not null;index:idx_research_inbound_webhooks_owner,priority:2"`
	Name           string   `json:"name" gorm:"size:128;not null"`
	HookKey        string   `json:"hook_key" gorm:"size:64;not null;uniqueIndex:uk_research_inbound_webhooks_hook_key"`
	Token          string   `json:"token" gorm:"size:128;not null"`
	BoundTaskID    string   `json:"bound_task_id" gorm:"size:64;not null;default:'';uniqueIndex:uk_research_inbound_webhooks_task"`
	PayloadExample LongText `json:"payload_example" gorm:""`
	BaseModel
}

func (ResearchInboundWebhook) TableName() string { return "research_inbound_webhooks" }

// ResearchOutboundTool 出向 Webhook 工具：配置参数 Schema 与示例，由研究智能体按需调用。
type ResearchOutboundTool struct {
	ID             int64    `json:"-" gorm:"primaryKey;autoIncrement"`
	ToolID         string   `json:"tool_id" gorm:"size:64;not null;uniqueIndex:uk_research_outbound_tools_tool_id"`
	Eid            int64    `json:"-" gorm:"not null;index:idx_research_outbound_tools_owner,priority:1"`
	UserID         int64    `json:"-" gorm:"not null;index:idx_research_outbound_tools_owner,priority:2"`
	Name           string   `json:"name" gorm:"size:128;not null"`
	Method         string   `json:"method" gorm:"size:16;not null;default:'POST'"`
	URL            string   `json:"url" gorm:"size:2048;not null"`
	TimeoutSec     int      `json:"timeout_sec" gorm:"not null;default:12"`
	Description    string   `json:"description" gorm:"size:2048;not null;default:''"`
	ParamSchema    LongText `json:"param_schema" gorm:""`
	ExampleArgs    LongText `json:"example_args" gorm:""`
	Script         LongText `json:"-" gorm:""`
	ScriptLang     string   `json:"script_lang" gorm:"size:16;not null;default:''"`
	Secrets        LongText `json:"-" gorm:""`
	LastTestStatus string   `json:"last_test_status" gorm:"size:512;not null;default:''"`
	BaseModel
}

func (ResearchOutboundTool) TableName() string { return "research_outbound_tools" }
