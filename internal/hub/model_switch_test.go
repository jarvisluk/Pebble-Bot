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
		calls = append(calls, handoffCallRecord{Harness: "opencode", SessionID: opts.SessionID, Prompt: opts.Prompt, Model: opts.Bot.Model})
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
			ctxTok = 55000
		}
		sid := opts.SessionID
		if sid == "" {
			sid = fmt.Sprintf("rt_oc_%d", callIdx+1)
		}
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Provider: prov, Model: opts.Bot.Model, Text: fmt.Sprintf("reply %d on %s", callIdx+1, opts.Bot.Model), Usage: harness.Usage{InputTokens: ctxTok, CacheReadTokens: 0, CacheWriteTokens: ctxTok, FirstStep: &harness.StepUsage{InputTokens: ctxTok, CacheWriteTokens: ctxTok}, ContextWindowTokens: 200000}}, nil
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
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "hub.db"), Bots: []config.BotConfig{{ID: "dev", Name: "Dev", Workspace: ws, Harness: "opencode", Model: "anthropic/claude-sonnet-4-5"}}}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	if _, err := h.Send(ctx, "dev", "initial goal: build cache controller", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	sess1, ok := store.Get("dev")
	if !ok || sess1.Model != "anthropic/claude-sonnet-4-5" || sess1.LastContextWindowTokens != 200000 {
		t.Fatalf("unexpected sess1: ok=%v %+v", ok, sess1)
	}
	opusModel := "anthropic/claude-opus-4-6"
	if _, err := h.UpdateBot("dev", BotUpdate{Model: &opusModel}); err != nil {
		t.Fatalf("UpdateBot opus: %v", err)
	}
	if sessInvalidated, _ := store.Get("dev"); sessInvalidated.Model != "anthropic/claude-sonnet-4-5" || sessInvalidated.LastContextWindowTokens != 0 || sessInvalidated.LastCacheTouchAt != "" {
		t.Fatalf("UpdateBot must preserve executed model and invalidate window/cacheTouch: %+v", sessInvalidated)
	}
	ensured, err := store.EnsureActiveSession("dev", "opencode", opusModel)
	if err != nil || ensured.Model != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("EnsureActiveSession must not overwrite executed model: err=%v rec=%+v", err, ensured)
	}
	if _, err := h.Send(ctx, "dev", "turn 2 small ctx switch", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 2 failed: %v", err)
	}
	if obs, _ := store.ListCacheWindowObservations("", 20); len(obs) != 0 {
		t.Fatalf("model switch must not pollute cachewindow observations, got %d: %+v", len(obs), obs)
	}
	if _, err := h.Send(ctx, "dev", "turn 3 grow context", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 3 failed: %v", err)
	}
	haikuModel := "anthropic/claude-haiku-4-5"
	if _, err := h.UpdateBot("dev", BotUpdate{Model: &haikuModel}); err != nil {
		t.Fatalf("UpdateBot haiku: %v", err)
	}
	if _, err := h.Send(ctx, "dev", "turn 4 large ctx switch", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 4 failed: %v", err)
	}
	gptModel := "openai/gpt-5.4"
	if _, err := h.UpdateBot("dev", BotUpdate{Model: &gptModel}); err != nil {
		t.Fatalf("UpdateBot gpt-5.4: %v", err)
	}
	if _, err := h.Send(ctx, "dev", "turn 5 cross-provider switch", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 5 failed: %v", err)
	}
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
	if sessAfterErr, _ := store.Get("dev"); sessAfterErr.ID != sess1.ID || sessAfterErr.Model != "openai/gpt-5.4" {
		t.Fatalf("failed model switch must preserve logical session and last executed model: %+v", sessAfterErr)
	}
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
	if decSame := evaluateModelSwitch("claude", prev, true, "sonnet", 80000, nil); decSame.ModelChanged || decSame.ForceFreshRuntime {
		t.Fatalf("claude short alias 'sonnet' must match resolved claude-sonnet-4-5-20250929: %+v", decSame)
	}
	if decDiff := evaluateModelSwitch("claude", prev, true, "opus", 80000, nil); !decDiff.ModelChanged || !decDiff.ForceFreshRuntime || decDiff.ProviderChanged {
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
	anchor := state.ChatMessage{ID: "msg_goal_01", Role: "user", Text: "PRIMARY_GOAL: migrate database safely without downtime", CreatedAt: "2026-12-12T10:00:00Z"}
	msgs := make([]state.ChatMessage, 0, 10)
	for i := 1; i <= 8; i++ {
		msgs = append(msgs, state.ChatMessage{ID: fmt.Sprintf("msg_mid_%02d", i), Role: "user", Text: fmt.Sprintf("middle turn %d %s", i, strings.Repeat("x", 180)), CreatedAt: fmt.Sprintf("2026-12-12T10:%02d:00Z", i)})
	}
	msgs = append(msgs, state.ChatMessage{ID: "msg_latest_u", Role: "user", Text: "LATEST_USER_REQUEST: check rollback script", CreatedAt: "2026-12-12T10:20:00Z"}, state.ChatMessage{ID: "msg_latest_a", Role: "agent_reply", Text: "LATEST_ASSISTANT_REPLY: rollback script verified", CreatedAt: "2026-12-12T10:21:00Z"})
	block, kept := selectAndFormatHandoffWindow(handoffWindowOpts{Header: "[Recent conversation window]", SessionID: "ses_anchor_1", AnchorFirst: &anchor, Messages: msgs, TotalBefore: 14, MaxChars: 900})
	if kept < 3 {
		t.Fatalf("expected at least 3 anchored intact messages, got %d:\n%s", kept, block)
	}
	for _, want := range []string{"[Recent conversation window]", "PRIMARY_GOAL: migrate database safely", "LATEST_USER_REQUEST: check rollback script", "LATEST_ASSISTANT_REPLY: rollback script verified", "[Earlier context omitted:", "msg_mid_", `recall_session(sessionId="ses_anchor_1")`} {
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
			ctxTok = 175000
		}
		sid := opts.SessionID
		if sid == "" {
			sid = fmt.Sprintf("rt_codex_%d", callIdx+1)
		}
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Model: "gpt-5.4", Text: fmt.Sprintf("codex reply %d", callIdx+1), Usage: harness.Usage{InputTokens: ctxTok, ContextWindowTokens: 200000}}, nil
	}
	claudeH.onRun = func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_claude_1", Model: "sonnet", Text: fmt.Sprintf("claude reply %d", callIdx+1), Usage: harness.Usage{InputTokens: 4000, ContextWindowTokens: 200000}}, nil
	}
	h, _ := newCrossHarnessTestHub(t, codexH, claudeH)
	if _, err := h.Send(ctx, "dev", "turn 1 codex", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 1: %v", err)
	}
	claudeName := "claude"
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &claudeName}); err != nil {
		t.Fatalf("switch to claude: %v", err)
	}
	if _, err := h.Send(ctx, "dev", "turn 2 claude delta work", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 2: %v", err)
	}
	codexName := "codex"
	if _, err := h.UpdateBot("dev", BotUpdate{Harness: &codexName}); err != nil {
		t.Fatalf("switch back to codex: %v", err)
	}
	if _, err := h.Send(ctx, "dev", "/status", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("slash /status: %v", err)
	}
	if _, err := h.Send(ctx, "dev", "turn 3 codex continue", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 3: %v", err)
	}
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
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: opts.SessionID, Text: "compacted", Usage: harness.Usage{ContextUsedTokens: 12000, ContextWindowTokens: 200000}}, nil
			}
			ctxTok := 160000
			if idx > 0 {
				ctxTok = 20000
			}
			sid := opts.SessionID
			if sid == "" {
				sid = fmt.Sprintf("rt_wrk_%d", idx+1)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Provider: "anthropic", Model: opts.Bot.Model, Text: fmt.Sprintf("worker turn %d", idx+1), Usage: harness.Usage{InputTokens: ctxTok, ContextWindowTokens: 200000}}, nil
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
	if _, err := h.AddProject(ctx, ProjectCreateRequest{ID: "alpha", Name: "Alpha", DefaultBranch: "main", InitialMount: &ProjectInitialMount{NodeID: "local", Path: alphaRepo}}); err != nil {
		t.Fatalf("AddProject alpha: %v", err)
	}
	if _, err := h.AddProject(ctx, ProjectCreateRequest{ID: "beta", Name: "Beta", DefaultBranch: "main", InitialMount: &ProjectInitialMount{NodeID: "local", Path: betaRepo}}); err != nil {
		t.Fatalf("AddProject beta: %v", err)
	}
	botCfg, _ := h.GetBot(botID)
	changedNote := h.botChangedFilesNote(ctx, botCfg, time.Time{}, false)
	if !strings.Contains(changedNote, "[project:alpha]") || !strings.Contains(changedNote, "changed.go") {
		t.Fatalf("botChangedFilesNote missing alpha dirty file:\n%s", changedNote)
	}
	if strings.Contains(changedNote, "[project:beta]") || strings.Contains(changedNote, "secret.go") {
		t.Fatalf("botChangedFilesNote leaked disallowed project beta:\n%s", changedNote)
	}
	if _, err := h.MemorySave(ctx, botID, MemorySaveRequest{SaveReq: memory.SaveReq{Scope: memory.ScopeProject, ProjectID: "alpha", Title: "Alpha build note", Text: "Run make build-alpha for alpha service."}}); err != nil {
		t.Fatalf("MemorySave alpha: %v", err)
	}
	if _, err := h.MemorySave(ctx, botID, MemorySaveRequest{SaveReq: memory.SaveReq{Scope: memory.ScopeProject, ProjectID: "beta", Title: "Beta forbidden", Text: "Should be rejected"}}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden saving to disallowed project beta, got %v", err)
	}
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: botID, Kind: state.TaskKindWorker, ProjectID: "alpha", Prompt: "investigate alpha build", Delivery: state.TaskDeliverySilent, AllowNonWake: true})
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
	nextModel := "openai/gpt-5.4"
	updatedTk, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Model: &nextModel})
	if err != nil {
		t.Fatalf("UpdateTask cross-provider model: %v", err)
	}
	if updatedTk.RuntimeSessionID != "" || updatedTk.LastContextWindowTokens != 0 {
		t.Fatalf("cross-provider UpdateTask must clear worker runtime session and window, got %+v", updatedTk)
	}
}

func TestExplicitProviderFromBotEnvSchemelessAndMalformedURLs(t *testing.T) {
	t.Parallel()
	cases := []struct {
		harness string
		env     map[string]string
		want    string
	}{
		{"claude", map[string]string{"ANTHROPIC_BASE_URL": "proxy.internal:8080/v1"}, "proxy.internal"},
		{"claude", map[string]string{"ANTHROPIC_BASE_URL": "api.anthropic.com/v1"}, "anthropic"},
		{"claude", map[string]string{"ANTHROPIC_BASE_URL": "://bad-url"}, "custom"},
		{"claude", map[string]string{"ANTHROPIC_BASE_URL": "/relative/only"}, "custom"},
		{"codex", map[string]string{"OPENAI_BASE_URL": "codex.local:9000/v1"}, "codex.local"},
		{"codex", map[string]string{"OPENAI_BASE_URL": "://invalid"}, "custom"},
	}
	for _, tc := range cases {
		if got := explicitProviderFromBotEnv(tc.harness, tc.env); got != tc.want {
			t.Fatalf("explicitProviderFromBotEnv(%q, %v) = %q, want %q", tc.harness, tc.env, got, tc.want)
		}
	}
}

func TestThinkingLevelSuffixSwitchPreservesModelIdentityAcrossHarnesses(t *testing.T) {
	t.Parallel()
	sameCases := []struct {
		name, harness, prevProv, prevModel, nextModel string
	}{
		{"agy claude thinking suffix", "agy", "anthropic", "claude-sonnet-4-6-medium", "claude-sonnet-4-6-high"},
		{"pi colon thinking suffix", "pi", "anthropic", "claude-sonnet-4-5:low", "anthropic/claude-sonnet-4-5:high"},
		{"claude dash effort suffix", "claude", "anthropic", "claude-opus-4-6-medium", "claude-opus-4-6-max"},
		{"claude context and thinking suffix", "claude", "anthropic", "claude-opus-4-6[1m]", "claude-opus-4-6[1m]:high"},
		{"codex dash effort suffix", "codex", "openai", "gpt-5.4-low", "gpt-5.4-xhigh"},
		{"codex bare to effort suffix", "codex", "openai", "gpt-5.4", "gpt-5.4-high"},
	}
	for _, tc := range sameCases {
		t.Run(tc.name, func(t *testing.T) {
			prev, ok := resolveLastExecutedTarget(tc.harness, tc.harness, tc.prevProv, tc.prevModel, state.HarnessBinding{}, false)
			if !ok {
				t.Fatalf("expected resolved prev target for %s/%s", tc.harness, tc.prevModel)
			}
			dec := evaluateModelSwitch(tc.harness, prev, true, tc.nextModel, 190000, nil)
			if dec.ModelChanged || dec.ProviderChanged || dec.ForceFreshRuntime {
				t.Fatalf("thinking-level switch %s -> %s must preserve runtime session, got %+v", tc.prevModel, tc.nextModel, dec)
			}
			if !sameConfiguredModelIdentity(tc.harness, tc.prevModel, tc.nextModel) {
				t.Fatalf("sameConfiguredModelIdentity(%q, %q, %q) = false, want true", tc.harness, tc.prevModel, tc.nextModel)
			}
		})
	}
	diffCases := []struct {
		name, harness, prevProv, prevModel, nextModel string
	}{
		{"agy gemini medium to high", "agy", "google", "gemini-4-neon-medium", "gemini-4-neon-high"},
		{"agy gemini high to low", "agy", "google", "gemini-4-neon-high", "gemini-4-neon-low"},
		{"agy gemini bare to minimal", "agy", "google", "gemini-4-neon", "gemini-4-neon-minimal"},
		{"opencode gemini thinking suffix", "opencode", "google", "gemini-2.5-pro-low", "google/gemini-2.5-pro-high"},
		{"agy different base model", "agy", "google", "gemini-4-neon-medium", "gemini-4-hydrogen-medium"},
		{"pi cross provider with thinking suffix", "pi", "anthropic", "claude-sonnet-4-5:low", "openrouter/claude-sonnet-4-5:high"},
		{"qwen max vs plus", "qoder", "qwen", "qwen-max", "qwen-plus"},
		{"claude sonnet vs opus with effort", "claude", "anthropic", "claude-sonnet-4-6-high", "claude-opus-4-6-high"},
	}
	for _, tc := range diffCases {
		t.Run(tc.name, func(t *testing.T) {
			prev, ok := resolveLastExecutedTarget(tc.harness, tc.harness, tc.prevProv, tc.prevModel, state.HarnessBinding{}, false)
			if !ok {
				t.Fatalf("expected resolved prev target for %s/%s", tc.harness, tc.prevModel)
			}
			dec := evaluateModelSwitch(tc.harness, prev, true, tc.nextModel, 190000, nil)
			if !dec.ModelChanged || !dec.ForceFreshRuntime {
				t.Fatalf("real model switch %s -> %s must still force fresh runtime on 190k ctx, got %+v", tc.prevModel, tc.nextModel, dec)
			}
			if sameConfiguredModelIdentity(tc.harness, tc.prevModel, tc.nextModel) {
				t.Fatalf("sameConfiguredModelIdentity(%q, %q, %q) = true, want false", tc.harness, tc.prevModel, tc.nextModel)
			}
		})
	}
}

func TestThinkingLevelSwitchPreservesRuntimeSessionAndCacheOnLargeContext(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var (
		mu    sync.Mutex
		calls []handoffCallRecord
	)
	agyH := &handoffFakeHarness{kind: "agy"}
	agyH.onRun = func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
		mu.Lock()
		calls = append(calls, handoffCallRecord{Harness: "agy", SessionID: opts.SessionID, Prompt: opts.Prompt, Model: opts.Bot.Model})
		mu.Unlock()
		sid := opts.SessionID
		if sid == "" {
			sid = fmt.Sprintf("rt_agy_%d", callIdx+1)
		}
		if callIdx == 0 {
			return &harness.TurnResult{
				BotID: opts.Bot.ID, SessionID: sid, Provider: "anthropic", Model: opts.Bot.Model,
				Text: "turn 1 on medium",
				Usage: harness.Usage{
					InputTokens: 190000, CacheReadTokens: 0, ContextWindowTokens: 1000000,
					FirstStep: &harness.StepUsage{InputTokens: 190000},
				},
			}, nil
		}
		return &harness.TurnResult{
			BotID: opts.Bot.ID, SessionID: sid, Provider: "anthropic", Model: opts.Bot.Model,
			Text: "turn 2 on high with warm cache",
			Usage: harness.Usage{
				InputTokens: 4000, CacheReadTokens: 186000, ContextWindowTokens: 1000000,
				FirstStep: &harness.StepUsage{InputTokens: 4000, CacheReadTokens: 186000},
			},
		}, nil
	}
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "pebble")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(agyH)
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "hub.db"),
		SessionContext: &config.SessionContextConfig{ContextWindowTokens: 400000},
		Bots:           []config.BotConfig{{ID: "pebble", Name: "Pebble", Workspace: ws, Harness: "agy", Model: "claude-sonnet-4-6-medium"}},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	if _, err := h.Send(ctx, "pebble", "turn 1 build large context", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	sessBefore, ok := store.Get("pebble")
	if !ok || sessBefore.RuntimeSessionID != "rt_agy_1" || sessBefore.LastCacheTouchAt == "" || sessBefore.LastContextWindowTokens != 1000000 {
		t.Fatalf("unexpected sessBefore: ok=%v %+v", ok, sessBefore)
	}
	highModel := "claude-sonnet-4-6-high"
	if _, err := h.UpdateBot("pebble", BotUpdate{Model: &highModel}); err != nil {
		t.Fatalf("UpdateBot high: %v", err)
	}
	sessAfterUpdate, _ := store.Get("pebble")
	if sessAfterUpdate.LastCacheTouchAt == "" || sessAfterUpdate.LastContextWindowTokens != 1000000 {
		t.Fatalf("thinking-level UpdateBot must NOT invalidate cache touch or context window, got %+v", sessAfterUpdate)
	}
	if _, err := h.Send(ctx, "pebble", "turn 2 after switching thinking level", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 2 failed: %v", err)
	}
	mu.Lock()
	gotCalls := append([]handoffCallRecord(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 2 {
		t.Fatalf("expected 2 harness calls, got %d", len(gotCalls))
	}
	if gotCalls[1].SessionID != "rt_agy_1" {
		t.Fatalf("Turn 2 after thinking-level switch must reuse runtime session rt_agy_1, got %q", gotCalls[1].SessionID)
	}
	if gotCalls[1].Model != "claude-sonnet-4-6-high" {
		t.Fatalf("Turn 2 must pass updated thinking-level model claude-sonnet-4-6-high, got %q", gotCalls[1].Model)
	}
	if strings.Contains(gotCalls[1].Prompt, "Model switch handoff") {
		t.Fatalf("Turn 2 must not inject Model switch handoff:\n%s", gotCalls[1].Prompt)
	}
	msgs, err := store.ListMessages("pebble", 50)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	var lastAssistant *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "assistant" && msgs[i].Turn == 2 {
			lastAssistant = &msgs[i]
			break
		}
	}
	if lastAssistant == nil {
		t.Fatalf("assistant message for turn 2 not found in %+v", msgs)
	}
	if lastAssistant.ColdReason != state.ColdReasonNone {
		t.Fatalf("expected warm turn with empty ColdReason, got %q", lastAssistant.ColdReason)
	}
	if lastAssistant.CacheHitRate == nil || *lastAssistant.CacheHitRate < 0.9 {
		t.Fatalf("expected high CacheHitRate >= 0.9, got %v", lastAssistant.CacheHitRate)
	}
}

func TestStatusContextWindowAfterModelSwitchTo1MModel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hMock := &handoffFakeHarness{kind: "agy"}
	hMock.onRun = func(_ context.Context, _ int, opts harness.RunOptions) (*harness.TurnResult, error) {
		return &harness.TurnResult{
			BotID:     opts.Bot.ID,
			SessionID: "rt_agy_ctx_1",
			Provider:  "anthropic",
			Model:     opts.Bot.Model,
			Text:      "turn 1 reply",
			Usage: harness.Usage{
				InputTokens:         134000,
				ContextUsedTokens:   134000,
				ContextWindowTokens: 200000,
				FirstStep:           &harness.StepUsage{InputTokens: 134000},
			},
		}, nil
	}
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "slate")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(hMock)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "hub.db"),
		Bots: []config.BotConfig{{
			ID:        "slate",
			Name:      "Slate",
			Workspace: ws,
			Harness:   "agy",
			Model:     "anthropic/claude-sonnet-4-5",
		}},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })

	if _, err := h.Send(ctx, "slate", "initial turn on 200k model", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	sessBefore, ok := store.Get("slate")
	if !ok || sessBefore.LastContextWindowTokens != 200000 {
		t.Fatalf("expected initial LastContextWindowTokens=200000, got ok=%v %+v", ok, sessBefore)
	}

	// Switch to a 1M-window model (e.g. Gemini); UpdateBot clears LastContextWindowTokens to 0
	// until the next turn reports telemetry.
	geminiModel := "gemini-3-pro"
	if _, err := h.UpdateBot("slate", BotUpdate{Model: &geminiModel}); err != nil {
		t.Fatalf("UpdateBot gemini-3-pro: %v", err)
	}
	sessAfterSwitch, ok := store.Get("slate")
	if !ok || sessAfterSwitch.LastContextWindowTokens != 0 {
		t.Fatalf("expected LastContextWindowTokens=0 right after model switch, got ok=%v %+v", ok, sessAfterSwitch)
	}

	// Status must resolve the new model via catalog -> 400K default cap (not 200K fallback).
	statuses, err := h.Status("slate")
	if err != nil || len(statuses) != 1 || statuses[0].Session == nil {
		t.Fatalf("Status(slate) failed: err=%v statuses=%+v", err, statuses)
	}
	if got := statuses[0].Session.ContextWindowTokens; got != config.DefaultSessionContextWindowTokens {
		t.Fatalf("Status ContextWindowTokens after switch to %s with LastContextWindowTokens=0 = %d, want %d", geminiModel, got, config.DefaultSessionContextWindowTokens)
	}

	// Compaction gate must also resolve the new bot.Model (400K) rather than the stale executed sess.Model (200K).
	gate := h.EvaluateCompactionGate("slate", "agy", sessAfterSwitch, config.SessionContextConfig{})
	if gate.ContextWindowTokens != config.DefaultSessionContextWindowTokens {
		t.Fatalf("EvaluateCompactionGate ContextWindowTokens after switch to %s = %d, want %d", geminiModel, gate.ContextWindowTokens, config.DefaultSessionContextWindowTokens)
	}

	// Resume safety check with default 200K cap (150K @ 75%): 140K stays safe, 160K exceeds,
	// while an explicit 400K cap (300K @ 75%) keeps 160K safe.
	if exceedsResumeContextSafetyForModel(nil, geminiModel, 140000, 0) {
		t.Fatalf("exceedsResumeContextSafetyForModel(%s, 140000, 0) = true, want false (200K*75%%=150K)", geminiModel)
	}
	if !exceedsResumeContextSafetyForModel(nil, geminiModel, 160000, 0) {
		t.Fatalf("exceedsResumeContextSafetyForModel(%s, 160000, 0) = false, want true (200K*75%%=150K)", geminiModel)
	}
	if exceedsResumeContextSafetyForModel(&config.SessionContextConfig{ContextWindowTokens: 400000}, geminiModel, 160000, 0) {
		t.Fatalf("exceedsResumeContextSafetyForModel(400K, %s, 160000, 0) = true, want false (400K*75%%=300K)", geminiModel)
	}

	// Switching to a 200K model with LastContextWindowTokens=0 still displays 200K.
	sonnetModel := "claude-sonnet-4-6"
	if _, err := h.UpdateBot("slate", BotUpdate{Model: &sonnetModel}); err != nil {
		t.Fatalf("UpdateBot claude-sonnet-4-6: %v", err)
	}
	statuses, err = h.Status("slate")
	if err != nil || len(statuses) != 1 || statuses[0].Session == nil {
		t.Fatalf("Status(slate) after 200K switch failed: err=%v statuses=%+v", err, statuses)
	}
	if got := statuses[0].Session.ContextWindowTokens; got != 200000 {
		t.Fatalf("Status ContextWindowTokens after switch to %s = %d, want 200000", sonnetModel, got)
	}
}

func TestModelSwitchCrossFamilyAndCrossProviderAlwaysForceFresh(t *testing.T) {
	t.Parallel()
	sc := &config.SessionContextConfig{
		ContextWindowTokens: 200000,
		MinRotateTokens:     40000,
	}
	cases := []struct {
		name            string
		harness         string
		prevProv        string
		prevModel       string
		nextModel       string
		ctxTokens       int
		wantChanged     bool
		wantProvChanged bool
		wantFamChanged  bool
		wantForceFresh  bool
	}{
		{
			name:        "same_family_same_provider_small_ctx_reuses_runtime",
			harness:     "opencode",
			prevProv:    "anthropic",
			prevModel:   "anthropic/claude-sonnet-4-5",
			nextModel:   "anthropic/claude-opus-4-6",
			ctxTokens:   5000,
			wantChanged: true,
		},
		{
			name:           "same_family_same_provider_large_ctx_forces_fresh",
			harness:        "opencode",
			prevProv:       "anthropic",
			prevModel:      "anthropic/claude-sonnet-4-5",
			nextModel:      "anthropic/claude-opus-4-6",
			ctxTokens:      55000,
			wantChanged:    true,
			wantForceFresh: true,
		},
		{
			name:           "cross_family_same_relay_claude_to_gpt_small_ctx",
			harness:        "opencode",
			prevProv:       "openrouter",
			prevModel:      "openrouter/claude-sonnet-4-6",
			nextModel:      "openrouter/gpt-5.4",
			ctxTokens:      2000,
			wantChanged:    true,
			wantFamChanged: true,
			wantForceFresh: true,
		},
		{
			name:           "cross_family_same_relay_claude_to_gemini_small_ctx",
			harness:        "agy",
			prevProv:       "relay.internal",
			prevModel:      "relay.internal/claude-sonnet-4-6",
			nextModel:      "relay.internal/gemini-2.5-pro",
			ctxTokens:      1500,
			wantChanged:    true,
			wantFamChanged: true,
			wantForceFresh: true,
		},
		{
			name:           "cross_family_same_relay_gemini_to_deepseek_small_ctx",
			harness:        "opencode",
			prevProv:       "magpie",
			prevModel:      "magpie/gemini-2.5-pro",
			nextModel:      "magpie/deepseek-r1",
			ctxTokens:      1000,
			wantChanged:    true,
			wantFamChanged: true,
			wantForceFresh: true,
		},
		{
			name:           "cross_family_same_relay_codex_to_claude_small_ctx",
			harness:        "opencode",
			prevProv:       "openrouter",
			prevModel:      "openrouter/o3-mini",
			nextModel:      "openrouter/claude-haiku-4-5",
			ctxTokens:      3000,
			wantChanged:    true,
			wantFamChanged: true,
			wantForceFresh: true,
		},
		{
			name:            "cross_provider_same_family_small_ctx_forces_fresh",
			harness:         "pi",
			prevProv:        "anthropic",
			prevModel:       "claude-sonnet-4-5",
			nextModel:       "openrouter/claude-sonnet-4-5",
			ctxTokens:       2000,
			wantChanged:     true,
			wantProvChanged: true,
			wantForceFresh:  true,
		},
		{
			name:            "cross_provider_cross_family_large_ctx_forces_fresh",
			harness:         "opencode",
			prevProv:        "anthropic",
			prevModel:       "anthropic/claude-sonnet-4-5",
			nextModel:       "openai/gpt-5.4",
			ctxTokens:       90000,
			wantChanged:     true,
			wantProvChanged: true,
			wantFamChanged:  true,
			wantForceFresh:  true,
		},
		{
			name:        "bare_fable_alias_same_claude_family_small_ctx",
			harness:     "claude",
			prevProv:    "anthropic",
			prevModel:   "fable",
			nextModel:   "claude-sonnet-4-6",
			ctxTokens:   5000,
			wantChanged: true,
		},
		{
			name:           "bare_mythos_alias_cross_family_to_gpt_forces_fresh",
			harness:        "opencode",
			prevProv:       "openrouter",
			prevModel:      "openrouter/mythos",
			nextModel:      "openrouter/gpt-5.4",
			ctxTokens:      2000,
			wantChanged:    true,
			wantFamChanged: true,
			wantForceFresh: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prev, ok := resolveLastExecutedTarget(tc.harness, tc.harness, tc.prevProv, tc.prevModel, state.HarnessBinding{}, false)
			if !ok {
				t.Fatalf("failed to resolve prev target for %s/%s", tc.prevProv, tc.prevModel)
			}
			dec := evaluateModelSwitch(tc.harness, prev, true, tc.nextModel, tc.ctxTokens, sc)
			if dec.ModelChanged != tc.wantChanged ||
				dec.ProviderChanged != tc.wantProvChanged ||
				dec.FamilyChanged != tc.wantFamChanged ||
				dec.ForceFreshRuntime != tc.wantForceFresh {
				t.Fatalf("evaluateModelSwitch(%s -> %s, ctx=%d) = %+v, want changed=%v prov=%v fam=%v fresh=%v",
					tc.prevModel, tc.nextModel, tc.ctxTokens, dec,
					tc.wantChanged, tc.wantProvChanged, tc.wantFamChanged, tc.wantForceFresh)
			}
		})
	}
}
