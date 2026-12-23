package service

import (
	"context"
	"errors"

	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrRecordingSelfPersonInvalid   = errors.New("本人身份必须关联当前用户的有效人物实体")
	ErrRecordingSelfPersonProtected = errors.New("请先取消本人身份关联，或以本人实体作为合并目标")
)

// RecordingSelfPerson 表示当前登录账号确认的本人记忆实体（不是人物名称的自动猜测）。
type RecordingSelfPerson struct {
	EntityID int64
	Name     string
}

func GetRecordingSelfPerson(ctx context.Context, eid, userID int64) (RecordingSelfPerson, error) {
	var memory model.UserMemory
	err := model.DB.WithContext(ctx).Where("eid = ? AND user_id = ?", eid, userID).First(&memory).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return RecordingSelfPerson{}, nil
	}
	if err != nil {
		return RecordingSelfPerson{}, err
	}
	if memory.SelfPersonEntityID == 0 {
		return RecordingSelfPerson{}, nil
	}
	var person model.RecordingMemoryEntity
	err = model.DB.WithContext(ctx).
		Where("id = ? AND eid = ? AND owner_id = ? AND entity_type = ? AND is_deleted = ? AND merged_into_id = ?",
			memory.SelfPersonEntityID, eid, userID, "person", false, 0).First(&person).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return RecordingSelfPerson{}, nil
	}
	if err != nil {
		return RecordingSelfPerson{}, err
	}
	return RecordingSelfPerson{EntityID: person.ID, Name: person.CanonicalName}, nil
}

// SetRecordingSelfPerson 为当前账号关联或取消本人身份。只允许其本人私有记忆中的有效人物，
// 不按姓名/别称自动确认；Upsert 只更新身份列，不覆盖偏好、画像和长期记忆。
func SetRecordingSelfPerson(ctx context.Context, eid, userID, entityID int64) error {
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if entityID != 0 {
			var person model.RecordingMemoryEntity
			if err := tx.Where("id = ? AND eid = ? AND owner_id = ? AND entity_type = ? AND is_deleted = ? AND merged_into_id = ?",
				entityID, eid, userID, "person", false, 0).First(&person).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrRecordingSelfPersonInvalid
				}
				return err
			}
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "eid"}, {Name: "user_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"self_person_entity_id"}),
		}).Create(&model.UserMemory{Eid: eid, UserID: userID, SelfPersonEntityID: entityID}).Error
	})
}

func isProtectedSelfPerson(tx *gorm.DB, eid, userID, entityID int64) (bool, error) {
	var count int64
	err := tx.Model(&model.UserMemory{}).
		Where("eid = ? AND user_id = ? AND self_person_entity_id = ?", eid, userID, entityID).
		Count(&count).Error
	return count > 0, err
}
