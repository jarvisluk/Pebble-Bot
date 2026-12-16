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
