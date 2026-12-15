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
	tbGotEq(t, effectiveContextWindowTokens(nil, 1000000), 300000, "default on 1M model = %d, want 300000")
	tbGotEq(t, effectiveContextWindowTokens(nil, 0), 300000, "default on unknown model = %d, want 300000")
	tbGotEq(t, effectiveContextWindowTokens(nil, 200000), 200000, "default on 200K model = %d, want 200000")
	explicit := &config.SessionContextConfig{ContextWindowTokens: 500000}
	tbGotEq(t, effectiveContextWindowTokens(explicit, 200000), 500000, "explicit 500K override = %d, want 500000")
}
func TestAutoCompactQueuesSilentlyAndEmitsDivider(t *testing.T) {
	t.Parallel()
	th, sc := &cacheTestHarness{kind: "agy", nextSpecs: []cacheTestTurnSpec{{provider: "antigravity", model: "gemini-3-pro", text: "Finished refactoring the module.", usage: harness.Usage{ContextUsedTokens: 232000, ContextWindowTokens: 1000000, InputTokens: 232000, OutputTokens: 1200}}, {provider: "antigravity", model: "gemini-3-pro", text: "Internal compact summary from agy (should stay hidden from user chat).", usage: harness.Usage{ContextUsedTokens: 48000, ContextWindowTokens: 1000000, InputTokens: 48000, OutputTokens: 600}}}}, &config.SessionContextConfig{AutoCompact: boolPtrAC(true), ContextWindowTokens: 300000, AutoCompactThresholdPct: 75, AutoCompactHarnesses: []string{"agy"}}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"}}, sc)
	defer h.Close()
	res, err := h.HandleInput(context.Background(), "coder", "refactor the module", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	tbFailIf(t, res.Text != "Finished refactoring the module.", "unexpected turn 1 text: %q", res.Text)
	waitForCondition(t, 3*time.Second, func() bool {
		return len(th.getCalls()) >= 2 && func() bool {
			sts, _ := h.Status("coder")
			return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
		}()
	},
		"auto_compact turn completion",
	)
	calls := th.getCalls()
	tbFailIf(t, len(calls) != 2, "expected 2 harness calls, got %d", len(calls))
	tbFailIf(t, calls[1].Prompt != "/compact", "expected 2nd call prompt='/compact', got %q", calls[1].Prompt)
	tbFailIf(t, calls[1].SessionID != calls[0].SessionID && calls[1].SessionID == "", "expected /compact to target same runtime session, got %q", calls[1].SessionID)
	msgs, err := h.Messages("coder", 50)
	tbFailIf(t, err != nil, "Messages failed: %v", err)
	var userCount, agentReplyCount, assistantCount, dividerCount int
	var divider state.ChatMessage
	for _, m := range msgs {
		switch m.Role {
		case "user":
			userCount++
			tbFailIf(t, m.Text == "/compact", "auto_compact must not insert a visible user '/compact' bubble")
		case "assistant":
			assistantCount++
			tbFailIf(t, m.Text != "Finished refactoring the module.", "auto_compact must not insert raw compact output as assistant reply: %q", m.Text)
		case "agent_reply":
			agentReplyCount++
		case "context_rotation":
			dividerCount++
			divider = m
		}
	}
	tbFailIf(t, userCount != 1 || assistantCount != 1 || agentReplyCount != 0 || dividerCount != 1, "expected 1 user, 1 assistant, 0 agent_reply, 1 divider; got user=%d assistant=%d agentReply=%d divider=%d (msgs=%+v)", userCount, assistantCount, agentReplyCount, dividerCount, msgs)
	tbFailIf(t, divider.Rotation == nil || divider.Rotation.Reason != "auto_compact" || divider.Rotation.PrevContextTokens != 232000 || divider.Rotation.ActualFirstTurnContextTokens != 48000 || divider.Rotation.SavedTokens != 184000 || divider.Rotation.OldSessionID != divider.Rotation.NewSessionID, "unexpected auto_compact divider rotation payload: %+v", divider.Rotation)
	sts, err := h.Status("coder")
	tbFailIf(t, err != nil || len(sts) != 1 || sts[0].Session == nil, "Status failed: %v %+v", err, sts)
	sess := sts[0].Session
	tbFailIf(t, sess.TurnCount != 1, "auto_compact should not increment TurnCount: got %d, want 1", sess.TurnCount)
	tbFailIf(t, sess.LastContextTokens != 48000 || sess.ContextWindowTokens != 300000 || sess.LastContextWindowTokens != 1000000, "unexpected session token state: %+v", sess)
}
func TestAutoCompactBackfillsDividerOnNextNormalTurn(t *testing.T) {
	t.Parallel()
	th, sc := &cacheTestHarness{kind: "agy", nextSpecs: []cacheTestTurnSpec{{provider: "antigravity", model: "gemini-3-pro", text: "turn 1", usage: harness.Usage{ContextUsedTokens: 240000, ContextWindowTokens: 1000000}}, {provider: "antigravity", model: "gemini-3-pro", text: "compacted", usage: harness.Usage{}}, {provider: "antigravity", model: "gemini-3-pro", text: "turn 2", usage: harness.Usage{ContextUsedTokens: 52000, ContextWindowTokens: 1000000}}}}, &config.SessionContextConfig{AutoCompact: boolPtrAC(true), ContextWindowTokens: 300000, AutoCompactThresholdPct: 75}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"}}, sc)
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
	tbMust(t, tbDrop1(h.HandleInput(context.Background(), "coder", "hello", SendOptions{Source: "web"})))
	waitForCondition(t, 3*time.Second, func() bool {
		return len(th.getCalls()) >= 2 && func() bool {
			sts, _ := h.Status("coder")
			return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
		}()
	},
		"auto_compact with zero usage",
	)
	msgs, _ := h.Messages("coder", 20)
	var foundPending bool
	for _, m := range msgs {
		if m.Role == "context_rotation" && m.Rotation != nil && m.Rotation.Reason == "auto_compact" {
			tbFailIf(t, m.Rotation.PrevContextTokens != 240000 || m.Rotation.ActualFirstTurnContextTokens != 0, "expected pending divider before backfill, got %+v", m.Rotation)
			foundPending = true
		}
	}
	tbFailIf(t, !foundPending, "missing pending auto_compact divider: %+v", msgs)
	tbMust(t, tbDrop1(h.HandleInput(context.Background(), "coder", "follow up", SendOptions{Source: "web"})))
	waitForCondition(t, 2*time.Second, func() bool {
		updatedMu.Lock()
		defer updatedMu.Unlock()
		return len(updatedMsgs) > 0
	}, "message_updated backfill event")
	msgs, _ = h.Messages("coder", 20)
	var backfilled bool
	for _, m := range msgs {
		if m.Role == "context_rotation" && m.Rotation != nil && m.Rotation.Reason == "auto_compact" {
			tbFailIf(t, m.Rotation.ActualFirstTurnContextTokens != 52000 || m.Rotation.SavedTokens != 188000, "unexpected backfilled divider: %+v", m.Rotation)
			backfilled = true
		}
	}
	tbFailNowIf(t, !backfilled, "expected backfilled divider in persisted messages")
	h.Unsubscribe(subID)
	<-doneWatch
}
func TestAutoCompactGuardrailsAndErrorBackoff(t *testing.T) {
	t.Parallel()
	thOff := &cacheTestHarness{kind: "agy", nextSpecs: []cacheTestTurnSpec{{text: "ok", usage: harness.Usage{ContextUsedTokens: 280000, ContextWindowTokens: 300000}}}}
	hOff, _, _ := newCacheTestHub(t, thOff, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy"}}, nil)
	defer hOff.Close()
	tbMust(t, tbDrop1(hOff.HandleInput(context.Background(), "coder", "hi", SendOptions{Source: "web"})))
	time.Sleep(40 * time.Millisecond)
	tbLazyF(t, len(thOff.getCalls()) != 1, "autoCompact default OFF must not queue /compact, got %d calls", func() []any { return []any{len(thOff.getCalls())} })
	thClaude := &cacheTestHarness{kind: "claude", nextSpecs: []cacheTestTurnSpec{{text: "ok", usage: harness.Usage{ContextUsedTokens: 280000, ContextWindowTokens: 300000}}}}
	hClaude, _, _ := newCacheTestHub(t, thClaude, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude"}}, &config.SessionContextConfig{AutoCompact: boolPtrAC(true)})
	defer hClaude.Close()
	tbMust(t, tbDrop1(hClaude.HandleInput(context.Background(), "coder", "hi", SendOptions{Source: "web"})))
	time.Sleep(40 * time.Millisecond)
	tbLazyF(t, len(thClaude.getCalls()) != 1, "non-target harness must not queue /compact, got %d calls", func() []any { return []any{len(thClaude.getCalls())} })
	thErr := &cacheTestHarness{kind: "agy", nextSpecs: []cacheTestTurnSpec{{text: "turn 1 ok", usage: harness.Usage{ContextUsedTokens: 250000, ContextWindowTokens: 300000}}, {err: errors.New("compact unsupported")}, {text: "turn 2 ok", usage: harness.Usage{ContextUsedTokens: 260000, ContextWindowTokens: 300000}}}}
	hErr, _, _ := newCacheTestHub(t, thErr, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy"}}, &config.SessionContextConfig{AutoCompact: boolPtrAC(true), ContextWindowTokens: 300000, AutoCompactThresholdPct: 75})
	defer hErr.Close()
	tbMust(t, tbDrop1(hErr.HandleInput(context.Background(), "coder", "first", SendOptions{Source: "web"})))
	waitForCondition(t, 3*time.Second, func() bool {
		return len(thErr.getCalls()) >= 2 && func() bool {
			sts, _ := hErr.Status("coder")
			return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
		}()
	},
		"failed auto_compact completion",
	)
	msgs, _ := hErr.Messages("coder", 20)
	for _, m := range msgs {
		tbFailIf(t, m.Role == "error" || m.Role == "context_rotation", "failed auto_compact must not emit error or divider in chat: %+v", m)
	}
	tbMust(t, tbDrop1(hErr.HandleInput(context.Background(), "coder", "second", SendOptions{Source: "web"})))
	time.Sleep(50 * time.Millisecond)
	tbLazyF(t, len(thErr.getCalls()) != 3, "expected failure backoff to skip immediate /compact retry, got %d calls", func() []any { return []any{len(thErr.getCalls())} })
}
func TestAutoCompactZeroAfterTokensClearsContextAndCacheAndBackfillsDB(t *testing.T) {
	t.Parallel()
	th, sc := &cacheTestHarness{kind: "agy", nextSpecs: []cacheTestTurnSpec{{provider: "antigravity", model: "gemini-3-pro", text: "turn 1", usage: harness.Usage{ContextUsedTokens: 240000, ContextWindowTokens: 1000000, InputTokens: 240000, FirstStep: &harness.StepUsage{InputTokens: 240000}}}, {provider: "antigravity", model: "gemini-3-pro", text: "compacted", usage: harness.Usage{InputTokens: 190000, FirstStep: &harness.StepUsage{InputTokens: 190000}, LastStep: &harness.StepUsage{InputTokens: 190000}, ContextWindowTokens: 1000000}}, {provider: "antigravity", model: "gemini-3-pro", text: "turn 2", usage: harness.Usage{ContextUsedTokens: 45000, ContextWindowTokens: 1000000, InputTokens: 45000, FirstStep: &harness.StepUsage{InputTokens: 45000}}}}}, &config.SessionContextConfig{AutoCompact: boolPtrAC(true), AutoCompactThresholdPct: 75, AutoCompactHarnesses: []string{"agy"}}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"}}, sc)
	defer h.Close()
	store := h.store
	tbMust(t, tbDrop1(h.HandleInput(context.Background(), "coder", "hello", SendOptions{Source: "web"})))
	waitForCondition(t, 3*time.Second, func() bool {
		return len(th.getCalls()) >= 2 && func() bool {
			sts, _ := h.Status("coder")
			return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
		}()
	},
		"auto_compact with summarizer usage",
	)
	rec, ok := store.Get("coder")
	tbFailNowIf(t, !ok, "missing session record")
	tbFailIf(t, rec.LastContextTokens != 0, "expected LastContextTokens cleared to 0 after /compact without ContextUsedTokens, got %d", rec.LastContextTokens)
	tbFailIf(t, rec.LastCacheTouchAt != "", "expected LastCacheTouchAt cleared after successful /compact, got %q", rec.LastCacheTouchAt)
	tbMust(t, tbDrop1(h.HandleInput(context.Background(), "coder", "next", SendOptions{Source: "web"})))
	stats := tbVal(store.GetContextStats("coder", 30, 10))(t, "GetContextStats failed: %v")
	tbLazyF(t, len(stats.RecentRotations) != 1, "expected 1 context_rotations row, got %d", func() []any { return []any{len(stats.RecentRotations)} })
	rot := stats.RecentRotations[0]
	tbFailIf(t, rot.Reason != "auto_compact" || rot.ActualFirstTurnContextTokens != 45000 || rot.SavedTokens != 195000 || rot.CompletedAt == "", "expected context_rotations backfilled atomically, got %+v", rot)
	tbGotEq(t, store.EmpiricalColdStartBaseTokens("coder", "agy"), 0, "EmpiricalColdStartBaseTokens must exclude auto_compact rows, got %d")
	tbFailIf(t, stats.CacheEvalCount != 0, "expected 0 passive cache evaluations after compaction cleared LastCacheTouchAt, got %d", stats.CacheEvalCount)
}
func TestAutoCompactFailurePreservesCacheTouchAndManualCompactClearsIt(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{kind: "agy", nextSpecs: []cacheTestTurnSpec{{provider: "antigravity", model: "gemini-3-pro", text: "turn 1", usage: harness.Usage{ContextUsedTokens: 250000, ContextWindowTokens: 300000, InputTokens: 250000, FirstStep: &harness.StepUsage{InputTokens: 250000}}}, {err: errors.New("temporary compact failure")}, {provider: "antigravity", model: "gemini-3-pro", text: "Session context compacted.", usage: harness.Usage{InputTokens: 180000, FirstStep: &harness.StepUsage{InputTokens: 180000}, LastStep: &harness.StepUsage{InputTokens: 180000}, ContextWindowTokens: 300000}}, {provider: "antigravity", model: "gemini-3-pro", text: "turn 2", usage: harness.Usage{ContextUsedTokens: 42000, ContextWindowTokens: 300000, InputTokens: 42000, FirstStep: &harness.StepUsage{InputTokens: 42000}}}}}
	sc := &config.SessionContextConfig{AutoCompact: boolPtrAC(true), ContextWindowTokens: 300000, AutoCompactThresholdPct: 75, AutoCompactHarnesses: []string{"agy"}}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"}}, sc)
	defer h.Close()
	store := h.store
	tbMust(t, tbDrop1(h.HandleInput(context.Background(), "coder", "hello", SendOptions{Source: "web"})))
	waitForCondition(t, 3*time.Second, func() bool {
		return len(th.getCalls()) >= 2 && func() bool {
			sts, _ := h.Status("coder")
			return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
		}()
	},
		"failed auto_compact completion",
	)
	recAfterFail, ok := store.Get("coder")
	tbFailIf(t, !ok || recAfterFail.LastCacheTouchAt == "" || recAfterFail.LastContextTokens != 250000, "failed auto_compact must preserve LastCacheTouchAt and LastContextTokens, got %+v", recAfterFail)
	tbMustf(t, tbDrop1(h.HandleInput(context.Background(), "coder", "/compact", SendOptions{Source: "web"})), "manual /compact failed: %v")
	if recAfterManual, ok := store.Get("coder"); !ok || recAfterManual.LastCacheTouchAt != "" || recAfterManual.LastContextTokens != 0 {
		t.Fatalf("manual /compact without ContextUsedTokens must clear LastCacheTouchAt and LastContextTokens, got %+v", recAfterManual)
	}
	tbMustf(t, tbDrop1(h.HandleInput(context.Background(), "coder", "after manual compact", SendOptions{Source: "web"})), "turn after manual /compact failed: %v")
	stats := tbVal(store.GetContextStats("coder", 30, 10))(t, "GetContextStats failed: %v")
	tbFailIf(t, stats.CacheEvalCount != 0, "manual /compact must not pollute passive cache observations, got CacheEvalCount=%d", stats.CacheEvalCount)
}
func TestAutoCompactMidFlightResetSkipsCompletionSideEffects(t *testing.T) {
	t.Parallel()
	compactStarted, releaseCompact := make(chan struct{}), make(chan struct{})
	th := &cacheTestHarness{
		kind: "agy",
		nextSpecs: []cacheTestTurnSpec{
			{provider: "antigravity", model: "gemini-3-pro", text: "turn 1", usage: harness.Usage{ContextUsedTokens: 250000, ContextWindowTokens: 300000}},
			{
				provider: "antigravity", model: "gemini-3-pro", text: "compacted late", usage: harness.Usage{ContextUsedTokens: 40000, ContextWindowTokens: 300000},
				onRun: func(harness.RunOptions) {
					close(compactStarted)
					<-releaseCompact
				},
			},
		},
	}
	sc := &config.SessionContextConfig{AutoCompact: boolPtrAC(true), ContextWindowTokens: 300000, AutoCompactThresholdPct: 75, AutoCompactHarnesses: []string{"agy"}}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"}}, sc)
	defer h.Close()
	store := h.store
	tbMust(t, tbDrop1(h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"})))
	select {
	case <-compactStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for auto_compact to start")
	}
	lane := h.lanes["coder"]
	lane.sessionGen.Add(1)
	tbMustf(t, tbDrop2(store.Reset("coder")), "store.Reset failed: %v")
	close(releaseCompact)
	waitForCondition(t, 3*time.Second, func() bool {
		sts, _ := h.Status("coder")
		return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
	}, "mid-flight reset auto_compact exit")
	msgs, _ := h.Messages("coder", 50)
	for _, m := range msgs {
		tbFailIf(t, m.Role == "context_rotation", "mid-flight reset auto_compact must not emit divider: %+v", m)
	}
	if stats, _ := store.GetContextStats("coder", 30, 10); stats != nil && len(stats.RecentRotations) != 0 {
		t.Fatalf("mid-flight reset auto_compact must not insert context_rotations: %+v", stats.RecentRotations)
	}
}
func TestAutoCompactSkipsAndRejectsUnsupportedHarness(t *testing.T) {
	t.Parallel()
	th, sc := &cacheTestHarness{kind: "dsh", noCompact: true, nextSpecs: []cacheTestTurnSpec{{text: "ok", usage: harness.Usage{ContextUsedTokens: 280000, ContextWindowTokens: 300000}}}}, &config.SessionContextConfig{AutoCompact: boolPtrAC(true), ContextWindowTokens: 300000, AutoCompactThresholdPct: 75, AutoCompactHarnesses: []string{"dsh"}}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "dsh"}}, sc)
	defer h.Close()
	tbFailNowIf(t, h.SetSessionContextConfig(&config.SessionContextConfig{AutoCompactHarnesses: []string{"dsh"}}) == nil, "expected SetSessionContextConfig to reject unsupported compact harness dsh")
	tbFailNowIf(t, tbDrop1(h.UpdateBot("coder", BotUpdate{SessionContext: &config.SessionContextConfig{AutoCompactHarnesses: []string{"dsh"}}})) == nil, "expected UpdateBot to reject unsupported compact harness dsh")
	tbMust(t, tbDrop1(h.HandleInput(context.Background(), "coder", "hi", SendOptions{Source: "web"})))
	time.Sleep(50 * time.Millisecond)
	tbLazyF(t, len(th.getCalls()) != 1, "unsupported harness dsh must not queue /compact, got %d calls", func() []any { return []any{len(th.getCalls())} })
}
