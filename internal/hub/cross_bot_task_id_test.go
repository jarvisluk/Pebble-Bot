package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMessageBotAsyncTaskIDBindingAndReplyDelivery(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var (
		mu             sync.Mutex
		aliceWakeCount int
		blockStarted   = make(chan struct{})
		releaseBlock   = make(chan struct{})
		blockOnce      sync.Once
	)
	th := &taskTestHarness{
		kind: "xbot-taskid-fake",
		fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Bot.ID == "alice" && opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				if strings.Contains(opts.Prompt, "hold-alice-lane") {
					blockOnce.Do(func() { close(blockStarted) })
					select {
					case <-releaseBlock:
					case <-runCtx.Done():
						return nil, runCtx.Err()
					}
					return &harness.TurnResult{BotID: "alice", SessionID: "alice_s1", Text: "alice finished blocking turn"}, nil
				}
				mu.Lock()
				aliceWakeCount++
				mu.Unlock()
				return &harness.TurnResult{BotID: "alice", SessionID: "alice_s1", Text: "NO_REPLY"}, nil
			}
			return &harness.TurnResult{
				BotID:      opts.Bot.ID,
				SessionID:  "bob_task_s1",
				Text:       "bob-answer:" + firstLineSummary(opts.Prompt, 50),
				DurationMs: 25,
				Usage:      harness.Usage{CostUSD: 0.002},
			}, nil
		},
	}

	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "alice", Name: "Alice", Workspace: filepath.Join(tmp, "workspaces", "alice"), Harness: th.Kind()},
			{ID: "bob", Name: "Bob", Workspace: filepath.Join(tmp, "workspaces", "bob"), Harness: th.Kind()},
		}
	})

	findByRoleAndTask := func(botID, role, taskID string) []state.ChatMessage {
		msgs, err := h.Messages(botID, 100)
		tbMust(t, err)
		var out []state.ChatMessage
		for _, m := range msgs {
			if m.Role == role && m.TaskID == taskID {
				out = append(out, m)
			}
		}
		return out
	}

	// 1. Record mode: caller bot_out/bot_in and target bot_in/bot_out all persist & return taskId.
	recTask, err := h.MessageBotAsyncWithOptions(ctx, "alice", "bob", "audit release notes", 0, MessageBotOptions{
		ReplyDelivery: state.TaskReplyDeliveryRecord,
	})
	tbMustf(t, err, "MessageBotAsyncWithOptions(record): %v")
	tbFailIf(t, !strings.HasPrefix(recTask.ID, "tsk_"), "expected pre-allocated tsk_ ID, got %q", recTask.ID)

	doneRec, err := h.WaitTask(ctx, recTask.ID)
	tbFailIf(t, err != nil || doneRec.Status != state.TaskStatusCompleted, "WaitTask(record): task=%+v err=%v", doneRec, err)

	// Calling deliverTaskBotReply again must remain idempotent and never duplicate messages.
	h.deliverTaskBotReply(*doneRec, 1)

	aliceOut := findByRoleAndTask("alice", "bot_out", recTask.ID)
	aliceIn := findByRoleAndTask("alice", "bot_in", recTask.ID)
	bobIn := findByRoleAndTask("bob", "bot_in", recTask.ID)
	bobOut := findByRoleAndTask("bob", "bot_out", recTask.ID)
	tbFailIf(t, len(aliceOut) != 1 || aliceOut[0].To != "bot:bob" || aliceOut[0].Text != "audit release notes", "alice bot_out mismatch: %+v", aliceOut)
	tbFailIf(t, len(aliceIn) != 1 || aliceIn[0].From != "bot:bob" || !strings.Contains(aliceIn[0].Text, "bob-answer:"), "alice bot_in mismatch: %+v", aliceIn)
	tbFailIf(t, len(bobIn) != 1 || bobIn[0].From != "bot:alice" || bobIn[0].Text != "audit release notes", "bob bot_in mismatch: %+v", bobIn)
	tbFailIf(t, len(bobOut) != 1 || bobOut[0].To != "bot:alice" || !strings.Contains(bobOut[0].Text, "bob-answer:"), "bob bot_out mismatch: %+v", bobOut)

	// JSON wire check: taskId is serialized on cross-bot messages and omitted when empty.
	rawWithTask, err := json.Marshal(aliceOut[0])
	tbMust(t, err)
	tbFailIf(t, !strings.Contains(string(rawWithTask), `"taskId":"`+recTask.ID+`"`), "expected JSON taskId on bot_out, got %s", string(rawWithTask))

	// Anti-spam boundary: cross-bot tasks must NOT emit task stage cards.
	for _, botID := range []string{"alice", "bob"} {
		msgs, err := h.Messages(botID, 100)
		tbMust(t, err)
		for _, m := range msgs {
			tbFailIf(t, m.Role == "stage", "cross-bot task must not emit stage card on %s: %+v", botID, m)
		}
	}

	// CollabMessages must preserve TaskID on both sides.
	aliceCollab, err := h.CollabMessages("alice", "bob", 20)
	tbFailIf(t, err != nil || len(aliceCollab) != 2 || aliceCollab[0].TaskID != recTask.ID || aliceCollab[1].TaskID != recTask.ID, "alice CollabMessages missing TaskID: err=%v msgs=%+v", err, aliceCollab)
	bobCollab, err := h.CollabMessages("bob", "alice", 20)
	tbFailIf(t, err != nil || len(bobCollab) != 2 || bobCollab[0].TaskID != recTask.ID || bobCollab[1].TaskID != recTask.ID, "bob CollabMessages missing TaskID: err=%v msgs=%+v", err, bobCollab)

	// 2. Wake mode (idle caller lane -> fastStart path in enqueueOrSteerBot).
	wakeTask, err := h.MessageBotAsyncWithOptions(ctx, "alice", "bob", "check wake idle path", 0, MessageBotOptions{
		ReplyDelivery: state.TaskReplyDeliveryWake,
	})
	tbMustf(t, err, "MessageBotAsyncWithOptions(wake idle): %v")
	doneWake, err := h.WaitTask(ctx, wakeTask.ID)
	tbFailIf(t, err != nil || doneWake.Status != state.TaskStatusCompleted, "WaitTask(wake idle): task=%+v err=%v", doneWake, err)

	waitCondition(t, 4*time.Second, "alice woken for wake idle task", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return aliceWakeCount >= 1
	})

	tbFailIf(t, len(findByRoleAndTask("alice", "bot_out", wakeTask.ID)) != 1, "wake idle alice bot_out missing TaskID")
	tbFailIf(t, len(findByRoleAndTask("alice", "bot_in", wakeTask.ID)) != 1, "wake idle alice bot_in missing TaskID")
	tbFailIf(t, len(findByRoleAndTask("bob", "bot_in", wakeTask.ID)) != 1, "wake idle bob bot_in missing TaskID")
	tbFailIf(t, len(findByRoleAndTask("bob", "bot_out", wakeTask.ID)) != 1, "wake idle bob bot_out missing TaskID")

	// 3. Wake mode while caller lane is BUSY (queued via botQueuePayload -> dequeued later).
	sendDone := make(chan error, 1)
	go func() {
		_, serr := h.Send(ctx, "alice", "hold-alice-lane", SendOptions{Source: "user"})
		sendDone <- serr
	}()
	select {
	case <-blockStarted:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for alice blocking turn to start")
	}

	queuedWakeTask, err := h.MessageBotAsyncWithOptions(ctx, "alice", "bob", "check wake queued path", 0, MessageBotOptions{
		ReplyDelivery: state.TaskReplyDeliveryWake,
	})
	tbMustf(t, err, "MessageBotAsyncWithOptions(wake queued): %v")
	doneQueuedWake, err := h.WaitTask(ctx, queuedWakeTask.ID)
	tbFailIf(t, err != nil || doneQueuedWake.Status != state.TaskStatusCompleted, "WaitTask(wake queued): task=%+v err=%v", doneQueuedWake, err)

	// Wait until the wake reply has been queued on alice's busy lane before releasing the block.
	waitCondition(t, 4*time.Second, "wake reply enqueued on busy alice lane", func() bool {
		h.lanesMu.RLock()
		lane := h.lanes["alice"]
		h.lanesMu.RUnlock()
		return lane != nil && lane.queued.Load() > 0
	})

	close(releaseBlock)
	select {
	case serr := <-sendDone:
		tbMustf(t, serr, "alice blocking turn failed: %v")
	case <-ctx.Done():
		t.Fatalf("timed out waiting for alice blocking turn to finish")
	}

	waitCondition(t, 4*time.Second, "alice processed queued wake reply", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return aliceWakeCount >= 2
	})

	tbFailIf(t, len(findByRoleAndTask("alice", "bot_out", queuedWakeTask.ID)) != 1, "wake queued alice bot_out missing TaskID")
	tbFailIf(t, len(findByRoleAndTask("alice", "bot_in", queuedWakeTask.ID)) != 1, "wake queued alice bot_in missing TaskID after dequeue")
	tbFailIf(t, len(findByRoleAndTask("bob", "bot_in", queuedWakeTask.ID)) != 1, "wake queued bob bot_in missing TaskID")
	tbFailIf(t, len(findByRoleAndTask("bob", "bot_out", queuedWakeTask.ID)) != 1, "wake queued bob bot_out missing TaskID")

	// Normal user message still has empty TaskID (omitted in JSON).
	aliceMsgs, err := h.Messages("alice", 100)
	tbMust(t, err)
	foundUser := false
	for _, m := range aliceMsgs {
		if m.Role == "user" && m.Text == "hold-alice-lane" {
			foundUser = true
			rawUser, err := json.Marshal(m)
			tbMust(t, err)
			tbFailIf(t, m.TaskID != "" || strings.Contains(string(rawUser), `"taskId"`), "normal user message should omit taskId: %s", string(rawUser))
		}
	}
	tbFailIf(t, !foundUser, "expected hold-alice-lane user message in alice history")
}
