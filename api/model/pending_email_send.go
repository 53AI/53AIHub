package model

import "strings"

// PendingEmailSend 对外陌生收件人发信二次确认记录，7 天未处理自动归档。
type PendingEmailSend struct {
	ID        int64    `json:"-" gorm:"primaryKey;autoIncrement"`
	PendingID string   `json:"pending_id" gorm:"size:64;not null;uniqueIndex:uk_pending_email_sends_id"`
	UserID    int64    `json:"-" gorm:"not null;index:idx_pending_email_sends_owner,priority:1"`
	AccountID int64    `json:"account_id" gorm:"not null"`
	To        string   `json:"to" gorm:"size:255;not null"`
	Subject   string   `json:"subject" gorm:"size:512"`
	Body      LongText `json:"body"`
	Status    string   `json:"status" gorm:"size:16;not null;default:'pending';index:idx_pending_email_sends_owner,priority:2"`
	ExpiresAt int64    `json:"expires_at" gorm:"not null;default:0"`
	BaseModel
}

func (PendingEmailSend) TableName() string { return "pending_email_sends" }

// UserEmailContact 用户已确认过的收件人（大小写不敏感，按 user 隔离）。
type UserEmailContact struct {
	ID        int64  `json:"-" gorm:"primaryKey;autoIncrement"`
	UserID    int64  `json:"-" gorm:"not null;uniqueIndex:uk_user_email_contacts,priority:1"`
	Email     string `json:"email" gorm:"size:191;not null;uniqueIndex:uk_user_email_contacts,priority:2"`
	CreatedAt int64  `json:"created_at" gorm:"not null;default:0"`
}

func (UserEmailContact) TableName() string { return "user_email_contacts" }

// ResearchEmailDelivery 定时任务结果邮件的投递记录，供报告详情展示状态与失败原因。
type ResearchEmailDelivery struct {
	ID         int64    `json:"-" gorm:"primaryKey;autoIncrement"`
	DeliveryID string   `json:"delivery_id" gorm:"size:64;not null;uniqueIndex:uk_research_email_deliveries_id"`
	ReportID   string   `json:"report_id" gorm:"size:64;not null;index:idx_research_email_deliveries_report,priority:1"`
	TaskID     int64    `json:"-" gorm:"not null"`
	Eid        int64    `json:"-" gorm:"not null"`
	UserID     int64    `json:"-" gorm:"not null"`
	Recipient  string   `json:"recipient" gorm:"size:255;not null"`
	Status     string   `json:"status" gorm:"size:16;not null"` // sent / failed / skipped
	Reason     LongText `json:"reason"`
	SentAt     int64    `json:"sent_at" gorm:"not null;default:0"`
	BaseModel
}

func (ResearchEmailDelivery) TableName() string { return "research_email_deliveries" }

func NormalizeEmailAddress(addr string) string { return strings.ToLower(strings.TrimSpace(addr)) }
