package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RecordingRelationBackfillOptions 控制保守、仅追加的历史会议语义关系回填。
// 仅复用已保存纪要中的 memory_relations，不调用 LLM，不重写事实或身份绑定。
type RecordingRelationBackfillOptions struct {
	EID            int64
	OwnerID        int64
	FileID         int64
	AfterFileID    int64
	Limit          int
	Apply          bool
	IncludeGeneric bool
}

type RecordingRelationBackfillReport struct {
	Files                int   `json:"files"`
	LastFileID           int64 `json:"last_file_id"`
	SourceCandidates     int   `json:"source_candidates"`
	ValidCandidates      int   `json:"valid_candidates"`
	SkippedInvalid       int   `json:"skipped_invalid"`
	SkippedGeneric       int   `json:"skipped_generic"`
	SkippedLowConfidence int   `json:"skipped_low_confidence"`
	SkippedUnmapped      int   `json:"skipped_unmapped"`
	AlreadyExists        int   `json:"already_exists"`
	WouldCreate          int   `json:"would_create"`
	Created              int   `json:"created"`
	MissingSummary       int   `json:"missing_summary"`
}

// BackfillRecordingMemoryRelations 复用既有会议纪要里经校验的 memory_relations，
// 仅追加写入独立关系表；默认只读预览，执行写入前会校验 7 列唯一索引是否已就位。
func BackfillRecordingMemoryRelations(ctx context.Context, opts RecordingRelationBackfillOptions) (RecordingRelationBackfillReport, error) {
	var report RecordingRelationBackfillReport
	if opts.EID <= 0 || opts.OwnerID <= 0 || opts.FileID < 0 || opts.AfterFileID < 0 {
		return report, fmt.Errorf("invalid scope: eid and owner_id must be positive")
	}
	if opts.FileID > 0 && opts.AfterFileID > 0 {
		return report, errors.New("file_id and after_file_id are mutually exclusive")
	}
	if opts.Limit <= 0 {
		opts.Limit = 100
	}
	if opts.Limit > 1000 {
		return report, errors.New("limit must be <= 1000")
	}
	if model.DB == nil {
		return report, errors.New("database not initialized")
	}
	db := model.DB.WithContext(ctx)
	if opts.Apply && !db.Migrator().HasIndex(&model.RecordingMemoryEntityRelation{}, recordingMemoryRelationSourceUniqueIndex) {
		return report, fmt.Errorf("缺少唯一索引 %s；请先执行 migrate_tool -task=recording_memory_relation_index_migrate -apply 后再回填", recordingMemoryRelationSourceUniqueIndex)
	}

	// 只扫描在同一老板账号下已编译过事实或已建立身份绑定的会议文件。
	fileSet := map[int64]struct{}{}
	var factFiles []int64
	if err := db.Model(&model.RecordingMemoryFact{}).
		Where("eid = ? AND owner_id = ? AND file_id > ? AND source_type = ?", opts.EID, opts.OwnerID, 0, recordingEntityMemorySourceAutomatic).
		Distinct("file_id").Pluck("file_id", &factFiles).Error; err != nil {
		return report, err
	}
	for _, id := range factFiles {
		fileSet[id] = struct{}{}
	}
	var boundFiles []int64
	if err := db.Model(&model.RecordingMemoryEntityBinding{}).
		Where("eid = ? AND owner_id = ? AND file_id > ?", opts.EID, opts.OwnerID, 0).
		Distinct("file_id").Pluck("file_id", &boundFiles).Error; err != nil {
		return report, err
	}
	for _, id := range boundFiles {
		fileSet[id] = struct{}{}
	}
	files := make([]int64, 0, len(fileSet))
	for id := range fileSet {
		if opts.FileID > 0 && id != opts.FileID || id <= opts.AfterFileID {
			continue
		}
		files = append(files, id)
	}
	sort.Slice(files, func(i, j int) bool { return files[i] < files[j] })
	if len(files) > opts.Limit {
		files = files[:opts.Limit]
	}

	for _, fileID := range files {
		report.Files++
		report.LastFileID = fileID
		if err := backfillRecordingMemoryRelationFile(ctx, db, opts, fileID, &report); err != nil {
			return report, fmt.Errorf("file_id=%d: %w", fileID, err)
		}
	}
	return report, nil
}

type recordingRelationBackfillKey struct {
	entityID     int64
	otherID      int64
	relationType string
}

func backfillRecordingMemoryRelationFile(ctx context.Context, db *gorm.DB, opts RecordingRelationBackfillOptions, fileID int64, report *RecordingRelationBackfillReport) error {
	var summary model.RecordingFileSummary
	err := db.Where("file_id = ? AND template_id = ?", fileID, 0).Order("id DESC").First(&summary).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		report.MissingSummary++
		return nil
	}
	if err != nil {
		return err
	}
	minutes, err := parseRecordingMemoryMinutes(string(summary.SummaryContent))
	if err != nil {
		report.MissingSummary++
		return nil
	}
	candidates := interfaceSlice(minutes["memory_relations"])
	report.SourceCandidates += len(candidates)
	_, relations := validatedRecordingMemoryLinks(minutes, nil, nil)
	report.ValidCandidates += len(relations)
	report.SkippedInvalid += len(candidates) - len(relations)
	if len(relations) == 0 {
		return nil
	}

	var bindings []model.RecordingMemoryEntityBinding
	if err := db.Where("eid = ? AND owner_id = ? AND file_id = ?", opts.EID, opts.OwnerID, fileID).Find(&bindings).Error; err != nil {
		return err
	}
	boundIDs := map[string]int64{}
	for _, b := range bindings {
		boundIDs[b.EntityType+"|"+b.MentionKey] = b.EntityID
	}

	var facts []model.RecordingMemoryFact
	if err := db.Where("eid = ? AND owner_id = ? AND file_id = ? AND source_type = ? AND is_deleted = ?", opts.EID, opts.OwnerID, fileID, recordingEntityMemorySourceAutomatic, false).Find(&facts).Error; err != nil {
		return err
	}
	activeIDs := map[int64]struct{}{}
	for _, f := range facts {
		activeIDs[f.EntityID] = struct{}{}
	}
	for _, b := range bindings {
		activeIDs[b.EntityID] = struct{}{}
	}
	if len(activeIDs) == 0 {
		report.SkippedUnmapped += len(relations)
		return nil
	}
	ids := make([]int64, 0, len(activeIDs))
	for id := range activeIDs {
		ids = append(ids, id)
	}
	var entities []model.RecordingMemoryEntity
	if err := db.Where("eid = ? AND owner_id = ? AND id IN ? AND is_deleted = ? AND merged_into_id = ?", opts.EID, opts.OwnerID, ids, false, 0).Find(&entities).Error; err != nil {
		return err
	}
	active := map[int64]model.RecordingMemoryEntity{}
	for _, entity := range entities {
		active[entity.ID] = entity
	}
	fallback := map[string]map[int64]struct{}{}
	for _, f := range facts {
		entity, ok := active[f.EntityID]
		if !ok {
			continue
		}
		key := entity.EntityType + "|" + normalizeRecordingMemoryEntityName(entity.CanonicalName)
		if fallback[key] == nil {
			fallback[key] = map[int64]struct{}{}
		}
		fallback[key][entity.ID] = struct{}{}
	}

	resolved := map[string]int64{}
	for i, raw := range interfaceSlice(minutes["memory_entities"]) {
		item, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		typ := strings.ToLower(strings.TrimSpace(stringValue(item["entity_type"])))
		if _, supported := model.RecordingMemoryEntitySchemas[typ]; !supported {
			continue
		}
		name := strings.TrimSpace(stringValue(item["canonical_name"]))
		mention := strings.TrimSpace(stringValue(item["mention"]))
		if name == "" {
			name = mention
		}
		if name == "" || isGeneratedSpeakerLabel(name) {
			continue
		}
		tempID := firstNonEmptyString(stringValue(item["temp_id"]), fmt.Sprintf("entity_%d", i+1))
		identity := recordingEntityMemoryItem{entityType: typ, canonicalName: name, mentionOnlyName: strings.TrimSpace(stringValue(item["canonical_name"])) == ""}
		key := typ + "|" + recordingMemoryMentionKey(fileID, identity)
		if id := boundIDs[key]; id > 0 {
			if entity, ok := active[id]; ok && entity.EntityType == typ {
				resolved[tempID] = id
			}
			continue
		}
		if identity.mentionOnlyName || typ == "person" && recordingMemoryAmbiguousTitle(name) {
			continue
		}
		possible := fallback[typ+"|"+normalizeRecordingMemoryEntityName(name)]
		if len(possible) == 1 {
			for id := range possible {
				resolved[tempID] = id
			}
		}
	}

	var existing []model.RecordingMemoryEntityRelation
	if err := db.Where("eid = ? AND owner_id = ? AND source_type = ? AND source_file_id = ?", opts.EID, opts.OwnerID, recordingEntityMemorySourceAutomatic, fileID).Find(&existing).Error; err != nil {
		return err
	}
	exists := map[recordingRelationBackfillKey]bool{}
	for _, e := range existing {
		exists[recordingRelationBackfillKey{e.EntityID, e.RelatedEntityID, e.RelationType}] = true
	}
	pending := map[recordingRelationBackfillKey][]string{}
	for _, r := range relations {
		relationType, reason, ok := filterRecordingAutomaticRelationCandidate(r, opts.IncludeGeneric)
		if !ok {
			switch reason {
			case "low_confidence":
				report.SkippedLowConfidence++
			case "generic":
				report.SkippedGeneric++
			default:
				report.SkippedInvalid++
			}
			continue
		}
		from := firstNonEmptyString(stringValue(r["from_entity_temp_id"]), stringValue(r["from_temp_id"]))
		to := firstNonEmptyString(stringValue(r["to_entity_temp_id"]), stringValue(r["to_temp_id"]))
		a, b := resolved[from], resolved[to]
		if a <= 0 || b <= 0 || a == b {
			report.SkippedUnmapped++
			continue
		}
		key := recordingRelationBackfillKey{a, b, relationType}
		if exists[key] {
			report.AlreadyExists++
			continue
		}
		pending[key] = mergeRecordingMemorySourceIDs(pending[key], memorySourceSegmentIDs(r["source_segment_ids"]))
	}
	report.WouldCreate += len(pending)
	if !opts.Apply || len(pending) == 0 {
		return nil
	}

	keys := make([]recordingRelationBackfillKey, 0, len(pending))
	for key := range pending {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.entityID != b.entityID {
			return a.entityID < b.entityID
		}
		if a.otherID != b.otherID {
			return a.otherID < b.otherID
		}
		return a.relationType < b.relationType
	})
	created := 0
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, key := range keys {
			raw, err := json.Marshal(pending[key])
			if err != nil {
				return err
			}
			row := model.RecordingMemoryEntityRelation{
				Eid: opts.EID, OwnerID: opts.OwnerID, EntityID: key.entityID, RelatedEntityID: key.otherID,
				RelationType: key.relationType, SourceType: recordingEntityMemorySourceAutomatic,
				SourceFileID: fileID, SourceSegmentIDs: model.LongText(raw),
			}
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
			if result.Error != nil {
				return result.Error
			}
			created += int(result.RowsAffected)
		}
		return nil
	})
	if err != nil {
		return err
	}
	report.Created += created
	return nil
}
