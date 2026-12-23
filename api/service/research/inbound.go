package research

import (
	"regexp"
)

var replyReportIDPattern = regexp.MustCompile(`\[R-([0-9A-Za-z][0-9A-Za-z-]{0,127})\]`)

// extractReplyReportID 从回信主题/正文提取 [R-<report_id>] 标识。
func extractReplyReportID(text string) string {
	m := replyReportIDPattern.FindStringSubmatch(text)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func webhookDedupKey(deliveryID string) string {
	return "research:inbound:" + deliveryID
}
