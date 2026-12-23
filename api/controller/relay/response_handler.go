package relay

import (
	"bytes"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/53AI/53AIHub/common/ctxkey"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/common/utils/helper"
	"github.com/53AI/53AIHub/config"
	"github.com/53AI/53AIHub/model"
	"github.com/gin-gonic/gin"
)

const compactChatDeltaFlushChars = 64
const compactChatDeltaFlushWindow = 100 * time.Millisecond
const streamTerminalWriterGinKey = "relay_stream_terminal_writer"

const (
	relayDiagnosticOutcomeOK                 = "ok"
	relayDiagnosticOutcomeClientDisconnected = "client_disconnected_warning"
	relayDiagnosticOutcomeUpstreamError      = "upstream_http_error"
	relayDiagnosticOutcomeRelayError         = "relay_error"
	relayDiagnosticOutcomeEmptyAnswer        = "empty_answer"
	relayDiagnosticOutcomeIncompleteStream   = "incomplete_stream"
)

// relayDiagnosticSummary holds only request-lifetime counters and status data.
type relayDiagnosticSummary struct {
	Outcome                  string
	Model                    string
	UpstreamHTTPStatus       int
	ClientHTTPStatus         int
	Streaming                bool
	VisibleAnswerChars       int
	UniqueToolCallCount      int
	FinishReason             string
	StreamTerminatedNormally bool
	ClientDisconnected       bool
	RelayError               bool
	Duration                 time.Duration
}

func classifyRelayDiagnosticOutcome(summary relayDiagnosticSummary) string {
	if summary.ClientDisconnected {
		return relayDiagnosticOutcomeClientDisconnected
	}
	if summary.UpstreamHTTPStatus != 0 && (summary.UpstreamHTTPStatus < http.StatusOK || summary.UpstreamHTTPStatus >= http.StatusMultipleChoices) {
		return relayDiagnosticOutcomeUpstreamError
	}
	if summary.RelayError {
		return relayDiagnosticOutcomeRelayError
	}
	if summary.Streaming && !summary.StreamTerminatedNormally {
		return relayDiagnosticOutcomeIncompleteStream
	}
	if summary.UpstreamHTTPStatus == http.StatusOK && summary.VisibleAnswerChars == 0 && summary.UniqueToolCallCount == 0 {
		return relayDiagnosticOutcomeEmptyAnswer
	}
	return relayDiagnosticOutcomeOK
}

func buildRelayDiagnosticSummary(c *gin.Context, duration time.Duration) relayDiagnosticSummary {
	summary := relayDiagnosticSummary{
		ClientHTTPStatus:   c.Writer.Status(),
		Streaming:          c.GetBool("relay_diagnostic_streaming"),
		RelayError:         c.GetBool("relay_diagnostic_error") || c.Writer.Status() >= http.StatusInternalServerError,
		ClientDisconnected: c.GetBool("relay_client_write_disconnected"),
		Duration:           duration,
	}
	if status, ok := c.Get("relay_upstream_http_status"); ok {
		summary.UpstreamHTTPStatus, _ = status.(int)
	}
	if collector, ok := c.Get("stream_response_collector"); ok {
		if streamCollector, ok := collector.(*StreamResponseCollector); ok {
			collected := streamCollector.DiagnosticSummary()
			summary.VisibleAnswerChars = collected.VisibleAnswerChars
			summary.UniqueToolCallCount = collected.UniqueToolCallCount
			summary.FinishReason = collected.FinishReason
			summary.StreamTerminatedNormally = collected.StreamTerminatedNormally
		}
	}
	summary.StreamTerminatedNormally = summary.StreamTerminatedNormally || c.GetBool("stream_response_done")
	if chars, ok := c.Get("relay_visible_answer_chars"); ok {
		summary.VisibleAnswerChars, _ = chars.(int)
	}
	if toolCalls, ok := c.Get("relay_unique_tool_call_count"); ok {
		summary.UniqueToolCallCount, _ = toolCalls.(int)
	}
	if model, ok := c.Get("relay_diagnostic_model"); ok {
		summary.Model, _ = model.(string)
	}
	if finishReason, ok := c.Get("relay_finish_reason"); ok {
		if reason, ok := finishReason.(string); ok && reason != "" {
			summary.FinishReason = reason
		}
	}
	return summary
}

func extractResponsesAPIContent(body []byte) (content string, reasoning string, toolCallCount int, finishReason string, matched bool) {
	var response struct {
		ID                string          `json:"id"`
		Object            string          `json:"object"`
		Status            string          `json:"status"`
		Instructions      json.RawMessage `json:"instructions"`
		OutputText        string          `json:"output_text"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Refusal     string `json:"refusal"`
				Annotations []struct {
					Type  string `json:"type"`
					URL   string `json:"url"`
					Title string `json:"title"`
				} `json:"annotations"`
			} `json:"content"`
			Summary []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"summary"`
		} `json:"output"`
	}
	if json.Unmarshal(body, &response) != nil {
		return "", "", 0, "", false
	}

	isResponses := strings.EqualFold(response.Object, "response") ||
		response.Output != nil ||
		(strings.HasPrefix(response.ID, "resp_") && (response.Status != "" || len(response.Instructions) > 0))
	if !isResponses {
		return "", "", 0, "", false
	}

	var textBuilder strings.Builder
	var reasoningBuilder strings.Builder
	var citations []string
	seenCitations := make(map[string]struct{})
	for _, item := range response.Output {
		switch item.Type {
		case "reasoning":
			for _, part := range item.Content {
				if part.Text != "" && (part.Type == "" || part.Type == "reasoning_text" || part.Type == "summary_text" || part.Type == "text") {
					reasoningBuilder.WriteString(part.Text)
				}
			}
			for _, part := range item.Summary {
				if part.Text != "" {
					reasoningBuilder.WriteString(part.Text)
				}
			}
		case "message":
			for _, part := range item.Content {
				switch part.Type {
				case "output_text", "text":
					textBuilder.WriteString(part.Text)
					for _, ann := range part.Annotations {
						if ann.Type == "url_citation" && ann.URL != "" {
							title := ann.Title
							if title == "" {
								title = ann.URL
							}
							citation := fmt.Sprintf("[%s](%s)", title, ann.URL)
							if _, exists := seenCitations[citation]; !exists {
								seenCitations[citation] = struct{}{}
								citations = append(citations, citation)
							}
						}
					}
				case "refusal":
					textBuilder.WriteString(part.Refusal)
				}
			}
		case "function_call":
			toolCallCount++
		}
	}

	content = textBuilder.String()
	if content == "" && response.OutputText != "" {
		content = response.OutputText
	}
	if len(citations) > 0 {
		content += "\n\nSources:\n" + strings.Join(citations, "\n")
	}

	finishReason = "stop"
	if toolCallCount > 0 {
		finishReason = "tool_calls"
	} else if response.Status == "incomplete" {
		if response.IncompleteDetails != nil && response.IncompleteDetails.Reason == "content_filter" {
			finishReason = "content_filter"
		} else {
			finishReason = "length"
		}
	}
	return content, reasoningBuilder.String(), toolCallCount, finishReason, true
}

func recordNonStreamRelayDiagnostic(c *gin.Context, body []byte) {
	if respContent, _, respToolCalls, respFinishReason, ok := extractResponsesAPIContent(body); ok {
		c.Set("relay_visible_answer_chars", utf8.RuneCountInString(respContent))
		c.Set("relay_unique_tool_call_count", respToolCalls)
		c.Set("relay_finish_reason", respFinishReason)
		return
	}
	var response struct {
		Choices []struct {
			Index   *int `json:"index"`
			Message struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					Index *int   `json:"index"`
					ID    string `json:"id"`
				} `json:"tool_calls"`
			} `json:"message"`
			Text         string `json:"text"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Text string `json:"text"`
	}
	if json.Unmarshal(body, &response) != nil {
		return
	}
	visibleContent := response.Text
	toolCallKeys := make(map[string]struct{})
	finishReason := ""
	for choicePosition, choice := range response.Choices {
		visibleContent += choice.Message.Content + choice.Text
		choiceIndex := choicePosition
		if choice.Index != nil {
			choiceIndex = *choice.Index
		}
		if finishReason == "" {
			finishReason = choice.FinishReason
		}
		for _, toolCall := range choice.Message.ToolCalls {
			key := toolCall.ID
			if toolCall.Index != nil {
				key = fmt.Sprintf("choice:%d:index:%d", choiceIndex, *toolCall.Index)
			} else if key != "" {
				key = fmt.Sprintf("choice:%d:id:%s", choiceIndex, key)
			}
			if key != "" {
				toolCallKeys[key] = struct{}{}
			}
		}
	}
	c.Set("relay_visible_answer_chars", utf8.RuneCountInString(visibleContent))
	c.Set("relay_unique_tool_call_count", len(toolCallKeys))
	c.Set("relay_finish_reason", finishReason)
}

func logRelayDiagnostic(c *gin.Context, duration time.Duration) {
	summary := buildRelayDiagnosticSummary(c, duration)
	summary.Outcome = classifyRelayDiagnosticOutcome(summary)
	if summary.Outcome == relayDiagnosticOutcomeOK {
		return
	}
	outcome := map[string]string{
		relayDiagnosticOutcomeClientDisconnected: "客户端连接已断开",
		relayDiagnosticOutcomeUpstreamError:      "上游返回非2xx状态",
		relayDiagnosticOutcomeRelayError:         "中继处理失败",
		relayDiagnosticOutcomeEmptyAnswer:        "上游返回空回答",
		relayDiagnosticOutcomeIncompleteStream:   "流式响应未正常结束",
	}[summary.Outcome]
	streaming := "否"
	if summary.Streaming {
		streaming = "是"
	}
	normalEnd := "否"
	if summary.StreamTerminatedNormally {
		normalEnd = "是"
	}
	message := "【Relay响应诊断】请求最终响应异常：%s（模型%s，上游HTTP状态%d，客户端HTTP状态%d，流式响应%s，可见回答%d字符，工具调用%d个，finish_reason=%s，正常结束%s，耗时%d毫秒）"
	args := []any{outcome, summary.Model, summary.UpstreamHTTPStatus, summary.ClientHTTPStatus, streaming, summary.VisibleAnswerChars, summary.UniqueToolCallCount, summary.FinishReason, normalEnd, summary.Duration.Milliseconds()}
	if summary.ClientDisconnected {
		logger.Warnf(c.Request.Context(), message, args...)
		return
	}
	logger.Errorf(c.Request.Context(), message, args...)
}

// GetResponseContent 获取响应内容
func GetResponseContent(c *gin.Context, isStream bool, resp *http.Response) (string, string) {
	// 检查上下文是否有腾讯云响应内容
	if tencentContent, exists := c.Get("tencent_response_content"); exists {
		if content, ok := tencentContent.(string); ok {
			return content, "" // 腾讯云响应通常不包含推理内容
		}
	}

	// 检查 openclaw_ws 的响应内容
	if openclawContent, exists := c.Get("openclaw_ws_response_content"); exists {
		if content, ok := openclawContent.(string); ok {
			// 同时检查是否有 reasoning_content
			reasoningContent := ""
			if reasoning, exists := c.Get("openclaw_ws_reasoning_content"); exists {
				if r, ok := reasoning.(string); ok {
					reasoningContent = r
				}
			}
			return content, reasoningContent
		}
	}

	if resp == nil {
		return "", ""
	}

	if !isStream {
		respBody, err := io.ReadAll(resp.Body)
		if err != nil {
			logger.Errorf(c.Request.Context(), "read response body failed: %s", err.Error())
			return "", ""
		}
		// 重置响应体，以便后续处理
		resp.Body = io.NopCloser(bytes.NewBuffer(respBody))

		// 优先识别 OpenAI Responses API 非流式响应体，避免其不匹配 choices 后
		// 回退为 string(respBody) 导致整段含 instructions 系统提示词的 JSON 落库。
		if respContent, respReasoning, _, _, ok := extractResponsesAPIContent(respBody); ok {
			return respContent, respReasoning
		}

		// 尝试解析不同格式的响应内容
		var openaiResp struct {
			Choices []struct {
				Message struct {
					Content          string            `json:"content"`
					ReasoningContent string            `json:"reasoning_content"`
					ToolCalls        []json.RawMessage `json:"tool_calls"`
				} `json:"message"`
				Text             string `json:"text"`
				ReasoningContent string `json:"reasoning_content"`
			} `json:"choices"`
			Text             string `json:"text"`
			ReasoningContent string `json:"reasoning_content"`
		}

		if err := json.Unmarshal(respBody, &openaiResp); err != nil {
			logger.Errorf(c.Request.Context(), "unmarshal response failed: %s", err.Error())
			return string(respBody), ""
		}

		// 优先检查 message.content (chat completions)
		if len(openaiResp.Choices) > 0 {
			choice := openaiResp.Choices[0]
			reasoning := choice.Message.ReasoningContent
			if reasoning == "" {
				reasoning = choice.ReasoningContent
			}
			if choice.Message.Content != "" {
				return choice.Message.Content, reasoning
			}
			if choice.Text != "" {
				return choice.Text, reasoning
			}
			if reasoning != "" {
				return "", reasoning
			}
			if len(choice.Message.ToolCalls) > 0 {
				return "", ""
			}
		}
		if openaiResp.Text != "" {
			return openaiResp.Text, openaiResp.ReasoningContent
		}
		if openaiResp.ReasoningContent != "" {
			return "", openaiResp.ReasoningContent
		}
		return string(respBody), ""
	}

	// 对于流式响应，从上下文中获取收集器
	collector, exists := c.Get("stream_response_collector")
	if exists {
		if streamCollector, ok := collector.(*StreamResponseCollector); ok {
			return streamCollector.GetContent()
		}
	}

	return "", ""
}

// StreamResponseCollector 用于收集流式响应
type StreamResponseCollector struct {
	content          strings.Builder
	reasoningContent strings.Builder
	sseBuffer        strings.Builder
	diagnostic       relayDiagnosticSummary
	toolCallKeys     map[string]struct{}
	c                *gin.Context
}

func NewStreamResponseCollector(c *gin.Context) *StreamResponseCollector {
	return &StreamResponseCollector{
		content:          strings.Builder{},
		reasoningContent: strings.Builder{},
		c:                c,
	}
}

// Reset 重置内容收集缓冲（用于多轮 Agent 循环进入终答阶段时清理上一轮前置过渡语）
func (c *StreamResponseCollector) Reset() {
	c.content.Reset()
	c.reasoningContent.Reset()
	c.sseBuffer.Reset()
	c.diagnostic = relayDiagnosticSummary{}
	c.toolCallKeys = nil
}

func (c *StreamResponseCollector) Collect(chunk []byte) {
	c.sseBuffer.Write(chunk)
	normalized := strings.ReplaceAll(c.sseBuffer.String(), "\r\n", "\n")
	for {
		idx := strings.Index(normalized, "\n\n")
		if idx < 0 {
			break
		}
		c.collectSSEEvent(normalized[:idx])
		normalized = normalized[idx+2:]
	}
	c.sseBuffer.Reset()
	if normalized != "" {
		c.sseBuffer.WriteString(normalized)
	}
}

func (c *StreamResponseCollector) collectSSEEvent(event string) {
	dataContent, isDone, ok := extractSSEDataContent([]byte(event))
	if !ok {
		return
	}
	if isDone {
		c.diagnostic.StreamTerminatedNormally = true
		return
	}
	var streamResp struct {
		Choices []struct {
			Index *int `json:"index"`
			Delta struct {
				Content          *string `json:"content"`
				ReasoningContent *string `json:"reasoning_content"`
				ToolCalls        []struct {
					Index *int   `json:"index"`
					ID    string `json:"id"`
				} `json:"tool_calls"`
			} `json:"delta"`
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(dataContent), &streamResp); err != nil || len(streamResp.Choices) == 0 {
		return
	}
	for choicePosition, choice := range streamResp.Choices {
		if choicePosition == 0 {
			delta := choice.Delta
			if delta.Content != nil && *delta.Content != "" {
				c.content.WriteString(*delta.Content)
				c.diagnostic.VisibleAnswerChars += utf8.RuneCountInString(*delta.Content)
			}
			if delta.ReasoningContent != nil && *delta.ReasoningContent != "" {
				c.reasoningContent.WriteString(*delta.ReasoningContent)
			}
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				c.diagnostic.FinishReason = *choice.FinishReason
			}
		}
		choiceIndex := choicePosition
		if choice.Index != nil {
			choiceIndex = *choice.Index
		}
		for _, toolCall := range choice.Delta.ToolCalls {
			key := ""
			if toolCall.Index != nil {
				key = fmt.Sprintf("choice:%d:index:%d", choiceIndex, *toolCall.Index)
			} else if toolCall.ID != "" {
				key = fmt.Sprintf("choice:%d:id:%s", choiceIndex, toolCall.ID)
			}
			if key != "" {
				if c.toolCallKeys == nil {
					c.toolCallKeys = make(map[string]struct{})
				}
				c.toolCallKeys[key] = struct{}{}
			}
		}
	}
	c.diagnostic.UniqueToolCallCount = len(c.toolCallKeys)
}

func (c *StreamResponseCollector) DiagnosticSummary() relayDiagnosticSummary {
	return c.diagnostic
}

func (c *StreamResponseCollector) GetContent() (string, string) {
	return c.content.String(), c.reasoningContent.String()
}

// StreamResponseInterceptor 用于拦截和收集流式响应
type StreamResponseInterceptor struct {
	gin.ResponseWriter
	collector         *StreamResponseCollector
	c                 *gin.Context
	sseBuffer         strings.Builder
	deltaBuf          compactDeltaBuffer
	citationSanitizer *StreamCitationSanitizer
	thoughtSanitizer  streamThoughtSanitizer
	mu                sync.Mutex
	flushTimer        *time.Timer
}

type compactDeltaBuffer struct {
	content   strings.Builder
	reasoning strings.Builder
	lastFlush time.Time
}

// Write 实现 ResponseWriter 接口
func (w *StreamResponseInterceptor) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if config.IsSSECompactMode() || w.citationSanitizer != nil {
		return w.writeCompactSSE(b)
	}
	// 收集响应内容
	w.collector.Collect(b)
	// 同时转发给客户端；客户端断开时不能把 broken pipe 返回给上游 adaptor，
	// 否则 adaptor 会停止读取上游流，导致后端无法继续生成并拿不到 [DONE]/finish_reason。
	logOpenClawSSEInterceptorTrace(w.c, "relay.interceptor.write", b)
	if n, err := w.ResponseWriter.Write(b); err != nil {
		if w.c != nil {
			w.c.Set("relay_client_write_disconnected", true)
		}
		return n, nil
	}
	w.observeOuterStreamDone(b)
	return len(b), nil
}

func (w *StreamResponseInterceptor) observeOuterStreamDone(b []byte) {
	if w == nil || w.c == nil || isInternalAgentStreamTurn(w.c) || len(b) == 0 {
		return
	}
	w.sseBuffer.Write(b)
	normalized := strings.ReplaceAll(w.sseBuffer.String(), "\r\n", "\n")
	for {
		idx := strings.Index(normalized, "\n\n")
		if idx < 0 {
			break
		}
		event := normalized[:idx]
		normalized = normalized[idx+2:]
		_, isDone, ok := extractSSEDataContent([]byte(event + "\n\n"))
		if ok && isDone {
			markStreamDone(w.c)
		}
	}
	w.sseBuffer.Reset()
	if normalized != "" {
		w.sseBuffer.WriteString(normalized)
	}
}

func openClawSSEInterceptorTraceEnabled() bool {
	value := strings.ToLower(strings.TrimSpace(os.Getenv("OPENCLAW_TRACE_DUPLICATES")))
	if value == "" {
		value = strings.ToLower(strings.TrimSpace(os.Getenv("OPENCLAW_DIAG_LOGS")))
	}
	return value == "1" || value == "true" || value == "yes"
}

func logOpenClawSSEInterceptorTrace(c *gin.Context, label string, chunk []byte) {
	if c == nil || c.Request == nil || !openClawSSEInterceptorTraceEnabled() {
		return
	}
	for _, summary := range summarizeOpenClawSSETraceChunk(chunk) {
		raw, err := json.Marshal(summary)
		if err != nil {
			logger.Infof(c.Request.Context(), "[openclaw-dup-trace] %s {}", label)
			continue
		}
		logger.Infof(c.Request.Context(), "[openclaw-dup-trace] %s %s", label, string(raw))
	}
}

func summarizeOpenClawSSETraceChunk(chunk []byte) []map[string]interface{} {
	text := strings.ReplaceAll(string(chunk), "\r\n", "\n")
	parts := strings.Split(text, "\n\n")
	summaries := make([]map[string]interface{}, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || !strings.HasPrefix(part, "data:") {
			continue
		}
		data, isDone, ok := extractSSEDataContent([]byte(part + "\n\n"))
		if !ok {
			continue
		}
		if isDone {
			summaries = append(summaries, map[string]interface{}{"done": true})
			continue
		}
		var payload map[string]interface{}
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			summaries = append(summaries, map[string]interface{}{"parse_error": true, "length": len(data)})
			continue
		}
		summaries = append(summaries, summarizeOpenClawSSEPayloadForTrace(payload))
	}
	return summaries
}

func summarizeOpenClawSSEPayloadForTrace(payload map[string]interface{}) map[string]interface{} {
	choice := firstRelayTraceChoice(payload)
	delta := relayTraceMapValue(choice["delta"])
	innerPayload := relayTraceMapValue(payload["payload"])
	timeline := relayTraceMapValue(innerPayload["openclaw_timeline"])
	content := toString(delta["content"])
	reasoning := toString(delta["reasoning_content"])
	return map[string]interface{}{
		"id":               toString(payload["id"]),
		"object":           toString(payload["object"]),
		"status":           toString(payload["status"]),
		"event_kind":       toString(payload["event_kind"]),
		"mode":             toString(payload["mode"]),
		"replace":          payload["replace"],
		"session_id":       toString(payload["session_id"]),
		"conversation_id":  toString(payload["conversation_id"]),
		"finish_reason":    toString(choice["finish_reason"]),
		"payload_seq":      innerPayload["seq"],
		"payload_rawSeq":   innerPayload["rawSeq"],
		"payload_runId":    toString(innerPayload["runId"]),
		"payload_state":    toString(innerPayload["state"]),
		"segment_id":       toString(firstRelayTraceNonEmpty(timeline["segment_id"], innerPayload["segment_id"])),
		"segment_type":     toString(firstRelayTraceNonEmpty(timeline["segment_type"], innerPayload["segment_type"])),
		"delta_index":      firstRelayTraceNonEmpty(timeline["delta_index"], innerPayload["delta_index"]),
		"visibility":       firstRelayTraceNonEmpty(timeline["visibility"], innerPayload["visibility"]),
		"final":            firstRelayTraceNonEmpty(timeline["final"], innerPayload["final"]),
		"content_length":   len(content),
		"content_hash":     shortRelayTraceHash(content),
		"reasoning_length": len(reasoning),
		"reasoning_hash":   shortRelayTraceHash(reasoning),
	}
}

func firstRelayTraceChoice(payload map[string]interface{}) map[string]interface{} {
	choices, ok := payload["choices"].([]interface{})
	if !ok || len(choices) == 0 {
		return map[string]interface{}{}
	}
	return relayTraceMapValue(choices[0])
}

func relayTraceMapValue(value interface{}) map[string]interface{} {
	if mapped, ok := value.(map[string]interface{}); ok {
		return mapped
	}
	if raw, ok := value.(json.RawMessage); ok && len(raw) > 0 && string(raw) != "null" {
		var decoded map[string]interface{}
		if err := json.Unmarshal(raw, &decoded); err == nil {
			return decoded
		}
	}
	return map[string]interface{}{}
}

func firstRelayTraceNonEmpty(values ...interface{}) interface{} {
	for _, value := range values {
		if toString(value) != "" {
			return value
		}
	}
	return nil
}

func shortRelayTraceHash(text string) string {
	if text == "" {
		return ""
	}
	sum := md5.Sum([]byte(text))
	return fmt.Sprintf("%x", sum)[:12]
}

func (w *StreamResponseInterceptor) writeCompactSSE(b []byte) (int, error) {
	w.sseBuffer.Write(b)
	normalized := strings.ReplaceAll(w.sseBuffer.String(), "\r\n", "\n")

	for {
		idx := strings.Index(normalized, "\n\n")
		if idx == -1 {
			break
		}
		event := normalized[:idx]
		normalized = normalized[idx+2:]
		if _, done, ok := extractSSEDataContent([]byte(event)); ok && done && w.citationSanitizer != nil {
			remaining := w.citationSanitizer.Feed(w.thoughtSanitizer.Flush()) + w.citationSanitizer.Flush()
			w.appendCompactDelta(remaining, "")
			if flushed := w.flushCompactDeltaBuffer(true); len(flushed) > 0 {
				w.collector.Collect(flushed)
				_, _ = w.ResponseWriter.Write(flushed)
			}
		}
		out, hasOutput := w.sanitizeSSEEvent(event)
		if !hasOutput {
			continue
		}
		outs, err := w.handleCompactEventOutput(out)
		if err != nil {
			return len(b), err
		}
		for _, chunk := range outs {
			w.collector.Collect(chunk)
			logOpenClawSSEInterceptorTrace(w.c, "relay.interceptor.compact_write", chunk)
			if _, err := w.ResponseWriter.Write(chunk); err != nil {
				if w.c != nil {
					w.c.Set("relay_client_write_disconnected", true)
				}
			}
		}
	}

	if flushed := w.flushCompactDeltaBuffer(false); len(flushed) > 0 {
		w.collector.Collect(flushed)
		logOpenClawSSEInterceptorTrace(w.c, "relay.interceptor.compact_flush", flushed)
		if _, err := w.ResponseWriter.Write(flushed); err != nil {
			if w.c != nil {
				w.c.Set("relay_client_write_disconnected", true)
			}
		}
	}

	w.sseBuffer.Reset()
	if normalized != "" {
		w.sseBuffer.WriteString(normalized)
	}
	return len(b), nil
}

func (w *StreamResponseInterceptor) handleCompactEventOutput(out []byte) ([][]byte, error) {
	dataContent, isDone, ok := extractSSEDataContent(out)
	if !ok {
		return [][]byte{out}, nil
	}
	if isDone {
		result := make([][]byte, 0, 2)
		if flushed := w.flushCompactDeltaBuffer(true); len(flushed) > 0 {
			result = append(result, flushed)
		}
		result = append(result, out)
		return result, nil
	}

	if !config.IsSSECompactMode() {
		return [][]byte{out}, nil
	}

	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(dataContent), &payload); err != nil {
		result := make([][]byte, 0, 2)
		if flushed := w.flushCompactDeltaBuffer(true); len(flushed) > 0 {
			result = append(result, flushed)
		}
		result = append(result, out)
		return result, nil
	}

	content, reasoning, canAggregate := canAggregateCompactChatPayload(payload)
	if !canAggregate {
		result := make([][]byte, 0, 2)
		if flushed := w.flushCompactDeltaBuffer(true); len(flushed) > 0 {
			result = append(result, flushed)
		}
		result = append(result, out)
		return result, nil
	}

	w.appendCompactDelta(content, reasoning)
	if flushed := w.flushCompactDeltaBuffer(false); len(flushed) > 0 {
		return [][]byte{flushed}, nil
	}
	return nil, nil
}

func extractSSEDataContent(out []byte) (string, bool, bool) {
	text := string(out)
	lines := strings.Split(text, "\n")
	dataLines := make([]string, 0, 1)
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimPrefix(line, "data:")
			payload = strings.TrimLeft(payload, " ")
			dataLines = append(dataLines, payload)
		}
	}
	if len(dataLines) == 0 {
		return "", false, false
	}
	dataContent := strings.Join(dataLines, "\n")
	if dataContent == "[DONE]" {
		return dataContent, true, true
	}
	return dataContent, false, true
}

func canAggregateCompactChatPayload(payload map[string]interface{}) (string, string, bool) {
	if payload == nil {
		return "", "", false
	}
	for key := range payload {
		if key != "id" && key != "object" && key != "created" && key != "model" && key != "choices" {
			return "", "", false
		}
	}
	if payload["object"] == "process.step" {
		return "", "", false
	}
	if _, hasMessageID := payload["message_id"]; hasMessageID {
		return "", "", false
	}
	if hasOpenClawStreamMetadata(payload) {
		return "", "", false
	}

	choices, ok := payload["choices"].([]interface{})
	if !ok || len(choices) != 1 {
		return "", "", false
	}
	choice, ok := choices[0].(map[string]interface{})
	if !ok {
		return "", "", false
	}
	if finishReason, exists := choice["finish_reason"]; exists && strings.TrimSpace(toString(finishReason)) != "" {
		return "", "", false
	}
	for k := range choice {
		if k != "delta" && k != "index" {
			return "", "", false
		}
	}
	delta, ok := choice["delta"].(map[string]interface{})
	if !ok || len(delta) == 0 {
		return "", "", false
	}
	for k := range delta {
		if k != "content" && k != "reasoning_content" {
			return "", "", false
		}
	}

	content := toString(delta["content"])
	reasoning := toString(delta["reasoning_content"])
	if content == "" && reasoning == "" {
		return "", "", false
	}
	return content, reasoning, true
}

func hasOpenClawStreamMetadata(payload map[string]interface{}) bool {
	if payload == nil {
		return false
	}
	openClawKeys := []string{
		"event_kind",
		"session_id",
		"conversation_id",
		"payload",
		"mode",
		"replace",
	}
	for _, key := range openClawKeys {
		if _, ok := payload[key]; ok {
			return true
		}
	}
	return false
}

func (w *StreamResponseInterceptor) appendCompactDelta(content string, reasoning string) {
	if content != "" {
		w.deltaBuf.content.WriteString(content)
	}
	if reasoning != "" {
		w.deltaBuf.reasoning.WriteString(reasoning)
	}
	if w.deltaBuf.lastFlush.IsZero() {
		w.deltaBuf.lastFlush = time.Now()
	}
	w.scheduleCompactDeltaFlushLocked()
}

func (w *StreamResponseInterceptor) scheduleCompactDeltaFlushLocked() {
	if w.flushTimer != nil {
		return
	}
	w.flushTimer = time.AfterFunc(compactChatDeltaFlushWindow, w.flushCompactDeltaOnTimer)
}

func (w *StreamResponseInterceptor) stopCompactDeltaFlushTimerLocked() {
	if w.flushTimer == nil {
		return
	}
	w.flushTimer.Stop()
	w.flushTimer = nil
}

func (w *StreamResponseInterceptor) flushCompactDeltaOnTimer() {
	w.mu.Lock()
	defer w.mu.Unlock()

	// The timer owns this firing. Clear it before flushing so a later append can
	// arm a fresh bounded window.
	w.flushTimer = nil
	flushed := w.flushCompactDeltaBuffer(true)
	if len(flushed) == 0 {
		return
	}
	w.collector.Collect(flushed)
	logOpenClawSSEInterceptorTrace(w.c, "relay.interceptor.compact_timer_flush", flushed)
	if _, err := w.ResponseWriter.Write(flushed); err != nil {
		return
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *StreamResponseInterceptor) flushCompactDeltaBuffer(force bool) []byte {
	content := w.deltaBuf.content.String()
	reasoning := w.deltaBuf.reasoning.String()
	if content == "" && reasoning == "" {
		return nil
	}

	shouldFlush := force
	if !shouldFlush {
		total := len(content) + len(reasoning)
		if total >= compactChatDeltaFlushChars {
			shouldFlush = true
		}
		if !shouldFlush {
			last := w.deltaBuf.lastFlush
			if last.IsZero() || time.Since(last) >= compactChatDeltaFlushWindow {
				shouldFlush = true
			}
		}
	}
	if !shouldFlush {
		return nil
	}

	delta := map[string]interface{}{}
	if content != "" {
		delta["content"] = content
	}
	if reasoning != "" {
		delta["reasoning_content"] = reasoning
	}
	payload := map[string]interface{}{
		"choices": []map[string]interface{}{
			{
				"delta": delta,
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil
	}

	w.deltaBuf.content.Reset()
	w.deltaBuf.reasoning.Reset()
	w.deltaBuf.lastFlush = time.Now()
	w.stopCompactDeltaFlushTimerLocked()
	return []byte("data: " + string(raw) + "\n\n")
}

func (w *StreamResponseInterceptor) sanitizeSSEEvent(event string) ([]byte, bool) {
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
		return []byte(event + "\n\n"), true
	}

	dataContent := strings.Join(dataLines, "\n")
	if dataContent == "[DONE]" {
		if isInternalAgentStreamTurn(w.c) {
			// Internal agent-loop turns should not mark/defer the outer stream done state.
			// Pass through so the inner collector can finalize its buffers.
			return []byte("data: [DONE]\n\n"), true
		}
		if shouldDeferStreamDone(w.c) {
			w.c.Set("stream_response_done_deferred", true)
			return nil, false
		}
		if w.c != nil {
			markStreamDone(w.c)
		}
		return []byte("data: [DONE]\n\n"), true
	}

	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(dataContent), &payload); err != nil {
		return []byte("data: " + dataContent + "\n\n"), true
	}
	if errPayload, ok := payload["error"].(map[string]interface{}); ok {
		enrichSSEErrorPayload(w.c, payload, errPayload)
		rebuilt, err := json.Marshal(payload)
		if err != nil {
			return []byte("data: " + dataContent + "\n\n"), true
		}
		return []byte("data: " + string(rebuilt) + "\n\n"), true
	}

	if payload["object"] != "chat.completion.chunk" && payload["choices"] == nil {
		rebuilt, err := json.Marshal(payload)
		if err != nil {
			return []byte("data: " + dataContent + "\n\n"), true
		}
		return []byte("data: " + string(rebuilt) + "\n\n"), true
	}

	choices, hasChoices := payload["choices"].([]interface{})
	if hasChoices {
		for _, choiceAny := range choices {
			choice, ok := choiceAny.(map[string]interface{})
			if !ok {
				continue
			}
			delta, _ := choice["delta"].(map[string]interface{})
			if delta != nil && w.citationSanitizer != nil {
				content := w.thoughtSanitizer.Add(toString(delta["content"]))
				finished := toString(choice["finish_reason"]) != ""
				if finished {
					content += w.thoughtSanitizer.Flush()
				}
				content = w.citationSanitizer.Feed(content)
				if finished {
					content += w.citationSanitizer.Flush()
				}
				if content != "" {
					delta["content"] = content
				} else {
					delete(delta, "content")
				}
			}
		}

		if config.IsSSECompactMode() {
			// null logprobs carries no token-probability information. Compact
			// Agent streams omit it, while legacy OpenAI-compatible streams keep
			// their original wire shape for compatibility.
			omitNullStreamChoiceLogprobs(choices)
			choices = compactSanitizeChoices(choices)
			payload["choices"] = choices
		}
		if len(choices) == 0 {
			if _, hasMessageID := payload["message_id"]; !hasMessageID {
				return nil, false
			}
		} else if config.IsSSECompactMode() && shouldDropCompactChatChunk(choices) {
			return nil, false
		}
	}

	if config.IsSSECompactMode() {
		delete(payload, "usage")
		delete(payload, "system_fingerprint")
		_, hasMessageID := payload["message_id"]
		if !hasMessageID && !hasFinalChatChunkFinishReason(choices) {
			delete(payload, "id")
			delete(payload, "created")
			delete(payload, "model")
			delete(payload, "object")
		}
	}

	rebuilt, err := json.Marshal(payload)
	if err != nil {
		return []byte("data: " + dataContent + "\n\n"), true
	}
	return []byte("data: " + string(rebuilt) + "\n\n"), true
}

func omitNullStreamChoiceLogprobs(choices []interface{}) {
	for _, choiceAny := range choices {
		choice, ok := choiceAny.(map[string]interface{})
		if !ok {
			continue
		}
		if logprobs, exists := choice["logprobs"]; exists && logprobs == nil {
			delete(choice, "logprobs")
		}
	}
}

func isInternalAgentStreamTurn(c *gin.Context) bool {
	if c == nil {
		return false
	}
	if value, ok := c.Get("agent_internal_stream_turn"); ok {
		if internal, ok := value.(bool); ok && internal {
			return true
		}
	}
	return false
}

func shouldDeferStreamDone(c *gin.Context) bool {
	if c == nil || !config.IsSSECompactMode() {
		return false
	}
	if isInternalAgentStreamTurn(c) {
		return false
	}
	if value, ok := c.Get("defer_stream_done"); ok {
		if enabled, ok := value.(bool); ok {
			return enabled
		}
	}
	return false
}

func installDeferredStreamDone(c *gin.Context) func() {
	if c == nil {
		return func() {}
	}
	logger.Infof(c, "【诊断-流结束】安装 deferred DONE: request_id=%s writer=%T", helper.GetRequestID(c.Request.Context()), c.Writer)
	c.Set("defer_stream_done", true)
	if _, exists := c.Get(streamTerminalWriterGinKey); !exists {
		c.Set(streamTerminalWriterGinKey, unwrapStreamResponseWriter(c.Writer))
	}
	return func() {
		logger.Infof(c, "【诊断-流结束】开始执行 deferred DONE cleanup: request_id=%s", helper.GetRequestID(c.Request.Context()))
		flushDeferredStreamDone(c)
		logger.Infof(c, "【诊断-流结束】完成执行 deferred DONE cleanup: request_id=%s done=%v deferred=%v", helper.GetRequestID(c.Request.Context()), c.GetBool("stream_response_done"), c.GetBool("stream_response_done_deferred"))
	}
}

func markDeferredStreamDone(c *gin.Context) {
	if c == nil || !config.IsSSECompactMode() || isInternalAgentStreamTurn(c) {
		return
	}
	c.Set("stream_response_done_deferred", true)
}

func markStreamDone(c *gin.Context) {
	if c == nil {
		return
	}
	c.Set("stream_response_done", true)
}

func flushDeferredStreamDone(c *gin.Context) {
	if c == nil {
		return
	}
	if isInternalAgentStreamTurn(c) {
		return
	}
	value, exists := c.Get("stream_response_done_deferred")
	if !exists {
		logger.Infof(c, "【诊断-流结束】未发现 deferred DONE 标记: request_id=%s", helper.GetRequestID(c.Request.Context()))
	} else if deferred, ok := value.(bool); !ok || !deferred {
		logger.Infof(c, "【诊断-流结束】deferred DONE 标记无效: request_id=%s value=%v", helper.GetRequestID(c.Request.Context()), value)
	}
	if doneVal, doneExists := c.Get("stream_response_done"); doneExists {
		if done, ok := doneVal.(bool); ok && done {
			logger.Infof(c, "【诊断-流结束】DONE 已标记完成，跳过重复发送: request_id=%s", helper.GetRequestID(c.Request.Context()))
			return
		}
	}
	deferred := false
	if value, exists := c.Get("stream_response_done_deferred"); exists {
		deferred, _ = value.(bool)
	}
	// In compact mode the final response may be assembled by the agent runtime
	// after all upstream streams have completed. In that path no outer upstream
	// [DONE] reaches the interceptor, so the request-level defer must still
	// guarantee one terminal frame.
	ensureTerminal := false
	if value, exists := c.Get("defer_stream_done"); exists {
		ensureTerminal, _ = value.(bool)
	}
	if !deferred && !ensureTerminal {
		return
	}
	// 在解包前强制刷新截获器缓冲，确保未满阈值的最后一段内容推送到客户端与收集器 (R8 修复)
	if flusher, ok := c.Writer.(http.Flusher); ok {
		flusher.Flush()
	}
	writer := unwrapStreamResponseWriter(c.Writer)
	if captured, exists := c.Get(streamTerminalWriterGinKey); exists {
		if capturedWriter, ok := captured.(gin.ResponseWriter); ok && capturedWriter != nil {
			writer = capturedWriter
		}
	}
	logger.Infof(c, "【诊断-流结束】写入 deferred DONE: request_id=%s writer=%T", helper.GetRequestID(c.Request.Context()), writer)
	if _, err := writer.Write([]byte("data: [DONE]\n\n")); err != nil {
		logger.Warnf(c, "flush deferred [DONE] failed: %v", err)
		return
	}
	if flusher, ok := writer.(http.Flusher); ok {
		flusher.Flush()
	}
	markStreamDone(c)
	c.Set("stream_response_done_deferred", false)
}

func unwrapStreamResponseWriter(writer gin.ResponseWriter) gin.ResponseWriter {
	current := writer
	for {
		interceptor, ok := current.(*StreamResponseInterceptor)
		if !ok {
			return current
		}
		next, ok := interceptor.ResponseWriter.(gin.ResponseWriter)
		if !ok {
			return current
		}
		current = next
	}
}

func shouldDropCompactChatChunk(choices []interface{}) bool {
	for _, choiceAny := range choices {
		choice, ok := choiceAny.(map[string]interface{})
		if !ok {
			return false
		}

		if finishReason, ok := choice["finish_reason"]; ok && finishReason != nil && strings.TrimSpace(toString(finishReason)) != "" {
			return false
		}

		delta, ok := choice["delta"].(map[string]interface{})
		if !ok {
			return false
		}

		if toolCalls, exists := delta["tool_calls"]; exists {
			if arr, ok := toolCalls.([]interface{}); ok && len(arr) > 0 {
				return false
			}
		}

		content := strings.TrimSpace(toString(delta["content"]))
		reasoning := strings.TrimSpace(toString(delta["reasoning_content"]))
		role := strings.TrimSpace(toString(delta["role"]))
		if content != "" || reasoning != "" {
			return false
		}
		if role == "" {
			return false
		}
	}
	return true
}

func hasFinalChatChunkFinishReason(choices []interface{}) bool {
	for _, choiceAny := range choices {
		choice, ok := choiceAny.(map[string]interface{})
		if !ok {
			return false
		}
		finishReason, ok := choice["finish_reason"]
		if !ok || finishReason == nil {
			return false
		}
		if strings.TrimSpace(toString(finishReason)) == "" {
			return false
		}
	}
	return len(choices) > 0
}

func compactSanitizeChoices(choices []interface{}) []interface{} {
	sanitized := make([]interface{}, 0, len(choices))
	singleChoice := len(choices) == 1
	for _, choiceAny := range choices {
		choice, ok := choiceAny.(map[string]interface{})
		if !ok {
			sanitized = append(sanitized, choiceAny)
			continue
		}

		normalized := make(map[string]interface{}, len(choice))
		for k, v := range choice {
			normalized[k] = v
		}
		if singleChoice && strings.TrimSpace(toString(normalized["index"])) == "0" {
			// Compact web streams always consume choices[0]. The zero index only
			// matters for OpenAI multi-choice compatibility, which legacy mode keeps.
			delete(normalized, "index")
		}

		finishReason, finishExists := normalized["finish_reason"]
		hasFinish := false
		if finishExists && finishReason != nil && strings.TrimSpace(toString(finishReason)) != "" {
			hasFinish = true
		} else {
			delete(normalized, "finish_reason")
		}

		delta, ok := normalized["delta"].(map[string]interface{})
		if ok {
			cleanDelta := make(map[string]interface{}, len(delta))
			for k, v := range delta {
				cleanDelta[k] = v
			}
			if role := strings.TrimSpace(toString(cleanDelta["role"])); role == "assistant" {
				delete(cleanDelta, "role")
			}
			// Whitespace-only deltas are meaningful in streamed Markdown. Models often
			// emit spaces and newlines in separate chunks, so only remove truly empty
			// values instead of trimming them before the check.
			if toString(cleanDelta["reasoning_content"]) == "" {
				delete(cleanDelta, "reasoning_content")
			}
			if toString(cleanDelta["content"]) == "" {
				delete(cleanDelta, "content")
			}
			if len(cleanDelta) == 0 {
				delete(normalized, "delta")
			} else {
				normalized["delta"] = cleanDelta
			}
		}

		if _, hasDelta := normalized["delta"]; !hasDelta && !hasFinish {
			continue
		}
		sanitized = append(sanitized, normalized)
	}
	return sanitized
}

func enrichSSEErrorPayload(c *gin.Context, payload map[string]interface{}, errPayload map[string]interface{}) {
	if errPayload == nil {
		return
	}

	if modelName := resolveSSEErrorModel(c, payload); modelName != "" {
		errPayload["model"] = modelName
	}
	if channelName, channelType, channelID := resolveSSEErrorChannel(c); channelName != "" || channelType != 0 || channelID != "" {
		if channelName != "" {
			errPayload["channel_name"] = channelName
		}
		if channelType != 0 {
			errPayload["channel_type"] = channelType
		}
		if channelID != "" {
			errPayload["channel_id"] = channelID
		}
	}
}

func resolveSSEErrorModel(c *gin.Context, payload map[string]interface{}) string {
	if payload != nil {
		if modelName := strings.TrimSpace(toString(payload["model"])); modelName != "" {
			return modelName
		}
	}
	if c == nil {
		return ""
	}
	if v, ok := c.Get("agent_loop_request_model"); ok {
		if modelName := strings.TrimSpace(toString(v)); modelName != "" {
			return modelName
		}
	}
	if v, ok := c.Get(ctxkey.RequestModel); ok {
		if modelName := strings.TrimSpace(toString(v)); modelName != "" {
			return modelName
		}
	}
	return ""
}

func resolveSSEErrorChannel(c *gin.Context) (string, int, string) {
	if c == nil {
		return "", 0, ""
	}
	if v, ok := c.Get(ctxkey.SelectedChannel); ok {
		if ch, ok := v.(*model.Channel); ok && ch != nil {
			channelID := ""
			if encoded, err := hashids.Encode(ch.ChannelID); err == nil {
				channelID = encoded
			}
			return ch.Name, ch.Type, channelID
		}
	}
	name := ""
	if v, ok := c.Get(ctxkey.ChannelName); ok {
		name = strings.TrimSpace(toString(v))
	}
	channelType := 0
	if v, ok := c.Get(ctxkey.Channel); ok {
		switch t := v.(type) {
		case int:
			channelType = t
		case int32:
			channelType = int(t)
		case int64:
			channelType = int(t)
		case float64:
			channelType = int(t)
		}
	}
	return name, channelType, ""
}

func toString(v interface{}) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

// WriteHeader 实现 ResponseWriter 接口
func (w *StreamResponseInterceptor) WriteHeader(statusCode int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ResponseWriter.WriteHeader(statusCode)
}

// Flush 实现 Flusher 接口
func (w *StreamResponseInterceptor) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if config.IsSSECompactMode() {
		if flushed := w.flushCompactDeltaBuffer(true); len(flushed) > 0 {
			w.collector.Collect(flushed)
			logOpenClawSSEInterceptorTrace(w.c, "relay.interceptor.compact_forced_flush", flushed)
			_, _ = w.ResponseWriter.Write(flushed)
		}
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// SetupStreamInterceptor 设置流式响应拦截器
func SetupStreamInterceptor(c *gin.Context) *StreamResponseCollector {
	if existing, ok := c.Writer.(*StreamResponseInterceptor); ok && existing != nil {
		c.Set("stream_response_collector", existing.collector)
		return existing.collector
	}
	collector := NewStreamResponseCollector(c)
	c.Set("stream_response_collector", collector)

	// 创建并设置拦截器
	interceptor := &StreamResponseInterceptor{
		ResponseWriter:    c.Writer,
		collector:         collector,
		c:                 c,
		citationSanitizer: NewStreamCitationSanitizer(c),
	}
	c.Writer = interceptor

	return collector
}
