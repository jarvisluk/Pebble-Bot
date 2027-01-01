package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestModelHarnessFailureWindowBlastRadiusAndRecommendation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&taskTestHarness{kind: "claude"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Harness: "claude", Model: "claude-sonnet-4-6", Workspace: filepath.Join(tmp, "alpha")},
			{ID: "beta", Name: "Beta", Harness: "claude", Model: "claude-sonnet-4-6", Workspace: filepath.Join(tmp, "beta")},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	var nowMu sync.Mutex
	curNow := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	h.setNowFunc(func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return curNow
	})
	setNow := func(ts time.Time) {
		nowMu.Lock()
		curNow = ts
		nowMu.Unlock()
	}

	// Single failure -> not concentrated yet.
	h.RecordModelHarnessFailure("claude", "claude-sonnet-4-6", ModelFailureKindQuota, "alpha", "tsk_1")
	sum1 := h.QueryModelHarnessFailureWindow("claude", "claude-sonnet-4-6")
	tbGotEq(t, sum1.SameModelFailures, 1, "expected 1 same-model failure, got %d")
	tbGotEq(t, sum1.SameModelTasks, 1, "expected 1 affected task, got %d")
	tbGotEq(t, sum1.SameModelBots, 1, "expected 1 affected bot, got %d")
	tbFailIf(t, sum1.Concentrated, "single failure should not be concentrated")

	// Failures across multiple tasks & bots within 15 minutes (429 + auth + crash).
	setNow(curNow.Add(3 * time.Minute))
	h.RecordModelHarnessFailure("claude", "claude-sonnet-4-6", ModelFailureKindAuth, "beta", "tsk_2")
	setNow(curNow.Add(3 * time.Minute))
	h.RecordModelHarnessFailure("claude", "claude-sonnet-4-6", ModelFailureKindCrash, "alpha", "tsk_3")

	sum := h.QueryModelHarnessFailureWindow("claude", "claude-sonnet-4-6")
	tbGotEq(t, sum.SameModelFailures, 3, "expected 3 same-model failures, got %d")
	tbGotEq(t, sum.SameModelTasks, 3, "expected 3 affected tasks, got %d")
	tbGotEq(t, sum.SameModelBots, 2, "expected 2 affected bots, got %d")
	tbGotEq(t, sum.ByKind[ModelFailureKindQuota], 1, "expected 1 quota failure, got %d")
	tbGotEq(t, sum.ByKind[ModelFailureKindAuth], 1, "expected 1 auth failure, got %d")
	tbGotEq(t, sum.ByKind[ModelFailureKindCrash], 1, "expected 1 crash failure, got %d")
	tbFailIf(t, !sum.Concentrated, "expected concentrated=true across 3 tasks / 2 bots")
	tbFailIf(t, !strings.Contains(sum.Recommendation, "switch to a fallback model/harness or pause new dispatches"),
		"expected switch/pause recommendation, got %q", sum.Recommendation)

	// Advance past 15-minute window: all old events expire cleanly.
	setNow(curNow.Add(16 * time.Minute))
	sumExpired := h.QueryModelHarnessFailureWindow("claude", "claude-sonnet-4-6")
	tbGotEq(t, sumExpired.SameHarnessFailures, 0, "expected 0 failures after 15m window elapsed, got %d")
	tbFailIf(t, sumExpired.Concentrated, "expected concentrated=false after window expiration")
}

func TestTaskAutoRetryCrashRecoveryAndGlobalWindowInWakeSummary(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	var taskAttempts atomic.Int32
	var coordMu sync.Mutex
	var coordPrompts []string
	th := &taskTestHarness{
		kind: "retryctx",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] != "" {
				n := taskAttempts.Add(1)
				if n == 1 {
					return nil, errors.New("HTTP 503 service unavailable")
				}
				return nil, errors.New("HTTP 429 too many requests")
			}
			coordMu.Lock()
			coordPrompts = append(coordPrompts, opts.Prompt)
			coordMu.Unlock()
			return &harness.TurnResult{Text: "NO_REPLY"}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Harness: "retryctx", Model: "model-x", Workspace: filepath.Join(tmp, "ops")},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.setTurnRetryBackoff(func(int) time.Duration { return time.Millisecond })

	// Seed a peer failure on another bot/task using the same model within 15m so blast radius is concentrated.
	h.RecordModelHarnessFailure("retryctx", "model-x", ModelFailureKindQuota, "other-bot", "tsk_peer_1")

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:         "ops",
		Kind:          state.TaskKindWorker,
		Title:         "Quota Fail Task",
		Prompt:        "do work",
		Harness:       "retryctx",
		Model:         "model-x",
		Delivery:      state.TaskDeliveryWake,
		RecoveryCount: 1, // simulate 1 prior crash recovery
	})
	tbMust(t, err)

	finished, err := h.WaitTask(context.Background(), tk.ID)
	tbMust(t, err)
	tbGotEq(t, finished.Status, state.TaskStatusPausedQuota, "expected task paused_quota, got %s")

	stats := h.TaskRetryCrashSnapshot(tk.ID)
	tbFailIf(t, stats.AutoRetries < 1, "expected cumulative autoRetries >= 1, got %+v", stats)
	tbGotEq(t, stats.CrashRecoveries, 1, "expected cumulative crashRecoveries == 1, got %d")

	waitCondition(t, 3*time.Second, "coordinator wake summary includes retry/crash stats and 15m window", func() bool {
		coordMu.Lock()
		defer coordMu.Unlock()
		for _, p := range coordPrompts {
			if strings.Contains(p, tk.ID) &&
				strings.Contains(p, "Task recovery history: autoRetries=") &&
				strings.Contains(p, "crashRecoveries=1") &&
				strings.Contains(p, "Last 15m global failures:") &&
				strings.Contains(p, "model model-x:") &&
				strings.Contains(p, "Recommendation: Concentrated failures detected") {
				return true
			}
		}
		return false
	})
}
