package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type taskUsageTestHarness struct {
	mu           sync.Mutex
	calls        int
	onFirstUsage chan struct{}
	releaseStep2 chan struct{}
	onSecondDone chan struct{}
	releaseTurn  chan struct{}
	compactMode  string // "reported" or "zero"
	gotWindow    int
}

func (h *taskUsageTestHarness) Kind() string                             { return "mock-task-usage" }
func (h *taskUsageTestHarness) Label() string                            { return "mock-task-usage" }
func (h *taskUsageTestHarness) Models(context.Context) ([]string, error) { return []string{"gemini-2.5-pro", "deepseek-chat"}, nil }
func (h *taskUsageTestHarness) Close()                                   {}
func (h *taskUsageTestHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	h.mu.Lock()
	h.calls++
	callIdx := h.calls
	h.gotWindow = opts.ContextWindowTokens
	mode := h.compactMode
	h.mu.Unlock()

	if opts.Prompt == "/compact" {
		if mode == "reported" {
			return &harness.TurnResult{
				BotID:     opts.Bot.ID,
				SessionID: "rt-task-1",
				Model:     opts.Bot.Model,
				Text:      "Session context compacted.",
				Usage: harness.Usage{
					ContextUsedTokens:   18000,
					ContextWindowTokens: 1000000,
				},
			}, nil
		}
		return &harness.TurnResult{
			BotID:     opts.Bot.ID,
			SessionID: "rt-task-1",
			Model:     opts.Bot.Model,
			Text:      "Session context compacted.",
			Usage: harness.Usage{
				InputTokens:         65000,
				ContextWindowTokens: 1000000,
			},
		}, nil
	}

	if callIdx == 1 {
		if opts.OnUsage != nil {
			opts.OnUsage(42000, 1000000)
		}
		if h.onFirstUsage != nil {
			close(h.onFirstUsage)
		}
		if h.releaseStep2 != nil {
			<-h.releaseStep2
		}
		if opts.OnUsage != nil {
			opts.OnUsage(68000, 1000000)
		}
		if h.onSecondDone != nil {
			close(h.onSecondDone)
		}
		if h.releaseTurn != nil {
			<-h.releaseTurn
		}
	}

	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "rt-task-1",
		Model:     opts.Bot.Model,
		Text:      "task completed",
		Usage: harness.Usage{
			ContextUsedTokens:   75000,
			ContextWindowTokens: 1000000,
			InputTokens:         75000,
			OutputTokens:        1200,
		},
	}, nil
}

func TestTaskLiveUsageStreamsAndHydratesContextWindow(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	mh := &taskUsageTestHarness{
		onFirstUsage: make(chan struct{}),
		releaseStep2: make(chan struct{}),
		onSecondDone: make(chan struct{}),
		releaseTurn:  make(chan struct{}),
		compactMode:  "reported",
	}
	reg := harness.NewRegistry()
	reg.Register(mh)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		Bots: []config.BotConfig{
			{
				ID:        "forge",
				Name:      "Forge",
				Workspace: filepath.Join(tmp, "workspaces", "forge"),
				Harness:   "mock-task-usage",
				Model:     "gemini-2.5-pro",
			},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	sub, evCh, _ := h.SubscribeSince(0, false)
	defer h.Unsubscribe(sub)

	spawned, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "forge",
		Kind:     state.TaskKindWorker,
		Title:    "sub-bot context ring test",
		Prompt:   "run analysis",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask failed: %v", err)
	}
	if spawned.ContextWindowTokens != 200000 {
		t.Fatalf("expected initial hydrated ContextWindowTokens=200000, got %d", spawned.ContextWindowTokens)
	}

	select {
	case <-mh.onFirstUsage:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first OnUsage")
	}

	// Verify live task_updated SSE event carries live lastContextTokens=42000 and effective 200K context window.
	var sawLiveUpdate bool
	deadline := time.Now().Add(3 * time.Second)
	for !sawLiveUpdate && time.Now().Before(deadline) {
		select {
		case ev := <-evCh:
			if ev.Type == "task_updated" {
				if tk, ok := ev.Payload.(state.BotTask); ok && tk.ID == spawned.ID && tk.LastContextTokens == 42000 {
					if tk.ContextWindowTokens != 200000 {
						t.Fatalf("expected live task_updated ContextWindowTokens=200000, got %d", tk.ContextWindowTokens)
					}
					if tk.LastContextWindowTokens != 1000000 {
						t.Fatalf("expected live task_updated LastContextWindowTokens=1000000, got %d", tk.LastContextWindowTokens)
					}
					sawLiveUpdate = true
				}
			}
		case <-time.After(20 * time.Millisecond):
		}
	}
	if !sawLiveUpdate {
		t.Fatal("expected SSE task_updated event with live LastContextTokens=42000")
	}

	// Trigger second usage update within 500ms throttle window; GetTask & ListTasks must still reflect 68000 immediately.
	close(mh.releaseStep2)
	select {
	case <-mh.onSecondDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for second OnUsage")
	}

	midTask, err := h.GetTask(spawned.ID)
	if err != nil {
		t.Fatalf("GetTask mid-turn failed: %v", err)
	}
	if midTask.LastContextTokens != 68000 || midTask.ContextWindowTokens != 200000 {
		t.Fatalf("expected mid-turn GetTask lastContextTokens=68000 contextWindowTokens=200000, got %d / %d", midTask.LastContextTokens, midTask.ContextWindowTokens)
	}
	midList, err := h.ListTasks("forge", state.TaskListFilter{Limit: 10})
	if err != nil || len(midList) == 0 {
		t.Fatalf("ListTasks mid-turn failed: %v %+v", err, midList)
	}
	if midList[0].LastContextTokens != 68000 || midList[0].ContextWindowTokens != 200000 {
		t.Fatalf("expected mid-turn ListTasks lastContextTokens=68000 contextWindowTokens=200000, got %d / %d", midList[0].LastContextTokens, midList[0].ContextWindowTokens)
	}

	// Release turn completion and verify final persisted state & task_completed SSE payload.
	close(mh.releaseTurn)
	var sawCompleted bool
	deadline = time.Now().Add(3 * time.Second)
	for !sawCompleted && time.Now().Before(deadline) {
		select {
		case ev := <-evCh:
			if ev.Type == "task_completed" {
				if tk, ok := ev.Payload.(state.BotTask); ok && tk.ID == spawned.ID {
					if tk.LastContextTokens != 75000 || tk.ContextWindowTokens != 200000 {
						t.Fatalf("expected task_completed lastContextTokens=75000 contextWindowTokens=200000, got %d / %d", tk.LastContextTokens, tk.ContextWindowTokens)
					}
					sawCompleted = true
				}
			}
		case <-time.After(20 * time.Millisecond):
		}
	}
	if !sawCompleted {
		t.Fatal("expected SSE task_completed event with final context usage")
	}

	mh.mu.Lock()
	gotWindow := mh.gotWindow
	mh.mu.Unlock()
	if gotWindow != 200000 {
		t.Fatalf("expected task turn RunOptions.ContextWindowTokens=200000, got %d", gotWindow)
	}

	// Send /compact with reported ContextUsedTokens=18000.
	if _, err := h.SendToTask(context.Background(), spawned.ID, "/compact"); err != nil {
		t.Fatalf("SendToTask(/compact) failed: %v", err)
	}
	waitForCondition(t, 3*time.Second, func() bool {
		tk, gErr := h.GetTask(spawned.ID)
		return gErr == nil && tk.Status == state.TaskStatusCompleted && tk.LastContextTokens == 18000
	}, "task compact with reported tokens")

	// Send /compact without ContextUsedTokens -> must clear stale LastContextTokens to 0.
	mh.mu.Lock()
	mh.compactMode = "zero"
	mh.mu.Unlock()
	if _, err := h.SendToTask(context.Background(), spawned.ID, "/compact"); err != nil {
		t.Fatalf("second SendToTask(/compact) failed: %v", err)
	}
	waitForCondition(t, 3*time.Second, func() bool {
		tk, gErr := h.GetTask(spawned.ID)
		return gErr == nil && tk.Status == state.TaskStatusCompleted && tk.LastContextTokens == 0
	}, "task compact clearing stale tokens")
}

func TestHydrateTaskContextWindowRespectsModelCatalogAndBudgetCap(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&taskUsageTestHarness{})
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "state", "hub.db"),
		SessionContext: &config.SessionContextConfig{ContextWindowTokens: 400000},
		Bots: []config.BotConfig{
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "workspaces", "forge"), Harness: "mock-task-usage", Model: "gemini-2.5-pro"},
		},
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()

	// Gemini (1M model window) capped by 400K budget => 400K.
	tGemini := state.BotTask{ID: "tsk_gem", BotID: "forge", Model: "gemini-2.5-pro"}
	h.hydrateTaskContextWindow(&tGemini)
	if tGemini.ContextWindowTokens != 400000 {
		t.Fatalf("expected gemini window capped at 400000, got %d", tGemini.ContextWindowTokens)
	}

	// DeepSeek (128K model window) < 400K budget => 128K.
	tDeepSeek := state.BotTask{ID: "tsk_ds", BotID: "forge", Model: "deepseek-chat"}
	h.hydrateTaskContextWindow(&tDeepSeek)
	if tDeepSeek.ContextWindowTokens != 128000 {
		t.Fatalf("expected deepseek window 128000, got %d", tDeepSeek.ContextWindowTokens)
	}
}
