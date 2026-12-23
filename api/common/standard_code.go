package common

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// StandardCode 表示从查询或文档文本中解析出的国标/行标/国际标准号。
type StandardCode struct {
	Prefix    string
	Qualifier string
	Number    string
	Part      string
	Year      string
	Raw       string
	IsChinese bool
	start     int
	end       int
}

var (
	cnStandardCodePattern = regexp.MustCompile(
		`(?i)(CJJ|JGJ|JJG|JJF|GB|HG|JB|NB|SH|SY|DL|JT|AQ|CJ|DB|DZ|EJ|FZ|GA|GY|HB|HJ|JC|JG|JR|JY|LD|LY|MH|MT|MZ|NY|QB|QC|QJ|QX|SB|SC|SJ|SL|SN|TB|WS|XB|YB|YC|YD|YS|YY|YZ|ZY)` +
			`(?:(?:[/\\_]\s*([TZQ])|([TZ]))[\s-]*)?[\s-]*(\d{3,6})(?:\.(\d{1,3}))?(?:[-:：]((?:19|20)\d{2}))?`,
	)
	intlStandardCodePattern = regexp.MustCompile(
		`(?i)(ASME|ASTM|IEEE|ANSI|NFPA|ISO|IEC|DIN|JIS|API|EN|BS)` +
			`[\s-]*(\d{3,6})(?:\.(\d{1,3}))?(?:[-:：]((?:19|20)\d{2}))?`,
	)
)

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func hasStandardCodeBoundary(text string, start, end int) bool {
	if start > 0 && isASCIIAlphaNum(text[start-1]) {
		return false
	}
	if end < len(text) {
		next := text[end]
		if isASCIIAlphaNum(next) {
			return false
		}
		if next == '.' && end+1 < len(text) && text[end+1] >= '0' && text[end+1] <= '9' {
			return false
		}
	}
	return true
}

// ExtractStandardCodes 从文本中提取规范化标准号列表（按出现顺序去重）。
func ExtractStandardCodes(text string) []StandardCode {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var found []StandardCode
	for _, m := range cnStandardCodePattern.FindAllStringSubmatchIndex(text, -1) {
		start, end := m[0], m[1]
		if !hasStandardCodeBoundary(text, start, end) {
			continue
		}
		qual := ""
		if m[4] >= 0 {
			qual = strings.ToUpper(text[m[4]:m[5]])
		} else if m[6] >= 0 {
			qual = strings.ToUpper(text[m[6]:m[7]])
		}
		part := ""
		if m[10] >= 0 {
			part = text[m[10]:m[11]]
		}
		year := ""
		if m[12] >= 0 {
			year = text[m[12]:m[13]]
		}
		found = append(found, StandardCode{
			Prefix:    strings.ToUpper(text[m[2]:m[3]]),
			Qualifier: qual,
			Number:    text[m[8]:m[9]],
			Part:      part,
			Year:      year,
			Raw:       text[start:end],
			IsChinese: true,
			start:     start,
			end:       end,
		})
	}
	for _, m := range intlStandardCodePattern.FindAllStringSubmatchIndex(text, -1) {
		start, end := m[0], m[1]
		if !hasStandardCodeBoundary(text, start, end) {
			continue
		}
		part := ""
		if m[6] >= 0 {
			part = text[m[6]:m[7]]
		}
		year := ""
		if m[8] >= 0 {
			year = text[m[8]:m[9]]
		}
		found = append(found, StandardCode{
			Prefix:    strings.ToUpper(text[m[2]:m[3]]),
			Number:    text[m[4]:m[5]],
			Part:      part,
			Year:      year,
			Raw:       text[start:end],
			IsChinese: false,
			start:     start,
			end:       end,
		})
	}
	if len(found) == 0 {
		return nil
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].start == found[j].start {
			return found[i].end > found[j].end
		}
		return found[i].start < found[j].start
	})
	out := make([]StandardCode, 0, len(found))
	lastEnd := -1
	for _, item := range found {
		if item.start < lastEnd {
			continue
		}
		lastEnd = item.end
		out = append(out, item)
		if len(out) >= 8 {
			break
		}
	}
	return out
}

// NumberToken 返回带可选分卷号的主编号（如 20801 或 20801.1）。
func (c StandardCode) NumberToken() string {
	if c.Part != "" {
		return c.Number + "." + c.Part
	}
	return c.Number
}

// Canonical 返回标准化的检索展示形式（如 GB/T 20801、GB/T 20801.1、ISO 9001-2015）。
func (c StandardCode) Canonical() string {
	var b strings.Builder
	b.WriteString(c.Prefix)
	if c.IsChinese {
		qual := c.Qualifier
		if qual == "" {
			qual = "T"
		}
		b.WriteByte('/')
		b.WriteString(qual)
	}
	b.WriteByte(' ')
	b.WriteString(c.NumberToken())
	if c.Year != "" {
		b.WriteByte('-')
		b.WriteString(c.Year)
	}
	return b.String()
}

// PrefixTerms 返回 ES standard 分词下可能出现的小写前缀词项。
func (c StandardCode) PrefixTerms() []string {
	p := strings.ToLower(c.Prefix)
	if !c.IsChinese {
		return []string{p}
	}
	if c.Qualifier != "" {
		q := strings.ToLower(c.Qualifier)
		return []string{p, p + q, p + "_" + q}
	}
	return []string{p, p + "t", p + "z", p + "_t", p + "_z"}
}

// QualifierTokens 返回 ES standard 分词下与编号粘连的限定符前缀（如 GB/T20801 切出的 t）。
func (c StandardCode) QualifierTokens() []string {
	if !c.IsChinese {
		return nil
	}
	if c.Qualifier != "" {
		return []string{strings.ToLower(c.Qualifier)}
	}
	return []string{"t", "z"}
}

// SQLLikePattern 返回跨数据库（MySQL/PostgreSQL/SQLite）LOWER(...) LIKE 匹配模式。
func (c StandardCode) SQLLikePattern() string {
	return "%" + strings.ToLower(c.Prefix) + "%" + c.NumberToken() + "%"
}

// MatchesCode 判断候选标准号是否满足当前查询标准号（未指定分卷时兼容所有子分卷）。
func (c StandardCode) MatchesCode(candidate StandardCode) bool {
	if c.Prefix != candidate.Prefix || c.Number != candidate.Number {
		return false
	}
	if c.Part != "" && candidate.Part != c.Part {
		return false
	}
	if c.Qualifier != "" && candidate.Qualifier != "" && candidate.Qualifier != c.Qualifier {
		return false
	}
	return true
}

// CountMatchesInText 统计文本中匹配当前标准号（含规范/分卷变体）的次数。
func (c StandardCode) CountMatchesInText(text string) int {
	count := 0
	for _, candidate := range ExtractStandardCodes(text) {
		if c.MatchesCode(candidate) {
			count++
		}
	}
	return count
}

// FindFirstMatchRange 返回文本中首个匹配标准号的字节起止位置。
func (c StandardCode) FindFirstMatchRange(text string) (int, int, bool) {
	for _, candidate := range ExtractStandardCodes(text) {
		if c.MatchesCode(candidate) {
			return candidate.start, candidate.end, true
		}
	}
	return 0, 0, false
}

// ExpandStandardCodeQuery 当查询中包含非规范标准号写法（如 GB20801标准）时，
// 返回规范化后的补充查询（如 GB/T 20801 标准）；无需扩展时返回空字符串。
func ExpandStandardCodeQuery(query string) string {
	trimmed := strings.TrimSpace(query)
	codes := ExtractStandardCodes(trimmed)
	if len(codes) == 0 {
		return ""
	}
	var b strings.Builder
	cursor := 0
	for _, code := range codes {
		b.WriteString(trimmed[cursor:code.start])
		b.WriteString(code.Canonical())
		cursor = code.end
		if cursor < len(trimmed) {
			nextRune, _ := utf8.DecodeRuneInString(trimmed[cursor:])
			if !unicode.IsSpace(nextRune) && !unicode.IsPunct(nextRune) && !unicode.IsSymbol(nextRune) {
				b.WriteByte(' ')
			}
		}
	}
	b.WriteString(trimmed[cursor:])
	expanded := strings.Join(strings.Fields(b.String()), " ")
	if expanded == "" || strings.EqualFold(expanded, strings.Join(strings.Fields(trimmed), " ")) {
		return ""
	}
	return expanded
}
