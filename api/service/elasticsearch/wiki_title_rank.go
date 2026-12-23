package elasticsearch

import (
	"sort"
	"strings"
)

// wikiHitsTitle 判断 Wiki 标题是否命中查询词，与 SQL 兜底口径一致。
func wikiHitsTitle(item WikiSearchResult, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	return q != "" && strings.Contains(strings.ToLower(item.Title), q)
}

// sortWikiResultsByTitleHitThenRank 先按标题命中分组，组内按访问排名，用于 recent_access。
func sortWikiResultsByTitleHitThenRank(items []WikiSearchResult, ranks map[int64]int, query string) []WikiSearchResult {
	sort.SliceStable(items, func(i, j int) bool {
		hi, hj := wikiHitsTitle(items[i], query), wikiHitsTitle(items[j], query)
		if hi != hj {
			return hi
		}
		ri, oki := ranks[items[i].PageID]
		rj, okj := ranks[items[j].PageID]
		if !oki {
			return false
		}
		if !okj {
			return true
		}
		return ri < rj
	})
	return items
}
