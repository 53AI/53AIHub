package relay

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/tokenlimit"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/model"
	agentexec "github.com/53AI/53AIHub/service/agent"
	chatdebug "github.com/53AI/53AIHub/service/chat_debug"
	"github.com/53AI/53AIHub/service/rag"
	"github.com/53AI/53AIHub/service/tools"
	relay_model "github.com/songquanpeng/one-api/relay/model"
)

const (
	defaultDocMapReduceMaxFiles       = 50
	defaultDocMapReduceMaxChunks      = 400
	defaultDocMapReduceSelectedChunks = 24
	defaultDocMapReduceKeywordWindow  = 1
)

type docMapReduceExtractionOutput struct {
	Relevant  bool   `json:"relevant"`
	EventDate string `json:"event_date"`
	Summary   string `json:"summary"`
}

type docMapReduceExtractorFunc func(
	ctx context.Context,
	file model.File,
	sources []rag.SourceReference,
	extractionGoal string,
) (*docMapReduceExtractionOutput, *relay_model.Usage, error)

type docMapReduceItemResult struct {
	File      model.File
	Relevant  bool
	EventDate string
	Summary   string
	Sources   []rag.SourceReference
	Err       error
}

// BatchExtractDocuments 对授权范围内的多篇文档执行有界并发 Map-Reduce 专题抽取：
// 1. 强制校验租户归属、会话硬授权范围（LibraryIDs/FileIDs）与用户文件只读权限（fail-closed）；
// 2. 并发读取每篇文档的启用切片，注册进请求级 RequestSourceRegistry 获得全局 [Source:x-y]；
// 3. 逐篇按 tokenlimit.ComputeBudget + TruncateContent（MaxTokens=0）抽取与目标相关的事实要点；
// 4. 实时推送 STEP_BATCH_QA_PROGRESS 进度并按时间顺序汇总返回给主 Agent。
func (r *relayKnowledgeToolRuntime) BatchExtractDocuments(
	ctx context.Context,
	fileRefs []string,
	extractionGoal string,
	keyword string,
	orderBy string,
) (*tools.ToolResult, error) {
	if r.agent == nil || r.chatRequest == nil {
		return &tools.ToolResult{Output: "当前会话未挂载企业知识库范围。", ExitCode: 0}, nil
	}
	searchTarget, scopeErr := r.ensureAuthorizedKBScope()
	if scopeErr != nil {
		return &tools.ToolResult{Output: scopeErr.Error(), ExitCode: 0}, nil
	}

	extractionGoal = strings.TrimSpace(extractionGoal)
	if extractionGoal == "" {
		return &tools.ToolResult{Output: "请提供明确的专题抽取目标（extraction_goal）。", ExitCode: 0}, nil
	}
	keyword = strings.TrimSpace(keyword)

	resolvedIDs := make([]int64, 0, len(fileRefs))
	seenID := make(map[int64]struct{}, len(fileRefs))
	for _, ref := range fileRefs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		var fileID int64
		if r.registry != nil {
			if resolved, ok := r.registry.ResolveReferenceID(ref); ok && resolved.FileID > 0 {
				fileID = resolved.FileID
			}
		}
		if fileID <= 0 {
			if parsed, err := hashids.TryParseID(ref); err == nil && parsed > 0 {
				fileID = parsed
			}
		}
		if fileID <= 0 {
			continue
		}
		if _, exists := seenID[fileID]; exists {
			continue
		}
		seenID[fileID] = struct{}{}
		resolvedIDs = append(resolvedIDs, fileID)
		if len(resolvedIDs) >= defaultDocMapReduceMaxFiles {
			break
		}
	}
	if len(resolvedIDs) == 0 {
		return &tools.ToolResult{Output: "未识别到有效的文档 file_id，请先调用 list_knowledge_files 获取文档清单。", ExitCode: 0}, nil
	}

	var dbFiles []model.File
	if err := model.DB.WithContext(ctx).
		Where("eid = ? AND id IN ? AND is_deleted = ? AND type = ?", r.agent.Eid, resolvedIDs, false, model.FILE_TYPE_FILE).
		Find(&dbFiles).Error; err != nil {
		return nil, fmt.Errorf("查询待抽取文档失败: %w", err)
	}

	scopeFiltered := make([]model.File, 0, len(dbFiles))
	for _, f := range dbFiles {
		if len(searchTarget.FileIDs) > 0 && !containsInt64(searchTarget.FileIDs, f.ID) {
			continue
		}
		if len(searchTarget.LibraryIDs) > 0 && !containsInt64(searchTarget.LibraryIDs, f.LibraryID) {
			continue
		}
		scopeFiltered = append(scopeFiltered, f)
	}

	authorizedFiles := make([]model.File, 0, len(scopeFiltered))
	if !r.skipUserPerm && r.userID > 0 && len(scopeFiltered) > 0 {
		ids := make([]int64, 0, len(scopeFiltered))
		for _, f := range scopeFiltered {
			ids = append(ids, f.ID)
		}
		perms, permErr := common.BatchGetUserPermissions(r.agent.Eid, model.RESOURCE_TYPE_FILE, ids, r.userID)
		if permErr != nil {
			return nil, fmt.Errorf("校验批量抽取文档权限失败: %w", permErr)
		}
		for _, f := range scopeFiltered {
			if perms[f.ID] >= model.PERMISSION_VIEW_ONLY {
				authorizedFiles = append(authorizedFiles, f)
			}
		}
	} else {
		authorizedFiles = scopeFiltered
	}

	skippedUnauthorized := len(resolvedIDs) - len(authorizedFiles)
	if len(authorizedFiles) == 0 {
		return &tools.ToolResult{Output: "所传文档均不在当前授权范围内或无权限读取，已拒绝访问。", ExitCode: 0}, nil
	}

	sortFilesForMapReduce(authorizedFiles, orderBy)

	// 批量预加载知识库名称，避免并发 worker 内产生 N+1 查询。
	libNameMap := make(map[int64]string)
	libIDSet := make(map[int64]struct{})
	var libIDs []int64
	for _, f := range authorizedFiles {
		if f.LibraryID > 0 {
			if _, ok := libIDSet[f.LibraryID]; !ok {
				libIDSet[f.LibraryID] = struct{}{}
				libIDs = append(libIDs, f.LibraryID)
			}
		}
	}
	if len(libIDs) > 0 {
		var libs []model.Library
		if err := model.DB.WithContext(ctx).Select("id, name").Where("eid = ? AND id IN ?", r.agent.Eid, libIDs).Find(&libs).Error; err == nil {
			for _, lib := range libs {
				libNameMap[lib.ID] = lib.Name
			}
		}
	}

	extractor := r.docExtractor
	if extractor == nil {
		execChannel, execModel, resolveErr := r.resolveDocMapReduceTarget(ctx)
		if resolveErr != nil {
			return nil, resolveErr
		}
		extractor = r.buildDefaultDocMapReduceExtractor(execChannel, execModel)
	}

	round := r.nextRound()
	callID := fmt.Sprintf("batch_extract_r%d", round)
	totalDocs := len(authorizedFiles)
	r.sendStepStart(STEP_BATCH_QA_PROGRESS, fmt.Sprintf("正在并发抽取 %d 篇文档的专题内容...", totalDocs), map[string]interface{}{
		"call_id":         callID,
		"total_items":     totalDocs,
		"completed_items": 0,
		"failed_items":    0,
		"tool_name":       "batch_extract_documents",
		"round":           round,
	})

	concurrency := batchQAConcurrency()
	if concurrency > totalDocs {
		concurrency = totalDocs
	}
	if concurrency <= 0 {
		concurrency = 1
	}

	results := make([]docMapReduceItemResult, totalDocs)
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	var progressMu sync.Mutex
	completedDocs := 0
	failedDocs := 0
	var promptTokens, completionTokens, totalTokens int64

	for idx, file := range authorizedFiles {
		wg.Add(1)
		go func(i int, targetFile model.File) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[i] = docMapReduceItemResult{File: targetFile, Err: ctx.Err()}
				return
			}

			itemRes, usage := r.extractSingleDocument(ctx, targetFile, libNameMap[targetFile.LibraryID], extractionGoal, keyword, extractor)
			results[i] = itemRes

			progressMu.Lock()
			if usage != nil {
				promptTokens += int64(usage.PromptTokens)
				completionTokens += int64(usage.CompletionTokens)
				if usage.TotalTokens > 0 {
					totalTokens += int64(usage.TotalTokens)
				} else {
					totalTokens += int64(usage.PromptTokens + usage.CompletionTokens)
				}
			}
			if itemRes.Err != nil {
				failedDocs++
			} else {
				completedDocs++
			}
			doneSoFar := completedDocs + failedDocs
			shouldReport := totalDocs <= 10 || doneSoFar%3 == 0 || doneSoFar == totalDocs
			progressMu.Unlock()

			if shouldReport {
				r.syncRegistry()
				r.stepMu.Lock()
				progressMu.Lock()
				curCompleted, curFailed := completedDocs, failedDocs
				progressMu.Unlock()
				msg := fmt.Sprintf("已扫描 %d / %d 篇文档...", curCompleted, totalDocs)
				if curFailed > 0 {
					msg = fmt.Sprintf("已扫描 %d / %d 篇文档（失败 %d 篇）...", curCompleted, totalDocs, curFailed)
				}
				if r.messageStatus != nil && r.messageStatus.StepSender != nil {
					r.messageStatus.StepSender.SendStartStep(STEP_BATCH_QA_PROGRESS, msg, map[string]interface{}{
						"call_id":         callID,
						"total_items":     totalDocs,
						"completed_items": curCompleted,
						"failed_items":    curFailed,
						"tool_name":       "batch_extract_documents",
						"round":           round,
						"sources":         itemRes.Sources,
					})
				}
				r.stepMu.Unlock()
			}
		}(idx, file)
	}
	wg.Wait()
	r.syncRegistry()

	if totalTokens > 0 {
		if trace := chatdebug.GetTrace(ctx); trace != nil {
			trace.AddTokens(promptTokens, completionTokens, totalTokens)
		}
		if execCtx := agentExecutionContextFromGin(r.c); execCtx != nil {
			execCtx.AddUsage(agentexec.Usage{
				PromptTokens:     int(promptTokens),
				CompletionTokens: int(completionTokens),
				TotalTokens:      int(totalTokens),
			})
		}
	}

	var relevantItems []docMapReduceItemResult
	var irrelevantNames []string
	var failedNames []string
	var collectedSources []rag.SourceReference
	for _, res := range results {
		if res.Err != nil {
			failedNames = append(failedNames, filepath.Base(strings.TrimSpace(res.File.Path)))
			continue
		}
		if res.Relevant && strings.TrimSpace(res.Summary) != "" {
			relevantItems = append(relevantItems, res)
			collectedSources = append(collectedSources, res.Sources...)
		} else {
			irrelevantNames = append(irrelevantNames, filepath.Base(strings.TrimSpace(res.File.Path)))
		}
	}
	sortMapReduceRelevantItems(relevantItems, orderBy)

	endMsg := fmt.Sprintf("并发专题抽取完成：扫描 %d 篇，命中 %d 篇", totalDocs, len(relevantItems))
	if len(failedNames) > 0 {
		endMsg = fmt.Sprintf("并发专题抽取完成：扫描 %d 篇，命中 %d 篇，失败 %d 篇", totalDocs, len(relevantItems), len(failedNames))
	}
	r.sendStepEnd(STEP_BATCH_QA_PROGRESS, endMsg, map[string]interface{}{
		"call_id":                callID,
		"total_items":            totalDocs,
		"completed_items":        completedDocs,
		"failed_items":           failedDocs,
		"missing_evidence_count": len(irrelevantNames),
		"tool_name":              "batch_extract_documents",
		"round":                  round,
		"sources":                collectedSources,
	})

	var out strings.Builder
	out.WriteString(fmt.Sprintf("【批量专题抽取结果】共扫描 %d 篇授权文档（命中 %d 篇，未提及目标主题 %d 篇", totalDocs, len(relevantItems), len(irrelevantNames)))
	if len(failedNames) > 0 {
		out.WriteString(fmt.Sprintf("，抽取异常 %d 篇", len(failedNames)))
	}
	if skippedUnauthorized > 0 {
		out.WriteString(fmt.Sprintf("，跳过范围外/无权限 %d 篇", skippedUnauthorized))
	}
	out.WriteString("）。回答时仅可使用下方真实返回的 [Source:x-y] 引用编号：\n")

	if len(relevantItems) == 0 {
		out.WriteString("\n所扫描文档均未发现与目标主题直接相关的内容。\n")
	} else {
		for idx, item := range relevantItems {
			relPath := strings.TrimSpace(item.File.Path)
			dateStr := strings.TrimSpace(item.EventDate)
			if dateStr == "" {
				dateStr = formatKnowledgeFileDate(item.File.CreatedTime, item.File.UpdatedTime)
			}
			header := fmt.Sprintf("\n%d. 文档=%q | file_id=%s", idx+1, relPath, hashInt64(item.File.ID))
			if dateStr != "" {
				header += " | 日期=" + dateStr
			}
			out.WriteString(header + "\n")
			out.WriteString(strings.TrimSpace(item.Summary) + "\n")
		}
	}

	if len(irrelevantNames) > 0 {
		displayIrrelevant := irrelevantNames
		suffix := ""
		if len(displayIrrelevant) > 20 {
			suffix = fmt.Sprintf(" 等共 %d 篇", len(displayIrrelevant))
			displayIrrelevant = displayIrrelevant[:20]
		}
		out.WriteString("\n未提及该主题的已扫描文档：" + strings.Join(displayIrrelevant, "、") + suffix + "\n")
	}
	if len(failedNames) > 0 {
		out.WriteString("\n抽取异常的文档（可按需单独精读）：" + strings.Join(failedNames, "、") + "\n")
	}

	return &tools.ToolResult{
		Output:   strings.TrimSpace(out.String()),
		ExitCode: 0,
	}, nil
}

func sortFilesForMapReduce(files []model.File, orderBy string) {
	desc := strings.EqualFold(strings.TrimSpace(orderBy), "time_desc")
	sort.SliceStable(files, func(i, j int) bool {
		ti := files[i].CreatedTime
		if ti <= 0 {
			ti = files[i].UpdatedTime
		}
		tj := files[j].CreatedTime
		if tj <= 0 {
			tj = files[j].UpdatedTime
		}
		if ti != tj {
			if desc {
				return ti > tj
			}
			return ti < tj
		}
		if desc {
			return files[i].ID > files[j].ID
		}
		return files[i].ID < files[j].ID
	})
}

func sortMapReduceRelevantItems(items []docMapReduceItemResult, orderBy string) {
	if len(items) <= 1 {
		return
	}
	desc := strings.EqualFold(strings.TrimSpace(orderBy), "time_desc")
	effectiveDate := func(item docMapReduceItemResult) string {
		if d := strings.TrimSpace(item.EventDate); d != "" {
			return d
		}
		return formatKnowledgeFileDate(item.File.CreatedTime, item.File.UpdatedTime)
	}
	sort.SliceStable(items, func(i, j int) bool {
		di, dj := effectiveDate(items[i]), effectiveDate(items[j])
		if di != dj {
			if di == "" {
				return false
			}
			if dj == "" {
				return true
			}
			if desc {
				return di > dj
			}
			return di < dj
		}
		if desc {
			return items[i].File.ID > items[j].File.ID
		}
		return items[i].File.ID < items[j].File.ID
	})
}

func selectDocumentChunksForExtraction(chunks []model.DocumentChunk, keyword string, maxChunks int) []model.DocumentChunk {
	if len(chunks) == 0 {
		return nil
	}
	if maxChunks <= 0 {
		maxChunks = defaultDocMapReduceSelectedChunks
	}
	tokens := tokenizeSearchKeyword(keyword)
	if len(tokens) == 0 {
		if len(chunks) <= maxChunks {
			return chunks
		}
		return chunks[:maxChunks]
	}

	selectedIdx := make([]bool, len(chunks))
	matchedAny := false
	for i, ch := range chunks {
		lowerContent := strings.ToLower(ch.Content)
		matched := false
		for _, tok := range tokens {
			if strings.Contains(lowerContent, tok) {
				matched = true
				break
			}
		}
		if matched {
			matchedAny = true
			start := i - defaultDocMapReduceKeywordWindow
			if start < 0 {
				start = 0
			}
			end := i + defaultDocMapReduceKeywordWindow
			if end >= len(chunks) {
				end = len(chunks) - 1
			}
			for j := start; j <= end; j++ {
				selectedIdx[j] = true
			}
		}
	}
	if !matchedAny {
		if len(chunks) <= maxChunks {
			return chunks
		}
		return chunks[:maxChunks]
	}

	picked := make([]model.DocumentChunk, 0, maxChunks)
	for i, ok := range selectedIdx {
		if !ok {
			continue
		}
		picked = append(picked, chunks[i])
		if len(picked) >= maxChunks {
			break
		}
	}
	return picked
}

func (r *relayKnowledgeToolRuntime) extractSingleDocument(
	ctx context.Context,
	file model.File,
	libraryName string,
	extractionGoal string,
	keyword string,
	extractor docMapReduceExtractorFunc,
) (docMapReduceItemResult, *relay_model.Usage) {
	var chunks []model.DocumentChunk
	if err := model.DB.WithContext(ctx).
		Where("eid = ? AND file_id = ? AND status = ?", r.agent.Eid, file.ID, "enabled").
		Order("chunk_index ASC, id ASC").
		Limit(defaultDocMapReduceMaxChunks).
		Find(&chunks).Error; err != nil {
		return docMapReduceItemResult{File: file, Err: err}, nil
	}
	if len(chunks) == 0 {
		return docMapReduceItemResult{File: file, Relevant: false}, nil
	}

	selected := selectDocumentChunksForExtraction(chunks, keyword, defaultDocMapReduceSelectedChunks)
	fileName := filepath.Base(strings.TrimSpace(file.Path))
	rawSources := make([]rag.SourceReference, 0, len(selected))
	for _, ch := range selected {
		rawSources = append(rawSources, rag.SourceReference{
			SourceType:        "document",
			ChunkID:           ch.ID,
			FileID:            file.ID,
			FileName:          fileName,
			FilePath:          file.Path,
			ChunkType:         ch.ChunkType,
			Content:           ch.Content,
			Score:             1.0,
			KnowledgeBaseID:   file.LibraryID,
			KnowledgeBaseName: libraryName,
			LibraryID:         hashInt64(file.LibraryID),
			LibraryName:       libraryName,
			FileCreatedAt:     file.CreatedTime,
		})
	}
	// 先使用文档局部临时注册表生成本地编号供 extractor 引用；
	// 仅在确认文档与专题相关后，才把实际引用的切片注册进全局 RequestSourceRegistry 并重写为全局编号，
	// 避免大量无关文档切片污染全局引用池或绕过无证据超纲拒答策略。
	localRegistry := NewRequestSourceRegistry()
	localSources := localRegistry.Register(rawSources)

	output, usage, err := extractor(ctx, file, localSources, extractionGoal)
	if err != nil {
		return docMapReduceItemResult{File: file, Err: err}, usage
	}
	if output == nil || !output.Relevant || strings.TrimSpace(output.Summary) == "" {
		return docMapReduceItemResult{File: file, Relevant: false}, usage
	}

	validatedSummary, stats := validateAnswerCitations(strings.TrimSpace(output.Summary), localSources)
	referencedLocal := make([]rag.SourceReference, 0, len(localSources))
	if stats.Valid > 0 {
		cited := extractValidLocalReferenceIDs(validatedSummary, localSources)
		for _, src := range localSources {
			if cited[src.ReferenceID] {
				referencedLocal = append(referencedLocal, src)
			}
		}
	}
	if len(referencedLocal) == 0 && len(localSources) > 0 {
		referencedLocal = localSources[:1]
	}

	globalSources := referencedLocal
	if r.registry != nil {
		globalSources = r.registry.Register(referencedLocal)
	}
	finalSummary := remapLocalSourceCitations(validatedSummary, referencedLocal, globalSources)
	if stats.Valid == 0 && len(globalSources) > 0 {
		finalSummary = strings.TrimSpace(finalSummary) + fmt.Sprintf(" [Source:%s]", globalSources[0].ReferenceID)
	}
	return docMapReduceItemResult{
		File:      file,
		Relevant:  true,
		EventDate: strings.TrimSpace(output.EventDate),
		Summary:   finalSummary,
		Sources:   globalSources,
	}, usage
}

func extractValidLocalReferenceIDs(text string, localSources []rag.SourceReference) map[string]bool {
	cited := make(map[string]bool)
	for _, src := range localSources {
		if src.ReferenceID == "" {
			continue
		}
		if strings.Contains(text, "[Source:"+src.ReferenceID+"]") {
			cited[src.ReferenceID] = true
		}
	}
	return cited
}

func remapLocalSourceCitations(text string, localSources, globalSources []rag.SourceReference) string {
	if len(localSources) == 0 || len(localSources) != len(globalSources) {
		return text
	}
	// 两阶段替换防止局部编号与全局编号重叠时发生链式误替换。
	remapped := text
	placeholders := make([]string, len(localSources))
	for i, localSrc := range localSources {
		placeholder := fmt.Sprintf("__DOC_MR_SRC_%d__", i)
		placeholders[i] = placeholder
		remapped = strings.ReplaceAll(remapped, "[Source:"+localSrc.ReferenceID+"]", placeholder)
	}
	for i, globalSrc := range globalSources {
		remapped = strings.ReplaceAll(remapped, placeholders[i], "[Source:"+globalSrc.ReferenceID+"]")
	}
	return remapped
}

func (r *relayKnowledgeToolRuntime) resolveDocMapReduceTarget(ctx context.Context) (*model.Channel, string, error) {
	if r.execChannel != nil && strings.TrimSpace(r.execModel) != "" {
		return r.execChannel, strings.TrimSpace(r.execModel), nil
	}
	ch, mdl, err := resolveExecutionChannel(ctx, r.agent, r.chatRequest.Model)
	if err != nil || ch == nil || strings.TrimSpace(mdl) == "" {
		return nil, "", fmt.Errorf("解析并发文档抽取模型渠道失败: %v", err)
	}
	r.execChannel = ch
	r.execModel = strings.TrimSpace(mdl)
	return r.execChannel, r.execModel, nil
}

func (r *relayKnowledgeToolRuntime) buildDefaultDocMapReduceExtractor(
	execChannel *model.Channel,
	execModel string,
) docMapReduceExtractorFunc {
	contentGen := rag.NewContentGeneratorService(model.DB)
	systemPrompt := `你是严谨的企业文档专题抽取助手，只输出 JSON，不要输出任何额外说明。
规则：
1. 只依据本次提供的文档片段判断文档是否包含抽取目标相关内容，严禁推测或补充文档外信息。
2. 若文档包含与抽取目标直接相关的内容，relevant=true；在 summary 中提炼关键事实、结论、责任人或数据，并在对应事实后标注真实存在的 [Source:x-y] 引用编号；若文档中能看出明确会议/文档日期，填入 event_date（YYYY-MM-DD），否则留空 ""。
3. 若文档未提及与抽取目标直接相关的内容，返回 {"relevant":false,"event_date":"","summary":""}。`

	return func(
		ctx context.Context,
		file model.File,
		sources []rag.SourceReference,
		extractionGoal string,
	) (*docMapReduceExtractionOutput, *relay_model.Usage, error) {
		var prompt strings.Builder
		prompt.WriteString(fmt.Sprintf("文档路径：%s\n", strings.TrimSpace(file.Path)))
		if dateStr := formatKnowledgeFileDate(file.CreatedTime, file.UpdatedTime); dateStr != "" {
			prompt.WriteString(fmt.Sprintf("文档入库日期：%s\n", dateStr))
		}
		prompt.WriteString(fmt.Sprintf("抽取目标：%s\n\n文档片段：\n", extractionGoal))
		for _, s := range sources {
			prompt.WriteString(fmt.Sprintf("[Source:%s]\n%s\n\n", s.ReferenceID, sanitizeRetrievalContent(s.Content)))
		}
		prompt.WriteString(`请输出严格 JSON：{"relevant": true/false, "event_date": "", "summary": ""}`)

		userPrompt := prompt.String()
		systemTokens := tokenlimit.EstimateTokens([]relay_model.Message{{Role: "system", Content: systemPrompt}})
		budget := tokenlimit.ComputeBudget(ctx, execChannel.ChannelID, execChannel.Config, execModel, systemTokens, 0, 0)
		if budget.InputAvailable > 0 {
			userPrompt = tokenlimit.TruncateContent(userPrompt, budget.InputAvailable)
		}

		req := &relay_model.GeneralOpenAIRequest{
			Model: execModel,
			Messages: []relay_model.Message{
				{Role: "system", Content: systemPrompt},
				{Role: "user", Content: userPrompt},
			},
			MaxTokens: 0,
		}
		raw, usage, callErr, openaiErr := contentGen.TestChannelWithUsage(ctx, execChannel, req)
		if callErr != nil {
			return nil, usage, callErr
		}
		if openaiErr != nil {
			return nil, usage, fmt.Errorf("%s", openaiErr.Message)
		}
		var parsed docMapReduceExtractionOutput
		if err := common.ParseLLMJSONInto(ctx, raw, &parsed); err != nil {
			logger.Warnf(ctx, "【批量文档抽取】解析文档抽取结果失败：文件=%s，错误=%v", filepath.Base(file.Path), err)
			return nil, usage, fmt.Errorf("解析文档抽取 JSON 失败: %w", err)
		}
		return &parsed, usage, nil
	}
}
