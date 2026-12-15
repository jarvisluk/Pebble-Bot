package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestP0RippleUnreadDigestOver50NeverDropsTriggeringMention(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var mu sync.Mutex
	var workerPrompts, coordPrompts []string
	th := &taskTestHarness{
		kind: "p0ripple60",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "worker" {
				workerPrompts = append(workerPrompts, opts.Prompt)
				mu.Unlock()
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_p0_60", Text: ""}, nil
			} else if opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				coordPrompts = append(coordPrompts, opts.Prompt)
			}
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_p0_60", Text: "ack"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Burst Board", Goal: "Verify >50 unread posts never drop latest mention"})
	tbMust(t, err)
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "worker", Brief: "Stand by for mentions"})
	tbMust(t, err)
	workerID := members[0].ID
	waitCondition(t, 4*time.Second, "worker settled after initial turn", func() bool {
		tk, gerr := h.GetTask(workerID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted
	})
	initialTk, err := h.GetTask(workerID)
	tbMust(t, err)
	initialReadSeq := initialTk.LastReadSeq
	for i := 1; i <= 59; i++ {
		if _, err := h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorSystem, AuthorAlias: "observer", Kind: state.RipplePostKindUpdate, Body: fmt.Sprintf("background update #%02d", i), SuppressWake: true}); err != nil {
			t.Fatalf("post %d: %v", i, err)
		}
	}
	p60 := tbVal(h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorCoordinator, AuthorAlias: "coordinator", Kind: state.RipplePostKindUpdate, Body: "@worker final critical directive #60"}))(t, "post 60: %v")
	waitCondition(t, 4*time.Second, "worker consumed post #60", func() bool {
		tk, gerr := h.GetTask(workerID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted && tk.LastReadSeq == p60.Seq
	})
	mu.Lock()
	gotWorkerPrompts := append([]string(nil), workerPrompts...)
	mu.Unlock()
	tbFailIf(t, len(gotWorkerPrompts) < 2, "expected at least 2 worker turns (initial + wakeup), got %d", len(gotWorkerPrompts))
	wakeupPrompt := gotWorkerPrompts[len(gotWorkerPrompts)-1]
	tbFailIf(t, !strings.Contains(wakeupPrompt, "@worker final critical directive #60"), "expected post #60 mentioning @worker to be delivered, got:\n%s", wakeupPrompt)
	tbFailIf(t, !strings.Contains(wakeupPrompt, "10 earlier unread post(s) omitted"), "expected omission notice for 10 earlier posts, got:\n%s", wakeupPrompt)
	wantReadHint := fmt.Sprintf("pebble ripple read --id %s --after-seq %d", r.ID, initialReadSeq)
	tbFailIf(t, !strings.Contains(wakeupPrompt, wantReadHint), "expected omission notice to include %q, got:\n%s", wantReadHint, wakeupPrompt)
	tbFailIf(t, strings.Contains(wakeupPrompt, "`ripple_read`"), "omission notice must not reference non-core MCP tool `ripple_read`:\n%s", wakeupPrompt)
	tbFailIf(t, strings.Contains(wakeupPrompt, "background update #01") || strings.Contains(wakeupPrompt, "background update #10"), "expected earliest 10 posts to be omitted from 50-post window, got:\n%s", wakeupPrompt)
	tbFailIf(t, !strings.Contains(wakeupPrompt, "background update #11") || !strings.Contains(wakeupPrompt, "background update #59"), "expected latest 50 posts (#11..#60) to be included, got:\n%s", wakeupPrompt)
	idx11, idx59, idx60 := strings.Index(wakeupPrompt, "background update #11"), strings.Index(wakeupPrompt, "background update #59"), strings.Index(wakeupPrompt, "final critical directive #60")
	tbFailIf(t, !(idx11 < idx59 && idx59 < idx60), "expected posts in ascending chronological order (#11 < #59 < #60), indices=%d,%d,%d", idx11, idx59, idx60)
	_, boundedSeq := h.buildRippleUnreadDigestForMember(*r, initialReadSeq, p60.Seq+99, workerID)
	tbFailIf(t, boundedSeq != p60.Seq, "expected deliveredSeq=%d (actual max included post), got %d", p60.Seq, boundedSeq)
	_, emptySeq := h.buildRippleUnreadDigestForMember(*r, p60.Seq, p60.Seq+10, workerID)
	tbFailIf(t, emptySeq != 0, "expected deliveredSeq=0 when no unread posts exist in range, got %d", emptySeq)
	pCoord61 := tbVal(h.PostRippleBoard(ctx, r.ID, RipplePostRequest{AuthorKind: state.RippleAuthorWorker, AuthorID: workerID, AuthorAlias: "worker", Kind: state.RipplePostKindUpdate, Body: "@coordinator finished burst task #61"}))(t, "post 61: %v")
	waitCondition(t, 4*time.Second, "coordinator consumed post #61", func() bool {
		mu.Lock()
		n := len(coordPrompts)
		mu.Unlock()
		cur, gerr := h.GetRipple(r.ID)
		return gerr == nil && n >= 1 && cur.CoordinatorReadSeq == pCoord61.Seq
	})
	mu.Lock()
	lastCoord := coordPrompts[len(coordPrompts)-1]
	mu.Unlock()
	tbFailIf(t, !strings.Contains(lastCoord, "@coordinator finished burst task #61"), "expected coordinator digest to include post #61, got:\n%s", lastCoord)
}
func TestP0SessionRotateHandoffNotePreservesMultilineOver500Chars(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var mu sync.Mutex
	var prompts []string
	th := &taskTestHarness{
		kind: "p0handoff",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			prompts = append(prompts, opts.Prompt)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_p0_ho", Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	tbMustf(t, tbDrop1(h.Send(ctx, "ops", "initial planning turn", SendOptions{Source: "web"})), "turn 1 failed: %v")
	multilineNote := strings.Join([]string{"# Migration Handoff", "1. Completed schema audit for ripple_posts and verified composite indexes.", "2. Remaining work in internal/hub/tasks.go: bound wake output and verify delivery fencing under load.", "3. Open decision: keep TaskKindDesktop interruptible while isolating TaskKindWorker and Ripple members.", "4. Verification steps: run go test across internal/state, internal/hub, internal/pebbleapi, and internal/channel.", "5. Additional context padding: " + strings.Repeat("alpha-beta-gamma ", 18), "6. FINAL_HANDOFF_MARKER_LINE_INTACT: resume directly with step 2 without re-reading archived logs."}, "\n")
	if utf8.RuneCountInString(multilineNote) <= 500 {
		t.Fatalf("test fixture handoff note should exceed 500 runes, got %d", utf8.RuneCountInString(multilineNote))
	}
	rot, err := h.RotateSession("ops", multilineNote, false)
	tbFailIf(t, err != nil || !rot.Rotated, "RotateSession failed: rot=%+v err=%v", rot, err)
	tbMustf(t, tbDrop1(h.Send(ctx, "ops", "continue from handoff", SendOptions{Source: "web"})), "turn 2 failed: %v")
	mu.Lock()
	if len(prompts) < 2 {
		mu.Unlock()
		t.Fatalf("expected 2 prompts, got %d", len(prompts))
	}
	turn2Prompt := prompts[1]
	mu.Unlock()
	tbFailIf(t, !strings.Contains(turn2Prompt, "[Previous session handoff note]"), "expected dedicated [Previous session handoff note] block in Turn 1 prompt, got:\n%s", turn2Prompt)
	tbFailIf(t, !strings.Contains(turn2Prompt, multilineNote), "expected full multi-line handoff note preserved verbatim, got:\n%s", turn2Prompt)
	tbFailIf(t, !strings.Contains(turn2Prompt, "FINAL_HANDOFF_MARKER_LINE_INTACT"), "handoff note was truncated before final line:\n%s", turn2Prompt)
	hugeNote := "START_HUGE\n" + strings.Repeat("z", maxHandoffNoteSeedRunes+500) + "\nEND_HUGE"
	block := formatHandoffNoteBlock(hugeNote)
	if !strings.Contains(block, "START_HUGE") || strings.Contains(block, "END_HUGE") {
		t.Fatalf("expected huge handoff note to be capped at %d runes, got len=%d", maxHandoffNoteSeedRunes, utf8.RuneCountInString(block))
	}
	tbFailIf(t, !strings.Contains(block, "recall_session"), "expected truncation notice pointing to recall_session, got:\n%s", block)
}
func TestP0WakeCallbackOutputBoundedForTaskAndBotReply(t *testing.T) {
	t.Parallel()
	ctx, hugeTaskOut, hugeReplyOut := context.Background(), "TASK_HEAD_MARKER "+strings.Repeat("a", 4500)+" TASK_TAIL_MARKER", "REPLY_HEAD_MARKER "+strings.Repeat("b", 4500)+" REPLY_TAIL_MARKER"
	var mu sync.Mutex
	var alicePrompts []string
	th := &taskTestHarness{
		kind: "p0wakebound",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] != "" {
				if strings.Contains(opts.Prompt, "big-worker-job") {
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: hugeTaskOut}, nil
				}
				if strings.Contains(opts.Prompt, "big-reply-job") {
					return &harness.TurnResult{BotID: opts.Bot.ID, Text: hugeReplyOut}, nil
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "worker-ok"}, nil
			}
			if opts.Bot.ID == "alice" {
				mu.Lock()
				alicePrompts = append(alicePrompts, opts.Prompt)
				mu.Unlock()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_alice", Text: "ok"}, nil
		},
	}
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "alice", Name: "Alice", Workspace: filepath.Join(tmp, "alice"), Harness: th.kind}, {ID: "bob", Name: "Bob", Workspace: filepath.Join(tmp, "bob"), Harness: th.kind}}}
	h := New(cfg, store, nil, reg)
	t.Cleanup(h.Close)
	tk := tbVal(h.SpawnTask(ctx, TaskSpawnRequest{BotID: "alice", Title: "Big Worker", Prompt: "big-worker-job", Delivery: state.TaskDeliveryWake}))(t)
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk.ID)))
	waitCondition(t, 4*time.Second, "alice woken by TaskDeliveryWake", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(alicePrompts) >= 1
	})
	mu.Lock()
	wake1 := alicePrompts[0]
	mu.Unlock()
	tbFailIf(t, !strings.Contains(wake1, "TASK_HEAD_MARKER"), "expected TaskDeliveryWake prompt to retain head of output, got:\n%s", wake1)
	if strings.Contains(wake1, "TASK_TAIL_MARKER") {
		t.Fatalf("expected TaskDeliveryWake output to be truncated before tail marker, len=%d", utf8.RuneCountInString(wake1))
	}
	tbFailIf(t, !strings.Contains(wake1, "task_read") || !strings.Contains(wake1, "recall_session"), "expected TaskDeliveryWake truncation notice pointing to task_read/recall_session, got:\n%s", wake1)
	replyTask := tbVal(h.MessageBotAsyncWithDelivery(ctx, "alice", "bob", "big-reply-job", 0, state.TaskReplyDeliveryWake))(t)
	tbMust(t, tbDrop1(h.WaitTask(ctx, replyTask.ID)))
	waitCondition(t, 4*time.Second, "alice woken by TaskReplyDeliveryWake", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(alicePrompts) >= 2
	})
	mu.Lock()
	wake2 := alicePrompts[1]
	mu.Unlock()
	tbFailIf(t, !strings.Contains(wake2, "REPLY_HEAD_MARKER"), "expected bot_reply wake prompt to retain head of reply, got:\n%s", wake2)
	if strings.Contains(wake2, "REPLY_TAIL_MARKER") {
		t.Fatalf("expected bot_reply wake prompt to be truncated before tail marker, len=%d", utf8.RuneCountInString(wake2))
	}
	tbFailIf(t, !strings.Contains(wake2, "task_read") || !strings.Contains(wake2, "recall_session"), "expected bot_reply wake truncation notice pointing to task_read/recall_session, got:\n%s", wake2)
	failOut := "FAIL_HEAD_MARKER " + strings.Repeat("e", 4500) + " FAIL_TAIL_MARKER"
	failedTk := state.BotTask{ID: "tsk_fail_bound", BotID: "alice", Kind: state.TaskKindWorker, Title: "Big Fail", Status: state.TaskStatusFailed, Delivery: state.TaskDeliveryWake, Output: failOut, Error: "ERR_HEAD " + strings.Repeat("x", 4500) + " ERR_TAIL"}
	h.deliverTaskResult(failedTk, 0)
	waitCondition(t, 4*time.Second, "alice woken by failed TaskDeliveryWake", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(alicePrompts) >= 3
	})
	mu.Lock()
	wake3 := alicePrompts[2]
	mu.Unlock()
	if !strings.Contains(wake3, "FAIL_HEAD_MARKER") || strings.Contains(wake3, "FAIL_TAIL_MARKER") {
		t.Fatalf("expected failed TaskDeliveryWake output to be bounded, got len=%d", utf8.RuneCountInString(wake3))
	}
	if !strings.Contains(wake3, "ERR_HEAD") || strings.Contains(wake3, "ERR_TAIL") {
		t.Fatalf("expected failed TaskDeliveryWake error to be bounded, got len=%d", utf8.RuneCountInString(wake3))
	}
	tbFailIf(t, !strings.Contains(wake3, "task_read"), "expected failed TaskDeliveryWake truncation notice pointing to task_read, got:\n%s", wake3)
}
func TestP0HubInterruptOnlyStopsMainTurnNotBackgroundWorkersOrRipples(t *testing.T) {
	t.Parallel()
	ctx, mainStarted, workerStarted, rippleStarted, releaseBG := context.Background(), make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var mainStartedOnce, workerStartedOnce, rippleStartedOnce sync.Once
	var bgCancelled atomic.Bool
	th := &taskTestHarness{
		kind: "p0interrupt",
		fn: func(runCtx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			taskID, alias := opts.ExtraEnv["PEBBLE_TASK_ID"], opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"]
			switch {
			case alias == "bg-member":
				rippleStartedOnce.Do(func() { close(rippleStarted) })
				select {
				case <-releaseBG:
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_rip", Text: "ripple-member-survived"}, nil
				case <-runCtx.Done():
					bgCancelled.Store(true)
					return nil, runCtx.Err()
				}
			case taskID != "":
				workerStartedOnce.Do(func() { close(workerStarted) })
				select {
				case <-releaseBG:
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_wrk", Text: "worker-survived"}, nil
				case <-runCtx.Done():
					bgCancelled.Store(true)
					return nil, runCtx.Err()
				}
			default:
				mainStartedOnce.Do(func() { close(mainStarted) })
				<-runCtx.Done()
				return &harness.TurnResult{BotID: opts.Bot.ID}, runCtx.Err()
			}
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	workerTask, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Background Worker", Prompt: "run in background", Kind: state.TaskKindWorker, Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	<-workerStarted
	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Interrupt Isolation", Goal: "Ensure main chat stop does not kill ripple members"})
	tbMust(t, err)
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "bg-member", Brief: "Keep running through main interrupt"})
	tbMust(t, err)
	rippleMemberID := members[0].ID
	<-rippleStarted
	opsBot, ok := h.GetBot("ops")
	tbFailNowIf(t, !ok, "expected bot ops")
	mainAppDone := make(chan harness.PermissionResponse, 1)
	go func() {
		resp, _ := h.RequestApproval(ctx, opsBot, config.PermissionModeAsk, harness.PermissionRequest{ToolName: "Bash", Summary: "main cmd"})
		mainAppDone <- resp
	}()
	workerAppDone := make(chan harness.PermissionResponse, 1)
	workerAppCtx, cancelWorkerApp := context.WithCancel(ctx)
	defer cancelWorkerApp()
	go func() {
		resp, _ := h.RequestApprovalForTask(workerAppCtx, opsBot, workerTask.ID, "", config.PermissionModeAsk, harness.PermissionRequest{ToolName: "Bash", Summary: "worker cmd"})
		workerAppDone <- resp
	}()
	mainQDone := make(chan harness.QuestionResponse, 1)
	go func() {
		resp, _ := h.AskQuestion(ctx, opsBot, harness.QuestionRequest{Title: "Main question", Fields: []harness.QuestionField{{Key: "q1", Title: "ok?", Type: "text"}}})
		mainQDone <- resp
	}()
	workerQDone := make(chan harness.QuestionResponse, 1)
	go func() {
		resp, _ := h.AskQuestionForTask(workerAppCtx, opsBot, workerTask.ID, "", harness.QuestionRequest{Title: "Worker question", Fields: []harness.QuestionField{{Key: "q2", Title: "ok?", Type: "text"}}})
		workerQDone <- resp
	}()
	waitCondition(t, 2*time.Second, "both main and worker approvals/questions registered", func() bool {
		return len(h.ListApprovals("ops")) == 2 && len(h.ListQuestions("ops")) == 2
	})
	mainDone := make(chan error, 1)
	go func() {
		_, serr := h.Send(ctx, "ops", "long main turn", SendOptions{Source: "web"})
		mainDone <- serr
	}()
	<-mainStarted
	interrupted, err := h.Interrupt("ops")
	tbFailIf(t, err != nil || !interrupted, "expected Interrupt(ops) = (true, nil), got (%v, %v)", interrupted, err)
	select {
	case merr := <-mainDone:
		tbFailNowIf(t, merr == nil, "expected main turn error after Interrupt")
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for main turn to stop after Interrupt")
	}
	select {
	case resp := <-mainAppDone:
		tbFailIf(t, resp.Decision != "cancelled", "expected main approval cancelled, got %+v", resp)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for main approval cancellation")
	}
	select {
	case resp := <-mainQDone:
		tbFailIf(t, !resp.Cancelled, "expected main question cancelled, got %+v", resp)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for main question cancellation")
	}
	select {
	case resp := <-workerAppDone:
		t.Fatalf("background worker approval must NOT be cancelled by main Interrupt, got %+v", resp)
	case resp := <-workerQDone:
		t.Fatalf("background worker question must NOT be cancelled by main Interrupt, got %+v", resp)
	case <-time.After(80 * time.Millisecond):
	}
	remApprovals := h.ListApprovals("ops")
	tbFailIf(t, len(remApprovals) != 1 || remApprovals[0].TaskID != workerTask.ID, "expected only worker approval to remain pending, got %+v", remApprovals)
	remQuestions := h.ListQuestions("ops")
	tbFailIf(t, len(remQuestions) != 1 || remQuestions[0].TaskID != workerTask.ID, "expected only worker question to remain pending, got %+v", remQuestions)
	cancelWorkerApp()
	interruptedAgain, err := h.Interrupt("ops")
	tbFailIf(t, err != nil || interruptedAgain, "expected second Interrupt with only background tasks running to return (false, nil), got (%v, %v)", interruptedAgain, err)
	tbFailNowIf(t, bgCancelled.Load(), "background worker or ripple member was cancelled by Hub.Interrupt")
	close(releaseBG)
	doneWorker, err := h.WaitTask(ctx, workerTask.ID)
	tbFailIf(t, err != nil || doneWorker.Status != state.TaskStatusCompleted || doneWorker.Output != "worker-survived", "expected background worker to complete intact, got task=%+v err=%v", doneWorker, err)
	waitCondition(t, 4*time.Second, "ripple member survived and completed", func() bool {
		tk, gerr := h.GetTask(rippleMemberID)
		return gerr == nil && tk.Status == state.TaskStatusCompleted && tk.Output == "ripple-member-survived"
	})
}
func TestP0InternalWakeupsAndSlashRippleNeverPolluteUserChatTimeline(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var mu sync.Mutex
	var seenPrompts []string
	th := &taskTestHarness{
		kind: "p0impurity",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] != "" {
				return &harness.TurnResult{BotID: opts.Bot.ID, Text: "task-worker-done"}, nil
			}
			mu.Lock()
			seenPrompts = append(seenPrompts, opts.Prompt)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_impure", Text: "handled"}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	tbMustf(t, tbDrop1(h.HandleInput(ctx, "ops", "/ripple Build telemetry pipeline", SendOptions{Source: "web"})), "HandleInput /ripple failed: %v")
	_, msgID, accepted, err := h.HandleInputAsync("ops", "/ripple Audit storage layer", SendOptions{Source: "web"})
	tbFailIf(t, err != nil || !accepted || msgID == "", "HandleInputAsync /ripple failed: msgID=%q accepted=%v err=%v", msgID, accepted, err)
	waitCondition(t, 4*time.Second, "async /ripple turn finished", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seenPrompts) >= 2
	})
	mu.Lock()
	if !strings.Contains(seenPrompts[0], "Ripple Coordinator Mode Active") || !strings.Contains(seenPrompts[1], "Ripple Coordinator Mode Active") {
		mu.Unlock()
		t.Fatalf("expected harness to receive coordinator directive prompts for /ripple, got %+v", seenPrompts)
	}
	mu.Unlock()
	wakeupCases := []struct {
		source, prompt string
	}{{source: "ripple:rip_internal_1", prompt: "INTERNAL_RIPPLE_WAKEUP_BODY"}, {source: "task:tsk_internal_1", prompt: "INTERNAL_TASK_WAKEUP_BODY"}, {source: "routine:daily_health", prompt: "INTERNAL_ROUTINE_WAKEUP_BODY"}, {source: "system:watchdog", prompt: "INTERNAL_SYSTEM_WAKEUP_BODY"}}
	for _, tc := range wakeupCases {
		if _, err := h.Send(ctx, "ops", tc.prompt, SendOptions{Source: tc.source}); err != nil {
			t.Fatalf("Send(%s) failed: %v", tc.source, err)
		}
	}
	promptsBeforeRealWake := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(seenPrompts)
	}()
	wTask, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Silent Wake Check", Prompt: "wake-check", Delivery: state.TaskDeliveryWake})
	tbMust(t, err)
	tbMust(t, tbDrop1(h.WaitTask(ctx, wTask.ID)))
	ripples, err := h.ListRipples("ops", state.RippleListFilter{Status: state.RippleStatusActive})
	tbFailIf(t, err != nil || len(ripples) == 0, "expected active ripple from /ripple, got %+v err=%v", ripples, err)
	tbMust(t, tbDrop1(h.PostRippleBoard(ctx, ripples[0].ID, RipplePostRequest{AuthorKind: state.RippleAuthorWorker, AuthorAlias: "w1", Kind: state.RipplePostKindUpdate, Body: "@coordinator status ping from worker"})))
	waitCondition(t, 4*time.Second, "both real TaskDeliveryWake and wakeRippleCoordinator ran", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seenPrompts) >= promptsBeforeRealWake+2
	})
	tbMustf(t, tbDrop1(h.Send(ctx, "ops", "normal user hello", SendOptions{Source: "web"})), "normal user Send failed: %v")
	msgs := tbVal(h.Messages("ops", 100))(t)
	var userTexts []string
	for _, m := range msgs {
		tbFailIf(t, strings.Contains(m.Text, "Ripple Coordinator Mode Active"), "internal coordinator directive leaked into chat timeline: %+v", m)
		for _, tc := range wakeupCases {
			if strings.Contains(m.Text, tc.prompt) {
				t.Fatalf("internal wakeup (%s) leaked into user-visible timeline: %+v", tc.source, m)
			}
		}
		if m.Role == "user" {
			userTexts = append(userTexts, m.Text)
		}
	}
	wantUsers := []string{"/ripple Build telemetry pipeline", "/ripple Audit storage layer", "normal user hello"}
	tbFailIf(t, len(userTexts) != len(wantUsers), "unexpected user bubbles in timeline: got %q, want %q", userTexts, wantUsers)
	for i := range wantUsers {
		tbFailIf(t, userTexts[i] != wantUsers[i], "user bubble[%d] = %q, want %q", i, userTexts[i], wantUsers[i])
	}
	exported, _ := tbVal2(store.ExportMessagesSince(0, 500))(t, "ExportMessagesSince failed: %v")
	foundInternal := make(map[string]bool, len(wakeupCases))
	for _, row := range exported {
		if row.BotID != "ops" {
			continue
		}
		tbFailIf(t, row.Role == "user" && (strings.HasPrefix(row.Sender, "ripple:") || strings.HasPrefix(row.Sender, "task:") || strings.HasPrefix(row.Sender, "routine:") || strings.HasPrefix(row.Sender, "system:")), "internal wakeup source %q persisted as role=user: %+v", row.Sender, row)
		for _, tc := range wakeupCases {
			if row.Text == tc.prompt {
				if row.Role != "internal" {
					t.Fatalf("internal wakeup %s persisted with role=%q, want internal", tc.source, row.Role)
				}
				foundInternal[tc.source] = true
			}
		}
	}
	for _, tc := range wakeupCases {
		if !foundInternal[tc.source] {
			t.Fatalf("expected internal wakeup %s to be stored with role=internal in messages table", tc.source)
		}
	}
}
func TestP0RippleQuotaErrorClassifies529AndOverloaded(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want bool
	}{{name: "nil", err: nil, want: false}, {name: "http_529_overloaded", err: errors.New("HTTP 529 overloaded_error: Anthropic API is temporarily overloaded"), want: true}, {name: "status_529", err: errors.New("request failed with status 529"), want: true}, {name: "overloaded_error_code", err: errors.New(`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`), want: true}, {name: "http_429", err: errors.New("HTTP 429 Too Many Requests"), want: true}, {name: "classified_usage_limit", err: harness.ClassifiedError{Kind: harness.ErrorKindUsageLimit, Message: "provider cap hit"}, want: true}, {name: "classified_runtime", err: harness.ClassifiedError{Kind: harness.ErrorKindRuntime, Message: "unexpected crash"}, want: false}, {name: "http_500", err: errors.New("HTTP 500 Internal Server Error"), want: false}, {name: "generic_error", err: errors.New("syntax error in main.go"), want: false}}
	for _, tc := range cases {
		if got := isRippleQuotaError(tc.err); got != tc.want {
			t.Errorf("isRippleQuotaError(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
	ctx := context.Background()
	th := &taskTestHarness{
		kind: "p0quota529",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "overloaded-worker" {
				return nil, errors.New("HTTP 529 overloaded_error: API overloaded")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, nil)
	h.setTurnRetryBackoff(func(int) time.Duration { return time.Millisecond })
	r := tbVal(h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Overload Failover", Goal: "Verify 529 pauses member for quota/capacity failover"}))(t)
	members := tbVal(h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "overloaded-worker", Brief: "Trigger 529 overload"}))(t)
	waitCondition(t, 4*time.Second, "worker paused_quota on HTTP 529", func() bool {
		tk, gerr := h.GetTask(members[0].ID)
		return gerr == nil && tk.Status == state.TaskStatusPausedQuota
	})
}
