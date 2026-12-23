package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/tokenlimit"
	"github.com/53AI/53AIHub/common/utils/env"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	chatdebug "github.com/53AI/53AIHub/service/chat_debug"
	"github.com/53AI/53AIHub/service/rag"
	"github.com/gin-gonic/gin"
	relay_model "github.com/songquanpeng/one-api/relay/model"
)

const (
	defaultBatchQAConcurrency = 5
	defaultBatchQABatchSize   = 5
	defaultBatchQAPerItemTopK = 4
)

func batchQAMapReduceEnabled(eid int64) bool {
	return eid > 0 && env.Bool("BATCH_QA_MAP_REDUCE_ENABLED", true)
}

func envPositiveIntClamped(name string, def, minVal, maxVal int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return def
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func batchQAMinItems() int {
	return envPositiveIntClamped("BATCH_QA_MIN_ITEMS", rag.DefaultBatchQAMinItems, 2, 20)
}
func batchQAConcurrency() int {
	return envPositiveIntClamped("BATCH_QA_CONCURRENCY", defaultBatchQAConcurrency, 1, 10)
}
func batchQABatchSize() int {
	return envPositiveIntClamped("BATCH_QA_BATCH_SIZE", defaultBatchQABatchSize, 1, 10)
}

type batchQAItemEvidence struct {
	Item    rag.BatchQAItem
	Sources []rag.SourceReference
	Err     error
}

type batchQARunner struct {
	concurrency       int
	batchSize         int
	perItemTopK       int
	registry          *RequestSourceRegistry
	searchItem        func(ctx context.Context, item rag.BatchQAItem, topK int) ([]rag.SourceReference, error)
	answerBatch       func(ctx context.Context, batchIndex, totalBatches int, preamble string, items []batchQAItemEvidence) (string, *relay_model.Usage, error)
	validateBatchText func(text string) string
	onProgress        func(completedItems, failedItems, totalItems, currentBatch, totalBatches, missingEvidenceCount, searchErrorCount int, batchSources []rag.SourceReference)
	onBatchChunk      func(batchIndex int, text string)
}

type batchQARunResult struct {
	FullAnswer            string
	TotalItems            int
	CompletedItems        int
	FailedItems           int
	FailedBatches         int
	MissingEvidenceLabels []string
	SearchErrorLabels     []string
	PromptTokens          int64
	CompletionTokens      int64
	TotalTokens           int64
	Cancelled             bool
}

// Run 执行 Map（有界并发独立小配额检索）+ Reduce（分批推理与增量流式输出）。
func (r *batchQARunner) Run(ctx context.Context, split *rag.BatchQASplitResult) (*batchQARunResult, error) {
	if split == nil || len(split.Items) == 0 {
		return &batchQARunResult{}, nil
	}
	concurrency := r.concurrency
	if concurrency <= 0 {
		concurrency = defaultBatchQAConcurrency
	}
	batchSize := r.batchSize
	if batchSize <= 0 {
		batchSize = defaultBatchQABatchSize
	}
	perItemTopK := r.perItemTopK
	if perItemTopK <= 0 {
		perItemTopK = defaultBatchQAPerItemTopK
	}
	registry := r.registry
	if registry == nil {
		registry = NewRequestSourceRegistry()
	}

	// 1. Map 阶段：每道题独立小配额并发检索，彻底消除全局 Top-50 配额坍塌。
	evidences := make([]batchQAItemEvidence, len(split.Items))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for idx, item := range split.Items {
		evidences[idx].Item = item
		wg.Add(1)
		go func(i int, qaItem rag.BatchQAItem) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				evidences[i].Err = ctx.Err()
				return
			}
			hits, err := r.searchItem(ctx, qaItem, perItemTopK)
			if err != nil {
				evidences[i].Err = err
				return
			}
			if len(hits) > perItemTopK {
				hits = hits[:perItemTopK]
			}
			evidences[i].Sources = registry.Register(hits)
		}(idx, item)
	}
	wg.Wait()

	if ctx.Err() != nil {
		return &batchQARunResult{TotalItems: len(split.Items), Cancelled: true}, ctx.Err()
	}

	var missingLabels []string
	var searchErrorLabels []string
	for _, ev := range evidences {
		if ev.Err != nil {
			searchErrorLabels = append(searchErrorLabels, ev.Item.Label)
			continue
		}
		if len(ev.Sources) == 0 {
			missingLabels = append(missingLabels, ev.Item.Label)
		}
	}

	// 2. Reduce 阶段：按 batchSize 分组独立推理，每批先校验引用再流式输出，失败批次不计入完成数。
	totalBatches := (len(evidences) + batchSize - 1) / batchSize
	var fullBuilder strings.Builder
	completed := 0
	failedItems := 0
	failedBatches := 0
	var promptTokens, completionTokens, totalTokens int64
	var lastBatchErr error
	for bIdx := 0; bIdx < totalBatches; bIdx++ {
		if ctx.Err() != nil {
			return &batchQARunResult{
				FullAnswer:            fullBuilder.String(),
				TotalItems:            len(split.Items),
				CompletedItems:        completed,
				FailedItems:           failedItems,
				FailedBatches:         failedBatches,
				MissingEvidenceLabels: missingLabels,
				SearchErrorLabels:     searchErrorLabels,
				PromptTokens:          promptTokens,
				CompletionTokens:      completionTokens,
				TotalTokens:           totalTokens,
				Cancelled:             true,
			}, ctx.Err()
		}
		start := bIdx * batchSize
		end := start + batchSize
		if end > len(evidences) {
			end = len(evidences)
		}
		batchSlice := evidences[start:end]
		batchSources := make([]rag.SourceReference, 0, len(batchSlice)*perItemTopK)
		for _, ev := range batchSlice {
			batchSources = append(batchSources, ev.Sources...)
		}

		batchText, usage, err := r.answerBatch(ctx, bIdx+1, totalBatches, split.Preamble, batchSlice)
		if usage != nil {
			promptTokens += int64(usage.PromptTokens)
			completionTokens += int64(usage.CompletionTokens)
			if usage.TotalTokens > 0 {
				totalTokens += int64(usage.TotalTokens)
			} else {
				totalTokens += int64(usage.PromptTokens + usage.CompletionTokens)
			}
		}
		if err != nil {
			failedItems += len(batchSlice)
			failedBatches++
			lastBatchErr = err
			batchText = fmt.Sprintf("（第 %s–%s 题批次推理失败：%v）", batchSlice[0].Item.Label, batchSlice[len(batchSlice)-1].Item.Label, err)
		} else {
			completed += len(batchSlice)
			if r.validateBatchText != nil {
				batchText = r.validateBatchText(batchText)
			}
		}
		if r.onProgress != nil {
			r.onProgress(completed, failedItems, len(split.Items), bIdx+1, totalBatches, len(missingLabels), len(searchErrorLabels), batchSources)
		}
		batchText = strings.TrimSpace(batchText)
		if batchText != "" {
			chunk := batchText
			if fullBuilder.Len() > 0 {
				chunk = "\n\n" + chunk
			}
			fullBuilder.WriteString(chunk)
			if r.onBatchChunk != nil {
				r.onBatchChunk(bIdx+1, chunk)
			}
		}
	}

	// 3. 汇总统计尾部（如实区分：成功、批次失败、检索异常、无直接依据）
	var summary strings.Builder
	hitCount := len(split.Items) - len(missingLabels) - len(searchErrorLabels)
	if hitCount < 0 {
		hitCount = 0
	}
	summary.WriteString(fmt.Sprintf("\n\n---\n**批量核对汇总**：共 %d 题（成功完成 %d 题", len(split.Items), completed))
	if failedItems > 0 {
		summary.WriteString(fmt.Sprintf("，推理失败 %d 题", failedItems))
	}
	summary.WriteString(fmt.Sprintf("；检索命中 %d 题", hitCount))
	if len(missingLabels) > 0 {
		summary.WriteString(fmt.Sprintf("，未找到直接依据 %d 题：第 %s 题", len(missingLabels), strings.Join(missingLabels, "、")))
	}
	if len(searchErrorLabels) > 0 {
		summary.WriteString(fmt.Sprintf("，检索异常 %d 题：第 %s 题", len(searchErrorLabels), strings.Join(searchErrorLabels, "、")))
	}
	summary.WriteString("）。")
	if split.Truncated {
		summary.WriteString(fmt.Sprintf("本次输入共识别 %d 题，受单次批处理上限限制已处理前 %d 题。", split.OriginalCount, len(split.Items)))
	}
	summaryText := summary.String()
	fullBuilder.WriteString(summaryText)
	if r.onBatchChunk != nil {
		r.onBatchChunk(totalBatches+1, summaryText)
	}

	runResult := &batchQARunResult{
		FullAnswer:            fullBuilder.String(),
		TotalItems:            len(split.Items),
		CompletedItems:        completed,
		FailedItems:           failedItems,
		FailedBatches:         failedBatches,
		MissingEvidenceLabels: missingLabels,
		SearchErrorLabels:     searchErrorLabels,
		PromptTokens:          promptTokens,
		CompletionTokens:      completionTokens,
		TotalTokens:           totalTokens,
	}
	if completed == 0 && failedItems > 0 && lastBatchErr != nil {
		return runResult, fmt.Errorf("全部 %d 个批次推理失败: %w", failedBatches, lastBatchErr)
	}
	return runResult, nil
}

func buildBatchReducePrompt(preamble string, items []batchQAItemEvidence) string {
	var b strings.Builder
	b.WriteString("请严格依据每道题下方提供的专属知识库证据逐题作答，要求：\n")
	b.WriteString("1. 必须按原题号逐一作答，不得遗漏题号，不得把其他题目的证据张冠李戴。\n")
	b.WriteString("2. 每道题的结论和依据必须标注对应片段的 [Source:x-y] 引用编号；禁止编造不存在的编号。\n")
	b.WriteString("3. 若本题依据不足、适用条件不符或与所有选项冲突，保留题号并写明待核实的条件，不猜选项，不用其他题的依据补全。\n")
	if strings.TrimSpace(preamble) != "" {
		b.WriteString("\n用户补充要求：")
		b.WriteString(strings.TrimSpace(preamble))
		b.WriteString("\n")
	}
	for _, ev := range items {
		b.WriteString(fmt.Sprintf("\n### 第 %s 题\n%s\n", ev.Item.Label, ev.Item.Question))
		if ev.Err != nil {
			b.WriteString("【专属知识库证据】本题检索过程发生异常，请明确标注“知识库检索异常，暂无法核验”，不要判定为知识库无记载。\n")
			continue
		}
		if len(ev.Sources) == 0 {
			b.WriteString("【专属知识库证据】无直接命中片段。\n")
			continue
		}
		b.WriteString("【专属知识库证据】\n")
		for _, s := range ev.Sources {
			b.WriteString(fmt.Sprintf("[Source:%s] 文档=%q\n<begin>\n%s\n<end>\n",
				s.ReferenceID, retrievalDocumentName(s), sanitizeRetrievalContent(s.Content)))
		}
	}
	return b.String()
}

func writeStreamContentDelta(c *gin.Context, content, requestID, modelName string, ragStats json.RawMessage) {
	if c == nil || c.Writer == nil {
		return
	}
	h := c.Writer.Header()
	if h.Get("Content-Type") == "" {
		h.Set("Content-Type", "text/event-stream; charset=utf-8")
		h.Set("Cache-Control", "no-cache")
		h.Set("Connection", "keep-alive")
		h.Set("X-Accel-Buffering", "no")
	}
	payload := map[string]interface{}{
		"id":      requestID,
		"object":  "chat.completion.chunk",
		"created": time.Now().Unix(),
		"model":   modelName,
		"choices": []map[string]interface{}{
			{
				"index":         0,
				"delta":         map[string]interface{}{"content": content},
				"finish_reason": nil,
			},
		},
	}
	if len(ragStats) > 0 {
		payload["rag_stats"] = ragStats
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return
	}
	chunk := append([]byte("data: "), encoded...)
	chunk = append(chunk, []byte("\n\n")...)
	_, _ = c.Writer.Write(chunk)
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
}

// tryHandleBatchQAMapReduce 在命中批量独立多题且功能开启时接管执行 Track 3 分治流程。
func tryHandleBatchQAMapReduce(
	c *gin.Context,
	chatRequest *ChatRequest,
	ctx context.Context,
	agent *model.Agent,
	messageStatus *MessageStatsInfo,
	execChannel *model.Channel,
	execModel string,
	requestID string,
) bool {
	if agent == nil || chatRequest == nil || messageStatus == nil || !agentSupportsKnowledgeRAG(agent) {
		return false
	}
	if !batchQAMapReduceEnabled(agent.Eid) {
		return false
	}
	sourcePlan := buildRAGSourcePlan(ctx, c, chatRequest, agent)
	if !sourcePlan.KnowledgeBase || sourcePlan.SoloFile || sourcePlan.SoloWiki {
		return false
	}
	questionText := messageStatus.RewrittenQuestion
	if questionText == "" {
		questionText = messageStatus.OriginalQuestion
	}
	split := rag.DetectAndSplitBatchQuestions(questionText, batchQAMinItems(), rag.DefaultBatchQAMaxItems)
	if !split.IsBatchIndependentQuestions {
		return false
	}

	if execChannel == nil || execModel == "" {
		ch, mdl, err := resolveExecutionChannel(ctx, agent, chatRequest.Model)
		if err != nil || ch == nil {
			logger.Warnf(ctx, "【批量问答】解析执行渠道失败，回退常规链路：%v", err)
			return false
		}
		execChannel, execModel = ch, mdl
	}

	logger.Infof(ctx, "【批量问答】命中 Track 3 批处理分治轨：企业%d，总题数=%d，并发=%d，每批=%d，模型=%s",
		agent.Eid, len(split.Items), batchQAConcurrency(), batchQABatchSize(), execModel)

	totalBatches := (len(split.Items) + batchQABatchSize() - 1) / batchQABatchSize()
	if messageStatus.StepSender != nil {
		messageStatus.StepSender.SendStartStep(STEP_BATCH_QA_PROGRESS, fmt.Sprintf("识别到 %d 道独立题目，正在并行检索专属知识库依据...", len(split.Items)), map[string]interface{}{
			"total_items":     len(split.Items),
			"completed_items": 0,
			"current_batch":   0,
			"total_batches":   totalBatches,
		})
	}

	batchStart := time.Now()
	registry := getOrCreateRequestSourceRegistry(c)
	contentGen := rag.NewContentGeneratorService(model.DB)
	runner := &batchQARunner{
		concurrency: batchQAConcurrency(),
		batchSize:   batchQABatchSize(),
		perItemTopK: defaultBatchQAPerItemTopK,
		registry:    registry,
		searchItem: func(itemCtx context.Context, item rag.BatchQAItem, topK int) ([]rag.SourceReference, error) {
			reqCopy := *chatRequest
			searchCfgCopy := &model.SearchConfigData{TopK: topK}
			if chatRequest.SearchConfig != nil {
				*searchCfgCopy = *chatRequest.SearchConfig
				searchCfgCopy.TopK = topK
			}
			reqCopy.SearchConfig = searchCfgCopy
			graphDisabled := false
			reqCopy.EnableGraphSearch = &graphDisabled

			statusCopy := *messageStatus
			statusCopy.StepSender = nil
			statusCopy.OriginalQuestion = item.Question
			statusCopy.RewrittenQuestion = item.SearchQuery

			workerGin := c.Copy()
			queries := retrievalQueries(item.SearchQuery, nil)
			plan := rag.NewSAG2SubqueryPlan(agent.Eid, item.SearchQuery)
			return handleKnowledgeSearchRag(workerGin, queries, &reqCopy, itemCtx, &statusCopy, plan)
		},
		answerBatch: func(batchCtx context.Context, _, _ int, preamble string, items []batchQAItemEvidence) (string, *relay_model.Usage, error) {
			systemPrompt := "你是严谨的企业知识库逐题核对助手，只依据提供的 [Source:x-y] 证据作答。"
			prompt := buildBatchReducePrompt(preamble, items)
			// 严格遵守 Token 预算红线：通过 ComputeBudget + TruncateContent 控制输入，MaxTokens 保持 0。
			budget := tokenlimit.ComputeBudget(batchCtx, execChannel.ChannelID, execChannel.Config, execModel, tokenlimit.EstimateTokens([]relay_model.Message{{Role: "system", Content: systemPrompt}}), 0, 0)
			if budget.InputAvailable > 0 {
				prompt = tokenlimit.TruncateContent(prompt, budget.InputAvailable)
			}
			req := &relay_model.GeneralOpenAIRequest{
				Model: execModel,
				Messages: []relay_model.Message{
					{Role: "system", Content: systemPrompt},
					{Role: "user", Content: prompt},
				},
				MaxTokens: 0,
			}
			raw, usage, callErr, openaiErr := contentGen.TestChannelWithUsage(batchCtx, execChannel, req)
			if callErr != nil {
				return "", usage, callErr
			}
			if openaiErr != nil {
				return "", usage, fmt.Errorf("%s", openaiErr.Message)
			}
			return raw, usage, nil
		},
		validateBatchText: func(text string) string {
			registry.SyncToGin(c)
			cleaned, _ := sanitizeAndValidateAnswer(c, text)
			return cleaned
		},
		onProgress: func(completedItems, failedItems, totalItems, currentBatch, batches, missingCount, searchErrCount int, batchSources []rag.SourceReference) {
			registry.SyncToGin(c)
			if messageStatus.StepSender != nil {
				msgText := fmt.Sprintf("已完成 %d / %d 题核对（第 %d/%d 批）", completedItems, totalItems, currentBatch, batches)
				if failedItems > 0 {
					msgText = fmt.Sprintf("已完成 %d / %d 题，失败 %d 题（第 %d/%d 批）", completedItems, totalItems, failedItems, currentBatch, batches)
				}
				messageStatus.StepSender.SendStartStep(STEP_BATCH_QA_PROGRESS, msgText, map[string]interface{}{
					"total_items":            totalItems,
					"completed_items":        completedItems,
					"failed_items":           failedItems,
					"current_batch":          currentBatch,
					"total_batches":          batches,
					"missing_evidence_count": missingCount,
					"search_error_count":     searchErrCount,
					"sources":                batchSources,
				})
			}
		},
		onBatchChunk: func(_ int, text string) {
			if chatRequest.Stream {
				writeStreamContentDelta(c, text, requestID, execModel, nil)
			}
		},
	}

	result, runErr := runner.Run(ctx, split)
	registry.SyncToGin(c)

	if trace := chatdebug.GetTrace(ctx); trace != nil && result.TotalTokens > 0 {
		trace.AddTokens(result.PromptTokens, result.CompletionTokens, result.TotalTokens)
	}
	chatdebug.RecordRAG(ctx, questionText, registry.Snapshot(), nil, time.Since(batchStart).Milliseconds(), map[string]interface{}{
		"track":                  string(ragTrackBatchMapReduce),
		"total_items":            result.TotalItems,
		"completed_items":        result.CompletedItems,
		"failed_items":           result.FailedItems,
		"missing_evidence_count": len(result.MissingEvidenceLabels),
		"search_error_count":     len(result.SearchErrorLabels),
		"cancelled":              result.Cancelled,
	}, runErr)

	if messageStatus.StepSender != nil {
		endMsg := fmt.Sprintf("批量核对完成（成功 %d / %d 题）", result.CompletedItems, result.TotalItems)
		if result.Cancelled {
			endMsg = fmt.Sprintf("批量核对已取消（已完成 %d / %d 题）", result.CompletedItems, result.TotalItems)
		} else if result.FailedItems > 0 {
			endMsg = fmt.Sprintf("批量核对结束（成功 %d 题，失败 %d 题）", result.CompletedItems, result.FailedItems)
		}
		messageStatus.StepSender.SendEndStep(STEP_BATCH_QA_PROGRESS, endMsg, map[string]interface{}{
			"total_items":            result.TotalItems,
			"completed_items":        result.CompletedItems,
			"failed_items":           result.FailedItems,
			"total_batches":          totalBatches,
			"missing_evidence_count": len(result.MissingEvidenceLabels),
			"search_error_count":     len(result.SearchErrorLabels),
			"cancelled":              result.Cancelled,
			"sources":                registry.Snapshot(),
		})
	}

	finalAnswer, _ := sanitizeAndValidateAnswer(c, result.FullAnswer)
	userID := config.GetUserId(c)
	var conversationID int64
	if conv, err := GetSessionConversation(c); err == nil && conv != nil {
		conversationID = conv.ConversationID
	}

	runStatus := model.AgentRunStatusCompleted
	runErrCode, runErrMsg := "", ""
	if result.Cancelled {
		runStatus = model.AgentRunStatusCancelled
		runErrCode, runErrMsg = "cancelled", "User requested cancellation"
	} else if runErr != nil {
		runStatus = model.AgentRunStatusFailed
		runErrCode, runErrMsg = "batch_qa_failed", runErr.Error()
	}

	existingMsgID := getPreparedMasterMessageID(c, messageStatus)
	var ragStatsJSON string
	if existingMsgID > 0 {
		if msg, err := model.GetMessageByID(agent.Eid, existingMsgID); err == nil && msg != nil {
			msg.Answer = finalAnswer
			msg.ModelName = execModel
			msg.ChannelId = int(execChannel.ChannelID)
			msg.RequestId = requestID
			msg.IsStream = chatRequest.Stream
			msg.PromptTokens = int(result.PromptTokens)
			msg.CompletionTokens = int(result.CompletionTokens)
			msg.TotalTokens = int(result.TotalTokens)
			msg.ResponseStatus = model.ResponseStatusNormal
			msg.OriginalQuestion = messageStatus.OriginalQuestion
			msg.RewrittenQuestion = messageStatus.RewrittenQuestion
			_ = SaveRAGStats(ctx, c, msg, finalAnswer, agent.Eid)
			ragStatsJSON = msg.RAGStats
			_ = model.UpdateMessage(msg)
			_ = finalizeAgentRunForMessage(ctx, agent, conversationID, msg.ID, requestID, runStatus, runErrCode, runErrMsg)
		}
	} else if userID > 0 && conversationID > 0 {
		messageJSON, err := json.Marshal(prepareMessagesForStorage(chatRequest.Messages))
		if err != nil {
			messageJSON = []byte("[]")
		}
		msg := &model.Message{
			Eid:               agent.Eid,
			UserID:            userID,
			ConversationID:    conversationID,
			AgentID:           agent.AgentID,
			Message:           string(messageJSON),
			Answer:            finalAnswer,
			ModelName:         execModel,
			ChannelId:         int(execChannel.ChannelID),
			RequestId:         requestID,
			IsStream:          chatRequest.Stream,
			PromptTokens:      int(result.PromptTokens),
			CompletionTokens:  int(result.CompletionTokens),
			TotalTokens:       int(result.TotalTokens),
			ResponseStatus:    model.ResponseStatusNormal,
			ThinkingMode:      messageStatus.ThinkingMode,
			OriginalQuestion:  messageStatus.OriginalQuestion,
			RewrittenQuestion: messageStatus.RewrittenQuestion,
			RequestSource:     messageStatus.RequestSource,
		}
		applyVisitorIdentityToMessage(c, msg)
		_ = SaveRAGStats(ctx, c, msg, finalAnswer, agent.Eid)
		ragStatsJSON = msg.RAGStats
		if err := model.CreateMessage(msg); err == nil {
			_ = updateConversationLastMessage(agent.Eid, conversationID, userID, string(messageJSON), finalAnswer, 0, 0)
			if chatRequest.Stream {
				_ = sendMessageIDFirstFrame(c, requestID, execModel, msg.ID)
			}
			_ = finalizeAgentRunForMessage(ctx, agent, conversationID, msg.ID, requestID, runStatus, runErrCode, runErrMsg)
		}
	}

	if chatRequest.Stream {
		if ragStatsJSON != "" {
			writeStreamContentDelta(c, "", requestID, execModel, json.RawMessage(ragStatsJSON))
		}
	} else {
		sendNonStreamOutOfRangeReply(c, finalAnswer, requestID, execModel)
	}
	return true
}
