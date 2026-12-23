package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
)

const (
	maxActionMeetingDiscussionChars = 5200
	maxActionDecisionContextChars   = 10000
)

func actionOpportunityPersonalizationContextForMeeting(ctx context.Context, eid, userID, fileID int64, background InsightBackground) string {
	base := actionOpportunityPersonalizationContext(ctx, eid, userID, background)
	discussion := loadMeetingDiscussionContext(ctx, eid, userID, fileID)
	if discussion == "" {
		return base
	}
	// The opportunity generator truncates ContextOnly from the end. Keep
	// meeting-specific user corrections ahead of generic background.
	if base != "" {
		return discussion + "\n\n" + base
	}
	return discussion
}

// loadMeetingDiscussionContext only reads conversations explicitly attached to
// this user's current meeting. User messages express intent/corrections;
// assistant answers are suggestions and are never treated as confirmed facts.
func loadMeetingDiscussionContext(ctx context.Context, eid, userID, fileID int64) string {
	if eid <= 0 || userID <= 0 || fileID <= 0 {
		return ""
	}
	var conversations []model.Conversation
	err := model.DB.WithContext(ctx).
		Where("eid = ? AND user_id = ? AND status = ? AND deleted_time = ?", eid, userID, 1, 0).
		Where("((document_type = ? AND document_id = ?) OR file_id = ?)", model.DocumentTypeFile, fileID, fileID).
		Order("updated_time DESC, conversation_id DESC").Limit(2).Find(&conversations).Error
	if err != nil {
		logger.Warnf(ctx, "【行动上下文】读取会议探讨列表失败 eid=%d userID=%d fileID=%d err=%v", eid, userID, fileID, err)
		return ""
	}
	if len(conversations) == 0 {
		return ""
	}

	var builder strings.Builder
	builder.WriteString("<meeting_discussion_context allowed_usage=\"context_only\">\n")
	builder.WriteString("以下是当前会议关联的历史探讨，不是会议原始事实证据。用户发言用于理解目标、补充、纠正和明确偏好；AI建议仅代表曾经提出的方案，除非用户随后明确确认，不得当作用户决定、事实或承诺。最终以本次确认的行动计划为准。\n")
	const footer = "</meeting_discussion_context>"
	remaining := maxActionMeetingDiscussionChars - runeCount(builder.String()) - runeCount(footer)
	hasMessages := false
	encodeLine := func(value map[string]string) string {
		encoded, _ := json.Marshal(value)
		return string(encoded) + "\n"
	}

	for _, conversation := range conversations {
		var messages []model.Message
		if err := model.DB.WithContext(ctx).
			Where("eid = ? AND user_id = ? AND conversation_id = ? AND response_status = ?", eid, userID, conversation.ConversationID, model.ResponseStatusNormal).
			Order("created_time DESC, id DESC").Limit(10).Find(&messages).Error; err != nil {
			logger.Warnf(ctx, "【行动上下文】读取会议探讨消息失败 eid=%d userID=%d conversationID=%d err=%v", eid, userID, conversation.ConversationID, err)
			continue
		}
		title := strings.TrimSpace(conversation.Title)
		if title == "" {
			title = "会议关联探讨"
		}
		titleLine := encodeLine(map[string]string{"conversation_title": truncateActionText(title, 100)})
		budget := remaining - runeCount(titleLine)
		var turns []string
		// Select the most recent turns first, then render them chronologically.
		// A lengthy AI answer must not displace the user's latest correction.
		for _, message := range messages {
			var userLine, answerLine string
			if userText := strings.TrimSpace(message.Message); userText != "" {
				userLine = encodeLine(map[string]string{"role": "user", "content": truncateActionText(userText, 1000)})
			}
			if assistantText := strings.TrimSpace(message.Answer); assistantText != "" {
				answerLine = encodeLine(map[string]string{"role": "assistant_suggestion", "content": truncateActionText(assistantText, 1000)})
			}
			turn := userLine + answerLine
			if turn == "" {
				continue
			}
			if runeCount(turn) > budget {
				if userLine != "" && runeCount(userLine) <= budget {
					turns = append(turns, userLine)
					budget -= runeCount(userLine)
				}
				break
			}
			turns = append(turns, turn)
			budget -= runeCount(turn)
		}
		if len(turns) == 0 {
			continue
		}
		hasMessages = true
		builder.WriteString(titleLine)
		for index := len(turns) - 1; index >= 0; index-- {
			builder.WriteString(turns[index])
		}
		remaining = budget
	}
	if !hasMessages {
		return ""
	}
	builder.WriteString(footer)
	return builder.String()
}

func enrichActionHistoricalMemoryLinks(ctx context.Context, eid, userID int64, history []historyMeeting) bool {
	expectedHashes := make(map[int64]map[string]struct{})
	degraded := false
	for meetingIndex := range history {
		for memoryIndex := range history[meetingIndex].Memories {
			memory := &history[meetingIndex].Memories[memoryIndex]
			if strings.TrimSpace(memory.StructuredLinks) == "" || strings.TrimSpace(memory.StructuredLinks) == "{}" {
				continue
			}
			if strings.TrimSpace(memory.MinutesHash) == "" {
				memory.StructuredLinks = "{}"
				degraded = true
				continue
			}
			fileID := history[meetingIndex].FileID
			if expectedHashes[fileID] == nil {
				expectedHashes[fileID] = make(map[string]struct{})
			}
			expectedHashes[fileID][memory.MinutesHash] = struct{}{}
		}
	}
	for fileID, hashes := range expectedHashes {
		raw, err := loadRecordingMemorySource(eid, fileID)
		if err != nil {
			logger.Warnf(ctx, "【行动上下文】读取历史会议原始纪要失败 eid=%d userID=%d fileID=%d err=%v", eid, userID, fileID, err)
			clearActionHistoricalMemoryLinksForFile(history, fileID)
			degraded = true
			continue
		}
		raw = strings.TrimSpace(raw)
		hashBytes := sha256.Sum256([]byte(raw))
		minutesHash := hex.EncodeToString(hashBytes[:])
		if _, ok := hashes[minutesHash]; !ok {
			// Claim 关系只允许与其编译时的原始纪要版本配对，不能用重生成后的 temp_id 猜测旧关系。
			clearActionHistoricalMemoryLinksForFile(history, fileID)
			degraded = true
			continue
		}
		minutes, err := parseRecordingMemoryMinutes(raw)
		if err != nil {
			logger.Warnf(ctx, "【行动上下文】解析历史会议实体失败 eid=%d userID=%d fileID=%d err=%v", eid, userID, fileID, err)
			clearActionHistoricalMemoryLinksForFile(history, fileID)
			degraded = true
			continue
		}
		entityRefs := actionHistoricalEntityRefsByTempID(minutes)
		if len(entityRefs) == 0 {
			clearActionHistoricalMemoryLinksForFile(history, fileID)
			degraded = true
			continue
		}
		for meetingIndex := range history {
			if history[meetingIndex].FileID != fileID {
				continue
			}
			for memoryIndex := range history[meetingIndex].Memories {
				memory := &history[meetingIndex].Memories[memoryIndex]
				if strings.TrimSpace(memory.StructuredLinks) == "" || strings.TrimSpace(memory.StructuredLinks) == "{}" {
					continue
				}
				if memory.MinutesHash != minutesHash {
					memory.StructuredLinks = "{}"
					degraded = true
					continue
				}
				enriched, ok := attachActionHistoricalEntityRefs(memory.StructuredLinks, memory.SourceItemID, memory.SourceSegmentIDs, entityRefs)
				if !ok {
					memory.StructuredLinks = "{}"
					degraded = true
					continue
				}
				memory.StructuredLinks = enriched
			}
		}
	}
	// 新版实体记忆的事实存于 RecordingMemoryFact，Prompt 2 的关系仍在
	// Summary(0) 中。只有编译版本与当前纪要+转写一致时，才按来源片段
	// 将历史关系补回对应的事实/Claim；不为这些关系新增表或跨会议猜测 ID。
	for meetingIndex := range history {
		fileID := history[meetingIndex].FileID
		needsStructuredLinks := false
		for memoryIndex := range history[meetingIndex].Memories {
			memory := history[meetingIndex].Memories[memoryIndex]
			if (strings.TrimSpace(memory.StructuredLinks) == "" || strings.TrimSpace(memory.StructuredLinks) == "{}") && len(memory.SourceSegmentIDs) > 0 {
				needsStructuredLinks = true
				break
			}
		}
		if !needsStructuredLinks || fileID <= 0 {
			continue
		}
		minutesRaw, hasMinutes, err := loadRecordingEntityMemorySource(eid, fileID)
		if err != nil {
			logger.Warnf(ctx, "【行动上下文】读取新版历史会议纪要失败 eid=%d userID=%d fileID=%d err=%v", eid, userID, fileID, err)
			degraded = true
			continue
		}
		if !hasMinutes || strings.TrimSpace(minutesRaw) == "" {
			continue
		}
		minutesRaw = strings.TrimSpace(minutesRaw)
		minutesHashBytes := sha256.Sum256([]byte(minutesRaw))
		minutesHash := hex.EncodeToString(minutesHashBytes[:])
		minutes, err := parseRecordingMemoryMinutes(minutesRaw)
		if err != nil {
			logger.Warnf(ctx, "【行动上下文】解析新版历史会议纪要失败 eid=%d userID=%d fileID=%d err=%v", eid, userID, fileID, err)
			degraded = true
			continue
		}
		rawLinks := actionHistoricalStructuredLinksFromMinutes(minutes)
		if rawLinks == "" {
			continue
		}
		current, err := recordingMemoryCompilationCurrent(ctx, eid, fileID, userID)
		if err != nil || !current {
			if err != nil {
				logger.Warnf(ctx, "【行动上下文】校验新版历史记忆版本失败 eid=%d userID=%d fileID=%d err=%v", eid, userID, fileID, err)
			}
			degraded = true
			continue
		}
		entityRefs := actionHistoricalEntityRefsByTempID(minutes)
		if len(entityRefs) == 0 {
			degraded = true
			continue
		}
		for memoryIndex := range history[meetingIndex].Memories {
			memory := &history[meetingIndex].Memories[memoryIndex]
			if (strings.TrimSpace(memory.StructuredLinks) != "" && strings.TrimSpace(memory.StructuredLinks) != "{}") || len(memory.SourceSegmentIDs) == 0 {
				continue
			}
			// Claims carry their own summary hash. The meeting-level compilation
			// marker protects entity facts, which do not have a Claim MinutesHash;
			// never attach current temp IDs to a stale Claim version just because
			// its segment IDs happen to match.
			if memory.MinutesHash != "" && memory.MinutesHash != minutesHash {
				degraded = true
				continue
			}
			enriched, ok := attachActionHistoricalEntityRefs(rawLinks, memory.SourceItemID, memory.SourceSegmentIDs, entityRefs)
			if ok {
				memory.StructuredLinks = enriched
			}
		}
	}
	return degraded
}

// actionHistoricalStructuredLinksFromMinutes validates Prompt 2 links once per
// historical meeting. Per-memory attachment below narrows them by source segments.
func actionHistoricalStructuredLinksFromMinutes(minutes map[string]interface{}) string {
	claimIDs := make(map[string]struct{})
	claimSegments := make(map[string][]string)
	for _, definition := range recordingMemoryClaimDefinitions() {
		for _, raw := range interfaceSlice(minutes[definition.key]) {
			row, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			claimID := recordingMemoryClaimTempID(definition.kind, row)
			if claimID == "" {
				continue
			}
			claimIDs[claimID] = struct{}{}
			claimSegments[claimID] = memorySourceSegmentIDs(row["source_segment_ids"])
		}
	}
	bindings, relations := validatedRecordingMemoryLinks(minutes, claimIDs, claimSegments)
	if len(bindings) == 0 && len(relations) == 0 {
		return ""
	}
	encoded, err := json.Marshal(map[string]interface{}{
		"memory_relations":      relations,
		"claim_entity_bindings": bindings,
	})
	if err != nil {
		return ""
	}
	return string(encoded)
}

func clearActionHistoricalMemoryLinksForFile(history []historyMeeting, fileID int64) {
	for meetingIndex := range history {
		if history[meetingIndex].FileID != fileID {
			continue
		}
		for memoryIndex := range history[meetingIndex].Memories {
			history[meetingIndex].Memories[memoryIndex].StructuredLinks = "{}"
		}
	}
}

func actionHistoricalEntityRefsByTempID(minutes map[string]interface{}) map[string]map[string]interface{} {
	return recordingMemoryEntityRefsByTempID(minutes)
}
func attachActionHistoricalEntityRefs(rawLinks, sourceItemID string, sourceSegments []string, refs map[string]map[string]interface{}) (string, bool) {
	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(rawLinks), &payload); err != nil {
		return "", false
	}
	usedIDs := make([]string, 0)
	seenIDs := make(map[string]struct{})
	addID := func(id string) {
		if _, exists := seenIDs[id]; exists {
			return
		}
		seenIDs[id] = struct{}{}
		usedIDs = append(usedIDs, id)
	}

	relations := make([]interface{}, 0)
	for _, raw := range interfaceSlice(payload["memory_relations"]) {
		row, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		fromID := firstNonEmptyString(stringValue(row["from_entity_temp_id"]), stringValue(row["from_temp_id"]))
		toID := firstNonEmptyString(stringValue(row["to_entity_temp_id"]), stringValue(row["to_temp_id"]))
		segments := intersectActionMemoryEvidenceSegments(memorySourceSegmentIDs(row["source_segment_ids"]), sourceSegments)
		relationType := strings.TrimSpace(stringValue(row["relation_type"]))
		if fromID == "" || toID == "" || fromID == toID || refs[fromID] == nil || refs[toID] == nil ||
			!isAllowedRecordingMemoryRelationType(relationType) ||
			!isAllowedRecordingMemoryRelationForEntityTypes(relationType, stringValue(refs[fromID]["entity_type"]), stringValue(refs[toID]["entity_type"])) ||
			len(segments) == 0 {
			continue
		}
		relation := map[string]interface{}{
			"from_entity_temp_id": fromID, "to_entity_temp_id": toID,
			"relation_type": relationType, "source_segment_ids": segments,
		}
		if rawConfidence, ok := row["confidence"]; ok {
			confidence := floatValue(rawConfidence)
			if confidence < 0 || confidence > 1 {
				continue
			}
			relation["confidence"] = confidence
		}
		relations = append(relations, relation)
		addID(fromID)
		addID(toID)
	}

	bindings := make([]interface{}, 0)
	for _, raw := range interfaceSlice(payload["claim_entity_bindings"]) {
		row, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		claimID := strings.TrimSpace(stringValue(row["claim_temp_id"]))
		entityID := strings.TrimSpace(stringValue(row["entity_temp_id"]))
		role := strings.TrimSpace(stringValue(row["role"]))
		segments := intersectActionMemoryEvidenceSegments(memorySourceSegmentIDs(row["source_segment_ids"]), sourceSegments)
		if claimID == "" || claimID != sourceItemID || entityID == "" || refs[entityID] == nil ||
			!isAllowedRecordingMemoryBindingRole(role) ||
			!isAllowedRecordingMemoryBindingRoleForEntityType(role, stringValue(refs[entityID]["entity_type"])) || len(segments) == 0 {
			continue
		}
		bindings = append(bindings, map[string]interface{}{
			"claim_temp_id": claimID, "entity_temp_id": entityID, "role": role, "source_segment_ids": segments,
		})
		addID(entityID)
	}
	if len(relations) == 0 && len(bindings) == 0 {
		return "", false
	}
	entityRefs := make([]interface{}, 0, len(usedIDs))
	for _, id := range usedIDs {
		entityRefs = append(entityRefs, refs[id])
	}
	links := make(map[string]interface{}, 3)
	if len(relations) > 0 {
		links["memory_relations"] = relations
	}
	if len(bindings) > 0 {
		links["claim_entity_bindings"] = bindings
	}
	links["entity_refs"] = entityRefs
	encoded, err := json.Marshal(links)
	if err != nil {
		return "", false
	}
	return string(encoded), true
}

// buildActionDecisionContext reuses the recording decision-context compiler so
// Action receives current meeting facts, entity relations, claim-role bindings,
// applicable cognition, related historical meeting memory and authorized KB
// evidence. It is a read-only context build; it does not regenerate or persist
// meeting memories.
func buildActionDecisionContext(ctx context.Context, eid, userID int64, snapshot *InsightActionContextSnapshot) (string, error) {
	if snapshot == nil || snapshot.SourceFileID <= 0 || snapshot.InsightGeneration <= 0 {
		return "", nil
	}
	setting, err := model.GetSettingByEidAndKey(eid, model.SETTING_RECORDING_CONFIG)
	if err != nil {
		return "", err
	}
	if setting == nil {
		return "", nil
	}
	var config model.RecordingConfig
	if err := json.Unmarshal([]byte(setting.Value), &config); err != nil {
		return "", fmt.Errorf("parse recording config for action context: %w", err)
	}
	decision, err := BuildRecordingDecisionContext(ctx, eid, userID, snapshot.SourceFileID, snapshot.InsightGeneration, config.MemoryExtraction, nil)
	if err != nil {
		return "", err
	}
	if enrichActionHistoricalMemoryLinks(ctx, eid, userID, decision.History) {
		decision.OmittedReasons = appendUniqueStrings(decision.OmittedReasons, "business_memory_entity_mapping_unavailable")
		decision.Public.OmittedReasons = appendUniqueStrings(decision.Public.OmittedReasons, "business_memory_entity_mapping_unavailable")
	}
	decision.Public.BusinessMemory.Items = flattenDecisionMemory(decision.History)
	audit, err := BuildRecordingDecisionContextAuditPackage(eid, userID, snapshot.SourceFileID, decision)
	if err != nil {
		return "", err
	}
	_, omitted := appendRecordingEnterpriseKnowledgeToAudit(ctx, eid, userID, decision.Current, audit)
	if len(omitted) > 0 {
		logger.Infof(ctx, "【行动上下文】企业知识检索降级 fileID=%d reasons=%s", snapshot.SourceFileID, strings.Join(omitted, ","))
	}
	runtime, err := CompileRecordingDecisionRuntimeContext(audit)
	if err != nil {
		return "", err
	}
	return formatActionDecisionRuntimeContext(runtime), nil
}

func formatActionDecisionRuntimeContext(runtime *RecordingDecisionRuntimeContext) string {
	if runtime == nil {
		return ""
	}
	bounded := *runtime
	bounded.CurrentContext = trimActionRuntimeItems(runtime.CurrentContext, 20, 600, 5)
	bounded.CurrentEntities = trimActionCurrentEntities(runtime.CurrentEntities, 24)
	bounded.MemoryRelations = trimActionMemoryRelations(runtime.MemoryRelations, 24)
	bounded.ClaimEntityBindings = trimActionClaimBindings(runtime.ClaimEntityBindings, 24)
	bounded.MemoryRelations = filterActionMemoryRelations(bounded.MemoryRelations, bounded.CurrentEntities)
	bounded.ClaimEntityBindings = filterActionClaimBindings(bounded.ClaimEntityBindings, bounded.CurrentEntities, bounded.CurrentContext)
	bounded.BossCognition = trimActionRuntimeItems(runtime.BossCognition, 8, 500, 5)
	bounded.BusinessMemory = trimActionRuntimeItems(runtime.BusinessMemory, 12, 550, 5)
	bounded.EnterpriseKnowledge = trimActionRuntimeItems(runtime.EnterpriseKnowledge, 5, 650, 5)
	bounded.EvidenceRefs = trimActionStrings(runtime.EvidenceRefs, 80, 100)
	bounded.DegradationReasons = trimActionStrings(runtime.DegradationReasons, 12, 160)
	bounded.EvidenceRefs = rebuildActionEvidenceRefs(&bounded)

	formatted := FormatRecordingDecisionRuntimeContext(&bounded)
	for runeCount(formatted) > maxActionDecisionContextChars {
		bounded.Degraded = true
		bounded.DegradationReasons = appendUniqueStrings(bounded.DegradationReasons, "action_context_size_limit_reached")
		switch {
		case len(bounded.BusinessMemory) > 0:
			bounded.BusinessMemory = bounded.BusinessMemory[:len(bounded.BusinessMemory)-1]
		case len(bounded.EnterpriseKnowledge) > 0:
			bounded.EnterpriseKnowledge = bounded.EnterpriseKnowledge[:len(bounded.EnterpriseKnowledge)-1]
		case len(bounded.BossCognition) > 0:
			bounded.BossCognition = bounded.BossCognition[:len(bounded.BossCognition)-1]
		case len(bounded.CurrentContext) > 8:
			bounded.CurrentContext = bounded.CurrentContext[:len(bounded.CurrentContext)-1]
			bounded.ClaimEntityBindings = filterActionClaimBindings(bounded.ClaimEntityBindings, bounded.CurrentEntities, bounded.CurrentContext)
		case len(bounded.MemoryRelations) > 8:
			bounded.MemoryRelations = bounded.MemoryRelations[:len(bounded.MemoryRelations)-1]
		case len(bounded.ClaimEntityBindings) > 8:
			bounded.ClaimEntityBindings = bounded.ClaimEntityBindings[:len(bounded.ClaimEntityBindings)-1]
		case len(bounded.CurrentEntities) > 8:
			bounded.CurrentEntities = bounded.CurrentEntities[:len(bounded.CurrentEntities)-1]
			bounded.MemoryRelations = filterActionMemoryRelations(bounded.MemoryRelations, bounded.CurrentEntities)
			bounded.ClaimEntityBindings = filterActionClaimBindings(bounded.ClaimEntityBindings, bounded.CurrentEntities, bounded.CurrentContext)
		case len(bounded.MemoryRelations) > 0:
			bounded.MemoryRelations = bounded.MemoryRelations[:len(bounded.MemoryRelations)-1]
		case len(bounded.ClaimEntityBindings) > 0:
			bounded.ClaimEntityBindings = bounded.ClaimEntityBindings[:len(bounded.ClaimEntityBindings)-1]
		case len(bounded.CurrentEntities) > 0:
			bounded.CurrentEntities = bounded.CurrentEntities[:len(bounded.CurrentEntities)-1]
			bounded.MemoryRelations = filterActionMemoryRelations(bounded.MemoryRelations, bounded.CurrentEntities)
			bounded.ClaimEntityBindings = filterActionClaimBindings(bounded.ClaimEntityBindings, bounded.CurrentEntities, bounded.CurrentContext)
		case len(bounded.CurrentContext) > 0:
			bounded.CurrentContext = bounded.CurrentContext[:len(bounded.CurrentContext)-1]
			bounded.ClaimEntityBindings = filterActionClaimBindings(bounded.ClaimEntityBindings, bounded.CurrentEntities, bounded.CurrentContext)
		case len(bounded.EvidenceRefs) > 20:
			bounded.EvidenceRefs = bounded.EvidenceRefs[:len(bounded.EvidenceRefs)/2]
		case len(bounded.EvidenceRefs) > 0:
			bounded.EvidenceRefs = bounded.EvidenceRefs[:len(bounded.EvidenceRefs)-1]
		case len(bounded.DegradationReasons) > 1:
			bounded.DegradationReasons = bounded.DegradationReasons[:len(bounded.DegradationReasons)-1]
		default:
			minimal := &RecordingDecisionRuntimeContext{
				ContextVersion: bounded.ContextVersion, CurrentContext: []RecordingDecisionRuntimeItem{},
				CurrentEntities: []CurrentMeetingEntity{}, MemoryRelations: []CurrentMeetingRelation{},
				ClaimEntityBindings: []CurrentMeetingBinding{}, BossCognition: []RecordingDecisionRuntimeItem{},
				BusinessMemory: []RecordingDecisionRuntimeItem{}, EnterpriseKnowledge: []RecordingDecisionRuntimeItem{},
				EvidenceRefs: []string{}, Degraded: true, DegradationReasons: []string{"action_context_size_limit_reached"},
			}
			return FormatRecordingDecisionRuntimeContext(minimal)
		}
		bounded.EvidenceRefs = rebuildActionEvidenceRefs(&bounded)
		formatted = FormatRecordingDecisionRuntimeContext(&bounded)
	}
	return formatted
}

func trimActionRuntimeItems(items []RecordingDecisionRuntimeItem, limit, contentLimit, evidenceLimit int) []RecordingDecisionRuntimeItem {
	result := append([]RecordingDecisionRuntimeItem{}, items...)
	if len(result) > limit {
		result = result[:limit]
	}
	for index := range result {
		result[index].AuditItemID = truncateActionText(strings.TrimSpace(result[index].AuditItemID), 120)
		result[index].SourceID = truncateActionText(strings.TrimSpace(result[index].SourceID), 120)
		result[index].SourceFileRef = truncateActionText(strings.TrimSpace(result[index].SourceFileRef), 40)
		result[index].SourceFile = truncateActionText(strings.TrimSpace(result[index].SourceFile), 120)
		result[index].Content = truncateActionText(strings.TrimSpace(result[index].Content), contentLimit)
		result[index].EvidenceRefs = trimActionStrings(result[index].EvidenceRefs, evidenceLimit, 100)
		result[index].StructuredLinks = trimActionStructuredLinks(result[index].StructuredLinks, result[index].EvidenceRefs)
	}
	return result
}

func trimActionCurrentEntities(items []CurrentMeetingEntity, limit int) []CurrentMeetingEntity {
	result := append([]CurrentMeetingEntity{}, items...)
	if len(result) > limit {
		result = result[:limit]
	}
	for index := range result {
		entity := &result[index]
		entity.TempID = truncateActionText(strings.TrimSpace(entity.TempID), 80)
		entity.EntityType = truncateActionText(strings.TrimSpace(entity.EntityType), 40)
		entity.Mention = truncateActionText(strings.TrimSpace(entity.Mention), 120)
		entity.CanonicalName = truncateActionText(strings.TrimSpace(entity.CanonicalName), 120)
		entity.IdentityStatus = truncateActionText(strings.TrimSpace(entity.IdentityStatus), 40)
		entity.IdentityPolicyClass = truncateActionText(strings.TrimSpace(entity.IdentityPolicyClass), 48)
		entity.Discriminator = truncateActionText(strings.TrimSpace(entity.Discriminator), 80)
		entity.EvidenceSegmentIDs = trimActionStrings(entity.EvidenceSegmentIDs, 4, 100)
	}
	return result
}

func trimActionMemoryRelations(items []CurrentMeetingRelation, limit int) []CurrentMeetingRelation {
	result := append([]CurrentMeetingRelation{}, items...)
	if len(result) > limit {
		result = result[:limit]
	}
	for index := range result {
		relation := &result[index]
		relation.FromTempID = truncateActionText(strings.TrimSpace(relation.FromTempID), 80)
		relation.RelationType = truncateActionText(strings.TrimSpace(relation.RelationType), 64)
		relation.ToTempID = truncateActionText(strings.TrimSpace(relation.ToTempID), 80)
		relation.EvidenceSegmentIDs = trimActionStrings(relation.EvidenceSegmentIDs, 4, 100)
	}
	return result
}

func trimActionClaimBindings(items []CurrentMeetingBinding, limit int) []CurrentMeetingBinding {
	result := append([]CurrentMeetingBinding{}, items...)
	if len(result) > limit {
		result = result[:limit]
	}
	for index := range result {
		binding := &result[index]
		binding.ClaimTempID = truncateActionText(strings.TrimSpace(binding.ClaimTempID), 80)
		binding.EntityTempID = truncateActionText(strings.TrimSpace(binding.EntityTempID), 80)
		binding.Role = truncateActionText(strings.TrimSpace(binding.Role), 64)
		binding.EvidenceSegmentIDs = trimActionStrings(binding.EvidenceSegmentIDs, 4, 100)
	}
	return result
}

func trimActionStrings(values []string, limit, itemLimit int) []string {
	result := firstStrings(values, limit)
	for index := range result {
		result[index] = truncateActionText(strings.TrimSpace(result[index]), itemLimit)
	}
	return result
}

func trimActionStructuredLinks(raw json.RawMessage, evidenceRefs []string) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	validated := validatedRecordingMemoryStructuredLinks(string(raw), evidenceRefs)
	if len(validated) == 0 {
		return nil
	}
	var links map[string][]json.RawMessage
	if err := json.Unmarshal(validated, &links); err != nil || len(links) == 0 {
		return nil
	}
	for key, rows := range links {
		limit := 8
		if key == "entity_refs" {
			limit = 24
		}
		if len(rows) > limit {
			links[key] = rows[:limit]
		}
	}
	if _, hasEntityRefs := links["entity_refs"]; hasEntityRefs {
		links["entity_refs"] = trimActionHistoricalEntityRefNames(links["entity_refs"])
	}
	for {
		if len(links["memory_relations"]) == 0 && len(links["claim_entity_bindings"]) == 0 {
			return nil
		}
		filterActionStructuredEntityRefs(links)
		encoded, err := json.Marshal(links)
		if err != nil {
			return nil
		}
		if len(encoded) <= 1800 {
			return json.RawMessage(encoded)
		}
		// 关系通常比角色绑定更容易通过正文理解，优先裁掉低优先级关系，
		// 并同步裁掉不再被引用的 entity_refs，避免留下悬空 temp_id。
		switch {
		case len(links["memory_relations"]) > 0:
			rows := links["memory_relations"]
			links["memory_relations"] = rows[:len(rows)-1]
		case len(links["claim_entity_bindings"]) > 0:
			rows := links["claim_entity_bindings"]
			links["claim_entity_bindings"] = rows[:len(rows)-1]
		default:
			return nil
		}
	}
}

func trimActionHistoricalEntityRefNames(rows []json.RawMessage) []json.RawMessage {
	result := make([]json.RawMessage, 0, len(rows))
	for _, raw := range rows {
		var row map[string]interface{}
		if err := json.Unmarshal(raw, &row); err != nil {
			continue
		}
		row["temp_id"] = strings.TrimSpace(stringValue(row["temp_id"]))
		row["entity_type"] = truncateActionText(strings.TrimSpace(stringValue(row["entity_type"])), 40)
		row["canonical_name"] = truncateActionText(strings.TrimSpace(stringValue(row["canonical_name"])), 120)
		row["identity_status"] = truncateActionText(strings.TrimSpace(stringValue(row["identity_status"])), 40)
		row["identity_policy_class"] = truncateActionText(strings.TrimSpace(stringValue(row["identity_policy_class"])), 48)
		encoded, err := json.Marshal(row)
		if err == nil {
			result = append(result, encoded)
		}
	}
	return result
}

func filterActionStructuredEntityRefs(links map[string][]json.RawMessage) {
	if _, exists := links["entity_refs"]; !exists {
		return
	}
	used := make(map[string]struct{})
	for _, raw := range links["memory_relations"] {
		var row map[string]interface{}
		if json.Unmarshal(raw, &row) != nil {
			continue
		}
		for _, key := range []string{"from_entity_temp_id", "to_entity_temp_id"} {
			if id := strings.TrimSpace(stringValue(row[key])); id != "" {
				used[id] = struct{}{}
			}
		}
	}
	for _, raw := range links["claim_entity_bindings"] {
		var row map[string]interface{}
		if json.Unmarshal(raw, &row) != nil {
			continue
		}
		if id := strings.TrimSpace(stringValue(row["entity_temp_id"])); id != "" {
			used[id] = struct{}{}
		}
	}
	filtered := make([]json.RawMessage, 0, len(links["entity_refs"]))
	for _, raw := range links["entity_refs"] {
		var row map[string]interface{}
		if json.Unmarshal(raw, &row) != nil {
			continue
		}
		if _, ok := used[strings.TrimSpace(stringValue(row["temp_id"]))]; ok {
			filtered = append(filtered, raw)
		}
	}
	links["entity_refs"] = filtered
}

func filterActionMemoryRelations(relations []CurrentMeetingRelation, entities []CurrentMeetingEntity) []CurrentMeetingRelation {
	known := make(map[string]struct{}, len(entities))
	for _, entity := range entities {
		known[entity.TempID] = struct{}{}
	}
	filtered := make([]CurrentMeetingRelation, 0, len(relations))
	for _, relation := range relations {
		_, fromOK := known[relation.FromTempID]
		_, toOK := known[relation.ToTempID]
		if fromOK && toOK {
			filtered = append(filtered, relation)
		}
	}
	return filtered
}

func filterActionClaimBindings(bindings []CurrentMeetingBinding, entities []CurrentMeetingEntity, claims []RecordingDecisionRuntimeItem) []CurrentMeetingBinding {
	knownEntities := make(map[string]struct{}, len(entities))
	for _, entity := range entities {
		knownEntities[entity.TempID] = struct{}{}
	}
	knownClaims := make(map[string]struct{}, len(claims))
	for _, claim := range claims {
		knownClaims[claim.SourceID] = struct{}{}
	}
	filtered := make([]CurrentMeetingBinding, 0, len(bindings))
	for _, binding := range bindings {
		_, entityOK := knownEntities[binding.EntityTempID]
		_, claimOK := knownClaims[binding.ClaimTempID]
		if entityOK && claimOK {
			filtered = append(filtered, binding)
		}
	}
	return filtered
}

func rebuildActionEvidenceRefs(runtime *RecordingDecisionRuntimeContext) []string {
	if runtime == nil {
		return []string{}
	}
	refs := make([]string, 0)
	seen := make(map[string]struct{})
	add := func(values []string) {
		for _, value := range values {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			if _, exists := seen[value]; exists {
				continue
			}
			seen[value] = struct{}{}
			refs = append(refs, value)
			if len(refs) >= 80 {
				return
			}
		}
	}
	for _, items := range [][]RecordingDecisionRuntimeItem{runtime.CurrentContext, runtime.BossCognition, runtime.BusinessMemory, runtime.EnterpriseKnowledge} {
		for _, item := range items {
			add(item.EvidenceRefs)
			if len(refs) >= 80 {
				return refs
			}
		}
	}
	for _, entity := range runtime.CurrentEntities {
		add(entity.EvidenceSegmentIDs)
		if len(refs) >= 80 {
			return refs
		}
	}
	for _, relation := range runtime.MemoryRelations {
		add(relation.EvidenceSegmentIDs)
		if len(refs) >= 80 {
			return refs
		}
	}
	for _, binding := range runtime.ClaimEntityBindings {
		add(binding.EvidenceSegmentIDs)
		if len(refs) >= 80 {
			return refs
		}
	}
	return refs
}

func firstStrings(values []string, limit int) []string {
	if len(values) == 0 {
		return []string{}
	}
	if limit > 0 && len(values) > limit {
		values = values[:limit]
	}
	return append([]string{}, values...)
}

func runeCount(value string) int {
	return len([]rune(value))
}
