package push

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/state"
)

type selectiveErrorSender struct {
	mu           sync.Mutex
	reqs         []SendRequest
	failToken    string
	failErr      error
	failOnlyOnce bool
	failed       bool
}

func (s *selectiveErrorSender) Mode() string { return "direct" }

func (s *selectiveErrorSender) Send(_ context.Context, req SendRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, req)
	if req.Token == s.failToken && (!s.failOnlyOnce || !s.failed) {
		s.failed = true
		return s.failErr
	}
	return nil
}

func (s *selectiveErrorSender) list() []SendRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SendRequest, len(s.reqs))
	copy(out, s.reqs)
	return out
}

func TestManagerLiveActivityReuseDuringCooldownAndEndCleanup(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if err := store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-1",
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		PushToken:              "push-tok",
		LiveActivityStartToken: "start-tok",
		Enabled:                true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-unified"); err != nil {
		t.Fatal(err)
	}

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay = 0
	mgr.idleEndDelay = 2 * time.Minute
	defer mgr.Close()

	clock := time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }

	mgr.processEvent(rawEvent{
		Type:  "bot_status",
		BotID: "alpha",
		Payload: map[string]any{
			"id":     "alpha",
			"name":   "Alpha",
			"avatar": "pebble-1",
			"color":  "#d9774b",
			"busy":   true,
		},
	})
	mgr.processEvent(rawEvent{
		Type:  "message",
		BotID: "alpha",
		Payload: map[string]any{
			"botId": "alpha",
			"role":  "assistant",
			"text":  "Deployed build v2",
		},
	})
	clock = clock.Add(2 * time.Second)
	mgr.processEvent(rawEvent{
		Type:  "bot_status",
		BotID: "alpha",
		Payload: map[string]any{
			"id":     "alpha",
			"name":   "Alpha",
			"avatar": "pebble-1",
			"color":  "#d9774b",
			"busy":   false,
		},
	})

	reqs := sender.list()
	if len(reqs) != 2 {
		t.Fatalf("expected start-update + completed-update (not end yet), got %d: %+v", len(reqs), reqs)
	}
	completedPl, _ := reqs[1].Payload.(APNSPayload)
	if completedPl.APS.Event != "update" ||
		completedPl.APS.ContentState == nil ||
		completedPl.APS.ContentState.Phase != "completed" ||
		completedPl.APS.ContentState.Summary != "Deployed build v2" ||
		completedPl.APS.ContentState.BotID != "alpha" {
		t.Fatalf("expected reusable completed update, got %+v", completedPl.APS)
	}

	clock = clock.Add(10 * time.Second)
	mgr.processEvent(rawEvent{
		Type:  "bot_status",
		BotID: "beta",
		Payload: map[string]any{
			"id":     "beta",
			"name":   "Beta",
			"avatar": "pebble-3",
			"color":  "#5b8bb5",
			"busy":   true,
		},
	})
	reqs = sender.list()
	if len(reqs) != 3 {
		t.Fatalf("expected reuse update for beta, got %d requests", len(reqs))
	}
	if reqs[2].Token != "act-unified" {
		t.Fatalf("expected reused token act-unified, got %q", reqs[2].Token)
	}
	reusePl, _ := reqs[2].Payload.(APNSPayload)
	if reusePl.APS.Event != "update" ||
		reusePl.APS.ContentState == nil ||
		reusePl.APS.ContentState.Phase != "running" ||
		reusePl.APS.ContentState.BotID != "beta" ||
		reusePl.APS.ContentState.BotName != "Beta" ||
		reusePl.APS.ContentState.BotColor != "#5b8bb5" {
		t.Fatalf("expected in-place update with mutable beta identity, got %+v", reusePl.APS)
	}

	clock = clock.Add(3 * time.Second)
	mgr.processEvent(rawEvent{
		Type:  "bot_status",
		BotID: "beta",
		Payload: map[string]any{
			"id":   "beta",
			"name": "Beta",
			"busy": false,
		},
	})
	mgr.flushPendingBotActivityEnd(0)

	reqs = sender.list()
	if len(reqs) != 5 {
		t.Fatalf("expected completed update + debounced end, got %d requests", len(reqs))
	}
	endPl, _ := reqs[4].Payload.(APNSPayload)
	if endPl.APS.Event != "end" || endPl.APS.DismissalDate != clock.Unix() {
		t.Fatalf("expected immediate dismissal on debounced end, got %+v (clock=%d)", endPl.APS, clock.Unix())
	}
	dev, ok, err := store.GetPushDevice("iphone-1")
	if err != nil || !ok {
		t.Fatalf("GetPushDevice failed: ok=%v err=%v", ok, err)
	}
	if tok := dev.ActivityTokens[unifiedBotActivityKey]; tok != "" {
		t.Fatalf("expected unified activity token cleared after end, still got %q", tok)
	}
}

func TestManagerLiveActivityStartDebouncePreventsDuplicate(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	for _, dev := range []state.PushDevice{
		{
			DeviceID:               "iphone-fg",
			Platform:               "ios",
			Env:                    "sandbox",
			BundleID:               "local.pebble.mobile",
			LiveActivityStartToken: "start-fg",
			Enabled:                true,
		},
		{
			DeviceID:               "iphone-bg",
			Platform:               "ios",
			Env:                    "sandbox",
			BundleID:               "local.pebble.mobile",
			LiveActivityStartToken: "start-bg",
			Enabled:                true,
		},
	} {
		if err := store.UpsertPushDevice(dev); err != nil {
			t.Fatal(err)
		}
	}

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay = 10 * time.Second
	mgr.idleEndDelay = 2 * time.Minute
	defer mgr.Close()

	mgr.processEvent(rawEvent{
		Type:    "bot_status",
		BotID:   "alpha",
		Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": true},
	})
	if got := len(sender.list()); got != 0 {
		t.Fatalf("expected no immediate push-to-start during debounce window, got %d", got)
	}

	if err := store.SetPushActivityToken("iphone-fg", unifiedBotActivityKey, "fg-local-tok"); err != nil {
		t.Fatal(err)
	}
	mgr.OnActivityTokenRegistered("iphone-fg", unifiedBotActivityKey, "fg-local-tok")

	mgr.flushPendingBotActivityStart(0)

	reqs := sender.list()
	if len(reqs) != 1 || reqs[0].Token != "start-bg" {
		t.Fatalf("expected push-to-start only for background device without token, got %+v", reqs)
	}

	mgr.processEvent(rawEvent{
		Type:    "bot_status",
		BotID:   "alpha",
		Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": false},
	})
	mgr.flushPendingBotActivityEnd(0)

	beforeQuick := len(sender.list())
	if err := store.SetPushActivityToken("iphone-bg", unifiedBotActivityKey, ""); err != nil {
		t.Fatal(err)
	}
	mgr.processEvent(rawEvent{
		Type:    "bot_status",
		BotID:   "alpha",
		Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": true},
	})
	mgr.processEvent(rawEvent{
		Type:    "bot_status",
		BotID:   "alpha",
		Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": false},
	})
	mgr.flushPendingBotActivityStart(0)
	if got := len(sender.list()) - beforeQuick; got != 0 {
		t.Fatalf("expected zero push-to-start for turn that finished before debounce elapsed, got %d", got)
	}
}

func TestManagerLiveActivityMultiBotConcurrentAndApprovalOrdering(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if err := store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-1",
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		PushToken:              "push-tok",
		LiveActivityStartToken: "start-tok",
		Enabled:                true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-unified"); err != nil {
		t.Fatal(err)
	}

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay = 0
	mgr.idleEndDelay = 2 * time.Minute
	defer mgr.Close()

	clock := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }

	mgr.processEvent(rawEvent{
		Type:    "bot_status",
		BotID:   "alpha",
		Payload: map[string]any{"id": "alpha", "name": "Alpha", "color": "#d9774b", "busy": true},
	})
	clock = clock.Add(5 * time.Second)
	mgr.processEvent(rawEvent{
		Type:    "bot_status",
		BotID:   "beta",
		Payload: map[string]any{"id": "beta", "name": "Beta", "color": "#5b8bb5", "busy": true},
	})

	reqs := sender.list()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 updates on unified token, got %d", len(reqs))
	}
	multiPl, _ := reqs[1].Payload.(APNSPayload)
	cs := multiPl.APS.ContentState
	if multiPl.APS.Event != "update" || cs == nil || cs.TotalActiveBots != 2 || len(cs.Bots) != 2 {
		t.Fatalf("expected 2 active bots in unified state, got %+v", multiPl.APS)
	}
	if cs.Bots[0].BotID != "alpha" || cs.Bots[1].BotID != "beta" {
		t.Fatalf("expected earliest started bot alpha first, got %+v", cs.Bots)
	}
	if cs.StartedAt != float64(time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC).UnixMilli())/1000.0 {
		t.Fatalf("expected earliest startedAt preserved across multi-bot, got %v", cs.StartedAt)
	}

	mgr.processEvent(rawEvent{
		Type: "approvals",
		Payload: map[string]any{
			"items": []map[string]any{
				{"id": "apr-b", "botId": "beta", "botName": "Beta", "toolName": "bash", "summary": "deploy prod"},
			},
		},
	})
	reqs = sender.list()
	var aprState *LiveActivityContentState
	for i := len(reqs) - 1; i >= 0; i-- {
		if reqs[i].PushType == PushTypeLiveActivity {
			pl, _ := reqs[i].Payload.(APNSPayload)
			aprState = pl.APS.ContentState
			break
		}
	}
	if aprState == nil || aprState.Phase != "approval" || len(aprState.Bots) != 2 || aprState.Bots[0].BotID != "beta" || aprState.Bots[0].Phase != "approval" {
		t.Fatalf("expected approval bot beta sorted first, got %+v", aprState)
	}

	mgr.processEvent(rawEvent{
		Type:    "approvals",
		Payload: map[string]any{"items": []map[string]any{}},
	})

	clock = clock.Add(3 * time.Second)
	mgr.processEvent(rawEvent{
		Type:    "bot_status",
		BotID:   "alpha",
		Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": false},
	})
	reqs = sender.list()
	lastLA, _ := reqs[len(reqs)-1].Payload.(APNSPayload)
	if lastLA.APS.Event != "update" ||
		lastLA.APS.ContentState == nil ||
		lastLA.APS.ContentState.Phase != "running" ||
		lastLA.APS.ContentState.TotalActiveBots != 1 ||
		lastLA.APS.ContentState.BotID != "beta" {
		t.Fatalf("finishing alpha while beta is still running must keep LA running with beta, got %+v", lastLA.APS)
	}

	clock = clock.Add(4 * time.Second)
	mgr.processEvent(rawEvent{
		Type:    "bot_status",
		BotID:   "beta",
		Payload: map[string]any{"id": "beta", "name": "Beta", "busy": false},
	})
	reqs = sender.list()
	doneLA, _ := reqs[len(reqs)-1].Payload.(APNSPayload)
	if doneLA.APS.Event != "update" ||
		doneLA.APS.ContentState == nil ||
		doneLA.APS.ContentState.Phase != "completed" ||
		doneLA.APS.ContentState.BotID != "beta" {
		t.Fatalf("finishing last active bot beta must enter completed cooldown state, got %+v", doneLA.APS)
	}
}

func TestManagerLiveActivityInvalidTokenFallsBackToPushToStart(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if err := store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-1",
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		LiveActivityStartToken: "start-tok",
		Enabled:                true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "dead-act-tok"); err != nil {
		t.Fatal(err)
	}

	sender := &selectiveErrorSender{
		failToken: "dead-act-tok",
		failErr:   ErrInvalidToken,
	}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay = 0
	mgr.idleEndDelay = 2 * time.Minute
	defer mgr.Close()

	mgr.processEvent(rawEvent{
		Type:    "bot_status",
		BotID:   "alpha",
		Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": true},
	})

	reqs := sender.list()
	if len(reqs) != 2 {
		t.Fatalf("expected failed update on dead token + fallback push-to-start, got %d: %+v", len(reqs), reqs)
	}
	if reqs[0].Token != "dead-act-tok" || reqs[1].Token != "start-tok" {
		t.Fatalf("unexpected token sequence: %+v", reqs)
	}
	fallbackPl, _ := reqs[1].Payload.(APNSPayload)
	if fallbackPl.APS.Event != "start" || fallbackPl.APS.Attributes == nil {
		t.Fatalf("expected event=start with attributes on fallback, got %+v", fallbackPl.APS)
	}
	dev, ok, err := store.GetPushDevice("iphone-1")
	if err != nil || !ok {
		t.Fatalf("GetPushDevice failed: ok=%v err=%v", ok, err)
	}
	if tok := dev.ActivityTokens[unifiedBotActivityKey]; tok != "" {
		t.Fatalf("expected dead activity token cleared from store, got %q", tok)
	}
}
