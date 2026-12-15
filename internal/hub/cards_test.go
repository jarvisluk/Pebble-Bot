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

type cardTestFakeHarness struct {
	kind   string
	models []string
	gate   chan struct{}
	mu     sync.Mutex
	calls  []harness.RunOptions
}

func (f *cardTestFakeHarness) Kind() string  { return f.kind }
func (f *cardTestFakeHarness) Label() string { return f.kind }
func (f *cardTestFakeHarness) Models(context.Context) ([]string, error) {
	return append([]string(nil), f.models...), nil
}
func (f *cardTestFakeHarness) Close() {}
func (f *cardTestFakeHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, opts)
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &harness.TurnResult{
		BotID:     opts.Bot.ID,
		SessionID: "sess_card_test",
		Text:      "done",
	}, nil
}

func newCardTestHub(t *testing.T, models []string) (*Hub, *cardTestFakeHarness) {
	t.Helper()
	origDetect := detectHarnessFunc
	origAuth := detectHarnessAuthFunc
	detectHarnessFunc = func(kind string) (bool, string) { return true, "/usr/bin/" + kind }
	detectHarnessAuthFunc = func(ctx context.Context, kind string) (string, string) { return "ready", "" }
	t.Cleanup(func() {
		detectHarnessFunc = origDetect
		detectHarnessAuthFunc = origAuth
	})
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	fh := &cardTestFakeHarness{
		kind:   "agy",
		models: models,
	}
	reg := harness.NewRegistry()
	reg.Register(fh)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		ConfigPath:     filepath.Join(tmp, "config.json"),
		DefaultHarness: "agy",
		DefaultModel:   models[0],
		Bots: []config.BotConfig{
			{
				ID:        "slate",
				Name:      "Slate",
				Workspace: filepath.Join(tmp, "workspaces", "slate"),
				Harness:   "agy",
				Model:     models[0],
			},
		},
	}
	if _, err := config.SaveLocal(cfg); err != nil {
		t.Fatal(err)
	}
	h := New(cfg, store, nil, reg)
	t.Cleanup(h.Close)
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })
	return h, fh
}

func TestChatCardCreateValidationAndDesktopUnblock(t *testing.T) {
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	fh := &cardTestFakeHarness{
		kind:   "agy",
		models: []string{"gemini-pro", "gemini-flash"},
	}
	reg := harness.NewRegistry()
	reg.Register(fh)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		ConfigPath:     filepath.Join(tmp, "config.json"),
		DefaultHarness: "agy",
		DefaultModel:   "gemini-pro",
		Bots: []config.BotConfig{
			{
				ID:        "slate",
				Name:      "Slate",
				Workspace: filepath.Join(tmp, "workspaces", "slate"),
				Harness:   "agy",
				Model:     "gemini-pro",
			},
		},
	}
	if _, err := config.SaveLocal(cfg); err != nil {
		t.Fatal(err)
	}
	h := New(cfg, store, nil, reg)
	defer h.Close()
	h.Desktop().SetPhysicalIdleFunc(func() (time.Duration, bool) { return time.Minute, true })

	if _, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID: "slate",
		Mode:  DesktopTaskModeBrowser,
		Goal:  "check status page",
	}); !errors.Is(err, ErrDesktopModelNotConfigured) {
		t.Fatalf("expected ErrDesktopModelNotConfigured before card confirmation, got %v", err)
	}

	if _, err := h.CreateChatCard("missing", ChatCardCreateRequest{Title: "Hi"}); !errors.Is(err, ErrBotNotFound) {
		t.Fatalf("expected ErrBotNotFound, got %v", err)
	}
	if _, err := h.CreateChatCard("slate", ChatCardCreateRequest{Title: ""}); err == nil {
		t.Fatal("expected error on empty title")
	}
	if _, err := h.CreateChatCard("slate", ChatCardCreateRequest{
		Title: "Bad kind",
		Kind:  "unknown",
	}); err == nil {
		t.Fatal("expected error on invalid kind")
	}

	subID, sub := h.Subscribe()
	defer h.Unsubscribe(subID)

	msg, err := h.CreateChatCard("slate", ChatCardCreateRequest{
		Kind:        "config",
		Badge:       "Browser Submodel",
		Title:       "Select desktop worker model",
		Description: "Choose a lighter model for browser automation.",
		Fields: []state.ChatCardField{
			{Label: "Main Model", Value: "agy / gemini-pro", Mono: true},
		},
		Options: []state.ChatCardOption{
			{
				ID:      "opt-pro",
				Label:   "gemini-pro",
				Payload: map[string]any{"harness": "agy", "model": "gemini-pro"},
			},
			{
				ID:          "opt-flash",
				Label:       "gemini-flash",
				Description: "Fast & low-cost",
				Badge:       "Recommended",
				Payload:     map[string]any{"harness": "agy", "model": "gemini-flash"},
			},
		},
		Actions: []state.ChatCardAction{
			{ID: "cancel", Label: "Dismiss", Style: "secondary", Kind: "dismiss"},
			{ID: "confirm", Label: "Confirm & Enable", Style: "primary", Kind: "set_desktop_worker"},
		},
		ContinuePrompt: "Now retry checking the status page.",
	})
	if err != nil {
		t.Fatalf("CreateChatCard failed: %v", err)
	}
	if msg.Role != "card" || msg.Card == nil {
		t.Fatalf("expected role=card with Card payload, got %+v", msg)
	}
	if msg.ID != msg.Card.ID {
		t.Fatalf("expected msg.ID == msg.Card.ID, got %q != %q", msg.ID, msg.Card.ID)
	}
	if msg.Card.SelectedOption != "opt-pro" {
		t.Fatalf("expected default selectedOption opt-pro, got %q", msg.Card.SelectedOption)
	}

	res, err := h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{
		ActionID:       "confirm",
		SelectedOption: "opt-flash",
	})
	if err != nil {
		t.Fatalf("RespondChatCard failed: %v", err)
	}
	if res.Message.Card.Status != state.ChatCardStatusConfirmed {
		t.Fatalf("expected confirmed status, got %q", res.Message.Card.Status)
	}
	if res.Message.Card.SelectedOption != "opt-flash" {
		t.Fatalf("expected selectedOption opt-flash, got %q", res.Message.Card.SelectedOption)
	}
	if !strings.Contains(res.ResultSummary, "gemini-flash") {
		t.Fatalf("expected ResultSummary to mention gemini-flash, got %q", res.ResultSummary)
	}
	if !res.WokeBot {
		t.Fatal("expected WokeBot=true")
	}

	dh, dm := h.DesktopWorkerSnapshot()
	if dh != "agy" || dm != "gemini-flash" {
		t.Fatalf("expected desktop worker agy/gemini-flash, got %q/%q", dh, dm)
	}

	var sawUpdated bool
	deadline := time.After(2 * time.Second)
	for !sawUpdated {
		select {
		case ev := <-sub:
			if ev.Type == "message_updated" {
				if um, ok := ev.Payload.(state.ChatMessage); ok && um.ID == msg.ID && um.Card != nil && um.Card.Status == state.ChatCardStatusConfirmed {
					sawUpdated = true
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for message_updated event")
		}
	}

	wakeDeadline := time.After(2 * time.Second)
	for {
		fh.mu.Lock()
		nCalls := len(fh.calls)
		var lastPrompt string
		if nCalls > 0 {
			lastPrompt = fh.calls[nCalls-1].Prompt
		}
		fh.mu.Unlock()
		if nCalls > 0 && strings.Contains(lastPrompt, "Now retry checking the status page.") {
			break
		}
		select {
		case <-wakeDeadline:
			t.Fatal("timed out waiting for bot wakeup turn after card confirm")
		default:
			time.Sleep(15 * time.Millisecond)
		}
	}

	msgs, err := h.Messages("slate", 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if m.Role == "user" && strings.Contains(m.Text, "[Interactive Card Confirmed:") {
			t.Fatalf("card wakeup leaked as visible user message: %+v", m)
		}
	}

	if _, err := h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{
		ActionID: "confirm",
	}); !errors.Is(err, ErrCardAlreadyResolved) {
		t.Fatalf("expected ErrCardAlreadyResolved on duplicate click, got %v", err)
	}

	deskRes, err := h.RunDesktopTaskResult(context.Background(), DesktopTaskRequest{
		BotID: "slate",
		Mode:  DesktopTaskModeBrowser,
		Goal:  "check status page",
	})
	if err != nil {
		t.Fatalf("expected RunDesktopTaskResult to succeed after card confirm, got %v", err)
	}
	if deskRes.Turn == nil || deskRes.Turn.Model != "gemini-flash" || deskRes.Turn.Provider != "agy" {
		t.Fatalf("expected agy/gemini-flash turn, got %+v", deskRes.Turn)
	}
	fh.mu.Lock()
	lastCall := fh.calls[len(fh.calls)-1]
	fh.mu.Unlock()
	if lastCall.Bot.Harness != "agy" || lastCall.Bot.Model != "gemini-flash" {
		t.Fatalf("expected desktop worker call on agy/gemini-flash, got %s/%s", lastCall.Bot.Harness, lastCall.Bot.Model)
	}
}

func TestChatCardDismissAndFailedRetryAndModels(t *testing.T) {
	h, fh := newCardTestHub(t, []string{"gemini-pro", "gemini-flash"})

	dismissMsg, err := h.CreateChatCard("slate", ChatCardCreateRequest{
		Kind:  "confirm",
		Title: "Configure optional model",
		Actions: []state.ChatCardAction{
			{ID: "cancel", Label: "Skip", Kind: "dismiss"},
			{ID: "ok", Label: "OK", Kind: "confirm"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	dRes, err := h.RespondChatCard(context.Background(), dismissMsg.Card.ID, ChatCardRespondRequest{
		ActionID: "cancel",
	})
	if err != nil {
		t.Fatalf("dismiss failed: %v", err)
	}
	if dRes.Message.Card.Status != state.ChatCardStatusDismissed || dRes.WokeBot {
		t.Fatalf("expected dismissed with WokeBot=false, got status=%q woke=%v", dRes.Message.Card.Status, dRes.WokeBot)
	}
	time.Sleep(50 * time.Millisecond)
	fh.mu.Lock()
	if len(fh.calls) != 0 {
		fh.mu.Unlock()
		t.Fatalf("expected no bot wake calls after dismiss, got %d", len(fh.calls))
	}
	fh.mu.Unlock()

	failRetryMsg, err := h.CreateChatCard("slate", ChatCardCreateRequest{
		Kind:  "config",
		Title: "Pick desktop model",
		Options: []state.ChatCardOption{
			{
				ID:      "bad",
				Label:   "nonexistent-model",
				Payload: map[string]any{"harness": "agy", "model": "nonexistent-model"},
			},
			{
				ID:      "good",
				Label:   "gemini-flash",
				Payload: map[string]any{"harness": "agy", "model": "gemini-flash"},
			},
		},
		Actions: []state.ChatCardAction{
			{ID: "apply", Label: "Apply", Style: "primary", Kind: "set_desktop_worker"},
		},
		WakeOnResolve: boolPtr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.RespondChatCard(context.Background(), failRetryMsg.Card.ID, ChatCardRespondRequest{
		ActionID:       "apply",
		SelectedOption: "bad",
	}); err == nil {
		t.Fatal("expected error for invalid model option")
	}
	persistedFail, found, err := h.store.GetMessageByUID(failRetryMsg.ID)
	if err != nil || !found || persistedFail.Card.Status != state.ChatCardStatusFailed || persistedFail.Card.ErrorText == "" {
		t.Fatalf("expected failed persisted card with errorText, got found=%v card=%+v err=%v", found, persistedFail.Card, err)
	}

	retryRes, err := h.RespondChatCard(context.Background(), failRetryMsg.Card.ID, ChatCardRespondRequest{
		ActionID:       "apply",
		SelectedOption: "good",
	})
	if err != nil {
		t.Fatalf("expected retry to succeed, got %v", err)
	}
	if retryRes.Message.Card.Status != state.ChatCardStatusConfirmed || retryRes.Message.Card.ErrorText != "" {
		t.Fatalf("expected confirmed after retry without errorText, got %+v", retryRes.Message.Card)
	}

	botModelCard, err := h.CreateChatCard("slate", ChatCardCreateRequest{
		Kind:  "config",
		Title: "Switch Slate model",
		Actions: []state.ChatCardAction{
			{
				ID:      "apply",
				Label:   "Switch",
				Style:   "primary",
				Kind:    "update_bot_model",
				Payload: map[string]any{"harness": "agy", "model": "gemini-flash"},
			},
		},
		WakeOnResolve: boolPtr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	bmRes, err := h.RespondChatCard(context.Background(), botModelCard.Card.ID, ChatCardRespondRequest{ActionID: "apply"})
	if err != nil {
		t.Fatalf("update_bot_model failed: %v", err)
	}
	if bmRes.Message.Card.Status != state.ChatCardStatusConfirmed {
		t.Fatalf("expected confirmed, got %+v", bmRes.Message.Card)
	}
	bCfg, ok := h.GetBot("slate")
	if !ok || bCfg.Model != "gemini-flash" {
		t.Fatalf("expected slate model updated to gemini-flash, got ok=%v model=%q", ok, bCfg.Model)
	}

	defCard, err := h.CreateChatCard("slate", ChatCardCreateRequest{
		Kind:  "config",
		Title: "Update defaults",
		Actions: []state.ChatCardAction{
			{
				ID:    "apply",
				Label: "Save Defaults",
				Style: "primary",
				Kind:  "set_default_models",
				Payload: map[string]any{
					"defaultHarness": "agy",
					"defaultModel":   "gemini-flash",
					"defaultModels":  map[string]string{"agy": "gemini-flash"},
				},
			},
		},
		WakeOnResolve: boolPtr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.RespondChatCard(context.Background(), defCard.Card.ID, ChatCardRespondRequest{ActionID: "apply"}); err != nil {
		t.Fatalf("set_default_models failed: %v", err)
	}
	defMod, perMap := h.DefaultModelsSnapshot()
	if defMod != "gemini-flash" || perMap["agy"] != "gemini-flash" {
		t.Fatalf("expected defaults updated, got defaultModel=%q perHarness=%v", defMod, perMap)
	}
}

func boolPtr(v bool) *bool { return &v }

func TestChatCardConcurrentDoubleClickRejected(t *testing.T) {
	h, _ := newCardTestHub(t, []string{"gemini-pro", "gemini-flash"})
	msg, err := h.CreateChatCard("slate", ChatCardCreateRequest{
		Kind:  "confirm",
		Title: "Concurrent confirm test",
		Actions: []state.ChatCardAction{
			{ID: "confirm", Label: "Confirm", Style: "primary", Kind: "confirm"},
		},
		WakeOnResolve: boolPtr(false),
	})
	if err != nil {
		t.Fatal(err)
	}

	const workers = 6
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, rerr := h.RespondChatCard(context.Background(), msg.Card.ID, ChatCardRespondRequest{
				ActionID: "confirm",
			})
			errs <- rerr
		}()
	}
	close(start)
	wg.Wait()
	close(errs)

	successCount := 0
	alreadyCount := 0
	for rerr := range errs {
		if rerr == nil {
			successCount++
			continue
		}
		if errors.Is(rerr, ErrCardAlreadyResolved) {
			alreadyCount++
			continue
		}
		t.Fatalf("unexpected concurrent error: %v", rerr)
	}
	if successCount != 1 || alreadyCount != workers-1 {
		t.Fatalf("expected 1 success and %d ErrCardAlreadyResolved, got success=%d already=%d", workers-1, successCount, alreadyCount)
	}
}
