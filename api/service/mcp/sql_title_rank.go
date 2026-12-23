package mcp

import (
	"sort"
	"strings"

	"github.com/53AI/53AIHub/model"
)

// fileHitsTitle 判断文件标题（路径 basename）是否命中查询词，与 ES 口径一致。
func fileHitsTitle(file model.File, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return false
	}
	return strings.Contains(strings.ToLower(model.ExtractSimpleBaseName(file.Path)), q) ||
		strings.Contains(strings.ToLower(model.ExtractSimpleFileName(file.Path)), q)
}

// sortFilesByTitleHitThenRank 先按标题命中分组，组内按访问排名，用于 recent_access。
func sortFilesByTitleHitThenRank(files []model.File, rank map[int64]int, query string) []model.File {
	sort.SliceStable(files, func(i, j int) bool {
		hi, hj := fileHitsTitle(files[i], query), fileHitsTitle(files[j], query)
		if hi != hj {
			return hi
		}
		ri, oki := rank[files[i].ID]
		rj, okj := rank[files[j].ID]
		if !oki {
			return false
		}
		if !okj {
			return true
		}
		return ri < rj
	})
	return files
}
