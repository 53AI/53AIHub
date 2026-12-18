package common

import (
	"context"
	"testing"
)

func TestParseLLMJSONCandidateIsolation(t *testing.T) {
	var result struct {
		A int `json:"a"`
		B int `json:"b"`
	}
	input := "参考 [1]，{\"a\":1,\"b\":\"bad\"} {\"b\":2}"
	if err := ParseLLMJSONInto(context.Background(), input, &result); err != nil {
		t.Fatal(err)
	}
	if result.A != 0 || result.B != 2 {
		t.Fatalf("unexpected result: %+v", result)
	}
}
