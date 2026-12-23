package relay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/ctxkey"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/session"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/common/utils/helper"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/controller/relay/agentcore"
	"github.com/53AI/53AIHub/middleware"
	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service"
	agentexec "github.com/53AI/53AIHub/service/agent"
	chatdebug "github.com/53AI/53AIHub/service/chat_debug"
	"github.com/53AI/53AIHub/service/rag"
	"github.com/53AI/53AIHub/service/skill"
	"github.com/53AI/53AIHub/service/tools"
	"github.com/gin-gonic/gin"
	oneapi_common "github.com/songquanpeng/one-api/common"
	openai_model "github.com/songquanpeng/one-api/relay/adaptor/openai"
	relay_model "github.com/songquanpeng/one-api/relay/model"
)

// OpenAITextResponse defines the structure for OpenAI compatible text response
type OpenAITextResponse struct {
	Id      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Index        int                 `json:"index"`
		Message      relay_model.Message `json:"message"`
		FinishReason string              `json:"finish_reason"`
	} `json:"choices"`
	Usage relay_model.Usage `json:"usage"`
}

func extractReasoningContentFromOpenAIResponse(body []byte) string {
	if len(body) == 0 {
		return ""
	}

	var response struct {
		Choices []struct {
			Message struct {
				ReasoningContent string `json:"reasoning_content"`
			} `json:"message"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"choices"`
		ReasoningContent string `json:"reasoning_content"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return ""
	}

	if len(response.Choices) > 0 {
		if reasoning := strings.TrimSpace(response.Choices[0].Message.ReasoningContent); reasoning != "" {
			return reasoning
		}
		if reasoning := strings.TrimSpace(response.Choices[0].ReasoningContent); reasoning != "" {
			return reasoning
		}
	}
	return strings.TrimSpace(response.ReasoningContent)
}

const outputFilesContractVersion = "v1"
const agentLLMUsageContextKey = "agent_llm_turn_usage"
const agentLLMDeltaCollectorContextKey = "agent_llm_delta_collector"
const mediaAttachmentsContractVersion = "v1"
const maxWriteFileArgsChars = 8192
const maxRecoverableWriteFileArgsChars = 256 * 1024
const maxRecoverableWriteFileContentChars = 200 * 1024
const maxToolRawArgsEchoChars = 3000
const sandboxSignedDownloadTTL = 168 * time.Hour
const compactLLMDeltaFlushChars = 96
const compactLLMDeltaFlushWindow = 80 * time.Millisecond
const compactToolLogDeltaFlushChars = 120
const compactToolLogDeltaFlushWindow = 80 * time.Millisecond
const compactToolResultMaxChars = 1200
const toolOutputDefaultMaxCharsForLLM = 4000
const contextPruneToolTriggerCount = 12
const contextPruneKeepRecentToolMsgs = 6
const contextPruneToolMaxChars = 12000
const contextPruneToolHeadChars = 7000
const maxSameToolFailureCategoryAttempts = 3
const contextPruneToolTailChars = 3000
const contextPruneHardClearTriggerCount = 20
const contextPruneHardClearKeepRecentToolMsgs = 10
const contextPruneHardClearPlaceholder = "[Old tool result content cleared]"

func shouldRetryRelayError(err *relay_model.ErrorWithStatusCode) bool {
	if err == nil {
		return false
	}

	switch err.StatusCode {
	case http.StatusRequestTimeout, http.StatusTooManyRequests:
		return true
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func appendAgentAssistantMessage(c *gin.Context, chatRequest *ChatRequest, message relay_model.Message, reasoningContent string) {
	if chatRequest == nil {
		return
	}
	chatRequest.Messages = append(chatRequest.Messages, message)
	if message.Role == "assistant" && strings.TrimSpace(reasoningContent) != "" {
		appendAssistantMessageExtra(c, countAssistantMessages(chatRequest.Messages)-1, map[string]interface{}{
			"reasoning_content": reasoningContent,
		})
	}
}

func hasStreamResponseStarted(c *gin.Context) bool {
	if c == nil {
		return false
	}
	if c.Writer != nil && c.Writer.Written() {
		return true
	}
	if doneAny, exists := c.Get("stream_response_done"); exists {
		if done, ok := doneAny.(bool); ok && done {
			return true
		}
	}
	content, reasoning := getCollectedStreamResponseContent(c)
	return strings.TrimSpace(content) != "" || strings.TrimSpace(reasoning) != ""
}

func getCollectedStreamResponseContent(c *gin.Context) (string, string) {
	if c == nil {
		return "", ""
	}
	if collectorAny, exists := c.Get("stream_response_collector"); exists {
		if collector, ok := collectorAny.(*StreamResponseCollector); ok && collector != nil {
			return collector.GetContent()
		}
	}
	return "", ""
}

func shouldRetryRelayWithContext(c *gin.Context, chatRequest *ChatRequest, err *relay_model.ErrorWithStatusCode) bool {
	if !shouldRetryRelayError(err) {
		return false
	}
	if chatRequest == nil || !chatRequest.Stream {
		return true
	}
	if collector := agentLLMDeltaCollectorFromGin(c); collector != nil && collector.HasUpstreamEvents() {
		return false
	}
	return !hasStreamResponseStarted(c)
}

func agentLLMDeltaCollectorFromGin(c *gin.Context) *LLMDeltaCollector {
	if c == nil {
		return nil
	}
	value, exists := c.Get(agentLLMDeltaCollectorContextKey)
	if !exists {
		return nil
	}
	collector, _ := value.(*LLMDeltaCollector)
	return collector
}

func normalizeAIGeneratedSessionFolderSegment(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	replacer := strings.NewReplacer(
		"/", "-",
		"\\", "-",
		":", "-",
		"*", "-",
		"?", "-",
		"\"", "-",
		"<", "-",
		">", "-",
		"|", "-",
		"\t", " ",
		"\n", " ",
		"\r", " ",
	)
	trimmed = replacer.Replace(trimmed)
	trimmed = strings.Join(strings.Fields(trimmed), "-")
	trimmed = strings.Trim(trimmed, "-._")
	if trimmed == "" {
		return ""
	}

	runes := []rune(trimmed)
	const maxSegmentRunes = 80
	if len(runes) > maxSegmentRunes {
		trimmed = string(runes[:maxSegmentRunes])
		trimmed = strings.Trim(trimmed, "-._")
	}
	return trimmed
}

// LLMDeltaCollector collects streaming LLM output and emits llm_delta process steps.
// Intermediate turns should be rendered into process.step, but the final answer
// should stay in outer choices streaming. To avoid duplicating the same answer in
// both channels, we delay llm_delta emission until the turn is confirmed to be a
// non-final control turn (tool call / continue / rag / skill switch).
//
// Passthrough optimization: plain visible content switches to passthrough as soon
// as its first chunk arrives. Internal agent-loop turns still intercept a tool call
// if an upstream model emits one after visible content, so tool protocol frames do
// not leak while final answers keep their original streaming latency.
type LLMDeltaCollector struct {
	gin.ResponseWriter
	content                  strings.Builder
	reasoningContent         strings.Builder
	visibleContent           strings.Builder
	sseBuffer                strings.Builder
	toolCalls                map[int]*relay_model.Tool
	contentDeltas            []string
	pendingDeltas            map[string]*strings.Builder
	pendingLastFlush         map[string]time.Time
	pendingFlushTimer        *time.Timer
	processHistoryBlocks     []llmDeltaProcessHistoryBlock
	contentSanitizer         *streamControlSanitizer
	requestId                string
	ctx                      context.Context
	c                        *gin.Context
	hasToolCall              bool
	decisionResolved         bool
	decisionValue            string
	shouldEmitLLMDelta       bool
	llmDeltaContentQueued    int
	llmDeltaReasoningQueued  int
	passthroughMode          bool
	seenFirstContent         bool
	upstreamSeq              int64
	upstreamSawDone          bool
	upstreamLastFinishReason string
	mu                       sync.Mutex

	// passthroughContent tracks content during passthrough mode for DB persistence
	passthroughContent          strings.Builder
	passthroughReasoningContent strings.Builder
	passthroughContentDeltas    []string
}

type llmDeltaProcessHistoryBlock struct {
	Content   string
	DeltaType string
	Timestamp int64
}

type streamToolCallDelta struct {
	Index    *int   `json:"index"`
	Id       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// NewLLMDeltaCollector creates a new collector that emits llm_delta events
func NewLLMDeltaCollector(c *gin.Context, ctx context.Context, requestId string) *LLMDeltaCollector {
	return &LLMDeltaCollector{
		ResponseWriter: c.Writer,
		content:        strings.Builder{},
		visibleContent: strings.Builder{},
		toolCalls:      make(map[int]*relay_model.Tool),
		pendingDeltas:  make(map[string]*strings.Builder),
		pendingLastFlush: map[string]time.Time{
			"content":   time.Now(),
			"reasoning": time.Now(),
		},
		contentSanitizer: newStreamControlSanitizer(),
		requestId:        requestId,
		ctx:              ctx,
		c:                c,
	}
}

// Write implements ResponseWriter interface.
// In passthrough mode, directly forwards SSE data to the underlying ResponseWriter.
// Otherwise, parses SSE and emits llm_delta for intermediate turns.
func (w *LLMDeltaCollector) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.passthroughMode {
		if isInternalAgentStreamTurn(w.c) {
			return w.writeInternalPassthrough(b)
		}
		return w.writeExternalPassthrough(b)
	}
	w.sseBuffer.Write(b)
	buffer := strings.ReplaceAll(w.sseBuffer.String(), "\r\n", "\n")

	for {
		idx := strings.Index(buffer, "\n\n")
		if idx == -1 {
			break
		}
		event := buffer[:idx]
		buffer = buffer[idx+2:]
		w.processSSEEvent(event)
		if w.passthroughMode {
			// The residual bytes may be only the beginning of the next SSE
			// event. Transfer them to the passthrough parser without clearing
			// the buffer it uses to retain that partial event.
			w.sseBuffer.Reset()
			if buffer != "" {
				if isInternalAgentStreamTurn(w.c) {
					_, _ = w.writeInternalPassthrough([]byte(buffer))
				} else {
					_, _ = w.writeExternalPassthrough([]byte(buffer))
				}
			}
			return len(b), nil
		}
	}

	w.sseBuffer.Reset()
	if buffer != "" {
		w.sseBuffer.WriteString(buffer)
	}
	return len(b), nil
}

// writeExternalPassthrough forwards SSE bytes to the underlying writer for non-internal
// passthrough turns and also tracks the content into passthroughContent / passthroughContentDeltas.
// Without this tracking, mirrorAgentRunFinalResponse would persist an empty answer to
// agent_run_events and subscribe clients would see an empty final message.
func (w *LLMDeltaCollector) writeExternalPassthrough(b []byte) (int, error) {
	w.sseBuffer.Write(b)
	buffer := strings.ReplaceAll(w.sseBuffer.String(), "\r\n", "\n")

	for {
		idx := strings.Index(buffer, "\n\n")
		if idx == -1 {
			break
		}
		event := buffer[:idx]
		buffer = buffer[idx+2:]
		// External passthrough must forward every event (including [DONE]) to the client,
		// but only structured deltas should be tracked for DB persistence.
		if _, err := w.ResponseWriter.Write([]byte(event + "\n\n")); err != nil {
			return len(b), err
		}
		if isSSEDataDoneEvent(event) {
			w.upstreamSeq++
			w.upstreamSawDone = true
		} else {
			w.trackPassthroughContent(event)
		}
	}

	w.sseBuffer.Reset()
	if buffer != "" {
		w.sseBuffer.WriteString(buffer)
	}
	return len(b), nil
}

func (w *LLMDeltaCollector) writeInternalPassthrough(b []byte) (int, error) {
	w.sseBuffer.Write(b)
	buffer := strings.ReplaceAll(w.sseBuffer.String(), "\r\n", "\n")

	for {
		idx := strings.Index(buffer, "\n\n")
		if idx == -1 {
			break
		}
		event := buffer[:idx]
		buffer = buffer[idx+2:]
		if isSSEDataDoneEvent(event) {
			w.upstreamSeq++
			w.upstreamSawDone = true
			continue
		}
		sanitizedEvent, shouldForward := w.sanitizeInternalPassthroughEvent(event)
		if !shouldForward {
			continue
		}
		if _, err := w.ResponseWriter.Write([]byte(sanitizedEvent + "\n\n")); err != nil {
			return len(b), err
		}

		// Track content in passthrough mode for later DB persistence
		w.trackPassthroughContent(sanitizedEvent)
	}

	w.sseBuffer.Reset()
	if buffer != "" {
		w.sseBuffer.WriteString(buffer)
	}
	return len(b), nil
}

// sanitizeInternalPassthroughEvent keeps the outer stream under one terminal
// owner. Internal provider finish frames and tool protocol are consumed here;
// only visible deltas are forwarded to the request-level stream writer.
func (w *LLMDeltaCollector) sanitizeInternalPassthroughEvent(event string) (string, bool) {
	dataLine := strings.TrimSpace(event)
	if strings.HasPrefix(dataLine, "data:") {
		dataLine = strings.TrimSpace(dataLine[5:])
	}
	if dataLine == "" || dataLine == "[DONE]" {
		return event, true
	}

	var payload struct {
		Choices []struct {
			Delta struct {
				Content          string                `json:"content"`
				ReasoningContent string                `json:"reasoning_content"`
				ToolCalls        []streamToolCallDelta `json:"tool_calls"`
			} `json:"delta"`
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(dataLine), &payload); err != nil || len(payload.Choices) == 0 {
		return event, true
	}

	choice := payload.Choices[0]
	if len(choice.Delta.ToolCalls) > 0 {
		if w.decisionResolved && w.decisionValue == DecisionDone && w.shouldBufferDiscussionPlanningContent() {
			// Explicit DONE already committed the answer to outer SSE. A later
			// tool_call violates that protocol; never execute it or append its
			// attached planning text to the answer already shown to the user.
			w.upstreamSeq++
			logger.Warnf(w.ctx, "【探讨】DONE 后收到违规工具调用，已丢弃: request_id=%s", w.requestId)
			return "", false
		}
		firstLateToolCall := !w.hasToolCall
		w.hasToolCall = true
		w.upstreamSeq++
		if choice.Delta.Content != "" {
			w.passthroughContent.WriteString(choice.Delta.Content)
		}
		if choice.Delta.ReasoningContent != "" {
			w.passthroughReasoningContent.WriteString(choice.Delta.ReasoningContent)
		}
		w.recordStreamToolCalls(choice.Delta.ToolCalls)
		if firstLateToolCall {
			logger.Warnf(w.ctx, "【技能运行】内部透传后收到延迟工具调用，已拦截外泄并恢复Agent执行: request_id=%s", w.requestId)
		}
		return "", false
	}
	if choice.FinishReason == nil {
		return event, true
	}

	finishReason := strings.TrimSpace(*choice.FinishReason)
	if finishReason != "" {
		w.upstreamSeq++
		w.upstreamLastFinishReason = finishReason
	}
	if finishReason == "tool_calls" {
		return "", false
	}

	// A provider may combine the final visible delta and finish_reason in one
	// frame. Keep the delta, but remove finish_reason so runAgentLoop emits the
	// single canonical stop after process/output persistence is complete.
	if choice.Delta.Content == "" && choice.Delta.ReasoningContent == "" {
		return "", false
	}
	var generic map[string]interface{}
	if err := json.Unmarshal([]byte(dataLine), &generic); err != nil {
		return "", false
	}
	choices, _ := generic["choices"].([]interface{})
	if len(choices) == 0 {
		return "", false
	}
	choiceMap, _ := choices[0].(map[string]interface{})
	if choiceMap == nil {
		return "", false
	}
	delete(choiceMap, "finish_reason")
	rebuilt, err := json.Marshal(generic)
	if err != nil {
		return "", false
	}
	return "data: " + string(rebuilt), true
}

// trackPassthroughContent parses an SSE data line during passthrough and buffers the content
func (w *LLMDeltaCollector) trackPassthroughContent(event string) {
	// Strip "data:" prefix if present
	dataLine := strings.TrimSpace(event)
	if strings.HasPrefix(dataLine, "data:") {
		dataLine = strings.TrimSpace(dataLine[5:])
	}
	if dataLine == "" || dataLine == "[DONE]" {
		return
	}
	w.upstreamSeq++

	// Parse the SSE JSON payload to extract delta content
	var payload struct {
		Choices []struct {
			Delta struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
			} `json:"delta"`
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(dataLine), &payload); err != nil {
		return
	}
	if len(payload.Choices) == 0 {
		return
	}

	finishReason := ""
	if payload.Choices[0].FinishReason != nil {
		finishReason = *payload.Choices[0].FinishReason
		if finishReason != "" {
			w.upstreamLastFinishReason = finishReason
		}
	}
	delta := payload.Choices[0].Delta
	if delta.Content != "" {
		w.passthroughContent.WriteString(delta.Content)
		w.passthroughContentDeltas = append(w.passthroughContentDeltas, delta.Content)
	}
	if delta.ReasoningContent != "" {
		w.passthroughReasoningContent.WriteString(delta.ReasoningContent)
	}
}

func isSSEDataDoneEvent(event string) bool {
	lines := strings.Split(event, "\n")
	var dataLines []string
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimPrefix(line, "data:")
			payload = strings.TrimLeft(payload, " ")
			dataLines = append(dataLines, payload)
		}
	}
	return strings.Join(dataLines, "\n") == "[DONE]"
}

func (w *LLMDeltaCollector) processSSEEvent(event string) {
	lines := strings.Split(event, "\n")
	var dataLines []string
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimPrefix(line, "data:")
			payload = strings.TrimLeft(payload, " ")
			dataLines = append(dataLines, payload)
		}
	}
	if len(dataLines) == 0 {
		return
	}
	dataContent := strings.Join(dataLines, "\n")
	w.upstreamSeq++
	if dataContent == "" || dataContent == "[DONE]" {
		if dataContent == "[DONE]" {
			w.upstreamSawDone = true
			w.flushVisibleControlState()
		}
		w.flushPendingDeltas(true)
		return
	}

	// 透传 process.step 类型的消息
	var genericPayload map[string]interface{}
	if err := json.Unmarshal([]byte(dataContent), &genericPayload); err == nil {
		if object, ok := genericPayload["object"].(string); ok && object == "process.step" {
			origWriter := w.c.Writer
			w.c.Writer = w.ResponseWriter
			_, writeErr := w.ResponseWriter.Write([]byte("data: " + dataContent + "\n\n"))
			w.c.Writer = origWriter
			if writeErr != nil {
				logger.Warnf(w.ctx, "Failed to pass through process.step: %v", writeErr)
			}
			return
		}
	}

	var streamResp struct {
		Choices []struct {
			FinishReason interface{} `json:"finish_reason"`
			Delta        struct {
				Content          *string               `json:"content"`
				ReasoningContent *string               `json:"reasoning_content"`
				ToolCalls        []streamToolCallDelta `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
	}

	if err := json.Unmarshal([]byte(dataContent), &streamResp); err != nil {
		return
	}
	if len(streamResp.Choices) == 0 {
		return
	}
	if streamResp.Choices[0].FinishReason != nil {
		finishReason := fmt.Sprintf("%v", streamResp.Choices[0].FinishReason)
		if finishReason != "" && finishReason != "<nil>" {
			w.upstreamLastFinishReason = finishReason
			if finishReason == "tool_calls" {
				// Some providers send the finish marker separately from the
				// tool_calls delta. Treat it as a control turn immediately.
				w.hasToolCall = true
				w.enableLLMDeltaIfNeeded("tool_calls_finish_reason")
			}
		}
	}
	delta := streamResp.Choices[0].Delta

	hasVisibleContent := delta.Content != nil && *delta.Content != ""
	hasReasoningContent := delta.ReasoningContent != nil && *delta.ReasoningContent != ""

	// 工具调用优先处理
	if len(delta.ToolCalls) > 0 {
		w.hasToolCall = true
		w.enableLLMDeltaIfNeeded("tool_calls")
		// 处理内容部分（可能有 tool_calls 和 content 同时出现）
		if delta.Content != nil && *delta.Content != "" {
			chunk := *delta.Content
			w.content.WriteString(chunk)
			w.resolveDecisionFromBufferedContent()
			if visible := w.contentSanitizer.Add(chunk); visible != "" {
				w.visibleContent.WriteString(visible)
				w.contentDeltas = append(w.contentDeltas, visible)
				if w.shouldEmitLLMDelta {
					w.queueVisibleContentLLMDelta()
				}
			}
		}
		if delta.ReasoningContent != nil && *delta.ReasoningContent != "" {
			w.reasoningContent.WriteString(*delta.ReasoningContent)
			if w.shouldEmitLLMDelta {
				w.queueReasoningContentLLMDelta()
			}
		}
		w.recordStreamToolCalls(delta.ToolCalls)
		return
	}

	// Ordinary planning streams into process.step. Discussion planning buffers
	// undecided text until tool calls or completion, to avoid showing the same
	// answer in the reasoning pane and again in outer choices.
	// Agentic RAG planning streams native reasoning_content live into process.step
	// while speculatively holding a short content prefix:
	// - if tool_calls arrive, the prelude flushes into process.step (never leaks to outer answer);
	// - if content grows into a real answer (no tool_calls), it commits immediately to live outer passthrough.
	if !w.seenFirstContent && hasVisibleContent && !w.hasToolCall {
		contentChunk := *delta.Content
		if w.shouldRoutePlanningToProcess() {
			w.seenFirstContent = true
			if !w.shouldBufferPlanningAnswer() && !w.shouldHoldAgenticPlanningContent() {
				w.enableLLMDeltaIfNeeded("planning_phase")
			}
		} else if w.shouldDelayPassthroughForDecision(contentChunk) {
			// 内容可能包含决策标签，不立即透传，继续缓冲
			w.seenFirstContent = true
			// 继续下面的常规内容处理
		} else {
			w.seenFirstContent = true
			w.switchToPassthrough(dataContent)
			return
		}
	} else if !w.seenFirstContent && hasReasoningContent && !w.hasToolCall {
		if w.shouldHoldAgenticPlanningContent() {
			if w.llmDeltaReasoningQueued == 0 {
				w.pendingLastFlush["reasoning"] = time.Time{}
			}
			w.reasoningContent.WriteString(*delta.ReasoningContent)
			w.queueReasoningContentLLMDelta()
			return
		}
		if !w.shouldBufferPlanningAnswer() {
			w.enableLLMDeltaIfNeeded("internal_reasoning")
		}
	}

	// 常规内容处理（已有 tool_call 或 llm_delta 已启用或处于试探缓冲中）
	if delta.Content != nil && *delta.Content != "" {
		chunk := *delta.Content
		w.content.WriteString(chunk)
		w.resolveDecisionFromBufferedContent()
		if visible := w.contentSanitizer.Add(chunk); visible != "" {
			w.visibleContent.WriteString(visible)
			w.contentDeltas = append(w.contentDeltas, visible)
			if w.shouldEmitLLMDelta {
				w.queueVisibleContentLLMDelta()
			}
		}
	}
	if delta.ReasoningContent != nil && *delta.ReasoningContent != "" {
		w.reasoningContent.WriteString(*delta.ReasoningContent)
		if w.shouldEmitLLMDelta || w.shouldHoldAgenticPlanningContent() {
			w.queueReasoningContentLLMDelta()
		}
	}

	if w.decisionResolved && w.decisionValue != DecisionDone {
		w.enableLLMDeltaIfNeeded("decision")
	} else if w.decisionResolved && w.decisionValue == DecisionDone && !w.hasToolCall &&
		(!w.shouldRoutePlanningToProcess() || (w.shouldBufferDiscussionPlanningContent() &&
			strings.HasPrefix(strings.TrimSpace(w.content.String()), "<decision>DONE</decision>"))) {
		// An explicit DONE at the start of a discussion planning turn commits
		// the model to its final answer. Reveal content in outer SSE immediately.
		w.switchBufferedContentToPassthroughLocked("decision_done")
	} else if w.shouldCommitRAGBufferedAnswer() {
		w.flushPendingDeltas(true)
		w.switchBufferedContentToPassthroughLocked("rag_answer_commit")
	}
}

func (w *LLMDeltaCollector) recordStreamToolCalls(toolCalls []streamToolCallDelta) {
	for _, tc := range toolCalls {
		idx := 0
		if tc.Index != nil {
			idx = *tc.Index
		}
		existing, ok := w.toolCalls[idx]
		if !ok {
			existing = &relay_model.Tool{Id: tc.Id, Type: tc.Type}
			w.toolCalls[idx] = existing
		}
		if tc.Id != "" {
			existing.Id = tc.Id
		}
		if tc.Type != "" {
			existing.Type = tc.Type
		}
		if tc.Function.Name != "" {
			existing.Function.Name = tc.Function.Name
		}
		if tc.Function.Arguments != "" {
			currentArgs, _ := existing.Function.Arguments.(string)
			existing.Function.Arguments = currentArgs + tc.Function.Arguments
		}
	}
}

func (w *LLMDeltaCollector) switchBufferedContentToPassthroughLocked(trigger string) {
	if w.passthroughMode || w.hasToolCall {
		return
	}
	visible := w.visibleContent.String()
	if visible == "" {
		return
	}
	payload := map[string]interface{}{
		"choices": []map[string]interface{}{
			{"delta": map[string]interface{}{"content": visible}},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		logger.Warnf(w.ctx, "【技能运行】最终正文切换透传失败: trigger=%s, err=%v", trigger, err)
		return
	}
	logger.Debugf(w.ctx, "【技能运行】最终正文切换透传: trigger=%s, content_len=%d", trigger, len(visible))
	if isFastRAGPlanningTurn(w.c) {
		// 前缀已通过正文与引用校验，保留与下一分片衔接的空格和 Markdown 换行。
		w.startPassthrough(string(raw))
		return
	}
	w.switchToPassthrough(string(raw))
}

// emitLLMDelta sends a llm_delta process step to the client
func (w *LLMDeltaCollector) emitLLMDelta(content string, deltaType string) {
	w.captureProcessHistoryDelta(content, deltaType)
	step := ProcessStep{
		StepCode:  "llm_delta",
		Name:      "LLM 输出",
		Status:    "streaming",
		Message:   "",
		Data:      map[string]interface{}{"content": content, "type": deltaType},
		Timestamp: time.Now().Unix(),
	}
	// NOTE:
	// During intermediate streaming turns, c.Writer is replaced by this collector.
	// sendProcessStep writes to c.Writer, so we must temporarily swap back to the
	// underlying writer, otherwise the event will be recursively swallowed.
	origWriter := w.c.Writer
	w.c.Writer = w.ResponseWriter
	err := sendProcessStep(w.c, w.requestId, step)
	w.c.Writer = origWriter
	if err != nil {
		logger.Warnf(w.ctx, "Failed to send llm_delta step: %v", err)
	}
}

func (w *LLMDeltaCollector) captureProcessHistoryDelta(content string, deltaType string) {
	if content == "" {
		return
	}
	if deltaType == "" {
		deltaType = "reasoning"
	}
	lastIndex := len(w.processHistoryBlocks) - 1
	if lastIndex >= 0 && w.processHistoryBlocks[lastIndex].DeltaType == deltaType {
		w.processHistoryBlocks[lastIndex].Content += content
		return
	}
	w.processHistoryBlocks = append(w.processHistoryBlocks, llmDeltaProcessHistoryBlock{
		Content:   content,
		DeltaType: deltaType,
		Timestamp: time.Now().Unix(),
	})
}

// TakeProcessHistorySteps returns compact completed snapshots for exactly the
// llm_delta blocks that were already exposed to the live process stream. The
// live stream remains chunk based, while message history stores one row per
// contiguous reasoning/content block instead of one row per token.
func (w *LLMDeltaCollector) TakeProcessHistorySteps() []ProcessStep {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.processHistoryBlocks) == 0 {
		return nil
	}

	blocks := w.processHistoryBlocks
	w.processHistoryBlocks = nil
	steps := make([]ProcessStep, 0, len(blocks))
	for _, block := range blocks {
		if block.Content == "" {
			continue
		}
		steps = append(steps, ProcessStep{
			StepCode: "llm_delta",
			Name:     "LLM 输出",
			Status:   STEP_STATUS_COMPLETED,
			Data: map[string]interface{}{
				"content": block.Content,
				"type":    block.DeltaType,
			},
			Timestamp: block.Timestamp,
		})
	}
	return steps
}

func (w *LLMDeltaCollector) queueLLMDelta(content string, deltaType string) {
	if content == "" {
		return
	}
	if !config.IsSSECompactMode() {
		w.emitLLMDelta(content, deltaType)
		return
	}
	builder, ok := w.pendingDeltas[deltaType]
	if !ok || builder == nil {
		builder = &strings.Builder{}
		w.pendingDeltas[deltaType] = builder
	}
	builder.WriteString(content)

	shouldFlush := builder.Len() >= compactLLMDeltaFlushChars
	if !shouldFlush {
		last := w.pendingLastFlush[deltaType]
		if last.IsZero() || time.Since(last) >= compactLLMDeltaFlushWindow {
			shouldFlush = true
		}
	}
	if shouldFlush {
		w.flushPendingDeltaType(deltaType)
		return
	}
	w.schedulePendingDeltaFlushLocked()
}

func (w *LLMDeltaCollector) schedulePendingDeltaFlushLocked() {
	if w.pendingFlushTimer != nil {
		return
	}
	w.pendingFlushTimer = time.AfterFunc(compactLLMDeltaFlushWindow, w.flushPendingDeltasOnTimer)
}

func (w *LLMDeltaCollector) stopPendingDeltaFlushTimerLocked() {
	if w.pendingFlushTimer == nil {
		return
	}
	w.pendingFlushTimer.Stop()
	w.pendingFlushTimer = nil
}

func (w *LLMDeltaCollector) flushPendingDeltasOnTimer() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pendingFlushTimer = nil
	w.flushPendingDeltas(true)
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *LLMDeltaCollector) flushPendingDeltaType(deltaType string) {
	builder := w.pendingDeltas[deltaType]
	if builder == nil || builder.Len() == 0 {
		return
	}
	payload := builder.String()
	builder.Reset()
	w.pendingLastFlush[deltaType] = time.Now()
	w.emitLLMDelta(payload, deltaType)
}

func (w *LLMDeltaCollector) flushPendingDeltas(force bool) {
	if force {
		w.stopPendingDeltaFlushTimerLocked()
	}
	for deltaType, builder := range w.pendingDeltas {
		if builder == nil || builder.Len() == 0 {
			continue
		}
		if force {
			w.flushPendingDeltaType(deltaType)
			continue
		}
		last := w.pendingLastFlush[deltaType]
		if last.IsZero() || time.Since(last) >= compactLLMDeltaFlushWindow || builder.Len() >= compactLLMDeltaFlushChars {
			w.flushPendingDeltaType(deltaType)
		}
	}
}

func (w *LLMDeltaCollector) resolveDecisionFromBufferedContent() {
	if w.decisionResolved {
		return
	}
	event := ParseAgentControlEvent(w.content.String())
	if event == nil || event.Decision == nil {
		return
	}
	w.decisionResolved = true
	w.decisionValue = event.Decision.Decision
}

func (w *LLMDeltaCollector) enableLLMDeltaIfNeeded(trigger string) {
	wasEnabled := w.shouldEmitLLMDelta
	if !wasEnabled {
		w.shouldEmitLLMDelta = true
		w.pendingLastFlush["content"] = time.Time{}
		w.pendingLastFlush["reasoning"] = time.Time{}
	}
	if w.visibleContent.Len() > 0 {
		w.queueVisibleContentLLMDelta()
	}
	if w.reasoningContent.Len() > 0 {
		w.queueReasoningContentLLMDelta()
	}
	// logger.Debugf(w.ctx,
	// 	"【技能运行】启用 llm_delta: trigger=%s, decision=%s, has_tool_call=%v, content_len=%d, reasoning_len=%d",
	// 	trigger, w.decisionValue, w.hasToolCall, w.visibleContent.Len(), w.reasoningContent.Len())
}

func (w *LLMDeltaCollector) queueVisibleContentLLMDelta() {
	visible := w.visibleContent.String()
	if visible == "" || w.llmDeltaContentQueued >= len(visible) {
		return
	}
	w.queueLLMDelta(visible[w.llmDeltaContentQueued:], "content")
	w.llmDeltaContentQueued = len(visible)
}

func (w *LLMDeltaCollector) queueReasoningContentLLMDelta() {
	reasoning := w.reasoningContent.String()
	if reasoning == "" || w.llmDeltaReasoningQueued >= len(reasoning) {
		return
	}
	w.queueLLMDelta(reasoning[w.llmDeltaReasoningQueued:], "reasoning")
	w.llmDeltaReasoningQueued = len(reasoning)
}

const discussionPlanningBufferContentContextKey = "agent_discussion_planning_buffer_content"
const fastRAGAnswerContextKey = "agent_fast_rag_answer"

func isFastRAGPlanningTurn(c *gin.Context) bool {
	return c != nil && c.GetBool(fastRAGAnswerContextKey) && !c.GetBool(discussionPlanningBufferContentContextKey) &&
		c.GetInt("agent_loop_turn") == 1 && getAgentStreamPhase(c) == agentStreamPhasePlanning
}

// 若随后收到工具调用，收集器会把暂存内容转入过程步骤。探讨的 DONE 协议仍单独处理。
func (w *LLMDeltaCollector) shouldBufferPlanningAnswer() bool {
	return w.shouldBufferDiscussionPlanningContent() ||
		(!w.hasToolCall && w.shouldRoutePlanningToProcess() && isFastRAGPlanningTurn(w.c))
}

func (w *LLMDeltaCollector) shouldBufferDiscussionPlanningContent() bool {
	if !w.shouldRoutePlanningToProcess() || w.c == nil {
		return false
	}
	enabled, _ := w.c.Get(discussionPlanningBufferContentContextKey)
	value, _ := enabled.(bool)
	return value && !w.hasToolCall
}

func (w *LLMDeltaCollector) shouldRoutePlanningToProcess() bool {
	return isInternalAgentStreamTurn(w.c) && getAgentStreamPhase(w.c) == agentStreamPhasePlanning
}

// shouldHoldAgenticPlanningContent 在 Agentic RAG 规划轮中对正文 content 启用短前缀试探缓冲：
// 1. 若随后到达 tool_calls，短过渡语自动归入 process.step (llm_delta)，不污染外层最终正文；
// 2. 若无 tool_calls 且正文呈现真实最终回答形态，则立即切入外层真流式透传，消除额外整轮重答。
func (w *LLMDeltaCollector) shouldHoldAgenticPlanningContent() bool {
	if !w.shouldRoutePlanningToProcess() || w.c == nil || w.hasToolCall || w.shouldEmitLLMDelta {
		return false
	}
	return w.c.GetBool(agenticRAGModeContextKey)
}

func (w *LLMDeltaCollector) shouldCommitRAGBufferedAnswer() bool {
	if w.passthroughMode || w.hasToolCall || w.shouldEmitLLMDelta {
		return false
	}
	const minStructuredRunes = 48
	if isFastRAGPlanningTurn(w.c) {
		// 控制标签已被过滤或仍在拼接时，原始正文和可见正文的长度不同。
		if !w.shouldRoutePlanningToProcess() || w.decisionResolved || w.upstreamLastFinishReason != "" ||
			w.content.Len() != w.visibleContent.Len() {
			return false
		}
		// 快速检索保留短过渡语，等首个有效引用闭合后再切换。
		visible := w.visibleContent.String()
		return strings.ContainsAny(visible, "]】") && utf8.RuneCountInString(strings.TrimSpace(visible)) >= minStructuredRunes &&
			hasValidSourcedAnswer(w.c, visible)
	}
	if !w.shouldHoldAgenticPlanningContent() {
		return false
	}
	// 无任何检索来源时暂缓提前提交，让主循环先完成超纲策略判定；
	// 但 WorkAI 按需检索模式允许零检索直接流式回答，不阻塞首帧透传。
	if !w.c.GetBool(agenticRAGOptionalModeContextKey) {
		if reg := getRequestSourceRegistryIfPresent(w.c); reg != nil && reg.Count() == 0 {
			return false
		}
	}
	visible := strings.TrimSpace(w.visibleContent.String())
	if visible == "" {
		return false
	}
	runes := utf8.RuneCountInString(visible)
	if runes >= 120 {
		return true
	}
	if runes >= minStructuredRunes && (strings.Contains(visible, "\n\n") ||
		strings.Contains(visible, "\n#") ||
		strings.Contains(visible, "\n|") ||
		strings.Contains(visible, "[Source:") ||
		strings.HasPrefix(visible, "#")) {
		return true
	}
	return false
}

// PromoteBufferedContentToLLMDelta covers fallback tool calls encoded in
// ordinary content instead of delta.tool_calls.
func (w *LLMDeltaCollector) PromoteBufferedContentToLLMDelta(trigger string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.passthroughMode {
		return
	}
	w.hasToolCall = true
	w.enableLLMDeltaIfNeeded(trigger)
	w.flushVisibleControlState()
	w.flushPendingDeltas(true)
}

func (w *LLMDeltaCollector) switchToPassthrough(currentDataContent string) {
	sanitized, ok := sanitizeDecisionPassthroughDataContent(currentDataContent)
	if !ok {
		sanitized = ""
	}
	w.startPassthrough(sanitized)
}

func (w *LLMDeltaCollector) startPassthrough(currentDataContent string) {
	if w.passthroughMode {
		return
	}
	w.passthroughMode = true
	logger.Debugf(w.ctx, "【技能运行】切换到透传模式: has_tool_call=%v, content_len=%d", w.hasToolCall, w.visibleContent.Len())
	SetUpStreamResponseHeaders(w.c)
	w.sseBuffer.Reset()
	if currentDataContent != "" {
		w.ResponseWriter.Write([]byte("data: " + currentDataContent + "\n\n"))
		// 首段也要计入历史和最终快照。
		w.trackPassthroughContent("data: " + currentDataContent)
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
	// Reasoning may have streamed as process.step before the first visible content.
	// Preserve it for persistence and for a defensive late tool-call handoff.
	if w.reasoningContent.Len() > 0 {
		w.passthroughReasoningContent.WriteString(w.reasoningContent.String())
	}
	w.content.Reset()
	w.reasoningContent.Reset()
	w.visibleContent.Reset()
	w.contentDeltas = nil
}

func sanitizeDecisionPassthroughDataContent(dataContent string) (string, bool) {
	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(dataContent), &payload); err != nil {
		return dataContent, true
	}

	choices, ok := payload["choices"].([]interface{})
	if !ok {
		return dataContent, true
	}

	hasVisibleContent := false
	for _, choiceAny := range choices {
		choice, ok := choiceAny.(map[string]interface{})
		if !ok {
			continue
		}
		delta, ok := choice["delta"].(map[string]interface{})
		if !ok {
			continue
		}
		contentAny, exists := delta["content"]
		if !exists {
			continue
		}
		content := toString(contentAny)
		cleanContent := sanitizeFinalAssistantContent(content)
		if cleanContent == "" {
			delete(delta, "content")
			continue
		}
		delta["content"] = cleanContent
		hasVisibleContent = true
	}

	if !hasVisibleContent {
		return "", false
	}
	rebuilt, err := json.Marshal(payload)
	if err != nil {
		return dataContent, true
	}
	return string(rebuilt), true
}

func (w *LLMDeltaCollector) IsPassthrough() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.passthroughMode
}

func (w *LLMDeltaCollector) shouldDelayPassthroughForDecision(contentChunk string) bool {
	if !strings.Contains(contentChunk, "<decision>") && !strings.Contains(contentChunk, "decision>") {
		return false
	}
	startIdx := strings.Index(contentChunk, "<decision>")
	if startIdx == -1 {
		return true
	}
	endIdx := strings.Index(contentChunk, "</decision>")
	if endIdx == -1 {
		return true
	}
	decisionValue := strings.TrimSpace(contentChunk[startIdx+len("<decision>") : endIdx])
	if decisionValue == DecisionDone {
		return false
	}
	return true
}

func getAgentInitialStreamPhase(c *gin.Context) string {
	if c == nil {
		return agentStreamPhasePlanning
	}
	if value, ok := c.Get(agentInitialStreamPhaseContextKey); ok {
		phase, _ := value.(string)
		if phase == agentStreamPhaseAnswering {
			return agentStreamPhaseAnswering
		}
	}
	return agentStreamPhasePlanning
}

func getAgentStreamPhase(c *gin.Context) string {
	if c == nil {
		return agentStreamPhasePlanning
	}
	if value, ok := c.Get(agentStreamPhaseContextKey); ok {
		if phase, ok := value.(string); ok && phase == agentStreamPhaseAnswering {
			return agentStreamPhaseAnswering
		}
	}
	return agentStreamPhasePlanning
}

const discussionDefaultPlanningPrompt = "本轮可以使用已授权的探讨工具。若问题需要历史探讨、老板认知或经营记忆，请直接调用对应工具，不能跳过必要查询。如果不需要调用工具且已准备好直接答复，请在 content 开头输出 <decision>DONE</decision>，然后连续输出给用户的最终答案（如有 RAG 证据则按 [Source:x-y] 引用）。输出该标记即表示不再调用工具。不要输出其他规划文字或原始思考。"

// A selected meeting changes answer priority only if its evidence actually
// made it into the RAG sources, rather than just having a file ID attached.
func discussionPlanningPrompt(c *gin.Context, agent *model.Agent, request *ChatRequest) string {
	if c == nil || !isDiscussionAgentAuthorized(agent) {
		return discussionDefaultPlanningPrompt
	}
	value, ok := c.Get("rag_sources")
	if !ok {
		return discussionDefaultPlanningPrompt
	}
	sources, ok := value.([]rag.SourceReference)
	if !ok {
		return discussionDefaultPlanningPrompt
	}
	evidence, selected := selectedMeetingEvidence(request, sources)
	if !selected || (!evidence.HasMinutes && !evidence.HasInsight) {
		return discussionDefaultPlanningPrompt
	}
	available := make([]string, 0, 3)
	if evidence.HasMinutes {
		available = append(available, "会议纪要")
	}
	if evidence.HasInsight {
		available = append(available, "决策洞察 Markdown（AI 分析，不等于已确认决议）")
	}
	if evidence.HasTranscript {
		available = append(available, "会议逐字稿")
	}
	return "当前会议已提供：" + strings.Join(available, "、") +
		"。用户追问本次会议的结论、洞察、人员、客户、项目或风险时，应优先使用这些已提供的资料直接回答，当前资料足够时不需要再次调用工具搜索；优先以会议原话和纪要核验洞察的判断。只有用户询问跨会议历史才按需使用 search_discussion_history；需要本次会议之外且未提供的经营事实才调用 query_business_memory；需要老板独立的长期判断原则才调用 query_boss_cognitions。不要仅因出现客户、项目或判断等词就调用工具。若已可回答，在 content 开头输出 <decision>DONE</decision>，之后直接连续输出最终答案并按真实来源引用 [Source:x-y]；DONE 后不再调用工具，不输出规划文字。"
}

func shouldStartAgentFinalAnswerTurn(streamPhase string, finalAnswerOnly bool) bool {
	return streamPhase == agentStreamPhasePlanning && !finalAnswerOnly
}

// A discussion agent may have optional read-only tools but already provide a
// grounded answer without calling any tool. Avoid an unnecessary LLM retry
// that can replace a correct answer with transcript text.
func shouldFinalizeDiscussionPlanningAnswer(c *gin.Context, agent *model.Agent, streamPhase string, finalAnswerOnly bool, content string, upstreamComplete bool, hasToolCalls bool) bool {
	if !shouldStartAgentFinalAnswerTurn(streamPhase, finalAnswerOnly) ||
		!isDiscussionAgentAuthorized(agent) || !upstreamComplete || hasToolCalls {
		return false
	}
	return hasValidSourcedAnswer(c, content)
}

func shouldFinalizeFastRAGAnswer(c *gin.Context, content, finishReason string, upstreamComplete, hasToolCalls bool) bool {
	return isFastRAGPlanningTurn(c) && upstreamComplete && !hasToolCalls &&
		(finishReason == "" || finishReason == "stop") && hasValidSourcedAnswer(c, content)
}

func hasValidSourcedAnswer(c *gin.Context, content string) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || trimmed != sanitizeFinalAssistantContent(trimmed) {
		return false
	}
	// Never promote control protocol or provider special tokens into a final
	// answer. Let the existing answering fallback handle those cases.
	lower := strings.ToLower(trimmed)
	for _, marker := range []string{"<decision", "</decision", "<skill_name", "</skill_name", "<tool_call", "</tool_call", "<function_call", "<|", "<｜", "dsml", "function_calls", "invoke name=", "\"tool_calls\""} {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	if c == nil {
		return false
	}
	value, ok := c.Get("rag_sources")
	if !ok {
		return false
	}
	sources, ok := value.([]rag.SourceReference)
	if !ok || len(sources) == 0 {
		return false
	}
	validated, stats := validateAnswerCitations(trimmed, sources)
	return strings.TrimSpace(validated) != "" && stats.Valid > 0 && stats.Invalid == 0
}

func shouldReserveAgentFinalAnswerTurn(turnCount, maxTurns int, streamPhase string, finalAnswerOnly bool) bool {
	return maxTurns > 0 && turnCount == maxTurns-1 && shouldStartAgentFinalAnswerTurn(streamPhase, finalAnswerOnly)
}

func (w *LLMDeltaCollector) drainResidualSSEBuffer() {
	if w.sseBuffer.Len() == 0 {
		return
	}
	remaining := strings.ReplaceAll(w.sseBuffer.String(), "\r\n", "\n")
	remaining = strings.TrimSpace(remaining)
	if remaining == "" {
		w.sseBuffer.Reset()
		return
	}
	// Be tolerant of upstream streams that end without trailing "\n\n".
	// Parsing once here avoids dropping the last delta chunk.
	w.processSSEEvent(remaining)
	w.sseBuffer.Reset()
}

func (w *LLMDeltaCollector) flushVisibleControlState() {
	if w.contentSanitizer == nil {
		return
	}
	if visible := w.contentSanitizer.Flush(); visible != "" {
		w.visibleContent.WriteString(visible)
		w.contentDeltas = append(w.contentDeltas, visible)
		if w.shouldEmitLLMDelta {
			w.queueVisibleContentLLMDelta()
		}
	}
}

// GetContent returns the buffered content and assembled tool calls for parsing.
// In passthrough mode, returns empty values as content was forwarded directly.
func (w *LLMDeltaCollector) GetContent() (string, string, []relay_model.Tool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	toolCalls := w.assembledToolCallsLocked()
	if w.passthroughMode {
		if len(toolCalls) == 0 {
			return "", "", nil
		}
		return w.passthroughContent.String(), w.passthroughReasoningContent.String(), toolCalls
	}
	w.drainResidualSSEBuffer()
	w.flushVisibleControlState()
	w.flushPendingDeltas(true)
	toolCalls = w.assembledToolCallsLocked()
	content := w.content.String()
	reasoning := w.reasoningContent.String()
	return content, reasoning, toolCalls
}

func collectAgentLoopResponse(w *LLMDeltaCollector) (string, string, []relay_model.Tool) {
	content, reasoning, toolCalls := w.GetContent()
	if w.IsPassthrough() {
		content, reasoning = w.GetPassthroughContent()
	}
	return content, reasoning, toolCalls
}

func (w *LLMDeltaCollector) assembledToolCallsLocked() []relay_model.Tool {
	toolCalls := make([]relay_model.Tool, 0, len(w.toolCalls))
	if len(w.toolCalls) > 0 {
		keys := make([]int, 0, len(w.toolCalls))
		for idx := range w.toolCalls {
			keys = append(keys, idx)
		}
		sort.Ints(keys)
		for _, idx := range keys {
			toolCalls = append(toolCalls, *w.toolCalls[idx])
		}
	}
	return toolCalls
}

func (w *LLMDeltaCollector) GetContentDeltas() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.passthroughMode || len(w.contentDeltas) == 0 {
		return nil
	}
	out := make([]string, len(w.contentDeltas))
	copy(out, w.contentDeltas)
	return out
}

// GetPassthroughContent returns the content tracked during passthrough mode.
// Returns empty when not in passthrough mode.
func (w *LLMDeltaCollector) GetPassthroughContent() (string, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.passthroughMode {
		return "", ""
	}
	content := w.passthroughContent.String()
	reasoning := w.passthroughReasoningContent.String()
	return content, reasoning
}

// GetPassthroughContentDeltas returns the content deltas tracked during passthrough mode.
// Returns nil when not in passthrough mode.
func (w *LLMDeltaCollector) IsUpstreamComplete() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.upstreamSawDone || strings.TrimSpace(w.upstreamLastFinishReason) != ""
}

func (w *LLMDeltaCollector) HasUpstreamEvents() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.upstreamSeq > 0
}

func (w *LLMDeltaCollector) GetUpstreamFinishReason() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.TrimSpace(w.upstreamLastFinishReason)
}

func (w *LLMDeltaCollector) GetPassthroughContentDeltas() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.passthroughMode || len(w.passthroughContentDeltas) == 0 {
		return nil
	}
	out := make([]string, len(w.passthroughContentDeltas))
	copy(out, w.passthroughContentDeltas)
	return out
}

type streamControlSanitizer struct {
	pending strings.Builder
}

func newStreamControlSanitizer() *streamControlSanitizer {
	return &streamControlSanitizer{}
}

func (s *streamControlSanitizer) Add(chunk string) string {
	if chunk == "" {
		return ""
	}
	s.pending.WriteString(chunk)
	return s.drain(false)
}

func (s *streamControlSanitizer) Flush() string {
	return s.drain(true)
}

func (s *streamControlSanitizer) drain(force bool) string {
	const startTag = "<decision>"
	const endTag = "</decision>"
	const decisionToken = "decision>"

	buffer := s.pending.String()
	if buffer == "" {
		return ""
	}

	var out strings.Builder
	for {
		startIdx := strings.Index(buffer, startTag)
		shortIdx := strings.Index(buffer, decisionToken)
		if startIdx == -1 && shortIdx != -1 {
			startIdx = shortIdx - 1
			if startIdx < 0 {
				startIdx = shortIdx
			}
		}
		if startIdx == -1 {
			if force {
				out.WriteString(buffer)
				buffer = ""
			} else {
				keep := longestDecisionTagPrefixSuffix(buffer)
				if keep == 0 {
					out.WriteString(buffer)
					buffer = ""
				} else if len(buffer) > keep {
					out.WriteString(buffer[:len(buffer)-keep])
					buffer = buffer[len(buffer)-keep:]
				}
			}
			break
		}

		if startIdx > 0 {
			out.WriteString(buffer[:startIdx])
		}
		buffer = buffer[startIdx:]
		endIdx := strings.Index(buffer, endTag)
		if endIdx == -1 {
			if force {
				buffer = ""
			}
			break
		}
		buffer = buffer[endIdx+len(endTag):]
	}

	s.pending.Reset()
	if buffer != "" {
		s.pending.WriteString(buffer)
	}
	return out.String()
}

func longestDecisionTagPrefixSuffix(buffer string) int {
	const startTag = "<decision>"
	const endTag = "</decision>"
	maxKeep := 0
	for _, tag := range []string{startTag, endTag} {
		limit := len(tag) - 1
		if limit > len(buffer) {
			limit = len(buffer)
		}
		for keep := 1; keep <= limit; keep++ {
			if strings.HasSuffix(buffer, tag[:keep]) && keep > maxKeep {
				maxKeep = keep
			}
		}
	}
	return maxKeep
}

type toolLogDeltaBuffer struct {
	Content   strings.Builder
	LastFlush time.Time
}

func getToolLogDeltaBuffers(c *gin.Context) map[string]*toolLogDeltaBuffer {
	if c == nil {
		return map[string]*toolLogDeltaBuffer{}
	}
	if value, ok := c.Get("tool_log_delta_buffers"); ok {
		if buffers, ok := value.(map[string]*toolLogDeltaBuffer); ok {
			return buffers
		}
	}
	buffers := make(map[string]*toolLogDeltaBuffer)
	c.Set("tool_log_delta_buffers", buffers)
	return buffers
}

func flushToolLogDeltaBuffer(c *gin.Context, requestId, key, toolCallId, functionName, streamType string, force bool) {
	if c == nil {
		return
	}
	buffers := getToolLogDeltaBuffers(c)
	buf, ok := buffers[key]
	if !ok || buf == nil || buf.Content.Len() == 0 {
		return
	}
	if !force {
		if buf.Content.Len() < compactToolLogDeltaFlushChars && time.Since(buf.LastFlush) < compactToolLogDeltaFlushWindow {
			return
		}
	}
	content := buf.Content.String()
	buf.Content.Reset()
	buf.LastFlush = time.Now()

	step := ProcessStep{
		StepCode:  "tool_log_delta",
		Name:      "工具输出",
		Status:    "streaming",
		Message:   "",
		Data:      map[string]interface{}{"content": content, "type": streamType, "tool_call_id": toolCallId, "function_name": functionName},
		Timestamp: time.Now().Unix(),
	}
	if err := sendProcessStep(c, requestId, step); err != nil {
		logger.Warnf(c, "Failed to send compact tool_log_delta step: %v", err)
	}
}

func queueToolLogDelta(c *gin.Context, requestId string, content string, toolCallId string, functionName string, streamType string) {
	if content == "" {
		return
	}
	if !config.IsSSECompactMode() {
		step := ProcessStep{
			StepCode:  "tool_log_delta",
			Name:      "工具输出",
			Status:    "streaming",
			Message:   "",
			Data:      map[string]interface{}{"content": content, "type": streamType, "tool_call_id": toolCallId, "function_name": functionName},
			Timestamp: time.Now().Unix(),
		}
		if err := sendProcessStep(c, requestId, step); err != nil {
			logger.Warnf(c, "Failed to send tool_log_delta step: %v", err)
		}
		return
	}

	key := fmt.Sprintf("%s|%s", toolCallId, streamType)
	buffers := getToolLogDeltaBuffers(c)
	buf, ok := buffers[key]
	if !ok || buf == nil {
		buf = &toolLogDeltaBuffer{LastFlush: time.Now()}
		buffers[key] = buf
	}
	buf.Content.WriteString(content)
	flushToolLogDeltaBuffer(c, requestId, key, toolCallId, functionName, streamType, false)
}

func compactToolResultPreview(result string) (string, bool) {
	result = extractHTTPBodyFromToolOutput(result)
	if !config.IsSSECompactMode() {
		return result, false
	}
	trimmed := strings.TrimSpace(result)
	if runeLen(trimmed) <= compactToolResultMaxChars {
		return trimmed, false
	}
	return truncateRunes(trimmed, compactToolResultMaxChars) + "\n...(truncated)", true
}

// Flush implements Flusher interface
func (w *LLMDeltaCollector) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flushPendingDeltas(true)
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Header implements ResponseWriter interface
func (w *LLMDeltaCollector) Header() http.Header {
	return w.ResponseWriter.Header()
}

// WriteHeader implements ResponseWriter interface
func (w *LLMDeltaCollector) WriteHeader(statusCode int) {
	w.ResponseWriter.WriteHeader(statusCode)
}

type GinResponseRecorder struct {
	gin.ResponseWriter
	Body           *bytes.Buffer
	responseStatus int
	HeaderMap      http.Header
}

func (w *GinResponseRecorder) Write(b []byte) (int, error) {
	w.Body.Write(b)
	return len(b), nil
}

func (w *GinResponseRecorder) WriteString(s string) (int, error) {
	w.Body.WriteString(s)
	return len(s), nil
}

func (w *GinResponseRecorder) WriteHeader(statusCode int) {
	w.responseStatus = statusCode
}

func (w *GinResponseRecorder) Header() http.Header {
	if w.HeaderMap == nil {
		w.HeaderMap = make(http.Header)
	}
	return w.HeaderMap
}

func (w *GinResponseRecorder) Status() int {
	return w.responseStatus
}

func (w *GinResponseRecorder) Flush() {
	// Prevent early flush to underlying writer
}

// cleanupMessageFileContents 清理消息中的文件内容，替换为轻量级引用
// 文件已上传到沙盒，下游渠道可直接访问，无需通过消息传递大文件内容
func cleanupMessageFileContents(messages []relay_model.Message, uploadedFiles []*model.UploadFile) []relay_model.Message {
	if len(uploadedFiles) == 0 {
		return messages
	}

	// 构建已上传文件ID的映射，用于快速查找
	uploadedFileMap := make(map[int64]string) // fileID -> filename
	for _, f := range uploadedFiles {
		uploadedFileMap[f.ID] = f.FileName
	}

	cleanedMessages := make([]relay_model.Message, len(messages))
	for i, msg := range messages {
		cleanedMessages[i] = msg

		// 处理数组类型的 Content（包含文件对象）
		if contentList, ok := msg.Content.([]any); ok {
			var newContentList []any
			for _, item := range contentList {
				itemMap, ok := item.(map[string]any)
				if !ok {
					newContentList = append(newContentList, item)
					continue
				}

				itemType, _ := itemMap["type"].(string)

				// 检查是否是文件类型
				if itemType == "file" {
					// 获取文件名
					filename := ""
					if fn, ok := itemMap["filename"].(string); ok && fn != "" {
						filename = fn
					}

					// 将文件内容替换为轻量级引用文本
					newContentList = append(newContentList, map[string]any{
						"type": "text",
						"text": fmt.Sprintf("[文件已上传: %s，已保存到沙盒当前目录，可直接使用文件名引用]", filename),
					})
				} else {
					// 保留其他类型（text, image_url 等）
					newContentList = append(newContentList, item)
				}
			}
			cleanedMessages[i].Content = newContentList
		}
	}

	return cleanedMessages
}

func splitCommandSegments(code string) []string {
	replacer := strings.NewReplacer(
		"&&", "\n",
		"||", "\n",
		";", "\n",
		"|", "\n",
	)
	normalized := replacer.Replace(code)
	parts := strings.Split(normalized, "\n")

	segments := make([]string, 0, len(parts))
	for _, part := range parts {
		seg := strings.TrimSpace(part)
		if seg != "" {
			segments = append(segments, seg)
		}
	}
	return segments
}

func extractScriptPathTokens(code string) []string {
	segments := splitCommandSegments(code)
	tokens := make([]string, 0)

	for _, seg := range segments {
		fields := strings.Fields(seg)
		for _, field := range fields {
			value := strings.Trim(field, `"'`)
			if strings.Contains(value, "scripts/") {
				tokens = append(tokens, value)
			}
		}
	}
	return tokens
}

// normalizeScriptPath 标准化脚本路径
// 用于安全比较，防止路径遍历攻击
func normalizeScriptPath(path string) string {
	// 去除引号
	path = strings.Trim(path, `"'`)
	// 去除前后空格
	path = strings.TrimSpace(path)
	// 使用 filepath.Clean 清理路径（处理 ./ 和多余斜杠）
	path = filepath.Clean(path)
	// 统一为正斜杠
	path = strings.ReplaceAll(path, "\\", "/")
	return path
}

// isPathSuspicious 检查路径是否可疑
// 返回 true 表示路径可能有安全风险
func isPathSuspicious(path string) bool {
	// 检查路径遍历攻击
	if strings.Contains(path, "..") {
		return true
	}
	// 检查绝对路径（可能访问系统敏感文件）
	if strings.HasPrefix(path, "/") {
		return true
	}
	// 检查 Windows 绝对路径
	if len(path) >= 2 && path[1] == ':' {
		return true
	}
	return false
}

func matchesScriptPattern(token string, pattern string) bool {
	// Exact match.
	if token == pattern {
		return true
	}
	// Directory prefix pattern (e.g. scripts/).
	if strings.HasSuffix(pattern, "/") && strings.HasPrefix(token, strings.TrimSuffix(pattern, "/")+"/") {
		return true
	}
	// Legacy prefix allow (e.g. pattern "scripts" allows "scripts/a.py").
	if strings.HasPrefix(token, strings.TrimSuffix(pattern, "/")+"/") {
		return true
	}
	// Standard glob matching.
	if strings.ContainsAny(pattern, "*?[") {
		if ok, err := path.Match(pattern, token); err == nil && ok {
			return true
		}
	}
	// Recursive glob support: ** => match any nested path.
	if strings.Contains(pattern, "**") {
		regexPattern := regexp.QuoteMeta(pattern)
		regexPattern = strings.ReplaceAll(regexPattern, `\*\*`, ".*")
		regexPattern = strings.ReplaceAll(regexPattern, `\*`, `[^/]*`)
		regexPattern = strings.ReplaceAll(regexPattern, `\?`, `[^/]`)
		re, err := regexp.Compile("^" + regexPattern + "$")
		if err == nil && re.MatchString(token) {
			return true
		}
	}
	return false
}

// isScriptRestrictedCodeAllowed 检查代码中的脚本调用是否在允许列表中
// 增强版：使用精确匹配而非 Contains，防止路径绕过
func isScriptRestrictedCodeAllowed(code string, allowedScriptPatterns []string) bool {
	if len(allowedScriptPatterns) == 0 {
		return true
	}

	scriptTokens := extractScriptPathTokens(code)
	if len(scriptTokens) == 0 {
		return false
	}

	// 预处理允许列表：标准化所有模式
	normalizedPatterns := make([]string, len(allowedScriptPatterns))
	for i, pattern := range allowedScriptPatterns {
		normalizedPatterns[i] = normalizeScriptPath(pattern)
	}

	for _, token := range scriptTokens {
		// 标准化 token
		normalizedToken := normalizeScriptPath(token)

		// 检查可疑路径
		if isPathSuspicious(normalizedToken) {
			logger.Warnf(context.Background(), "【工具执行】可疑脚本路径被拒绝: %s", token)
			return false
		}

		// 模式匹配检查：支持精确路径、目录前缀以及通配符（* / ? / **）
		matched := false
		for _, pattern := range normalizedPatterns {
			if pattern == "" || isPathSuspicious(pattern) {
				continue
			}
			if matchesScriptPattern(normalizedToken, pattern) {
				matched = true
				break
			}
		}

		if !matched {
			logger.Warnf(context.Background(), "【工具执行】脚本不在允许列表中: token=%s, allowed=%v", token, allowedScriptPatterns)
			return false
		}
	}
	return true
}

func truncateToolOutputForLLM(value string, max int) string {
	if max <= 0 || runeLen(value) <= max {
		return value
	}
	return truncateRunes(value, max) + "\n...(truncated)"
}

// truncateToolOutputForLLMHeadTail keeps the beginning and the tail of long outputs.
// This helps LLMs preserve context from both ends (e.g. file headers + trailing syntax errors).
func truncateToolOutputForLLMHeadTail(value string, max int) string {
	if max <= 0 || runeLen(value) <= max {
		return value
	}
	if max < 512 {
		return truncateToolOutputForLLM(value, max)
	}

	tailBudget := max / 4
	if tailBudget > 2000 {
		tailBudget = 2000
	}
	if tailBudget < 256 {
		tailBudget = 256
	}
	if tailBudget >= max {
		tailBudget = max / 2
	}

	headBudget := max - tailBudget
	runes := []rune(value)
	headPart := string(runes[:headBudget])
	tailPart := string(runes[len(runes)-tailBudget:])
	omittedChars := len(runes) - headBudget - tailBudget

	return fmt.Sprintf("%s\n...(truncated %d chars)...\n%s", headPart, omittedChars, tailPart)
}

func toolOutputLimitForLLM(functionName string) (max int, keepTail bool) {
	switch strings.TrimSpace(functionName) {
	case "read_file":
		// nextgoclaw read_file caps around 50k at tool layer; we keep lower here
		// because relay currently has no equivalent post-loop context pruning.
		return 32000, true
	case "run_shell":
		return 24000, true
	case "list_files":
		return 12000, true
	case "code-interpreter":
		return 16000, true
	case "web_fetch":
		return 20000, true
	default:
		return toolOutputDefaultMaxCharsForLLM, false
	}
}

func softTrimContextMessage(content string, maxChars int, headChars int, tailChars int) (string, bool) {
	runes := []rune(content)
	if len(runes) <= maxChars || maxChars <= 0 {
		return content, false
	}
	if headChars <= 0 || tailChars <= 0 || headChars+tailChars >= maxChars {
		headChars = maxChars / 2
		tailChars = maxChars - headChars
	}
	if headChars+tailChars >= len(runes) {
		return content, false
	}
	omitted := len(runes) - headChars - tailChars
	head := string(runes[:headChars])
	tail := string(runes[len(runes)-tailChars:])
	return fmt.Sprintf("%s\n...[context-pruned %d chars]...\n%s", head, omitted, tail), true
}

func runeLen(value string) int {
	return len([]rune(value))
}

func pruneHistoricalToolMessagesForContext(messages []relay_model.Message, protectedStart int) (softTrimmed int, hardCleared int) {
	if len(messages) == 0 {
		return 0, 0
	}
	if protectedStart < 0 {
		protectedStart = 0
	}
	if protectedStart >= len(messages) {
		return 0, 0
	}

	toolIndexes := make([]int, 0)
	for i := protectedStart; i < len(messages); i++ {
		if messages[i].Role == "tool" {
			toolIndexes = append(toolIndexes, i)
		}
	}
	if len(toolIndexes) == 0 {
		return 0, 0
	}

	if len(toolIndexes) >= contextPruneHardClearTriggerCount {
		hardClearCount := len(toolIndexes) - contextPruneHardClearKeepRecentToolMsgs
		if hardClearCount > 0 {
			for _, idx := range toolIndexes[:hardClearCount] {
				content, ok := messages[idx].Content.(string)
				if !ok || strings.TrimSpace(content) == "" || strings.TrimSpace(content) == contextPruneHardClearPlaceholder {
					continue
				}
				messages[idx].Content = contextPruneHardClearPlaceholder
				hardCleared++
			}
		}
	}

	if len(toolIndexes) < contextPruneToolTriggerCount {
		return 0, hardCleared
	}

	compressCount := len(toolIndexes) - contextPruneKeepRecentToolMsgs
	if compressCount <= 0 {
		return 0, hardCleared
	}

	changed := 0
	for _, idx := range toolIndexes[:compressCount] {
		content, ok := messages[idx].Content.(string)
		if !ok || content == contextPruneHardClearPlaceholder || strings.Contains(content, "[context-pruned") {
			continue
		}
		trimmed := strings.TrimSpace(content)
		if trimmed == "" {
			continue
		}
		compressed, didCompress := softTrimContextMessage(trimmed, contextPruneToolMaxChars, contextPruneToolHeadChars, contextPruneToolTailChars)
		if !didCompress {
			continue
		}
		messages[idx].Content = compressed
		changed++
	}
	return changed, hardCleared
}

func sanitizeToolOutputForLLM(functionName string, output string) string {
	if output == "" {
		return output
	}
	output = extractHTTPBodyFromToolOutput(output)
	maxChars, keepTail := toolOutputLimitForLLM(functionName)
	if functionName != "code-interpreter" {
		if keepTail {
			return truncateToolOutputForLLMHeadTail(output, maxChars)
		}
		return truncateToolOutputForLLM(output, maxChars)
	}

	stderrMarker := "\n\nSTDERR:\n"
	idx := strings.Index(output, stderrMarker)
	if idx < 0 {
		stderrMarker = "STDERR:\n"
		idx = strings.Index(output, stderrMarker)
	}
	if idx < 0 {
		if keepTail {
			return truncateToolOutputForLLMHeadTail(output, maxChars)
		}
		return truncateToolOutputForLLM(output, maxChars)
	}

	stdoutPart := strings.TrimSpace(output[:idx])
	stderrPart := strings.TrimSpace(output[idx+len(stderrMarker):])

	if stdoutPart == "" {
		if stderrPart == "" {
			return ""
		}
		return buildToolExecutionFailureLLMOutput(functionName, output, nil)
	}

	if stderrPart == "" {
		if keepTail {
			return truncateToolOutputForLLMHeadTail(stdoutPart, maxChars)
		}
		return truncateToolOutputForLLM(stdoutPart, maxChars)
	}

	return buildToolExecutionFailureLLMOutput(functionName, output, nil)
}

func buildToolExecutionFailureLLMOutput(functionName string, toolOutput string, err error) string {
	combined := strings.TrimSpace(toolOutput)
	if err != nil {
		if combined != "" {
			combined += "\n\n"
		}
		combined += strings.TrimSpace(err.Error())
	}
	combined = strings.TrimSpace(extractHTTPBodyFromToolOutput(combined))
	if combined == "" {
		combined = "unknown tool execution failure"
	}

	category, repairHint := classifyToolExecutionFailure(functionName, combined)
	payload := map[string]interface{}{
		"__tool_result__":     "TOOL_EXECUTION_FAILED",
		"__tool_name__":       functionName,
		"__error_category__":  category,
		"__error__":           summarizeToolFailureHeadline(combined),
		"__error_preview__":   truncateToolOutputForLLMHeadTail(combined, 1200),
		"__repair_hint__":     repairHint,
		"__repair_priority__": "high",
	}
	if encoded, marshalErr := json.Marshal(payload); marshalErr == nil {
		return string(encoded)
	}
	return fmt.Sprintf("TOOL_EXECUTION_FAILED tool=%s category=%s error=%s", functionName, category, summarizeToolFailureHeadline(combined))
}

func classifyToolExecutionFailure(functionName string, combined string) (category string, repairHint string) {
	lower := strings.ToLower(combined)
	toolName := strings.TrimSpace(functionName)
	switch toolName {
	case "code-interpreter":
		switch {
		case containsAnySubstring(lower, "syntaxerror", "indentationerror", "unexpected indent", "unexpected token", "unexpected identifier", "unexpected end of input", "parseerror", "unterminated string", "eol while scanning string literal", "cannot use import statement outside a module"):
			return "code_syntax_error", "先修正语法错误，再用最小可运行片段重试，不要同时改业务逻辑。"
		case containsAnySubstring(lower, "modulenotfounderror", "importerror", "cannot find module", "no module named", "python is not installed", "node is not installed"):
			return "code_dependency_error", "先补齐缺失依赖或修正 import，再重试当前脚本。"
		case containsAnySubstring(lower, "traceback", "exception", "stack trace"):
			return "code_runtime_exception", "先定位 traceback 指向的失败行，再只修当前行附近的最小改动。"
		case containsAnySubstring(lower, "process exited with code", "exit code"):
			return "code_execution_failed", "先根据退出码和 stderr 定位失败原因，再用最小改动重试。"
		default:
			return "code_execution_failed", "先检查 stderr 和退出码，再用最小可运行脚本重试。"
		}
	case "run_shell":
		switch {
		case containsAnySubstring(lower, "temporarily unavailable", "暂时不可用", "status 502", "status 503", "sandbox request failed", "sandbox service"):
			return "shell_service_unavailable", "先确认 sandbox 服务可用，再重试相同命令。"
		case containsAnySubstring(lower, "permission denied", "operation not permitted"):
			return "shell_permission_denied", "先检查可执行权限和目录权限，再重试。"
		case containsAnySubstring(lower, "command not found", "not found", "is not recognized as an internal or external command", "executable file not found"):
			return "shell_command_not_found", "先确认命令是否存在、PATH 是否正确，或改成仓库内脚本/绝对路径后重试。"
		case containsAnySubstring(lower, "no such file or directory", "can't open file", "cannot open", "file not found"):
			return "shell_missing_file", "先确认工作目录和文件路径，再重试。"
		case containsAnySubstring(lower, "traceback", "syntaxerror", "indentationerror", "exception"):
			return "shell_runtime_exception", "先修正脚本本身的错误，再重试。"
		case containsAnySubstring(lower, "process exited with code", "exit code"):
			return "shell_execution_failed", "先根据退出码和 stderr 定位失败原因，再用最小改动重试。"
		default:
			return "shell_execution_failed", "先检查 stderr 和退出码，再用最小可运行命令重试。"
		}
	case "write_file", "prepare_input_file":
		switch {
		case containsAnySubstring(lower, "invalid sandbox path", "invalid path", "path traversal", "outside workspace", "absolute path"):
			return "write_path_error", "使用工作区内的相对路径，避免绝对路径和 .. 目录穿越。"
		case containsAnySubstring(lower, "create_if_missing=false", "not exist", "no such file", "does not exist", "status 404"):
			return "missing_target_file", "先创建父目录或改用 create_if_missing=true，再重试写入。"
		case containsAnySubstring(lower, "permission denied", "operation not permitted"):
			return "permission_denied", "把文件写到允许的工作区路径，避免只读目录。"
		default:
			return "write_file_error", "先核对目标路径和写入内容，再用最小修改重试。"
		}
	case "edit":
		switch {
		case strings.Contains(lower, "old_string not found"):
			return "edit_anchor_missing", "先重新读取当前文件内容，确认锚点存在后再编辑。"
		case strings.Contains(lower, "found") && strings.Contains(lower, "times") && strings.Contains(lower, "replace_all=true"):
			return "edit_anchor_ambiguous", "把 old_string 写得更具体，或者在确实需要全量替换时设置 replace_all=true。"
		case containsAnySubstring(lower, "invalid sandbox path", "invalid path", "path traversal", "outside workspace", "absolute path"):
			return "edit_path_error", "使用工作区内的相对路径，避免绝对路径和 .. 目录穿越。"
		case containsAnySubstring(lower, "permission denied", "operation not permitted"):
			return "permission_denied", "把文件放在允许编辑的工作区路径中，再重试。"
		default:
			return "edit_error", "先重新读取文件并确认锚点，再用最小修改重试。"
		}
	default:
		switch {
		case containsAnySubstring(lower, "permission denied", "operation not permitted"):
			return "permission_denied", "检查目标路径是否可写，或者改用允许的工作区目录。"
		case containsAnySubstring(lower, "not found", "no such file", "does not exist"):
			return "missing_resource", "先从工作区根目录按技能给出的原始相对路径重试，不要先加 inputs/ 或 output/ 前缀。"
		default:
			return "tool_execution_error", "先定位失败原因，再用最小修改重试。"
		}
	}
}

func buildToolFailureSignature(functionName string, argsString string, category string) string {
	toolName := strings.TrimSpace(functionName)
	if toolName == "" {
		return ""
	}
	normalizedCategory := strings.TrimSpace(category)
	if normalizedCategory == "" {
		normalizedCategory = "unknown"
	}
	normalizedArgs := normalizeToolFailureArgsString(toolName, argsString)
	sum := sha256.Sum256([]byte(toolName + "\n" + normalizedArgs + "\n" + normalizedCategory))
	return fmt.Sprintf("%x", sum[:8])
}

func normalizeToolFailureArgsString(functionName string, argsString string) string {
	trimmed := strings.TrimSpace(argsString)
	if trimmed == "" {
		return ""
	}

	var args map[string]interface{}
	if err := json.Unmarshal([]byte(trimmed), &args); err != nil {
		return trimmed
	}

	switch strings.TrimSpace(functionName) {
	case "run_shell":
		if command, ok := args["command"].(string); ok {
			args["command"] = strings.TrimSpace(command)
		}
		if cwd, ok := args["cwd"].(string); ok {
			if normalized := normalizeToolRelativePath(cwd); normalized != "" {
				args["cwd"] = normalized
			}
		}
	case "write_file", "prepare_input_file", "read_file", "edit", "list_files":
		if pathValue, ok := args["path"].(string); ok {
			if normalized := normalizeToolRelativePath(pathValue); normalized != "" {
				args["path"] = normalized
			}
		}
		if cwd, ok := args["cwd"].(string); ok {
			if normalized := normalizeToolRelativePath(cwd); normalized != "" {
				args["cwd"] = normalized
			}
		}
	}

	encoded, err := json.Marshal(args)
	if err != nil {
		return trimmed
	}
	return string(encoded)
}

func buildRepeatedToolFailureHint(functionName string, category string, count int) string {
	if count < 2 {
		return ""
	}
	toolName := strings.TrimSpace(functionName)
	toolCategory := strings.TrimSpace(category)
	if toolCategory == "" {
		toolCategory = "tool_execution_failed"
	}
	switch toolName {
	case "run_shell":
		return fmt.Sprintf("System Note: run_shell 连续 %d 次触发相同的 %s 失败，请停止重复执行同一条命令；先检查文件路径、工作目录和依赖，再改动后重试。", count, toolCategory)
	case "write_file", "prepare_input_file":
		return fmt.Sprintf("System Note: %s 连续 %d 次触发相同的 %s 失败，请停止重复提交同一路径和同一份内容；先修正工作区路径、拆分内容或改用 helper 文件后再重试。", toolName, count, toolCategory)
	case "edit":
		return fmt.Sprintf("System Note: edit 连续 %d 次触发相同的 %s 失败，请先重新读取当前文件、确认锚点，再只改最小片段后重试。", count, toolCategory)
	case "code-interpreter":
		return fmt.Sprintf("System Note: code-interpreter 连续 %d 次触发相同的 %s 失败，请先修正语法或依赖，再用最小可运行片段重试。", count, toolCategory)
	default:
		return fmt.Sprintf("System Note: %s 连续 %d 次触发相同的 %s 失败，请停止重复提交同一参数；先检查路径、锚点和依赖，再换策略重试。", toolName, count, toolCategory)
	}
}

func recordRepeatedSandboxToolFailure(
	toolFailureCount map[string]int,
	toolFailureCategoryCount map[string]int,
	repeatedHint *string,
	functionName, argsString, output string,
	err error,
) (string, int) {
	if toolFailureCount == nil || !isSandboxRuntimeToolName(functionName) {
		return "", 0
	}

	combined := strings.TrimSpace(output)
	if err != nil {
		if combined != "" {
			combined += "\n\n"
		}
		combined += strings.TrimSpace(err.Error())
	}
	combined = strings.TrimSpace(extractHTTPBodyFromToolOutput(combined))
	if combined == "" {
		return "", 0
	}

	category, _ := classifyToolExecutionFailure(functionName, combined)
	failureSignature := buildToolFailureSignature(functionName, argsString, category)
	if failureSignature == "" {
		return "", 0
	}

	toolFailureCount[failureSignature]++
	if toolFailureCount[failureSignature] == 2 && repeatedHint != nil && strings.TrimSpace(*repeatedHint) == "" {
		if hint := buildRepeatedToolFailureHint(functionName, category, toolFailureCount[failureSignature]); hint != "" {
			*repeatedHint = hint
		}
	}

	categoryCount := 0
	if toolFailureCategoryCount != nil {
		categoryPrefix := strings.TrimSpace(functionName) + "\n"
		categoryKey := categoryPrefix + strings.TrimSpace(category)
		for key := range toolFailureCategoryCount {
			if strings.HasPrefix(key, categoryPrefix) && key != categoryKey {
				delete(toolFailureCategoryCount, key)
			}
		}
		toolFailureCategoryCount[categoryKey]++
		categoryCount = toolFailureCategoryCount[categoryKey]
	}
	return category, categoryCount
}

func resetSandboxToolFailureCategoryCount(toolFailureCategoryCount map[string]int, functionName string) {
	if toolFailureCategoryCount == nil {
		return
	}
	prefix := strings.TrimSpace(functionName) + "\n"
	for key := range toolFailureCategoryCount {
		if strings.HasPrefix(key, prefix) {
			delete(toolFailureCategoryCount, key)
		}
	}
}

func summarizeToolFailureHeadline(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(trimmed, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			return truncateToolOutputForLLM(line, 240)
		}
	}
	return truncateToolOutputForLLM(trimmed, 240)
}

func containsAnySubstring(value string, needles ...string) bool {
	for _, needle := range needles {
		if needle == "" {
			continue
		}
		if strings.Contains(value, needle) {
			return true
		}
	}
	return false
}

// extractHTTPBodyFromToolOutput strips verbose HTTP envelope fields
// (status_code / headers / body) and keeps only body payload when present.
func extractHTTPBodyFromToolOutput(output string) string {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return output
	}

	var envelope map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &envelope); err != nil {
		return output
	}

	rawBody, hasBody := envelope["body"]
	if !hasBody {
		return output
	}

	var bodyText string
	if err := json.Unmarshal(rawBody, &bodyText); err == nil {
		return strings.TrimSpace(bodyText)
	}

	// body may itself be a JSON object/array instead of JSON-encoded string.
	return strings.TrimSpace(string(rawBody))
}

func summarizeRawArgsForLLM(raw string, max int) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || max <= 0 {
		return ""
	}
	if len(raw) > max {
		raw = raw[:max]
	}
	return raw
}

func fingerprintRawArgs(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("%x", sum[:8])
}

func cloneToolFileVersions(src map[string]int) map[string]int {
	if len(src) == 0 {
		return map[string]int{}
	}
	dst := make(map[string]int, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func normalizeToolRelativePath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	normalized := filepath.ToSlash(filepath.Clean(raw))
	normalized = strings.TrimPrefix(normalized, "./")
	if normalized == "" || normalized == "." || strings.HasPrefix(normalized, "..") || strings.HasPrefix(normalized, "/") {
		return ""
	}
	return normalized
}

func normalizeShellCommandTokens(command string) []string {
	if strings.TrimSpace(command) == "" {
		return nil
	}
	fields := strings.FieldsFunc(command, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', ';', '&', '|', '>', '<':
			return true
		default:
			return false
		}
	})

	tokens := make([]string, 0, len(fields))
	for _, field := range fields {
		token := strings.TrimSpace(field)
		token = strings.Trim(token, `"'`)
		token = strings.Trim(token, "()[]{}")
		token = strings.TrimPrefix(token, "./")
		token = strings.TrimPrefix(token, ".\\")
		token = filepath.ToSlash(filepath.Clean(token))
		if token == "" || token == "." {
			continue
		}
		tokens = append(tokens, token)
	}
	return tokens
}

func buildRunShellFileFingerprint(command string, fileVersions map[string]int) string {
	if strings.TrimSpace(command) == "" || len(fileVersions) == 0 {
		return ""
	}

	tokens := normalizeShellCommandTokens(command)
	if len(tokens) == 0 {
		return ""
	}

	type matchedFile struct {
		path    string
		version int
	}

	var matches []matchedFile
	for trackedPath, version := range fileVersions {
		base := path.Base(trackedPath)
		for _, token := range tokens {
			if token == trackedPath || token == base {
				matches = append(matches, matchedFile{path: trackedPath, version: version})
				break
			}
		}
	}

	if len(matches) == 0 {
		return ""
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].path == matches[j].path {
			return matches[i].version < matches[j].version
		}
		return matches[i].path < matches[j].path
	})

	parts := make([]string, 0, len(matches))
	for _, match := range matches {
		parts = append(parts, fmt.Sprintf("%s#%d", match.path, match.version))
	}
	return "files:" + strings.Join(parts, ",")
}

func buildToolDedupKey(skillName, functionName, argsString string, args map[string]interface{}, fileVersions map[string]int) string {
	baseKey := fmt.Sprintf("%s:%s:%s", skillName, functionName, argsString)
	if functionName != "run_shell" {
		return baseKey
	}
	command, _ := args["command"].(string)
	fingerprint := buildRunShellFileFingerprint(command, fileVersions)
	if fingerprint == "" {
		return baseKey
	}
	return baseKey + ":" + fingerprint
}

func recordSessionFileMutation(fileVersions map[string]int, functionName string, args map[string]interface{}) {
	if fileVersions == nil {
		return
	}
	if functionName != "write_file" && functionName != "prepare_input_file" && functionName != "edit" {
		return
	}
	pathValue, ok := args["path"].(string)
	if !ok {
		return
	}
	normalized := normalizeToolRelativePath(pathValue)
	if normalized == "" {
		return
	}
	aliases := []string{normalized}
	if cwdValue, ok := args["cwd"].(string); ok {
		cwd := normalizeToolRelativePath(cwdValue)
		if cwd != "" {
			if joined := normalizeToolRelativePath(path.Join(cwd, normalized)); joined != "" {
				aliases = append(aliases, joined)
			}
		}
	}

	version := 0
	for _, alias := range aliases {
		if current := fileVersions[alias]; current > version {
			version = current
		}
	}
	version++
	for _, alias := range aliases {
		fileVersions[alias] = version
	}
}

func toolCallArgumentsToString(args any) string {
	if s, ok := args.(string); ok {
		return s
	}
	bytes, _ := json.Marshal(args)
	return string(bytes)
}

func filterDuplicateToolCallsByDedupKey(ctx context.Context, skillName string, toolCalls []relay_model.Tool, injectedTools map[string]struct{}, fileVersions map[string]int, enforceInjectedTools bool, duplicateLogSuffix string) []relay_model.Tool {
	if len(toolCalls) == 0 {
		return nil
	}

	previewFileVersions := cloneToolFileVersions(fileVersions)
	seenToolCalls := make(map[string]struct{}, len(toolCalls))
	filteredToolCalls := make([]relay_model.Tool, 0, len(toolCalls))

	for _, toolCall := range toolCalls {
		functionName := strings.TrimSpace(toolCall.Function.Name)
		if enforceInjectedTools {
			if _, exists := injectedTools[functionName]; !exists {
				logger.Warnf(ctx, "【技能运行】工具权限拦截: skill=%s, tool=%s, injected_tools_only", skillName, functionName)
				continue
			}
		}

		argsString := toolCallArgumentsToString(toolCall.Function.Arguments)
		argsMap := map[string]interface{}{}
		_ = json.Unmarshal([]byte(argsString), &argsMap)
		key := buildToolDedupKey(skillName, functionName, argsString, argsMap, previewFileVersions)

		if _, exists := seenToolCalls[key]; exists {
			if duplicateLogSuffix != "" {
				logger.Warnf(ctx, "Ignoring duplicate tool call %s: skill=%s tool=%s args_chars=%d", duplicateLogSuffix, skillName, functionName, len(argsString))
			} else {
				logger.Warnf(ctx, "Ignoring duplicate tool call: skill=%s tool=%s args_chars=%d", skillName, functionName, len(argsString))
			}
			continue
		}

		seenToolCalls[key] = struct{}{}
		filteredToolCalls = append(filteredToolCalls, toolCall)
		recordSessionFileMutation(previewFileVersions, functionName, argsMap)
	}

	return filteredToolCalls
}

func filterDuplicateToolCallsForTurn(ctx context.Context, skillName string, toolCalls []relay_model.Tool, injectedTools map[string]struct{}, fileVersions map[string]int) []relay_model.Tool {
	return filterDuplicateToolCallsByDedupKey(ctx, skillName, toolCalls, injectedTools, fileVersions, true, "")
}

func filterDuplicateToolCallsFromContent(ctx context.Context, skillName string, toolCalls []relay_model.Tool, fileVersions map[string]int) []relay_model.Tool {
	return filterDuplicateToolCallsByDedupKey(ctx, skillName, toolCalls, nil, fileVersions, false, "from content")
}

func buildToolArgParseFailureLLMOutput(functionName, rawArgs string, parseErr error) string {
	errMsg := "unknown parse error"
	if parseErr != nil {
		errMsg = parseErr.Error()
	}
	rawTrimmed := strings.TrimSpace(rawArgs)
	rawPreview := summarizeRawArgsForLLM(rawTrimmed, 160)
	payload := map[string]interface{}{
		"__tool_error__":             "TOOL_ARGUMENT_PARSE_ERROR",
		"__tool_name__":              functionName,
		"__error__":                  errMsg,
		"__raw_arguments_preview__":  rawPreview,
		"__raw_arguments_length__":   len(rawTrimmed),
		"__raw_arguments_sha256_8__": fingerprintRawArgs(rawTrimmed),
		"__repair_hint__":            "Retry with a valid JSON object. Do not resend the malformed payload. For write_file or prepare_input_file, split content into chunks no larger than 6000 characters: write the first chunk normally, then append later chunks with append=true. Do not replace this with one large heredoc because it is still transported inside a large JSON argument.",
	}
	if encoded, err := json.Marshal(payload); err == nil {
		return string(encoded)
	}
	return fmt.Sprintf("TOOL_ARGUMENT_PARSE_ERROR tool=%s error=%s", functionName, errMsg)
}

func buildToolArgTooLargeLLMOutput(functionName string, argsLength int, maxAllowed int, rawArgs string) string {
	rawTrimmed := strings.TrimSpace(rawArgs)
	rawPreview := summarizeRawArgsForLLM(rawTrimmed, 160)
	payload := map[string]interface{}{
		"__tool_error__":             "TOOL_ARGUMENT_TOO_LARGE",
		"__tool_name__":              functionName,
		"__error__":                  fmt.Sprintf("tool arguments too large: %d > %d chars", argsLength, maxAllowed),
		"__raw_arguments_preview__":  rawPreview,
		"__raw_arguments_length__":   argsLength,
		"__raw_arguments_sha256_8__": fingerprintRawArgs(rawTrimmed),
		"__max_allowed__":            maxAllowed,
		"__repair_hint__":            "Split the content across write_file or prepare_input_file calls no larger than 6000 characters each. Write the first chunk normally, then use append=true for every later chunk. Do not use one large heredoc because it is still transported inside a large JSON argument.",
	}
	if encoded, err := json.Marshal(payload); err == nil {
		return string(encoded)
	}
	return fmt.Sprintf("TOOL_ARGUMENT_TOO_LARGE tool=%s length=%d max=%d", functionName, argsLength, maxAllowed)
}

func buildConversationSandboxID(conversationID int64) string {
	if conversationID <= 0 {
		return ""
	}
	return fmt.Sprintf("conversation-%d", conversationID)
}

func buildSkillToolContext(baseCtx context.Context, messageStatus *MessageStatsInfo, conversationSandboxID string, toolSessionID string, agentEid int64, agentID int64, userID int64) context.Context {
	toolCtx := baseCtx
	toolCtx = context.WithValue(toolCtx, tools.ToolEIDKey, agentEid)
	toolCtx = context.WithValue(toolCtx, tools.ToolUserIDKey, userID)
	toolCtx = context.WithValue(toolCtx, tools.ToolAgentIDKey, agentID)
	if messageStatus != nil && messageStatus.MessageID > 0 {
		toolCtx = context.WithValue(toolCtx, tools.ToolMessageIDKey, messageStatus.MessageID)
	}
	if messageStatus != nil && messageStatus.RouterResult != nil && messageStatus.RouterResult.Skill != nil {
		if messageStatus.RouterResult.Skill.Path != "" {
			toolCtx = context.WithValue(toolCtx, tools.SkillRootPathKey, messageStatus.RouterResult.Skill.Path)
		}
		if len(messageStatus.RouterResult.Skill.Resources) > 0 {
			toolCtx = context.WithValue(toolCtx, tools.SkillResourcesKey, messageStatus.RouterResult.Skill.Resources)
		}
	}

	if strings.TrimSpace(conversationSandboxID) != "" {
		toolCtx = context.WithValue(toolCtx, tools.SandboxConversationIDKey, strings.TrimSpace(conversationSandboxID))
	}
	toolCtx = context.WithValue(toolCtx, tools.SandboxSessionIDKey, toolSessionID)
	toolCtx = context.WithValue(toolCtx, tools.SkillRunIDKey, toolSessionID)
	scopeCWD := "."
	scopeEnv := map[string]string{}
	if messageStatus != nil && messageStatus.SkillRunScope != nil {
		if strings.TrimSpace(messageStatus.SkillRunScope.CWD) != "" {
			scopeCWD = messageStatus.SkillRunScope.CWD
		}
		for k, v := range messageStatus.SkillRunScope.EnvVars {
			scopeEnv[k] = v
		}
		for k, v := range messageStatus.SkillRunScope.Secrets {
			scopeEnv[k] = v
		}
	}
	if strings.TrimSpace(conversationSandboxID) != "" {
		scopeEnv["CONVERSATION_SANDBOX_ID"] = strings.TrimSpace(conversationSandboxID)
	}
	scopeEnv["SKILL_RUN_ID"] = toolSessionID
	scopeEnv["SKILL_RUN_CWD"] = scopeCWD
	scopeEnv["SANDBOX_MODE"] = config.SandboxMode
	scopeEnv["SANDBOX_SCOPE"] = config.SandboxScope
	scopeEnv["SANDBOX_WORKSPACE_ACCESS"] = config.SandboxWorkspaceAccess
	toolCtx = context.WithValue(toolCtx, tools.SandboxCWDKey, scopeCWD)
	toolCtx = context.WithValue(toolCtx, tools.SandboxEnvVarsKey, scopeEnv)

	if messageStatus != nil && len(messageStatus.UploadedFiles) > 0 {
		logger.Infof(toolCtx, "【沙盒】注入已上传文件到 toolCtx: count=%d", len(messageStatus.UploadedFiles))
		toolCtx = context.WithValue(toolCtx, tools.UploadedFilesKey, messageStatus.UploadedFiles)
	}
	return toolCtx
}

func isRecoverableLargeWriteFileArgs(args map[string]interface{}) bool {
	if args == nil {
		return false
	}
	pathVal, ok := args["path"].(string)
	if !ok || strings.TrimSpace(pathVal) == "" {
		return false
	}
	if _, ok := args["content"].(string); !ok {
		return false
	}
	return true
}

func writeLikeContentLength(args map[string]interface{}) int {
	if args == nil {
		return 0
	}
	content, _ := args["content"].(string)
	return len(content)
}

func isWriteLikeTool(functionName string) bool {
	switch strings.TrimSpace(functionName) {
	case "write_file", "prepare_input_file":
		return true
	default:
		return false
	}
}

func shouldAutoRecoverLargeWriteLikeCall(functionName string, argsLength int, args map[string]interface{}) bool {
	if !isWriteLikeTool(functionName) {
		return false
	}
	if argsLength <= maxWriteFileArgsChars {
		return false
	}
	if argsLength > maxRecoverableWriteFileArgsChars {
		return false
	}
	if !isRecoverableLargeWriteFileArgs(args) {
		return false
	}
	if writeLikeContentLength(args) > maxRecoverableWriteFileContentChars {
		return false
	}
	return true
}

func buildOutputFilePathKey(file tools.OutputFile) string {
	name := strings.TrimSpace(file.FileName)
	name = strings.ReplaceAll(name, "\\", "/")
	if name == "" {
		return ""
	}
	cleaned := path.Clean(name)
	if cleaned == "." || cleaned == "/" {
		return ""
	}
	return cleaned
}

func buildOutputFileFingerprint(file tools.OutputFile) string {
	pathKey := buildOutputFilePathKey(file)
	if pathKey == "" {
		return ""
	}
	content := strings.TrimSpace(file.Content)
	rawContent, err := base64.StdEncoding.DecodeString(content)
	if err != nil {
		rawContent = []byte(file.Content)
	}
	sum := sha256.Sum256(rawContent)
	return fmt.Sprintf("%s|%d|%x", pathKey, len(rawContent), sum[:])
}

func filterNewSandboxOutputFilesByFingerprint(seen map[string]string, outputFiles []tools.OutputFile) ([]tools.OutputFile, []string) {
	if len(outputFiles) == 0 {
		return nil, nil
	}
	if seen == nil {
		seen = map[string]string{}
	}

	dedupedOutputFiles := make([]tools.OutputFile, 0, len(outputFiles))
	skippedNames := make([]string, 0)
	for _, outputFile := range outputFiles {
		pathKey := buildOutputFilePathKey(outputFile)
		if pathKey == "" {
			skippedNames = append(skippedNames, outputFile.FileName)
			continue
		}
		fingerprint := buildOutputFileFingerprint(outputFile)
		if fingerprint == "" {
			skippedNames = append(skippedNames, outputFile.FileName)
			continue
		}
		if prevFingerprint, exists := seen[pathKey]; exists && prevFingerprint == fingerprint {
			skippedNames = append(skippedNames, outputFile.FileName)
			continue
		}
		seen[pathKey] = fingerprint
		dedupedOutputFiles = append(dedupedOutputFiles, outputFile)
	}
	return dedupedOutputFiles, skippedNames
}

func buildAllRegisteredTools(ctx context.Context) []relay_model.Tool {
	toolNames := tools.ListTools()
	sort.Strings(toolNames)

	rebuilt := make([]relay_model.Tool, 0, len(toolNames))
	for _, toolName := range toolNames {
		toolDef, err := tools.GetToolDefinition(toolName)
		if err != nil {
			logger.Warnf(ctx, "Tool definition not found for '%s': %v", toolName, err)
			continue
		}
		rebuilt = append(rebuilt, relay_model.Tool{
			Type: "function",
			Function: relay_model.Function{
				Name:        toolDef.Function.Name,
				Description: toolDef.Function.Description,
				Parameters:  toolDef.Function.Parameters,
			},
		})
	}
	return rebuilt
}

func mergeToolsByName(existing []relay_model.Tool, incoming []relay_model.Tool) []relay_model.Tool {
	if len(incoming) == 0 {
		return existing
	}
	index := make(map[string]struct{}, len(existing)+len(incoming))
	out := make([]relay_model.Tool, 0, len(existing)+len(incoming))
	for _, tool := range existing {
		name := strings.TrimSpace(tool.Function.Name)
		if name == "" {
			continue
		}
		if _, exists := index[name]; exists {
			continue
		}
		index[name] = struct{}{}
		out = append(out, tool)
	}
	for _, tool := range incoming {
		name := strings.TrimSpace(tool.Function.Name)
		if name == "" {
			continue
		}
		if _, exists := index[name]; exists {
			continue
		}
		index[name] = struct{}{}
		out = append(out, tool)
	}
	return out
}

func buildToolSetForSkill(ctx context.Context, skillDef *skill.Skill) []relay_model.Tool {
	requiredBaseTools := []string{}
	if config.IsSandboxRuntimeEnabled() {
		requiredBaseTools = append(requiredBaseTools,
			"run_shell",
			"read_file",
			"write_file",
			"prepare_input_file",
			"list_files",
			"edit",
		)
	}

	selected := make(map[string]struct{})
	for _, name := range requiredBaseTools {
		selected[name] = struct{}{}
	}
	if skillDef != nil {
		for _, tool := range skillDef.Tools {
			name := strings.TrimSpace(tool.Name)
			if name != "" {
				selected[name] = struct{}{}
			}
		}
		// code-interpreter is opt-in for stability: only expose when skill explicitly declares it.
		if skillDeclaresCodeInterpreter(skillDef) {
			selected["code-interpreter"] = struct{}{}
		}
	}

	toolNames := make([]string, 0, len(selected))
	for name := range selected {
		toolNames = append(toolNames, name)
	}
	sort.Strings(toolNames)

	rebuilt := make([]relay_model.Tool, 0, len(toolNames))
	for _, toolName := range toolNames {
		if !config.IsSandboxRuntimeEnabled() && isSandboxRuntimeToolName(toolName) {
			logger.Warnf(ctx, "Sandbox runtime disabled, skip tool injection: %s", toolName)
			continue
		}
		toolDef, err := tools.GetToolDefinition(toolName)
		if err != nil {
			logger.Warnf(ctx, "Tool definition not found for '%s': %v", toolName, err)
			continue
		}
		rebuilt = append(rebuilt, relay_model.Tool{
			Type: "function",
			Function: relay_model.Function{
				Name:        toolDef.Function.Name,
				Description: toolDef.Function.Description,
				Parameters:  toolDef.Function.Parameters,
			},
		})
	}
	return rebuilt
}

func buildGlobalToolSet(ctx context.Context) []relay_model.Tool {
	globalNames := []string{"web_fetch", "email"}
	result := make([]relay_model.Tool, 0, len(globalNames))
	for _, name := range globalNames {
		toolDef, err := tools.GetToolDefinition(name)
		if err != nil {
			logger.Warnf(ctx, "Tool definition not found for '%s': %v", name, err)
			continue
		}
		result = append(result, relay_model.Tool{
			Type: "function",
			Function: relay_model.Function{
				Name:        toolDef.Function.Name,
				Description: toolDef.Function.Description,
				Parameters:  toolDef.Function.Parameters,
			},
		})
	}
	return result
}

func injectGlobalTools(toolsList *[]relay_model.Tool, ctx context.Context) {
	if toolsList == nil {
		return
	}
	*toolsList = mergeToolsByName(*toolsList, buildGlobalToolSet(ctx))
}

func injectGlobalToolsToChatRequest(chatRequest *ChatRequest, ctx context.Context) {
	if chatRequest == nil {
		return
	}
	injectGlobalTools(&chatRequest.Tools, ctx)
}

func withoutWebFetchTool(toolList []relay_model.Tool) []relay_model.Tool {
	filtered := toolList[:0]
	for _, tool := range toolList {
		if tool.Function.Name != "web_fetch" {
			filtered = append(filtered, tool)
		}
	}
	return filtered
}

func injectGlobalToolsToGeneralRequest(req *relay_model.GeneralOpenAIRequest, ctx context.Context) {
	if req == nil {
		return
	}
	injectGlobalTools(&req.Tools, ctx)
}

func skillDeclaresCodeInterpreter(skillDef *skill.Skill) bool {
	if skillDef == nil {
		return false
	}
	for _, tool := range skillDef.Tools {
		switch strings.TrimSpace(tool.Name) {
		case "code-interpreter":
			return true
		}
	}
	// allowed_tools is specifically used as code-interpreter script policy.
	return len(skillDef.AllowedTools) > 0
}

func isSandboxRuntimeToolName(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case "code-interpreter", "run_shell", "read_file", "write_file", "prepare_input_file", "list_files", "edit":
		return true
	default:
		return false
	}
}

const agentExecutionContextGinKey = "agent_execution_context"

func agentExecutionContextFromGin(c *gin.Context) *agentexec.ExecutionContext {
	if c == nil {
		return nil
	}
	value, exists := c.Get(agentExecutionContextGinKey)
	if !exists {
		return nil
	}
	executionContext, _ := value.(*agentexec.ExecutionContext)
	return executionContext
}

func takeAgentLLMUsage(c *gin.Context) (relay_model.Usage, bool) {
	if c == nil {
		return relay_model.Usage{}, false
	}
	value, exists := c.Get(agentLLMUsageContextKey)
	if !exists || value == nil {
		return relay_model.Usage{}, false
	}
	usage, ok := value.(relay_model.Usage)
	c.Set(agentLLMUsageContextKey, nil)
	if !ok || (usage.PromptTokens == 0 && usage.CompletionTokens == 0 && usage.TotalTokens == 0) {
		return relay_model.Usage{}, false
	}
	return usage, true
}

type agentRunTerminalGuard struct {
	ctx            context.Context
	agent          *model.Agent
	conversationID int64
	messageID      func() int64
	requestID      string
	beforeFinalize func()
	finalized      bool
}

func newAgentRunTerminalGuard(ctx context.Context, agent *model.Agent, conversationID int64, messageID func() int64, requestID string) *agentRunTerminalGuard {
	return &agentRunTerminalGuard{
		ctx:            ctx,
		agent:          agent,
		conversationID: conversationID,
		messageID:      messageID,
		requestID:      requestID,
	}
}

func (g *agentRunTerminalGuard) SetBeforeFinalize(callback func()) {
	if g != nil {
		g.beforeFinalize = callback
	}
}

func (g *agentRunTerminalGuard) Finalize(status, errorCode, errorMessage string) {
	if g == nil {
		logger.Warnf(context.Background(), "【诊断-AgentRun】终态收尾跳过: guard=nil status=%s", status)
		return
	}
	if g.finalized {
		logger.Infof(g.ctx, "【诊断-AgentRun】终态收尾跳过: already_finalized=true request_id=%s status=%s", g.requestID, status)
		return
	}
	logger.Infof(g.ctx, "【诊断-AgentRun】进入终态收尾: request_id=%s conversation_id=%d status=%s error_code=%s", g.requestID, g.conversationID, status, errorCode)
	if g.agent == nil || g.conversationID <= 0 || g.messageID == nil || strings.TrimSpace(g.requestID) == "" {
		logger.Warnf(g.ctx, "【诊断-AgentRun】终态收尾身份校验失败: agent_nil=%v conversation_id=%d message_id_fn_nil=%v request_id_empty=%v status=%s",
			g.agent == nil, g.conversationID, g.messageID == nil, strings.TrimSpace(g.requestID) == "", status)
		return
	}
	messageID := g.messageID()
	if g.beforeFinalize != nil {
		g.beforeFinalize()
	}

	finalizeCtx := g.ctx
	if finalizeCtx == nil {
		finalizeCtx = context.Background()
	} else {
		finalizeCtx = context.WithoutCancel(finalizeCtx)
	}
	if err := finalizeAgentRunForMessage(finalizeCtx, g.agent, g.conversationID, messageID, g.requestID, status, errorCode, errorMessage); err != nil {
		logger.Warnf(finalizeCtx, "agent run terminal guard finalize failed: request_id=%s status=%s err=%v", g.requestID, status, err)
		return
	}
	g.finalized = true
	logger.Infof(finalizeCtx, "【诊断-AgentRun】调用终态持久化: request_id=%s message_id=%d status=%s", g.requestID, messageID, status)

	// Agent Loop 在这里完成正式终态；普通 Relay 的完成回调不会触发。
	// 两条路径共用同一空闲记忆压缩机制，避免 Agent 型会话不写长期记忆。
	if status != model.AgentRunStatusCompleted || !supportsSystemRole(g.agent.ChannelType) || messageID <= 0 {
		return
	}
	msg, err := model.GetMessageByID(g.agent.Eid, messageID)
	if err != nil || msg == nil || msg.UserID <= 0 {
		logger.Warnf(finalizeCtx, "【会话记忆】终态消息读取失败: message_id=%d err=%v", messageID, err)
		return
	}
	service.DefaultIdleTrigger.Reset(g.agent.Eid, g.agent.AgentID, msg.UserID, messageID)
	if service.ShouldMaintainConversationSummary(g.agent) {
		service.TriggerConversationSummaryAsync(finalizeCtx, g.agent.Eid, g.conversationID, msg.UserID, g.agent.AgentID)
	}

}

func (g *agentRunTerminalGuard) FinalizeUnhandled() {
	g.Finalize(
		model.AgentRunStatusFailed,
		"agent_loop_incomplete",
		"Agent loop exited without recording a terminal status",
	)
}

// Disarm 在请求透明回退到其他执行轨（如 Agentic RAG 首轮回退标准 RAG）时解除终态兜底，避免误标失败。
func (g *agentRunTerminalGuard) Disarm() {
	if g != nil {
		g.finalized = true
	}
}

// runAgentLoop executes the tool use loop for the agent
func runAgentLoop(c *gin.Context, requestCtx context.Context, agent *model.Agent, chatRequest *ChatRequest, messageStatus *MessageStatsInfo,
	requestModel string, relayMode int, retryTimes int, executionChannel *model.Channel) {

	requestID := ""
	if messageStatus != nil {
		requestID = messageStatus.RequestId
	}
	requestID = ensureRequestID(c, requestID)
	ctx := c.Request.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	configuredMaxTurns := config.AGENT_MAX_TURNS
	maxTurns := effectiveAgentMaxTurns(configuredMaxTurns, config.AGENT_MAX_TURNS_HARD_LIMIT)
	turnCount := 0
	runStartMsgCount := len(chatRequest.Messages)
	loopStartedAt := time.Now()
	loopSafety := newAgentLoopSafety(agentLoopSafetyConfig{
		StartedAt:                  loopStartedAt,
		MaxDuration:                time.Duration(config.AGENT_MAX_WALL_CLOCK_SECONDS) * time.Second,
		MaxRepeatedToolCalls:       config.AGENT_MAX_REPEATED_TOOL_CALLS,
		MaxConsecutiveToolFailures: config.AGENT_MAX_CONSECUTIVE_TOOL_FAILURES,
	}, time.Now)
	var loopStop *agentLoopStop
	if maxTurns != configuredMaxTurns {
		logger.Warnf(ctx, "【技能运行】AGENT_MAX_TURNS=%d 超出硬上限，当前请求按 %d 轮执行", configuredMaxTurns, maxTurns)
	}

	// Track file mutation versions so repeated run_shell calls can be re-evaluated
	// when a referenced file has changed since the previous execution.
	sessionFileVersions := make(map[string]int)
	// Track tool usage count (regardless of args)
	toolUsageCount := make(map[string]int)
	toolUsageHinted := make(map[string]bool)
	// Track repeated failure signatures so identical run_shell failures can be surfaced once.
	toolFailureCount := make(map[string]int)
	// Track failure categories independently from exact arguments so changing a command
	// cannot evade the hard stop while the same underlying failure keeps recurring.
	toolFailureCategoryCount := make(map[string]int)
	// Track repeated tool results and read-only streaks to break no-progress loops.
	toolLoopState := newRelayToolLoopState()
	var repeatedToolLoopHint string
	// Track all output files generated in this session.
	var sessionOutputFiles []*model.UploadFile
	var postOutputToolBudget agentPostOutputToolBudget
	var lastVisibleAssistantContent string
	// De-duplicate by normalized output path + content fingerprint.
	// This prevents run_shell full-directory scans from re-saving unchanged files.
	seenOutputFileFingerprints := make(map[string]string)

	// Helper function to get current skill name for tool deduplication
	getCurrentSkillName := func() string {
		if messageStatus != nil && messageStatus.RouterResult != nil && messageStatus.RouterResult.Skill != nil {
			return messageStatus.RouterResult.Skill.Name
		}
		return ""
	}

	getCurrentMessageID := func() int64 {
		if messageStatus != nil && messageStatus.MessageID > 0 {
			return messageStatus.MessageID
		}
		if masterMsgIDVal, exists := c.Get("agent_master_message_id"); exists {
			if id, ok := masterMsgIDVal.(int64); ok && id > 0 {
				return id
			}
		}
		return 0
	}

	syncFinalAIUploadFiles := func(files []*model.UploadFile, folderPath string) {
		if len(files) == 0 {
			return
		}
		eid := config.GetEID(c)
		userID := config.GetUserId(c)
		messageID := getCurrentMessageID()
		syncSvc := service.NewAIGeneratedSyncService(eid)
		syncedFiles, syncErr := syncSvc.SyncOutputFiles(ctx, userID, files, folderPath)
		if syncErr != nil {
			logger.Errorf(ctx, "【技能运行】同步最终AI生成文件失败: message_id=%d skill=%s err=%v", messageID, getCurrentSkillName(), syncErr)
			return
		}
		syncedNames := make([]string, 0, len(syncedFiles))
		for _, syncedFile := range syncedFiles {
			if syncedFile != nil {
				syncedNames = append(syncedNames, syncedFile.Path)
			}
		}
		logger.Debugf(ctx, "【技能运行】最终AI生成文件同步完成: message_id=%d skill=%s synced_count=%d synced_paths=%v",
			messageID, getCurrentSkillName(), len(syncedFiles), syncedNames)
	}

	buildAIGeneratedSessionFolderPath := func(conversation *model.Conversation) string {
		if conversation == nil {
			return ""
		}

		title := normalizeAIGeneratedSessionFolderSegment(conversation.Title)
		if title == "" {
			title = fmt.Sprintf("conversation-%d", conversation.ConversationID)
		}
		if createdAt := conversation.CreatedTime; createdAt > 0 {
			createdDate := time.UnixMilli(createdAt).UTC().Format("2006-01-02")
			if createdDate != "" {
				title = fmt.Sprintf("%s-%s", title, createdDate)
			}
		}
		return path.Join("/ai-generated", title)
	}

	// Helper function to build runtime injected tool set.
	getInjectedToolNames := func() map[string]struct{} {
		injected := make(map[string]struct{})
		for _, t := range chatRequest.Tools {
			toolName := strings.TrimSpace(t.Function.Name)
			if toolName != "" {
				injected[toolName] = struct{}{}
			}
		}
		return injected
	}

	logger.Debugf(ctx, "【技能运行】开始Agent循环: skill=%s, model=%s, max_turns=%d, outer_stream=%v",
		getCurrentSkillName(), requestModel, maxTurns, chatRequest.Stream)

	// [Agent Mode] 创建Master Message
	// 在循环开始前创建一次消息记录，后续循环中复用此ID并累加Quota
	user_id := config.GetUserId(c)
	runnableSkillPathSet, cachedRunnableSkillPathSet := getCachedRunnableSkillPathSet(c)
	if !cachedRunnableSkillPathSet {
		runnableSkillPathSet = loadRunnableSkillPathSet(c.Request.Context(), agent, user_id)
		cacheRunnableSkillPathSet(c, runnableSkillPathSet)
	}
	conversation, errConv := GetSessionConversation(c)
	if errConv != nil {
		logger.Errorf(ctx, "GetSessionConversation failed: %s", errConv.Error())
		errResp := model.ParamError.ToOpenAIErrorRespone(nil)
		if chatRequest.Stream {
			writeStreamOpenAIError(c, 500, errResp)
		} else {
			c.JSON(500, errResp)
		}
		return
	}
	sessionFolderPath := buildAIGeneratedSessionFolderPath(conversation)

	meta := GetByContext(c)
	// 构造初始 textRequest 用于创建消息
	initialModel := requestModel
	if initialModel == "" || strings.HasPrefix(initialModel, "agent-") {
		initialModel = agent.Model
	}

	// 匹配模型与 agent.settings 配置，确定 ThinkingMode
	if messageStatus != nil {
		messageStatus.ThinkingMode = resolveThinkingModeForRequest(agent, initialModel, chatRequest.ThinkingMode)
	}

	initialTextRequest := &relay_model.GeneralOpenAIRequest{
		Messages: chatRequest.Messages,
		Model:    initialModel,
		Stream:   chatRequest.Stream,
	}
	// requestId 在 loop 外生成一次
	if messageStatus != nil {
		messageStatus.RequestId = requestID
	}
	conversationSandboxID := buildConversationSandboxID(conversation.ConversationID)
	toolSessionID := fmt.Sprintf("skillrun-%s", strings.ReplaceAll(requestID, " ", "_"))
	c.Set("agent_tool_session_id", toolSessionID)

	masterMsgID := int64(0)
	if existingMsgID, exists := c.Get("agent_master_message_id"); exists {
		if id, ok := existingMsgID.(int64); ok && id > 0 {
			masterMsgID = id
		}
	}
	if masterMsgID == 0 && messageStatus != nil && messageStatus.MessageID > 0 {
		masterMsgID = messageStatus.MessageID
	}
	if masterMsgID == 0 {
		createdMsgID, errMsg := CreateInitialMessage(c, agent, user_id, conversation.ConversationID, initialTextRequest, meta, requestID, messageStatus)
		if errMsg != nil {
			logger.Errorf(ctx, "CreateInitialMessage failed: %s", errMsg.Error())
			// 降级处理：不阻断流程，但在 context 中不设置 ID，后续 RelayTextHelper 会按旧逻辑尝试创建（可能会有重复消息风险）
		} else {
			masterMsgID = createdMsgID
		}
	}
	if masterMsgID > 0 {
		// 设置到 Context 中，供 RelayTextHelper 和 postConsumeQuota 使用
		c.Set("agent_master_message_id", masterMsgID)
		syncAgentRunForMessage(ctx, agent, conversation.ConversationID, masterMsgID, requestID, "agent_loop")
		bindMessageIDAndFlushProcessSteps(ctx, agent.Eid, messageStatus, masterMsgID)
		logger.Debugf(ctx, "Agent Master Message Ready: %d", masterMsgID)

		// 统一保证流式首帧先发送 message_id，避免步骤事件被缓存到最终回答才输出
		if chatRequest.Stream {
			modelName := requestModel
			if modelName == "" {
				modelName = chatRequest.Model
			}
			if err := sendMessageIDFirstFrame(c, requestID, modelName, masterMsgID); err != nil {
				logger.Warnf(ctx, "sendMessageIDFirstFrame failed at agent loop start: %v", err)
			}
		}
	}
	runFinalizer := newAgentRunTerminalGuard(ctx, agent, conversation.ConversationID, getCurrentMessageID, requestID)

	runnableSkillPaths := runnableSkillPathsFromSet(runnableSkillPathSet)
	currentSkillName := getCurrentSkillName()
	currentSkillRoot := ""
	if messageStatus != nil && messageStatus.RouterResult != nil && messageStatus.RouterResult.Skill != nil {
		currentSkillRoot = messageStatus.RouterResult.Skill.Path
	}
	var currentSkill *skill.Skill
	if messageStatus != nil && messageStatus.RouterResult != nil {
		currentSkill = messageStatus.RouterResult.Skill
	}
	featureFlags := resolveAgentToolFeatureFlags(ctx, agent, currentSkill)
	c.Set(agentToolFeatureFlagsContextKey, featureFlags)
	var runMetrics *agentRunMetrics
	if featureFlags.EnhancementsEnabled {
		runMetrics = newAgentRunMetrics(newAgentRunMetricsDimensions(agent, currentSkillName, requestModel, featureFlags))
		c.Set(agentRunMetricsContextKey, runMetrics)
		runFinalizer.SetBeforeFinalize(func() { runMetrics.persist(c, requestID) })
	}
	defer runFinalizer.FinalizeUnhandled()
	runIDValue, _ := c.Get(session.SESSION_AGENT_RUN_ID)
	runID, _ := runIDValue.(string)
	channelID := int64(0)
	if executionChannel != nil {
		channelID = executionChannel.ChannelID
	}
	executionDeadline := time.Time{}
	if config.AGENT_MAX_WALL_CLOCK_SECONDS > 0 {
		executionDeadline = loopStartedAt.Add(time.Duration(config.AGENT_MAX_WALL_CLOCK_SECONDS) * time.Second)
	}
	executionContext := agentExecutionContextFromGin(c)
	ownedExecutionContext := executionContext == nil
	if ownedExecutionContext {
		executionContext = agentexec.NewExecutionContext(agentexec.Config{
			RequestID: requestID, EID: agent.Eid, AgentID: agent.AgentID, UserID: user_id,
			ConversationID: conversation.ConversationID, MessageID: masterMsgID, RunID: strings.TrimSpace(runID),
			Model: requestModel, ChannelID: channelID, SkillName: currentSkillName, SkillRoot: currentSkillRoot,
			RunnableSkillPaths: runnableSkillPaths, MaxTurns: maxTurns, Deadline: executionDeadline,
		})
	} else {
		executionContext.UpdateRuntimeIdentity(conversation.ConversationID, masterMsgID, strings.TrimSpace(runID), requestModel, channelID)
		executionContext.UpdateSkill(currentSkillName, currentSkillRoot)
		executionContext.UpdateRunnableSkillPaths(runnableSkillPaths)
	}
	if ownedExecutionContext {
		defer logAgentExecutionSummary(ctx, executionContext)
	}

	if requestCtx != nil && requestCtx.Done() != nil {
		go func(requestCtx context.Context, requestID string) {
			<-requestCtx.Done()
			logger.Infof(ctx, "client disconnected, keep agent loop alive: request_id=%s", requestID)
		}(requestCtx, requestID)
	}

	// executeLLMRequest also serves the ordinary relay path. Mark this request
	// explicitly so its per-turn response handling does not count every Agent
	// planning/tool turn as a separate user question.
	c.Set(relayAgentLoopStatsContextKey, true)
	defer c.Set(relayAgentLoopStatsContextKey, false)
	c.Set(discussionPlanningBufferContentContextKey, isDiscussionAgentAuthorized(agent))
	defer c.Set(discussionPlanningBufferContentContextKey, false)

	nextStreamPhase := getAgentInitialStreamPhase(c)
	emptyResponseCorrectionAttempted := false
	emptyProviderCorrectionAttempted := false
	finalAnswerOnly := nextStreamPhase == agentStreamPhaseAnswering
	terminalCompletion := false
	isAgenticRAGMode := c.GetBool(agenticRAGModeContextKey)
	isAgenticOptionalMode := c.GetBool(agenticRAGOptionalModeContextKey)
	knowledgeSearchTurns := 0
	finalAnswerToolRejectCount := 0
	maxKnowledgeSearchTurns := effectiveAgenticSearchTurns(agenticRAGMaxSearchTurns(), maxTurns)
	outOfRangeContinueApplied := false
	var agenticAttachmentTypes []string
	if rawAttachments, exists := c.Get(agenticRAGAttachmentTypesContextKey); exists {
		agenticAttachmentTypes, _ = rawAttachments.([]string)
	}
	var knowledgeToolRuntime tools.KnowledgeToolRuntime
	if rawRuntime, exists := c.Get(agenticRAGRuntimeContextKey); exists {
		knowledgeToolRuntime, _ = rawRuntime.(tools.KnowledgeToolRuntime)
	}
agentLoop:
	for turnCount < maxTurns {
		// Reserve the last available model turn for a user-facing answer. A tool-
		// enabled planning turn cannot safely stream into outer choices because a
		// late tool call may still arrive.
		if shouldReserveAgentFinalAnswerTurn(turnCount, maxTurns, nextStreamPhase, finalAnswerOnly) {
			finalAnswerOnly = true
			nextStreamPhase = agentStreamPhaseAnswering
			logger.Infof(ctx, "【技能运行】保留最后轮次生成最终答复: request_id=%s, next_turn=%d", requestID, turnCount+1)
		}
		if stop := loopSafety.CheckWallClock(); stop != nil {
			loopStop = stop
			break
		}
		select {
		case <-ctx.Done():
			logger.Infof(ctx, "【技能运行】检测到取消请求，退出 agent loop: request_id=%s, turn=%d", requestID, turnCount)
			runMetrics.fail("cancelled")
			runFinalizer.Finalize(model.AgentRunStatusCancelled, "cancelled", "User requested cancellation")
			return
		default:
		}

		turnRecord, turnErr := executionContext.BeginTurn(agentexec.TurnInput{
			SkillName: getCurrentSkillName(), Model: requestModel, Phase: nextStreamPhase,
			MessageCount: len(chatRequest.Messages), ToolCount: len(chatRequest.Tools),
		})
		if turnErr != nil {
			if errors.Is(turnErr, agentexec.ErrDeadlineExceeded) {
				loopStop = &agentLoopStop{Code: agentLoopStopWallClock, Message: "Agent 执行已达到最长运行时间，已停止继续调用工具并保留当前结果。"}
			}
			break
		}
		turnCount = turnRecord.Number
		runMetrics.setTurnCount(turnCount)
		c.Set("agent_loop_turn", turnCount)
		c.Set("agent_loop_skill_name", getCurrentSkillName())
		c.Set("agent_loop_request_model", requestModel)
		c.Set(agentStreamPhaseContextKey, nextStreamPhase)
		logger.Debugf(ctx, "【技能运行】开始轮次: turn=%d, skill=%s, model=%s, stream_phase=%s, message_count=%d, tool_count=%d",
			turnCount, getCurrentSkillName(), requestModel, nextStreamPhase, len(chatRequest.Messages), len(chatRequest.Tools))

		// 1. Determine if we should stream this turn's LLM output.
		// Keep streaming enabled for every turn (including the last allowed turn),
		// otherwise the final turn may collapse into a single non-stream block.
		streamIntermediate := chatRequest.Stream

		currentRequest := *chatRequest
		currentRequest.Stream = streamIntermediate // Enable streaming for intermediate turns when outer is streaming
		currentRequest.Model = requestModel        // Fix: Ensure request uses the actual underlying model name, not the virtual agent name
		if nextStreamPhase == agentStreamPhasePlanning && isDiscussionAgentAuthorized(agent) {
			currentRequest.Messages = append([]relay_model.Message(nil), chatRequest.Messages...)
			currentRequest.Messages = append(currentRequest.Messages, relay_model.Message{
				Role:    "system",
				Content: discussionPlanningPrompt(c, agent, chatRequest),
			})
		}
		if finalAnswerOnly || nextStreamPhase == agentStreamPhaseAnswering {
			nextStreamPhase = agentStreamPhaseAnswering
			c.Set(agentStreamPhaseContextKey, nextStreamPhase)
			currentRequest.Tools = nil
			baseMessages := chatRequest.Messages
			// 终答阶段（Agentic 达到检索上限，或任一模式下模型在终答轮仍违规吐出 tool_calls）
			// 将历史 assistant(tool_calls) 与 role="tool" 压平为纯文本证据上下文，
			// 彻底打破模型依赖历史工具调用协议的续写惯性，避免空转耗尽 maxTurns。
			if finalAnswerOnly && (isAgenticRAGMode || finalAnswerToolRejectCount > 0) {
				if isAgenticRAGMode && runStartMsgCount <= len(baseMessages) {
					baseMessages = finalKnowledgeMessages(ctx, baseMessages, getRequestSourceRegistryIfPresent(c), executionChannel, requestModel, messageStatus.OriginalQuestion, runStartMsgCount)
				} else {
					baseMessages = flattenMessagesForToolFreeFinalAnswer(baseMessages)
				}
			}
			// 研究类技能以 JSON 为交付物，注入“人话摘要 + 引用编号”提示会带偏输出，
			// 让它退化为中文说明而非 SKILL.md 要求的纯 JSON；此处跳过该提示。
			if shouldInjectFinalAnswerHint(agent.AgentUsage, getCurrentSkillName()) {
				currentRequest.Messages = append([]relay_model.Message(nil), baseMessages...)
				currentRequest.Messages = append(currentRequest.Messages, relay_model.Message{
					Role:    "system",
					Content: "现在进入最终答复阶段。只输出给用户的最终答案：不要调用任何工具，不要继续规划，不要复述内部思考过程，也不要输出 <decision> 控制标签。回答必须为信息点标注引用编号，格式固定为半角 [Source:x-y]，即使回答偏好要求口语化，也必须保留引用编号，禁止使用全角括号【】。",
				})
			} else {
				currentRequest.Messages = append([]relay_model.Message(nil), baseMessages...)
			}
			// 进入最终答复阶段时，重置流式收集器缓冲，确保最终答复不被上一轮工具调用的过渡语覆盖 (R8 修复)
			if collectorAny, exists := c.Get("stream_response_collector"); exists {
				if col, ok := collectorAny.(*StreamResponseCollector); ok && col != nil {
					col.Reset()
				}
			}
		}

		// Prepare request body
		modifiedBody, err := json.Marshal(currentRequest)
		if err != nil {
			logger.Errorf(ctx, "Failed to marshal chat request: %v", err)
			errResp := model.ParamError.ToOpenAIErrorRespone(nil)
			if chatRequest.Stream {
				writeStreamOpenAIError(c, 500, errResp)
			} else {
				c.JSON(500, errResp)
			}
			return
		}
		logger.Debugf(ctx, "【技能运行】轮次请求摘要: turn=%d, skill=%s, model=%s, %s",
			turnCount, getCurrentSkillName(), requestModel, logger.SummarizeRequestBody(modifiedBody))

		c.Request.Body = io.NopCloser(bytes.NewBuffer(modifiedBody))
		c.Set(ctxkey.KeyRequestBody, modifiedBody)

		// 2. Capture Response - use LLMDeltaCollector for streaming intermediate turns
		originalWriter := c.Writer
		var responseRecorder *GinResponseRecorder
		var deltaCollector *LLMDeltaCollector

		if streamIntermediate {
			// Use delta collector to emit llm_delta events and buffer content
			deltaCollector = NewLLMDeltaCollector(c, ctx, messageStatus.RequestId)
			c.Set(agentLLMDeltaCollectorContextKey, deltaCollector)
			c.Writer = deltaCollector
			logger.Debugf(ctx, "【技能运行】Turn %d: 启用中间 LLM 流式输出", turnCount)
		} else {
			// Use standard recorder for non-streaming
			responseRecorder = &GinResponseRecorder{
				ResponseWriter: originalWriter,
				Body:           bytes.NewBufferString(""),
				responseStatus: 200,
			}
			c.Writer = responseRecorder
		}

		var errResp *model.OpenAIErrorResponse
		// Every LLM call made by the agent loop is an internal turn, including
		// non-streaming calls.  The response handler otherwise treats a tool-call
		// turn as the final response and finalizes the AgentRun, which closes the
		// request event sink before the loop can persist its tool results/metrics.
		c.Set("agent_internal_stream_turn", true)
		llmSpan := executionContext.BeginStage(agentexec.StageLLM, map[string]string{
			"model": requestModel,
			"turn":  strconv.Itoa(turnCount),
			"phase": nextStreamPhase,
		})
		c.Set(agentLLMUsageContextKey, nil)
		errResp = executeLLMRequest(c, &currentRequest, ctx, messageStatus, requestModel, relayMode, retryTimes, executionChannel)
		if errResp == nil {
			recordRelayAnswerStatsOnce(c, agent, messageStatus)
		}
		turnUsageRecorded := false
		if usage, ok := takeAgentLLMUsage(c); ok {
			executionContext.AddUsage(agentexec.Usage{
				PromptTokens: usage.PromptTokens, CompletionTokens: usage.CompletionTokens,
				TotalTokens: usage.TotalTokens,
			})
			turnUsageRecorded = true
		}
		if errResp != nil {
			llmSpan.End(agentexec.StatusFailed, errors.New(errResp.Error.Message))
		} else {
			llmSpan.End(agentexec.StatusCompleted, nil)
		}
		c.Set("agent_internal_stream_turn", false)
		if streamIntermediate {
			c.Set(agentLLMDeltaCollectorContextKey, nil)
		}

		// Restore writer
		c.Writer = originalWriter

		if errResp != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				completionCtx := context.WithoutCancel(ctx)
				ctx = completionCtx
				c.Request = c.Request.WithContext(completionCtx)
				contextStop, cancelled := classifyAgentLLMContextTermination(ctxErr)
				if contextStop != nil {
					loopStop = contextStop
					logger.Warnf(ctx, "【技能运行】LLM请求达到执行截止时间，进入保留产物收尾: request_id=%s, turn=%d", requestID, turnCount)
					break agentLoop
				}
				if cancelled {
					logger.Infof(ctx, "【技能运行】LLM请求期间检测到取消，结束 agent run: request_id=%s, turn=%d", requestID, turnCount)
					runMetrics.fail("cancelled")
					runFinalizer.Finalize(model.AgentRunStatusCancelled, "cancelled", "User requested cancellation")
					return
				}
			}
			// Agentic RAG 首轮自愈：企业自配渠道若不支持 tool_calls 或 vision，
			// 以“是否已输出正式回答正文”判断回退资格（忽略前置 message_id 首帧和 process.step），
			// 写入 30 分钟负缓存并透明回退至 Track 1 标准检索。
			if turnCount == 1 && isAgenticRAGMode && !hasAgenticAnswerOutputStarted(c, deltaCollector) {
				if rag.IsToolCallsUnsupportedError(0, errResp.Error.Message) {
					rag.MarkModelCapabilityUnsupported(agent.Eid, channelID, requestModel, rag.ModelCapabilityToolCalls)
					logger.Warnf(ctx, "【模型能力】渠道%d模型%s不支持工具调用，已自动降级为标准检索并缓存30分钟（err=%s）",
						channelID, requestModel, errResp.Error.Message)
					c.Set(agenticRAGFallbackToFastContextKey, true)
					c.Set(agenticRAGFallbackReasonContextKey, "tool_calls_unsupported")
					runFinalizer.Disarm()
					return
				}
				if rag.IsVisionUnsupportedError(0, errResp.Error.Message) {
					rag.MarkModelCapabilityUnsupported(agent.Eid, channelID, requestModel, rag.ModelCapabilityVision)
					logger.Warnf(ctx, "【模型能力】渠道%d模型%s不支持图片输入，已自动降级为前置视觉提取+标准检索并缓存30分钟（err=%s）",
						channelID, requestModel, errResp.Error.Message)
					c.Set(agenticRAGFallbackToFastContextKey, true)
					c.Set(agenticRAGFallbackReasonContextKey, "vision_unsupported")
					runFinalizer.Disarm()
					return
				}
			}
			// If error, return immediately
			// Note: executeLLMRequest returns *model.OpenAIErrorResponse which doesn't have StatusCode
			// We assume 500 or map from error type
			if chatRequest.Stream {
				writeStreamOpenAIError(c, 500, *errResp)
			} else {
				c.JSON(500, errResp)
			}
			runMetrics.fail("provider_error")
			runFinalizer.Finalize(model.AgentRunStatusFailed, "llm_request_failed", "LLM request failed")
			return
		}

		// 4. Parse Response - get content from collector or recorder
		var responseBody []byte
		var contentStr string
		var reasoningStr string

		if streamIntermediate && deltaCollector != nil {
			// Get buffered content from delta collector
			var streamedToolCalls []relay_model.Tool
			contentStr, reasoningStr, streamedToolCalls = collectAgentLoopResponse(deltaCollector)
			// Keep one compact durable snapshot for every contiguous llm_delta
			// block that was shown live. AgentRun remains the realtime event log;
			// MessageProcessStep is the history projection used after reopen.
			for _, step := range deltaCollector.TakeProcessHistorySteps() {
				recordProcessStepForHistory(ctx, config.GetEID(c), messageStatus, messageStatus.RequestId, step)
			}
			// Build a synthetic JSON response for parsing
			finishReason := deltaCollector.GetUpstreamFinishReason()
			if finishReason == "" && deltaCollector.IsUpstreamComplete() {
				finishReason = "stop"
			}
			syntheticResp := OpenAITextResponse{
				Id:      messageStatus.RequestId,
				Object:  "chat.completion",
				Created: time.Now().Unix(),
				Model:   requestModel,
				Choices: []struct {
					Index        int                 `json:"index"`
					Message      relay_model.Message `json:"message"`
					FinishReason string              `json:"finish_reason"`
				}{
					{
						Index: 0,
						Message: relay_model.Message{
							Role:      "assistant",
							Content:   contentStr,
							ToolCalls: streamedToolCalls,
						},
						FinishReason: finishReason,
					},
				},
			}
			// Note: reasoning content is stored separately for tool-call parsing if needed
			responseBody, _ = json.Marshal(syntheticResp)
		} else {
			responseBody = responseRecorder.Body.Bytes()
			reasoningStr = extractReasoningContentFromOpenAIResponse(responseBody)
		}

		var sseSteps []byte
		var cleanJSON []byte
		sseSteps, cleanJSON = ParseMixedOutput(responseBody)

		// For streaming intermediate turns, use the synthetic JSON directly
		if streamIntermediate && deltaCollector != nil {
			cleanJSON = responseBody // Already clean JSON from synthetic response
		}

		if len(cleanJSON) == 0 {
			// [FIX] 容错处理：如果无法提取 JSON，且没有 SSE 步骤，尝试将整个响应体作为内容进行容错解析
			// 这通常发生在模型直接返回了内容而没有被 ParseMixedOutput 正确识别（例如 JSON 格式轻微错误）
			// 或者模型返回了纯文本错误
			logger.Warnf(ctx, "Failed to extract JSON from mixed response: response_bytes=%d sse_step_bytes=%d", len(responseBody), len(sseSteps))

			// 如果是流式响应且有步骤，优先尝试从流式收集器重建 cleanJSON，
			// 避免直接透传导致工具检测被跳过（典型表现：模型输出 ```python``` 但不执行工具）。
			if chatRequest.Stream && len(sseSteps) > 0 {
				if collectorAny, exists := c.Get("stream_response_collector"); exists {
					if collector, ok := collectorAny.(*StreamResponseCollector); ok {
						collectedContent, _ := collector.GetContent()
						collectedContent = strings.TrimSpace(collectedContent)
						if collectedContent != "" {
							detectedToolCalls := tools.DetectToolCallsFromContent(collectedContent)
							fallbackResp := OpenAITextResponse{
								Id:      messageStatus.RequestId,
								Object:  "chat.completion",
								Created: time.Now().Unix(),
								Model:   requestModel,
								Choices: []struct {
									Index        int                 `json:"index"`
									Message      relay_model.Message `json:"message"`
									FinishReason string              `json:"finish_reason"`
								}{
									{
										Index: 0,
										Message: relay_model.Message{
											Role:      "assistant",
											Content:   collectedContent,
											ToolCalls: detectedToolCalls,
										},
										FinishReason: "stop",
									},
								},
							}
							if fallbackJSON, marshalErr := json.Marshal(fallbackResp); marshalErr == nil {
								cleanJSON = fallbackJSON
								logger.Warnf(ctx, "Recovered clean JSON from stream collector fallback, content_chars=%d, detected_tool_calls=%d",
									len(collectedContent), len(detectedToolCalls))
							}
						}
					}
				}
				if len(cleanJSON) == 0 {
					if responseRecorder != nil {
						replayBufferedHeaders(c, responseRecorder)
					}
					SetUpStreamResponseHeaders(c)
					c.Writer.Write(sseSteps)
					if f, ok := c.Writer.(http.Flusher); ok {
						f.Flush()
					}
					return
				}
			}

			// 尝试容错：如果是 DeepSeek 等模型返回的特定格式（例如只有 reasoning_content 或 content 但 JSON 不完整）
			// 或者如果是 200 OK 但内容解析失败，我们尝试构造一个假的 OpenAI 响应
			// 注意：这里仅处理状态码为 200 的情况，如果是 500 等错误，直接原样返回
			// Also handle case where responseRecorder is nil (streaming intermediate)
			recorderStatus := 200
			if responseRecorder != nil {
				recorderStatus = responseRecorder.responseStatus
			}
			if recorderStatus == 200 && len(responseBody) > 0 {
				// 尝试将 body 当作 content 封装
				logger.Warnf(ctx, "Attempting fallback: treating raw body as content")
				fallbackResp := OpenAITextResponse{
					Choices: []struct {
						Index        int                 `json:"index"`
						Message      relay_model.Message `json:"message"`
						FinishReason string              `json:"finish_reason"`
					}{
						{
							Message: relay_model.Message{
								Role:    "assistant",
								Content: string(responseBody),
							},
						},
					},
				}
				// 序列化为 cleanJSON 供后续流程使用
				if fallbackJSON, err := json.Marshal(fallbackResp); err == nil {
					cleanJSON = fallbackJSON
					logger.Infof(ctx, "Fallback successful, proceeding with wrapped content")
				} else {
					// 序列化失败，放弃治疗
					replayGinResponseSafe(c, responseRecorder, responseBody)
					return
				}
			} else {
				replayGinResponseSafe(c, responseRecorder, responseBody)
				return
			}
		}

		var openaiResp OpenAITextResponse
		if err := json.Unmarshal(cleanJSON, &openaiResp); err != nil {
			// Failed to parse, maybe it's not JSON or error
			logger.Errorf(ctx, "Failed to parse LLM response: err=%v clean_body_bytes=%d response_bytes=%d", err, len(cleanJSON), len(responseBody))
			if chatRequest.Stream && len(sseSteps) > 0 {
				if responseRecorder != nil {
					replayBufferedHeaders(c, responseRecorder)
				}
				SetUpStreamResponseHeaders(c)
				c.Writer.Write(sseSteps)
				if f, ok := c.Writer.(http.Flusher); ok {
					f.Flush()
				}
				return
			}
			replayGinResponseSafe(c, responseRecorder, responseBody)
			return
		}
		if reasoningStr == "" {
			reasoningStr = extractReasoningContentFromOpenAIResponse(cleanJSON)
		}

		if len(openaiResp.Choices) == 0 {
			logger.Warnf(ctx, "LLM response has no choices: response_bytes=%d", len(responseBody))
			if featureFlags.StructuredProviderRetry && !emptyProviderCorrectionAttempted && (deltaCollector == nil || !deltaCollector.HasUpstreamEvents()) {
				emptyProviderCorrectionAttempted = true
				chatRequest.Messages = append(chatRequest.Messages, relay_model.Message{Role: "system", Content: "上一轮未返回有效 choices。请继续当前任务：需要工具时返回合法 tool_call，已完成时返回非空最终回答。"})
				logger.Warnf(ctx, "【技能运行】Provider 返回空 choices，执行一次协议纠正: turn=%d", turnCount)
				continue
			}
			if chatRequest.Stream && len(sseSteps) > 0 {
				if responseRecorder != nil {
					replayBufferedHeaders(c, responseRecorder)
				}
				SetUpStreamResponseHeaders(c)
				c.Writer.Write(sseSteps)
				return
			}
			replayGinResponseSafe(c, responseRecorder, responseBody)
			return
		}
		if !turnUsageRecorded {
			executionContext.AddUsage(agentexec.Usage{
				PromptTokens: openaiResp.Usage.PromptTokens, CompletionTokens: openaiResp.Usage.CompletionTokens,
				TotalTokens: openaiResp.Usage.TotalTokens,
			})
		}

		choice := openaiResp.Choices[0]
		streamComplete := !streamIntermediate || (deltaCollector != nil && deltaCollector.IsUpstreamComplete())
		// 快速检索正文已对外发送，不能追加另一轮回答，也不能把截断的正文当作完整终答。
		fastRAGAnswerStarted := isFastRAGPlanningTurn(c) && deltaCollector != nil && deltaCollector.IsPassthrough()
		if fastRAGAnswerStarted && len(choice.Message.ToolCalls) == 0 && choice.FinishReason != "" && choice.FinishReason != "stop" {
			runMetrics.fail("provider_stream_incomplete")
			runFinalizer.Finalize(model.AgentRunStatusFailed, "provider_stream_incomplete", "fast RAG answer ended without a normal stop")
			return
		}
		assistantResponse := normalizeAssistantResponse(choice.Message, reasoningStr, choice.FinishReason, streamComplete)
		if streamIntermediate && deltaCollector != nil && shouldBlockIncompleteAssistantResponse(assistantResponse) {
			logger.Warnf(ctx, "【技能运行】上游流未完成，拒绝解释或执行部分响应: request_id=%s, turn=%d, tool_calls=%d, content_chars=%d",
				requestID, turnCount, len(assistantResponse.ToolCalls), len(assistantResponse.Content))
			runMetrics.fail("provider_stream_incomplete")
			runFinalizer.Finalize(model.AgentRunStatusFailed, "provider_stream_incomplete", "upstream stream ended before finish_reason or DONE")
			return
		}
		if duplicateID := duplicateAssistantToolCallID(assistantResponse.ToolCalls); duplicateID != "" {
			logger.Warnf(ctx, "【技能运行】Provider 返回重复 tool_call_id，拒绝执行: request_id=%s, turn=%d, tool_call_id=%s",
				requestID, turnCount, duplicateID)
			errResponse := model.OpenAIErrorResponse{Error: model.OpenAIError{
				Message: "Provider returned duplicate tool call IDs",
				Type:    "invalid_provider_response",
			}}
			if chatRequest.Stream {
				writeStreamOpenAIError(c, http.StatusBadGateway, errResponse)
			} else {
				c.JSON(http.StatusBadGateway, errResponse)
			}
			runMetrics.fail("duplicate_tool_call_id")
			runFinalizer.Finalize(model.AgentRunStatusFailed, "duplicate_tool_call_id", "provider returned duplicate tool call IDs")
			return
		}
		// Convert relay_model.Message to local Message (or generic struct) to check tools
		// choice.Message is relay_model.Message which should have ToolCalls
		message := choice.Message
		if finalAnswerOnly && len(message.ToolCalls) > 0 {
			logger.Warnf(ctx, "【技能运行】完成模式拒绝额外工具调用: request_id=%s, turn=%d, tool_calls=%d, reject_count=%d",
				requestID, turnCount, len(message.ToolCalls), finalAnswerToolRejectCount+1)
			message.ToolCalls = nil
			choice.Message.ToolCalls = nil
			assistantResponse.ToolCalls = nil
			candidateContent := strings.TrimSpace(sanitizeFinalAssistantContent(assistantResponse.Content))
			if candidateContent == "" {
				if str, ok := message.Content.(string); ok {
					candidateContent = strings.TrimSpace(sanitizeFinalAssistantContent(str))
				}
			}
			if candidateContent == "" {
				finalAnswerToolRejectCount++
				if finalAnswerToolRejectCount > 1 {
					loopStop = &agentLoopStop{
						Code:    "final_answer_tool_loop",
						Message: "模型在最终答复阶段重复尝试调用工具且未生成正文，已停止重试。请调整问题后重试。",
					}
					logger.Warnf(ctx, "【技能运行】终答阶段去工具压平后仍连续违规调用工具，主动中止避免空转: request_id=%s, turn=%d", requestID, turnCount)
					break agentLoop
				}
				nextStreamPhase = agentStreamPhaseAnswering
				continue
			}
			logger.Infof(ctx, "【技能运行】完成模式已剥离多余工具调用并直接交付已有正文: request_id=%s, turn=%d, content_chars=%d",
				requestID, turnCount, len(candidateContent))
		}

		// === Decision-based branching ===
		// Parse decision from LLM response content
		// Note: contentStr may already be set from streaming intermediate turn
		if contentStr == "" {
			contentStr = ""
		}
		if assistantResponse.Content != "" {
			contentStr = assistantResponse.Content
		} else if str, ok := message.Content.(string); ok {
			contentStr = str
		} else {
			contentStr = fmt.Sprintf("%v", message.Content)
		}
		// 仅在非工具调用轮次记录可见正文作为硬停止兜底，避免把工具调用前的规划过渡语（如“我先查看...”）误当最终答复吐给用户。
		if len(message.ToolCalls) == 0 && len(assistantResponse.ToolCalls) == 0 && contentStr != "" && contentStr != "<nil>" {
			candidate := sanitizeAssistantContentForToolCalls(contentStr)
			if candidate != "" {
				lastVisibleAssistantContent = candidate
			}
		}

		controlEvent := ParseAgentControlEvent(contentStr)
		decision := controlEvent.Decision
		if featureFlags.CompletionPolicy && decision != nil && decision.Decision == DecisionDone && len(assistantResponse.ToolCalls) > 0 {
			logger.Infof(ctx, "【技能运行】Completion Policy: tool calls take precedence over legacy DONE: turn=%d", turnCount)
			decision = nil
		}
		logger.Debugf(ctx, "Agent control event: decision=%v legacy=%v content_length=%d", decision, controlEvent.IsLegacy, len(contentStr))

		// Decision switch: handle based on parsed decision
		if decision != nil {
			switch decision.Decision {
			case DecisionDone:
				if !fastRAGAnswerStarted && shouldStartAgentFinalAnswerTurn(nextStreamPhase, finalAnswerOnly) &&
					shouldForceExtraFinalAnswerTurn(agent.AgentUsage, getCurrentSkillName()) {
					appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
					finalAnswerOnly = true
					nextStreamPhase = agentStreamPhaseAnswering
					logger.Infof(ctx, "【技能运行】Planning DONE 转入独立最终答复轮次: request_id=%s, turn=%d", requestID, turnCount)
					continue
				}
				// LLM indicates conversation is complete - return final answer
				finalAnswerContent := sanitizeFinalAssistantContent(contentStr)
				currentRunMessages := chatRequest.Messages
				if runStartMsgCount >= 0 && runStartMsgCount <= len(chatRequest.Messages) {
					currentRunMessages = chatRequest.Messages[runStartMsgCount:]
				}
				finalAnswerContent = ensureNonEmptyFinalAssistantContent(finalAnswerContent, currentRunMessages, getCurrentSkillName())
				finalAnswerContent, _ = sanitizeAndValidateAnswer(c, finalAnswerContent)
				passthrough := deltaCollector != nil && deltaCollector.IsPassthrough()
				passthroughAnswer, passthroughReasoning := "", ""
				logger.Infof(ctx, "Agent decision: DONE - returning final answer, streamIntermediate=%v, passthrough=%v, sessionOutputFiles count: %d",
					streamIntermediate, passthrough, len(sessionOutputFiles))
				finishOutputSync := prepareFinalOutputSync(chatRequest.Stream, func() {
					syncFinalAIUploadFiles(sessionOutputFiles, sessionFolderPath)
				})
				defer finishOutputSync()
				if chatRequest.Stream {
					if len(sseSteps) > 0 {
						if responseRecorder != nil {
							replayBufferedHeaders(c, responseRecorder)
						}
						SetUpStreamResponseHeaders(c)
						c.Writer.Write(sseSteps)
						if f, ok := c.Writer.(http.Flusher); ok {
							f.Flush()
						}
					}
					sendOutputFilesStep(c, ctx, messageStatus.RequestId, sessionOutputFiles, messageStatus, true)
					// 透传模式下内容已实时发送，只需发送 finish 信号
					if passthrough {
						// 从 delta collector 获取 passthrough 期间跟踪的内容
						passthroughDeltas := []string(nil)
						if deltaCollector != nil {
							passthroughAnswer, passthroughReasoning = deltaCollector.GetPassthroughContent()
							passthroughDeltas = deltaCollector.GetPassthroughContentDeltas()
						}
						passthroughAnswer, _ = sanitizeAndValidateAnswer(c, passthroughAnswer)
						if strings.TrimSpace(passthroughAnswer) == "" {
							if collectedAnswer, collectedReasoning := getCollectedStreamResponseContent(c); strings.TrimSpace(collectedAnswer) != "" {
								passthroughAnswer, _ = sanitizeAndValidateAnswer(c, collectedAnswer)
								if strings.TrimSpace(collectedReasoning) != "" && passthroughReasoning == "" {
									passthroughReasoning = collectedReasoning
								}
							}
						}
						if passthroughReasoning != "" && reasoningStr == "" {
							reasoningStr = passthroughReasoning
						}
						if deltaCollector != nil && !deltaCollector.IsUpstreamComplete() {
							logger.Warnf(ctx, "【技能运行】上游流未完整结束，跳过最终回答写入: request_id=%s, message_id=%d", messageStatus.RequestId, getCurrentMessageID())
							runMetrics.fail("provider_stream_incomplete")
							runFinalizer.Finalize(model.AgentRunStatusFailed, "incomplete_stream", "upstream stream ended before finish_reason or DONE")
							return
						}

						// 持久化 message.delta（让 subscribe 也能看到逐段内容）
						for _, delta := range passthroughDeltas {
							delta = sanitizeThoughtContent(delta)
							mirrorAgentRunTimelineEventAsync(c, messageStatus.RequestId, model.AgentRunEventMessageDelta, map[string]interface{}{
								"choices": []map[string]interface{}{
									{
										"delta": relay_model.Message{
											Content: delta,
										},
									},
								},
							})
						}

						finishChunk := openai_model.ChatCompletionsStreamResponse{
							Id:      messageStatus.RequestId,
							Object:  "chat.completion.chunk",
							Created: time.Now().Unix(),
							Model:   requestModel,
							Choices: []openai_model.ChatCompletionsStreamResponseChoice{
								{Delta: relay_model.Message{Content: ""}, FinishReason: stringPtr("stop")},
							},
						}
						finishBytes, _ := json.Marshal(finishChunk)
						c.Writer.Write([]byte("data: "))
						c.Writer.Write(injectRequestID(finishBytes, messageStatus.RequestId))
						c.Writer.Write([]byte("\n\n"))
						if flusher, ok := c.Writer.(http.Flusher); ok {
							flusher.Flush()
						}

						// Live completion carries reconciliation metadata only. The durable
						// AgentRun event below keeps the full snapshot for replay/recovery.
						msgID := getCurrentMessageID()
						writeLiveMessageCompleted(c, passthroughAnswer)

						if !config.IsSSECompactMode() {
							c.Writer.Write([]byte("data: [DONE]\n\n"))
							if flusher, ok := c.Writer.(http.Flusher); ok {
								flusher.Flush()
							}
						}
						markDeferredStreamDone(c)
						mirrorAgentRunFinalResponseAsync(c, messageStatus.RequestId, msgID, passthroughAnswer, reasoningStr)
					} else {
						var finalDeltas []string
						if deltaCollector != nil {
							finalDeltas = deltaCollector.GetContentDeltas()
						}

						sendStreamResponse(c, messageStatus.RequestId, requestModel, finalAnswerContent, reasoningStr, getCurrentMessageID(), finalDeltas)
					}
				} else {
					sendOutputFilesStep(c, ctx, messageStatus.RequestId, sessionOutputFiles, messageStatus, false)
					replaySanitizedAssistantResponse(c, responseRecorder, openaiResp, finalAnswerContent, sessionOutputFiles, responseBody)
				}
				completionSource := "legacy_done"
				if finalAnswerOnly && len(toolUsageCount) > 0 {
					completionSource = "tool_finalize"
				}
				runMetrics.complete(completionSource)
				// 最终落库兜底：确保 MySQL 主消息包含真正的终态回答 (R8 修复)
				finalPersistAnswer := passthroughAnswer
				if !passthrough || strings.TrimSpace(finalPersistAnswer) == "" {
					finalPersistAnswer = finalAnswerContent
				}
				finalPersistAnswer, _ = sanitizeAndValidateAnswer(c, finalPersistAnswer)
				if msgID := getCurrentMessageID(); msgID > 0 && strings.TrimSpace(finalPersistAnswer) != "" {
					if err := model.DB.Model(&model.Message{}).Where("eid = ? AND id = ?", agent.Eid, msgID).Update("answer", finalPersistAnswer).Error; err != nil {
						logger.Warnf(ctx, "【技能运行】更新主消息最终答案失败: msg_id=%d err=%v", msgID, err)
					} else {
						c.Set("agent_loop_final_answer_persisted", true)
					}
				}
				runFinalizer.Finalize(model.AgentRunStatusCompleted, "", "")
				return

			case DecisionContinue:
				// LLM wants to continue without tool execution - loop again
				logger.Infof(ctx, "Agent decision: CONTINUE - continuing loop without tools")
				// Append assistant message and continue loop
				appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
				continue

			case DecisionToolCall:
				// LLM indicates tool call needed - fall through to existing tool logic
				logger.Infof(ctx, "Agent decision: TOOL_CALL - proceeding to tool execution")
				// Continue to tool_calls detection below

			case DecisionRAGQuery:
				// Phase 2: RAG query logic - search knowledge base
				logger.Infof(ctx, "Agent decision: RAG_QUERY - executing knowledge retrieval")

				// Use the structured control event payload when available.
				ragQuery := controlEvent.Query
				if ragQuery == "" {
					logger.Warnf(ctx, "RAG_QUERY decision but no query content, treating as CONTINUE")
					appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
					continue
				}

				// Get library IDs from chatRequest
				var libraryIDs []int64
				var fileIDs []int64
				if len(chatRequest.KnowledgeBaseIDs) > 0 {
					resolvedIDs, err := resolveKnowledgeBaseIDs(agent.Eid, chatRequest.KnowledgeBaseIDs)
					if err != nil {
						logger.Errorf(ctx, "Failed to resolve knowledge base IDs: %v", err)
						appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
						continue
					}
					libraryIDs = resolvedIDs
				} else if len(chatRequest.FileIDs) > 0 {
					resolvedIDs, err := resolveFileIDs(agent.Eid, chatRequest.FileIDs)
					if err != nil {
						logger.Errorf(ctx, "Failed to resolve file IDs: %v", err)
						appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
						continue
					}
					fileIDs = resolvedIDs
				}

				if len(libraryIDs) == 0 && len(fileIDs) == 0 {
					logger.Warnf(ctx, "RAG_QUERY decision but no library/file IDs configured")
					appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
					continue
				}

				// Execute RAG query with retry mechanism
				var sources []rag.SourceReference
				var ragErr error
				var userIDPtr *int64
				userID := config.GetUserId(c)
				if userID > 0 {
					userIDPtr = &userID
				}
				retrievalSpan := executionContext.BeginStage(agentexec.StageRetrieval, map[string]string{
					"turn": strconv.Itoa(turnCount),
				})
				err := common.Retry(ctx, func() error {
					sources, ragErr = ExecuteRAGQuery(ctx, ragQuery, libraryIDs, fileIDs, agent.Eid, userIDPtr, agent, chatRequest.SearchConfig)
					return ragErr
				},
					common.WithMaxRetries(3),
					common.WithInitialDelay(500*time.Millisecond),
					common.WithRetryableFunc(common.IsRetryableError),
				)
				if err != nil {
					retrievalSpan.End(agentexec.StatusFailed, err)
				} else {
					retrievalSpan.End(agentexec.StatusCompleted, nil)
				}

				if err != nil {
					logger.Errorf(ctx, "RAG query failed after retries: %v", err)
					// Add warning message for user
					warningMsg := relay_model.Message{
						Role:    "user",
						Content: "注意：知识库查询暂时不可用，将基于已有信息回答。",
					}
					appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
					chatRequest.Messages = append(chatRequest.Messages, warningMsg)
					continue
				}

				// Task 2.3: Inject RAG results into context for next LLM call
				logger.Infof(ctx, "RAG query returned %d sources, injecting into context", len(sources))

				if len(sources) > 0 {
					// Build context string from sources using standard format
					var contextBuilder strings.Builder
					contextBuilder.WriteString("## 知识库检索结果\n\n")
					contextBuilder.WriteString("以下是与用户问题相关的参考资料，请基于这些内容回答问题：\n\n")
					contextBuilder.WriteString(CreateRetrievalContext(sources))
					appendRAGSourcesForCitationValidation(c, sources)

					// Append the retrieval decision, then the evidence as a user context turn.
					appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
					chatRequest.Messages = appendAgentRAGContext(chatRequest.Messages, contextBuilder.String())
					logger.Infof(ctx, "RAG context injected: %d sources, context length: %d chars", len(sources), contextBuilder.Len())
				} else {
					// No sources found, just append the message
					logger.Warnf(ctx, "RAG query returned no sources, continuing without context")
					appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
				}
				continue

			case DecisionSkillSwitch:
				// Phase 3 Task 3.2: Skill switch logic
				logger.Infof(ctx, "Agent decision: SKILL_SWITCH - switching to new skill")

				// Use the structured control event payload when available.
				targetSkillName := controlEvent.SkillName
				if targetSkillName == "" {
					logger.Warnf(ctx, "SKILL_SWITCH decision but no skill name found, treating as CONTINUE")
					appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
					continue
				}

				// Get skill manager
				skillManager := skill.GetManager()
				var newSkill *skill.Skill
				if messageStatus != nil && messageStatus.SkillSnapshot != nil {
					newSkill = findSkillInSnapshot(messageStatus.SkillSnapshot, targetSkillName)
				}
				if newSkill == nil {
					newSkill = skillManager.GetSkillWithScope(agent.Eid, targetSkillName, buildSkillRunScope(ctx, agent, agent.Eid, ".", requestID))
				}
				if newSkill == nil {
					logger.Warnf(ctx, "Skill '%s' not found in tenant/global lookup for switch, treating as CONTINUE", targetSkillName)
					appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
					continue
				}
				if !isSkillAllowedByPathSet(newSkill, runnableSkillPathSet) {
					logger.Warnf(ctx, "Skill '%s' blocked by current runnable path set, treating as CONTINUE", targetSkillName)
					appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
					continue
				}

				currentSkillName := getCurrentSkillName()

				// Append current message to preserve context
				appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)

				// Update RouterResult with new skill for tool context
				if messageStatus.RouterResult == nil {
					messageStatus.RouterResult = &RouterResult{
						Skill: newSkill,
					}
				} else {
					messageStatus.RouterResult.Skill = newSkill
				}
				executionContext.UpdateSkill(newSkill.Name, newSkill.Path)

				// Rebuild runtime tool set from the new skill instead of appending old tools.
				previousToolCount := len(chatRequest.Tools)
				chatRequest.Tools = buildToolSetForSkill(ctx, newSkill)
				injectGlobalToolsToChatRequest(chatRequest, ctx)

				// Inject skill instruction as system message
				if newSkill.Instruction != "" {
					skillInstructionMsg := relay_model.Message{
						Role:    "system",
						Content: fmt.Sprintf("## 新技能指令: %s\n\n%s", newSkill.Name, newSkill.Instruction),
					}
					chatRequest.Messages = append(chatRequest.Messages, skillInstructionMsg)
				}

				logger.Debugf(ctx, "【技能运行】技能切换完成: from_skill=%s, to_skill=%s, previous_tool_count=%d, current_tool_count=%d",
					currentSkillName, targetSkillName, previousToolCount, len(chatRequest.Tools))
				continue

			default:
				// Unknown decision type - fall through to existing logic
				logger.Warnf(ctx, "Agent decision: unknown type '%s', falling through to tool detection", decision.Decision)
			}
		}

		// === Fallback: No decision or TOOL_CALL - use existing tool detection logic ===
		if len(message.ToolCalls) > 0 {
			toolNames := make([]string, 0, len(message.ToolCalls))
			totalArgsChars := 0
			for _, toolCall := range message.ToolCalls {
				toolNames = append(toolNames, toolCall.Function.Name)
				totalArgsChars += len(toolCallArgumentsToString(toolCall.Function.Arguments))
			}
			logger.Infof(ctx, "LLM returned tool calls: count=%d tools=%v args_chars=%d", len(message.ToolCalls), toolNames, totalArgsChars)
		} else {
			logger.Infof(ctx, "LLM returned no tool calls: content_chars=%d", len(contentStr))
			// Content fallback tool detection (existing logic)
			if contentStr != "" {
				// Prevent infinite loops by checking if the exact same content was already processed
				isDuplicate := false
				if len(chatRequest.Messages) > 0 {
					for i := len(chatRequest.Messages) - 1; i >= 0; i-- {
						msg := chatRequest.Messages[i]
						if msg.Role == "assistant" && msg.Content == contentStr {
							if len(msg.ToolCalls) > 0 {
								isDuplicate = true
								break
							}
						}
					}
				}

				// State Machine Logic: Check if in "Answering Phase"
				isAnsweringPhase := false
				if len(chatRequest.Messages) > 0 {
					lastMsg := chatRequest.Messages[len(chatRequest.Messages)-1]
					logger.Debugf(ctx, "Content Fallback Check - Last Message Role: %s", lastMsg.Role)
					if lastMsg.Role == "tool" {
						isAnsweringPhase = true
					}
				}

				if !isDuplicate {
					if !isAnsweringPhase {
						detectedToolCalls := tools.DetectToolCallsFromContent(contentStr)
						if len(detectedToolCalls) > 0 {
							validDetectedCalls := detectedToolCalls
							if !featureFlags.ToolPipeline {
								validDetectedCalls = filterDuplicateToolCallsFromContent(ctx, getCurrentSkillName(), detectedToolCalls, sessionFileVersions)
							}

							if len(validDetectedCalls) > 0 {
								logger.Infof(ctx, "Detected %d tool calls from content fallback", len(validDetectedCalls))
								message.ToolCalls = validDetectedCalls
								choice.Message.ToolCalls = validDetectedCalls
							}
						}
					} else {
						logger.Infof(ctx, "Skipping content fallback detection in answering phase to prevent hallucination loop")
					}
				} else {
					logger.Warnf(ctx, "Detected duplicate content with potential tool calls, ignoring to prevent loop")
				}
			}
		}

		// Filter duplicate tool calls within this turn.
		if len(message.ToolCalls) > 0 {
			if !featureFlags.ToolPipeline {
				injectedTools := getInjectedToolNames()
				newToolCalls := filterDuplicateToolCallsForTurn(ctx, getCurrentSkillName(), message.ToolCalls, injectedTools, sessionFileVersions)
				message.ToolCalls = newToolCalls
				// Update the choice message to reflect filtered calls
				choice.Message.ToolCalls = newToolCalls
			}
		}
		if len(message.ToolCalls) > 0 && deltaCollector != nil {
			// Standard tool deltas already promote themselves in the collector;
			// this also covers fallback tool calls parsed from ordinary content.
			deltaCollector.PromoteBufferedContentToLLMDelta("agent_tool_calls_parsed")
		}

		if featureFlags.CompletionPolicy {
			completion := decideAgentCompletion(CompletionInput{
				ToolCallCount: len(message.ToolCalls), Content: contentStr,
				EmptyCorrectionAttempted: emptyResponseCorrectionAttempted,
			})
			switch completion.Action {
			case CompletionGenerateFinal:
				emptyResponseCorrectionAttempted = true
				runMetrics.incEmptyResponseCorrection()
				chatRequest.Messages = append(chatRequest.Messages, relay_model.Message{Role: "system", Content: "上一轮没有返回正文，也没有返回工具调用。请继续完成当前任务：需要工具时返回合法 tool_call；已完成时返回非空最终回答。"})
				logger.Warnf(ctx, "【技能运行】Completion Policy: requesting one empty-response correction: turn=%d", turnCount)
				continue
			case CompletionFail:
				loopStop = &agentLoopStop{Code: "empty_assistant_response", Message: "模型连续返回空响应，无法生成最终答复。"}
				runMetrics.fail("empty_assistant_response")
				break agentLoop
			}
		}

		// 5. Check for Tool Calls
		if len(message.ToolCalls) > 0 {
			if postOutputToolBudget.ShouldStop(len(sessionOutputFiles) > 0) {
				loopStop = &agentLoopStop{
					Code:    agentLoopStopNoProgress,
					Message: "交付文件已经生成，额外校验已执行或失败，已停止继续调用工具并返回当前结果。",
				}
				logger.Warnf(ctx, "【技能运行】交付文件生成后触发工具预算硬熔断: request_id=%s, turn=%d, skill=%s, session_file_count=%d",
					requestID, turnCount, getCurrentSkillName(), len(sessionOutputFiles))
				break agentLoop
			}
			logger.Infof(ctx, "Agent detected %d tool calls", len(message.ToolCalls))
			if content, ok := message.Content.(string); ok {
				sanitizedContent := sanitizeAssistantContentForToolCalls(content)
				if sanitizedContent != content {
					logger.Debugf(ctx, "Sanitized assistant content for tool calls: original_chars=%d, sanitized_chars=%d",
						len(content), len(sanitizedContent))
				}
				message.Content = sanitizedContent
				choice.Message.Content = sanitizedContent
			}

			suppressGenericToolSteps := knowledgeToolRuntime != nil && areAllKnowledgeRetrievalToolCalls(message.ToolCalls)
			// Notify client (if streaming)
			if chatRequest.Stream && !suppressGenericToolSteps {
				// Send tool execution start step with skill name
				skillDisplayName := getCurrentSkillName()
				if skillDisplayName == "" {
					skillDisplayName = "工具"
				}
				messageStatus.StepSender.SendStartStep(STEP_TOOL_EXECUTION, fmt.Sprintf("正在执行 %s...", skillDisplayName), map[string]interface{}{
					"tool_calls": message.ToolCalls,
					"skill_name": skillDisplayName,
				})

				// Keep compatible with existing process step
				// sendToolProcessingStep(c, messageStatus.RequestId, message.ToolCalls)
			}

			// Append Assistant Message with Tool Calls
			// Append assistant message
			appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
			logger.Debugf(ctx, "Appended Assistant Message. Total messages: %d", len(chatRequest.Messages))

			// Execute Tools
			// 本次工具执行生成的文件
			var turnOutputFiles []*model.UploadFile
			var repeatedToolFailureHint string
			var turnHasReadOnlyTool bool
			var turnHasMutatingTool bool
			var turnOutcome agentToolTurnOutcome
			var completionOutcome toolCompletionOutcome
			var pipelinePreflight agentcore.ToolPolicy
			if featureFlags.ToolPipeline {
				pipelinePreflight = newRelayToolPreflightPolicy(getCurrentSkillName(), getInjectedToolNames(), sessionFileVersions, runMetrics.incToolDedupHit)
			}

			var preExecutedKnowledge []preExecutedKnowledgeToolResult
			if len(message.ToolCalls) > 1 && knowledgeToolRuntime != nil && areAllKnowledgeRetrievalToolCalls(message.ToolCalls) {
				preExecutedKnowledge = executeKnowledgeToolCallsConcurrently(ctx, message.ToolCalls, knowledgeToolRuntime)
			}
			var turnHasKnowledgeTool bool

			for toolCallIndex, toolCall := range message.ToolCalls {
				if isKnowledgeRetrievalToolName(toolCall.Function.Name) {
					turnHasKnowledgeTool = true
				}
				runMetrics.incToolCall()
				functionName := toolCall.Function.Name
				argsStr := toolCall.Function.Arguments
				toolStartTime := time.Now()
				toolStatus := model.ToolCallStatusSuccess
				toolErrorMsg := ""
				toolCallRecordID := int64(0)
				knowledgeRoundsBefore := int64(0)
				if rt, ok := knowledgeToolRuntime.(*relayKnowledgeToolRuntime); ok && rt != nil {
					knowledgeRoundsBefore = rt.SearchRounds()
				}

				logger.Debugf(ctx, "【工具执行】开始执行工具: turn=%d, skill=%s, tool=%s", turnCount, getCurrentSkillName(), functionName)
				if isReadOnlyRelayToolName(functionName) {
					turnHasReadOnlyTool = true
				}
				if isMutatingRelayToolName(functionName) {
					turnHasMutatingTool = true
				}

				var argsStrString string
				if s, ok := argsStr.(string); ok {
					argsStrString = s
				} else {
					// Handle non-string arguments (e.g. if already parsed map)
					bytes, _ := json.Marshal(argsStr)
					argsStrString = string(bytes)
				}
				logger.Debugf(ctx, "【工具执行】工具参数摘要: turn=%d, skill=%s, tool=%s, args_chars=%d", turnCount, getCurrentSkillName(), functionName, len(argsStrString))
				if stop := loopSafety.ObserveToolCall(functionName, argsStrString); stop != nil {
					loopStop = stop
					logger.Warnf(ctx, "【技能运行】触发工具调用硬熔断: request_id=%s, turn=%d, code=%s, detail=%s",
						requestID, turnCount, stop.Code, stop.Message)
					appendUnexecutedToolResultMessages(&chatRequest.Messages, message.ToolCalls[toolCallIndex:], stop.Message, featureFlags.UnifiedToolResult)
					break
				}

				if messageID := getCurrentMessageID(); messageID > 0 {
					channelID := int64(0)
					if executionChannel != nil {
						channelID = executionChannel.ChannelID
					}
					toolCallRecord := &model.MessageToolCall{
						Eid:          agent.Eid,
						MessageID:    messageID,
						TurnNumber:   turnCount,
						ToolName:     functionName,
						ToolCallID:   toolCall.Id,
						FunctionName: functionName,
						Arguments:    argsStrString,
						Status:       model.ToolCallStatusRunning,
						SkillName:    getCurrentSkillName(),
						ChannelID:    channelID,
						ModelName:    requestModel,
					}
					if err := model.CreateMessageToolCall(toolCallRecord); err != nil {
						logger.Warnf(ctx, "【工具执行】创建工具调用记录失败: turn=%d, skill=%s, tool=%s, err=%v",
							turnCount, getCurrentSkillName(), functionName, err)
					} else {
						toolCallRecordID = toolCallRecord.ID
					}
				}

				updateToolCallRecord := func(output string) {
					if toolCallRecordID <= 0 {
						return
					}
					if err := model.UpdateMessageToolCallResult(toolCallRecordID, toolStatus, output, toolErrorMsg, time.Since(toolStartTime).Milliseconds()); err != nil {
						logger.Warnf(ctx, "【工具执行】更新工具调用记录失败: turn=%d, skill=%s, tool=%s, record_id=%d, err=%v",
							turnCount, getCurrentSkillName(), functionName, toolCallRecordID, err)
					}
				}

				var output string
				var llmOutput string
				resultExitCode := 0
				toolSpan := executionContext.BeginStage(agentexec.StageTool, map[string]string{
					"tool": functionName,
					"turn": strconv.Itoa(turnCount),
				})
				args, err := tools.ParseToolArguments(argsStrString)
				if err != nil {
					runMetrics.incToolArgumentInvalid()
				}
				// Gray-1 rolls out argument compatibility before the Tool Pipeline.
				// Apply it directly here so this independent flag does not route an
				// otherwise legacy execution through the pipeline.
				if err == nil && featureFlags.ArgumentAdapter {
					adapterCall := &agentcore.ToolCallContext{FunctionName: functionName, ArgsParsed: args}
					if adapterErr := adaptRelayToolArgumentsWithEditFlags(adapterCall, featureFlags.EditV2, featureFlags.EditBatch, true); adapterErr != nil {
						err = adapterErr
						runMetrics.incToolArgumentInvalid()
					}
				}
				var schemaDecision *agentcore.BeforeToolDecision
				if err == nil {
					decision := relayToolSchemaValidatorPolicy().Before(ctx, &agentcore.ToolCallContext{
						FunctionName: functionName, ArgsRaw: argsStrString, ArgsParsed: args,
					})
					if decision.Block || decision.Skip {
						schemaDecision = &decision
						runMetrics.incToolArgumentInvalid()
					}
				}
				oversizedWriteRecovered := false
				if schemaDecision != nil {
					logger.Warnf(ctx, "【技能运行】工具参数 Schema 校验失败: turn=%d, skill=%s, tool=%s, code=%s",
						turnCount, getCurrentSkillName(), functionName, schemaDecision.Code)
					validationResult := &agentcore.ToolExecutionResult{
						OK: false, Code: schemaDecision.Code, Output: schemaDecision.Content, ExitCode: -1, Meta: schemaDecision.Meta,
					}
					output = schemaDecision.Content
					if featureFlags.UnifiedToolResult {
						llmOutput = agentcore.MarshalToolResultEnvelope(validationResult, toolOutputDefaultMaxCharsForLLM)
					} else {
						llmOutput = buildToolExecutionFailureLLMOutput(functionName, schemaDecision.Content, nil)
					}
					resultExitCode = -1
					toolStatus = model.ToolCallStatusFailed
					toolErrorMsg = schemaDecision.Content
				} else if err != nil && shouldUseRelayToolPipeline(featureFlags) {
					var parsePolicies []agentcore.ToolPolicy
					if pipelinePreflight != nil {
						parsePolicies = append(parsePolicies, pipelinePreflight)
					}
					pipelineExecution := executeRelayToolPipeline(ctx, &agentcore.ToolCallContext{
						RunID:        runID,
						Turn:         turnCount,
						SkillName:    getCurrentSkillName(),
						ToolCallID:   toolCall.Id,
						FunctionName: functionName,
						ArgsRaw:      argsStrString,
						ParseErr:     err,
						UsageCount:   toolUsageCount[functionName],
						FailureCount: toolFailureCount[functionName],
					}, func(context.Context, map[string]interface{}) (*tools.ToolResult, error) {
						return nil, fmt.Errorf("invalid tool arguments reached executor")
					}, parsePolicies...)
					output = pipelineExecution.Result.Output
					if featureFlags.UnifiedToolResult {
						llmOutput = agentcore.MarshalToolResultEnvelope(pipelineExecution.Result, toolOutputDefaultMaxCharsForLLM)
					} else {
						llmOutput = buildToolArgParseFailureLLMOutput(functionName, argsStrString, err)
					}
					resultExitCode = -1
					toolStatus = model.ToolCallStatusFailed
					toolErrorMsg = err.Error()
				} else if err != nil {
					logger.Warnf(ctx, "【工具执行】工具参数解析失败: turn=%d, skill=%s, tool=%s, err=%v", turnCount, getCurrentSkillName(), functionName, err)
					output = "参数解析失败，请检查工具调用格式"
					if isWriteLikeTool(functionName) && strings.Contains(strings.ToLower(err.Error()), "unexpected end") {
						output = "写入参数未完整生成，正在切换为分块写入重试"
					}
					llmOutput = buildToolArgParseFailureLLMOutput(functionName, argsStrString, err)
					resultExitCode = -1
					toolStatus = model.ToolCallStatusFailed
					toolErrorMsg = err.Error()
				} else if isWriteLikeTool(functionName) && len(argsStrString) > maxWriteFileArgsChars && !shouldAutoRecoverLargeWriteLikeCall(functionName, len(argsStrString), args) {
					runMetrics.incToolArgumentInvalid()
					err := fmt.Errorf("tool arguments too large: %d > %d chars", len(argsStrString), maxWriteFileArgsChars)
					logger.Warnf(ctx, "【工具执行】工具参数超限: turn=%d, skill=%s, tool=%s, args_chars=%d, max_allowed=%d",
						turnCount, getCurrentSkillName(), functionName, len(argsStrString), maxWriteFileArgsChars)
					output = fmt.Sprintf("参数过长，已拒绝执行（%d > %d）", len(argsStrString), maxWriteFileArgsChars)
					llmOutput = buildToolArgTooLargeLLMOutput(functionName, len(argsStrString), maxWriteFileArgsChars, argsStrString)
					resultExitCode = -1
					toolStatus = model.ToolCallStatusFailed
					toolErrorMsg = err.Error()
				} else {
					if shouldAutoRecoverLargeWriteLikeCall(functionName, len(argsStrString), args) {
						oversizedWriteRecovered = true
						logger.Warnf(ctx, "【工具执行】大参数写入触发自动接管: turn=%d, skill=%s, tool=%s, args_chars=%d, write_content_chars=%d, max_allowed=%d",
							turnCount, getCurrentSkillName(), functionName, len(argsStrString), writeLikeContentLength(args), maxWriteFileArgsChars)
					}

					toolCtx := buildSkillToolContext(ctx, messageStatus, conversationSandboxID, toolSessionID, agent.Eid, agent.AgentID, config.GetUserId(c))
					toolCtx = tools.WithWebSearchHandler(toolCtx, newRelayWebSearchHandler(c, agent, chatRequest, messageStatus))
					toolCtx = tools.WithEmailHandler(toolCtx, newRelayEmailHandler(c))
					if knowledgeToolRuntime != nil {
						toolCtx = tools.WithKnowledgeToolRuntime(toolCtx, knowledgeToolRuntime)
					}

					toolCtx = tools.WithAgentSuccessRateFeatureFlags(toolCtx, tools.AgentSuccessRateFeatureFlags{
						Enabled: featureFlags.EnhancementsEnabled, ReadContinuation: featureFlags.ReadContinuation,
						EditV2: featureFlags.EditV2, EditNormalizedMatch: featureFlags.EditNormalizedMatch,
						EditBatch: featureFlags.EditBatch, ShellOutputV2: featureFlags.ShellOutputV2,
					})
					if messageStatus != nil && len(messageStatus.UploadedFiles) > 0 {
						logger.Infof(ctx, "Injected %d uploaded files to tool context", len(messageStatus.UploadedFiles))
					}

					// Keep the legacy executor as the sole implementation of side
					// effects. When the pipeline flag is enabled it is invoked via the
					// adapter, preserving the raw result for the existing SSE and file
					// persistence paths below.
					executeParsedTool := func(executionCtx context.Context, parsedArgs map[string]interface{}) (*tools.ToolResult, error) {
						if preExecutedKnowledge != nil && toolCallIndex < len(preExecutedKnowledge) {
							pre := preExecutedKnowledge[toolCallIndex]
							return pre.result, pre.err
						}
						if oversizedWriteRecovered {
							path, _ := parsedArgs["path"].(string)
							content, _ := parsedArgs["content"].(string)
							seedCtx := context.WithValue(executionCtx, tools.RuntimeSeedFilesKey, map[string]string{path: content})
							seedResult, seedErr := tools.ExecuteToolWithResult(seedCtx, "run_shell", map[string]interface{}{"command": ":"})
							if seedErr != nil {
								return nil, seedErr
							}
							return &tools.ToolResult{
								Output:      fmt.Sprintf("Wrote %d bytes to %s", len(content), path),
								Stderr:      seedResult.Stderr,
								ExitCode:    seedResult.ExitCode,
								OutputFiles: seedResult.OutputFiles,
							}, nil
						}
						if chatRequest.Stream {
							handler := func(event tools.SandboxStreamEvent) {
								handleSandboxStreamEvent(c, messageStatus.RequestId, event, toolCall.Id, functionName)
							}
							return tools.ExecuteToolStream(executionCtx, functionName, parsedArgs, handler)
						}
						return tools.ExecuteToolWithResult(executionCtx, functionName, parsedArgs)
					}

					var toolResult *tools.ToolResult
					var pipelineResult *agentcore.ToolExecutionResult
					if shouldUseRelayToolPipeline(featureFlags) {
						var pipelinePolicies []agentcore.ToolPolicy
						if featureFlags.ArgumentAdapter {
							pipelinePolicies = append(pipelinePolicies, relayToolArgumentAliasPolicy{
								hasFeatureSnapshot: true, editV2Enabled: featureFlags.EditV2, editBatchEnabled: featureFlags.EditBatch,
							})
						}
						// Argument aliases and safe scalar coercions must run before
						// schema validation, matching Pi's prepareArguments -> validate
						// order. The schema check itself is always-on for execution.
						pipelinePolicies = append(pipelinePolicies, relayToolSchemaValidatorPolicy())
						if featureFlags.ToolInputGuard {
							pipelinePolicies = append(pipelinePolicies, relayToolInputGuardOnlyPolicies()...)
						}
						if pipelinePreflight != nil {
							pipelinePolicies = append(pipelinePolicies, pipelinePreflight)
						}
						pipelineExecution := executeRelayToolPipeline(toolCtx, &agentcore.ToolCallContext{
							RunID:        runID,
							Turn:         turnCount,
							SkillName:    getCurrentSkillName(),
							ToolCallID:   toolCall.Id,
							FunctionName: functionName,
							ArgsRaw:      argsStrString,
							ArgsParsed:   args,
							UsageCount:   toolUsageCount[functionName],
							FailureCount: toolFailureCount[functionName],
						}, executeParsedTool, pipelinePolicies...)
						toolResult = pipelineExecution.ToolResult
						pipelineResult = pipelineExecution.Result
						if pipelineExecution.Result != nil {
							err = pipelineExecution.Result.Err
							if err == nil && toolResult == nil && !pipelineExecution.Result.OK {
								err = fmt.Errorf("%s", pipelineExecution.Result.Code)
								output = pipelineExecution.Result.Output
							}
						}
					} else {
						toolResult, err = executeParsedTool(toolCtx, args)
					}
					if err != nil {
						logger.Errorf(ctx, "【工具执行】工具执行失败: turn=%d, skill=%s, tool=%s, err=%v", turnCount, getCurrentSkillName(), functionName, err)
						if featureFlags.UnifiedToolResult && pipelineResult != nil {
							output = pipelineResult.Output
							llmOutput = agentcore.MarshalToolResultEnvelope(pipelineResult, toolOutputDefaultMaxCharsForLLM)
							if envelope := agentcore.BuildToolResultEnvelope(pipelineResult, toolOutputDefaultMaxCharsForLLM); envelope.Meta["truncated"] == true {
								runMetrics.incToolResultTruncated()
							}
						} else {
							output = fmt.Sprintf("Error executing tool: %v", err)
							llmOutput = buildToolExecutionFailureLLMOutput(functionName, output, err)
						}
						resultExitCode = -1
						toolStatus = model.ToolCallStatusFailed
						toolErrorMsg = err.Error()
					} else {
						output = toolResult.Output
						if knowledgeToolRuntime != nil && isKnowledgePreview(functionName, output) {
							// 已按证据分配输入预算，不能再按通用工具的字节上限裁掉中间分片。
							llmOutput = output
							if featureFlags.UnifiedToolResult && pipelineResult != nil {
								llmOutput = agentcore.MarshalToolResultEnvelope(pipelineResult, 0)
							}
						} else if featureFlags.UnifiedToolResult && pipelineResult != nil {
							llmOutput = agentcore.MarshalToolResultEnvelope(pipelineResult, toolOutputDefaultMaxCharsForLLM)
							if envelope := agentcore.BuildToolResultEnvelope(pipelineResult, toolOutputDefaultMaxCharsForLLM); envelope.Meta["truncated"] == true {
								runMetrics.incToolResultTruncated()
							}
						} else {
							llmOutput = sanitizeToolOutputForLLM(functionName, toolResult.Output)
						}
						resultExitCode = toolResult.ExitCode
						if oversizedWriteRecovered {
							path, _ := args["path"].(string)
							content, _ := args["content"].(string)
							llmPayload := map[string]interface{}{
								"__tool_result__": "WRITE_FILE_VIA_RUNTIME_SEED",
								"__tool_name__":   functionName,
								"__path__":        path,
								"__bytes__":       len(content),
								"__message__":     "Oversized write payload was materialized via runtime seed file injection.",
							}
							if encoded, marshalErr := json.Marshal(llmPayload); marshalErr == nil {
								llmOutput = string(encoded)
							}
						}
						logger.Debugf(ctx, "【工具执行】工具执行完成: turn=%d, skill=%s, tool=%s, output_chars=%d, llm_output_chars=%d, output_file_count=%d",
							turnCount, getCurrentSkillName(), functionName, len(output), len(llmOutput), len(toolResult.OutputFiles))
						if output != llmOutput {
							logger.Debugf(ctx, "【工具执行】裁剪工具结果用于LLM: turn=%d, skill=%s, tool=%s, raw_chars=%d, llm_chars=%d",
								turnCount, getCurrentSkillName(), functionName, len(output), len(llmOutput))
						}
						if isSandboxRuntimeToolName(functionName) && toolResult.ExitCode != 0 {
							llmOutput = buildToolExecutionFailureLLMOutput(functionName, output, nil)
							toolStatus = model.ToolCallStatusFailed
							toolErrorMsg = fmt.Sprintf("exit_code=%d", toolResult.ExitCode)
						}
						toolUsageCount[functionName]++
						recordSessionFileMutation(sessionFileVersions, functionName, args)

						// 保存 AI 上传文件
						if len(toolResult.OutputFiles) > 0 {
							dedupedOutputFiles, skippedNames := filterNewSandboxOutputFilesByFingerprint(seenOutputFileFingerprints, toolResult.OutputFiles)
							fileNames := make([]string, 0, len(dedupedOutputFiles))
							for _, outputFile := range dedupedOutputFiles {
								fileNames = append(fileNames, outputFile.FileName)
								// 研究技能把结构化结果写进沙箱 output/*.json；聊天答复可能被
								// token 上限截断，这里把完整 JSON 通过共用 Context 交给 runner。
								if isResearchSkillRun(agent.AgentUsage, getCurrentSkillName()) && isResearchResultFileName(outputFile.FileName) {
									decoded, decodeErr := base64.StdEncoding.DecodeString(strings.TrimSpace(outputFile.Content))
									if decodeErr == nil {
										setResearchResultJSON(c, outputFile.FileName, string(decoded))
										logger.Infof(ctx, "【技能运行】研究 Agent 已写入交付文件：已接收（技能%s，文件%s，%d字节）",
											getCurrentSkillName(), outputFile.FileName, len(decoded))
									}
								}
							}
							if len(skippedNames) > 0 {
								logger.Debugf(ctx, "【沙盒】跳过重复输出文件: turn=%d, skill=%s, skipped_count=%d, file_names=%v",
									turnCount, getCurrentSkillName(), len(skippedNames), skippedNames)
							}
							if len(dedupedOutputFiles) == 0 {
								logger.Infof(ctx, "No new output files from tool after dedupe: %s", functionName)
							} else {
								logger.Debugf(ctx, "【工具执行】工具产出文件摘要: turn=%d, skill=%s, tool=%s, file_count=%d, file_names=%v",
									turnCount, getCurrentSkillName(), functionName, len(dedupedOutputFiles), fileNames)
								// 获取 master message ID
								messageID := getCurrentMessageID()

								if messageID > 0 {
									fileStorageManager := tools.GetFileStorageManager()
									eid := config.GetEID(c)
									userID := config.GetUserId(c)
									savedFiles, saveErr := fileStorageManager.SaveAIUploadFiles(ctx, messageID, eid, userID, dedupedOutputFiles)
									if saveErr != nil {
										logger.Errorf(ctx, "Failed to save AI upload files: %v", saveErr)
									} else {
										turnOutputFiles = mergeAIUploadFilesKeepLast(turnOutputFiles, savedFiles...)
										savedNames := make([]string, 0, len(savedFiles))
										for _, savedFile := range savedFiles {
											savedNames = append(savedNames, savedFile.FileName)
										}
										logger.Debugf(ctx, "【沙盒】本轮 AI 上传文件已落库: turn=%d, skill=%s, message_id=%d, saved_count=%d, file_names=%v",
											turnCount, getCurrentSkillName(), messageID, len(savedFiles), savedNames)
									}
								} else {
									logger.Warnf(ctx, "No master message ID found, skipping file save")
								}
							}
						} else {
							logger.Infof(ctx, "No output files from tool: %s", functionName)
						}
					}
				}
				chatdebug.RecordTool(ctx, functionName, args, output, time.Since(toolStartTime).Milliseconds(), err)
				if toolStatus == model.ToolCallStatusFailed || resultExitCode != 0 || err != nil {
					failureCategory, categoryCount := recordRepeatedSandboxToolFailure(
						toolFailureCount,
						toolFailureCategoryCount,
						&repeatedToolFailureHint,
						functionName,
						argsStrString,
						output,
						err,
					)
					if categoryCount >= maxSameToolFailureCategoryAttempts && loopStop == nil {
						loopStop = &agentLoopStop{
							Code:    agentLoopStopConsecutiveFailures,
							Message: fmt.Sprintf("工具 %s 已累计 %d 次触发同类失败（%s），已停止继续重试。", functionName, categoryCount, failureCategory),
						}
						logger.Warnf(ctx, "【技能运行】触发同类工具失败硬熔断: request_id=%s, turn=%d, tool=%s, category=%s, category_count=%d",
							requestID, turnCount, functionName, failureCategory, categoryCount)
					}
				} else {
					resetSandboxToolFailureCategoryCount(toolFailureCategoryCount, functionName)
				}
				if hint := toolLoopState.ObserveToolResult(functionName, llmOutput, resultExitCode); hint != "" && repeatedToolLoopHint == "" {
					repeatedToolLoopHint = hint
				}
				if toolStatus == model.ToolCallStatusFailed || resultExitCode != 0 || err != nil {
					spanErr := err
					if spanErr == nil {
						spanErr = fmt.Errorf("tool exit code %d", resultExitCode)
					}
					toolSpan.End(agentexec.StatusFailed, spanErr)
				} else {
					toolSpan.End(agentexec.StatusCompleted, nil)
				}
				executionSignal := agentToolExecutionSignal{
					FunctionName: functionName,
					ArgsString:   argsStrString,
					Status:       toolStatus,
					ExitCode:     resultExitCode,
					LLMOutput:    llmOutput,
				}
				turnOutcome.Observe(executionSignal)
				completionOutcome.Observe(runtimeToolCompletionMode(getCurrentSkillName(), functionName), !isFailedToolExecutionSignal(executionSignal), output)
				if loopStop == nil {
					if stop := loopSafety.ObserveToolResult(!isFailedToolExecutionSignal(executionSignal)); stop != nil {
						loopStop = stop
						logger.Warnf(ctx, "【技能运行】触发工具失败硬熔断: request_id=%s, turn=%d, code=%s, detail=%s",
							requestID, turnCount, stop.Code, stop.Message)
					}
				}

				// Send tool result step immediately
				if chatRequest.Stream && !suppressGenericToolSteps {
					skillDisplayName := getCurrentSkillName()
					if skillDisplayName == "" {
						skillDisplayName = "工具"
					}
					stepResult, resultTruncated := compactToolResultPreview(output)
					toolResultStep := ProcessStep{
						StepCode: "tool_result",
						Name:     fmt.Sprintf("%s 执行结果", skillDisplayName),
						Status:   "completed",
						Message:  fmt.Sprintf("%s 执行完成", skillDisplayName),
						Data: map[string]interface{}{
							"tool_call_id":     toolCall.Id,
							"function_name":    functionName,
							"skill_name":       skillDisplayName,
							"result":           stepResult,
							"result_truncated": resultTruncated,
						},
						Timestamp: time.Now().Unix(),
					}
					if err := sendProcessStep(c, messageStatus.RequestId, toolResultStep); err != nil {
						logger.Warnf(ctx, "Failed to send tool result step: %v", err)
					} else {
						recordProcessStepForHistory(ctx, config.GetEID(c), messageStatus, messageStatus.RequestId, toolResultStep)
					}
				} else if chatRequest.Stream && suppressGenericToolSteps && (toolStatus == model.ToolCallStatusFailed || resultExitCode != 0 || err != nil) {
					// 若知识工具在参数校验或分发层即失败（未进入 runtime 发出步骤），主动补发一条可见的失败步骤，避免静默吞掉失败原因。
					runtimeEmittedStep := false
					if preExecutedKnowledge != nil {
						runtimeEmittedStep = true
					} else if rt, ok := knowledgeToolRuntime.(*relayKnowledgeToolRuntime); ok && rt != nil && rt.SearchRounds() > knowledgeRoundsBefore {
						runtimeEmittedStep = true
					}
					if !runtimeEmittedStep && messageStatus != nil && messageStatus.StepSender != nil {
						errDetail := strings.TrimSpace(toolErrorMsg)
						if errDetail == "" && err != nil {
							errDetail = err.Error()
						}
						if errDetail == "" {
							errDetail = strings.TrimSpace(output)
						}
						if errDetail == "" {
							errDetail = fmt.Sprintf("工具 %s 执行失败", functionName)
						}
						stepCode := STEP_KNOWLEDGE_SEARCH
						stepTitle := fmt.Sprintf("检索工具 %s 执行失败", functionName)
						if functionName == "read_document_section" {
							stepCode = STEP_DOCUMENT_READ
							stepTitle = "文档精读执行失败"
						}
						messageStatus.StepSender.SendEndStep(stepCode, stepTitle, map[string]interface{}{
							"call_id":       fmt.Sprintf("kb_err_%s", toolCall.Id),
							"tool_name":     functionName,
							"hit_count":     0,
							"error_count":   1,
							"search_errors": []string{errDetail},
							"error":         errDetail,
						})
					}
				}

				// Append Tool Message
				toolMsg := relay_model.Message{
					Role:       "tool",
					Content:    llmOutput,
					ToolCallId: toolCall.Id,
					Name:       &functionName,
				}
				chatRequest.Messages = append(chatRequest.Messages, toolMsg)
				logger.Debugf(ctx, "【工具执行】工具结果已写回上下文: turn=%d, skill=%s, tool=%s, tool_call_id=%s, output_chars=%d, llm_output_chars=%d",
					turnCount, getCurrentSkillName(), functionName, toolCall.Id, len(output), len(llmOutput))
				logger.Debugf(ctx, "Appended Tool Message. Total messages: %d. ToolCallID: %s", len(chatRequest.Messages), toolCall.Id)
				updateToolCallRecord(output)
				if loopStop != nil {
					appendUnexecutedToolResultMessages(&chatRequest.Messages, message.ToolCalls[toolCallIndex+1:], loopStop.Message, featureFlags.UnifiedToolResult)
					break
				}
			}

			if chatRequest.Stream && !suppressGenericToolSteps {
				skillDisplayName := getCurrentSkillName()
				if skillDisplayName == "" {
					skillDisplayName = "工具"
				}
				messageStatus.StepSender.SendEndStep(STEP_TOOL_EXECUTION, fmt.Sprintf("%s 调用完成", skillDisplayName), nil)
			}

			// Loop continues
			logger.Debugf(ctx, "【技能运行】合并本轮输出文件: turn=%d, skill=%s, turn_file_count=%d, session_file_count_before=%d",
				turnCount, getCurrentSkillName(), len(turnOutputFiles), len(sessionOutputFiles))
			if len(turnOutputFiles) > 0 {
				turnOutcome.ObserveOutputFiles(len(turnOutputFiles))
				sessionOutputFiles = mergeAIUploadFilesKeepLast(sessionOutputFiles, turnOutputFiles...)
				sessionNames := make([]string, 0, len(sessionOutputFiles))
				for _, sessionFile := range sessionOutputFiles {
					sessionNames = append(sessionNames, sessionFile.FileName)
				}
				logger.Debugf(ctx, "【技能运行】会话输出文件汇总: turn=%d, skill=%s, session_file_count_after=%d, file_names=%v",
					turnCount, getCurrentSkillName(), len(sessionOutputFiles), sessionNames)
				chatRequest.Messages = append(chatRequest.Messages, relay_model.Message{
					Role:    "system",
					Content: "System Note: 已生成新的用户交付文件。现在进入收尾阶段：最多执行一次必要且有针对性的校验；如果校验依赖不可用的环境组件，请直接说明限制并返回最终答案，不要反复安装依赖或重试相同失败。",
				})
			}

			if !isAgenticRAGMode && shouldInjectReadOnlyStreakHint(agent.AgentUsage, getCurrentSkillName()) {
				if hint := toolLoopState.ObserveTurn(turnHasReadOnlyTool, turnHasMutatingTool, len(turnOutputFiles) > 0); hint != "" && repeatedToolLoopHint == "" {
					repeatedToolLoopHint = hint
				}
			}
			if isAgenticRAGMode && turnHasKnowledgeTool {
				knowledgeSearchTurns++
				if knowledgeSearchTurns >= maxKnowledgeSearchTurns {
					sourceCount := 0
					if reg := getRequestSourceRegistryIfPresent(c); reg != nil {
						sourceCount = reg.Count()
					}
					if sourceCount == 0 && !isAgenticOptionalMode {
						action, payload := evaluateAgenticOutOfRangeAction(agent, messageStatus, agenticAttachmentTypes, 0)
						if action == "fixed" {
							if messageStatus != nil && messageStatus.StepSender != nil {
								messageStatus.StepSender.SendOutOfRangeReply()
							}
							handleOutOfRangeReply(c, chatRequest, agent, payload, requestID, relayMode, messageStatus)
							runFinalizer.Finalize(model.AgentRunStatusCompleted, "", "")
							return
						}
						if action == "continue" && payload != "" && !outOfRangeContinueApplied {
							outOfRangeContinueApplied = true
							applyOutOfRangeContinuePrompt(chatRequest, payload)
							logger.Infof(ctx, "【Agentic检索】无证据触发超纲继续生成模式，已注入兜底提示词")
						}
					}
					finalAnswerOnly = true
					nextStreamPhase = agentStreamPhaseAnswering
					chatRequest.Messages = append(chatRequest.Messages, relay_model.Message{
						Role:    "system",
						Content: "System Note: 已收集足够轮次的检索资料，请不要再调用检索工具，直接基于已获取的 [Source:x-y] 证据给出完整准确的最终回答；缺少关键条件时指出需核实的事实，避免描述检索过程。",
					})
					logger.Infof(ctx, "【Agentic检索】达到检索轮次上限，切换至最终答复阶段：request_id=%s, rounds=%d", requestID, knowledgeSearchTurns)
				}
			}
			hadRetryHint := false
			if repeatedToolFailureHint != "" {
				hadRetryHint = true
				if !finalAnswerOnly {
					chatRequest.Messages = append(chatRequest.Messages, relay_model.Message{
						Role:    "system",
						Content: repeatedToolFailureHint,
					})
					logger.Warnf(ctx, "Injected repeated sandbox tool failure hint: %s", repeatedToolFailureHint)
				}
			}
			if repeatedToolLoopHint != "" {
				hadRetryHint = true
				if !finalAnswerOnly {
					chatRequest.Messages = append(chatRequest.Messages, relay_model.Message{
						Role:    "system",
						Content: repeatedToolLoopHint,
					})
					logger.Warnf(ctx, "Injected repeated tool loop hint: %s", repeatedToolLoopHint)
				}
				// 单轮生效，消费后清空，防止后续所有轮次被永久锁定在 planning 阶段或重复注入。
				repeatedToolLoopHint = ""
			}
			if featureFlags.CompletionPolicy {
				switch completionOutcome.Mode() {
				case ToolCompletionTerminal:
					terminalCompletion = true
					lastVisibleAssistantContent = strings.TrimSpace(completionOutcome.terminalResult)
					if lastVisibleAssistantContent == "" {
						lastVisibleAssistantContent = "操作已完成。"
					}
					loopStop = &agentLoopStop{}
					logger.Infof(ctx, "【技能运行】Completion Policy: terminal tool result completes run: turn=%d", turnCount)
				case ToolCompletionFinalize:
					finalAnswerOnly = true
					logger.Infof(ctx, "【技能运行】Completion Policy: tool success requires final answer: turn=%d", turnCount)
				}
			}
			nextStreamPhase = resolveNextAgentStreamPhase(turnOutcome, isAgenticRAGMode, finalAnswerOnly, len(sessionOutputFiles) > 0, hadRetryHint)
			logger.Debugf(ctx, "【技能运行】下一轮流式阶段: turn=%d, skill=%s, next_stream_phase=%s",
				turnCount, getCurrentSkillName(), nextStreamPhase)
			if loopStop != nil {
				break agentLoop
			}
		} else {
			// Agentic 深度轨在正式输出终答前检查超纲策略（基于共享引用注册表是否命中证据）；
			// WorkAI 按需知识检索模式不强制触发超纲拒答，允许模型按需直接作答或说明检索结果。
			if isAgenticRAGMode && !isAgenticOptionalMode && !hasAgenticAnswerOutputStarted(c, deltaCollector) {
				sourceCount := 0
				if reg := getRequestSourceRegistryIfPresent(c); reg != nil {
					sourceCount = reg.Count()
				}
				if sourceCount == 0 {
					action, payload := evaluateAgenticOutOfRangeAction(agent, messageStatus, agenticAttachmentTypes, 0)
					if action == "fixed" {
						if messageStatus != nil && messageStatus.StepSender != nil {
							messageStatus.StepSender.SendOutOfRangeReply()
						}
						handleOutOfRangeReply(c, chatRequest, agent, payload, requestID, relayMode, messageStatus)
						runFinalizer.Finalize(model.AgentRunStatusCompleted, "", "")
						return
					}
					if action == "continue" && payload != "" && !outOfRangeContinueApplied {
						outOfRangeContinueApplied = true
						applyOutOfRangeContinuePrompt(chatRequest, payload)
						finalAnswerOnly = true
						nextStreamPhase = agentStreamPhaseAnswering
						logger.Infof(ctx, "【Agentic检索】无证据触发超纲继续生成模式，切入最终答复轮次：request_id=%s", requestID)
						continue
					}
				}
			}
			// No tool calls -> Final Answer (default DONE behavior)
			// 研究运行：正文即交付，暂存合法报告作为兜底（不受轮次阶段限制）。
			captureResearchChatDelivery(ctx, c, agent.AgentUsage, getCurrentSkillName(), contentStr)
			// Agentic RAG 模式采用“短前缀试探缓冲 + 原地流式提交”，无工具调用时直接交付最终回答，不再多跑一轮重复生成。
			if !isAgenticRAGMode && !fastRAGAnswerStarted && shouldStartAgentFinalAnswerTurn(nextStreamPhase, finalAnswerOnly) {
				// 不强推额外轮次：额外轮会把已产出的合法报告改崩成自言自语/畸形 JSON。
				if shouldForceExtraFinalAnswerTurn(agent.AgentUsage, getCurrentSkillName()) &&
					!(deltaCollector != nil && deltaCollector.IsPassthrough() && streamComplete && isDiscussionAgentAuthorized(agent)) &&
					!shouldFinalizeFastRAGAnswer(c, contentStr, choice.FinishReason, streamComplete, len(assistantResponse.ToolCalls) > 0) &&
					!shouldFinalizeDiscussionPlanningAnswer(c, agent, nextStreamPhase, finalAnswerOnly, contentStr, streamComplete, len(message.ToolCalls) > 0) {
					appendAgentAssistantMessage(c, chatRequest, message, reasoningStr)
					finalAnswerOnly = true
					nextStreamPhase = agentStreamPhaseAnswering
					logger.Infof(ctx, "【技能运行】Planning 无工具输出需额外最终答复轮次: request_id=%s, turn=%d", requestID, turnCount)
					continue
				}
				logger.Infof(ctx, "【技能运行】规划轮无需再次生成，直接交付终答: request_id=%s, turn=%d", requestID, turnCount)
			}
			finalAnswerContent := sanitizeFinalAssistantContent(contentStr)
			currentRunMessages := chatRequest.Messages
			if runStartMsgCount >= 0 && runStartMsgCount <= len(chatRequest.Messages) {
				currentRunMessages = chatRequest.Messages[runStartMsgCount:]
			}
			finalAnswerContent = ensureNonEmptyFinalAssistantContent(finalAnswerContent, currentRunMessages, getCurrentSkillName())
			finalAnswerContent, _ = sanitizeAndValidateAnswer(c, finalAnswerContent)
			passthrough := deltaCollector != nil && deltaCollector.IsPassthrough()
			passthroughAnswer, passthroughReasoning := "", ""
			logger.Infof(ctx, "Agent loop finished (no tool calls), returning final answer, streamIntermediate=%v, passthrough=%v", streamIntermediate, passthrough)
			finishOutputSync := prepareFinalOutputSync(chatRequest.Stream, func() {
				syncFinalAIUploadFiles(sessionOutputFiles, sessionFolderPath)
			})
			defer finishOutputSync()

			if chatRequest.Stream {
				if len(sseSteps) > 0 {
					if responseRecorder != nil {
						replayBufferedHeaders(c, responseRecorder)
					}
					SetUpStreamResponseHeaders(c)
					c.Writer.Write(sseSteps)
					if f, ok := c.Writer.(http.Flusher); ok {
						f.Flush()
					}
				}
				sendOutputFilesStep(c, ctx, messageStatus.RequestId, sessionOutputFiles, messageStatus, true)
				if passthrough {
					// 从 delta collector 获取 passthrough 期间跟踪的内容
					passthroughDeltas := []string(nil)
					if deltaCollector != nil {
						passthroughAnswer, passthroughReasoning = deltaCollector.GetPassthroughContent()
						passthroughDeltas = deltaCollector.GetPassthroughContentDeltas()
					}
					passthroughAnswer, _ = sanitizeAndValidateAnswer(c, passthroughAnswer)
					if strings.TrimSpace(passthroughAnswer) == "" {
						if collectedAnswer, collectedReasoning := getCollectedStreamResponseContent(c); strings.TrimSpace(collectedAnswer) != "" {
							passthroughAnswer, _ = sanitizeAndValidateAnswer(c, collectedAnswer)
							if strings.TrimSpace(collectedReasoning) != "" && passthroughReasoning == "" {
								passthroughReasoning = collectedReasoning
							}
						}
					}
					if passthroughReasoning != "" && reasoningStr == "" {
						reasoningStr = passthroughReasoning
					}
					if deltaCollector != nil && !deltaCollector.IsUpstreamComplete() {
						logger.Warnf(ctx, "【技能运行】上游流未完整结束，跳过最终回答写入: request_id=%s, message_id=%d", messageStatus.RequestId, getCurrentMessageID())
						runMetrics.fail("provider_stream_incomplete")
						runFinalizer.Finalize(model.AgentRunStatusFailed, "incomplete_stream", "upstream stream ended before finish_reason or DONE")
						return
					}

					// 持久化 message.delta（让 subscribe 也能看到逐段内容）
					for _, delta := range passthroughDeltas {
						delta = sanitizeThoughtContent(delta)
						mirrorAgentRunTimelineEventAsync(c, messageStatus.RequestId, model.AgentRunEventMessageDelta, map[string]interface{}{
							"choices": []map[string]interface{}{
								{
									"delta": relay_model.Message{
										Content: delta,
									},
								},
							},
						})
					}

					finishChunk := openai_model.ChatCompletionsStreamResponse{
						Id:      messageStatus.RequestId,
						Object:  "chat.completion.chunk",
						Created: time.Now().Unix(),
						Model:   requestModel,
						Choices: []openai_model.ChatCompletionsStreamResponseChoice{
							{Delta: relay_model.Message{Content: ""}, FinishReason: stringPtr("stop")},
						},
					}
					finishBytes, _ := json.Marshal(finishChunk)
					c.Writer.Write([]byte("data: "))
					c.Writer.Write(injectRequestID(finishBytes, messageStatus.RequestId))
					c.Writer.Write([]byte("\n\n"))
					if flusher, ok := c.Writer.(http.Flusher); ok {
						flusher.Flush()
					}

					// Live completion carries reconciliation metadata only. The durable
					// AgentRun event below keeps the full snapshot for replay/recovery.
					msgID := getCurrentMessageID()
					if chatRequest.EnableProcessSteps {
						sendReferenceAnalysisStep(c, ctx, messageStatus, passthroughAnswer)
					}
					writeLiveMessageCompleted(c, passthroughAnswer)

					if !config.IsSSECompactMode() {
						c.Writer.Write([]byte("data: [DONE]\n\n"))
						if flusher, ok := c.Writer.(http.Flusher); ok {
							flusher.Flush()
						}
					}
					markDeferredStreamDone(c)
					mirrorAgentRunFinalResponseAsync(c, messageStatus.RequestId, msgID, passthroughAnswer, reasoningStr)
				} else {
					var finalDeltas []string
					if deltaCollector != nil {
						finalDeltas = deltaCollector.GetContentDeltas()
					}
					if chatRequest.EnableProcessSteps {
						sendReferenceAnalysisStep(c, ctx, messageStatus, finalAnswerContent)
					}
					sendStreamResponse(c, messageStatus.RequestId, requestModel, finalAnswerContent, reasoningStr, getCurrentMessageID(), finalDeltas)
				}
			} else {
				sendOutputFilesStep(c, ctx, messageStatus.RequestId, sessionOutputFiles, messageStatus, false)
				replaySanitizedAssistantResponse(c, responseRecorder, openaiResp, finalAnswerContent, sessionOutputFiles, responseBody)
			}
			completionSource := "natural_answer"
			if finalAnswerOnly && len(toolUsageCount) > 0 {
				completionSource = "tool_finalize"
			}
			runMetrics.complete(completionSource)
			// 最终落库兜底：确保 MySQL 主消息包含真正的终态回答与引用统计 (R8 修复)
			finalPersistAnswer := passthroughAnswer
			if !passthrough || strings.TrimSpace(finalPersistAnswer) == "" {
				finalPersistAnswer = finalAnswerContent
			}
			persistAgentFinalAnswerToDB(ctx, c, agent, getCurrentMessageID(), finalPersistAnswer)
			runFinalizer.Finalize(model.AgentRunStatusCompleted, "", "")
			return
		}

		for funcName, count := range toolUsageCount {
			if shouldInjectToolUsageHint(count, toolUsageHinted[funcName]) {
				hintMsg := relay_model.Message{
					Role:    "system",
					Content: fmt.Sprintf("System Note: You have executed tool '%s' %d times. Please consolidate your findings and provide a final answer unless absolutely critical.", funcName, count),
				}
				chatRequest.Messages = append(chatRequest.Messages, hintMsg)
				toolUsageHinted[funcName] = true
				logger.Warnf(ctx, "Injected loop prevention hint for tool %s (count: %d)", funcName, count)
				break
			}
		}

		softTrimmed, hardCleared := pruneHistoricalToolMessagesForContext(chatRequest.Messages, runStartMsgCount)
		if softTrimmed > 0 || hardCleared > 0 {
			logger.Infof(ctx, "Context-pruned historical tool messages: soft_trimmed=%d, hard_cleared=%d, protected_start=%d",
				softTrimmed, hardCleared, runStartMsgCount)
		}
	}

	// Safety fallback: ensure every hard stop returns a terminal response.
	// Without this guard, requests may terminate without any final payload.
	stopCode := "max_turns_reached"
	stopDetail := "Agent loop reached max turns"
	stopNotice := "已达到最大工具执行轮次限制，已停止继续调用工具。请基于当前结果给出总结，或调整请求后重试。"
	if loopStop != nil {
		stopCode = loopStop.Code
		stopDetail = loopStop.Message
		stopNotice = loopStop.Message
		logger.Warnf(ctx, "Agent loop hard-stopped: code=%s, turn=%d, elapsed=%s, detail=%s",
			stopCode, turnCount, time.Since(loopStartedAt), stopDetail)
	} else {
		logger.Warnf(ctx, "Agent loop reached max turns (%d) without terminal response", maxTurns)
		runMetrics.markMaxTurnsReached()
	}
	if terminalCompletion {
		runMetrics.complete("tool_terminal")
	} else {
		failureReason := stopCode
		if loopStop == nil || stopCode == "max_turns_reached" {
			failureReason = "max_turns"
		}
		runMetrics.fail(failureReason)
	}
	fallbackContent := buildAgentHardStopContent(lastVisibleAssistantContent, stopNotice)
	fallbackContent = persistAgentFinalAnswerToDB(ctx, c, agent, getCurrentMessageID(), fallbackContent)
	finalRequestID := requestID
	if messageStatus != nil && messageStatus.RequestId != "" {
		finalRequestID = messageStatus.RequestId
	}

	finishOutputSync := prepareFinalOutputSync(chatRequest.Stream, func() {
		syncFinalAIUploadFiles(sessionOutputFiles, sessionFolderPath)
	})
	defer finishOutputSync()
	hardStopRunStatus := agentRunStatusForHardStop(terminalCompletion)
	if chatRequest.Stream {
		sendOutputFilesStep(c, ctx, finalRequestID, sessionOutputFiles, messageStatus, true)
		if chatRequest.EnableProcessSteps {
			sendReferenceAnalysisStep(c, ctx, messageStatus, fallbackContent)
		}

		sendStreamResponse(c, finalRequestID, requestModel, fallbackContent, "", getCurrentMessageID(), nil)
		runFinalizer.Finalize(hardStopRunStatus, stopCode, stopDetail)
		return
	}

	fallbackResp := OpenAITextResponse{
		Id:      finalRequestID,
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   requestModel,
		Choices: []struct {
			Index        int                 `json:"index"`
			Message      relay_model.Message `json:"message"`
			FinishReason string              `json:"finish_reason"`
		}{
			{
				Index: 0,
				Message: relay_model.Message{
					Role:    "assistant",
					Content: fallbackContent,
				},
				FinishReason: "stop",
			},
		},
	}
	body, err := json.Marshal(fallbackResp)
	if err != nil {
		c.JSON(200, fallbackResp)
		runFinalizer.Finalize(hardStopRunStatus, stopCode, stopDetail)
		return
	}
	c.Data(200, "application/json; charset=utf-8", injectRequestID(injectOutputFilesToResponse(body, sessionOutputFiles), finalRequestID))
	runFinalizer.Finalize(hardStopRunStatus, stopCode, stopDetail)
}

// flattenMessagesForToolFreeFinalAnswer 将多轮工具调用历史（assistant.tool_calls 与 role="tool"）
// 压平为无工具协议角色的纯文本证据上下文，彻底打破部分模型在 Tools=nil 时仍按上下文惯性续写 tool_calls 的死循环。
func flattenMessagesForToolFreeFinalAnswer(messages []relay_model.Message) []relay_model.Message {
	if len(messages) == 0 {
		return messages
	}
	hasToolProtocol := false
	for _, msg := range messages {
		if msg.Role == "tool" || len(msg.ToolCalls) > 0 {
			hasToolProtocol = true
			break
		}
	}
	if !hasToolProtocol {
		return messages
	}

	flattened := make([]relay_model.Message, 0, len(messages))
	var toolEvidenceParts []string
	flushToolEvidence := func() {
		if len(toolEvidenceParts) == 0 {
			return
		}
		var b strings.Builder
		b.WriteString("以下是通过工具已收集到的企业知识库资料与执行结果（工具阶段已结束，禁止再发起任何工具调用，请直接基于这些资料组织最终回答并保留 [Source:x-y] 引用编号）：\n\n")
		b.WriteString(strings.Join(toolEvidenceParts, "\n\n---\n\n"))
		flattened = append(flattened, relay_model.Message{
			Role:    "user",
			Content: b.String(),
		})
		toolEvidenceParts = nil
	}

	for _, msg := range messages {
		switch msg.Role {
		case "assistant":
			if len(msg.ToolCalls) > 0 {
				// 跳过带 tool_calls 的规划外壳，避免模型沿用函数调用格式续写
				continue
			}
			if strings.TrimSpace(msg.StringContent()) == "" {
				continue
			}
			flushToolEvidence()
			cleanMsg := msg
			cleanMsg.ToolCalls = nil
			flattened = append(flattened, cleanMsg)
		case "tool":
			content := strings.TrimSpace(extractFlattenedToolResultText(msg.StringContent()))
			if content == "" {
				continue
			}
			toolLabel := "tool"
			if msg.Name != nil && strings.TrimSpace(*msg.Name) != "" {
				toolLabel = strings.TrimSpace(*msg.Name)
			}
			toolEvidenceParts = append(toolEvidenceParts, fmt.Sprintf("【工具 %s 返回结果】\n%s", toolLabel, content))
		default:
			if msg.Role == "system" && strings.Contains(msg.StringContent(), "最终答复阶段不允许调用工具") {
				continue
			}
			flushToolEvidence()
			flattened = append(flattened, msg)
		}
	}
	flushToolEvidence()
	return flattened
}

func extractFlattenedToolResultText(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return trimmed
	}
	var envelope struct {
		Content string `json:"content"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(trimmed), &envelope); err == nil {
		if strings.TrimSpace(envelope.Content) != "" {
			return strings.TrimSpace(envelope.Content)
		}
		if strings.TrimSpace(envelope.Summary) != "" {
			return strings.TrimSpace(envelope.Summary)
		}
	}
	return trimmed
}

func persistAgentFinalAnswerToDB(
	ctx context.Context,
	c *gin.Context,
	agent *model.Agent,
	msgID int64,
	answer string,
) string {
	cleaned, _ := sanitizeAndValidateAnswer(c, answer)
	if msgID <= 0 || agent == nil || strings.TrimSpace(cleaned) == "" || model.DB == nil {
		return cleaned
	}
	updates := map[string]interface{}{"answer": cleaned}
	if msg, err := model.GetMessageByID(agent.Eid, msgID); err == nil && msg != nil {
		msg.Answer = cleaned
		_ = SaveRAGStats(ctx, c, msg, cleaned, agent.Eid)
		if strings.TrimSpace(msg.Answer) != "" {
			cleaned = msg.Answer
			updates["answer"] = cleaned
		}
		if strings.TrimSpace(msg.RAGStats) != "" {
			updates["rag_stats"] = msg.RAGStats
		}
	}
	if err := model.DB.Model(&model.Message{}).Where("eid = ? AND id = ?", agent.Eid, msgID).Updates(updates).Error; err != nil {
		logger.Warnf(ctx, "【技能运行】更新主消息最终答案失败: msg_id=%d err=%v", msgID, err)
	} else if c != nil {
		c.Set("agent_loop_final_answer_persisted", true)
	}
	return cleaned
}

func appendAgentRAGContext(messages []relay_model.Message, context string) []relay_model.Message {
	context = strings.TrimSpace(context)
	if context == "" {
		return messages
	}
	return append(messages, relay_model.Message{Role: "user", Content: context})
}

func prepareFinalOutputSync(stream bool, syncFn func()) func() {
	if syncFn == nil {
		return func() {}
	}
	if stream {
		return syncFn
	}
	syncFn()
	return func() {}
}

func logAgentExecutionSummary(ctx context.Context, executionContext *agentexec.ExecutionContext) {
	if executionContext == nil {
		return
	}
	snapshot := executionContext.Snapshot()
	stageSummary, err := json.Marshal(snapshot.StageSummary)
	if err != nil {
		stageSummary = []byte("{}")
	}
	logger.Infof(ctx,
		"【Agent性能】request_id=%s run_id=%s agent_id=%d model=%s turns=%d/%d elapsed_ms=%d prompt_tokens=%d completion_tokens=%d total_tokens=%d stages=%s",
		snapshot.Identity.RequestID,
		snapshot.Identity.RunID,
		snapshot.Identity.AgentID,
		snapshot.Identity.Model,
		snapshot.Budget.TurnsUsed,
		snapshot.Budget.MaxTurns,
		snapshot.ElapsedMillis,
		snapshot.Usage.PromptTokens,
		snapshot.Usage.CompletionTokens,
		snapshot.Usage.TotalTokens,
		string(stageSummary),
	)
}

// Helper to execute single LLM request (extracted from processChatRequestV2)
func executeLLMRequest(c *gin.Context, chatRequest *ChatRequest, ctx context.Context, messageStatus *MessageStatsInfo,
	requestModel string, relayMode int, retryTimes int, executionChannel *model.Channel) *model.OpenAIErrorResponse {

	if executionChannel == nil {
		return &model.OpenAIErrorResponse{
			Error: model.OpenAIError{
				Message: "No execution channel provided",
				Type:    "53aihub_error",
			},
		}
	}

	middleware.SetupContextForSelectedChannel(c, executionChannel, requestModel)

	// [阶段1: 清理文件内容] 传给渠道前，清理消息中的文件内容
	// 文件已上传到沙盒，下游渠道可直接访问，无需通过消息传递大文件内容
	var baseRequestBody []byte
	cleanedMessages := cleanupMessageFileContents(chatRequest.Messages, messageStatus.UploadedFiles)
	sanitizedMessages, sanitizeStats := sanitizeRelayMessagesForModel(cleanedMessages)
	if sanitizeStats.HasChanges() {
		logger.Debugf(ctx, "executeLLMRequest: sanitized relay transcript, dropped_empty=%d dropped_tool=%d dropped_duplicate_tool_calls=%d merged_plain=%d",
			sanitizeStats.DroppedEmptyMessages, sanitizeStats.DroppedToolMessages, sanitizeStats.DroppedDuplicateToolCalls, sanitizeStats.MergedPlainMessages)
	}
	if len(cleanedMessages) != len(chatRequest.Messages) || sanitizeStats.HasChanges() || len(messageStatus.UploadedFiles) > 0 {
		// 创建了新的请求体，使用清理后的消息
		cleanedRequest := *chatRequest
		cleanedRequest.Messages = sanitizedMessages
		modifiedBody, _ := json.Marshal(cleanedRequest)
		c.Request.Body = io.NopCloser(bytes.NewBuffer(modifiedBody))
		c.Set(ctxkey.KeyRequestBody, modifiedBody)
		logger.Debugf(ctx, "executeLLMRequest: cleaned up file contents from messages, uploaded files: %d", len(messageStatus.UploadedFiles))
		baseRequestBody = modifiedBody
	} else {
		requestBody, _ := oneapi_common.GetRequestBody(c)
		c.Request.Body = io.NopCloser(bytes.NewBuffer(requestBody))
		baseRequestBody = requestBody
	}

	availableChannelCount, err := model.CountAvailableChannels(executionChannel.Eid, executionChannel.Type, requestModel)
	if err != nil {
		logger.Warnf(ctx, "count available channels failed, fallback to single-channel retry: %v", err)
		availableChannelCount = 1
	}
	if messageStatus != nil && messageStatus.AgentModel != nil && messageStatus.AgentModel.SpecificChannelID > 0 {
		availableChannelCount = 1
	}

	var lastFailedChannelId int64
	retryCount := retryTimes
	if retryCount < 1 {
		retryCount = 1
	}
	retryPolicy := defaultStructuredRetryPolicy()
	featureFlags := agentToolFeatureFlagsFromGin(c)
	if featureFlags.StructuredProviderRetry && retryCount > retryPolicy.MaxAttempts {
		retryCount = retryPolicy.MaxAttempts
	}

	var bizErr *relay_model.ErrorWithStatusCode
	for attempt := 1; attempt <= retryCount; attempt++ {
		currentChannel := executionChannel
		if attempt > 1 && availableChannelCount > 1 {
			selectedChannel, selectErr := service.GetChannelWithTokenRefresh(ctx, executionChannel.Eid, executionChannel.Type, requestModel, lastFailedChannelId)
			if selectErr != nil {
				logger.Warnf(ctx, "retry channel selection failed (attempt=%d, channelID=%d): %v", attempt, lastFailedChannelId, selectErr)
			} else if selectedChannel != nil {
				currentChannel = selectedChannel
			}
		}

		middleware.SetupContextForSelectedChannel(c, currentChannel, requestModel)
		c.Request.Body = io.NopCloser(bytes.NewBuffer(baseRequestBody))
		c.Set(ctxkey.KeyRequestBody, baseRequestBody)

		bizErr = RelayTextHelper(c, messageStatus)
		if bizErr == nil {
			c.Set("relay_diagnostic_error", false)
			return nil
		}

		if !shouldRetryRelayError(bizErr) {
			channelId := currentChannel.ChannelID
			channelName := currentChannel.Name
			go processChannelRelayError(ctx, int(config.GetUserId(c)), int(channelId), channelName, *bizErr)
			logger.Warnf(ctx, "Non-retryable channel error (status=%d, channelID=%d): %v", bizErr.StatusCode, currentChannel.ChannelID, bizErr)
			break
		}
		if !shouldRetryRelayWithContext(c, chatRequest, bizErr) {
			channelId := currentChannel.ChannelID
			channelName := currentChannel.Name
			go processChannelRelayError(ctx, int(config.GetUserId(c)), int(channelId), channelName, *bizErr)
			logger.Warnf(ctx, "Skip retry because stream response already started (attempt=%d/%d, channelID=%d, status=%d)",
				attempt, retryCount, currentChannel.ChannelID, bizErr.StatusCode)
			break
		}

		channelId := currentChannel.ChannelID
		lastFailedChannelId = channelId
		channelName := currentChannel.Name
		go processChannelRelayError(ctx, int(config.GetUserId(c)), int(channelId), channelName, *bizErr)
		logger.Warnf(ctx, "Channel call failed (attempt=%d/%d, channelID=%d): %v", attempt, retryCount, currentChannel.ChannelID, bizErr)

		if attempt == retryCount {
			break
		}
		if metrics := agentRunMetricsFromGin(c); metrics != nil {
			metrics.incProviderRetry()
		}
		if featureFlags.StructuredProviderRetry {
			delay := retryPolicy.DelayForRetry(attempt)
			logger.Infof(ctx, "【技能运行】Provider 结构化重试等待: attempt=%d/%d delay=%s", attempt, retryCount, delay)
			cancelled := false
			select {
			case <-ctx.Done():
				cancelled = true
			case <-time.After(delay):
			}
			if cancelled {
				break
			}
		}
	}

	if bizErr == nil {
		return nil
	}

	errResp := openAIErrorResponseFromRelayError(bizErr)
	return &errResp
}

func sendToolProcessingStep(c *gin.Context, requestId string, toolCalls any) {
	// Using ProcessSender logic
}

// handleSandboxStreamEvent processes sandbox SSE events and emits process steps
func handleSandboxStreamEvent(c *gin.Context, requestId string, event tools.SandboxStreamEvent, toolCallId string, functionName string) {
	switch event.EventType {
	case "tool.started":
		logger.Debugf(c, "【工具执行】Tool started: %s, request_id: %v", functionName, event.Data["request_id"])
		startStep := ProcessStep{
			StepCode:  "tool_started",
			Name:      "工具启动",
			Status:    "start",
			Message:   fmt.Sprintf("工具 %s 开始执行", functionName),
			Data:      map[string]interface{}{"tool_call_id": toolCallId, "function_name": functionName},
			Timestamp: time.Now().Unix(),
		}
		if err := sendProcessStep(c, requestId, startStep); err != nil {
			logger.Warnf(c, "Failed to send tool_started step: %v", err)
		}

	case "stdout.delta", "tool.stdout.delta":
		content, _ := event.Data["content"].(string)
		if content != "" {
			queueToolLogDelta(c, requestId, content, toolCallId, functionName, "stdout")
		}

	case "stderr.delta", "tool.stderr.delta":
		content, _ := event.Data["content"].(string)
		if content != "" {
			queueToolLogDelta(c, requestId, content, toolCallId, functionName, "stderr")
		}

	case "tool.completed":
		flushToolLogDeltaBuffer(c, requestId, fmt.Sprintf("%s|%s", toolCallId, "stdout"), toolCallId, functionName, "stdout", true)
		flushToolLogDeltaBuffer(c, requestId, fmt.Sprintf("%s|%s", toolCallId, "stderr"), toolCallId, functionName, "stderr", true)

		exitCode := 0
		switch v := event.Data["exit_code"].(type) {
		case float64:
			exitCode = int(v)
		case int:
			exitCode = v
		}

		execTime := 0.0
		switch v := event.Data["execution_time"].(type) {
		case float64:
			execTime = v
		case int:
			execTime = float64(v)
		}

		outputFilesCount := 0
		switch files := event.Data["output_files"].(type) {
		case []interface{}:
			outputFilesCount = len(files)
		case []tools.OutputFile:
			outputFilesCount = len(files)
		}

		logger.Debugf(c, "【工具执行】Tool completed: %s, exit_code=%d, time=%.3fs", functionName, exitCode, execTime)
		completedStep := ProcessStep{
			StepCode:  "tool_completed",
			Name:      "工具执行完成",
			Status:    "completed",
			Message:   fmt.Sprintf("工具 %s 执行完成", functionName),
			Data:      map[string]interface{}{"tool_call_id": toolCallId, "function_name": functionName, "exit_code": exitCode, "execution_time": execTime, "output_files_count": outputFilesCount},
			Timestamp: time.Now().Unix(),
		}
		if err := sendProcessStep(c, requestId, completedStep); err != nil {
			logger.Warnf(c, "Failed to send tool_completed step: %v", err)
		}

	case "error":
		flushToolLogDeltaBuffer(c, requestId, fmt.Sprintf("%s|%s", toolCallId, "stdout"), toolCallId, functionName, "stdout", true)
		flushToolLogDeltaBuffer(c, requestId, fmt.Sprintf("%s|%s", toolCallId, "stderr"), toolCallId, functionName, "stderr", true)

		errMsg, _ := event.Data["message"].(string)
		logger.Errorf(c, "【工具执行】Sandbox error: tool=%s, error_chars=%d", functionName, len(errMsg))
	}
}

func writeLiveMessageCompleted(c *gin.Context, answer string) {
	if c == nil || c.Writer == nil {
		return
	}
	sum := sha256.Sum256([]byte(answer))
	payload := map[string]interface{}{
		"event_type":    model.AgentRunEventMessageDone,
		"answer_bytes":  len([]byte(answer)),
		"answer_sha256": fmt.Sprintf("%x", sum[:]),
	}
	completedBytes, err := json.Marshal(payload)
	if err != nil {
		logger.Warnf(c, "【技能运行】序列化实时完成元数据失败: %v", err)
		return
	}
	_, _ = c.Writer.Write([]byte("data: "))
	_, _ = c.Writer.Write(completedBytes)
	_, _ = c.Writer.Write([]byte("\n\n"))
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
}

func sendStreamResponse(c *gin.Context, requestId, modelName, content, reasoningContent string, messageID int64, contentDeltas []string) {
	content, _ = sanitizeAndValidateAnswer(c, content)
	logger.Infof(c, "【诊断-流结束】sendStreamResponse 开始: request_id=%s message_id=%d compact=%v", requestId, messageID, config.IsSSECompactMode())

	// 客户端已断开时跳过 SSE 发送，但仍要把 deltas 和最终事件持久化到 agent_run_events，
	// 否则 subscribe 端在重连后既看不到逐段内容、也无法增量回放最终答案。
	clientDisconnected := isRelayClientDisconnected(c)
	if clientDisconnected {
		if messageID <= 0 {
			if masterMsgIDVal, exists := c.Get("agent_master_message_id"); exists {
				if id, ok := masterMsgIDVal.(int64); ok && id > 0 {
					messageID = id
				}
			}
		}
		segments := buildFinalStreamSegments(content, contentDeltas)
		for _, segment := range segments {
			if segment == "" {
				continue
			}
			mirrorAgentRunTimelineEvent(c, requestId, model.AgentRunEventMessageDelta, map[string]interface{}{
				"choices": []map[string]interface{}{
					{
						"delta": relay_model.Message{
							Content: segment,
						},
					},
				},
			})
		}
		mirrorAgentRunFinalResponse(c, requestId, messageID, content, reasoningContent)
		return
	}

	// 1. Setup headers
	SetUpStreamResponseHeaders(c)

	// 2. Send opening chunk (with message ID)
	if messageID <= 0 {
		if masterMsgIDVal, exists := c.Get("agent_master_message_id"); exists {
			if id, ok := masterMsgIDVal.(int64); ok && id > 0 {
				messageID = id
			}
		}
	}
	if err := sendMessageIDFirstFrame(c, requestId, modelName, messageID); err != nil {
		logger.Warnf(c.Request.Context(), "sendMessageIDFirstFrame failed in sendStreamResponse: %v", err)
	}

	segments := buildFinalStreamSegments(content, contentDeltas)
	if len(contentDeltas) > 0 {
		var merged strings.Builder
		for _, seg := range contentDeltas {
			merged.WriteString(seg)
		}
		logger.Debugf(c.Request.Context(),
			"final stream segments built: delta_count=%d, merged_chars=%d, content_chars=%d, exact_match=%v, emitted_segments=%d",
			len(contentDeltas), merged.Len(), len(content), merged.String() == content, len(segments))
	} else {
		logger.Debugf(c.Request.Context(),
			"final stream segments built: delta_count=0, content_chars=%d, emitted_segments=%d",
			len(content), len(segments))
	}

	// 3. Send content chunks + persist message.delta
	for _, segment := range segments {
		if segment == "" {
			continue
		}
		chunk := openai_model.ChatCompletionsStreamResponse{
			Id:      requestId,
			Object:  "chat.completion.chunk",
			Created: time.Now().Unix(),
			Model:   modelName,
			Choices: []openai_model.ChatCompletionsStreamResponseChoice{
				{
					Delta: relay_model.Message{
						Content: segment,
					},
					FinishReason: nil, // Not finished yet
				},
			},
		}

		chunkBytes, _ := json.Marshal(chunk)
		c.Writer.Write([]byte("data: "))
		c.Writer.Write(chunkBytes)
		c.Writer.Write([]byte("\n\n"))

		// 持久化 message.delta（供 subscribe 端点通过 agent_run_events 表消费）
		mirrorAgentRunTimelineEventAsync(c, requestId, model.AgentRunEventMessageDelta, map[string]interface{}{
			"choices": []map[string]interface{}{
				{
					"delta": relay_model.Message{
						Content: segment,
					},
				},
			},
		})
		if flusher, ok := c.Writer.(http.Flusher); ok {
			flusher.Flush()
		}
	}

	// 4. Send finishing chunk
	finishChunk := openai_model.ChatCompletionsStreamResponse{
		Id:      requestId,
		Object:  "chat.completion.chunk",
		Created: time.Now().Unix(),
		Model:   modelName,
		Choices: []openai_model.ChatCompletionsStreamResponseChoice{
			{
				Delta: relay_model.Message{
					Content: "",
				},
				FinishReason: stringPtr("stop"),
			},
		},
	}
	finishBytes, _ := json.Marshal(finishChunk)
	c.Writer.Write([]byte("data: "))
	c.Writer.Write(injectRequestID(finishBytes, requestId))
	c.Writer.Write([]byte("\n\n"))
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}

	// 5. Send metadata-only live completion. Full answer/reasoning remain in the
	// durable AgentRun message.completed snapshot written below.
	writeLiveMessageCompleted(c, content)
	logger.Infof(c, "【诊断-流结束】message.completed 已写出: request_id=%s message_id=%d", requestId, messageID)
	markDeferredStreamDone(c)

	// 6. Send DONE (in compact mode, let defer handle it to ensure process steps are sent first)
	if !config.IsSSECompactMode() {
		c.Writer.Write([]byte("data: [DONE]\n\n"))
		if flusher, ok := c.Writer.(http.Flusher); ok {
			flusher.Flush()
		}
	}
	mirrorAgentRunFinalResponseAsync(c, requestId, messageID, content, reasoningContent)
	logger.Infof(c, "【诊断-流结束】sendStreamResponse 返回: request_id=%s message_id=%d", requestId, messageID)
}

func stringPtr(s string) *string {
	return &s
}

func buildFinalStreamSegments(content string, contentDeltas []string) []string {
	fallback := []string{content}
	if len(contentDeltas) == 0 {
		return fallback
	}
	segments := make([]string, 0, len(contentDeltas))
	var merged strings.Builder
	for _, seg := range contentDeltas {
		if seg == "" {
			continue
		}
		segments = append(segments, seg)
		merged.WriteString(seg)
	}
	if len(segments) == 0 {
		return fallback
	}
	// Only replay captured deltas when they fully cover the final content.
	// Otherwise fallback to full content to avoid truncated final answers.
	if merged.String() != content {
		return fallback
	}
	return segments
}

func replayBufferedHeaders(c *gin.Context, recorder *GinResponseRecorder) {
	for k, v := range recorder.HeaderMap {
		for _, val := range v {
			c.Writer.Header().Add(k, val)
		}
	}
}

func replayGinResponse(c *gin.Context, recorder *GinResponseRecorder, body []byte) {
	for k, v := range recorder.HeaderMap {
		for _, val := range v {
			c.Writer.Header().Add(k, val)
		}
	}
	if recorder.responseStatus != 0 {
		c.Writer.WriteHeader(recorder.responseStatus)
	}
	c.Writer.Write(body)
}

// injectRequestID 在非流式 JSON 响应体顶层注入 request_id（与 id/choices 同级），
// 便于按 request_id 在 api_trace / chat_debug 中追踪一次调用。
// 非 chat.completion 形状、已存在该字段或解析失败时原样返回（绝不破坏响应）。
func injectRequestID(body []byte, requestID string) []byte {
	if len(body) == 0 || requestID == "" {
		return body
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(body, &payload); err != nil {
		return body
	}
	if _, ok := payload["choices"]; !ok {
		return body
	}
	if _, exists := payload["request_id"]; exists {
		return body
	}
	payload["request_id"] = requestID
	encoded, err := json.Marshal(payload)
	if err != nil {
		return body
	}
	return encoded
}

func replayGinResponseSafe(c *gin.Context, recorder *GinResponseRecorder, body []byte) {
	// 非流式响应统一回填 request_id（顶层，与 message/id 同级）；SSE 走 X-Request-ID 响应头。
	body = injectRequestID(body, c.GetString(helper.RequestIdKey))
	if recorder == nil {
		c.Writer.Write(body)
		return
	}
	replayGinResponse(c, recorder, body)
}

func replaySanitizedAssistantResponse(c *gin.Context, recorder *GinResponseRecorder, response OpenAITextResponse, content string, files []*model.UploadFile, fallbackBody []byte) {
	if len(response.Choices) > 0 {
		response.Choices[0].Message.Content = content
	}

	sanitizedBody, err := json.Marshal(response)
	if err != nil {
		logger.Warnf(c.Request.Context(), "sanitize assistant response failed, fallback to original body: %v", err)
		replayGinResponseSafe(c, recorder, injectOutputFilesToResponse(fallbackBody, files))
		return
	}

	// Keep non-stream output_files contract for frontend compatibility.
	sanitizedBody = injectOutputFilesToResponse(sanitizedBody, files)
	replayGinResponseSafe(c, recorder, sanitizedBody)
}

// buildOutputFileItems builds the output file items for response
func buildOutputFileItems(files []*model.UploadFile) []map[string]interface{} {
	if len(files) == 0 {
		return nil
	}
	fileItems := make([]map[string]interface{}, 0, len(files))
	for _, f := range files {
		// 将ID编码为HashID
		fileIDHash, _ := hashids.Encode(f.ID)
		messageIDHash, _ := hashids.Encode(f.MessageID)
		if fileIDHash == "" {
			fileIDHash = strconv.FormatInt(f.ID, 10)
		}
		if messageIDHash == "" {
			messageIDHash = strconv.FormatInt(f.MessageID, 10)
		}
		fileItems = append(fileItems, map[string]interface{}{
			"id":         fileIDHash,
			"file_name":  f.FileName,
			"url":        f.GetAISignedDownloadURL(sandboxSignedDownloadTTL),
			"mime_type":  f.MimeType,
			"size":       f.Size,
			"message_id": messageIDHash,
		})
	}
	return fileItems
}

func resolveMediaKind(mimeType string) string {
	lower := strings.ToLower(strings.TrimSpace(mimeType))
	switch {
	case strings.HasPrefix(lower, "image/"):
		return "image"
	case strings.HasPrefix(lower, "audio/"):
		return "audio"
	case strings.HasPrefix(lower, "video/"):
		return "video"
	case strings.HasPrefix(lower, "text/"):
		return "text"
	default:
		return "file"
	}
}

func buildMediaAttachmentItems(files []*model.UploadFile) []map[string]interface{} {
	if len(files) == 0 {
		return nil
	}
	items := make([]map[string]interface{}, 0, len(files))
	for _, f := range files {
		fileIDHash, _ := hashids.Encode(f.ID)
		messageIDHash, _ := hashids.Encode(f.MessageID)
		if fileIDHash == "" {
			fileIDHash = strconv.FormatInt(f.ID, 10)
		}
		if messageIDHash == "" {
			messageIDHash = strconv.FormatInt(f.MessageID, 10)
		}
		items = append(items, map[string]interface{}{
			"id":         fileIDHash,
			"file_name":  f.FileName,
			"url":        f.GetAISignedDownloadURL(sandboxSignedDownloadTTL),
			"mime_type":  f.MimeType,
			"size":       f.Size,
			"kind":       resolveMediaKind(f.MimeType),
			"message_id": messageIDHash,
		})
	}
	return items
}

// injectOutputFilesToResponse injects output_files into non-stream JSON response
// This ensures frontend receives consistent file information in both stream and non-stream modes
func injectOutputFilesToResponse(body []byte, files []*model.UploadFile) []byte {
	if len(files) == 0 {
		return body
	}

	// Parse the response
	var response map[string]interface{}
	if err := json.Unmarshal(body, &response); err != nil {
		logger.Warnf(context.Background(), "Failed to parse response for output_files injection: %v", err)
		return body
	}

	// Check if this is a chat.completion response
	if _, ok := response["choices"]; !ok {
		return body
	}

	// Build output files
	fileItems := buildOutputFileItems(files)
	mediaItems := buildMediaAttachmentItems(files)

	// Add output_files to response
	response["output_files"] = fileItems
	response["output_files_contract_version"] = outputFilesContractVersion
	// Optional incremental contract: media attachments for direct distribution UX.
	response["media_attachments"] = mediaItems
	response["media_attachments_contract_version"] = mediaAttachmentsContractVersion

	// Re-encode
	newBody, err := json.Marshal(response)
	if err != nil {
		logger.Warnf(context.Background(), "Failed to marshal response with output_files: %v", err)
		return body
	}

	return newBody
}

// sendOutputFilesStep 向客户端发送 AI 上传文件信息的 process.step 事件
func sendOutputFilesStep(c *gin.Context, ctx context.Context, requestId string, files []*model.UploadFile, messageStatus *MessageStatsInfo, emitToClient bool) {
	if len(files) == 0 {
		return
	}
	fileItems := buildOutputFileItems(files)
	mediaItems := buildMediaAttachmentItems(files)
	fileStep := ProcessStep{
		StepCode: "output_files",
		Name:     "生成文件",
		Status:   "completed",
		Message:  fmt.Sprintf("生成了 %d 个文件", len(files)),
		Data: map[string]interface{}{
			"files":                  fileItems,
			"contract_version":       outputFilesContractVersion,
			"media_attachments":      mediaItems,
			"media_contract_version": mediaAttachmentsContractVersion,
		},
		Timestamp: time.Now().Unix(),
	}
	fileNames := make([]string, 0, len(files))
	for _, f := range files {
		fileNames = append(fileNames, f.FileName)
	}
	if messageStatus != nil {
		recordProcessStepForHistory(ctx, config.GetEID(c), messageStatus, requestId, fileStep)
	}
	if !emitToClient {
		return
	}
	logger.Debugf(ctx, "【技能运行】发送输出文件步骤: request_id=%s, file_count=%d, file_names=%v", requestId, len(files), fileNames)
	if err := sendProcessStep(c, requestId, fileStep); err != nil {
		logger.Warnf(ctx, "Failed to send output files step: %v", err)
	}
}
