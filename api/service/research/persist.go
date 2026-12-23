package research

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ResearchRunCompletion is committed in the same transaction as the report,
// event and evidence records so a crash cannot leave a report attached to a
// permanently-running run.
type ResearchRunCompletion struct {
	AgentRunID     string
	ConversationID int64
	RequestID      string
	ContextHash    string
	SkillVersion   string
	DurationMs     int64
}

// persistResearchResult 返回 (reportID, newEventCount, error)。
// newEventCount 是跨报告去重后真正新增的事件数（!isExisting），用作主动推送的硬门槛判定依据。
func persistResearchResult(ctx context.Context, task *model.ResearchTaskRecord, run *model.ResearchRunRecord, result *ResearchResult, rawJSON string, completion ResearchRunCompletion) (string, int, error) {
	if task == nil || run == nil || result == nil {
		return "", 0, fmt.Errorf("research result persistence input is incomplete")
	}
	now := time.Now().UTC()
	reportID := uuid.NewString()
	title := task.Name + " · " + now.In(mustLoadLocation(task.Timezone)).Format("2006-01-02")
	if runes := []rune(title); len(runes) > 250 {
		title = string(runes[:250])
	}
	report := &model.ResearchReportRecord{
		ReportID:         reportID,
		TaskID:           task.ID,
		RunID:            run.RunID,
		Eid:              task.Eid,
		UserID:           task.UserID,
		Title:            title,
		ResearchStartAt:  parseRequiredRFC3339(result.ResearchWindow.Start),
		ResearchEndAt:    parseRequiredRFC3339(result.ResearchWindow.End),
		Timezone:         result.ResearchWindow.Timezone,
		RunStatus:        result.RunStatus,
		ExecutiveSummary: model.LongText(result.ExecutiveSummary),
		ReportMarkdown:   model.LongText(result.ReportMarkdown),
		ResultJSON:       model.LongText(rawJSON),
	}

	newEventCount := 0
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(report).Error; err != nil {
			return err
		}
		eventIDsBySource := make(map[string][]string, len(result.Evidence))
		for _, event := range result.Events {
			canonicalKey := CanonicalResearchEventKey(event)
			if canonicalKey == "" {
				return fmt.Errorf("could not compute canonical key for event %q", event.EventKey)
			}
			var existing model.ResearchEventRecord
			findErr := tx.Where("task_id = ? AND event_key = ?", task.ID, event.EventKey).First(&existing).Error
			if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
				return findErr
			}
			updateOfEventKey := ""
			if event.UpdateOfEventKey != nil {
				updateOfEventKey = strings.TrimSpace(*event.UpdateOfEventKey)
			}
			if updateOfEventKey != "" {
				var referenced model.ResearchEventRecord
				referenceErr := tx.Where("task_id = ? AND event_key = ?", task.ID, updateOfEventKey).First(&referenced).Error
				if errors.Is(referenceErr, gorm.ErrRecordNotFound) {
					referenceErr = tx.Where("task_id = ? AND update_of_event_key = ?", task.ID, updateOfEventKey).First(&referenced).Error
				}
				if errors.Is(referenceErr, gorm.ErrRecordNotFound) {
					// 模型可能编造不存在的前序事件键；不让一份报告因单个幻觉引用整批回滚。
					// 清掉引用后走 canonical 匹配：能匹配历史就作为增量更新，否则作为新事件入库。
					logger.Warnf(ctx, "【研究落库】事件 %s 引用了不存在的前序事件 %s，已降级为按内容匹配", event.EventKey, updateOfEventKey)
					updateOfEventKey = ""
					findErr = tx.Where("task_id = ? AND canonical_key = ?", task.ID, canonicalKey).First(&existing).Error
				} else if referenceErr != nil {
					return referenceErr
				} else {
					if findErr == nil && existing.EventID != referenced.EventID {
						return fmt.Errorf("event %q update_of_event_key %q points to a different event", event.EventKey, updateOfEventKey)
					}
					if errors.Is(findErr, gorm.ErrRecordNotFound) {
						existing = referenced
						findErr = nil
					}
				}
			} else if errors.Is(findErr, gorm.ErrRecordNotFound) {
				findErr = tx.Where("task_id = ? AND canonical_key = ?", task.ID, canonicalKey).First(&existing).Error
			}
			isExisting := findErr == nil
			if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
				return findErr
			}
			eventID := uuid.NewString()
			firstSeenAt := now.UnixMilli()
			persistedCanonicalKey := canonicalKey
			if isExisting {
				eventID = existing.EventID
				firstSeenAt = existing.FirstSeenAt
				if existing.CanonicalKey != "" {
					persistedCanonicalKey = existing.CanonicalKey
				}
			}
			changeType := event.ChangeType
			if isExisting && changeType == "new" {
				changeType = "update"
			}
			// 没有匹配到任何历史事件时就是新事件；模型误标的 update 不能保留（更新必须指向前序事件）。
			if !isExisting {
				changeType = "new"
			}
			entityNames, _ := json.Marshal(event.EntityNames)
			followUpSignals, _ := json.Marshal(event.FollowUpSignals)
			record := model.ResearchEventRecord{
				EventID:           eventID,
				TaskID:            task.ID,
				Eid:               task.Eid,
				CanonicalKey:      persistedCanonicalKey,
				EventKey:          event.EventKey,
				UpdateOfEventKey:  updateOfEventKey,
				Title:             event.Title,
				EntityNames:       model.LongText(entityNames),
				EventType:         event.EventType,
				EventTime:         parseOptionalISO8601(event.EventTime),
				FirstSeenAt:       firstSeenAt,
				LastSeenAt:        now.UnixMilli(),
				ChangeType:        changeType,
				FactStatus:        event.FactStatus,
				Importance:        event.Importance,
				FactSummary:       model.LongText(event.FactSummary),
				ImpactAnalysis:    model.LongText(event.ImpactAnalysis),
				RecommendedAction: model.LongText(event.RecommendedAction),
				FollowUpSignals:   model.LongText(followUpSignals),
				LastReportID:      reportID,
				Status:            "active",
			}
			if isExisting {
				if err := tx.Model(&existing).Updates(map[string]interface{}{
					"event_key": record.EventKey, "update_of_event_key": record.UpdateOfEventKey,
					"title": record.Title, "entity_names": record.EntityNames, "event_type": record.EventType,
					"event_time": record.EventTime, "last_seen_at": record.LastSeenAt, "change_type": record.ChangeType,
					"fact_status": record.FactStatus, "importance": record.Importance, "fact_summary": record.FactSummary,
					"impact_analysis": record.ImpactAnalysis, "recommended_action": record.RecommendedAction,
					"follow_up_signals": record.FollowUpSignals, "last_report_id": reportID,
					"status": "active", "updated_time": now.UnixMilli(),
				}).Error; err != nil {
					return err
				}
			} else if err := tx.Create(&record).Error; err != nil {
				return err
			}
			if !isExisting {
				newEventCount++
			}
			for _, sourceID := range event.SourceIDs {
				sourceID = strings.TrimSpace(sourceID)
				eventIDsBySource[sourceID] = appendUniqueString(eventIDsBySource[sourceID], eventID)
			}
		}

		for _, evidence := range result.Evidence {
			normalizedURL, err := NormalizeEvidenceURL(evidence.URL)
			if err != nil {
				return err
			}
			urlHash := sha256Hex(normalizedURL)
			eventIDs := eventIDsBySource[evidence.SourceID]
			if len(eventIDs) == 0 {
				eventIDs = []string{""}
			}
			for _, eventID := range eventIDs {
				record := model.ResearchEvidenceRecord{
					EvidenceID:        uuid.NewString(),
					TaskID:            task.ID,
					Eid:               task.Eid,
					EventID:           eventID,
					ReportID:          reportID,
					SourceID:          evidence.SourceID,
					URL:               evidence.URL,
					NormalizedURLHash: urlHash,
					Title:             evidence.Title,
					Publisher:         evidence.Publisher,
					PublishedAt:       parseOptionalISO8601(evidence.PublishedAt),
					RetrievedAt:       parseRequiredRFC3339(evidence.RetrievedAt),
					SourceType:        evidence.SourceType,
					EvidenceStatus:    evidence.EvidenceStatus,
					Excerpt:           model.LongText(evidence.Excerpt),
				}
				if err := tx.Clauses(clause.OnConflict{
					Columns: []clause.Column{
						{Name: "task_id"}, {Name: "report_id"}, {Name: "event_id"}, {Name: "normalized_url_hash"},
					},
					DoNothing: true,
				}).Create(&record).Error; err != nil {
					return err
				}
			}
		}

		finishedAt := time.Now().UTC().UnixMilli()
		runStatus := mapResearchRunStatus(result.RunStatus)
		skillVersion := completion.SkillVersion
		if skillVersion == "" {
			skillVersion = task.SkillVersion
		}
		runUpdate := tx.Model(&model.ResearchRunRecord{}).
			Where("run_id = ? AND status = ?", run.RunID, model.ResearchRunStatusRunning).
			Updates(map[string]interface{}{
				"status": runStatus, "completed_at": finishedAt, "duration_ms": completion.DurationMs,
				"agent_run_id": completion.AgentRunID, "conversation_id": completion.ConversationID,
				"request_id": completion.RequestID, "report_id": reportID, "context_hash": completion.ContextHash,
				"skill_version": skillVersion, "error_code": "", "error_message": "", "next_retry_at": 0, "updated_time": finishedAt,
			})
		if runUpdate.Error != nil {
			return runUpdate.Error
		}
		if runUpdate.RowsAffected != 1 {
			return fmt.Errorf("research run %q is not in running state", run.RunID)
		}
		taskUpdate := tx.Model(&model.ResearchTaskRecord{}).
			Where("id = ? AND eid = ?", task.ID, task.Eid).
			Updates(map[string]interface{}{
				"last_run_at": finishedAt, "last_run_status": runStatus, "updated_time": finishedAt,
			})
		if taskUpdate.Error != nil {
			return taskUpdate.Error
		}
		if taskUpdate.RowsAffected != 1 {
			return fmt.Errorf("research task %q no longer exists", task.TaskID)
		}
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	return reportID, newEventCount, nil
}

func appendUniqueString(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func parseRequiredRFC3339(value string) int64 {
	parsed, _ := time.Parse(time.RFC3339, value)
	return parsed.UTC().UnixMilli()
}

func mustLoadLocation(timezone string) *time.Location {
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return time.UTC
	}
	return location
}
