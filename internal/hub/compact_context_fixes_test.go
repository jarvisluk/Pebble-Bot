package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// P1-1: T2 distilled block must inherit max(source.CreatedAt) instead of h.now(),
// so newer T1 blocks always keep higher budget priority and strict oldest->newest order,
// and omitted stubs reference expand_compact (not legacy expand_compacted_block).
func TestCompactContextP1_1_T2CreatedAtAndBudgetPriority(t *testing.T) {
	t.Parallel()

	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		curTime = curTime.Add(d)
		clockMu.Unlock()
	}

	th := &cacheTestHarness{kind: "claude"}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
	}, nil)
	defer h.Close()
	h.nowFunc.Store(&nowFn)

	var t1Blocks []state.CompactionBlock
	for i := 1; i <= 6; i++ {
		advance(time.Minute)
		sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
		tbMust(t, err)
		_, err = h.store.AppendMessage(state.ChatMessage{
			BotID: "coder", SessionID: sess.ID, Turn: 1, Role: "user", From: "user",
			Text: fmt.Sprintf("milestone %d task", i),
		})
		tbMust(t, err)
		res, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   fmt.Sprintf("Milestone %d", i),
			Summary: fmt.Sprintf("Summary for milestone %d %s", i, strings.Repeat("detail ", 80)),
			Timing:  "now",
		})
		tbMust(t, err)
		t1Blocks = append(t1Blocks, res.Block)
	}

	active, err := h.ListCompactionBlocks("coder", "coder", true, 20)
	tbMust(t, err)
	tbFailIf(t, len(active) != 4, "expected 1 T2 + 3 T1 active blocks, got %d", len(active))

	var t2 state.CompactionBlock
	var activeT1 []state.CompactionBlock
	for _, b := range active {
		if b.Tier == 2 {
			t2 = b
		} else {
			activeT1 = append(activeT1, b)
		}
	}
	tbFailIf(t, t2.ID == "" || len(activeT1) != 3, "expected 1 T2 and 3 T1, got t2=%+v t1=%d", t2, len(activeT1))

	// T2 CreatedAt must equal max(oldest 3 source blocks) == t1Blocks[2].CreatedAt, strictly before T1 #4/#5/#6.
	tbFailIf(t, t2.CreatedAt != t1Blocks[2].CreatedAt,
		"T2 CreatedAt = %q, want max source CreatedAt %q (must not use h.now() %q)",
		t2.CreatedAt, t1Blocks[2].CreatedAt, t1Blocks[5].CreatedAt)
	for _, newer := range activeT1 {
		tbFailIf(t, !(t2.CreatedAt < newer.CreatedAt),
			"T2 CreatedAt %q must be strictly earlier than newer T1 %s (%q)",
			t2.CreatedAt, newer.ID, newer.CreatedAt)
	}

	// Full budget output must emit chronologically: T2, T1_4, T1_5, T1_6.
	fullOut := FormatCompactedBlocks(active, 20000)
	posT2 := strings.Index(fullOut, `<pebble_compacted_block id="`+t2.ID+`"`)
	pos4 := strings.Index(fullOut, `<pebble_compacted_block id="`+t1Blocks[3].ID+`"`)
	pos5 := strings.Index(fullOut, `<pebble_compacted_block id="`+t1Blocks[4].ID+`"`)
	pos6 := strings.Index(fullOut, `<pebble_compacted_block id="`+t1Blocks[5].ID+`"`)
	tbFailIf(t, posT2 < 0 || !(posT2 < pos4 && pos4 < pos5 && pos5 < pos6),
		"expected chronological order T2 < T1_4 < T1_5 < T1_6, got positions %d,%d,%d,%d", posT2, pos4, pos5, pos6)

	// Tight budget must retain newest T1 blocks and evict older T2 first, with updated expand_compact hint.
	singleLen := utf8.RuneCountInString(formatSingleCompactedBlock(t1Blocks[5]))
	tightBudget := singleLen*2 + 300
	tightOut := FormatCompactedBlocks(active, tightBudget)
	tbFailIf(t, !strings.Contains(tightOut, t1Blocks[5].ID) || !strings.Contains(tightOut, t1Blocks[4].ID),
		"tight budget must preserve newest T1 blocks %s & %s, got:\n%s", t1Blocks[5].ID, t1Blocks[4].ID, tightOut)
	tbFailIf(t, strings.Contains(tightOut, `<pebble_compacted_block id="`+t2.ID+`"`),
		"older T2 block must be omitted before newer T1 blocks, got:\n%s", tightOut)
	tbFailIf(t, !strings.Contains(tightOut, "expand_compact") || strings.Contains(tightOut, "expand_compacted_block"),
		"omitted stub must reference expand_compact instead of legacy expand_compacted_block, got:\n%s", tightOut)

	// Even when T2 and T1 share an identical CreatedAt timestamp, T1 must still win priority and emit after T2.
	sameTS := "2026-12-31 12:00:00.000000000"
	colliding := []state.CompactionBlock{
		{ID: "cmp_zzzz_t2", SessionID: "ses_1", Tier: 2, Topic: "Old Distilled", Summary: strings.Repeat("a", 500), CreatedAt: sameTS},
		{ID: "cmp_aaaa_t1", SessionID: "ses_2", Tier: 1, Topic: "New Recent", Summary: strings.Repeat("b", 500), CreatedAt: sameTS},
	}
	sameFull := FormatCompactedBlocks(colliding, 4000)
	tbFailIf(t, strings.Index(sameFull, "cmp_zzzz_t2") > strings.Index(sameFull, "cmp_aaaa_t1"),
		"same-timestamp T2 must appear before T1 chronologically, got:\n%s", sameFull)
	sameTight := FormatCompactedBlocks(colliding, 750)
	tbFailIf(t, !strings.Contains(sameTight, `<pebble_compacted_block id="cmp_aaaa_t1"`) || strings.Contains(sameTight, `<pebble_compacted_block id="cmp_zzzz_t2"`),
		"same-timestamp tight budget must keep T1 and omit T2, got:\n%s", sameTight)
}

// P1-2: on_cold handoff must be consumed & cleared on cache_expired (and other cold rotations),
// guarded by sessionID, and persisted to sessions.handoff_note so it survives Hub restarts.
func TestCompactContextP1_2_OnColdConsumedOnCacheExpiredAndSurvivesRestart(t *testing.T) {
	t.Parallel()

	t.Run("cache_expired_consumes_and_clears_on_cold", func(t *testing.T) {
		t.Parallel()
		var clockMu sync.Mutex
		curTime := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
		nowFn := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return curTime
		}

		th := &cacheTestHarness{
			kind: "claude",
			nextSpecs: []cacheTestTurnSpec{
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 1 done",
					usage: harness.Usage{ContextUsedTokens: 80000, ContextWindowTokens: 200000, InputTokens: 80000, OutputTokens: 200},
				},
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 2 fresh",
					usage: harness.Usage{ContextUsedTokens: 15000, ContextWindowTokens: 200000, InputTokens: 15000, OutputTokens: 100},
				},
			},
		}
		autoRotate := true
		sc := &config.SessionContextConfig{
			AutoRotate:          &autoRotate,
			FallbackTTLSec:      300,
			MinRotateTokens:     24000,
			ContextWindowTokens: 200000,
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
			{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
		}, sc)
		defer h.Close()
		h.nowFunc.Store(&nowFn)

		_, err := h.HandleInput(context.Background(), "coder", "initial heavy turn", SendOptions{Source: "web"})
		tbMust(t, err)

		sess1, ok := h.store.Get("coder")
		tbFailIf(t, !ok || sess1.ID == "", "expected active session after turn 1")

		// Stage on_cold handoff -> stays active, persisted in both memory and SQLite.
		cpRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "OnCold Staged Topic",
			Summary: "Unique on_cold summary for cache_expired consumption.",
			Timing:  "on_cold",
		})
		tbMust(t, err)
		tbFailIf(t, cpRes.Rotated || cpRes.Deferred, "on_cold must not rotate eagerly")

		reloaded, ok := h.store.Get("coder")
		tbFailIf(t, !ok || reloaded.ID != sess1.ID || !strings.Contains(reloaded.HandoffNote, "OnCold Staged Topic"),
			"expected on_cold handoff persisted on active session, got %+v", reloaded)

		// Advance clock past TTL (300s) -> triggers cache_expired cold rotation on turn 2.
		clockMu.Lock()
		curTime = curTime.Add(600 * time.Second)
		clockMu.Unlock()

		_, err = h.HandleInput(context.Background(), "coder", "continue after idle", SendOptions{Source: "web"})
		tbMust(t, err)

		prev, hasPrev := h.store.LatestArchivedSession("coder")
		tbFailIf(t, !hasPrev || prev.ID != sess1.ID, "expected sess1 archived on cache_expired, got hasPrev=%v prev=%+v", hasPrev, prev)
		tbFailIf(t, prev.Status != "compacted" || !strings.Contains(prev.HandoffNote, "OnCold Staged Topic"),
			"expected cache_expired cold rotation to consume on_cold handoff with status='compacted', got status=%q handoff=%q", prev.Status, prev.HandoffNote)

		// In-memory onColdHandoffNote must be cleared, and new session must start with empty HandoffNote.
		h.lanesMu.RLock()
		lane := h.lanes["coder"]
		h.lanesMu.RUnlock()
		lane.compact.mu.Lock()
		leftover := lane.compact.onColdHandoffNote
		lane.compact.mu.Unlock()
		tbFailIf(t, leftover != "", "expected onColdHandoffNote cleared after cache_expired consumption, got %q", leftover)

		sess2, ok := h.store.Get("coder")
		tbFailIf(t, !ok || sess2.ID == sess1.ID || sess2.HandoffNote != "",
			"expected fresh active session with empty HandoffNote, got %+v", sess2)
	})

	t.Run("survives_restart_and_guards_session_mismatch_and_clear", func(t *testing.T) {
		t.Parallel()
		var clockMu sync.Mutex
		curTime := time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC)
		nowFn := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return curTime
		}

		th := &cacheTestHarness{
			kind: "claude",
			nextSpecs: []cacheTestTurnSpec{
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 1",
					usage: harness.Usage{ContextUsedTokens: 90000, ContextWindowTokens: 200000, InputTokens: 90000, OutputTokens: 150},
				},
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 2 after restart",
					usage: harness.Usage{ContextUsedTokens: 14000, ContextWindowTokens: 200000, InputTokens: 14000, OutputTokens: 100},
				},
			},
		}
		autoRotate := true
		sc := &config.SessionContextConfig{
			AutoRotate:          &autoRotate,
			FallbackTTLSec:      300,
			MinRotateTokens:     24000,
			ContextWindowTokens: 200000,
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
			{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
		}, sc)
		defer h.Close()
		h.nowFunc.Store(&nowFn)

		_, err := h.HandleInput(context.Background(), "coder", "work before restart", SendOptions{Source: "web"})
		tbMust(t, err)
		sess1, _ := h.store.Get("coder")

		_, err = h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "Persisted OnCold",
			Summary: "Must survive simulated hub restart.",
			Timing:  "on_cold",
		})
		tbMust(t, err)

		// Simulate Hub restart by wiping in-memory lane compact state.
		h.lanesMu.RLock()
		lane := h.lanes["coder"]
		h.lanesMu.RUnlock()
		lane.compact.clearAllRotateState()

		// Also verify session mismatch guard: a note staged for another session must not be returned for sess1.
		lane.compact.setOnColdHandoffForSession("ses_stale_other", "stale wrong session note")
		if got := lane.compact.takeOnColdHandoffForSession(sess1.ID); got != "" {
			t.Fatalf("expected empty handoff for mismatched session, got %q", got)
		}

		// Advance past TTL and run turn 2: cold rotation must recover persisted HandoffNote from SQLite.
		clockMu.Lock()
		curTime = curTime.Add(600 * time.Second)
		clockMu.Unlock()

		_, err = h.HandleInput(context.Background(), "coder", "resume after restart", SendOptions{Source: "web"})
		tbMust(t, err)

		prev, hasPrev := h.store.LatestArchivedSession("coder")
		tbFailIf(t, !hasPrev || prev.ID != sess1.ID || prev.Status != "compacted" || !strings.Contains(prev.HandoffNote, "Persisted OnCold"),
			"expected cold rotation after restart to recover persisted on_cold handoff, got hasPrev=%v prev=%+v", hasPrev, prev)

		// Explicit ClearSession after staging on_cold must clear archived HandoffNote to "".
		_, err = h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "Cleared OnCold",
			Summary: "Should not survive /clear.",
			Timing:  "on_cold",
		})
		tbMust(t, err)
		cleared, existed, err := h.ClearSession("coder")
		tbMust(t, err)
		tbFailIf(t, !existed || cleared.Status != "cleared" || cleared.HandoffNote != "",
			"ClearSession must wipe staged on_cold HandoffNote, got %+v", cleared)
	})
}

// P1-3: Both timing="now" and timing="after_turn" compacted archives must preserve
// pending routine_runs and bot_tasks receipts so the next session receives them.
func TestCompactContextP1_3_CompactionPreservesPendingReceipts(t *testing.T) {
	t.Parallel()

	t.Run("timing_now_preserves_pending_receipts", func(t *testing.T) {
		t.Parallel()
		th := &cacheTestHarness{
			kind: "claude",
			nextSpecs: []cacheTestTurnSpec{
				{text: "turn 2 saw receipts", usage: harness.Usage{ContextUsedTokens: 10000, ContextWindowTokens: 200000}},
			},
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
			{ID: "coder", Name: "Coder", Harness: "claude"},
		}, nil)
		defer h.Close()

		_, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
		tbMust(t, err)
		_, err = h.store.RecordRoutineRun(state.RoutineRun{
			ID: "rr_now_1", BotID: "coder", RoutineID: "r1", RoutineName: "Nightly Audit",
			Status: "ok", Delivery: "receipt", Output: "Nightly audit passed with 0 issues",
			FinishedAt: "2026-12-31T01:00:00Z",
		})
		tbMust(t, err)
		_, err = h.store.CreateBotTask(state.BotTask{
			ID: "tsk_now_1", BotID: "coder", Prompt: "build artifact", Delivery: "receipt",
			Status: state.TaskStatusCompleted, Output: "Artifact built successfully",
			FinishedAt: "2026-12-31T01:01:00Z",
		})
		tbMust(t, err)

		cpRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "Now checkpoint",
			Summary: "Compact now without losing receipts.",
			Timing:  "now",
		})
		tbMust(t, err)
		tbFailIf(t, !cpRes.Rotated, "expected timing='now' to rotate immediately")

		// Receipts must still be pending and delivered on next turn.
		_, err = h.HandleInput(context.Background(), "coder", "next turn after now compact", SendOptions{Source: "web"})
		tbMust(t, err)
		calls := th.getCalls()
		tbFailIf(t, len(calls) != 1, "expected 1 call, got %d", len(calls))
		tbFailIf(t, !strings.Contains(calls[0].Prompt, "Nightly audit passed") || !strings.Contains(calls[0].Prompt, "Artifact built successfully"),
			"expected both routine and task receipts preserved into new session Turn 1, got:\n%s", calls[0].Prompt)
	})

	t.Run("timing_after_turn_preserves_mid_turn_receipts", func(t *testing.T) {
		t.Parallel()
		turnStarted := make(chan struct{})
		releaseTurn := make(chan struct{})
		var releaseOnce sync.Once
		closeRelease := func() { releaseOnce.Do(func() { close(releaseTurn) }) }

		var mu sync.Mutex
		var capturedPrompts []string
		var callIdx int
		th := &ucBlockingHarness{
			cacheTestHarness: cacheTestHarness{kind: "claude"},
			onRun: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				mu.Lock()
				callIdx++
				idx := callIdx
				capturedPrompts = append(capturedPrompts, opts.Prompt)
				mu.Unlock()
				if idx == 1 {
					close(turnStarted)
					<-releaseTurn
					return &harness.TurnResult{
						BotID: "coder", SessionID: "rt_1", Text: "turn 1 reply",
						Usage: harness.Usage{ContextUsedTokens: 110000, ContextWindowTokens: 200000},
					}, nil
				}
				return &harness.TurnResult{
					BotID: "coder", SessionID: "rt_2", Text: "turn 2 reply",
					Usage: harness.Usage{ContextUsedTokens: 15000, ContextWindowTokens: 200000},
				}, nil
			},
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
			{ID: "coder", Name: "Coder", Harness: "claude"},
		}, nil)
		defer h.Close()
		defer closeRelease()

		doneCh := make(chan error, 1)
		go func() {
			_, runErr := h.HandleInput(context.Background(), "coder", "start turn 1", SendOptions{Source: "web"})
			doneCh <- runErr
		}()

		select {
		case <-turnStarted:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for turn 1 to start")
		}

		// Mid-turn: checkpoint with timing="after_turn", and a background task receipt completes before turn ends.
		cpRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "AfterTurn checkpoint",
			Summary: "Compact at end of turn.",
			Timing:  "after_turn",
		})
		tbMust(t, err)
		tbFailIf(t, !cpRes.Deferred, "expected deferred after_turn checkpoint")

		_, err = h.store.CreateBotTask(state.BotTask{
			ID: "tsk_mid_1", BotID: "coder", Prompt: "bg verification", Delivery: "receipt",
			Status: state.TaskStatusCompleted, Output: "Mid-turn receipt payload XYZ",
			FinishedAt: "2026-12-31T02:00:00Z",
		})
		tbMust(t, err)

		closeRelease()
		select {
		case runErr := <-doneCh:
			tbMust(t, runErr)
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for turn 1 completion")
		}

		// Receipt completed during turn 1 must NOT be dismissed by compacted archive; Turn 2 must receive it.
		_, err = h.HandleInput(context.Background(), "coder", "what finished?", SendOptions{Source: "web"})
		tbMust(t, err)
		mu.Lock()
		prompts := append([]string(nil), capturedPrompts...)
		mu.Unlock()
		tbFailIf(t, len(prompts) != 2, "expected 2 harness calls, got %d", len(prompts))
		tbFailIf(t, !strings.Contains(prompts[1], "Mid-turn receipt payload XYZ"),
			"after_turn compacted archive swallowed mid-turn receipt, Turn 2 prompt:\n%s", prompts[1])
	})
}

// P1-4: timing="after_turn" must backfill the compaction block's to_msg_id, msg_count,
// and token_before when CommitTurnOutcome persists the turn's final assistant reply,
// so expand_compact returns the complete final reply.
func TestCompactContextP1_4_AfterTurnBackfillsToMsgIDAndTokenBefore(t *testing.T) {
	t.Parallel()
	turnStarted := make(chan struct{})
	releaseTurn := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(releaseTurn) }) }

	const finalReplyText = "Final detailed assistant answer with exact root cause and patch."
	th := &ucBlockingHarness{
		cacheTestHarness: cacheTestHarness{kind: "claude"},
		onRun: func(_ context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			close(turnStarted)
			<-releaseTurn
			return &harness.TurnResult{
				BotID:     "coder",
				SessionID: "rt_1",
				Provider:  "anthropic",
				Model:     "claude-sonnet-4-6",
				Text:      finalReplyText,
				Usage:     harness.Usage{ContextUsedTokens: 135000, ContextWindowTokens: 200000, InputTokens: 135000, OutputTokens: 420},
			}, nil
		},
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
	}, nil)
	defer h.Close()
	defer closeRelease()

	doneCh := make(chan error, 1)
	go func() {
		_, runErr := h.HandleInput(context.Background(), "coder", "investigate compaction boundary bug", SendOptions{Source: "web"})
		doneCh <- runErr
	}()

	select {
	case <-turnStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 1 to start")
	}

	cpRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
		Topic:   "Boundary backfill",
		Summary: "Diagnosed compaction boundary bug.",
		Timing:  "after_turn",
	})
	tbMust(t, err)
	tbFailIf(t, !cpRes.Deferred || cpRes.Block.ID == "", "expected deferred checkpoint, got %+v", cpRes)
	// Before turn completion, TokenBefore only reflects pre-turn estimate (lagging far behind 135000).
	tbFailIf(t, cpRes.Block.TokenBefore >= 135000, "expected initial mid-turn TokenBefore < 135000 before turn commit, got %d", cpRes.Block.TokenBefore)

	closeRelease()
	select {
	case runErr := <-doneCh:
		tbMust(t, runErr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 1 completion")
	}

	// Verify block boundary and TokenBefore were backfilled atomically in CommitTurnOutcome.
	updated, ok := h.store.GetCompactionBlock(cpRes.Block.ID)
	tbFailIf(t, !ok, "expected compaction block %s to exist", cpRes.Block.ID)
	tbFailIf(t, updated.TokenBefore != 135000, "expected backfilled TokenBefore=135000, got %d", updated.TokenBefore)
	tbFailIf(t, updated.MsgCount != 2, "expected backfilled MsgCount=2 (user + final assistant), got %d", updated.MsgCount)
	tbFailIf(t, updated.ToMsgID == "" || updated.ToMsgID == updated.FromMsgID,
		"expected ToMsgID advanced to final assistant reply, got from=%q to=%q", updated.FromMsgID, updated.ToMsgID)

	// Verify expand_compact returns the full final assistant reply verbatim.
	expanded, err := h.ExpandCompactedBlock("coder", "coder", cpRes.Block.ID, "inline", 0, 10, 8000)
	tbMust(t, err)
	tbFailIf(t, expanded.TotalMessages != 2 || len(expanded.Messages) != 2,
		"expected 2 messages from expand_compact, got total=%d len=%d", expanded.TotalMessages, len(expanded.Messages))
	tbFailIf(t, expanded.Messages[1].Role != "assistant" || expanded.Messages[1].Text != finalReplyText,
		"expected expand_compact to include final assistant reply, got %+v", expanded.Messages[1])
}

// P2-5: After status="compacted", Turn-1 prompt must not duplicate the compacted block
// via [Previous session handoff note], and must narrow [Recent conversation window] to
// tail continuity messages while preserving custom non-compaction handoff notes.
func TestCompactContextP2_5_NoDuplicateHandoffAndNarrowedRecentWindow(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind: "claude",
		nextSpecs: []cacheTestTurnSpec{
			{text: "after compact reply", usage: harness.Usage{ContextUsedTokens: 12000, ContextWindowTokens: 200000}},
			{text: "after manual rotate reply", usage: harness.Usage{ContextUsedTokens: 12000, ContextWindowTokens: 200000}},
		},
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
	}, nil)
	defer h.Close()

	sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
	tbMust(t, err)
	for i := 1; i <= 12; i++ {
		role := "user"
		from := "web"
		if i%2 == 0 {
			role = "assistant"
			from = "bot:coder"
		}
		_, err = h.store.AppendMessage(state.ChatMessage{
			BotID:     "coder",
			SessionID: sess.ID,
			Turn:      (i + 1) / 2,
			Role:      role,
			From:      from,
			Text:      fmt.Sprintf("conv_marker_%02d %s", i, strings.Repeat("payload ", 90)),
		})
		tbMust(t, err)
	}

	const uniqueSummary = "Unique milestone summary payload 9981."
	cpRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
		Topic:   "Dedup Milestone",
		Summary: uniqueSummary,
		Timing:  "now",
	})
	tbMust(t, err)

	_, err = h.HandleInput(context.Background(), "coder", "continue cleanly", SendOptions{Source: "web"})
	tbMust(t, err)

	calls := th.getCalls()
	tbFailIf(t, len(calls) != 1, "expected 1 call, got %d", len(calls))
	p := calls[0].Prompt

	// 1. Compacted block is injected once, and [Previous session handoff note] does NOT duplicate it.
	tbFailIf(t, strings.Count(p, `<pebble_compacted_block id="`+cpRes.Block.ID+`"`) != 1,
		"expected compacted block rendered once, got:\n%s", p)
	tbFailIf(t, strings.Contains(p, "[Previous session handoff note]"),
		"compacted block must not be duplicated via [Previous session handoff note], got:\n%s", p)
	tbFailIf(t, strings.Count(p, uniqueSummary) != 1,
		"expected summary text exactly once (no duplicate injection), got count=%d", strings.Count(p, uniqueSummary))

	// 2. [Recent conversation window] is narrowed: early messages (including #1 anchorFirst) omitted, tail preserved.
	tbFailIf(t, strings.Contains(p, "conv_marker_01") || strings.Contains(p, "conv_marker_06"),
		"narrowed compacted recent window must not re-inject early compacted messages, got:\n%s", p)
	tbFailIf(t, !strings.Contains(p, "conv_marker_12"),
		"narrowed compacted recent window must keep tail continuity message, got:\n%s", p)
	if idx := strings.Index(p, "[Recent conversation window]"); idx >= 0 {
		windowPart := p[idx:]
		if endIdx := strings.Index(windowPart, "\n\ncontinue cleanly"); endIdx > 0 {
			windowPart = windowPart[:endIdx]
		}
		// Must be well below the old 28K default (capped around DefaultCompactedSeedMaxChars=4000 + small wrapper).
		tbFailIf(t, utf8.RuneCountInString(windowPart) > config.DefaultCompactedSeedMaxChars+400,
			"compacted recent window too large: %d runes", utf8.RuneCountInString(windowPart))
	}

	// 3. Explicit custom handoff note on manual RotateSession is still preserved.
	_, err = h.RotateSession("coder", "Custom operator handoff note: check release checklist.", false)
	tbMust(t, err)
	_, err = h.HandleInput(context.Background(), "coder", "start fresh manual rotate", SendOptions{Source: "web"})
	tbMust(t, err)
	calls = th.getCalls()
	tbFailIf(t, len(calls) != 2, "expected 2 calls, got %d", len(calls))
	tbFailIf(t, !strings.Contains(calls[1].Prompt, "[Previous session handoff note]") || !strings.Contains(calls[1].Prompt, "Custom operator handoff note"),
		"expected custom RotateSession handoff note to remain injected, got:\n%s", calls[1].Prompt)
}

// P2-6: Platform compaction doctrine must align with the 3-tier watermark default
// (<65% stages on_cold to keep warm cache, >=65% upgrades to after_turn before 75% hard compact).
func TestCompactContextP2_6_DoctrineAvoidsLowContextHotRotation(t *testing.T) {
	t.Parallel()
	tbFailIf(t, !strings.Contains(pebbleCompactionSystemDoctrine, ">=65%") ||
		!strings.Contains(pebbleCompactionSystemDoctrine, "<65%") ||
		!strings.Contains(pebbleCompactionSystemDoctrine, `timing="on_cold"`) ||
		!strings.Contains(pebbleCompactionSystemDoctrine, `timing="after_turn"`),
		"platform compaction doctrine must document 3-tier watermark default (<65%% on_cold, >=65%% after_turn), got:\n%s", pebbleCompactionSystemDoctrine)
}

// P2-7: after_turn archive cleanup must match timing="now" cleanup (sessionGen bump,
// rotate state, injected project context, in-flight seed context, sessionAllow)
// without cancelling independent background task approvals.
func TestCompactContextP2_7_ArchiveCleanupParityAndApprovalSafety(t *testing.T) {
	t.Parallel()
	turnStarted := make(chan struct{})
	releaseTurn := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(releaseTurn) }) }

	th := &ucBlockingHarness{
		cacheTestHarness: cacheTestHarness{kind: "claude"},
		onRun: func(_ context.Context, _ harness.RunOptions) (*harness.TurnResult, error) {
			close(turnStarted)
			<-releaseTurn
			return &harness.TurnResult{
				BotID: "coder", SessionID: "rt_1", Text: "done",
				Usage: harness.Usage{ContextUsedTokens: 120000, ContextWindowTokens: 200000},
			}, nil
		},
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
	}, nil)
	defer h.Close()
	defer closeRelease()

	// Seed a pending background task approval on the same bot; compaction must NOT cancel it.
	bgAprCh := make(chan harness.PermissionResponse, 1)
	h.approvalsMu.Lock()
	h.approvals["apr_bg_1"] = &pendingApprovalEntry{
		item: PendingApproval{ID: "apr_bg_1", BotID: "coder", TaskID: "tsk_bg_worker"},
		ch:   bgAprCh,
	}
	h.approvalsMu.Unlock()

	h.lanesMu.RLock()
	lane := h.lanes["coder"]
	h.lanesMu.RUnlock()

	doneCh := make(chan error, 1)
	go func() {
		_, runErr := h.HandleInput(context.Background(), "coder", "run long turn", SendOptions{Source: "web"})
		doneCh <- runErr
	}()

	select {
	case <-turnStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn to start")
	}

	// Populate lane per-session state that must be cleaned up on after_turn archive.
	lane.compact.setOnColdHandoffForSession("ses_any", "stale on_cold note")
	lane.setInFlightSeedContext("ses_seed", 12345)
	lane.projCtxMu.Lock()
	lane.lastProjSessID = "ses_proj"
	lane.lastProjTarget = "proj_x"
	lane.projCtxMu.Unlock()
	h.allowlistMu.Lock()
	h.sessionAllow["coder"] = map[string]bool{"bash": true}
	h.allowlistMu.Unlock()

	genBefore := lane.sessionGen.Load()
	_, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
		Topic:   "Cleanup parity",
		Summary: "Testing after_turn cleanup.",
		Timing:  "after_turn",
	})
	tbMust(t, err)

	closeRelease()
	select {
	case runErr := <-doneCh:
		tbMust(t, runErr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn completion")
	}

	tbFailIf(t, lane.sessionGen.Load() <= genBefore, "after_turn archive must bump lane.sessionGen (before=%d after=%d)", genBefore, lane.sessionGen.Load())
	if sid, tok := lane.inFlightSeedSnapshot(); sid != "" || tok != 0 {
		t.Fatalf("after_turn archive must clear inFlightSeedContext, got sid=%q tok=%d", sid, tok)
	}
	lane.compact.mu.Lock()
	leftoverCold := lane.compact.onColdHandoffNote
	lane.compact.mu.Unlock()
	tbFailIf(t, leftoverCold != "", "after_turn archive must clear stale onColdHandoffNote, got %q", leftoverCold)
	lane.projCtxMu.Lock()
	leftoverProj := lane.lastProjSessID
	lane.projCtxMu.Unlock()
	tbFailIf(t, leftoverProj != "", "after_turn archive must clear injected project context, got %q", leftoverProj)
	h.allowlistMu.Lock()
	_, hasAllow := h.sessionAllow["coder"]
	h.allowlistMu.Unlock()
	tbFailIf(t, hasAllow, "after_turn archive must clear sessionAllow")

	// Background task approval must survive after_turn archive AND timing="now" archive.
	select {
	case resp := <-bgAprCh:
		t.Fatalf("after_turn archive must not cancel background task approval, got %+v", resp)
	default:
	}

	_, err = h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
	tbMust(t, err)
	_, err = h.CheckpointSession("coder", "coder", CheckpointSessionInput{
		Topic:   "Now approval safety",
		Summary: "Must not cancel bg approval.",
		Timing:  "now",
	})
	tbMust(t, err)
	select {
	case resp := <-bgAprCh:
		t.Fatalf("timing='now' checkpoint must not cancel background task approval, got %+v", resp)
	default:
	}
	h.approvalsMu.Lock()
	_, stillPending := h.approvals["apr_bg_1"]
	h.approvalsMu.Unlock()
	tbFailIf(t, !stillPending, "expected background task approval apr_bg_1 to remain pending across compaction checkpoints")
}
