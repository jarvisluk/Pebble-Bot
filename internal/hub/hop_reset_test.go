package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type hopLifecycleHarness struct {
	mu      sync.Mutex
	kind    string
	extraEnvs map[string][]map[string]string
	fn      func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (h *hopLifecycleHarness) Kind() string                             { return h.kind }
func (h *hopLifecycleHarness) Label() string                            { return "HopLifecycle" }
func (h *hopLifecycleHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (h *hopLifecycleHarness) Close()                                   {}
func (h *hopLifecycleHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	cp := make(map[string]string, len(opts.ExtraEnv))
	for k, v := range opts.ExtraEnv {
		cp[k] = v
	}
	h.mu.Lock()
	if h.extraEnvs == nil {
		h.extraEnvs = make(map[string][]map[string]string)
	}
	h.extraEnvs[opts.Bot.ID] = append(h.extraEnvs[opts.Bot.ID], cp)
	fn := h.fn
	h.mu.Unlock()
	if fn != nil {
		return fn(ctx, opts)
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_" + opts.Bot.ID, Text: "ok"}, nil
}

func newHopTestHub(t *testing.T, th harness.Harness, botIDs ...string) *Hub {
	t.Helper()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(th)
	bots := make([]config.BotConfig, 0, len(botIDs))
	for _, id := range botIDs {
		bots = append(bots, config.BotConfig{
			ID:        id,
			Name:      strings.ToUpper(id),
			Workspace: filepath.Join(tmp, "workspaces", id),
			Harness:   th.Kind(),
		})
	}
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        bots,
	}
	h := New(cfg, store, nil, reg)
	h.setTaskWakeCoalesceWindow(-1)
	t.Cleanup(h.Close)
	return h
}

func TestHopResetsAcrossUserTurnsNewResetAndBackgroundWakes(t *testing.T) {
	t.Parallel()
	var h *Hub
	wakeReceived := make(chan string, 8)
	var wakeCount atomic.Int32
	th := &hopLifecycleHarness{kind: "hoplife"}
	th.fn = func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		// Main-bot pooled turns must never receive PEBBLE_HOP in ExtraEnv.
		if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
			if _, leaked := opts.ExtraEnv["PEBBLE_HOP"]; leaked {
				return nil, fmt.Errorf("main-bot turn leaked PEBBLE_HOP=%q in ExtraEnv", opts.ExtraEnv["PEBBLE_HOP"])
			}
		}
		if strings.HasPrefix(opts.Prompt, "[Task completed:") {
			wakeCount.Add(1)
			wakeReceived <- opts.Prompt
			// During a wake turn, cross-bot collab (hop=1 < 4) must still work cleanly.
			if opts.Bot.ID == "prism" {
				if _, err := h.MessageBot(ctx, "prism", "helper", "post-wake-check", 0); err != nil {
					return nil, fmt.Errorf("cross-bot during wake turn failed: %w", err)
				}
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_" + opts.Bot.ID, Text: "wake-handled"}, nil
		}
		switch {
		case opts.Bot.ID == "prism" && strings.Contains(opts.Prompt, "high-hop-wake"):
			// Simulate a deep wake turn at MaxBotHopDepth: outgoing message_bot MUST be rejected.
			if _, err := h.MessageBot(ctx, "prism", "helper", "should-fail", 0); err == nil || !strings.Contains(err.Error(), "hop limit") {
				return nil, fmt.Errorf("expected hop limit error at depth %d, got: %v", MaxBotHopDepth, err)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_prism", Text: "deep-blocked-ok"}, nil
		case opts.Bot.ID == "prism" && (strings.Contains(opts.Prompt, "user-turn-collab") || strings.Contains(opts.Prompt, "user-turn-after-new") || strings.Contains(opts.Prompt, "user-turn-after-reset")):
			tag := "user-turn-collab"
			if strings.Contains(opts.Prompt, "user-turn-after-new") {
				tag = "user-turn-after-new"
			} else if strings.Contains(opts.Prompt, "user-turn-after-reset") {
				tag = "user-turn-after-reset"
			}
			// Cross-bot sync call must start from hop 0 and succeed.
			res, err := h.MessageBot(ctx, "prism", "helper", "peer-ping-"+tag, 0)
			if err != nil {
				return nil, fmt.Errorf("%s: MessageBot failed: %w", tag, err)
			}
			// Spawning a wake-delivery worker must inherit hop=0 so its completion wakes prism (NOT degraded).
			tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
				BotID:       "prism",
				CallerBotID: "prism",
				Title:       "worker-" + tag,
				Prompt:      "worker-work",
				Delivery:    state.TaskDeliveryWake,
			})
			if err != nil {
				return nil, fmt.Errorf("%s: SpawnTask failed: %w", tag, err)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_prism", Text: res.Text + "|" + tk.ID}, nil
		case strings.Contains(opts.Prompt, "worker-work"):
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_worker", Text: "worker-finished"}, nil
		default:
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_" + opts.Bot.ID, Text: "helper-reply"}, nil
		}
	}
	h = newHopTestHub(t, th, "prism", "helper")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1. Run a deep wake turn on prism at MaxBotHopDepth (4).
	resDeep, err := h.Send(ctx, "prism", "high-hop-wake", SendOptions{Source: "task:tsk_old", Hop: MaxBotHopDepth})
	if err != nil || resDeep.Text != "deep-blocked-ok" {
		t.Fatalf("deep wake turn failed: res=%+v err=%v", resDeep, err)
	}

	// 2. User sends a brand-new topic turn -> hop MUST reset to 0, collab succeeds, worker wake is NOT degraded.
	if _, err := h.HandleInput(ctx, "prism", "user-turn-collab", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("user-turn-collab failed: %v", err)
	}
	select {
	case w := <-wakeReceived:
		if !strings.Contains(w, "worker-user-turn-collab") {
			t.Fatalf("unexpected wake prompt: %s", w)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for worker wake after user-turn-collab (possible hop degradation)")
	}

	// 3. User runs /new (RotateSession) then starts a new turn -> hop MUST be 0, wake NOT degraded.
	if _, err := h.HandleInput(ctx, "prism", "/new", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("/new failed: %v", err)
	}
	if _, err := h.HandleInput(ctx, "prism", "user-turn-after-new", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("user-turn-after-new failed: %v", err)
	}
	select {
	case w := <-wakeReceived:
		if !strings.Contains(w, "worker-user-turn-after-new") {
			t.Fatalf("unexpected wake prompt after /new: %s", w)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for worker wake after /new (possible hop degradation)")
	}

	// 4. User runs /reset (ResetSession) then starts a new turn -> hop MUST be 0, wake NOT degraded.
	if _, err := h.HandleInput(ctx, "prism", "/reset", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("/reset failed: %v", err)
	}
	if _, err := h.HandleInput(ctx, "prism", "user-turn-after-reset", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("user-turn-after-reset failed: %v", err)
	}
	select {
	case w := <-wakeReceived:
		if !strings.Contains(w, "worker-user-turn-after-reset") {
			t.Fatalf("unexpected wake prompt after /reset: %s", w)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for worker wake after /reset (possible hop degradation)")
	}

	if got := wakeCount.Load(); got != 3 {
		t.Fatalf("expected 3 non-degraded background wakes, got %d", got)
	}
}

func TestBackgroundTaskHighHopDoesNotPolluteMainUserTurnAndViceVersa(t *testing.T) {
	t.Parallel()
	var h *Hub
	bgStarted := make(chan struct{})
	bgRelease := make(chan struct{})
	bgTaskIDCh := make(chan string, 1)
	th := &hopLifecycleHarness{kind: "hopiso"}
	th.fn = func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		switch opts.Prompt {
		case "bg-high-hop":
			tid := opts.ExtraEnv["PEBBLE_TASK_ID"]
			bgTaskIDCh <- tid
			close(bgStarted)
			// Background task at hop=4 must still be blocked from cross-bot calls.
			if _, err := h.MessageBot(WithCallerTaskID(ctx, tid), "prism", "helper", "loop", 0); err == nil || !strings.Contains(err.Error(), "hop limit") {
				return nil, fmt.Errorf("expected hop limit error inside hop=4 worker, got: %v", err)
			}
			select {
			case <-bgRelease:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_bg", Text: "bg-done"}, nil
		case "main-fresh-user-turn":
			// Main bot's fresh user turn MUST start at hop=0 even while bg-high-hop is running at hop=4!
			if _, err := h.MessageBot(ctx, "prism", "helper", "hello-from-main", 0); err != nil {
				return nil, fmt.Errorf("main bot user turn was polluted by bg task hop: %w", err)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_main", Text: "main-ok"}, nil
		default:
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_helper", Text: "helper-ok"}, nil
		}
	}
	h = newHopTestHub(t, th, "prism", "helper")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	bgTask, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "prism",
		Title:    "Old Deep Worker",
		Prompt:   "bg-high-hop",
		Delivery: state.TaskDeliverySilent,
		Hop:      MaxBotHopDepth,
	})
	if err != nil {
		t.Fatalf("SpawnTask bg: %v", err)
	}
	select {
	case <-bgStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for bg worker start")
	}
	bgTaskID := <-bgTaskIDCh
	defer close(bgRelease)

	// While bgTask is actively running with taskHops[bgTask.ID] == 4:
	// 1. Main bot's brand-new user turn MUST succeed with hop 0.
	res, err := h.HandleInput(ctx, "prism", "main-fresh-user-turn", SendOptions{Source: "web"})
	if err != nil || res.Text != "main-ok" {
		t.Fatalf("main user turn failed while hop=4 bg task running: res=%+v err=%v", res, err)
	}

	// 2. Direct /ask user command MUST also succeed (not polluted by bgTask).
	if _, err := h.HandleInput(ctx, "prism", "/ask helper direct-ask", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("/ask failed while hop=4 bg task running: %v", err)
	}

	// 3. Unrelated task at hop=0 must NOT be polluted by main bot's active hop.
	h.setActiveBotHop("prism", MaxBotHopDepth)
	defer h.clearActiveBotHop("prism")
	h.recordTaskHop("prism", "tsk_fresh_zero", 0)
	defer h.clearTaskHop("prism", "tsk_fresh_zero")
	if got := h.effectiveCallerHop("prism", "tsk_fresh_zero", 0); got != 0 {
		t.Fatalf("hop=0 task polluted by main bot hop: got %d, want 0", got)
	}
	if got := h.effectiveCallerHop("prism", bgTaskID, 0); got != MaxBotHopDepth {
		t.Fatalf("hop=%d bg task lost its hop: got %d", MaxBotHopDepth, got)
	}
	_ = bgTask
}

func TestSyncAndAsyncCircularCallsStillEnforceHopLimit(t *testing.T) {
	t.Parallel()
	var h *Hub
	var syncChainCalls atomic.Int32
	th := &hopLifecycleHarness{kind: "hoploop"}
	th.fn = func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		if strings.Contains(opts.Prompt, "sync-chain") {
			syncChainCalls.Add(1)
			nextMap := map[string]string{"b0": "b1", "b1": "b2", "b2": "b3", "b3": "b4", "b4": "b5"}
			if next, ok := nextMap[opts.Bot.ID]; ok {
				if _, err := h.MessageBot(ctx, opts.Bot.ID, next, "sync-chain", 0); err != nil {
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_" + opts.Bot.ID, Text: "stopped:" + err.Error()}, nil
				}
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_" + opts.Bot.ID, Text: "chain-ok"}, nil
		}
		if strings.Contains(opts.Prompt, "async-loop") {
			next := "b1"
			if opts.Bot.ID == "b1" {
				next = "b0"
			}
			taskCtx := WithCallerTaskID(ctx, opts.ExtraEnv["PEBBLE_TASK_ID"])
			tk, err := h.MessageBotAsync(taskCtx, opts.Bot.ID, next, "async-loop", 0)
			if err != nil {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_" + opts.Bot.ID, Text: "stopped:" + err.Error()}, nil
			}
			_, _ = h.WaitTask(ctx, tk.ID)
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_" + opts.Bot.ID, Text: "forwarded"}, nil
		}
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_" + opts.Bot.ID, Text: "ok"}, nil
	}
	h = newHopTestHub(t, th, "b0", "b1", "b2", "b3", "b4", "b5")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Sync chain b0(0)->b1(1)->b2(2)->b3(3)->b4(4) must stop before calling b5.
	if _, err := h.HandleInput(ctx, "b0", "sync-chain", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("sync-chain start failed: %v", err)
	}
	if got := syncChainCalls.Load(); got != int32(MaxBotHopDepth+1) {
		t.Fatalf("expected sync chain to execute %d bots (depths 0..%d) and stop before depth %d, got %d", MaxBotHopDepth+1, MaxBotHopDepth, MaxBotHopDepth+1, got)
	}

	// Async circular A->B->A->B->A must hit MaxBotHopDepth and terminate.
	res, err := h.HandleInput(ctx, "b0", "async-loop", SendOptions{Source: "web"})
	if err != nil {
		t.Fatalf("async-loop start failed: %v", err)
	}
	if res == nil {
		t.Fatal("expected non-nil TurnResult")
	}

	// Immediately after the loop hit hop limit, a brand-new user turn on b0 must succeed from hop 0.
	if _, err := h.HandleInput(ctx, "b0", "fresh-topic", SendOptions{Source: "web"}); err != nil {
		t.Fatalf("fresh turn after loop failed: %v", err)
	}
}
