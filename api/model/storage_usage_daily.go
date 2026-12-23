package model

const (
	StorageSnapshotSourceScheduled = "scheduled"
	StorageSnapshotSourceManual    = "manual"
	StorageSnapshotSourceBackfill  = "backfill"
)

// StorageUsageDaily 企业级存储用量日快照。
type StorageUsageDaily struct {
	ID           int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	Eid          int64  `json:"eid" gorm:"not null;uniqueIndex:idx_storage_usage_daily_eid_date"`
	StatDate     string `json:"stat_date" gorm:"size:10;not null;uniqueIndex:idx_storage_usage_daily_eid_date"`
	UsedBytes    int64  `json:"used_bytes" gorm:"not null;default:0"`
	LibraryCount int64  `json:"library_count" gorm:"not null;default:0"`
	FileCount    int64  `json:"file_count" gorm:"not null;default:0"`
	SnapshotAt   int64  `json:"snapshot_at" gorm:"not null;default:0"`
	Source       string `json:"source" gorm:"size:16;not null;default:scheduled"`
	BaseModel
}

func (StorageUsageDaily) TableName() string {
	return "storage_usage_daily"
}

// StorageLibraryUsageDaily 知识库级存储用量日快照。
type StorageLibraryUsageDaily struct {
	ID         int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	Eid        int64  `json:"eid" gorm:"not null;uniqueIndex:idx_storage_library_usage_daily"`
	LibraryID  int64  `json:"library_id" gorm:"not null;uniqueIndex:idx_storage_library_usage_daily"`
	StatDate   string `json:"stat_date" gorm:"size:10;not null;uniqueIndex:idx_storage_library_usage_daily"`
	UsedBytes  int64  `json:"used_bytes" gorm:"not null;default:0"`
	FileCount  int64  `json:"file_count" gorm:"not null;default:0"`
	SnapshotAt int64  `json:"snapshot_at" gorm:"not null;default:0"`
	Source     string `json:"source" gorm:"size:16;not null;default:scheduled"`
	BaseModel
}

func (StorageLibraryUsageDaily) TableName() string {
	return "storage_library_usage_daily"
}
