package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupFreshTurnPerf20261231dHub(t testing.TB, botHarness string, numProjects int) (*Hub, *botLane, config.BotConfig, *turnRuntimeEnv, *turnRetryState) {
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

	botCfg := config.BotConfig{
		ID:        "coder",
		Name:      "Coder",
		Harness:   botHarness,
		Model:     "claude-sonnet-4",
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
		handoffFakeHarness: &handoffFakeHarness{kind: botHarness},
		hasRuntimeSession:  func(_ config.BotConfig, _ string) bool { return false },
	}
	reg.Register(runner)

	projects := make([]project.ProjectConfig, 0, numProjects)
	workspaces := make([]config.NodeWorkspaceConfig, 0, numProjects)
	for i := 0; i < numProjects; i++ {
		id := "proj-" + string(rune('a'+i))
		projects = append(projects, project.ProjectConfig{
			ID:            id,
			Name:          "Project " + strings.ToUpper(string(rune('a'+i))),
			DefaultBranch: "main",
		})
		workspaces = append(workspaces, config.NodeWorkspaceConfig{
			ID:        "ws-" + id,
			ProjectID: id,
			Path:      filepath.Join(tmpDir, id),
		})
	}
	cfg := &config.HubConfig{
		ProjectRoot:    tmpDir,
		SharedDir:      sharedDir,
		SessionContext: sc,
		Bots:           []config.BotConfig{botCfg},
		Node: &config.NodeConfig{
			ID:         "predator",
			Name:       "Predator",
			Workspaces: workspaces,
		},
		Projects: projects,
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(h.Close)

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
	retryState := &turnRetryState{userMsgID: "msg-fresh-1"}
	return h, lane, botCfg, rtEnv, retryState
}

func BenchmarkPerf20261231d_PrepareTurnContext_FreshSession(b *testing.B) {
	h, lane, bot, rtEnv, retryState := setupFreshTurnPerf20261231dHub(b, "claude", 8)
	ctx := context.Background()
	opts := SendOptions{Source: "web"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pt, err := h.prepareTurnContext(ctx, lane, bot, rtEnv, "hello fresh session", nil, opts, 0, retryState)
		if err != nil {
			b.Fatalf("prepareTurnContext: %v", err)
		}
		if !pt.isFreshSession {
			b.Fatalf("expected isFreshSession=true")
		}
	}
}

func BenchmarkPerf20261231d_BuildTurnRuntimeEnv_NonOpenCode(b *testing.B) {
	h, lane, bot, _, _ := setupFreshTurnPerf20261231dHub(b, "claude", 8)
	ctx := context.Background()
	opts := SendOptions{Source: "web"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rtEnv, cleanup, err := h.buildTurnRuntimeEnv(ctx, lane, bot, opts)
		if err != nil {
			b.Fatalf("buildTurnRuntimeEnv: %v", err)
		}
		cleanup()
		if rtEnv == nil || rtEnv.runner == nil {
			b.Fatalf("expected non-nil rtEnv")
		}
	}
}

func TestPerf20261231d_PrebuiltProjCtxAndRuntimeEnvSemantics(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	opts := SendOptions{Source: "web"}

	// Fresh session with projects: prompt must match calling buildTurnPromptForSessionWithMetrics directly.
	h, lane, bot, rtEnv, rs := setupFreshTurnPerf20261231dHub(t, "claude", 4)
	pt, err := h.prepareTurnContext(ctx, lane, bot, rtEnv, "hello fresh", nil, opts, 0, rs)
	if err != nil {
		t.Fatalf("prepareTurnContext fresh: %v", err)
	}
	wantProj := strings.TrimSpace(h.BuildBotProjectsContext(bot.ID))
	if pt.currentProjCtx != wantProj {
		t.Fatalf("currentProjCtx mismatch:\ngot:  %q\nwant: %q", pt.currentProjCtx, wantProj)
	}
	if !strings.Contains(pt.effectivePrompt, wantProj) {
		t.Fatalf("expected effectivePrompt to contain projects context:\n%s", pt.effectivePrompt)
	}
	if strings.Count(pt.effectivePrompt, "## Projects") != 1 {
		t.Fatalf("expected single ## Projects section, got %d in:\n%s", strings.Count(pt.effectivePrompt, "## Projects"), pt.effectivePrompt)
	}

	// Empty projects case: prebuilt empty string must NOT inject ## Projects.
	hEmpty, laneEmpty, botEmpty, rtEnvEmpty, rsEmpty := setupFreshTurnPerf20261231dHub(t, "claude", 0)
	ptEmpty, err := hEmpty.prepareTurnContext(ctx, laneEmpty, botEmpty, rtEnvEmpty, "hello no projects", nil, opts, 0, rsEmpty)
	if err != nil {
		t.Fatalf("prepareTurnContext empty: %v", err)
	}
	if ptEmpty.currentProjCtx != "" {
		t.Fatalf("expected empty currentProjCtx, got %q", ptEmpty.currentProjCtx)
	}
	if strings.Contains(ptEmpty.effectivePrompt, "## Projects") {
		t.Fatalf("unexpected ## Projects in prompt:\n%s", ptEmpty.effectivePrompt)
	}

	// Cross-harness seed prompt: prebuilt projects context matches default path byte-for-byte.
	gotSeed := h.buildCrossHarnessSeedPromptWithProjCtx(bot, "ses-test", "hello seed", nil, nil, 0, 4000, "", "", nil, nil, "", false, wantProj, true)
	wantSeed := h.buildCrossHarnessSeedPrompt(bot, "ses-test", "hello seed", nil, nil, 0, 4000, "", "", nil, nil, "", false)
	if gotSeed != wantSeed {
		t.Fatalf("seed prompt mismatch:\ngot:\n%s\nwant:\n%s", gotSeed, wantSeed)
	}
	if strings.Count(gotSeed, "## Projects") != 1 {
		t.Fatalf("expected single ## Projects section in seed prompt, got:\n%s", gotSeed)
	}
	gotSeedEmpty := hEmpty.buildCrossHarnessSeedPromptWithProjCtx(botEmpty, "ses-empty", "hello seed", nil, nil, 0, 4000, "", "", nil, nil, "", false, "", true)
	wantSeedEmpty := hEmpty.buildCrossHarnessSeedPrompt(botEmpty, "ses-empty", "hello seed", nil, nil, 0, 4000, "", "", nil, nil, "", false)
	if gotSeedEmpty != wantSeedEmpty {
		t.Fatalf("empty seed prompt mismatch:\ngot:\n%s\nwant:\n%s", gotSeedEmpty, wantSeedEmpty)
	}
	// Fresh session prompt: prebuilt projects context matches default path byte-for-byte.
	gotFresh := h.buildTurnPromptForSessionWithMetricsAndProjCtx(ctx, bot, "hello fresh", true, "", "", nil, nil, "", wantProj, true, nil)
	wantFresh := h.buildTurnPromptForSessionWithMetrics(ctx, bot, "hello fresh", true, "", "", nil, nil, "", nil)
	if gotFresh != wantFresh {
		t.Fatalf("fresh prompt mismatch:\ngot:\n%s\nwant:\n%s", gotFresh, wantFresh)
	}

	// buildTurnRuntimeEnv for non-opencode harness still populates expected env fields.
	envBuilt, cleanup, err := h.buildTurnRuntimeEnv(ctx, lane, bot, opts)
	if err != nil {
		t.Fatalf("buildTurnRuntimeEnv: %v", err)
	}
	defer cleanup()
	if envBuilt.extraEnv["PEBBLE_BOT_ID"] != bot.ID {
		t.Fatalf("expected PEBBLE_BOT_ID=%s, got %q", bot.ID, envBuilt.extraEnv["PEBBLE_BOT_ID"])
	}
	_ = time.Second
}
