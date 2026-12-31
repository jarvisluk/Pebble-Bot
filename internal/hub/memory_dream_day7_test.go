package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"testing"
	"time"
)

func newDay7DreamTestHub(t *testing.T) (*Hub, func()) {
	t.Helper()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	ms, err := memory.NewStore(filepath.Join(tmp, "workspaces"), st, memory.Config{})
	if err != nil {
		_ = st.Close()
		t.Fatalf("memory.NewStore: %v", err)
	}
	h := &Hub{
		store:  st,
		memory: ms,
		cfg:    &config.HubConfig{},
	}
	return h, func() {
		ms.Close()
		_ = st.Close()
	}
}

func TestApplyProjectDreamPlan_UpdateRespectsDismissed(t *testing.T) {
	t.Parallel()
	h, cleanup := newDay7DreamTestHub(t)
	defer cleanup()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	// Dismiss a memory inside proj-a.
	dA, err := h.memory.Save(ctx, memory.SaveReq{
		Scope:     memory.ScopeProject,
		ProjectID: "proj-a",
		Kind:      memory.KindLesson,
		Title:     "Bad retry pattern",
		Text:      "Retry blindly without backoff.",
		Status:    memory.StatusActive,
	})
	if err != nil {
		t.Fatalf("save dismissed proj-a: %v", err)
	}
	if _, err := h.memory.Forget(ctx, dA.Item.ID, memory.ForgetOpts{Dismiss: true, Reason: "dismissed"}); err != nil {
		t.Fatalf("forget dismissed proj-a: %v", err)
	}

	// Active targets in proj-a and proj-b.
	activeA, err := h.memory.Save(ctx, memory.SaveReq{
		Scope:     memory.ScopeProject,
		ProjectID: "proj-a",
		Kind:      memory.KindLesson,
		Title:     "Note A",
		Text:      "Initial A.",
		Status:    memory.StatusActive,
	})
	if err != nil {
		t.Fatalf("save active proj-a: %v", err)
	}
	activeB, err := h.memory.Save(ctx, memory.SaveReq{
		Scope:     memory.ScopeProject,
		ProjectID: "proj-b",
		Kind:      memory.KindLesson,
		Title:     "Note B",
		Text:      "Initial B.",
		Status:    memory.StatusActive,
	})
	if err != nil {
		t.Fatalf("save active proj-b: %v", err)
	}

	// UPDATE in proj-a matching proj-a's dismissed item must be blocked.
	planA := &memory.DreamPlan{
		Summary: "rewrite to dismissed",
		Operations: []memory.DreamOp{
			{
				Action: memory.DreamActionUpdate,
				ID:     activeA.Item.ID,
				Title:  "Bad retry pattern",
				Text:   "Retry blindly without backoff.",
			},
		},
	}
	resA, err := h.applyProjectDreamPlan(ctx, "proj-a", planA, "bot-pub", nil, now)
	if err != nil {
		t.Fatalf("applyProjectDreamPlan proj-a: %v", err)
	}
	if resA.Blocked != 1 || resA.Updated != 0 {
		t.Fatalf("expected proj-a Blocked=1 Updated=0, got %+v", resA)
	}

	// Same UPDATE in proj-b must be allowed since it is only dismissed in proj-a.
	planB := &memory.DreamPlan{
		Summary: "rewrite in proj-b",
		Operations: []memory.DreamOp{
			{
				Action: memory.DreamActionUpdate,
				ID:     activeB.Item.ID,
				Title:  "Bad retry pattern",
				Text:   "Retry blindly without backoff.",
			},
		},
	}
	resB, err := h.applyProjectDreamPlan(ctx, "proj-b", planB, "bot-pub", nil, now)
	if err != nil {
		t.Fatalf("applyProjectDreamPlan proj-b: %v", err)
	}
	if resB.Updated != 1 || resB.Blocked != 0 {
		t.Fatalf("expected proj-b Updated=1 Blocked=0, got %+v", resB)
	}
}

func TestApplyProjectDreamPlan_SupersedePreservesKind(t *testing.T) {
	t.Parallel()
	h, cleanup := newDay7DreamTestHub(t)
	defer cleanup()

	ctx := context.Background()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	orig, err := h.memory.Save(ctx, memory.SaveReq{
		Scope:     memory.ScopeProject,
		ProjectID: "proj-a",
		Kind:      memory.KindRule,
		Title:     "Original rule",
		Text:      "Always run tests.",
		Status:    memory.StatusActive,
	})
	if err != nil {
		t.Fatalf("save orig: %v", err)
	}

	plan := &memory.DreamPlan{
		Summary: "supersede with empty kind",
		Operations: []memory.DreamOp{
			{
				Action: memory.DreamActionSupersede,
				ID:     orig.Item.ID,
				Title:  "Updated rule",
				Text:   "Always run tests with -race.",
				Kind:   "",
			},
		},
	}
	res, err := h.applyProjectDreamPlan(ctx, "proj-a", plan, "bot-pub", nil, now)
	if err != nil {
		t.Fatalf("applyProjectDreamPlan supersede: %v", err)
	}
	if res.Superseded != 1 {
		t.Fatalf("expected Superseded=1, got %+v", res)
	}

	items, err := h.memory.Search(ctx, memory.SearchOpts{
		Scope:     memory.ScopeProject,
		ProjectID: "proj-a",
		Status:    memory.StatusActive,
		Limit:     10,
	})
	if err != nil || items == nil || len(items.Items) != 1 {
		t.Fatalf("expected 1 active item after supersede, got err=%v items=%+v", err, items)
	}
	if items.Items[0].Kind != memory.KindRule {
		t.Fatalf("expected superseded replacement to inherit Kind=%q, got %q", memory.KindRule, items.Items[0].Kind)
	}
}

func TestProjectEligibleForGlobalDream(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		bots   []config.BotConfig
		projID string
		want   bool
	}{
		{
			name:   "empty project id blocked",
			bots:   []config.BotConfig{{ID: "pub"}},
			projID: "  ",
			want:   false,
		},
		{
			name: "private-only project blocked",
			bots: []config.BotConfig{
				{ID: "priv", PrivateSessions: true, AllowedProjects: []string{"secret"}},
			},
			projID: "secret",
			want:   false,
		},
		{
			name: "private-explicit plus unrestricted public blocked",
			bots: []config.BotConfig{
				{ID: "priv", PrivateSessions: true, AllowedProjects: []string{"secret"}},
				{ID: "pub"},
			},
			projID: "secret",
			want:   false,
		},
		{
			name: "specialized public bot does not starve unrelated project for unrestricted public bot",
			bots: []config.BotConfig{
				{ID: "spec", AllowedProjects: []string{"copy-strategy"}},
				{ID: "pub"},
			},
			projID: "pebble",
			want:   true,
		},
		{
			name: "private-explicit plus public-explicit allowed",
			bots: []config.BotConfig{
				{ID: "priv", PrivateSessions: true, AllowedProjects: []string{"shared"}},
				{ID: "pub", AllowedProjects: []string{"shared"}},
			},
			projID: "shared",
			want:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := projectEligibleForGlobalDream(tc.bots, tc.projID); got != tc.want {
				t.Fatalf("projectEligibleForGlobalDream(%q) = %v, want %v", tc.projID, got, tc.want)
			}
		})
	}
}
