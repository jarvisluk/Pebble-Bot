package channel

import (
	"bot-hub/internal/hub"
	"testing"
)

func BenchmarkPerf20261230a_CollectWarmRouteCandidates(b *testing.B) {
	route := hub.WarmCacheRoute{
		Reason:          "sticky_offline_priority",
		StickyHostID:    "mac-mini",
		TargetHostID:    "macbook-pro",
		FallbackHostIDs: []string{"mac-mini", "predator", "linux-box"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []string
	for i := 0; i < b.N; i++ {
		sink, _ = collectWarmRouteCandidates(route, "self-host")
	}
	_ = sink
}

func TestPerf20261230a_CollectWarmRouteCandidates(t *testing.T) {
	t.Parallel()
	route := hub.WarmCacheRoute{
		Reason:          "sticky_offline_priority",
		StickyHostID:    "mac-mini",
		TargetHostID:    "macbook-pro",
		FallbackHostIDs: []string{"Mac-Mini", "predator", "macbook-pro", "  "},
	}
	cands, probe := collectWarmRouteCandidates(route, "self-host")
	if !probe {
		t.Fatalf("expected stickyOfflineProbe=true")
	}
	want := []string{"mac-mini", "macbook-pro", "predator"}
	if len(cands) != len(want) {
		t.Fatalf("got %v, want %v", cands, want)
	}
	for i := range want {
		if cands[i] != want[i] {
			t.Fatalf("cands[%d]=%q want=%q", i, cands[i], want[i])
		}
	}
}
