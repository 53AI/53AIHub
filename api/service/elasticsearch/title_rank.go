package elasticsearch

import (
	"sort"
	"strings"
)

// titleHitBoost 是标题命中时叠加的固定分。取足够大的值，确保标题命中的总分一定高于
// 仅内容命中（BM25 分数通常在几十以内），实现「标题命中一定排在内容命中之上」的硬分区。
const titleHitBoost = 1000000

// titleHitShouldClause 返回给顶层 bool 查询追加的 should 子句：标题字段命中时叠加固定分。
// phrase 匹配分词后的标题；prefix 兜住纯数字文件名（如 2026091993502 查 2026）——
// filename_analyzer 把整串数字切成单个 token，phrase 查前缀永远不中，只有 prefix 能命中。
// 与主检索 buildFileNameQuery 的标题口径保持一致，避免 Go 侧 strings.Contains 判定为标题、
// ES 侧却没加分。不改 mapping、不依赖 doc_values，ES 在分页前算分，跨页生效。
func titleHitShouldClause(query string, fields ...string) map[string]interface{} {
	should := []map[string]interface{}{
		{"multi_match": map[string]interface{}{
			"query":  query,
			"fields": fields,
			"type":   "phrase",
		}},
	}
	if prefixValue := strings.ToLower(strings.TrimSpace(query)); prefixValue != "" {
		for _, field := range fields {
			should = append(should, map[string]interface{}{
				"prefix": map[string]interface{}{
					field: map[string]interface{}{"value": prefixValue},
				},
			})
		}
	}
	return map[string]interface{}{
		"constant_score": map[string]interface{}{
			"filter": map[string]interface{}{
				"bool": map[string]interface{}{
					"should":               should,
					"minimum_should_match": 1,
				},
			},
			"boost": titleHitBoost,
		},
	}
}

// rankMapFromIDs 把按访问顺序排列的 ID 列表转成「ID -> 排名」映射。
func rankMapFromIDs(ids []int64) map[int64]int {
	rank := make(map[int64]int, len(ids))
	for i, id := range ids {
		rank[id] = i
	}
	return rank
}

// fileNameHitsTitle 用与 SQL 兜底一致的口径判断标题（base_name/file_name）是否命中查询词。
func fileNameHitsTitle(result FileNameSearchResult, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return false
	}
	for _, title := range []string{result.BaseName, result.FileName} {
		if strings.Contains(strings.ToLower(title), q) {
			return true
		}
	}
	return false
}

// sortFileNameResultsByTitleHitThenRank 先按标题命中分组，组内保持原有顺序（稳定分区），
// 用于 recent_access 等由 Go 侧决定组内顺序的场景。
func sortFileNameResultsByTitleHitThenRank(results []FileNameSearchResult, rank map[int64]int, query string) []FileNameSearchResult {
	sort.SliceStable(results, func(i, j int) bool {
		hi, hj := fileNameHitsTitle(results[i], query), fileNameHitsTitle(results[j], query)
		if hi != hj {
			return hi
		}
		ri, oki := rank[results[i].FileID]
		rj, okj := rank[results[j].FileID]
		if !oki {
			return false
		}
		if !okj {
			return true
		}
		return ri < rj
	})
	return results
}
