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

// TestHubStartupMaterializesObservationOnlyCacheWindowProfile verifies that Hub startup
// recomputes and materializes cache_window_profiles even for profile keys that exist
// only in cache_window_observations without an existing cache_window_profiles row.
func TestHubStartupMaterializesObservationOnlyCacheWindowProfile(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "sessions.json")
	st, err := state.NewStore(stateFile)
	tbFailIf(t, err != nil, "NewStore: %v", err)

	target := cachewindow.NormalizeTarget("agy", "google", "gemini-4-neon-medium", "")
	now := time.Now().UTC()
	for _, obs := range []state.CacheWindowObservation{
		{
			ProfileKey: target.Key(), BotID: "forge", SessionID: "ses_obs_only_1",
			Harness: target.Harness, Provider: target.Provider, Model: target.Model,
			Source: cachewindow.SourcePassive, SourceKey: state.FormatTurnCacheObsSourceKey("ses_obs_only_1", 2),
			IdleSec: 1800, Hit: true, ContextTokens: 50000, CacheReadTokens: 48000,
			CreatedAt: now.Add(-15 * time.Minute).Format(state.FixedWidthUTCFormat),
		},
		{
			ProfileKey: target.Key(), BotID: "forge", SessionID: "ses_obs_only_2",
			Harness: target.Harness, Provider: target.Provider, Model: target.Model,
			Source: cachewindow.SourcePassive, SourceKey: state.FormatTurnCacheObsSourceKey("ses_obs_only_2", 2),
			IdleSec: 3362, Hit: true, ContextTokens: 60000, CacheReadTokens: 58000,
			CreatedAt: now.Add(-5 * time.Minute).Format(state.FixedWidthUTCFormat),
		},
	} {
		_, err := st.AppendCacheWindowObservation(obs)
		tbMust(t, err)
	}
	// Ensure no cache_window_profiles row exists before Hub startup.
	if _, found, err := st.GetCacheWindowProfile(target.Key()); err != nil || found {
		t.Fatalf("expected no profile row before Hub startup, found=%v err=%v", found, err)
	}

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   stateFile,
		Bots:        []config.BotConfig{{ID: "forge", Name: "Forge", Harness: "agy", Model: "gemini-4-neon-medium"}},
	}
	reg := harness.NewRegistry()
	reg.Register(&cacheTestHarness{kind: "agy"})
	h := NewWithOptions(cfg, st, nil, reg, HubOptions{DisableAutoRecovery: true})
	defer func() {
		h.Close()
		_ = st.Close()
	}()

	prof, found, err := st.GetCacheWindowProfile(target.Key())
	tbFailIf(t, err != nil || !found, "expected Hub startup to materialize observation-only profile: found=%v err=%v", found, err)
	tbFailIf(t, prof.LowerBoundSec < 3362 || prof.EstimatedTTLSec < 3600 || prof.SampleCount != 2,
		"unexpected materialized profile: %+v", prof)
}

// TestHubPassiveObservationSourceKeyIdempotentWithSyncDelta verifies that a local passive
// observation recorded by turn_pipeline carries turn:<sessionID>:<turn> SourceKey so
// receiving the same turn via ImportSyncDelta never creates duplicate observations.
func TestHubPassiveObservationSourceKeyIdempotentWithSyncDelta(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind: "claude",
		nextSpecs: []cacheTestTurnSpec{
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-6",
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
				model:    "claude-sonnet-4-6",
				text:     "turn 2 warm",
				usage: harness.Usage{
					ContextUsedTokens: 32000,
					InputTokens:       2000,
					CacheReadTokens:   30000,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheReadTokens: 30000},
				},
			},
		},
	}
	h, clock, clockMu := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"}}, nil)

	_, err := h.HandleInput(context.Background(), "coder", "hello", SendOptions{Source: "web"})
	tbMust(t, err)

	clockMu.Lock()
	*clock = clock.Add(120 * time.Second)
	clockMu.Unlock()

	_, err = h.HandleInput(context.Background(), "coder", "follow up", SendOptions{Source: "web"})
	tbMust(t, err)

	sess, ok := h.store.Get("coder")
	tbFailIf(t, !ok, "active session missing")
	target := cachewindow.NormalizeTarget("claude", "anthropic", "claude-sonnet-4-6", "")
	obs, err := h.store.ListCacheWindowObservations(target.Key(), 10)
	tbMust(t, err)
	tbFailIf(t, len(obs) != 1, "expected 1 local passive observation, got %d", len(obs))
	wantKey := state.FormatTurnCacheObsSourceKey(sess.ID, 2)
	tbGotEq(t, obs[0].SourceKey, wantKey, "local observation source_key = %q, want %q")

	// Importing a SyncDelta for the same (sess.ID, 2) must not duplicate the observation.
	res, err := h.store.ImportSyncDelta(state.SyncDelta{
		TurnTelemetry: []state.TurnTelemetryRow{
			{
				SessionID: sess.ID, Turn: 2, BotID: "coder",
				Harness: "claude", Provider: "anthropic", Model: "claude-sonnet-4-6",
				FirstStepContextTokens: 32000, CacheReadTokens: 30000, CacheHitRate: 0.9375,
				PassiveHit: 1, IdleSec: 120, DurationMs: 5000, OriginHost: "other-host",
				CreatedAt: clock.UTC().Format(state.FixedWidthUTCFormat),
			},
		},
	})
	tbMust(t, err)
	tbFailIf(t, res.CacheWindowProfilesUpdated != 0, "expected 0 cache profile updates for already-recorded local turn, got %d", res.CacheWindowProfilesUpdated)
	obsAfter, err := h.store.ListCacheWindowObservations(target.Key(), 10)
	tbMust(t, err)
	tbFailIf(t, len(obsAfter) != 1, "expected still 1 observation after SyncDelta replay, got %d", len(obsAfter))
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

func (p *poolColdReasonTestHarness) Kind() string                             { return p.kind }
func (p *poolColdReasonTestHarness) Label() string                            { return p.kind }
func (p *poolColdReasonTestHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (p *poolColdReasonTestHarness) Close()                                   {}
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
			AutoRotate:      boolPtrAC(true),
			MinRotateTokens: 24000,
			FallbackTTLSec:  300,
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
		res, err := h.runAutoCompactTurn(context.Background(), lane, lane.bot, turnJob{
			prompt:                  "/compact",
			opts:                    SendOptions{Source: "auto_compact", autoCompact: true},
			queuedSessionID:         sess.ID,
			queuedTurn:              1,
			queuedHarness:           "claude",
			autoCompactBeforeTokens: 60000,
			autoCompactDeadline:     clock.Add(60 * time.Second),
			autoCompactExpectedTurn: 1,
		})
		tbMust(t, err)
		tbFailIf(t, !compactRan, "expected pre_expiry_warm /compact to run using binding.RuntimeSessionID fallback, got res=%+v", res)
	})
}

// TestCrossHostHandoffRetryPreservesColdReason verifies Bug 3a:
// when a cross-host handoff clears runtime with ColdReasonCrossHostSuperseded and fails
// before establishing a new runtime session, the retry turn preserves ColdReasonCrossHostSuperseded
// instead of mislabeling it as missing_runtime_session.
func TestCrossHostHandoffRetryPreservesColdReason(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind: "claude",
		nextSpecs: []cacheTestTurnSpec{
			{
				err: errors.New("runner daemon EOF"),
			},
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-6",
				text:     "handoff succeeded on retry",
				usage: harness.Usage{
					ContextUsedTokens: 20000,
					InputTokens:       2000,
					CacheWriteTokens:  18000,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 18000},
				},
			},
		},
	}
	h, clock, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"}}, nil)

	sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
	tbMust(t, err)
	_, err = h.store.RecordTurnDetail(sess.ID, state.TurnRecordUpdate{
		Harness:       "claude",
		Provider:      "anthropic",
		Model:         "claude-sonnet-4-6",
		ContextTokens: 20000,
		IncrementTurn: true,
	})
	tbMust(t, err)
	tbMust(t, h.store.UpsertHarnessBinding(state.HarnessBinding{
		OwnerKind:         state.HarnessBindingOwnerSession,
		OwnerID:           sess.ID,
		Harness:           "claude",
		HostID:            "remote-host-other",
		RuntimeSessionID:  "rt-remote-1",
		LastProvider:      "anthropic",
		LastModel:         "claude-sonnet-4-6",
		LastContextTokens: 20000,
		UpdatedAt:         clock.UTC().Format(state.FixedWidthUTCFormat),
	}))

	// Attempt 1 clears remote binding with cross_host_superseded and fails before creating a runtime session.
	_, err = h.HandleInput(context.Background(), "coder", "first handoff attempt", SendOptions{Source: "web"})
	tbFailIf(t, err == nil, "expected attempt 1 to fail")

	// Attempt 2 retries on the same host with empty runtime_session_id and LastColdReason=cross_host_superseded.
	_, err = h.HandleInput(context.Background(), "coder", "retry handoff", SendOptions{Source: "web"})
	tbMust(t, err)

	msgs, err := h.store.ListMessages("coder", 20)
	tbMust(t, err)
	var assistant *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "assistant" && strings.Contains(msgs[i].Text, "handoff succeeded on retry") {
			assistant = &msgs[i]
			break
		}
	}
	tbFailIf(t, assistant == nil, "expected assistant message from retry")
	tbGotEq(t, assistant.ColdReason, state.ColdReasonCrossHostSuperseded, "retry coldReason = %q, want %q")
}

// TestPendingColdReasonRestoredOnTurnFailure verifies Bug 3b:
// when a turn consumes PendingColdReason=ColdReasonInstructionsUpdated and fails before committing
// a new runtime session, the pending cold reason is restored so the retry turn still records it.
func TestPendingColdReasonRestoredOnTurnFailure(t *testing.T) {
	t.Parallel()
	th := &cacheTestHarness{
		kind: "claude",
		nextSpecs: []cacheTestTurnSpec{
			{
				err: errors.New("runner daemon EOF"),
			},
			{
				provider: "anthropic",
				model:    "claude-sonnet-4-6",
				text:     "retry after instructions edit",
				usage: harness.Usage{
					ContextUsedTokens: 20000,
					InputTokens:       2000,
					CacheWriteTokens:  18000,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 18000},
				},
			},
		},
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"}}, nil)

	sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
	tbMust(t, err)
	_, err = h.store.RecordTurnDetail(sess.ID, state.TurnRecordUpdate{
		Harness:       "claude",
		Provider:      "anthropic",
		Model:         "claude-sonnet-4-6",
		ContextTokens: 20000,
		IncrementTurn: true,
	})
	tbMust(t, err)
	tbMust(t, h.store.SetPendingColdReason("coder", sess.ID, state.ColdReasonInstructionsUpdated))

	// Attempt 1 consumes instructions_updated and fails before establishing a runtime session.
	_, err = h.HandleInput(context.Background(), "coder", "first attempt", SendOptions{Source: "web"})
	tbFailIf(t, err == nil, "expected attempt 1 to fail")

	// Attempt 2 retries and must still record ColdReasonInstructionsUpdated.
	_, err = h.HandleInput(context.Background(), "coder", "second attempt", SendOptions{Source: "web"})
	tbMust(t, err)

	msgs, err := h.store.ListMessages("coder", 20)
	tbMust(t, err)
	var assistant *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "assistant" && strings.Contains(msgs[i].Text, "retry after instructions edit") {
			assistant = &msgs[i]
			break
		}
	}
	tbFailIf(t, assistant == nil, "expected assistant message from retry")
	tbGotEq(t, assistant.ColdReason, state.ColdReasonInstructionsUpdated, "retry coldReason = %q, want %q")
}

// TestReattachUsesRestoredTurnStartForIdleAndUnknownStartGuard verifies Bug 1:
//   - serializeBotInFlightRun persists TurnStartAt.
//   - enqueueBotRecoveryJob parses TurnStartAt (falling back to row.CreatedAt when empty).
//   - executeTurn with restoredTurnStart records the true idleSec (not reattach wall-clock gap)
//     and uses res.DurationMs for harnessMs when attached.
//   - executeTurn with attachMode=true and zero restoredTurnStart skips passive recording
//     with passiveSkipReason="reattached_unknown_start".
func TestReattachUsesRestoredTurnStartForIdleAndUnknownStartGuard(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	prevTouch := base
	trueTurnStart := base.Add(15 * time.Second)
	reattachNow := base.Add(22*time.Minute + 18*time.Second)

	// 1. Verify serializeBotInFlightRun persists TurnStartAt.
	ser := serializeBotInFlightRun("run-ts", config.BotConfig{ID: "b1", Harness: "agy"}, "ses-1", "rt-1", 2, "u1", "work", nil, SendOptions{}, true, 0, botInFlightMeta{
		TurnStartAt: trueTurnStart.UTC().Format(time.RFC3339Nano),
	})
	tbFailIf(t, !strings.Contains(ser.MetaJSON, `"turnStartAt":"`), "expected turnStartAt in MetaJSON, got %s", ser.MetaJSON)

	// 2. Verify enqueueBotRecoveryJob parses TurnStartAt and falls back to row.CreatedAt.
	// Use an unstarted lane so runLane cannot race to pop attachMode jobs before inspection.
	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "sessions.json")
	st, err := state.NewStore(stateFile)
	tbMust(t, err)
	defer st.Close()
	reg := harness.NewRegistry()
	h := New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   stateFile,
		Bots:        []config.BotConfig{{ID: "b1", Name: "B1", Workspace: filepath.Join(tmp, "workspaces", "b1"), Harness: "agy", Model: "gemini-helium-high"}},
	}, st, nil, reg)
	defer h.Close()

	inspLane := &botLane{bot: config.BotConfig{ID: "inspect-b1", Harness: "agy"}, slots: make(chan struct{}, 8), wakeCh: make(chan struct{}, 1), stopCh: make(chan struct{}), stopped: make(chan struct{})}
	h.lanesMu.Lock()
	h.lanes["inspect-b1"] = inspLane
	h.lanesMu.Unlock()

	rowWithMeta := state.InFlightRun{
		RunID: "run-with-meta", BotID: "inspect-b1", SessionID: "ses-1", TurnNum: 2,
		CreatedAt: base.Add(99 * time.Second).UTC().Format(time.RFC3339Nano),
		MetaJSON:  `{"turnStartAt":"` + trueTurnStart.UTC().Format(time.RFC3339Nano) + `"}`,
	}
	h.enqueueBotRecoveryJob(rowWithMeta, true)

	rowFallback := state.InFlightRun{
		RunID: "run-fallback", BotID: "inspect-b1", SessionID: "ses-1", TurnNum: 2,
		CreatedAt: base.Add(42 * time.Second).UTC().Format(time.RFC3339Nano),
		MetaJSON:  `{}`,
	}
	h.enqueueBotRecoveryJob(rowFallback, true)

	inspLane.queueMu.Lock()
	var gotMetaStart, gotFallbackStart time.Time
	for _, q := range inspLane.pendingJobs {
		if q.job.attachRunID == "run-with-meta" {
			gotMetaStart = q.job.restoredTurnStart
		}
		if q.job.attachRunID == "run-fallback" {
			gotFallbackStart = q.job.restoredTurnStart
		}
	}
	inspLane.queueMu.Unlock()

	h.lanesMu.Lock()
	delete(h.lanes, "inspect-b1")
	h.lanesMu.Unlock()

	tbFailIf(t, !gotMetaStart.Equal(trueTurnStart), "expected restoredTurnStart from meta=%s, got %s", trueTurnStart, gotMetaStart)
	tbFailIf(t, !gotFallbackStart.Equal(base.Add(42*time.Second)), "expected restoredTurnStart fallback to CreatedAt=%s, got %s", base.Add(42*time.Second), gotFallbackStart)

	// 3. Verify executeTurn uses restoredTurnStart for passive observation idleSec and skips when unknown.
	runnerDir := filepath.Join(tmp, "runner")
	rh := &recoveryTestHarness{
		kind: "reattachidle",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{
				BotID:      opts.Bot.ID,
				SessionID:  "rt-idle-1",
				Provider:   "google",
				Model:      "gemini-helium-high",
				Text:       "done",
				DurationMs: 22*60*1000 + 18*1000,
				Usage: harness.Usage{
					ContextUsedTokens: 50000,
					InputTokens:       5000,
					CacheReadTokens:   45000,
					FirstStep:         &harness.StepUsage{InputTokens: 5000, CacheReadTokens: 45000},
				},
			}, nil
		},
	}
	runnerReg := harness.NewRegistry()
	runnerReg.Register(rh)
	srv, err := runnerd.NewServer(runnerd.ServerOptions{StateDir: runnerDir, Version: "0.2.52", Commit: "abc111", Registry: runnerReg})
	tbMust(t, err)
	srvCtx, srvCancel := context.WithCancel(context.Background())
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(srvCtx) }()
	defer func() {
		srvCancel()
		srv.Close()
		<-srvDone
	}()
	meta := srv.Meta()

	st2, err := state.NewStore(filepath.Join(tmp, "sessions2.json"))
	tbMust(t, err)
	defer st2.Close()
	reg2 := harness.NewRegistry()
	reg2.Register(rh)
	rc := runnerd.NewClient(runnerd.ClientOptions{StateDir: runnerDir, MetaOverride: &meta})
	h2 := NewWithOptions(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces2", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions2.json"),
		Bots:        []config.BotConfig{{ID: "agybot", Name: "AgyBot", Workspace: filepath.Join(tmp, "workspaces2", "agybot"), Harness: rh.Kind(), Model: "gemini-helium-high"}},
	}, st2, nil, reg2, HubOptions{RunnerClient: rc})
	defer h2.Close()
	nowFn := func() time.Time { return reattachNow }
	h2.nowFunc.Store(&nowFn)

	sess2, err := st2.EnsureActiveSession("agybot", rh.Kind(), "gemini-helium-high")
	tbMust(t, err)
	_, err = st2.RecordTurnDetail(sess2.ID, state.TurnRecordUpdate{
		RuntimeSessionID: "rt-idle-1",
		Harness:          rh.Kind(),
		Provider:         "google",
		Model:            "gemini-helium-high",
		ContextTokens:    50000,
		TouchAt:          prevTouch.UTC().Format(time.RFC3339),
		IncrementTurn:    true,
	})
	tbMust(t, err)

	botCfg, ok := h2.GetBot("agybot")
	tbFailIf(t, !ok, "missing agybot")
	h2.lanesMu.RLock()
	lane2 := h2.lanes["agybot"]
	h2.lanesMu.RUnlock()

	runStartAttach := func(runID string, restoredStart time.Time) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		_, sErr := rc.StartRun(ctx, nil, runnerd.StartRunRequest{
			RunID:       runID,
			OwnerKind:   state.InFlightOwnerBot,
			OwnerID:     "agybot",
			HarnessKind: rh.Kind(),
			Options:     runnerd.SerializableRunOptions{Bot: botCfg, Prompt: "hi", SessionID: "rt-idle-1"},
		}, runnerd.RunCallbacks{})
		tbMust(t, sErr)
		_, eErr := h2.executeTurn(ctx, lane2, botCfg, "hi", nil, SendOptions{Source: "web"}, "", sess2.ID, 2, turnRecoveryMeta{
			attachRunID:       runID,
			restoredTurnStart: restoredStart,
		})
		tbMust(t, eErr)
	}

	targetKey := cachewindow.NormalizeTarget(rh.Kind(), "google", "gemini-helium-high", "").Key()
	// Case A: zero restoredTurnStart -> must skip passive recording with reattached_unknown_start.
	runStartAttach("run-unknown-start", time.Time{})
	obsAfterUnknown, err := st2.ListCacheWindowObservations(targetKey, 20)
	tbMust(t, err)
	if len(obsAfterUnknown) != 0 {
		t.Fatalf("expected 0 passive observations when restoredTurnStart is zero, got %+v", obsAfterUnknown)
	}
	unknownDiags := findDiagEntries(h2, "cache", "cache_diag")
	foundUnknownSkip := false
	for _, e := range unknownDiags {
		if e.Fields["runId"] == "run-unknown-start" && e.Fields["passiveSkipReason"] == "reattached_unknown_start" {
			foundUnknownSkip = true
		}
	}
	if !foundUnknownSkip {
		t.Fatalf("expected passiveSkipReason=reattached_unknown_start for run-unknown-start, got %+v", unknownDiags)
	}

	// Re-seed prevTouch for Case B (since Case A committed its touchAt at reattachNow).
	// Update both sessions.last_cache_touch_at and the existing binding directly while
	// preserving LastSyncedSeq so Case B is not treated as a delta handoff.
	prevTouchRFC := prevTouch.UTC().Format(time.RFC3339)
	_, err = st2.DB().Exec(`UPDATE sessions SET last_cache_touch_at = ? WHERE id = ?`, prevTouchRFC, sess2.ID)
	tbMust(t, err)
	curBind, hasCurBind, err := st2.GetHarnessBinding(state.HarnessBindingOwnerSession, sess2.ID, rh.Kind())
	tbFailIf(t, err != nil || !hasCurBind, "expected existing harness binding after Case A: has=%v err=%v", hasCurBind, err)
	curBind.LastCacheTouchAt = prevTouchRFC
	curBind.UpdatedAt = prevTouch.UTC().Format(state.FixedWidthUTCFormat)
	curBind.LastColdReason = state.ColdReasonNone
	tbMust(t, st2.UpsertHarnessBinding(curBind))

	// Case B: restoredTurnStart = prevTouch + 15s -> must record idleSec=15 (not 1338s from reattach clock).
	runStartAttach("run-known-start", trueTurnStart)

	obs, err := st2.ListCacheWindowObservations(targetKey, 20)
	tbMust(t, err)
	if len(obs) != 1 {
		t.Fatalf("expected exactly 1 passive observation (unknown start skipped), got %d; cache_diag=%+v", len(obs), findDiagEntries(h2, "cache", "cache_diag"))
	}
	tbFailIf(t, obs[0].IdleSec != 15, "expected idleSec=15 (trueTurnStart - prevTouch), got %d", obs[0].IdleSec)
	var foundPerf bool
	for _, e := range findDiagEntries(h2, "perf", "turn_perf") {
		if e.Fields["runId"] == "run-known-start" {
			foundPerf = true
			tbFailIf(t, e.Fields["harnessMs"] != "1338000", "expected harnessMs=1338000 from res.DurationMs, got %q", e.Fields["harnessMs"])
		}
	}
	tbFailIf(t, !foundPerf, "expected turn_perf entry for run-known-start")
}

// TestResumedFailedTurnOneSetsColdReason verifies Bug 3 (Hub side):
// when Turn 1 attempt 1 fails after saving RuntimeSessionID (leaving TurnCount=0)
// and Turn 1 attempt 2 resumes that runtime session with cacheHitRate=0.0,
// executeTurn sets ColdReason=provider_ttl_expired instead of leaving it empty.
func TestResumedFailedTurnOneSetsColdReason(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	attempt := 0
	var seenResumeID string
	rh := &recoveryTestHarness{
		kind: "claude",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			attempt++
			cur := attempt
			if cur == 2 {
				seenResumeID = opts.SessionID
			}
			mu.Unlock()
			if cur == 1 {
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "rt-t1-timeout",
					Provider:  "anthropic",
					Model:     "claude-sonnet-4-6",
				}, errors.New("turn timed out after 900s")
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt-t1-timeout",
				Provider:  "anthropic",
				Model:     "claude-sonnet-4-6",
				Text:      "resumed turn 1 succeeded",
				Usage: harness.Usage{
					ContextUsedTokens: 62259,
					InputTokens:       2000,
					CacheWriteTokens:  60259,
					FirstStep:         &harness.StepUsage{InputTokens: 2000, CacheWriteTokens: 60259},
				},
			}, nil
		},
	}
	h, _, _ := newCacheTestHub(t, rh, []config.BotConfig{{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"}}, nil)

	_, err := h.HandleInput(context.Background(), "coder", "first attempt", SendOptions{Source: "web"})
	tbFailIf(t, err == nil, "expected attempt 1 to fail")

	_, err = h.HandleInput(context.Background(), "coder", "second attempt", SendOptions{Source: "web"})
	tbMust(t, err)
	tbGotEq(t, seenResumeID, "rt-t1-timeout", "attempt 2 SessionID = %q, want %q")

	msgs, err := h.store.ListMessages("coder", 20)
	tbMust(t, err)
	var assistant *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "assistant" && strings.Contains(msgs[i].Text, "resumed turn 1 succeeded") {
			assistant = &msgs[i]
			break
		}
	}
	tbFailIf(t, assistant == nil, "expected assistant message from resumed turn 1")
	tbFailIf(t, assistant.Turn != 1, "expected turn=1, got %d", assistant.Turn)
	tbGotEq(t, assistant.ColdReason, state.ColdReasonProviderTTLExpired, "resumed turn 1 coldReason = %q, want %q")
}
