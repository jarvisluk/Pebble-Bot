package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type hopLifecycleHarness struct {
	mu            sync.Mutex
	kind          string
	supportsSteer bool
	extraEnvs     map[string][]map[string]string
	fn            func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (h *hopLifecycleHarness) Kind() string                             { return h.kind }
func (h *hopLifecycleHarness) Label() string                            { return "HopLifecycle" }
func (h *hopLifecycleHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (h *hopLifecycleHarness) Close()                                   {}
func (h *hopLifecycleHarness) SupportsSteer() bool                      { return h.supportsSteer }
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

type hopTestHarness = hopLifecycleHarness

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
		ProjectRoot:            tmp,
		SharedDir:              filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:              filepath.Join(tmp, "sessions.json"),
		DefaultHarness:         th.Kind(),
		DefaultRunningSendMode: config.RunningSendModeSteer,
		Bots:                   bots,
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

func envHopOf(t *testing.T, h *Hub, opts harness.RunOptions) int {
	t.Helper()
	if taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]; taskID != "" {
		raw := opts.ExtraEnv["PEBBLE_HOP"]
		n, err := strconv.Atoi(raw)
		tbFailIf(t, err != nil, "invalid task PEBBLE_HOP %q: %v", raw, err)
		return n
	}
	if raw, leaked := opts.ExtraEnv["PEBBLE_HOP"]; leaked {
		t.Fatalf("main-bot turn leaked PEBBLE_HOP=%q in ExtraEnv", raw)
	}
	return h.effectiveCallerHop(opts.Bot.ID, "", 0)
}

func TestFreshUserTurnIgnoresStalePooledHop(t *testing.T) {
	t.Parallel()
	var (
		mu          sync.Mutex
		dispatched  = make(map[string][]int)
		steerDoneCh = make(chan int, 4)
		hubRef      *Hub
	)
	th := &hopTestHarness{
		kind: "hopreset",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			h := hubRef
			hop := envHopOf(t, h, opts)
			dispatched[opts.Bot.ID] = append(dispatched[opts.Bot.ID], hop)
			mu.Unlock()

			switch opts.Prompt {
			case "prior-bot-turn":
				tbFailIf(t, hop != 3, "prior bot-to-bot turn PEBBLE_HOP=%d, want 3", hop)
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_a", Text: "prior done"}, nil
			case "fresh-user-turn":
				tbFailIf(t, hop != 0, "fresh user turn PEBBLE_HOP=%d, want 0", hop)
				// Simulate pooled MCP still holding stale PEBBLE_HOP=3 (and even MaxBotHopDepth).
				for _, staleHop := range []int{3, MaxBotHopDepth} {
					if _, err := h.MessageBot(ctx, "a", "b", fmt.Sprintf("sync-%d", staleHop), staleHop); err != nil {
						return nil, fmt.Errorf("MessageBot(staleHop=%d) failed: %w", staleHop, err)
					}
					tkAsync, err := h.MessageBotAsyncWithOptions(ctx, "a", "b", fmt.Sprintf("async-%d", staleHop), staleHop, MessageBotOptions{ReplyDelivery: state.TaskReplyDeliveryRecord})
					if err != nil {
						return nil, fmt.Errorf("MessageBotAsync(staleHop=%d) failed: %w", staleHop, err)
					}
					if _, err := h.WaitTask(ctx, tkAsync.ID); err != nil {
						return nil, fmt.Errorf("WaitTask(async-%d) failed: %w", staleHop, err)
					}
					if _, err := h.MessageBotSteerWithOptions(ctx, "a", "c", fmt.Sprintf("steer-%d", staleHop), staleHop, MessageBotOptions{ReplyDelivery: state.TaskReplyDeliveryRecord}); err != nil {
						return nil, fmt.Errorf("MessageBotSteer(staleHop=%d) failed: %w", staleHop, err)
					}
					select {
					case gotHop := <-steerDoneCh:
						if gotHop != 1 {
							return nil, fmt.Errorf("MessageBotSteer(staleHop=%d) dispatched hop=%d, want 1", staleHop, gotHop)
						}
					case <-time.After(3 * time.Second):
						return nil, fmt.Errorf("timed out waiting for MessageBotSteer(staleHop=%d)", staleHop)
					}
					tkSpawn, err := h.SpawnTask(ctx, TaskSpawnRequest{
						BotID:       "a",
						CallerBotID: "a",
						Prompt:      fmt.Sprintf("spawn-%d", staleHop),
						Delivery:    state.TaskDeliverySilent,
						Hop:         staleHop,
					})
					if err != nil {
						return nil, fmt.Errorf("SpawnTask(staleHop=%d) failed: %w", staleHop, err)
					}
					if _, err := h.WaitTask(ctx, tkSpawn.ID); err != nil {
						return nil, fmt.Errorf("WaitTask(spawn-%d) failed: %w", staleHop, err)
					}
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_a", Text: "fresh ok"}, nil
			default:
				if opts.Bot.ID == "c" {
					steerDoneCh <- hop
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_" + opts.Bot.ID, Text: "ok"}, nil
			}
		},
	}

	h := newHopTestHub(t, th, "a", "b", "c")
	mu.Lock()
	hubRef = h
	mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1. Bot A runs a hop=3 bot-to-bot turn and finishes.
	_, err := h.Send(ctx, "a", "prior-bot-turn", SendOptions{Source: "bot:b", FromBotID: "b", Hop: 3})
	tbMustf(t, err, "prior bot-to-bot turn failed: %v")

	// 2. Bot A receives a fresh user turn (hop=0); simulated pooled MCP sends stale hop=3 & MaxBotHopDepth.
	res, err := h.Send(ctx, "a", "fresh-user-turn", SendOptions{Source: "web", Hop: 0})
	tbMustf(t, err, "fresh user turn failed: %v")
	tbFailIf(t, res.Text != "fresh ok", "unexpected reply %q", res.Text)

	mu.Lock()
	bHops := append([]int(nil), dispatched["b"]...)
	aHops := append([]int(nil), dispatched["a"]...)
	mu.Unlock()

	// Bot B received 2 sync MessageBot + 2 async MessageBotAsync calls, all dispatched at hop=1.
	tbFailIf(t, len(bHops) != 4, "expected 4 dispatches to bot b, got %v", bHops)
	for i, got := range bHops {
		tbFailIf(t, got != 1, "bot b dispatch[%d] hop=%d, want 1 (all=%v)", i, got, bHops)
	}
	// Bot A ran: prior-bot-turn (3), fresh-user-turn (0), spawn-3 (0), spawn-4 (0).
	tbFailIf(t, len(aHops) != 4, "expected 4 turns/tasks on bot a, got %v", aHops)
	tbFailIf(t, aHops[0] != 3 || aHops[1] != 0 || aHops[2] != 0 || aHops[3] != 0, "unexpected bot a hops: %v, want [3 0 0 0]", aHops)
}

func TestActiveBackgroundTaskHopDoesNotPoisonMainSession(t *testing.T) {
	t.Parallel()
	var (
		mu          sync.Mutex
		bHops       []int
		hubRef      *Hub
		taskStarted = make(chan string, 4)
		taskRelease = make(chan struct{})
	)
	th := &hopTestHarness{
		kind: "hoptaskiso",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			h := hubRef
			hop := envHopOf(t, h, opts)
			if opts.Bot.ID == "b" {
				bHops = append(bHops, hop)
			}
			mu.Unlock()

			if taskID := opts.ExtraEnv["PEBBLE_TASK_ID"]; taskID != "" {
				taskStarted <- taskID
				select {
				case <-taskRelease:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "task done"}, nil
			}
			if opts.Bot.ID == "a" && opts.Prompt == "main-user-handoff" {
				if _, err := h.MessageBot(ctx, "a", "b", "from-main-user", 0); err != nil {
					return nil, err
				}
				return &harness.TurnResult{BotID: "a", Text: "main handoff ok"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}

	h := newHopTestHub(t, th, "a", "b")
	mu.Lock()
	hubRef = h
	mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	defer close(taskRelease)

	// Start two concurrent background tasks on Bot A: one at hop=3 and one at hop=MaxBotHopDepth.
	tkHop3, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "a",
		Title:    "Deep BG Task 3",
		Prompt:   "bg-hop-3",
		Delivery: state.TaskDeliverySilent,
		Hop:      3,
	})
	tbMust(t, err)
	tkHopMax, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "a",
		Title:    "Deep BG Task Max",
		Prompt:   "bg-hop-max",
		Delivery: state.TaskDeliverySilent,
		Hop:      MaxBotHopDepth,
	})
	tbMust(t, err)

	// Wait for both tasks to enter execution and record taskHops / botTaskHops.
	for i := 0; i < 2; i++ {
		select {
		case <-taskStarted:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for background tasks to start")
		}
	}
	waitForCondition(t, 3*time.Second, func() bool {
		h.hopsMu.Lock()
		defer h.hopsMu.Unlock()
		return h.taskHops[tkHop3.ID] == 3 && h.taskHops[tkHopMax.ID] == MaxBotHopDepth
	}, "taskHops recorded for both background tasks")

	// 1. Fresh main-session user turn on Bot A must NOT inherit hop=3 or MaxBotHopDepth from botTaskHops.
	res, err := h.Send(ctx, "a", "main-user-handoff", SendOptions{Source: "web", Hop: 0})
	tbMustf(t, err, "main-user-handoff failed while deep background tasks active: %v")
	tbFailIf(t, res.Text != "main handoff ok", "unexpected reply %q", res.Text)

	// 2. Direct user @b mention while Bot A is idle (with deep background tasks active) must NOT inherit botTaskHops.
	resMention, err := h.HandleInput(ctx, "a", "@b hello from user mention", SendOptions{Source: "web", Hop: 0})
	tbMustf(t, err, "@b mention failed while deep background tasks active: %v")
	tbFailIf(t, !strings.Contains(resMention.Text, "[b]"), "unexpected @b reply: %q", resMention.Text)

	mu.Lock()
	gotBHops := append([]int(nil), bHops...)
	mu.Unlock()
	tbFailIf(t, len(gotBHops) != 2 || gotBHops[0] != 1 || gotBHops[1] != 1, "expected both dispatches to bot b at hop=1 (no botTaskHops leak), got %v", gotBHops)

	// 3. The background task at MaxBotHopDepth (with callerTaskID set) MUST still be blocked even if suppliedHop=0.
	taskCtxMax := WithCallerTaskID(ctx, tkHopMax.ID)
	if _, err := h.MessageBot(taskCtxMax, "a", "b", "should-block-sync", 0); err == nil || !strings.Contains(err.Error(), "hop limit") {
		t.Fatalf("expected hop limit error for deep task MessageBot, got %v", err)
	}
	if _, err := h.MessageBotAsync(taskCtxMax, "a", "b", "should-block-async", 0); err == nil || !strings.Contains(err.Error(), "hop limit") {
		t.Fatalf("expected hop limit error for deep task MessageBotAsync, got %v", err)
	}
	if _, err := h.MessageBotSteer(taskCtxMax, "a", "b", "should-block-steer", 0); err == nil || !strings.Contains(err.Error(), "hop limit") {
		t.Fatalf("expected hop limit error for deep task MessageBotSteer, got %v", err)
	}

	// 4. The hop=3 task is authoritative at 3 (not lowered to 0), so its handoff dispatches at hop=4 (MaxBotHopDepth).
	if got := h.effectiveCallerHop("a", tkHop3.ID, 0); got != 3 {
		t.Fatalf("effectiveCallerHop(a, tkHop3, 0) = %d, want 3", got)
	}
}

func TestBotToBotLoopStillRejectedWithSpoofedZeroHop(t *testing.T) {
	t.Parallel()
	t.Run("sync_chain_authoritative_main_hops", func(t *testing.T) {
		t.Parallel()
		botIDs := make([]string, MaxBotHopDepth+2)
		for i := range botIDs {
			botIDs[i] = fmt.Sprintf("b%d", i)
		}
		var (
			mu       sync.Mutex
			hubRef   *Hub
			hopsSeen []int
			limitErr atomic.Pointer[string]
		)
		th := &hopTestHarness{
			kind: "hoploopsync",
			fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				mu.Lock()
				h := hubRef
				hop := envHopOf(t, h, opts)
				hopsSeen = append(hopsSeen, hop)
				mu.Unlock()
				idx, _ := strconv.Atoi(strings.TrimPrefix(opts.Bot.ID, "b"))
				if idx+1 < len(botIDs) {
					next := botIDs[idx+1]
					// Deliberately spoof suppliedHop=0 to verify Hub's live h.hops[botID] enforces MaxBotHopDepth.
					if _, err := h.MessageBot(ctx, opts.Bot.ID, next, "chain", 0); err != nil {
						s := err.Error()
						limitErr.Store(&s)
						return &harness.TurnResult{BotID: opts.Bot.ID, Text: "blocked: " + s}, nil
					}
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
			},
		}
		h := newHopTestHub(t, th, botIDs...)
		mu.Lock()
		hubRef = h
		mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := h.Send(ctx, "b0", "start-chain", SendOptions{Source: "web", Hop: 0})
		tbMust(t, err)

		gotErr := limitErr.Load()
		tbFailIf(t, gotErr == nil || !strings.Contains(*gotErr, "hop limit"), "expected hop limit rejection in chain with spoofed hop=0, got %v", gotErr)
		mu.Lock()
		seen := append([]int(nil), hopsSeen...)
		mu.Unlock()
		// b0(0) -> b1(1) -> b2(2) -> b3(3) -> b4(4=MaxBotHopDepth) -> b5 blocked!
		tbFailIf(t, len(seen) != MaxBotHopDepth+1, "expected %d turns before rejection, got %d (%v)", MaxBotHopDepth+1, len(seen), seen)
		for i, got := range seen {
			tbFailIf(t, got != i, "chain turn[%d] hop=%d, want %d (seen=%v)", i, got, i, seen)
		}
	})

	t.Run("async_pingpong_authoritative_task_hops", func(t *testing.T) {
		t.Parallel()
		var (
			mu       sync.Mutex
			hubRef   *Hub
			hopsSeen []int
			limitErr atomic.Pointer[string]
		)
		th := &hopTestHarness{
			kind: "hoploopasync",
			fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				mu.Lock()
				h := hubRef
				hop := envHopOf(t, h, opts)
				hopsSeen = append(hopsSeen, hop)
				mu.Unlock()
				next := "b"
				if opts.Bot.ID == "b" {
					next = "a"
				}
				callCtx := WithCallerTaskID(ctx, opts.ExtraEnv["PEBBLE_TASK_ID"])
				// Deliberately spoof suppliedHop=0 on every hop.
				tk, err := h.MessageBotAsyncWithDelivery(callCtx, opts.Bot.ID, next, "ping", 0, state.TaskReplyDeliveryRecord)
				if err != nil {
					s := err.Error()
					limitErr.Store(&s)
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: "blocked: " + s}, nil
				}
				_, _ = h.WaitTask(ctx, tk.ID)
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "done"}, nil
			},
		}
		h := newHopTestHub(t, th, "a", "b")
		mu.Lock()
		hubRef = h
		mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := h.Send(ctx, "a", "start-pingpong", SendOptions{Source: "web", Hop: 0})
		tbMust(t, err)

		gotErr := limitErr.Load()
		tbFailIf(t, gotErr == nil || !strings.Contains(*gotErr, "hop limit"), "expected hop limit rejection in async A<->B loop with spoofed hop=0, got %v", gotErr)
		mu.Lock()
		seen := append([]int(nil), hopsSeen...)
		mu.Unlock()
		// a(main:0) -> b(task:1) -> a(task:2) -> b(task:3) -> a(task:4=MaxBotHopDepth) -> blocked!
		tbFailIf(t, len(seen) != MaxBotHopDepth+1, "expected %d hops (0..%d), got %d (%v)", MaxBotHopDepth+1, MaxBotHopDepth, len(seen), seen)
		for i, got := range seen {
			tbFailIf(t, got != i, "async loop step[%d] hop=%d, want %d (seen=%v)", i, got, i, seen)
		}
	})
}

func TestDirectUserSteerResetsInFlightBotHop(t *testing.T) {
	t.Parallel()
	var (
		mu             sync.Mutex
		hubRef         *Hub
		bDispatchedHop = make(chan int, 4)
		turnStarted    = make(chan struct{}, 2)
		steeredReady   = make(chan struct{}, 2)
		proceedCheck   = make(chan struct{}, 2)
		releaseTurn    = make(chan struct{})
	)
	th := &hopTestHarness{
		kind:          "hopsteer",
		supportsSteer: true,
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			h := hubRef
			mu.Unlock()
			hop := envHopOf(t, h, opts)
			if opts.Bot.ID == "b" {
				bDispatchedHop <- hop
				return &harness.TurnResult{BotID: "b", Text: "b ok"}, nil
			}
			turnStarted <- struct{}{}
			for {
				select {
				case req := <-opts.SteerCh:
					if req.ResultCh != nil {
						req.ResultCh <- nil
					}
					steeredReady <- struct{}{}
					// Wait for caller to confirm SendAsyncWithReceipt returned AppliedDeliverySteered.
					select {
					case <-proceedCheck:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
					mu.Lock()
					h := hubRef
					mu.Unlock()
					// Even with stale suppliedHop=MaxBotHopDepth, user steer reset h.hops["a"]=0 so MessageBot succeeds at hop=1!
					if _, err := h.MessageBot(ctx, "a", "b", "post-steer-handoff", MaxBotHopDepth); err != nil {
						return nil, fmt.Errorf("post-steer MessageBot failed: %w", err)
					}
				case <-releaseTurn:
					return &harness.TurnResult{BotID: "a", Text: "a done"}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
		},
	}

	h := newHopTestHub(t, th, "a", "b")
	mu.Lock()
	hubRef = h
	mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1. Start an in-flight bot-to-bot turn on Bot A at hop=MaxBotHopDepth.
	turnDone := make(chan error, 1)
	go func() {
		_, err := h.Send(ctx, "a", "deep-bot-turn", SendOptions{Source: "bot:b", FromBotID: "b", Hop: MaxBotHopDepth})
		turnDone <- err
	}()
	select {
	case <-turnStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for in-flight bot turn to start")
	}

	// Verify h.hops["a"] is currently MaxBotHopDepth before user steer.
	if got := h.effectiveCallerHop("a", "", 0); got != MaxBotHopDepth {
		t.Fatalf("expected active hop=%d before steer, got %d", MaxBotHopDepth, got)
	}

	// 2. Direct user steer resets h.hops["a"] to 0.
	receipt, err := h.SendAsyncWithReceipt("a", "user takes over", SendOptions{Source: "web", Hop: 0, DeliveryMode: DeliveryModeSteer})
	tbMust(t, err)
	tbFailIf(t, receipt.AppliedMode != AppliedDeliverySteered, "expected AppliedDeliverySteered, got %q", receipt.AppliedMode)
	select {
	case <-steeredReady:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for steer delivery")
	}
	if got := h.effectiveCallerHop("a", "", MaxBotHopDepth); got != 0 {
		t.Fatalf("expected h.hops[a] reset to 0 after direct user steer, got %d", got)
	}
	proceedCheck <- struct{}{}
	select {
	case gotHop := <-bDispatchedHop:
		tbFailIf(t, gotHop != 1, "post-steer handoff to bot b got hop=%d, want 1", gotHop)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for post-steer handoff to bot b")
	}

	// Wait for Bot B's turn to finish so h.hops["b"] is cleared before simulating a hop=2 steer from Bot B.
	waitForCondition(t, 3*time.Second, func() bool {
		h.hopsMu.Lock()
		_, busy := h.hops["b"]
		h.hopsMu.Unlock()
		return !busy
	}, "bot b hop cleared")

	// 3. Also test SteerBotQueueItem with a queued user item after raising hop again via bot steer.
	botSteerReceipt, err := h.MessageBotSteer(ctx, "b", "a", "bot-steer-raises-hop", 2)
	tbMust(t, err)
	tbFailIf(t, botSteerReceipt.AppliedMode != AppliedDeliverySteered, "expected bot steer AppliedDeliverySteered, got %q", botSteerReceipt.AppliedMode)
	select {
	case <-steeredReady:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for bot steer delivery")
	}
	if got := h.effectiveCallerHop("a", "", 0); got != 3 {
		t.Fatalf("expected bot steer (hop=3) to raise h.hops[a] to 3, got %d", got)
	}
	// Enqueue a user message and explicitly promote-steer it via SteerBotQueueItem.
	qReceipt, err := h.SendAsyncWithReceipt("a", "queued user takeover", SendOptions{Source: "web", Hop: 0, DeliveryMode: DeliveryModeQueue})
	tbMust(t, err)
	tbFailIf(t, qReceipt.AppliedMode != AppliedDeliveryQueued || qReceipt.QueueItemID == 0, "unexpected queue receipt: %+v", qReceipt)

	// Drain previous steer handler's wait so the harness loops back to SteerCh before SteerBotQueueItem.
	// Note: during bot-steer, hop is 3 < MaxBotHopDepth so post-steer handoff succeeds at hop=4.
	proceedCheck <- struct{}{}
	select {
	case gotHop := <-bDispatchedHop:
		tbFailIf(t, gotHop != 4, "bot-steer handoff to bot b got hop=%d, want 4", gotHop)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for bot-steer handoff")
	}

	steerQReceipt, err := h.SteerBotQueueItem(ctx, "a", qReceipt.QueueItemID)
	tbMust(t, err)
	tbFailIf(t, steerQReceipt.AppliedMode != AppliedDeliverySteered, "expected SteerBotQueueItem AppliedDeliverySteered, got %q", steerQReceipt.AppliedMode)
	select {
	case <-steeredReady:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SteerBotQueueItem delivery")
	}
	if got := h.effectiveCallerHop("a", "", MaxBotHopDepth); got != 0 {
		t.Fatalf("expected SteerBotQueueItem user steer to reset h.hops[a] to 0, got %d", got)
	}
	proceedCheck <- struct{}{}
	select {
	case gotHop := <-bDispatchedHop:
		tbFailIf(t, gotHop != 1, "post-queue-steer handoff to bot b got hop=%d, want 1", gotHop)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for post-queue-steer handoff")
	}

	close(releaseTurn)
	select {
	case err := <-turnDone:
		tbMust(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for steered turn to complete")
	}
	// Verify h.hops["a"] was cleanly deleted once the turn ended (no leak).
	h.hopsMu.Lock()
	_, stillPresent := h.hops["a"]
	h.hopsMu.Unlock()
	tbFailIf(t, stillPresent, "expected h.hops[a] to be deleted after steered turn completed")
}

func TestSessionResetCommandsClearStaleHopState(t *testing.T) {
	t.Parallel()
	th := &hopTestHarness{kind: "hopresetcmd"}
	h := newHopTestHub(t, th, "a")
	ctx := context.Background()

	// Seed an initial session so /new, /reset, /clear all execute full paths.
	_, err := h.Send(ctx, "a", "seed", SendOptions{Source: "web"})
	tbMust(t, err)

	for _, cmd := range []string{"/new", "/reset", "/clear"} {
		// Inject a synthetic stale entry to ensure session reset commands clear it cleanly.
		h.hopsMu.Lock()
		h.hops["a"] = MaxBotHopDepth
		h.hopsMu.Unlock()

		_, err := h.HandleInput(ctx, "a", cmd, SendOptions{Source: "web"})
		tbMustf(t, err, "%s failed: %v", cmd)

		h.hopsMu.Lock()
		_, exists := h.hops["a"]
		h.hopsMu.Unlock()
		tbFailIf(t, exists, "expected %s to clear stale h.hops[a]", cmd)
	}
}
