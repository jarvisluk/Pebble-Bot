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

func TestDeliverTaskResultQueuesSilentlyWhenMainBotBusy(t *testing.T) {
	t.Parallel()
	mainStarted := make(chan struct{}, 1)
	mainRelease := make(chan struct{})
	wakePromptCh := make(chan string, 1)
	const rawWorkerReport = "Bitget demo position: 0 open orders (raw detailed report)"

	th := &directUserTestHarness{kind: "direct-busy-silent-queue"}
	th.onRun = func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		taskID := strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"])
		if taskID != "" {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_sub", Text: rawWorkerReport}, nil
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

	waitCondition(t, 3*time.Second, "wake queued silently on busy main bot", func() bool {
		statuses, serr := h.Status("slate")
		return serr == nil && len(statuses) == 1 && statuses[0].Queued >= 1
	})

	// Task record must still preserve full raw output for on-demand inspection.
	finishedTask, err := h.GetTask(tk.ID)
	if err != nil {
		t.Fatalf("GetTask failed: %v", err)
	}
	if finishedTask.Output != rawWorkerReport {
		t.Fatalf("expected task record to retain full raw output %q, got %q", rawWorkerReport, finishedTask.Output)
	}

	// Main chat timeline must NOT dump raw task output or premature stuck notices while main turn is running normally.
	msgs, err := store.ListMessages("slate", 50)
	if err != nil {
		t.Fatalf("ListMessages failed: %v", err)
	}
	for _, m := range msgs {
		if m.Role == "assistant" && (strings.HasPrefix(m.From, "task:") || strings.Contains(m.Text, rawWorkerReport)) {
			t.Fatalf("busy main bot must NOT dump raw task output into chat, got: %+v", m)
		}
		if m.Role == "system" && strings.Contains(m.Text, "Background task") {
			t.Fatalf("normal busy turn must NOT emit stuck notice prematurely, got: %+v", m)
		}
	}

	close(mainRelease)
	if err := <-mainDone; err != nil {
		t.Fatalf("main bot turn failed: %v", err)
	}
	select {
	case wp := <-wakePromptCh:
		if !strings.Contains(wp, rawWorkerReport) {
			t.Fatalf("expected coordinator wake prompt to include task output for digestion, got:\n%s", wp)
		}
		if strings.Contains(wp, "already surfaced directly to the user") {
			t.Fatalf("coordinator wake prompt must not claim raw output was surfaced directly, got:\n%s", wp)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for coordinator wake after main bot released")
	}
}

func TestDeliverTaskResultStuckMainBotEmitsLightweightNoticeWithoutRawOutput(t *testing.T) {
	t.Parallel()
	mainStarted := make(chan struct{}, 1)
	mainRelease := make(chan struct{})
	wakePromptCh := make(chan string, 1)
	const rawWorkerReport = "VERY LONG RAW DIAGNOSTIC REPORT THAT MUST NEVER FLOOD CHAT"

	th := &directUserTestHarness{kind: "direct-busy-stuck-notice"}
	th.onRun = func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		taskID := strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"])
		if taskID != "" {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_sub", Text: rawWorkerReport}, nil
		}
		if strings.Contains(opts.Prompt, "hold-main-stuck") {
			mainStarted <- struct{}{}
			select {
			case <-mainRelease:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_main", Text: "main recovered"}, nil
		}
		wakePromptCh <- opts.Prompt
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_main", Text: "coordinator summary"}, nil
	}

	h, store := newDirectUserTestHub(t, th)
	h.setTaskWakeCoalesceWindow(20 * time.Millisecond)
	h.setTaskWakeStuckNoticeDelay(120 * time.Millisecond)

	mainDone := make(chan error, 1)
	go func() {
		_, err := h.Send(context.Background(), "slate", "hold-main-stuck", SendOptions{Source: "user"})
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
		Title:    "Log Audit",
		Prompt:   "audit logs",
		Delivery: state.TaskDeliveryWake,
	})
	if err != nil {
		t.Fatalf("SpawnTask failed: %v", err)
	}

	waitCondition(t, 3*time.Second, "lightweight system notice emitted when main bot remains stuck", func() bool {
		msgs, merr := store.ListMessages("slate", 50)
		if merr != nil {
			return false
		}
		for _, m := range msgs {
			if m.Role == "system" && m.From == "system" && strings.Contains(m.Text, "Log Audit") && m.Stage != nil && m.Stage.TaskID == tk.ID {
				return true
			}
		}
		return false
	})

	msgs, err := store.ListMessages("slate", 50)
	if err != nil {
		t.Fatalf("ListMessages failed: %v", err)
	}
	noticeCount := 0
	for _, m := range msgs {
		if strings.Contains(m.Text, rawWorkerReport) {
			t.Fatalf("stuck fallback must NEVER dump raw task output into chat, got: %+v", m)
		}
		if m.Role == "system" && m.From == "system" && strings.Contains(m.Text, "Log Audit") {
			noticeCount++
		}
	}
	if noticeCount != 1 {
		t.Fatalf("expected exactly 1 lightweight notice, got %d", noticeCount)
	}

	close(mainRelease)
	if err := <-mainDone; err != nil {
		t.Fatalf("main bot turn failed: %v", err)
	}
	select {
	case wp := <-wakePromptCh:
		if !strings.Contains(wp, rawWorkerReport) {
			t.Fatalf("expected coordinator wake to still deliver after main bot recovers, got:\n%s", wp)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for coordinator wake after main bot recovered")
	}
}

func TestDeliverTaskResultWakeFailureEmitsSingleLightweightNoticeWithoutRawOutput(t *testing.T) {
	t.Parallel()
	const rawWorkerReport = "RAW WORKER REPORT ON WAKE FAILURE"

	th := &directUserTestHarness{kind: "direct-wake-fail-notice"}
	th.onRun = func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		taskID := strings.TrimSpace(opts.ExtraEnv["PEBBLE_TASK_ID"])
		if taskID != "" {
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "sess_sub", Text: rawWorkerReport}, nil
		}
		return nil, errors.New("main harness crashed")
	}

	h, store := newDirectUserTestHub(t, th)
	h.setTaskWakeCoalesceWindow(20 * time.Millisecond)
	h.setTaskWakeStuckNoticeDelay(5 * time.Second)

	tk, err := h.SpawnTask(context.Background(), TaskSpawnRequest{
		BotID:    "slate",
		Kind:     state.TaskKindWorker,
		Title:    "Nightly Check",
		Prompt:   "run check",
		Delivery: state.TaskDeliveryWake,
	})
	if err != nil {
		t.Fatalf("SpawnTask failed: %v", err)
	}

	waitCondition(t, 3*time.Second, "lightweight fallback notice emitted when coordinator wake fails", func() bool {
		msgs, merr := store.ListMessages("slate", 50)
		if merr != nil {
			return false
		}
		for _, m := range msgs {
			if m.Role == "system" && m.From == "system" && strings.Contains(m.Text, "Nightly Check") && m.Stage != nil && m.Stage.TaskID == tk.ID {
				return true
			}
		}
		return false
	})

	msgs, err := store.ListMessages("slate", 50)
	if err != nil {
		t.Fatalf("ListMessages failed: %v", err)
	}
	noticeCount := 0
	for _, m := range msgs {
		if strings.Contains(m.Text, rawWorkerReport) {
			t.Fatalf("wake failure fallback must NEVER dump raw task output into chat, got: %+v", m)
		}
		if m.Role == "system" && m.From == "system" && strings.Contains(m.Text, "Nightly Check") {
			noticeCount++
		}
	}
	if noticeCount != 1 {
		t.Fatalf("expected exactly 1 lightweight notice on wake failure, got %d", noticeCount)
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

	deadline := time.After(3 * time.Second)
	var seenFailed bool
	var prompts []string
	for !seenFailed {
		select {
		case wp := <-wakePromptCh:
			prompts = append(prompts, wp)
			if strings.Contains(wp, "already surfaced directly to the user") {
				t.Fatalf("failed task wake prompt must not claim raw result was surfaced directly, got:\n%s", wp)
			}
			if strings.Contains(wp, "[Task failed: Remote Audit") {
				seenFailed = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for failed task coordinator wake after main bot released; received=%v", prompts)
		}
	}
}
