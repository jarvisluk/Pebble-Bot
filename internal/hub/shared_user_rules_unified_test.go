package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/memory"
	"bot-hub/internal/state"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type unifiedRulesCaptureHarness struct {
	kind  string
	mu    sync.Mutex
	calls []harness.RunOptions
}

func (c *unifiedRulesCaptureHarness) Kind() string  { return c.kind }
func (c *unifiedRulesCaptureHarness) Label() string { return c.kind }
func (c *unifiedRulesCaptureHarness) Models(context.Context) ([]string, error) {
	return []string{"test-model"}, nil
}
func (c *unifiedRulesCaptureHarness) Close() {}
func (c *unifiedRulesCaptureHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	c.mu.Lock()
	c.calls = append(c.calls, opts)
	n := len(c.calls)
	c.mu.Unlock()
	sid := opts.SessionID
	if sid == "" {
		sid = "sess-" + c.kind + "-" + string(rune('a'+n%26))
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Text: "ok"}, nil
}
func (c *unifiedRulesCaptureHarness) lastCall(t *testing.T) harness.RunOptions {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.calls) == 0 {
		t.Fatalf("harness %s received no calls", c.kind)
	}
	return c.calls[len(c.calls)-1]
}
func (c *unifiedRulesCaptureHarness) reset() {
	c.mu.Lock()
	c.calls = nil
	c.mu.Unlock()
}

func TestSharedUserRulesFullAndUniqueAcrossAllHarnessesAndScenarios(t *testing.T) {
	t.Parallel()
	const headSentinel = "GLOBAL_RULE_HEAD_SENTINEL_20261229"
	const tailSentinel = "GLOBAL_RULE_TAIL_SENTINEL_PAST_4500_RUNES"
	longUserMD := "# Global User Rules\n" + headSentinel + "\n" + strings.Repeat("Rule line for completeness check.\n", 140) + tailSentinel + "\n"
	if st := EvaluateSharedUserMD(longUserMD); !st.OverLimit || st.Chars <= config.SharedUserMDSoftLimitRunes {
		t.Fatalf("expected test fixture > %d runes, got %+v", config.SharedUserMDSoftLimitRunes, st)
	}

	harnessKinds := []string{
		"opencode", "agy", "claude", "codex", "pi", "dsh",
		"codebuddy", "qoder", "grok", "trae", "copilot", "kimi", "qwen", "minimax",
		"custom-acp",
	}

	tmp := t.TempDir()
	sharedDir := filepath.Join(tmp, "workspaces", "_shared")
	tbMust(t, os.MkdirAll(filepath.Join(sharedDir, "memory", "items"), 0o755))
	extRepo := filepath.Join(tmp, "ext-repo")
	initHubTestRepo(t, extRepo, "AGENTS.md", "# External Project\nFollow repo conventions.\n")

	reg := harness.NewRegistry()
	captures := make(map[string]*unifiedRulesCaptureHarness, len(harnessKinds))
	bots := make([]config.BotConfig, 0, len(harnessKinds)+1)
	for _, kind := range harnessKinds {
		ch := &unifiedRulesCaptureHarness{kind: kind}
		captures[kind] = ch
		reg.Register(ch)
		ws := filepath.Join(tmp, "workspaces", "bot-"+kind)
		tbMust(t, os.MkdirAll(ws, 0o755))
		bots = append(bots, config.BotConfig{
			ID:        "bot-" + kind,
			Name:      "Bot " + kind,
			Workspace: ws,
			Harness:   kind,
			Model:     "test-model",
		})
	}
	// Also test a PrivateSessions bot to verify global rules still apply in sub-tasks.
	privWS := filepath.Join(tmp, "workspaces", "bot-private")
	tbMust(t, os.MkdirAll(privWS, 0o755))
	bots = append(bots, config.BotConfig{
		ID:              "bot-private",
		Name:            "Private Bot",
		Workspace:       privWS,
		Harness:         "claude",
		Model:           "test-model",
		PrivateSessions: true,
	})

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   sharedDir,
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", Port: 3789},
		Bots:        bots,
	}
	for i := range cfg.Bots {
		tbMust(t, config.EnsureWorkspace(&cfg.Bots[i], cfg, ""))
	}
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	tbMust(t, err)
	defer store.Close()

	h := New(cfg, store, nil, reg)
	defer h.Close()

	// Seed a global memory item so memory snapshot is non-empty and verify USER.md is not duplicated inside it.
	_, err = h.MemorySave(context.Background(), "", MemorySaveRequest{
		SaveReq: memory.SaveReq{Scope: memory.ScopeGlobal, Kind: memory.KindFact, Title: "Cluster Host", Text: "Predator runs Ubuntu 24.04."},
	})
	tbMust(t, err)
	tbMust(t, h.SetSharedUserMD(longUserMD))

	countOccurrences := func(kind, ws string, inBotWS bool, opts harness.RunOptions) int {
		n := strings.Count(opts.Prompt, tailSentinel) + strings.Count(opts.SystemPromptAppend, tailSentinel)
		if inBotWS && kind == "agy" {
			if raw, rerr := os.ReadFile(filepath.Join(ws, ".agents", "rules", "user-prefs.md")); rerr == nil {
				n += strings.Count(string(raw), tailSentinel)
			}
		}
		if inBotWS && kind == "opencode" && config.OpenCodeWorkspaceIncludesUserMD(ws) {
			if raw, rerr := os.ReadFile(filepath.Join(ws, "_shared", config.SharedUserMDFilename)); rerr == nil {
				n += strings.Count(string(raw), tailSentinel)
			}
		}
		return n
	}

	ctx := context.Background()
	for _, kind := range harnessKinds {
		botID := "bot-" + kind
		botCfg, _ := h.GetBot(botID)
		capH := captures[kind]

		// 1. Main chat Turn 1: full, unique, not truncated, and not duplicated inside memory snapshot.
		capH.reset()
		_, err := h.Send(ctx, botID, "main hello", SendOptions{})
		tbFailIf(t, err != nil, "main Send harness=%s: %v", kind, err)
		mainOpts := capH.lastCall(t)
		tbFailIf(t, strings.Contains(mainOpts.Prompt, tailSentinel), "main chat harness=%s leaked USER.md into Prompt (should not be in memory snapshot)", kind)
		if kind == "opencode" {
			tbFailIf(t, mainOpts.SystemPromptAppend != "", "opencode main chat must keep empty SystemPromptAppend to preserve pooling, got %q", mainOpts.SystemPromptAppend)
			tbFailIf(t, !config.OpenCodeWorkspaceIncludesUserMD(botCfg.Workspace), "opencode main chat workspace opencode.json missing _shared/USER.md")
		}
		if got := countOccurrences(kind, botCfg.Workspace, true, mainOpts); got != 1 {
			t.Fatalf("main chat harness=%s: expected tailSentinel exactly once, got %d (sysLen=%d)", kind, got, len(mainOpts.SystemPromptAppend))
		}

		// 2. Local sub-task in bot workspace (inBotWorkspace == true): full and unique.
		capH.reset()
		tLocal, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: botID, Kind: state.TaskKindWorker, Prompt: "local worker check", Delivery: state.TaskDeliverySilent})
		tbFailIf(t, err != nil, "local worker SpawnTask harness=%s: %v", kind, err)
		doneLocal, err := h.WaitTask(ctx, tLocal.ID)
		tbFailIf(t, err != nil || doneLocal.Status != state.TaskStatusCompleted, "local worker harness=%s failed: %+v err=%v", kind, doneLocal, err)
		localOpts := capH.lastCall(t)
		if got := countOccurrences(kind, botCfg.Workspace, true, localOpts); got != 1 {
			t.Fatalf("local in-workspace worker harness=%s: expected tailSentinel exactly once, got %d", kind, got)
		}

		// 3. Local routine task (TaskKindRoutine): full and unique.
		capH.reset()
		tRoutine, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: botID, Kind: state.TaskKindRoutine, Prompt: "routine patrol", Delivery: state.TaskDeliverySilent})
		tbFailIf(t, err != nil, "routine SpawnTask harness=%s: %v", kind, err)
		doneRoutine, err := h.WaitTask(ctx, tRoutine.ID)
		tbFailIf(t, err != nil || doneRoutine.Status != state.TaskStatusCompleted, "routine harness=%s failed: %+v err=%v", kind, doneRoutine, err)
		routineOpts := capH.lastCall(t)
		if got := countOccurrences(kind, botCfg.Workspace, true, routineOpts); got != 1 {
			t.Fatalf("routine task harness=%s: expected tailSentinel exactly once, got %d", kind, got)
		}

		// 4. Local isolated worktree sub-task (inBotWorkspace == false): full and unique via SystemPromptAppend for ALL harnesses.
		capH.reset()
		tExt, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: botID, Kind: state.TaskKindWorker, Prompt: "external repo work", Workdir: extRepo, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
		tbFailIf(t, err != nil, "external worker SpawnTask harness=%s: %v", kind, err)
		doneExt, err := h.WaitTask(ctx, tExt.ID)
		tbFailIf(t, err != nil || doneExt.Status != state.TaskStatusCompleted, "external worker harness=%s failed: %+v err=%v", kind, doneExt, err)
		extOpts := capH.lastCall(t)
		if got := countOccurrences(kind, extOpts.Bot.Workspace, false, extOpts); got != 1 {
			t.Fatalf("external worktree worker harness=%s: expected tailSentinel exactly once in SystemPromptAppend, got %d", kind, got)
		}
		tbFailIf(t, !strings.Contains(extOpts.SystemPromptAppend, headSentinel) || !strings.Contains(extOpts.SystemPromptAppend, tailSentinel), "external worktree harness=%s truncated USER.md", kind)

		// 5. RunIsolated (non-textOnly): full and unique.
		capH.reset()
		_, err = h.RunIsolated(ctx, botID, "isolated check", IsolatedOptions{Source: "routine:isolated"})
		tbFailIf(t, err != nil, "RunIsolated harness=%s: %v", kind, err)
		isoOpts := capH.lastCall(t)
		if got := countOccurrences(kind, botCfg.Workspace, true, isoOpts); got != 1 {
			t.Fatalf("RunIsolated harness=%s: expected tailSentinel exactly once, got %d", kind, got)
		}
	}

	// 6. PrivateSessions bot in external worktree still gets full global rules.
	claudeCap := captures["claude"]
	claudeCap.reset()
	tPriv, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "bot-private", Kind: state.TaskKindWorker, Prompt: "private repo check", Workdir: extRepo, Delivery: state.TaskDeliverySilent, AllowNonWake: true})
	tbMust(t, err)
	donePriv, err := h.WaitTask(ctx, tPriv.ID)
	tbFailIf(t, err != nil || donePriv.Status != state.TaskStatusCompleted, "private worker failed: %+v err=%v", donePriv, err)
	privOpts := claudeCap.lastCall(t)
	tbFailIf(t, strings.Count(privOpts.SystemPromptAppend, tailSentinel) != 1 || strings.Contains(privOpts.Prompt, tailSentinel), "private bot worktree task expected full USER.md once in SystemPromptAppend")

	// 7. Clearing USER.md cleans up opencode.json and .agents/rules/user-prefs.md.
	tbMust(t, h.SetSharedUserMD(""))
	ocBot, _ := h.GetBot("bot-opencode")
	tbFailIf(t, config.OpenCodeWorkspaceIncludesUserMD(ocBot.Workspace), "expected _shared/USER.md removed from opencode.json after clearing")
	agyBot, _ := h.GetBot("bot-agy")
	if _, statErr := os.Stat(filepath.Join(agyBot.Workspace, ".agents", "rules", "user-prefs.md")); !os.IsNotExist(statErr) {
		t.Fatalf("expected agy user-prefs.md removed after clearing, got err=%v", statErr)
	}
}

func TestSharedUserMDOverLimitCardSummaryWarning(t *testing.T) {
	t.Parallel()
	capH := &unifiedRulesCaptureHarness{kind: "claude"}
	h, _ := newTaskTestHub(t, capH, func(cfg *config.HubConfig) {
		cfg.Bots[0].Harness = "claude"
	})
	longRules := "# Global Rules\n" + strings.Repeat("Keep replies concise and factual.\n", 140)
	msg, err := h.CreateChatCard("ops", ChatCardCreateRequest{
		Title:         "Update global rules",
		Settings:      []state.ChatCardSetting{{Key: "general.sharedUserMd", Value: longRules}},
		WakeOnResolve: boolPtr(false),
	})
	tbMust(t, err)
	resolved, err := h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{ActionID: "apply"})
	tbMust(t, err)
	tbFailIf(t, resolved.Message.Card == nil || !strings.Contains(resolved.Message.Card.ResultSummary, "Warning: _shared/USER.md"), "expected over-limit warning in card result summary, got %+v", resolved.Message.Card)
	tbFailIf(t, strings.TrimSpace(h.SharedUserMD()) != strings.TrimSpace(longRules), "over-limit USER.md must be saved intact without truncation")
	st := h.SharedUserMDStats()
	tbFailIf(t, !st.OverLimit || st.RecommendedMax != config.SharedUserMDSoftLimitRunes || st.Chars <= config.SharedUserMDSoftLimitRunes, "unexpected SharedUserMDStats: %+v", st)
}
