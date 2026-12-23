package rag

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/53AI/53AIHub/common"
)

var (
	sag2Document  = regexp.MustCompile(`《[^《》\n]{2,60}》`)
	sag2Reference = regexp.MustCompile(`(?:详见|参见|另见|依据|按照|参照)\s*(《[^《》\n]{2,60}》)`)
	sag2Clause    = regexp.MustCompile(`\b([A-Z]?\d+)(?:\.\d+){1,6}\b`)
	sag2Heading   = regexp.MustCompile(`(?m)^(?:#+\s*|[A-Z]?\d+(?:\.\d+)+\s*)(?:[A-Z]?\d+(?:\.\d+)*\s*)?([\p{Han}、/]{2,22})\s*$`)
	sag2Subject   = regexp.MustCompile(`(?:^|[\n。；：]|适用于|对于)([\p{Han}]{2,10}?)(?:应当|必须|不得|需要|可以|适用|是指)`)
	sag2Entity    = regexp.MustCompile(`(?:[A-Z]{2,6}\s+[A-Z]?\d{3,6}|[a-zA-Z]+[_-][a-zA-Z0-9_-]+)|[《“]([^”》\n]{2,24})[”》]`)
)

func (p *SAG2Plan) year(item SearchResultItem) string {
	for _, year := range p.years {
		if strings.Contains(item.FileName, year) {
			return year
		}
	}
	return ""
}

func (p *SAG2Plan) directHit(item SearchResultItem) bool {
	if len(p.years) > 0 && p.year(item) == "" {
		return false
	}
	if !p.matchesDocument(item.FileName) {
		return false
	}
	for _, term := range append(append([]string{}, p.targets...), p.keywords...) {
		if strings.Contains(item.Content, term) && strings.Contains(p.question, term) {
			return true
		}
	}
	return false
}

func (p *SAG2Plan) matchesDocument(name string) bool {
	if name == "" {
		return false
	}
	for _, title := range p.titles {
		if strings.Contains(name, strings.Trim(title, "《》")) {
			return true
		}
	}
	return strings.Contains(p.question, name) || (p.document != "" && strings.Contains(name, p.document))
}

// Reserve one position per requested version, then per distinct section or
// target. This never eliminates an item solely for an incomplete file name.
func (p *SAG2Plan) prioritize(items []SearchResultItem) []SearchResultItem {
	if len(items) < 2 {
		return items
	}
	// An explicit title outranks an incidental year match.
	if len(p.titles) > 0 || p.document != "" {
		items = append([]SearchResultItem(nil), items...)
		sort.SliceStable(items, func(i, j int) bool {
			return p.matchesDocument(items[i].FileName) && !p.matchesDocument(items[j].FileName)
		})
	}
	var first, sections, rest []SearchResultItem
	versions, groups := map[string]bool{}, map[string]bool{}
	for _, item := range items {
		year := p.year(item)
		match := year != "" || p.matchesDocument(item.FileName)
		if !match && (len(p.years) > 0 || p.document != "" || len(p.titles) > 0) {
			rest = append(rest, item)
			continue
		}
		group := item.FileName
		if m := sag2Clause.FindStringSubmatch(item.Content); m != nil {
			group += " " + m[1]
		}
		for _, term := range p.targets {
			if strings.Contains(item.Content, term) {
				group += " " + term
			}
		}
		switch {
		case year != "" && !versions[year]:
			first = append(first, item)
		case !groups[group]:
			sections = append(sections, item)
		default:
			rest = append(rest, item)
		}
		versions[year], groups[group] = true, true
	}
	return append(append(first, sections...), rest...)
}

// Preserve mixed-source positions and the configured reranker threshold.
func (p *SAG2Plan) PrioritizeSources(sources []SourceReference) {
	var positions []int
	var documents []SearchResultItem
	byID := make(map[int64]SourceReference)
	for i, source := range sources {
		if source.SourceType != "document" || !source.EvidenceJudged {
			continue
		}
		positions = append(positions, i)
		byID[source.ChunkID] = source
		documents = append(documents, SearchResultItem{FileName: source.FileName, Content: source.Content, ChunkID: source.ChunkID})
	}
	ordered := p.prioritize(documents)
	for i, item := range ordered {
		sources[positions[i]] = byID[item.ChunkID]
	}
}

func sag2Phrases(text string) []string {
	var phrases []string
	for _, pattern := range []*regexp.Regexp{sag2Heading, sag2Subject} {
		for _, m := range pattern.FindAllStringSubmatch(text, 6) {
			phrases = append(phrases, m[1])
		}
	}
	return phrases
}

// Missing version + subject pairs are search hints, never claims that a
// corresponding provision must exist.
type sag2Gap struct{ year, term string }

func (p *SAG2Plan) gaps(items []SearchResultItem) []sag2Gap {
	var gaps []sag2Gap
	var subjects []string
	documents := append([]string(nil), p.titles...)
	for _, item := range items {
		if p.complex && len(p.years) == 0 {
			for _, match := range sag2Reference.FindAllStringSubmatch(item.Content, 3) {
				documents = append(documents, match[1])
			}
		}
		if len(p.years) > 1 && p.year(item) != "" {
			for _, title := range extractMarkdownHeaderTitles(item.Content) {
				if !sag2Clause.MatchString(title) {
					subjects = append(subjects, sag2Phrases("## "+title)...)
				}
			}
			for _, m := range sag2Subject.FindAllStringSubmatch(item.Content, 4) {
				subjects = append(subjects, m[1])
			}
		}
	}
	subjects = normalizeEntityKeywords(subjects)
	for _, year := range p.years {
		for _, term := range append([]string{""}, subjects...) {
			gap := sag2Gap{year, term}
			if !p.covered(items, gap) {
				gaps = append(gaps, gap)
			}
		}
	}
	for _, term := range append(normalizeEntityKeywords(documents), p.targets...) {
		gap := sag2Gap{term: term}
		if !p.covered(items, gap) {
			gaps = append(gaps, gap)
		}
	}
	return gaps
}

func (p *SAG2Plan) covered(items []SearchResultItem, gap sag2Gap) bool {
	for _, item := range items {
		if strings.HasPrefix(gap.term, "《") {
			if strings.Contains(item.FileName, strings.Trim(gap.term, "《》")) {
				return true
			}
			continue
		}
		if (gap.year == "" || p.year(item) == gap.year) && strings.Contains(item.Content, gap.term) {
			return true
		}
	}
	return false
}

func (p *SAG2Plan) fillsGap(item SearchResultItem, gaps []sag2Gap) bool {
	for _, gap := range gaps {
		if p.covered([]SearchResultItem{item}, gap) {
			return true
		}
	}
	return false
}

// Rank local phrases without sending a term-frequency request per phrase.
func (p *SAG2Plan) expansionTerms(anchors []SearchResultItem, gaps []sag2Gap) []string {
	weights := map[string]float64{}
	var terms []string
	for i, item := range anchors {
		text := strings.TrimSpace(strings.TrimPrefix(item.Content, item.FileName))
		phrases := sag2Phrases(text)
		for _, ref := range sag2Reference.FindAllStringSubmatch(text, 3) {
			phrases = append(phrases, strings.Trim(ref[1], "《》"))
		}
		lines := strings.FieldsFunc(text, func(r rune) bool { return r == '。' || r == '\n' })
		for _, code := range common.ExtractStandardCodes(text) {
			phrases = append(phrases, code.Raw)
		}
		for _, m := range sag2Entity.FindAllString(text, 8) {
			phrases = append(phrases, strings.Trim(m, "《》“”"))
		}
		for _, term := range phrases {
			if utf8.RuneCountInString(term) < 2 || strings.Contains(p.question, term) || scopeYearPattern.FindString(term) == term {
				continue
			}
			switch term {
			case "规定", "要求", "内容", "说明", "范围", "标准", "定义", "目录", "附件", "通用要求", "基本要求":
				continue
			}
			weight := item.EvidenceScore / float64(i+1)
			for _, gap := range gaps {
				if strings.Trim(gap.term, "《》") == term {
					weight += 2
					break
				}
			}
			for _, line := range lines {
				if !strings.Contains(line, term) {
					continue
				}
				for _, kw := range p.keywords {
					if strings.Contains(line, kw) {
						weight += 0.5
						break
					}
				}
				break
			}
			freq := 0
			for _, other := range anchors {
				if strings.Contains(other.Content, term) {
					freq++
				}
			}
			if _, ok := weights[term]; !ok {
				terms = append(terms, term)
			}
			weights[term] = math.Max(weights[term], weight/float64(max(1, freq)))
		}
	}
	sort.SliceStable(terms, func(i, j int) bool { return weights[terms[i]] > weights[terms[j]] })
	return terms[:min(4, len(terms))]
}
