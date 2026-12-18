package harness

import (
	"encoding/json"
	"strings"
	"testing"
)

func r15BaselineExtractACPChunkArray(raw json.RawMessage) string {
	var list []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &list) == nil {
		if len(list) == 1 {
			if list[0].Text != "" && (list[0].Type == "" || list[0].Type == "text") {
				return list[0].Text
			}
			return ""
		}
		var sb strings.Builder
		for _, item := range list {
			if item.Text != "" && (item.Type == "" || item.Type == "text") {
				sb.WriteString(item.Text)
			}
		}
		return sb.String()
	}
	return ""
}

func TestR15DecodeFastACPContentArrayParity(t *testing.T) {
	cases := []string{
		`[]`,
		`[{"type":"text","text":"hello world"}]`,
		`[{"type":"text","text":"part 1 "},{"type":"image","text":"ignored"},{"type":"text","text":"part 2\nline"}]`,
		`[{"text":"no explicit type"}]`,
	}
	for _, tc := range cases {
		raw := json.RawMessage(tc)
		want := r15BaselineExtractACPChunkArray(raw)
		got := extractACPChunkText(raw)
		if got != want {
			t.Fatalf("extractACPChunkText(%s) = %q, want %q", tc, got, want)
		}
	}
}

func BenchmarkR15ExtractACPChunkArray_BaselineJSON(b *testing.B) {
	raw := json.RawMessage(`[{"type":"text","text":"Streaming chunk payload from ACP provider "},{"type":"text","text":"with multiple parts."}]`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := r15BaselineExtractACPChunkArray(raw); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR15ExtractACPChunkArray_OptimizedFast(b *testing.B) {
	raw := json.RawMessage(`[{"type":"text","text":"Streaming chunk payload from ACP provider "},{"type":"text","text":"with multiple parts."}]`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := extractACPChunkText(raw); len(got) == 0 {
			b.Fatal("empty")
		}
	}
}
