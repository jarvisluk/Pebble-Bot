package execplane

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"context"
	"testing"
)

type usageMockHarness struct{}

func (u *usageMockHarness) Kind() string                             { return "usage-mock" }
func (u *usageMockHarness) Label() string                            { return "usage-mock" }
func (u *usageMockHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (u *usageMockHarness) Close()                                   {}
func (u *usageMockHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if opts.OnUsage != nil {
		opts.OnUsage(33000, 200000)
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "s1",
		Text:      "ok",
		Usage:     harness.Usage{ContextUsedTokens: 33000, ContextWindowTokens: 200000},
	}, nil
}

func TestLocalExecutorForwardsOnUsage(t *testing.T) {
	reg := harness.NewRegistry()
	reg.Register(&usageMockHarness{})
	exec := NewLocalExecutor(LocalExecutorConfig{PeerID: "local", Harnesses: reg})
	var gotUsed, gotWin int
	_, err := exec.RunTurn(context.Background(), TurnRequest{
		TaskID: "tsk_local_usage",
		Bot:    config.BotConfig{ID: "b1", Harness: "usage-mock"},
		Prompt: "hi",
		OnUsage: func(usedTokens, windowTokens int) {
			gotUsed, gotWin = usedTokens, windowTokens
		},
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if gotUsed != 33000 || gotWin != 200000 {
		t.Fatalf("expected OnUsage(33000, 200000), got (%d, %d)", gotUsed, gotWin)
	}
}
