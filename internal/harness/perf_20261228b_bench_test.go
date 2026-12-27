package harness

import (
	"slices"
	"strings"
	"testing"
)

func TestPerf20261228b_ParsersEdgeCases(t *testing.T) {
	if got := parsePiModelList(""); len(got) != 0 {
		t.Fatalf("expected empty list for empty input, got %v", got)
	}
	rawPi := "\x1b[32mnoise\x1b[0m\nprovider\tmodel\tcontext\n---\t---\t---\nanthropic\tclaude-sonnet-4-5\t200K\nopenai\u00a0gpt-5.2-codex\t400K\nanthropic\tclaude-sonnet-4-5\t200K\nnote:\tignored\n"
	wantPi := []string{"anthropic/claude-sonnet-4-5", "openai/gpt-5.2-codex"}
	if got := parsePiModelList(rawPi); !slices.Equal(got, wantPi) {
		t.Fatalf("parsePiModelList got %v, want %v", got, wantPi)
	}
	noHeader := "header ignored\nopenai gpt-5.2-codex 400K\n"
	if got := parsePiModelList(noHeader); !slices.Equal(got, []string{"openai/gpt-5.2-codex"}) {
		t.Fatalf("parsePiModelList no-header got %v", got)
	}
	if list, names := parsePiAvailableModels([]byte(`{"models":[]}`)); list != nil || names != nil {
		t.Fatalf("expected nil for empty available models, got %v %v", list, names)
	}
	rawSlash := "  openai/gpt-5.2-codex  ok\nhttps://example.com/skip\n\tanthropic/claude-opus-4-6\u00a0ok\nplain\n"
	wantSlash := []string{"openai/gpt-5.2-codex", "anthropic/claude-opus-4-6"}
	if got := parseSlashModelLines(rawSlash); !slices.Equal(got, wantSlash) {
		t.Fatalf("parseSlashModelLines got %v, want %v", got, wantSlash)
	}
}

func BenchmarkPerf20261228b_ParsePiModelList(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("provider      model                                  context  max-out  thinking  images\n")
	sb.WriteString("------------  -------------------------------------  -------  -------  --------  ------\n")
	for i := 0; i < 64; i++ {
		sb.WriteString("anthropic     claude-sonnet-4-5                      200K     64K      yes       yes\n")
		sb.WriteString("openai        gpt-5.2-codex                          400K     128K     yes       yes\n")
	}
	raw := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := parsePiModelList(raw)
		if len(out) == 0 {
			b.Fatal("empty model list")
		}
	}
}

func BenchmarkPerf20261228b_ParsePiAvailableModels(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`{"models":[`)
	for i := 0; i < 64; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"provider":"openai","id":"gpt-5.2-codex-`)
		sb.WriteByte(byte('0' + (i / 10)))
		sb.WriteByte(byte('0' + (i % 10)))
		sb.WriteString(`","name":"GPT 5.2 Codex","reasoning":true,"thinkingLevels":["low","medium","high"]}`)
	}
	sb.WriteString(`]}`)
	raw := []byte(sb.String())
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, _ := parsePiAvailableModels(raw)
		if len(list) == 0 {
			b.Fatal("empty available models")
		}
	}
}

func BenchmarkPerf20261228b_ParseSlashModelLines(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 80; i++ {
		sb.WriteString("openai/gpt-5.2-codex  available\n")
		sb.WriteString("https://example.com/docs  ignored\n")
		sb.WriteString("anthropic/claude-opus-4-6  available\n")
	}
	raw := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := parseSlashModelLines(raw)
		if len(out) == 0 {
			b.Fatal("empty slash models")
		}
	}
}
