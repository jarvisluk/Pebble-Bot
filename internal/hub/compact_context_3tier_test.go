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

// TestCompactContext3TierDefaultTimingBoundaries verifies the 3-tier watermark default
// timing policy (<65% -> on_cold, >=65% -> after_turn, >=hard -> after_turn/hard) across
// standard 200K windows, 1M windows with/without pricing cliffs, and explicit overrides.
func TestCompactContext3TierDefaultTimingBoundaries(t *testing.T) {
	t.Parallel()

	t.Run("standard_200k_boundaries_and_explicit_overrides", func(t *testing.T) {
		t.Parallel()
		th := &cacheTestHarness{kind: "claude"}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
			{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
		}, nil)
		defer h.Close()

		sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
		tbMust(t, err)
		setCtx := func(tokens int) {
			_, uErr := h.store.CommitTurnOutcome(state.TurnOutcomeCommit{
				BotID:     "coder",
				SessionID: sess.ID,
				TurnUpdate: &state.TurnRecordUpdate{
					ContextTokens:       tokens,
					ContextWindowTokens: 200000,
					IncrementTurn:       true,
				},
			})
			tbMust(t, uErr)
		}

		// 129,999 / 200,000 = 64% (<65% threshold 130K) -> auto on_cold.
		setCtx(129999)
		resLow, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "Just below 65%",
			Summary: "Keep warm cache at 129,999 tokens.",
		})
		tbMust(t, err)
		tbFailIf(t, resLow.EffectiveTiming != "on_cold" || resLow.TimingSource != "auto_watermark" || resLow.WatermarkZone != "normal" ||
			resLow.ContextTokens != 129999 || resLow.EffectiveBudgetTokens != 200000 || resLow.ContextFillPct != 64 || resLow.HotThresholdTokens != 130000 ||
			resLow.Rotated || resLow.Deferred,
			"unexpected <65%% result: %+v", resLow)

		// Explicit after_turn at low context (30K) overrides auto watermark.
		setCtx(30000)
		h.lanesMu.RLock()
		lane := h.lanes["coder"]
		h.lanesMu.RUnlock()
		lane.busy.Store(true)
		resExpAfter, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "Explicit after_turn at 15%",
			Summary: "Force after_turn override.",
			Timing:  "after_turn",
		})
		lane.busy.Store(false)
		tbMust(t, err)
		tbFailIf(t, resExpAfter.EffectiveTiming != "after_turn" || resExpAfter.TimingSource != "explicit" || resExpAfter.WatermarkZone != "normal" || !resExpAfter.Deferred || resExpAfter.Rotated,
			"expected explicit after_turn override at 15%%, got %+v", resExpAfter)
		lane.compact.clearPendingRotate()

		// 130,000 / 200,000 = 65% -> auto upgrades to after_turn (zone="high").
		setCtx(130000)
		lane.busy.Store(true)
		resHigh, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "Exact 65% boundary",
			Summary: "Auto-upgrade to after_turn at 130K.",
		})
		lane.busy.Store(false)
		tbMust(t, err)
		tbFailIf(t, resHigh.EffectiveTiming != "after_turn" || resHigh.TimingSource != "auto_watermark" || resHigh.WatermarkZone != "high" ||
			resHigh.ContextTokens != 130000 || resHigh.ContextFillPct != 65 || !resHigh.Deferred || resHigh.Rotated,
			"unexpected exact 65%% result: %+v", resHigh)
		lane.compact.clearPendingRotate()

		// 150,000 / 200,000 = 75% -> auto upgrades to after_turn (zone="hard").
		setCtx(150000)
		lane.busy.Store(true)
		resHard, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "Hard zone 75%",
			Summary: "Auto-upgrade to after_turn in hard zone.",
			Timing:  "auto",
		})
		lane.busy.Store(false)
		tbMust(t, err)
		tbFailIf(t, resHard.EffectiveTiming != "after_turn" || resHard.TimingSource != "auto_watermark" || resHard.WatermarkZone != "hard" ||
			resHard.ContextFillPct != 75 || !resHard.Deferred,
			"unexpected 75%% hard-zone result: %+v", resHard)
		lane.compact.clearPendingRotate()

		// Explicit on_cold at 75% overrides auto watermark and preserves active session.
		resExpCold, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "Explicit on_cold at 75%",
			Summary: "Respect explicit on_cold even in hard zone.",
			Timing:  "on_cold",
		})
		tbMust(t, err)
		tbFailIf(t, resExpCold.EffectiveTiming != "on_cold" || resExpCold.TimingSource != "explicit" || resExpCold.WatermarkZone != "hard" || resExpCold.Rotated || resExpCold.Deferred,
			"expected explicit on_cold respected at 75%%, got %+v", resExpCold)
	})

	t.Run("long_context_1m_and_pricing_cliff_effective_budgets", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name           string
			harness        string
			model          string
			explicitWindow int
			reportedWindow int
			wantBudget     int
			wantHot        int
			wantHard       int
		}{
			{
				name:           "gemini_3_1_pro_default_200k_cap",
				harness:        "agy",
				model:          "gemini-3.1-pro",
				explicitWindow: 0,
				reportedWindow: 1000000,
				wantBudget:     200000,
				wantHot:        130000,
				wantHard:       150000,
			},
			{
				name:           "gemini_3_1_pro_explicit_1m_200k_cliff",
				harness:        "agy",
				model:          "gemini-3.1-pro",
				explicitWindow: 1000000,
				reportedWindow: 1000000,
				// 90% of 200K pricing cliff = 180K hard; proportional effective budget = 240K -> 65% hot = 156K.
				wantBudget: 240000,
				wantHot:    156000,
				wantHard:   180000,
			},
			{
				name:           "claude_haiku_5_5_100k_cliff",
				harness:        "claude",
				model:          "claude-haiku-5.5",
				explicitWindow: 200000,
				reportedWindow: 200000,
				// 90% of 100K pricing cliff = 90K hard; proportional effective budget = 120K -> 65% hot = 78K.
				wantBudget: 120000,
				wantHot:    78000,
				wantHard:   90000,
			},
			{
				name:           "claude_sonnet_1m_no_cliff",
				harness:        "claude",
				model:          "claude-sonnet-4-6[1m]",
				explicitWindow: 1000000,
				reportedWindow: 1000000,
				wantBudget:     1000000,
				wantHot:        650000,
				wantHard:       750000,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				th := &cacheTestHarness{kind: tc.harness}
				var sc *config.SessionContextConfig
				if tc.explicitWindow > 0 {
					sc = &config.SessionContextConfig{ContextWindowTokens: tc.explicitWindow}
				}
				h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
					{ID: "coder", Name: "Coder", Harness: tc.harness, Model: tc.model},
				}, sc)
				defer h.Close()

				sess, err := h.store.EnsureActiveSession("coder", tc.harness, tc.model)
				tbMust(t, err)
				setTokens := func(tok int) {
					_, uErr := h.store.CommitTurnOutcome(state.TurnOutcomeCommit{
						BotID:     "coder",
						SessionID: sess.ID,
						TurnUpdate: &state.TurnRecordUpdate{
							ContextTokens:       tok,
							ContextWindowTokens: tc.reportedWindow,
							IncrementTurn:       true,
						},
					})
					tbMust(t, uErr)
				}

				// 1 token below hot threshold -> auto on_cold.
				setTokens(tc.wantHot - 1)
				lowRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
					Topic:   "Below cliff-adjusted hot threshold",
					Summary: "Should stay on_cold.",
				})
				tbMust(t, err)
				tbFailIf(t, lowRes.EffectiveTiming != "on_cold" || lowRes.WatermarkZone != "normal" ||
					lowRes.EffectiveBudgetTokens != tc.wantBudget || lowRes.HotThresholdTokens != tc.wantHot,
					"case %s below hot: got %+v (want budget=%d hot=%d)", tc.name, lowRes, tc.wantBudget, tc.wantHot)

				// Exactly at hot threshold -> auto after_turn.
				setTokens(tc.wantHot)
				h.lanesMu.RLock()
				lane := h.lanes["coder"]
				h.lanesMu.RUnlock()
				lane.busy.Store(true)
				highRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
					Topic:   "At cliff-adjusted hot threshold",
					Summary: "Should upgrade to after_turn.",
				})
				lane.busy.Store(false)
				tbMust(t, err)
				tbFailIf(t, highRes.EffectiveTiming != "after_turn" || highRes.WatermarkZone != "high" || !highRes.Deferred,
					"case %s at hot: got %+v", tc.name, highRes)
				lane.compact.clearPendingRotate()

				// Exactly at hard threshold -> zone="hard".
				setTokens(tc.wantHard)
				lane.busy.Store(true)
				hardRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
					Topic:   "At hard threshold",
					Summary: "Hard zone.",
				})
				lane.busy.Store(false)
				tbMust(t, err)
				tbFailIf(t, hardRes.EffectiveTiming != "after_turn" || hardRes.WatermarkZone != "hard" || !hardRes.Deferred,
					"case %s at hard: got %+v", tc.name, hardRes)
			})
		}
	})
}

// TestCompactContextStagedOnColdRealModelTTLRotation verifies that staged on_cold checkpoints
// unlock cold rotation as soon as idle exceeds the model's real cache TTL — even at low/mid
// context (30K-50K, far below the legacy 100K threshold) and with AutoRotate off (default),
// while staying warm below TTL and never misfiring without a staged checkpoint.
func TestCompactContextStagedOnColdRealModelTTLRotation(t *testing.T) {
	t.Parallel()

	t.Run("low_context_keeps_warm_below_ttl_and_rotates_just_past_model_ttl", func(t *testing.T) {
		t.Parallel()
		var clockMu sync.Mutex
		curTime := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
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

		th := &cacheTestHarness{
			kind: "claude",
			nextSpecs: []cacheTestTurnSpec{
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 1 done",
					usage: harness.Usage{ContextUsedTokens: 35000, ContextWindowTokens: 200000, InputTokens: 35000, OutputTokens: 120},
				},
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 2 still warm",
					usage: harness.Usage{ContextUsedTokens: 48000, ContextWindowTokens: 200000, InputTokens: 48000, OutputTokens: 120},
				},
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 3 cold rotated",
					usage: harness.Usage{ContextUsedTokens: 14000, ContextWindowTokens: 200000, InputTokens: 14000, OutputTokens: 100},
				},
			},
		}
		// Default AutoRotate is OFF; Claude 5m prior TTL is 300s.
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
			{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
		}, nil)
		defer h.Close()
		h.nowFunc.Store(&nowFn)

		_, err := h.HandleInput(context.Background(), "coder", "milestone 1 work", SendOptions{Source: "web"})
		tbMust(t, err)
		sess1, ok := h.store.Get("coder")
		tbFailIf(t, !ok || sess1.ID == "", "expected active session after turn 1")

		// Omit timing at 35K/200K (17%) -> auto selects on_cold.
		cpRes, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "Low-context milestone",
			Summary: "Ready to rotate once 5m cache cools.",
		})
		tbMust(t, err)
		tbFailIf(t, cpRes.EffectiveTiming != "on_cold" || cpRes.Rotated || cpRes.Deferred, "expected auto on_cold, got %+v", cpRes)

		// Advance 240s (< 300s Claude 5m TTL): must stay warm on sess1 and preserve staged handoff.
		advance(240 * time.Second)
		_, err = h.HandleInput(context.Background(), "coder", "quick follow-up while warm", SendOptions{Source: "web"})
		tbMust(t, err)
		stillSess1, ok := h.store.Get("coder")
		tbFailIf(t, !ok || stillSess1.ID != sess1.ID, "idle 240s < 300s TTL must keep warm session %s, got %+v", sess1.ID, stillSess1)
		tbFailIf(t, !strings.Contains(stillSess1.HandoffNote, "Low-context milestone"), "staged handoff must stay preserved while warm, got %q", stillSess1.HandoffNote)

		// Advance 305s (just past 300s TTL, far below old 45m/2700s and at 48K far below old 100K):
		// must immediately trigger cold_turn_compact and consume staged handoff.
		advance(305 * time.Second)
		_, err = h.HandleInput(context.Background(), "coder", "resume after 5m05s break", SendOptions{Source: "web"})
		tbMust(t, err)

		prev, hasPrev := h.store.LatestArchivedSession("coder")
		tbFailIf(t, !hasPrev || prev.ID != sess1.ID || prev.Status != "compacted" || !strings.Contains(prev.HandoffNote, "Low-context milestone"),
			"expected sess1 cold-rotated at 305s > 300s TTL with status='compacted', got hasPrev=%v prev=%+v", hasPrev, prev)

		sess2, ok := h.store.Get("coder")
		tbFailIf(t, !ok || sess2.ID == sess1.ID || sess2.HandoffNote != "",
			"expected fresh active session with cleared HandoffNote, got %+v", sess2)

		h.lanesMu.RLock()
		lane := h.lanes["coder"]
		h.lanesMu.RUnlock()
		tbFailIf(t, lane.compact.hasOnColdHandoffForSession(sess1.ID) || lane.compact.hasOnColdHandoffForSession(sess2.ID),
			"in-memory staged on_cold handoff must be cleared after consumption")

		stats, err := h.store.GetContextStats("coder", 30, 10)
		tbMust(t, err)
		var matchedRot *state.ContextRotationRecord
		for i := range stats.RecentRotations {
			if stats.RecentRotations[i].OldSessionID == sess1.ID {
				matchedRot = &stats.RecentRotations[i]
				break
			}
		}
		tbFailIf(t, matchedRot == nil || matchedRot.Reason != "cold_turn_compact" || matchedRot.EffectiveTTLSec != 300 || matchedRot.TTLSource != "prior",
			"expected cold_turn_compact rotation record with EffectiveTTLSec=300 TTLSource='prior', got %+v", matchedRot)
	})

	t.Run("distinct_model_ttls_apply_accurately", func(t *testing.T) {
		t.Parallel()
		modelCases := []struct {
			name            string
			harness         string
			provider        string
			model           string
			cacheWrite1h    int
			warmIdleSec     int
			coldIdleSec     int
			wantExpectedTTL int
		}{
			{
				name:            "gemini_pro_orchestrator_10m",
				harness:         "agy",
				provider:        "google",
				model:           "gemini-pro-orchestrator",
				warmIdleSec:     450,
				coldIdleSec:     605,
				wantExpectedTTL: 600,
			},
			{
				name:            "gpt6_sol_30m",
				harness:         "pi",
				provider:        "openai",
				model:           "gpt-6-sol",
				warmIdleSec:     1200,
				coldIdleSec:     1805,
				wantExpectedTTL: 1800,
			},
			{
				name:            "gemini_4_neon_1h",
				harness:         "agy",
				provider:        "google",
				model:           "gemini-4-neon-high",
				warmIdleSec:     1805,
				coldIdleSec:     3605,
				wantExpectedTTL: 3600,
			},
			{
				name:            "claude_1h_explicit_cache",
				harness:         "claude",
				provider:        "anthropic",
				model:           "claude-sonnet-4-6",
				cacheWrite1h:    2048,
				warmIdleSec:     600,
				coldIdleSec:     3605,
				wantExpectedTTL: 3600,
			},
		}

		for _, tc := range modelCases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var clockMu sync.Mutex
				curTime := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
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

				th := &cacheTestHarness{
					kind: tc.harness,
					nextSpecs: []cacheTestTurnSpec{
						{
							provider: tc.provider, model: tc.model, text: "turn 1",
							usage: harness.Usage{ContextUsedTokens: 40000, ContextWindowTokens: 200000, InputTokens: 40000, CacheWrite1hTokens: tc.cacheWrite1h},
						},
						{
							provider: tc.provider, model: tc.model, text: "turn 2 warm",
							usage: harness.Usage{ContextUsedTokens: 45000, ContextWindowTokens: 200000, InputTokens: 45000, CacheWrite1hTokens: tc.cacheWrite1h},
						},
						{
							provider: tc.provider, model: tc.model, text: "turn 3 cold",
							usage: harness.Usage{ContextUsedTokens: 15000, ContextWindowTokens: 200000, InputTokens: 15000},
						},
					},
				}
				h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
					{ID: "coder", Name: "Coder", Harness: tc.harness, Model: tc.model},
				}, nil)
				defer h.Close()
				h.nowFunc.Store(&nowFn)

				_, err := h.HandleInput(context.Background(), "coder", "turn 1", SendOptions{Source: "web"})
				tbMust(t, err)
				sess1, _ := h.store.Get("coder")

				_, err = h.CheckpointSession("coder", "coder", CheckpointSessionInput{
					Topic:   "TTL test " + tc.name,
					Summary: "Verify per-model TTL cold cut.",
				})
				tbMust(t, err)

				// Below model TTL -> must remain warm on sess1.
				advance(time.Duration(tc.warmIdleSec) * time.Second)
				_, err = h.HandleInput(context.Background(), "coder", "warm check", SendOptions{Source: "web"})
				tbMust(t, err)
				afterWarm, _ := h.store.Get("coder")
				tbFailIf(t, afterWarm.ID != sess1.ID, "%s: idle %ds < TTL %ds must keep sess1 %s, got %s", tc.name, tc.warmIdleSec, tc.wantExpectedTTL, sess1.ID, afterWarm.ID)

				// Just past model TTL -> must rotate to new session.
				advance(time.Duration(tc.coldIdleSec) * time.Second)
				_, err = h.HandleInput(context.Background(), "coder", "cold check", SendOptions{Source: "web"})
				tbMust(t, err)
				afterCold, _ := h.store.Get("coder")
				tbFailIf(t, afterCold.ID == sess1.ID, "%s: idle %ds >= TTL %ds must cold-rotate sess1 %s", tc.name, tc.coldIdleSec, tc.wantExpectedTTL, sess1.ID)

				stats, err := h.store.GetContextStats("coder", 30, 10)
				tbMust(t, err)
				var found bool
				for _, r := range stats.RecentRotations {
					if r.OldSessionID == sess1.ID && r.Reason == "cold_turn_compact" && r.EffectiveTTLSec == tc.wantExpectedTTL {
						found = true
					}
				}
				tbFailIf(t, !found, "%s: expected cold_turn_compact with EffectiveTTLSec=%d, got %+v", tc.name, tc.wantExpectedTTL, stats.RecentRotations)
			})
		}
	})

	t.Run("fallback_to_last_active_at_when_cache_touch_empty", func(t *testing.T) {
		t.Parallel()
		var clockMu sync.Mutex
		curTime := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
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
					usage: harness.Usage{ContextUsedTokens: 35000, ContextWindowTokens: 200000, InputTokens: 35000},
				},
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 2 cold via last_active_at",
					usage: harness.Usage{ContextUsedTokens: 15000, ContextWindowTokens: 200000, InputTokens: 15000},
				},
			},
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
			{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
		}, nil)
		defer h.Close()
		h.nowFunc.Store(&nowFn)

		_, err := h.HandleInput(context.Background(), "coder", "initial turn", SendOptions{Source: "web"})
		tbMust(t, err)
		sess1, _ := h.store.Get("coder")

		_, err = h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "Fallback LastActiveAt",
			Summary: "Must trigger cold cut even when LastCacheTouchAt is cleared.",
		})
		tbMust(t, err)

		// Clear LastCacheTouchAt on session and binding, leaving only LastActiveAt.
		_, err = h.store.CommitTurnOutcome(state.TurnOutcomeCommit{
			BotID:     "coder",
			SessionID: sess1.ID,
			TurnUpdate: &state.TurnRecordUpdate{
				ClearCacheTouchAt: true,
				TouchAt:           curTime.UTC().Format(time.RFC3339),
			},
			Binding: &state.HarnessBinding{
				OwnerKind:        state.HarnessBindingOwnerSession,
				OwnerID:          sess1.ID,
				Harness:          "claude",
				RuntimeSessionID: sess1.RuntimeSessionID,
				LastProvider:     "anthropic",
				LastModel:        "claude-sonnet-4-6",
				LastContextTokens: 35000,
				LastCacheTouchAt: "",
				HostID:           h.HostID(),
				UpdatedAt:        curTime.UTC().Format(state.FixedWidthUTCFormat),
			},
		})
		tbMust(t, err)

		clockMu.Lock()
		curTime = curTime.Add(305 * time.Second)
		clockMu.Unlock()

		_, err = h.HandleInput(context.Background(), "coder", "return after 5m05s", SendOptions{Source: "web"})
		tbMust(t, err)
		sess2, _ := h.store.Get("coder")
		tbFailIf(t, sess2.ID == sess1.ID, "expected LastActiveAt fallback to trigger cold rotation for staged on_cold, stayed on %s", sess1.ID)
	})

	t.Run("no_staged_on_cold_does_not_misfire_at_low_context", func(t *testing.T) {
		t.Parallel()
		var clockMu sync.Mutex
		curTime := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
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
					usage: harness.Usage{ContextUsedTokens: 50000, ContextWindowTokens: 200000, InputTokens: 50000},
				},
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 2",
					usage: harness.Usage{ContextUsedTokens: 55000, ContextWindowTokens: 200000, InputTokens: 55000},
				},
			},
		}
		// AutoRotate off, no staged on_cold checkpoint.
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
			{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
		}, nil)
		defer h.Close()
		h.nowFunc.Store(&nowFn)

		_, err := h.HandleInput(context.Background(), "coder", "initial", SendOptions{Source: "web"})
		tbMust(t, err)
		sess1, _ := h.store.Get("coder")

		// Even 10 min (> 5m TTL) or 50 min (> 45m) at 50K (< 100K) without staged on_cold must NOT rotate.
		clockMu.Lock()
		curTime = curTime.Add(50 * time.Minute)
		clockMu.Unlock()

		_, err = h.HandleInput(context.Background(), "coder", "later without checkpoint", SendOptions{Source: "web"})
		tbMust(t, err)
		sess2, _ := h.store.Get("coder")
		tbFailIf(t, sess2.ID != sess1.ID, "without staged on_cold and below 100K, session must not rotate: got %s vs %s", sess2.ID, sess1.ID)
	})
}

// TestCompactContextConsecutiveOnColdMergeRestartAndConsume verifies that consecutive
// on_cold checkpoints on the same active session preserve all prior conclusions in
// chronological order (both in memory and SQLite sessions.handoff_note), survive Hub
// restarts, stay bounded with valid XML envelopes, consume cleanly without duplicating
// compaction_blocks on Turn 1, and wipe properly on after_turn/reset/clear.
func TestCompactContextConsecutiveOnColdMergeRestartAndConsume(t *testing.T) {
	t.Parallel()

	t.Run("merges_across_restart_and_consumes_without_duplicate_injection", func(t *testing.T) {
		t.Parallel()
		var clockMu sync.Mutex
		curTime := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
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

		th := &cacheTestHarness{
			kind: "claude",
			nextSpecs: []cacheTestTurnSpec{
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 1 done",
					usage: harness.Usage{ContextUsedTokens: 30000, ContextWindowTokens: 200000, InputTokens: 30000},
				},
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 2 warm",
					usage: harness.Usage{ContextUsedTokens: 45000, ContextWindowTokens: 200000, InputTokens: 45000},
				},
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 3 cold rotated",
					usage: harness.Usage{ContextUsedTokens: 16000, ContextWindowTokens: 200000, InputTokens: 16000},
				},
			},
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
			{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
		}, nil)
		defer h.Close()
		h.nowFunc.Store(&nowFn)

		_, err := h.HandleInput(context.Background(), "coder", "start phase 1", SendOptions{Source: "web"})
		tbMust(t, err)
		sess1, _ := h.store.Get("coder")

		advance(time.Second)
		cp1, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:              "Milestone 1 Schema",
			Summary:            "Conclusion M1: use SQLite WAL mode.",
			ConfirmedDecisions: []string{"WAL mode enabled"},
			KeyFiles:           []string{"internal/state/db.go"},
		})
		tbMust(t, err)
		tbFailIf(t, cp1.EffectiveTiming != "on_cold", "expected on_cold for M1, got %+v", cp1)

		// Warm turn 2 + Milestone 2 on_cold on the same session.
		advance(60 * time.Second)
		_, err = h.HandleInput(context.Background(), "coder", "start phase 2", SendOptions{Source: "web"})
		tbMust(t, err)
		advance(time.Second)
		cp2, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:              "Milestone 2 Auth",
			Summary:            "Conclusion M2: RS256 token verification.",
			ConfirmedDecisions: []string{"RS256 enforced"},
			KeyFiles:           []string{"internal/channel/auth.go"},
		})
		tbMust(t, err)
		tbFailIf(t, cp2.EffectiveTiming != "on_cold", "expected on_cold for M2, got %+v", cp2)

		// Both M1 and M2 must exist in chronological order in SQLite sessions.handoff_note.
		persisted12, _ := h.store.Get("coder")
		idx1 := strings.Index(persisted12.HandoffNote, "Conclusion M1: use SQLite WAL mode.")
		idx2 := strings.Index(persisted12.HandoffNote, "Conclusion M2: RS256 token verification.")
		tbFailIf(t, idx1 < 0 || idx2 < 0 || idx1 >= idx2,
			"expected M1 before M2 in persisted sessions.handoff_note, got:\n%s", persisted12.HandoffNote)

		// Simulate Hub restart (wipe in-memory lane compact state), then stage Milestone 3.
		h.lanesMu.RLock()
		lane := h.lanes["coder"]
		h.lanesMu.RUnlock()
		lane.compact.clearAllRotateState()

		advance(time.Second)
		cp3, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:              "Milestone 3 Limiter",
			Summary:            "Conclusion M3: token bucket at 100rps.",
			ConfirmedDecisions: []string{"100rps limit"},
			KeyFiles:           []string{"internal/hub/limiter.go"},
		})
		tbMust(t, err)
		tbFailIf(t, cp3.EffectiveTiming != "on_cold", "expected on_cold for M3, got %+v", cp3)

		// All 3 milestones must survive across restart in chronological order.
		persisted123, _ := h.store.Get("coder")
		p1 := strings.Index(persisted123.HandoffNote, "Conclusion M1: use SQLite WAL mode.")
		p2 := strings.Index(persisted123.HandoffNote, "Conclusion M2: RS256 token verification.")
		p3 := strings.Index(persisted123.HandoffNote, "Conclusion M3: token bucket at 100rps.")
		tbFailIf(t, p1 < 0 || p2 < 0 || p3 < 0 || !(p1 < p2 && p2 < p3),
			"expected M1 < M2 < M3 after restart merge, got:\n%s", persisted123.HandoffNote)

		// Simulate another restart, then advance past 5m Claude TTL (305s) and run Turn 3.
		lane.compact.clearAllRotateState()
		advance(305 * time.Second)
		_, err = h.HandleInput(context.Background(), "coder", "continue after restart and cooldown", SendOptions{Source: "web"})
		tbMust(t, err)

		prev, hasPrev := h.store.LatestArchivedSession("coder")
		tbFailIf(t, !hasPrev || prev.ID != sess1.ID || prev.Status != "compacted",
			"expected sess1 archived as compacted, got hasPrev=%v prev=%+v", hasPrev, prev)
		tbFailIf(t, !strings.Contains(prev.HandoffNote, "Conclusion M1") ||
			!strings.Contains(prev.HandoffNote, "Conclusion M2") ||
			!strings.Contains(prev.HandoffNote, "Conclusion M3"),
			"archived HandoffNote must retain all 3 merged milestones, got:\n%s", prev.HandoffNote)

		// Turn 3 prompt must render M1 < M2 < M3 once via <pebble_compacted_block> and NOT duplicate via [Previous session handoff note].
		calls := th.getCalls()
		tbFailIf(t, len(calls) != 3, "expected 3 harness calls, got %d", len(calls))
		turn3Prompt := calls[2].Prompt
		b1 := strings.Index(turn3Prompt, `<pebble_compacted_block id="`+cp1.Block.ID+`"`)
		b2 := strings.Index(turn3Prompt, `<pebble_compacted_block id="`+cp2.Block.ID+`"`)
		b3 := strings.Index(turn3Prompt, `<pebble_compacted_block id="`+cp3.Block.ID+`"`)
		tbFailIf(t, b1 < 0 || b2 < 0 || b3 < 0 || !(b1 < b2 && b2 < b3),
			"Turn 3 prompt must render M1 < M2 < M3 chronologically, got:\n%s", turn3Prompt)
		tbFailIf(t, strings.Contains(turn3Prompt, "[Previous session handoff note]"),
			"merged compaction handoff must not duplicate rendered compaction blocks, got:\n%s", turn3Prompt)
		for _, needle := range []string{"Conclusion M1: use SQLite WAL mode.", "Conclusion M2: RS256 token verification.", "Conclusion M3: token bucket at 100rps."} {
			tbFailIf(t, strings.Count(turn3Prompt, needle) != 1, "expected %q exactly once in Turn 3 prompt, got %d", needle, strings.Count(turn3Prompt, needle))
		}

		// Verify filterUnrenderedCompactionHandoff preserves an unrendered block while dropping rendered ones.
		partialFormatted := fmt.Sprintf(`<pebble_compacted_block id="%s" tier="1">M3</pebble_compacted_block>`, cp3.Block.ID)
		filtered := filterUnrenderedCompactionHandoff(stripCarryoverBlock(prev.HandoffNote), partialFormatted)
		tbFailIf(t, !strings.Contains(filtered, cp1.Block.ID) || !strings.Contains(filtered, cp2.Block.ID) || strings.Contains(filtered, cp3.Block.ID),
			"expected unrendered M1/M2 retained and rendered M3 skipped, got:\n%s", filtered)
	})

	t.Run("bounded_length_dedup_and_clean_reset_clear", func(t *testing.T) {
		t.Parallel()
		th := &cacheTestHarness{kind: "claude"}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
			{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
		}, nil)
		defer h.Close()

		sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
		tbMust(t, err)

		// Stage 12 verbose on_cold milestones -> merged handoff must stay <= maxStagedOnColdHandoffRunes with valid XML tags.
		for i := 1; i <= 12; i++ {
			_, err = h.CheckpointSession("coder", "coder", CheckpointSessionInput{
				Topic:   fmt.Sprintf("Burst Milestone %02d", i),
				Summary: fmt.Sprintf("Key conclusion %02d: %s", i, strings.Repeat("verbose detail ", 40)),
				Timing:  "on_cold",
			})
			tbMust(t, err)
		}
		cur, ok := h.store.Get("coder")
		tbFailIf(t, !ok || cur.ID != sess.ID, "expected same active session")
		noteRunes := utf8.RuneCountInString(stripCarryoverBlock(cur.HandoffNote))
		tbFailIf(t, noteRunes > maxStagedOnColdHandoffRunes, "merged on_cold handoff exceeded cap %d: got %d", maxStagedOnColdHandoffRunes, noteRunes)
		tbFailIf(t, strings.Count(cur.HandoffNote, pebbleCompactOpenTagPrefix) != strings.Count(cur.HandoffNote, pebbleCompactCloseTag),
			"merged handoff has unbalanced XML tags:\n%s", cur.HandoffNote)
		tbFailIf(t, !strings.Contains(cur.HandoffNote, "Burst Milestone 12"),
			"newest milestone must be retained in bounded merged handoff, got:\n%s", cur.HandoffNote)

		// Re-merging identical block ID deduplicates cleanly without doubling.
		deduped := mergeStagedOnColdHandoff(cur.HandoffNote, cur.HandoffNote, "")
		tbFailIf(t, strings.Count(deduped, "Burst Milestone 12") != 1, "re-merging identical staged handoff duplicated entries:\n%s", deduped)

		// ResetSession must wipe staged on_cold handoff in memory and archived SQLite row.
		resetPrev, existed, err := h.ResetSession("coder")
		tbMust(t, err)
		tbFailIf(t, !existed || resetPrev.Status != "reset" || resetPrev.HandoffNote != "",
			"ResetSession must clear staged handoff_note, got %+v", resetPrev)
		h.lanesMu.RLock()
		lane := h.lanes["coder"]
		h.lanesMu.RUnlock()
		tbFailIf(t, lane.compact.hasOnColdHandoffForSession(sess.ID), "ResetSession must clear in-memory onColdHandoffNote")

		// Stage again on new session, then ClearSession must also wipe both memory and SQLite.
		sess2, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
		tbMust(t, err)
		_, err = h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "Before clear",
			Summary: "Must vanish on /clear.",
			Timing:  "on_cold",
		})
		tbMust(t, err)
		clearedPrev, existed, err := h.ClearSession("coder")
		tbMust(t, err)
		tbFailIf(t, !existed || clearedPrev.Status != "cleared" || clearedPrev.HandoffNote != "",
			"ClearSession must clear staged handoff_note, got %+v", clearedPrev)
		tbFailIf(t, lane.compact.hasOnColdHandoffForSession(sess2.ID), "ClearSession must clear in-memory onColdHandoffNote")
	})

	t.Run("after_turn_upgrade_merges_prior_on_cold_and_dedups_turn1", func(t *testing.T) {
		t.Parallel()
		th := &cacheTestHarness{
			kind: "claude",
			nextSpecs: []cacheTestTurnSpec{
				{
					provider: "anthropic", model: "claude-sonnet-4-6", text: "turn 1 after upgrade",
					usage: harness.Usage{ContextUsedTokens: 14000, ContextWindowTokens: 200000},
				},
			},
		}
		h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
			{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-sonnet-4-6"},
		}, nil)
		defer h.Close()

		sess, err := h.store.EnsureActiveSession("coder", "claude", "claude-sonnet-4-6")
		tbMust(t, err)

		// Stage Milestone 1 via auto on_cold at 40K (20%).
		_, err = h.store.CommitTurnOutcome(state.TurnOutcomeCommit{
			BotID: "coder", SessionID: sess.ID,
			TurnUpdate: &state.TurnRecordUpdate{ContextTokens: 40000, ContextWindowTokens: 200000, IncrementTurn: true},
		})
		tbMust(t, err)
		cp1, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "Early milestone",
			Summary: "Early conclusion 7711.",
		})
		tbMust(t, err)
		tbFailIf(t, cp1.EffectiveTiming != "on_cold", "expected on_cold at 20%%, got %+v", cp1)

		// Context rises to 136K (68% >= 65%): next compact_context auto-upgrades to after_turn (idle -> rotates immediately).
		_, err = h.store.CommitTurnOutcome(state.TurnOutcomeCommit{
			BotID: "coder", SessionID: sess.ID,
			TurnUpdate: &state.TurnRecordUpdate{ContextTokens: 136000, ContextWindowTokens: 200000, IncrementTurn: true},
		})
		tbMust(t, err)
		cp2, err := h.CheckpointSession("coder", "coder", CheckpointSessionInput{
			Topic:   "High-watermark milestone",
			Summary: "High conclusion 8822.",
		})
		tbMust(t, err)
		tbFailIf(t, cp2.EffectiveTiming != "after_turn" || !cp2.Rotated, "expected auto after_turn rotation at 68%%, got %+v", cp2)

		prev, hasPrev := h.store.LatestArchivedSession("coder")
		tbFailIf(t, !hasPrev || prev.Status != "compacted" || !strings.Contains(prev.HandoffNote, "Early conclusion 7711.") || !strings.Contains(prev.HandoffNote, "High conclusion 8822."),
			"archived HandoffNote must retain merged M1 + M2, got %+v", prev)

		h.lanesMu.RLock()
		lane := h.lanes["coder"]
		h.lanesMu.RUnlock()
		tbFailIf(t, lane.compact.hasOnColdHandoffForSession(sess.ID), "onColdHandoffNote must be cleared after hot rotation")

		_, err = h.HandleInput(context.Background(), "coder", "start fresh after upgrade", SendOptions{Source: "web"})
		tbMust(t, err)
		calls := th.getCalls()
		tbFailIf(t, len(calls) != 1, "expected 1 call, got %d", len(calls))
		p := calls[0].Prompt
		tbFailIf(t, strings.Contains(p, "[Previous session handoff note]"), "Turn 1 must not duplicate compacted blocks via handoff note:\n%s", p)
		tbFailIf(t, strings.Count(p, "Early conclusion 7711.") != 1 || strings.Count(p, "High conclusion 8822.") != 1,
			"expected both conclusions exactly once in Turn 1 prompt, got:\n%s", p)
	})
}

// TestCompactContext3TierPromptInstructionsAndSoftReminderAlignment verifies that the
// platform instructions, compaction doctrine, and 50% soft reminder badge all match the
// 3-tier watermark strategy (<65% on_cold, >=65% after_turn, 75% hard / 90% cliff).
func TestCompactContext3TierPromptInstructionsAndSoftReminderAlignment(t *testing.T) {
	t.Parallel()

	// 1. Platform instructions (SSOT for _shared/PEBBLE.md and AGY .agents/rules/pebble.md).
	plat := config.PlatformInstructionsText()
	for _, want := range []string{"compact_context(", "on_cold", "<65%", "after_turn", ">=65%"} {
		tbFailIf(t, !strings.Contains(plat, want), "PlatformInstructionsText missing %q:\n%s", want, plat)
	}

	// 2. System compaction doctrine.
	for _, want := range []string{"<65%", `timing="on_cold"`, ">=65%", `timing="after_turn"`, "75%"} {
		tbFailIf(t, !strings.Contains(pebbleCompactionSystemDoctrine, want), "pebbleCompactionSystemDoctrine missing %q:\n%s", want, pebbleCompactionSystemDoctrine)
	}
	tbFailIf(t, strings.Contains(pebbleCompactionSystemDoctrine, "<50%") || strings.Contains(pebbleCompactionSystemDoctrine, ">=50%"),
		"pebbleCompactionSystemDoctrine must not retain legacy 50%% hot-rotation guidance:\n%s", pebbleCompactionSystemDoctrine)

	// 3. Soft reminder badge alignment across <50%, 50%-64%, and >=65%.
	tbFailIf(t, formatContextBudgetBadge(98000, 200000) != "", "expected empty badge below 50%%")

	midBadge := formatContextBudgetBadge(110000, 200000)
	tbFailIf(t, !strings.Contains(midBadge, "[Context: 55% (110K/200K)") ||
		!strings.Contains(midBadge, "on_cold") ||
		!strings.Contains(midBadge, "<65%") ||
		!strings.Contains(midBadge, ">=65%") ||
		!strings.Contains(midBadge, "after_turn"),
		"50%%-64%% badge must steer default on_cold and mention >=65%% after_turn upgrade, got:\n%s", midBadge)

	highBadge := formatContextBudgetBadge(130000, 200000)
	tbFailIf(t, !strings.Contains(highBadge, "[Context: 65% (130K/200K)") ||
		!strings.Contains(highBadge, ">=65%") ||
		!strings.Contains(highBadge, "after_turn") ||
		!strings.Contains(highBadge, "75%"),
		">=65%% badge must highlight high watermark auto after_turn before 75%% hard compact, got:\n%s", highBadge)

	// 4. End-to-end cliff-capped model badge uses effective budget (claude-haiku-5.5: 120K effective budget).
	th := &cacheTestHarness{
		kind:              "claude",
		nativeAutoCompact: true,
		nextSpecs: []cacheTestTurnSpec{
			{provider: "anthropic", model: "claude-haiku-5.5", text: "t1", usage: harness.Usage{ContextUsedTokens: 66000, ContextWindowTokens: 200000}},
			{provider: "anthropic", model: "claude-haiku-5.5", text: "t2", usage: harness.Usage{ContextUsedTokens: 80000, ContextWindowTokens: 200000}},
			{provider: "anthropic", model: "claude-haiku-5.5", text: "t3", usage: harness.Usage{ContextUsedTokens: 82000, ContextWindowTokens: 200000}},
		},
	}
	sc := &config.SessionContextConfig{
		CompactionMode:          config.CompactionModeAuto,
		ContextWindowTokens:     200000,
		SoftCompactThresholdPct: 50,
		AutoCompactThresholdPct: 75,
		IdleCompactGraceSec:     -1,
	}
	h, _, _ := newCacheTestHub(t, th, []config.BotConfig{
		{ID: "coder", Name: "Coder", Harness: "claude", Model: "claude-haiku-5.5"},
	}, sc)
	defer h.Close()

	_, err := h.HandleInput(context.Background(), "coder", "step 1", SendOptions{Source: "web"})
	tbMust(t, err)
	_, err = h.HandleInput(context.Background(), "coder", "step 2", SendOptions{Source: "web"})
	tbMust(t, err)
	_, err = h.HandleInput(context.Background(), "coder", "step 3", SendOptions{Source: "web"})
	tbMust(t, err)

	calls := th.getCalls()
	tbFailIf(t, len(calls) < 3, "expected 3 calls, got %d", len(calls))
	// Turn 2: 66K / 120K = 55% -> 50%-64% on_cold badge.
	tbFailIf(t, !strings.Contains(calls[1].Prompt, "[Context: 55% (66K/120K)") || !strings.Contains(calls[1].Prompt, "on_cold"),
		"turn 2 on haiku-5.5 must emit cliff-aligned 55%% on_cold badge, got:\n%s", calls[1].Prompt)
	// Turn 3: 80K / 120K = 66% -> >=65% high watermark after_turn badge.
	tbFailIf(t, !strings.Contains(calls[2].Prompt, "[Context: 66% (80K/120K)") || !strings.Contains(calls[2].Prompt, "High watermark (>=65%)"),
		"turn 3 on haiku-5.5 must emit cliff-aligned 66%% high-watermark badge, got:\n%s", calls[2].Prompt)
}
