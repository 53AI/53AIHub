package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/53AI/53AIHub/model"
)

type transcriptContactMeta struct {
	ID string `json:"id"`
}

// transcriptSentence 对应 DashScope 转写 JSON 中 transcripts[].sentences[]。
type transcriptSentence struct {
	BeginTime        int64                  `json:"begin_time"`
	EndTime          int64                  `json:"end_time"`
	Text             string                 `json:"text"`
	SpeakerID        int                    `json:"speaker_id"`
	SpeakerIDPresent bool                   `json:"-"`
	SpeakerName      string                 `json:"speaker_name,omitempty"`
	Contact          *transcriptContactMeta `json:"contact,omitempty"`
}

// UnmarshalJSON records whether speaker_id was actually present. The zero value
// is a valid speaker index, so it must not be confused with an omitted field.
func (s *transcriptSentence) UnmarshalJSON(data []byte) error {
	type plain transcriptSentence
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*s = transcriptSentence(decoded)
	rawSpeakerID, exists := fields["speaker_id"]
	s.SpeakerIDPresent = exists && strings.TrimSpace(string(rawSpeakerID)) != "null"
	return nil
}

// transcriptBlock 对应 transcripts[] 元素。
type transcriptBlock struct {
	Text      string               `json:"text"`
	Sentences []transcriptSentence `json:"sentences"`
}

// dashScopeTranscriptJSON 顶层结构。
type dashScopeTranscriptJSON struct {
	Transcripts       []transcriptBlock `json:"transcripts"`
	CorrectionVersion string            `json:"_transcript_correction_version,omitempty"`
}

// formatTranscriptTime 毫秒转 HH:MM:SS。
func formatTranscriptTime(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	total := ms / 1000
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

// sonicNoteTranscriptItem 对应 SonicNote /share/{audioId}/transcript/result 的 data 元素。
type sonicNoteTranscriptItem struct {
	Spokesperson string                 `json:"spokesperson"`
	Text         string                 `json:"text"`
	Time         string                 `json:"time"`
	Contact      *transcriptContactMeta `json:"contact,omitempty"`
}

// sonicSpeakerPattern 匹配 SonicNote 发言人 "说话人N"（N 从 1 开始）。
var sonicSpeakerPattern = regexp.MustCompile(`^说话人(\d+)$`)

// speakerLabelByIndex 说话人标签统一映射（SonicNote 与 DashScope 两分支共用，
// 前端无需区分来源做二次处理）：0-25 → A说话人~Z说话人；26+ → 说话人N+1。
func speakerLabelByIndex(idx int) string {
	if idx >= 26 {
		return fmt.Sprintf("说话人%d", idx+1)
	}
	return fmt.Sprintf("%c说话人", 'A'+idx)
}

// RenderTranscriptMarkdown 渲染转写 Markdown。按首字符分流：
//   - "["：SonicNote 数组格式，默认说话人统一为字母标签，具体人名原样保留
//   - "{": DashScope JSON，走现有逻辑（speaker_id → A说话人/B说话人…）
//   - 其他：按非 JSON 处理
func RenderTranscriptMarkdown(rawJSON string, title string) (string, error) {
	if strings.HasPrefix(strings.TrimSpace(rawJSON), "[") {
		return renderSonicNoteTranscriptMarkdown(rawJSON, title)
	}
	return renderDashScopeTranscriptMarkdown(rawJSON, title)
}

// renderSonicNoteTranscriptMarkdown 渲染 SonicNote 数组转写。
// 每句格式：[HH:MM:SS] speaker: 内容；只有默认说话人标签转换为 A/B，具体名称原样保留。
func renderSonicNoteTranscriptMarkdown(rawJSON, title string) (string, error) {
	var items []sonicNoteTranscriptItem
	if err := json.Unmarshal([]byte(rawJSON), &items); err != nil {
		return "", fmt.Errorf("解析转写 JSON 失败: %w", err)
	}

	var b strings.Builder
	lineCount := 0
	for _, it := range items {
		text := strings.TrimSpace(it.Text)
		if text == "" {
			continue
		}
		lineCount++
		ts := strings.TrimSpace(it.Time)
		speaker := strings.TrimSpace(it.Spokesperson)
		label := ""
		if speaker != "" {
			if m := sonicSpeakerPattern.FindStringSubmatch(speaker); m != nil {
				// 说话人N（N 从 1 开始）→ 索引 N-1；N<1（异常命名如"说话人0"）回退按出现顺序分配
				if n, err := strconv.Atoi(m[1]); err == nil && n >= 1 {
					label = speakerLabelByIndex(n - 1)
				} else {
					label = speakerLabelByIndex(0)
				}
			}
			if label == "" {
				// 非默认标签是转写服务确认过的具体 speaker 名称，必须原样保留。
				label = speaker
			}
		}
		if label != "" && it.Contact != nil && it.Contact.ID != "" {
			label = label + buildContactComment(it.Contact.ID)
		}
		switch {
		case label != "" && ts != "":
			b.WriteString(fmt.Sprintf("[%s] %s: %s\n\n", ts, label, text))
		case label != "":
			b.WriteString(fmt.Sprintf("%s: %s\n\n", label, text))
		case ts != "":
			b.WriteString(fmt.Sprintf("[%s] %s\n\n", ts, text))
		default:
			b.WriteString(text)
			b.WriteString("\n\n")
		}
	}

	if lineCount == 0 {
		return "", fmt.Errorf("转写内容为空")
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// renderDashScopeTranscriptMarkdown 解析 DashScope 转写 JSON，渲染为 Markdown。
// 每句格式：[HH:MM:SS] A说话人: 内容；speaker_id=-1 或无说话人时省略前缀。
// 说话人按出现顺序编号为 A说话人/B说话人/...（字母递增）。
func renderDashScopeTranscriptMarkdown(rawJSON string, title string) (string, error) {
	var data dashScopeTranscriptJSON
	if err := json.Unmarshal([]byte(rawJSON), &data); err != nil {
		// 非 JSON 输入：按规格返回原样文本（旧行为是报错；纯文本转写场景不应失败）
		if text := strings.TrimSpace(rawJSON); text != "" {
			return text, nil
		}
		return "", fmt.Errorf("解析转写 JSON 失败: %w", err)
	}

	var b strings.Builder
	// 只缓存名称：同一 speaker 后续句可能没带 speaker_name，需沿用已确认的人名；
	// contact 必须逐句取，否则片段级关联（同一声纹不同片段绑不同人）重渲染后会被首句覆盖。
	speakerNameByID := map[int]string{}
	lineCount := 0
	currentSpeaker, currentText := "", ""
	currentID := -2
	var currentStart, currentEnd int64
	flush := func() {
		if currentText == "" {
			return
		}
		if currentSpeaker != "" {
			b.WriteString(fmt.Sprintf("[%s] %s: %s\n\n", formatTranscriptTime(currentStart), currentSpeaker, currentText))
		} else {
			b.WriteString(fmt.Sprintf("[%s] %s\n\n", formatTranscriptTime(currentStart), currentText))
		}
		currentText = ""
	}
	for _, block := range data.Transcripts {
		for _, s := range block.Sentences {
			text := strings.TrimSpace(s.Text)
			if text == "" {
				continue
			}
			lineCount++
			speaker := ""
			speakerKey := -2 // -2 表示没有可确认的 speaker；不能把缺失 speaker_id 当成 0。
			if s.SpeakerIDPresent {
				if s.SpeakerID >= 0 {
					speakerKey = s.SpeakerID
					speaker = strings.TrimSpace(s.SpeakerName)
					if speaker != "" {
						speakerNameByID[s.SpeakerID] = speaker
					} else if cached := speakerNameByID[s.SpeakerID]; cached != "" {
						speaker = cached
					} else {
						speaker = speakerLabelByIndex(s.SpeakerID)
					}
				}
			} else if name := strings.TrimSpace(s.SpeakerName); name != "" {
				speakerKey = -1
				speaker = name
			}
			// 注释逐句取：同一 speaker 的不同片段可能绑不同人员，缓存人名但绝不缓存注释。
			if speaker != "" && s.Contact != nil && s.Contact.ID != "" {
				speaker += buildContactComment(s.Contact.ID)
			}
			// Short consecutive fragments from the same speaker become one display turn.
			// The formal JSON retains every original sentence and millisecond timestamp.
			join := data.CorrectionVersion != "" && currentText != "" && speakerKey != -2 && currentID == speakerKey &&
				currentSpeaker == speaker && s.BeginTime >= currentEnd &&
				s.BeginTime-currentEnd <= 1200 && len([]rune(currentText))+len([]rune(text)) <= 220
			if join {
				currentText += text
			} else {
				flush()
				currentStart, currentText, currentID, currentSpeaker = s.BeginTime, text, speakerKey, speaker
			}
			currentEnd = s.EndTime
		}
		if len(block.Sentences) == 0 {
			if text := strings.TrimSpace(block.Text); text != "" {
				flush()
				lineCount++
				b.WriteString(text + "\n\n")
			}
		}
	}
	flush()
	if lineCount == 0 {
		return "", fmt.Errorf("转写内容为空")
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// GetTranscriptMarkdown 统一获取指定录音文件的转写 Markdown 和准确文件名。
// 获取转写接口（stripComments = false）：不处理注释内容，完整保留 <!--contact:...--> 供前端或富文本渲染；
// 导出接口（stripComments = true）：处理注释内容，100% 剥离 <!--contact:...-->，向用户呈现纯净文本。
func GetTranscriptMarkdown(ctx context.Context, eid, fileID int64, stripComments bool) (string, string, error) {
	file, err := model.GetFileByID(eid, fileID)
	if err != nil {
		return "", "", fmt.Errorf("文件不存在: %w", err)
	}

	title := strings.TrimSpace(file.GetAccurateFileName())
	if title == "" {
		title = fmt.Sprintf("录音_%d", fileID)
	}

	// 优先读取已编译的最新 FileBody（Markdown）；若为空则从 Summary(-1) 动态渲染
	var md string
	if fb, ferr := model.GetLastFileBodyByFileID(eid, fileID); ferr == nil && fb != nil {
		if content, gerr := fb.GetContent(); gerr == nil && strings.TrimSpace(content) != "" && classifyRecordingContent(content) == recordingContentTranscriptMD {
			md = content
		}
	}

	if md == "" {
		raw, err := loadTranscriptTextRaw(ctx, eid, fileID)
		if err != nil || strings.TrimSpace(raw) == "" {
			// 正式转写尚未产出或尚未写入有效内容时，先展示上传时保存的客户端候选。
			// 一旦服务端 ASR 成功，Summary(-1) / FileBody 会优先命中，自动替换候选。
			candidate, candidateErr := model.GetRecordingClientTranscriptCandidate(ctx, eid, fileID)
			if candidateErr == nil && strings.TrimSpace(candidate) != "" {
				raw = candidate
			} else if err != nil {
				return "", "", fmt.Errorf("读取转写失败: %w", err)
			}
		}
		rendered, rerr := RenderTranscriptMarkdown(raw, title)
		if rerr != nil {
			// 非预期/畸形格式降级：直接返回原始文本，保持服务可用性
			md = raw
		} else {
			md = rendered
		}
	}

	// 动态注入人员最新信息（最新姓名与头像，头像置于名称前）
	enrichedMD, enrichErr := EnrichTranscriptWithLatestContacts(ctx, eid, md, stripComments)
	if enrichErr == nil && enrichedMD != "" {
		md = enrichedMD
	} else if stripComments {
		md = StripTranscriptContactComments(md)
	}

	fileName := title + "_转写.md"
	return md, fileName, nil
}

// ExportTranscriptMarkdown 导出录音转写为 Markdown。返回 (markdown, 文件名, error)。
// 内部复用 GetTranscriptMarkdown，指定 stripComments = true 剥除注释。
func ExportTranscriptMarkdown(ctx context.Context, eid, fileID int64) (string, string, error) {
	return GetTranscriptMarkdown(ctx, eid, fileID, true)
}
