package memory

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestDreamProjectIndexPriorityAntiDrowning(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()

	// Seed older high-priority project pitfalls/rules first.
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	ms.clock = func() time.Time { return t0 }

	_, err := ms.Save(ctx, SaveReq{
		Scope: ScopeProject, ProjectID: "pebble", Kind: KindRule,
		Title: "Never Skip Race Tests", Text: "Always run go test -race for hub changes.",
	})
	tbMust(t, err)
	_, err = ms.Save(ctx, SaveReq{
		Scope: ScopeProject, ProjectID: "pebble", Kind: "pitfall", // alias -> KindLesson
		Title: "SQLite WAL Busy Trap", Text: "Always set busy_timeout on reader pool to avoid SQLITE_BUSY.",
		Tags: []string{"pitfall", "sqlite"},
	})
	tbMust(t, err)
	_, err = ms.Save(ctx, SaveReq{
		Scope: ScopeProject, ProjectID: "pebble", Kind: KindProcedure,
		Title: "Worktree Symlink Gotcha", Text: "Resolve symlinks before relative path jail checks.",
		Tags: []string{"gotcha"},
	})
	tbMust(t, err)

	// Flood project with 35 newer routine scheduling [decision] records.
	for i := 1; i <= 35; i++ {
		ts := t0.Add(time.Duration(i) * time.Hour)
		ms.clock = func() time.Time { return ts }
		_, err := ms.Save(ctx, SaveReq{
			Scope: ScopeProject, ProjectID: "pebble", Kind: KindDecision,
			Title: fmt.Sprintf("2026-12-30 Scheduling Batch %02d", i),
			Text:  fmt.Sprintf("Routine roadmap scheduling batch %d.", i),
		})
		tbMust(t, err)
	}

	// 1. Even BEFORE MEMORY.md exists, BuildSnapshot fallback must prioritize rules/lessons/gotchas ahead of decisions.
	snapBefore, err := ms.BuildSnapshot(ctx, SnapshotOpts{ProjectID: "pebble", MaxChars: 4000, Now: t0.Add(40 * time.Hour)})
	tbMust(t, err)
	idxRule := strings.Index(snapBefore, "Never Skip Race Tests")
	idxLesson := strings.Index(snapBefore, "SQLite WAL Busy Trap")
	idxGotcha := strings.Index(snapBefore, "Worktree Symlink Gotcha")
	idxDec := strings.Index(snapBefore, "2026-12-30 Scheduling Batch 35")
	if idxRule < 0 || idxLesson < 0 || idxGotcha < 0 || idxDec < 0 {
		t.Fatalf("expected all priority tiers present in fallback snapshot:\n%s", snapBefore)
	}
	if !(idxRule < idxLesson && idxLesson < idxGotcha && idxGotcha < idxDec) {
		t.Fatalf("expected rule < lesson < pitfall-tag < decision in fallback snapshot (rule=%d lesson=%d gotcha=%d dec=%d):\n%s",
			idxRule, idxLesson, idxGotcha, idxDec, snapBefore)
	}

	// 2. RebuildIndexFor builds _shared/projects/pebble/memory/MEMORY.md with the same anti-drowning order.
	idxDoc, err := ms.RebuildIndexFor(ctx, ScopeProject, "", "pebble")
	tbMust(t, err)
	if !strings.Contains(idxDoc.Content, "# Project Memory Index (pebble)") {
		t.Fatalf("unexpected project index header:\n%s", idxDoc.Content)
	}
	if !strings.Contains(idxDoc.Content, "[lesson] SQLite WAL Busy Trap") {
		t.Fatalf("expected pitfall alias normalized to [lesson] in project index:\n%s", idxDoc.Content)
	}
	iR := strings.Index(idxDoc.Content, "Never Skip Race Tests")
	iL := strings.Index(idxDoc.Content, "SQLite WAL Busy Trap")
	iG := strings.Index(idxDoc.Content, "Worktree Symlink Gotcha")
	iD := strings.Index(idxDoc.Content, "2026-12-30 Scheduling Batch 35")
	if !(iR < iL && iL < iG && iG < iD) {
		t.Fatalf("expected project MEMORY.md anti-drowning order (rule=%d lesson=%d gotcha=%d dec=%d):\n%s",
			iR, iL, iG, iD, idxDoc.Content)
	}

	// 3. KindLesson must be recency-exempt like KindRule.
	if !IsRecencyExempt(false, KindLesson) {
		t.Fatalf("expected KindLesson to be recency-exempt")
	}
}

func TestDreamGlobalRuleHighConfidenceAutoActivationAndGuards(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 3, 30, 0, 0, time.UTC)
	ms.clock = func() time.Time { return now }

	plan := &DreamPlan{
		Summary: "Auto-activate high-confidence cross-project rules",
		Operations: []DreamOp{
			{
				Action:          DreamActionAdd,
				Scope:           ScopeGlobal,
				SourceProjectID: "pebble",
				Kind:            KindRule,
				Title:           "Verify Race Under Load",
				Text:            "Always run go test -race -count=5 on concurrent tests before merging.",
				Confidence:      0.90,
			},
			{
				Action:          DreamActionAdd,
				Scope:           ScopeGlobal,
				SourceProjectID: "pebble-kit",
				Kind:            KindLesson,
				Title:           "Avoid Short Sleep In Async Tests",
				Text:            "Use channels or bounded polling instead of short time.Sleep in async tests.",
				Confidence:      0.88,
				Tags:            []string{"pitfall", "testing"},
			},
			{
				Action:     DreamActionAdd,
				Scope:      ScopeGlobal,
				Kind:       KindRule,
				Title:      "Tentative Low Confidence Rule",
				Text:       "Maybe prefer JSON output for scripts.",
				Confidence: 0.70,
			},
			{
				Action:     DreamActionAdd,
				Scope:      ScopeGlobal,
				Kind:       KindEpisode,
				Title:      "One-Off Incident",
				Text:       "Debugged staging timeout at 3am.",
				Confidence: 0.99,
				Explicit:   true,
			},
		},
	}

	res, err := ms.ApplyDreamPlanWithContext(ctx, ScopeGlobal, "", plan, now, DreamApplyContext{SourceBotID: "ops"})
	tbMust(t, err)
	if res.Added != 4 {
		t.Fatalf("expected 4 added, got %+v", res)
	}
	if len(res.AutoActivatedGlobal) != 2 {
		t.Fatalf("expected 2 auto-activated global rule/lesson items, got %+v", res.AutoActivatedGlobal)
	}
	if res.AutoActivatedGlobal[0].SourceProjectID != "pebble" || res.AutoActivatedGlobal[1].SourceProjectID != "pebble-kit" {
		t.Fatalf("unexpected sourceProjectId tracking: %+v", res.AutoActivatedGlobal)
	}

	active, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Status: StatusActive})
	tbMust(t, err)
	if len(active.Items) != 2 {
		t.Fatalf("expected 2 active global items, got %+v", active.Items)
	}
	cands, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Status: StatusCandidate})
	tbMust(t, err)
	if len(cands.Items) != 2 {
		t.Fatalf("expected low-confidence rule and episode in candidate, got %+v", cands.Items)
	}

	// Private bot must remain blocked from global auto-activation even with high confidence.
	privPlan := &DreamPlan{
		Summary: "Private leak attempt",
		Operations: []DreamOp{
			{Action: DreamActionAdd, Scope: ScopeGlobal, Kind: KindRule, Title: "Private Rule", Text: "Never leak private bot rules.", Confidence: 0.95, Explicit: true},
		},
	}
	privRes, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "secret", privPlan, now, DreamApplyContext{SourceBotID: "secret", PrivateSessions: true})
	tbMust(t, err)
	if privRes.Blocked != 1 || len(privRes.AutoActivatedGlobal) != 0 {
		t.Fatalf("expected private bot global write blocked, got %+v", privRes)
	}
}

func TestDreamCleanupCandidates(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)
	ms.clock = func() time.Time { return now }

	highConf, lowConf := 0.90, 0.55
	pinTrue := true

	// 1. High-confidence global rule candidate -> should promote and appear in AutoActivatedGlobal.
	candGlobalRule, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal, Kind: KindRule, Status: StatusCandidate,
		Title: "Global Check Before Push", Text: "Always run make check-arch before push.",
		Confidence: &highConf, SourceAuthor: AuthorDream, EvidenceBots: []string{"ops"},
	})
	tbMust(t, err)
	// 2. Untrusted imported global candidate -> must archive, NEVER promote.
	candUntrusted, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal, Kind: KindRule, Status: StatusCandidate,
		Title: "Untrusted Imported Rule", Text: "External imported rule.",
		Confidence: &highConf, SourceAuthor: AuthorImport,
	})
	tbMust(t, err)
	// 3. Low-confidence stale candidate -> must archive.
	candLow, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal, Kind: KindFact, Status: StatusCandidate,
		Title: "Stale Guess", Text: "Maybe uses port 1234.",
		Confidence: &lowConf, SourceAuthor: AuthorDream,
	})
	tbMust(t, err)
	// 4. Project lesson candidate -> should promote.
	candProjLesson, err := ms.Save(ctx, SaveReq{
		Scope: ScopeProject, ProjectID: "pebble", Kind: KindLesson, Status: StatusCandidate,
		Title: "Rebuild Project Index", Text: "Project dream must rebuild MEMORY.md.",
		SourceAuthor: AuthorDream,
	})
	tbMust(t, err)
	// 5. Pinned candidate -> must be skipped/untouched.
	candPinned, err := ms.Save(ctx, SaveReq{
		Scope: ScopeGlobal, Kind: KindFact, Status: StatusCandidate, Pin: &pinTrue,
		Title: "Pinned Pending", Text: "Keep pinned candidate untouched.",
		Confidence: &lowConf,
	})
	tbMust(t, err)

	// DryRun must not mutate anything.
	dryRes, err := ms.CleanupCandidates(ctx, CandidateCleanupOpts{DryRun: true}, now)
	tbMust(t, err)
	if dryRes.Scanned != 5 || dryRes.Promoted != 2 || dryRes.Archived != 2 || dryRes.Skipped != 1 {
		t.Fatalf("unexpected dry-run cleanup stats: %+v", dryRes)
	}
	if got, err := ms.Get(ctx, GetOpts{ID: candGlobalRule.Item.ID}); err != nil || got.Item.Status != StatusCandidate {
		t.Fatalf("dry-run mutated candGlobalRule: %+v err=%v", got, err)
	}

	// Execute real cleanup.
	realRes, err := ms.CleanupCandidates(ctx, CandidateCleanupOpts{DryRun: false}, now)
	tbMust(t, err)
	if realRes.Scanned != 5 || realRes.Promoted != 2 || realRes.Archived != 2 || realRes.Skipped != 1 {
		t.Fatalf("unexpected real cleanup stats: %+v", realRes)
	}
	if len(realRes.AutoActivatedGlobal) != 1 || realRes.AutoActivatedGlobal[0].ID != candGlobalRule.Item.ID {
		t.Fatalf("expected promoted global rule in AutoActivatedGlobal, got %+v", realRes.AutoActivatedGlobal)
	}

	assertStatus := func(id, want string) {
		t.Helper()
		got, err := ms.Get(ctx, GetOpts{ID: id})
		if err != nil || got.Item.Status != want {
			t.Fatalf("item %s status=%v want=%s err=%v", id, got, want, err)
		}
	}
	assertStatus(candGlobalRule.Item.ID, StatusActive)
	assertStatus(candUntrusted.Item.ID, StatusArchived)
	assertStatus(candLow.Item.ID, StatusArchived)
	assertStatus(candProjLesson.Item.ID, StatusActive)
	assertStatus(candPinned.Item.ID, StatusCandidate)

	// Indexes rebuilt with newly promoted items.
	gIdx, err := ms.ReadIndex(ctx, ScopeGlobal, "")
	tbMust(t, err)
	if !strings.Contains(gIdx.Content, "Global Check Before Push") {
		t.Fatalf("expected promoted global rule in global MEMORY.md:\n%s", gIdx.Content)
	}
	pIdx, err := ms.ReadIndexFor(ctx, ScopeProject, "", "pebble")
	tbMust(t, err)
	if !strings.Contains(pIdx.Content, "Rebuild Project Index") {
		t.Fatalf("expected promoted project lesson in project MEMORY.md:\n%s", pIdx.Content)
	}
}
