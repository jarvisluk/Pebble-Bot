package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type crossBotSteerFakeHarness struct {
	kind         string
	steerEnabled bool
	fn           func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (f *crossBotSteerFakeHarness) Kind() string                             { return f.kind }
func (f *crossBotSteerFakeHarness) Label() string                            { return f.kind }
func (f *crossBotSteerFakeHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (f *crossBotSteerFakeHarness) Close()                                   {}
func (f *crossBotSteerFakeHarness) SupportsSteer() bool                      { return f.steerEnabled }
func (f *crossBotSteerFakeHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if f == nil || f.fn == nil {
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: opts.SessionID}, nil
	}
	return f.fn(ctx, opts)
}

func TestCrossBotAsyncDefaultWakeNoReplyAndHopLoop(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var (
		mu           sync.Mutex
		aliceWakes   []string
		wakePingPong atomic.Int32
		hubRef       *Hub
	)
	th := &crossBotSteerFakeHarness{
		kind: "xbotasyncwake",
		fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Bot.ID == "alice" && opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				mu.Lock()
				aliceWakes = append(aliceWakes, opts.Prompt)
				h := hubRef
				mu.Unlock()
				if strings.Contains(opts.Prompt, "pong-loop") {
					wakePingPong.Add(1)
					if _, err := h.MessageBotAsync(runCtx, "alice", "bob", "ping-loop", 0); err != nil {
						return &harness.TurnResult{BotID: "alice", SessionID: "s_a", Text: "stopped:" + err.Error()}, nil
					}
				}
				return &harness.TurnResult{BotID: "alice", SessionID: "s_a", Text: "NO_REPLY"}, nil
			}
			if strings.Contains(opts.Prompt, "return-no-reply") {
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_b", Text: "NO_REPLY"}, nil
			}
			if strings.Contains(opts.Prompt, "ping-loop") {
				wakePingPong.Add(1)
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_b", Text: "pong-loop"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_b", Text: "reply:" + firstLineSummary(opts.Prompt, 60)}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "alice", Name: "Alice", Workspace: filepath.Join(tmp, "workspaces", "alice"), Harness: th.Kind()},
			{ID: "bob", Name: "Bob", Workspace: filepath.Join(tmp, "workspaces", "bob"), Harness: th.Kind()},
		}
	})
	mu.Lock()
	hubRef = h
	mu.Unlock()

	// 1. SpawnTask with ReplyToBotID != "" and empty ReplyDelivery defaults to "wake".
	spTask, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:        "bob",
		Prompt:       "spawn-default-wake",
		Delivery:     state.TaskDeliverySilent,
		ReplyToBotID: "alice",
	})
	tbMust(t, err)
	tbFailIf(t, spTask.ReplyDelivery != state.TaskReplyDeliveryWake, "SpawnTask default ReplyDelivery=%q, want wake", spTask.ReplyDelivery)
	tbMust(t, tbDrop1(h.WaitTask(ctx, spTask.ID)))
	waitCondition(t, 10*time.Second, "alice woken by SpawnTask default wake", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(aliceWakes) == 1 && strings.Contains(aliceWakes[0], "spawn-default-wake")
	})

	// 2. NO_REPLY on completed async task suppresses wake and does not pollute bot_in/bot_out.
	noReplyTask, err := h.MessageBotAsync(ctx, "alice", "bob", "return-no-reply", 0)
	tbMust(t, err)
	tbFailIf(t, noReplyTask.ReplyDelivery != state.TaskReplyDeliveryWake, "MessageBotAsync default ReplyDelivery=%q, want wake", noReplyTask.ReplyDelivery)
	tbMust(t, tbDrop1(h.WaitTask(ctx, noReplyTask.ID)))

	// Dispatch a follow-up wake task to act as a deterministic barrier (no time.Sleep needed).
	barrierTask, err := h.MessageBotAsync(ctx, "alice", "bob", "barrier-check", 0)
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, barrierTask.ID)))
	waitCondition(t, 10*time.Second, "alice woken by barrier task", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(aliceWakes) >= 2 && strings.Contains(aliceWakes[len(aliceWakes)-1], "barrier-check")
	})
	mu.Lock()
	wakeCountAfterBarrier := len(aliceWakes)
	mu.Unlock()
	tbFailIf(t, wakeCountAfterBarrier != 2, "expected NO_REPLY task not to wake alice (want 2 total wakes, got %d)", wakeCountAfterBarrier)
	aliceMsgs, err := h.Messages("alice", 50)
	tbMust(t, err)
	for _, m := range aliceMsgs {
		tbFailIf(t, m.Role == "bot_in" && strings.TrimSpace(m.Text) == "NO_REPLY", "NO_REPLY leaked into alice bot_in: %+v", m)
	}

	// 3. Invalid replyDelivery rejected on sync, steer, async, and SpawnTask.
	_, err = h.MessageBotWithOptions(ctx, "alice", "bob", "hi", 0, MessageBotOptions{ReplyDelivery: "bogus"})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "invalid replyDelivery"), "sync invalid replyDelivery: %v", err)
	_, err = h.MessageBotSteerWithOptions(ctx, "alice", "bob", "hi", 0, MessageBotOptions{ReplyDelivery: "bogus"})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "invalid replyDelivery"), "steer invalid replyDelivery: %v", err)
	_, err = h.MessageBotAsyncWithOptions(ctx, "alice", "bob", "hi", 0, MessageBotOptions{ReplyDelivery: "bogus"})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "invalid replyDelivery"), "async invalid replyDelivery: %v", err)
	_, err = h.SpawnTask(ctx, TaskSpawnRequest{BotID: "bob", Prompt: "hi", ReplyToBotID: "alice", ReplyDelivery: "bogus"})
	tbFailIf(t, err == nil || !strings.Contains(err.Error(), "invalid replyDelivery"), "SpawnTask invalid replyDelivery: %v", err)

	// 4. Wake ping-pong chain stops cleanly at MaxBotHopDepth without runaway looping.
	waitCondition(t, 10*time.Second, "alice idle before ping-pong loop test", func() bool {
		st, err := h.Status("alice")
		return err == nil && len(st) == 1 && !st[0].Busy
	})
	wakePingPong.Store(0)
	loopTask, err := h.MessageBotAsync(ctx, "alice", "bob", "ping-loop", 0)
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, loopTask.ID)))
	waitCondition(t, 10*time.Second, "wake ping-pong hits MaxBotHopDepth and stops", func() bool {
		msgs, _ := h.Messages("alice", 100)
		for _, m := range msgs {
			if m.Role == "bot_out" && strings.Contains(m.Text, "bot-to-bot hop limit reached") {
				return true
			}
		}
		return false
	})
	if got := int(wakePingPong.Load()); got != MaxBotHopDepth {
		t.Fatalf("wake ping-pong ran %d turns, want exactly MaxBotHopDepth=%d", got, MaxBotHopDepth)
	}
}

func TestMessageBotSteerReplyDeliveryAllPaths(t *testing.T) {
	t.Parallel()

	t.Run("idle_started_wake_and_record", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var (
			mu         sync.Mutex
			aliceWakes []string
		)
		th := &crossBotSteerFakeHarness{
			kind:         "steeridle",
			steerEnabled: true,
			fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				if opts.Bot.ID == "alice" {
					mu.Lock()
					aliceWakes = append(aliceWakes, opts.Prompt)
					mu.Unlock()
					return &harness.TurnResult{BotID: "alice", SessionID: "s_a", Text: "NO_REPLY"}, nil
				}
				return &harness.TurnResult{BotID: "bob", SessionID: "s_b", Text: "bob-idle-reply:" + firstLineSummary(opts.Prompt, 40), DurationMs: 25, Usage: harness.Usage{CostUSD: 0.002}}, nil
			},
		}
		h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
			tmp := cfg.ProjectRoot
			cfg.Bots = []config.BotConfig{
				{ID: "alice", Name: "Alice", Workspace: filepath.Join(tmp, "workspaces", "alice"), Harness: th.Kind()},
				{ID: "bob", Name: "Bob", Workspace: filepath.Join(tmp, "workspaces", "bob"), Harness: th.Kind()},
			}
		})

		// Explicit record mode when target is idle: records bot_in, does NOT wake alice.
		rcRec, err := h.MessageBotSteerWithOptions(ctx, "alice", "bob", "idle-record-msg", 0, MessageBotOptions{ReplyDelivery: state.TaskReplyDeliveryRecord})
		tbMust(t, err)
		tbFailIf(t, rcRec.AppliedMode != AppliedDeliveryStarted, "expected AppliedDeliveryStarted, got %q", rcRec.AppliedMode)
		waitCondition(t, 4*time.Second, "alice receives bot_in from idle steer record mode", func() bool {
			msgs, _ := h.Messages("alice", 20)
			for _, m := range msgs {
				if m.Role == "bot_in" && m.From == "bot:bob" && strings.Contains(m.Text, "bob-idle-reply:") {
					return true
				}
			}
			return false
		})
		waitCondition(t, 4*time.Second, "bob lane idle before second idle steer", func() bool {
			st, err := h.Status("bob")
			return err == nil && len(st) == 1 && !st[0].Busy
		})

		// Default wake mode when target is idle: wakes alice automatically.
		rcWake, err := h.MessageBotSteer(ctx, "alice", "bob", "idle-wake-msg", 0)
		tbMust(t, err)
		tbFailIf(t, rcWake.AppliedMode != AppliedDeliveryStarted, "expected AppliedDeliveryStarted, got %q", rcWake.AppliedMode)
		waitCondition(t, 4*time.Second, "alice woken by idle steer default wake", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(aliceWakes) == 1 && strings.Contains(aliceWakes[0], "bob-idle-reply:")
		})
	})

	t.Run("busy_steered_user_turn_and_multi_bot_concurrent_dedup", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var (
			mu          sync.Mutex
			aliceWakes  []string
			betaWakes   []string
			steerEvents []string
		)
		bobEntered := make(chan struct{}, 1)
		releaseBob := make(chan struct{})
		expectedSteers := atomic.Int32{}
		expectedSteers.Store(3) // alice(record) + alice(wake) + beta(record)
		allSteersConsumed := make(chan struct{}, 1)

		th := &crossBotSteerFakeHarness{
			kind:         "steerbusy",
			steerEnabled: true,
			fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				switch opts.Bot.ID {
				case "alice":
					mu.Lock()
					aliceWakes = append(aliceWakes, opts.Prompt)
					mu.Unlock()
					return &harness.TurnResult{BotID: "alice", SessionID: "s_a", Text: "NO_REPLY"}, nil
				case "beta":
					mu.Lock()
					betaWakes = append(betaWakes, opts.Prompt)
					mu.Unlock()
					return &harness.TurnResult{BotID: "beta", SessionID: "s_beta", Text: "NO_REPLY"}, nil
				case "bob":
					select {
					case bobEntered <- struct{}{}:
					default:
					}
					for {
						select {
						case req := <-opts.SteerCh:
							mu.Lock()
							steerEvents = append(steerEvents, req.Prompt)
							mu.Unlock()
							req.ResultCh <- nil
							if expectedSteers.Add(-1) == 0 {
								select {
								case allSteersConsumed <- struct{}{}:
								default:
								}
							}
						case <-releaseBob:
							return &harness.TurnResult{BotID: "bob", SessionID: "s_bob", Text: "combined user + steer answer"}, nil
						case <-runCtx.Done():
							return nil, runCtx.Err()
						}
					}
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_x", Text: "ok"}, nil
			},
		}
		h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
			tmp := cfg.ProjectRoot
			cfg.Bots = []config.BotConfig{
				{ID: "alice", Name: "Alice", Workspace: filepath.Join(tmp, "workspaces", "alice"), Harness: th.Kind()},
				{ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: th.Kind()},
				{ID: "bob", Name: "Bob", Workspace: filepath.Join(tmp, "workspaces", "bob"), Harness: th.Kind()},
			}
		})

		userDone := make(chan error, 1)
		go func() {
			_, err := h.Send(ctx, "bob", "user initial request", SendOptions{Source: "web"})
			userDone <- err
		}()
		select {
		case <-bobEntered:
		case <-time.After(4 * time.Second):
			t.Fatal("timed out waiting for bob user turn to start")
		}

		// Concurrently steer bob from alice (record then wake -> upgraded & deduped to 1 wake) and beta (record only).
		var wg sync.WaitGroup
		var rcA1, rcA2, rcB SendReceipt
		var errA1, errA2, errB error
		wg.Add(3)
		go func() {
			defer wg.Done()
			rcA1, errA1 = h.MessageBotSteerWithOptions(ctx, "alice", "bob", "alice-steer-1", 0, MessageBotOptions{ReplyDelivery: state.TaskReplyDeliveryRecord})
		}()
		go func() {
			defer wg.Done()
			rcA2, errA2 = h.MessageBotSteerWithOptions(ctx, "alice", "bob", "alice-steer-2", 0, MessageBotOptions{ReplyDelivery: state.TaskReplyDeliveryWake})
		}()
		go func() {
			defer wg.Done()
			rcB, errB = h.MessageBotSteerWithOptions(ctx, "beta", "bob", "beta-steer-1", 0, MessageBotOptions{ReplyDelivery: state.TaskReplyDeliveryRecord})
		}()
		wg.Wait()
		tbMust(t, errA1)
		tbMust(t, errA2)
		tbMust(t, errB)
		tbFailIf(t, rcA1.AppliedMode != AppliedDeliverySteered || rcA2.AppliedMode != AppliedDeliverySteered || rcB.AppliedMode != AppliedDeliverySteered,
			"expected all 3 steers applied as steered, got a1=%q a2=%q b=%q", rcA1.AppliedMode, rcA2.AppliedMode, rcB.AppliedMode)
		select {
		case <-allSteersConsumed:
		case <-time.After(4 * time.Second):
			t.Fatal("timed out waiting for all 3 steers consumed")
		}
		close(releaseBob)
		tbMust(t, <-userDone)

		// 1. User received assistant reply on bob's timeline.
		bobMsgs, err := h.Messages("bob", 50)
		tbMust(t, err)
		var userAsst, botOutAlice, botOutBeta int
		for _, m := range bobMsgs {
			if m.Role == "assistant" && m.Text == "combined user + steer answer" {
				userAsst++
			}
			if m.Role == "bot_out" && m.To == "bot:alice" && m.Text == "combined user + steer answer" {
				botOutAlice++
			}
			if m.Role == "bot_out" && m.To == "bot:beta" && m.Text == "combined user + steer answer" {
				botOutBeta++
			}
		}
		tbFailIf(t, userAsst != 1 || botOutAlice != 1 || botOutBeta != 1,
			"expected 1 assistant + 1 bot_out(alice) + 1 bot_out(beta) on bob, got asst=%d alice=%d beta=%d", userAsst, botOutAlice, botOutBeta)

		// 2. Alice was woken EXACTLY ONCE (deduplicated & upgraded from record to wake).
		waitCondition(t, 4*time.Second, "alice woken once after steer", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(aliceWakes) == 1 && strings.Contains(aliceWakes[0], "combined user + steer answer")
		})
		// 3. Beta received bot_in record and was NOT woken.
		waitCondition(t, 4*time.Second, "beta received bot_in record", func() bool {
			msgs, _ := h.Messages("beta", 20)
			for _, m := range msgs {
				if m.Role == "bot_in" && m.From == "bot:bob" && m.Text == "combined user + steer answer" {
					return true
				}
			}
			return false
		})
		mu.Lock()
		gotAliceWakes, gotBetaWakes := len(aliceWakes), len(betaWakes)
		mu.Unlock()
		tbFailIf(t, gotAliceWakes != 1 || gotBetaWakes != 0, "expected aliceWakes=1 betaWakes=0, got alice=%d beta=%d", gotAliceWakes, gotBetaWakes)
	})

	t.Run("busy_steered_into_other_bot_sync_turn_and_notify_user_promotion", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var (
			mu         sync.Mutex
			aliceWakes []string
		)
		bobEntered := make(chan struct{}, 1)
		releaseBob := make(chan struct{})
		th := &crossBotSteerFakeHarness{
			kind:         "steercrossbot",
			steerEnabled: true,
			fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				if opts.Bot.ID == "alice" {
					mu.Lock()
					aliceWakes = append(aliceWakes, opts.Prompt)
					mu.Unlock()
					return &harness.TurnResult{BotID: "alice", SessionID: "s_a", Text: "NO_REPLY"}, nil
				}
				if opts.Bot.ID == "bob" {
					select {
					case bobEntered <- struct{}{}:
					default:
					}
					select {
					case req := <-opts.SteerCh:
						req.ResultCh <- nil
					case <-runCtx.Done():
						return nil, runCtx.Err()
					}
					<-releaseBob
					return &harness.TurnResult{BotID: "bob", SessionID: "s_b", Text: "urgent answer for user and bots"}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_c", Text: "ok"}, nil
			},
		}
		h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
			tmp := cfg.ProjectRoot
			cfg.Bots = []config.BotConfig{
				{ID: "alice", Name: "Alice", Workspace: filepath.Join(tmp, "workspaces", "alice"), Harness: th.Kind()},
				{ID: "charlie", Name: "Charlie", Workspace: filepath.Join(tmp, "workspaces", "charlie"), Harness: th.Kind()},
				{ID: "bob", Name: "Bob", Workspace: filepath.Join(tmp, "workspaces", "bob"), Harness: th.Kind()},
			}
		})

		// Charlie calls sync MessageBot with NotifyUser=false (non-user-facing internal peer turn).
		syncResCh := make(chan *harness.TurnResult, 1)
		syncErrCh := make(chan error, 1)
		go func() {
			res, err := h.MessageBotWithOptions(ctx, "charlie", "bob", "internal peer check", 0, MessageBotOptions{NotifyUser: false})
			syncResCh <- res
			syncErrCh <- err
		}()
		select {
		case <-bobEntered:
		case <-time.After(4 * time.Second):
			t.Fatal("timed out waiting for bob sync peer turn")
		}

		// Alice steers into bob's internal peer turn with NotifyUser=true.
		rc, err := h.MessageBotSteerWithOptions(ctx, "alice", "bob", "also inform user immediately", 0, MessageBotOptions{NotifyUser: true})
		tbMust(t, err)
		tbFailIf(t, rc.AppliedMode != AppliedDeliverySteered, "expected AppliedDeliverySteered, got %q", rc.AppliedMode)
		close(releaseBob)

		tbMust(t, <-syncErrCh)
		syncRes := <-syncResCh
		tbFailIf(t, syncRes == nil || syncRes.Text != "urgent answer for user and bots", "unexpected sync result: %+v", syncRes)

		// 1. Charlie (sync caller) must have EXACTLY ONE bot_in (no double write!).
		charlieMsgs, err := h.Messages("charlie", 30)
		tbMust(t, err)
		charlieBotIn := 0
		for _, m := range charlieMsgs {
			if m.Role == "bot_in" && m.From == "bot:bob" && m.Text == "urgent answer for user and bots" {
				charlieBotIn++
			}
		}
		tbFailIf(t, charlieBotIn != 1, "sync caller charlie must have exactly 1 bot_in, got %d", charlieBotIn)

		// 2. Alice (steered caller) is woken with reply.
		waitCondition(t, 4*time.Second, "alice woken from steer into sync turn", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(aliceWakes) == 1 && strings.Contains(aliceWakes[0], "urgent answer for user and bots")
		})

		// 3. Bob promoted to user-facing because Alice steered with NotifyUser=true -> visible assistant message posted!
		bobMsgs, err := h.Messages("bob", 30)
		tbMust(t, err)
		asstCount := 0
		for _, m := range bobMsgs {
			if m.Role == "assistant" && m.Text == "urgent answer for user and bots" {
				asstCount++
			}
		}
		tbFailIf(t, asstCount != 1, "expected 1 promoted assistant message on bob for steered NotifyUser=true, got %d", asstCount)
	})

	t.Run("busy_queued_front_fallback_and_queue_delete_error_reply", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var (
			mu         sync.Mutex
			aliceWakes []string
		)
		bobEntered := make(chan struct{}, 1)
		releaseBob := make(chan struct{})
		th := &crossBotSteerFakeHarness{
			kind:         "steerno",
			steerEnabled: false, // forces queued_front fallback
			fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				if opts.Bot.ID == "alice" {
					mu.Lock()
					aliceWakes = append(aliceWakes, opts.Prompt)
					mu.Unlock()
					return &harness.TurnResult{BotID: "alice", SessionID: "s_a", Text: "NO_REPLY"}, nil
				}
				if strings.Contains(opts.Prompt, "hold-bob") {
					select {
					case bobEntered <- struct{}{}:
					default:
					}
					<-releaseBob
					return &harness.TurnResult{BotID: "bob", SessionID: "s_b", Text: "held done"}, nil
				}
				return &harness.TurnResult{BotID: "bob", SessionID: "s_b", Text: "queued-front-reply"}, nil
			},
		}
		h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
			tmp := cfg.ProjectRoot
			cfg.Bots = []config.BotConfig{
				{ID: "alice", Name: "Alice", Workspace: filepath.Join(tmp, "workspaces", "alice"), Harness: th.Kind()},
				{ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: th.Kind()},
				{ID: "bob", Name: "Bob", Workspace: filepath.Join(tmp, "workspaces", "bob"), Harness: th.Kind()},
			}
		})

		firstDone := make(chan error, 1)
		go func() {
			_, err := h.Send(ctx, "bob", "hold-bob", SendOptions{Source: "web"})
			firstDone <- err
		}()
		select {
		case <-bobEntered:
		case <-time.After(4 * time.Second):
			t.Fatal("timed out waiting for bob turn 1")
		}

		// Alice sends steer -> falls back to queued_front (wake).
		rcA, err := h.MessageBotSteer(ctx, "alice", "bob", "urgent-queued-front", 0)
		tbMust(t, err)
		tbFailIf(t, rcA.AppliedMode != AppliedDeliveryQueuedFront || rcA.QueueItemID == 0, "expected queued_front, got %+v", rcA)

		// Beta sends steer (record) -> queued_front, then deleted before execution -> gets cancelled error reply!
		rcB, err := h.MessageBotSteerWithOptions(ctx, "beta", "bob", "to-be-deleted", 0, MessageBotOptions{ReplyDelivery: state.TaskReplyDeliveryRecord})
		tbMust(t, err)
		tbFailIf(t, rcB.AppliedMode != AppliedDeliveryQueuedFront || rcB.QueueItemID == 0, "expected queued_front for beta, got %+v", rcB)
		tbMust(t, h.DeleteBotQueueItem("bob", rcB.QueueItemID))

		waitCondition(t, 4*time.Second, "beta gets cancelled error reply on queue delete", func() bool {
			msgs, _ := h.Messages("beta", 20)
			for _, m := range msgs {
				if m.Role == "bot_in" && m.From == "bot:bob" && strings.Contains(m.Text, "Error: stopped by user") {
					return true
				}
			}
			return false
		})

		close(releaseBob)
		tbMust(t, <-firstDone)

		waitCondition(t, 4*time.Second, "alice woken after queued_front turn finishes", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(aliceWakes) == 1 && strings.Contains(aliceWakes[0], "queued-front-reply")
		})
	})

	t.Run("steer_bot_queue_item_and_turn_error_cancel_replies", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var (
			mu         sync.Mutex
			aliceWakes []string
			betaWakes  []string
			releaseBob = make(chan struct{})
		)
		bobEntered := make(chan struct{}, 4)
		failMode := atomic.Bool{}

		getReleaseCh := func() chan struct{} {
			mu.Lock()
			defer mu.Unlock()
			return releaseBob
		}
		resetReleaseCh := func() {
			mu.Lock()
			releaseBob = make(chan struct{})
			mu.Unlock()
		}
		closeReleaseCh := func() {
			mu.Lock()
			ch := releaseBob
			mu.Unlock()
			close(ch)
		}
		waitBobEntered := func(label string) {
			t.Helper()
			select {
			case <-bobEntered:
			case <-time.After(4 * time.Second):
				t.Fatalf("timed out waiting for bob to enter %s", label)
			}
		}

		th := &crossBotSteerFakeHarness{
			kind:         "steerpromote",
			steerEnabled: true,
			fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				if opts.Bot.ID == "alice" {
					mu.Lock()
					aliceWakes = append(aliceWakes, opts.Prompt)
					mu.Unlock()
					return &harness.TurnResult{BotID: "alice", SessionID: "s_a", Text: "NO_REPLY"}, nil
				}
				if opts.Bot.ID == "beta" {
					mu.Lock()
					betaWakes = append(betaWakes, opts.Prompt)
					mu.Unlock()
					return &harness.TurnResult{BotID: "beta", SessionID: "s_beta", Text: "NO_REPLY"}, nil
				}
				relCh := getReleaseCh()
				select {
				case bobEntered <- struct{}{}:
				default:
				}
				for {
					select {
					case req := <-opts.SteerCh:
						req.ResultCh <- nil
					case <-relCh:
						if failMode.Load() {
							return nil, errors.New("harness exploded")
						}
						return &harness.TurnResult{BotID: "bob", SessionID: "s_b", Text: "promoted-steer-reply"}, nil
					case <-runCtx.Done():
						return nil, runCtx.Err()
					}
				}
			},
		}
		h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
			tmp := cfg.ProjectRoot
			cfg.Bots = []config.BotConfig{
				{ID: "alice", Name: "Alice", Workspace: filepath.Join(tmp, "workspaces", "alice"), Harness: th.Kind()},
				{ID: "beta", Name: "Beta", Workspace: filepath.Join(tmp, "workspaces", "beta"), Harness: th.Kind()},
				{ID: "bob", Name: "Bob", Workspace: filepath.Join(tmp, "workspaces", "bob"), Harness: th.Kind()},
			}
		})

		// 1. Promote a queued cross-bot item via SteerBotQueueItem and verify reply reaches caller.
		turn1Done := make(chan error, 1)
		go func() {
			_, err := h.Send(ctx, "bob", "turn-1", SendOptions{Source: "web"})
			turn1Done <- err
		}()
		waitBobEntered("turn-1")

		// Enqueue an asyncReply cross-bot item in queue mode, then manually promote via SteerBotQueueItem.
		qRec, err := h.SendAsyncWithReceipt("bob", buildCrossBotPrompt("alice", "queued-then-promoted", false), SendOptions{
			Source: "bot:alice", FromBotID: "alice", Hop: 1, DeliveryMode: DeliveryModeQueue, displayText: "queued-then-promoted", asyncReply: true, replyDelivery: state.TaskReplyDeliveryWake,
		})
		tbMust(t, err)
		tbFailIf(t, qRec.AppliedMode != AppliedDeliveryQueued || qRec.QueueItemID == 0, "expected queued item, got %+v", qRec)
		stRec, err := h.SteerBotQueueItem(ctx, "bob", qRec.QueueItemID)
		tbMust(t, err)
		tbFailIf(t, stRec.AppliedMode != AppliedDeliverySteered, "expected SteerBotQueueItem applied steered, got %+v", stRec)

		closeReleaseCh()
		tbMust(t, <-turn1Done)
		waitCondition(t, 4*time.Second, "alice woken after SteerBotQueueItem promotion", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(aliceWakes) == 1 && strings.Contains(aliceWakes[0], "promoted-steer-reply")
		})

		// 2. Steered turn that fails with harness error delivers error reply to caller.
		resetReleaseCh()
		failMode.Store(true)
		turn2Done := make(chan error, 1)
		go func() {
			_, err := h.Send(ctx, "bob", "turn-2-fail", SendOptions{Source: "web"})
			turn2Done <- err
		}()
		waitBobEntered("turn-2-fail")
		rcFail, err := h.MessageBotSteer(ctx, "beta", "bob", "steer-into-failing-turn", 0)
		tbMust(t, err)
		tbFailIf(t, rcFail.AppliedMode != AppliedDeliverySteered, "expected steered into failing turn, got %+v", rcFail)
		closeReleaseCh()
		if err := <-turn2Done; err == nil {
			t.Fatal("expected turn-2-fail to return error")
		}
		waitCondition(t, 4*time.Second, "beta receives error reply on failed steered turn", func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(betaWakes) == 1 && strings.Contains(betaWakes[0], "Error: harness exploded")
		})

		// 3. Steered turn interrupted by user delivers "Error: stopped by user" reply to caller.
		resetReleaseCh()
		failMode.Store(false)
		turn3Done := make(chan error, 1)
		go func() {
			_, err := h.Send(ctx, "bob", "turn-3-interrupt", SendOptions{Source: "web"})
			turn3Done <- err
		}()
		waitBobEntered("turn-3-interrupt")
		rcInt, err := h.MessageBotSteerWithOptions(ctx, "beta", "bob", "steer-into-interrupted-turn", 0, MessageBotOptions{ReplyDelivery: state.TaskReplyDeliveryRecord})
		tbMust(t, err)
		tbFailIf(t, rcInt.AppliedMode != AppliedDeliverySteered, "expected steered into interrupted turn, got %+v", rcInt)
		interrupted, intErr := h.Interrupt("bob")
		tbFailIf(t, intErr != nil || !interrupted, "expected Interrupt(bob) to succeed, interrupted=%v err=%v", interrupted, intErr)
		<-turn3Done
		waitCondition(t, 4*time.Second, "beta receives stopped error reply on interrupted steered turn", func() bool {
			msgs, _ := h.Messages("beta", 30)
			for _, m := range msgs {
				if m.Role == "bot_in" && m.From == "bot:bob" && strings.Contains(m.Text, "Error: stopped by user") {
					return true
				}
			}
			return false
		})
	})
}

func TestCrossBotSteerInFlightMetaRoundTripAndRecovery(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. Regression check: serializeBotInFlightRun MUST preserve NotifyUser even when all other meta fields are zero!
	notifyOnly := serializeBotInFlightRun("run-notify-only", config.BotConfig{ID: "bob", Harness: "fake"}, "ses-1", "", 1, "u1", "hi", nil, SendOptions{NotifyUser: true}, false, 0, botInFlightMeta{
		NotifyUser: true,
	})
	var decodedNotify botInFlightMeta
	tbMust(t, json.Unmarshal([]byte(notifyOnly.MetaJSON), &decodedNotify))
	tbFailIf(t, !decodedNotify.NotifyUser, "expected NotifyUser=true preserved when sole field, got metaJSON=%s", notifyOnly.MetaJSON)

	// 2. Round-trip AsyncReply, ReplyDelivery, SteeredReplies, and SteeredNotifyUser through SQLite recovery.
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	ser := serializeBotInFlightRun(
		"run-recover-steer",
		config.BotConfig{ID: "bob", Harness: "recsteer"},
		"ses-rec-1",
		"",
		1,
		"u-rec-1",
		"primary prompt",
		nil,
		SendOptions{Source: "bot:alice", FromBotID: "alice", Hop: 1, NotifyUser: false, asyncReply: true, replyDelivery: state.TaskReplyDeliveryWake},
		false,
		0,
		botInFlightMeta{
			AsyncReply:    true,
			ReplyDelivery: state.TaskReplyDeliveryWake,
		},
	)
	tbMust(t, store.UpsertInFlightRun(ser))
	// Simulate mid-turn steer updating in_flight_runs.meta_json via UpdateInFlightRunMeta.
	updatedMeta := botInFlightMeta{
		AsyncReply:    true,
		ReplyDelivery: state.TaskReplyDeliveryWake,
		SteeredReplies: []crossBotReplyTarget{
			{FromBotID: "charlie", Hop: 1, ReplyDelivery: state.TaskReplyDeliveryRecord, NotifyUser: true, RefID: "msg-steer-1"},
		},
		SteeredNotifyUser: true,
	}
	tbMust(t, store.UpdateInFlightRunMeta(ser.RunID, encodeBotInFlightMeta(updatedMeta)))

	var (
		mu         sync.Mutex
		aliceWakes []string
	)
	th := &crossBotSteerFakeHarness{
		kind:         "recsteer",
		steerEnabled: true,
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Bot.ID == "alice" {
				mu.Lock()
				aliceWakes = append(aliceWakes, opts.Prompt)
				mu.Unlock()
				return &harness.TurnResult{BotID: "alice", SessionID: "s_a", Text: "NO_REPLY"}, nil
			}
			return &harness.TurnResult{BotID: "bob", SessionID: "s_b", Text: "recovered turn output"}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "alice", Name: "Alice", Workspace: filepath.Join(tmp, "workspaces", "alice"), Harness: th.Kind()},
			{ID: "charlie", Name: "Charlie", Workspace: filepath.Join(tmp, "workspaces", "charlie"), Harness: th.Kind()},
			{ID: "bob", Name: "Bob", Workspace: filepath.Join(tmp, "workspaces", "bob"), Harness: th.Kind()},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	// After startup recovery runs bob's turn:
	// - Alice (primary asyncReply=wake) is woken;
	// - Charlie (steered target with record) receives bot_in;
	// - Bob posts a visible assistant message because SteeredNotifyUser=true was preserved!
	waitCondition(t, 15*time.Second, "alice woken after crash-recovered cross-bot turn", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(aliceWakes) == 1 && strings.Contains(aliceWakes[0], "recovered turn output")
	})
	waitCondition(t, 15*time.Second, "charlie receives bot_in after crash-recovered steered turn", func() bool {
		msgs, _ := h.Messages("charlie", 20)
		for _, m := range msgs {
			if m.Role == "bot_in" && m.From == "bot:bob" && m.Text == "recovered turn output" {
				return true
			}
		}
		return false
	})
	bobMsgs, err := h.Messages("bob", 20)
	tbMust(t, err)
	hasAsst := false
	for _, m := range bobMsgs {
		if m.Role == "assistant" && m.Text == "recovered turn output" {
			hasAsst = true
		}
	}
	tbFailIf(t, !hasAsst, "expected visible assistant message on bob from restored SteeredNotifyUser=true, msgs=%+v", bobMsgs)
	_ = ctx
}

func TestActiveTaskCountExcludesCrossBotCollabTasks(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cbStarted := make(chan struct{}, 1)
	cbRelease := make(chan struct{})
	normStarted := make(chan struct{}, 1)
	normRelease := make(chan struct{})

	th := &crossBotSteerFakeHarness{
		kind: "countexclude",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.Contains(opts.Prompt, "cb-task-hold") {
				select {
				case cbStarted <- struct{}{}:
				default:
				}
				<-cbRelease
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_cb", Text: "cb-done"}, nil
			}
			if strings.Contains(opts.Prompt, "norm-task-hold") {
				select {
				case normStarted <- struct{}{}:
				default:
				}
				<-normRelease
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_norm", Text: "norm-done"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_other", Text: "NO_REPLY"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "alice", Name: "Alice", Workspace: filepath.Join(tmp, "workspaces", "alice"), Harness: th.Kind()},
			{ID: "bob", Name: "Bob", Workspace: filepath.Join(tmp, "workspaces", "bob"), Harness: th.Kind()},
		}
	})

	// 1. Start a cross-bot async task on bob -> ActiveTaskCount must stay 0 across all status endpoints.
	cbTask, err := h.MessageBotAsyncWithOptions(ctx, "alice", "bob", "cb-task-hold", 0, MessageBotOptions{ReplyDelivery: state.TaskReplyDeliveryRecord})
	tbMust(t, err)
	tbFailIf(t, !cbTask.IsCrossBotCollab(), "expected cbTask.IsCrossBotCollab()==true, got %+v", cbTask)
	rawJSON, err := json.Marshal(cbTask)
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(string(rawJSON), `"replyToBotId":"alice"`) || !strings.Contains(string(rawJSON), `"replyDelivery":"record"`),
		"expected replyToBotId and replyDelivery in BotTask JSON, got %s", string(rawJSON))

	select {
	case <-cbStarted:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for cross-bot task to start")
	}

	assertBobActiveCount := func(want int, phase string) {
		t.Helper()
		one, err := h.Status("bob")
		tbFailIf(t, err != nil || len(one) != 1 || one[0].ActiveTaskCount != want, "%s: Status(bob).ActiveTaskCount=%+v err=%v want=%d", phase, one, err, want)
		all, err := h.Status("")
		tbMust(t, err)
		for _, item := range all {
			if item.ID == "bob" {
				tbFailIf(t, item.ActiveTaskCount != want, "%s: Status(\"\")[bob].ActiveTaskCount=%d want=%d", phase, item.ActiveTaskCount, want)
			}
		}
		counts := h.activeTaskCountsByBot()
		tbFailIf(t, counts["bob"] != want, "%s: activeTaskCountsByBot()[bob]=%d want=%d", phase, counts["bob"], want)
	}

	assertBobActiveCount(0, "cross-bot task only")

	// 2. Start a normal worker sub-task alongside the cross-bot task -> ActiveTaskCount must be 1 (only the normal task).
	normTask, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "bob",
		Title:    "Normal sub-task",
		Prompt:   "norm-task-hold",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	tbFailIf(t, normTask.IsCrossBotCollab(), "expected normTask.IsCrossBotCollab()==false, got %+v", normTask)

	select {
	case <-normStarted:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for normal sub-task to start")
	}
	assertBobActiveCount(1, "cross-bot + normal task")

	// 3. Release both tasks -> ActiveTaskCount returns to 0.
	close(cbRelease)
	close(normRelease)
	tbMust(t, tbDrop1(h.WaitTask(ctx, cbTask.ID)))
	tbMust(t, tbDrop1(h.WaitTask(ctx, normTask.ID)))
	assertBobActiveCount(0, "after both tasks finished")

	// Ensure fmt import is used cleanly in failure messages if needed.
	_ = fmt.Sprintf("%s", cbTask.ID)
}

func TestActiveTaskCountExcludesQueuedWaitingDepsTasks(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	runStarted := make(chan string, 10)
	runRelease := make(chan struct{})
	depRelease := make(chan struct{})

	th := &crossBotSteerFakeHarness{
		kind: "queuedcount",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.HasPrefix(opts.Prompt, "run-hold-") {
				runStarted <- opts.Prompt
				<-runRelease
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_run", Text: "run-done"}, nil
			}
			if strings.HasPrefix(opts.Prompt, "dep-hold-") {
				runStarted <- opts.Prompt
				<-depRelease
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_dep", Text: "dep-done"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_other", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: th.Kind()},
		}
	})

	// Spawn 2 running tasks + 8 queued tasks waiting on prerequisites (matches real-world 2 running + 8 queued regression).
	var runIDs []string
	for i := 0; i < 2; i++ {
		tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
			BotID:    "forge",
			Title:    fmt.Sprintf("Running %d", i+1),
			Prompt:   fmt.Sprintf("run-hold-%d", i+1),
			Delivery: state.TaskDeliverySilent,
		})
		tbMust(t, err)
		runIDs = append(runIDs, tk.ID)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-runStarted:
		case <-time.After(15 * time.Second):
			t.Fatal("timed out waiting for running tasks to start")
		}
	}

	var depIDs []string
	for i := 0; i < 8; i++ {
		tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
			BotID:     "forge",
			Title:     fmt.Sprintf("Queued %d", i+1),
			Prompt:    fmt.Sprintf("dep-hold-%d", i+1),
			DependsOn: []string{runIDs[0]},
			Delivery:  state.TaskDeliverySilent,
		})
		tbMust(t, err)
		depIDs = append(depIDs, tk.ID)
	}

	// Wait until all 8 dependent tasks are persisted in queued/waiting_deps state while 2 remain running.
	waitCondition(t, 10*time.Second, "2 running + 8 queued waiting_deps tasks in ListTasks", func() bool {
		list, err := h.ListTasks("forge", state.TaskListFilter{Limit: 50})
		if err != nil || len(list) != 10 {
			return false
		}
		var nRunning, nQueued int
		for _, tk := range list {
			switch tk.Status {
			case state.TaskStatusRunning:
				nRunning++
			case state.TaskStatusQueued:
				if tk.CurrentAction == "waiting_deps" {
					nQueued++
				}
			}
		}
		return nRunning == 2 && nQueued == 8
	})

	assertForgeActiveCount := func(want int, phase string) {
		t.Helper()
		one, err := h.Status("forge")
		tbFailIf(t, err != nil || len(one) != 1 || one[0].ActiveTaskCount != want, "%s: Status(forge).ActiveTaskCount=%+v err=%v want=%d", phase, one, err, want)
		all, err := h.Status("")
		tbMust(t, err)
		for _, item := range all {
			if item.ID == "forge" {
				tbFailIf(t, item.ActiveTaskCount != want, "%s: Status(\"\")[forge].ActiveTaskCount=%d want=%d", phase, item.ActiveTaskCount, want)
			}
		}
		counts := h.activeTaskCountsByBot()
		tbFailIf(t, counts["forge"] != want, "%s: activeTaskCountsByBot()[forge]=%d want=%d", phase, counts["forge"], want)
	}

	// Core invariant: 2 running + 8 queued (waiting_deps) MUST report ActiveTaskCount == 2 (never 10).
	assertForgeActiveCount(2, "2 running + 8 queued waiting_deps")

	// Release prerequisites -> 8 dependent tasks transition to running.
	close(runRelease)
	for _, id := range runIDs {
		tbMust(t, tbDrop1(h.WaitTask(ctx, id)))
	}
	for i := 0; i < 8; i++ {
		select {
		case <-runStarted:
		case <-time.After(15 * time.Second):
			t.Fatalf("timed out waiting for dependent task %d/8 to start", i+1)
		}
	}
	assertForgeActiveCount(8, "all 8 dependent tasks now running")

	close(depRelease)
	for _, id := range depIDs {
		tbMust(t, tbDrop1(h.WaitTask(ctx, id)))
	}
	assertForgeActiveCount(0, "all tasks finished")
}
