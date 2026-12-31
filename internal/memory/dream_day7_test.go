package memory

import (
	"context"
	"testing"
	"time"
)

func TestDreamActionUpdateRespectsDismissed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, _ := newTestStore(t, Config{})

	// Save and forget an item so it is recorded as dismissed.
	dismissed, err := s.Save(ctx, SaveReq{
		Scope:  ScopeBot,
		BotID:  "bot-a",
		Kind:   KindLesson,
		Title:  "Avoid legacy endpoint",
		Text:   "Never call /v1/deprecated in production.",
		Status: StatusActive,
	})
	if err != nil {
		t.Fatalf("save dismissed seed: %v", err)
	}
	if _, err := s.Forget(ctx, dismissed.Item.ID, ForgetOpts{Dismiss: true, Reason: "obsolete"}); err != nil {
		t.Fatalf("forget dismissed seed: %v", err)
	}

	// Save a separate active item that Dream will attempt to UPDATE.
	active, err := s.Save(ctx, SaveReq{
		Scope:  ScopeBot,
		BotID:  "bot-a",
		Kind:   KindLesson,
		Title:  "Current note",
		Text:   "Initial body text.",
		Status: StatusActive,
	})
	if err != nil {
		t.Fatalf("save active item: %v", err)
	}

	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	// 1. UPDATE rewriting title+text to match dismissed item must be blocked.
	planBlocked := &DreamPlan{
		Summary: "rewrite to dismissed",
		Operations: []DreamOp{
			{
				Action: DreamActionUpdate,
				ID:     active.Item.ID,
				Title:  "Avoid legacy endpoint",
				Text:   "Never call /v1/deprecated in production.",
			},
		},
	}
	resBlocked, err := s.ApplyDreamPlanWithContext(ctx, ScopeBot, "bot-a", planBlocked, now, DreamApplyContext{SourceBotID: "bot-a"})
	if err != nil {
		t.Fatalf("ApplyDreamPlan blocked: %v", err)
	}
	if resBlocked.Blocked != 1 || resBlocked.Updated != 0 {
		t.Fatalf("expected Blocked=1 Updated=0, got %+v", resBlocked)
	}

	// 2. Metadata-only UPDATE (no Title/Text change) must be allowed.
	planMeta := &DreamPlan{
		Summary: "metadata only",
		Operations: []DreamOp{
			{
				Action: DreamActionUpdate,
				ID:     active.Item.ID,
				Why:    "updated rationale",
				Tags:   []string{"ops"},
			},
		},
	}
	resMeta, err := s.ApplyDreamPlanWithContext(ctx, ScopeBot, "bot-a", planMeta, now, DreamApplyContext{SourceBotID: "bot-a"})
	if err != nil {
		t.Fatalf("ApplyDreamPlan meta: %v", err)
	}
	if resMeta.Updated != 1 || resMeta.Blocked != 0 {
		t.Fatalf("expected Updated=1 Blocked=0 for metadata-only update, got %+v", resMeta)
	}

	// 3. Non-dismissed Title/Text UPDATE must be allowed.
	planAllowed := &DreamPlan{
		Summary: "non-dismissed update",
		Operations: []DreamOp{
			{
				Action: DreamActionUpdate,
				ID:     active.Item.ID,
				Title:  "Use v2 endpoint",
				Text:   "Always call /v2/active in production.",
			},
		},
	}
	resAllowed, err := s.ApplyDreamPlanWithContext(ctx, ScopeBot, "bot-a", planAllowed, now, DreamApplyContext{SourceBotID: "bot-a"})
	if err != nil {
		t.Fatalf("ApplyDreamPlan allowed: %v", err)
	}
	if resAllowed.Updated != 1 || resAllowed.Blocked != 0 {
		t.Fatalf("expected Updated=1 Blocked=0 for non-dismissed update, got %+v", resAllowed)
	}
}

func TestLoadDreamDedupIndexProjectIsolation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, _ := newTestStore(t, Config{})

	title := "Shared title"
	text := "Identical project memory text."

	// Active items in proj-a and proj-b must produce distinct fingerprints.
	if _, err := s.Save(ctx, SaveReq{
		Scope:     ScopeProject,
		ProjectID: "proj-a",
		Kind:      KindRule,
		Title:     title,
		Text:      text,
		Status:    StatusActive,
	}); err != nil {
		t.Fatalf("save active proj-a: %v", err)
	}
	if _, err := s.Save(ctx, SaveReq{
		Scope:     ScopeProject,
		ProjectID: "proj-b",
		Kind:      KindRule,
		Title:     title,
		Text:      text,
		Status:    StatusActive,
	}); err != nil {
		t.Fatalf("save active proj-b: %v", err)
	}

	// Candidate items with identical title/text in proj-a and proj-b must NOT collide.
	candA, err := s.Save(ctx, SaveReq{
		Scope:     ScopeProject,
		ProjectID: "proj-a",
		Kind:      KindLesson,
		Title:     "Cand title",
		Text:      "Identical candidate text.",
		Status:    StatusCandidate,
	})
	if err != nil {
		t.Fatalf("save candidate proj-a: %v", err)
	}
	candB, err := s.Save(ctx, SaveReq{
		Scope:     ScopeProject,
		ProjectID: "proj-b",
		Kind:      KindLesson,
		Title:     "Cand title",
		Text:      "Identical candidate text.",
		Status:    StatusCandidate,
	})
	if err != nil {
		t.Fatalf("save candidate proj-b: %v", err)
	}

	idx := s.loadDreamDedupIndex(ctx)
	fpA := Fingerprint(ScopeProject, "proj-a", title, text)
	fpB := Fingerprint(ScopeProject, "proj-b", title, text)
	if fpA == fpB {
		t.Fatalf("expected distinct active fingerprints for proj-a and proj-b")
	}
	if !idx.activeFPs[fpA] || !idx.activeFPs[fpB] {
		t.Fatalf("expected both proj-a and proj-b activeFPs present: a=%v b=%v", idx.activeFPs[fpA], idx.activeFPs[fpB])
	}

	candFPA := Fingerprint(ScopeProject, "proj-a", "Cand title", "Identical candidate text.")
	candFPB := Fingerprint(ScopeProject, "proj-b", "Cand title", "Identical candidate text.")
	if got := idx.candidateByFP[candFPA]; got != candA.Item.ID {
		t.Fatalf("candidateByFP[proj-a] = %q, want %q", got, candA.Item.ID)
	}
	if got := idx.candidateByFP[candFPB]; got != candB.Item.ID {
		t.Fatalf("candidateByFP[proj-b] = %q, want %q", got, candB.Item.ID)
	}

	tkA := candidateTitleKey(ScopeProject, "proj-a", "Cand title")
	tkB := candidateTitleKey(ScopeProject, "proj-b", "Cand title")
	if got := idx.candidateByTitle[tkA]; got != candA.Item.ID {
		t.Fatalf("candidateByTitle[proj-a] = %q, want %q (ambiguous=%v)", got, candA.Item.ID, idx.ambiguousTitles[tkA])
	}
	if got := idx.candidateByTitle[tkB]; got != candB.Item.ID {
		t.Fatalf("candidateByTitle[proj-b] = %q, want %q (ambiguous=%v)", got, candB.Item.ID, idx.ambiguousTitles[tkB])
	}
	if idx.ambiguousTitles[tkA] || idx.ambiguousTitles[tkB] {
		t.Fatalf("expected neither project title key marked ambiguous")
	}
}

func TestListScopeItemMetaByStatusesProjectFilter(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _, _ := newTestStore(t, Config{})

	itemA, err := s.Save(ctx, SaveReq{
		Scope:     ScopeProject,
		ProjectID: "proj-a",
		Kind:      KindRule,
		Title:     "Proj A rule",
		Text:      "Only visible to proj-a.",
		Status:    StatusActive,
	})
	if err != nil {
		t.Fatalf("save proj-a: %v", err)
	}
	if _, err := s.Save(ctx, SaveReq{
		Scope:     ScopeProject,
		ProjectID: "proj-b",
		Kind:      KindRule,
		Title:     "Proj B rule",
		Text:      "Only visible to proj-b.",
		Status:    StatusActive,
	}); err != nil {
		t.Fatalf("save proj-b: %v", err)
	}

	got := s.listScopeItemMetaByStatuses(ctx, ScopeProject, "proj-a", []string{StatusActive})
	if len(got) != 1 || got[0].id != itemA.Item.ID {
		t.Fatalf("listScopeItemMetaByStatuses(proj-a) = %+v, want single item %q", got, itemA.Item.ID)
	}
}
