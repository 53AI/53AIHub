package rag

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	DefaultBatchQAMinItems = 4
	DefaultBatchQAMaxItems = 100
)

// BatchQAItem 表示从批量多题输入中拆分出的单道独立题目。
type BatchQAItem struct {
	Index       int    `json:"index"`
	Label       string `json:"label"`
	Question    string `json:"question"`
	SearchQuery string `json:"search_query"`
}

// BatchQASplitResult 表示批量多题检测与拆分结果。
type BatchQASplitResult struct {
	IsBatchIndependentQuestions bool          `json:"is_batch_independent_questions"`
	Preamble                    string        `json:"preamble"`
	Items                       []BatchQAItem `json:"items"`
	Truncated                   bool          `json:"truncated"`
	OriginalCount               int           `json:"original_count"`
}

var (
	// 匹配独立题号行首：如 "1."、"1、"、"1)"、"(1)"、"（1）"、"第1题"、"Q1."、"题1："
	batchQuestionLinePattern = regexp.MustCompile(`^\s*(?:第\s*(\d{1,3})\s*题|[Qq]\s*(\d{1,3})|题\s*(\d{1,3})|[\(（]\s*(\d{1,3})\s*[\)）]|(\d{1,3})\s*[\.、\)）:：])\s*(.*)$`)
	batchOptionLinePattern   = regexp.MustCompile(`^\s*[\(（]?[A-Ha-h][\.、\)）:：\s]`)
	batchBlankOrChoiceMarker = regexp.MustCompile(`(?i)(?:\b[A-D]\s*[\.、\)）]|（\s*）|\(\s*\)|_{2,}|[？?]|对吗|对不对|是否正确|下列说法|下列关于|正确的是|错误的是|属于|应为|不低于|不应|多少|是什么)`)
	batchWriteTaskPreamble   = regexp.MustCompile(`(?:写一份|撰写|起草|帮我写|按以下.*要求|根据以下.*要求|生成.*方案|写一篇|润色|翻译以下|总结以下要点)`)
	batchQAPreambleHint      = regexp.MustCompile(`(?:核对|判断|回答|解答|做题|选择题|判断题|填空题|问答题|题库|标准|条款|对不对|是否正确|逐题|每题|校对|查证)`)
)

// DetectAndSplitBatchQuestions 对用户输入执行零 LLM 耗时的批量独立多题检测与结构化拆题。
// 为避免把普通“请按以下5点要求写方案”或操作日志误判为批量问答，需满足：
// 1. 识别出 >= minItems 道单调递增（允许跳号但方向递增）的编号项；
// 2. 非明确写作/起草指令，且存在足够比例的问答/选择/填空/核对特征。
func DetectAndSplitBatchQuestions(text string, minItems, maxItems int) *BatchQASplitResult {
	if minItems <= 0 {
		minItems = DefaultBatchQAMinItems
	}
	if maxItems <= 0 {
		maxItems = DefaultBatchQAMaxItems
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(normalized, "\n")

	var preambleLines []string
	var items []rawBatchQuestionItem
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if m := batchQuestionLinePattern.FindStringSubmatch(line); m != nil {
			numStr := firstNonEmptySubmatch(m[1:6])
			num, err := strconv.Atoi(numStr)
			rest := strings.TrimSpace(m[6])
			stemLine := i
			// 题库导出的“第 N 题”常独占一行。跨过空行取题干，不能吞掉下一题号。
			if (m[1] != "" || m[2] != "" || m[3] != "") && (rest == "" || rest == "：" || rest == ":") {
				stemLine++
				for stemLine < len(lines) && strings.TrimSpace(lines[stemLine]) == "" {
					stemLine++
				}
				rest = ""
				if stemLine < len(lines) && !batchQuestionLinePattern.MatchString(lines[stemLine]) {
					rest = strings.TrimSpace(lines[stemLine])
				}
			}
			if err == nil && num > 0 && isMonotonicQuestionNumber(len(items) > 0, lastRawItemNum(items), num) && rest != "" {
				i = stemLine
				items = append(items, rawBatchQuestionItem{
					num:   num,
					label: numStr,
					lines: []string{rest},
				})
				continue
			}
		}
		if len(items) == 0 {
			if trimmed != "" {
				preambleLines = append(preambleLines, trimmed)
			}
		} else if trimmed != "" {
			items[len(items)-1].lines = append(items[len(items)-1].lines, trimmed)
		}
	}

	res := &BatchQASplitResult{
		Preamble:      strings.TrimSpace(strings.Join(preambleLines, "\n")),
		OriginalCount: len(items),
	}
	if len(items) < minItems {
		return res
	}

	// 评估是否属于独立问答/核对清单（防误伤普通写作要点列表）
	qaSignalItems := 0
	for _, item := range items {
		joined := strings.Join(item.lines, "\n")
		if batchBlankOrChoiceMarker.MatchString(joined) {
			qaSignalItems++
			continue
		}
		for _, sub := range item.lines[1:] {
			if batchOptionLinePattern.MatchString(sub) {
				qaSignalItems++
				break
			}
		}
	}
	hasQAPreamble := batchQAPreambleHint.MatchString(res.Preamble)
	hasWritePreamble := batchWriteTaskPreamble.MatchString(res.Preamble)

	// 若前置指令明确要求“写方案/按要求起草”且多数条目没有题干/问号特征，判为非批量多题。
	if hasWritePreamble && qaSignalItems*2 < len(items) {
		return res
	}
	// 既无问答前置意图，又少于一半条目带问号/选项/核对特征 -> 不触发批处理。
	if !hasQAPreamble && qaSignalItems*2 < len(items) {
		return res
	}

	res.IsBatchIndependentQuestions = true
	limit := len(items)
	if limit > maxItems {
		limit = maxItems
		res.Truncated = true
	}
	res.Items = make([]BatchQAItem, 0, limit)
	for i := 0; i < limit; i++ {
		raw := items[i]
		fullQuestion := strings.TrimSpace(strings.Join(raw.lines, "\n"))
		res.Items = append(res.Items, BatchQAItem{
			Index:       i + 1,
			Label:       raw.label,
			Question:    fullQuestion,
			SearchQuery: buildBatchItemSearchQuery(raw.lines),
		})
	}
	return res
}

func firstNonEmptySubmatch(groups []string) string {
	for _, g := range groups {
		if g != "" {
			return g
		}
	}
	return ""
}

type rawBatchQuestionItem struct {
	num   int
	label string
	lines []string
}

func lastRawItemNum(items []rawBatchQuestionItem) int {
	if len(items) == 0 {
		return 0
	}
	return items[len(items)-1].num
}

func isMonotonicQuestionNumber(hasPrev bool, prev, next int) bool {
	if !hasPrev {
		return next <= 200
	}
	return next > prev && next-prev <= 20
}

// buildBatchItemSearchQuery 提取适合独立检索的精炼查询词（优先题干，过长时截断，避免选项噪音稀释语义）。
func buildBatchItemSearchQuery(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	var stemParts []string
	for idx, line := range lines {
		if idx > 0 && batchOptionLinePattern.MatchString(line) {
			break
		}
		stemParts = append(stemParts, line)
	}
	query := strings.TrimSpace(strings.Join(stemParts, " "))
	if query == "" {
		query = strings.TrimSpace(lines[0])
	}
	runes := []rune(query)
	if len(runes) > 160 {
		query = string(runes[:160])
	}
	return query
}
