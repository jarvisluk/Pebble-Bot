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

func TestCrossBotAsyncDoesNotLeakIntoMainSessionDeltaOrSeed(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var (
		mu                sync.Mutex
		forgeMainPrompts  []string
		workerExecCount   atomic.Int32
		workerStarted     = make(chan struct{})
		releaseWorker     = make(chan struct{})
		workerStartedOnce sync.Once
	)
	makeHarness := func(kind string) *taskTestHarness {
		return &taskTestHarness{
			kind: kind,
			fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				if opts.Bot.ID == "forge" && opts.ExtraEnv["PEBBLE_TASK_ID"] != "" {
					workerExecCount.Add(1)
					workerStartedOnce.Do(func() { close(workerStarted) })
					select {
					case <-releaseWorker:
					case <-runCtx.Done():
						return nil, runCtx.Err()
					}
					return &harness.TurnResult{
						BotID:      "forge",
						SessionID:  "forge_worker_s1",
						Text:       "Spawned Ripple rpl_12domain for 12-domain hardening",
						DurationMs: 20,
					}, nil
				}
				if opts.Bot.ID == "forge" {
					mu.Lock()
					forgeMainPrompts = append(forgeMainPrompts, opts.Prompt)
					mu.Unlock()
					return &harness.TurnResult{
						BotID:     "forge",
						SessionID: "forge_main_" + kind,
						Text:      "main-ok:" + kind,
					}, nil
				}
				return &harness.TurnResult{
					BotID:     opts.Bot.ID,
					SessionID: "prism_s1",
					Text:      "NO_REPLY",
				}, nil
			},
		}
	}

	hA := makeHarness("xbot-single-a")
	hB := makeHarness("xbot-single-b")

	tmp := t.TempDir()
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{
			{ID: "prism", Name: "Prism", Workspace: filepath.Join(tmp, "workspaces", "prism"), Harness: hA.Kind()},
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: hA.Kind()},
		},
	}
	store, err := state.NewStore(cfg.StateFile)
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	msgStore, err := state.NewMessageStore(cfg.MessagesDir)
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(hA)
	reg.Register(hB)
	h := New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })

	// 1. Establish warm main session on forge (sets LastSyncedSeq > 0).
	_, err = h.Send(ctx, "forge", "Initial warm-up turn", SendOptions{Source: "user"})
	tbMust(t, err)

	// 2. Prism sends async cross-bot dispatch to Forge (the exact trigger for the P0 bug).
	const dispatchPayload = "12-domain hardening spec: spawn tasks for all 12 domains"
	asyncTask, err := h.MessageBotAsyncWithOptions(ctx, "prism", "forge", dispatchPayload, 0, MessageBotOptions{
		ReplyDelivery: state.TaskReplyDeliveryRecord,
	})
	tbMust(t, err)

	select {
	case <-workerStarted:
	case <-ctx.Done():
		t.Fatalf("timed out waiting for async cross-bot worker to start")
	}

	// 3. While the async worker is STILL RUNNING (no bot_out yet), user messages forge's main session.
	// Forge MUST NOT receive [Delta conversation] and MUST NOT see prism's async dispatch.
	_, err = h.Send(ctx, "forge", "User check-in while worker runs", SendOptions{Source: "user"})
	tbMust(t, err)

	mu.Lock()
	tbFailIf(t, len(forgeMainPrompts) != 2, "expected 2 main prompts on forge, got %d", len(forgeMainPrompts))
	secondPrompt := forgeMainPrompts[1]
	mu.Unlock()
	tbFailIf(t, strings.Contains(secondPrompt, "[Delta conversation"), "async cross-bot bot_in falsely triggered Delta conversation on main session: %s", secondPrompt)
	tbFailIf(t, strings.Contains(secondPrompt, dispatchPayload), "async cross-bot dispatch leaked into main session prompt: %s", secondPrompt)

	// 4. Switch forge to a different harness (forcing handoffSeed / RecentSessionContextMessagesBefore)
	// while the async worker is STILL RUNNING -> STILL must NOT leak prism's async dispatch!
	nextHarness := hB.Kind()
	_, err = h.UpdateBot("forge", BotUpdate{Harness: &nextHarness})
	tbMust(t, err)
	_, err = h.Send(ctx, "forge", "Check-in after harness switch", SendOptions{Source: "user"})
	tbMust(t, err)

	mu.Lock()
	tbFailIf(t, len(forgeMainPrompts) != 3, "expected 3 main prompts on forge, got %d", len(forgeMainPrompts))
	thirdPrompt := forgeMainPrompts[2]
	mu.Unlock()
	tbFailIf(t, strings.Contains(thirdPrompt, dispatchPayload), "async cross-bot dispatch leaked into cross-harness seed prompt: %s", thirdPrompt)

	// 5. Rotate forge's session (forcing loadRecentSeedMessages / RecentContextMessagesBefore)
	// while the async worker is STILL RUNNING -> STILL must NOT leak prism's async dispatch!
	_, err = h.RotateSession("forge", "", false)
	tbMust(t, err)
	_, err = h.Send(ctx, "forge", "Check-in after session rotation", SendOptions{Source: "user"})
	tbMust(t, err)

	mu.Lock()
	tbFailIf(t, len(forgeMainPrompts) != 4, "expected 4 main prompts on forge, got %d", len(forgeMainPrompts))
	fourthPrompt := forgeMainPrompts[3]
	mu.Unlock()
	tbFailIf(t, strings.Contains(fourthPrompt, dispatchPayload), "async cross-bot dispatch leaked into rotated-session seed prompt: %s", fourthPrompt)

	// 6. Release worker -> finishes and appends responder bot_out on forge + caller bot_in on prism.
	close(releaseWorker)
	doneTask, err := h.WaitTask(ctx, asyncTask.ID)
	tbFailIf(t, err != nil || doneTask.Status != state.TaskStatusCompleted, "WaitTask: task=%+v err=%v", doneTask, err)
	tbFailIf(t, workerExecCount.Load() != 1, "expected async worker to execute exactly once, got %d", workerExecCount.Load())

	// 7. After worker completes (writing bot_out on forge), another user message on forge's main session
	// MUST NOT trigger a bogus [Delta conversation] either.
	_, err = h.Send(ctx, "forge", "Follow-up after worker completed", SendOptions{Source: "user"})
	tbMust(t, err)

	mu.Lock()
	tbFailIf(t, len(forgeMainPrompts) != 5, "expected 5 main prompts on forge, got %d", len(forgeMainPrompts))
	fifthPrompt := forgeMainPrompts[4]
	mu.Unlock()
	tbFailIf(t, strings.Contains(fifthPrompt, "[Delta conversation"), "completed async worker bot_out falsely triggered Delta conversation: %s", fifthPrompt)

	// 8. UI / Collab visibility remains intact on both bots with TaskID preserved.
	forgeCollab, err := h.CollabMessages("forge", "prism", 20)
	tbMust(t, err)
	var sawIn, sawOut bool
	for _, m := range forgeCollab {
		if m.TaskID == asyncTask.ID && m.Role == "bot_in" {
			sawIn = true
		}
		if m.TaskID == asyncTask.ID && m.Role == "bot_out" {
			sawOut = true
		}
	}
	tbFailIf(t, !sawIn || !sawOut, "expected both bot_in and bot_out preserved in forge CollabMessages, got %+v", forgeCollab)
}

func TestCrossBotAsyncCrossHostSyncIsolationAndCallerReplyPreserved(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var workerExecs atomic.Int32
	th := &taskTestHarness{
		kind: "xbot-sync-fake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] != "" {
				workerExecs.Add(1)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_" + opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "prism", Name: "Prism", Workspace: filepath.Join(tmp, "workspaces", "prism"), Harness: th.Kind()},
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: th.Kind()},
		}
	})

	forgeSess, err := store.EnsureActiveSession("forge", th.Kind(), "")
	tbMust(t, err)
	prismSess, err := store.EnsureActiveSession("prism", th.Kind(), "")
	tbMust(t, err)

	base := time.Date(2027, 1, 1, 0, 50, 0, 0, time.UTC)
	ts := func(offset time.Duration) string {
		return base.Add(offset).Format(state.FixedWidthUTCFormat)
	}

	// Simulate Node B receiving synced messages from Node A where bot_tasks does NOT have tsk_remote_1.
	// Step 1: Only forge's bot_in has synced so far (fail-closed check even before prism's bot_out arrives).
	_, err = store.ImportMessages([]state.SyncMessageRow{
		{
			MsgUID:      "msg_remote_forge_in",
			SessionID:   forgeSess.ID,
			BotID:       "forge",
			Turn:        1,
			Role:        "bot_in",
			Sender:      "bot:prism",
			Recipient:   "bot:forge",
			Text:        "Remote async dispatch from node-a",
			ClientMsgID: "cb_remote_idem_1",
			OriginHost:  "node-a",
			TaskID:      "tsk_remote_1",
			CreatedAt:   ts(2 * time.Second),
		},
	})
	tbMust(t, err)

	deltaForge, err := store.SessionContextMessagesAfterSeq(forgeSess.ID, 0, "")
	tbMust(t, err)
	tbFailIf(t, len(deltaForge) != 0, "synced receiver bot_in must be excluded from SessionContextMessagesAfterSeq, got %+v", deltaForge)
	recentForge, err := store.RecentSessionContextMessagesBefore(forgeSess.ID, 20, "")
	tbMust(t, err)
	tbFailIf(t, len(recentForge) != 0, "synced receiver bot_in must be excluded from RecentSessionContextMessagesBefore, got %+v", recentForge)
	botRecentForge, err := store.RecentContextMessagesBefore("forge", 20, "")
	tbMust(t, err)
	tbFailIf(t, len(botRecentForge) != 0, "synced receiver bot_in must be excluded from RecentContextMessagesBefore, got %+v", botRecentForge)
	_, hasFirst, err := store.FirstSessionUserMessage(forgeSess.ID, "")
	tbMust(t, err)
	tbFailIf(t, hasFirst, "synced receiver bot_in must be excluded from FirstSessionUserMessage")

	// Cross-host idempotent retry on Node B with the same ClientMsgID must return tsk_remote_1
	// without spawning a duplicate local task!
	dedupTask, err := h.MessageBotAsyncWithOptions(ctx, "prism", "forge", "Remote async dispatch from node-a", 0, MessageBotOptions{
		ClientMsgID: "cb_remote_idem_1",
	})
	tbMust(t, err)
	tbFailIf(t, dedupTask.ID != "tsk_remote_1", "expected cross-host dedup task ID tsk_remote_1, got %q", dedupTask.ID)
	tbFailIf(t, workerExecs.Load() != 0, "cross-host dedup retry must not spawn a local worker, got %d execs", workerExecs.Load())

	// Step 2: Now sync prism's bot_out (t=1), forge's bot_out reply (t=3), and prism's bot_in reply (t=4).
	_, err = store.ImportMessages([]state.SyncMessageRow{
		{
			MsgUID:     "msg_remote_prism_out",
			SessionID:  prismSess.ID,
			BotID:      "prism",
			Turn:       1,
			Role:       "bot_out",
			Sender:     "bot:prism",
			Recipient:  "bot:forge",
			Text:       "Remote async dispatch from node-a",
			OriginHost: "node-a",
			TaskID:     "tsk_remote_1",
			CreatedAt:  ts(1 * time.Second),
		},
		{
			MsgUID:     "msg_remote_forge_out",
			SessionID:  forgeSess.ID,
			BotID:      "forge",
			Turn:       1,
			Role:       "bot_out",
			Sender:     "bot:forge",
			Recipient:  "bot:prism",
			Text:       "Completed on node-a",
			OriginHost: "node-a",
			TaskID:     "tsk_remote_1",
			CreatedAt:  ts(3 * time.Second),
		},
		{
			MsgUID:     "msg_remote_prism_in",
			SessionID:  prismSess.ID,
			BotID:      "prism",
			Turn:       1,
			Role:       "bot_in",
			Sender:     "bot:forge",
			Recipient:  "bot:prism",
			Text:       "Completed on node-a",
			OriginHost: "node-a",
			TaskID:     "tsk_remote_1",
			CreatedAt:  ts(4 * time.Second),
		},
	})
	tbMust(t, err)

	// Forge (receiver) STILL excludes both bot_in and bot_out on Node B.
	deltaForge, err = store.SessionContextMessagesAfterSeq(forgeSess.ID, 0, "")
	tbMust(t, err)
	tbFailIf(t, len(deltaForge) != 0, "synced receiver bot_in/bot_out must both be excluded on forge, got %+v", deltaForge)

	// Prism (caller) PRESERVES both its bot_out request and forge's bot_in reply on Node B!
	deltaPrism, err := store.SessionContextMessagesAfterSeq(prismSess.ID, 0, "")
	tbMust(t, err)
	tbFailIf(t, len(deltaPrism) != 2, "caller prism must retain both bot_out and bot_in reply on synced node, got %d: %+v", len(deltaPrism), deltaPrism)
	tbFailIf(t, deltaPrism[0].Role != "bot_out" || deltaPrism[1].Role != "bot_in", "unexpected caller prism delta roles: %+v", deltaPrism)

	// Annotation on caller's synced reply marks it as [async reply, task=tsk_remote_1].
	note := h.handoffMessageAnnotation(deltaPrism[1])
	tbFailIf(t, !strings.Contains(note, "[async reply, task=tsk_remote_1]"), "expected async reply annotation on caller bot_in, got %q", note)
}

func TestCrossBotSingleConsumeIdempotencyConcurrentAndRestart(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var (
		asyncExecs atomic.Int32
		steerExecs atomic.Int32
		syncExecs  atomic.Int32
	)
	th := &crossBotSteerFakeHarness{
		kind:         "xbot-idem-fake",
		steerEnabled: true,
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			switch {
			case opts.ExtraEnv["PEBBLE_TASK_ID"] != "":
				asyncExecs.Add(1)
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_async", Text: "async-done"}, nil
			case strings.Contains(opts.Prompt, "STEER_IDEM"):
				steerExecs.Add(1)
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_steer", Text: "steer-done"}, nil
			case strings.Contains(opts.Prompt, "SYNC_IDEM"):
				syncExecs.Add(1)
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_sync", Text: "sync-done"}, nil
			default:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_other", Text: "NO_REPLY"}, nil
			}
		},
	}

	tmp := t.TempDir()
	stateFile := filepath.Join(tmp, "sessions.json")
	msgDir := filepath.Join(tmp, "messages")
	newTestHub := func() (*Hub, *state.Store) {
		cfg := &config.HubConfig{
			ProjectRoot: tmp,
			SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
			StateFile:   stateFile,
			MessagesDir: msgDir,
			Bots: []config.BotConfig{
				{ID: "prism", Name: "Prism", Workspace: filepath.Join(tmp, "workspaces", "prism"), Harness: th.Kind()},
				{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: th.Kind()},
			},
		}
		store, err := state.NewStore(stateFile)
		tbMust(t, err)
		msgStore, err := state.NewMessageStore(msgDir)
		tbMust(t, err)
		reg := harness.NewRegistry()
		reg.Register(th)
		return New(cfg, store, msgStore, reg), store
	}

	h1, store1 := newTestHub()

	// 1. Concurrent storm of 12 goroutines calling MessageBotAsyncWithOptions with the same ClientMsgID.
	const workers = 12
	taskIDs := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	startCh := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startCh
			tk, err := h1.MessageBotAsyncWithOptions(ctx, "prism", "forge", "Ship P0 fix", 0, MessageBotOptions{
				ReplyDelivery: state.TaskReplyDeliveryRecord,
				ClientMsgID:   "idem-async-storm-1",
			})
			errs[idx] = err
			if tk != nil {
				taskIDs[idx] = tk.ID
			}
		}(i)
	}
	close(startCh)
	wg.Wait()

	canonicalTaskID := taskIDs[0]
	tbFailIf(t, canonicalTaskID == "", "expected non-empty canonical task ID, errs=%v", errs)
	for i := 0; i < workers; i++ {
		tbMustf(t, errs[i], "goroutine %d failed: %v", i)
		tbFailIf(t, taskIDs[i] != canonicalTaskID, "goroutine %d got taskID=%q, want canonical %q", i, taskIDs[i], canonicalTaskID)
	}
	doneTk, err := h1.WaitTask(ctx, canonicalTaskID)
	tbFailIf(t, err != nil || doneTk.Status != state.TaskStatusCompleted, "WaitTask: tk=%+v err=%v", doneTk, err)
	tbFailIf(t, asyncExecs.Load() != 1, "expected exactly 1 async execution across 12 concurrent retries, got %d", asyncExecs.Load())

	// Verify strictly 1 bot_in on forge and 1 bot_out on prism for this task.
	forgeMsgs, err := h1.Messages("forge", 50)
	tbMust(t, err)
	forgeInCnt := 0
	for _, m := range forgeMsgs {
		if m.Role == "bot_in" && m.TaskID == canonicalTaskID {
			forgeInCnt++
		}
	}
	tbFailIf(t, forgeInCnt != 1, "expected 1 bot_in on forge, got %d", forgeInCnt)

	prismMsgs, err := h1.Messages("prism", 50)
	tbMust(t, err)
	prismOutCnt := 0
	for _, m := range prismMsgs {
		if m.Role == "bot_out" && m.TaskID == canonicalTaskID {
			prismOutCnt++
		}
	}
	tbFailIf(t, prismOutCnt != 1, "expected 1 bot_out on prism, got %d", prismOutCnt)

	// 2. Concurrent storm on MessageBotSteerWithOptions with the same ClientMsgID.
	var steerWG sync.WaitGroup
	steerStart := make(chan struct{})
	steerErrs := make([]error, workers)
	for i := 0; i < workers; i++ {
		steerWG.Add(1)
		go func(idx int) {
			defer steerWG.Done()
			<-steerStart
			_, steerErrs[idx] = h1.MessageBotSteerWithOptions(ctx, "prism", "forge", "STEER_IDEM status check", 0, MessageBotOptions{
				ReplyDelivery: state.TaskReplyDeliveryRecord,
				ClientMsgID:   "idem-steer-storm-1",
			})
		}(i)
	}
	close(steerStart)
	steerWG.Wait()
	for i := 0; i < workers; i++ {
		tbMustf(t, steerErrs[i], "steer goroutine %d failed: %v", i)
	}
	waitCondition(t, 4*time.Second, "forge idle after steer storm", func() bool {
		st, serr := h1.Status("forge")
		return serr == nil && len(st) == 1 && !st[0].Busy && st[0].Queued == 0 && steerExecs.Load() >= 1
	})
	tbFailIf(t, steerExecs.Load() != 1, "expected exactly 1 steer execution across %d concurrent retries, got %d", workers, steerExecs.Load())

	// 3. Sync MessageBotWithOptions idempotency across retries.
	res1, err := h1.MessageBotWithOptions(ctx, "prism", "forge", "SYNC_IDEM check", 0, MessageBotOptions{ClientMsgID: "idem-sync-1"})
	tbMust(t, err)
	tbFailIf(t, res1.Text != "sync-done", "unexpected first sync reply: %+v", res1)
	_, err = h1.MessageBotWithOptions(ctx, "prism", "forge", "SYNC_IDEM check", 0, MessageBotOptions{ClientMsgID: "idem-sync-1"})
	tbMust(t, err)
	tbFailIf(t, syncExecs.Load() != 1, "expected exactly 1 sync execution on retry, got %d", syncExecs.Load())

	// 4. Restart persistence: close Hub 1, open Hub 2 on the same SQLite DB, retry with same ClientMsgID.
	h1.Close()
	_ = store1.Close()

	h2, store2 := newTestHub()
	defer func() {
		h2.Close()
		_ = store2.Close()
	}()
	afterRestartTk, err := h2.MessageBotAsyncWithOptions(ctx, "prism", "forge", "Ship P0 fix", 0, MessageBotOptions{
		ReplyDelivery: state.TaskReplyDeliveryRecord,
		ClientMsgID:   "idem-async-storm-1",
	})
	tbMust(t, err)
	tbFailIf(t, afterRestartTk.ID != canonicalTaskID, "expected restart retry to return %q, got %q", canonicalTaskID, afterRestartTk.ID)
	tbFailIf(t, asyncExecs.Load() != 1, "expected restart retry not to re-execute worker, got %d", asyncExecs.Load())
}

func TestCrossBotHandoffAnnotationBeltAndSuspenders(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{kind: "xbot-annot-fake"}
	h, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "prism", Name: "Prism", Workspace: filepath.Join(tmp, "workspaces", "prism"), Harness: th.Kind()},
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: th.Kind()},
		}
	})

	tk, err := store.CreateBotTask(state.BotTask{
		ID:           "tsk_owned_42",
		BotID:        "forge",
		Kind:         state.TaskKindWorker,
		Title:        "Harden cluster",
		Prompt:       "Harden cluster",
		Status:       state.TaskStatusRunning,
		Delivery:     state.TaskDeliverySilent,
		ReplyToBotID: "prism",
	})
	tbMust(t, err)

	// 1. Standalone formatSeedMessageLine on bot_in with TaskID is fail-closed annotated.
	receiverMsg := state.ChatMessage{
		ID:     "m_1",
		BotID:  "forge",
		Role:   "bot_in",
		From:   "bot:prism",
		To:     "bot:forge",
		Text:   "Harden all 12 domains",
		TaskID: tk.ID,
	}
	standalone := formatSeedMessageLine(receiverMsg)
	tbFailIf(t, !strings.Contains(standalone, "DO NOT re-accept or spawn duplicate tasks") || !strings.Contains(standalone, tk.ID), "standalone annotation missing guard: %s", standalone)

	// 2. Hub-annotated handoff window includes exact task status for receiver-owned bot_in.
	block, kept := selectAndFormatHandoffWindow(handoffWindowOpts{
		Header:          "[Delta conversation since your last turn]",
		Messages:        []state.ChatMessage{receiverMsg},
		MaxChars:        2000,
		AnnotateMessage: h.handoffMessageAnnotation,
	})
	tbFailIf(t, kept != 1, "expected 1 formatted message, got %d", kept)
	tbFailIf(t, !strings.Contains(block, fmt.Sprintf("[handled by async task %s (running) — DO NOT re-accept or spawn duplicate tasks]", tk.ID)), "hub annotation missing task status guard: %s", block)

	// 3. Caller-side reply bot_in is annotated as [async reply, task=...].
	callerReply := state.ChatMessage{
		ID:     "m_2",
		BotID:  "prism",
		Role:   "bot_in",
		From:   "bot:forge",
		To:     "bot:prism",
		Text:   "All 12 domains started",
		TaskID: tk.ID,
	}
	callerBlock, _ := selectAndFormatHandoffWindow(handoffWindowOpts{
		Header:          "[Delta conversation since your last turn]",
		Messages:        []state.ChatMessage{callerReply},
		MaxChars:        2000,
		AnnotateMessage: h.handoffMessageAnnotation,
	})
	tbFailIf(t, !strings.Contains(callerBlock, fmt.Sprintf("[async reply, task=%s]", tk.ID)), "caller reply annotation mismatch: %s", callerBlock)
}

func TestCrossBotNotifyUserReceiptDoesNotRaceClaimTaskReplyDelivery(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{kind: "xbot-receipt-race-fake"}
	_, store := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{
			{ID: "prism", Name: "Prism", Workspace: filepath.Join(tmp, "workspaces", "prism"), Harness: th.Kind()},
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: th.Kind()},
		}
	})

	tk, err := store.CreateBotTask(state.BotTask{
		ID:           "tsk_cb_receipt_race",
		BotID:        "forge",
		Kind:         state.TaskKindWorker,
		Title:        "User-facing handoff",
		Prompt:       "Ask user",
		Status:       state.TaskStatusCompleted,
		Delivery:     state.TaskDeliveryReceipt,
		ReplyToBotID: "prism",
		Output:       "Notified user",
	})
	tbMust(t, err)

	// ListPendingTaskReceipts MUST NOT pick up cross-bot tasks (ReplyToBotID != "").
	pending, err := store.ListPendingTaskReceipts("forge", 10)
	tbMust(t, err)
	for _, p := range pending {
		tbFailIf(t, p.ID == tk.ID, "ListPendingTaskReceipts must not return cross-bot task %s", tk.ID)
	}

	// DismissPendingReceipts MUST NOT overwrite injected_at on cross-bot tasks.
	tbMust(t, store.DismissPendingReceipts("forge"))

	// ClaimTaskReplyDelivery MUST still succeed once and only once.
	claimed, err := store.ClaimTaskReplyDelivery(tk.ID)
	tbMust(t, err)
	tbFailIf(t, !claimed, "ClaimTaskReplyDelivery must succeed after ListPendingTaskReceipts + DismissPendingReceipts")
	claimedAgain, err := store.ClaimTaskReplyDelivery(tk.ID)
	tbMust(t, err)
	tbFailIf(t, claimedAgain, "second ClaimTaskReplyDelivery must be idempotent (false)")
}
