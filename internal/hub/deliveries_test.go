package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"cmp"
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
	turn1Entered, releaseTurn1 := make(chan struct{}), make(chan struct{})
	type observedTurn struct {
		prompt, sessionID string
		attachments       []harness.Attachment
	}
	var mu sync.Mutex
	var turns []observedTurn
	th := &taskTestHarness{
		kind: "coalescefake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			turnIdx := len(turns) + 1
			turns = append(turns, observedTurn{prompt: opts.Prompt, sessionID: opts.SessionID, attachments: append([]harness.Attachment(nil), opts.Attachments...)})
			mu.Unlock()
			if turnIdx == 1 {
				close(turn1Entered)
				<-releaseTurn1
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_coal_1", Text: fmt.Sprintf("done-%d", turnIdx)}, nil
		},
	}
	h, store := newTaskTestHub(t, th, nil)
	ctx := context.Background()
	h.inboundAttsMu.Lock()
	h.inboundAtts["att-1"], h.inboundAtts["att-3"] = inboundAttEntry{media: state.MessageMedia{ID: "att-1", Kind: "file", Name: "a.txt"}, att: harness.Attachment{ID: "att-1", Kind: "file", Name: "a.txt", Path: "/tmp/a.txt"}}, inboundAttEntry{media: state.MessageMedia{ID: "att-3", Kind: "file", Name: "c.txt"}, att: harness.Attachment{ID: "att-3", Kind: "file", Name: "c.txt", Path: "/tmp/c.txt"}}
	h.inboundAttsMu.Unlock()
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "initial turn", Delivery: state.TaskDeliverySilent})
	tbFailIf(t, err != nil, "SpawnTask: %v", err)
	<-turn1Entered
	tbMustf(t, tbDrop1(h.SendToTaskWithOptions(ctx, tk.ID, "follow-up alpha", TaskSendOptions{MediaIDs: []string{"att-1"}})), "SendToTask 1: %v")
	tbMustf(t, tbDrop1(h.SendToTask(ctx, tk.ID, "follow-up beta")), "SendToTask 2: %v")
	tbMustf(t, tbDrop1(h.SendToTaskWithOptions(ctx, tk.ID, "follow-up gamma", TaskSendOptions{MediaIDs: []string{"att-3"}})), "SendToTask 3: %v")
	pending, err := store.ListPendingDeliveries(state.DeliveryTargetTask, tk.ID, 20)
	tbFailIf(t, err != nil || len(pending) != 3, "expected 3 durable pending deliveries in SQLite, got %+v err=%v", pending, err)
	close(releaseTurn1)
	done, err := h.WaitTask(ctx, tk.ID)
	tbFailIf(t, err != nil || done.Status != state.TaskStatusCompleted, "WaitTask: done=%+v err=%v", done, err)
	mu.Lock()
	gotTurns := append([]observedTurn(nil), turns...)
	mu.Unlock()
	tbFailIf(t, len(gotTurns) != 2, "expected exactly 2 harness turns (1 initial + 1 coalesced), got %d: %+v", len(gotTurns), gotTurns)
	t2 := gotTurns[1]
	tbFailIf(t, t2.sessionID != "rt_coal_1", "expected Turn 2 to reuse rt_coal_1, got %q", t2.sessionID)
	for _, want := range []string{"follow-up alpha", "follow-up beta", "follow-up gamma"} {
		tbLazyF(t, !strings.Contains(t2.prompt, want), "expected coalesced Turn 2 prompt to contain %q, got:\n%s", func() []any { return []any{want, t2.prompt} })
	}
	tbLazyF(t, len(t2.attachments) != 2 || t2.attachments[0].Name != "a.txt" || t2.attachments[1].Name != "c.txt", "expected combined attachments [a.txt, c.txt], got %+v", func() []any { return []any{t2.attachments} })
	left, err := store.ListPendingDeliveries(state.DeliveryTargetTask, tk.ID, 20)
	tbFailIf(t, err != nil || len(left) != 0, "expected 0 pending deliveries after completion, got %+v err=%v", left, err)
}
func TestTaskFollowUpsPreservedAcrossFailureQuotaPauseAndCancelDeadLetter(t *testing.T) {
	t.Parallel()
	ctx, turn1Entered := context.Background(), make(chan struct{})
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
	tbMust(t, err)
	members, err := h.AddRippleMembers(ctx, r.ID, RippleAddMembersRequest{Alias: "worker", Brief: "Initial task"})
	tbMust(t, err)
	<-turn1Entered
	tbMust(t, tbDrop1(h.SendToTask(ctx, members[0].ID, "queued-during-quota-1")))
	tbMust(t, tbDrop1(h.SendToTask(ctx, members[0].ID, "queued-during-quota-2")))
	close(releaseTurn1)
	waitCondition(t, 4*time.Second, "worker paused_quota", func() bool {
		tk, gerr := h.GetTask(members[0].ID)
		return gerr == nil && tk.Status == state.TaskStatusPausedQuota
	})
	pend, err := store.ListPendingDeliveries(state.DeliveryTargetTask, members[0].ID, 20)
	tbFailIf(t, err != nil || len(pend) != 2, "expected 2 preserved pending deliveries on paused_quota, got %+v err=%v", pend, err)
	tbMustf(t, tbDrop1(h.SwitchRippleMemberModel(ctx, r.ID, "worker", RippleModelSwitchRequest{Harness: "qbackup", Model: "backup-pro", Reason: "failover"})), "SwitchRippleMemberModel: %v")
	waitCondition(t, 4*time.Second, "backup consumed preserved follow-ups", func() bool {
		tk, gerr := h.GetTask(members[0].ID)
		pendNow, _ := store.ListPendingDeliveries(state.DeliveryTargetTask, members[0].ID, 10)
		return gerr == nil && tk.Status == state.TaskStatusCompleted && len(pendNow) == 0
	})
	backupMu.Lock()
	gotBackup := append([]string(nil), backupPrompts...)
	backupMu.Unlock()
	tbFailIf(t, len(gotBackup) != 1, "expected exactly 1 coalesced backup turn, got %d: %+v", len(gotBackup), gotBackup)
	for _, want := range []string{"Continued on harness qbackup", "queued-during-quota-1", "queued-during-quota-2"} {
		tbLazyF(t, !strings.Contains(gotBackup[0], want), "expected backup prompt to contain %q, got:\n%s", func() []any { return []any{want, gotBackup[0]} })
	}
	var flakyCalls atomic.Int32
	flaky := &taskTestHarness{
		kind: "flakyrelease",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if n := flakyCalls.Add(1); n == 2 {
				return nil, errors.New("transient backend error")
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "flaky_s1", Text: "ok:" + opts.Prompt}, nil
		},
	}
	h2, store2 := newTaskTestHub(t, flaky, nil)
	ftk, err := h2.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "turn-1", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	tbMust(t, tbDrop1(h2.WaitTask(ctx, ftk.ID)))
	tbMust(t, tbDrop1(h2.SendToTask(ctx, ftk.ID, "important-followup")))
	waitCondition(t, 4*time.Second, "flaky turn 2 failed", func() bool {
		cur, _ := h2.GetTask(ftk.ID)
		return cur != nil && cur.Status == state.TaskStatusFailed
	})
	releasedPend, err := store2.ListPendingDeliveries(state.DeliveryTargetTask, ftk.ID, 10)
	tbFailIf(t, err != nil || len(releasedPend) != 1, "expected released delivery back in pending, got %+v err=%v", releasedPend, err)
	tbMustf(t, tbDrop1(h2.wakeTaskForDeliveries(ctx, ftk.ID)), "wakeTaskForDeliveries: %v")
	doneRetry, err := h2.WaitTask(ctx, ftk.ID)
	tbFailIf(t, err != nil || doneRetry.Status != state.TaskStatusCompleted || doneRetry.Output != "ok:important-followup", "expected released delivery to complete on retry, got %+v err=%v", doneRetry, err)
	if left, _ := store2.ListPendingDeliveries(state.DeliveryTargetTask, ftk.ID, 10); len(left) != 0 {
		t.Fatalf("expected 0 pending after retry ack, got %+v", left)
	}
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
	ctk := tbVal(h3.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "hang", Delivery: state.TaskDeliverySilent}))(t)
	<-cancelStarted
	tbMust(t, tbDrop1(h3.SendToTask(ctx, ctk.ID, "doomed-followup")))
	tbMust(t, tbDrop1(h3.CancelTask(ctk.ID)))
	if rem, _ := store3.ListPendingDeliveries(state.DeliveryTargetTask, ctk.ID, 10); len(rem) != 0 {
		t.Fatalf("expected 0 pending deliveries after CancelTask, got %+v", rem)
	}
}
func TestHubStartupRecoversInFlightDeliveriesWithoutAutoRerun(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	runningTask := tbVal(st.CreateBotTask(state.BotTask{BotID: "ops", Prompt: "interrupted", Status: state.TaskStatusRunning}))(t)
	_, _ = st.EnqueueAgentDelivery(state.AgentDelivery{TargetKind: state.DeliveryTargetTask, TargetID: runningTask.ID, Source: "followup"})
	_, _ = st.ClaimPendingDeliveries(state.DeliveryTargetTask, runningTask.ID, 1, 1)
	pausedTask := tbVal(st.CreateBotTask(state.BotTask{BotID: "ops", Prompt: "paused", Status: state.TaskStatusPausedQuota}))(t)
	_, _ = st.EnqueueAgentDelivery(state.AgentDelivery{TargetKind: state.DeliveryTargetTask, TargetID: pausedTask.ID, Source: "followup", PayloadJSON: encodeTaskDeliveryPayload(taskDeliveryPayload{Text: "stay-paused"})})
	_, _ = st.ClaimPendingDeliveries(state.DeliveryTargetTask, pausedTask.ID, 2, 1)
	waitingTask := tbVal(st.CreateBotTask(state.BotTask{BotID: "ops", Prompt: "waiting", Status: state.TaskStatusWaiting}))(t)
	_, _ = st.EnqueueAgentDelivery(state.AgentDelivery{TargetKind: state.DeliveryTargetTask, TargetID: waitingTask.ID, Source: "followup", PayloadJSON: encodeTaskDeliveryPayload(taskDeliveryPayload{Text: "recovered-followup-after-restart"})})
	_, _ = st.ClaimPendingDeliveries(state.DeliveryTargetTask, waitingTask.ID, 3, 1)
	_, _ = st.EnqueueAgentDelivery(state.AgentDelivery{TargetKind: state.DeliveryTargetBot, TargetID: "ops", Source: "bot_reply:tsk_1"})
	_, _ = st.ClaimPendingDeliveries(state.DeliveryTargetBot, "ops", 4, 1)
	var mu sync.Mutex
	var seenTaskIDs, seenPrompts []string
	th := &taskTestHarness{
		kind: "startupfake",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			seenTaskIDs, seenPrompts = append(seenTaskIDs, opts.ExtraEnv["PEBBLE_TASK_ID"]), append(seenPrompts, opts.Prompt)
			mu.Unlock()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_startup_1", Text: "drained:" + opts.Prompt}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	h := New(&config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: th.Kind()}}}, st, nil, reg)
	defer h.Close()
	waitCondition(t, 4*time.Second, "waiting task drained recovered delivery on startup", func() bool {
		tk, gErr := h.GetTask(waitingTask.ID)
		pend, _ := st.ListPendingDeliveries(state.DeliveryTargetTask, waitingTask.ID, 10)
		return gErr == nil && tk.Status == state.TaskStatusCompleted && len(pend) == 0
	})
	mu.Lock()
	gotIDs, gotPrompts := append([]string(nil), seenTaskIDs...), append([]string(nil), seenPrompts...)
	mu.Unlock()
	tbFailIf(t, len(gotIDs) != 1 || gotIDs[0] != waitingTask.ID || !strings.Contains(gotPrompts[0], "recovered-followup-after-restart"), "expected only waitingTask woken with recovered follow-up, got ids=%v prompts=%v", gotIDs, gotPrompts)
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
	st := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	activeRipple := tbVal(st.CreateRipple(state.Ripple{BotID: "ops", Title: "Active", Goal: "Test", Status: state.RippleStatusActive}))(t)
	activePost, activeMember := tbVal(st.AppendRipplePost(state.RipplePost{RippleID: activeRipple.ID, BotID: "ops", AuthorKind: state.RippleAuthorUser, AuthorAlias: "user", Mentions: []string{"worker"}, Kind: state.RipplePostKindUpdate, Body: "@worker please resume after restart"}))(t), tbVal(st.CreateBotTask(state.BotTask{BotID: "ops", Kind: state.TaskKindWorker, Status: state.TaskStatusWaiting, RippleID: activeRipple.ID, Alias: "worker", Prompt: "brief"}))(t)
	_, _ = st.EnqueueAgentDelivery(state.AgentDelivery{TargetKind: state.DeliveryTargetTask, TargetID: activeMember.ID, Source: "ripple:" + activeRipple.ID, BoardSeq: activePost.Seq})
	pausedRipple := tbVal(st.CreateRipple(state.Ripple{BotID: "ops", Title: "Paused", Goal: "Test", Status: state.RippleStatusPaused}))(t)
	pausedPost, pausedMember := tbVal(st.AppendRipplePost(state.RipplePost{RippleID: pausedRipple.ID, BotID: "ops", AuthorKind: state.RippleAuthorUser, AuthorAlias: "user", Mentions: []string{"sleeper"}, Kind: state.RipplePostKindUpdate, Body: "@sleeper stay paused"}))(t), tbVal(st.CreateBotTask(state.BotTask{BotID: "ops", Kind: state.TaskKindWorker, Status: state.TaskStatusWaiting, RippleID: pausedRipple.ID, Alias: "sleeper", Prompt: "brief"}))(t)
	_, _ = st.EnqueueAgentDelivery(state.AgentDelivery{TargetKind: state.DeliveryTargetTask, TargetID: pausedMember.ID, Source: "ripple:" + pausedRipple.ID, BoardSeq: pausedPost.Seq})
	var mu sync.Mutex
	var seenAliases []string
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
	h := New(&config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: th.Kind()}}}, st, nil, reg)
	defer h.Close()
	waitCondition(t, 4*time.Second, "active ripple member woken on startup", func() bool {
		tk, gErr := h.GetTask(activeMember.ID)
		pend, _ := st.ListPendingDeliveries(state.DeliveryTargetTask, activeMember.ID, 10)
		return gErr == nil && tk.Status == state.TaskStatusCompleted && tk.LastReadSeq == activePost.Seq && len(pend) == 0
	})
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	gotAliases := append([]string(nil), seenAliases...)
	mu.Unlock()
	tbFailIf(t, len(gotAliases) != 1 || gotAliases[0] != "worker", "expected only active ripple worker woken, got %v", gotAliases)
	if pend, _ := st.ListPendingDeliveries(state.DeliveryTargetTask, pausedMember.ID, 10); len(pend) != 1 {
		t.Fatalf("expected paused ripple member pending delivery preserved, got %+v", pend)
	}
}
func TestTaskCrossHarnessRoundTripDeltaHandoffAndFatalResumeFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	type callRec struct {
		harness, sessionID, prompt string
	}
	var mu sync.Mutex
	var calls []callRec
	var failAlphaResume atomic.Bool
	var repoDir string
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
			tbIf(sid == "", func() { sid = zzPick(failAlphaResume.Load(), "rt_alpha_fresh", "rt_alpha_1") })
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: sid, Text: "alpha-reply:" + firstLineSummary(opts.Prompt, 40)}, nil
		},
	}
	beta := &taskTestHarness{
		kind: "beta",
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			calls = append(calls, callRec{harness: "beta", sessionID: opts.SessionID, prompt: opts.Prompt})
			mu.Unlock()
			if err := os.WriteFile(filepath.Join(opts.Bot.Workspace, "changed_by_beta.txt"), []byte("beta edit\n"), 0o644); err != nil {
				return nil, err
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt_beta_1", Text: "beta modified changed_by_beta.txt"}, nil
		},
	}
	h, store := newTaskTestHub(t, alpha, func(cfg *config.HubConfig) { repoDir = cfg.Bots[0].Workspace })
	h.registry.Register(beta)
	initRippleTestGitRepo(t, repoDir)
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Title: "Cross-Harness Worker", Prompt: "step 1 on alpha", Harness: "alpha", Model: "alpha-1", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	done1, err := h.WaitTask(ctx, tk.ID)
	tbFailIf(t, err != nil || done1.RuntimeSessionID != "rt_alpha_1", "Turn 1 failed: %+v err=%v", done1, err)
	bindA, foundA, err := store.GetHarnessBinding(state.HarnessBindingOwnerTask, tk.ID, "alpha")
	tbFailIf(t, err != nil || !foundA || bindA.RuntimeSessionID != "rt_alpha_1" || bindA.LastSyncedSeq == 0, "expected alpha harness binding recorded, got %+v found=%v err=%v", bindA, foundA, err)
	betaName, betaModel := "beta", "beta-1"
	switchedB, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &betaName, Model: &betaModel})
	tbFailIf(t, err != nil || switchedB.Harness != "beta" || switchedB.RuntimeSessionID != "", "UpdateTask alpha->beta: %+v err=%v", switchedB, err)
	tbMust(t, tbDrop1(h.SendToTask(ctx, tk.ID, "step 2 on beta")))
	done2, err := h.WaitTask(ctx, tk.ID)
	tbFailIf(t, err != nil || done2.RuntimeSessionID != "rt_beta_1", "Turn 2 failed: %+v err=%v", done2, err)
	alphaName, alphaModel := "alpha", "alpha-1"
	switchedA, err := h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &alphaName, Model: &alphaModel})
	tbFailIf(t, err != nil || switchedA.Harness != "alpha" || switchedA.RuntimeSessionID != "rt_alpha_1", "UpdateTask beta->alpha should restore rt_alpha_1: %+v err=%v", switchedA, err)
	tbMust(t, tbDrop1(h.SendToTask(ctx, tk.ID, "step 3 back on alpha")))
	done3, err := h.WaitTask(ctx, tk.ID)
	tbFailIf(t, err != nil || done3.Status != state.TaskStatusCompleted || done3.RuntimeSessionID != "rt_alpha_1", "Turn 3 failed: %+v err=%v", done3, err)
	mu.Lock()
	c1, c2, c3 := calls[0], calls[1], calls[2]
	mu.Unlock()
	tbFailIf(t, c1.harness != "alpha" || c1.sessionID != "", "unexpected Turn 1 call: %+v", c1)
	tbFailIf(t, c2.harness != "beta" || c2.sessionID != "" || !strings.Contains(c2.prompt, "Continued on harness beta") || !strings.Contains(c2.prompt, "alpha-reply:"), "expected Turn 2 fresh beta session with handoff summary, got %+v", c2)
	tbFailIf(t, c3.harness != "alpha" || c3.sessionID != "rt_alpha_1", "expected Turn 3 to resume rt_alpha_1, got %+v", c3)
	for _, want := range []string{"Delta turns since your last turn", "step 2 on beta", "beta modified changed_by_beta.txt", "changed_by_beta.txt", "step 3 back on alpha"} {
		tbLazyF(t, !strings.Contains(c3.prompt, want), "expected Turn 3 delta handoff prompt to contain %q, got:\n%s", func() []any { return []any{want, c3.prompt} })
	}
	tbLazyF(t, strings.Contains(c3.prompt, "alpha-reply:"), "Turn 3 delta handoff should NOT repeat already-synced Turn 1 output, got:\n%s", func() []any { return []any{c3.prompt} })
	tbMust(t, tbDrop1(h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &betaName})))
	tbMust(t, tbDrop1(h.SendToTask(ctx, tk.ID, "step 4 on beta")))
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk.ID)))
	tbMust(t, tbDrop1(h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &alphaName})))
	failAlphaResume.Store(true)
	tbMust(t, tbDrop1(h.SendToTask(ctx, tk.ID, "step 5 fatal resume fallback")))
	if done5, err := h.WaitTask(ctx, tk.ID); err != nil || done5.Status != state.TaskStatusCompleted || done5.RuntimeSessionID != "rt_alpha_fresh" {
		t.Fatalf("expected fatal resume fallback to succeed with rt_alpha_fresh, got %+v err=%v", done5, err)
	}
	bindAFresh, foundAFresh, _ := store.GetHarnessBinding(state.HarnessBindingOwnerTask, tk.ID, "alpha")
	tbFailIf(t, !foundAFresh || bindAFresh.RuntimeSessionID != "rt_alpha_fresh", "expected updated alpha binding rt_alpha_fresh, got %+v found=%v", bindAFresh, foundAFresh)
	mu.Lock()
	lastCall, prevCall := calls[len(calls)-1], calls[len(calls)-2]
	mu.Unlock()
	tbFailIf(t, prevCall.sessionID != "rt_alpha_1" || lastCall.sessionID != "" || !strings.Contains(lastCall.prompt, "Continued on harness alpha"), "expected attempt 0 with rt_alpha_1 followed by fresh fallback with summary, prev=%+v last=%+v", prevCall, lastCall)
}
func TestMessageBotAsyncDurableReplyRecordWakeAndIdempotency(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var mu sync.Mutex
	var alicePrompts []string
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
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "bob_task_s1", Text: "bob-reply:" + firstLineSummary(opts.Prompt, 60), DurationMs: 42, Usage: harness.Usage{CostUSD: 0.005}}, nil
		},
	}
	h, _ := newTaskTestHub(t, th, func(cfg *config.HubConfig) {
		tmp := cfg.ProjectRoot
		cfg.Bots = []config.BotConfig{{ID: "alice", Name: "Alice", Workspace: filepath.Join(tmp, "workspaces", "alice"), Harness: th.Kind()}, {ID: "bob", Name: "Bob", Workspace: filepath.Join(tmp, "workspaces", "bob"), Harness: th.Kind()}}
	})
	recTask, err := h.MessageBotAsyncWithDelivery(ctx, "alice", "bob", "check metrics", 0, state.TaskReplyDeliveryRecord)
	tbFailIf(t, err != nil, "MessageBotAsyncWithDelivery record: %v", err)
	tbFailIf(t, recTask.ReplyToBotID != "alice" || recTask.ReplyDelivery != state.TaskReplyDeliveryRecord, "expected persisted ReplyToBotID=alice ReplyDelivery=record, got %+v", recTask)
	doneRec, err := h.WaitTask(ctx, recTask.ID)
	tbFailIf(t, err != nil || doneRec.Status != state.TaskStatusCompleted, "WaitTask record: %+v err=%v", doneRec, err)
	h.deliverTaskBotReply(*doneRec, 1)
	msgs, err := h.Messages("alice", 20)
	tbMust(t, err)
	botOutCount, botInCount := 0, 0
	for _, m := range msgs {
		tbIf(m.Role == "bot_out" && m.To == "bot:bob" && m.Text == "check metrics", func() { botOutCount++ })
		tbIf(m.Role == "bot_in" && m.From == "bot:bob" && m.To == "bot:alice" && strings.Contains(m.Text, "bob-reply:"), func() { botInCount++ })
	}
	tbFailIf(t, botOutCount != 1 || botInCount != 1, "expected 1 bot_out and 1 deduplicated bot_in on alice timeline, got out=%d in=%d msgs=%+v", botOutCount, botInCount, msgs)
	bobMsgs, err := h.Messages("bob", 20)
	tbMust(t, err)
	bobInCount, bobOutCount := 0, 0
	for _, m := range bobMsgs {
		tbIf(m.Role == "bot_in" && m.From == "bot:alice" && m.To == "bot:bob" && m.Text == "check metrics", func() { bobInCount++ })
		tbIf(m.Role == "bot_out" && m.From == "bot:bob" && m.To == "bot:alice" && strings.Contains(m.Text, "bob-reply:"), func() { bobOutCount++ })
	}
	tbFailIf(t, bobInCount != 1 || bobOutCount != 1, "expected 1 bot_in and 1 deduplicated bot_out on bob timeline, got in=%d out=%d msgs=%+v", bobInCount, bobOutCount, bobMsgs)
	bobCollab, err := h.CollabMessages("bob", "alice", 20)
	tbFailIf(t, err != nil || len(bobCollab) != 2 || bobCollab[0].Role != "bot_in" || bobCollab[1].Role != "bot_out", "expected bot_in + bot_out in bob collab history, got %+v err=%v", bobCollab, err)
	silentAliasTask := tbVal(h.MessageBotAsyncWithDelivery(ctx, "alice", "bob", "silent alias metrics", 0, state.TaskDeliverySilent))(t, "MessageBotAsyncWithDelivery silent alias: %v")
	tbFailIf(t, silentAliasTask.ReplyDelivery != state.TaskReplyDeliveryRecord, "expected silent alias normalized to record, got %+v", silentAliasTask)
	tbMust(t, tbDrop1(h.WaitTask(ctx, silentAliasTask.ID)))
	time.Sleep(40 * time.Millisecond)
	mu.Lock()
	if len(alicePrompts) != 0 {
		mu.Unlock()
		t.Fatalf("record/silent mode must not wake alice, got prompts=%+v", alicePrompts)
	}
	mu.Unlock()
	wakeTask := tbVal(h.MessageBotAsync(ctx, "alice", "bob", "need wakeup", 0))(t, "MessageBotAsync default wake: %v")
	tbFailIf(t, wakeTask.ReplyToBotID != "alice" || wakeTask.ReplyDelivery != state.TaskReplyDeliveryWake, "expected default ReplyDelivery=wake, got %+v", wakeTask)
	tbMust(t, tbDrop1(h.WaitTask(ctx, wakeTask.ID)))
	waitCondition(t, 4*time.Second, "alice woken by async reply", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(alicePrompts) == 1 && strings.Contains(alicePrompts[0], "bob-reply:") && strings.Contains(alicePrompts[0], "need wakeup")
	})
	msgsAfterWake, _ := h.Messages("alice", 20)
	wakeBotInCount := 0
	for _, m := range msgsAfterWake {
		tbIf(m.Role == "bot_in" && m.From == "bot:bob" && strings.Contains(m.Text, "need wakeup"), func() { wakeBotInCount++ })
	}
	tbFailIf(t, wakeBotInCount != 1, "expected exactly 1 bot_in message for wake reply (no double record), got %d msgs=%+v", wakeBotInCount, msgsAfterWake)
	deepTask := tbVal(h.SpawnTask(ctx, TaskSpawnRequest{BotID: "bob", Prompt: "deep hop msg", Delivery: state.TaskDeliverySilent, ReplyToBotID: "alice", ReplyDelivery: state.TaskReplyDeliveryWake, Hop: MaxBotHopDepth}))(t)
	tbMust(t, tbDrop1(h.WaitTask(ctx, deepTask.ID)))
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
		tbIf(m.Role == "bot_in" && strings.Contains(m.Text, "deep hop msg"), func() { foundDeepBotIn = true })
	}
	tbFailIf(t, !foundDeepBotIn, "expected bot_in persisted even when wake suppressed by hop limit, msgs=%+v", msgsAfterDeep)
	failTask := tbVal(h.SpawnTask(ctx, TaskSpawnRequest{BotID: "bob", Prompt: "trigger-fail", Delivery: state.TaskDeliverySilent, ReplyToBotID: "alice", ReplyDelivery: state.TaskReplyDeliveryRecord}))(t)
	tbMust(t, tbDrop1(h.WaitTask(ctx, failTask.ID)))
	msgsAfterFail, _ := h.Messages("alice", 40)
	foundFailBotIn := false
	for _, m := range msgsAfterFail {
		tbIf(m.Role == "bot_in" && m.From == "bot:bob" && strings.Contains(m.Text, "Error: bob failed"), func() { foundFailBotIn = true })
	}
	tbFailIf(t, !foundFailBotIn, "expected failed async reply persisted as bot_in, msgs=%+v", msgsAfterFail)
}
func TestTaskCrossHarnessZeroTurnBouncePreservesDeltaCursor(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	type callRec struct {
		harness, sessionID, prompt string
	}
	var mu sync.Mutex
	var calls []callRec
	makeHarness := func(kind, sid, reply string) *taskTestHarness {
		return &taskTestHarness{
			kind: kind,
			fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
				mu.Lock()
				calls = append(calls, callRec{harness: kind, sessionID: opts.SessionID, prompt: opts.Prompt})
				mu.Unlock()
				outSID := opts.SessionID
				outSID = cmp.Or(outSID, sid)
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: outSID, Text: reply}, nil
			},
		}
	}
	hA, hB, hC := makeHarness("zb_a", "rt_zb_a", "alpha-turn-1"), makeHarness("zb_b", "rt_zb_b", "beta-delta-work"), makeHarness("zb_c", "rt_zb_c", "gamma-delta-work")
	h, _ := newTaskTestHub(t, hA, nil)
	h.registry.Register(hB)
	h.registry.Register(hC)
	tk := tbVal(h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "turn 1 on A", Harness: "zb_a", Delivery: state.TaskDeliverySilent}))(t)
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk.ID)))
	nameA, nameB, nameC := "zb_a", "zb_b", "zb_c"
	tbMust(t, tbDrop1(h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &nameB})))
	tbMust(t, tbDrop1(h.SendToTask(ctx, tk.ID, "turn 2 on B")))
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk.ID)))
	tbMust(t, tbDrop1(h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &nameA})))
	tbMust(t, tbDrop1(h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &nameC})))
	tbMust(t, tbDrop1(h.SendToTask(ctx, tk.ID, "turn 3 on C")))
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk.ID)))
	tbMust(t, tbDrop1(h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &nameA})))
	tbMust(t, tbDrop1(h.SendToTask(ctx, tk.ID, "turn 4 back on A")))
	tbMust(t, tbDrop1(h.WaitTask(ctx, tk.ID)))
	mu.Lock()
	defer mu.Unlock()
	tbFailIf(t, len(calls) != 4, "expected 4 harness turns, got %d", len(calls))
	c4 := calls[3]
	tbFailIf(t, c4.harness != "zb_a" || c4.sessionID != "rt_zb_a", "expected Turn 4 to resume rt_zb_a, got %+v", c4)
	for _, want := range []string{"beta-delta-work", "gamma-delta-work", "turn 2 on B", "turn 3 on C"} {
		tbLazyF(t, !strings.Contains(c4.prompt, want), "zero-turn bounce dropped delta event %q; prompt:\n%s", func() []any { return []any{want, c4.prompt} })
	}
}
func TestFencedFinalizeTaskCancelledPreservesNewerDeliveries(t *testing.T) {
	t.Parallel()
	th := &taskTestHarness{kind: "fencecanceldeliv"}
	h, store := newTaskTestHub(t, th, nil)
	tk, err := store.CreateBotTask(state.BotTask{BotID: "ops", Prompt: "test", Status: state.TaskStatusRunning})
	tbMust(t, err)
	if seq, err := store.BumpBotTaskDispatchSeq(tk.ID); err != nil || seq != 1 {
		t.Fatalf("bump 1: %d %v", seq, err)
	}
	if seq, err := store.BumpBotTaskDispatchSeq(tk.ID); err != nil || seq != 2 {
		t.Fatalf("bump 2: %d %v", seq, err)
	}
	d, err := store.EnqueueAgentDelivery(state.AgentDelivery{TargetKind: state.DeliveryTargetTask, TargetID: tk.ID, Source: "followup", PayloadJSON: `{"text":"live delivery for seq 2"}`})
	tbMust(t, err)
	stale := tk
	stale.DispatchSeq = 1
	h.finalizeTaskCancelled(&stale, nil, TaskSpawnRequest{}, 1)
	pend, err := store.ListPendingDeliveries(state.DeliveryTargetTask, tk.ID, 10)
	tbFailIf(t, err != nil || len(pend) != 1 || pend[0].ID != d.ID, "fenced finalizeTaskCancelled dead-lettered live delivery: pend=%+v err=%v", pend, err)
}
func TestMidTurnHarnessSwitchToFreshHarnessDoesNotLeakOldSessionID(t *testing.T) {
	t.Parallel()
	ctx, turn1Entered, releaseTurn1 := context.Background(), make(chan struct{}), make(chan struct{})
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
	tk, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "ops", Prompt: "slow turn on A", Harness: "mid_a", Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	<-turn1Entered
	nameB := "mid_b"
	tbMustf(t, tbDrop1(h.UpdateTask(ctx, tk.ID, TaskUpdate{Harness: &nameB})), "UpdateTask mid-turn: %v")
	close(releaseTurn1)
	done, err := h.WaitTask(ctx, tk.ID)
	tbFailIf(t, err != nil || done.Status != state.TaskStatusCompleted, "WaitTask: %+v err=%v", done, err)
	tbFailIf(t, done.Harness != "mid_b" || done.RuntimeSessionID != "", "expected Harness=mid_b and empty RuntimeSessionID (no stale leak), got %+v", done)
	bindA, okA, _ := store.GetHarnessBinding(state.HarnessBindingOwnerTask, tk.ID, "mid_a")
	tbFailIf(t, !okA || bindA.RuntimeSessionID != "rt_mid_a_1", "expected outgoing mid_a binding preserved with rt_mid_a_1, got %+v ok=%v", bindA, okA)
}
