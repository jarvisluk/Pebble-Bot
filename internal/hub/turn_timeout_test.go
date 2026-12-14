package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"sync"
	"testing"
)

type captureTimeoutHarness struct {
	mu      sync.Mutex
	seenSec []int
}

func (c *captureTimeoutHarness) Kind() string                           { return "capture-timeout" }
func (c *captureTimeoutHarness) Label() string                          { return "CaptureTimeout" }
func (c *captureTimeoutHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (c *captureTimeoutHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	c.mu.Lock()
	c.seenSec = append(c.seenSec, opts.Bot.TimeoutSec)
	c.mu.Unlock()
	return &harness.TurnResult{
		BotID: opts.Bot.ID,
		Text:  "ok",
	}, nil
}
func (c *captureTimeoutHarness) Close() {}

func TestLegacyDefaultTimeoutUpgradedOnWakeupTurn(t *testing.T) {
	root := t.TempDir()
	hFake := &captureTimeoutHarness{}
	reg := harness.NewRegistry()
	reg.Register(hFake)

	cfg := &config.HubConfig{
		ProjectRoot: root,
		SharedDir:   root + "/_shared",
		Bots: []config.BotConfig{
			{ID: "forge", Name: "Forge", Harness: "capture-timeout", Workspace: root + "/forge", TimeoutSec: config.LegacyDefaultBotTimeoutSec},
			{ID: "custom", Name: "Custom", Harness: "capture-timeout", Workspace: root + "/custom", TimeoutSec: 600},
		},
	}
	h := New(cfg, nil, nil, reg)
	defer h.Close()

	if _, err := h.Send(context.Background(), "forge", "[Async reply from bot:forge (task=tsk_1)]\ndone", SendOptions{
		Source:    "bot_reply:tsk_1",
		FromBotID: "forge",
	}); err != nil {
		t.Fatalf("forge wakeup turn failed: %v", err)
	}
	if _, err := h.Send(context.Background(), "custom", "hello", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("custom turn failed: %v", err)
	}

	hFake.mu.Lock()
	defer hFake.mu.Unlock()
	if len(hFake.seenSec) != 2 {
		t.Fatalf("expected 2 turns, got %d", len(hFake.seenSec))
	}
	if hFake.seenSec[0] != config.DefaultBotTimeoutSec {
		t.Fatalf("legacy 300s wakeup turn got TimeoutSec=%d, want %d", hFake.seenSec[0], config.DefaultBotTimeoutSec)
	}
	if hFake.seenSec[1] != 600 {
		t.Fatalf("explicit 600s turn got TimeoutSec=%d, want 600", hFake.seenSec[1])
	}
}
