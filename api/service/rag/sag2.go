package rag

import (
	"context"
	"strings"
	"time"

	"github.com/53AI/53AIHub/common/utils/env"
)

const (
	sag2OptionalBudget  = 1500 * time.Millisecond
	sag2ExpansionBudget = 600 * time.Millisecond
	sag2MinRemaining    = 100 * time.Millisecond
)

// SAG2Plan is scoped to one question and one resolved permission scope.
type SAG2Plan struct {
	question                    string
	years, targets, keywords    []string
	titles                      []string
	document                    string
	complex, retry, singleRound bool
	deadline                    time.Time
}

func NewSAG2Plan(eid int64, original, rewritten string, intent *IntentClassificationResult, started time.Time) *SAG2Plan {
	if !evidenceJudgeEnabled(eid) || !env.Bool("RAG_SAG2_ENABLED", true) {
		return nil
	}
	question := strings.TrimSpace(original)
	if question == "" {
		question = strings.TrimSpace(rewritten)
	}
	if question == "" {
		return nil
	}
	if started.IsZero() {
		started = time.Now()
	}
	firstTokenMS := env.Int("RAG_SAG2_FIRST_TOKEN_BUDGET_MS", 10000)
	if firstTokenMS <= 0 {
		firstTokenMS = 10000
	}
	p := &SAG2Plan{question: question, deadline: started.Add(time.Duration(firstTokenMS)*time.Millisecond - time.Second)}
	p.titles = sag2Document.FindAllString(question, 5)
	for _, year := range extractScopeYearTerms(question) {
		p.years = append(p.years, strings.TrimSuffix(year, "年"))
	}
	p.years = normalizeEntityKeywords(p.years)
	p.complex = len(p.titles) > 1 || len(p.years) > 1 || DetectDocumentQATask(question) != DocumentQATaskLookup || strings.Contains(question, "不同")
	if intent != nil {
		p.document = strings.TrimSpace(intent.DocumentType)
		p.targets = normalizeEntityKeywords(intent.TargetKeywords)
		p.keywords = normalizeEntityKeywords(intent.Keywords)
		p.complex = p.complex || intent.EnhancedRetrieval || intent.MultiDocAggregation || intent.Intent == "COMPLEX_AGENT" || len(p.targets) > 1
	}
	return p
}

// NewSAG2SubqueryPlan 为单次工具调用或独立题目选证。后续检索由外层编排，避免嵌套补查。
func NewSAG2SubqueryPlan(eid int64, query string) *SAG2Plan {
	p := NewSAG2Plan(eid, query, "", nil, time.Now())
	if p != nil {
		p.singleRound = true
	}
	return p
}

func (p *SAG2Plan) budget(ctx context.Context, window time.Duration) (context.Context, context.CancelFunc) {
	deadline := time.Now().Add(window)
	// Leave time to return the last complete result before the search engine cancels.
	if parent, ok := ctx.Deadline(); ok && parent.Add(-50*time.Millisecond).Before(deadline) {
		deadline = parent.Add(-50 * time.Millisecond)
	}
	if p.deadline.Before(deadline) {
		deadline = p.deadline
	}
	return context.WithDeadline(ctx, deadline)
}

// ZeroHitRetry shares the single expansion slot with evidence-guided search.
func (p *SAG2Plan) ZeroHitRetry(ctx context.Context) (context.Context, context.CancelFunc, *SAG2Plan) {
	if p == nil {
		return ctx, func() {}, nil
	}
	retry := *p
	retry.retry = true
	ctx, cancel := p.budget(ctx, sag2ExpansionBudget)
	return ctx, cancel, &retry
}

func (p *SAG2Plan) KeepRerank() bool {
	return p == nil || env.Bool("RAG_SAG2_KEEP_RERANK", false)
}

// Interleave rewrites at equal ranks. Identical text in different files may
// describe different versions, so only suppress duplicates within a file.
func sag2Pool(batch []BatchSearchResult) ([]SearchResultItem, map[int64]bool) {
	var pool []SearchResultItem
	seen := make(map[int64]bool)
	type source struct {
		file int64
		text string
	}
	texts := make(map[source]bool)
	for rank := 0; ; rank++ {
		more := false
		for _, result := range batch {
			if result.Error != nil || rank >= len(result.Results) {
				continue
			}
			more = true
			item := result.Results[rank]
			key := source{item.FileID, strings.TrimSpace(strings.TrimPrefix(item.Content, item.FileName+"\n"))}
			if seen[item.ChunkID] {
				continue
			}
			seen[item.ChunkID] = true
			if key.text == "" || texts[key] {
				continue
			}
			texts[key] = true
			pool = append(pool, item)
		}
		if !more {
			break
		}
	}
	return pool, seen
}

// SearchQuestion is called only for rewrites of a single KB question. The
// public batch search API keeps independent questions and their scores apart.
func (s *SearchService) SearchQuestion(ctx context.Context, eid int64, reqs []*SearchRequest, userID *int64, p *SAG2Plan) ([]BatchSearchResult, []SearchResultItem, []EvidenceJudgeTrace, error) {
	requests := make([]*SearchRequest, len(reqs))
	for i, req := range reqs {
		requests[i] = cloneSearchRequest(req)
		requests[i].deferEvidence = true
		requests[i].SkipEntityScopeNarrowing = true
	}
	batch, err := s.SearchBatch(ctx, eid, requests, userID)
	if err != nil || len(batch) == 0 {
		return batch, nil, nil, err
	}
	pool, seen := sag2Pool(batch)
	if p.retry {
		return batch, pool, nil, nil
	}
	start := time.Now()
	judgeCtx, cancel := p.budget(ctx, sag2OptionalBudget)
	defer cancel()
	req := requests[0]
	req.searchUserID = userID
	selected, traces := s.selectEvidence(judgeCtx, eid, req, p, pool, seen)
	traces[0].PoolCount = len(pool)
	for i := range batch {
		if batch[i].Error != nil {
			continue
		}
		if batch[i].StageTimings == nil {
			batch[i].StageTimings = make(map[string]int64)
		}
		batch[i].StageTimings["sag2_ms"] = time.Since(start).Milliseconds()
		for _, trace := range traces {
			batch[i].StageTimings["evidence_judge_ms"] += trace.ElapsedMs
			batch[i].StageTimings["sag2_expansion_ms"] += trace.ExpansionMs
		}
	}
	// Final selection is question-wide, independent of the order inside each round.
	chosen := make(map[int64]bool)
	for i, item := range selected {
		if req.TopK > 0 && i >= req.TopK {
			break
		}
		chosen[item.ChunkID] = true
	}
	for i := range traces {
		if len(traces[i].Candidates) == 0 {
			if traces[i].Round == 1 {
				traces[i].SelectedCount = len(chosen)
			}
			continue
		}
		traces[i].SelectedCount = 0
		for j := range traces[i].Candidates {
			candidate := &traces[i].Candidates[j]
			candidate.Selected = chosen[candidate.ChunkID]
			if candidate.Selected {
				traces[i].SelectedCount++
			}
		}
	}
	return batch, selected, traces, nil
}

func (s *SearchService) selectEvidence(ctx context.Context, eid int64, req *SearchRequest, p *SAG2Plan, pool []SearchResultItem, seen map[int64]bool) ([]SearchResultItem, []EvidenceJudgeTrace) {
	trace := EvidenceJudgeTrace{Query: p.question, Enabled: true, Status: "skipped", Round: 1, CandidateCount: len(pool)}
	deadline, _ := ctx.Deadline()
	switch {
	case len(pool) == 0:
		trace.StopReason = "no_candidates"
	case time.Until(deadline) < sag2MinRemaining || ctx.Err() != nil:
		trace.StopReason = "budget_exhausted"
	case !p.complex && p.directHit(pool[0]):
		trace.StopReason = "direct_hit"
	}
	if trace.StopReason != "" {
		return pool, []EvidenceJudgeTrace{trace}
	}
	ordered := p.prioritize(pool)
	n := min(len(ordered), SAG2CandidateLimit)
	ranked, first := s.scoreEvidence(ctx, eid, p.question, ordered[:n], nil, true)
	first.Round = 1
	if first.Status != "success" {
		return pool, []EvidenceJudgeTrace{first}
	}
	var direct []SearchResultItem
	for _, item := range ranked {
		if first.supports(item) {
			direct = appendEvidence(direct, item)
		}
	}
	if len(direct) == 0 {
		first.StopReason = "no_direct_evidence"
		return pool, []EvidenceJudgeTrace{first}
	}
	direct = p.prioritize(direct)
	if p.singleRound {
		first.StopReason = "subquery_complete"
		return direct, []EvidenceJudgeTrace{first}
	}
	gaps := p.gaps(direct)
	switch {
	case len(gaps) == 0:
		first.StopReason = "covered"
	case !env.Bool("RAG_SAG2_EXPANSION_ENABLED", true):
		first.StopReason = "expansion_disabled"
	case time.Until(deadline) < sag2MinRemaining || ctx.Err() != nil:
		first.StopReason = "budget_exhausted"
	default:
		secondCtx, cancel := p.budget(ctx, sag2ExpansionBudget)
		defer cancel()
		selected, second := s.supplementEvidence(secondCtx, eid, req, p, direct, ordered[n:], seen, gaps)
		return selected, []EvidenceJudgeTrace{first, second}
	}
	return direct, []EvidenceJudgeTrace{first}
}

func (s *SearchService) supplementEvidence(ctx context.Context, eid int64, req *SearchRequest, p *SAG2Plan, direct, unused []SearchResultItem, seen map[int64]bool, gaps []sag2Gap) ([]SearchResultItem, EvidenceJudgeTrace) {
	trace := EvidenceJudgeTrace{Query: p.question, Round: 2, Enabled: true, Status: "skipped"}
	anchors := direct[:min(3, len(direct))]
	var extra []SearchResultItem
	for _, item := range unused {
		if p.fillsGap(item, gaps) {
			extra = append(extra, item)
		}
		if len(extra) == 12 {
			break
		}
	}
	if len(extra) == 0 {
		if req.SearchType == "vector" || !RAGChunkESReadEnabled(eid) {
			trace.StopReason = "lexical_disabled"
			return direct, trace
		}
		terms := p.expansionTerms(anchors, gaps)
		trace.ExpansionTerms = len(terms)
		if len(terms) == 0 {
			trace.StopReason = "no_new_terms"
			return direct, trace
		}
		expanded := cloneSearchRequest(req)
		expanded.Query = p.question
		for _, gap := range gaps[:min(4, len(gaps))] {
			expanded.Query += " " + gap.year + " " + gap.term
		}
		var err error
		started := time.Now()
		extra, err = s.expandEvidence(ctx, eid, expanded, terms, seen, 12)
		trace.ExpansionMs = time.Since(started).Milliseconds()
		if err != nil {
			trace.Status = "fallback"
			trace.StopReason = "expansion_failed"
			if ctx.Err() != nil {
				trace.StopReason = "budget_exhausted"
			}
			return direct, trace
		}
	}
	trace.NewCandidates = len(extra)
	deadline, _ := ctx.Deadline()
	if len(extra) == 0 {
		trace.StopReason = "no_new_candidates"
		return direct, trace
	}
	if ctx.Err() != nil || time.Until(deadline) < sag2MinRemaining {
		trace.StopReason = "budget_exhausted"
		return direct, trace
	}
	// Only compare new candidates with anchors evaluated in this same batch.
	ranked, second := s.scoreEvidence(ctx, eid, p.question, append(extra, anchors...), anchors, true)
	second.Round, second.ExpansionTerms, second.NewCandidates = 2, trace.ExpansionTerms, len(extra)
	second.ExpansionMs = trace.ExpansionMs
	if second.Status != "success" {
		return direct, second
	}
	second.StopReason = "no_improvement"
	for _, item := range ranked {
		if item.EvidenceInitialRank <= len(extra) && second.supports(item) && p.fillsGap(item, gaps) {
			before := len(direct)
			direct = appendEvidence(direct, item)
			if len(direct) > before {
				second.StopReason = "expanded"
			}
		}
	}
	return p.prioritize(direct), second
}

// Keep a whole cited passage when it already contains another one from the same file.
func appendEvidence(items []SearchResultItem, item SearchResultItem) []SearchResultItem {
	for _, existing := range items {
		if item.FileID == existing.FileID && strings.Contains(existing.Content, item.Content) {
			return items
		}
	}
	return append(items, item)
}

func (t EvidenceJudgeTrace) supports(item SearchResultItem) bool {
	threshold := 0.5 // System One's probability of a positive answer
	if t.Provider == "FastReasoning" {
		threshold = 0.7
	} // rubric in buildEvidenceJudgeRequestWithEvidence
	return item.EvidenceJudged && item.EvidenceScore >= threshold
}
