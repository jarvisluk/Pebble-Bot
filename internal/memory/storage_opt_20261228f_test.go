package memory

import (
	"bot-hub/internal/state"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newBenchStore20261228f(b *testing.B) (*Store, string) {
	b.Helper()
	tmp := b.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	if err := os.MkdirAll(filepath.Join(wsDir, "_shared"), 0o755); err != nil {
		b.Fatal(err)
	}
	st, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	ms, err := NewStore(wsDir, st, Config{MagpieConfigDir: filepath.Join(tmp, "nonexistent-magpie")})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(ms.Close)
	return ms, wsDir
}

func seedHygieneItem20261228f(tb testing.TB, ctx context.Context, ms *Store, botID, id, status, kind string, pin bool, lastISO, validUntil string) {
	tb.Helper()
	dir := filepath.Join(ms.workspacesDir, botID, "memory", "items")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		tb.Fatal(err)
	}
	fm := Frontmatter{
		ID:              id,
		Kind:            kind,
		Title:           "Item " + id,
		Status:          status,
		Pin:             pin,
		Confidence:      0.8,
		EvidenceCount:   1,
		CreatedAt:       lastISO,
		UpdatedAt:       lastISO,
		LastConfirmedAt: lastISO,
		ValidUntil:      validUntil,
		SourceAuthor:    AuthorAgent,
	}
	body := fmt.Sprintf("Body content for memory item %s in bot %s.", id, botID)
	absPath := filepath.Join(dir, id+".md")
	if err := AtomicWriteFile(absPath, []byte(RenderMarkdownItem(fm, body)), 0o644); err != nil {
		tb.Fatal(err)
	}
	_ = ctx
}

func TestMaintainScopeHygiene_SemanticsAndPrune(t *testing.T) {
	ms, wsDir := newR4TestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	freshISO := now.Add(-2 * 24 * time.Hour).Format(time.RFC3339)
	expCandISO := now.Add(-time.Duration(DreamCandidateExpireDays+5) * 24 * time.Hour).Format(time.RFC3339)
	staleEpISO := now.Add(-time.Duration(DreamEpisodeDecayDays+5) * 24 * time.Hour).Format(time.RFC3339)
	staleArchISO := now.Add(-time.Duration(DreamArchivedPruneDays+5) * 24 * time.Hour).Format(time.RFC3339)
	pastVU := now.Add(-24 * time.Hour).Format(time.RFC3339)

	seedHygieneItem20261228f(t, ctx, ms, "alpha", "cand_fresh", StatusCandidate, KindFact, false, freshISO, "")
	seedHygieneItem20261228f(t, ctx, ms, "alpha", "cand_old", StatusCandidate, KindFact, false, expCandISO, "")
	seedHygieneItem20261228f(t, ctx, ms, "alpha", "cand_old_pin", StatusCandidate, KindFact, true, expCandISO, "")
	seedHygieneItem20261228f(t, ctx, ms, "alpha", "act_fresh", StatusActive, KindFact, false, freshISO, "")
	seedHygieneItem20261228f(t, ctx, ms, "alpha", "act_vu_exp", StatusActive, KindFact, false, freshISO, pastVU)
	seedHygieneItem20261228f(t, ctx, ms, "alpha", "act_vu_pin", StatusActive, KindFact, true, freshISO, pastVU)
	seedHygieneItem20261228f(t, ctx, ms, "alpha", "act_ep_old", StatusActive, KindEpisode, false, staleEpISO, "")
	seedHygieneItem20261228f(t, ctx, ms, "alpha", "arch_old", StatusArchived, KindFact, false, staleArchISO, "")
	seedHygieneItem20261228f(t, ctx, ms, "alpha", "sup_old", StatusSuperseded, KindFact, false, staleArchISO, "")
	seedHygieneItem20261228f(t, ctx, ms, "alpha", "arch_old_pin", StatusArchived, KindFact, true, staleArchISO, "")
	seedHygieneItem20261228f(t, ctx, ms, "alpha", "arch_fresh", StatusArchived, KindFact, false, freshISO, "")
	backdateMemoryTree(t, wsDir)
	if _, err := ms.SyncFromDisk(ctx); err != nil {
		t.Fatal(err)
	}

	res := &DreamApplyResult{}
	var diaryOps []string
	activeChanged := ms.maintainScopeHygiene(ctx, ScopeBot, "alpha", now, res, &diaryOps)
	if !activeChanged {
		t.Fatalf("expected activeChanged=true")
	}
	if res.Expired != 3 {
		t.Fatalf("Expired = %d, want 3 (cand_old, act_vu_exp, act_ep_old); ops=%v", res.Expired, diaryOps)
	}
	if res.Pruned != 2 {
		t.Fatalf("Pruned = %d, want 2 (arch_old, sup_old)", res.Pruned)
	}

	mustExist := []string{"cand_fresh", "cand_old_pin", "act_fresh", "act_vu_pin", "arch_old_pin", "arch_fresh"}
	for _, id := range mustExist {
		if _, err := os.Stat(filepath.Join(wsDir, "alpha", "memory", "items", id+".md")); err != nil {
			t.Fatalf("expected %s to still exist: %v", id, err)
		}
	}
	mustGone := []string{"arch_old", "sup_old"}
	for _, id := range mustGone {
		if _, err := os.Stat(filepath.Join(wsDir, "alpha", "memory", "items", id+".md")); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be hard-deleted, err=%v", id, err)
		}
	}
	for _, id := range []string{"cand_old", "act_vu_exp", "act_ep_old"} {
		_, _, fm, _, err := ms.loadItemByID(ctx, id)
		if err != nil {
			t.Fatalf("load %s: %v", id, err)
		}
		if NormalizeStatus(fm.Status) != StatusArchived {
			t.Fatalf("expected %s archived, got %s", id, fm.Status)
		}
	}
}

func BenchmarkMaintainScopeHygiene_ColdCache(b *testing.B) {
	ms, _ := newBenchStore20261228f(b)
	ctx := context.Background()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	freshISO := now.Add(-2 * 24 * time.Hour).Format(time.RFC3339)

	for i := 0; i < 40; i++ {
		seedHygieneItem20261228f(b, ctx, ms, "alpha", fmt.Sprintf("cand_%03d", i), StatusCandidate, KindFact, false, freshISO, "")
	}
	for i := 0; i < 120; i++ {
		seedHygieneItem20261228f(b, ctx, ms, "alpha", fmt.Sprintf("act_%03d", i), StatusActive, KindFact, false, freshISO, "")
	}
	for i := 0; i < 40; i++ {
		seedHygieneItem20261228f(b, ctx, ms, "alpha", fmt.Sprintf("arch_%03d", i), StatusArchived, KindFact, false, freshISO, "")
	}
	if _, err := ms.SyncFromDisk(ctx); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ms.invalidateVecCache()
		res := &DreamApplyResult{}
		var diaryOps []string
		_ = ms.maintainScopeHygiene(ctx, ScopeBot, "alpha", now, res, &diaryOps)
	}
}

func BenchmarkMaintainScopeHygiene_HardDeletePrune(b *testing.B) {
	ms, _ := newBenchStore20261228f(b)
	ctx := context.Background()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	freshISO := now.Add(-2 * 24 * time.Hour).Format(time.RFC3339)
	staleArchISO := now.Add(-time.Duration(DreamArchivedPruneDays+5) * 24 * time.Hour).Format(time.RFC3339)

	for i := 0; i < 60; i++ {
		seedHygieneItem20261228f(b, ctx, ms, "alpha", fmt.Sprintf("act_%03d", i), StatusActive, KindFact, false, freshISO, "")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		for j := 0; j < 15; j++ {
			seedHygieneItem20261228f(b, ctx, ms, "alpha", fmt.Sprintf("stale_%02d", j), StatusArchived, KindFact, false, staleArchISO, "")
		}
		if _, err := ms.SyncFromDisk(ctx); err != nil {
			b.Fatal(err)
		}
		ms.invalidateVecCache()
		res := &DreamApplyResult{}
		var diaryOps []string
		b.StartTimer()
		_ = ms.maintainScopeHygiene(ctx, ScopeBot, "alpha", now, res, &diaryOps)
	}
}
