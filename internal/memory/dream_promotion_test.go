package memory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDreamThreeChannelPromotionAndGuards(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()
	day1 := time.Date(2026, 12, 1, 3, 30, 0, 0, time.UTC)
	day2 := day1.Add(24 * time.Hour)
	ms.clock = func() time.Time { return day1 }

	planExplicit := &DreamPlan{
		Summary: "Channel A explicit checks",
		Operations: []DreamOp{
			{
				Action:   DreamActionAdd,
				Scope:    ScopeGlobal,
				Kind:     KindPreference,
				Title:    "Reply In Chinese",
				Text:     "Always reply in Simplified Chinese by default.",
				Explicit: true,
			},
			{
				Action:   DreamActionAdd,
				Scope:    ScopeGlobal,
				Kind:     KindRule,
				Title:    "Never Restart Clash",
				Text:     "Never restart Clash Verge without explicit user approval.",
				Explicit: true,
			},
			{
				Action:   DreamActionAdd,
				Scope:    ScopeGlobal,
				Kind:     KindEpisode,
				Title:    "Debugged Network Today",
				Text:     "Investigated DNS issue on Mac mini.",
				Explicit: true,
			},
		},
	}
	resA, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "ops", planExplicit, day1, DreamApplyContext{
		SourceBotID: "ops",
		SessionIDs:  []string{"sess_a1"},
	})
	if err != nil {
		t.Fatalf("ApplyDreamPlanWithContext channel A failed: %v", err)
	}
	if resA.Added != 3 {
		t.Fatalf("expected 3 added, got %+v", resA)
	}

	activeGlobal, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Status: StatusActive})
	if err != nil || len(activeGlobal.Items) != 1 || activeGlobal.Items[0].Title != "Reply In Chinese" {
		t.Fatalf("expected only explicit global preference to go active directly, got %+v err=%v", activeGlobal, err)
	}
	globalIdx, err := ms.ReadIndex(ctx, ScopeGlobal, "")
	if err != nil || !strings.Contains(globalIdx.Content, "Reply In Chinese") {
		t.Fatalf("expected global MEMORY.md rebuilt with promoted item, got %+v err=%v", globalIdx, err)
	}

	candGlobal, err := ms.Search(ctx, SearchOpts{Scope: ScopeGlobal, Status: StatusCandidate})
	if err != nil || len(candGlobal.Items) != 2 {
		t.Fatalf("expected global rule and episode to remain candidate, got %+v err=%v", candGlobal, err)
	}

	planRuleConfirm := &DreamPlan{
		Summary: "Cross-bot confirm global rule",
		Operations: []DreamOp{
			{
				Action: DreamActionAdd,
				Scope:  ScopeGlobal,
				Kind:   KindRule,
				Title:  "Never Restart Clash",
				Text:   "Never restart Clash Verge without explicit user approval.",
			},
		},
	}
	resRule, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "dev", planRuleConfirm, day2, DreamApplyContext{
		SourceBotID: "dev",
		SessionIDs:  []string{"sess_dev1"},
	})
	if err != nil {
		t.Fatalf("cross-bot rule confirm failed: %v", err)
	}
	if resRule.Reinforced != 1 || resRule.Promoted != 0 {
		t.Fatalf("expected global rule to reinforce without auto-promotion, got %+v", resRule)
	}

	planPref1 := &DreamPlan{
		Summary: "Inferred global preference from ops",
		Operations: []DreamOp{
			{
				Action: DreamActionAdd,
				Scope:  ScopeGlobal,
				Kind:   KindPreference,
				Title:  "Concise Release Notes",
				Text:   "Keep release notes concise and grouped by subsystem.",
			},
		},
	}
	r1, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "ops", planPref1, day1, DreamApplyContext{
		SourceBotID: "ops",
		SessionIDs:  []string{"sess_ops1"},
	})
	if err != nil || r1.Added != 1 || r1.Promoted != 0 {
		t.Fatalf("expected inferred global preference queued as candidate, got %+v err=%v", r1, err)
	}

	rDup, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "ops", planPref1, day1, DreamApplyContext{
		SourceBotID: "ops",
		SessionIDs:  []string{"sess_ops1"},
	})
	if err != nil || rDup.Skipped != 1 || rDup.Reinforced != 0 || rDup.Promoted != 0 {
		t.Fatalf("expected identical bot/session/date replay to skip without reinforcing, got %+v err=%v", rDup, err)
	}

	rPriv, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "secret", planPref1, day2, DreamApplyContext{
		SourceBotID:     "secret",
		SessionIDs:      []string{"sess_priv1"},
		PrivateSessions: true,
	})
	if err != nil || rPriv.Blocked != 1 || rPriv.Promoted != 0 {
		t.Fatalf("expected private bot global write blocked, got %+v err=%v", rPriv, err)
	}

	planPrefParaphrased := &DreamPlan{
		Summary: "Second bot confirms preference",
		Operations: []DreamOp{
			{
				Action: DreamActionAdd,
				Scope:  ScopeGlobal,
				Kind:   KindPreference,
				Title:  "Concise Release Notes",
				Text:   "Release notes should stay brief and categorized.",
			},
		},
	}
	r2, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "dev", planPrefParaphrased, day1, DreamApplyContext{
		SourceBotID: "dev",
		SessionIDs:  []string{"sess_dev2"},
	})
	if err != nil || r2.Promoted != 1 || r2.Added != 0 {
		t.Fatalf("expected cross-bot confirmation to auto-promote global candidate, got %+v err=%v", r2, err)
	}
	globalIdxAfter, err := ms.ReadIndex(ctx, ScopeGlobal, "")
	if err != nil || !strings.Contains(globalIdxAfter.Content, "Concise Release Notes") {
		t.Fatalf("expected promoted global preference in global MEMORY.md, got %+v err=%v", globalIdxAfter, err)
	}

	planProfile := &DreamPlan{
		Summary: "Single-bot multi-session profile",
		Operations: []DreamOp{
			{
				Action: DreamActionAdd,
				Scope:  ScopeGlobal,
				Kind:   KindProfile,
				Title:  "Primary Dev Machine",
				Text:   "User develops primarily on Apple Silicon macOS.",
			},
		},
	}
	p1, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "ops", planProfile, day1, DreamApplyContext{
		SourceBotID: "ops",
		SessionIDs:  []string{"sess_p1"},
	})
	if err != nil || p1.Added != 1 || p1.Promoted != 0 {
		t.Fatalf("day1 sess1 expected candidate add, got %+v err=%v", p1, err)
	}
	p2, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "ops", planProfile, day1, DreamApplyContext{
		SourceBotID: "ops",
		SessionIDs:  []string{"sess_p2"},
	})
	if err != nil || p2.Reinforced != 1 || p2.Promoted != 0 {
		t.Fatalf("day1 sess2 expected reinforce only, got %+v err=%v", p2, err)
	}
	p3, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "ops", planProfile, day2, DreamApplyContext{
		SourceBotID: "ops",
		SessionIDs:  []string{"sess_p3"},
	})
	if err != nil || p3.Promoted != 1 {
		t.Fatalf("day2 sess3 expected auto-promotion (>=3 sessions and >=2 days), got %+v err=%v", p3, err)
	}

	lowConfPlan := &DreamPlan{
		Summary: "Low confidence bot fact",
		Operations: []DreamOp{
			{
				Action:     DreamActionAdd,
				Scope:      ScopeBot,
				Kind:       KindFact,
				Title:      "Preferred Test Runner",
				Text:       "Uses make test-fast for quick iterations.",
				Confidence: 0.45,
			},
		},
	}
	b1, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "ops", lowConfPlan, day1, DreamApplyContext{
		SourceBotID: "ops",
		SessionIDs:  []string{"sess_b1"},
	})
	if err != nil || b1.Added != 1 || b1.Promoted != 0 {
		t.Fatalf("expected low confidence bot fact as candidate, got %+v err=%v", b1, err)
	}
	b2, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "ops", lowConfPlan, day1, DreamApplyContext{
		SourceBotID: "ops",
		SessionIDs:  []string{"sess_b2"},
	})
	if err != nil || b2.Promoted != 1 {
		t.Fatalf("expected second session to auto-promote bot candidate, got %+v err=%v", b2, err)
	}
}

func TestDreamAntiBloatExpiryDecayCapAndPrune(t *testing.T) {
	t.Parallel()
	ms, _, _ := newTestStore(t, Config{})
	ctx := context.Background()
	now := time.Date(2026, 12, 14, 3, 30, 0, 0, time.UTC)

	ms.clock = func() time.Time { return now.Add(-35 * 24 * time.Hour) }
	staleCand, err := ms.Save(ctx, SaveReq{
		Scope:           ScopeBot,
		BotID:           "ops",
		Kind:            KindFact,
		Title:           "Old Unconfirmed Hint",
		Text:            "Maybe uses port 9090.",
		Status:          StatusCandidate,
		LastConfirmedAt: now.Add(-35 * 24 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	pinTrue := true
	pinnedCand, err := ms.Save(ctx, SaveReq{
		Scope:           ScopeBot,
		BotID:           "ops",
		Kind:            KindRule,
		Title:           "Pinned Candidate",
		Text:            "Must never auto-expire when pinned.",
		Status:          StatusCandidate,
		Pin:             &pinTrue,
		LastConfirmedAt: now.Add(-60 * 24 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}

	ms.clock = func() time.Time { return now.Add(-50 * 24 * time.Hour) }
	staleEp, err := ms.Save(ctx, SaveReq{
		Scope:           ScopeBot,
		BotID:           "ops",
		Kind:            KindEpisode,
		Title:           "Ancient Incident",
		Text:            "Restarted staging worker once in October.",
		Status:          StatusActive,
		LastConfirmedAt: now.Add(-50 * 24 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	accessedEp, err := ms.Save(ctx, SaveReq{
		Scope:           ScopeBot,
		BotID:           "ops",
		Kind:            KindEpisode,
		Title:           "Frequently Recalled Episode",
		Text:            "Important migration checklist episode.",
		Status:          StatusActive,
		LastConfirmedAt: now.Add(-50 * 24 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}

	ms.clock = func() time.Time { return now.Add(-100 * 24 * time.Hour) }
	oldArchived, err := ms.Save(ctx, SaveReq{
		Scope:  ScopeBot,
		BotID:  "ops",
		Kind:   KindFact,
		Title:  "Ancient Archived Item",
		Text:   "Obsolete fact from 100 days ago.",
		Status: StatusArchived,
	})
	if err != nil {
		t.Fatal(err)
	}

	ms.clock = func() time.Time { return now.Add(-2 * 24 * time.Hour) }
	expiredValidUntil, err := ms.Save(ctx, SaveReq{
		Scope:      ScopeBot,
		BotID:      "ops",
		Kind:       KindFact,
		Title:      "Temporary Freeze Window",
		Text:       "Deploy freeze until Dec 12.",
		Status:     StatusActive,
		ValidUntil: now.Add(-24 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}

	ms.clock = func() time.Time { return now }
	if _, err := ms.Search(ctx, SearchOpts{
		Scope: ScopeBot,
		BotID: "ops",
		Query: "migration checklist episode",
	}); err != nil {
		t.Fatal(err)
	}

	botMemDir := filepath.Join(ms.WorkspacesDir(), "ops", "memory")
	oldDailyPath := filepath.Join(botMemDir, "daily", now.Add(-70*24*time.Hour).Format("2006-01-02")+".md")
	recentDailyPath := filepath.Join(botMemDir, "daily", now.Add(-5*24*time.Hour).Format("2006-01-02")+".md")
	oldDiaryPath := filepath.Join(botMemDir, "dreams", now.Add(-40*24*time.Hour).Format("2006-01-02")+".md")
	recentDiaryPath := filepath.Join(botMemDir, "dreams", now.Add(-3*24*time.Hour).Format("2006-01-02")+".md")
	for _, p := range []string{oldDailyPath, recentDailyPath, oldDiaryPath, recentDiaryPath} {
		if err := AtomicWriteFile(p, []byte("# log\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	res, err := ms.ApplyDreamPlanWithContext(ctx, ScopeBot, "ops", &DreamPlan{
		Summary:    "Hygiene pass",
		Operations: []DreamOp{{Action: DreamActionNoop}},
	}, now, DreamApplyContext{SourceBotID: "ops"})
	if err != nil {
		t.Fatalf("ApplyDreamPlanWithContext hygiene failed: %v", err)
	}
	if res.Expired < 3 || res.Pruned < 3 {
		t.Fatalf("expected >=3 expired and >=3 pruned, got %+v", res)
	}

	if got, err := ms.Get(ctx, GetOpts{ID: staleCand.Item.ID}); err != nil || got.Item.Status != StatusArchived {
		t.Fatalf("expected 35d candidate archived, got %+v err=%v", got, err)
	}
	if ms.IsDismissed(ctx, ScopeBot, "ops", staleCand.Item.Title, staleCand.Item.Text) {
		t.Fatal("expired candidate must not be recorded in memory_dismissed")
	}
	if got, err := ms.Get(ctx, GetOpts{ID: pinnedCand.Item.ID}); err != nil || got.Item.Status != StatusCandidate {
		t.Fatalf("expected pinned candidate preserved, got %+v err=%v", got, err)
	}
	if got, err := ms.Get(ctx, GetOpts{ID: staleEp.Item.ID}); err != nil || got.Item.Status != StatusArchived {
		t.Fatalf("expected 50d untouched episode archived, got %+v err=%v", got, err)
	}
	if got, err := ms.Get(ctx, GetOpts{ID: accessedEp.Item.ID}); err != nil || got.Item.Status != StatusActive {
		t.Fatalf("expected recently accessed episode kept active, got %+v err=%v", got, err)
	}
	if got, err := ms.Get(ctx, GetOpts{ID: expiredValidUntil.Item.ID}); err != nil || got.Item.Status != StatusArchived {
		t.Fatalf("expected validUntil-expired item archived, got %+v err=%v", got, err)
	}
	if _, err := ms.Get(ctx, GetOpts{ID: oldArchived.Item.ID}); err == nil {
		t.Fatal("expected 100d archived item to be hard-pruned")
	}
	if _, err := os.Stat(oldDailyPath); !os.IsNotExist(err) {
		t.Fatalf("expected 70d daily file pruned, err=%v", err)
	}
	if _, err := os.Stat(recentDailyPath); err != nil {
		t.Fatalf("expected 5d daily file preserved, err=%v", err)
	}
	if _, err := os.Stat(oldDiaryPath); !os.IsNotExist(err) {
		t.Fatalf("expected 40d dream diary pruned, err=%v", err)
	}
	if _, err := os.Stat(recentDiaryPath); err != nil {
		t.Fatalf("expected 3d dream diary preserved, err=%v", err)
	}

	msCap, _, _ := newTestStore(t, Config{})
	msCap.clock = func() time.Time { return now }
	pinRule, err := msCap.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "capbot", Kind: KindRule, Pin: &pinTrue,
		Title: "Pinned Safety Rule", Text: "Always keep pinned safety rule.",
	})
	if err != nil {
		t.Fatal(err)
	}
	highRule, err := msCap.Save(ctx, SaveReq{
		Scope: ScopeBot, BotID: "capbot", Kind: KindRule,
		Title: "Important Unpinned Rule", Text: "Keep important unpinned rule.",
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < DreamMaxActivePerBot+4; i++ {
		if _, err := msCap.Save(ctx, SaveReq{
			Scope: ScopeBot, BotID: "capbot", Kind: KindEpisode,
			Title: fmt.Sprintf("Episode %03d", i), Text: fmt.Sprintf("Episode content %d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < DreamMaxCandidatesPerScope+3; i++ {
		if _, err := msCap.Save(ctx, SaveReq{
			Scope: ScopeBot, BotID: "capbot", Kind: KindFact, Status: StatusCandidate,
			Title: fmt.Sprintf("Candidate %03d", i), Text: fmt.Sprintf("Candidate content %d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}

	capRes, err := msCap.ApplyDreamPlanWithContext(ctx, ScopeBot, "capbot", &DreamPlan{
		Summary:    "Enforce caps",
		Operations: []DreamOp{{Action: DreamActionNoop}},
	}, now, DreamApplyContext{SourceBotID: "capbot"})
	if err != nil {
		t.Fatalf("cap ApplyDreamPlanWithContext failed: %v", err)
	}
	if capRes.Expired < 8 {
		t.Fatalf("expected at least 8 cap evictions (5 active + 3 candidate), got %+v", capRes)
	}
	activeAfter, err := msCap.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "capbot", Status: StatusActive, Limit: 10})
	if err != nil || activeAfter.Counts.Active != DreamMaxActivePerBot+1 {
		t.Fatalf("expected %d active items (cap %d + 1 pinned), got counts=%+v err=%v", DreamMaxActivePerBot+1, DreamMaxActivePerBot, activeAfter.Counts, err)
	}
	candsAfter, err := msCap.Search(ctx, SearchOpts{Scope: ScopeBot, BotID: "capbot", Status: StatusCandidate, Limit: 10})
	if err != nil || candsAfter.Counts.Candidate != DreamMaxCandidatesPerScope {
		t.Fatalf("expected %d candidates after cap, got counts=%+v err=%v", DreamMaxCandidatesPerScope, candsAfter.Counts, err)
	}
	if got, err := msCap.Get(ctx, GetOpts{ID: pinRule.Item.ID}); err != nil || got.Item.Status != StatusActive {
		t.Fatalf("expected pinned rule preserved, got %+v err=%v", got, err)
	}
	if got, err := msCap.Get(ctx, GetOpts{ID: highRule.Item.ID}); err != nil || got.Item.Status != StatusActive {
		t.Fatalf("expected high-priority rule retained over episodes, got %+v err=%v", got, err)
	}
}
