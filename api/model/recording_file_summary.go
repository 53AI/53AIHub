package model

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"gorm.io/gorm"
)

const (
	RecordingFileSummaryTemplateClientTranscript  int64 = -4
	RecordingParseTypeClientFallback                    = "client_fallback"
	RecordingTranscriptionSourceServerASR               = "server_asr"
	RecordingTranscriptionSourceClientFallback          = "client_fallback"
	RecordingTranscriptionSourceClientProvisional       = "client_provisional"
)

type RecordingFileSummary struct {
	ID               int64    `json:"id" gorm:"primaryKey;autoIncrement"`
	FileID           int64    `json:"file_id" gorm:"not null;index:idx_recording_file_summaries_file_template,priority:1"`
	TemplateID       int64    `json:"template_id" gorm:"not null;index:idx_recording_file_summaries_file_template,priority:2"`
	TemplateName     string   `json:"template_name" gorm:"not null"`
	InferenceModelID int64    `json:"inference_model_id" gorm:"not null"`
	SummaryContent   LongText `json:"summary_content" gorm:"not null"`
	Status           string   `json:"status" gorm:"not null;default:pending;size:32"`
	BaseModel
}

func CreateRecordingFileSummary(s *RecordingFileSummary) error {
	return DB.Create(s).Error
}

func UpdateRecordingFileSummary(s *RecordingFileSummary) error {
	return DB.Save(s).Error
}

func DeleteRecordingFileSummary(id int64) error {
	return DB.Where("id = ?", id).Delete(&RecordingFileSummary{}).Error
}

func GetRecordingFileSummaryByID(id int64) (*RecordingFileSummary, error) {
	var s RecordingFileSummary
	err := DB.Where("id = ?", id).First(&s).Error
	return &s, err
}

func GetRecordingFileSummariesByFileID(fileID int64) ([]RecordingFileSummary, error) {
	var summaries []RecordingFileSummary
	err := DB.Where("file_id = ?", fileID).Order("id ASC").Find(&summaries).Error
	return summaries, err
}

func GetSummaryByTemplateID(fileID, templateID int64) (*RecordingFileSummary, error) {
	var summary RecordingFileSummary
	err := DB.Where("file_id = ? AND template_id = ?", fileID, templateID).First(&summary).Error
	if err != nil {
		return nil, err
	}
	return &summary, nil
}

func HasTranscriptSummary(fileID int64) bool {
	var count int64
	DB.Model(&RecordingFileSummary{}).
		Where("file_id = ? AND template_id = -1", fileID).Count(&count)
	return count > 0
}

// SaveRecordingClientTranscriptCandidate persists the local ASR result separately
// from the final ASR snapshot so a later server retry can still take precedence.
func SaveRecordingClientTranscriptCandidate(ctx context.Context, eid, fileID int64, content string) error {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var file File
		if err := tx.Select("id", "eid", "cleaning_rule_info").Where("eid = ? AND id = ?", eid, fileID).First(&file).Error; err != nil {
			return err
		}

		var summary RecordingFileSummary
		err := tx.Where("file_id = ? AND template_id = ?", fileID, RecordingFileSummaryTemplateClientTranscript).First(&summary).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			summary = RecordingFileSummary{
				FileID:         fileID,
				TemplateID:     RecordingFileSummaryTemplateClientTranscript,
				TemplateName:   "客户端转写候选",
				SummaryContent: LongText(content),
				Status:         "pending",
			}
			if err := tx.Create(&summary).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if err := tx.Model(&summary).Updates(map[string]interface{}{
			"template_name":   "客户端转写候选",
			"summary_content": LongText(content),
			"status":          "pending",
		}).Error; err != nil {
			return err
		}

		info := map[string]interface{}{}
		if file.CleaningRuleInfo != "" {
			_ = json.Unmarshal([]byte(file.CleaningRuleInfo), &info)
		}
		if info == nil {
			info = map[string]interface{}{}
		}
		info["transcription_source"] = RecordingTranscriptionSourceClientProvisional
		data, err := json.Marshal(info)
		if err != nil {
			return err
		}
		return tx.Model(&File{}).Where("eid = ? AND id = ?", eid, fileID).Update("cleaning_rule_info", string(data)).Error
	})

}

// GetRecordingClientTranscriptCandidate reads the per-file candidate first and
// falls back to the originating live recording job while its finalize is in flight.
func GetRecordingClientTranscriptCandidate(ctx context.Context, eid, fileID int64) (string, error) {
	// Always scope the file by tenant before reading its hidden candidate summary.
	var file File
	if err := DB.WithContext(ctx).Select("id", "eid", "origin_type", "origin_ref_id", "cleaning_rule_info").
		Where("eid = ? AND id = ?", eid, fileID).First(&file).Error; err != nil {
		return "", err
	}
	// 正式服务端结果已验收后，禁止因摘要暂时缺失而重新暴露旧客户端候选。
	if ParseFileTranscriptionSource(file.CleaningRuleInfo) == RecordingTranscriptionSourceServerASR {
		return "", gorm.ErrRecordNotFound
	}

	var summary RecordingFileSummary
	err := DB.WithContext(ctx).Where("file_id = ? AND template_id = ?", fileID, RecordingFileSummaryTemplateClientTranscript).First(&summary).Error
	if err == nil {
		content := strings.TrimSpace(string(summary.SummaryContent))
		if content != "" {
			return content, nil
		}
		// An empty file-level candidate must not mask the originating job payload.
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}

	if file.OriginType != FileOriginTypeRecordingAudio || file.OriginRefID <= 0 {
		return "", gorm.ErrRecordNotFound
	}
	var job RecordingJob
	if err := DB.WithContext(ctx).Where("eid = ? AND id = ?", eid, file.OriginRefID).First(&job).Error; err != nil {
		return "", err
	}
	if strings.TrimSpace(string(job.ClientTranscriptJSON)) == "" {
		return "", gorm.ErrRecordNotFound
	}
	return string(job.ClientTranscriptJSON), nil
}
