package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/model"
)

type recordingSpeakerCompany struct {
	Name       string            `json:"name"`
	Summary    string            `json:"summary,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

type recordingSpeakerProfile struct {
	Name       string                   `json:"name"`
	IsSelf     bool                     `json:"is_self,omitempty"`
	Aliases    []string                 `json:"aliases,omitempty"`
	Summary    string                   `json:"summary,omitempty"`
	Attributes map[string]string        `json:"attributes,omitempty"`
	Company    *recordingSpeakerCompany `json:"company,omitempty"`
}

// 控制档案字段长度，避免人物档案挤占本次会议材料的模型上下文。
func speakerProfileExcerpt(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return string(runes)
}

func speakerProfileBusinessAttributes(attrs map[string]string, keys ...string) map[string]string {
	business := make(map[string]string)
	for _, key := range keys {
		if value := speakerProfileExcerpt(attrs[key], 160); value != "" {
			business[key] = value
		}
	}
	return business
}

type recordingSpeakerBindingSegment struct {
	SegmentIndex int    `json:"segment_index"`
	StartTime    string `json:"start_time,omitempty"`
	EndTime      string `json:"end_time,omitempty"`
}

type recordingSpeakerBinding struct {
	SpeakerID      *int                             `json:"speaker_id,omitempty"`
	SpeakerLabel   string                           `json:"speaker_label,omitempty"`
	PersonName     string                           `json:"person_name"`
	IdentityStatus string                           `json:"identity_status"`
	BindingSource  string                           `json:"binding_source"`
	Segments       []recordingSpeakerBindingSegment `json:"segments"`
}

type recordingSpeakerBindingRef struct {
	ContactID    int64
	SpeakerID    *int
	SpeakerLabel string
	Segment      recordingSpeakerBindingSegment
}

func recordingSpeakerBindingRefs(raw string) []recordingSpeakerBindingRef {
	refs := make([]recordingSpeakerBindingRef, 0)
	trimmed := strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(trimmed, "{"):
		var parsed dashScopeTranscriptJSON
		if json.Unmarshal([]byte(raw), &parsed) == nil {
			segmentIndex := 0
			for _, block := range parsed.Transcripts {
				for _, sentence := range block.Sentences {
					if strings.TrimSpace(sentence.Text) == "" {
						continue
					}
					segmentIndex++
					if sentence.Contact == nil {
						continue
					}
					speakerID := sentence.SpeakerID
					var speakerIDRef *int
					if sentence.SpeakerIDPresent && speakerID >= 0 {
						speakerIDRef = &speakerID
					}
					label := strings.TrimSpace(sentence.SpeakerName)
					if label == "" && speakerIDRef != nil {
						label = speakerLabelByIndex(*speakerIDRef)
					}
					refs = appendRefWithContact(refs, sentence.Contact.ID, speakerIDRef, label,
						recordingSpeakerBindingSegment{
							SegmentIndex: segmentIndex, StartTime: formatTranscriptTime(sentence.BeginTime),
							EndTime: formatTranscriptTime(sentence.EndTime),
						})
				}
			}
		}
	case strings.HasPrefix(trimmed, "["):
		var items []sonicNoteTranscriptItem
		if json.Unmarshal([]byte(raw), &items) == nil {
			for index, item := range items {
				if item.Contact == nil || strings.TrimSpace(item.Text) == "" {
					continue
				}
				label := strings.TrimSpace(item.Spokesperson)
				if match := sonicSpeakerPattern.FindStringSubmatch(label); match != nil {
					if speakerIndex, err := strconv.Atoi(match[1]); err == nil && speakerIndex > 0 {
						label = speakerLabelByIndex(speakerIndex - 1)
					}
				}
				refs = appendRefWithContact(refs, item.Contact.ID, nil, label,
					recordingSpeakerBindingSegment{SegmentIndex: index + 1, StartTime: strings.TrimSpace(item.Time)})
			}
		}
	default:
	}
	// 仅非 JSON 的 Markdown 解析隐藏注释；不能把 JSON 发言正文里的伪注释认作绑定。
	// 对畸形 JSON 也只在整体无法解析为 JSON 时回退到 Markdown 行首解析。
	if !json.Valid([]byte(raw)) {
		for _, segment := range ParseTranscriptSegments(raw) {
			match := contactIDExtractPattern.FindStringSubmatch(segment.RawSpeaker)
			if len(match) < 2 {
				continue
			}
			refs = appendRefWithContact(refs, match[1], nil, segment.Speaker,
				recordingSpeakerBindingSegment{SegmentIndex: segment.Index, StartTime: strings.TrimSpace(segment.Time)})
		}
	}
	return refs
}

func appendRefWithContact(refs []recordingSpeakerBindingRef, hashID string, speakerID *int, label string, segment recordingSpeakerBindingSegment) []recordingSpeakerBindingRef {
	id, err := hashids.TryParseID(strings.TrimSpace(hashID))
	if err != nil || id <= 0 {
		return refs
	}
	return append(refs, recordingSpeakerBindingRef{ContactID: id, SpeakerID: speakerID, SpeakerLabel: strings.TrimSpace(label), Segment: segment})
}

// boundRecordingSpeakerIDs 只提取转写中显式绑定的人员，不能通过姓名猜测身份。
func boundRecordingSpeakerIDs(raw string) []int64 {
	ids := make([]int64, 0, 12)
	seen := make(map[int64]struct{})
	for _, ref := range recordingSpeakerBindingRefs(raw) {
		if _, exists := seen[ref.ContactID]; exists {
			continue
		}
		seen[ref.ContactID] = struct{}{}
		ids = append(ids, ref.ContactID)
		if len(ids) == 12 {
			break
		}
	}
	return ids
}

func buildRecordingSpeakerBindings(raw string, entities map[int64]model.RecordingMemoryEntity) []recordingSpeakerBinding {
	type groupKey struct {
		contactID int64
		speakerID int
		hasID     bool
		label     string
	}
	type groupValue struct {
		binding recordingSpeakerBinding
		seen    map[string]struct{}
	}
	groups := make([]groupKey, 0)
	byKey := make(map[groupKey]*groupValue)
	for _, ref := range recordingSpeakerBindingRefs(raw) {
		entity, ok := entities[ref.ContactID]
		if !ok || strings.TrimSpace(entity.CanonicalName) == "" {
			continue
		}
		key := groupKey{contactID: entity.ID, label: ref.SpeakerLabel}
		if ref.SpeakerID != nil {
			key.speakerID = *ref.SpeakerID
			key.hasID = true
		}
		group := byKey[key]
		if group == nil {
			group = &groupValue{
				binding: recordingSpeakerBinding{
					SpeakerLabel:   ref.SpeakerLabel,
					PersonName:     strings.TrimSpace(entity.CanonicalName),
					IdentityStatus: "confirmed",
					BindingSource:  "explicit_contact_id",
					Segments:       make([]recordingSpeakerBindingSegment, 0, 4),
				},
				seen: make(map[string]struct{}),
			}
			if ref.SpeakerID != nil {
				id := *ref.SpeakerID
				group.binding.SpeakerID = &id
			}
			byKey[key] = group
			groups = append(groups, key)
		}
		segmentKey := fmt.Sprintf("%d|%s|%s", ref.Segment.SegmentIndex, ref.Segment.StartTime, ref.Segment.EndTime)
		if _, exists := group.seen[segmentKey]; exists {
			continue
		}
		group.seen[segmentKey] = struct{}{}
		group.binding.Segments = append(group.binding.Segments, ref.Segment)
	}
	result := make([]recordingSpeakerBinding, 0, len(groups))
	for _, key := range groups {
		group := byKey[key]
		if len(group.binding.Segments) > 20 {
			segments := group.binding.Segments
			group.binding.Segments = append(append([]recordingSpeakerBindingSegment{}, segments[:10]...), segments[len(segments)-10:]...)
		}
		result = append(result, group.binding)
		if len(result) == 30 {
			break
		}
	}
	return result
}

// buildRecordingSpeakerProfiles 仅按当前企业及显式绑定的人员 ID 取档案，不召回历史会议事实。

func buildRecordingSpeakerProfiles(ctx context.Context, eid, fileID int64, raw string, viewerUserIDs ...int64) string {
	ids := boundRecordingSpeakerIDs(raw)
	if len(ids) == 0 {
		return "{}"
	}
	// 转写里可能仍保存合并前的 contact.id。先按企业读取原档案，
	// 再把它们映射到有效主档案，避免合并后会议上下文丢失人物身份。
	var referenced []model.RecordingMemoryEntity
	if err := model.DB.WithContext(ctx).
		Where("id IN ? AND eid = ? AND entity_type = ?", ids, eid, "person").
		Find(&referenced).Error; err != nil {
		logger.Warnf(ctx, "【会议人物档案】读取人物失败 fileID=%d err=%v", fileID, err)
		return "{}"
	}
	if len(referenced) == 0 {
		return "{}"
	}
	referencedByID := make(map[int64]model.RecordingMemoryEntity, len(referenced))
	mergedIDs := make([]int64, 0)
	for _, entity := range referenced {
		referencedByID[entity.ID] = entity
		if entity.MergedIntoID > 0 {
			mergedIDs = append(mergedIDs, entity.MergedIntoID)
		}
	}
	mergedTargets := make(map[int64]model.RecordingMemoryEntity)
	if len(mergedIDs) > 0 {
		var targets []model.RecordingMemoryEntity
		if err := model.DB.WithContext(ctx).
			Where("id IN ? AND eid = ? AND entity_type = ? AND is_deleted = ? AND merged_into_id = ?", mergedIDs, eid, "person", false, 0).
			Find(&targets).Error; err != nil {
			logger.Warnf(ctx, "【会议人物档案】解析合并人物失败 fileID=%d err=%v", fileID, err)
			return "{}"
		}
		for _, target := range targets {
			mergedTargets[target.ID] = target
		}
	}

	byID := make(map[int64]model.RecordingMemoryEntity, len(referenced)+len(mergedTargets))
	entities := make([]model.RecordingMemoryEntity, 0, len(referenced))
	seenCanonical := make(map[int64]struct{}, len(referenced))
	for _, id := range ids {
		source, found := referencedByID[id]
		if !found {
			continue
		}
		entity := source
		if source.MergedIntoID > 0 {
			target, ok := mergedTargets[source.MergedIntoID]
			if !ok {
				continue
			}
			entity = target
		} else if source.IsDeleted {
			continue
		}
		byID[id] = entity
		byID[entity.ID] = entity
		if _, exists := seenCanonical[entity.ID]; exists {
			continue
		}
		seenCanonical[entity.ID] = struct{}{}
		entities = append(entities, entity)
	}
	if len(entities) == 0 {
		return "{}"
	}

	byOwner := make(map[int64][]model.RecordingMemoryEntity)
	for _, entity := range entities {
		byOwner[entity.OwnerID] = append(byOwner[entity.OwnerID], entity)
	}
	// 人物可跨 owner 关联，所属企业关系仍按各档案原有 owner 查询。
	companies := make(map[int64]RecordingMemoryEntityRelationView)
	for ownerID, group := range byOwner {
		related, _, err := recordingMemoryEntityRelationSummaries(ctx, eid, ownerID, group)
		if err != nil {
			logger.Warnf(ctx, "【会议人物档案】查询企业关系失败 fileID=%d err=%v", fileID, err)
			continue
		}
		for id, company := range related {
			companies[id] = company
		}
	}
	// 自己是谁由账号锚点确定；只在转写显式关联到同一人物 ID 时标记，
	// 禁止按同名人物或昵称推定。会议信息仍不等于行动归属。
	selfID := int64(0)
	viewerID := int64(0)
	if len(viewerUserIDs) != 0 && viewerUserIDs[0] > 0 {
		viewerID = viewerUserIDs[0]
	} else if file, err := model.GetFileByID(eid, fileID); err == nil && file != nil {
		viewerID = file.UserID
	}
	if viewerID > 0 {
		if self, lookupErr := GetRecordingSelfPerson(ctx, eid, viewerID); lookupErr == nil {
			selfID = self.EntityID
		}
	}

	profiles := make([]recordingSpeakerProfile, 0, len(entities))
	for _, entity := range entities {
		person := recordingSpeakerProfile{
			Name:       entity.CanonicalName,
			IsSelf:     selfID > 0 && entity.ID == selfID,
			Aliases:    decodeStringSlice(entity.AliasesJSON),
			Summary:    speakerProfileExcerpt(string(entity.Summary), 800),
			Attributes: speakerProfileBusinessAttributes(decodeStringMap(entity.AttributesJSON), "position", "demand", "relationship"),
		}
		if company, ok := companies[entity.ID]; ok {
			person.Company = &recordingSpeakerCompany{
				Name:       company.RelatedName,
				Summary:    speakerProfileExcerpt(company.Summary, 500),
				Attributes: speakerProfileBusinessAttributes(company.Attributes, "industry", "region"),
			}
		}
		profiles = append(profiles, person)
	}
	if len(profiles) == 0 {
		return "{}"
	}
	data, err := json.Marshal(map[string]interface{}{
		"people": profiles, "speaker_bindings": buildRecordingSpeakerBindings(raw, byID),
	})
	if err != nil {
		return "{}"
	}
	return string(data)
}

// loadRecordingSpeakerProfiles 复用纪要/洞察现有转写来源，无关联人员时不额外引入上下文。

func loadRecordingSpeakerProfiles(ctx context.Context, eid, fileID int64, viewerUserIDs ...int64) string {
	if file, err := model.GetFileByID(eid, fileID); err != nil || file == nil {
		return "{}"
	}
	raw, err := loadTranscriptTextRaw(ctx, eid, fileID)
	if err != nil {
		return "{}"
	}
	return buildRecordingSpeakerProfiles(ctx, eid, fileID, raw, viewerUserIDs...)
}
