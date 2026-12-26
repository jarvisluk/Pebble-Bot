package harness

import (
	"strings"
	"testing"
)

func TestPerf20261227aHarnessParity(t *testing.T) {
	t.Parallel()
	termCases := map[string]bool{
		"completed":   true,
		" COMPLETED ": true,
		"done":        true,
		"Error":       true,
		"failed":      true,
		"cancelled":   true,
		"canceled":    true,
		"running":     false,
		"pending":     false,
		"":            false,
	}
	for in, want := range termCases {
		if got := isACPTerminalToolStatus(in); got != want {
			t.Errorf("isACPTerminalToolStatus(%q) = %v, want %v", in, got, want)
		}
	}

	prog, ok := buildACPPlanProgress([]acpPlanEntry{
		{Status: " Completed ", Content: "step 1"},
		{Status: "DONE", Content: "step 2"},
		{Status: "IN_PROGRESS", Content: "step 3"},
		{Status: "pending", Content: "step 4"},
	})
	if !ok || prog.Done != 2 || prog.Total != 4 || prog.Current != "step 3" {
		t.Fatalf("unexpected plan progress: ok=%v prog=%+v", ok, prog)
	}

	longName := strings.Repeat("你", 125)
	trunc := truncateACPToolDisplayName(longName)
	if len([]rune(trunc)) != acpToolDisplayNameMaxRunes || !strings.HasSuffix(trunc, "…") {
		t.Fatalf("unexpected truncateACPToolDisplayName: runeLen=%d suffix=%v", len([]rune(trunc)), strings.HasSuffix(trunc, "…"))
	}
	if got := truncateACPToolDisplayName("read_file"); got != "read_file" {
		t.Fatalf("short name altered: %q", got)
	}

	longPerm := strings.Repeat("a", 50)
	if got := truncatePermString(longPerm, 20); got != strings.Repeat("a", 8)+"…(truncated)" {
		t.Fatalf("truncatePermString(50, 20) = %q", got)
	}
	if got := truncatePermString("short", 20); got != "short" {
		t.Fatalf("truncatePermString(short, 20) = %q", got)
	}
}

func BenchmarkIsACPTerminalToolStatus(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = isACPTerminalToolStatus("COMPLETED")
	}
}

func BenchmarkTruncateACPToolDisplayName_Long(b *testing.B) {
	s := strings.Repeat("tool_name_segment/", 10)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = truncateACPToolDisplayName(s)
	}
}
