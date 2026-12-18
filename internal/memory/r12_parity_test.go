package memory

import (
	"strings"
	"testing"
)

func refFrontmatterBodyStartLine(raw string) int {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		return 1
	}
	endIdx := strings.Index(norm[4:], "\n---\n")
	if endIdx < 0 {
		return 1
	}
	return 1 + strings.Count(norm[:4+endIdx+5], "\n")
}

func TestR12_FrontmatterBodyStartLineParity(t *testing.T) {
	cases := []string{
		"",
		"plain text without frontmatter\nline 2\n",
		"---\n---\nbody\n",
		"---\n\n---\nbody\n",
		"---\nid: mem-1\ntitle: Test\n---\nBody line 1\n",
		"---\r\nid: mem-1\r\ntitle: Test\r\n---\r\nBody line 1\r\n",
		"---\nid: mem-1\nunclosed",
		"---\nid: mem-1\n---",
	}
	for i, c := range cases {
		got := frontmatterBodyStartLine(c)
		want := refFrontmatterBodyStartLine(c)
		if got != want {
			t.Fatalf("case %d (%q): got %d, want %d", i, c, got, want)
		}
	}
}
