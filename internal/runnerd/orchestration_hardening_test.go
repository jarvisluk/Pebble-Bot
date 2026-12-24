package runnerd

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"errors"
	"testing"
)

func TestRunnerdForwardsContextWindowAndSessionResumeUnavailable(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	var gotWindow, gotCompactPct int
	mh := &mockHarness{
		kind: "fake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			gotWindow = opts.ContextWindowTokens
			gotCompactPct = opts.AutoCompactThresholdPct
			return nil, harness.WrapSessionResumeUnavailable("fake", opts.SessionID, "thread_resume_failed", errors.New("thread not found"))
		},
	}
	srv, stop := startTestServer(t, stateDir, "0.2.52", "abc123", mh)
	defer stop()

	meta := srv.Meta()
	c := NewClient(ClientOptions{StateDir: stateDir, MetaOverride: &meta})
	_, err := c.StartRun(context.Background(), nil, StartRunRequest{
		RunID:       "run-resume-unavail",
		OwnerKind:   "bot",
		OwnerID:     "forge",
		HarnessKind: "fake",
		Options: SerializableRunOptions{
			Bot:                     config.BotConfig{ID: "forge", Harness: "fake"},
			SessionID:               "sess-stale-99",
			Prompt:                  "continue",
			ContextWindowTokens:     200000,
			AutoCompactThresholdPct: 82,
		},
	}, RunCallbacks{})

	if !errors.Is(err, harness.ErrSessionResumeUnavailable) {
		t.Fatalf("expected harness.ErrSessionResumeUnavailable over runnerd wire protocol, got %v", err)
	}
	if gotWindow != 200000 || gotCompactPct != 82 {
		t.Fatalf("expected ContextWindowTokens=200000 AutoCompactThresholdPct=82 forwarded, got %d / %d", gotWindow, gotCompactPct)
	}
}

func TestRunnerdForwardsOnUsage(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	mh := &mockHarness{
		kind: "fake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.OnUsage != nil {
				opts.OnUsage(48000, 1000000)
				opts.OnUsage(96000, 1000000)
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "sess-usage-1",
				Text:      "done",
				Usage:     harness.Usage{ContextUsedTokens: 96000, ContextWindowTokens: 1000000},
			}, nil
		},
	}
	srv, stop := startTestServer(t, stateDir, "0.2.52", "abc123", mh)
	defer stop()

	meta := srv.Meta()
	c := NewClient(ClientOptions{StateDir: stateDir, MetaOverride: &meta})
	type usageSample struct {
		used, window int
	}
	var samples []usageSample
	res, err := c.StartRun(context.Background(), nil, StartRunRequest{
		RunID:       "run-usage-stream",
		OwnerKind:   "task",
		OwnerID:     "tsk_usage_1",
		HarnessKind: "fake",
		Options: SerializableRunOptions{
			Bot:    config.BotConfig{ID: "forge", Harness: "fake"},
			Prompt: "work",
		},
	}, RunCallbacks{
		OnUsage: func(usedTokens, windowTokens int) {
			samples = append(samples, usageSample{used: usedTokens, window: windowTokens})
		},
	})
	if err != nil {
		t.Fatalf("StartRun failed: %v", err)
	}
	if res == nil || res.Usage.ContextUsedTokens != 96000 {
		t.Fatalf("unexpected TurnResult: %+v", res)
	}
	if len(samples) != 2 || samples[0] != (usageSample{48000, 1000000}) || samples[1] != (usageSample{96000, 1000000}) {
		t.Fatalf("expected 2 forwarded OnUsage frames, got %+v", samples)
	}
}
