package memory

import (
	"context"
	"testing"
	"time"
)

func TestDreamSupersedeScopeProjectDismissedAndProjectID(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t, Config{})
	t.Cleanup(s.Close)

	const projectID = "proj-alpha"
	existing, err := s.Save(ctx, SaveReq{
		Scope:     ScopeProject,
		ProjectID: projectID,
		Kind:      KindFact,
		Title:     "Build System",
		Text:      "Uses bazel for builds",
		Status:    StatusActive,
	})
	if err != nil {
		t.Fatalf("seed project memory failed: %v", err)
	}

	_, _, existingFM, _, err := s.loadItemByID(ctx, existing.Item.ID)
	if err != nil {
		t.Fatalf("loadItemByID failed: %v", err)
	}
	if existingFM.Scope != ScopeProject || existingFM.ProjectID != projectID || existingFM.BotID != "" {
		t.Fatalf("unexpected existingFM: scope=%q botID=%q projectID=%q", existingFM.Scope, existingFM.BotID, existingFM.ProjectID)
	}

	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	nowISO := now.Format(time.RFC3339)
	todayStr := now.Format("2006-01-02")

	// 1. A dismissed replacement keyed by (ScopeProject, projectID, ...) must be blocked.
	dismissedTitle := "Dismissed Build Fact"
	dismissedText := "Uses ant for builds"
	dismissedFP := Fingerprint(ScopeProject, projectID, dismissedTitle, dismissedText)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO memory_dismissed (fingerprint, scope, bot_id, summary, dismissed_at) VALUES (?, ?, ?, ?, ?)`, dismissedFP, ScopeProject, projectID, dismissedTitle, nowISO); err != nil {
		t.Fatalf("insert memory_dismissed failed: %v", err)
	}
	s.invalidateDismissedCache()

	_, blocked, err := s.dreamSupersedeReplacement(
		ctx,
		existingFM,
		DreamOp{Action: DreamActionSupersede, ID: existing.Item.ID, Title: dismissedTitle, Text: dismissedText},
		DreamApplyContext{SessionIDs: []string{"sess-1"}},
		[]string{"bot-a"},
		"sess-1",
		nowISO,
		todayStr,
	)
	if err != nil {
		t.Fatalf("dismissed supersede returned unexpected err: %v", err)
	}
	if !blocked {
		t.Fatal("expected supersede replacement matching dismissed project memory to be blocked")
	}

	// 2. A non-dismissed replacement must preserve ScopeProject and ProjectID on Save.
	created, blocked, err := s.dreamSupersedeReplacement(
		ctx,
		existingFM,
		DreamOp{Action: DreamActionSupersede, ID: existing.Item.ID, Title: "Build System v2", Text: "Uses go test for builds"},
		DreamApplyContext{SessionIDs: []string{"sess-2"}},
		[]string{"bot-a"},
		"sess-2",
		nowISO,
		todayStr,
	)
	if err != nil {
		t.Fatalf("non-dismissed supersede Save failed: %v", err)
	}
	if blocked {
		t.Fatal("non-dismissed replacement unexpectedly blocked")
	}
	if created.Item.Scope != ScopeProject {
		t.Fatalf("created scope = %q, want %q", created.Item.Scope, ScopeProject)
	}
	if created.Item.ProjectID != projectID {
		t.Fatalf("created projectID = %q, want %q", created.Item.ProjectID, projectID)
	}
}
