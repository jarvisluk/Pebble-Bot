package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/node"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type browserLifecycleFakeHarness struct {
	kind  string
	mu    sync.Mutex
	calls []harness.RunOptions
}

func (f *browserLifecycleFakeHarness) Kind() string  { return f.kind }
func (f *browserLifecycleFakeHarness) Label() string { return f.kind }
func (f *browserLifecycleFakeHarness) Models(context.Context) ([]string, error) {
	return []string{"m1"}, nil
}
func (f *browserLifecycleFakeHarness) Close() {}
func (f *browserLifecycleFakeHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, opts)
	f.mu.Unlock()
	return &harness.TurnResult{BotID: opts.Bot.ID, Text: "ok"}, nil
}

func TestHubBrowserSessionTrackingAndCloseOnlyTracked(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&browserLifecycleFakeHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots:        []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"}},
	}
	h := New(cfg, store, nil, reg)

	var mu sync.Mutex
	closed := make(map[string]int)
	h.closeBrowserSessionFn = func(sess string) {
		mu.Lock()
		closed[sess]++
		mu.Unlock()
	}

	h.trackBrowserSession("bot-ops-a1b2c3d4")
	h.trackBrowserSession("task-tsk_1")
	if !h.isBrowserSessionTracked("bot-ops-a1b2c3d4") || !h.isBrowserSessionTracked("task-tsk_1") {
		t.Fatal("expected tracked sessions to be registered")
	}
	// Closing one session early should untrack it so Hub.Close does not close it again.
	h.closeBrowserSession("task-tsk_1")
	if h.isBrowserSessionTracked("task-tsk_1") {
		t.Fatal("expected task-tsk_1 to be untracked after closeBrowserSession")
	}

	// Reset recorded closes before Hub.Close so we assert only remaining tracked sessions are closed.
	mu.Lock()
	clear(closed)
	mu.Unlock()

	h.Close()

	mu.Lock()
	defer mu.Unlock()
	if len(closed) != 1 || closed["bot-ops-a1b2c3d4"] != 1 {
		t.Fatalf("expected Hub.Close to close only remaining tracked session bot-ops-a1b2c3d4, got %v", closed)
	}
	if _, ok := closed["task-tsk_1"]; ok {
		t.Fatalf("expected already-untracked task-tsk_1 not closed again, got %v", closed)
	}
	if _, ok := closed["bot-ops"]; ok {
		t.Fatalf("expected untracked bot-level session bot-ops not closed, got %v", closed)
	}
}

func TestBrowserLifecycleWorkerAndRoutineCloseOnTerminal(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	fh := &browserLifecycleFakeHarness{kind: "opencode"}
	reg := harness.NewRegistry()
	reg.Register(fh)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "workspaces", "ops"), Harness: "opencode"},
			{ID: "pinned", Name: "Pinned", Workspace: filepath.Join(tmp, "workspaces", "pinned"), Harness: "opencode", Env: map[string]string{"AGENT_BROWSER_SESSION": "custom-pinned"}},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	closedCh := make(chan string, 8)
	h.closeBrowserSessionFn = func(sess string) {
		closedCh <- sess
	}

	workerTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:           "ops",
		Kind:            state.TaskKindWorker,
		Title:           "Worker Browser Test",
		Prompt:          "do worker",
		ManagedDelivery: true,
	})
	tbMust(t, err)
	routineTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:           "ops",
		Kind:            state.TaskKindRoutine,
		Title:           "Routine Browser Test",
		Prompt:          "do routine",
		ManagedDelivery: true,
	})
	tbMust(t, err)
	pinnedTask, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:           "pinned",
		Kind:            state.TaskKindWorker,
		Title:           "Pinned Session Worker",
		Prompt:          "do pinned",
		ManagedDelivery: true,
	})
	tbMust(t, err)

	for _, id := range []string{workerTask.ID, routineTask.ID, pinnedTask.ID} {
		finished, werr := h.WaitTask(context.Background(), id)
		tbMust(t, werr)
		if finished.Status != state.TaskStatusCompleted {
			t.Fatalf("expected task %s completed, got %s", id, finished.Status)
		}
	}

	wantWorkerSess := "task-" + sanitizeTaskPathSegment(workerTask.ID)
	wantRoutineSess := "task-" + sanitizeTaskPathSegment(routineTask.ID)

	closed := make(map[string]bool)
	deadline := time.After(3 * time.Second)
	for len(closed) < 2 {
		select {
		case s := <-closedCh:
			closed[s] = true
		case <-deadline:
			t.Fatalf("timed out waiting for worker/routine browser session close; got=%v want=%q,%q", closed, wantWorkerSess, wantRoutineSess)
		}
	}
	if !closed[wantWorkerSess] || !closed[wantRoutineSess] {
		t.Fatalf("expected %q and %q closed, got %v", wantWorkerSess, wantRoutineSess, closed)
	}
	if closed["custom-pinned"] {
		t.Fatalf("expected explicit pinned session not closed, got %v", closed)
	}
	if h.isBrowserSessionTracked(wantWorkerSess) || h.isBrowserSessionTracked(wantRoutineSess) {
		t.Fatalf("expected closed worker/routine sessions to be untracked")
	}
}

func TestBrowserLifecycleRemoteDesktopTaskAsyncCloseAndValidation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	fh := &browserLifecycleFakeHarness{kind: "opencode"}
	reg := harness.NewRegistry()
	reg.Register(fh)
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DesktopHarness: "opencode",
		DesktopModel:   "anthropic/claude-haiku-4-5",
		Bots: []config.BotConfig{{
			ID:            "ops",
			Name:          "Ops",
			Workspace:     filepath.Join(tmp, "workspaces", "ops"),
			Harness:       "opencode",
			BrowserMode:   "isolated",
			DesktopTarget: "remote-mac",
		}},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })

	var localCloseCount atomic.Int32
	h.closeBrowserSessionFn = func(string) {
		localCloseCount.Add(1)
	}
	type remoteCloseCall struct{ deviceID, session string }
	remoteClosedCh := make(chan remoteCloseCall, 4)
	h.closeRemoteBrowserSessionFn = func(deviceID, session string) {
		remoteClosedCh <- remoteCloseCall{deviceID: deviceID, session: session}
	}

	// Verify unsafe session names are rejected by closeRemoteBrowserSessionAsync.
	for _, bad := range []string{"", "foo; rm -rf /", "a b", "../evil", "sess$(id)"} {
		h.closeRemoteBrowserSessionAsync("remote-mac", bad)
	}

	cancelNode := startFakeNodePoll(t, h, "remote-mac", "Remote Mac", []string{node.PermDesktop, node.PermExec})
	defer cancelNode()

	_, err = h.RunDesktopTask(context.Background(), DesktopTaskRequest{
		BotID: "ops",
		Mode:  DesktopTaskModeBrowser,
		Goal:  "read remote page",
	})
	tbMust(t, err)

	select {
	case rc := <-remoteClosedCh:
		if rc.deviceID != "remote-mac" || !strings.HasPrefix(rc.session, "bot-ops-") {
			t.Fatalf("unexpected remote close call: %+v", rc)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async remote browser session close")
	}
	if localCloseCount.Load() != 0 {
		t.Fatalf("expected 0 local browser session closes for remote task, got %d", localCloseCount.Load())
	}
}
