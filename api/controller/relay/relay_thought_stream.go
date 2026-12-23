package relay

import "strings"

// Canonical (folded) forms of provider tokenizer BOS/EOS markers. Provider
// variants differ only by fullwidth/ascii bars and the tokenizer underscore
// "▁"; foldProviderMarkers maps all of them onto these forms.
var providerSentenceTokens = []string{
	"<|begin_of_sentence|>", "<|end_of_sentence|>",
}

var allProviderTags = buildProviderTags()

func buildProviderTags() [][]rune {
	tags := make([][]rune, 0, 2+len(providerSentenceTokens))
	tags = append(tags, []rune("<think>"), []rune("</think>"))
	for _, token := range providerSentenceTokens {
		tags = append(tags, []rune(token))
	}
	return tags
}

var dsmlWord = []rune("DSML")

func foldRune(r rune) rune {
	switch r {
	case '▁':
		return '_'
	case '｜':
		return '|'
	}
	return r
}

func lowerRune(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r + ('a' - 'A')
	}
	return r
}

func prevSignificant(r []rune, i int) rune {
	for i--; i >= 0; i-- {
		if c := foldRune(r[i]); c != ' ' && c != '\t' && c != '\u00a0' {
			return c
		}
	}
	return 0
}

func nextSignificant(r []rune, i int) rune {
	for i++; i < len(r); i++ {
		if c := foldRune(r[i]); c != ' ' && c != '\t' && c != '\u00a0' {
			return c
		}
	}
	return 0
}

// foldProviderMarkers folds tokenizer variants into a canonical shape while
// keeping a map from each folded rune back to its index in src. Spaces that
// sit inside an unfinished <...> group are dropped, so
// "< | begin▁of▁sentence | >" folds to "<|begin_of_sentence|>".
func foldProviderMarkers(src []rune) ([]rune, []int) {
	norm := make([]rune, 0, len(src))
	idx := make([]int, 0, len(src))
	inAngle := false
	for i, r := range src {
		r = foldRune(r)
		if (r == ' ' || r == '\t' || r == '\u00a0') && inAngle {
			prev, next := prevSignificant(src, i), nextSignificant(src, i)
			if prev == '<' || prev == '|' || next == '|' || next == '>' {
				continue
			}
		}
		if r == '<' {
			inAngle = true
		}
		if r == '>' {
			inAngle = false
		}
		norm = append(norm, r)
		idx = append(idx, i)
	}
	return norm, idx
}

// origRange returns the original text for folded runes [from, to).
func origRange(src []rune, idx []int, from, to int) string {
	if from >= to || from < 0 || to > len(idx) {
		return ""
	}
	end := len(src)
	if to < len(idx) {
		end = idx[to]
	}
	return string(src[idx[from]:end])
}

func runeIndex(haystack, needle []rune) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		matched := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

func runesHaveTail(s, prefix []rune) bool {
	return len(prefix) <= len(s) && runeIndex(s[len(s)-len(prefix):], prefix) == 0
}

// dsmlTagEnd returns the folded index just past a DSML tag starting at p, or -1
// if norm[p:] is not a complete DSML tag. DSML tags are open-ended:
// "<|DSML|...>" where "..." is arbitrary payload up to the next '>'.
func dsmlTagEnd(norm []rune, p int) int {
	j := p
	if j >= len(norm) || norm[j] != '<' {
		return -1
	}
	j++
	if j >= len(norm) || norm[j] != '|' {
		return -1
	}
	for j < len(norm) && norm[j] == '|' {
		j++
	}
	for k, c := range dsmlWord {
		if j+k >= len(norm) || lowerRune(norm[j+k]) != lowerRune(c) {
			return -1
		}
	}
	j += len(dsmlWord)
	if j >= len(norm) || norm[j] != '|' {
		return -1
	}
	for j < len(norm) && norm[j] == '|' {
		j++
	}
	for j < len(norm) && norm[j] != '>' {
		j++
	}
	if j >= len(norm) {
		return -1
	}
	return j + 1
}

// dsmlPartialLen returns len(norm)-p when norm[p:] is an unfinished DSML tag
// (a prefix that could become one once more runes arrive), else 0.
func dsmlPartialLen(norm []rune, p int) int {
	j := p
	if j >= len(norm) || norm[j] != '<' {
		return 0
	}
	j++
	if j >= len(norm) || norm[j] != '|' {
		return 0
	}
	for j < len(norm) && norm[j] == '|' {
		j++
	}
	for k, c := range dsmlWord {
		if j+k >= len(norm) {
			return len(norm) - p
		}
		if lowerRune(norm[j+k]) != lowerRune(c) {
			return 0
		}
	}
	j += len(dsmlWord)
	if j >= len(norm) {
		return len(norm) - p
	}
	if norm[j] != '|' {
		return 0
	}
	for j < len(norm) && norm[j] == '|' {
		j++
	}
	for j < len(norm) && norm[j] != '>' {
		j++
	}
	if j < len(norm) {
		return 0 // complete tag, handled by dsmlTagEnd
	}
	return len(norm) - p
}

// earliestTag returns the earliest complete provider tag in norm: its folded
// [start, end) range and the thinking state after consuming it.
func earliestTag(norm []rune, thinking bool) (start, end int, newThinking bool, found bool) {
	start, end, newThinking = len(norm), 0, thinking
	consider := func(s, e int, tk bool) {
		if s < start {
			start, end, newThinking, found = s, e, tk, true
		}
	}
	for _, tag := range allProviderTags {
		if off := runeIndex(norm, tag); off >= 0 {
			tk := thinking
			switch string(tag) {
			case "<think>":
				tk = true
			case "</think>":
				tk = false
			}
			consider(off, off+len(tag), tk)
		}
	}
	for p := 0; p < len(norm); p++ {
		if e := dsmlTagEnd(norm, p); e > 0 {
			consider(p, e, thinking)
			break
		}
	}
	return
}

// trailingTagPrefixLen returns the length of the longest suffix of norm that
// could be the start of a provider tag, so unfinished tags survive across deltas.
func trailingTagPrefixLen(norm []rune) int {
	best := 0
	for _, tag := range allProviderTags {
		for n := 1; n < len(tag) && n <= len(norm); n++ {
			if n > best && runesHaveTail(norm, tag[:n]) {
				best = n
			}
		}
	}
	for p := 0; p < len(norm); p++ {
		if n := dsmlPartialLen(norm, p); n > best {
			best = n
		}
	}
	return best
}

// streamThoughtSanitizer keeps tagged reasoning and provider control markers
// out of answer content even when a provider splits them across deltas.
// Native reasoning_content stays separate.
type streamThoughtSanitizer struct {
	pending  string
	thinking bool
}

func (s *streamThoughtSanitizer) Add(chunk string) string {
	s.pending += chunk
	var out strings.Builder
	for s.pending != "" {
		orig := []rune(s.pending)
		norm, idx := foldProviderMarkers(orig)
		start, end, thinking, found := earliestTag(norm, s.thinking)
		if found {
			if !s.thinking {
				out.WriteString(origRange(orig, idx, 0, start))
			}
			s.pending = origRange(orig, idx, end, len(norm))
			s.thinking = thinking
			continue
		}
		keep := trailingTagPrefixLen(norm)
		if !s.thinking {
			out.WriteString(origRange(orig, idx, 0, len(norm)-keep))
		}
		s.pending = origRange(orig, idx, len(norm)-keep, len(norm))
		break
	}
	return out.String()
}

func (s *streamThoughtSanitizer) Flush() string {
	pending, thinking := s.pending, s.thinking
	s.pending, s.thinking = "", false
	if thinking {
		return ""
	}
	norm, _ := foldProviderMarkers([]rune(pending))
	// An unfinished control-tag prefix is protocol residue, not answer text.
	if len(norm) > 1 {
		for _, tag := range allProviderTags {
			if len(norm) < len(tag) && runeIndex(tag, norm) == 0 {
				return ""
			}
		}
		if dsmlPartialLen(norm, 0) == len(norm) {
			return ""
		}
	}
	return pending
}

func sanitizeThoughtContent(content string) string {
	// Backtick-delimited spans (fenced blocks and inline code) are examples or
	// user text: keep them verbatim so token discussions are not false-flagged.
	parts := strings.Split(content, "`")
	for i := 0; i < len(parts); i += 2 {
		s := streamThoughtSanitizer{}
		parts[i] = s.Add(parts[i]) + s.Flush()
	}
	return strings.Join(parts, "`")
}
