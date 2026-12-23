package service

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	maxClientTranscriptJSONBytes = 4 << 20
	maxClientTranscriptSentences = 5000
	maxClientTranscriptDuration  = int64(8 * 60 * 60 * 1000)
)

type ClientTranscriptPayload struct {
	Transcripts []ClientTranscriptBlock `json:"transcripts"`
}

type ClientTranscriptBlock struct {
	Sentences []ClientTranscriptSentence `json:"sentences"`
}

type ClientTranscriptSentence struct {
	BeginTime   int64                    `json:"begin_time"`
	EndTime     int64                    `json:"end_time"`
	Text        string                   `json:"text"`
	SpeakerID   int                      `json:"speaker_id"`
	SpeakerName string                   `json:"speaker_name,omitempty"`
	Contact     *ClientTranscriptContact `json:"contact,omitempty"`
}

type ClientTranscriptContact struct {
	ID string `json:"id"`
}

// NormalizeClientTranscriptPayload validates the client-side ASR wire format and
// removes empty sentences before it is persisted or sent to the RAG pipeline.
func NormalizeClientTranscriptPayload(payload ClientTranscriptPayload) (string, error) {
	if len(payload.Transcripts) == 0 {
		return "", nil
	}

	normalized := ClientTranscriptPayload{}
	sentenceCount := 0
	for _, block := range payload.Transcripts {
		out := ClientTranscriptBlock{}
		for _, sentence := range block.Sentences {
			if strings.TrimSpace(sentence.Text) == "" {
				continue
			}
			if sentence.BeginTime < 0 || sentence.EndTime <= sentence.BeginTime || sentence.EndTime > maxClientTranscriptDuration {
				return "", fmt.Errorf("客户端转写时间范围无效")
			}
			if sentence.SpeakerID < 0 || sentence.SpeakerID > 128 {
				return "", fmt.Errorf("客户端转写说话人编号无效")
			}
			if len(sentence.Text) > 4096 || len(sentence.SpeakerName) > 128 {
				return "", fmt.Errorf("客户端转写单句内容过长")
			}
			if sentence.Contact != nil {
				sentence.Contact.ID = strings.TrimSpace(sentence.Contact.ID)
				if sentence.Contact.ID == "" {
					sentence.Contact = nil
				} else if len(sentence.Contact.ID) > 128 {
					return "", fmt.Errorf("客户端转写人员标识过长")
				}
			}
			sentence.SpeakerName = strings.TrimSpace(sentence.SpeakerName)
			out.Sentences = append(out.Sentences, sentence)
			sentenceCount++
			if sentenceCount > maxClientTranscriptSentences {
				return "", fmt.Errorf("客户端转写句数超过限制")
			}
		}
		if len(out.Sentences) > 0 {
			normalized.Transcripts = append(normalized.Transcripts, out)
		}
	}
	if sentenceCount == 0 {
		return "", nil
	}

	data, err := json.Marshal(normalized)
	if err != nil {
		return "", fmt.Errorf("序列化客户端转写失败: %w", err)
	}
	if len(data) > maxClientTranscriptJSONBytes {
		return "", fmt.Errorf("客户端转写内容超过大小限制")
	}
	return string(data), nil
}

func NormalizeClientTranscriptJSON(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > maxClientTranscriptJSONBytes {
		return "", fmt.Errorf("客户端转写内容超过大小限制")
	}
	var payload ClientTranscriptPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return "", fmt.Errorf("客户端转写格式无效: %w", err)
	}
	return NormalizeClientTranscriptPayload(payload)
}
