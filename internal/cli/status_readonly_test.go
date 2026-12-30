package cli

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type statusTestHarness struct {
	kind string
	fn   func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (s *statusTestHarness) Kind() string                             { return s.kind }
func (s *statusTestHarness) Label() string                            { return s.kind }
func (s *statusTestHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (s *statusTestHarness) Close()                                   {}
func (s *statusTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return s.fn(ctx, opts)
}

func TestPebbleStatusReadOnlyDoesNotTriggerRecoveryOrBumpDispatchSeq(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	stateDir := filepath.Join(root, "state")
	wsForge := filepath.Join(root, "workspaces", "forge")
	tbMust(t, os.MkdirAll(cfgDir, 0o700))
	tbMust(t, os.MkdirAll(stateDir, 0o700))
	tbMust(t, os.MkdirAll(wsForge, 0o700))

	cfgPath := filepath.Join(cfgDir, "bots.json")
	stateFile := filepath.Join(stateDir, "sessions.json")
	cfgJSON := `{
  "stateFile": "./state/sessions.json",
  "mesh": {"enabled": false},
  "bots": [
    {"id": "forge", "name": "Forge", "workspace": "./workspaces/forge", "harness": "statusrofake", "model": "test-model"}
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(cfgJSON), 0o600))

	workerStarted := make(chan struct{})
	releaseWorker := make(chan struct{})
	routineStarted := make(chan struct{})
	releaseRoutine := make(chan struct{})
	th := &statusTestHarness{
		kind: "statusrofake",
		fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.Contains(opts.Prompt, "routine") {
				close(routineStarted)
				select {
				case <-releaseRoutine:
					return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-routine", Text: "routine ok"}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			close(workerStarted)
			select {
			case <-releaseWorker:
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "rt-worker", Text: "worker finished cleanly"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}

	st, err := state.NewStore(stateFile)
	tbMust(t, err)
	defer st.Close()
	_, err = st.RecordTurn("forge", "sess-live-1", 0.25)
	tbMust(t, err)

	meshDisabled := false
	cfg := &config.HubConfig{
		ProjectRoot: root,
		SharedDir:   filepath.Join(root, "workspaces", "_shared"),
		StateFile:   stateFile,
		Mesh:        &config.MeshConfig{Enabled: &meshDisabled},
		Bots: []config.BotConfig{
			{ID: "forge", Name: "Forge", Workspace: wsForge, Harness: th.Kind(), Model: "test-model"},
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()

	workerTk, err := h.SpawnTask(context.Background(), hub.TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "Long Worker",
		Prompt:   "run worker task",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)
	routineTk, err := h.SpawnTask(context.Background(), hub.TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindRoutine,
		Title:    "Routine Task",
		Prompt:   "run routine task",
		Delivery: state.TaskDeliverySilent,
	})
	tbMust(t, err)

	select {
	case <-workerStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for worker task start")
	}
	select {
	case <-routineStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for routine task start")
	}

	// Wait until inflight_runs records the worker task.
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
waitInFlight:
	for {
		rows, rErr := st.ListRunningInFlightRuns()
		if rErr == nil && len(rows) == 1 && rows[0].OwnerID == workerTk.ID {
			break waitInFlight
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for worker task inflight_runs row")
		case <-ticker.C:
		}
	}

	// Run `pebble status -config <cfgPath>` while both tasks are actively executing.
	var stdout, stderr bytes.Buffer
	code := runMain([]string{"status", "-config", cfgPath}, root, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("pebble status failed: code=%d stderr=%q", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "- forge (Forge)") || !strings.Contains(out, "sess-live-1 (turns=1, cost=$0.2500)") {
		t.Fatalf("unexpected pebble status output:\n%s", out)
	}

	// Verify neither live task was mutated by `pebble status`.
	wAfter, ok, err := st.GetBotTask(workerTk.ID)
	tbFailIf(t, err != nil || !ok, "GetBotTask(worker): ok=%v err=%v", ok, err)
	if wAfter.Status != state.TaskStatusRunning || wAfter.DispatchSeq != 1 || wAfter.RecoveryState != "" {
		t.Fatalf("pebble status corrupted running worker task: status=%q dispatchSeq=%d recoveryState=%q", wAfter.Status, wAfter.DispatchSeq, wAfter.RecoveryState)
	}
	rAfter, ok, err := st.GetBotTask(routineTk.ID)
	tbFailIf(t, err != nil || !ok, "GetBotTask(routine): ok=%v err=%v", ok, err)
	if rAfter.Status != state.TaskStatusRunning || rAfter.DispatchSeq != 1 || rAfter.RecoveryState != "" {
		t.Fatalf("pebble status corrupted running routine task: status=%q dispatchSeq=%d recoveryState=%q", rAfter.Status, rAfter.DispatchSeq, rAfter.RecoveryState)
	}
	rows, err := st.ListRunningInFlightRuns()
	tbMust(t, err)
	if len(rows) != 1 || rows[0].RecoveryCount != 0 || rows[0].DispatchSeq != 1 {
		t.Fatalf("pebble status mutated inflight_runs: %+v", rows)
	}

	// Release both tasks and confirm they complete cleanly without being fenced out.
	close(releaseWorker)
	close(releaseRoutine)
	doneWorker, err := h.WaitTask(context.Background(), workerTk.ID)
	tbMust(t, err)
	if doneWorker.Status != state.TaskStatusCompleted || doneWorker.Output != "worker finished cleanly" || doneWorker.DispatchSeq != 1 {
		t.Fatalf("worker task did not complete cleanly: %+v", doneWorker)
	}
	doneRoutine, err := h.WaitTask(context.Background(), routineTk.ID)
	tbMust(t, err)
	if doneRoutine.Status != state.TaskStatusCompleted || doneRoutine.Output != "routine ok" || doneRoutine.DispatchSeq != 1 {
		t.Fatalf("routine task did not complete cleanly: %+v", doneRoutine)
	}
}

func TestPebbleStatusReadOnlyDoesNotCreateMissingDB(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o700))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	cfgJSON := `{
  "stateFile": "./state/sessions.json",
  "defaultHarness": "agy",
  "defaultModels": {"agy": "gemini-4-neon-medium"},
  "bots": [
    {"id": "slate", "name": "Slate", "workspace": "./workspaces/slate"}
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(cfgJSON), 0o600))

	var stdout, stderr bytes.Buffer
	code := runMain([]string{"status", "-config", cfgPath}, root, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("pebble status failed: code=%d stderr=%q", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "- slate (Slate)") || !strings.Contains(out, "session:   (none)") || !strings.Contains(out, "gemini-4-neon-medium") {
		t.Fatalf("unexpected pebble status output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "state", "hub.db")); !os.IsNotExist(err) {
		t.Fatalf("pebble status must not create hub.db when absent, err=%v", err)
	}
}

func TestLoadWithRunnerNonServeSkipsStartupSettlement(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	stateDir := filepath.Join(root, "state")
	tbMust(t, os.MkdirAll(cfgDir, 0o700))
	tbMust(t, os.MkdirAll(stateDir, 0o700))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	stateFile := filepath.Join(stateDir, "sessions.json")
	cfgJSON := `{
  "stateFile": "./state/sessions.json",
  "mesh": {"enabled": false},
  "bots": [
    {"id": "slate", "name": "Slate", "workspace": "./workspaces/slate", "harness": "agy"}
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(cfgJSON), 0o600))

	// Seed an in-flight running task in the DB as if a live daemon owns it.
	st, err := state.NewStore(stateFile)
	tbMust(t, err)
	tk, err := st.CreateBotTask(state.BotTask{
		BotID:  "slate",
		Kind:   state.TaskKindWorker,
		Prompt: "active task",
		Status: state.TaskStatusRunning,
	})
	tbMust(t, err)
	seq, err := st.BumpBotTaskDispatchSeq(tk.ID)
	tbMust(t, err)
	tbMust(t, st.UpsertInFlightRun(state.InFlightRun{
		RunID:       "task:" + tk.ID + ":1:live",
		OwnerKind:   state.InFlightOwnerTask,
		OwnerID:     tk.ID,
		BotID:       "slate",
		DispatchSeq: seq,
		Prompt:      "active task",
		Status:      state.InFlightStatusRunning,
	}))
	tbMust(t, st.Close())

	// Non-serve loadWithRunner (e.g. `pebble chat`) must NOT settle or bump dispatch_seq.
	h, _, err := loadWithRunner(context.Background(), root, cfgPath, false)
	tbMust(t, err)
	h.Close()

	stCheck, err := state.NewReadOnlyStore(stateFile)
	tbMust(t, err)
	defer stCheck.Close()
	got, ok, err := stCheck.GetBotTask(tk.ID)
	tbFailIf(t, err != nil || !ok, "GetBotTask: ok=%v err=%v", ok, err)
	if got.Status != state.TaskStatusRunning || got.DispatchSeq != 1 || got.RecoveryState != "" {
		t.Fatalf("non-serve loadWithRunner mutated task: status=%q dispatchSeq=%d recoveryState=%q", got.Status, got.DispatchSeq, got.RecoveryState)
	}
	rows, err := stCheck.ListRunningInFlightRuns()
	tbMust(t, err)
	if len(rows) != 1 || rows[0].RecoveryCount != 0 {
		t.Fatalf("non-serve loadWithRunner mutated inflight_runs: %+v", rows)
	}
}
