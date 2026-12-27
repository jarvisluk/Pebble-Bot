package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"fmt"
	"path/filepath"
	"testing"
)

func newFrozenPromptTestHub(t *testing.T) *Hub {
	t.Helper()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	if err != nil {
		t.Fatalf("NewMessageStore: %v", err)
	}
	reg := harness.NewRegistry()
	reg.Register(&fakeHarness{})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots: []config.BotConfig{{
			ID:        "assistant",
			Name:      "Assistant",
			Workspace: filepath.Join(tmp, "workspaces", "assistant"),
			Harness:   "fake",
		}},
	}
	h := New(cfg, store, msgStore, reg)
	t.Cleanup(func() { h.Close() })
	return h
}

func TestFrozenTaskSysPromptRestoresSubagentContractFlag(t *testing.T) {
	h := newFrozenPromptTestHub(t)

	const (
		taskID    = "task-frozen-1"
		harnessID = "fake"
		sessID    = "sess-1"
		sysPrompt = "## Subagent Contract\nStay scoped."
	)

	h.tasksMu.Lock()
	h.setTaskFrozenSysPromptLocked(taskID, frozenTaskSysPrompt{
		harness:                  harnessID,
		runtimeSessionID:         "",
		sysPromptAppend:          sysPrompt,
		subagentContractIncluded: true,
	})
	h.tasksMu.Unlock()

	var (
		gotPrompt                string
		reusedFrozen             bool
		subagentContractIncluded bool
	)
	h.tasksMu.Lock()
	if st := h.getTaskStateLocked(taskID); st != nil && st.frozenSysPrompt != nil {
		frozen := st.frozenSysPrompt
		if frozen.harness == harnessID && sessID != "" && (frozen.runtimeSessionID == "" || frozen.runtimeSessionID == sessID) {
			if frozen.runtimeSessionID == "" {
				frozen.runtimeSessionID = sessID
			}
			gotPrompt = frozen.sysPromptAppend
			subagentContractIncluded = frozen.subagentContractIncluded
			reusedFrozen = true
		}
	}
	var stored frozenTaskSysPrompt
	if st := h.getTaskStateLocked(taskID); st != nil && st.frozenSysPrompt != nil {
		stored = *st.frozenSysPrompt
	}
	h.tasksMu.Unlock()

	if !reusedFrozen {
		t.Fatal("expected cache hit on frozen task system prompt")
	}
	if !subagentContractIncluded {
		t.Fatal("expected subagentContractIncluded=true to be restored on cache hit")
	}
	if gotPrompt != sysPrompt {
		t.Fatalf("sysPromptAppend changed: got %q want %q", gotPrompt, sysPrompt)
	}
	if stored.runtimeSessionID != sessID || !stored.subagentContractIncluded || stored.sysPromptAppend != sysPrompt {
		t.Fatalf("stored frozen entry mismatch: %+v", stored)
	}
}

func TestTaskFrozenSysPromptRetainedOnNonTerminalAndEvictedOnTerminal(t *testing.T) {
	h := newFrozenPromptTestHub(t)

	createTaskWithStatus := func(status string) state.BotTask {
		t.Helper()
		task, err := h.store.CreateBotTask(state.BotTask{
			BotID:   "assistant",
			Kind:    state.TaskKindWorker,
			Title:   "test-" + string(status),
			Prompt:  "hello",
			Status:  status,
			Harness: "fake",
		})
		if err != nil {
			t.Fatalf("CreateBotTask(%s): %v", status, err)
		}
		return task
	}

	seedFrozen := func(taskID string) {
		h.tasksMu.Lock()
		h.setTaskFrozenSysPromptLocked(taskID, frozenTaskSysPrompt{
			harness:                  "fake",
			runtimeSessionID:         "sess-" + taskID,
			sysPromptAppend:          "prompt-" + taskID,
			subagentContractIncluded: true,
		})
		h.tasksMu.Unlock()
	}

	hasFrozen := func(taskID string) bool {
		h.tasksMu.Lock()
		defer h.tasksMu.Unlock()
		st := h.getTaskStateLocked(taskID)
		return st != nil && st.frozenSysPrompt != nil
	}

	// Completed, Waiting, and PausedQuota must retain frozen prompt so follow-up
	// turns resuming the same runtimeSessionID preserve byte-identical prefixes.
	for _, st := range []string{state.TaskStatusCompleted, state.TaskStatusWaiting, state.TaskStatusPausedQuota} {
		task := createTaskWithStatus(st)
		seedFrozen(task.ID)
		run := &activeTaskRun{done: make(chan struct{})}
		h.tasksMu.Lock()
		h.taskStateLocked(task.ID).run = run
		h.tasksMu.Unlock()

		h.tasksMu.Lock()
		h.clearTaskRunLocked(task.ID, run)
		h.tasksMu.Unlock()
		cancelled := false
		if cur, ok, _ := h.store.GetBotTask(task.ID); ok {
			cancelled = cur.Status == state.TaskStatusCancelled
		}
		if cancelled {
			h.tasksMu.Lock()
			if h.activeTaskRunLocked(task.ID) == nil {
				h.deleteTaskFrozenSysPromptLocked(task.ID)
			}
			h.tasksMu.Unlock()
		}
		if !hasFrozen(task.ID) {
			t.Fatalf("expected frozen prompt to be retained for status %s", st)
		}
	}

	// cancelTask with no active run must evict immediately.
	orphanTask := createTaskWithStatus(state.TaskStatusWaiting)
	seedFrozen(orphanTask.ID)
	if _, err := h.cancelTask(orphanTask.ID, true); err != nil {
		t.Fatalf("cancelTask(orphan): %v", err)
	}
	if hasFrozen(orphanTask.ID) {
		t.Fatal("expected cancelTask with activeRun == nil to evict frozen prompt")
	}

	// cancelTask with an active run must NOT evict while active run exists.
	activeTask := createTaskWithStatus(state.TaskStatusRunning)
	seedFrozen(activeTask.ID)
	activeRun := &activeTaskRun{done: make(chan struct{})}
	h.tasksMu.Lock()
	h.taskStateLocked(activeTask.ID).run = activeRun
	h.tasksMu.Unlock()
	if _, err := h.cancelTask(activeTask.ID, true); err != nil {
		t.Fatalf("cancelTask(active): %v", err)
	}
	if !hasFrozen(activeTask.ID) {
		t.Fatal("expected active entry in h.tasks to protect frozen prompt during cancelTask")
	}

	// Once active run is removed and task is terminal, eviction removes it.
	h.tasksMu.Lock()
	h.clearTaskRunLocked(activeTask.ID, activeRun)
	if cur, ok, _ := h.store.GetBotTask(activeTask.ID); ok && state.IsTaskTerminalStatus(cur.Status) {
		if h.activeTaskRunLocked(activeTask.ID) == nil {
			h.deleteTaskFrozenSysPromptLocked(activeTask.ID)
		}
	}
	h.tasksMu.Unlock()
	if hasFrozen(activeTask.ID) {
		t.Fatal("expected frozen prompt to be evicted once active run exits on terminal status")
	}
}

func TestTaskFrozenSysPromptEvictionBounded(t *testing.T) {
	h := newFrozenPromptTestHub(t)

	h.tasksMu.Lock()
	const activeID = "task-active-protected"
	h.taskStateLocked(activeID).run = &activeTaskRun{done: make(chan struct{})}
	h.setTaskFrozenSysPromptLocked(activeID, frozenTaskSysPrompt{
		harness:                  "fake",
		runtimeSessionID:         "sess-active",
		sysPromptAppend:          "active-prompt",
		subagentContractIncluded: true,
	})
	for i := 0; i < maxTaskFrozenSysPrompts+10; i++ {
		id := fmt.Sprintf("orphan-%d", i)
		st := h.taskStateLocked(id)
		cp := frozenTaskSysPrompt{
			harness:         "fake",
			sysPromptAppend: "orphan-prompt",
		}
		st.frozenSysPrompt = &cp
		h.frozenSysPromptCount++
	}
	const keepID = "task-new-insert"
	h.pruneTaskFrozenSysPromptsLocked(keepID)
	gotLen := h.frozenSysPromptCount
	activeSt := h.getTaskStateLocked(activeID)
	activeRetained := activeSt != nil && activeSt.frozenSysPrompt != nil
	h.tasksMu.Unlock()

	if gotLen >= maxTaskFrozenSysPrompts {
		t.Fatalf("expected pruned frozenSysPromptCount < %d, got %d", maxTaskFrozenSysPrompts, gotLen)
	}
	if !activeRetained {
		t.Fatal("expected active task entry in h.tasks to be retained during pruning")
	}
}
