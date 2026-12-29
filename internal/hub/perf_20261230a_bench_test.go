package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkPerf20261230a_FormatPromptWithForwardedFrom(b *testing.B) {
	fwd := &state.MessageForwardedFrom{
		BotID:      "alpha",
		BotName:    "Alpha Analyst",
		MessageID:  "msg_01JABCDEF1234567890",
		Role:       "assistant",
		SenderName: "Alpha Analyst",
		CreatedAt:  "2026-12-29T10:30:00.000000000Z",
		Text:       "## Architecture Spec\nUse **single-turn** forwarding with structured payload metadata so the target bot sees full provenance.",
		Comment:    "Please double-check section 2 and summarize trade-offs.",
		HasPayload: true,
	}
	prompt := fwd.Comment + "\n\n" + fwd.Text
	b.ReportAllocs()
	b.ResetTimer()
	var sink string
	for i := 0; i < b.N; i++ {
		sink = formatPromptWithForwardedFrom(prompt, fwd)
	}
	_ = sink
}

func BenchmarkPerf20261230a_NormalizeDistinctMediaIDs_Small(b *testing.B) {
	raw := []string{"med_1", " med_2 ", "med_1", "med_3", "med_4"}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []string
	for i := 0; i < b.N; i++ {
		sink = normalizeDistinctMediaIDs(raw)
	}
	_ = sink
}

func BenchmarkPerf20261230a_NormalizeDistinctMediaIDs_Single(b *testing.B) {
	raw := []string{"med_only_1"}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []string
	for i := 0; i < b.N; i++ {
		sink = normalizeDistinctMediaIDs(raw)
	}
	_ = sink
}

func BenchmarkPerf20261230a_PriorityRemoteHostsBeforeSelf(b *testing.B) {
	sched := MeshDeviceSchedule{
		DeviceOrder:     []string{"mac-mini", "macbook-pro", "predator", "linux-box"},
		OnDemandDevices: []string{"linux-box"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []string
	for i := 0; i < b.N; i++ {
		sink = priorityRemoteHostsBeforeSelf(sched, "predator", "mac-mini", false, nil)
	}
	_ = sink
}

func setupWarmRouteBenchHub(b *testing.B) *Hub {
	b.Helper()
	dir := b.TempDir()
	cfgPath := filepath.Join(dir, "bots.json")
	raw := `{"primaryBotId":"pebble","bots":[{"id":"pebble","name":"Pebble","workspace":"./workspaces/pebble","harness":"agy","model":"gemini-4-neon-medium"}]}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		b.Fatal(err)
	}
	cfg, _, err := config.Load(dir, cfgPath)
	if err != nil {
		b.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(dir, "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	_ = store.GetOrCreateHostID("predator-a0c1")
	msgStore, err := state.NewMessageStore(filepath.Join(dir, "messages"))
	if err != nil {
		b.Fatal(err)
	}
	reg := harness.NewRegistry()
	h := New(cfg, store, msgStore, reg)
	baseNow := time.Date(2026, 12, 30, 0, 28, 0, 0, time.UTC)
	h.setNowFunc(func() time.Time { return baseNow })
	if _, err := store.ImportSessions([]state.SyncSessionRow{{
		ID:           "ses_bench_1",
		BotID:        "pebble",
		Status:       "active",
		Harness:      "agy",
		Model:        "gemini-4-neon-medium",
		TurnCount:    12,
		OwnerHost:    "mac-mini-5c08",
		CreatedAt:    "2026-12-29T10:00:00.000000000Z",
		LastActiveAt: "2026-12-30T00:25:00.000000000Z",
	}}); err != nil {
		b.Fatal(err)
	}
	if _, err := store.UpsertBotHostAffinity(state.BotHostAffinity{
		BotID:     "pebble",
		HostID:    "mac-mini-5c08",
		LastRunAt: "2026-12-30T00:25:00.000000000Z",
		Source:    state.BotHostAffinitySourceTurn,
		UpdatedAt: "2026-12-30T00:25:00.000000000Z",
	}); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		h.Close()
		_ = store.Close()
	})
	return h
}

func BenchmarkPerf20261230a_ResolveExecutionRoute(b *testing.B) {
	h := setupWarmRouteBenchHub(b)
	b.ReportAllocs()
	b.ResetTimer()
	var sink WarmCacheRoute
	for i := 0; i < b.N; i++ {
		sink = h.ResolveExecutionRoute("pebble", ExecutionRouteOptions{})
	}
	_ = sink
}

func TestPerf20261230a_NormalizeDistinctMediaIDsEdgeCases(t *testing.T) {
	t.Parallel()
	if got := normalizeDistinctMediaIDs(nil); got != nil {
		t.Fatalf("expected nil, got %v", got)
	}
	if got := normalizeDistinctMediaIDs([]string{"  ", ""}); got != nil {
		t.Fatalf("expected nil for blank slice, got %v", got)
	}
	if got := normalizeDistinctMediaIDs([]string{" a "}); len(got) != 1 || got[0] != "a" {
		t.Fatalf("unexpected single result: %v", got)
	}
	small := normalizeDistinctMediaIDs([]string{"a", " b", "a", "", "c", "b", "d"})
	wantSmall := []string{"a", "b", "c", "d"}
	if len(small) != len(wantSmall) {
		t.Fatalf("small len=%d want=%d (%v)", len(small), len(wantSmall), small)
	}
	for i := range wantSmall {
		if small[i] != wantSmall[i] {
			t.Fatalf("small[%d]=%q want=%q", i, small[i], wantSmall[i])
		}
	}
	large := normalizeDistinctMediaIDs([]string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "2", "10", "9", "1"})
	if len(large) != 10 {
		t.Fatalf("large len=%d want=10 (%v)", len(large), large)
	}
}

func TestPerf20261230a_PriorityRemoteHostsBeforeSelfEdgeCases(t *testing.T) {
	t.Parallel()
	sched := MeshDeviceSchedule{
		DeviceOrder:     []string{"mac-mini", "Mac-Mini", "on-demand-1", "macbook", "predator", "after-self"},
		OnDemandDevices: []string{"ON-DEMAND-1"},
	}
	got := priorityRemoteHostsBeforeSelf(sched, "predator", "macbook", false, nil)
	if len(got) != 1 || got[0] != "mac-mini" {
		t.Fatalf("got %v, want [mac-mini]", got)
	}
	gotClient := priorityRemoteHostsBeforeSelf(sched, "predator", "", true, nil)
	if len(gotClient) != 3 || gotClient[0] != "mac-mini" || gotClient[1] != "macbook" || gotClient[2] != "after-self" {
		t.Fatalf("clientOnly got %v, want [mac-mini macbook after-self]", gotClient)
	}
	// Large schedule (> 8) exercises map fallback path.
	bigSched := MeshDeviceSchedule{
		DeviceOrder:     []string{"h1", "h2", "h3", "h4", "h5", "h6", "h7", "h8", "h9", "H2", "h10", "self"},
		OnDemandDevices: []string{"h1", "h3", "h5", "h7", "h9", "h11", "h12", "h13", "h14"},
	}
	bigGot := priorityRemoteHostsBeforeSelf(bigSched, "self", "h4", false, nil)
	if len(bigGot) != 4 || bigGot[0] != "h2" || bigGot[1] != "h6" || bigGot[2] != "h8" || bigGot[3] != "h10" {
		t.Fatalf("bigGot %v, want [h2 h6 h8 h10]", bigGot)
	}
}
