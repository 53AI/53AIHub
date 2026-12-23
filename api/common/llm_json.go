package common

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/53AI/53AIHub/common/logger"
)

// llmJSONOptions 控制 LLM JSON 解析行为。
type llmJSONOptions struct {
	allowUnknownFields bool
}

// LLMJSONOption 是 ParseLLMJSONInto 的可选配置。
type LLMJSONOption func(*llmJSONOptions)

// WithAllowUnknownFields 让解析忽略目标结构之外的字段。
// 仅用于模型输出字段不完全受控的场景（如研究报告），默认仍严格拒绝未知字段。
func WithAllowUnknownFields() LLMJSONOption {
	return func(o *llmJSONOptions) { o.allowUnknownFields = true }
}

// IsTruncationError 判断 LLM JSON 解析错误是否为响应截断（unexpected EOF）。
// 当 LLM 返回的 JSON 被截断时，json.Decoder.Decode 返回 io.ErrUnexpectedEOF。
func IsTruncationError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}

// ParseLLMJSONInto 从 LLM 输出中提取并严格解析 JSON 到目标结构。
// 解析流程：
// 1. 收集候选 JSON（代码块内容、平衡括号片段、原始内容）
// 2. 逐个候选做严格 JSON 解码
// 3. 任一成功即返回；全部失败则返回统一错误
func ParseLLMJSONInto(ctx context.Context, content string, target any, opts ...LLMJSONOption) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if target == nil {
		return fmt.Errorf("LLM JSON 解析目标不能为空")
	}
	var options llmJSONOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}

	content = strings.TrimSpace(content)
	if content == "" {
		return fmt.Errorf("LLM 响应内容不能为空")
	}

	candidates := extractLLMJSONCandidates(content)
	if len(candidates) == 0 {
		return fmt.Errorf("无法从 LLM 响应中提取 JSON")
	}

	var lastErr error
	var truncationErr error
	for idx, candidate := range candidates {
		if err := strictDecodeJSON(candidate, target, options.allowUnknownFields); err != nil {
			lastErr = err
			if IsTruncationError(err) && truncationErr == nil {
				truncationErr = err
			}
			logger.Debugf(ctx, "【工具执行】LLM JSON 候选解析失败：已拒绝（候选序号%d，候选长度%d，错误%s）",
				idx+1, len([]rune(candidate)), err)
			if repaired, changed := repairLLMJSONStringLiterals(candidate); changed {
				if repairErr := strictDecodeJSON(repaired, target, options.allowUnknownFields); repairErr == nil {
					logger.Debugf(ctx, "【工具执行】LLM JSON 候选经字符串字面量修复后解析成功: 候选序号=%d, 候选长度=%d",
						idx+1, len([]rune(repaired)))
					return nil
				} else {
					lastErr = repairErr
					if IsTruncationError(repairErr) && truncationErr == nil {
						truncationErr = repairErr
					}
					logger.Debugf(ctx, "【工具执行】LLM JSON 候选修复后仍解析失败：已拒绝（候选序号%d，错误%s）",
						idx+1, repairErr)
				}
			}
			if normalized, changed := normalizeLLMJSONCandidate(candidate, target); changed {
				if normalizeErr := strictDecodeJSON(normalized, target, options.allowUnknownFields); normalizeErr == nil {
					logger.Debugf(ctx, "【工具执行】LLM JSON 候选经安全类型兼容后解析成功: 候选序号=%d, 候选长度=%d",
						idx+1, len([]rune(normalized)))
					return nil
				}
			}
			continue
		}

		if idx > 0 {
			logger.Debugf(ctx, "【工具执行】LLM JSON 解析命中后备候选: 候选序号=%d, 候选长度=%d",
				idx+1, len([]rune(candidate)))
		}
		return nil
	}

	if truncationErr != nil {
		return fmt.Errorf("LLM JSON 解析失败: %w", truncationErr)
	}
	return fmt.Errorf("LLM JSON 解析失败: %w", lastErr)
}

// normalizeLLMJSONCandidate 仅做明确、安全的类型兼容，不替代严格 JSON 校验。
// 当前只允许将 string/null 兼容为 []string，避免模型把单个别名误输出成标量时打断业务。
func normalizeLLMJSONCandidate(candidate string, target any) (string, bool) {
	var value any
	decoder := json.NewDecoder(strings.NewReader(candidate))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return "", false
	}

	normalized, changed := normalizeLLMJSONValue(value, reflect.TypeOf(target))
	if !changed {
		return "", false
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return "", false
	}
	return string(encoded), true
}

func normalizeLLMJSONValue(value any, targetType reflect.Type) (any, bool) {
	for targetType != nil && targetType.Kind() == reflect.Pointer {
		targetType = targetType.Elem()
	}
	if targetType == nil {
		return value, false
	}

	if value == nil {
		if targetType.Kind() == reflect.Slice && targetType.Elem().Kind() == reflect.String {
			return []any{}, true
		}
		return value, false
	}

	switch targetType.Kind() {
	case reflect.Slice:
		if targetType.Elem().Kind() == reflect.String {
			if scalar, ok := value.(string); ok {
				return []any{scalar}, true
			}
		}
		items, ok := value.([]any)
		if !ok {
			return value, false
		}
		changed := false
		for index := range items {
			normalized, itemChanged := normalizeLLMJSONValue(items[index], targetType.Elem())
			items[index] = normalized
			changed = changed || itemChanged
		}
		return items, changed
	case reflect.Struct:
		object, ok := value.(map[string]any)
		if !ok {
			return value, false
		}
		changed := false
		fieldTypes := jsonFieldTypes(targetType)
		for key, item := range object {
			fieldType, exists := fieldTypes[key]
			if !exists {
				continue
			}
			normalized, itemChanged := normalizeLLMJSONValue(item, fieldType)
			object[key] = normalized
			changed = changed || itemChanged
		}
		return object, changed
	case reflect.Map:
		object, ok := value.(map[string]any)
		if !ok || targetType.Key().Kind() != reflect.String {
			return value, false
		}
		changed := false
		for key, item := range object {
			normalized, itemChanged := normalizeLLMJSONValue(item, targetType.Elem())
			object[key] = normalized
			changed = changed || itemChanged
		}
		return object, changed
	default:
		return value, false
	}
}

func jsonFieldTypes(targetType reflect.Type) map[string]reflect.Type {
	fields := make(map[string]reflect.Type)
	for index := 0; index < targetType.NumField(); index++ {
		field := targetType.Field(index)
		if field.PkgPath != "" {
			continue
		}
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if name == "" {
			name = field.Name
		}
		if name != "-" {
			fields[name] = field.Type
		}
	}
	return fields
}

// ParseLLMJSON 是 ParseLLMJSONInto 的泛型包装，适合直接获取结构化返回值。
func ParseLLMJSON[T any](ctx context.Context, content string) (T, error) {
	var result T
	err := ParseLLMJSONInto(ctx, content, &result)
	return result, err
}

func strictDecodeJSON(candidate string, target any, allowUnknownFields bool) error {
	value := reflect.ValueOf(target)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		return fmt.Errorf("JSON target must be a non-nil pointer")
	}
	temporary := reflect.New(value.Elem().Type())
	decoder := json.NewDecoder(strings.NewReader(candidate))
	if !allowUnknownFields {
		decoder.DisallowUnknownFields()
	}
	decoder.UseNumber()

	if err := decoder.Decode(temporary.Interface()); err != nil {
		return err
	}

	// 严格校验：除了空白字符，不允许存在多余内容。
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("JSON 内容存在多余片段")
		}
		return err
	}

	value.Elem().Set(temporary.Elem())
	return nil
}

func repairLLMJSONStringLiterals(content string) (string, bool) {
	if strings.TrimSpace(content) == "" {
		return content, false
	}

	runes := []rune(content)
	var builder strings.Builder
	builder.Grow(len(content) + 16)

	inString := false
	escaped := false
	changed := false

	for index, r := range runes {
		if inString {
			if escaped {
				escaped = false
				builder.WriteRune(r)
				continue
			}

			switch r {
			case '\\':
				escaped = true
				builder.WriteRune(r)
			case '”':
				if nextJSONDelimiter(runes, index+1) {
					builder.WriteRune('"')
					inString = false
					changed = true
				} else {
					builder.WriteRune(r)
				}
			case '"':
				inString = false
				builder.WriteRune(r)
			case '\n':
				builder.WriteString(`\n`)
				changed = true
			case '\r':
				builder.WriteString(`\r`)
				changed = true
			case '\t':
				builder.WriteString(`\t`)
				changed = true
			default:
				if r < 0x20 {
					builder.WriteString(fmt.Sprintf(`\u%04x`, r))
					changed = true
					continue
				}
				builder.WriteRune(r)
			}
			continue
		}

		if r == '"' {
			inString = true
		}
		builder.WriteRune(r)
	}

	return builder.String(), changed
}

func nextJSONDelimiter(runes []rune, start int) bool {
	for _, r := range runes[start:] {
		switch r {
		case ' ', '\t', '\r', '\n':
			continue
		case ',', ']', '}':
			return true
		default:
			return false
		}
	}
	return false
}

func extractLLMJSONCandidates(content string) []string {
	if strings.TrimSpace(content) == "" {
		return nil
	}

	seen := make(map[string]struct{})
	candidates := make([]string, 0, 4)
	addCandidate := func(candidate string) {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			return
		}
		if _, ok := seen[candidate]; ok {
			return
		}
		seen[candidate] = struct{}{}
		candidates = append(candidates, candidate)
	}

	addSegments := func(text string) {
		runes := []rune(text)
		for i := 0; i < len(runes); i++ {
			if runes[i] != '{' && runes[i] != '[' {
				continue
			}
			if end, ok := scanBalancedJSONSegment(runes, i); ok {
				addCandidate(string(runes[i:end]))
				i = end - 1
			}
		}
	}
	for _, block := range extractCodeFenceContents(content) {
		addCandidate(block)
		addSegments(block)
	}
	addSegments(content)

	addCandidate(content)

	return candidates
}

func extractCodeFenceContents(content string) []string {
	lines := strings.Split(content, "\n")
	blocks := make([]string, 0, 2)

	inFence := false
	var current strings.Builder

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if inFence {
				block := strings.TrimSpace(current.String())
				if block != "" {
					blocks = append(blocks, block)
				}
				current.Reset()
				inFence = false
				continue
			}

			inFence = true
			current.Reset()
			continue
		}

		if inFence {
			current.WriteString(line)
			current.WriteByte('\n')
		}
	}

	if inFence {
		block := strings.TrimSpace(current.String())
		if block != "" {
			blocks = append(blocks, block)
		}
	}

	return blocks
}

func findFirstBalancedJSONSegment(content string) string {
	if strings.TrimSpace(content) == "" {
		return ""
	}

	runes := []rune(content)
	for start := 0; start < len(runes); start++ {
		open := runes[start]
		if open != '{' && open != '[' {
			continue
		}

		if end, ok := scanBalancedJSONSegment(runes, start); ok {
			segment := strings.TrimSpace(string(runes[start:end]))
			if segment != "" {
				return segment
			}
		}
	}

	return ""
}

func scanBalancedJSONSegment(runes []rune, start int) (int, bool) {
	if start < 0 || start >= len(runes) {
		return 0, false
	}

	open := runes[start]
	var close rune
	switch open {
	case '{':
		close = '}'
	case '[':
		close = ']'
	default:
		return 0, false
	}

	depth := 0
	inString := false
	escaped := false

	for i := start; i < len(runes); i++ {
		r := runes[i]

		if inString {
			if escaped {
				escaped = false
				continue
			}
			switch r {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}

		switch r {
		case '"':
			inString = true
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
	}

	return 0, false
}
