package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"math"
	"path/filepath"
	"sync"
	"testing"
)

type pricingFallbackHarness struct {
	mu    sync.Mutex
	calls int
	turns []func(opts harness.RunOptions) *harness.TurnResult
}

func (p *pricingFallbackHarness) Kind() string                             { return "pricingfake" }
func (p *pricingFallbackHarness) Label() string                            { return "Pricing Fake" }
func (p *pricingFallbackHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (p *pricingFallbackHarness) Close()                                   {}
func (p *pricingFallbackHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	p.mu.Lock()
	idx := p.calls
	p.calls++
	fn := p.turns[idx]
	p.mu.Unlock()
	return fn(opts), nil
}

func TestTurnAndTaskPricingFallback(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbFailIf(t, err != nil, "new store: %v", err)
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbFailIf(t, err != nil, "new message store: %v", err)

	fake := &pricingFallbackHarness{
		turns: []func(opts harness.RunOptions) *harness.TurnResult{
			// Turn 1: tokens without CostUSD and empty res.Model -> falls back to bot.Model ("openai/gpt-6.2-sol-high").
			// InputIncludesCache=true: 50k uncached ($2/M=$0.10) + 50k cacheRead ($0.10/M=$0.005) + 10k out ($10/M=$0.10) = $0.205
			func(opts harness.RunOptions) *harness.TurnResult {
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "ses_price_1",
					Text:      "fallback priced reply",
					Usage: harness.Usage{
						InputTokens:        100_000,
						OutputTokens:       10_000,
						CacheReadTokens:    50_000,
						InputIncludesCache: true,
					},
				}
			},
			// Turn 2: positive CLI-reported CostUSD -> must NEVER be overwritten.
			func(opts harness.RunOptions) *harness.TurnResult {
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "ses_price_1",
					Text:      "cli priced reply",
					Usage: harness.Usage{
						CostUSD:      0.777,
						InputTokens:  100_000,
						OutputTokens: 10_000,
					},
				}
			},
			// Turn 3: task turn returning tokens without CostUSD and explicit res.Model.
			// claude-sonnet-5.5: 100k in ($2/M=$0.20) + 20k out ($10/M=$0.20) = $0.40
			func(opts harness.RunOptions) *harness.TurnResult {
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "ses_task_1",
					Model:     "anthropic/claude-sonnet-5.5",
					Text:      "task reply",
					Usage: harness.Usage{
						InputTokens:  100_000,
						OutputTokens: 20_000,
					},
				}
			},
		},
	}
	reg := harness.NewRegistry()
	reg.Register(fake)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{{
			ID:        "coder",
			Name:      "Coder",
			Workspace: filepath.Join(tmp, "workspaces", "coder"),
			Harness:   "pricingfake",
			Model:     "openai/gpt-6.2-sol-high",
		}},
	}
	h := New(cfg, store, msgStore, reg)
	defer h.Close()

	// Turn 1: fallback pricing fills CostUSD and persists to session + assistant message.
	res1, err := h.Send(context.Background(), "coder", "hello", SendOptions{})
	tbFailIf(t, err != nil, "turn 1 failed: %v", err)
	if math.Abs(res1.Usage.CostUSD-0.205) > 1e-6 {
		t.Fatalf("turn 1 CostUSD = %.6f, want 0.205", res1.Usage.CostUSD)
	}
	rec, ok := store.Get("coder")
	tbFailIf(t, !ok, "expected session record for coder")
	if math.Abs(rec.TotalCostUSD-0.205) > 1e-6 {
		t.Fatalf("session TotalCostUSD after turn 1 = %.6f, want 0.205", rec.TotalCostUSD)
	}
	msgs, _ := h.Messages("coder", 10)
	var assistantMsg *state.ChatMessage
	for i := range msgs {
		if msgs[i].Role == "assistant" && msgs[i].Text == "fallback priced reply" {
			assistantMsg = &msgs[i]
			break
		}
	}
	tbFailIf(t, assistantMsg == nil, "expected assistant message in timeline")
	if math.Abs(assistantMsg.CostUSD-0.205) > 1e-6 {
		t.Fatalf("assistant message CostUSD = %.6f, want 0.205", assistantMsg.CostUSD)
	}

	// Turn 2: positive CLI-reported CostUSD is preserved verbatim.
	res2, err := h.Send(context.Background(), "coder", "second turn", SendOptions{})
	tbFailIf(t, err != nil, "turn 2 failed: %v", err)
	if math.Abs(res2.Usage.CostUSD-0.777) > 1e-6 {
		t.Fatalf("turn 2 CostUSD = %.6f, want 0.777 (CLI value preserved)", res2.Usage.CostUSD)
	}
	rec2, ok := store.Get("coder")
	tbFailIf(t, !ok, "expected session record for coder after turn 2")
	if math.Abs(rec2.TotalCostUSD-(0.205+0.777)) > 1e-6 {
		t.Fatalf("session TotalCostUSD after turn 2 = %.6f, want 0.982", rec2.TotalCostUSD)
	}

	// Turn 3: task execution path fills fallback CostUSD using res.Model.
	task := &state.BotTask{
		ID:      "tsk_price_1",
		BotID:   "coder",
		Kind:    state.TaskKindWorker,
		Harness: "pricingfake",
	}
	taskRes, err := h.executeBotTaskTurn(context.Background(), task, "run worker", nil, TaskSpawnRequest{BotID: "coder"}, 0, false, 1, nil)
	tbFailIf(t, err != nil, "task turn failed: %v", err)
	if math.Abs(taskRes.Usage.CostUSD-0.40) > 1e-6 {
		t.Fatalf("task turn CostUSD = %.6f, want 0.40", taskRes.Usage.CostUSD)
	}
}
