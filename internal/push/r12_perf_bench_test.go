package push

import (
	"testing"
)

func BenchmarkR12_StripMarkdownForPreview_Rich(b *testing.B) {
	input := "## Release Summary\n\n" +
		"> **Note**: Deployed *v2.4.0* with ***critical*** fixes and ~~legacy~~ cleanup.\n\n" +
		"- [x] Fix `auth_token` parsing with __bold__ and _italic_ text\n" +
		"- [ ] Check [Dashboard](https://example.com/dash \"Main\") and ![Logo](https://example.com/logo.png)\n" +
		"- Contact <https://example.com/help>[^1]\n\n" +
		"```go\nfunc main() { fmt.Println(\"hello\") }\n```\n\n" +
		"| Service | Latency | Status |\n" +
		"| --- | ---: | :---: |\n" +
		"| API | 12ms | OK |\n" +
		"| Worker | 4ms | OK |\n\n" +
		"Formula: $$\\frac{a+b}{c}$$ and inline $\\alpha + \\beta$ with <b>HTML</b><br/>line\\*escaped.\n\n" +
		"---\n" +
		"[^1]: Footnote details here.\n"

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = stripMarkdownForPreview(input)
	}
}

func BenchmarkR12_CompactPreview_Rich(b *testing.B) {
	input := "### Build Completed\n\n" +
		"Fixed **3 issues** in `internal/desktop` and [PR #412](https://github.com/example/repo/pull/412).\n" +
		"- `stream_hub.go`: reduced *frame* allocs by _40%_\n" +
		"- `ax.go`: removed ~~regex~~ overhead\n" +
		"See <https://ci.example.com/run/99> for logs."

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = compactPreview(input, 120)
	}
}
