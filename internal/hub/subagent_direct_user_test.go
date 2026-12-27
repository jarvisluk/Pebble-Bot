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

type directUserTestHarness struct {
	kind  string
	onRun func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error)
}

func (h *directUserTestHarness) Kind() string                           { return h.kind }
func (h *directUserTestHarness) Label() string                          { return h.kind }
func (h *directUserTestHarness) Models(context.Context) ([]string, error) { return []string{"test-model"}, nil }
func (h *directUserTestHarness) Close()                                 {}
func (h *directUserTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if h.onRun != nil {
		return h.onRun(ctx, opts)
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_direct_test", Text: "ok"}, nil
}

func newDirectUserTestHub(t *testing.T, th *directUserTestHarness) (*Hub, *state.Store) {
	t.Helper()
	tmp := t.TempDir()
	store := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t)
	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		ConfigPath:     filepath.Join(tmp, "config.json"),
		DefaultHarness: th.kind,
		DefaultModel:   "test-model",
		Bots: []config.BotConfig{{
			ID:             "slate",
			Name:           "Slate",
			Workspace:      filepath.Join(tmp, "workspaces", "slate"),
			Harness:        th.kind,
			Model:          "test-model",
			PermissionMode: config.PermissionModeAuto,
		}},
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(h.Close)
	return h, store
}

func TestSubagentCardRoutesDirectlyToTaskBypassingBusyMainBot(t *testing.T) {
	t.Parallel()
	mainStarted := make(chan struct{}, 1)
	mainRelease := make(chan struct{})
	cardCreated := make(chan string, 1)
	subResumed := make(chan string, 1)

	var hRef *Hub
	var onceMain sync.Once
	var subTurns int
	var mu sync.Mutex

	th := &directUserTestHarness{kind: "direct-card-test"}
	th.onRun = func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		taskID := strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"])
		if taskID == "" {
			if strings.Contains(opts.Prompt, "hold-main-busy") {
				onceMain.Do(func() { mainStarted <- struct{}{} })
				select {
				case <-mainRelease:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_main", Text: "main finished"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_main", Text: "main ack"}, nil
		}
		mu.Lock()
		subTurns++
		turn := subTurns
		mu.Unlock()
		if turn == 1 {
			msg, err := hRef.CreateChatCard("slate", ChatCardCreateRequest{
				Kind:        "choice",
				Title:       "Select Bitget account",
				Description: "Which account should I inspect?",
				TaskID:      taskID,
				Options: []state.ChatCardOption{
					{ID: "demo", Label: "Demo Account"},
					{ID: "live", Label: "Live Account"},
				},
				Actions: []state.ChatCardAction{
					{ID: "confirm", Label: "Continue", Style: "primary", Kind: "confirm"},
				},
			})
			if err != nil {
				return nil, err
			}
			cardCreated <- msg.Card.ID
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_sub", Text: "waiting for user choice"}, nil
		}
		subResumed <- opts.Prompt
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_sub", Text: "inspected demo account"}, nil
	}

	h, _ := newDirectUserTestHub(t, th)
	hRef = h

	mainDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "slate", "hold-main-busy", SendOptions{Source: "user"})
		mainDone <- err
	}()
	select {
	case <-mainStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for main bot lane to become busy")
	}

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "slate",
		Kind:     state.TaskKindDesktop,
		Title:    "Browser: Bitget",
		Prompt:   "check bitget positions",
		Delivery: state.TaskDeliverySilent,
	})
	if err != nil {
		t.Fatalf("SpawnTask failed: %v", err)
	}

	var cardID string
	select {
	case cardID = <-cardCreated:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for subagent to send card")
	}

	waitCondition(t, 3*time.Second, "task enters waiting_question", func() bool {
		cur, gerr := h.GetTask(tk.ID)
		return gerr == nil && cur.Status == state.TaskStatusWaitingQuestion
	})

	res, err := h.RespondChatCard(context.Background(), cardID, ChatCardRespondRequest{
		ActionID:       "confirm",
		SelectedOption: "demo",
	})
	if err != nil {
		t.Fatalf("RespondChatCard failed: %v", err)
	}
	if !res.WokeTask || res.WokeBot {
		t.Fatalf("expected WokeTask=true WokeBot=false, got WokeTask=%v WokeBot=%v", res.WokeTask, res.WokeBot)
	}
	if res.Message.Card == nil || res.Message.Card.TaskID != tk.ID || res.Message.Card.TaskTitle != "Browser: Bitget" {
		t.Fatalf("expected task attribution on card, got %+v", res.Message.Card)
	}

	select {
	case resumedPrompt := <-subResumed:
		if !strings.Contains(resumedPrompt, "Demo Account") {
			t.Fatalf("expected resumed subagent prompt to include selected option, got:\n%s", resumedPrompt)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for subagent to resume directly from card response while main bot is busy")
	}

	waitCondition(t, 3*time.Second, "subagent completes while main bot is still busy", func() bool {
		cur, gerr := h.GetTask(tk.ID)
		return gerr == nil && cur.Status == state.TaskStatusCompleted
	})

	close(mainRelease)
	if err := <-mainDone; err != nil {
		t.Fatalf("main bot turn failed: %v", err)
	}
}

func TestDeliverTaskResultSurfacesDirectlyWhenMainBotBusy(t *testing.T) {
	t.Parallel()
	mainStarted := make(chan struct{}, 1)
	mainRelease := make(chan struct{})
	wakePromptCh := make(chan string, 1)

	th := &directUserTestHarness{kind: "direct-busy-receipt"}
	th.onRun = func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		taskID := strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"])
		if taskID != "" {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_sub", Text: "Bitget demo position: 0 open orders"}, nil
		}
		if strings.Contains(opts.Prompt, "hold-main-busy") {
			mainStarted <- struct{}{}
			select {
			case <-mainRelease:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_main", Text: "main done"}, nil
		}
		wakePromptCh <- opts.Prompt
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_main", Text: "coordinator ack"}, nil
	}

	h, store := newDirectUserTestHub(t, th)
	h.setTaskWakeCoalesceWindow(20 * time.Millisecond)

	mainDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "slate", "hold-main-busy", SendOptions{Source: "user"})
		mainDone <- err
	}()
	select {
	case <-mainStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for main bot lane to become busy")
	}

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "slate",
		Kind:     state.TaskKindDesktop,
		Title:    "Browser: Bitget",
		Prompt:   "check bitget",
		Delivery: state.TaskDeliveryWake,
	})
	if err != nil {
		t.Fatalf("SpawnTask failed: %v", err)
	}

	waitCondition(t, 3*time.Second, "direct task receipt surfaced while main bot busy", func() bool {
		msgs, merr := store.ListMessages("slate", 20)
		if merr != nil {
			return false
		}
		for _, m := range msgs {
			if m.Role == "assistant" && m.From == "task:Browser: Bitget" && strings.Contains(m.Text, "Bitget demo position: 0 open orders") {
				return true
			}
		}
		return false
	})

	waitCondition(t, 3*time.Second, "persisted stage card subtitle synced to completed", func() bool {
		msgs, merr := store.ListMessages("slate", 20)
		if merr != nil {
			return false
		}
		for _, m := range msgs {
			if m.Role == "stage" && m.Stage != nil && m.Stage.TaskID == tk.ID {
				return m.Stage.Subtitle == state.TaskStatusCompleted
			}
		}
		return false
	})

	close(mainRelease)
	if err := <-mainDone; err != nil {
		t.Fatalf("main bot turn failed: %v", err)
	}
	select {
	case wp := <-wakePromptCh:
		if !strings.Contains(wp, "already surfaced directly to the user") {
			t.Fatalf("expected coordinator wake prompt to note direct surfacing, got:\n%s", wp)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for coordinator wake after main bot released")
	}
}

func TestDeliverTaskResultWakeFailedOrCancelledSkipsDirectBubbleWhenMainBotBusy(t *testing.T) {
	t.Parallel()
	mainStarted := make(chan struct{}, 1)
	mainRelease := make(chan struct{})
	wakePromptCh := make(chan string, 4)

	th := &directUserTestHarness{kind: "direct-busy-fail-no-bubble"}
	th.onRun = func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		taskID := strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"])
		if taskID != "" {
			return nil, errors.New("start agy: working directory \"/missing\" does not exist")
		}
		if strings.Contains(opts.Prompt, "hold-main-busy") {
			mainStarted <- struct{}{}
			select {
			case <-mainRelease:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_main", Text: "main done"}, nil
		}
		wakePromptCh <- opts.Prompt
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_main", Text: "coordinator handled failure"}, nil
	}

	h, store := newDirectUserTestHub(t, th)
	h.setTaskWakeCoalesceWindow(20 * time.Millisecond)

	mainDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "slate", "hold-main-busy", SendOptions{Source: "user"})
		mainDone <- err
	}()
	select {
	case <-mainStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for main bot lane to become busy")
	}

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "slate",
		Kind:     state.TaskKindWorker,
		Title:    "Remote Audit",
		Prompt:   "run audit",
		Delivery: state.TaskDeliveryWake,
	})
	if err != nil {
		t.Fatalf("SpawnTask failed: %v", err)
	}

	waitCondition(t, 3*time.Second, "failed task reaches terminal state", func() bool {
		cur, gerr := h.GetTask(tk.ID)
		return gerr == nil && cur.Status == state.TaskStatusFailed
	})

	// Also verify cancelled delivery=wake while busy does not emit a direct assistant bubble.
	h.deliverTaskResult(state.BotTask{
		ID:       "tsk_busy_cancel",
		BotID:    "slate",
		Kind:     state.TaskKindWorker,
		Title:    "Cancelled Audit",
		Status:   state.TaskStatusCancelled,
		Delivery: state.TaskDeliveryWake,
		Error:    "cancelled by user",
	}, 0)

	msgs, err := store.ListMessages("slate", 50)
	if err != nil {
		t.Fatalf("ListMessages failed: %v", err)
	}
	for _, m := range msgs {
		if m.Role == "assistant" && (strings.HasPrefix(m.From, "task:") || strings.HasPrefix(m.Text, "Task failed:") || strings.HasPrefix(m.Text, "Task cancelled:")) {
			t.Fatalf("delivery=wake failed/cancelled task must not emit direct assistant bubble while busy, got: %+v", m)
		}
	}

	close(mainRelease)
	if err := <-mainDone; err != nil {
		t.Fatalf("main bot turn failed: %v", err)
	}

	select {
	case wp := <-wakePromptCh:
		if !strings.Contains(wp, "[Task failed: Remote Audit") {
			t.Fatalf("expected coordinator wake prompt to include failed task summary, got:\n%s", wp)
		}
		if strings.Contains(wp, "already surfaced directly to the user") {
			t.Fatalf("failed task wake prompt must not claim raw result was surfaced directly, got:\n%s", wp)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for coordinator wake after main bot released")
	}
}
