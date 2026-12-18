package rag

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestIssueRAGTextBoundaries(t *testing.T) {
	tokenizer := NewTokenizerService()
	embedding := &EmbeddingService{tokenizer: tokenizer}
	text := strings.Repeat("价格：100元；折扣：50%！", 100)
	if got := embedding.TruncateContentForEmbedding(text, 10); !utf8.ValidString(got) || got == "" {
		t.Fatalf("invalid truncation %q", got)
	}
	if got := embedding.TruncateContentForEmbedding(text, 0); got != "" {
		t.Fatal("zero budget must be empty")
	}
	summary := ComposeSummaryInput(strings.Repeat("中文段落\n\n", 40), 300)
	if utf8.RuneCountInString(summary) > 300 {
		t.Fatal("summary exceeds budget")
	}
	chunker := &ChunkerService{tokenizer: tokenizer}
	chunks := chunker.chunkLongQA(QA_pair{Question: strings.Repeat("问题", 100), Answer: "简短答案在此"}, 100)
	var content strings.Builder
	for _, chunk := range chunks {
		if !utf8.ValidString(chunk.Content) {
			t.Fatal("invalid UTF-8")
		}
		content.WriteString(chunk.Content)
	}
	if !strings.Contains(content.String(), "简短答案在此") {
		t.Fatal("answer missing")
	}
	rows := chunker.parseMarkdownTable("以下是产品价格表\n\n| 名称 | 价格 |\n| --- | --- |\n| 苹果 | 10 |\n| 香蕉 | 20 |")
	if len(rows) != 2 || !strings.Contains(rows[0].Content, "名称: 苹果") {
		t.Fatalf("unexpected rows: %+v", rows)
	}
	sentences := chunker.chunkBySentences(&ParsedContent{Content: "第一句。第二句。"}, 100, "retrieval")
	if len(sentences) == 0 {
		t.Fatal("sentences missing")
	}
}
