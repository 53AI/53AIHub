package rag

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/model"
)

const (
	ModelCapabilityVision    = "vision"
	ModelCapabilityToolCalls = "tool_calls"

	defaultCapabilityCircuitBreakerTTL = 30 * time.Minute
)

// ModelCapabilities 描述企业在后台配置的模型在运行时的真实能力视图。
type ModelCapabilities struct {
	SupportsVision       bool   `json:"supports_vision"`
	SupportsToolCalls    bool   `json:"supports_tool_calls"`
	SupportsDeepThinking bool   `json:"supports_deep_thinking"`
	ContextLength        int    `json:"context_length"`
	VisionSource         string `json:"vision_source"`
	ToolCallsSource      string `json:"tool_calls_source"`
}

type channelCapabilityConfigEnvelope struct {
	Capabilities *struct {
		Vision       *bool `json:"vision,omitempty"`
		ToolCalls    *bool `json:"tool_calls,omitempty"`
		DeepThinking *bool `json:"deep_thinking,omitempty"`
	} `json:"capabilities,omitempty"`
	ContextLength int `json:"context_length,omitempty"`
}

type capabilityCircuitEntry struct {
	expiresAt time.Time
}

var (
	capabilityCircuitMu      sync.RWMutex
	capabilityCircuitStore   = map[string]capabilityCircuitEntry{}
	capabilityCircuitNowFunc = time.Now
)

func capabilityCircuitKey(eid, channelID int64, modelName, capability string) string {
	return fmt.Sprintf("rag:model_cap:unsupported:%d:%d:%s:%s",
		eid, channelID, strings.ToLower(strings.TrimSpace(modelName)), strings.ToLower(strings.TrimSpace(capability)))
}

// MarkModelCapabilityUnsupported 记录某渠道模型在运行时明确不支持指定能力，短期内自动降级避免反复 400。
func MarkModelCapabilityUnsupported(eid, channelID int64, modelName, capability string) {
	MarkModelCapabilityUnsupportedWithTTL(eid, channelID, modelName, capability, defaultCapabilityCircuitBreakerTTL)
}

// MarkModelCapabilityUnsupportedWithTTL 支持指定 TTL（便于测试与按场景配置）。
func MarkModelCapabilityUnsupportedWithTTL(eid, channelID int64, modelName, capability string, ttl time.Duration) {
	if strings.TrimSpace(modelName) == "" || strings.TrimSpace(capability) == "" {
		return
	}
	if ttl <= 0 {
		ttl = defaultCapabilityCircuitBreakerTTL
	}
	key := capabilityCircuitKey(eid, channelID, modelName, capability)
	capabilityCircuitMu.Lock()
	capabilityCircuitStore[key] = capabilityCircuitEntry{expiresAt: capabilityCircuitNowFunc().Add(ttl)}
	capabilityCircuitMu.Unlock()
}

// IsModelCapabilityUnsupported 查询该渠道模型是否处于能力不支持熔断期内。
func IsModelCapabilityUnsupported(eid, channelID int64, modelName, capability string) bool {
	if strings.TrimSpace(modelName) == "" || strings.TrimSpace(capability) == "" {
		return false
	}
	key := capabilityCircuitKey(eid, channelID, modelName, capability)
	now := capabilityCircuitNowFunc()
	capabilityCircuitMu.RLock()
	entry, ok := capabilityCircuitStore[key]
	capabilityCircuitMu.RUnlock()
	if !ok {
		return false
	}
	if now.After(entry.expiresAt) {
		capabilityCircuitMu.Lock()
		if cur, exists := capabilityCircuitStore[key]; exists && now.After(cur.expiresAt) {
			delete(capabilityCircuitStore, key)
		}
		capabilityCircuitMu.Unlock()
		return false
	}
	return true
}

// ResetModelCapabilityCircuitBreakers 清空进程内能力熔断缓存（供测试使用）。
func ResetModelCapabilityCircuitBreakers() {
	capabilityCircuitMu.Lock()
	capabilityCircuitStore = map[string]capabilityCircuitEntry{}
	capabilityCircuitNowFunc = time.Now
	capabilityCircuitMu.Unlock()
}

// ResolveModelCapabilities 按“运行时熔断 > 渠道显式配置 > 模型目录 > 命名启发式 > 安全默认”解析模型能力。
func ResolveModelCapabilities(eid int64, channel *model.Channel, modelName string) ModelCapabilities {
	caps := ModelCapabilities{
		SupportsVision:    false,
		SupportsToolCalls: true,
		VisionSource:      "default",
		ToolCallsSource:   "default",
	}
	trimmedModel := strings.TrimSpace(modelName)
	var channelID int64
	var channelType int
	var env channelCapabilityConfigEnvelope
	if channel != nil {
		channelID = channel.ChannelID
		channelType = channel.Type
		if trimmedModel == "" {
			if parts := strings.Split(channel.Models, ","); len(parts) > 0 {
				trimmedModel = strings.TrimSpace(parts[0])
			}
		}
		if strings.TrimSpace(channel.Config) != "" {
			_ = json.Unmarshal([]byte(channel.Config), &env)
		}
	}

	loader := common.GetModelCatalogLoader()
	if loader != nil && trimmedModel != "" {
		if dt, err := loader.IsDeepThinkingModel(trimmedModel); err == nil && dt {
			caps.SupportsDeepThinking = true
		}
		if ctxLen := loader.GetModelContextLength(trimmedModel); ctxLen > 0 {
			caps.ContextLength = ctxLen
		}
	}
	if env.ContextLength > 0 {
		caps.ContextLength = env.ContextLength
	}
	if env.Capabilities != nil && env.Capabilities.DeepThinking != nil {
		caps.SupportsDeepThinking = *env.Capabilities.DeepThinking
	} else if !caps.SupportsDeepThinking && inferDeepThinkingByModelName(trimmedModel) {
		caps.SupportsDeepThinking = true
	}

	// 1. Vision 能力判定
	if IsModelCapabilityUnsupported(eid, channelID, trimmedModel, ModelCapabilityVision) {
		caps.SupportsVision = false
		caps.VisionSource = "runtime_circuit_breaker"
	} else if env.Capabilities != nil && env.Capabilities.Vision != nil {
		caps.SupportsVision = *env.Capabilities.Vision
		caps.VisionSource = "channel_config"
	} else if loader != nil && trimmedModel != "" {
		if vision, found := loader.IsVisionModel(channelType, trimmedModel); found {
			caps.SupportsVision = vision
			caps.VisionSource = "catalog"
		} else if inferVisionByModelName(trimmedModel) {
			caps.SupportsVision = true
			caps.VisionSource = "heuristic"
		}
	} else if inferVisionByModelName(trimmedModel) {
		caps.SupportsVision = true
		caps.VisionSource = "heuristic"
	}

	// 2. ToolCalls 能力判定
	if IsModelCapabilityUnsupported(eid, channelID, trimmedModel, ModelCapabilityToolCalls) {
		caps.SupportsToolCalls = false
		caps.ToolCallsSource = "runtime_circuit_breaker"
	} else if env.Capabilities != nil && env.Capabilities.ToolCalls != nil {
		caps.SupportsToolCalls = *env.Capabilities.ToolCalls
		caps.ToolCallsSource = "channel_config"
	} else if isKnownToolCallsUnsupportedModel(trimmedModel) {
		caps.SupportsToolCalls = false
		caps.ToolCallsSource = "heuristic"
	}

	return caps
}

func inferDeepThinkingByModelName(modelName string) bool {
	lower := strings.ToLower(strings.TrimSpace(modelName))
	if lower == "" {
		return false
	}
	for _, marker := range []string{"r1", "reasoner", "thinking", "z1"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func inferVisionByModelName(modelName string) bool {
	lower := strings.ToLower(strings.TrimSpace(modelName))
	if lower == "" {
		return false
	}
	for _, marker := range []string{
		"-vl", "_vl", "vl-", "vision", "omni", "gpt-4o", "gpt-4.1", "gpt-5",
		"claude-3", "claude-sonnet-4", "claude-opus-4", "gemini-", "glm-4v", "glm-4.5v", "glm-5v",
		"qwen-vl", "qwen2-vl", "qwen2.5-vl", "qwen3-vl", "internvl", "minicpm-v", "doubao-1-5-vision", "doubao-seed",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func isKnownToolCallsUnsupportedModel(modelName string) bool {
	lower := strings.ToLower(strings.TrimSpace(modelName))
	if lower == "" {
		return false
	}
	// 部分早期纯推理/轻量版本已知不支持 function calling，默认回退快轨
	for _, marker := range []string{"o1-mini", "o1-preview", "deepseek-r1-distill"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// IsToolCallsUnsupportedError 识别上游返回“渠道/模型不支持 tools/function_calling”的协议错误。
func IsToolCallsUnsupportedError(statusCode int, errMsg string) bool {
	if statusCode != 0 && statusCode != 400 && statusCode != 404 && statusCode != 422 && statusCode != 501 {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(errMsg))
	if lower == "" {
		return false
	}
	hasToolTerm := strings.Contains(lower, "tool") || strings.Contains(lower, "function_call") || strings.Contains(lower, "function call")
	if !hasToolTerm {
		return false
	}
	for _, indicator := range []string{
		"not support", "unsupported", "does not support", "doesn't support",
		"not allowed", "not implemented", "invalid parameter", "unknown field", "unrecognized",
		"不支持", "未支持",
	} {
		if strings.Contains(lower, indicator) {
			return true
		}
	}
	return false
}

// IsVisionUnsupportedError 识别上游返回“渠道/模型不支持图片/多模态输入”的协议错误。
func IsVisionUnsupportedError(statusCode int, errMsg string) bool {
	if statusCode != 0 && statusCode != 400 && statusCode != 422 && statusCode != 501 {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(errMsg))
	if lower == "" {
		return false
	}
	hasVisionTerm := strings.Contains(lower, "image") || strings.Contains(lower, "vision") || strings.Contains(lower, "multimodal") || strings.Contains(lower, "图片")
	if !hasVisionTerm {
		return false
	}
	for _, indicator := range []string{
		"not support", "unsupported", "does not support", "doesn't support",
		"cannot read", "not a multimodal", "unknown variant", "invalid content",
		"不支持", "未支持",
	} {
		if strings.Contains(lower, indicator) {
			return true
		}
	}
	return false
}
