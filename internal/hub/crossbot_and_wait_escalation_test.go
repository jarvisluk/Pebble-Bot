package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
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

func TestBotRosterAndLoadHealthSnapshot(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&taskTestHarness{kind: "loadfake"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "worker", Name: "Worker", Harness: "loadfake", Workspace: filepath.Join(tmp, "worker")},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	baseNow := time.Date(2027, 1, 1, 15, 0, 0, 0, time.UTC)
	h.setNowFunc(func() time.Time { return baseNow })

	// Initially idle.
	roster := h.BotRoster()
	tbGotEq(t, len(roster), 1, "expected 1 bot in roster, got %d")
	tbGotEq(t, roster[0].LoadState, BotLoadStateIdle, "expected idle state, got %s")
	tbGotEq(t, roster[0].QueuedCount, 0, "expected 0 queued, got %d")
	tbGotEq(t, roster[0].MaxQueueWaitSec, int64(0), "expected 0 max wait, got %d")
	tbGotEq(t, roster[0].RecentConsecutiveErrors, 0, "expected 0 errors, got %d")

	// Add 1 queued task created 2 minutes ago -> busy with queuedCount=1, maxQueueWaitSec=120.
	_, err = store.CreateBotTask(state.BotTask{
		ID:        "tsk_q1",
		BotID:     "worker",
		Kind:      state.TaskKindWorker,
		Title:     "queued 1",
		Prompt:    "p1",
		Status:    state.TaskStatusQueued,
		CreatedAt: baseNow.Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat),
	})
	tbMust(t, err)
	snap := h.BotLoadHealthSnapshot("worker")
	tbGotEq(t, snap.State, BotLoadStateBusy, "expected busy with 1 queued task, got %s")
	tbGotEq(t, snap.QueuedCount, 1, "expected queuedCount=1, got %d")
	tbGotEq(t, snap.MaxQueueWaitSec, int64(120), "expected maxQueueWaitSec=120, got %d")

	// Add 2 more queued tasks (one waiting 6 minutes) + 3 consecutive errors -> congested.
	_, err = store.CreateBotTask(state.BotTask{
		ID:        "tsk_q2",
		BotID:     "worker",
		Kind:      state.TaskKindWorker,
		Title:     "queued 2",
		Prompt:    "p2",
		Status:    state.TaskStatusQueued,
		CreatedAt: baseNow.Add(-6 * time.Minute).Format(state.FixedWidthUTCFormat),
	})
	tbMust(t, err)
	_, err = store.CreateBotTask(state.BotTask{
		ID:        "tsk_q3",
		BotID:     "worker",
		Kind:      state.TaskKindWorker,
		Title:     "queued 3",
		Prompt:    "p3",
		Status:    state.TaskStatusQueued,
		CreatedAt: baseNow.Add(-1 * time.Minute).Format(state.FixedWidthUTCFormat),
	})
	tbMust(t, err)
	h.recordBotConsecutiveError("worker")
	h.recordBotConsecutiveError("worker")
	h.recordBotConsecutiveError("worker")

	roster = h.BotRoster()
	tbGotEq(t, roster[0].LoadState, BotLoadStateCongested, "expected congested, got %s")
	tbGotEq(t, roster[0].QueuedCount, 3, "expected queuedCount=3, got %d")
	tbGotEq(t, roster[0].MaxQueueWaitSec, int64(360), "expected maxQueueWaitSec=360, got %d")
	tbGotEq(t, roster[0].RecentConsecutiveErrors, 3, "expected 3 consecutive errors, got %d")

	// Reset errors on success.
	h.resetBotConsecutiveErrors("worker")
	tbGotEq(t, h.BotLoadHealthSnapshot("worker").RecentConsecutiveErrors, 0, "expected 0 consecutive errors after reset, got %d")
}

func TestCrossBotReplyWakeFailureAlertsInitiator(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	reg := harness.NewRegistry()
	reg.Register(&taskTestHarness{kind: "cbfake"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "caller", Name: "Caller", Harness: "cbfake", Workspace: filepath.Join(tmp, "caller")},
			{ID: "worker", Name: "Worker", Harness: "cbfake", Workspace: filepath.Join(tmp, "worker")},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	_, err = store.CreateBotTask(state.BotTask{
		ID:           "tsk_cb_1",
		BotID:        "worker",
		Kind:         state.TaskKindWorker,
		Title:        "Cross-bot job",
		Prompt:       "work",
		Status:       state.TaskStatusCompleted,
		ReplyToBotID: "caller",
	})
	tbMust(t, err)

	subID, evCh := h.Subscribe()
	defer h.Unsubscribe(subID)

	// Force SendAsync on caller to fail by marking lane stopping.
	h.lanesMu.RLock()
	callerLane := h.lanes["caller"]
	h.lanesMu.RUnlock()
	callerLane.enqueueMu.Lock()
	callerLane.stopping = true
	callerLane.enqueueMu.Unlock()
	defer func() {
		callerLane.enqueueMu.Lock()
		callerLane.stopping = false
		callerLane.enqueueMu.Unlock()
	}()

	h.deliverCrossBotReplyToCaller("worker", "caller", "tsk_cb_1", "tsk_cb_1", "Finished analysis", state.TaskReplyDeliveryWake, 1, 100, 0.01)

	msgs, err := store.ListMessages("caller", 20)
	tbMust(t, err)
	sawBotIn, sawErrAlert := false, false
	for _, m := range msgs {
		if m.Role == "bot_in" && strings.Contains(m.Text, "Finished analysis") {
			sawBotIn = true
		}
		if m.Role == "system" && m.From == "error" && strings.Contains(m.Text, "Cross-bot reply wake failed") && strings.Contains(m.Text, "bot:worker") && strings.Contains(m.Text, "tsk_cb_1") {
			sawErrAlert = true
		}
	}
	tbFailIf(t, !sawBotIn, "expected bot_in message preserved on timeline, got %+v", msgs)
	tbFailIf(t, !sawErrAlert, "expected explicit system error alert on initiator bot chat, got %+v", msgs)

	// Check trackable task event.
	events, err := store.ListBotTaskEvents("tsk_cb_1", 0, 20)
	tbMust(t, err)
	sawTaskEvent := false
	for _, ev := range events {
		raw, _ := json.Marshal(ev.Payload)
		if ev.EventType == state.TaskEventError && strings.Contains(string(raw), "cross_bot_wake_failed") {
			sawTaskEvent = true
		}
	}
	tbFailIf(t, !sawTaskEvent, "expected cross_bot_wake_failed task event, got %+v", events)

	// Check SSE broadcast event.
	sawSSE := false
	deadline := time.After(2 * time.Second)
	for !sawSSE {
		select {
		case ev := <-evCh:
			if ev.Type == "cross_bot_wake_failed" && ev.BotID == "caller" {
				sawSSE = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for cross_bot_wake_failed SSE event")
		}
	}
}

func TestInteractionWaitContextAndEscalation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()

	var wakeMu sync.Mutex
	var wakePrompts []string
	th := &taskTestHarness{
		kind: "waitfake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			wakeMu.Lock()
			wakePrompts = append(wakePrompts, opts.Prompt)
			wakeMu.Unlock()
			return &harness.TurnResult{Text: "NO_REPLY"}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Harness: "waitfake", Workspace: filepath.Join(tmp, "ops")},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	var nowMu sync.Mutex
	curNow := time.Date(2027, 1, 1, 16, 0, 0, 0, time.UTC)
	h.setNowFunc(func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return curNow
	})
	setNow := func(ts time.Time) {
		nowMu.Lock()
		curNow = ts
		nowMu.Unlock()
	}

	// Set up a task and a desktop coordinator.
	h.desktop = desktop.NewCoordinator(nil, nil)
	tk, err := store.CreateBotTask(state.BotTask{
		ID:     "tsk_wait_demo",
		BotID:  "ops",
		Kind:   state.TaskKindWorker,
		Title:  "Deploy & Login",
		Prompt: "deploy app",
		Status: state.TaskStatusRunning,
	})
	tbMust(t, err)
	h.tasksMu.Lock()
	h.registerTaskRunLocked(tk, 0, TaskSpawnRequest{BotID: "ops", Kind: state.TaskKindWorker, Title: tk.Title})
	h.tasksMu.Unlock()

	// 1. Takeover request (#1 for this task)
	handle, ok := h.BeginTaskTakeover(tk.ID, "local", "ops", "Ops", "Solve CAPTCHA", "Chrome", "local")
	tbFailIf(t, !ok || handle == nil, "expected BeginTaskTakeover to succeed")
	tkoCard, found, err := store.GetMessageByUID("tko_" + handle.ID)
	tbFailIf(t, err != nil || !found || tkoCard.Card == nil, "expected takeover card saved")
	tbGotEq(t, tkoCard.Card.TaskRequestSeq, 1, "expected takeover taskRequestSeq=1, got %d")

	// 2. Permission approval (#2 for this task)
	aprCtx, aprCancel := context.WithCancel(context.Background())
	defer aprCancel()
	botCfg, _ := h.GetBot("ops")
	aprDone := make(chan struct{})
	go func() {
		defer close(aprDone)
		_, _ = h.RequestApprovalForTask(aprCtx, botCfg, tk.ID, "local", "ask", harness.PermissionRequest{
			ToolName: "bash",
			Title:    "Run migration",
		})
	}()
	waitCondition(t, 2*time.Second, "approval registered", func() bool {
		return len(h.ListApprovals("ops")) == 1
	})
	aprs := h.ListApprovals("ops")
	tbGotEq(t, aprs[0].TaskRequestSeq, 2, "expected approval taskRequestSeq=2, got %d")

	// 3. Interactive question (#3 for this task)
	qCtx, qCancel := context.WithCancel(context.Background())
	defer qCancel()
	qDone := make(chan struct{})
	go func() {
		defer close(qDone)
		_, _ = h.AskQuestionForTask(qCtx, botCfg, tk.ID, "local", harness.QuestionRequest{
			Title:  "Pick region",
			Fields: []harness.QuestionField{{Key: "region", Title: "Region", Type: "string"}},
		})
	}()
	waitCondition(t, 2*time.Second, "question registered", func() bool {
		return len(h.ListQuestions("ops")) == 1
	})
	qs := h.ListQuestions("ops")
	tbGotEq(t, qs[0].TaskRequestSeq, 3, "expected question taskRequestSeq=3, got %d")

	// 4. Async secret request (#4 for this task)
	secRes, err := h.RequestSecret(context.Background(), "ops", SecretRequestParams{
		TaskID: tk.ID,
		Label:  "OTP Code",
		Preset: SecretPresetOTP,
		Async:  true,
	})
	tbMust(t, err)
	tbGotEq(t, secRes.Status, SecretStatusPending, "expected pending secret, got %s")
	secs := h.ListSecrets("ops")
	tbGotEq(t, len(secs), 1, "expected 1 pending secret, got %d")
	tbGotEq(t, secs[0].TaskRequestSeq, 4, "expected secret taskRequestSeq=4, got %d")

	// 5. Blocking send_card (#5 for this task)
	cardMsg, err := h.CreateChatCard("ops", ChatCardCreateRequest{
		Kind:   "confirm",
		Title:  "Confirm rollout",
		TaskID: tk.ID,
	})
	tbMust(t, err)
	tbFailIf(t, cardMsg.Card == nil || cardMsg.Card.TaskRequestSeq != 5, "expected send_card taskRequestSeq=5, got %+v", cardMsg.Card)
	sawReqField := false
	for _, f := range cardMsg.Card.Fields {
		if f.Label == "Request" && f.Value == "#5 for this task" {
			sawReqField = true
		}
	}
	tbFailIf(t, !sawReqField, "expected Request=#5 field on send_card, got %+v", cardMsg.Card.Fields)

	// Verify live WaitingSec advances before escalation.
	setNow(curNow.Add(14 * time.Minute))
	tbFailIf(t, h.ListApprovals("ops")[0].WaitingSec < 800, "expected approval WaitingSec >= 800, got %d", h.ListApprovals("ops")[0].WaitingSec)
	tbFailIf(t, h.ListQuestions("ops")[0].WaitingSec < 800, "expected question WaitingSec >= 800, got %d", h.ListQuestions("ops")[0].WaitingSec)
	tbFailIf(t, h.ListSecrets("ops")[0].WaitingSec < 800, "expected secret WaitingSec >= 800, got %d", h.ListSecrets("ops")[0].WaitingSec)

	countEscalationMsgs := func() []state.ChatMessage {
		msgs, _ := store.ListMessages("ops", 100)
		var out []state.ChatMessage
		for _, m := range msgs {
			if m.Role == "system" && strings.Contains(m.Text, "reminder (#") {
				out = append(out, m)
			}
		}
		return out
	}

	// At +14m (< 15m): 0 reminders.
	h.checkWaitingInteractionsAt(curNow)
	tbGotEq(t, len(countEscalationMsgs()), 0, "expected 0 reminders at 14m, got %d")

	// At +15m: Reminder #1 fires for all 5 pending items!
	setNow(curNow.Add(1 * time.Minute))
	h.checkWaitingInteractionsAt(curNow)
	esc1 := countEscalationMsgs()
	tbGotEq(t, len(esc1), 5, "expected 5 reminders at 15m (takeover/approval/question/secret/card), got %d")
	for _, m := range esc1 {
		tbFailIf(t, !strings.Contains(m.Text, "reminder (#1)") ||
			!strings.Contains(m.Text, "Waiting: 15m") ||
			!strings.Contains(m.Text, "Decide whether to keep waiting, or revoke/cancel"),
			"unexpected 15m escalation text: %s", m.Text)
	}

	// Verify card Waiting field updated on takeover card & send_card!
	tkoUpdated, _, _ := store.GetMessageByUID("tko_" + handle.ID)
	sawWaitField := false
	for _, f := range tkoUpdated.Card.Fields {
		if f.Label == "Waiting" && f.Value == "15m" {
			sawWaitField = true
		}
	}
	tbFailIf(t, !sawWaitField, "expected Waiting=15m field updated on takeover card, got %+v", tkoUpdated.Card.Fields)

	// Verify main bot wake prompt includes revoke_takeover hint & request sequence.
	waitCondition(t, 2*time.Second, "main bot woken with wait escalation context", func() bool {
		wakeMu.Lock()
		defer wakeMu.Unlock()
		for _, p := range wakePrompts {
			if strings.Contains(p, "Pending User Interaction Escalation #1") &&
				strings.Contains(p, "Waiting: 15m") &&
				strings.Contains(p, "Request #1 for this task") &&
				strings.Contains(p, "revoke_takeover") {
				return true
			}
		}
		return false
	})

	// At +20m (< 30m): no duplicate reminders.
	setNow(curNow.Add(5 * time.Minute))
	h.checkWaitingInteractionsAt(curNow)
	tbGotEq(t, len(countEscalationMsgs()), 5, "expected no duplicate reminders at 20m, got %d")

	// At +30m: Reminder #2 fires with Waiting: 30m!
	setNow(curNow.Add(10 * time.Minute))
	h.checkWaitingInteractionsAt(curNow)
	esc2 := countEscalationMsgs()
	tbGotEq(t, len(esc2), 10, "expected 10 total reminders after 30m escalation, got %d")
	saw30m := 0
	for _, m := range esc2 {
		if strings.Contains(m.Text, "reminder (#2)") && strings.Contains(m.Text, "Waiting: 30m") {
			saw30m++
		}
	}
	tbGotEq(t, saw30m, 5, "expected 5 reminders with #2 and Waiting: 30m, got %d")

	// Resolve/cancel all 5 pending items and confirm no further reminders at +60m.
	h.desktop.CancelTakeoversByTask(tk.ID)
	aprCancel()
	qCancel()
	<-aprDone
	<-qDone
	h.CancelSecretsByTask(tk.ID)
	_, err = h.RespondChatCard(context.Background(), cardMsg.Card.ID, ChatCardRespondRequest{ActionID: "confirm"})
	tbMust(t, err)

	setNow(curNow.Add(30 * time.Minute))
	h.checkWaitingInteractionsAt(curNow)
	tbGotEq(t, len(countEscalationMsgs()), 10, "expected 0 new reminders after all interactions resolved, got %d")
}
