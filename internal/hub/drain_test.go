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
	go func() {
		idleDone <- h.WaitIdle(context.Background(), 400*time.Millisecond, nil)
	}()
	time.Sleep(50 * time.Millisecond)
	tbFailNowIf(t, h.IsDraining(), "WaitIdle must not put hub into draining mode")
	turnDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "dev", "keep busy", SendOptions{Source: "web"})
		turnDone <- err
	}()
	select {
	case <-runner.started:
	case <-time.After(2 * time.Second):
		t.Fatal("expected external Send to be accepted while WaitIdle is waiting")
	}
	select {
	case err := <-idleDone:
		t.Fatalf("WaitIdle returned prematurely while turn active: %v", err)
	case <-time.After(450 * time.Millisecond):
	}
	close(runner.release)
	tbMustf(t, <-turnDone, "Send during WaitIdle failed: %v")
	select {
	case err := <-idleDone:
		tbFailIf(t, err != nil, "WaitIdle failed: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for WaitIdle after turn finished")
	}
}
