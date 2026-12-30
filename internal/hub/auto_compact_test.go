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
	tbGotEq(t, effectiveContextWindowTokens(nil, 1000000), 200000, "default on 1M model = %d, want 200000")
	tbGotEq(t, effectiveContextWindowTokens(nil, 0), 200000, "default on unknown model = %d, want 200000")
	tbGotEq(t, effectiveContextWindowTokens(nil, 200000), 200000, "default on 200K model = %d, want 200000")
	explicit := &config.SessionContextConfig{ContextWindowTokens: 500000}
	tbGotEq(t, effectiveContextWindowTokens(explicit, 200000), 200000, "explicit 500K capped by 200K model = %d, want 200000")
	tbGotEq(t, effectiveContextWindowTokens(explicit, 1000000), 500000, "explicit 500K on 1M model = %d, want 500000")
	tbGotEq(t, effectiveContextWindowTokensForModel(nil, "gemini-3-pro", 0), 200000, "gemini-3-pro default cap = %d, want 200000")
	tbGotEq(t, effectiveContextWindowTokensForModel(nil, "claude-opus-4-6[1m]", 0), 200000, "claude 1m default cap = %d, want 200000")
	tbGotEq(t, effectiveContextWindowTokensForModel(nil, "claude-sonnet-4-6", 0), 200000, "claude-sonnet-4-6 window = %d, want 200000")
	tbGotEq(t, effectiveContextWindowTokensForModel(nil, "gpt-5.4", 0), 200000, "gpt-5.4 window = %d, want 200000")
	tbGotEq(t, effectiveContextWindowTokensForModel(nil, "deepseek-chat", 0), 128000, "deepseek-chat window = %d, want 128000")
	tbGotEq(t, effectiveContextWindowTokensForModel(explicit, "deepseek-chat", 0), 128000, "deepseek-chat never exceeds 128K even with 500K cap = %d, want 128000")
	smallCap := &config.SessionContextConfig{ContextWindowTokens: 100000}
	tbGotEq(t, effectiveContextWindowTokensForModel(smallCap, "deepseek-chat", 0), 100000, "explicit 100K cap below 128K model = %d, want 100000")
	// Long-context pricing cliff caps auto-compact threshold strictly below the cliff (90K for Haiku 5.5's 100K cliff).
	tbGotEq(t, effectiveAutoCompactThresholdTokens(200000, 75, "claude-haiku-5.5"), 90000, "haiku 5.5 200K*75%% capped at 90K = %d, want 90000")
	tbGotEq(t, effectiveAutoCompactThresholdTokens(200000, 75, "haiku"), 90000, "haiku alias 200K*75%% capped at 90K = %d, want 90000")
	tbGotEq(t, effectiveAutoCompactThresholdTokens(200000, 40, "claude-haiku-5.5"), 80000, "haiku 5.5 200K*40%% below cliff stays 80K = %d, want 80000")
	tbGotEq(t, effectiveAutoCompactThresholdTokens(200000, 75, "claude-sonnet-5.5"), 150000, "sonnet 5.5 has no cliff = %d, want 150000")
}
func TestContextPolicyColdTurnAndRetiredWarmRotation(t *testing.T) {
	t.Parallel()
	tbFailIf(t, !isRetiredWarmRotationReason("warm_bloat_cost"), "expected warm_bloat_cost to be retired")
	tbFailIf(t, isRetiredWarmRotationReason("cache_expired"), "cache_expired should not be retired")

	// Warm turn (< 45 min idle) never triggers L2 cold-turn compaction.
	warm := evaluateColdTurnOpportunisticCompaction(coldTurnPolicyInput{IdleSec: 1200, PrevContextTokens: 150000})
	tbFailIf(t, warm.IsCold || warm.ShouldCompactRotate, "warm turn must not trigger L2 cold compaction: %+v", warm)

	// Cold turn (45+ min idle) below 100K tokens does not rotate.
	coldSmall := evaluateColdTurnOpportunisticCompaction(coldTurnPolicyInput{IdleSec: 2700, PrevContextTokens: 80000})
	tbFailIf(t, !coldSmall.IsCold || coldSmall.ShouldCompactRotate, "cold turn < 100K must not rotate: %+v", coldSmall)

	// Cold turn (45+ min idle) >= 100K tokens triggers cold_turn_compact.
	coldBig := evaluateColdTurnOpportunisticCompaction(coldTurnPolicyInput{IdleSec: 2700, PrevContextTokens: 110000})
	tbFailIf(t, !coldBig.IsCold || !coldBig.ShouldCompactRotate || coldBig.Reason != "cold_turn_compact", "expected cold_turn_compact: %+v", coldBig)

	// Already rotating suppresses duplicate cold rotation.
	already := evaluateColdTurnOpportunisticCompaction(coldTurnPolicyInput{IdleSec: 3600, PrevContextTokens: 150000, AlreadyRotating: true})
	tbFailIf(t, !already.IsCold || already.ShouldCompactRotate, "already rotating must suppress duplicate cold compaction: %+v", already)

	// Model switch and stale remote owner classify as cold.
	ms := evaluateColdTurnOpportunisticCompaction(coldTurnPolicyInput{ModelSwitchForceFresh: true, PrevContextTokens: 120000})
	tbFailIf(t, !ms.IsCold || !ms.ShouldCompactRotate || ms.Reason != "model_switched", "expected model_switched cold policy: %+v", ms)
	ch := evaluateColdTurnOpportunisticCompaction(coldTurnPolicyInput{StaleRemoteOwner: true, PrevContextTokens: 120000})
	tbFailIf(t, !ch.IsCold || !ch.ShouldCompactRotate || ch.Reason != "cross_host_superseded", "expected cross_host_superseded cold policy: %+v", ch)
}
func TestAutoCompactQueuesSilentlyAndEmitsDivider(t *testing.T) {
	t.Parallel()
	th, sc := &cacheTestHarness{kind: "agy", nextSpecs: []cacheTestTurnSpec{{provider: "antigravity", model: "gemini-3-pro", text: "Finished refactoring the module.", usage: harness.Usage{ContextUsedTokens: 232000, ContextWindowTokens: 1000000, InputTokens: 232000, OutputTokens: 1200}}, {provider: "antigravity", model: "gemini-3-pro", text: "Internal compact summary from agy (should stay hidden from user chat).", usage: harness.Usage{ContextUsedTokens: 48000, ContextWindowTokens: 1000000, InputTokens: 48000, OutputTokens: 600}}}}, &config.SessionContextConfig{ContextWindowTokens: 300000, AutoCompactThresholdPct: 75}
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
	th, sc := &cacheTestHarness{kind: "agy", nextSpecs: []cacheTestTurnSpec{{provider: "antigravity", model: "gemini-3-pro", text: "turn 1", usage: harness.Usage{ContextUsedTokens: 240000, ContextWindowTokens: 1000000}}, {provider: "antigravity", model: "gemini-3-pro", text: "compacted", usage: harness.Usage{}}, {provider: "antigravity", model: "gemini-3-pro", text: "turn 2", usage: harness.Usage{ContextUsedTokens: 52000, ContextWindowTokens: 1000000}}}}, &config.SessionContextConfig{ContextWindowTokens: 300000, AutoCompactThresholdPct: 75}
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
	thDefault := &cacheTestHarness{kind: "agy", nextSpecs: []cacheTestTurnSpec{{text: "ok", usage: harness.Usage{ContextUsedTokens: 160000, ContextWindowTokens: 1000000}}, {text: "compacted", usage: harness.Usage{ContextUsedTokens: 40000, ContextWindowTokens: 1000000}}}}
	hDefault, _, _ := newCacheTestHub(t, thDefault, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy", Model: "gemini-3-pro"}}, nil)
	defer hDefault.Close()
	tbMust(t, tbDrop1(hDefault.HandleInput(context.Background(), "coder", "hi", SendOptions{Source: "web"})))
	waitForCondition(t, 3*time.Second, func() bool {
		return len(thDefault.getCalls()) >= 2 && func() bool {
			sts, _ := hDefault.Status("coder")
			return len(sts) == 1 && !sts[0].Busy && !sts[0].Compacting && sts[0].Queued == 0
		}()
	}, "default-on auto_compact for non-native harness")
	if calls := thDefault.getCalls(); calls[1].Prompt != "/compact" || calls[0].ContextWindowTokens != 200000 || calls[0].AutoCompactThresholdPct != 75 {
		t.Fatalf("unexpected default auto_compact calls: %+v", calls)
	}
	thNative := &cacheTestHarness{kind: "codex", nativeAutoCompact: true, nextSpecs: []cacheTestTurnSpec{{text: "ok", usage: harness.Usage{ContextUsedTokens: 160000, ContextWindowTokens: 1000000}}}}
	hNative, _, _ := newCacheTestHub(t, thNative, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "codex", Model: "gemini-3-pro"}}, nil)
	defer hNative.Close()
	tbMust(t, tbDrop1(hNative.HandleInput(context.Background(), "coder", "hi", SendOptions{Source: "web"})))
	time.Sleep(40 * time.Millisecond)
	nativeCalls := thNative.getCalls()
	tbLazyF(t, len(nativeCalls) != 1, "native auto-compact harness must not queue fallback /compact, got %d calls", func() []any { return []any{len(nativeCalls)} })
	tbFailIf(t, nativeCalls[0].ContextWindowTokens != 200000 || nativeCalls[0].AutoCompactThresholdPct != 75, "expected context window and threshold passed through to native harness, got %+v", nativeCalls[0])
	thErr := &cacheTestHarness{kind: "agy", nextSpecs: []cacheTestTurnSpec{{text: "turn 1 ok", usage: harness.Usage{ContextUsedTokens: 250000, ContextWindowTokens: 300000}}, {err: errors.New("compact unsupported")}, {text: "turn 2 ok", usage: harness.Usage{ContextUsedTokens: 260000, ContextWindowTokens: 300000}}}}
	hErr, _, _ := newCacheTestHub(t, thErr, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "agy"}}, &config.SessionContextConfig{ContextWindowTokens: 300000, AutoCompactThresholdPct: 75})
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
	th, sc := &cacheTestHarness{kind: "agy", nextSpecs: []cacheTestTurnSpec{{provider: "antigravity", model: "gemini-3-pro", text: "turn 1", usage: harness.Usage{ContextUsedTokens: 240000, ContextWindowTokens: 1000000, InputTokens: 240000, FirstStep: &harness.StepUsage{InputTokens: 240000}}}, {provider: "antigravity", model: "gemini-3-pro", text: "compacted", usage: harness.Usage{InputTokens: 190000, FirstStep: &harness.StepUsage{InputTokens: 190000}, LastStep: &harness.StepUsage{InputTokens: 190000}, ContextWindowTokens: 1000000}}, {provider: "antigravity", model: "gemini-3-pro", text: "turn 2", usage: harness.Usage{ContextUsedTokens: 45000, ContextWindowTokens: 1000000, InputTokens: 45000, FirstStep: &harness.StepUsage{InputTokens: 45000}}}}}, &config.SessionContextConfig{ContextWindowTokens: 300000, AutoCompactThresholdPct: 75}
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
	sc := &config.SessionContextConfig{ContextWindowTokens: 300000, AutoCompactThresholdPct: 75}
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
	sc := &config.SessionContextConfig{ContextWindowTokens: 300000, AutoCompactThresholdPct: 75}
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
func TestAutoCompactUnsupportedHarnessFallsBackToSafeRotation(t *testing.T) {
	t.Parallel()
	th, sc := &cacheTestHarness{kind: "dsh", noCompact: true, nextSpecs: []cacheTestTurnSpec{{text: "turn 1 ok", usage: harness.Usage{ContextUsedTokens: 310000, ContextWindowTokens: 400000}}, {text: "turn 2 ok", usage: harness.Usage{ContextUsedTokens: 12000, ContextWindowTokens: 400000}}}}, &config.SessionContextConfig{AutoRotate: boolPtrAC(false), ContextWindowTokens: 400000, AutoCompactThresholdPct: 75}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "dsh"}}, sc)
	defer h.Close()
	tbMust(t, tbDrop1(h.HandleInput(context.Background(), "coder", "first", SendOptions{Source: "web"})))
	time.Sleep(50 * time.Millisecond)
	tbLazyF(t, len(th.getCalls()) != 1, "unsupported harness dsh must not queue /compact, got %d calls", func() []any { return []any{len(th.getCalls())} })
	tbMust(t, tbDrop1(h.HandleInput(context.Background(), "coder", "second", SendOptions{Source: "web"})))
	calls := th.getCalls()
	tbFailIf(t, len(calls) != 2, "expected 2 calls, got %d", len(calls))
	tbFailIf(t, calls[1].SessionID != "", "expected context_limit_fallback to start fresh runtime session, got %q", calls[1].SessionID)
	stats, err := h.store.GetContextStats("coder", 30, 10)
	tbFailIf(t, err != nil || len(stats.RecentRotations) != 1 || stats.RecentRotations[0].Reason != "context_limit_fallback", "expected context_limit_fallback rotation record, got err=%v stats=%+v", err, stats)
}

func TestMaybeEnqueueAutoCompact_ResolvedModelFallback(t *testing.T) {
	t.Parallel()
	reg := harness.NewRegistry()
	reg.Register(&cacheTestHarness{kind: "agy"})
	h := &Hub{registry: reg}
	sc := &config.SessionContextConfig{ContextWindowTokens: 200000, AutoCompactThresholdPct: 75}

	tests := []struct {
		name          string
		botModel      string
		resolvedModel string
		want          bool
	}{
		{
			name:          "empty bot model falls back to resolved haiku cliff",
			botModel:      "",
			resolvedModel: "claude-haiku-5.5",
			want:          true,
		},
		{
			name:          "empty bot and resolved model uses raw 150K threshold",
			botModel:      "",
			resolvedModel: "",
			want:          false,
		},
		{
			name:          "sonnet has no cliff and stays below 150K threshold",
			botModel:      "claude-sonnet-5.5",
			resolvedModel: "claude-sonnet-5.5",
			want:          false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lane := &botLane{wakeCh: make(chan struct{}, 1)}
			bot := config.BotConfig{ID: "coder", Harness: "agy", Model: tc.botModel}
			got := h.maybeEnqueueAutoCompact(lane, bot, sc, "sess-1", "rt-1", 1, 95000, 200000, false, false, tc.resolvedModel)
			tbFailIf(t, got != tc.want, "maybeEnqueueAutoCompact(bot.Model=%q, resolvedModel=%q) = %v, want %v", tc.botModel, tc.resolvedModel, got, tc.want)
			if tc.want {
				tbGotEq(t, lane.queued.Load(), int64(1), "expected 1 queued auto-compact job, got %d")
			} else {
				tbGotEq(t, lane.queued.Load(), int64(0), "expected 0 queued auto-compact jobs, got %d")
			}
		})
	}
}
