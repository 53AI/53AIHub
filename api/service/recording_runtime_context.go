package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/model"
)

const recordingDecisionContextAuditVersion = "v1.1"
const recordingDecisionRuntimeContextEnabledEnv = "RECORDING_DECISION_RUNTIME_CONTEXT_ENABLED"
const recordingEnterpriseKnowledgeLibraryIDsEnv = "RECORDING_ENTERPRISE_KNOWLEDGE_LIBRARY_IDS"
const recordingEnterpriseKnowledgeEnabledEnv = "RECORDING_ENTERPRISE_KNOWLEDGE_ENABLED"

func recordingDecisionRuntimeContextEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(recordingDecisionRuntimeContextEnabledEnv))) {
	case "1", "true", "on", "enabled", "yes":
		return true
	default:
		return false
	}
}

func recordingEnterpriseKnowledgeEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(recordingEnterpriseKnowledgeEnabledEnv))) {
	case "0", "false", "off", "disabled", "no":
		return false
	default:
		return true
	}
}

func enterpriseKnowledgeDegradationReason(enabled bool, libraryIDs []int64, scopeErr error, query string) string {
	switch {
	case !enabled:
		return "enterprise_knowledge_disabled"
	case scopeErr != nil:
		return "enterprise_knowledge_scope_invalid"
	case len(normalizePositiveInt64s(libraryIDs)) == 0:
		return "enterprise_knowledge_scope_missing"
	case strings.TrimSpace(query) == "":
		return "enterprise_knowledge_query_missing"
	default:
		return ""
	}
}

func recordingEnterpriseKnowledgeLibraryIDsFromEnv() ([]int64, error) {
	raw := strings.TrimSpace(os.Getenv(recordingEnterpriseKnowledgeLibraryIDsEnv))
	if raw == "" {
		return nil, nil
	}
	ids := make([]int64, 0)
	for _, value := range strings.Split(raw, ",") {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, numericErr := strconv.ParseInt(value, 10, 64); numericErr == nil || !hashids.IsValidHashid(value) {
			return nil, fmt.Errorf("enterprise knowledge library scope must use HashID")
		}
		id, err := hashids.Decode(value)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid enterprise knowledge library HashID")
		}
		ids = appendUniqueInt64s(ids, id)
	}
	return ids, nil
}

func appendUniqueInt64s(values []int64, value int64) []int64 {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func containsString(values []string, value string) bool {
	for _, existing := range values {
		if existing == value {
			return true
		}
	}
	return false
}

func recordingEnterpriseKnowledgeQuery(current *CurrentMeetingContext) string {
	if current == nil {
		return ""
	}
	parts := make([]string, 0, 10)
	entityCount := 0
	for _, entity := range current.Entities {
		name := firstNonEmptyString(entity.CanonicalName, entity.Mention)
		if name == "" {
			continue
		}
		switch entity.EntityType {
		case "person":
			if entity.IdentityStatus != "confirmed" && entity.IdentityStatus != "manual_confirmed" {
				continue
			}
		case "company":
			if IsGenericOrUnnamedCompany(name) {
				continue
			}
		case "matter":
			if isGenericRecordingMemoryName("matter", name) {
				continue
			}
		default:
			continue
		}
		parts = appendUniqueStrings(parts, name)
		entityCount++
		if entityCount >= 4 {
			break
		}
	}
	claimCount := 0
	for _, claim := range current.Claims {
		if content := strings.TrimSpace(claim.Content); content != "" {
			parts = appendUniqueStrings(parts, content)
			claimCount++
		}
		if claimCount >= 3 {
			break
		}
	}
	for _, topic := range current.Topics {
		parts = appendUniqueStrings(parts, topic)
		if len(parts) >= 10 {
			break
		}
	}
	query := strings.TrimSpace(strings.Join(parts, "；"))
	if runes := []rune(query); len(runes) > 1200 {
		query = string(runes[:1200])
	}
	return query
}

func appendRecordingEnterpriseKnowledgeToAudit(ctx context.Context, eid, userID int64, current *CurrentMeetingContext, audit *RecordingDecisionContextAuditPackage) ([]RecordingDecisionEnterpriseKnowledgeCandidate, []string) {
	if audit == nil {
		return nil, []string{"enterprise_knowledge_audit_missing"}
	}
	libraryIDs, scopeErr := recordingEnterpriseKnowledgeLibraryIDsFromEnv()
	query := recordingEnterpriseKnowledgeQuery(current)
	if reason := enterpriseKnowledgeDegradationReason(recordingEnterpriseKnowledgeEnabled(), libraryIDs, scopeErr, query); reason != "" {
		audit.OmittedReasons = appendUniqueStrings(audit.OmittedReasons, reason)
		return nil, []string{reason}
	}
	candidates, omitted, searchErr := SearchRecordingEnterpriseKnowledge(ctx, RecordingEnterpriseKnowledgeSearchRequest{
		EID: eid, UserID: userID, Query: query, LibraryIDs: libraryIDs, TopK: 5,
	})
	audit.OmittedReasons = appendUniqueStrings(audit.OmittedReasons, omitted...)
	if searchErr != nil {
		audit.OmittedReasons = appendUniqueStrings(audit.OmittedReasons, "enterprise_knowledge_search_failed")
		omitted = appendUniqueStrings(omitted, "enterprise_knowledge_search_failed")
		return candidates, omitted
	}
	if appendErr := AppendEnterpriseKnowledgeCandidates(audit, candidates); appendErr != nil {
		audit.OmittedReasons = appendUniqueStrings(audit.OmittedReasons, "enterprise_knowledge_adapt_failed")
		omitted = appendUniqueStrings(omitted, "enterprise_knowledge_adapt_failed")
	}
	return candidates, omitted
}

type RecordingDecisionContextAuditPackage struct {
	PackageVersion      string                        `json:"package_version"`
	Request             RecordingDecisionAuditRequest `json:"request_context"`
	Items               []RecordingDecisionAuditItem  `json:"items"`
	CurrentEntities     []CurrentMeetingEntity        `json:"current_entities,omitempty"`
	MemoryRelations     []CurrentMeetingRelation      `json:"memory_relations,omitempty"`
	ClaimEntityBindings []CurrentMeetingBinding       `json:"claim_entity_bindings,omitempty"`
	OmittedReasons      []string                      `json:"omitted_reasons,omitempty"`
}

type RecordingDecisionAuditRequest struct {
	EnterpriseID string   `json:"enterprise_id"`
	UserID       string   `json:"user_id"`
	FileID       string   `json:"file_id"`
	Generation   int64    `json:"generation"`
	Scene        string   `json:"primary_scene,omitempty"`
	Domains      []string `json:"secondary_domains,omitempty"`
	Topics       []string `json:"topics,omitempty"`
}

type RecordingDecisionAuditItem struct {
	AuditItemID     string          `json:"audit_item_id"`
	SourceKind      string          `json:"source_kind"`
	SourceID        string          `json:"source_id"`
	SourceFileRef   string          `json:"source_file_ref,omitempty"`
	SourceFile      string          `json:"source_file,omitempty"`
	Content         string          `json:"content"`
	EvidenceRefs    []string        `json:"evidence_refs,omitempty"`
	StructuredLinks json.RawMessage `json:"structured_links,omitempty" swaggertype:"string"`
	PermissionScope string          `json:"permission_scope"`
	RetrievalReason string          `json:"retrieval_reason"`
	Selected        bool            `json:"selected"`
	OmittedReason   string          `json:"omitted_reason,omitempty"`
}

// RecordingDecisionEnterpriseKnowledgeCandidate is the already-authorized
// projection returned by the existing RAG layer. This adapter deliberately
// does not query storage or make permission decisions from caller input.
type RecordingDecisionEnterpriseKnowledgeCandidate struct {
	ChunkID         string
	Content         string
	EvidenceRefs    []string
	PermissionScope string
	RetrievalReason string
	Authorized      bool
}

type RecordingDecisionRuntimeContext struct {
	ContextVersion      string                         `json:"context_version"`
	CurrentContext      []RecordingDecisionRuntimeItem `json:"current_context"`
	CurrentEntities     []CurrentMeetingEntity         `json:"current_entities"`
	MemoryRelations     []CurrentMeetingRelation       `json:"memory_relations"`
	ClaimEntityBindings []CurrentMeetingBinding        `json:"claim_entity_bindings"`
	BossCognition       []RecordingDecisionRuntimeItem `json:"boss_cognition"`
	BusinessMemory      []RecordingDecisionRuntimeItem `json:"business_memory"`
	EnterpriseKnowledge []RecordingDecisionRuntimeItem `json:"enterprise_knowledge"`
	EvidenceRefs        []string                       `json:"evidence_refs"`
	Degraded            bool                           `json:"degraded"`
	DegradationReasons  []string                       `json:"degradation_reasons,omitempty"`
}

type RecordingDecisionRuntimeItem struct {
	AuditItemID     string          `json:"audit_item_id"`
	SourceID        string          `json:"source_id"`
	SourceFileRef   string          `json:"source_file_ref,omitempty"`
	SourceFile      string          `json:"source_file,omitempty"`
	Content         string          `json:"content"`
	EvidenceRefs    []string        `json:"evidence_refs,omitempty"`
	StructuredLinks json.RawMessage `json:"structured_links,omitempty" swaggertype:"string"`
}
type RecordingDecisionQueryPlanInput struct {
	Question string
	UserID   int64
	NowUnix  int64
	Current  *CurrentMeetingContext
}

type RecordingDecisionQueryPlan struct {
	Version       string   `json:"version"`
	Question      string   `json:"question,omitempty"`
	ClaimAnchors  []string `json:"claim_anchors,omitempty"`
	EntityAnchors []string `json:"entity_anchors,omitempty"`
	Scene         string   `json:"primary_scene,omitempty"`
	Domains       []string `json:"secondary_domains,omitempty"`
	Topics        []string `json:"topics,omitempty"`
	Priority      []string `json:"priority"`
	Reasons       []string `json:"reasons,omitempty"`
	Degraded      bool     `json:"degraded"`
	DegradeReason string   `json:"degrade_reason,omitempty"`
}

// BuildRecordingDecisionQueryPlan only plans bounded lookup anchors. It does
// not query storage and never promotes user profile fields to cognition.
func BuildRecordingDecisionQueryPlan(input RecordingDecisionQueryPlanInput) RecordingDecisionQueryPlan {
	plan := RecordingDecisionQueryPlan{Version: recordingDecisionContextAuditVersion, Question: strings.TrimSpace(input.Question), Priority: []string{"current_claims", "current_entities", "boss_cognition", "business_memory", "enterprise_knowledge"}}
	if input.Current == nil {
		plan.Degraded = true
		plan.DegradeReason = "current_context_unavailable"
		plan.Reasons = []string{"仅保留问题锚点，禁止用历史数据补写当前事实"}
		return plan
	}
	plan.Scene = strings.TrimSpace(input.Current.PrimaryScene)
	plan.Domains = sortedUniqueStrings(input.Current.SecondaryDomains)
	plan.Topics = sortedUniqueStrings(input.Current.Topics)
	for _, claim := range input.Current.Claims {
		if content := strings.TrimSpace(claim.Content); content != "" {
			plan.ClaimAnchors = appendUniqueStrings(plan.ClaimAnchors, content)
		}
	}
	plan.EntityAnchors = input.Current.RecallEntityNames()
	if len(plan.ClaimAnchors) == 0 && len(plan.EntityAnchors) == 0 && plan.Question == "" {
		plan.Degraded = true
		plan.DegradeReason = "no_recall_anchor"
		plan.Reasons = append(plan.Reasons, "当前上下文和问题均无可用锚点")
	} else {
		plan.Reasons = append(plan.Reasons, "current_claims_and_evidence_first")
	}
	if plan.Scene == "" && len(plan.Domains) == 0 && len(plan.Topics) == 0 {
		plan.Reasons = append(plan.Reasons, "scene_domain_topic_low_confidence")
	}
	return plan
}

func sortedUniqueStrings(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			result = appendUniqueStrings(result, value)
		}
	}
	sort.Strings(result)
	return result
}

// BuildRecordingDecisionContextAuditPackage converts the current context result
// into an auditable, string-ID boundary. It reuses already filtered data and
// does not perform another query or inference pass.
func BuildRecordingDecisionContextAuditPackage(eid, userID, fileID int64, result *RecordingDecisionContextResult) (*RecordingDecisionContextAuditPackage, error) {
	if result == nil || result.Public == nil {
		return nil, fmt.Errorf("recording decision context result is nil")
	}
	request := RecordingDecisionAuditRequest{
		EnterpriseID: strconv.FormatInt(eid, 10), UserID: strconv.FormatInt(userID, 10), FileID: strconv.FormatInt(fileID, 10),
		Generation: result.Public.CurrentContext.Generation, Scene: result.Public.CurrentContext.PrimaryScene,
		Domains: append([]string{}, result.Public.CurrentContext.SecondaryDomains...), Topics: append([]string{}, result.Public.CurrentContext.Topics...),
	}
	audit := &RecordingDecisionContextAuditPackage{
		PackageVersion: recordingDecisionContextAuditVersion, Request: request, Items: []RecordingDecisionAuditItem{},
		CurrentEntities:     append([]CurrentMeetingEntity{}, result.Public.CurrentContext.Entities...),
		MemoryRelations:     append([]CurrentMeetingRelation{}, result.Public.CurrentContext.Relations...),
		ClaimEntityBindings: append([]CurrentMeetingBinding{}, result.Public.CurrentContext.ClaimEntityBindings...),
		OmittedReasons:      append([]string{}, result.OmittedReasons...),
	}
	for _, claim := range result.Public.CurrentContext.Claims {
		audit.Items = append(audit.Items, RecordingDecisionAuditItem{AuditItemID: "current:claim:" + claim.TempID, SourceKind: "current_context", SourceID: claim.TempID, Content: claim.Content, EvidenceRefs: append([]string{}, claim.EvidenceSegmentIDs...), PermissionScope: request.EnterpriseID + ":" + request.UserID, RetrievalReason: "current_context", Selected: true})
	}
	if result.Cognitions != nil {
		for _, cognition := range append(append(append([]RecordingCognitionContextItem{}, result.Cognitions.Core...), result.Cognitions.Situational...), result.Cognitions.Conflicts...) {
			kind := "boss_cognition"
			encodedID, err := hashids.Encode(cognition.ID)
			if err != nil {
				return nil, fmt.Errorf("encode cognition id: %w", err)
			}
			audit.Items = append(audit.Items, RecordingDecisionAuditItem{AuditItemID: kind + ":" + encodedID, SourceKind: kind, SourceID: encodedID, Content: cognition.Statement, PermissionScope: request.EnterpriseID + ":" + request.UserID, RetrievalReason: cognition.RetrievalReason, Selected: true})
		}
	}
	for _, memory := range result.Public.BusinessMemory.Items {
		encodedID := ""
		var err error
		if memory.MemoryID < 0 {
			// Entity facts use a negative in-memory sentinel so they cannot
			// collide with positive Claim IDs. Encode the underlying fact ID
			// positively and keep the source kind in the opaque identifier.
			encodedID, err = hashids.Encode(-memory.MemoryID)
			if err == nil {
				encodedID = "entity_fact:" + encodedID
			}
		} else {
			encodedID, err = hashids.Encode(memory.MemoryID)
		}
		if err != nil {
			return nil, fmt.Errorf("encode memory id: %w", err)
		}
		sourceFileRef := ""
		if memory.SourceFileID > 0 {
			sourceFileRef, err = hashids.Encode(memory.SourceFileID)
			if err != nil {
				return nil, fmt.Errorf("encode memory source file id: %w", err)
			}
		}
		sourceFile := strings.TrimSpace(memory.SourceFile)
		if sourceFile != "" {
			sourceFile = path.Base(strings.ReplaceAll(sourceFile, "\\", "/"))
		}
		audit.Items = append(audit.Items, RecordingDecisionAuditItem{
			AuditItemID: "business_memory:" + encodedID, SourceKind: "business_memory", SourceID: encodedID,
			SourceFileRef: sourceFileRef, SourceFile: sourceFile,
			Content: memory.Content, EvidenceRefs: append([]string{}, memory.SourceSegmentIDs...),
			StructuredLinks: validatedRecordingMemoryStructuredLinks(memory.StructuredLinks, memory.SourceSegmentIDs),
			PermissionScope: request.EnterpriseID + ":" + request.UserID, RetrievalReason: "history_recall", Selected: true,
		})
	}
	return audit, nil
}

func intersectActionMemoryEvidenceSegments(values, allowed []string) []string {
	known := make(map[string]struct{}, len(allowed))
	for _, value := range allowed {
		if value = strings.TrimSpace(value); value != "" {
			known[value] = struct{}{}
		}
	}
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := known[value]; !ok {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func validatedRecordingMemoryStructuredLinks(value string, sourceSegments []string) json.RawMessage {
	value = strings.TrimSpace(value)
	if value == "" || value == "{}" || len(sourceSegments) == 0 {
		return nil
	}
	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(value), &payload); err != nil {
		return nil
	}
	rawEntityRefs, exists := payload["entity_refs"]
	if !exists {
		// Temp IDs without their source-meeting entity names are not useful or
		// safe runtime context. Action can rehydrate legacy links before this gate.
		return nil
	}
	entityRefs := make(map[string]map[string]interface{})
	entityTypes := make(map[string]string)
	duplicateRefs := make(map[string]struct{})
	for _, raw := range interfaceSlice(rawEntityRefs) {
		row, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		tempID := strings.TrimSpace(stringValue(row["temp_id"]))
		entityType := strings.ToLower(strings.TrimSpace(stringValue(row["entity_type"])))
		canonicalName := strings.TrimSpace(stringValue(row["canonical_name"]))
		if tempID == "" || canonicalName == "" || len([]rune(tempID)) > 80 {
			continue
		}
		if _, ok := model.RecordingMemoryEntitySchemas[entityType]; !ok {
			continue
		}
		if _, duplicated := duplicateRefs[tempID]; duplicated {
			continue
		}
		if _, seen := entityRefs[tempID]; seen {
			delete(entityRefs, tempID)
			delete(entityTypes, tempID)
			duplicateRefs[tempID] = struct{}{}
			continue
		}
		if entityType == "person" && isGeneratedSpeakerLabel(canonicalName) {
			continue
		}
		identityStatus := strings.ToLower(strings.TrimSpace(stringValue(row["identity_status"])))
		switch identityStatus {
		case "candidate", "confirmed", "manual_confirmed", "unresolved", "unconfirmed", "mention_only", "unknown":
		default:
			identityStatus = "unknown"
		}
		entityRefs[tempID] = map[string]interface{}{
			"temp_id": tempID, "entity_type": entityType, "canonical_name": truncateRunes(canonicalName, 119),
			"identity_status":       truncateRunes(identityStatus, 40),
			"identity_policy_class": normalizeRecordingIdentityPolicyClass(stringValue(row["identity_policy_class"])),
		}
		entityTypes[tempID] = entityType
	}
	if len(entityRefs) == 0 {
		return nil
	}

	usedEntityIDs := make([]string, 0)
	seenEntityIDs := make(map[string]struct{})
	addEntityID := func(id string) {
		if _, exists := seenEntityIDs[id]; exists {
			return
		}
		seenEntityIDs[id] = struct{}{}
		usedEntityIDs = append(usedEntityIDs, id)
	}

	links := make(map[string]interface{}, 3)
	relations := make([]interface{}, 0)
	for _, raw := range interfaceSlice(payload["memory_relations"]) {
		row, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		fromID := firstNonEmptyString(stringValue(row["from_entity_temp_id"]), stringValue(row["from_temp_id"]))
		toID := firstNonEmptyString(stringValue(row["to_entity_temp_id"]), stringValue(row["to_temp_id"]))
		relationType := strings.TrimSpace(stringValue(row["relation_type"]))
		segments := firstStrings(intersectActionMemoryEvidenceSegments(memorySourceSegmentIDs(row["source_segment_ids"]), sourceSegments), 4)
		if fromID == "" || toID == "" || fromID == toID || entityRefs[fromID] == nil || entityRefs[toID] == nil ||
			!isAllowedRecordingMemoryRelationType(relationType) ||
			!isAllowedRecordingMemoryRelationForEntityTypes(relationType, entityTypes[fromID], entityTypes[toID]) ||
			len(segments) == 0 {
			continue
		}
		sanitized := map[string]interface{}{
			"from_entity_temp_id": fromID, "to_entity_temp_id": toID,
			"relation_type": relationType, "source_segment_ids": segments,
		}
		if rawConfidence, exists := row["confidence"]; exists {
			confidence, ok := rawConfidence.(float64)
			if !ok || confidence < 0 || confidence > 1 {
				continue
			}
			sanitized["confidence"] = confidence
		}
		relations = append(relations, sanitized)
		addEntityID(fromID)
		addEntityID(toID)
	}
	if len(relations) > 0 {
		links["memory_relations"] = relations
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
		segments := firstStrings(intersectActionMemoryEvidenceSegments(memorySourceSegmentIDs(row["source_segment_ids"]), sourceSegments), 4)
		if claimID == "" || entityID == "" || entityRefs[entityID] == nil ||
			!isAllowedRecordingMemoryBindingRole(role) ||
			!isAllowedRecordingMemoryBindingRoleForEntityType(role, entityTypes[entityID]) || len(segments) == 0 {
			continue
		}
		bindings = append(bindings, map[string]interface{}{
			"claim_temp_id": claimID, "entity_temp_id": entityID,
			"role": role, "source_segment_ids": segments,
		})
		addEntityID(entityID)
	}
	if len(bindings) > 0 {
		links["claim_entity_bindings"] = bindings
	}
	if len(usedEntityIDs) == 0 {
		return nil
	}
	resolved := make([]interface{}, 0, len(usedEntityIDs))
	for _, id := range usedEntityIDs {
		resolved = append(resolved, entityRefs[id])
	}
	links["entity_refs"] = resolved
	encoded, err := json.Marshal(links)
	if err != nil {
		return nil
	}
	return json.RawMessage(encoded)
}

// AppendEnterpriseKnowledgeCandidates adds only candidates that the RAG layer
// has already authorized. Unauthorized candidates are represented as omission
// reasons so evaluation can distinguish no-hit from permission filtering.
func AppendEnterpriseKnowledgeCandidates(audit *RecordingDecisionContextAuditPackage, candidates []RecordingDecisionEnterpriseKnowledgeCandidate) error {
	if audit == nil {
		return fmt.Errorf("recording decision audit package is nil")
	}
	for _, candidate := range candidates {
		if candidate.ChunkID == "" {
			return fmt.Errorf("enterprise knowledge candidate is missing chunk id")
		}
		if !candidate.Authorized {
			audit.OmittedReasons = append(audit.OmittedReasons, "enterprise_knowledge_permission_filtered:"+candidate.ChunkID)
			continue
		}
		audit.Items = append(audit.Items, RecordingDecisionAuditItem{
			AuditItemID: "enterprise_knowledge:" + candidate.ChunkID, SourceKind: "enterprise_knowledge", SourceID: candidate.ChunkID,
			Content: candidate.Content, EvidenceRefs: append([]string{}, candidate.EvidenceRefs...), PermissionScope: candidate.PermissionScope,
			RetrievalReason: candidate.RetrievalReason, Selected: true,
		})
	}
	return nil
}

// CompileRecordingDecisionRuntimeContext is a pure deterministic projection of
// selected Audit items. It cannot invent records and never accesses storage.
func CompileRecordingDecisionRuntimeContext(audit *RecordingDecisionContextAuditPackage) (*RecordingDecisionRuntimeContext, error) {
	if audit == nil {
		return nil, fmt.Errorf("recording decision audit package is nil")
	}
	items := append([]RecordingDecisionAuditItem{}, audit.Items...)
	// SourceKind 决定上下文分层；同一来源内部保留上游召回顺序，
	// 尤其不能按 HashID 排序，否则会破坏历史记忆/知识库的相关性排序。
	sort.SliceStable(items, func(i, j int) bool {
		return runtimeSourceOrder(items[i].SourceKind) < runtimeSourceOrder(items[j].SourceKind)
	})
	runtime := &RecordingDecisionRuntimeContext{
		ContextVersion: recordingDecisionContextAuditVersion,
		CurrentContext: []RecordingDecisionRuntimeItem{}, CurrentEntities: append([]CurrentMeetingEntity{}, audit.CurrentEntities...),
		MemoryRelations: append([]CurrentMeetingRelation{}, audit.MemoryRelations...), ClaimEntityBindings: append([]CurrentMeetingBinding{}, audit.ClaimEntityBindings...),
		BossCognition: []RecordingDecisionRuntimeItem{}, BusinessMemory: []RecordingDecisionRuntimeItem{},
		EnterpriseKnowledge: []RecordingDecisionRuntimeItem{}, EvidenceRefs: []string{}, DegradationReasons: []string{},
	}
	for _, reason := range audit.OmittedReasons {
		reason = strings.TrimSpace(reason)
		if reason != "" && !containsString(runtime.DegradationReasons, reason) {
			runtime.DegradationReasons = append(runtime.DegradationReasons, reason)
		}
	}
	sort.Strings(runtime.DegradationReasons)
	runtime.Degraded = len(runtime.DegradationReasons) > 0
	seenEvidence := map[string]struct{}{}
	for _, item := range items {
		if !item.Selected {
			continue
		}
		if item.AuditItemID == "" || item.SourceKind == "" {
			return nil, fmt.Errorf("selected audit item is missing identity")
		}
		runtimeItem := RecordingDecisionRuntimeItem{
			AuditItemID: item.AuditItemID, SourceID: item.SourceID,
			SourceFileRef: item.SourceFileRef, SourceFile: item.SourceFile, Content: item.Content,
			EvidenceRefs: append([]string{}, item.EvidenceRefs...), StructuredLinks: append(json.RawMessage{}, item.StructuredLinks...),
		}
		switch item.SourceKind {
		case "current_context":
			runtime.CurrentContext = append(runtime.CurrentContext, runtimeItem)
		case "boss_cognition":
			runtime.BossCognition = append(runtime.BossCognition, runtimeItem)
		case "business_memory":
			runtime.BusinessMemory = append(runtime.BusinessMemory, runtimeItem)
		case "enterprise_knowledge":
			runtime.EnterpriseKnowledge = append(runtime.EnterpriseKnowledge, runtimeItem)
		default:
			return nil, fmt.Errorf("unsupported selected audit source %q", item.SourceKind)
		}
		for _, evidence := range item.EvidenceRefs {
			if _, exists := seenEvidence[evidence]; !exists {
				seenEvidence[evidence] = struct{}{}
				runtime.EvidenceRefs = append(runtime.EvidenceRefs, evidence)
			}
		}
	}
	return runtime, nil
}

func runtimeSourceOrder(source string) int {
	switch source {
	case "current_context":
		return 1
	case "boss_cognition":
		return 2
	case "business_memory":
		return 3
	case "enterprise_knowledge":
		return 4
	default:
		return 99
	}
}

func FormatRecordingDecisionRuntimeContext(runtime *RecordingDecisionRuntimeContext) string {
	if runtime == nil {
		return ""
	}
	encoded, err := json.Marshal(runtime)
	if err != nil {
		return ""
	}
	return "<decision_runtime_context>\n" +
		"以下是已按证据校验的结构化上下文：current_entities 用 temp_id 定义当前会议实体，身份可信度需结合 identity_status、identity_policy_class 和 evidence_segment_ids 判断；memory_relations 表示当前会议实体关系；claim_entity_bindings 将当前决策、承诺、风险等主张绑定到实体及角色；business_memory[].structured_links.entity_refs 将历史 temp_id 映射到该历史会议中的实体名称与身份状态，memory_relations 和 claim_entity_bindings 只在其所属历史记忆内有效。历史人物身份未达到 confirmed/manual_confirmed 时，只能作为该次会议中的局部提及理解，不得映射为其他会议中的同一人物，也不得据此认定为已确认的现实责任人。不得跨记忆外推关系，也不得仅凭关系推断未明确的责任或承诺。\n" +
		string(encoded) + "\n</decision_runtime_context>"
}
