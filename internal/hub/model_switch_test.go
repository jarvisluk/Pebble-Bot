package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type compactableTaskTestHarness struct {
	*taskTestHarness
	supportsCompact bool
}

func (c *compactableTaskTestHarness) SupportsCompact() bool {
	return c.supportsCompact
}

func TestModelSwitchDeterministicThreeTiersNoCachePollutionAndStopOnError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var (
		mu         sync.Mutex
		calls      []handoffCallRecord
		failOnNext error
	)
	ocH := &handoffFakeHarness{kind: "opencode"}
	ocH.onRun = func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
		mu.Lock()
		calls = append(calls, handoffCallRecord{
			Harness:   "opencode",
			SessionID: opts.SessionID,
			Prompt:    opts.Prompt,
			Model:     opts.Bot.Model,
		})
		err := failOnNext
		failOnNext = nil
		mu.Unlock()
		if err != nil {
			return nil, err
		}
		prov := "anthropic"
		if strings.HasPrefix(opts.Bot.Model, "openai/") {
			prov = "openai"
		}
		ctxTok := 8000
		if callIdx == 2 {
			// Push context over default minRotateTokens (40000) to test Tier 2 large-context switch.
			ctxTok = 55000
		}
		sid := opts.SessionID
		if sid == "" {
			sid = fmt.Sprintf("rt_oc_%d", callIdx+1)
		}
		return &harness.TurnResult{
			BotID:     opts.Bot.ID,
			SessionID: sid,
			Provider:  prov,
			Model:     opts.Bot.Model,
			Text:      fmt.Sprintf("reply %d on %s", callIdx+1, opts.Bot.Model),
			Usage: harness.Usage{
				InputTokens:         ctxTok,
				CacheReadTokens:     0,
				CacheWriteTokens:    ctxTok,
				FirstStep:           &harness.StepUsage{InputTokens: ctxTok, CacheWriteTokens: ctxTok},
				ContextWindowTokens: 200000,
			},
		}, nil
	}

	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "dev")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	reg := harness.NewRegistry()
	reg.Register(ocH)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "hub.db"),
		Bots: []config.BotConfig{{
			ID:        "dev",
			Name:      "Dev",
			Workspace: ws,
			Harness:   "opencode",
			Model:     "anthropic/claude-sonnet-4-5",
		}},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	// Turn 1: anthropic/claude-sonnet-4-5 (small ctx = 8000).
	if _, err := h.Send(ctx, "dev", "initial goal: build cache controller", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	sess1, ok := store.Get("dev")
	if !ok || sess1.Model != "anthropic/claude-sonnet-4-5" || sess1.LastContextWindowTokens != 200000 {
		t.Fatalf("unexpected sess1: ok=%v %+v", ok, sess1)
	}

	// Tier 1: same-provider small-context switch (sonnet -> opus, ctx=8000 < 40000) keeps runtime session in-place.
	opusModel := "anthropic/claude-opus-4-6"
	if _, err := h.UpdateBot("dev", BotUpdate{Model: &opusModel}); err != nil {
		t.Fatalf("UpdateBot opus: %v", err)
	}
	// Verify UpdateBot invalidated window & cache touch while preserving executed model.
	sessInvalidated, _ := store.Get("dev")
	if sessInvalidated.Model != "anthropic/claude-sonnet-4-5" || sessInvalidated.LastContextWindowTokens != 0 || sessInvalidated.LastCacheTouchAt != "" {
		t.Fatalf("UpdateBot must preserve executed model and invalidate window/cacheTouch: %+v", sessInvalidated)
	}
	// EnsureActiveSession must NOT overwrite executed model on active session.
	ensured, err := store.EnsureActiveSession("dev", "opencode", opusModel)
	if err != nil || ensured.Model != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("EnsureActiveSession must not overwrite executed model: err=%v rec=%+v", err, ensured)
	}

	if _, err := h.Send(ctx, "dev", "turn 2 small ctx switch", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 2 failed: %v", err)
	}
	// Verify zero cachewindow observations were recorded during model switch!
	if obs, _ := store.ListCacheWindowObservations("", 20); len(obs) != 0 {
		t.Fatalf("model switch must not pollute cachewindow observations, got %d: %+v", len(obs), obs)
	}

	// Turn 3: same model opus, grows context to 55000 (>= minRotateTokens=40000).
	if _, err := h.Send(ctx, "dev", "turn 3 grow context", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 3 failed: %v", err)
	}

	// Tier 2: same-provider large-context switch (opus 55k -> haiku) forces fresh native runtime + Model switch handoff.
	haikuModel := "anthropic/claude-haiku-4-5"
	if _, err := h.UpdateBot("dev", BotUpdate{Model: &haikuModel}); err != nil {
		t.Fatalf("UpdateBot haiku: %v", err)
	}
	if _, err := h.Send(ctx, "dev", "turn 4 large ctx switch", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 4 failed: %v", err)
	}

	// Tier 3: cross-provider switch (anthropic/claude-haiku-4-5 -> openai/gpt-5.4) forces fresh native runtime even with small ctx (8000)!
	gptModel := "openai/gpt-5.4"
	if _, err := h.UpdateBot("dev", BotUpdate{Model: &gptModel}); err != nil {
		t.Fatalf("UpdateBot gpt-5.4: %v", err)
	}
	if _, err := h.Send(ctx, "dev", "turn 5 cross-provider switch", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 5 failed: %v", err)
	}

	// Stop-on-error: switch to broken model and fail with fatal session/context error -> must NOT fallback, must NOT retry, must NOT archive!
	badModel := "openai/bad-model"
	if _, err := h.UpdateBot("dev", BotUpdate{Model: &badModel}); err != nil {
		t.Fatalf("UpdateBot badModel: %v", err)
	}
	mu.Lock()
	failOnNext = errors.New("invalid session: model openai/bad-model not found")
	callsBeforeErr := len(calls)
	mu.Unlock()
	if _, err := h.Send(ctx, "dev", "turn 6 fail without fallback", SendOptions{Source: "web"}); err == nil {
		t.Fatal("expected Turn 6 error on bad model")
	}
	mu.Lock()
	gotCalls := append([]handoffCallRecord(nil), calls...)
	mu.Unlock()

	if len(gotCalls) != callsBeforeErr+1 {
		t.Fatalf("model switch failure must stop immediately without retry/fallback: calls before=%d after=%d", callsBeforeErr, len(gotCalls))
	}
	if store.ArchivedCount("dev") != 0 {
		t.Fatalf("model switch error must not archive logical session, archived=%d", store.ArchivedCount("dev"))
	}
	sessAfterErr, _ := store.Get("dev")
	if sessAfterErr.ID != sess1.ID || sessAfterErr.Model != "openai/gpt-5.4" {
		t.Fatalf("failed model switch must preserve logical session and last executed model: %+v", sessAfterErr)
	}

	// Inspect call sequence:
	// Call 0 (Turn 1): fresh rt_oc_1
	// Call 1 (Turn 2, Tier 1): reuses rt_oc_1 in-place
	// Call 2 (Turn 3): reuses rt_oc_1 (grows ctx=55000)
	// Call 3 (Turn 4, Tier 2): fresh SessionID="" + Model switch handoff
	// Call 4 (Turn 5, Tier 3): fresh SessionID="" + Model switch handoff
	if gotCalls[1].SessionID != "rt_oc_1" {
		t.Fatalf("Tier 1 small-ctx same-provider switch must keep rt_oc_1, got %q", gotCalls[1].SessionID)
	}
	if gotCalls[3].SessionID != "" || !strings.Contains(gotCalls[3].Prompt, "Model switch handoff") {
		t.Fatalf("Tier 2 large-ctx switch must start fresh runtime with Model switch handoff, got sid=%q prompt:\n%s", gotCalls[3].SessionID, gotCalls[3].Prompt)
	}
	if gotCalls[4].SessionID != "" || !strings.Contains(gotCalls[4].Prompt, "Model switch handoff") {
		t.Fatalf("Tier 3 cross-provider switch must start fresh runtime with Model switch handoff, got sid=%q prompt:\n%s", gotCalls[4].SessionID, gotCalls[4].Prompt)
	}
}

func TestClaudeShortAliasRecognizedAsSameModel(t *testing.T) {
	t.Parallel()
	prev, ok := resolveLastExecutedTarget("claude", "claude", "anthropic", "claude-sonnet-4-5-20250929", state.HarnessBinding{}, false)
	if !ok {
		t.Fatal("expected resolved prev target")
	}
	decSame := evaluateModelSwitch("claude", prev, true, "sonnet", 80000, nil)
	if decSame.ModelChanged || decSame.ForceFreshRuntime {
		t.Fatalf("claude short alias 'sonnet' must match resolved claude-sonnet-4-5-20250929: %+v", decSame)
	}
	decDiff := evaluateModelSwitch("claude", prev, true, "opus", 80000, nil)
	if !decDiff.ModelChanged || !decDiff.ForceFreshRuntime || decDiff.ProviderChanged {
		t.Fatalf("claude switch sonnet->opus with 80k ctx must force fresh same-provider runtime: %+v", decDiff)
	}
}

func TestModelIdentityCrossHarnessCustomProviderSuffixAndAuto(t *testing.T) {
	t.Parallel()

	claudeEnv := map[string]string{"ANTHROPIC_BASE_URL": "https://relay.example.com/v1"}
	prevClaude, ok := resolveLastExecutedTarget("claude", "claude", "relay.example.com", "claude-opus-4-6", state.HarnessBinding{}, false)
	if !ok {
		t.Fatal("expected resolved prev claude target")
	}
	if dec := evaluateModelSwitch("claude", prevClaude, true, "claude-opus-4-6[1m]", 80000, nil, claudeEnv); dec.ModelChanged || dec.ProviderChanged || dec.ForceFreshRuntime {
		t.Fatalf("claude relay + [1m] suffix must not trigger false model/provider switch: %+v", dec)
	}
	if dec := evaluateModelSwitch("claude", prevClaude, true, "opus[1m]", 80000, nil, claudeEnv); dec.ModelChanged || dec.ProviderChanged || dec.ForceFreshRuntime {
		t.Fatalf("claude relay + opus[1m] alias must not trigger false switch: %+v", dec)
	}
	claudeEnvChanged := map[string]string{"ANTHROPIC_BASE_URL": "https://other-relay.example.com/v1"}
	if dec := evaluateModelSwitch("claude", prevClaude, true, "claude-opus-4-6[1m]", 5000, nil, claudeEnvChanged); !dec.ModelChanged || !dec.ProviderChanged || !dec.ForceFreshRuntime {
		t.Fatalf("claude relay change must trigger authoritative provider switch: %+v", dec)
	}

	codexEnv := map[string]string{"OPENAI_BASE_URL": "https://codex-relay.example.com/v1"}
	prevCodex, ok := resolveLastExecutedTarget("codex", "codex", "codex-relay.example.com", "gpt-5.4", state.HarnessBinding{}, false)
	if !ok {
		t.Fatal("expected resolved prev codex target")
	}
	if dec := evaluateModelSwitch("codex", prevCodex, true, "gpt-5.4", 80000, nil, codexEnv); dec.ModelChanged || dec.ProviderChanged || dec.ForceFreshRuntime {
		t.Fatalf("codex custom OPENAI_BASE_URL must not trigger false provider switch: %+v", dec)
	}
	if dec := evaluateModelSwitch("codex", prevCodex, true, "gpt-5.4", 80000, nil); dec.ModelChanged || dec.ProviderChanged || dec.ForceFreshRuntime {
		t.Fatalf("codex host config.toml custom provider without botEnv must not trigger false provider switch: %+v", dec)
	}
	if dec := evaluateModelSwitch("claude", prevClaude, true, "claude-opus-4-6[1m]", 80000, nil); dec.ModelChanged || dec.ProviderChanged || dec.ForceFreshRuntime {
		t.Fatalf("claude host settings.json custom provider without botEnv must not trigger false provider switch: %+v", dec)
	}

	prevPi, ok := resolveLastExecutedTarget("pi", "pi", "magpie", "claude-sonnet-4-5", state.HarnessBinding{}, false)
	if !ok {
		t.Fatal("expected resolved prev pi target")
	}
	if dec := evaluateModelSwitch("pi", prevPi, true, "claude-sonnet-4-5", 80000, nil); dec.ModelChanged || dec.ProviderChanged || dec.ForceFreshRuntime {
		t.Fatalf("pi bare model with runtime provider must not trigger false provider switch: %+v", dec)
	}
	if dec := evaluateModelSwitch("pi", prevPi, true, "openrouter/claude-sonnet-4-5", 5000, nil); !dec.ModelChanged || !dec.ProviderChanged || !dec.ForceFreshRuntime {
		t.Fatalf("pi explicit provider switch must force fresh runtime: %+v", dec)
	}

	prevQoder, ok := resolveLastExecutedTarget("qoder", "qoder", "qwen", "qwen3-coder-plus", state.HarnessBinding{}, false)
	if !ok {
		t.Fatal("expected resolved prev qoder target")
	}
	if dec := evaluateModelSwitch("qoder", prevQoder, true, "auto", 80000, nil); dec.ModelChanged || dec.ForceFreshRuntime {
		t.Fatalf("qoder/trae 'auto' model must match resolved runtime model: %+v", dec)
	}
}

func TestHandoffAnchorPriorityIntactSelectionAndOmittedPointers(t *testing.T) {
	t.Parallel()
	anchor := state.ChatMessage{
		ID:        "msg_goal_01",
		Role:      "user",
		Text:      "PRIMARY_GOAL: migrate database safely without downtime",
		CreatedAt: "2026-12-12T10:00:00Z",
	}
	msgs := make([]state.ChatMessage, 0, 10)
	for i := 1; i <= 8; i++ {
		msgs = append(msgs, state.ChatMessage{
			ID:        fmt.Sprintf("msg_mid_%02d", i),
			Role:      "user",
			Text:      fmt.Sprintf("middle turn %d %s", i, strings.Repeat("x", 180)),
			CreatedAt: fmt.Sprintf("2026-12-12T10:%02d:00Z", i),
		})
	}
	msgs = append(msgs,
		state.ChatMessage{
			ID:        "msg_latest_u",
			Role:      "user",
			Text:      "LATEST_USER_REQUEST: check rollback script",
			CreatedAt: "2026-12-12T10:20:00Z",
		},
		state.ChatMessage{
			ID:        "msg_latest_a",
			Role:      "agent_reply",
			Text:      "LATEST_ASSISTANT_REPLY: rollback script verified",
			CreatedAt: "2026-12-12T10:21:00Z",
		},
	)

	block, kept := selectAndFormatHandoffWindow(handoffWindowOpts{
		Header:      "[Recent conversation window]",
		SessionID:   "ses_anchor_1",
		AnchorFirst: &anchor,
		Messages:    msgs,
		TotalBefore: 14,
		MaxChars:    900,
	})
	if kept < 3 {
		t.Fatalf("expected at least 3 anchored intact messages, got %d:\n%s", kept, block)
	}
	for _, want := range []string{
		"[Recent conversation window]",
		"PRIMARY_GOAL: migrate database safely",
		"LATEST_USER_REQUEST: check rollback script",
		"LATEST_ASSISTANT_REPLY: rollback script verified",
		"[Earlier context omitted:",
		"msg_mid_",
		`recall_session(sessionId="ses_anchor_1")`,
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("handoff block missing %q:\n%s", want, block)
		}
	}
}

func TestSlashCommandDeferInlineAndCrossHarnessReturnSafety(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	codexH := &handoffFakeHarness{kind: "codex"}
	claudeH := &handoffFakeHarness{kind: "claude"}

	codexH.onRun = func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
		ctxTok := 5000
		if callIdx == 2 {
			// Third codex call (normal turn after /status) pushes context over 75% of 200k.
			ctxTok = 175000
		}
		sid := opts.SessionID
		if sid == "" {
			sid = fmt.Sprintf("rt_codex_%d", callIdx+1)
		}
		return &harness.TurnResult{
			BotID:     opts.Bot.ID,
			SessionID: sid,
			Model:     "gpt-5.4",
			Text:      fmt.Sprintf("codex reply %d", callIdx+1),
			Usage: harness.Usage{
				InputTokens:         ctxTok,
				ContextWindowTokens: 200000,
			},
		}, nil
	}
	claudeH.onRun = func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
		return &harness.TurnResult{
			BotID:     opts.Bot.ID,
			SessionID: "rt_claude_1",
			Model:     "sonnet",
			Text:      fmt.Sprintf("claude reply %d", callIdx+1),
			Usage:     harness.Usage{InputTokens: 4000, ContextWindowTokens: 200000},
		}, nil
	}

	h, _ := newCrossHarnessTestHub(t, codexH, claudeH)

	// Turn 1 on Codex.
	if _, err := h.Send(ctx, "dev", "turn 1 codex", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 1: %v", err)
	}
	// Switch to Claude -> Turn 2.
	claudeName := "claude"
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &claudeName}); err != nil {
		t.Fatalf("switch to claude: %v", err)
	}
	if _, err := h.Send(ctx, "dev", "turn 2 claude delta work", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 2: %v", err)
	}
	// Switch back to Codex -> run slash command `/status` FIRST (must defer delta, NOT swallow!).
	codexName := "codex"
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &codexName}); err != nil {
		t.Fatalf("switch back to codex: %v", err)
	}
	if _, err := h.Send(ctx, "dev", "/status", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("slash /status: %v", err)
	}
	// Turn 3 normal on Codex -> MUST receive Turn 2's delta! (And pushes Codex ctx to 175k / 200k.)
	if _, err := h.Send(ctx, "dev", "turn 3 codex continue", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 3: %v", err)
	}

	// Switch to Claude for Turn 4, then back to Codex for Turn 5 -> Codex had 175k/200k (>=75%), so must reset runtime & use handoffSeed instead of handoffDelta!
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &claudeName}); err != nil {
		t.Fatalf("switch to claude 2: %v", err)
	}
	if _, err := h.Send(ctx, "dev", "turn 4 claude work", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 4: %v", err)
	}
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &codexName}); err != nil {
		t.Fatalf("switch back to codex 2: %v", err)
	}
	if _, err := h.Send(ctx, "dev", "turn 5 codex after heavy ctx", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 5: %v", err)
	}

	codexCalls := codexH.snapshotCalls()
	if len(codexCalls) != 4 {
		t.Fatalf("expected 4 codex calls (t1, /status, t3, t5), got %d", len(codexCalls))
	}
	if codexCalls[1].Prompt != "/status" {
		t.Fatalf("expected raw /status command, got %q", codexCalls[1].Prompt)
	}
	if !strings.Contains(codexCalls[2].Prompt, "[Delta conversation since your last turn]") ||
		!strings.Contains(codexCalls[2].Prompt, "turn 2 claude delta work") {
		t.Fatalf("slash command swallowed cross-harness delta! Turn 3 prompt:\n%s", codexCalls[2].Prompt)
	}
	if codexCalls[3].SessionID != "" || !strings.Contains(codexCalls[3].Prompt, "Cross-harness handoff") {
		t.Fatalf("returning to overloaded harness (175k/200k) must reset runtime to handoffSeed, got sid=%q prompt:\n%s", codexCalls[3].SessionID, codexCalls[3].Prompt)
	}
}

func TestBotChangedFilesNoteAndWorkerProjectMemoryGuardrailAndSwitch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	var (
		mu       sync.Mutex
		runCalls []harness.RunOptions
	)
	baseH := &taskTestHarness{
		kind: "wrk",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			idx := len(runCalls)
			runCalls = append(runCalls, opts)
			mu.Unlock()
			if strings.TrimSpace(opts.Prompt) == "/compact" {
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: opts.SessionID,
					Text:      "compacted",
					Usage:     harness.Usage{ContextUsedTokens: 12000, ContextWindowTokens: 200000},
				}, nil
			}
			ctxTok := 160000 // First turn ends at 160k / 200k (>= 75%) to trigger guardrail on follow-up!
			if idx > 0 {
				ctxTok = 20000
			}
			sid := opts.SessionID
			if sid == "" {
				sid = fmt.Sprintf("rt_wrk_%d", idx+1)
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: sid,
				Provider:  "anthropic",
				Model:     opts.Bot.Model,
				Text:      fmt.Sprintf("worker turn %d", idx+1),
				Usage: harness.Usage{
					InputTokens:         ctxTok,
					ContextWindowTokens: 200000,
				},
			}, nil
		},
	}
	capH := &compactableTaskTestHarness{taskTestHarness: baseH, supportsCompact: true}

	h, _ := newTaskTestHub(t, capH, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-w", Name: "Hub W"}
		cfg.Bots[0].Model = "anthropic/claude-sonnet-4-5"
		cfg.Bots[0].AllowedProjects = []string{"alpha"}
	})
	botID := h.cfg.Bots[0].ID

	alphaRepo := filepath.Join(tmp, "alpha-repo")
	initHubTestRepo(t, alphaRepo, "main.go", "package alpha\n")
	if err := os.WriteFile(filepath.Join(alphaRepo, "changed.go"), []byte("package alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	betaRepo := filepath.Join(tmp, "beta-repo")
	initHubTestRepo(t, betaRepo, "main.go", "package beta\n")
	if err := os.WriteFile(filepath.Join(betaRepo, "secret.go"), []byte("package beta\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := h.AddProject(ctx, ProjectCreateRequest{
		ID:            "alpha",
		Name:          "Alpha",
		DefaultBranch: "main",
		InitialMount:  &ProjectInitialMount{NodeID: "local", Path: alphaRepo},
	}); err != nil {
		t.Fatalf("AddProject alpha: %v", err)
	}
	if _, err := h.AddProject(ctx, ProjectCreateRequest{
		ID:            "beta",
		Name:          "Beta",
		DefaultBranch: "main",
		InitialMount:  &ProjectInitialMount{NodeID: "local", Path: betaRepo},
	}); err != nil {
		t.Fatalf("AddProject beta: %v", err)
	}

	// 1. botChangedFilesNote includes dirty files in allowed project alpha and excludes disallowed beta.
	botCfg, _ := h.GetBot(botID)
	changedNote := h.botChangedFilesNote(ctx, botCfg, time.Time{}, false)
	if !strings.Contains(changedNote, "[project:alpha]") || !strings.Contains(changedNote, "changed.go") {
		t.Fatalf("botChangedFilesNote missing alpha dirty file:\n%s", changedNote)
	}
	if strings.Contains(changedNote, "[project:beta]") || strings.Contains(changedNote, "secret.go") {
		t.Fatalf("botChangedFilesNote leaked disallowed project beta:\n%s", changedNote)
	}

	// 2. Hub Memory ACL enforces AllowedProjects on MemorySave / MemorySearch / MemoryGet.
	if _, err := h.MemorySave(ctx, botID, MemorySaveRequest{
		SaveReq: memory.SaveReq{
			Scope:     memory.ScopeProject,
			ProjectID: "alpha",
			Title:     "Alpha build note",
			Text:      "Run make build-alpha for alpha service.",
		},
	}); err != nil {
		t.Fatalf("MemorySave alpha: %v", err)
	}
	if _, err := h.MemorySave(ctx, botID, MemorySaveRequest{
		SaveReq: memory.SaveReq{
			Scope:     memory.ScopeProject,
			ProjectID: "beta",
			Title:     "Beta forbidden",
			Text:      "Should be rejected",
		},
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden saving to disallowed project beta, got %v", err)
	}

	// 3. Spawn project worker -> Turn 1 injects project memory snapshot & PEBBLE_PROJECT_ID in ExtraEnv + MCPEnv, persists ProjectID.
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:     botID,
		Kind:      state.TaskKindWorker,
		ProjectID: "alpha",
		Prompt:    "investigate alpha build",
		Delivery:  state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	if tk.ProjectID != "alpha" {
		t.Fatalf("expected persisted task.ProjectID=alpha, got %q", tk.ProjectID)
	}
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, ok, _ := h.store.GetBotTask(tk.ID)
		return ok && cur.Status == state.TaskStatusCompleted
	}, "worker turn 1 completed")

	// 4. Follow-up wake on worker with 160k/200k context -> triggers inline /compact guardrail AND preserves PEBBLE_PROJECT_ID!
	if _, err := h.SendToTask(ctx, tk.ID, "follow-up check"); err != nil {
		t.Fatalf("SendToTask follow-up: %v", err)
	}
	waitForHubCondition(t, 5*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(runCalls) >= 3
	}, "worker compact + follow-up executed")
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, ok, _ := h.store.GetBotTask(tk.ID)
		return ok && cur.Status == state.TaskStatusCompleted
	}, "worker follow-up completed")

	mu.Lock()
	gotRuns := append([]harness.RunOptions(nil), runCalls...)
	mu.Unlock()
	if !strings.Contains(gotRuns[0].Prompt, "## Project Memory (alpha)") || !strings.Contains(gotRuns[0].Prompt, "Alpha build note") {
		t.Fatalf("worker Turn 1 missing project memory snapshot:\n%s", gotRuns[0].Prompt)
	}
	if gotRuns[0].ExtraEnv["PEBBLE_PROJECT_ID"] != "alpha" || gotRuns[0].MCPEnv["PEBBLE_PROJECT_ID"] != "alpha" {
		t.Fatalf("worker Turn 1 missing PEBBLE_PROJECT_ID in env/mcpEnv: extra=%v mcp=%v", gotRuns[0].ExtraEnv, gotRuns[0].MCPEnv)
	}
	if gotRuns[1].Prompt != "/compact" {
		t.Fatalf("expected worker 75%% context guardrail to run /compact before follow-up, got %q", gotRuns[1].Prompt)
	}
	if gotRuns[2].ExtraEnv["PEBBLE_PROJECT_ID"] != "alpha" || gotRuns[2].MCPEnv["PEBBLE_PROJECT_ID"] != "alpha" {
		t.Fatalf("worker follow-up lost PEBBLE_PROJECT_ID: extra=%v mcp=%v", gotRuns[2].ExtraEnv, gotRuns[2].MCPEnv)
	}

	// 5. Same-harness cross-provider model switch via UpdateTask clears worker RuntimeSessionID cleanly!
	nextModel := "openai/gpt-5.4"
	updatedTk, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Model: &nextModel})
	if err != nil {
		t.Fatalf("UpdateTask cross-provider model: %v", err)
	}
	if updatedTk.RuntimeSessionID != "" || updatedTk.LastContextWindowTokens != 0 {
		t.Fatalf("cross-provider UpdateTask must clear worker runtime session and window, got %+v", updatedTk)
	}
}
