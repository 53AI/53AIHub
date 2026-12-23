package model

const (
	StorageScopeAll       = "all"
	StorageScopePersonal  = "personal"
	StorageScopeLibraries = "libraries"

	StorageModeLimit     = "limit"
	StorageModeUnlimited = "unlimited"

	StorageRuleEnabled  = 1
	StorageRuleDisabled = 0
)

// StorageRule 知识库容量规则。仅 SaaS 生效，本地版保留数据但不参与拦截。
type StorageRule struct {
	ID          int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	Eid         int64  `json:"eid" gorm:"not null;index:idx_storage_rules_eid_scope_status"`
	Name        string `json:"name" gorm:"size:100;not null"`
	Scope       string `json:"scope" gorm:"size:32;not null;index:idx_storage_rules_eid_scope_status"`
	Mode        string `json:"mode" gorm:"size:16;not null"`
	QuotaBytes  int64  `json:"quota_bytes" gorm:"not null;default:0"`
	Status      int    `json:"status" gorm:"not null;default:1;index:idx_storage_rules_eid_scope_status"`
	Priority    int    `json:"priority" gorm:"not null;default:0"`
	CreatorID   int64  `json:"creator_id" gorm:"not null;default:0"`
	UpdaterID   int64  `json:"updater_id" gorm:"not null;default:0"`
	UpdaterName string `json:"updater_name" gorm:"size:100"`
	BaseModel
}

func (StorageRule) TableName() string {
	return "storage_rules"
}

// StorageRuleLibrary 指定库规则与知识库的关联。
type StorageRuleLibrary struct {
	ID        int64 `json:"id" gorm:"primaryKey;autoIncrement"`
	Eid       int64 `json:"eid" gorm:"not null;index"`
	RuleID    int64 `json:"rule_id" gorm:"not null;uniqueIndex:idx_storage_rule_library"`
	LibraryID int64 `json:"library_id" gorm:"not null;uniqueIndex:idx_storage_rule_library;index"`
	BaseModel
}

func (StorageRuleLibrary) TableName() string {
	return "storage_rule_libraries"
}
