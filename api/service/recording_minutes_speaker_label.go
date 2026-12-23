package service

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/53AI/53AIHub/common"
	"github.com/53AI/53AIHub/common/logger"
	"github.com/53AI/53AIHub/model"
)

// MinutesSpeakerLabel 是纪要生成时 LLM 给出的发言方可区分标签到转写 speaker 的映射。
type MinutesSpeakerLabel struct {
	Label   string `json:"label"`
	Speaker string `json:"speaker"`
}

var (
	minutesSpeakerAnchorPattern = regexp.MustCompile(`([\p{Han}\p{L}\p{N}]*)<!--speaker:[^>]*-->`)
	minutesASCIIWordByte        = regexp.MustCompile(`^[A-Za-z0-9]$`)
)

// ParseMinutesSpeakerLabels 从纪要 JSON 中取出并移除 speaker_labels，返回剩余 JSON。
func ParseMinutesSpeakerLabels(raw string) ([]MinutesSpeakerLabel, string, error) {
	cleaned := extractJSON(raw)
	var data map[string]interface{}
	if err := json.Unmarshal([]byte(cleaned), &data); err != nil {
		return nil, raw, err
	}
	value, ok := data["speaker_labels"]
	if !ok {
		return nil, cleaned, nil
	}
	delete(data, "speaker_labels")
	rest, err := json.Marshal(data)
	if err != nil {
		return nil, raw, err
	}
	var labels []MinutesSpeakerLabel
	if arr, ok := value.([]interface{}); ok {
		for _, item := range arr {
			m, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			label, _ := m["label"].(string)
			speaker, _ := m["speaker"].(string)
			if label != "" && speaker != "" {
				labels = append(labels, MinutesSpeakerLabel{Label: label, Speaker: speaker})
			}
		}
	}
	return labels, string(rest), nil
}

// InjectSpeakerLabelAnchors 把纪要正文中的发言方标签替换为 `标签<!--speaker:原始标签-->`。
// 按标签长度降序匹配，且跳过已被锚定或紧邻 ASCII 标识符的片段，避免短标签误伤长标签。
func InjectSpeakerLabelAnchors(text string, labels []MinutesSpeakerLabel) (string, int) {
	valid := make([]MinutesSpeakerLabel, 0, len(labels))
	for _, l := range labels {
		if strings.TrimSpace(l.Label) != "" && strings.TrimSpace(l.Speaker) != "" {
			valid = append(valid, l)
		}
	}
	if len(valid) == 0 {
		return text, 0
	}
	sort.SliceStable(valid, func(i, j int) bool { return len(valid[i].Label) > len(valid[j].Label) })
	parts := make([]string, len(valid))
	speakerByLabel := make(map[string]string, len(valid))
	for i, l := range valid {
		parts[i] = regexp.QuoteMeta(l.Label)
		if _, exists := speakerByLabel[l.Label]; !exists {
			speakerByLabel[l.Label] = l.Speaker
		}
	}
	re := regexp.MustCompile(strings.Join(parts, "|"))
	matches := re.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return text, 0
	}
	var b strings.Builder
	last, count := 0, 0
	for _, m := range matches {
		rest := text[m[1]:]
		if strings.HasPrefix(rest, "<!--speaker:") || strings.HasPrefix(rest, "<!--contact:") {
			continue
		}
		if m[1] < len(text) && minutesASCIIWordByte.MatchString(text[m[1]:m[1]+1]) {
			continue
		}
		if m[0] > 0 && minutesASCIIWordByte.MatchString(text[m[0]-1:m[0]]) {
			continue
		}
		b.WriteString(text[last:m[0]])
		b.WriteString(text[m[0]:m[1]])
		b.WriteString("<!--speaker:" + speakerByLabel[text[m[0]:m[1]]] + "-->")
		last = m[1]
		count++
	}
	b.WriteString(text[last:])
	return b.String(), count
}

// ReplaceMinutesSpeakerLabelByAnchor 按 speaker 锚点把纪要正文中的标签替换为实名，保留锚点供二次绑定。
func ReplaceMinutesSpeakerLabelByAnchor(text, speaker, realName string) (string, int) {
	anchor := "<!--speaker:" + speaker + "-->"
	count := 0
	updated := minutesSpeakerAnchorPattern.ReplaceAllStringFunc(text, func(match string) string {
		label := strings.TrimSuffix(match, anchor)
		if !strings.HasSuffix(match, anchor) || label == "" || label == realName {
			return match
		}
		count++
		return realName + anchor
	})
	return updated, count
}

// loadCleanMinutesJSON 读取结构化消费用的干净纪要 JSON：剥除 speaker/contact 内部锚点。
// 回填链路需要保留锚点定位，请勿走此入口，直接用 model.GetSummaryByTemplateID 读原文。
func loadCleanMinutesJSON(fileID int64) (string, error) {
	summary, err := model.GetSummaryByTemplateID(fileID, 0)
	if err != nil {
		return "", err
	}
	if summary == nil {
		return "", nil
	}
	return common.StripInternalComments(string(summary.SummaryContent)), nil
}

// backfillMinutesSpeakerRealName 在绑定人员后同步回填纪要 Summary(0) 中的发言方实名。
// 失败仅记录日志，不阻塞转写绑定主流程。
func backfillMinutesSpeakerRealName(ctx context.Context, fileID int64, speaker, realName string) {
	summary, err := model.GetSummaryByTemplateID(fileID, 0)
	if err != nil || summary == nil || strings.TrimSpace(string(summary.SummaryContent)) == "" {
		return
	}
	updated, n := ReplaceMinutesSpeakerLabelByAnchor(string(summary.SummaryContent), speaker, realName)
	if n == 0 {
		return
	}
	summary.SummaryContent = model.LongText(updated)
	if err := model.DB.WithContext(ctx).Save(summary).Error; err != nil {
		logger.Warnf(ctx, "【纪要回填】保存绑定实名失败 fileID=%d err=%v", fileID, err)
	}
}
