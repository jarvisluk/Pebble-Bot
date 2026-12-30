package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupPrepareTurnPerfHub(t testing.TB, deltaMsgs int, modelSwitch bool) (*Hub, *botLane, config.BotConfig, *turnRuntimeEnv, *turnRetryState) {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "pebble.db")
	wsDir := filepath.Join(tmpDir, "ws")
	sharedDir := filepath.Join(tmpDir, "shared")

	store, err := state.NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	botModel := "claude-sonnet-4"
	if modelSwitch {
		botModel = "claude-opus-4"
	}
	botCfg := config.BotConfig{
		ID:        "coder",
		Name:      "Coder",
		Harness:   "claude",
		Model:     botModel,
		Workspace: wsDir,
	}
	recent := 20
	sc := &config.SessionContextConfig{
		ContextWindowTokens:     200000,
		AutoCompactThresholdPct: 80,
		MinRotateTokens:         50000,
		RecentMessages:          &recent,
		SeedMaxChars:            8000,
	}
	reg := harness.NewRegistry()
	runner := &checkableHandoffFakeHarness{
		handoffFakeHarness: &handoffFakeHarness{kind: "claude"},
		hasRuntimeSession:  func(_ config.BotConfig, _ string) bool { return true },
	}
	reg.Register(runner)

	cfg := &config.HubConfig{
		ProjectRoot:    tmpDir,
		SharedDir:      sharedDir,
		SessionContext: sc,
		Bots:           []config.BotConfig{botCfg},
		Node: &config.NodeConfig{
			ID:   "predator",
			Name: "Predator",
			Workspaces: []config.NodeWorkspaceConfig{
				{ID: "ws-a", ProjectID: "proj-a", Path: filepath.Join(tmpDir, "proj-a")},
				{ID: "ws-b", ProjectID: "proj-b", Path: filepath.Join(tmpDir, "proj-b")},
			},
		},
		Projects: []project.ProjectConfig{
			{ID: "proj-a", Name: "Project A", DefaultBranch: "main"},
			{ID: "proj-b", Name: "Project B", DefaultBranch: "main"},
		},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(h.Close)

	sess, err := store.EnsureActiveSession(botCfg.ID, botCfg.Harness, "claude-sonnet-4")
	if err != nil {
		t.Fatalf("EnsureActiveSession: %v", err)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := store.AppendMessage(state.ChatMessage{
		ID:        "msg-init-u",
		BotID:     botCfg.ID,
		SessionID: sess.ID,
		Turn:      1,
		Role:      "user",
		Text:      "initial prompt for session",
		CreatedAt: nowStr,
	}); err != nil {
		t.Fatalf("AppendMessage user: %v", err)
	}
	if _, err := store.AppendMessage(state.ChatMessage{
		ID:        "msg-init-a",
		BotID:     botCfg.ID,
		SessionID: sess.ID,
		Turn:      1,
		Role:      "assistant",
		Text:      "initial reply from assistant",
		CreatedAt: nowStr,
	}); err != nil {
		t.Fatalf("AppendMessage assistant: %v", err)
	}

	localHost := h.HostID()
	if _, err := store.CommitTurnOutcome(state.TurnOutcomeCommit{
		BotID:     botCfg.ID,
		SessionID: sess.ID,
		TurnUpdate: &state.TurnRecordUpdate{
			Harness:             botCfg.Harness,
			Provider:            "anthropic",
			Model:               "claude-sonnet-4",
			RuntimeSessionID:    "rt-sess-perf-1",
			ContextTokens:       80000,
			ContextWindowTokens: 200000,
		},
		Binding: &state.HarnessBinding{
			OwnerKind:               state.HarnessBindingOwnerSession,
			OwnerID:                 sess.ID,
			Harness:                 botCfg.Harness,
			RuntimeSessionID:        "rt-sess-perf-1",
			HostID:                  localHost,
			LastContextTokens:       80000,
			LastContextWindowTokens: 200000,
			LastCacheTouchAt:        nowStr,
			UpdatedAt:               nowStr,
		},
		AdvanceBindingSeq: true,
	}); err != nil {
		t.Fatalf("CommitTurnOutcome: %v", err)
	}

	for i := 0; i < deltaMsgs; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		if _, err := store.AppendMessage(state.ChatMessage{
			ID:        fmt.Sprintf("msg-delta-%03d", i),
			BotID:     botCfg.ID,
			SessionID: sess.ID,
			Turn:      2 + i/2,
			Role:      role,
			Text:      fmt.Sprintf("delta context message %d with realistic content payload for session handoff", i),
			CreatedAt: nowStr,
		}); err != nil {
			t.Fatalf("AppendMessage delta %d: %v", i, err)
		}
	}

	h.lanesMu.RLock()
	lane := h.lanes[botCfg.ID]
	h.lanesMu.RUnlock()
	if lane == nil {
		t.Fatalf("missing lane for %s", botCfg.ID)
	}
	rtEnv := &turnRuntimeEnv{
		runner:   runner,
		extraEnv: map[string]string{"PEBBLE_BOT_ID": botCfg.ID},
	}
	retryState := &turnRetryState{userMsgID: "msg-current-turn"}
	return h, lane, botCfg, rtEnv, retryState
}

func BenchmarkPrepareTurnContext_WarmNoDelta(b *testing.B) {
	h, lane, bot, rtEnv, retryState := setupPrepareTurnPerfHub(b, 0, false)
	ctx := context.Background()
	opts := SendOptions{Source: "web"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pt, err := h.prepareTurnContext(ctx, lane, bot, rtEnv, "follow up question", nil, opts, 0, retryState)
		if err != nil {
			b.Fatalf("prepareTurnContext: %v", err)
		}
		if pt.handoffKind != handoffNone {
			b.Fatalf("expected handoffNone, got %v", pt.handoffKind)
		}
	}
}

func BenchmarkPrepareTurnContext_WarmWithDelta(b *testing.B) {
	h, lane, bot, rtEnv, retryState := setupPrepareTurnPerfHub(b, 20, false)
	ctx := context.Background()
	opts := SendOptions{Source: "web"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pt, err := h.prepareTurnContext(ctx, lane, bot, rtEnv, "follow up question", nil, opts, 0, retryState)
		if err != nil {
			b.Fatalf("prepareTurnContext: %v", err)
		}
		if pt.handoffKind != handoffDelta {
			b.Fatalf("expected handoffDelta, got %v", pt.handoffKind)
		}
	}
}

func BenchmarkPrepareTurnContext_ColdModelSwitch(b *testing.B) {
	ctx := context.Background()
	opts := SendOptions{Source: "web"}
	h, lane, bot, rtEnv, retryState := setupPrepareTurnPerfHub(b, 4, true)
	sess, _ := h.store.EnsureActiveSession(bot.ID, bot.Harness, "claude-sonnet-4")
	origBinding, _, _ := h.store.GetHarnessBinding(state.HarnessBindingOwnerSession, sess.ID, bot.Harness)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		_ = h.store.UpsertHarnessBinding(origBinding)
		b.StartTimer()
		pt, err := h.prepareTurnContext(ctx, lane, bot, rtEnv, "switch model prompt", nil, opts, 0, retryState)
		if err != nil {
			b.Fatalf("prepareTurnContext: %v", err)
		}
		if pt.handoffKind == handoffNone && !pt.isModelSwitchHandoff {
			b.Fatalf("expected model switch handoff")
		}
	}
}

func TestPrepareTurnContext_Perf20261230f_WarmAndColdSemantics(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	opts := SendOptions{Source: "web"}

	// Case 1: Warm turn with unseen delta messages.
	h1, lane1, bot1, rtEnv1, rs1 := setupPrepareTurnPerfHub(t, 6, false)
	pt1, err := h1.prepareTurnContext(ctx, lane1, bot1, rtEnv1, "hello delta", nil, opts, 0, rs1)
	if err != nil {
		t.Fatalf("warm delta prepareTurnContext: %v", err)
	}
	if pt1.handoffKind != handoffDelta {
		t.Fatalf("expected handoffDelta, got %v", pt1.handoffKind)
	}

	// Case 2: Cold model switch preserves currentProjCtx and produces seed handoff.
	h2, lane2, bot2, rtEnv2, rs2 := setupPrepareTurnPerfHub(t, 4, true)
	wantProj := strings.TrimSpace(h2.BuildBotProjectsContext(bot2.ID))
	pt2, err := h2.prepareTurnContext(ctx, lane2, bot2, rtEnv2, "hello switch", nil, opts, 0, rs2)
	if err != nil {
		t.Fatalf("cold switch prepareTurnContext: %v", err)
	}
	if pt2.currentProjCtx != wantProj {
		t.Fatalf("currentProjCtx mismatch:\ngot:  %q\nwant: %q", pt2.currentProjCtx, wantProj)
	}
}
