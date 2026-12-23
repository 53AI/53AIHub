package model

// UserEmailAccount 个人邮箱账号（user 维度，不属企业）。
// SMTP/IMAP 授权码共用一套，AES-GCM 加密落库，不回传明文。
type UserEmailAccount struct {
	ID            int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID        int64  `json:"user_id" gorm:"not null;index:idx_user_email_accounts_user,priority:1"`
	Eid           int64  `json:"eid" gorm:"not null;index:idx_user_email_accounts_user,priority:2"`
	Name          string `json:"name" gorm:"size:64;not null"`
	EmailAddress  string `json:"email_address" gorm:"size:255;not null;index:idx_user_email_accounts_user,priority:3"`
	Provider      string `json:"provider" gorm:"size:32;not null;default:'custom'"`
	FromName      string `json:"from_name" gorm:"size:128"`
	SmtpHost      string `json:"-" gorm:"size:255"`
	SmtpPort      int    `json:"-" gorm:"not null;default:465"`
	SmtpUser      string `json:"-" gorm:"size:255"`
	SmtpUseTLS    bool   `json:"-" gorm:"not null;default:true"`
	ImapHost      string `json:"-" gorm:"size:255"`
	ImapPort      int    `json:"-" gorm:"not null;default:993"`
	ImapUser      string `json:"-" gorm:"size:255"`
	ImapUseTLS    bool   `json:"-" gorm:"not null;default:true"`
	AuthCode      string `json:"-" gorm:"size:1024;not null"`
	IsDefault     bool   `json:"is_default" gorm:"not null;default:false"`
	SendEnabled   bool   `json:"send_enabled" gorm:"not null;default:true"`
	ReceiveEnabled bool  `json:"receive_enabled" gorm:"not null;default:true"`
	BaseModel
}

func (UserEmailAccount) TableName() string {
	return "user_email_accounts"
}
