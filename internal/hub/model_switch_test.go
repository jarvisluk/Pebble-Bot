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

func (c *compactableTaskTestHarness) SupportsCompact() bool { return c.supportsCompact }
func TestModelSwitchDeterministicThreeTiersNoCachePollutionAndStopOnError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var mu sync.Mutex
	var calls []handoffCallRecord
	var failOnNext error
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
		prov, ctxTok, sid := zzPick(strings.HasPrefix(opts.Bot.Model, "openai/"), "openai", "anthropic"), zzPick(callIdx == 2, 55000, 8000), opts.SessionID
		tbIf(sid == "", func() { sid = fmt.Sprintf("rt_oc_%d", callIdx+1) })
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Provider: prov, Model: opts.Bot.Model, Text: fmt.Sprintf("reply %d on %s", callIdx+1, opts.Bot.Model), Usage: harness.Usage{InputTokens: ctxTok, CacheReadTokens: 0, CacheWriteTokens: ctxTok, FirstStep: &harness.StepUsage{InputTokens: ctxTok, CacheWriteTokens: ctxTok}, ContextWindowTokens: 200000}}, nil
	}
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "dev")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(ocH)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "hub.db"), Bots: []config.BotConfig{{ID: "dev", Name: "Dev", Workspace: ws, Harness: "opencode", Model: "anthropic/claude-sonnet-4-5"}}}
	h := New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	tbMustf(t, tbDrop1(h.Send(ctx, "dev", "initial goal: build cache controller", SendOptions{Source: "web"})), "Turn 1 failed: %v")
	sess1, ok := store.Get("dev")
	tbFailIf(t, !ok || sess1.Model != "anthropic/claude-sonnet-4-5" || sess1.LastContextWindowTokens != 200000, "unexpected sess1: ok=%v %+v", ok, sess1)
	opusModel := "anthropic/claude-opus-4-6"
	tbMustf(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Model: &opusModel})), "UpdateBot opus: %v")
	sessInvalidated, _ := store.Get("dev")
	tbFailIf(t, sessInvalidated.Model != "anthropic/claude-sonnet-4-5" || sessInvalidated.LastContextWindowTokens != 0 || sessInvalidated.LastCacheTouchAt != "", "UpdateBot must preserve executed model and invalidate window/cacheTouch: %+v", sessInvalidated)
	ensured, err := store.EnsureActiveSession("dev", "opencode", opusModel)
	tbFailIf(t, err != nil || ensured.Model != "anthropic/claude-sonnet-4-5", "EnsureActiveSession must not overwrite executed model: err=%v rec=%+v", err, ensured)
	tbMustf(t, tbDrop1(h.Send(ctx, "dev", "turn 2 small ctx switch", SendOptions{Source: "web"})), "Turn 2 failed: %v")
	if obs, _ := store.ListCacheWindowObservations("", 20); len(obs) != 0 {
		t.Fatalf("model switch must not pollute cachewindow observations, got %d: %+v", len(obs), obs)
	}
	tbMustf(t, tbDrop1(h.Send(ctx, "dev", "turn 3 grow context", SendOptions{Source: "web"})), "Turn 3 failed: %v")
	haikuModel := "anthropic/claude-haiku-4-5"
	tbMustf(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Model: &haikuModel})), "UpdateBot haiku: %v")
	tbMustf(t, tbDrop1(h.Send(ctx, "dev", "turn 4 large ctx switch", SendOptions{Source: "web"})), "Turn 4 failed: %v")
	gptModel := "openai/gpt-5.4"
	tbMustf(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Model: &gptModel})), "UpdateBot gpt-5.4: %v")
	tbMustf(t, tbDrop1(h.Send(ctx, "dev", "turn 5 cross-provider switch", SendOptions{Source: "web"})), "Turn 5 failed: %v")
	badModel := "openai/bad-model"
	tbMustf(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Model: &badModel})), "UpdateBot badModel: %v")
	mu.Lock()
	failOnNext = errors.New("invalid session: model openai/bad-model not found")
	callsBeforeErr := len(calls)
	mu.Unlock()
	tbFailNowIf(t, tbDrop1(h.Send(ctx, "dev", "turn 6 fail without fallback", SendOptions{Source: "web"})) == nil, "expected Turn 6 error on bad model")
	mu.Lock()
	gotCalls := append([]handoffCallRecord(nil), calls...)
	mu.Unlock()
	tbFailIf(t, len(gotCalls) != callsBeforeErr+1, "model switch failure must stop immediately without retry/fallback: calls before=%d after=%d", callsBeforeErr, len(gotCalls))
	tbLazyF(t, store.ArchivedCount("dev") != 0, "model switch error must not archive logical session, archived=%d", func() []any { return []any{store.ArchivedCount("dev")} })
	if sessAfterErr, _ := store.Get("dev"); sessAfterErr.ID != sess1.ID || sessAfterErr.Model != "openai/gpt-5.4" {
		t.Fatalf("failed model switch must preserve logical session and last executed model: %+v", sessAfterErr)
	}
	tbFailIf(t, gotCalls[1].SessionID != "rt_oc_1", "Tier 1 small-ctx same-provider switch must keep rt_oc_1, got %q", gotCalls[1].SessionID)
	tbFailIf(t, gotCalls[3].SessionID != "" || !strings.Contains(gotCalls[3].Prompt, "Model switch handoff"), "Tier 2 large-ctx switch must start fresh runtime with Model switch handoff, got sid=%q prompt:\n%s", gotCalls[3].SessionID, gotCalls[3].Prompt)
	tbFailIf(t, gotCalls[4].SessionID != "" || !strings.Contains(gotCalls[4].Prompt, "Model switch handoff"), "Tier 3 cross-provider switch must start fresh runtime with Model switch handoff, got sid=%q prompt:\n%s", gotCalls[4].SessionID, gotCalls[4].Prompt)
}
func TestClaudeShortAliasRecognizedAsSameModel(t *testing.T) {
	t.Parallel()
	prev, ok := resolveLastExecutedTarget("claude", "claude", "anthropic", "claude-sonnet-4-5-20250929", state.HarnessBinding{}, false)
	tbFailNowIf(t, !ok, "expected resolved prev target")
	decSame := evaluateModelSwitch("claude", prev, true, "sonnet", 80000, nil)
	tbFailIf(t, decSame.ModelChanged || decSame.ForceFreshRuntime, "claude short alias 'sonnet' must match resolved claude-sonnet-4-5-20250929: %+v", decSame)
	if decDiff := evaluateModelSwitch("claude", prev, true, "opus", 80000, nil); !decDiff.ModelChanged || !decDiff.ForceFreshRuntime || decDiff.ProviderChanged {
		t.Fatalf("claude switch sonnet->opus with 80k ctx must force fresh same-provider runtime: %+v", decDiff)
	}
}
func TestHandoffAnchorPriorityIntactSelectionAndOmittedPointers(t *testing.T) {
	t.Parallel()
	anchor, msgs := state.ChatMessage{ID: "msg_goal_01", Role: "user", Text: "PRIMARY_GOAL: migrate database safely without downtime", CreatedAt: "2026-12-12T10:00:00Z"}, make([]state.ChatMessage, 0, 10)
	for i := 1; i <= 8; i++ {
		msgs = append(msgs, state.ChatMessage{ID: fmt.Sprintf("msg_mid_%02d", i), Role: "user", Text: fmt.Sprintf("middle turn %d %s", i, strings.Repeat("x", 180)), CreatedAt: fmt.Sprintf("2026-12-12T10:%02d:00Z", i)})
	}
	msgs = append(msgs, state.ChatMessage{ID: "msg_latest_u", Role: "user", Text: "LATEST_USER_REQUEST: check rollback script", CreatedAt: "2026-12-12T10:20:00Z"}, state.ChatMessage{ID: "msg_latest_a", Role: "agent_reply", Text: "LATEST_ASSISTANT_REPLY: rollback script verified", CreatedAt: "2026-12-12T10:21:00Z"})
	block, kept := selectAndFormatHandoffWindow(handoffWindowOpts{Header: "[Recent conversation window]", SessionID: "ses_anchor_1", AnchorFirst: &anchor, Messages: msgs, TotalBefore: 14, MaxChars: 900})
	tbFailIf(t, kept < 3, "expected at least 3 anchored intact messages, got %d:\n%s", kept, block)
	for _, want := range []string{"[Recent conversation window]", "PRIMARY_GOAL: migrate database safely", "LATEST_USER_REQUEST: check rollback script", "LATEST_ASSISTANT_REPLY: rollback script verified", "[Earlier context omitted:", "msg_mid_", `recall_session(sessionId="ses_anchor_1")`} {
		tbFailIf(t, !strings.Contains(block, want), "handoff block missing %q:\n%s", want, block)
	}
}
func TestSlashCommandDeferInlineAndCrossHarnessReturnSafety(t *testing.T) {
	t.Parallel()
	ctx, codexH, claudeH := context.Background(), &handoffFakeHarness{kind: "codex"}, &handoffFakeHarness{kind: "claude"}
	codexH.onRun = func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
		ctxTok, sid := zzPick(callIdx == 2, 175000, 5000), opts.SessionID
		tbIf(sid == "", func() { sid = fmt.Sprintf("rt_codex_%d", callIdx+1) })
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Model: "gpt-5.4", Text: fmt.Sprintf("codex reply %d", callIdx+1), Usage: harness.Usage{InputTokens: ctxTok, ContextWindowTokens: 200000}}, nil
	}
	claudeH.onRun = func(_ context.Context, callIdx int, opts harness.RunOptions) (*harness.TurnResult, error) {
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_claude_1", Model: "sonnet", Text: fmt.Sprintf("claude reply %d", callIdx+1), Usage: harness.Usage{InputTokens: 4000, ContextWindowTokens: 200000}}, nil
	}
	h, _ := newCrossHarnessTestHub(t, codexH, claudeH)
	tbMustf(t, tbDrop1(h.Send(ctx, "dev", "turn 1 codex", SendOptions{Source: "web"})), "Turn 1: %v")
	claudeName := "claude"
	tbMustf(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Harness: &claudeName})), "switch to claude: %v")
	tbMustf(t, tbDrop1(h.Send(ctx, "dev", "turn 2 claude delta work", SendOptions{Source: "web"})), "Turn 2: %v")
	codexName := "codex"
	tbMustf(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Harness: &codexName})), "switch back to codex: %v")
	tbMustf(t, tbDrop1(h.Send(ctx, "dev", "/status", SendOptions{Source: "web"})), "slash /status: %v")
	tbMustf(t, tbDrop1(h.Send(ctx, "dev", "turn 3 codex continue", SendOptions{Source: "web"})), "Turn 3: %v")
	tbMustf(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Harness: &claudeName})), "switch to claude 2: %v")
	tbMustf(t, tbDrop1(h.Send(ctx, "dev", "turn 4 claude work", SendOptions{Source: "web"})), "Turn 4: %v")
	tbMustf(t, tbDrop1(h.UpdateBot("dev", BotUpdate{Harness: &codexName})), "switch back to codex 2: %v")
	tbMustf(t, tbDrop1(h.Send(ctx, "dev", "turn 5 codex after heavy ctx", SendOptions{Source: "web"})), "Turn 5: %v")
	codexCalls := codexH.snapshotCalls()
	tbFailIf(t, len(codexCalls) != 4, "expected 4 codex calls (t1, /status, t3, t5), got %d", len(codexCalls))
	tbFailIf(t, codexCalls[1].Prompt != "/status", "expected raw /status command, got %q", codexCalls[1].Prompt)
	tbLazyF(t, !strings.Contains(codexCalls[2].Prompt, "[Delta conversation since your last turn]") || !strings.Contains(codexCalls[2].Prompt, "turn 2 claude delta work"), "slash command swallowed cross-harness delta! Turn 3 prompt:\n%s", func() []any { return []any{codexCalls[2].Prompt} })
	tbFailIf(t, codexCalls[3].SessionID != "" || !strings.Contains(codexCalls[3].Prompt, "Cross-harness handoff"), "returning to overloaded harness (175k/200k) must reset runtime to handoffSeed, got sid=%q prompt:\n%s", codexCalls[3].SessionID, codexCalls[3].Prompt)
}
func TestBotChangedFilesNoteAndWorkerProjectMemoryGuardrailAndSwitch(t *testing.T) {
	t.Parallel()
	ctx, tmp := context.Background(), t.TempDir()
	var mu sync.Mutex
	var runCalls []harness.RunOptions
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
			ctxTok, sid := zzPick(idx > 0, 20000, 160000), opts.SessionID
			tbIf(sid == "", func() { sid = fmt.Sprintf("rt_wrk_%d", idx+1) })
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Provider: "anthropic", Model: opts.Bot.Model, Text: fmt.Sprintf("worker turn %d", idx+1), Usage: harness.Usage{InputTokens: ctxTok, ContextWindowTokens: 200000}}, nil
		},
	}
	capH := &compactableTaskTestHarness{taskTestHarness: baseH, supportsCompact: true}
	h, _ := newTaskTestHub(t, capH, func(cfg *config.HubConfig) {
		cfg.Node, cfg.Bots[0].Model, cfg.Bots[0].AllowedProjects = &config.NodeConfig{ID: "hub-w", Name: "Hub W"}, "anthropic/claude-sonnet-4-5", []string{"alpha"}
	})
	botID, alphaRepo := h.cfg.Bots[0].ID, filepath.Join(tmp, "alpha-repo")
	initHubTestRepo(t, alphaRepo, "main.go", "package alpha\n")
	tbMust(t, os.WriteFile(filepath.Join(alphaRepo, "changed.go"), []byte("package alpha\n"), 0o644))
	betaRepo := filepath.Join(tmp, "beta-repo")
	initHubTestRepo(t, betaRepo, "main.go", "package beta\n")
	tbMust(t, os.WriteFile(filepath.Join(betaRepo, "secret.go"), []byte("package beta\n"), 0o644))
	tbMustf(t, tbDrop1(h.AddProject(ctx, ProjectCreateRequest{ID: "alpha", Name: "Alpha", DefaultBranch: "main", InitialMount: &ProjectInitialMount{NodeID: "local", Path: alphaRepo}})), "AddProject alpha: %v")
	tbMustf(t, tbDrop1(h.AddProject(ctx, ProjectCreateRequest{ID: "beta", Name: "Beta", DefaultBranch: "main", InitialMount: &ProjectInitialMount{NodeID: "local", Path: betaRepo}})), "AddProject beta: %v")
	botCfg, _ := h.GetBot(botID)
	changedNote := h.botChangedFilesNote(ctx, botCfg, time.Time{}, false)
	tbFailIf(t, !strings.Contains(changedNote, "[project:alpha]") || !strings.Contains(changedNote, "changed.go"), "botChangedFilesNote missing alpha dirty file:\n%s", changedNote)
	tbFailIf(t, strings.Contains(changedNote, "[project:beta]") || strings.Contains(changedNote, "secret.go"), "botChangedFilesNote leaked disallowed project beta:\n%s", changedNote)
	tbMustf(t, tbDrop1(h.MemorySave(ctx, botID, MemorySaveRequest{SaveReq: memory.SaveReq{Scope: memory.ScopeProject, ProjectID: "alpha", Title: "Alpha build note", Text: "Run make build-alpha for alpha service."}})), "MemorySave alpha: %v")
	if _, err := h.MemorySave(ctx, botID, MemorySaveRequest{SaveReq: memory.SaveReq{Scope: memory.ScopeProject, ProjectID: "beta", Title: "Beta forbidden", Text: "Should be rejected"}}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden saving to disallowed project beta, got %v", err)
	}
	tk := tbVal(h.SpawnTask(ctx, TaskSpawnRequest{BotID: botID, Kind: state.TaskKindWorker, ProjectID: "alpha", Prompt: "investigate alpha build", Delivery: state.TaskDeliverySilent}))(t, "SpawnTask: %v")
	tbFailIf(t, tk.ProjectID != "alpha", "expected persisted task.ProjectID=alpha, got %q", tk.ProjectID)
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, ok, _ := h.store.GetBotTask(tk.ID)
		return ok && cur.Status == state.TaskStatusCompleted
	}, "worker turn 1 completed")
	tbMustf(t, tbDrop1(h.SendToTask(ctx, tk.ID, "follow-up check")), "SendToTask follow-up: %v")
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
	tbLazyF(t, !strings.Contains(gotRuns[0].Prompt, "## Project Memory (alpha)") || !strings.Contains(gotRuns[0].Prompt, "Alpha build note"), "worker Turn 1 missing project memory snapshot:\n%s", func() []any { return []any{gotRuns[0].Prompt} })
	tbFailIf(t, gotRuns[0].ExtraEnv["PEBBLE_PROJECT_ID"] != "alpha" || gotRuns[0].MCPEnv["PEBBLE_PROJECT_ID"] != "alpha", "worker Turn 1 missing PEBBLE_PROJECT_ID in env/mcpEnv: extra=%v mcp=%v", gotRuns[0].ExtraEnv, gotRuns[0].MCPEnv)
	tbFailIf(t, gotRuns[1].Prompt != "/compact", "expected worker 75%% context guardrail to run /compact before follow-up, got %q", gotRuns[1].Prompt)
	tbFailIf(t, gotRuns[2].ExtraEnv["PEBBLE_PROJECT_ID"] != "alpha" || gotRuns[2].MCPEnv["PEBBLE_PROJECT_ID"] != "alpha", "worker follow-up lost PEBBLE_PROJECT_ID: extra=%v mcp=%v", gotRuns[2].ExtraEnv, gotRuns[2].MCPEnv)
	nextModel := "openai/gpt-5.4"
	updatedTk := tbVal(h.UpdateTask(ctx, tk.ID, TaskUpdate{Model: &nextModel}))(t, "UpdateTask cross-provider model: %v")
	tbFailIf(t, updatedTk.RuntimeSessionID != "" || updatedTk.LastContextWindowTokens != 0, "cross-provider UpdateTask must clear worker runtime session and window, got %+v", updatedTk)
}
