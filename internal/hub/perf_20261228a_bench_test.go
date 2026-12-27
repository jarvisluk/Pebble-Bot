package hub

import "testing"

func BenchmarkPerf20261228aIsSensitiveWorkspaceRelPath(b *testing.B) {
	paths := []string{
		"src/internal/hub/turn.go",
		"docs/rules/orchestration-and-context.md",
		".agents/mcp_config.json",
		"nested/dir/keys/server.pem",
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, p := range paths {
			_ = isSensitiveWorkspaceRelPath(p)
		}
	}
}

func TestPerf20261228aIsSensitiveWorkspaceRelPathEquivalence(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"   ", false},
		{"src/internal/hub/turn.go", false},
		{"./docs/./rules/a.md", false},
		{"../escape", true},
		{"a/b/../c", true},
		{".env", true},
		{"sub/.ENV.local", true},
		{".agents/mcp_config.json", true},
		{"sub/.Agents/MCP_CONFIG.JSON", true},
		{".pi/mcp.json", true},
		{"nested/dir/keys/server.pem", true},
		{"a/.agents/./mcp_config.json", true},
		{"a/.agents/other/mcp_config.json", false},
	}
	for _, tc := range cases {
		if got := isSensitiveWorkspaceRelPath(tc.in); got != tc.want {
			t.Fatalf("isSensitiveWorkspaceRelPath(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
