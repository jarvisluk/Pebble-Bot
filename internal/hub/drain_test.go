package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type blockingDrainHarness struct {
	started chan string
	release chan struct{}
}

func (h *blockingDrainHarness) Kind() string                             { return "opencode" }
func (h *blockingDrainHarness) Label() string                            { return "OpenCode" }
func (h *blockingDrainHarness) Close()                                   {}
func (h *blockingDrainHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (h *blockingDrainHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if h.started != nil {
		select {
		case h.started <- opts.Prompt:
		default:
		}
	}
	select {
	case <-h.release:
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess-drain", Text: "completed: " + opts.Prompt}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func newDrainTestHub(t *testing.T, r harness.Harness) *Hub {
	t.Helper()
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspaces", "dev")
	cfg := &config.HubConfig{ProjectRoot: dir, StateFile: filepath.Join(dir, "state", "sessions.json"), MessagesDir: filepath.Join(dir, "state", "messages"), DefaultHarness: "opencode", Bots: []config.BotConfig{{ID: "dev", Name: "Dev", Harness: "opencode", Workspace: ws}}}
	store, msgStore, reg := tbVal(state.NewStore(cfg.StateFile))(t, "NewStore: %v"), tbVal(state.NewMessageStore(cfg.MessagesDir))(t, "NewMessageStore: %v"), harness.NewRegistry()
	reg.Register(r)
	h := New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	return h
}
func TestHubDrainWaitsForInFlightTurnAndBlocksNewExternalWork(t *testing.T) {
	t.Parallel()
	runner := &blockingDrainHarness{started: make(chan string, 4), release: make(chan struct{})}
	h, turnDone := newDrainTestHub(t, runner), make(chan error, 1)
	go func() {
		res, err := h.Send(context.Background(), "dev", "long job", SendOptions{Source: "web"})
		if err != nil {
			turnDone <- err
			return
		}
		if res == nil || !strings.Contains(res.Text, "long job") {
			turnDone <- errors.New("unexpected turn result")
			return
		}
		turnDone <- nil
	}()
	select {
	case <-runner.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for in-flight turn to start")
	}
	act := h.BeginDrain("update")
	tbFailIf(t, act.ActiveTurns != 1 || act.Total() != 1, "expected 1 active turn during drain, got %+v", act)
	if _, err := h.Send(context.Background(), "dev", "new external msg", SendOptions{Source: "web"}); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for external Send, got %v", err)
	}
	tbFailNowIf(t, tbDrop1(h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "other", Prompt: "nope"})) == nil, "expected error for unknown bot")
	var mu sync.Mutex
	var snapshots []DrainActivity
	drainDone := make(chan error, 1)
	go func() {
		drainDone <- h.WaitDrained(context.Background(), func(a DrainActivity) {
			mu.Lock()
			snapshots = append(snapshots, a)
			mu.Unlock()
		})
	}()
	select {
	case err := <-drainDone:
		t.Fatalf("WaitDrained returned prematurely while turn still running: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(runner.release)
	select {
	case err := <-turnDone:
		tbFailIf(t, err != nil, "in-flight turn failed: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for in-flight turn to finish")
	}
	select {
	case err := <-drainDone:
		tbFailIf(t, err != nil, "WaitDrained failed: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for WaitDrained to complete")
	}
	mu.Lock()
	defer mu.Unlock()
	tbFailIf(t, len(snapshots) < 2 || snapshots[0].Total() != 1 || snapshots[len(snapshots)-1].Total() != 0, "expected drain snapshots transitioning 1 -> 0, got %+v", snapshots)
}
func TestHubDrainWaitsForTaskAndSkipsWakeReceipt(t *testing.T) {
	t.Parallel()
	runner := &blockingDrainHarness{started: make(chan string, 4), release: make(chan struct{})}
	h := newDrainTestHub(t, runner)
	task, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "dev", Prompt: "background build", Delivery: state.TaskDeliveryWake})
	tbFailIf(t, err != nil, "SpawnTask: %v", err)
	select {
	case <-runner.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for task to start")
	}
	act := h.BeginDrain("update")
	tbFailIf(t, act.ActiveTasks != 1 || act.Total() != 1, "expected 1 active task during drain, got %+v", act)
	if _, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "dev", Prompt: "another task"}); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for external SpawnTask during drain, got %v", err)
	}
	if _, err := h.Send(context.Background(), "dev", "blocked external", SendOptions{Source: "web"}); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for external Send during task drain, got %v", err)
	}
	drainDone := make(chan error, 1)
	go func() { drainDone <- h.WaitDrained(context.Background(), nil) }()
	close(runner.release)
	select {
	case err := <-drainDone:
		tbFailIf(t, err != nil, "WaitDrained failed: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for task drain")
	}
	got, err := h.GetTask(task.ID)
	tbFailIf(t, err != nil, "GetTask: %v", err)
	tbFailIf(t, got.Status != state.TaskStatusCompleted, "expected completed task, got %+v", got)
	tbFailIf(t, got.Delivery != state.TaskDeliveryWake || got.InjectedAt != "", "expected wake task to keep delivery=wake and defer via pending_task_wakes during drain, got delivery=%q injectedAt=%q", got.Delivery, got.InjectedAt)
	wakes, wErr := h.Store().ListAllPendingTaskWakes()
	if wErr != nil || len(wakes) != 1 || wakes[0].TaskID != task.ID || wakes[0].BotID != "dev" {
		t.Fatalf("expected task %s in pending_task_wakes after drain, got %+v err=%v", task.ID, wakes, wErr)
	}
}
func TestHubEndDrainCancelsWaitAndResumesWork(t *testing.T) {
	t.Parallel()
	runner := &blockingDrainHarness{started: make(chan string, 4), release: make(chan struct{})}
	h := newDrainTestHub(t, runner)
	go func() {
		_, _ = h.Send(context.Background(), "dev", "slow turn", SendOptions{Source: "web"})
	}()
	<-runner.started
	h.BeginDrain("update")
	drainDone := make(chan error, 1)
	go func() { drainDone <- h.WaitDrained(context.Background(), nil) }()
	time.Sleep(40 * time.Millisecond)
	h.EndDrain()
	select {
	case err := <-drainDone:
		tbFailIf(t, !errors.Is(err, context.Canceled), "expected context.Canceled on EndDrain, got %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for WaitDrained cancellation")
	}
	close(runner.release)
	res, err := h.Send(context.Background(), "dev", "after cancel", SendOptions{Source: "web"})
	tbFailIf(t, err != nil || res == nil || !strings.Contains(res.Text, "after cancel"), "expected Send to work after EndDrain, got res=%+v err=%v", res, err)
}
func TestHubWaitIdleAcceptsTrafficAndResetsQuietTimer(t *testing.T) {
	t.Parallel()
	runner := &blockingDrainHarness{started: make(chan string, 8), release: make(chan struct{})}
	h, idleDone := newDrainTestHub(t, runner), make(chan error, 1)
	var clockMu sync.Mutex
	curNow := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	}
	h.nowFunc.Store(&nowFn)
	advance := func(d time.Duration) {
		clockMu.Lock()
		curNow = curNow.Add(d)
		clockMu.Unlock()
		h.notifyDrainState()
	}

	idleObserved := make(chan DrainActivity, 16)
	go func() {
		idleDone <- h.WaitIdle(context.Background(), 500*time.Millisecond, func(act DrainActivity) {
			select {
			case idleObserved <- act:
			default:
			}
		})
	}()
	waitObserved := func(desc string, pred func(DrainActivity) bool) {
		t.Helper()
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		for {
			select {
			case act := <-idleObserved:
				if pred(act) {
					return
				}
			case <-timer.C:
				t.Fatalf("timed out waiting for WaitIdle observation: %s", desc)
			}
		}
	}
	waitObserved("initial idle", func(a DrainActivity) bool { return a.IsIdle() })
	tbFailNowIf(t, h.IsDraining(), "WaitIdle must not put hub into draining mode")

	advance(200 * time.Millisecond)
	turnDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "dev", "keep busy", SendOptions{Source: "web"})
		turnDone <- err
	}()
	select {
	case <-runner.started:
	case <-time.After(3 * time.Second):
		t.Fatal("expected external Send to be accepted while WaitIdle is waiting")
	}
	waitObserved("busy turn observed", func(a DrainActivity) bool { return !a.IsIdle() })
	advance(1 * time.Second)
	select {
	case err := <-idleDone:
		t.Fatalf("WaitIdle returned prematurely while turn active: %v", err)
	case <-time.After(80 * time.Millisecond):
	}
	close(runner.release)
	tbMustf(t, <-turnDone, "Send during WaitIdle failed: %v")
	waitObserved("idle after turn finished", func(a DrainActivity) bool { return a.IsIdle() })
	advance(600 * time.Millisecond)
	select {
	case err := <-idleDone:
		tbFailIf(t, err != nil, "WaitIdle failed: %v", err)
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for WaitIdle after turn finished")
	}
}

func TestHubDrainBlocksAllNewActivityEntries(t *testing.T) {
	t.Parallel()
	runner := &blockingDrainHarness{started: make(chan string, 4), release: make(chan struct{})}
	h := newDrainTestHub(t, runner)
	// Start an active turn on "dev" so dev's lane is busy (verifying busy bots cannot bypass drain).
	turnDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "dev", "in-flight", SendOptions{Source: "web"})
		turnDone <- err
	}()
	select {
	case <-runner.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for active turn")
	}
	defer func() {
		close(runner.release)
		<-turnDone
	}()

	h.BeginDrain("update")

	// 1. New chat message (even with Hop > 0 or FromBotID set to active bot).
	if _, err := h.Send(context.Background(), "dev", "blocked", SendOptions{Source: "web", Hop: 1, FromBotID: "dev"}); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for Send during drain, got %v", err)
	}
	// 2. SpawnTask (even from busy bot, with ParentTaskID or Hop > 0).
	if _, err := h.SpawnTask(context.Background(), TaskSpawnRequest{BotID: "dev", Prompt: "child", ParentTaskID: "tsk_parent", Hop: 1}); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for SpawnTask during drain, got %v", err)
	}
	// 3. SendToTaskWithReceipt.
	if _, _, err := h.SendToTaskWithReceipt(context.Background(), "tsk_any", "follow up", TaskSendOptions{}); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for SendToTaskWithReceipt during drain, got %v", err)
	}
	// 4. CreateRipple & AddRippleMembers.
	if _, err := h.CreateRipple(context.Background(), RippleCreateRequest{BotID: "dev", Goal: "ripple"}); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for CreateRipple during drain, got %v", err)
	}
	if _, err := h.AddRippleMembers(context.Background(), "rpl_any", RippleAddMembersRequest{}); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for AddRippleMembers during drain, got %v", err)
	}
	// 5. RunDesktopTaskResult.
	if _, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{BotID: "dev", Goal: "click"}); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for RunDesktopTaskResult during drain, got %v", err)
	}
	// 6. FireWakeupNow.
	if _, err := h.FireWakeupNow(context.Background(), "dev", "wk_any"); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for FireWakeupNow during drain, got %v", err)
	}
	// 7. Memory dream & manual compact.
	if _, err := h.RunMemoryDream(context.Background(), "dev", true); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for RunMemoryDream during drain, got %v", err)
	}
	if _, err := h.RunPebbleCompact(context.Background(), "dev", ""); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for RunPebbleCompact during drain, got %v", err)
	}
	if _, err := h.EnqueuePebbleCompactAsync("dev", ""); !errors.Is(err, ErrHubDraining) {
		t.Fatalf("expected ErrHubDraining for EnqueuePebbleCompactAsync during drain, got %v", err)
	}
	// 8. EndDrain restores acceptance.
	h.EndDrain()
	tbFailIf(t, h.IsDraining(), "expected IsDraining=false after EndDrain")
}

type waitingApprovalHarness struct {
	hubRef  *Hub
	entered chan struct{}
}

func (w *waitingApprovalHarness) Kind() string                             { return "opencode" }
func (w *waitingApprovalHarness) Label() string                            { return "OpenCode" }
func (w *waitingApprovalHarness) Close()                                   {}
func (w *waitingApprovalHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (w *waitingApprovalHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if strings.Contains(opts.Prompt, "wait-approval") {
		if opts.OnPermission != nil {
			_, _ = opts.OnPermission(ctx, harness.PermissionRequest{ToolName: "bash", Kind: "shell", Title: "Run cmd", Summary: "ls"})
		} else if w.hubRef != nil {
			_, _ = w.hubRef.RequestApproval(ctx, opts.Bot, config.PermissionModeAsk, harness.PermissionRequest{ToolName: "bash", Kind: "shell", Title: "Run cmd", Summary: "ls"})
		}
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-wait", Text: "done"}, nil
	}
	if strings.Contains(opts.Prompt, "wait-question") {
		if opts.OnQuestion != nil {
			_, _ = opts.OnQuestion(ctx, harness.QuestionRequest{Title: "Need input", Fields: []harness.QuestionField{{Key: "k", Type: "string", Title: "K"}}})
		} else if w.hubRef != nil {
			_, _ = w.hubRef.AskQuestion(ctx, opts.Bot, harness.QuestionRequest{Title: "Need input", Fields: []harness.QuestionField{{Key: "k", Type: "string", Title: "K"}}})
		}
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-wait", Text: "done"}, nil
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-ok", Text: "ok"}, nil
}

func TestHubDrainIgnoresPendingHumanCardsAcrossBots(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := &config.HubConfig{
		ProjectRoot:    dir,
		StateFile:      filepath.Join(dir, "state", "sessions.json"),
		MessagesDir:    filepath.Join(dir, "state", "messages"),
		DefaultHarness: "opencode",
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Harness: "opencode", Workspace: filepath.Join(dir, "workspaces", "ops"), PermissionMode: config.PermissionModeAsk},
			{ID: "other", Name: "Other", Harness: "opencode", Workspace: filepath.Join(dir, "workspaces", "other"), PermissionMode: config.PermissionModeAsk},
			{ID: "third", Name: "Third", Harness: "opencode", Workspace: filepath.Join(dir, "workspaces", "third"), PermissionMode: config.PermissionModeAsk},
		},
	}
	store := tbVal(state.NewStore(cfg.StateFile))(t, "NewStore: %v")
	msgStore := tbVal(state.NewMessageStore(cfg.MessagesDir))(t, "NewMessageStore: %v")
	wh := &waitingApprovalHarness{entered: make(chan struct{}, 4)}
	reg := harness.NewRegistry()
	reg.Register(wh)
	h := New(cfg, store, msgStore, reg)
	wh.hubRef = h
	t.Cleanup(func() { h.Close() })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 1. Main lane turn on "other" parked waiting for human approval card.
	go func() { _, _ = h.Send(ctx, "other", "wait-approval", SendOptions{Source: "web"}) }()
	// 2. Background task on "third" parked waiting for human question card.
	_, err := h.SpawnTask(ctx, TaskSpawnRequest{BotID: "third", Prompt: "wait-question", PermissionMode: config.PermissionModeAsk})
	tbMust(t, err)
	// 3. Async secret card pending on "other".
	_, err = h.RequestSecret(ctx, "other", SecretRequestParams{Label: "API Key", Preset: SecretPresetAPIToken, Async: true})
	tbMust(t, err)

	// Wait until approval, question, and secret are all registered as pending.
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if len(h.ListApprovals("other")) == 1 && len(h.ListQuestions("third")) == 1 && len(h.ListSecrets("other")) == 1 {
			break
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for pending cards: approvals=%d questions=%d secrets=%d", len(h.ListApprovals("other")), len(h.ListQuestions("third")), len(h.ListSecrets("other")))
		case <-ticker.C:
		}
	}

	act := h.BeginDrain("update")
	tbFailIf(t, act.PendingInputs < 3, "expected PendingInputs telemetry >= 3, got %+v", act)
	tbFailIf(t, act.Total() != 0 || !act.IsIdle(), "stale pending cards across bots must NOT count toward drain blocking total: %+v", act)

	drainDone := make(chan error, 1)
	go func() { drainDone <- h.WaitDrained(context.Background(), nil) }()
	select {
	case err := <-drainDone:
		tbFailIf(t, err != nil, "WaitDrained must succeed immediately with only pending human cards, got %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("WaitDrained blocked on stale human interaction cards!")
	}
}

func TestUpdateApprovalTTLOneHourAndSupersede(t *testing.T) {
	t.Parallel()
	runner := &blockingDrainHarness{started: make(chan string, 1), release: make(chan struct{})}
	h := newDrainTestHub(t, runner)
	baseNow := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	curNow := baseNow
	fn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	}
	h.nowFunc.Store(&fn)

	// 1. First update approval has 1-hour ExpiresAt.
	errCh1 := make(chan error, 1)
	go func() {
		_, err := h.RequestUpdateApproval(context.Background(), UpdateApprovalRequest{
			CallerBotID:    "dev",
			Source:         "release",
			CurrentVersion: "0.3.263",
			TargetVersion:  "0.3.264",
			HostID:         "host-a",
			HostName:       "Host A",
		})
		errCh1 <- err
	}()
	var ap1 PendingApproval
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		list := h.ListApprovals("dev")
		if len(list) == 1 {
			ap1 = list[0]
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("timed out waiting for first update approval")
		case <-ticker.C:
		}
	}
	exp1, err := time.Parse(time.RFC3339, ap1.ExpiresAt)
	tbFailIf(t, err != nil, "invalid expiresAt %q: %v", ap1.ExpiresAt, err)
	tbFailIf(t, exp1.Sub(baseNow) != 24*time.Hour, "expected 24h TTL, got %v", exp1.Sub(baseNow))
	tbFailIf(t, len(ap1.Options) != 3 || ap1.Options[0].ID != UpdateApprovalOptionGraceful || ap1.Options[1].ID != UpdateApprovalOptionImmediate, "unexpected update approval options: %+v", ap1.Options)

	// 2. Second update request supersedes the first automatically.
	resCh2 := make(chan UpdateApprovalResult, 1)
	errCh2 := make(chan error, 1)
	go func() {
		res, err := h.RequestUpdateApproval(context.Background(), UpdateApprovalRequest{
			CallerBotID:    "dev",
			Source:         "release",
			CurrentVersion: "0.3.263",
			TargetVersion:  "0.3.265",
			HostID:         "host-a",
			HostName:       "Host A",
		})
		resCh2 <- res
		errCh2 <- err
	}()
	select {
	case err1 := <-errCh1:
		tbFailIf(t, !errors.Is(err1, ErrUpdateApprovalSuperseded), "expected ErrUpdateApprovalSuperseded for first request, got %v", err1)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first approval to be superseded")
	}
	// Attempting to reply to superseded old approval fails with ErrUpdateApprovalSuperseded.
	if _, rerr := h.ReplyApproval(ap1.ID, "allow_once", UpdateApprovalOptionGraceful, ""); !errors.Is(rerr, ErrUpdateApprovalSuperseded) {
		t.Fatalf("expected ErrUpdateApprovalSuperseded replying to old approval, got %v", rerr)
	}

	// Wait for second approval card and verify expired check via controllable clock.
	var ap2 PendingApproval
	for {
		list := h.ListApprovals("dev")
		if len(list) == 1 && list[0].ID != ap1.ID {
			ap2 = list[0]
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("timed out waiting for second update approval")
		case <-ticker.C:
		}
	}
	// Advance clock by 24h+1m -> ReplyApproval rejects as expired and unblocks caller with ErrUpdateApprovalTimeout.
	clockMu.Lock()
	curNow = baseNow.Add(24*time.Hour + time.Minute)
	clockMu.Unlock()
	if _, rerr := h.ReplyApproval(ap2.ID, "allow_once", UpdateApprovalOptionGraceful, ""); !errors.Is(rerr, ErrUpdateApprovalTimeout) {
		t.Fatalf("expected ErrUpdateApprovalTimeout after 24h+1m, got %v", rerr)
	}
	select {
	case err2 := <-errCh2:
		tbFailIf(t, !errors.Is(err2, ErrUpdateApprovalTimeout), "expected ErrUpdateApprovalTimeout for expired request, got %v", err2)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for expired approval error")
	}
}
