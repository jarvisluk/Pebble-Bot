package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/state"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func makeR17PortableHub(tb testing.TB, botCount, projectCount int) *Hub {
	tb.Helper()
	h := makeR16PortableHub(tb, botCount, projectCount)
	cfgPath := filepath.Join(h.cfg.ProjectRoot, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"bots":[],"projects":[]}`), 0o644); err != nil {
		tb.Fatal(err)
	}
	h.lanesMu.Lock()
	h.cfg.ConfigPath = cfgPath
	h.lanesMu.Unlock()
	// Warm portableMeta cache so portableMetaHasBase == true.
	_ = h.ExportPortableBundle("host-a")
	return h
}

func TestR17ApplyPortableBundleAsyncMetaAndGatedScheduleNotify(t *testing.T) {
	h := makeR17PortableHub(t, 6, 4)

	var schedNotifyCount atomic.Int64
	h.SetOnSchedulesChanged(func() {
		schedNotifyCount.Add(1)
	})

	futureTS := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	// 1. Update bot name only (no schedule/bot membership/memory change) -> must NOT trigger notifySchedulesChanged.
	b := h.ExportPortableBundle("host-a")
	b.SourceHost = "peer-1"
	b.Bots[0].Name = "Bot 00 Renamed"
	b.Bots[0].UpdatedAt = futureTS
	res, _, err := h.ApplyPortableBundleWithOptions(b, config.PortableApplyOptions{})
	if err != nil || !res.Changed {
		t.Fatalf("ApplyPortableBundleWithOptions name update: res=%+v err=%v", res, err)
	}
	if got := schedNotifyCount.Load(); got != 0 {
		t.Fatalf("expected 0 schedule notifications for bot name update, got %d", got)
	}
	// In-memory portableMeta cache must immediately reflect the updated timestamp & digest.
	afterExport := h.ExportPortableBundle("host-a")
	if afterExport.Bots[0].Name != "Bot 00 Renamed" {
		t.Fatalf("expected renamed bot in export, got %q", afterExport.Bots[0].Name)
	}

	// 2. Update a schedule -> MUST trigger notifySchedulesChanged.
	futureTS2 := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	b2 := h.ExportPortableBundle("host-a")
	b2.SourceHost = "peer-1"
	b2.Bots[0].Schedules[0].DailyAt = "10:30"
	b2.Bots[0].UpdatedAt = futureTS2
	res2, _, err := h.ApplyPortableBundleWithOptions(b2, config.PortableApplyOptions{})
	if err != nil || !res2.Changed {
		t.Fatalf("ApplyPortableBundleWithOptions schedule update: res=%+v err=%v", res2, err)
	}
	if got := schedNotifyCount.Load(); got != 1 {
		t.Fatalf("expected 1 schedule notification for schedule update, got %d", got)
	}
}

func BenchmarkR17PortableMetaUpdate_BaselineSyncSQLite(b *testing.B) {
	h := makeR17PortableHub(b, 16, 8)
	baseBundle := h.ExportPortableBundle("host-a")
	baseTime := time.Now().UTC().Add(time.Hour)
	botID := baseBundle.Bots[0].ID
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ts := baseTime.Add(time.Duration(i+1) * time.Second).Format(time.RFC3339)
		// Baseline: synchronous SQLite read-modify-write on the POST /api/sync/portable request path.
		updatedMeta, err := h.store.UpdatePortableMeta(func(meta *state.PortableMetaState) error {
			bm := meta.Bots[botID]
			bm.UpdatedAt = ts
			bm.UpdatedBy = "peer-1"
			bm.Digest = "d-same"
			meta.Bots[botID] = bm
			return nil
		})
		if err != nil {
			b.Fatal(err)
		}
		h.portableMetaMu.Lock()
		h.setPortableMetaCacheLocked(updatedMeta)
		h.portableMetaMu.Unlock()
	}
}

func BenchmarkR17PortableMetaUpdate_OptimizedInMemCache(b *testing.B) {
	h := makeR17PortableHub(b, 16, 8)
	baseBundle := h.ExportPortableBundle("host-a")
	baseTime := time.Now().UTC().Add(time.Hour)
	botID := baseBundle.Bots[0].ID
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ts := baseTime.Add(time.Duration(i+1) * time.Second).Format(time.RFC3339)
		// Optimized request-path critical section: apply delta in-memory under portableMetaMu
		// (SQLite persistence is offloaded to h.GoBackground).
		h.portableMetaMu.Lock()
		bm := h.portableMetaCached.Bots[botID]
		bm.UpdatedAt = ts
		bm.UpdatedBy = "peer-1"
		bm.Digest = "d-same"
		h.portableMetaCached.Bots[botID] = bm
		h.setPortableMetaCacheLocked(h.portableMetaCached)
		h.portableMetaMu.Unlock()
	}
}

func BenchmarkR17ApplyPortableBundle_Changed_EndToEnd(b *testing.B) {
	h := makeR17PortableHub(b, 16, 8)
	baseBundle := h.ExportPortableBundle("host-a")
	baseBundle.SourceHost = "peer-1"
	baseTime := time.Now().UTC().Add(time.Hour)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ts := baseTime.Add(time.Duration(i+1) * time.Second).Format(time.RFC3339)
		bundle := baseBundle
		botsCopy := append([]config.PortableBotConfig(nil), baseBundle.Bots...)
		botsCopy[0].Name = fmt.Sprintf("Bot 00 v%d", i)
		botsCopy[0].UpdatedAt = ts
		bundle.Bots = botsCopy
		bundle.Projects = nil
		bundle.DeletedProjects = nil
		res, _, err := h.ApplyPortableBundleWithOptions(bundle, config.PortableApplyOptions{})
		if err != nil || !res.Changed {
			b.Fatalf("ApplyPortableBundleWithOptions failed: res=%+v err=%v", res, err)
		}
	}
}
