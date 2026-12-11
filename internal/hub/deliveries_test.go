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

func TestTaskFollowUpCoalescingAndCombinedAttachments(t *testing.T) {
	t.Parallel()
	turn1Entered := make(chan struct{})
	releaseTurn1 := make(chan struct{})

	type observedTurn struct {
		prompt      string
		sessionID   string
		attachments []harness.Attachment
	}
	var (
		mu    sync.Mutex
		turns []observedTurn
	)

	th := &taskTestHarness{
		kind: "coalescefake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			turnIdx := len(turns) + 1
			turns = append(turns, observedTurn{
				prompt:      opts.Prompt,
				sessionID:   opts.SessionID,
				attachments: append([]harness.Attachment(nil), opts.Attachments...),
			})
			mu.Unlock()
			if turnIdx == 1 {
				close(turn1Entered)
				<-releaseTurn1
			}
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt_coal_1",
				Text:      fmt.Sprintf("done-%d", turnIdx),
			}, nil
		},
	}

	h, store := newTaskTestHub(t, th, nil)
	ctx := context.Background()

	// Seed two inbound attachments so SendToTaskWithOptions resolves them.
	h.inboundAttsMu.Lock()
	h.inboundAtts["att-1"] = inboundAttEntry{
		media: state.MessageMedia{ID: "att-1", Kind: "file", Name: "a.txt"},
		att:   harness.Attachment{ID: "att-1", Kind: "file", Name: "a.txt", Path: "/tmp/a.txt"},
	}
	h.inboundAtts["att-3"] = inboundAttEntry{
		media: state.MessageMedia{ID: "att-3", Kind: "file", Name: "c.txt"},
		att:   harness.Attachment{ID: "att-3", Kind: "file", Name: "c.txt", Path: "/tmp/c.txt"},
	}
	h.inboundAttsMu.Unlock()

	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "initial turn",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask: %v", err)
	}
	<-turn1Entered

	// Queue 3 rapid follow-ups while Turn 1 is actively running.
	if _, err := h.SendToTaskWithOptions(ctx, tk.ID, "follow-up alpha", TaskSendOptions{MediaIDs: []string{"att-1"}}); err != nil {
		t.Fatalf("SendToTask 1: %v", err)
	}
	if _, err := h.SendToTask(ctx, tk.ID, "follow-up beta"); err != nil {
		t.Fatalf("SendToTask 2: %v", err)
	}
	if _, err := h.SendToTaskWithOptions(ctx, tk.ID, "follow-up gamma", TaskSendOptions{MediaIDs: []string{"att-3"}}); err != nil {
		t.Fatalf("SendToTask 3: %v", err)
	}

	// Verify all 3 follow-ups are durably persisted in SQLite agent_deliveries while Turn 1 runs.
	pending, err := store.ListPendingDeliveries(state.DeliveryTargetTask, tk.ID, 20)
	if err != nil || len(pending) != 3 {
		t.Fatalf("expected 3 durable pending deliveries in SQLite, got %+v err=%v", pending, err)
	}

	close(releaseTurn1)
	done, err := h.WaitTask(ctx, tk.ID)
	if err != nil || done.Status != state.TaskStatusCompleted {
		t.Fatalf("WaitTask: done=%+v err=%v", done, err)
	}

	// All 3 queued follow-ups must coalesce into ONE single Turn 2.
	mu.Lock()
	gotTurns := append([]observedTurn(nil), turns...)
	mu.Unlock()
	if len(gotTurns) != 2 {
		t.Fatalf("expected exactly 2 harness turns (1 initial + 1 coalesced), got %d: %+v", len(gotTurns), gotTurns)
	}
	t2 := gotTurns[1]
	if t2.sessionID != "rt_coal_1" {
		t.Fatalf("expected Turn 2 to reuse rt_coal_1, got %q", t2.sessionID)
	}
	for _, want := range []string{"follow-up alpha", "follow-up beta", "follow-up gamma"} {
		if !strings.Contains(t2.prompt, want) {
			t.Fatalf("expected coalesced Turn 2 prompt to contain %q, got:\n%s", want, t2.prompt)
		}
	}
	if len(t2.attachments) != 2 || t2.attachments[0].Name != "a.txt" || t2.attachments[1].Name != "c.txt" {
		t.Fatalf("expected combined attachments [a.txt, c.txt], got %+v", t2.attachments)
	}

	// All mailbox rows must now be acked (0 pending).
	left, err := store.ListPendingDeliveries(state.DeliveryTargetTask, tk.ID, 20)
	if err != nil || len(left) != 0 {
		t.Fatalf("expected 0 pending deliveries after completion, got %+v err=%v", left, err)
	}
}

func TestTaskFollowUpsPreservedAcrossFailureQuotaPauseAndCancelDeadLetter(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// 1. Quota pause preserves queued follow-ups in SQLite and delivers them coalesced after model/harness failover.
	turn1Entered := make(chan struct{})
	var turn1EnteredOnce sync.Once
	releaseTurn1 := make(chan struct{})
	var backupMu sync.Mutex
	var backupPrompts []string

	primary := &taskTestHarness{
		kind: "qprimary",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"] == "worker" {
				turn1EnteredOnce.Do(func() { close(turn1Entered) })
				<-releaseTurn1
				return nil, errors.New("HTTP 429 resource_exhausted: quota exceeded")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "coord_s1", Text: "ok"}, nil
		},
	}
	backup := &taskTestHarness{
		kind: "qbackup",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			backupMu.Lock()
			backupPrompts = append(backupPrompts, opts.Prompt)
			backupMu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "backup_s1", Text: "@coordinator resumed cleanly"}, nil
		},
	}

	h, store := newTaskTestHub(t, primary, nil)
	h.registry.Register(backup)

	r, err := h.CreateRipple(ctx, RippleCreateRequest{BotID: "ops", Title: "Quota Mailbox", Goal: "Preserve follow-ups"})
	if err != nil {
		t.Fatal(err)
	}
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{
		Alias: "worker",
		Brief: "Initial task",
	})
	if err != nil {
		t.Fatal(err)
	}
	<-turn1Entered

	if _, err := h.SendToTask(ctx, members[0].ID, "queued-during-quota-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SendToTask(ctx, members[0].ID, "queued-during-quota-2"); err != nil {
		t.Fatal(err)
	}
	close(releaseTurn1)

	waitCondition(t, 4*time.Second, "worker paused_quota", func() bool {
		tk, gerr := h.GetTask(members[0].ID)
		return gerr == nil && tk.Status == state.TaskStatusPausedQuota
	})

	// Both follow-ups MUST remain pending in SQLite (never dropped).
	pend, err := store.ListPendingDeliveries(state.DeliveryTargetTask, members[0].ID, 20)
	if err != nil || len(pend) != 2 {
		t.Fatalf("expected 2 preserved pending deliveries on paused_quota, got %+v err=%v", pend, err)
	}

	// Switch to backup harness; default Resume=true drains the preserved deliveries on the new harness!
	if _, err := h.SwitchRippleMemberModel(ctx, r.ID, "worker", RippleModelSwitchRequest{
		Harness: "qbackup",
		Model:   "backup-pro",
		Reason:  "failover",
	}); err != nil {
		t.Fatalf("SwitchRippleMemberModel: %v", err)
	}

	waitCondition(t, 4*time.Second, "backup consumed preserved follow-ups", func() bool {
		tk, gerr := h.GetTask(members[0].ID)
		pendNow, _ := store.ListPendingDeliveries(state.DeliveryTargetTask, members[0].ID, 10)
		return gerr == nil && tk.Status == state.TaskStatusWaiting && len(pendNow) == 0
	})

	backupMu.Lock()
	gotBackup := append([]string(nil), backupPrompts...)
	backupMu.Unlock()
	if len(gotBackup) != 1 {
		t.Fatalf("expected exactly 1 coalesced backup turn, got %d: %+v", len(gotBackup), gotBackup)
	}
	for _, want := range []string{"Continued on harness qbackup", "queued-during-quota-1", "queued-during-quota-2"} {
		if !strings.Contains(gotBackup[0], want) {
			t.Fatalf("expected backup prompt to contain %q, got:\n%s", want, gotBackup[0])
		}
	}

	// 2. Failing an in-flight mailbox turn releases the claimed delivery back to pending for retry.
	var flakyCalls atomic.Int32
	flaky := &taskTestHarness{
		kind: "flakyrelease",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := flakyCalls.Add(1)
			if n == 2 {
				return nil, errors.New("transient backend error")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "flaky_s1", Text: "ok:" + opts.Prompt}, nil
		},
	}
	h2, store2 := newTaskTestHub(t, flaky, nil)
	ftk, err := h2.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "turn-1", Delivery: state.TaskDeliverySilent})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h2.WaitTask(ctx, ftk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h2.SendToTask(ctx, ftk.ID, "important-followup"); err != nil {
		t.Fatal(err)
	}
	waitCondition(t, 4*time.Second, "flaky turn 2 failed", func() bool {
		cur, _ := h2.GetTask(ftk.ID)
		return cur != nil && cur.Status == state.TaskStatusFailed
	})
	// Claimed in-flight delivery MUST have been released back to pending!
	releasedPend, err := store2.ListPendingDeliveries(state.DeliveryTargetTask, ftk.ID, 10)
	if err != nil || len(releasedPend) != 1 {
		t.Fatalf("expected released delivery back in pending, got %+v err=%v", releasedPend, err)
	}
	if _, err := h2.wakeTaskForDeliveries(ctx, ftk.ID); err != nil {
		t.Fatalf("wakeTaskForDeliveries: %v", err)
	}
	doneRetry, err := h2.WaitTask(ctx, ftk.ID)
	if err != nil || doneRetry.Status != state.TaskStatusCompleted || doneRetry.Output != "ok:important-followup" {
		t.Fatalf("expected released delivery to complete on retry, got %+v err=%v", doneRetry, err)
	}
	if left, _ := store2.ListPendingDeliveries(state.DeliveryTargetTask, ftk.ID, 10); len(left) != 0 {
		t.Fatalf("expected 0 pending after retry ack, got %+v", left)
	}

	// 3. CancelTask marks queued pending deliveries dead.
	cancelStarted := make(chan struct{})
	cancelHarness := &taskTestHarness{
		kind: "canceldead",
		fn: func(tctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			close(cancelStarted)
			<-tctx.Done()
			return nil, tctx.Err()
		},
	}
	h3, store3 := newTaskTestHub(t, cancelHarness, nil)
	ctk, err := h3.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "hang", Delivery: state.TaskDeliverySilent})
	if err != nil {
		t.Fatal(err)
	}
	<-cancelStarted
	if _, err := h3.SendToTask(ctx, ctk.ID, "doomed-followup"); err != nil {
		t.Fatal(err)
	}
	if _, err := h3.CancelTask(ctk.ID); err != nil {
		t.Fatal(err)
	}
	if rem, _ := store3.ListPendingDeliveries(state.DeliveryTargetTask, ctk.ID, 10); len(rem) != 0 {
		t.Fatalf("expected 0 pending deliveries after CancelTask, got %+v", rem)
	}
}

func TestHubStartupRecoversInFlightDeliveriesWithoutAutoRerun(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Interrupted running task with stale in_flight delivery -> SettleInterruptedTasks makes it failed -> RecoverInFlightDeliveries marks delivery dead (never auto-rerun).
	runningTask, err := st.CreateBotTask(state.BotTask{BotID: "ops", Prompt: "interrupted", Status: state.TaskStatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.EnqueueAgentDelivery(state.AgentDelivery{TargetKind: state.DeliveryTargetTask, TargetID: runningTask.ID, Source: "followup"})
	_, _ = st.ClaimPendingDeliveries(state.DeliveryTargetTask, runningTask.ID, 1, 1)

	// 2. Quota-paused task with stale in_flight delivery -> resets to pending without auto-waking until model switch.
	pausedTask, err := st.CreateBotTask(state.BotTask{BotID: "ops", Prompt: "paused", Status: state.TaskStatusPausedQuota})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.EnqueueAgentDelivery(state.AgentDelivery{
		TargetKind:  state.DeliveryTargetTask,
		TargetID:    pausedTask.ID,
		Source:      "followup",
		PayloadJSON: encodeTaskDeliveryPayload(taskDeliveryPayload{Text: "stay-paused"}),
	})
	_, _ = st.ClaimPendingDeliveries(state.DeliveryTargetTask, pausedTask.ID, 2, 1)

	// 3. Non-terminal waiting task with stale in_flight delivery -> resets to pending AND startup sweep wakes it to drain follow-up!
	waitingTask, err := st.CreateBotTask(state.BotTask{BotID: "ops", Prompt: "waiting", Status: state.TaskStatusWaiting})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.EnqueueAgentDelivery(state.AgentDelivery{
		TargetKind:  state.DeliveryTargetTask,
		TargetID:    waitingTask.ID,
		Source:      "followup",
		PayloadJSON: encodeTaskDeliveryPayload(taskDeliveryPayload{Text: "recovered-followup-after-restart"}),
	})
	_, _ = st.ClaimPendingDeliveries(state.DeliveryTargetTask, waitingTask.ID, 3, 1)

	// 4. Bot mailbox with stale in_flight delivery -> resets to pending without waking main lane.
	_, _ = st.EnqueueAgentDelivery(state.AgentDelivery{TargetKind: state.DeliveryTargetBot, TargetID: "ops", Source: "bot_reply:tsk_1"})
	_, _ = st.ClaimPendingDeliveries(state.DeliveryTargetBot, "ops", 4, 1)

	var (
		mu          sync.Mutex
		seenTaskIDs []string
		seenPrompts []string
	)
	th := &taskTestHarness{
		kind: "startupfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			seenTaskIDs = append(seenTaskIDs, opts.ExtraEnv["PEBBLE_TASK_ID"])
			seenPrompts = append(seenPrompts, opts.Prompt)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_startup_1", Text: "drained:" + opts.Prompt}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	h := New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: th.Kind()}},
	}, st, nil, reg)
	defer h.Close()

	// Waiting task MUST be woken automatically on startup and consume its recovered delivery.
	waitCondition(t, 4*time.Second, "waiting task drained recovered delivery on startup", func() bool {
		tk, gErr := h.GetTask(waitingTask.ID)
		pend, _ := st.ListPendingDeliveries(state.DeliveryTargetTask, waitingTask.ID, 10)
		return gErr == nil && tk.Status == state.TaskStatusCompleted && len(pend) == 0
	})

	mu.Lock()
	gotIDs := append([]string(nil), seenTaskIDs...)
	gotPrompts := append([]string(nil), seenPrompts...)
	mu.Unlock()
	if len(gotIDs) != 1 || gotIDs[0] != waitingTask.ID || !strings.Contains(gotPrompts[0], "recovered-followup-after-restart") {
		t.Fatalf("expected only waitingTask woken with recovered follow-up, got ids=%v prompts=%v", gotIDs, gotPrompts)
	}
	if rem, _ := st.ListPendingDeliveries(state.DeliveryTargetTask, runningTask.ID, 10); len(rem) != 0 {
		t.Fatalf("expected interrupted task deliveries marked dead, got %+v", rem)
	}
	if pPend, _ := st.ListPendingDeliveries(state.DeliveryTargetTask, pausedTask.ID, 10); len(pPend) != 1 || pPend[0].DispatchSeq != 0 {
		t.Fatalf("expected paused_quota task in_flight delivery reset to pending without auto-waking, got %+v", pPend)
	}
	if bPend, _ := st.ListPendingDeliveries(state.DeliveryTargetBot, "ops", 10); len(bPend) != 1 || bPend[0].DispatchSeq != 0 {
		t.Fatalf("expected bot in_flight delivery reset to pending, got %+v", bPend)
	}
}

func TestHubStartupWakesActiveRippleWaitingMemberSkipsPausedRipple(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}

	activeRipple, err := st.CreateRipple(state.Ripple{BotID: "ops", Title: "Active", Goal: "Test", Status: state.RippleStatusActive})
	if err != nil {
		t.Fatal(err)
	}
	activePost, err := st.AppendRipplePost(state.RipplePost{
		RippleID:    activeRipple.ID,
		BotID:       "ops",
		AuthorKind:  state.RippleAuthorUser,
		AuthorAlias: "user",
		Mentions:    []string{"worker"},
		Kind:        state.RipplePostKindUpdate,
		Body:        "@worker please resume after restart",
	})
	if err != nil {
		t.Fatal(err)
	}
	activeMember, err := st.CreateBotTask(state.BotTask{
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Status:   state.TaskStatusWaiting,
		RippleID: activeRipple.ID,
		Alias:    "worker",
		Prompt:   "brief",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.EnqueueAgentDelivery(state.AgentDelivery{
		TargetKind: state.DeliveryTargetTask,
		TargetID:   activeMember.ID,
		Source:     "ripple:" + activeRipple.ID,
		BoardSeq:   activePost.Seq,
	})

	pausedRipple, err := st.CreateRipple(state.Ripple{BotID: "ops", Title: "Paused", Goal: "Test", Status: state.RippleStatusPaused})
	if err != nil {
		t.Fatal(err)
	}
	pausedPost, err := st.AppendRipplePost(state.RipplePost{
		RippleID:    pausedRipple.ID,
		BotID:       "ops",
		AuthorKind:  state.RippleAuthorUser,
		AuthorAlias: "user",
		Mentions:    []string{"sleeper"},
		Kind:        state.RipplePostKindUpdate,
		Body:        "@sleeper stay paused",
	})
	if err != nil {
		t.Fatal(err)
	}
	pausedMember, err := st.CreateBotTask(state.BotTask{
		BotID:    "ops",
		Kind:     state.TaskKindWorker,
		Status:   state.TaskStatusWaiting,
		RippleID: pausedRipple.ID,
		Alias:    "sleeper",
		Prompt:   "brief",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.EnqueueAgentDelivery(state.AgentDelivery{
		TargetKind: state.DeliveryTargetTask,
		TargetID:   pausedMember.ID,
		Source:     "ripple:" + pausedRipple.ID,
		BoardSeq:   pausedPost.Seq,
	})

	var (
		mu          sync.Mutex
		seenAliases []string
	)
	th := &taskTestHarness{
		kind: "ripplestartupfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			seenAliases = append(seenAliases, opts.ExtraEnv["PEBBLE_RIPPLE_ALIAS"])
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_r_1", Text: ""}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	h := New(&config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: th.Kind()}},
	}, st, nil, reg)
	defer h.Close()

	waitCondition(t, 4*time.Second, "active ripple member woken on startup", func() bool {
		tk, gErr := h.GetTask(activeMember.ID)
		pend, _ := st.ListPendingDeliveries(state.DeliveryTargetTask, activeMember.ID, 10)
		return gErr == nil && tk.Status == state.TaskStatusWaiting && tk.LastReadSeq == activePost.Seq && len(pend) == 0
	})
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	gotAliases := append([]string(nil), seenAliases...)
	mu.Unlock()
	if len(gotAliases) != 1 || gotAliases[0] != "worker" {
		t.Fatalf("expected only active ripple worker woken, got %v", gotAliases)
	}
	if pend, _ := st.ListPendingDeliveries(state.DeliveryTargetTask, pausedMember.ID, 10); len(pend) != 1 {
		t.Fatalf("expected paused ripple member pending delivery preserved, got %+v", pend)
	}
}

func TestTaskCrossHarnessRoundTripDeltaHandoffAndFatalResumeFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	type callRec struct {
		harness   string
		sessionID string
		prompt    string
	}
	var (
		mu              sync.Mutex
		calls           []callRec
		failAlphaResume atomic.Bool
		repoDir         string
	)

	alpha := &taskTestHarness{
		kind: "alpha",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			calls = append(calls, callRec{harness: "alpha", sessionID: opts.SessionID, prompt: opts.Prompt})
			mu.Unlock()
			if failAlphaResume.Load() && opts.SessionID == "rt_alpha_1" {
				return nil, errors.New("session not found: rt_alpha_1")
			}
			sid := opts.SessionID
			if sid == "" {
				if failAlphaResume.Load() {
					sid = "rt_alpha_fresh"
				} else {
					sid = "rt_alpha_1"
				}
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Text: "alpha-reply:" + firstLineSummary(opts.Prompt, 40)}, nil
		},
	}
	beta := &taskTestHarness{
		kind: "beta",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			calls = append(calls, callRec{harness: "beta", sessionID: opts.SessionID, prompt: opts.Prompt})
			mu.Unlock()
			// Modify a workspace file during beta's turn so alpha's delta handoff notes it.
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "changed_by_beta.txt"), []byte("beta edit\n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_beta_1", Text: "beta modified changed_by_beta.txt"}, nil
		},
	}

	h, store := newTaskTestHub(t, alpha, func(cfg *config.HubConfig) {
		repoDir = cfg.Bots[0].Workspace
	})
	h.registry.Register(beta)
	initRippleTestGitRepo(t, repoDir)

	// Turn 1 on alpha.
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Title:    "Cross-Harness Worker",
		Prompt:   "step 1 on alpha",
		Harness:  "alpha",
		Model:    "alpha-1",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	done1, err := h.WaitTask(ctx, tk.ID)
	if err != nil || done1.RuntimeSessionID != "rt_alpha_1" {
		t.Fatalf("Turn 1 failed: %+v err=%v", done1, err)
	}
	bindA, foundA, err := store.GetHarnessBinding(state.HarnessBindingOwnerTask, tk.ID, "alpha")
	if err != nil || !foundA || bindA.RuntimeSessionID != "rt_alpha_1" || bindA.LastSyncedSeq == 0 {
		t.Fatalf("expected alpha harness binding recorded, got %+v found=%v err=%v", bindA, foundA, err)
	}

	// Switch alpha -> beta via UpdateTask.
	betaName := "beta"
	betaModel := "beta-1"
	switchedB, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &betaName, Model: &betaModel})
	if err != nil || switchedB.Harness != "beta" || switchedB.RuntimeSessionID != "" {
		t.Fatalf("UpdateTask alpha->beta: %+v err=%v", switchedB, err)
	}

	// Turn 2 on beta (first switch: fresh session + summary from bot_task_events).
	if _, err := h.SendToTask(ctx, tk.ID, "step 2 on beta"); err != nil {
		t.Fatal(err)
	}
	done2, err := h.WaitTask(ctx, tk.ID)
	if err != nil || done2.RuntimeSessionID != "rt_beta_1" {
		t.Fatalf("Turn 2 failed: %+v err=%v", done2, err)
	}

	// Switch beta -> alpha: MUST restore alpha's original runtime_session_id!
	alphaName := "alpha"
	alphaModel := "alpha-1"
	switchedA, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &alphaName, Model: &alphaModel})
	if err != nil || switchedA.Harness != "alpha" || switchedA.RuntimeSessionID != "rt_alpha_1" {
		t.Fatalf("UpdateTask beta->alpha should restore rt_alpha_1: %+v err=%v", switchedA, err)
	}

	// Turn 3 back on alpha: resumes rt_alpha_1 with ONLY delta events from beta + modified file note!
	if _, err := h.SendToTask(ctx, tk.ID, "step 3 back on alpha"); err != nil {
		t.Fatal(err)
	}
	done3, err := h.WaitTask(ctx, tk.ID)
	if err != nil || done3.Status != state.TaskStatusCompleted || done3.RuntimeSessionID != "rt_alpha_1" {
		t.Fatalf("Turn 3 failed: %+v err=%v", done3, err)
	}

	mu.Lock()
	c1, c2, c3 := calls[0], calls[1], calls[2]
	mu.Unlock()
	if c1.harness != "alpha" || c1.sessionID != "" {
		t.Fatalf("unexpected Turn 1 call: %+v", c1)
	}
	if c2.harness != "beta" || c2.sessionID != "" || !strings.Contains(c2.prompt, "Continued on harness beta") || !strings.Contains(c2.prompt, "alpha-reply:") {
		t.Fatalf("expected Turn 2 fresh beta session with handoff summary, got %+v", c2)
	}
	if c3.harness != "alpha" || c3.sessionID != "rt_alpha_1" {
		t.Fatalf("expected Turn 3 to resume rt_alpha_1, got %+v", c3)
	}
	for _, want := range []string{"Delta turns since your last turn", "step 2 on beta", "beta modified changed_by_beta.txt", "changed_by_beta.txt", "step 3 back on alpha"} {
		if !strings.Contains(c3.prompt, want) {
			t.Fatalf("expected Turn 3 delta handoff prompt to contain %q, got:\n%s", want, c3.prompt)
		}
	}
	if strings.Contains(c3.prompt, "alpha-reply:") {
		t.Fatalf("Turn 3 delta handoff should NOT repeat already-synced Turn 1 output, got:\n%s", c3.prompt)
	}

	// Now test fatal session resume error fallback: switch alpha -> beta -> turn 4 -> switch beta -> alpha (stale rt_alpha_1 fails -> auto-retries fresh!).
	if _, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &betaName}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SendToTask(ctx, tk.ID, "step 4 on beta"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &alphaName}); err != nil {
		t.Fatal(err)
	}
	failAlphaResume.Store(true)
	if _, err := h.SendToTask(ctx, tk.ID, "step 5 fatal resume fallback"); err != nil {
		t.Fatal(err)
	}
	done5, err := h.WaitTask(ctx, tk.ID)
	if err != nil || done5.Status != state.TaskStatusCompleted || done5.RuntimeSessionID != "rt_alpha_fresh" {
		t.Fatalf("expected fatal resume fallback to succeed with rt_alpha_fresh, got %+v err=%v", done5, err)
	}
	bindAFresh, foundAFresh, _ := store.GetHarnessBinding(state.HarnessBindingOwnerTask, tk.ID, "alpha")
	if !foundAFresh || bindAFresh.RuntimeSessionID != "rt_alpha_fresh" {
		t.Fatalf("expected updated alpha binding rt_alpha_fresh, got %+v found=%v", bindAFresh, foundAFresh)
	}
	mu.Lock()
	lastCall := calls[len(calls)-1]
	prevCall := calls[len(calls)-2]
	mu.Unlock()
	if prevCall.sessionID != "rt_alpha_1" || lastCall.sessionID != "" || !strings.Contains(lastCall.prompt, "Continued on harness alpha") {
		t.Fatalf("expected attempt 0 with rt_alpha_1 followed by fresh fallback with summary, prev=%+v last=%+v", prevCall, lastCall)
	}
}

func TestMessageBotAsyncDurableReplyRecordWakeAndIdempotency(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var (
		mu           sync.Mutex
		alicePrompts []string
	)
	th := &taskTestHarness{
		kind: "msgasyncfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.Bot.ID == "alice" && opts.ExtraEnv["PEBBLE_TASK_ID"] == "" {
				mu.Lock()
				alicePrompts = append(alicePrompts, opts.Prompt)
				mu.Unlock()
				return &harness.TurnResult{BotID: "alice", SessionID: "alice_s1", Text: "alice ack"}, nil
			}
			if strings.Contains(opts.Prompt, "trigger-fail") {
				return nil, errors.New("bob failed")
			}
			return &harness.TurnResult{
				BotID:      opts.Bot.ID,
				SessionID:  "bob_task_s1",
				Text:       "bob-reply:" + firstLineSummary(opts.Prompt, 60),
				DurationMs: 42,
				Usage:      harness.Usage{CostUSD: 0.005},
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

	// 1. Record mode (default MessageBotAsync): writes durable ReplyToBotID + ReplyDelivery="record",
	// appends bot_in onto alice's timeline WITHOUT waking alice, and deduplicates retries.
	recTask, err := h.MessageBotAsync(ctx, "alice", "bob", "check metrics", 0)
	if err != nil {
		t.Fatalf("MessageBotAsync: %v", err)
	}
	if recTask.ReplyToBotID != "alice" || recTask.ReplyDelivery != state.TaskReplyDeliveryRecord {
		t.Fatalf("expected persisted ReplyToBotID=alice ReplyDelivery=record, got %+v", recTask)
	}
	doneRec, err := h.WaitTask(ctx, recTask.ID)
	if err != nil || doneRec.Status != state.TaskStatusCompleted {
		t.Fatalf("WaitTask record: %+v err=%v", doneRec, err)
	}

	// Retry deliverTaskBotReply manually: must be idempotently deduplicated.
	h.deliverTaskBotReply(*doneRec, 1)

	msgs, err := h.Messages("alice", 20)
	if err != nil {
		t.Fatal(err)
	}
	botOutCount := 0
	botInCount := 0
	for _, m := range msgs {
		if m.Role == "bot_out" && m.To == "bot:bob" && m.Text == "check metrics" {
			botOutCount++
		}
		if m.Role == "bot_in" && m.From == "bot:bob" && m.To == "bot:alice" && strings.Contains(m.Text, "bob-reply:") {
			botInCount++
		}
	}
	if botOutCount != 1 || botInCount != 1 {
		t.Fatalf("expected 1 bot_out and 1 deduplicated bot_in on alice timeline, got out=%d in=%d msgs=%+v", botOutCount, botInCount, msgs)
	}
	time.Sleep(40 * time.Millisecond)
	mu.Lock()
	if len(alicePrompts) != 0 {
		mu.Unlock()
		t.Fatalf("record mode must not wake alice, got prompts=%+v", alicePrompts)
	}
	mu.Unlock()

	// 2. Wake mode via MessageBotAsyncWithDelivery: records single bot_in AND wakes alice's lane!
	wakeTask, err := h.MessageBotAsyncWithDelivery(ctx, "alice", "bob", "need wakeup", 0, state.TaskReplyDeliveryWake)
	if err != nil {
		t.Fatalf("MessageBotAsyncWithDelivery wake: %v", err)
	}
	if wakeTask.ReplyDelivery != state.TaskReplyDeliveryWake {
		t.Fatalf("expected ReplyDelivery=wake, got %+v", wakeTask)
	}
	if _, err := h.WaitTask(ctx, wakeTask.ID); err != nil {
		t.Fatal(err)
	}
	waitCondition(t, 4*time.Second, "alice woken by async reply", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(alicePrompts) == 1 && strings.Contains(alicePrompts[0], "bob-reply:") && strings.Contains(alicePrompts[0], "need wakeup")
	})

	msgsAfterWake, _ := h.Messages("alice", 20)
	wakeBotInCount := 0
	for _, m := range msgsAfterWake {
		if m.Role == "bot_in" && m.From == "bot:bob" && strings.Contains(m.Text, "need wakeup") {
			wakeBotInCount++
		}
	}
	if wakeBotInCount != 1 {
		t.Fatalf("expected exactly 1 bot_in message for wake reply (no double record), got %d msgs=%+v", wakeBotInCount, msgsAfterWake)
	}

	// 3. Hop limit respected in wake mode: records bot_in without waking alice.
	deepTask, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:         "bob",
		Prompt:        "deep hop msg",
		Delivery:      state.TaskDeliverySilent,
		ReplyToBotID:  "alice",
		ReplyDelivery: state.TaskReplyDeliveryWake,
		Hop:           MaxBotHopDepth,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(ctx, deepTask.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	if len(alicePrompts) != 1 {
		mu.Unlock()
		t.Fatalf("expected wake suppressed at MaxBotHopDepth, got %d prompts", len(alicePrompts))
	}
	mu.Unlock()
	msgsAfterDeep, _ := h.Messages("alice", 30)
	foundDeepBotIn := false
	for _, m := range msgsAfterDeep {
		if m.Role == "bot_in" && strings.Contains(m.Text, "deep hop msg") {
			foundDeepBotIn = true
		}
	}
	if !foundDeepBotIn {
		t.Fatalf("expected bot_in persisted even when wake suppressed by hop limit, msgs=%+v", msgsAfterDeep)
	}

	// 4. Failed async task still persists "Error: ..." as bot_in without any OnFinished closure.
	failTask, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:         "bob",
		Prompt:        "trigger-fail",
		Delivery:      state.TaskDeliverySilent,
		ReplyToBotID:  "alice",
		ReplyDelivery: state.TaskReplyDeliveryRecord,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(ctx, failTask.ID); err != nil {
		t.Fatal(err)
	}
	msgsAfterFail, _ := h.Messages("alice", 40)
	foundFailBotIn := false
	for _, m := range msgsAfterFail {
		if m.Role == "bot_in" && m.From == "bot:bob" && strings.Contains(m.Text, "Error: bob failed") {
			foundFailBotIn = true
		}
	}
	if !foundFailBotIn {
		t.Fatalf("expected failed async reply persisted as bot_in, msgs=%+v", msgsAfterFail)
	}
}

func TestTaskCrossHarnessZeroTurnBouncePreservesDeltaCursor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	type callRec struct {
		harness   string
		sessionID string
		prompt    string
	}
	var (
		mu    sync.Mutex
		calls []callRec
	)
	makeHarness := func(kind, sid, reply string) *taskTestHarness {
		return &taskTestHarness{
			kind: kind,
			fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				mu.Lock()
				calls = append(calls, callRec{harness: kind, sessionID: opts.SessionID, prompt: opts.Prompt})
				mu.Unlock()
				outSID := opts.SessionID
				if outSID == "" {
					outSID = sid
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: outSID, Text: reply}, nil
			},
		}
	}

	hA := makeHarness("zb_a", "rt_zb_a", "alpha-turn-1")
	hB := makeHarness("zb_b", "rt_zb_b", "beta-delta-work")
	hC := makeHarness("zb_c", "rt_zb_c", "gamma-delta-work")
	h, _ := newTaskTestHub(t, hA, nil)
	h.registry.Register(hB)
	h.registry.Register(hC)

	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "turn 1 on A",
		Harness:  "zb_a",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}

	// Switch A -> B and run Turn 2 on B.
	nameA, nameB, nameC := "zb_a", "zb_b", "zb_c"
	if _, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &nameB}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SendToTask(ctx, tk.ID, "turn 2 on B"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}

	// Zero-turn bounce: switch B -> A, then immediately A -> C without running A!
	if _, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &nameA}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &nameC}); err != nil {
		t.Fatal(err)
	}

	// Run Turn 3 on C.
	if _, err := h.SendToTask(ctx, tk.ID, "turn 3 on C"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}

	// Switch C -> A and run Turn 4 on A: must resume rt_zb_a and see BOTH B's and C's delta events!
	if _, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &nameA}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SendToTask(ctx, tk.ID, "turn 4 back on A"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.WaitTask(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 4 {
		t.Fatalf("expected 4 harness turns, got %d", len(calls))
	}
	c4 := calls[3]
	if c4.harness != "zb_a" || c4.sessionID != "rt_zb_a" {
		t.Fatalf("expected Turn 4 to resume rt_zb_a, got %+v", c4)
	}
	for _, want := range []string{"beta-delta-work", "gamma-delta-work", "turn 2 on B", "turn 3 on C"} {
		if !strings.Contains(c4.prompt, want) {
			t.Fatalf("zero-turn bounce dropped delta event %q; prompt:\n%s", want, c4.prompt)
		}
	}
}

func TestFencedFinalizeTaskCancelledPreservesNewerDeliveries(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{kind: "fencecanceldeliv"}
	h, store := newTaskTestHub(t, th, nil)

	tk, err := store.CreateBotTask(state.BotTask{
		BotID:  "ops",
		Prompt: "test",
		Status: state.TaskStatusRunning,
	})
	if err != nil {
		t.Fatal(err)
	}
	if seq, err := store.BumpBotTaskDispatchSeq(tk.ID); err != nil || seq != 1 {
		t.Fatalf("bump 1: %d %v", seq, err)
	}
	if seq, err := store.BumpBotTaskDispatchSeq(tk.ID); err != nil || seq != 2 {
		t.Fatalf("bump 2: %d %v", seq, err)
	}
	d, err := store.EnqueueAgentDelivery(state.AgentDelivery{
		TargetKind:  state.DeliveryTargetTask,
		TargetID:    tk.ID,
		Source:      "followup",
		PayloadJSON: `{"text":"live delivery for seq 2"}`,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Stale dispatchSeq=1 cancel MUST be fenced out and MUST NOT dead-letter seq 2's delivery!
	stale := tk
	stale.DispatchSeq = 1
	h.finalizeTaskCancelled(&stale, nil, TaskSpawnRequest{}, 1)

	pend, err := store.ListPendingDeliveries(state.DeliveryTargetTask, tk.ID, 10)
	if err != nil || len(pend) != 1 || pend[0].ID != d.ID {
		t.Fatalf("fenced finalizeTaskCancelled dead-lettered live delivery: pend=%+v err=%v", pend, err)
	}
}

func TestMidTurnHarnessSwitchToFreshHarnessDoesNotLeakOldSessionID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	turn1Entered := make(chan struct{})
	releaseTurn1 := make(chan struct{})

	hA := &taskTestHarness{
		kind: "mid_a",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			close(turn1Entered)
			<-releaseTurn1
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_mid_a_1", Text: "mid-a-done"}, nil
		},
	}
	hB := &taskTestHarness{
		kind: "mid_b",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_mid_b_1", Text: "mid-b-done"}, nil
		},
	}
	h, store := newTaskTestHub(t, hA, nil)
	h.registry.Register(hB)

	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{
		BotID:    "ops",
		Prompt:   "slow turn on A",
		Harness:  "mid_a",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatal(err)
	}
	<-turn1Entered

	// Switch to fresh harness mid_b (whose RuntimeSessionID is "") while mid_a is still running.
	nameB := "mid_b"
	if _, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &nameB}); err != nil {
		t.Fatalf("UpdateTask mid-turn: %v", err)
	}

	close(releaseTurn1)
	done, err := h.WaitTask(ctx, tk.ID)
	if err != nil || done.Status != state.TaskStatusCompleted {
		t.Fatalf("WaitTask: %+v err=%v", done, err)
	}
	if done.Harness != "mid_b" || done.RuntimeSessionID != "" {
		t.Fatalf("expected Harness=mid_b and empty RuntimeSessionID (no stale leak), got %+v", done)
	}
	bindA, okA, _ := store.GetHarnessBinding(state.HarnessBindingOwnerTask, tk.ID, "mid_a")
	if !okA || bindA.RuntimeSessionID != "rt_mid_a_1" {
		t.Fatalf("expected outgoing mid_a binding preserved with rt_mid_a_1, got %+v ok=%v", bindA, okA)
	}
}
