package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func boolPtrAC(v bool) *bool { return &v }

func waitForCondition(t *testing.T, timeout time.Duration, fn func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestEffectiveContextWindowTokens(t *testing.T) {
	t.Parallel()
	// Default is 300K even when model reports a 1M hard context limit.
	if got := effectiveContextWindowTokens(nil, 1000000); got != 300000 {
		t.Fatalf("default on 1M model = %d, want 300000", got)
	}
	if got := effectiveContextWindowTokens(nil, 0); got != 300000 {
		t.Fatalf("default on unknown model = %d, want 300000", got)
	}
	// Smaller hard model limit (e.g. 200K) caps the default ceiling downward.
	if got := effectiveContextWindowTokens(nil, 200000); got != 200000 {
		t.Fatalf("default on 200K model = %d, want 200000", got)
	}
	// Explicit user override always wins.
	explicit := &config.SessionContextConfig{ContextWindowTokens: 500000}
	if got := effectiveContextWindowTokens(explicit, 200000); got != 500000 {
		t.Fatalf("explicit 500K override = %d, want 500000", got)
	}
}

func TestAutoCompactQueuesSilentlyAndEmitsDivider(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "Finished refactoring the module.",
				usage: harness.Usage{
					ContextUsedTokens:   232000,
					ContextWindowTokens: 1000000,
					InputTokens:         232000,
					OutputTokens:        1200,
				},
			},
			{
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "Internal compact summary from agy (should stay hidden from user chat).",
				usage: harness.Usage{
					ContextUsedTokens:   48000,
					ContextWindowTokens: 1000000,
					InputTokens:         48000,
					OutputTokens:        600,
				},
			},
		},
	}

	sc := &config.SessionContextConfig{
		AutoCompact:             boolPtrAC(true),
		ContextWindowTokens:     300000,
		AutoCompactThresholdPct: 75, // 225K
		AutoCompactHarnesses:    []string{"agy"},
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"},
	}, sc)
	defer h.Close()

	res, err := h.HandleInput(context.Background(), "coder", "refactor the module", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if res.Text != "Finished refactoring the module." {
		t.Fatalf("unexpected turn 1 text: %q", res.Text)
	}

	// Wait for the queued post-turn /compact job to finish.
	waitForCondition(t, 3*time.Second, func() bool {
		return len(th.getCalls()) >= 2 && func() bool {
			sts, _ := h.Status("coder")
			return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
		}()
	}, "auto_compact turn completion")

	calls := th.getCalls()
	if len(calls) != 2 {
		t.Fatalf("expected 2 harness calls, got %d", len(calls))
	}
	if calls[1].Prompt != "/compact" {
		t.Fatalf("expected 2nd call prompt='/compact', got %q", calls[1].Prompt)
	}
	if calls[1].SessionID != calls[0].SessionID && calls[1].SessionID == "" {
		t.Fatalf("expected /compact to target same runtime session, got %q", calls[1].SessionID)
	}

	// Inspect chat messages: user message + collapsed agent_reply (since no message_user was called) + ONE auto_compact divider.
	// Neither a fake "/compact" user bubble nor the raw compact output should exist in visible chat.
	msgs, err := h.Messages("coder", 50)
	if err != nil {
		t.Fatalf("Messages failed: %v", err)
	}
	var userCount, agentReplyCount, assistantCount, dividerCount int
	var divider state.ChatMessage
	for _, m := range msgs {
		switch m.Role {
		case "user":
			userCount++
			if m.Text == "/compact" {
				t.Fatalf("auto_compact must not insert a visible user '/compact' bubble")
			}
		case "assistant":
			assistantCount++
		case "agent_reply":
			agentReplyCount++
			if m.Text != "Finished refactoring the module." {
				t.Fatalf("auto_compact must not insert raw agent_reply into chat: %q", m.Text)
			}
		case "context_rotation":
			dividerCount++
			divider = m
		}
	}
	if userCount != 1 || assistantCount != 0 || agentReplyCount != 1 || dividerCount != 1 {
		t.Fatalf("expected 1 user, 0 assistant, 1 agent_reply, 1 divider; got user=%d assistant=%d agentReply=%d divider=%d (msgs=%+v)", userCount, assistantCount, agentReplyCount, dividerCount, msgs)
	}
	if divider.Rotation == nil || divider.Rotation.Reason != "auto_compact" ||
		divider.Rotation.PrevContextTokens != 232000 ||
		divider.Rotation.ActualFirstTurnContextTokens != 48000 ||
		divider.Rotation.SavedTokens != 184000 ||
		divider.Rotation.OldSessionID != divider.Rotation.NewSessionID {
		t.Fatalf("unexpected auto_compact divider rotation payload: %+v", divider.Rotation)
	}

	// Verify session state: TurnCount remains 1, LastContextTokens updated to 48000, ContextWindowTokens = 300000.
	sts, err := h.Status("coder")
	if err != nil || len(sts) != 1 || sts[0].Session == nil {
		t.Fatalf("Status failed: %v %+v", err, sts)
	}
	sess := sts[0].Session
	if sess.TurnCount != 1 {
		t.Fatalf("auto_compact should not increment TurnCount: got %d, want 1", sess.TurnCount)
	}
	if sess.LastContextTokens != 48000 || sess.ContextWindowTokens != 300000 || sess.LastContextWindowTokens != 1000000 {
		t.Fatalf("unexpected session token state: %+v", sess)
	}
}

func TestAutoCompactBackfillsDividerOnNextNormalTurn(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "turn 1",
				usage:    harness.Usage{ContextUsedTokens: 240000, ContextWindowTokens: 1000000},
			},
			{
				// /compact reports zero usage -> afterTokens unknown until next normal turn.
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "compacted",
				usage:    harness.Usage{},
			},
			{
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "turn 2",
				usage:    harness.Usage{ContextUsedTokens: 52000, ContextWindowTokens: 1000000},
			},
		},
	}

	sc := &config.SessionContextConfig{
		AutoCompact:             boolPtrAC(true),
		ContextWindowTokens:     300000,
		AutoCompactThresholdPct: 75,
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"},
	}, sc)
	defer h.Close()

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)
	var updatedMu sync.Mutex
	var updatedMsgs []state.ChatMessage
	doneWatch := make(chan struct{})
	go func() {
		defer close(doneWatch)
		for ev := range evCh {
			if ev.Type == "message_updated" {
				if msg, ok := ev.Payload.(state.ChatMessage); ok {
					updatedMu.Lock()
					updatedMsgs = append(updatedMsgs, msg)
					updatedMu.Unlock()
				}
			}
		}
	}()

	if _, err := h.HandleInput(context.Background(), "coder", "hello", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 3*time.Second, func() bool {
		return len(th.getCalls()) >= 2 && func() bool {
			sts, _ := h.Status("coder")
			return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
		}()
	}, "auto_compact with zero usage")

	// Before turn 2, divider has ActualFirstTurnContextTokens == 0.
	msgs, _ := h.Messages("coder", 20)
	var foundPending bool
	for _, m := range msgs {
		if m.Role == "context_rotation" && m.Rotation != nil && m.Rotation.Reason == "auto_compact" {
			if m.Rotation.PrevContextTokens != 240000 || m.Rotation.ActualFirstTurnContextTokens != 0 {
				t.Fatalf("expected pending divider before backfill, got %+v", m.Rotation)
			}
			foundPending = true
		}
	}
	if !foundPending {
		t.Fatalf("missing pending auto_compact divider: %+v", msgs)
	}

	// Next normal turn reports 52K -> backfills divider & broadcasts message_updated.
	if _, err := h.HandleInput(context.Background(), "coder", "follow up", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}

	waitForCondition(t, 2*time.Second, func() bool {
		updatedMu.Lock()
		defer updatedMu.Unlock()
		return len(updatedMsgs) > 0
	}, "message_updated backfill event")

	msgs, _ = h.Messages("coder", 20)
	var backfilled bool
	for _, m := range msgs {
		if m.Role == "context_rotation" && m.Rotation != nil && m.Rotation.Reason == "auto_compact" {
			if m.Rotation.ActualFirstTurnContextTokens != 52000 || m.Rotation.SavedTokens != 188000 {
				t.Fatalf("unexpected backfilled divider: %+v", m.Rotation)
			}
			backfilled = true
		}
	}
	if !backfilled {
		t.Fatal("expected backfilled divider in persisted messages")
	}
	h.Unsubscribe(subID)
	<-doneWatch
}

func TestAutoCompactGuardrailsAndErrorBackoff(t *testing.T) {
	t.Parallel()
	// 1. Default OFF: never triggers even at 90% usage.
	thOff := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{text: "ok", usage: harness.Usage{ContextUsedTokens: 280000, ContextWindowTokens: 300000}},
		},
	}
	hOff, _, _ := newCacheTestHub(t, thOff, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "agy"},
	}, nil)
	defer hOff.Close()
	if _, err := hOff.HandleInput(context.Background(), "coder", "hi", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if len(thOff.getCalls()) != 1 {
		t.Fatalf("autoCompact default OFF must not queue /compact, got %d calls", len(thOff.getCalls()))
	}

	// 2. Non-matching harness (claude when targets=["agy"]): never triggers.
	thClaude := &cacheTestHarness{
		kind: "claude",
		nextSpecs: []cacheTestTurnSpec{
			{text: "ok", usage: harness.Usage{ContextUsedTokens: 280000, ContextWindowTokens: 300000}},
		},
	}
	hClaude, _, _ := newCacheTestHub(t, thClaude, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude"},
	}, &config.SessionContextConfig{AutoCompact: boolPtrAC(true)})
	defer hClaude.Close()
	if _, err := hClaude.HandleInput(context.Background(), "coder", "hi", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if len(thClaude.getCalls()) != 1 {
		t.Fatalf("non-target harness must not queue /compact, got %d calls", len(thClaude.getCalls()))
	}

	// 3. Error on /compact: no error bubble in chat, session intact, backed off on next turn.
	thErr := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{text: "turn 1 ok", usage: harness.Usage{ContextUsedTokens: 250000, ContextWindowTokens: 300000}},
			{err: errors.New("compact unsupported")},
			{text: "turn 2 ok", usage: harness.Usage{ContextUsedTokens: 260000, ContextWindowTokens: 300000}},
		},
	}
	hErr, _, _ := newCacheTestHub(t, thErr, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "agy"},
	}, &config.SessionContextConfig{AutoCompact: boolPtrAC(true), ContextWindowTokens: 300000, AutoCompactThresholdPct: 75})
	defer hErr.Close()

	if _, err := hErr.HandleInput(context.Background(), "coder", "first", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 3*time.Second, func() bool {
		return len(thErr.getCalls()) >= 2 && func() bool {
			sts, _ := hErr.Status("coder")
			return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
		}()
	}, "failed auto_compact completion")

	// Verify no error message leaked into visible chat.
	msgs, _ := hErr.Messages("coder", 20)
	for _, m := range msgs {
		if m.Role == "error" || m.Role == "context_rotation" {
			t.Fatalf("failed auto_compact must not emit error or divider in chat: %+v", m)
		}
	}

	// Next turn stays above threshold, but cooldown/backoff prevents immediate retry loop.
	if _, err := hErr.HandleInput(context.Background(), "coder", "second", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if len(thErr.getCalls()) != 3 {
		t.Fatalf("expected failure backoff to skip immediate /compact retry, got %d calls", len(thErr.getCalls()))
	}
}

func TestAutoCompactZeroAfterTokensClearsContextAndCacheAndBackfillsDB(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "turn 1",
				usage: harness.Usage{
					ContextUsedTokens:   240000,
					ContextWindowTokens: 1000000,
					InputTokens:         240000,
					FirstStep:           &harness.StepUsage{InputTokens: 240000},
				},
			},
			{
				// Summarizer reports its own InputTokens/LastStep, NOT ContextUsedTokens!
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "compacted",
				usage: harness.Usage{
					InputTokens:         190000,
					FirstStep:           &harness.StepUsage{InputTokens: 190000},
					LastStep:            &harness.StepUsage{InputTokens: 190000},
					ContextWindowTokens: 1000000,
				},
			},
			{
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "turn 2",
				usage: harness.Usage{
					ContextUsedTokens:   45000,
					ContextWindowTokens: 1000000,
					InputTokens:         45000,
					FirstStep:           &harness.StepUsage{InputTokens: 45000},
				},
			},
		},
	}

	sc := &config.SessionContextConfig{
		AutoCompact:             boolPtrAC(true),
		AutoCompactThresholdPct: 75,
		AutoCompactHarnesses:    []string{"agy"},
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"},
	}, sc)
	defer h.Close()
	store := h.store

	if _, err := h.HandleInput(context.Background(), "coder", "hello", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 3*time.Second, func() bool {
		return len(th.getCalls()) >= 2 && func() bool {
			sts, _ := h.Status("coder")
			return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
		}()
	}, "auto_compact with summarizer usage")

	// After /compact with ContextUsedTokens == 0, LastContextTokens must be cleared to 0
	// (NOT 190000 summarizer tokens, NOT stale 240000) and LastCacheTouchAt must be cleared.
	rec, ok := store.Get("coder")
	if !ok {
		t.Fatal("missing session record")
	}
	if rec.LastContextTokens != 0 {
		t.Fatalf("expected LastContextTokens cleared to 0 after /compact without ContextUsedTokens, got %d", rec.LastContextTokens)
	}
	if rec.LastCacheTouchAt != "" {
		t.Fatalf("expected LastCacheTouchAt cleared after successful /compact, got %q", rec.LastCacheTouchAt)
	}

	// Next normal turn backfills BOTH messages.rotation_json AND context_rotations atomically.
	if _, err := h.HandleInput(context.Background(), "coder", "next", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	stats, err := store.GetContextStats("coder", 30, 10)
	if err != nil {
		t.Fatalf("GetContextStats failed: %v", err)
	}
	if len(stats.RecentRotations) != 1 {
		t.Fatalf("expected 1 context_rotations row, got %d", len(stats.RecentRotations))
	}
	rot := stats.RecentRotations[0]
	if rot.Reason != "auto_compact" || rot.ActualFirstTurnContextTokens != 45000 || rot.SavedTokens != 195000 || rot.CompletedAt == "" {
		t.Fatalf("expected context_rotations backfilled atomically, got %+v", rot)
	}
	// EmpiricalColdStartBaseTokens must ignore auto_compact rows.
	if base := store.EmpiricalColdStartBaseTokens("coder", "agy"); base != 0 {
		t.Fatalf("EmpiricalColdStartBaseTokens must exclude auto_compact rows, got %d", base)
	}
	// Passive cache learning must NOT record a bogus miss right after compaction.
	if stats.CacheEvalCount != 0 {
		t.Fatalf("expected 0 passive cache evaluations after compaction cleared LastCacheTouchAt, got %d", stats.CacheEvalCount)
	}
}

func TestAutoCompactFailurePreservesCacheTouchAndManualCompactClearsIt(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "turn 1",
				usage: harness.Usage{
					ContextUsedTokens:   250000,
					ContextWindowTokens: 300000,
					InputTokens:         250000,
					FirstStep:           &harness.StepUsage{InputTokens: 250000},
				},
			},
			{
				// Auto-compact fails: LastCacheTouchAt must remain intact!
				err: errors.New("temporary compact failure"),
			},
			{
				// Manual /compact succeeds with summarizer tokens only: clears LastContextTokens and LastCacheTouchAt.
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "Session context compacted.",
				usage: harness.Usage{
					InputTokens:         180000,
					FirstStep:           &harness.StepUsage{InputTokens: 180000},
					LastStep:            &harness.StepUsage{InputTokens: 180000},
					ContextWindowTokens: 300000,
				},
			},
			{
				// Next normal turn after manual /compact must NOT record a passive cache observation.
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "turn 2",
				usage: harness.Usage{
					ContextUsedTokens:   42000,
					ContextWindowTokens: 300000,
					InputTokens:         42000,
					FirstStep:           &harness.StepUsage{InputTokens: 42000},
				},
			},
		},
	}

	sc := &config.SessionContextConfig{
		AutoCompact:             boolPtrAC(true),
		ContextWindowTokens:     300000,
		AutoCompactThresholdPct: 75,
		AutoCompactHarnesses:    []string{"agy"},
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"},
	}, sc)
	defer h.Close()
	store := h.store

	if _, err := h.HandleInput(context.Background(), "coder", "hello", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 3*time.Second, func() bool {
		return len(th.getCalls()) >= 2 && func() bool {
			sts, _ := h.Status("coder")
			return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
		}()
	}, "failed auto_compact completion")

	recAfterFail, ok := store.Get("coder")
	if !ok || recAfterFail.LastCacheTouchAt == "" || recAfterFail.LastContextTokens != 250000 {
		t.Fatalf("failed auto_compact must preserve LastCacheTouchAt and LastContextTokens, got %+v", recAfterFail)
	}

	if _, err := h.HandleInput(context.Background(), "coder", "/compact", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("manual /compact failed: %v", err)
	}
	recAfterManual, ok := store.Get("coder")
	if !ok || recAfterManual.LastCacheTouchAt != "" || recAfterManual.LastContextTokens != 0 {
		t.Fatalf("manual /compact without ContextUsedTokens must clear LastCacheTouchAt and LastContextTokens, got %+v", recAfterManual)
	}

	if _, err := h.HandleInput(context.Background(), "coder", "after manual compact", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("turn after manual /compact failed: %v", err)
	}
	stats, err := store.GetContextStats("coder", 30, 10)
	if err != nil {
		t.Fatalf("GetContextStats failed: %v", err)
	}
	if stats.CacheEvalCount != 0 {
		t.Fatalf("manual /compact must not pollute passive cache observations, got CacheEvalCount=%d", stats.CacheEvalCount)
	}
}

func TestAutoCompactMidFlightResetSkipsCompletionSideEffects(t *testing.T) {
	t.Parallel()
	compactStarted := make(chan struct{})
	releaseCompact := make(chan struct{})
	th := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "turn 1",
				usage:    harness.Usage{ContextUsedTokens: 250000, ContextWindowTokens: 300000},
			},
			{
				provider: "antigravity",
				model:    "gemini-3-pro",
				text:     "compacted late",
				usage:    harness.Usage{ContextUsedTokens: 40000, ContextWindowTokens: 300000},
				onRun: func(harness.RunOptions) {
					close(compactStarted)
					<-releaseCompact
				},
			},
		},
	}

	sc := &config.SessionContextConfig{
		AutoCompact:             boolPtrAC(true),
		ContextWindowTokens:     300000,
		AutoCompactThresholdPct: 75,
		AutoCompactHarnesses:    []string{"agy"},
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"},
	}, sc)
	defer h.Close()
	store := h.store

	if _, err := h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-compactStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for auto_compact to start")
	}

	// Simulate /reset bumping sessionGen and archiving the session while /compact is in flight.
	lane := h.lanes["coder"]
	lane.sessionGen.Add(1)
	if _, _, err := store.Reset("coder"); err != nil {
		t.Fatalf("store.Reset failed: %v", err)
	}
	close(releaseCompact)

	waitForCondition(t, 3*time.Second, func() bool {
		sts, _ := h.Status("coder")
		return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
	}, "mid-flight reset auto_compact exit")

	msgs, _ := h.Messages("coder", 50)
	for _, m := range msgs {
		if m.Role == "context_rotation" {
			t.Fatalf("mid-flight reset auto_compact must not emit divider: %+v", m)
		}
	}
	stats, _ := store.GetContextStats("coder", 30, 10)
	if stats != nil && len(stats.RecentRotations) != 0 {
		t.Fatalf("mid-flight reset auto_compact must not insert context_rotations: %+v", stats.RecentRotations)
	}
}

func TestAutoCompactSkipsAndRejectsUnsupportedHarness(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind:      "dsh",
		noCompact: true,
		nextSpecs: []cacheTestTurnSpec{
			{text: "ok", usage: harness.Usage{ContextUsedTokens: 280000, ContextWindowTokens: 300000}},
		},
	}
	sc := &config.SessionContextConfig{
		AutoCompact:             boolPtrAC(true),
		ContextWindowTokens:     300000,
		AutoCompactThresholdPct: 75,
		AutoCompactHarnesses:    []string{"dsh"},
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "dsh"},
	}, sc)
	defer h.Close()

	if err := h.SetSessionContextConfig(&config.SessionContextConfig{
		AutoCompactHarnesses: []string{"dsh"},
	}); err == nil {
		t.Fatal("expected SetSessionContextConfig to reject unsupported compact harness dsh")
	}
	if _, err := h.UpdateBot("coder", BotUpdate{
		SessionContext: &config.SessionContextConfig{AutoCompactHarnesses: []string{"dsh"}},
	}); err == nil {
		t.Fatal("expected UpdateBot to reject unsupported compact harness dsh")
	}

	// Even if legacy config already listed dsh, runtime must not queue /compact.
	if _, err := h.HandleInput(context.Background(), "coder", "hi", SendOptions{Source: "web"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if len(th.getCalls()) != 1 {
		t.Fatalf("unsupported harness dsh must not queue /compact, got %d calls", len(th.getCalls()))
	}
}
