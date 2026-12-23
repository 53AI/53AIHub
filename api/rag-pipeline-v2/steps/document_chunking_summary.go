package steps

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/rag"
	"gorm.io/gorm"
)

var generateFileSummaryAndFAQFunc = generateFileSummaryAndFAQ

// generateFileSummaryAndFAQ 生成文件级摘要和常见问法。
// 在 document_chunking 步骤中调用；当摘要和问法都被配置为 manual 时直接跳过，
// 避免继续占用模型调用与步骤时间。
func generateFileSummaryAndFAQ(ctx context.Context, db *gorm.DB, eid, fileID int64, content string, chunkConfig *rag.ChunkConfig) (string, []string, error) {
	logger.Infof(ctx, "【文件摘要】开始生成文件摘要和常见问法: file_id=%d", fileID)

	generateSummary, generateQuestions := resolveDocumentChunkGenerativeEnhancements(chunkConfig)
	if !generateSummary && !generateQuestions {
		logger.Infof(ctx, "【文件摘要】已跳过摘要和常见问法生成: file_id=%d", fileID)
		if db != nil {
			if err := model.UpdateFileAIGenerateSQStatus(fileID, model.AIGenerateSQStatusInactive); err != nil {
				logger.Warnf(ctx, "【文件摘要】更新跳过状态失败(非致命): file_id=%d, err=%v", fileID, err)
			}
		}
		return "", nil, nil
	}

	configService := rag.NewChunkConfigService(db)
	enterpriseConfig, err := configService.GetConfig(eid, nil, model.ChunkTypeDefault)
	if err != nil {
		return "", nil, fmt.Errorf("获取企业默认分块配置失败: %v", err)
	}

	// 优先使用 chunkConfig 的 LLM 配置，否则用企业配置
	generationConfig := enterpriseConfig
	if chunkConfig != nil && chunkConfig.LogicChannel != nil && chunkConfig.LogicModelName != nil {
		generationConfig = chunkConfig
	}

	if generationConfig.LogicChannel == nil || generationConfig.LogicModelName == nil {
		return "", nil, fmt.Errorf("未配置逻辑推理渠道或模型，无法生成摘要和问法")
	}

	file, err := model.GetFileByID(eid, fileID)
	if err != nil {
		return "", nil, fmt.Errorf("获取文件失败: %v", err)
	}

	rootTitle := ""
	if err := file.LoadUploadFile(); err == nil && file.UploadFile != nil && file.UploadFile.FileName != "" {
		rootTitle = file.UploadFile.FileName
	}

	contentGenerator := rag.NewContentGeneratorService(db)
	startTime := time.Now()
	resp, _, err := contentGenerator.GenerateSummaryQuestionsKnowledgeMap(ctx, eid, generationConfig, &rag.GenerateSummaryQuestionsKnowledgeMapRequest{
		Content:              content,
		RootTitle:            rootTitle,
		GenerateSummary:      generateSummary,
		GenerateQuestions:    generateQuestions,
		GenerateKnowledgeMap: false,
	})
	elapsed := time.Since(startTime).Milliseconds()

	if err != nil {
		return "", nil, fmt.Errorf("生成摘要和问法失败: %v", err)
	}

	summaryText := ""
	var questions []string
	if resp != nil {
		summaryText = resp.Summary
		questions = resp.Questions
	}

	questionsJSON, _ := json.Marshal(questions)
	updates := map[string]interface{}{
		"summary":               summaryText,
		"questions":             string(questionsJSON),
		"ai_generate_sq_status": model.AIGenerateSQStatusNormal,
	}
	if err := db.Model(&model.File{}).Where("id = ?", fileID).Updates(updates).Error; err != nil {
		return "", nil, fmt.Errorf("更新文件摘要/问法字段失败: %v", err)
	}

	if strings.TrimSpace(summaryText) != "" {
		svc := rag.NewGeneratedContentService(db)
		if err := svc.UpsertSummaryChunks(eid, file, summaryText, generationConfig); err != nil {
			logger.Warnf(ctx, "【文件摘要】更新摘要分块失败(非致命): %v", err)
		} else {
			rag.NotifyRAGChunkChange(ctx, eid, fileID, "file_summary_chunks_created")
		}
	}

	logger.Infof(ctx, "【文件摘要】生成完成: file_id=%d, 耗时=%dms, 摘要长度=%d, 问法数=%d",
		fileID, elapsed, len(summaryText), len(questions))

	return summaryText, questions, nil
}

// GenerateFileSummaryAndFAQ 直接生成文件级摘要和常见问法。
// 该方法既可由文档拆分复用，也可供手动生成接口直接调用。
func GenerateFileSummaryAndFAQ(ctx context.Context, db *gorm.DB, eid, fileID int64, content string, chunkConfig *rag.ChunkConfig) (string, []string, error) {
	return generateFileSummaryAndFAQ(ctx, db, eid, fileID, content, chunkConfig)
}

// GenerateFileSummaryAndFAQForced 生成文件级摘要和常见问法，不受分块配置中的生成开关影响。
func GenerateFileSummaryAndFAQForced(ctx context.Context, db *gorm.DB, eid, fileID int64, content string, chunkConfig *rag.ChunkConfig) (string, []string, error) {
	return generateFileSummaryAndFAQ(ctx, db, eid, fileID, content, forceFileSummaryAndFAQConfig(chunkConfig))
}

func maybeGenerateFileSummaryAndFAQ(ctx context.Context, db *gorm.DB, job *model.RagJob, eid, fileID int64, content string, chunkConfig *rag.ChunkConfig) (string, []string, error) {
	if isWikiPageGenerationActive(job) {
		logger.Infof(ctx, "【Wiki生成】 phase=legacy_skip wiki_page_generation 已启用，跳过旧摘要/问法生成: file_id=%d", fileID)
		if db != nil {
			if err := model.UpdateFileAIGenerateSQStatus(fileID, model.AIGenerateSQStatusInactive); err != nil {
				logger.Warnf(ctx, "【文件摘要】更新跳过状态失败(非致命): file_id=%d, err=%v", fileID, err)
			}
		}
		return "", nil, nil
	}
	generateSummary, generateQuestions := resolveDocumentChunkGenerativeEnhancements(chunkConfig)
	if !generateSummary && !generateQuestions {
		logger.Infof(ctx, "【文件摘要】已跳过摘要和常见问法生成: file_id=%d", fileID)
		if db != nil {
			if err := model.UpdateFileAIGenerateSQStatus(fileID, model.AIGenerateSQStatusInactive); err != nil {
				logger.Warnf(ctx, "【文件摘要】更新跳过状态失败(非致命): file_id=%d, err=%v", fileID, err)
			}
		}
		return "", nil, nil
	}
	return generateFileSummaryAndFAQFunc(ctx, db, eid, fileID, content, chunkConfig)
}

func resolveDocumentChunkGenerativeEnhancements(chunkConfig *rag.ChunkConfig) (generateSummary bool, generateQuestions bool) {
	if chunkConfig == nil {
		return true, true
	}

	generateSummary = strings.EqualFold(strings.TrimSpace(chunkConfig.SummaryGeneration), "ai")
	generateQuestions = strings.EqualFold(strings.TrimSpace(chunkConfig.QuestionGeneration), "ai")
	return generateSummary, generateQuestions
}

func forceFileSummaryAndFAQConfig(chunkConfig *rag.ChunkConfig) *rag.ChunkConfig {
	if chunkConfig == nil {
		return &rag.ChunkConfig{SummaryGeneration: "ai", QuestionGeneration: "ai"}
	}
	forced := *chunkConfig
	forced.SummaryGeneration = "ai"
	forced.QuestionGeneration = "ai"
	return &forced
}

// extractEntities 对文件进行实体抽取（强制执行，无 toggle）
// 在 document_chunking 步骤中调用，失败会导致 chunking 步骤失败。
func extractEntities(ctx context.Context, db *gorm.DB, eid, fileID int64, content string) error {
	logger.Infof(ctx, "【实体抽取】开始: file_id=%d", fileID)

	// 录音文件：检查历史记忆配置，关闭时跳过实体抽取
	var file model.File
	var memTypes []string
	isRecording := false
	if err := db.Where("eid = ? AND id = ?", eid, fileID).First(&file).Error; err == nil {
		for _, rt := range model.RecordingOriginTypes() {
			if file.OriginType == rt {
				isRecording = true
				break
			}
		}
		if isRecording {
			recCfg, cfgErr := model.ValidateOrCreateRecordingConfig(eid)
			if cfgErr == nil && recCfg != nil {
				memCfg := recCfg.MemoryExtraction
				if memCfg == nil {
					memCfg = &model.MemoryExtractionConfig{Enabled: true, Types: []string{model.EntityTypePerson, model.EntityTypeMatter, model.EntityTypeCommitment}}
				}
				if !memCfg.IsEffectivelyEnabled() {
					logger.Infof(ctx, "【实体抽取】跳过（历史记忆关闭）: file_id=%d", fileID)
					return nil
				}
				memTypes = memCfg.Types
			}
		}
	}

	extractor := rag.NewEntityExtractionService(db)
	if isRecording {
		// 录音文件：按配置类型抽取
		if err := extractor.ExtractAndStoreForFileContentWithTypes(ctx, eid, fileID, content, memTypes); err != nil {
			return fmt.Errorf("内容实体抽取失败: %v", err)
		}
		if model.ContainsString(memTypes, model.EntityTypeDocument) {
			if err := extractor.ExtractAndStoreForFileMeta(ctx, eid, fileID); err != nil {
				return fmt.Errorf("元信息实体抽取失败: %v", err)
			}
		}
	} else {
		// 非录音文件：按默认 9 种类型抽取
		if err := extractor.ExtractAndStoreForFileContent(ctx, eid, fileID, content); err != nil {
			return fmt.Errorf("内容实体抽取失败: %v", err)
		}
		if err := extractor.ExtractAndStoreForFileMeta(ctx, eid, fileID); err != nil {
			return fmt.Errorf("元信息实体抽取失败: %v", err)
		}
	}

	logger.Infof(ctx, "【实体抽取】完成: file_id=%d", fileID)
	return nil
}

// ExtractFileEntities 直接抽取并保存文件实体，供文档拆分和手动生成接口复用。
func ExtractFileEntities(ctx context.Context, db *gorm.DB, eid, fileID int64, content string) error {
	return extractEntities(ctx, db, eid, fileID, content)
}
