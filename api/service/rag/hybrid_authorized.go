package rag

// mergeHybridWithAuthorization applies authorization before RRF and truncation.
// The two retrieval channels have distinct score scales, and their candidates
// must be filtered independently before merging into a common top-K.
func (s *SearchService) mergeHybridWithAuthorization(vectors, lexical []SearchResultItem, topK int, authorize func([]SearchResultItem) ([]SearchResultItem, error)) ([]SearchResultItem, error) {
	var err error
	if authorize != nil {
		vectors, err = authorize(vectors)
		if err != nil {
			return nil, err
		}
		lexical, err = authorize(lexical)
		if err != nil {
			return nil, err
		}
	}
	return s.mergeSearchResults(vectors, lexical, topK), nil
}

func (s *SearchService) authorizedRAGChunkCandidates(eid int64, req *SearchRequest, vectors, lexical []SearchResultItem, topK int) ([]SearchResultItem, error) {
	if req == nil || req.SkipUserPermission || req.searchUserID == nil || *req.searchUserID <= 0 {
		return s.mergeHybridWithAuthorization(vectors, lexical, topK, nil)
	}
	userID := *req.searchUserID
	return s.mergeHybridWithAuthorization(vectors, lexical, topK, func(items []SearchResultItem) ([]SearchResultItem, error) {
		return s.filterResultsByFilePermission(eid, items, userID)
	})
}
