package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func makeR16PortableHub(tb testing.TB, botCount, projectCount int) *Hub {
	tb.Helper()
	root := tb.TempDir()
	st, err := state.NewStore(filepath.Join(root, "state", "hub.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = st.Close() })

	tVal := true
	bots := make([]config.BotConfig, botCount)
	for i := range bots {
		bots[i] = config.BotConfig{
			ID:        fmt.Sprintf("bot-%02d", i),
			Name:      fmt.Sprintf("Bot %02d", i),
			Harness:   "claude",
			Model:     "claude-sonnet-4-5",
			Workspace: filepath.Join(root, "workspaces", fmt.Sprintf("bot-%02d", i)),
			Schedules: []config.ScheduleConfig{
				{ID: "daily", Enabled: &tVal, DailyAt: "09:00", Prompt: "Daily check"},
			},
		}
	}
	projs := make([]project.ProjectConfig, projectCount)
	for i := range projs {
		projs[i] = project.ProjectConfig{
			ID:            fmt.Sprintf("proj-%02d", i),
			Name:          fmt.Sprintf("Project %02d", i),
			DefaultBranch: "main",
			UpdatedAt:     "2026-12-18T00:00:00Z",
		}
	}
	cfg := &config.HubConfig{
		ProjectRoot:  root,
		PrimaryBotID: "bot-00",
		Bots:         bots,
		Projects:     projs,
	}
	h := New(cfg, st, nil, nil)
	tb.Cleanup(h.Close)
	return h
}

func TestR16PortableMetaDigestFastPathAndCacheParity(t *testing.T) {
	h := makeR16PortableHub(t, 8, 4)

	// Warm initial export.
	b1 := h.ExportPortableBundle("host-a")
	if b1.ContentHash == "" || len(b1.Bots) != 8 || len(b1.Projects) != 4 {
		t.Fatalf("unexpected initial bundle: bots=%d projs=%d hash=%q", len(b1.Bots), len(b1.Projects), b1.ContentHash)
	}

	// Mark dirty without changing bots/projects (e.g. non-bot setting mutation).
	h.markPortableEntitiesDirty()
	b2 := h.ExportPortableBundle("host-a")
	if b2.ContentHash != b1.ContentHash {
		t.Fatalf("ContentHash drifted across no-op dirty export: got %q want %q", b2.ContentHash, b1.ContentHash)
	}

	// Mutate a bot and mark dirty -> must reconcile and change ContentHash.
	h.lanesMu.Lock()
	h.cfg.Bots[0].Name = "Renamed Bot 00"
	h.lanesMu.Unlock()
	h.markPortableEntitiesDirty()
	b3 := h.ExportPortableBundle("host-a")
	if b3.ContentHash == b1.ContentHash {
		t.Fatalf("expected ContentHash to change after bot rename")
	}
}

func BenchmarkR16GetOrReconcilePortableMeta_DirtyNoOp_BaselineSQLite(b *testing.B) {
	h := makeR16PortableHub(b, 16, 8)
	_ = h.ExportPortableBundle("host-a")
	h.lanesMu.RLock()
	bots := cloneBotsSlice(h.cfg.Bots)
	projs := config.CloneProjects(h.cfg.Projects)
	h.lanesMu.RUnlock()
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st := reconcilePortableMetaInStore(h.store, bots, projs, "host-a", now)
		_ = stateMetaToConfigMeta(st)
		_ = stateProjectMetaToConfigMeta(st)
	}
}

func BenchmarkR16GetOrReconcilePortableMeta_DirtyNoOp_OptimizedDigestSkip(b *testing.B) {
	h := makeR16PortableHub(b, 16, 8)
	_ = h.ExportPortableBundle("host-a")
	h.lanesMu.RLock()
	bots := cloneBotsSlice(h.cfg.Bots)
	projs := config.CloneProjects(h.cfg.Projects)
	h.lanesMu.RUnlock()
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.portableEntitiesDirty.Store(true)
		conv := h.getOrReconcilePortableMetaConverted(bots, projs, "host-a", now)
		if len(conv.botMeta) != 16 {
			b.Fatalf("unexpected botMeta len %d", len(conv.botMeta))
		}
	}
}

func BenchmarkR16ExportPortableMetaConvert_BaselinePerCall(b *testing.B) {
	h := makeR16PortableHub(b, 24, 12)
	_ = h.ExportPortableBundle("host-a")
	h.portableMetaMu.RLock()
	st := h.portableMetaCached
	h.portableMetaMu.RUnlock()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bm := stateMetaToConfigMeta(st)
		pm := stateProjectMetaToConfigMeta(st)
		if len(bm) != 24 || len(pm) != 12 {
			b.Fatal("unexpected lengths")
		}
	}
}

func BenchmarkR16ExportPortableMetaConvert_OptimizedCached(b *testing.B) {
	h := makeR16PortableHub(b, 24, 12)
	_ = h.ExportPortableBundle("host-a")
	h.lanesMu.RLock()
	bots := cloneBotsSlice(h.cfg.Bots)
	projs := config.CloneProjects(h.cfg.Projects)
	h.lanesMu.RUnlock()
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		conv := h.getOrReconcilePortableMetaConverted(bots, projs, "host-a", now)
		if len(conv.botMeta) != 24 || len(conv.projMeta) != 12 {
			b.Fatal("unexpected lengths")
		}
	}
}
