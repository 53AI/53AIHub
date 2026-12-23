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
	"github.com/53AI/53AIHub/service/actionsystem"
	"gorm.io/gorm"
)

const (
	actionSourceConversationMessageLimit = 20
	actionSourceResultExcerptLimit       = 8000
)

type DetectActionOpportunitiesFromSourceRequest struct {
	SourceType string `json:"source_type" binding:"required"`
	SourceID   string `json:"source_id" binding:"required"`
}

type actionSourceContext struct {
	Input      actionsystem.DetectionInput
	SourceType string
	SourceID   string
	SourceRefs []*model.ActionSourceRefRecord
	Snapshot   InsightActionContextSnapshot
}

func (s *ActionRuntimeService) DetectActionOpportunitiesFromSource(ctx context.Context, eid, userID int64, req DetectActionOpportunitiesFromSourceRequest) ([]*ActionOpportunityView, error) {
	input, err := s.buildActionSourceContext(ctx, eid, userID, req.SourceType, req.SourceID)
	if err != nil {
		return nil, err
	}
	if existing, listErr := model.ListActionOpportunitiesForUser(ctx, eid, userID, input.Input.SourceType, input.Input.SourceID); listErr != nil {
		return nil, listErr
	} else if len(existing) > 0 {
		return s.opportunityViews(ctx, eid, existing)
	}
	return s.detectActionOpportunitiesFromInput(ctx, eid, userID, input.Input)
}

// actionOpportunityContextOnly 将已有个人、企业和历史信息明确标为辅助上下文，
// 不允许将这些信息提升为当前来源的事实证据。
func actionOpportunityContextOnly(background InsightBackground) string {
	var parts []string
	if info := strings.TrimSpace(background.PersonalInfo); info != "" {
		parts = append(parts, "<personal_background allowed_usage=\"context_only\">\n"+info+"\n</personal_background>")
	}
	if info := strings.TrimSpace(background.CompanyInfo); info != "" {
		parts = append(parts, "<company_background allowed_usage=\"context_only\">\n"+info+"\n</company_background>")
	}
	if info := strings.TrimSpace(background.HistoricalContext); info != "" {
		parts = append(parts, "<historical_background allowed_usage=\"evidence_only_if_source_verified\">\n"+info+"\n</historical_background>")
	}
	if info := strings.TrimSpace(background.ExternalConstraints); info != "" {
		parts = append(parts, "<user_constraints allowed_usage=\"context_only\">\n"+info+"\n</user_constraints>")
	}
	return strings.Join(parts, "\n\n")
}

var actionSmartMemorySectionLabels = map[string]struct{}{
	"基本信息":       {},
	"用户喜欢的名字或别名": {},
	"语言":         {},
	"一般位置/时区":    {},
	"工作与教育":      {},
	"当前和以往的职位":   {},
	"公司":         {},
}

// selectActionSmartMemory优先保留已生效的偏好/画像，再有限使用其他长期事实；
// 过滤被误存为事实的分类标题，并去重；不将智能记忆的归纳内容当作当前会议已验证的证据。
func selectActionSmartMemory(items []model.MemoryItem) string {
	var preferences, others []string
	for _, item := range items {
		fact := strings.TrimSpace(item.Fact)
		if fact == "" {
			continue
		}
		if _, isSectionLabel := actionSmartMemorySectionLabels[fact]; isSectionLabel {
			continue
		}
		provenance := "（系统归纳，待核实）"
		if item.Source == "user_input" || item.Source == "user_edit" {
			provenance = "（用户提供）"
		}
		entry := "- " + provenance + fact
		if item.Category == model.CategoryPreference || item.MemoryType == model.MemoryTypePreference || item.MemoryType == model.MemoryTypeProfile {
			preferences = append(preferences, entry)
		} else {
			others = append(others, entry)
		}
	}
	selected := make([]string, 0, len(preferences)+len(others))
	seen := make(map[string]struct{}, len(preferences)+len(others))
	for _, entry := range append(preferences, others...) {
		fact := strings.TrimPrefix(entry, "- ")
		fact = strings.TrimPrefix(fact, "（用户提供）")
		fact = strings.TrimPrefix(fact, "（系统归纳，待核实）")
		key := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(fact)), " "))
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		selected = append(selected, entry)
	}
	if len(selected) > 16 {
		selected = selected[:16]
	}
	return truncateActionText(strings.Join(selected, "\n"), 2800)
}

func loadActionSmartMemory(ctx context.Context, eid, userID int64) string {
	if eid <= 0 || userID <= 0 {
		return ""
	}
	memory, err := model.GetUserMemory(eid, userID)
	if err != nil {
		logger.Warnf(ctx, "【行动上下文】加载当前用户智能记忆失败 eid=%d userID=%d err=%v", eid, userID, err)
		return ""
	}
	if memory == nil {
		return ""
	}
	items, err := memory.GetSmartMemoryItems()
	if err != nil {
		logger.Warnf(ctx, "【行动上下文】解析用户智能记忆失败 eid=%d userID=%d err=%v", eid, userID, err)
		return ""
	}
	return selectActionSmartMemory(items)
}

func actionOpportunityPersonalizationContext(ctx context.Context, eid, userID int64, background InsightBackground) string {
	base := actionOpportunityContextOnly(background)
	memory := loadActionSmartMemory(ctx, eid, userID)
	if memory == "" {
		return base
	}
	if base != "" {
		base += "\n\n"
	}
	return base + "<user_long_term_memory allowed_usage=\"context_only\">\n来源为用户全局智能记忆，可能含模型归纳，不能冒充本次会议的事实证据：\n" + memory + "\n</user_long_term_memory>"
}

func actionOpportunityStableUserContext(ctx context.Context, eid, userID int64) string {
	personal := loadInsightPersonalContext(ctx, eid, userID, 0).formatted()
	enterprise, _ := model.GetEnterpriseByID(eid)
	return actionOpportunityPersonalizationContext(ctx, eid, userID, InsightBackground{PersonalInfo: personal, CompanyInfo: formatCompanyBackground(enterprise)})
}

func (s *ActionRuntimeService) detectActionOpportunitiesFromInput(ctx context.Context, eid, userID int64, input actionsystem.DetectionInput) ([]*ActionOpportunityView, error) {
	if strings.TrimSpace(input.ContextOnly) == "" {
		input.ContextOnly = actionOpportunityStableUserContext(ctx, eid, userID)
	}
	registry := actionCapabilityRegistry()
	config, err := model.ValidateOrCreateRecordingConfig(eid)
	if err != nil {
		return nil, err
	}
	if s.opportunityGenerator == nil {
		return nil, ErrActionOpportunityUnavailable
	}
	opportunities, err := s.opportunityGenerator.Generate(ctx, config, input, registry)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrActionOpportunityUnavailable, err)
	}
	for index := range opportunities {
		opportunities[index].SourceType = input.SourceType
		opportunities[index].SourceID = input.SourceID
		opportunities[index].SourceInsightID = input.SourceInsightID
		opportunities[index].SourceMeetingID = input.SourceMeetingID
		opportunities[index].InsightGeneration = input.InsightGeneration
		opportunities[index].SourceRefs = append([]actionsystem.SourceRef(nil), input.SourceRefs...)
		if len(opportunities[index].EvidenceRefs) == 0 {
			opportunities[index].EvidenceRefs = append([]actionsystem.EvidenceRef(nil), input.EvidenceRefs...)
		}
	}
	opportunities = actionsystem.ApplyOpportunityGates(opportunities, registry)
	views := make([]*ActionOpportunityView, 0, len(opportunities))
	for _, opportunity := range opportunities {
		id, idErr := model.GenerateActionOpportunityID()
		if idErr != nil {
			return nil, idErr
		}
		opportunity.ID = id
		aggregate := opportunityAggregate(eid, userID, opportunity)
		aggregate.Record.DetectionVersion = actionOpportunityDetectionVersion
		if err := model.CreateActionOpportunityAggregate(ctx, aggregate); err != nil {
			return nil, err
		}
		view, viewErr := s.actionOpportunityView(ctx, eid, aggregate)
		if viewErr != nil {
			return nil, viewErr
		}
		views = append(views, view)
	}
	return views, nil
}

func (s *ActionRuntimeService) buildActionSourceContext(ctx context.Context, eid, userID int64, sourceType, sourceID string) (*actionSourceContext, error) {
	sourceType = strings.TrimSpace(sourceType)
	sourceID = strings.TrimSpace(sourceID)
	switch sourceType {
	case model.SourceTypeConversation:
		conversationID, err := hashids.TryParseID(sourceID)
		if err != nil {
			return nil, ErrActionOpportunityNotFound
		}
		conversation, err := model.GetConversationByID(eid, userID, conversationID)
		if err != nil {
			if err == gorm.ErrRecordNotFound {
				return nil, ErrActionOpportunityNotFound
			}
			return nil, err
		}
		messages, err := model.GetRecentMessagesByConversationID(ctx, eid, conversationID, actionSourceConversationMessageLimit)
		if err != nil {
			return nil, err
		}
		contextText := formatConversationActionContext(conversation.Title, messages)
		if strings.TrimSpace(contextText) == "" {
			return nil, ErrActionOpportunityUnavailable
		}
		canonicalID := strconv.FormatInt(conversationID, 10)
		refs := []*model.ActionSourceRefRecord{{Role: model.ActionSourceRefRolePrimary, SourceType: model.SourceTypeConversation, CanonicalID: canonicalID}}
		input := actionsystem.DetectionInput{
			SourceType: model.SourceTypeConversation, SourceID: canonicalID, ContextLabel: "会话深聊结论",
			InsightSummary: contextText, MaterialContext: "仅包含该会话最近形成的约束、判断和待核对事项。",
			SourceRefs:   actionSourceRefsDomain(refs),
			EvidenceRefs: []actionsystem.EvidenceRef{{SourceType: model.SourceTypeConversation, SourceID: canonicalID, Excerpt: truncateActionText(contextText, maxOpportunityExcerpt)}},
		}
		return &actionSourceContext{Input: input, SourceType: sourceType, SourceID: canonicalID, SourceRefs: refs, Snapshot: InsightActionContextSnapshot{Version: 1, SourceType: model.SourceTypeConversation, SourceID: canonicalID, InsightSummary: contextText, ContextLabel: input.ContextLabel, SourceRefs: input.SourceRefs, EvidenceRefs: input.EvidenceRefs}}, nil
	case model.SourceTypeResult:
		result, err := model.GetActionResultAssetForUser(ctx, eid, userID, sourceID)
		if err != nil {
			if err == gorm.ErrRecordNotFound {
				return nil, ErrActionResultAssetNotFound
			}
			return nil, err
		}
		return buildResultActionSourceContext(ctx, eid, userID, result)
	default:
		return nil, ErrActionInvalidRequest
	}
}

func buildResultActionSourceContext(ctx context.Context, eid, userID int64, result *model.ActionResultAssetAggregate) (*actionSourceContext, error) {
	if result == nil || result.Record == nil || strings.TrimSpace(result.Record.ResultAssetID) == "" {
		return nil, ErrActionResultAssetNotFound
	}
	resultID := result.Record.ResultAssetID
	refs := []*model.ActionSourceRefRecord{{Role: model.ActionSourceRefRolePrimary, SourceType: model.SourceTypeResult, CanonicalID: resultID}}
	seen := map[string]struct{}{model.SourceTypeResult + ":" + resultID: {}}
	for _, ref := range result.SourceRefs {
		if ref == nil || strings.TrimSpace(ref.CanonicalID) == "" {
			continue
		}
		key := ref.SourceType + ":" + ref.CanonicalID
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		refs = append(refs, &model.ActionSourceRefRecord{Role: model.ActionSourceRefRoleRelated, SourceType: ref.SourceType, CanonicalID: ref.CanonicalID, SourceVersion: ref.SourceVersion})
	}
	content := strings.TrimSpace(string(result.Record.Summary))
	if spec, err := resultSpecFromRun(ctx, eid, result.Record.RunID); err == nil {
		if encoded, encodeErr := json.Marshal(spec.Spec); encodeErr == nil {
			content += "\n\nResultSpec：\n" + string(encoded)
		}
	} else if !errorsIsNotFound(err) {
		return nil, err
	}
	evidence := []actionsystem.EvidenceRef{{SourceType: model.SourceTypeResult, SourceID: resultID, Excerpt: truncateActionText(content, actionSourceResultExcerptLimit)}}
	for _, ref := range result.EvidenceRefs {
		if ref == nil || strings.TrimSpace(ref.SourceType) == "" || strings.TrimSpace(ref.SourceID) == "" {
			continue
		}
		evidence = append(evidence, actionsystem.EvidenceRef{SourceType: ref.SourceType, SourceID: ref.SourceID, SegmentID: ref.SegmentID, Excerpt: ref.Excerpt, Timestamp: ref.Timestamp, Position: ref.Position})
	}
	artifactIDs := make([]string, 0, len(result.Artifacts))
	for _, artifact := range result.Artifacts {
		if artifact == nil {
			continue
		}
		artifactIDs = append(artifactIDs, artifact.ArtifactID)
		evidence = append(evidence, actionsystem.EvidenceRef{SourceType: "artifact", SourceID: artifact.ArtifactID, Excerpt: artifact.ArtifactID})
	}
	input := actionsystem.DetectionInput{
		SourceType: model.SourceTypeResult, SourceID: resultID, ContextLabel: "已沉淀成果",
		InsightSummary:  truncateActionText(content, maxOpportunityExcerpt),
		MaterialContext: "成果 Artifact：" + strings.Join(artifactIDs, ", "),
		SourceRefs:      actionSourceRefsDomain(refs), EvidenceRefs: evidence,
	}
	return &actionSourceContext{Input: input, SourceType: model.SourceTypeResult, SourceID: resultID, SourceRefs: refs, Snapshot: InsightActionContextSnapshot{Version: 1, SourceType: model.SourceTypeResult, SourceID: resultID, InsightSummary: input.InsightSummary, ContextLabel: input.ContextLabel, SourceRefs: input.SourceRefs, EvidenceRefs: input.EvidenceRefs}}, nil
}

func errorsIsNotFound(err error) bool {
	return err == nil || err == gorm.ErrRecordNotFound
}

func formatConversationActionContext(title string, messages []*model.Message) string {
	var builder strings.Builder
	if strings.TrimSpace(title) != "" {
		builder.WriteString("会话标题：" + strings.TrimSpace(title) + "\n\n")
	}
	for index := len(messages) - 1; index >= 0; index-- {
		message := messages[index]
		if message == nil {
			continue
		}
		if text := strings.TrimSpace(message.Message); text != "" {
			builder.WriteString("用户：" + truncateActionText(text, 2500) + "\n")
		}
		if answer := strings.TrimSpace(message.Answer); answer != "" {
			builder.WriteString("二号位：" + truncateActionText(answer, 3500) + "\n")
		}
		if reasoning := strings.TrimSpace(message.ReasoningContent); reasoning != "" {
			builder.WriteString("判断依据：" + truncateActionText(reasoning, 1200) + "\n")
		}
		builder.WriteString("\n")
	}
	return strings.TrimSpace(builder.String())
}

// appendActionSpeakerBindingContext 只标注转写中已经确认绑定的人员身份；
// 它不改变原始纪要，也不推断此人就是行动受益者或负责人。

func appendActionSpeakerBindingContext(material string, participants []RecordingParticipant, selfContactID ...string) string {
	if len(participants) == 0 {
		return material
	}
	var builder strings.Builder
	builder.WriteString(strings.TrimSpace(material))
	builder.WriteString("\n\n<speaker_bindings usage=\"identity_only\" source=\"transcript_binding\">\n")
	builder.WriteString("当前录音转写已绑定的发言人（不代表行动负责人、受益人或上传者）：\n")
	for _, participant := range participants {
		if name := strings.TrimSpace(participant.Name); name != "" {
			if len(selfContactID) != 0 && selfContactID[0] != "" && participant.ContactID == selfContactID[0] {
				builder.WriteString("- " + name + "（本人，已确认人物身份）\n")
			} else {
				builder.WriteString("- " + name + "\n")
			}
		}
	}
	builder.WriteString("</speaker_bindings>")
	return builder.String()
}

func recordingActionMaterialContext(ctx context.Context, eid, userID int64, file *model.File, material string, writeSnapshots bool) (string, error) {
	participants, err := listFileParticipants(ctx, eid, []model.File{*file}, writeSnapshots)
	if err != nil {
		return "", err
	}
	self, err := GetRecordingSelfPerson(ctx, eid, userID)
	if err != nil {
		return "", err
	}
	selfHash := ""
	if self.EntityID > 0 {
		selfHash, err = hashids.Encode(self.EntityID)
		if err != nil {
			return "", err
		}
	}
	return appendActionSpeakerBindingContext(material, participants[file.ID], selfHash), nil
}

func (s *ActionRuntimeService) sourceContextForOpportunity(ctx context.Context, eid, userID int64, opportunity *model.ActionOpportunityAggregate) (*actionSourceContext, error) {
	if opportunity == nil || opportunity.Record == nil {
		return nil, ErrActionOpportunityNotFound
	}
	if opportunity.Record.SourceType == model.SourceTypeConversation || opportunity.Record.SourceType == model.SourceTypeResult {
		return s.buildActionSourceContext(ctx, eid, userID, opportunity.Record.SourceType, opportunity.Record.SourceID)
	}
	fileID, err := actionOpportunityFileID(ctx, opportunity.Record)
	if err != nil {
		return nil, ErrActionOpportunityNotFound
	}
	file, err := GetViewableRecordingFile(ctx, eid, userID, fileID)
	if err != nil {
		return nil, mapActionNotFound(err, ErrActionOpportunityNotFound)
	}
	if !file.IsRecordingOriginType() {
		return nil, ErrActionInsightNotReady
	}
	if file.InsightGeneration != opportunity.Record.InsightGeneration {
		return nil, ErrActionInsightChanged
	}
	insight, err := loadFormalInsightPageText(fileID)
	if err != nil {
		return nil, ErrActionInsightNotReady
	}
	background, err := GetInsightBackground(ctx, eid, userID, fileID)
	if err != nil {
		return nil, err
	}

	background.MaterialContext, err = recordingActionMaterialContext(ctx, eid, userID, file, background.MaterialContext, true)
	if err != nil {
		return nil, err
	}
	refs, err := model.ListActionSourceRefs(ctx, eid, model.ActionSourceParentOpportunity, opportunity.Record.OpportunityID)
	if err != nil {
		return nil, err
	}
	input := actionsystem.DetectionInput{
		SourceType: opportunity.Record.SourceType, SourceID: opportunity.Record.SourceID, ContextLabel: "会议洞察",
		SourceInsightID: opportunity.Record.SourceInsightID, SourceMeetingID: opportunity.Record.SourceMeetingID,
		InsightGeneration: file.InsightGeneration, InsightSummary: insight, MaterialContext: background.MaterialContext,
		SourceRefs: actionSourceRefsDomain(refs),
	}
	for _, evidence := range opportunity.EvidenceRefs {
		if evidence != nil {
			input.EvidenceRefs = append(input.EvidenceRefs, actionsystem.EvidenceRef{SourceType: evidence.SourceType, SourceID: evidence.SourceID, SegmentID: evidence.SegmentID, Excerpt: evidence.Excerpt, Timestamp: evidence.Timestamp, Position: evidence.Position})
		}
	}
	return &actionSourceContext{Input: input, SourceType: input.SourceType, SourceID: input.SourceID, SourceRefs: refs, Snapshot: InsightActionContextSnapshot{Version: 1, SourceType: model.SourceTypeInsight, SourceID: input.SourceID, SourceFileID: fileID, InsightGeneration: input.InsightGeneration, InsightSummary: input.InsightSummary, Background: *background, ContextLabel: input.ContextLabel, SourceRefs: input.SourceRefs, EvidenceRefs: input.EvidenceRefs}}, nil
}
