package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSliceACPLineWindowEquivalence(t *testing.T) {
	// Only run if helper exists? No, we test handleACPFSReadTextFileWithPerm directly
	// so the same test passes both before and after the optimization.
	dir := t.TempDir()
	cases := []struct {
		name    string
		content string
		line    int
		limit   int
		want    string
	}{
		{"empty_line1_limit1", "", 1, 1, ""},
		{"empty_line2_limit1", "", 2, 1, ""},
		{"single_no_nl_line1_limit1", "hello", 1, 1, "hello"},
		{"single_no_nl_line2_limit1", "hello", 2, 1, ""},
		{"multi_no_nl_full", "a\nb\nc", 0, 0, "a\nb\nc"},
		{"multi_no_nl_line1_limit2", "a\nb\nc", 1, 2, "a\nb"},
		{"multi_no_nl_line2_limit1", "a\nb\nc", 2, 1, "b"},
		{"multi_no_nl_line2_limit5", "a\nb\nc", 2, 5, "b\nc"},
		{"multi_no_nl_line3_limit0", "a\nb\nc", 3, 0, "c"},
		{"multi_no_nl_line4_limit1", "a\nb\nc", 4, 1, ""},
		{"multi_nl_line1_limit2", "a\nb\n", 1, 2, "a\nb"},
		{"multi_nl_line2_limit2", "a\nb\n", 2, 2, "b\n"},
		{"multi_nl_line3_limit1", "a\nb\n", 3, 1, ""},
		{"multi_nl_line4_limit1", "a\nb\n", 4, 1, ""},
		{"limit_only", "a\nb\nc\nd", 0, 2, "a\nb"},
		{"line1_only", "a\nb\nc", 1, 0, "a\nb\nc"},
		{"crlf_line2_limit2", "a\r\nb\r\nc\r\n", 2, 2, "b\r\nc\r"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, tc.name+".txt")
			if err := os.WriteFile(p, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			raw := `{"path":"` + filepath.ToSlash(p) + `"`
			if tc.line > 0 {
				raw += `,"line":` + itoaSimple(tc.line)
			}
			if tc.limit > 0 {
				raw += `,"limit":` + itoaSimple(tc.limit)
			}
			raw += `}`
			res, code, msg := handleACPFSReadTextFileWithPerm(dir, nil, "auto", []byte(raw), nil)
			if code != 0 {
				t.Fatalf("unexpected error %d: %s", code, msg)
			}
			got, _ := res["content"].(string)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func itoaSimple(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func BenchmarkHandleACPFSReadTextFile_Window(b *testing.B) {
	dir := b.TempDir()
	p := filepath.Join(dir, "sample.log")
	var sb strings.Builder
	for i := 0; i < 500; i++ {
		sb.WriteString("2026-12-27T12:00:00Z INFO scheduler dispatched task lane=main status=ok\n")
	}
	if err := os.WriteFile(p, []byte(sb.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	raw := []byte(`{"path":"` + filepath.ToSlash(p) + `","line":200,"limit":40}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, code, _ := handleACPFSReadTextFileWithPerm(dir, nil, "auto", raw, nil)
		if code != 0 || res["content"] == "" {
			b.Fatal("unexpected empty result")
		}
	}
}

func BenchmarkSupportsNativeDocument(b *testing.B) {
	caps := MediaCapabilities{NativeDocumentMIMEs: []string{"application/pdf", "text/plain"}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !caps.SupportsNativeDocument("Application/PDF; charset=utf-8") {
			b.Fatal("expected match")
		}
	}
}

func BenchmarkParseFrontmatter(b *testing.B) {
	const doc = "---\nname: review-pr\ndescription: Review a pull request carefully\nauthor: pebble\ntags: [git, code]\n---\n\n# Body\n"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		n, d := parseFrontmatter(doc)
		if n != "review-pr" || d == "" {
			b.Fatal("unexpected parse result")
		}
	}
}

func BenchmarkParseCodexConfigProvider(b *testing.B) {
	const cfg = "# sample codex config\nmodel_provider = \"proxy\"\n\n[model_providers.proxy]\nbase_url = \"https://api.example.com/v1\"\nwire_api = \"responses\"\n"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if got := parseCodexConfigProvider(cfg); got == "" {
			b.Fatal("unexpected empty provider")
		}
	}
}

func BenchmarkUnpackCallToolApproval(b *testing.B) {
	input := map[string]any{
		"name":   "ext__github__work__list_issues",
		"nodeId": "local",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		k, _ := UnpackCallToolApproval("call_tool", input)
		if k == "" {
			b.Fatal("unexpected empty key")
		}
	}
}
