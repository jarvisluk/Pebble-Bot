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

func (c *captureTimeoutHarness) Kind() string                             { return "capture-timeout" }
func (c *captureTimeoutHarness) Label() string                            { return "CaptureTimeout" }
func (c *captureTimeoutHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (c *captureTimeoutHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	c.mu.Lock()
	c.seenSec = append(c.seenSec, opts.Bot.TimeoutSec)
	c.mu.Unlock()
	return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
}
func (c *captureTimeoutHarness) Close() {}
func TestLegacyDefaultTimeoutUpgradedOnWakeupTurn(t *testing.T) {
	root, hFake, reg := t.TempDir(), &captureTimeoutHarness{}, harness.NewRegistry()
	reg.Register(hFake)
	cfg := &config.HubConfig{ProjectRoot: root, SharedDir: root + "/_shared", Bots: []config.BotConfig{{ID: "forge", Name: "Forge", Harness: "capture-timeout", Workspace: root + "/forge", TimeoutSec: config.LegacyDefaultBotTimeoutSec}, {ID: "custom", Name: "Custom", Harness: "capture-timeout", Workspace: root + "/custom", TimeoutSec: 600}}}
	h := New(cfg, nil, nil, reg)
	defer h.Close()
	tbMustf(t, tbDrop1(h.Send(context.Background(), "forge", "[Async reply from bot:forge (task=tsk_1)]\ndone", SendOptions{Source: "bot_reply:tsk_1", FromBotID: "forge"})), "forge wakeup turn failed: %v")
	tbMustf(t, tbDrop1(h.Send(context.Background(), "custom", "hello", SendOptions{Source: "web"})), "custom turn failed: %v")
	hFake.mu.Lock()
	defer hFake.mu.Unlock()
	tbLazyF(t, len(hFake.seenSec) != 2, "expected 2 turns, got %d", func() []any { return []any{len(hFake.seenSec)} })
	tbFailIf(t, hFake.seenSec[0] != config.DefaultBotTimeoutSec, "legacy 300s wakeup turn got TimeoutSec=%d, want %d", hFake.seenSec[0], config.DefaultBotTimeoutSec)
	tbFailIf(t, hFake.seenSec[1] != 600, "explicit 600s turn got TimeoutSec=%d, want 600", hFake.seenSec[1])
}
