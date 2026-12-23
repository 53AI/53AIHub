package rag

import (
	"fmt"
	"html"
	"sort"
	"strings"

	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service/elasticsearch"
)

// scoreLexicalChunk uses verified overlapping source text, not an ES file-name
// match, as evidence that a document chunk answers the lexical search.
func scoreLexicalChunk(content string, fragments []string, query string, keywords []string) float64 {
	text := []rune(normalizeScopeText(content))
	if len(text) < 5 {
		return 0
	}
	source := string(text)
	best := 0.0
	for _, fragment := range fragments {
		clean := html.UnescapeString(strings.NewReplacer("<mark>", "", "</mark>", "").Replace(fragment))
		needle := []rune(normalizeScopeText(clean))
		if len(needle) < 5 {
			continue
		}
		matched := 0
		total := len(needle) - 4
		// Five-character shingles resist matching a wrong chapter merely because
		// common search terms occur throughout a long document.
		for i := 0; i < total; i++ {
			if strings.Contains(source, string(needle[i:i+5])) {
				matched++
			}
		}
		if matched < 3 {
			continue
		}
		score := float64(matched) / float64(total)
		if score > best {
			best = score
		}
	}
	// A highlight which cannot be verified inside a chunk is insufficient
	// evidence; in particular, do not fall back to an arbitrary first chunk.
	return best
}

// mapLexicalFileHits maps authorized file hits to actual, enabled document
// chunks. The caller checks permissions before calling this method.
func (s *SearchService) mapLexicalFileHits(eid int64, req *SearchRequest, hits []elasticsearch.RAGLexicalFileHit) ([]SearchResultItem, error) {
	if len(hits) == 0 {
		return []SearchResultItem{}, nil
	}
	allowedLibrary := make(map[int64]bool, len(req.LibraryIDs))
	for _, id := range req.LibraryIDs {
		allowedLibrary[id] = true
	}
	allowedFile := make(map[int64]bool, len(req.FileIDs))
	for _, id := range req.FileIDs {
		allowedFile[id] = true
	}
	fileIDs := make([]int64, 0, len(hits))
	ordered := make([]elasticsearch.RAGLexicalFileHit, 0, len(hits))
	seen := make(map[int64]bool, len(hits))
	for _, hit := range hits {
		if hit.FileID <= 0 || hit.LibraryID <= 0 || seen[hit.FileID] {
			continue
		}
		if len(allowedLibrary) > 0 && !allowedLibrary[hit.LibraryID] {
			continue
		}
		if len(allowedFile) > 0 && !allowedFile[hit.FileID] {
			continue
		}
		seen[hit.FileID] = true
		fileIDs = append(fileIDs, hit.FileID)
		ordered = append(ordered, hit)
	}
	if len(fileIDs) == 0 {
		return []SearchResultItem{}, nil
	}

	fileInfos, err := s.batchGetFileInfo(eid, fileIDs)
	if err != nil {
		return nil, err
	}
	approvedIDs := make([]int64, 0, len(fileIDs))
	for _, fileID := range fileIDs {
		if info := fileInfos[fileID]; info != nil && !info.IsDeleted {
			approvedIDs = append(approvedIDs, fileID)
		}
	}
	if len(approvedIDs) == 0 {
		return []SearchResultItem{}, nil
	}
	dbQuery := s.db.Where("eid = ? AND file_id IN ? AND status = ?", eid, approvedIDs, "enabled")
	if len(req.LibraryIDs) > 0 {
		dbQuery = dbQuery.Where("library_id IN ?", req.LibraryIDs)
	}
	if len(req.KnowledgeChunkIDs) > 0 {
		dbQuery = dbQuery.Where("id IN ?", req.KnowledgeChunkIDs)
	}
	if len(req.ChunkTypes) > 0 {
		dbQuery = dbQuery.Where("chunk_type IN ?", req.ChunkTypes)
	}
	var chunks []model.DocumentChunk
	// Memory is bounded, even for unusually large source documents. A capped
	// corpus that misses the relevant segment produces no fabricated citation.
	if err := dbQuery.Order("file_id, chunk_index").Limit(20000).Find(&chunks).Error; err != nil {
		return nil, fmt.Errorf("批量读取 ES 命中文档的知识分片失败: %w", err)
	}
	byFile := make(map[int64][]model.DocumentChunk)
	for _, chunk := range chunks {
		byFile[chunk.FileID] = append(byFile[chunk.FileID], chunk)
	}
	libraryIDs := make([]int64, 0, len(ordered))
	for _, hit := range ordered {
		libraryIDs = append(libraryIDs, hit.LibraryID)
	}
	libraryInfos, err := s.batchGetLibraryInfo(eid, libraryIDs)
	if err != nil {
		return nil, err
	}

	results := make([]SearchResultItem, 0, len(ordered)*3)
	for fileRank, hit := range ordered {
		candidates := make([]SearchResultItem, 0)
		for _, chunk := range byFile[hit.FileID] {
			if chunk.LibraryID != hit.LibraryID {
				continue
			}
			score := scoreLexicalChunk(chunk.Content, hit.Fragments, req.Query, req.EntityKeywords)
			if score < 0.10 {
				continue
			}
			info := fileInfos[hit.FileID]
			item := SearchResultItem{
				ChunkID: chunk.ID, KnowledgeChunkID: chunk.ID,
				KnowledgeChunkStatus: chunk.Status, FileID: chunk.FileID,
				LibraryID: chunk.LibraryID, Content: chunk.Content, Summary: chunk.Summary,
				Score:     score + 0.02/float64(fileRank+1),
				TextScore: score + 0.02/float64(fileRank+1), ChunkType: chunk.ChunkType,
				FileName: info.FileName, FilePath: info.FilePath, FileCreatedAt: info.FileCreatedAt,
			}
			if library := libraryInfos[chunk.LibraryID]; library != nil {
				item.LibraryName = library.LibraryName
				item.LibraryIcon = library.LibraryIcon
				item.SpaceID = library.SpaceID
				item.SpaceName = library.SpaceName
			}
			candidates = append(candidates, item)
		}
		sort.SliceStable(candidates, func(i, j int) bool {
			if candidates[i].Score == candidates[j].Score {
				return candidates[i].ChunkID < candidates[j].ChunkID
			}
			return candidates[i].Score > candidates[j].Score
		})
		if len(candidates) > 3 {
			candidates = candidates[:3]
		}
		results = append(results, candidates...)
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Score == results[j].Score {
			return results[i].ChunkID < results[j].ChunkID
		}
		return results[i].Score > results[j].Score
	})
	return results, nil
}
