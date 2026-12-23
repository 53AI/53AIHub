package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/53AI/53AIHub/model"
	"gorm.io/gorm"
)

// 不稳定的职位称呼只能在本场会议中归一，不能跨会议按相同文字合并。
func recordingMemoryAmbiguousTitle(name string) bool {
	chars := []rune(strings.TrimSpace(name))
	if len(chars) < 2 || len(chars) > 5 {
		return false
	}
	for _, suffix := range []string{"总", "经理", "老师", "主任", "总监", "博士", "教授", "工", "董"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

func recordingMemoryMentionKey(fileID int64, item recordingEntityMemoryItem) string {
	name := item.canonicalName
	if item.entityType == "person" && (item.identityStatus == "confirmed" || item.identityStatus == "manual_confirmed") {
		if discriminator := strings.TrimSpace(item.attributes[recordingEntityIdentityDiscriminator]); strings.HasPrefix(discriminator, "contact:") {
			return normalizeRecordingMemoryEntityName(discriminator)
		}
	}
	if item.mentionOnlyName || item.entityType == "person" && recordingMemoryAmbiguousTitle(name) {
		name = fmt.Sprintf("mention:%d:%s", fileID, name)
		if discriminator := strings.TrimSpace(item.attributes[recordingEntityIdentityDiscriminator]); discriminator != "" {
			name += ":" + discriminator
		}
	}
	return normalizeRecordingMemoryEntityName(name)
}

func recordingMemorySegmentIDMatchesBinding(segmentID string, segment recordingSpeakerBindingSegment) bool {
	segmentID = strings.TrimSpace(segmentID)
	if segmentID == "" {
		return false
	}
	if start := strings.TrimSpace(segment.StartTime); start != "" && segmentID == start {
		return true
	}
	if segment.SegmentIndex <= 0 {
		return false
	}
	index := strconv.Itoa(segment.SegmentIndex)
	switch segmentID {
	case index, "segment_" + index, "segment-" + index, "seg_" + index, "seg-" + index:
		return true
	default:
		return false
	}
}

func recordingMemoryPersonNameMatchesBinding(name string, contact model.RecordingMemoryEntity, speakerLabels []string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	if isGeneratedSpeakerLabel(name) {
		return true
	}
	normalized := normalizeRecordingMemoryEntityName(name)
	if normalized == normalizeRecordingMemoryEntityName(contact.CanonicalName) {
		return true
	}
	for _, alias := range decodeStringSlice(contact.AliasesJSON) {
		if strings.TrimSpace(alias) != "" && normalized == normalizeRecordingMemoryEntityName(alias) {
			return true
		}
	}
	for _, label := range speakerLabels {
		if strings.TrimSpace(label) != "" && normalized == normalizeRecordingMemoryEntityName(label) {
			return true
		}
	}
	return false
}

// bindRecordingEntityMemoryPeopleFromTranscript only binds a person when every
// identity-evidence segment maps to the same explicit contact. It never infers
// identity from speaker_id alone and preserves a user-confirmed meeting binding.
func bindRecordingEntityMemoryPeopleFromTranscript(ctx context.Context, eid, ownerID, fileID int64, raw string, items []recordingEntityMemoryItem) ([]recordingEntityMemoryItem, error) {
	if len(items) == 0 || eid <= 0 || ownerID <= 0 || strings.TrimSpace(raw) == "" {
		return items, nil
	}
	refs := recordingSpeakerBindingRefs(raw)
	if len(refs) == 0 {
		return items, nil
	}
	contactIDs := make([]int64, 0, len(refs))
	seenContacts := make(map[int64]struct{}, len(refs))
	for _, ref := range refs {
		if ref.ContactID <= 0 {
			continue
		}
		if _, exists := seenContacts[ref.ContactID]; exists {
			continue
		}
		seenContacts[ref.ContactID] = struct{}{}
		contactIDs = append(contactIDs, ref.ContactID)
	}
	if len(contactIDs) == 0 {
		return items, nil
	}

	db := model.DB.WithContext(ctx)
	var contacts []model.RecordingMemoryEntity
	if err := db.
		Where("eid = ? AND id IN ? AND entity_type = ?", eid, contactIDs, "person").
		Find(&contacts).Error; err != nil {
		return nil, fmt.Errorf("query explicitly bound recording people: %w", err)
	}
	if len(contacts) == 0 {
		return items, nil
	}

	byID := make(map[int64]model.RecordingMemoryEntity, len(contacts))
	mergedIDs := make([]int64, 0)
	for _, contact := range contacts {
		if contact.MergedIntoID > 0 {
			mergedIDs = append(mergedIDs, contact.MergedIntoID)
		}
	}
	mergedTargets := make(map[int64]model.RecordingMemoryEntity)
	if len(mergedIDs) > 0 {
		var targets []model.RecordingMemoryEntity
		if err := db.
			Where("eid = ? AND id IN ? AND entity_type = ? AND is_deleted = ? AND merged_into_id = ?", eid, mergedIDs, "person", false, 0).
			Find(&targets).Error; err != nil {
			return nil, fmt.Errorf("resolve merged recording people: %w", err)
		}
		for _, target := range targets {
			mergedTargets[target.ID] = target
		}
	}
	for _, contact := range contacts {
		switch {
		case contact.MergedIntoID > 0:
			if target, ok := mergedTargets[contact.MergedIntoID]; ok {
				byID[contact.ID] = target
				byID[target.ID] = target
			}
		case !contact.IsDeleted:
			byID[contact.ID] = contact
		}
	}

	for index := range items {
		item := &items[index]
		if item.entityType != "person" {
			continue
		}
		evidence := mergeRecordingMemorySourceIDs(nil, item.identityEvidenceSegmentIDs)
		if len(evidence) == 0 {
			continue
		}
		// A manual same-meeting decision has higher priority than automatic
		// transcript binding. Check the pre-binding key before changing identity.
		if fileID > 0 {
			confirmed, err := isRecordingMemoryBindingConfirmed(db, eid, ownerID, fileID, item.entityType, recordingMemoryMentionKey(fileID, *item))
			if err != nil {
				return nil, fmt.Errorf("check confirmed recording person binding: %w", err)
			}
			if confirmed {
				continue
			}
		}

		matchedContactID := int64(0)
		var matchedContact model.RecordingMemoryEntity
		covered := make(map[string]struct{}, len(evidence))
		matchedSpeakerLabels := make([]string, 0, len(evidence))
		seenSpeakerLabels := make(map[string]struct{}, len(evidence))
		ambiguous := false
		for _, ref := range refs {
			contact, ok := byID[ref.ContactID]
			if !ok {
				continue
			}
			for _, segmentID := range evidence {
				if !recordingMemorySegmentIDMatchesBinding(segmentID, ref.Segment) {
					continue
				}
				if matchedContactID == 0 {
					matchedContactID = contact.ID
					matchedContact = contact
				} else if matchedContactID != contact.ID {
					ambiguous = true
				}
				covered[segmentID] = struct{}{}
				label := strings.TrimSpace(ref.SpeakerLabel)
				if label != "" {
					if _, exists := seenSpeakerLabels[label]; !exists {
						seenSpeakerLabels[label] = struct{}{}
						matchedSpeakerLabels = append(matchedSpeakerLabels, label)
					}
				}
			}
		}
		if ambiguous || matchedContactID <= 0 || len(covered) != len(evidence) {
			continue
		}
		contact := matchedContact
		if strings.TrimSpace(contact.CanonicalName) == "" {
			continue
		}

		originalName := strings.TrimSpace(item.canonicalName)
		canonicalName := strings.TrimSpace(contact.CanonicalName)
		// Segment evidence alone is insufficient: the extracted person must
		// also match the bound profile, one of its aliases, or that segment's
		// explicitly bound speaker label. This prevents binding a mentioned
		// third person to the speaker who happened to mention them.
		if !recordingMemoryPersonNameMatchesBinding(originalName, contact, matchedSpeakerLabels) {
			continue
		}

		aliases := append([]string{}, item.aliases...)
		if originalName != "" && !isGeneratedSpeakerLabel(originalName) &&
			normalizeRecordingMemoryEntityName(originalName) != normalizeRecordingMemoryEntityName(canonicalName) {
			aliases = append(aliases, originalName)
		}
		for _, label := range matchedSpeakerLabels {
			if label != "" && !isGeneratedSpeakerLabel(label) &&
				normalizeRecordingMemoryEntityName(label) != normalizeRecordingMemoryEntityName(canonicalName) {
				aliases = append(aliases, label)
			}
		}

		item.canonicalName = canonicalName
		item.mentionOnlyName = false
		item.identityClass = "person"
		item.identityConfidence = 1
		item.identityStatus = "confirmed"
		item.boundEntityID = 0
		if contact.OwnerID == ownerID {
			item.boundEntityID = contact.ID
		}
		if item.attributes == nil {
			item.attributes = make(map[string]string)
		}
		item.attributes[recordingEntityIdentityPolicyKey] = "person"
		item.attributes[recordingEntityIdentityConfidenceKey] = "1.0000"
		item.attributes[recordingEntityIdentityStatusKey] = "confirmed"
		item.attributes[recordingEntityIdentityDiscriminator] = fmt.Sprintf("contact:%d", contact.ID)
		item.attributes[recordingEntityIdentityEvidenceKey] = strings.Join(evidence, ",")
		item.identityEvidenceSegmentIDs = evidence
		item.aliases = CleanRecordingMemoryAliases("person", canonicalName, mergeRecordingMemoryAliases(nil, aliases))
	}
	return items, nil
}

// 在同会议人工确认过的绑定只能复用现有活跃主体，不能因失效而重新造出来源卡。
var errRecordingMemoryBindingRetired = errors.New("recording memory identity binding target was deleted")

func findRecordingMemoryBoundEntity(tx *gorm.DB, eid, ownerID, fileID int64, typ, key string) (*model.RecordingMemoryEntity, bool, error) {
	if fileID <= 0 {
		return nil, false, nil
	}
	var binding model.RecordingMemoryEntityBinding
	err := tx.Where("eid = ? AND owner_id = ? AND file_id = ? AND entity_type = ? AND mention_key = ?", eid, ownerID, fileID, typ, key).First(&binding).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var target model.RecordingMemoryEntity
	err = tx.Where("eid = ? AND owner_id = ? AND id = ? AND is_deleted = ? AND merged_into_id = ?", eid, ownerID, binding.EntityID, false, 0).First(&target).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, true, errRecordingMemoryBindingRetired
	}
	return &target, true, err
}

func saveRecordingMemoryEntityBinding(tx *gorm.DB, eid, ownerID, fileID int64, typ, key, mention string, entityID int64, source string) error {
	if fileID <= 0 {
		return nil
	}
	var binding model.RecordingMemoryEntityBinding
	err := tx.Where("eid = ? AND owner_id = ? AND file_id = ? AND entity_type = ? AND mention_key = ?", eid, ownerID, fileID, typ, key).First(&binding).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return tx.Create(&model.RecordingMemoryEntityBinding{Eid: eid, OwnerID: ownerID, FileID: fileID, EntityType: typ, MentionKey: key, Mention: mention, EntityID: entityID, Source: source}).Error
	}
	if err != nil {
		return err
	}
	// 用户确认的同会议身份不能被自动编译重写。
	if binding.Source == "confirmed" && source != "confirmed" {
		return nil
	}
	return tx.Model(&binding).Updates(map[string]interface{}{"entity_id": entityID, "source": source}).Error
}

// 合并时把历史来源事实对应的会议固定到目标，同时迁移已有绑定。
// 仅源事实拥有 file_id 的会议受影响，其他会议同名称仍可重新出现。
func redirectRecordingMemoryBindingsOnMerge(tx *gorm.DB, eid, ownerID int64, source model.RecordingMemoryEntity, facts []model.RecordingMemoryFact, targetID int64, sourceKind string) error {
	var bound []model.RecordingMemoryEntityBinding
	if err := tx.Where("eid = ? AND owner_id = ? AND entity_id = ?", eid, ownerID, source.ID).Find(&bound).Error; err != nil {
		return err
	}
	alreadyBound := make(map[int64]bool, len(bound))
	for _, b := range bound {
		alreadyBound[b.FileID] = true
	}
	// 存量泛称实体可能混有多场会议的不同人，不能凭一次合并为全部会议推定身份。
	legacyFiles := map[int64]bool{}
	for _, f := range facts {
		if f.FileID > 0 {
			legacyFiles[f.FileID] = true
		}
	}
	unsafeUnboundTitle := source.EntityType == "person" && recordingMemoryAmbiguousTitle(source.CanonicalName) && len(legacyFiles) > 1
	seen := map[int64]bool{}
	for _, fact := range facts {
		if fact.FileID <= 0 || seen[fact.FileID] || alreadyBound[fact.FileID] || unsafeUnboundTitle {
			continue
		}
		seen[fact.FileID] = true
		item := recordingEntityMemoryItem{entityType: source.EntityType, canonicalName: source.CanonicalName}
		if source.EntityType == "person" && recordingMemoryAmbiguousTitle(source.CanonicalName) {
			item.mentionOnlyName = true
		}
		if err := saveRecordingMemoryEntityBinding(tx, eid, ownerID, fact.FileID, source.EntityType, recordingMemoryMentionKey(fact.FileID, item), source.CanonicalName, targetID, sourceKind); err != nil {
			return err
		}
	}
	updates := map[string]interface{}{"entity_id": targetID}
	// 自动同名归并不推翻用户已经确认的身份来源优先级。
	if sourceKind == "confirmed" {
		updates["source"] = sourceKind
	}
	return tx.Model(&model.RecordingMemoryEntityBinding{}).
		Where("eid = ? AND owner_id = ? AND entity_id = ?", eid, ownerID, source.ID).
		Updates(updates).Error
}

// 人工确认过的会内归属不得被源纪要自动摘要/属性再次覆盖。
func isRecordingMemoryBindingConfirmed(tx *gorm.DB, eid, ownerID, fileID int64, typ, key string) (bool, error) {
	var row model.RecordingMemoryEntityBinding
	err := tx.Where("eid = ? AND owner_id = ? AND file_id = ? AND entity_type = ? AND mention_key = ?", eid, ownerID, fileID, typ, key).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return row.Source == "confirmed", err
}
