package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/project"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Fix #1: buildMainTurnSystemPromptAppend must return byte-identical output on normal, slash,
// autoCompact, and pebbleCompact turns so warm compacts and slash commands never bust KV cache.
func TestFix1_BuildMainTurnSystemPromptAppendStableAcrossTurnTypes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	platPath := filepath.Join(tmp, "PEBBLE.md")
	tbMust(t, os.WriteFile(platPath, []byte("# Pebble Platform Guide\nFollow rules.\n"), 0o644))

	h := &Hub{}
	for _, harnessKind := range []string{"claude", "agy", "codex", "dsh", "opencode"} {
		bot := config.BotConfig{ID: "b1", Harness: harnessKind}
		normal := h.buildMainTurnSystemPromptAppend(bot, platPath, false, false, false)
		slash := h.buildMainTurnSystemPromptAppend(bot, platPath, true, false, false)
		autoC := h.buildMainTurnSystemPromptAppend(bot, platPath, false, true, false)
		pebbleC := h.buildMainTurnSystemPromptAppend(bot, platPath, false, false, true)
		tbFailIf(t, normal != slash || normal != autoC || normal != pebbleC,
			"harness=%s SystemPromptAppend diverged: normal=%q slash=%q autoCompact=%q pebbleCompact=%q",
			harnessKind, normal, slash, autoC, pebbleC)
		if harnessKind == "opencode" {
			tbFailIf(t, normal != "", "opencode must keep empty SystemPromptAppend to preserve server pooling")
		} else {
			tbFailIf(t, !strings.Contains(normal, pebbleCompactionSystemDoctrine), "harness=%s missing compaction doctrine", harnessKind)
		}
	}
}

func TestBuildMainTurnSystemPromptAppend_AgyEmptyWorkspaceFallback(t *testing.T) {
	t.Parallel()

	t.Run("non_empty_user_md_empty_workspace_appends_and_is_stable", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		sharedDir := filepath.Join(tmp, "_shared")
		tbMust(t, os.MkdirAll(sharedDir, 0o755))
		userMD := "Always use concise answers.\n"
		tbMust(t, os.WriteFile(filepath.Join(sharedDir, config.SharedUserMDFilename), []byte(userMD), 0o644))
		platPath := filepath.Join(tmp, "PEBBLE.md")
		tbMust(t, os.WriteFile(platPath, []byte("# Pebble Platform Guide\n"), 0o644))

		h := &Hub{cfg: &config.HubConfig{SharedDir: sharedDir}}
		bot := config.BotConfig{ID: "agy-no-ws", Harness: "agy", Workspace: ""}
		want := pebbleCompactionSystemDoctrine + "\n\n" + formatSharedUserRulesBlock(userMD)

		normal := h.buildMainTurnSystemPromptAppend(bot, platPath, false, false, false)
		slash := h.buildMainTurnSystemPromptAppend(bot, platPath, true, false, false)
		autoC := h.buildMainTurnSystemPromptAppend(bot, platPath, false, true, false)
		pebbleC := h.buildMainTurnSystemPromptAppend(bot, platPath, false, false, true)
		tbFailIf(t, normal != want, "expected %q, got %q", want, normal)
		tbFailIf(t, normal != slash || normal != autoC || normal != pebbleC,
			"agy SystemPromptAppend diverged across turn types: normal=%q slash=%q autoCompact=%q pebbleCompact=%q",
			normal, slash, autoC, pebbleC)
	})

	t.Run("non_empty_user_md_with_workspace_returns_doctrine_only_without_writes", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		sharedDir := filepath.Join(tmp, "_shared")
		tbMust(t, os.MkdirAll(sharedDir, 0o755))
		tbMust(t, os.WriteFile(filepath.Join(sharedDir, config.SharedUserMDFilename), []byte("Prefer Go.\n"), 0o644))
		ws := filepath.Join(tmp, "bot-ws")
		tbMust(t, os.MkdirAll(ws, 0o755))
		platPath := filepath.Join(tmp, "PEBBLE.md")
		tbMust(t, os.WriteFile(platPath, []byte("# Pebble Platform Guide\n"), 0o644))

		h := &Hub{cfg: &config.HubConfig{SharedDir: sharedDir}}
		bot := config.BotConfig{ID: "agy-ws", Harness: "agy", Workspace: ws}

		got := h.buildMainTurnSystemPromptAppend(bot, platPath, false, false, false)
		tbFailIf(t, got != pebbleCompactionSystemDoctrine, "expected doctrine only (%q), got %q", pebbleCompactionSystemDoctrine, got)

		entries, err := os.ReadDir(ws)
		tbMust(t, err)
		tbFailIf(t, len(entries) != 0, "buildMainTurnSystemPromptAppend must not write inside workspace, found %d entries", len(entries))
	})

	t.Run("empty_user_md_empty_workspace_returns_doctrine_only", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		sharedDir := filepath.Join(tmp, "_shared")
		tbMust(t, os.MkdirAll(sharedDir, 0o755))
		tbMust(t, os.WriteFile(filepath.Join(sharedDir, config.SharedUserMDFilename), []byte("   \n\t\n"), 0o644))
		platPath := filepath.Join(tmp, "PEBBLE.md")
		tbMust(t, os.WriteFile(platPath, []byte("# Pebble Platform Guide\n"), 0o644))

		h := &Hub{cfg: &config.HubConfig{SharedDir: sharedDir}}
		bot := config.BotConfig{ID: "agy-empty", Harness: "agy", Workspace: ""}

		got := h.buildMainTurnSystemPromptAppend(bot, platPath, false, false, false)
		tbFailIf(t, got != pebbleCompactionSystemDoctrine, "expected doctrine only (%q), got %q", pebbleCompactionSystemDoctrine, got)
	})
}

// Fix #2: Gemini/Google thinking-level suffix changes and ModelOptions (effort/thinking/thought_level)
// changes must trigger cache-breaking model switch (ForceFreshRuntime + ColdReasonModelSwitched)
// and skip passive TTL learning.
func TestFix2_GeminiThinkingSuffixAndModelOptionsBreakCacheIdentity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("gemini_model_options_effort_change_triggers_model_switch", func(t *testing.T) {
		t.Parallel()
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
				sid = fmt.Sprintf("rt_gem_%d", callIdx+1)
			}
			return &harness.TurnResult{
				BotID: opts.Bot.ID, SessionID: sid, Provider: "google", Model: opts.Bot.Model,
				Text: fmt.Sprintf("reply %d", callIdx+1),
				Usage: harness.Usage{
					InputTokens: 150000, CacheReadTokens: 0, ContextWindowTokens: 1000000,
					FirstStep: &harness.StepUsage{InputTokens: 150000},
				},
			}, nil
		}
		tmp := t.TempDir()
		ws := filepath.Join(tmp, "workspaces", "gem")
		tbMust(t, os.MkdirAll(ws, 0o755))
		store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
		tbMust(t, err)
		t.Cleanup(func() { _ = store.Close() })
		reg := harness.NewRegistry()
		reg.Register(agyH)
		cfg := &config.HubConfig{
			ProjectRoot: tmp,
			SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:   filepath.Join(tmp, "hub.db"),
			Bots: []config.BotConfig{{
				ID: "gem", Name: "Gem", Workspace: ws, Harness: "agy", Model: "gemini-4-neon",
				ModelOptions: map[string]string{"effort": "low"},
			}},
		}
		h := New(cfg, store, nil, reg)
		t.Cleanup(func() { h.Close() })

		_, err = h.Send(ctx, "gem", "turn 1 on low effort", SendOptions{Source: "web"})
		tbMust(t, err)

		_, err = h.UpdateBot("gem", BotUpdate{ModelOptions: map[string]string{"effort": "high"}})
		tbMust(t, err)

		_, err = h.Send(ctx, "gem", "turn 2 on high effort", SendOptions{Source: "web"})
		tbMust(t, err)

		mu.Lock()
		got := append([]handoffCallRecord(nil), calls...)
		mu.Unlock()
		tbFailIf(t, len(got) != 2, "expected 2 calls, got %d", len(got))
		tbFailIf(t, got[1].SessionID != "", "Gemini effort change on large context must force fresh runtime session, got SessionID=%q", got[1].SessionID)

		msgs, err := store.ListMessages("gem", 20)
		tbMust(t, err)
		var foundColdModelSwitch bool
		for _, m := range msgs {
			if m.Turn == 2 && m.ColdReason == state.ColdReasonModelSwitched {
				foundColdModelSwitch = true
			}
		}
		tbFailIf(t, !foundColdModelSwitch, "expected Turn 2 ColdReason=%q after Gemini ModelOptions effort change, msgs=%+v", state.ColdReasonModelSwitched, msgs)
	})

	t.Run("claude_model_options_effort_change_does_not_break_gemini_rule", func(t *testing.T) {
		t.Parallel()
		changed := modelOptionsThinkingChangedForTarget("claude", "claude-opus-4-6", "claude-opus-4-6",
			map[string]string{"effort": "low"}, map[string]string{"effort": "high"})
		tbFailIf(t, changed, "non-Gemini Claude target should not be marked cache-breaking on effort ModelOptions change")

		gemChanged := modelOptionsThinkingChangedForTarget("agy", "gemini-4-neon", "gemini-4-neon",
			map[string]string{"thought_level": "minimal"}, map[string]string{"thought_level": "high"})
		tbFailIf(t, !gemChanged, "Gemini target must be marked cache-breaking on thought_level ModelOptions change")
	})
}

// Fix #3: Local worker SystemPromptAppend is frozen on Turn 1 and reused verbatim on Turn 2
// of the same runtime session even if project files change on disk.
func TestFix3_LocalWorkerSystemPromptAppendFrozenAcrossTurns(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "proj-repo")
	initHubTestRepo(t, repo, "AGENTS.md", "# Initial Project Rule v1\n")

	var (
		mu         sync.Mutex
		sysAppends []string
		prompts    []string
	)
	fakeH := &taskTestHarness{
		kind: "freeze-worker",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			sysAppends = append(sysAppends, opts.SystemPromptAppend)
			prompts = append(prompts, opts.Prompt)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-worker-1", Text: "done"}, nil
		},
	}
	h, _ := newTaskTestHub(t, fakeH, func(cfg *config.HubConfig) {
		cfg.Bots[0].PermissionMode = config.PermissionModeAuto
	})
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{
		ID:            "p-freeze",
		DefaultBranch: "main",
		InitialMount:  &ProjectInitialMount{NodeID: "local", Path: repo},
	})), "AddProject: %v")

	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:     h.cfg.Bots[0].ID,
		Prompt:    "turn 1 task work",
		ProjectID: "p-freeze",
		Isolation: state.TaskIsolationWorktree,
	})
	tbMust(t, err)
	waitForHubCondition(t, 5*time.Second, func() bool {
		cur, err := h.GetTask(task.ID)
		return err == nil && cur.Status == state.TaskStatusCompleted
	}, "task turn 1 completed")

	// Mutate AGENTS.md inside the worker worktree before follow-up Turn 2.
	curTask, err := h.GetTask(task.ID)
	tbMust(t, err)
	tbFailIf(t, curTask.WorktreePath == "", "expected worktree path on task")
	tbMust(t, os.WriteFile(filepath.Join(curTask.WorktreePath, "AGENTS.md"), []byte("# Mutated Rule v2\n"), 0o644))

	// Send follow-up Turn 2 on the same task / runtime session.
	_, err = h.SendToTask(context.Background(), task.ID, "turn 2 follow-up")
	tbMust(t, err)
	waitForHubCondition(t, 5*time.Second, func() bool {
		mu.Lock()
		n := len(sysAppends)
		mu.Unlock()
		return n >= 2
	}, "task turn 2 completed")

	mu.Lock()
	gotAppends := append([]string(nil), sysAppends...)
	mu.Unlock()
	tbFailIf(t, len(gotAppends) < 2, "expected 2 turns, got %d", len(gotAppends))
	tbFailIf(t, gotAppends[0] != gotAppends[1], "local worker SystemPromptAppend must stay byte-identical across turns of same runtime session;\nturn1:\n%s\nturn2:\n%s", gotAppends[0], gotAppends[1])
}

// Fix #4: isBotSessionWarmForMemoryIndex detects busy lanes and active sessions within cache TTL.
func TestFix4_IsBotSessionWarmForMemoryIndex(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind: "claude",
		nextSpecs: []cacheTestTurnSpec{
			{provider: "anthropic", model: "claude-sonnet-4-6", text: "ok", usage: harness.Usage{InputTokens: 5000, CacheWriteTokens: 4000, ContextUsedTokens: 9000, ContextWindowTokens: 200000}},
		},
	}
	sc := &config.SessionContextConfig{FallbackTTLSec: 300}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"}}, sc)
	defer h.Close()

	now := time.Now().UTC()
	h.setNowFunc(func() time.Time { return now })

	bot, _ := h.GetBot("coder")
	// No active session yet -> not warm.
	tbFailIf(t, h.isBotSessionWarmForMemoryIndex(bot), "expected cold when no active session exists")

	// Execute a real turn so LastCacheTouchAt is recorded (< 300s TTL) -> warm.
	_, err := h.Send(context.Background(), "coder", "warm turn", SendOptions{Source: "web"})
	tbMust(t, err)
	tbFailIf(t, !h.isBotSessionWarmForMemoryIndex(bot), "expected warm when LastCacheTouchAt is within TTL")

	// Advance clock past TTL (600s > 300s) -> cold.
	now = now.Add(600 * time.Second)
	tbFailIf(t, h.isBotSessionWarmForMemoryIndex(bot), "expected cold after cache TTL elapsed")

	// Busy lane -> always warm even after TTL elapsed.
	h.lanesMu.RLock()
	lane := h.lanes["coder"]
	h.lanesMu.RUnlock()
	lane.busy.Store(true)
	defer lane.busy.Store(false)
	tbFailIf(t, !h.isBotSessionWarmForMemoryIndex(bot), "expected warm while lane is busy")
}

// Fix #5: UpdateBot AGENTS.md edit cancels warm/idle timers and sets PendingColdReason="instructions_updated";
// saving unchanged AGENTS.md content does not disturb timers or set PendingColdReason.
func TestFix5_UpdateBotInstructionsEditCancelsTimersAndSetsColdReason(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{kind: "claude"}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"}}, nil)
	defer h.Close()

	sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
	tbMust(t, err)
	bot, _ := h.GetBot("coder")
	tbMust(t, os.MkdirAll(bot.Workspace, 0o755))
	tbMust(t, os.WriteFile(filepath.Join(bot.Workspace, "AGENTS.md"), []byte("Initial instructions\n"), 0o644))

	h.lanesMu.RLock()
	lane := h.lanes["coder"]
	h.lanesMu.RUnlock()

	// Arm dummy idle compact timer on the lane.
	lane.compact.mu.Lock()
	lane.compact.idleTimer = &ucFakeTimer{}
	lane.compact.idleSessionID = sess.ID
	lane.compact.mu.Unlock()

	// 1. No-op update with identical content must NOT cancel timer or set PendingColdReason.
	sameInstr := "Initial instructions"
	_, err = h.UpdateBot("coder", BotUpdate{Instructions: &sameInstr})
	tbMust(t, err)
	lane.compact.mu.Lock()
	stillHasIdle := lane.compact.idleTimer != nil
	lane.compact.mu.Unlock()
	tbFailIf(t, !stillHasIdle, "unchanged AGENTS.md must not cancel idleCompactTimer")
	prNoop, _ := h.store.ConsumePendingColdReason("coder", sess.ID)
	tbFailIf(t, prNoop != state.ColdReasonNone, "unchanged AGENTS.md must not set PendingColdReason, got %q", prNoop)

	// 2. Actual content edit MUST cancel timer and set PendingColdReason="instructions_updated".
	newInstr := "Updated instructions v2"
	_, err = h.UpdateBot("coder", BotUpdate{Instructions: &newInstr})
	tbMust(t, err)
	lane.compact.mu.Lock()
	hasIdleAfter := lane.compact.idleTimer != nil
	lane.compact.mu.Unlock()
	tbFailIf(t, hasIdleAfter, "changed AGENTS.md must cancel idleCompactTimer")
	prChanged, err := h.store.ConsumePendingColdReason("coder", sess.ID)
	tbMust(t, err)
	tbFailIf(t, prChanged != state.ColdReasonInstructionsUpdated, "expected PendingColdReason=%q, got %q", state.ColdReasonInstructionsUpdated, prChanged)
}

// 3-tier default strategy: CheckpointSession with omitted Timing defaults to "on_cold"
// when context < 65% and auto-upgrades to "after_turn" when context >= 65%, while respecting
// explicit Timing overrides.
func TestFix6_CheckpointSessionDefaultsToAfterTurnAndRespectsExplicitOnCold(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{kind: "claude"}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"}}, nil)
	defer h.Close()

	sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
	tbMust(t, err)

	// 1. Default timing="" at <65% context stages on_cold without rotating active session.
	onColdRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
		Topic:   "Default low-watermark on_cold",
		Summary: "Should stage on_cold without rotating active session.",
	})
	tbMust(t, err)
	tbFailIf(t, onColdRes.EffectiveTiming != "on_cold" || onColdRes.TimingSource != "auto_watermark" || onColdRes.Rotated || onColdRes.Deferred || onColdRes.Block.ID == "",
		"expected auto on_cold at <65%% (Rotated=false, Deferred=false), got %+v", onColdRes)

	active, ok := h.store.Get("coder")
	tbFailIf(t, !ok || active.ID != sess.ID || active.Status != "active", "active session must remain intact on on_cold checkpoint, got %+v", active)

	h.lanesMu.RLock()
	lane := h.lanes["coder"]
	h.lanesMu.RUnlock()
	lane.compact.mu.Lock()
	staged := lane.compact.onColdHandoffNote
	lane.compact.mu.Unlock()
	tbFailIf(t, !strings.Contains(staged, "Default low-watermark on_cold"), "expected staged onColdHandoffNote, got %q", staged)

	// 2. Push context to 65% (130K/200K): default timing="" auto-upgrades to after_turn.
	_, err = h.store.CommitTurnOutcome(state.TurnOutcomeCommit{
		BotID:     "coder",
		SessionID: sess.ID,
		TurnUpdate: &state.TurnRecordUpdate{
			ContextTokens:       130000,
			ContextWindowTokens: 200000,
			IncrementTurn:       true,
		},
	})
	tbMust(t, err)

	// While busy at >=65%, default timing="" defers rotation to end of turn.
	lane.busy.Store(true)
	busyRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
		Topic:   "Default high-watermark busy after_turn",
		Summary: "Should defer rotation until end of current turn.",
	})
	lane.busy.Store(false)
	tbMust(t, err)
	tbFailIf(t, busyRes.EffectiveTiming != "after_turn" || busyRes.TimingSource != "auto_watermark" || busyRes.WatermarkZone != "high" || !busyRes.Deferred || busyRes.Rotated || busyRes.Block.ID == "",
		"expected auto timing='after_turn' while busy at >=65%%, got %+v", busyRes)
	pending, _, pendingStatus, _ := lane.compact.takePendingRotate()
	tbFailIf(t, !pending || pendingStatus != "compacted", "expected pendingRotate=true status='compacted', got pending=%v status=%q", pending, pendingStatus)

	// Explicit timing="on_cold" at >=65% is respected without rotating.
	explicitColdRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
		Topic:   "Explicit on_cold override at high watermark",
		Summary: "Respect explicit on_cold even at >=65%.",
		Timing:  "on_cold",
	})
	tbMust(t, err)
	tbFailIf(t, explicitColdRes.EffectiveTiming != "on_cold" || explicitColdRes.TimingSource != "explicit" || explicitColdRes.Rotated || explicitColdRes.Deferred,
		"expected explicit timing='on_cold' honored at >=65%%, got %+v", explicitColdRes)

	// While idle at >=65%, default timing="" rotates immediately with status="compacted".
	idleRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
		Topic:   "Default high-watermark idle after_turn",
		Summary: "Should rotate immediately when idle at >=65%.",
	})
	tbMust(t, err)
	tbFailIf(t, idleRes.EffectiveTiming != "after_turn" || !idleRes.Rotated || idleRes.Deferred || idleRes.Block.ID == "",
		"expected auto timing='after_turn' while idle at >=65%%, got %+v", idleRes)
	prev, hasPrev := h.store.LatestArchivedSession("coder")
	tbFailIf(t, !hasPrev || prev.ID != sess.ID || prev.Status != "compacted", "expected archived compacted session %s, got hasPrev=%v prev=%+v", sess.ID, hasPrev, prev)
}

// Fix #7: Strict static-to-volatile Turn-1 prefix ordering:
// static (memorySnapshot -> BuildBotProjectsContext -> FormatCompactedBlocks) first,
// then volatile (focusedProject -> projDelta -> termBlock -> userPrompt).
func TestFix7_StrictStaticToVolatileTurn1PrefixOrdering(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{kind: "claude"}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude"}}, nil)
	defer h.Close()

	tmp := t.TempDir()
	repo := filepath.Join(tmp, "order-repo")
	initHubTestRepo(t, repo, "main.go", "package main\n")
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{
		ID:            "p-order",
		DefaultBranch: "main",
		InitialMount:  &ProjectInitialMount{NodeID: "local", Path: repo},
	})), "AddProject: %v")

	sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
	tbMust(t, err)
	_, err = h.store.CreateCompactionBlock(state.CompactionBlock{
		BotID:     "coder",
		SessionID: sess.ID,
		Tier:      1,
		Topic:     "Compacted Block Marker",
		Summary:   "Earlier summary text",
		CreatedAt: time.Now().UTC().Format(state.FixedWidthUTCFormat),
	})
	tbMust(t, err)

	bot, _ := h.GetBot("coder")
	prompt := h.buildTurnPromptForSessionWithMetrics(
		context.Background(),
		bot,
		"USER_PROMPT_MARKER",
		true,
		"",
		"",
		nil,
		nil,
		"[MEMORY_SNAPSHOT_MARKER]",
		nil,
		"[FOCUSED_PROJECT_MARKER]",
		"[PROJ_DELTA_MARKER]",
		"[TERM_BLOCK_MARKER]",
	)

	markers := []string{
		"[MEMORY_SNAPSHOT_MARKER]",
		"p-order",
		"Compacted Block Marker",
		"[FOCUSED_PROJECT_MARKER]",
		"[PROJ_DELTA_MARKER]",
		"[TERM_BLOCK_MARKER]",
		"USER_PROMPT_MARKER",
	}
	prevIdx := -1
	for _, m := range markers {
		idx := strings.Index(prompt, m)
		tbFailIf(t, idx < 0, "missing marker %q in prompt:\n%s", m, prompt)
		tbFailIf(t, idx <= prevIdx, "marker %q appeared out of static-to-volatile order (idx=%d <= prev=%d):\n%s", m, idx, prevIdx, prompt)
		prevIdx = idx
	}
}

// Fix #8: Ripple fork shared prefix ordering — sibling workers share an identical prefix
// up to per-member "Your alias: @... | Role: ..." directly above "Assigned brief:".
func TestFix8_RippleForkSharedPrefixOrdering(t *testing.T) {
	t.Parallel()
	r := state.Ripple{
		ID:           "rpl_prefix_test",
		Title:        "Cache Fix Swarm",
		Goal:         "Fix all KV cache regressions",
		ProjectID:    "pebble",
		TargetBranch: "main",
	}
	forkCtx := "[Forked context from @coordinator]\nShared conversation history line 1\nShared conversation history line 2"

	pA := formatRippleMemberInitialPrompt(r, "worker-a", state.TaskRoleWorker, "Fix hub files", forkCtx)
	pB := formatRippleMemberInitialPrompt(r, "worker-b", state.TaskRoleWorker, "Fix harness files", forkCtx)
	pRev := formatRippleMemberInitialPrompt(r, "verifier", state.TaskRoleVerifier, "Audit both workers", forkCtx)

	idxA := strings.Index(pA, "Your alias: @worker-a")
	idxB := strings.Index(pB, "Your alias: @worker-b")
	idxRev := strings.Index(pRev, "Your alias: @verifier")
	tbFailIf(t, idxA <= 0 || idxB <= 0 || idxRev <= 0, "missing Your alias line")

	// All three must have byte-identical prefixes before "Your alias:".
	tbFailIf(t, pA[:idxA] != pB[:idxB], "sibling workers must share byte-identical prefix before Your alias")
	tbFailIf(t, pA[:idxA] != pRev[:idxRev], "verifier and workers must share byte-identical prefix before Your alias")

	// Fork context must be inside the shared prefix (before Your alias).
	tbFailIf(t, !strings.Contains(pA[:idxA], forkCtx), "forkContext must appear in shared prefix before Your alias")

	// Review role note must appear AFTER Your alias and BEFORE Assigned brief.
	idxRevNote := strings.Index(pRev, "Review role note:")
	idxRevBrief := strings.Index(pRev, "Assigned brief:")
	tbFailIf(t, !(idxRev < idxRevNote && idxRevNote < idxRevBrief), "expected Your alias < Review role note < Assigned brief in reviewer prompt:\n%s", pRev)
}

// Fix #9: BuildBotProjectsContext emits known remote mounts stably even when node disconnects,
// avoiding spurious [Projects context updated] deltas on laptop sleep/wake.
func TestFix9_BuildBotProjectsContextStableAcrossNodeDisconnect(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	capH := &taskTestHarness{kind: "ctx-stable"}
	h, _ := newTaskTestHub(t, capH, func(cfg *config.HubConfig) {
		cfg.Node = &config.NodeConfig{ID: "hub-stable", Name: "Hub Stable"}
	})
	botID := h.cfg.Bots[0].ID

	localRepo := filepath.Join(tmp, "local-alpha")
	initHubTestRepo(t, localRepo, "a.go", "package a\n")
	tbMustf(t, tbDrop1(h.AddProject(context.Background(), ProjectCreateRequest{
		ID:            "alpha",
		DefaultBranch: "main",
		InitialMount:  &ProjectInitialMount{NodeID: "local", Path: localRepo},
	})), "AddProject: %v")

	remoteRepo := filepath.Join(tmp, "remote-alpha")
	initHubTestRepo(t, remoteRepo, "r.go", "package a\n")
	gitHTTP := project.NewSmartHTTPHandler(project.SmartHTTPOptions{Mirrors: h.Mirrors(), PathPrefix: "/api/git/"})
	wsSrv := startTestNodeWSAndGitServer(t, h, gitHTTP)
	agent := node.NewAgent(node.AgentOptions{
		NodeID:      "laptop-sleep",
		BaseURL:     wsSrv.URL,
		Permissions: []string{node.PermFiles},
		Workspaces:  []node.NodeWorkspace{{ID: "ws-lap", Name: "alpha", Path: remoteRepo, IsGit: true, ProjectID: "alpha"}},
		Enabled:     true,
	})
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("laptop-sleep")
		return ok && info.Connected
	}, "laptop-sleep connected")

	ctxWhileConnected := h.BuildBotProjectsContext(botID)
	tbFailIf(t, !strings.Contains(ctxWhileConnected, "laptop-sleep"), "expected laptop-sleep mount while connected:\n%s", ctxWhileConnected)

	// Disconnect node (simulating laptop sleep).
	agent.Close()
	waitForHubCondition(t, 5*time.Second, func() bool {
		info, ok := h.Nodes().Get("laptop-sleep")
		return ok && !info.Connected
	}, "laptop-sleep disconnected")

	ctxWhileDisconnected := h.BuildBotProjectsContext(botID)
	tbFailIf(t, ctxWhileConnected != ctxWhileDisconnected,
		"BuildBotProjectsContext must remain byte-identical across transient node disconnect;\nconnected:\n%s\ndisconnected:\n%s",
		ctxWhileConnected, ctxWhileDisconnected)
}

// Fix #10: dsh must not get duplicate PEBBLE.md or pebbleCompactionSystemDoctrine in Turn-1 user prompt
// because buildMainTurnSystemPromptAppend already supplies them via SystemPromptAppend.
func TestFix10_DshDoesNotDuplicatePlatformInstructionsOrDoctrine(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	platPath := filepath.Join(tmp, "PEBBLE.md")
	platMarker := "UNIQUE_PEBBLE_MD_DSH_MARKER"
	tbMust(t, os.WriteFile(platPath, []byte(platMarker+"\n"), 0o644))

	th := &cacheTestHarness{kind: "dsh"}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "dshbot", Name: "DshBot", Harness: "dsh"}}, nil)
	defer h.Close()

	sess, err := h.store.EnsureActiveSession("dshbot", "dsh", "deepseek-chat")
	tbMust(t, err)
	_, err = h.store.CreateCompactionBlock(state.CompactionBlock{
		BotID:     "dshbot",
		SessionID: sess.ID,
		Tier:      1,
		Topic:     "Prior work",
		Summary:   "Some summary",
		CreatedAt: time.Now().UTC().Format(state.FixedWidthUTCFormat),
	})
	tbMust(t, err)

	bot, _ := h.GetBot("dshbot")
	sysAppend := h.buildMainTurnSystemPromptAppend(bot, platPath, false, false, false)
	tbFailIf(t, !strings.Contains(sysAppend, platMarker) || !strings.Contains(sysAppend, pebbleCompactionSystemDoctrine),
		"dsh SystemPromptAppend must contain PEBBLE.md and compaction doctrine, got:\n%s", sysAppend)

	turnPrompt := h.buildTurnPromptForSessionWithMetrics(context.Background(), bot, "hello dsh", true, "", platPath, nil, nil, "", nil)
	tbFailIf(t, strings.Contains(turnPrompt, platMarker), "dsh Turn-1 user prompt must NOT duplicate PEBBLE.md:\n%s", turnPrompt)
	tbFailIf(t, strings.Contains(turnPrompt, pebbleCompactionSystemDoctrine), "dsh Turn-1 user prompt must NOT duplicate pebbleCompactionSystemDoctrine:\n%s", turnPrompt)

	seedPrompt := h.buildCrossHarnessSeedPrompt(bot, sess.ID, "hello seed", nil, nil, 0, 2000, "", platPath, nil, nil, "", false)
	tbFailIf(t, strings.Contains(seedPrompt, platMarker), "dsh cross-harness seed prompt must NOT duplicate PEBBLE.md:\n%s", seedPrompt)
	tbFailIf(t, strings.Contains(seedPrompt, pebbleCompactionSystemDoctrine), "dsh cross-harness seed prompt must NOT duplicate pebbleCompactionSystemDoctrine:\n%s", seedPrompt)
}

func TestSetSharedUserMDInvalidatesTimersAndColdReasonOnlyOnChange(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{kind: "claude"}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"}}, nil)
	defer h.Close()

	tbMust(t, h.SetSharedUserMD("Initial user prefs"))
	sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
	tbMust(t, err)
	h.lanesMu.RLock()
	lane := h.lanes["coder"]
	h.lanesMu.RUnlock()

	lane.compact.mu.Lock()
	lane.compact.idleTimer = &ucFakeTimer{}
	lane.compact.idleSessionID = sess.ID
	lane.compact.mu.Unlock()

	// 1. Unchanged content (modulo trailing whitespace) must be a no-op.
	tbMust(t, h.SetSharedUserMD("Initial user prefs   \n\n"))
	lane.compact.mu.Lock()
	stillHasIdle := lane.compact.idleTimer != nil
	lane.compact.mu.Unlock()
	tbFailIf(t, !stillHasIdle, "unchanged USER.md must not cancel idleCompactTimer")
	prNoop, _ := h.store.ConsumePendingColdReason("coder", sess.ID)
	tbFailIf(t, prNoop != state.ColdReasonNone, "unchanged USER.md must not set PendingColdReason, got %q", prNoop)

	// 2. Changed content must cancel timer and mark ColdReasonInstructionsUpdated.
	tbMust(t, h.SetSharedUserMD("Updated short-chat prefs"))
	lane.compact.mu.Lock()
	hasIdleAfter := lane.compact.idleTimer != nil
	lane.compact.mu.Unlock()
	tbFailIf(t, hasIdleAfter, "changed USER.md must cancel idleCompactTimer")
	prChanged, err := h.store.ConsumePendingColdReason("coder", sess.ID)
	tbMust(t, err)
	tbFailIf(t, prChanged != state.ColdReasonInstructionsUpdated, "expected PendingColdReason=%q, got %q", state.ColdReasonInstructionsUpdated, prChanged)
}
