package hub

import "testing"

func TestMemoryPathOwnersAndNoisePathEquivalence(t *testing.T) {
	projCases := []struct {
		in   string
		want string
	}{
		{"_shared/projects/proj-a/memory/MEMORY.md", "proj-a"},
		{"workspaces/_shared/projects/proj-b/memory/daily/2026.md", "proj-b"},
		{"./_shared/projects/proj-c/memory/a", "proj-c"},
		{"_shared/projects/proj-a/other/file.md", ""},
		{"_shared/projects/proj-a", ""},
		{"bot-1/memory/MEMORY.md", ""},
		{"", ""},
	}
	for _, tc := range projCases {
		if got := ownerProjectFromMemoryPath(tc.in); got != tc.want {
			t.Fatalf("ownerProjectFromMemoryPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	botCases := []struct {
		in   string
		want string
	}{
		{"bot-alpha/memory/MEMORY.md", "bot-alpha"},
		{"workspaces/bot-beta/daily/2026.md", "bot-beta"},
		{"_shared/projects/p/memory/a.md", ""},
		{"memory/a.md", ""},
		{"MEMORY.md", ""},
		{"", ""},
	}
	for _, tc := range botCases {
		if got := ownerBotFromMemoryPath(tc.in); got != tc.want {
			t.Fatalf("ownerBotFromMemoryPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	noiseCases := []struct {
		in   string
		want bool
	}{
		{"src/main.go", false},
		{"./internal/hub/hub.go", false},
		{".DS_Store", true},
		{"dir/.ds_store", true},
		{"pkg/mod.PYC", true},
		{"a/.pebble/state.db", true},
		{"a/memory/notes.md", true},
		{"a/__pycache__/x.py", true},
		{".agents/skills/a/SKILL.md", true},
		{"", true},
	}
	for _, tc := range noiseCases {
		if got := isInternalWorkspaceNoisePath(tc.in); got != tc.want {
			t.Fatalf("isInternalWorkspaceNoisePath(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func BenchmarkOwnerProjectFromMemoryPath(b *testing.B) {
	const p = "workspaces/_shared/projects/pebble-bot/memory/MEMORY.md"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if got := ownerProjectFromMemoryPath(p); got != "pebble-bot" {
			b.Fatal(got)
		}
	}
}

func BenchmarkOwnerBotFromMemoryPath(b *testing.B) {
	const p = "workspaces/assistant/memory/daily/2026-12-27.md"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if got := ownerBotFromMemoryPath(p); got != "assistant" {
			b.Fatal(got)
		}
	}
}

func BenchmarkIsInternalWorkspaceNoisePath(b *testing.B) {
	const p = "internal/hub/perf_20261227e_bench_test.go"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if isInternalWorkspaceNoisePath(p) {
			b.Fatal("unexpected noise")
		}
	}
}
