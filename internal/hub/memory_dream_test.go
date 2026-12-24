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

func TestDreamScopeProjectIsolation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "workspaces")
	st, err := state.NewStore(filepath.Join(tmp, "state.db"))
	if err != nil {
		t.Fatalf("state.NewStore: %v", err)
	}
	defer st.Close()
	ms, err := memory.NewStore(wsDir, st, memory.Config{})
	if err != nil {
		t.Fatalf("memory.NewStore: %v", err)
	}
	defer ms.Close()

	h := &Hub{
		store:  st,
		memory: ms,
		cfg:    &config.HubConfig{},
	}
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	// 1. Verify sanitizePrivateBotDreamPlan hard-blocks ScopeProject AND ScopeGlobal AND foreign bots.
	plan := &memory.DreamPlan{
		Summary: "private test",
		Operations: []memory.DreamOp{
			{Action: memory.DreamActionAdd, Scope: memory.ScopeProject, Title: "Proj Secret", Text: "Should be forced to bot scope"},
			{Action: memory.DreamActionAdd, Scope: "PROJECT", Title: "Proj Upper", Text: "Should also be forced to bot scope"},
			{Action: memory.DreamActionAdd, Scope: memory.ScopeGlobal, Title: "Global Leak", Text: "Should be forced to bot scope"},
			{Action: memory.DreamActionAdd, Scope: memory.ScopeBot, BotID: "other-bot", Title: "Cross Bot", Text: "Should be forced to own bot scope"},
		},
	}
	sanitizePrivateBotDreamPlan(plan, "priv-bot")
	for i, op := range plan.Operations {
		if op.Scope != memory.ScopeBot || op.BotID != "priv-bot" {
			t.Fatalf("op[%d] not forced to private bot scope: %+v", i, op)
		}
	}

	// 2. Verify private bot is hard-blocked from dreamProjectsForBot and runProjectDreamPass.
	privBot := config.BotConfig{ID: "priv-bot", PrivateSessions: true, ProjectTarget: "proj-a"}
	if got := h.dreamProjectsForBot(privBot); len(got) != 0 {
		t.Fatalf("expected private bot dreamProjectsForBot empty, got %v", got)
	}
	projRes := h.runProjectDreamPass(ctx, privBot, "proj-a", false, 1, true, 10, "s1", []string{"s1"}, nil, nil, "")
	if !projRes.Skipped {
		t.Fatalf("expected private bot project dream pass to be skipped, got %+v", projRes)
	}

	// 3. Verify project dream cursor does NOT collide with bot dream cursor of same ID.
	botCur := memory.DreamCursor{RunCount: 7, LastDailyDate: "2026-12-20"}
	if err := ms.SetDreamCursor(memory.ScopeBot, "alpha", botCur); err != nil {
		t.Fatalf("SetDreamCursor bot: %v", err)
	}
	projCur := memory.DreamCursor{RunCount: 3, LastDailyDate: "2026-12-23"}
	if err := h.setProjectDreamCursor("alpha", projCur); err != nil {
		t.Fatalf("setProjectDreamCursor: %v", err)
	}
	if got := ms.GetDreamCursor(memory.ScopeBot, "alpha"); got.RunCount != 7 {
		t.Fatalf("bot cursor clobbered by project cursor: %+v", got)
	}
	if got := h.getProjectDreamCursor("alpha"); got.RunCount != 3 || got.LastDailyDate != "2026-12-23" {
		t.Fatalf("unexpected project cursor: %+v", got)
	}

	// 4. Verify applyProjectDreamPlan isolates ScopeProject items from ScopeBot and other projects.
	projPlanA := &memory.DreamPlan{
		Summary: "proj-a dream",
		Operations: []memory.DreamOp{
			{Action: memory.DreamActionAdd, Scope: memory.ScopeBot, Title: "ProjA Arch", Text: "proj-a uses hexagonal ports and adapters."},
		},
	}
	appliedA, err := h.applyProjectDreamPlan(ctx, "proj-a", projPlanA, "worker", []string{"sess-1"}, now)
	if err != nil {
		t.Fatalf("applyProjectDreamPlan proj-a: %v", err)
	}
	if appliedA.Added != 1 {
		t.Fatalf("expected 1 item added to proj-a, got %+v", appliedA)
	}

	// Item must exist in proj-a only (not ScopeBot, not proj-b).
	resA, err := ms.Search(ctx, memory.SearchOpts{Scope: memory.ScopeProject, ProjectID: "proj-a", Query: "hexagonal"})
	if err != nil || len(resA.Items) != 1 || resA.Items[0].ProjectID != "proj-a" || resA.Items[0].Scope != memory.ScopeProject {
		t.Fatalf("expected item in proj-a, got err=%v items=%+v", err, resA)
	}
	resB, err := ms.Search(ctx, memory.SearchOpts{Scope: memory.ScopeProject, ProjectID: "proj-b", Query: "hexagonal"})
	if err != nil || len(resB.Items) != 0 {
		t.Fatalf("expected item absent from proj-b, got err=%v items=%+v", err, resB)
	}
	resBot, err := ms.Search(ctx, memory.SearchOpts{Scope: memory.ScopeBot, BotID: "worker", Query: "hexagonal"})
	if err != nil || len(resBot.Items) != 0 {
		t.Fatalf("expected item absent from bot scope, got err=%v items=%+v", err, resBot)
	}

	// Cross-project UPDATE from proj-b must be skipped/blocked and leave proj-a untouched.
	projPlanB := &memory.DreamPlan{
		Summary: "proj-b attempt",
		Operations: []memory.DreamOp{
			{Action: memory.DreamActionUpdate, ID: resA.Items[0].ID, Title: "Hijacked", Text: "should not overwrite"},
		},
	}
	appliedB, err := h.applyProjectDreamPlan(ctx, "proj-b", projPlanB, "worker", []string{"sess-2"}, now)
	if err != nil {
		t.Fatalf("applyProjectDreamPlan proj-b: %v", err)
	}
	if appliedB.Updated != 0 {
		t.Fatalf("expected cross-project UPDATE blocked/skipped, got %+v", appliedB)
	}
	gotA, err := ms.Get(ctx, memory.GetOpts{ID: resA.Items[0].ID, Scope: memory.ScopeProject, ProjectID: "proj-a"})
	if err != nil || gotA.Item.Title != "ProjA Arch" {
		t.Fatalf("proj-a item was mutated: err=%v item=%+v", err, gotA)
	}
}
