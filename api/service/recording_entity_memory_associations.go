package service

import (
	"context"
	"sort"

	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
)

// syncRecordingMemoryAssociatedEntities 仅替换当前实体的普通记忆关联，按双端 ID 规范化、双向可见。
// 与 belongs_to（人物所属企业）独立，添加关联不产生人工事实。
func syncRecordingMemoryAssociatedEntities(tx *gorm.DB, eid, ownerID, entityID int64, ids []int64) error {
	want := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if want[id] {
			continue
		}
		if err := ensureRelatedEntity(tx, eid, ownerID, entityID, id); err != nil {
			return err
		}
		want[id] = true
	}
	var current []model.RecordingMemoryEntityRelation
	if err := tx.Where("eid = ? AND owner_id = ? AND relation_type = ? AND source_type = ? AND source_file_id = ? AND (entity_id = ? OR related_entity_id = ?)",
		eid, ownerID, "related", recordingEntityMemorySourceManual, 0, entityID, entityID).Find(&current).Error; err != nil {
		return err
	}
	present := make(map[int64]bool, len(want))
	for _, relation := range current {
		other := relation.EntityID
		if other == entityID {
			other = relation.RelatedEntityID
		}
		if want[other] {
			present[other] = true
			continue
		}
		if err := tx.Delete(&relation).Error; err != nil {
			return err
		}
	}
	for id := range want {
		if present[id] {
			continue
		}
		first, second := entityID, id
		if first > second {
			first, second = second, first
		}
		relation := model.RecordingMemoryEntityRelation{
			Eid: eid, OwnerID: ownerID, EntityID: first, RelatedEntityID: second, RelationType: "related", SourceType: "manual",
		}
		if err := tx.Where("eid = ? AND owner_id = ? AND entity_id = ? AND related_entity_id = ? AND relation_type = ? AND source_type = ? AND source_file_id = ?",
			eid, ownerID, first, second, "related", "manual", 0).FirstOrCreate(&relation).Error; err != nil {
			return err
		}
	}
	// 保存时顺便把属于当前关联集合的旧版占位事实归位；已解除的旧关联也要软删，
	// 否则下一次 GET 会从兼容视图把已移除的关联重新带回来。
	var legacy []model.RecordingMemoryFact
	if err := tx.Where("eid = ? AND owner_id = ? AND fact_kind = ? AND source_type = ? AND file_id = ? AND content = ? AND related_entity_id > ? AND is_deleted = ? AND (entity_id = ? OR related_entity_id = ?)",
		eid, ownerID, recordingEntityMemoryFactCorrection, recordingEntityMemorySourceManual, 0, "", 0, false, entityID, entityID).Find(&legacy).Error; err != nil {
		return err
	}
	owners := map[int64]bool{}
	for _, fact := range legacy {
		if err := tx.Model(&fact).Update("is_deleted", true).Error; err != nil {
			return err
		}
		owners[fact.EntityID] = true
	}
	for owner := range owners {
		if err := refreshRecordingMemoryEntityStats(tx, eid, ownerID, owner); err != nil {
			return err
		}
	}
	return nil
}

// listAssociatedMemories 返回独立关联与旧版本关联占位事实的兼容视图。
// 旧版记录只读展示，迁移工具完成归位后会自然从回退查询中消失。
func (s *RecordingMemoryEntityService) listAssociatedMemories(ctx context.Context, ownerID, entityID int64) ([]RecordingMemoryAssociatedView, error) {
	db := model.DB.WithContext(ctx)
	var relations []model.RecordingMemoryEntityRelation
	if err := db.Where("eid = ? AND owner_id = ? AND relation_type = ? AND source_type = ? AND source_file_id = ? AND (entity_id = ? OR related_entity_id = ?)",
		s.eid, ownerID, "related", recordingEntityMemorySourceManual, 0, entityID, entityID).Find(&relations).Error; err != nil {
		return nil, err
	}
	type link struct{ targetID, relationID int64 }
	links := make(map[int64]link)
	for _, relation := range relations {
		other := relation.EntityID
		if other == entityID {
			other = relation.RelatedEntityID
		}
		if other == entityID {
			continue
		}
		links[other] = link{other, relation.ID}
	}
	var legacy []model.RecordingMemoryFact
	if err := db.Where("eid = ? AND owner_id = ? AND fact_kind = ? AND source_type = ? AND file_id = ? AND content = ? AND related_entity_id > ? AND is_deleted = ? AND (entity_id = ? OR related_entity_id = ?)",
		s.eid, ownerID, recordingEntityMemoryFactCorrection, recordingEntityMemorySourceManual, 0, "", 0, false, entityID, entityID).
		Find(&legacy).Error; err != nil {
		return nil, err
	}
	for _, fact := range legacy {
		other := fact.EntityID
		if other == entityID {
			other = fact.RelatedEntityID
		}
		if other == entityID {
			continue // 融合后遗留的自关联占位事实不应回显为关联记忆。
		}
		if _, exists := links[other]; !exists {
			links[other] = link{targetID: other}
		}
	}
	if len(links) == 0 {
		return []RecordingMemoryAssociatedView{}, nil
	}
	ids := make([]int64, 0, len(links))
	for id := range links {
		ids = append(ids, id)
	}
	var entities []model.RecordingMemoryEntity
	if err := db.Where("eid = ? AND owner_id = ? AND id IN ? AND merged_into_id = ? AND is_deleted = ?", s.eid, ownerID, ids, 0, false).Find(&entities).Error; err != nil {
		return nil, err
	}
	result := make([]RecordingMemoryAssociatedView, 0, len(entities))
	for _, entity := range entities {
		label := entity.EntityType
		if schema, ok := model.RecordingMemoryEntitySchemas[entity.EntityType]; ok {
			label = schema.Label
		}
		result = append(result, RecordingMemoryAssociatedView{
			ID: entity.ID, RelationID: links[entity.ID].relationID,
			Type: entity.EntityType, TypeLabel: label, Title: entity.CanonicalName, Summary: string(entity.Summary),
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Type != result[j].Type {
			return result[i].Type < result[j].Type
		}
		return result[i].Title < result[j].Title
	})
	return result, nil
}
