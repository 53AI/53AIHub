package service

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
)

const (
	recordingMemoryAutoRelationMinConfidence = 0.75
	recordingMemoryRelationSourceUniqueIndex = "uniq_recording_memory_entity_relation_source"
)

// filterRecordingAutomaticRelationCandidate 统一实时编译与历史回填的自动语义关系过滤口径：
// 默认要求 confidence 在 [0.75, 1] 区间，且跳过语义过宽的 related_to。
func filterRecordingAutomaticRelationCandidate(candidate map[string]interface{}, includeGeneric bool) (string, string, bool) {
	relationType := strings.TrimSpace(stringValue(candidate["relation_type"]))
	if !isAllowedRecordingMemoryRelationType(relationType) {
		return "", "invalid", false
	}
	confidence := floatValue(candidate["confidence"])
	if confidence < recordingMemoryAutoRelationMinConfidence || confidence > 1 {
		return "", "low_confidence", false
	}
	if relationType == "related_to" && !includeGeneric {
		return "", "generic", false
	}
	return relationType, "", true
}

func persistRecordingAutomaticMemoryRelations(tx *gorm.DB, eid, ownerID, fileID int64, minutes map[string]interface{}, resolved map[string]int64) error {
	_, candidates := validatedRecordingMemoryLinks(minutes, nil, nil)
	if err := tx.Where("eid = ? AND owner_id = ? AND source_type = ? AND source_file_id = ?",
		eid, ownerID, recordingEntityMemorySourceAutomatic, fileID).
		Delete(&model.RecordingMemoryEntityRelation{}).Error; err != nil {
		return err
	}
	if len(minutes) == 0 {
		return nil
	}

	type relationKey struct {
		entityID        int64
		relatedEntityID int64
		relationType    string
	}
	orderedKeys := make([]relationKey, 0, len(candidates))
	segmentsByKey := make(map[relationKey][]string, len(candidates))
	for _, candidate := range candidates {
		relationType, _, ok := filterRecordingAutomaticRelationCandidate(candidate, false)
		if !ok {
			continue
		}
		fromTemp := firstNonEmptyString(stringValue(candidate["from_entity_temp_id"]), stringValue(candidate["from_temp_id"]))
		toTemp := firstNonEmptyString(stringValue(candidate["to_entity_temp_id"]), stringValue(candidate["to_temp_id"]))
		fromID, toID := resolved[fromTemp], resolved[toTemp]
		if fromID == 0 || toID == 0 || fromID == toID {
			continue
		}
		// 自动语义关系保留 LLM 的 from → to 方向；只有手动 `related`
		// 才是无方向的双向关联，并在关联同步处按 ID 规范化。
		key := relationKey{entityID: fromID, relatedEntityID: toID, relationType: relationType}
		if _, exists := segmentsByKey[key]; !exists {
			orderedKeys = append(orderedKeys, key)
		}
		segmentsByKey[key] = mergeRecordingMemorySourceIDs(
			segmentsByKey[key],
			memorySourceSegmentIDs(candidate["source_segment_ids"]),
		)
	}

	for _, key := range orderedKeys {
		segments, err := json.Marshal(segmentsByKey[key])
		if err != nil {
			return err
		}
		relation := model.RecordingMemoryEntityRelation{
			Eid: eid, OwnerID: ownerID, EntityID: key.entityID, RelatedEntityID: key.relatedEntityID,
			RelationType: key.relationType, SourceType: recordingEntityMemorySourceAutomatic,
			SourceFileID: fileID, SourceSegmentIDs: model.LongText(string(segments)),
		}
		if err := tx.Create(&relation).Error; err != nil {
			return err
		}
	}
	return nil
}

// listSemanticRelations 返回当前实体参与的会议自动语义关系（只读），
// 按「目标实体 + 方向 + 关系类型」聚合去重，保留最新来源会议及其证据段，并过滤已融合/已删除目标。
func (s *RecordingMemoryEntityService) listSemanticRelations(ctx context.Context, ownerID, entityID int64) ([]RecordingMemorySemanticRelationView, error) {
	db := model.DB.WithContext(ctx)
	var rows []model.RecordingMemoryEntityRelation
	if err := db.Where("eid = ? AND owner_id = ? AND source_type = ? AND source_file_id > ? AND (entity_id = ? OR related_entity_id = ?)",
		s.eid, ownerID, recordingEntityMemorySourceAutomatic, 0, entityID, entityID).
		Order("updated_time DESC, source_file_id DESC, id DESC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []RecordingMemorySemanticRelationView{}, nil
	}

	type groupKey struct {
		targetID     int64
		direction    string
		relationType string
	}
	type aggregated struct {
		key             groupKey
		latestUpdatedAt int64
		latestFileID    int64
		latestRowID     int64
		latestSegments  []string
		meetingFileIDs  map[int64]struct{}
	}

	groups := make(map[groupKey]*aggregated, len(rows))
	targetIDSet := make(map[int64]struct{}, len(rows))
	for _, row := range rows {
		relationType := strings.TrimSpace(row.RelationType)
		if !isAllowedRecordingMemoryRelationType(relationType) || relationType == "related_to" {
			continue
		}
		outgoing := row.EntityID == entityID
		targetID := row.RelatedEntityID
		direction := "outgoing"
		if !outgoing {
			targetID = row.EntityID
			direction = "incoming"
		}
		if targetID <= 0 || targetID == entityID {
			continue
		}
		key := groupKey{targetID: targetID, direction: direction, relationType: relationType}
		segments := decodeStringSlice(row.SourceSegmentIDs)
		agg := groups[key]
		if agg == nil {
			agg = &aggregated{
				key:             key,
				latestUpdatedAt: row.UpdatedTime,
				latestFileID:    row.SourceFileID,
				latestRowID:     row.ID,
				latestSegments:  append([]string(nil), segments...),
				meetingFileIDs:  map[int64]struct{}{row.SourceFileID: {}},
			}
			groups[key] = agg
			targetIDSet[targetID] = struct{}{}
			continue
		}
		agg.meetingFileIDs[row.SourceFileID] = struct{}{}
		if row.SourceFileID == agg.latestFileID {
			agg.latestSegments = mergeRecordingMemorySourceIDs(agg.latestSegments, segments)
		} else if row.UpdatedTime > agg.latestUpdatedAt ||
			(row.UpdatedTime == agg.latestUpdatedAt && (row.SourceFileID > agg.latestFileID ||
				(row.SourceFileID == agg.latestFileID && row.ID > agg.latestRowID))) {
			agg.latestUpdatedAt = row.UpdatedTime
			agg.latestFileID = row.SourceFileID
			agg.latestRowID = row.ID
			agg.latestSegments = append([]string(nil), segments...)
		}
	}
	if len(groups) == 0 {
		return []RecordingMemorySemanticRelationView{}, nil
	}

	targetIDs := make([]int64, 0, len(targetIDSet))
	for id := range targetIDSet {
		targetIDs = append(targetIDs, id)
	}
	var entities []model.RecordingMemoryEntity
	if err := db.Where("eid = ? AND owner_id = ? AND id IN ? AND merged_into_id = ? AND is_deleted = ?",
		s.eid, ownerID, targetIDs, 0, false).Find(&entities).Error; err != nil {
		return nil, err
	}
	entityMap := make(map[int64]model.RecordingMemoryEntity, len(entities))
	for _, entity := range entities {
		entityMap[entity.ID] = entity
	}

	fileIDSet := make(map[int64]struct{}, len(groups))
	for _, agg := range groups {
		if _, ok := entityMap[agg.key.targetID]; !ok {
			continue
		}
		if agg.latestFileID > 0 {
			fileIDSet[agg.latestFileID] = struct{}{}
		}
	}
	fileIDs := make([]int64, 0, len(fileIDSet))
	for id := range fileIDSet {
		fileIDs = append(fileIDs, id)
	}
	fileNames := recordingMemorySourceFileNames(ctx, s.eid, ownerID, fileIDs)

	type sortableView struct {
		updatedAt int64
		fileID    int64
		view      RecordingMemorySemanticRelationView
	}
	sortable := make([]sortableView, 0, len(groups))
	for _, agg := range groups {
		target, ok := entityMap[agg.key.targetID]
		if !ok {
			continue
		}
		typeLabel := target.EntityType
		if schema, ok := model.RecordingMemoryEntitySchemas[target.EntityType]; ok {
			typeLabel = schema.Label
		}
		segments := agg.latestSegments
		if segments == nil {
			segments = []string{}
		}
		sortable = append(sortable, sortableView{
			updatedAt: agg.latestUpdatedAt,
			fileID:    agg.latestFileID,
			view: RecordingMemorySemanticRelationView{
				RelatedEntityID:    target.ID,
				RelatedName:        target.CanonicalName,
				RelatedType:        target.EntityType,
				RelatedTypeLabel:   typeLabel,
				RelatedSummary:     string(target.Summary),
				RelationType:       agg.key.relationType,
				Direction:          agg.key.direction,
				RelationLabel:      recordingMemorySemanticRelationLabel(agg.key.relationType, agg.key.direction == "outgoing"),
				SourceFileID:       agg.latestFileID,
				SourceFile:         fileNames[agg.latestFileID],
				SourceSegmentIDs:   segments,
				SourceMeetingCount: len(agg.meetingFileIDs),
			},
		})
	}
	sort.Slice(sortable, func(i, j int) bool {
		if sortable[i].updatedAt != sortable[j].updatedAt {
			return sortable[i].updatedAt > sortable[j].updatedAt
		}
		if sortable[i].fileID != sortable[j].fileID {
			return sortable[i].fileID > sortable[j].fileID
		}
		if sortable[i].view.RelationType != sortable[j].view.RelationType {
			return sortable[i].view.RelationType < sortable[j].view.RelationType
		}
		if sortable[i].view.Direction != sortable[j].view.Direction {
			return sortable[i].view.Direction < sortable[j].view.Direction
		}
		return sortable[i].view.RelatedName < sortable[j].view.RelatedName
	})

	result := make([]RecordingMemorySemanticRelationView, len(sortable))
	for i, item := range sortable {
		result[i] = item.view
	}
	return result, nil
}

// recordingMemorySemanticRelationLabel 按当前实体视角生成现行 9 种语义关系的中文标签。
func recordingMemorySemanticRelationLabel(relationType string, outgoing bool) string {
	switch strings.TrimSpace(relationType) {
	case "decided_by":
		if outgoing {
			return "决策人"
		}
		return "作出决策"
	case "committed_by":
		if outgoing {
			return "承诺人"
		}
		return "作出承诺"
	case "raised_by":
		if outgoing {
			return "提出人"
		}
		return "提出风险"
	case "responsible_for":
		if outgoing {
			return "负责"
		}
		return "负责人"
	case "owns":
		if outgoing {
			return "拥有"
		}
		return "归属方"
	case "depends_on":
		if outgoing {
			return "依赖"
		}
		return "被依赖"
	case "blocks":
		if outgoing {
			return "阻碍"
		}
		return "受阻于"
	case "reports_to":
		if outgoing {
			return "汇报给"
		}
		return "下属"
	default:
		return "相关"
	}
}
