package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBotClientMsgIDPersistAndPersistedDedup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(ws, 0o755))

	var runCount atomic.Int32
	turnDone := make(chan struct{}, 4)
	reg := harness.NewRegistry()
	reg.Register(&fakeCmdHarness{
		onRun: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := runCount.Add(1)
			defer func() { turnDone <- struct{}{} }()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_cmsg_1", Text: fmt.Sprintf("reply-%d", n)}, nil
		},
	})
	store, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	tbMust(t, err)
	defer store.Close()

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		StateFile:   filepath.Join(dir, "state", "hub.db"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: ws}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Validation: reject overly long or control-character clientMsgId.
	if _, _, _, err := h.HandleInputAsyncWithReceipt("alpha", "hello", SendOptions{Source: "web", ClientMsgID: strings.Repeat("a", MaxClientMsgIDLen+1)}); !errors.Is(err, ErrInvalidClientMsgID) {
		t.Fatalf("expected ErrInvalidClientMsgID for too-long ID, got %v", err)
	}
	if _, _, _, err := h.HandleInputAsyncWithReceipt("alpha", "hello", SendOptions{Source: "web", ClientMsgID: "bad\nid"}); !errors.Is(err, ErrInvalidClientMsgID) {
		t.Fatalf("expected ErrInvalidClientMsgID for control char ID, got %v", err)
	}

	_, receipt1, accepted, err := h.HandleInputAsyncWithReceipt("alpha", "hello world", SendOptions{Source: "web", ClientMsgID: "  cmsg_main_1  "})
	tbFailIf(t, err != nil || !accepted, "first send failed: accepted=%v err=%v", accepted, err)
	tbFailIf(t, receipt1.MessageID == "" || receipt1.AppliedMode != AppliedDeliveryStarted || receipt1.Deduplicated, "unexpected first receipt: %+v", receipt1)

	select {
	case <-turnDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 1")
	}

	// Verify SSE message event carried clientMsgId.
	sawSSEClientMsg := false
	deadline := time.After(2 * time.Second)
	for !sawSSEClientMsg {
		select {
		case ev := <-subCh:
			if ev.Type == "message" {
				if msg, ok := ev.Payload.(state.ChatMessage); ok && msg.ID == receipt1.MessageID && msg.ClientMsgID == "cmsg_main_1" {
					sawSSEClientMsg = true
				}
			}
		case <-deadline:
			t.Fatalf("did not observe SSE message event with clientMsgId=cmsg_main_1")
		}
	}

	// Verify SQLite persisted message carries clientMsgId.
	msgs, err := h.Messages("alpha", 20)
	tbMust(t, err)
	userCount := 0
	for _, m := range msgs {
		if m.Role == "user" && m.ID == receipt1.MessageID {
			userCount++
			tbFailIf(t, m.ClientMsgID != "cmsg_main_1", "persisted message clientMsgId=%q, want cmsg_main_1", m.ClientMsgID)
		}
	}
	tbFailIf(t, userCount != 1, "expected 1 persisted user message, got %d", userCount)

	// Retry with same clientMsgId: must deduplicate and NOT trigger another turn or duplicate message.
	_, receipt2, accepted2, err := h.HandleInputAsyncWithReceipt("alpha", "hello world", SendOptions{Source: "web", ClientMsgID: "cmsg_main_1"})
	tbFailIf(t, err != nil || !accepted2, "retry send failed: accepted=%v err=%v", accepted2, err)
	tbFailIf(t, !receipt2.Deduplicated || receipt2.MessageID != receipt1.MessageID, "expected deduplicated receipt with original messageId=%q, got %+v", receipt1.MessageID, receipt2)

	// Give any unintended async work a chance to surface, then assert runCount == 1.
	waitCondition(t, 2*time.Second, "bot idle", func() bool {
		st, err := h.Status("alpha")
		return err == nil && len(st) == 1 && !st[0].Busy
	})
	tbFailIf(t, runCount.Load() != 1, "expected harness to run exactly once, got %d", runCount.Load())

	msgsAfter, err := h.Messages("alpha", 20)
	tbMust(t, err)
	userCountAfter := 0
	for _, m := range msgsAfter {
		if m.Role == "user" {
			userCountAfter++
		}
	}
	tbFailIf(t, userCountAfter != 1, "expected still 1 user message after retry, got %d", userCountAfter)
}

func TestBotClientMsgIDQueuedDedupAndConcurrentRetry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(ws, 0o755))

	turn1Entered := make(chan struct{})
	releaseTurn1 := make(chan struct{})
	var mu sync.Mutex
	var seenPrompts []string
	reg := harness.NewRegistry()
	reg.Register(&fakeCmdHarness{
		onRun: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			idx := len(seenPrompts) + 1
			seenPrompts = append(seenPrompts, opts.Prompt)
			mu.Unlock()
			if idx == 1 {
				close(turn1Entered)
				<-releaseTurn1
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_q_1", Text: fmt.Sprintf("ok-%d", idx)}, nil
		},
	})
	store, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	tbMust(t, err)
	defer store.Close()

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		StateFile:   filepath.Join(dir, "state", "hub.db"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: ws}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	// Start turn 1 so bot is busy.
	_, _, _, err = h.HandleInputAsyncWithReceipt("alpha", "turn-1", SendOptions{Source: "web", ClientMsgID: "cmsg_t1"})
	tbMust(t, err)
	select {
	case <-turn1Entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 1 to start")
	}

	// Queue turn 2 while bot is busy.
	_, qRec1, accepted, err := h.HandleInputAsyncWithReceipt("alpha", "queued-msg", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue, ClientMsgID: "cmsg_q1"})
	tbFailIf(t, err != nil || !accepted, "queue send 1 failed: accepted=%v err=%v", accepted, err)
	tbFailIf(t, qRec1.AppliedMode != AppliedDeliveryQueued || qRec1.QueueItemID <= 0 || qRec1.Deduplicated, "unexpected queue receipt 1: %+v", qRec1)

	// Retry same clientMsgId while queued -> deduplicated with same queueItemId.
	_, qRec2, accepted2, err := h.HandleInputAsyncWithReceipt("alpha", "queued-msg", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue, ClientMsgID: "cmsg_q1"})
	tbFailIf(t, err != nil || !accepted2, "queue retry failed: accepted=%v err=%v", accepted2, err)
	tbFailIf(t, !qRec2.Deduplicated || qRec2.AppliedMode != AppliedDeliveryQueued || qRec2.QueueItemID != qRec1.QueueItemID, "expected deduplicated queued receipt with itemID=%d, got %+v", qRec1.QueueItemID, qRec2)

	// Concurrent burst of retries for a brand-new clientMsgId while busy -> exactly 1 queued item.
	const burst = 6
	receipts := make([]SendReceipt, burst)
	errs := make([]error, burst)
	var wg sync.WaitGroup
	wg.Add(burst)
	for i := 0; i < burst; i++ {
		go func(idx int) {
			defer wg.Done()
			_, r, _, e := h.HandleInputAsyncWithReceipt("alpha", "concurrent-queued", SendOptions{Source: "web", DeliveryMode: DeliveryModeQueue, ClientMsgID: "cmsg_q_burst"})
			receipts[idx] = r
			errs[idx] = e
		}(i)
	}
	wg.Wait()

	var burstItemID int64
	dedupCount := 0
	for i := 0; i < burst; i++ {
		tbMustf(t, errs[i], "burst[%d] failed: %v", i, errs[i])
		tbFailIf(t, receipts[i].QueueItemID <= 0 || receipts[i].AppliedMode != AppliedDeliveryQueued, "burst[%d] unexpected receipt: %+v", i, receipts[i])
		if burstItemID == 0 {
			burstItemID = receipts[i].QueueItemID
		} else {
			tbFailIf(t, receipts[i].QueueItemID != burstItemID, "burst[%d] got different queueItemID=%d want %d", i, receipts[i].QueueItemID, burstItemID)
		}
		if receipts[i].Deduplicated {
			dedupCount++
		}
	}
	tbFailIf(t, dedupCount != burst-1, "expected %d deduplicated receipts in burst, got %d", burst-1, dedupCount)

	pending, err := store.ListPendingDeliveries(state.DeliveryTargetBot, "alpha", 20)
	tbFailIf(t, err != nil || len(pending) != 2, "expected exactly 2 pending deliveries (cmsg_q1 + cmsg_q_burst), got %d err=%v", len(pending), err)

	// Release turn 1 and wait for all 3 turns to drain.
	close(releaseTurn1)
	waitCondition(t, 4*time.Second, "all 3 turns completed", func() bool {
		mu.Lock()
		n := len(seenPrompts)
		mu.Unlock()
		st, err := h.Status("alpha")
		return n == 3 && err == nil && len(st) == 1 && !st[0].Busy
	})

	// Verify all 3 user messages persisted with their clientMsgIds.
	msgs, err := h.Messages("alpha", 50)
	tbMust(t, err)
	gotIDs := map[string]int{}
	for _, m := range msgs {
		if m.Role == "user" && m.ClientMsgID != "" {
			gotIDs[m.ClientMsgID]++
		}
	}
	for _, want := range []string{"cmsg_t1", "cmsg_q1", "cmsg_q_burst"} {
		tbFailIf(t, gotIDs[want] != 1, "expected clientMsgId %q persisted once, got map=%v", want, gotIDs)
	}
}

func TestTaskSendClientMsgIDIdempotencyAndEventPropagation(t *testing.T) {
	t.Parallel()
	turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var prompts []string
	th := &taskTestHarness{
		kind: "taskcmsgfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			idx := len(prompts) + 1
			prompts = append(prompts, opts.Prompt)
			mu.Unlock()
			if idx == 1 {
				close(turn1Entered)
				<-releaseTurn1
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_tcmsg_1", Text: fmt.Sprintf("done-%d", idx)}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	ctx := context.Background()

	subID, subCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "initial", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	select {
	case <-turn1Entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for task turn 1")
	}

	// Send follow-up while running (queued) with clientMsgId.
	_, rec1, err := h.SendToTaskWithReceipt(ctx, tk.ID, "follow-up-1", TaskSendOptions{Mode: DeliveryModeQueue, ClientMsgID: "task_cmsg_q1"})
	tbMust(t, err)
	tbFailIf(t, rec1.AppliedMode != AppliedDeliveryQueued || rec1.QueueItemID <= 0 || rec1.Deduplicated, "unexpected task receipt 1: %+v", rec1)

	// Retry while still queued -> deduplicated with same queueItemId.
	_, rec2, err := h.SendToTaskWithReceipt(ctx, tk.ID, "follow-up-1", TaskSendOptions{Mode: DeliveryModeQueue, ClientMsgID: "task_cmsg_q1"})
	tbMust(t, err)
	tbFailIf(t, !rec2.Deduplicated || rec2.QueueItemID != rec1.QueueItemID, "expected deduplicated queued task receipt, got %+v", rec2)

	pend, err := store.ListPendingDeliveries(state.DeliveryTargetTask, tk.ID, 20)
	tbFailIf(t, err != nil || len(pend) != 1, "expected 1 pending task delivery, got %d err=%v", len(pend), err)

	// Release turn 1 and wait for completion.
	close(releaseTurn1)
	done, err := h.WaitTask(ctx, tk.ID)
	tbFailIf(t, err != nil || done.Status != state.TaskStatusCompleted, "WaitTask failed: done=%+v err=%v", done, err)

	// Verify task_event broadcast + persisted bot_task_events contain clientMsgId.
	events, err := h.ListTaskEventsFiltered(tk.ID, 0, 200, true)
	tbMust(t, err)
	foundPersisted := false
	for _, ev := range events {
		if ev.EventType == state.TaskEventMessage {
			if m, ok := ev.Payload.(map[string]any); ok && m["role"] == "user" && m["clientMsgId"] == "task_cmsg_q1" {
				foundPersisted = true
			}
		}
	}
	tbFailIf(t, !foundPersisted, "expected persisted user task event with clientMsgId=task_cmsg_q1, events=%+v", events)

	sawSSE := false
	drainDeadline := time.After(2 * time.Second)
	for !sawSSE {
		select {
		case ev := <-subCh:
			if ev.Type == "task_event" {
				if tev, ok := ev.Payload.(state.BotTaskEvent); ok && tev.EventType == state.TaskEventMessage {
					if m, ok := tev.Payload.(map[string]any); ok && m["clientMsgId"] == "task_cmsg_q1" {
						sawSSE = true
					}
				}
			}
		case <-drainDeadline:
			t.Fatal("did not observe SSE task_event with clientMsgId=task_cmsg_q1")
		}
	}

	// Retry same clientMsgId AFTER completion -> must deduplicate and NOT restart task.
	_, recAfter, err := h.SendToTaskWithReceipt(ctx, tk.ID, "follow-up-1", TaskSendOptions{ClientMsgID: "task_cmsg_q1"})
	tbMust(t, err)
	tbFailIf(t, !recAfter.Deduplicated, "expected deduplicated receipt after task completion, got %+v", recAfter)

	// Send a brand-new follow-up on the completed task -> restarts task and propagates clientMsgId.
	_, recIdle1, err := h.SendToTaskWithReceipt(ctx, tk.ID, "follow-up-2", TaskSendOptions{ClientMsgID: "task_cmsg_idle1"})
	tbMust(t, err)
	tbFailIf(t, recIdle1.Deduplicated || recIdle1.AppliedMode != AppliedDeliveryStarted, "unexpected idle send receipt: %+v", recIdle1)

	done2, err := h.WaitTask(ctx, tk.ID)
	tbFailIf(t, err != nil || done2.Status != state.TaskStatusCompleted, "WaitTask 2 failed: done=%+v err=%v", done2, err)

	// Retry task_cmsg_idle1 -> deduplicated without running turn 4.
	_, recIdleDup, err := h.SendToTaskWithReceipt(ctx, tk.ID, "follow-up-2", TaskSendOptions{ClientMsgID: "task_cmsg_idle1"})
	tbMust(t, err)
	tbFailIf(t, !recIdleDup.Deduplicated, "expected deduplicated receipt for task_cmsg_idle1, got %+v", recIdleDup)

	mu.Lock()
	gotPrompts := append([]string(nil), prompts...)
	mu.Unlock()
	tbFailIf(t, len(gotPrompts) != 3, "expected exactly 3 harness turns (initial + 2 unique follow-ups), got %d: %v", len(gotPrompts), gotPrompts)
}

func TestResolveInboundAttachmentsExpiredAndMissing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(ws, 0o755))

	reg := harness.NewRegistry()
	reg.Register(&fakeCmdHarness{
		onRun: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_att_1", Text: "ok"}, nil
		},
	})
	store, err := state.NewStore(filepath.Join(dir, "state", "hub.db"))
	tbMust(t, err)
	defer store.Close()

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		StateFile:   filepath.Join(dir, "state", "hub.db"),
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: ws}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	// 1. Missing mediaId fails with ErrAttachmentExpired on main chat.
	_, _, _, err = h.HandleInputAsyncWithReceipt("alpha", "check file", SendOptions{Source: "web", MediaIDs: []string{"med_nonexistent_1"}})
	tbFailIf(t, !errors.Is(err, ErrAttachmentExpired), "expected ErrAttachmentExpired, got %v", err)
	var expErr *AttachmentExpiredError
	tbFailIf(t, !errors.As(err, &expErr) || len(expErr.MissingIDs) != 1 || expErr.MissingIDs[0] != "med_nonexistent_1", "unexpected AttachmentExpiredError: %+v", expErr)

	// 2. Expired staged attachment cleaned by GC fails with ErrAttachmentExpired.
	att, err := h.SaveInboundAttachment("alpha", "note.txt", []byte("hello"))
	tbMust(t, err)
	cleaned := h.RunAttachmentGC(time.Now().UTC().Add(48 * time.Hour))
	tbFailIf(t, cleaned < 1, "expected GC to clean staged attachment")
	_, _, _, err = h.HandleInputAsyncWithReceipt("alpha", "retry send", SendOptions{Source: "web", MediaIDs: []string{att.Media.ID}})
	tbFailIf(t, !errors.Is(err, ErrAttachmentExpired), "expected ErrAttachmentExpired after GC, got %v", err)

	// 3. Staged attachment whose ExpiresAt already passed (before GC runs) also fails with ErrAttachmentExpired.
	att2, err := h.SaveInboundAttachment("alpha", "stale.txt", []byte("stale"))
	tbMust(t, err)
	rec, found, err := store.GetAttachment(att2.Media.ID)
	tbFailIf(t, err != nil || !found, "GetAttachment: found=%v err=%v", found, err)
	rec.ExpiresAt = time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	tbMust(t, store.UpsertAttachment(rec))
	_, _, _, err = h.HandleInputAsyncWithReceipt("alpha", "send stale", SendOptions{Source: "web", MediaIDs: []string{att2.Media.ID}})
	tbFailIf(t, !errors.Is(err, ErrAttachmentExpired), "expected ErrAttachmentExpired for expired ExpiresAt, got %v", err)

	// 4. Task follow-up with missing mediaId also returns ErrAttachmentExpired.
	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "alpha", Prompt: "init", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	_, err = h.WaitTask(context.Background(), tk.ID)
	tbMust(t, err)
	_, _, err = h.SendToTaskWithReceipt(context.Background(), tk.ID, "follow-up", TaskSendOptions{MediaIDs: []string{"med_missing_task"}})
	tbFailIf(t, !errors.Is(err, ErrAttachmentExpired), "expected ErrAttachmentExpired on SendToTaskWithReceipt, got %v", err)
}
