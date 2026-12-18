package hub

import (
	"bot-hub/internal/cachewindow"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestFix1_ReattachPreservesInFlightColdAndRotationMeta verifies Fix #1:
// botInFlightMeta persists RotatedPrevSessionID, RotatedPrevTurns, CrossHostSuperseded,
// PendingColdReason, and HandoffKind across Hub restart reattach.
func TestFix1_ReattachPreservesInFlightColdAndRotationMeta(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "state", "sessions.json")
	runnerDir := filepath.Join(tmp, "runner")

	started := make(chan struct{})
	allowFinish := make(chan struct{})
	rh := &recoveryTestHarness{
		kind: "reattachcold",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			close(started)
			select {
			case <-allowFinish:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt-reattached-1",
				Provider:  "anthropic",
				Model:     "claude-sonnet-4-5",
				Text:      "reattached reply",
				Usage: harness.Usage{
					ContextUsedTokens: 20000,
					InputTokens:       2000,
					CacheWriteTokens:  18000,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 18000},
				},
			}, nil
		},
	}

	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	srv, err := runnerd.NewServer(runnerd.ServerOptions{StateDir: runnerDir, Version: "0.2.52", Commit: "abc111", Registry: runnerReg})
	tbFailIf(t, err != nil, "NewServer: %v", err)
	srvCtx, srvCancel := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(srvCtx) }()
	defer func() {
		srvCancel()
		srv.Close()
		<-srvDone
	}()
	meta := srv.Meta()

	newHub := func() (*Hub, *state.Store) {
		st, err := state.NewStore(stateFile)
		tbFailIf(t, err != nil, "NewStore: %v", err)
		reg := harness.NewRegistry()
		reg.Register(rh)
		cfg := &config.HubConfig{
			ProjectRoot: tmp,
			SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:   stateFile,
			Bots: []config.BotConfig{{
				ID:        "predator",
				Name:      "Predator",
				Workspace: filepath.Join(tmp, "workspaces", "predator"),
				Harness:   rh.Kind(),
				Model:     "claude-sonnet-4-5",
			}},
		}
		rc := runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerDir, MetaOverride: &meta})
		h := NewWithOptions(cfg, st, nil, reg, HubOptions{RunnerClient: rc})
		h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
		return h, st
	}

	// Seed an active session with a PendingColdReason before starting the turn.
	stInit, err := state.NewStore(stateFile)
	tbFailIf(t, err != nil, "NewStore init: %v", err)
	sess, err := stInit.EnsureActiveSession("predator", rh.Kind(), "claude-sonnet-4-5")
	tbFailIf(t, err != nil, "EnsureActiveSession: %v", err)
	tbMust(t, stInit.SetPendingColdReason("predator", sess.ID, state.ColdReasonAutoCompacted))
	_ = stInit.Close()

	h1, st1 := newHub()
	_, err = h1.SendAsync("predator", "continue work", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "SendAsync: %v", err)
	<-started
	time.Sleep(40 * time.Millisecond)

	// Verify PendingColdReason was persisted in inflight_runs.meta_json.
	rows, err := st1.ListRunningInFlightRuns()
	tbFailIf(t, err != nil || len(rows) != 1, "expected 1 running inflight row, got %d err=%v", len(rows), err)
	tbFailIf(t, !strings.Contains(rows[0].MetaJSON, string(state.ColdReasonAutoCompacted)), "expected PendingColdReason in meta_json, got %s", rows[0].MetaJSON)

	h1.Close()
	_ = st1.Close()
	close(allowFinish)
	time.Sleep(50 * time.Millisecond)

	h2, st2 := newHub()
	defer func() {
		h2.Close()
		_ = st2.Close()
	}()

	waitUntil(t, 5*time.Second, "reattached turn commits assistant reply", func() bool {
		msgs, err := st2.ListMessages("predator", 20)
		if err != nil {
			return false
		}
		for _, m := range msgs {
			if m.Role == "assistant" && strings.Contains(m.Text, "reattached reply") {
				return true
			}
		}
		return false
	})

	msgs, err := st2.ListMessages("predator", 20)
	tbMust(t, err)
	var assistant *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "assistant" && strings.Contains(msgs[i].Text, "reattached reply") {
			assistant = &msgs[i]
			break
		}
	}
	tbFailIf(t, assistant == nil, "assistant message not found")
	tbGotEq(t, assistant.ColdReason, state.ColdReasonAutoCompacted, "reattached coldReason = %q, want %q")

	// Also verify serializeBotInFlightRun preserves all 5 meta fields cleanly.
	ser := serializeBotInFlightRun("run-1", config.BotConfig{ID: "b1", Harness: "claude"}, "ses-2", "", 1, "u1", "hi", nil, SendOptions{}, true, 0, botInFlightMeta{
		ScopedTokenHash:      "tokhash",
		RotatedPrevSessionID: "ses-1",
		RotatedPrevTurns:     5,
		CrossHostSuperseded:  true,
		PendingColdReason:    state.ColdReasonAutoCompacted,
		HandoffKind:          handoffSeed.String(),
	})
	for _, want := range []string{"tokhash", "ses-1", `"rotatedPrevTurns":5`, `"crossHostSuperseded":true`, "auto_compacted", `"handoffKind":"seed"`} {
		tbFailIf(t, !strings.Contains(ser.MetaJSON, want), "MetaJSON missing %s: %s", want, ser.MetaJSON)
	}
}

// TestFix2_NoReplyInternalAuditZerosUsageWhenAssistantMetaUpdated verifies Fix #2:
// when updateTurnMeta != nil, the trailing NO_REPLY internal audit message zeros
// token/cost/CacheHitRate/ColdReason fields so messages-based metrics are not double-counted.
func TestFix2_NoReplyInternalAuditZerosUsageWhenAssistantMetaUpdated(t *testing.T) {
	t.Parallel()
	var hubRef *Hub
	th := &cacheTestHarness{
		kind: "claude",
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "NO_REPLY",
				usage: harness.Usage{
					ContextUsedTokens: 30000,
					InputTokens:       2000,
					OutputTokens:      300,
					CacheWriteTokens:  28000,
					CostUSD:           0.12,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 28000},
				},
				onRun: func(opts harness.RunOptions) {
					_, _ = hubRef.SendOutboundMessage("coder", "Already replied via tool.", nil)
				},
			},
		},
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, nil)
	hubRef = h

	_, err := h.HandleInput(context.Background(), "coder", "do task", SendOptions{Source: "web"})
	tbFailIf(t, err != nil, "HandleInput failed: %v", err)

	msgs, err := h.store.ListMessages("coder", 20)
	tbMust(t, err)
	var assistantMsg *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "assistant" && strings.Contains(msgs[i].Text, "Already replied via tool.") {
			assistantMsg = &msgs[i]
		}
	}
	tbFailIf(t, assistantMsg == nil, "expected assistant message")

	// Assistant message carries the turn usage, cache hit rate, and cold reason.
	tbFailIf(t, assistantMsg.InputTokens != 2000 || assistantMsg.CacheWriteTokens != 28000, "assistant tokens mismatch: %+v", assistantMsg)
	tbFailIf(t, assistantMsg.CacheHitRate == nil, "assistant CacheHitRate should be set")
	tbGotEq(t, assistantMsg.ColdReason, state.ColdReasonNewSession, "assistant ColdReason = %q, want %q")

	// Verify the NO_REPLY internal audit row in the messages table zeroed out usage/hit-rate/cold-reason.
	db, err := sql.Open("sqlite", h.store.DBPath())
	tbMust(t, err)
	defer db.Close()
	var (
		inTok, outTok, cacheRead, cacheWrite, ctxTok, firstCtx int
		costUSD                                                float64
		hitRate                                                sql.NullFloat64
		coldReason                                             string
	)
	err = db.QueryRow(`
		SELECT input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, context_tokens, first_step_context_tokens, cost_usd, cache_hit_rate, cold_reason
		FROM messages
		WHERE bot_id = 'coder' AND role = 'internal' AND TRIM(text) = 'NO_REPLY'
		LIMIT 1
	`).Scan(&inTok, &outTok, &cacheRead, &cacheWrite, &ctxTok, &firstCtx, &costUSD, &hitRate, &coldReason)
	tbFailIf(t, err != nil, "expected NO_REPLY internal row in messages table: %v", err)
	tbFailIf(t, inTok != 0 || outTok != 0 || cacheRead != 0 || cacheWrite != 0 || ctxTok != 0 || firstCtx != 0 || costUSD != 0,
		"NO_REPLY internal message must zero token/cost fields, got in=%d out=%d cr=%d cw=%d ctx=%d first=%d cost=%f", inTok, outTok, cacheRead, cacheWrite, ctxTok, firstCtx, costUSD)
	tbFailIf(t, hitRate.Valid && hitRate.Float64 >= 0, "NO_REPLY internal cache_hit_rate must be unset (-1/NULL), got %+v", hitRate)
	tbGotEq(t, coldReason, "", "NO_REPLY internal cold_reason = %q, want empty")
}

// TestFix3a_HubStartupRecomputesPollutedCacheWindowProfiles verifies Fix #3a:
// Hub startup recomputes cache_window_profiles from existing cache_window_observations,
// healing profiles previously polluted by <60s implicit misses.
func TestFix3a_HubStartupRecomputesPollutedCacheWindowProfiles(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "sessions.json")
	st, err := state.NewStore(stateFile)
	tbFailIf(t, err != nil, "NewStore: %v", err)

	target := cachewindow.NormalizeTarget("opencode", "openai", "gpt-5.4", "")
	now := time.Now().UTC()
	// Seed a polluted profile (estimated_ttl_sec=20 from historical <60s implicit misses).
	tbMust(t, st.UpsertCacheWindowProfile(state.CacheWindowProfile{
		ProfileKey:      target.Key(),
		Harness:         target.Harness,
		Provider:        target.Provider,
		Model:           target.Model,
		Status:          cachewindow.StatusLearning,
		LowerBoundSec:   0,
		UpperBoundSec:   20,
		EstimatedTTLSec: 20,
		Confidence:      0.5,
		SampleCount:     3,
		UpdatedAt:       now.Add(-time.Hour).Format(time.RFC3339),
	}))
	// Seed observations: two <60s passive misses (which RecomputeProfileForTarget filters for implicit targets)
	// plus valid hits at 120s and 300s.
	for _, obs := range []state.CacheWindowObservation{
		{ProfileKey: target.Key(), Harness: target.Harness, Provider: target.Provider, Model: target.Model, Source: cachewindow.SourcePassive, SessionID: "s1", IdleSec: 20, Hit: false, ContextTokens: 20000, CreatedAt: now.Add(-10 * time.Minute).Format(time.RFC3339Nano)},
		{ProfileKey: target.Key(), Harness: target.Harness, Provider: target.Provider, Model: target.Model, Source: cachewindow.SourcePassive, SessionID: "s2", IdleSec: 25, Hit: false, ContextTokens: 20000, CreatedAt: now.Add(-9 * time.Minute).Format(time.RFC3339Nano)},
		{ProfileKey: target.Key(), Harness: target.Harness, Provider: target.Provider, Model: target.Model, Source: cachewindow.SourcePassive, SessionID: "s3", IdleSec: 120, Hit: true, ContextTokens: 20000, CacheReadTokens: 18000, CreatedAt: now.Add(-8 * time.Minute).Format(time.RFC3339Nano)},
		{ProfileKey: target.Key(), Harness: target.Harness, Provider: target.Provider, Model: target.Model, Source: cachewindow.SourcePassive, SessionID: "s4", IdleSec: 300, Hit: true, ContextTokens: 20000, CacheReadTokens: 18000, CreatedAt: now.Add(-7 * time.Minute).Format(time.RFC3339Nano)},
	} {
		_, err := st.AppendCacheWindowObservation(obs)
		tbMust(t, err)
	}

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   stateFile,
		Bots:        []config.BotConfig{{ID: "bot1", Name: "Bot1", Harness: "opencode", Model: "openai/gpt-5.4"}},
	}
	reg := harness.NewRegistry()
	reg.Register(&cacheTestHarness{kind: "opencode"})
	h := NewWithOptions(cfg, st, nil, reg, HubOptions{DisableAutoRecovery: true})
	defer func() {
		h.Close()
		_ = st.Close()
	}()

	healed, found, err := st.GetCacheWindowProfile(target.Key())
	tbFailIf(t, err != nil || !found, "GetCacheWindowProfile: found=%v err=%v", found, err)
	tbFailIf(t, healed.EstimatedTTLSec < 300, "expected healed EstimatedTTLSec >= 300, got %+v", healed)
}

// TestFix3b_PassiveCacheLearningSkipsColdFreshRuntime verifies Fix #3b:
// turns starting with coldFreshRuntime do not record passive cache window observations.
func TestFix3b_PassiveCacheLearningSkipsColdFreshRuntime(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind: "claude",
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 1",
				usage: harness.Usage{
					ContextUsedTokens: 30000,
					InputTokens:       2000,
					CacheWriteTokens:  28000,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 28000},
				},
			},
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 2 cold fresh",
				usage: harness.Usage{
					ContextUsedTokens: 32000,
					InputTokens:       2000,
					CacheWriteTokens:  30000,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 30000},
				},
			},
		},
	}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, nil)

	_, err := h.HandleInput(context.Background(), "coder", "hello", SendOptions{Source: "web"})
	tbMust(t, err)

	// Clear runtime session ID while keeping LastCacheTouchAt so turn 2 has coldFreshRuntime == true.
	sess, ok := h.store.Get("coder")
	tbFailIf(t, !ok, "session missing")
	tbMust(t, h.store.UpsertHarnessBinding(state.HarnessBinding{
		OwnerKind:         state.HarnessBindingOwnerSession,
		OwnerID:           sess.ID,
		Harness:           "claude",
		RuntimeSessionID:  "",
		LastProvider:      "anthropic",
		LastModel:         "claude-sonnet-4-5",
		LastContextTokens: 30000,
		LastCacheTouchAt:  sess.LastCacheTouchAt,
		UpdatedAt:         clock.UTC().Format(state.FixedWidthUTCFormat),
	}))

	clockMu.Lock()
	*clock = clock.Add(90 * time.Second)
	clockMu.Unlock()

	_, err = h.HandleInput(context.Background(), "coder", "follow up", SendOptions{Source: "web"})
	tbMust(t, err)

	target := cachewindow.NormalizeTarget("claude", "anthropic", "claude-sonnet-4-5", "")
	obs, err := h.store.ListCacheWindowObservations(target.Key(), 20)
	tbMust(t, err)
	tbGotEq(t, len(obs), 0, "expected 0 passive observations on coldFreshRuntime turn, got %d")
}

// TestFix3c_ACPResumeDiagUnderResolvedTTL verifies Fix #3c:
// acp_resume_diag triggers for turnIdleSec < resolvedTTL.TTLSec (not just < 60s)
// and logs both reusedProc and prevTurnCold.
func TestFix3c_ACPResumeDiagUnderResolvedTTL(t *testing.T) {
	// Not parallel because it temporarily captures the global log output.
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	th := &cacheTestHarness{
		kind: "opencode",
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "openai",
				model:    "gpt-5.4",
				text:     "turn 1",
				usage: harness.Usage{
					ContextUsedTokens: 30000,
					InputTokens:       2000,
					CacheWriteTokens:  28000,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 28000},
				},
			},
			{
				provider: "openai",
				model:    "gpt-5.4",
				text:     "turn 2 miss at 120s",
				usage: harness.Usage{
					ContextUsedTokens: 32000,
					InputTokens:       32000,
					CacheReadTokens:   0,
					FirstStep:         &harness.StepUsage{InputTokens: 32000, CacheReadTokens: 0},
				},
			},
		},
	}
	sc := &config.SessionContextConfig{FallbackTTLSec: 300}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "opencode", Model: "openai/gpt-5.4"}}, sc)

	_, err := h.HandleInput(context.Background(), "coder", "hello", SendOptions{Source: "web"})
	tbMust(t, err)

	clockMu.Lock()
	*clock = clock.Add(120 * time.Second)
	clockMu.Unlock()

	_, err = h.HandleInput(context.Background(), "coder", "still warm?", SendOptions{Source: "web"})
	tbMust(t, err)

	out := logBuf.String()
	tbFailIf(t, !strings.Contains(out, "acp_resume_diag"), "expected acp_resume_diag log at idleSec=120 (< 300s), got: %s", out)
	tbFailIf(t, !strings.Contains(out, "prevTurnCold=true"), "expected prevTurnCold=true in acp_resume_diag, got: %s", out)
	tbFailIf(t, !strings.Contains(out, "reusedProc="), "expected reusedProc= in acp_resume_diag, got: %s", out)
}

// TestFix4_HubStartupRestoresPreExpiryWarmTimers verifies Fix #4:
// Hub startup scans active sessions and arms pre_expiry_warm timers for eligible warm sessions.
func TestFix4_HubStartupRestoresPreExpiryWarmTimers(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "sessions.json")
	st, err := state.NewStore(stateFile)
	tbFailIf(t, err != nil, "NewStore: %v", err)

	now := time.Now().UTC()
	sess, err := st.EnsureActiveSession("coder", "claude", "claude-sonnet-4-5")
	tbMust(t, err)
	_, err = st.RecordTurnDetail(sess.ID, state.TurnRecordUpdate{
		RuntimeSessionID: "rt-warm-1",
		Harness:          "claude",
		Provider:         "anthropic",
		Model:            "claude-sonnet-4-5",
		ContextTokens:    64000,
		TouchAt:          now.Add(-60 * time.Second).Format(time.RFC3339),
		IncrementTurn:    true,
	})
	tbMust(t, err)
	tbMust(t, st.UpsertHarnessBinding(state.HarnessBinding{
		OwnerKind:         state.HarnessBindingOwnerSession,
		OwnerID:           sess.ID,
		Harness:           "claude",
		RuntimeSessionID:  "rt-warm-1",
		LastProvider:      "anthropic",
		LastModel:         "claude-sonnet-4-5",
		LastContextTokens: 64000,
		LastCacheTouchAt:  now.Add(-60 * time.Second).Format(time.RFC3339),
		UpdatedAt:         now.Add(-60 * time.Second).Format(state.FixedWidthUTCFormat),
	}))

	sc := &config.SessionContextConfig{
		AutoRotate:           boolPtrAC(true),
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
	}
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "_shared"),
		StateFile:      stateFile,
		SessionContext: sc,
		Bots:           []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}},
	}
	reg := harness.NewRegistry()
	reg.Register(&cacheTestHarness{kind: "claude", nativeAutoCompact: true})
	h := NewWithOptions(cfg, st, nil, reg, HubOptions{DisableAutoRecovery: true})
	defer func() {
		h.Close()
		_ = st.Close()
	}()

	h.lanesMu.RLock()
	lane := h.lanes["coder"]
	h.lanesMu.RUnlock()
	tbFailIf(t, lane == nil, "coder lane missing")
	lane.preExpiryMu.Lock()
	armed := lane.preExpiryTimer != nil && lane.preExpirySessionID == sess.ID
	lane.preExpiryMu.Unlock()
	tbFailIf(t, !armed, "expected Hub startup to restore pre_expiry_warm timer for active warm session %s", sess.ID)
}

// TestFix5_PreExpiryWarmSurvivesSlashCancelFailAndSubtaskRetry verifies Fix #5:
// 1. Slash commands, cancelled turns, and failed turns re-arm pre_expiry_warm for the remaining TTL.
// 2. When firePreExpiryWarmCompact skips due to active subtasks / lane_busy with >15s left,
//    it schedules a short retry timer so pre_expiry_warm still fires after the subtask finishes.
func TestFix5_PreExpiryWarmSurvivesSlashCancelFailAndSubtaskRetry(t *testing.T) {
	t.Parallel()
	compactDone := make(chan struct{})
	cancelCtx, cancelFn := context.WithCancel(context.Background())
	th := &cacheTestHarness{
		kind:              "claude",
		nativeAutoCompact: true,
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 1 warm",
				usage: harness.Usage{
					ContextUsedTokens:   64000,
					ContextWindowTokens: 200000,
					InputTokens:         2000,
					CacheWriteTokens:    62000,
				},
			},
			// Non-compact slash command (/status) with no LLM usage.
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "status ok",
			},
			// Failed turn.
			{
				err: errors.New("transient boom"),
			},
			// Cancelled turn (ctx cancelled in-flight during RunTurn).
			{
				onRun: func(harness.RunOptions) {
					cancelFn()
				},
				err: context.Canceled,
			},
			// Pre-expiry warm /compact turn after subtask completes.
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "compacted",
				usage: harness.Usage{
					ContextUsedTokens:   15000,
					ContextWindowTokens: 200000,
					InputTokens:         1000,
					CacheReadTokens:     60000,
					FirstStep:           &harness.StepUsage{InputTokens: 1000, CacheReadTokens: 60000},
				},
				onRun: func(harness.RunOptions) {
					close(compactDone)
				},
			},
		},
	}
	sc := &config.SessionContextConfig{
		AutoRotate:           boolPtrAC(true),
		PreExpiryWarmCompact: boolPtrAC(true),
		MinRotateTokens:      24000,
		FallbackTTLSec:       300,
	}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)
	timers := newFakeHubTimerFactory()
	h.setAfterFunc(timers.afterFunc)
	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Turn 1 arms timer #1 (delay = 225s).
	_, err := h.HandleInput(context.Background(), "coder", "initial work", SendOptions{Source: "web"})
	tbMust(t, err)
	tm1 := timers.waitArmed(t)
	tbGotEq(t, tm1.delay, 225*time.Second, "turn 1 delay = %v, want 225s")

	// Advance 30s, run /status slash command via Send -> timer #2 should re-arm for remaining ~195s.
	clockMu.Lock()
	*clock = clock.Add(30 * time.Second)
	clockMu.Unlock()
	_, err = h.Send(context.Background(), "coder", "/status", SendOptions{Source: "web"})
	tbMust(t, err)
	tm2 := timers.waitArmed(t)
	tbFailIf(t, tm2.delay <= 0 || tm2.delay > 200*time.Second, "expected re-armed delay after /status ~195s, got %v", tm2.delay)

	// Advance 20s, run a failing turn -> timer #3 should re-arm for remaining ~175s.
	clockMu.Lock()
	*clock = clock.Add(20 * time.Second)
	clockMu.Unlock()
	_, err = h.HandleInput(context.Background(), "coder", "fail me", SendOptions{Source: "web"})
	tbFailIf(t, err == nil, "expected error on failed turn")
	tm3 := timers.waitArmed(t)
	tbFailIf(t, tm3.delay <= 0 || tm3.delay > 180*time.Second, "expected re-armed delay after failed turn ~175s, got %v", tm3.delay)

	// Advance 10s, run an in-flight cancelled turn -> timer #4 should re-arm for remaining ~165s.
	clockMu.Lock()
	*clock = clock.Add(10 * time.Second)
	clockMu.Unlock()
	_, err = h.HandleInput(cancelCtx, "coder", "cancel me", SendOptions{Source: "web"})
	tbFailIf(t, err == nil, "expected error on cancelled turn")
	tm4 := timers.waitArmed(t)
	tbFailIf(t, tm4.delay <= 0 || tm4.delay > 170*time.Second, "expected re-armed delay after cancelled turn ~165s, got %v", tm4.delay)

	// Simulate active subtask when tm4 fires at t=225s (75s left before 300s expiry).
	h.tasksMu.Lock()
	h.taskRuns["sub-1"] = &activeTaskRun{taskID: "sub-1", botID: "coder"}
	h.tasksMu.Unlock()

	clockMu.Lock()
	*clock = clock.Add(165 * time.Second)
	clockMu.Unlock()
	tm4.fire()

	// Should schedule a 15s busy retry timer!
	tmRetry := timers.waitArmed(t)
	tbGotEq(t, tmRetry.delay, 15*time.Second, "busy retry delay = %v, want 15s")

	// Clear subtask, advance 15s, fire retry timer -> /compact should execute!
	h.tasksMu.Lock()
	delete(h.taskRuns, "sub-1")
	h.tasksMu.Unlock()

	clockMu.Lock()
	*clock = clock.Add(15 * time.Second)
	clockMu.Unlock()
	tmRetry.fire()

	select {
	case <-compactDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for retried pre-expiry warm /compact")
	}
	waitForBotIdleViaEvents(t, h, "coder", evCh, 5, th)
}

// TestFix6_CompactSetsPendingColdReasonForNextTurn verifies Fix #6:
// after /compact (manual or pre_expiry_warm) clears CacheTouchAt, the next normal turn
// with 0% cache hit is tagged ColdReasonAutoCompacted instead of provider_ttl_expired.
func TestFix6_CompactSetsPendingColdReasonForNextTurn(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind: "claude",
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "turn 1",
				usage: harness.Usage{
					ContextUsedTokens: 60000,
					InputTokens:       2000,
					CacheWriteTokens:  58000,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 58000},
				},
			},
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "compacted summary",
				usage: harness.Usage{
					ContextUsedTokens: 15000,
					InputTokens:       1000,
					CacheReadTokens:   58000,
					FirstStep:         &harness.StepUsage{InputTokens: 1000, CacheReadTokens: 58000},
				},
			},
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-5",
				text:     "post-compact rebuild",
				usage: harness.Usage{
					ContextUsedTokens: 18000,
					InputTokens:       2000,
					CacheWriteTokens:  16000,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 16000},
				},
			},
		},
	}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, nil)

	_, err := h.HandleInput(context.Background(), "coder", "initial", SendOptions{Source: "web"})
	tbMust(t, err)

	clockMu.Lock()
	*clock = clock.Add(30 * time.Second)
	clockMu.Unlock()
	_, err = h.HandleInput(context.Background(), "coder", "/compact", SendOptions{Source: "web"})
	tbMust(t, err)

	clockMu.Lock()
	*clock = clock.Add(30 * time.Second)
	clockMu.Unlock()
	_, err = h.HandleInput(context.Background(), "coder", "next turn after compact", SendOptions{Source: "web"})
	tbMust(t, err)

	msgs, err := h.store.ListMessages("coder", 20)
	tbMust(t, err)
	var postCompact *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "assistant" && strings.Contains(msgs[i].Text, "post-compact rebuild") {
			postCompact = &msgs[i]
			break
		}
	}
	tbFailIf(t, postCompact == nil, "post-compact assistant message not found")
	tbGotEq(t, postCompact.ColdReason, state.ColdReasonAutoCompacted, "post-compact coldReason = %q, want %q")
}

// poolColdReasonTestHarness allows setting PoolColdReason on TurnResult.
type poolColdReasonTestHarness struct {
	kind string
	mu   sync.Mutex
	res  []*harness.TurnResult
}

func (p *poolColdReasonTestHarness) Kind() string                                         { return p.kind }
func (p *poolColdReasonTestHarness) Label() string                                        { return p.kind }
func (p *poolColdReasonTestHarness) Models(context.Context) ([]string, error)             { return nil, nil }
func (p *poolColdReasonTestHarness) Close()                                               {}
func (p *poolColdReasonTestHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.res[0]
	p.res = p.res[1:]
	out := *r
	out.BotID = opts.Bot.ID
	return &out, nil
}

// TestFix7_PoolColdReasonOnlyWhenCacheHitRateZero verifies Fix #7:
// res.PoolColdReason is ignored when cacheHitRate > 0 (remote session resumed warmly).
func TestFix7_PoolColdReasonOnlyWhenCacheHitRateZero(t *testing.T) {
	t.Parallel()
	ph := &poolColdReasonTestHarness{
		kind: "claude",
		res: []*harness.TurnResult{
			{
				SessionID: "rt-1",
				Provider:  "anthropic",
				Model:     "claude-sonnet-4-5",
				Text:      "turn 1",
				Usage: harness.Usage{
					ContextUsedTokens: 30000,
					InputTokens:       2000,
					CacheWriteTokens:  28000,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 28000},
				},
			},
			{
				SessionID:      "rt-1",
				Provider:       "anthropic",
				Model:          "claude-sonnet-4-5",
				Text:           "turn 2 warm despite pool reap",
				PoolColdReason: string(state.ColdReasonProcIdleReaped),
				Usage: harness.Usage{
					ContextUsedTokens: 32000,
					InputTokens:       2000,
					CacheReadTokens:   30000,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheReadTokens: 30000},
				},
			},
			{
				SessionID:      "rt-1",
				Provider:       "anthropic",
				Model:          "claude-sonnet-4-5",
				Text:           "turn 3 truly cold after pool reap",
				PoolColdReason: string(state.ColdReasonProcIdleReaped),
				Usage: harness.Usage{
					ContextUsedTokens: 34000,
					InputTokens:       2000,
					CacheWriteTokens:  32000,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 32000},
				},
			},
		},
	}

	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(ph)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}},
	}
	h := NewWithOptions(cfg, st, nil, reg, HubOptions{DisableAutoRecovery: true})
	defer func() {
		h.Close()
		_ = st.Close()
	}()

	_, err = h.HandleInput(context.Background(), "coder", "t1", SendOptions{Source: "web"})
	tbMust(t, err)
	_, err = h.HandleInput(context.Background(), "coder", "t2", SendOptions{Source: "web"})
	tbMust(t, err)
	_, err = h.HandleInput(context.Background(), "coder", "t3", SendOptions{Source: "web"})
	tbMust(t, err)

	msgs, err := st.ListMessages("coder", 20)
	tbMust(t, err)
	var t2Msg, t3Msg *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "assistant" && strings.Contains(msgs[i].Text, "turn 2 warm") {
			t2Msg = &msgs[i]
		}
		if msgs[i].Role == "assistant" && strings.Contains(msgs[i].Text, "turn 3 truly cold") {
			t3Msg = &msgs[i]
		}
	}
	tbFailIf(t, t2Msg == nil || t3Msg == nil, "missing assistant messages")
	tbGotEq(t, t2Msg.ColdReason, state.ColdReasonNone, "turn 2 with positive cacheHitRate must not tag PoolColdReason, got %q")
	tbGotEq(t, t3Msg.ColdReason, state.ColdReasonProcIdleReaped, "turn 3 with 0%% cacheHitRate should tag PoolColdReason, got %q")
}

// TestFix8_PreExpiryWarmAndAutoRotateFallbackToBinding verifies Fix #8:
// when sess.RuntimeSessionID or sess.LastCacheTouchAt is empty, both pre_expiry_warm
// and auto_rotate fall back to harness_bindings.
func TestFix8_PreExpiryWarmAndAutoRotateFallbackToBinding(t *testing.T) {
	t.Parallel()
	t.Run("auto_rotate_uses_binding_fallback", func(t *testing.T) {
		t.Parallel()
		th := &cacheTestHarness{
			kind: "claude",
			nextSpecs: []cacheTestTurnSpec{
				{
					provider: "anthropic",
					model:    "claude-sonnet-4-5",
					text:     "rotated turn",
					usage: harness.Usage{
						ContextUsedTokens: 10000,
						InputTokens:       2000,
						CacheWriteTokens:  8000,
						FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 8000},
					},
				},
			},
		}
		sc := &config.SessionContextConfig{
			AutoRotate:      boolPtrAC(true),
			MinRotateTokens: 24000,
			FallbackTTLSec:  300,
		}
		h, clock, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)

		// Create session with TurnCount=2, ContextTokens=80000, but empty RuntimeSessionID & LastCacheTouchAt on session row;
		// populate RuntimeSessionID & expired LastCacheTouchAt on binding only.
		sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-5")
		tbMust(t, err)
		_, err = h.store.RecordTurnDetail(sess.ID, state.TurnRecordUpdate{
			Harness:           "claude",
			Provider:          "anthropic",
			Model:             "claude-sonnet-4-5",
			ContextTokens:     80000,
			ClearCacheTouchAt: true,
			IncrementTurn:     true,
		})
		tbMust(t, err)
		expiredTouch := clock.Add(-600 * time.Second).UTC().Format(time.RFC3339)
		tbMust(t, h.store.UpsertHarnessBinding(state.HarnessBinding{
			OwnerKind:         state.HarnessBindingOwnerSession,
			OwnerID:           sess.ID,
			Harness:           "claude",
			RuntimeSessionID:  "rt-binding-only",
			LastProvider:      "anthropic",
			LastModel:         "claude-sonnet-4-5",
			LastContextTokens: 80000,
			LastCacheTouchAt:  expiredTouch,
			UpdatedAt:         expiredTouch,
		}))

		_, err = h.HandleInput(context.Background(), "coder", "do a full refactor across the repository", SendOptions{Source: "web"})
		tbMust(t, err)

		afterSess, ok := h.store.Get("coder")
		tbFailIf(t, !ok, "active session missing")
		tbFailIf(t, afterSess.ID == sess.ID, "expected auto_rotate to archive %s and create a new session using binding fallback", sess.ID)
	})

	t.Run("pre_expiry_warm_uses_binding_runtime_fallback", func(t *testing.T) {
		t.Parallel()
		compactRan := false
		th := &cacheTestHarness{
			kind: "claude",
			nextSpecs: []cacheTestTurnSpec{
				{
					provider: "anthropic",
					model:    "claude-sonnet-4-5",
					text:     "compacted via binding",
					usage: harness.Usage{
						ContextUsedTokens: 15000,
						InputTokens:       1000,
						CacheReadTokens:   50000,
						FirstStep:         &harness.StepUsage{InputTokens: 1000, CacheReadTokens: 50000},
					},
					onRun: func(opts harness.RunOptions) {
						compactRan = true
					},
				},
			},
		}
		sc := &config.SessionContextConfig{
			AutoRotate:           boolPtrAC(true),
			PreExpiryWarmCompact: boolPtrAC(true),
			MinRotateTokens:      24000,
			FallbackTTLSec:       300,
		}
		h, clock, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-5"}}, sc)

		sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-5")
		tbMust(t, err)
		_, err = h.store.RecordTurnDetail(sess.ID, state.TurnRecordUpdate{
			Harness:       "claude",
			Provider:      "anthropic",
			Model:         "claude-sonnet-4-5",
			ContextTokens: 60000,
			IncrementTurn: true,
		})
		tbMust(t, err)
		tbMust(t, h.store.UpsertHarnessBinding(state.HarnessBinding{
			OwnerKind:         state.HarnessBindingOwnerSession,
			OwnerID:           sess.ID,
			Harness:           "claude",
			RuntimeSessionID:  "rt-binding-warm",
			LastProvider:      "anthropic",
			LastModel:         "claude-sonnet-4-5",
			LastContextTokens: 60000,
			LastCacheTouchAt:  clock.Add(-200 * time.Second).UTC().Format(time.RFC3339),
			UpdatedAt:         clock.Add(-200 * time.Second).UTC().Format(state.FixedWidthUTCFormat),
		}))

		h.lanesMu.RLock()
		lane := h.lanes["coder"]
		h.lanesMu.RUnlock()
		res, err := h.executeTurn(context.Background(), lane, lane.bot, "/compact", nil, SendOptions{Source: "auto_compact", autoCompact: true}, "", sess.ID, 1, "claude", 60000, turnRecoveryMeta{
			autoCompactDeadline:     clock.Add(60 * time.Second),
			autoCompactExpectedTurn: 1,
		})
		tbMust(t, err)
		tbFailIf(t, !compactRan, "expected pre_expiry_warm /compact to run using binding.RuntimeSessionID fallback, got res=%+v", res)
	})
}
