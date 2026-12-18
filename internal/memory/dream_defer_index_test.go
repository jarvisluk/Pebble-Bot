package memory

import (
	"bot-hub/internal/state"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestApplyDreamPlanDeferIndexRewrite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	ws := filepath.Join(wsDir, "coder")
	if err := os.MkdirAll(filepath.Join(ws, "memory"), 0o755); err != nil {
		t.Fatal(err)
	}
	memIndexPath := filepath.Join(ws, "memory", "MEMORY.md")
	initialContent := "# Memory Index (coder)\n\n- existing entry\n"
	if err := os.WriteFile(memIndexPath, []byte(initialContent), 0o644); err != nil {
		t.Fatal(err)
	}

	stateSt, err := state.NewStore("")
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer stateSt.Close()
	st, err := NewStore(wsDir, stateSt, Config{})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	plan := &DreamPlan{
		Summary: "Consolidate new rule",
		Operations: []DreamOp{
			{
				Action:     DreamActionAdd,
				Scope:      ScopeBot,
				BotID:      "coder",
				Kind:       KindRule,
				Title:      "Stable KV cache rule",
				Text:       "Never rewrite MEMORY.md while a warm session is active.",
				Confidence: 0.9,
				Explicit:   true,
			},
		},
	}

	now := time.Date(2026, 12, 18, 5, 0, 0, 0, time.UTC)
	resDeferred, err := st.ApplyDreamPlanWithContext(ctx, ScopeBot, "coder", plan, now, DreamApplyContext{
		SourceBotID:             "coder",
		DeferIndexRewrite:       true,
		DeferGlobalIndexRewrite: true,
	})
	if err != nil {
		t.Fatalf("ApplyDreamPlanWithContext deferred: %v", err)
	}
	if !resDeferred.IndexDeferred {
		t.Fatalf("expected IndexDeferred=true, got false")
	}
	if resDeferred.Added != 1 {
		t.Fatalf("expected Added=1, got %d", resDeferred.Added)
	}
	gotAfterDefer, err := os.ReadFile(memIndexPath)
	if err != nil {
		t.Fatalf("read MEMORY.md after defer: %v", err)
	}
	if string(gotAfterDefer) != initialContent {
		t.Fatalf("MEMORY.md must remain untouched when DeferIndexRewrite=true;\ngot:\n%s\nwant:\n%s", string(gotAfterDefer), initialContent)
	}

	// Rebuilding when cold (DeferIndexRewrite=false) must update MEMORY.md.
	resCold, err := st.ApplyDreamPlanWithContext(ctx, ScopeBot, "coder", &DreamPlan{Summary: "Cold index rebuild"}, now.Add(time.Hour), DreamApplyContext{
		SourceBotID:             "coder",
		DeferIndexRewrite:       false,
		DeferGlobalIndexRewrite: false,
	})
	if err != nil {
		t.Fatalf("ApplyDreamPlanWithContext cold: %v", err)
	}
	if resCold.IndexDeferred {
		t.Fatalf("expected IndexDeferred=false when cold")
	}
	gotAfterCold, err := os.ReadFile(memIndexPath)
	if err != nil {
		t.Fatalf("read MEMORY.md after cold: %v", err)
	}
	if string(gotAfterCold) == initialContent {
		t.Fatalf("expected MEMORY.md to be updated when DeferIndexRewrite=false")
	}
}
