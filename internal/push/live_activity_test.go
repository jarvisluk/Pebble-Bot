package push

import (
	"bot-hub/internal/state"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type selectiveErrorSender struct {
	mu                   sync.Mutex
	reqs                 []SendRequest
	failToken            string
	failErr              error
	failOnlyOnce, failed bool
}

func (s *selectiveErrorSender) Mode() string { return "direct" }
func (s *selectiveErrorSender) Send(_ context.Context, req SendRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reqs = append(s.reqs, req); req.Token == s.failToken && (!s.failOnlyOnce || !s.failed) {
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
	tbMust(t, err)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "push-tok", LiveActivityStartToken: "start-tok", Enabled: true}))
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-unified"))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 2*time.Minute
	defer mgr.Close()
	clock := time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "avatar": "pebble-1", "color": "#d9774b", "busy": true}})
	mgr.processEvent(rawEvent{Type: "message", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "role": "assistant", "text": "Deployed build v2"}})
	clock = clock.Add(2 * time.Second)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "avatar": "pebble-1", "color": "#d9774b", "busy": false}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 2, "expected start-update + completed-update (not end yet), got %d: %+v", len(reqs), reqs)
	completedPl, _ := reqs[1].Payload.(APNSPayload)
	tbFailIf(t, completedPl.APS.Event != "update" || completedPl.APS.ContentState == nil || completedPl.APS.ContentState.Phase != "completed" || completedPl.APS.ContentState.Summary != "Deployed build v2" || completedPl.APS.ContentState.BotID != "alpha", "expected reusable completed update, got %+v", completedPl.APS)
	clock = clock.Add(10 * time.Second)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "beta", Payload: map[string]any{"id": "beta", "name": "Beta", "avatar": "pebble-3", "color": "#5b8bb5", "busy": true}})
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 3, "expected reuse update for beta, got %d requests", len(reqs))
	tbFailIf(t, reqs[2].Token != "act-unified", "expected reused token act-unified, got %q", reqs[2].Token)
	reusePl, _ := reqs[2].Payload.(APNSPayload)
	tbFailIf(t, reusePl.APS.Event != "update" || reusePl.APS.ContentState == nil || reusePl.APS.ContentState.Phase != "running" || reusePl.APS.ContentState.BotID != "beta" || reusePl.APS.ContentState.BotName != "Beta" || reusePl.APS.ContentState.BotColor != "#5b8bb5", "expected in-place update with mutable beta identity, got %+v", reusePl.APS)
	clock = clock.Add(3 * time.Second)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "beta", Payload: map[string]any{"id": "beta", "name": "Beta", "busy": false}})
	mgr.flushPendingBotActivityEnd(0)
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 5, "expected completed update + debounced end, got %d requests", len(reqs))
	if endPl, _ := reqs[4].Payload.(APNSPayload); endPl.APS.Event != "end" || endPl.APS.DismissalDate != clock.Unix() {
		t.Fatalf("expected immediate dismissal on debounced end, got %+v (clock=%d)", endPl.APS, clock.Unix())
	}
	dev, ok, err := store.GetPushDevice("iphone-1")
	tbFailIf(t, err != nil || !ok, "GetPushDevice failed: ok=%v err=%v", ok, err)
	tbGotEq(t, dev.ActivityTokens[unifiedBotActivityKey], "", "expected unified activity token cleared after end, still got %q")
}
func TestManagerLiveActivityStartDebouncePreventsDuplicate(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	for _, dev := range []state.PushDevice{{DeviceID: "iphone-fg", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", LiveActivityStartToken: "start-fg", Enabled: true}, {DeviceID: "iphone-bg", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", LiveActivityStartToken: "start-bg", Enabled: true}} {
		tbMust(t, store.UpsertPushDevice(dev))
	}
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 10*time.Second, 2*time.Minute
	defer mgr.Close()
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": true}})
	tbGotEq(t, len(sender.list()), 0, "expected no immediate push-to-start during debounce window, got %d")
	tbMust(t, store.SetPushActivityToken("iphone-fg", unifiedBotActivityKey, "fg-local-tok"))
	mgr.OnActivityTokenRegistered("iphone-fg", unifiedBotActivityKey, "fg-local-tok")
	mgr.flushPendingBotActivityStart(0)
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 1 || reqs[0].Token != "start-bg", "expected push-to-start only for background device without token, got %+v", reqs)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": false}})
	mgr.flushPendingBotActivityEnd(0)
	beforeQuick := len(sender.list())
	tbMust(t, store.SetPushActivityToken("iphone-bg", unifiedBotActivityKey, ""))
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": true}})
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": false}})
	mgr.flushPendingBotActivityStart(0)
	tbGotEq(t, len(sender.list())-beforeQuick, 0, "expected zero push-to-start for turn that finished before debounce elapsed, got %d")
}
func TestManagerLiveActivityMultiBotConcurrentAndApprovalOrdering(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "push-tok", LiveActivityStartToken: "start-tok", Enabled: true}))
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-unified"))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 2*time.Minute
	defer mgr.Close()
	clock := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "color": "#d9774b", "busy": true}})
	clock = clock.Add(5 * time.Second)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "beta", Payload: map[string]any{"id": "beta", "name": "Beta", "color": "#5b8bb5", "busy": true}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 2, "expected 2 updates on unified token, got %d", len(reqs))
	multiPl, _ := reqs[1].Payload.(APNSPayload)
	cs := multiPl.APS.ContentState
	tbFailIf(t, multiPl.APS.Event != "update" || cs == nil || cs.TotalActiveBots != 2 || len(cs.Bots) != 2, "expected 2 active bots in unified state, got %+v", multiPl.APS)
	tbFailIf(t, cs.Bots[0].BotID != "alpha" || cs.Bots[1].BotID != "beta", "expected earliest started bot alpha first, got %+v", cs.Bots)
	tbFailIf(t, cs.StartedAt != float64(time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC).UnixMilli())/1000.0, "expected earliest startedAt preserved across multi-bot, got %v", cs.StartedAt)
	mgr.processEvent(rawEvent{Type: "approvals", Payload: map[string]any{"items": []map[string]any{{"id": "apr-b", "botId": "beta", "botName": "Beta", "toolName": "bash", "summary": "deploy prod"}}}})
	reqs = sender.list()
	var aprState *LiveActivityContentState
	for i := len(reqs) - 1; i >= 0; i-- {
		if reqs[i].PushType == PushTypeLiveActivity {
			pl, _ := reqs[i].Payload.(APNSPayload)
			aprState = pl.APS.ContentState
			break
		}
	}
	tbFailIf(t, aprState == nil || aprState.Phase != "approval" || len(aprState.Bots) != 2 || aprState.Bots[0].BotID != "beta" || aprState.Bots[0].Phase != "approval", "expected approval bot beta sorted first, got %+v", aprState)
	mgr.processEvent(rawEvent{Type: "approvals", Payload: map[string]any{"items": []map[string]any{}}})
	clock = clock.Add(3 * time.Second)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": false}})
	reqs = sender.list()
	if lastLA, _ := reqs[len(reqs)-1].Payload.(APNSPayload); lastLA.APS.Event != "update" || lastLA.APS.ContentState == nil || lastLA.APS.ContentState.Phase != "running" || lastLA.APS.ContentState.TotalActiveBots != 1 || lastLA.APS.ContentState.BotID != "beta" {
		t.Fatalf("finishing alpha while beta is still running must keep LA running with beta, got %+v", lastLA.APS)
	}
	clock = clock.Add(4 * time.Second)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "beta", Payload: map[string]any{"id": "beta", "name": "Beta", "busy": false}})
	reqs = sender.list()
	doneLA, _ := reqs[len(reqs)-1].Payload.(APNSPayload)
	tbFailIf(t, doneLA.APS.Event != "update" || doneLA.APS.ContentState == nil || doneLA.APS.ContentState.Phase != "completed" || doneLA.APS.ContentState.BotID != "beta", "finishing last active bot beta must enter completed cooldown state, got %+v", doneLA.APS)
}
func TestManagerLiveActivityInvalidTokenFallsBackToPushToStart(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", LiveActivityStartToken: "start-tok", Enabled: true}))
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "dead-act-tok"))
	sender := &selectiveErrorSender{failToken: "dead-act-tok", failErr: ErrInvalidToken}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 2*time.Minute
	defer mgr.Close()
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": true}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 2, "expected failed update on dead token + fallback push-to-start, got %d: %+v", len(reqs), reqs)
	tbFailIf(t, reqs[0].Token != "dead-act-tok" || reqs[1].Token != "start-tok", "unexpected token sequence: %+v", reqs)
	fallbackPl, _ := reqs[1].Payload.(APNSPayload)
	tbFailIf(t, fallbackPl.APS.Event != "start" || fallbackPl.APS.Attributes == nil, "expected event=start with attributes on fallback, got %+v", fallbackPl.APS)
	dev, ok, err := store.GetPushDevice("iphone-1")
	tbFailIf(t, err != nil || !ok, "GetPushDevice failed: ok=%v err=%v", ok, err)
	tbGotEq(t, dev.ActivityTokens[unifiedBotActivityKey], "", "expected dead activity token cleared from store, got %q")
}

func TestManagerLiveActivitySubBotRowsOverflowAndBlockedElevation(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-1",
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		PushToken:              "push-tok",
		LiveActivityStartToken: "start-tok",
		Enabled:                true,
	}))
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-unified"))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 2*time.Minute
	defer mgr.Close()
	clock := time.Date(2026, 12, 16, 4, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }

	// Start main bot + 4 sub-bots while main bot is busy.
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "dev", Payload: map[string]any{
		"id": "dev", "name": "Pebble Dev", "color": "#7aaa98", "busy": true,
	}})
	for _, tk := range []map[string]any{
		{"id": "t1", "botId": "dev", "alias": "swift-ui", "status": "running"},
		{"id": "t2", "botId": "dev", "alias": "@research", "status": "running"},
		{"id": "t3", "botId": "dev", "title": "Deploy audit", "status": "queued"},
		{"id": "t4", "botId": "dev", "alias": "qa", "status": "running"},
	} {
		mgr.processEvent(rawEvent{Type: "task_created", BotID: "dev", Payload: tk})
	}
	clock = clock.Add(4 * time.Second)
	mgr.processEvent(rawEvent{Type: "tool_use", BotID: "dev", Payload: map[string]any{
		"botId": "dev", "tool": "go test ./internal/mesh",
	}})
	clock = clock.Add(4 * time.Second)
	mgr.processEvent(rawEvent{Type: "task_tool_use", BotID: "dev", Payload: map[string]any{
		"botId": "dev", "taskId": "t1", "tool": "edit_file LiveActivityView",
	}})

	latestState := func() *LiveActivityContentState {
		reqs := sender.list()
		for i := len(reqs) - 1; i >= 0; i-- {
			if reqs[i].PushType == PushTypeLiveActivity {
				pl, _ := reqs[i].Payload.(APNSPayload)
				return pl.APS.ContentState
			}
		}
		return nil
	}

	cs := latestState()
	tbFailIf(t, cs == nil, "expected live activity content state")
	tbGotEq(t, cs.Phase, "running", "expected running phase, got %q")
	tbGotEq(t, cs.ActiveTaskCount, 3, "expected ActiveTaskCount=3 (excluding queued t3), got %d")
	tbGotEq(t, cs.OverflowSubBotCount, 0, "expected OverflowSubBotCount=0, got %d")
	tbGotEq(t, len(cs.SubBots), 3, "expected 3 displayed running sub-bots, got %d")
	tbGotEq(t, cs.SubBots[0].Label, "@swift-ui", "expected @swift-ui first, got %q")
	tbGotEq(t, cs.SubBots[0].StatusText, "edit_file LiveActivityView", "expected live tool on sub-bot t1, got %q")
	tbFailIf(t, cs.SubBots[0].Color == "#7aaa98", "sub-bot pebble color must contrast with parent bot #7aaa98, got %q", cs.SubBots[0].Color)

	// Sub-bot t3 enters task-scoped approval -> elevates activity phase to approval and sorts t3 first.
	clock = clock.Add(4 * time.Second)
	mgr.processEvent(rawEvent{Type: "task_updated", BotID: "dev", Payload: map[string]any{
		"id": "t3", "botId": "dev", "alias": "deploy", "status": "waiting_approval",
	}})
	mgr.processEvent(rawEvent{Type: "approvals", Payload: map[string]any{
		"items": []map[string]any{{
			"id": "apr-t3", "botId": "dev", "botName": "Pebble Dev",
			"taskId": "t3", "taskAlias": "deploy", "toolName": "bash", "summary": "systemctl restart",
		}},
	}})

	cs = latestState()
	tbFailIf(t, cs == nil, "expected approval content state")
	tbGotEq(t, cs.Phase, "approval", "expected phase elevated to approval when sub-bot blocked, got %q")
	tbGotEq(t, cs.ActiveTaskCount, 4, "expected ActiveTaskCount=4 once t3 enters waiting_approval, got %d")
	tbGotEq(t, cs.OverflowSubBotCount, 1, "expected OverflowSubBotCount=1 once 4 sub-bots active, got %d")
	tbGotEq(t, cs.BlockedSubBotCount, 1, "expected BlockedSubBotCount=1, got %d")
	tbGotEq(t, cs.SubBots[0].TaskID, "t3", "expected blocked sub-bot t3 sorted first, got %q")
	tbGotEq(t, cs.SubBots[0].Phase, "approval", "expected blocked sub-bot phase=approval, got %q")
	tbGotEq(t, cs.SubBots[0].StatusText, "bash: systemctl restart", "expected task approval summary on t3, got %q")
	// Main bot is still running go test, so main statusText stays main bot's work rather than swallowing sub-bots.
	tbGotEq(t, cs.StatusText, "Running go test ./internal/mesh", "expected main status preserved while sub-bot awaits approval, got %q")
}

func TestManagerLiveActivityExcludesQueuedWaitingDepsTasks(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile",
		PushToken: "push-tok", LiveActivityStartToken: "start-tok", Enabled: true,
	}))
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-unified"))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 0
	defer mgr.Close()
	clock := time.Date(2027, 1, 1, 1, 46, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }

	// 8 queued (waiting_deps) tasks alone must NOT start a Live Activity or count as active sub-bots.
	for i := 1; i <= 8; i++ {
		mgr.processEvent(rawEvent{Type: "task_created", BotID: "forge", Payload: map[string]any{
			"id":            fmt.Sprintf("q%d", i),
			"botId":         "forge",
			"title":         fmt.Sprintf("Queued %d", i),
			"status":        state.TaskStatusQueued,
			"currentAction": "waiting_deps",
		}})
	}
	tbGotEq(t, len(sender.list()), 0, "queued waiting_deps tasks alone must not trigger Live Activity, got %d pushes")

	// Start 2 genuinely running tasks alongside the 8 queued tasks -> ActiveTaskCount must be 2 (not 10).
	mgr.processEvent(rawEvent{Type: "task_updated", BotID: "forge", Payload: map[string]any{
		"id": "r1", "botId": "forge", "alias": "merge", "status": state.TaskStatusRunning,
	}})
	mgr.processEvent(rawEvent{Type: "task_updated", BotID: "forge", Payload: map[string]any{
		"id": "r2", "botId": "forge", "alias": "ripple", "status": state.TaskStatusRunning,
	}})
	_, cs, activeBots := mgr.buildUnifiedBotActivitySnapshot()
	tbGotEq(t, activeBots, 1, "expected 1 active bot, got %d")
	tbGotEq(t, cs.ActiveTaskCount, 2, "expected ActiveTaskCount=2 (excluding 8 queued waiting_deps), got %d")
	tbGotEq(t, cs.OverflowSubBotCount, 0, "expected OverflowSubBotCount=0, got %d")
	tbGotEq(t, len(cs.SubBots), 2, "expected only 2 running sub-bots displayed, got %d")
	tbGotEq(t, cs.StatusText, "2 sub-bots working", "expected StatusText='2 sub-bots working', got %q")
}

func TestManagerLiveActivityExcludesCrossBotTasks(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-1",
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		PushToken:              "push-tok",
		LiveActivityStartToken: "start-tok",
		Enabled:                true,
	}))
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-unified"))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 2*time.Minute
	defer mgr.Close()
	clock := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }

	// 1. Cross-bot task alone must NOT create activeClones or trigger Live Activity updates.
	mgr.processEvent(rawEvent{Type: "task_created", BotID: "prism", Payload: state.BotTask{
		ID: "tsk_cb_1", BotID: "prism", Kind: state.TaskKindWorker, Title: "Check release", Status: state.TaskStatusRunning, ReplyToBotID: "flint", ReplyDelivery: state.TaskReplyDeliveryWake, Delivery: state.TaskDeliverySilent,
	}})
	mgr.processEvent(rawEvent{Type: "task_tool_use", BotID: "prism", Payload: map[string]any{
		"botId": "prism", "taskId": "tsk_cb_1", "tool": "read_file README.md",
	}})
	tbGotEq(t, len(sender.list()), 0, "cross-bot task must not trigger Live Activity or push, got %d requests")

	// 2. Completed silent cross-bot task must NOT send a completion push alert.
	mgr.processEvent(rawEvent{Type: "task_completed", BotID: "prism", Payload: state.BotTask{
		ID: "tsk_cb_1", BotID: "prism", Kind: state.TaskKindWorker, Title: "Check release", Status: state.TaskStatusCompleted, ReplyToBotID: "flint", Delivery: state.TaskDeliverySilent, Output: "All green",
	}})
	tbGotEq(t, len(sender.list()), 0, "completed silent cross-bot task must not trigger push alert, got %d requests")

	// 3. Ordinary failed cross-bot task does NOT bypass main bot to push a lock-screen alert.
	mgr.processEvent(rawEvent{Type: "task_completed", BotID: "prism", Payload: state.BotTask{
		ID: "tsk_cb_2", BotID: "prism", Kind: state.TaskKindWorker, Title: "Check deploy", Status: state.TaskStatusFailed, ReplyToBotID: "flint", Delivery: state.TaskDeliverySilent, Error: "connection refused",
	}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 0, "expected ordinary failed cross-bot task not to push alert, got %+v", reqs)

	// 3b. User-actionable auth-expired failure DOES push a single human-readable alert.
	mgr.processEvent(rawEvent{Type: "task_completed", BotID: "prism", Payload: state.BotTask{
		ID: "tsk_cb_2b", BotID: "prism", Kind: state.TaskKindWorker, Title: "Check deploy", Status: state.TaskStatusFailed, ReplyToBotID: "flint", Delivery: state.TaskDeliverySilent, DeviceID: "acer", Harness: "agy", Error: "agy acp session/new error (-32000): Authentication required",
	}})
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 1 || reqs[0].PushType != PushTypeAlert, "expected 1 auth-expired alert for failed cross-bot task, got %+v", reqs)

	// 4. Normal sub-bot task alongside a cross-bot task only counts the normal sub-bot in Live Activity.
	mgr.processEvent(rawEvent{Type: "task_created", BotID: "prism", Payload: state.BotTask{
		ID: "tsk_cb_3", BotID: "prism", Kind: state.TaskKindWorker, Title: "Collab ping", Status: state.TaskStatusRunning, ReplyToBotID: "flint", Delivery: state.TaskDeliverySilent,
	}})
	mgr.processEvent(rawEvent{Type: "task_created", BotID: "prism", Payload: state.BotTask{
		ID: "tsk_norm_1", BotID: "prism", Kind: state.TaskKindWorker, Alias: "builder", Title: "Build app", Status: state.TaskStatusRunning, Delivery: state.TaskDeliveryWake,
	}})
	reqs = sender.list()
	var laState *LiveActivityContentState
	for i := len(reqs) - 1; i >= 0; i-- {
		if reqs[i].PushType == PushTypeLiveActivity {
			pl, _ := reqs[i].Payload.(APNSPayload)
			laState = pl.APS.ContentState
			break
		}
	}
	tbFailIf(t, laState == nil, "expected Live Activity update for normal sub-bot")
	tbGotEq(t, laState.ActiveTaskCount, 1, "expected ActiveTaskCount=1 (excluding cross-bot task), got %d")
	tbFailIf(t, len(laState.SubBots) != 1 || laState.SubBots[0].TaskID != "tsk_norm_1", "expected only normal sub-bot in Live Activity SubBots, got %+v", laState.SubBots)
}

type notifyingMockSender struct {
	mockSender
	notifyCh chan struct{}
}

func newNotifyingMockSender() *notifyingMockSender {
	return &notifyingMockSender{notifyCh: make(chan struct{}, 32)}
}

func (s *notifyingMockSender) Send(ctx context.Context, req SendRequest) error {
	err := s.mockSender.Send(ctx, req)
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
	return err
}

func waitForSenderCount(t *testing.T, sender *notifyingMockSender, want int, timeout time.Duration) []SendRequest {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		reqs := sender.list()
		if len(reqs) >= want {
			return reqs
		}
		select {
		case <-sender.notifyCh:
		case <-timer.C:
			reqs = sender.list()
			if len(reqs) >= want {
				return reqs
			}
			t.Fatalf("timed out waiting for %d push requests, got %d: %+v", want, len(reqs), reqs)
			return nil
		}
	}
}

func TestManagerLiveActivityToolUseTrailingFlush(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-1",
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		PushToken:              "push-tok",
		LiveActivityStartToken: "start-tok",
		Enabled:                true,
	}))
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-unified"))
	sender := newNotifyingMockSender()
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay = 0
	mgr.idleEndDelay = 2 * time.Minute
	mgr.toolThrottleDelay = 300 * time.Millisecond
	fixedClock := time.Date(2026, 3, 21, 15, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return fixedClock }
	defer mgr.Close()

	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{
		"id": "alpha", "name": "Alpha", "busy": true,
	}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 1, "expected initial busy update, got %d", len(reqs))
	firstPl, _ := reqs[0].Payload.(APNSPayload)
	tbGotEq(t, firstPl.APS.ContentState.StatusText, "Thinking…", "expected initial Thinking…, got %q")

	// Rapid tool_use events within throttle window must coalesce and deliver latest tool via trailing flush.
	mgr.processEvent(rawEvent{Type: "tool_use", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "tool": "read_file"}})
	mgr.processEvent(rawEvent{Type: "tool_use", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "tool": "go test ./internal/push"}})
	tbGotEq(t, len(sender.list()), 1, "expected burst within throttle window to be coalesced, got %d")

	reqs = waitForSenderCount(t, sender, 2, 3*time.Second)
	secondPl, _ := reqs[1].Payload.(APNSPayload)
	tbFailIf(t, secondPl.APS.Event != "update" || secondPl.APS.ContentState == nil, "expected trailing update, got %+v", secondPl.APS)
	tbGotEq(t, secondPl.APS.ContentState.StatusText, "Running go test ./internal/push", "expected trailing flush to carry latest tool, got %q")
	tbGotEq(t, secondPl.APS.ContentState.StepCount, 2, "expected StepCount=2, got %d")
	tbFailIf(t, secondPl.APS.Timestamp <= firstPl.APS.Timestamp, "expected strictly monotonic aps.timestamp (%d <= %d)", secondPl.APS.Timestamp, firstPl.APS.Timestamp)
}

func TestManagerLiveActivityTaskToolUseTrailingFlush(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-1",
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		LiveActivityStartToken: "start-tok",
		Enabled:                true,
	}))
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-unified"))
	sender := newNotifyingMockSender()
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay = 0
	mgr.idleEndDelay = 2 * time.Minute
	mgr.toolThrottleDelay = 300 * time.Millisecond
	fixedClock := time.Date(2026, 3, 21, 15, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return fixedClock }
	defer mgr.Close()

	mgr.processEvent(rawEvent{Type: "task_created", BotID: "dev", Payload: map[string]any{
		"id": "t1", "botId": "dev", "alias": "auditor", "status": state.TaskStatusRunning,
	}})
	tbGotEq(t, len(sender.list()), 1, "expected initial sub-bot start update, got %d")

	mgr.processEvent(rawEvent{Type: "task_tool_use", BotID: "dev", Payload: map[string]any{
		"botId": "dev", "taskId": "t1", "tool": "rg LiveActivity apps/apple",
	}})
	tbGotEq(t, len(sender.list()), 1, "expected throttled task_tool_use to wait for trailing flush, got %d")

	reqs := waitForSenderCount(t, sender, 2, 3*time.Second)
	pl, _ := reqs[1].Payload.(APNSPayload)
	tbFailIf(t, pl.APS.ContentState == nil, "expected content state")
	tbGotEq(t, pl.APS.ContentState.StatusText, "@auditor: Running rg LiveActivity apps/apple", "expected trailing sub-bot tool update, got %q")
}

func TestManagerLiveActivityTokenRegisteredCatchUp(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-bg",
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		LiveActivityStartToken: "start-bg",
		Enabled:                true,
	}))
	sender := newNotifyingMockSender()
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay = 0
	mgr.idleEndDelay = 2 * time.Minute
	mgr.toolThrottleDelay = 5 * time.Second
	defer mgr.Close()

	// 1. Push-to-Start fires with initial Thinking… while device has no activity token yet.
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{
		"id": "alpha", "name": "Alpha", "busy": true,
	}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 1 || reqs[0].Token != "start-bg", "expected push-to-start, got %+v", reqs)

	// 2. Bot starts running a command before iOS reports the new activity push token.
	mgr.processEvent(rawEvent{Type: "tool_use", BotID: "alpha", Payload: map[string]any{
		"botId": "alpha", "tool": "pytest tests/e2e",
	}})
	tbGotEq(t, len(sender.list()), 1, "no update possible before activity token exists, got %d")

	// 3. iOS wakes in background and registers the new activity token -> immediate catch-up push!
	tbMust(t, store.SetPushActivityToken("iphone-bg", unifiedBotActivityKey, "act-bg-new"))
	mgr.OnActivityTokenRegistered("iphone-bg", unifiedBotActivityKey, "act-bg-new")

	reqs = waitForSenderCount(t, sender, 2, 2*time.Second)
	tbGotEq(t, reqs[1].Token, "act-bg-new", "expected catch-up update on newly registered token, got %q")
	catchUpPl, _ := reqs[1].Payload.(APNSPayload)
	tbFailIf(t, catchUpPl.APS.Event != "update" || catchUpPl.APS.ContentState == nil, "expected update payload, got %+v", catchUpPl.APS)
	tbGotEq(t, catchUpPl.APS.ContentState.StatusText, "Running pytest tests/e2e", "expected catch-up update to deliver latest tool, got %q")
}

func TestManagerLiveActivityMonotonicTimestampWithinSameSecond(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-1",
		Platform:               "ios",
		Env:                    "sandbox",
		BundleID:               "local.pebble.mobile",
		LiveActivityStartToken: "start-tok",
		Enabled:                true,
	}))
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-unified"))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay = 0
	mgr.idleEndDelay = 0
	defer mgr.Close()

	fixedClock := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return fixedClock }

	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": true}})
	mgr.processEvent(rawEvent{Type: "approvals", Payload: map[string]any{"items": []map[string]any{{"id": "apr-1", "botId": "alpha", "botName": "Alpha", "toolName": "bash"}}}})
	mgr.processEvent(rawEvent{Type: "approvals", Payload: map[string]any{"items": []map[string]any{}}})
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": false}})

	var timestamps []int64
	for _, r := range sender.list() {
		if r.PushType != PushTypeLiveActivity {
			continue
		}
		pl, _ := r.Payload.(APNSPayload)
		timestamps = append(timestamps, pl.APS.Timestamp)
	}
	tbFailIf(t, len(timestamps) < 4, "expected at least 4 Live Activity pushes, got %d", len(timestamps))
	for i := 1; i < len(timestamps); i++ {
		tbFailIf(t, timestamps[i] <= timestamps[i-1], "timestamps must be strictly increasing even within same wall-clock second: %v", timestamps)
	}
}

func TestManagerLiveActivityBadDeviceTokenTriggersOnTokenClearedCallback(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-la",
		Platform:               "ios",
		Env:                    "production",
		BundleID:               "local.pebble.mobile",
		LiveActivityStartToken: "start-ok",
		Enabled:                true,
	}))
	tbMust(t, store.SetPushActivityToken("iphone-la", unifiedBotActivityKey, "dead-act-tok"))

	sender := &selectiveErrorSender{failToken: "dead-act-tok", failErr: ErrInvalidToken}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay = 0
	mgr.idleEndDelay = 0
	defer mgr.Close()

	type clearedEvent struct {
		deviceID, field, activityKey, expectedToken string
	}
	var mu sync.Mutex
	var cleared []clearedEvent
	mgr.SetOnTokenCleared(func(deviceID, field, activityKey, expectedToken string) {
		mu.Lock()
		cleared = append(cleared, clearedEvent{deviceID: deviceID, field: field, activityKey: activityKey, expectedToken: expectedToken})
		mu.Unlock()
	})

	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "busy": true}})

	mu.Lock()
	got := append([]clearedEvent(nil), cleared...)
	mu.Unlock()
	tbFailIf(t, len(got) != 1 || got[0].deviceID != "iphone-la" || got[0].field != "activity" || got[0].activityKey != unifiedBotActivityKey || got[0].expectedToken != "dead-act-tok",
		"expected exactly 1 OnTokenCleared callback for dead Live Activity token, got %+v", got)
}

func TestTakeoverLiveActivityBotAndSubBotMetadataAndImmediateEnd(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-1",
		Platform:               "ios",
		Env:                    "production",
		BundleID:               "local.pebble.mobile",
		PushToken:              "push-tok-1",
		LiveActivityStartToken: "start-tok-1",
		Enabled:                true,
	}))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay, mgr.syncedPushGraceDelay = 0, 0, -1
	defer mgr.Close()

	clock := time.Date(2026, 12, 31, 12, 26, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }
	mgr.SetSelfHostID("predator-a0c1")
	mgr.SetBotLookup(func(botID string) (BotProfile, bool) {
		if botID == "beacon" {
			return BotProfile{ID: "beacon", Name: "Beacon", Avatar: "pebble-2", Color: "#c4605e", Index: 6}, true
		}
		return BotProfile{}, false
	})
	mgr.SetTaskLookup(func(taskID string) (TaskProfile, bool) {
		if taskID == "tsk_ph_1" {
			return TaskProfile{ID: "tsk_ph_1", BotID: "beacon", Alias: "posthog", Title: "PostHog Login"}, true
		}
		return TaskProfile{}, false
	})

	// 1. Sub-bot takeover start
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{
		"items": []map[string]any{{
			"id":           "to_ph_1",
			"target":       "local",
			"targetName":   "Predator",
			"botId":        "beacon",
			"botName":      "Beacon",
			"taskId":       "tsk_ph_1",
			"originHostId": "predator-a0c1",
			"reason":       "PostHog login requires manual CAPTCHA verification",
		}},
	}})
	reqs := sender.list()
	if len(reqs) != 2 {
		t.Fatalf("expected alert + liveactivity start, got %d: %+v", len(reqs), reqs)
	}

	alertPl, _ := reqs[0].Payload.(APNSPayload)
	tbFailIf(t, reqs[0].PushType != PushTypeAlert || alertPl.Kind != "takeover", "expected takeover alert first, got %+v", reqs[0])
	tbFailIf(t, alertPl.BotID != "beacon" || alertPl.BotName != "Beacon" || alertPl.BotAvatar != "pebble-2" || alertPl.BotColor != "#c4605e", "alert missing bot identity: %+v", alertPl)
	tbFailIf(t, alertPl.TaskID != "tsk_ph_1" || alertPl.TaskLabel != "@posthog", "alert missing sub-bot identity: %+v", alertPl)
	tbFailIf(t, alertPl.APS.Alert == nil || alertPl.APS.Alert.Title != "Beacon" || !strings.Contains(alertPl.APS.Alert.Subtitle, "@posthog") || !strings.Contains(alertPl.APS.Alert.Subtitle, "Predator"), "unexpected alert title/subtitle: %+v", alertPl.APS.Alert)

	laPl, _ := reqs[1].Payload.(APNSPayload)
	tbFailIf(t, reqs[1].PushType != PushTypeLiveActivity || laPl.APS.Event != "start", "expected liveactivity start, got %+v", reqs[1])
	tbFailIf(t, laPl.APS.Attributes == nil || laPl.APS.Attributes.Kind != "bot" || laPl.APS.Attributes.BotID != "beacon" || laPl.APS.Attributes.BotName != "Beacon" || laPl.APS.Attributes.BotAvatar != "pebble-2" || laPl.APS.Attributes.BotColor != "#c4605e" || laPl.APS.Attributes.TargetName != "Predator",
		"LA attributes missing unified bot identity/targetName: %+v", laPl.APS.Attributes)
	cs := laPl.APS.ContentState
	tbFailNowIf(t, cs == nil, "expected non-nil ContentState")
	tbFailIf(t, cs.Phase != "takeover" || cs.TakeoverTarget != "local" || cs.TakeoverCount != 1 || cs.BotID != "beacon" || cs.BotName != "Beacon" || cs.BotAvatar != "pebble-2" || cs.BotColor != "#c4605e" || cs.TargetName != "Predator",
		"LA content-state missing bot identity: %+v", cs)
	if len(cs.SubBots) != 1 {
		t.Fatalf("expected 1 sub-bot item on takeover LA, got %+v", cs.SubBots)
	}
	tbFailIf(t, cs.SubBots[0].TaskID != "tsk_ph_1" || cs.SubBots[0].Label != "@posthog" || cs.SubBots[0].Phase != "takeover" || cs.SubBots[0].Color == "" || cs.SubBots[0].Color == "#c4605e",
		"unexpected sub-bot item: %+v", cs.SubBots[0])

	// 2. Register both unified "bots" token and legacy desktop alias token
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-tok-unified"))
	tbMust(t, store.SetPushActivityToken("iphone-1", "desktop:host:predator-a0c1", "act-tok-remote-alias"))

	// 3. Revoke / clear takeover -> must immediately end BOTH unified and legacy desktop tokens with dismissal-date == clock.Unix()
	clock = clock.Add(15 * time.Second)
	beforeEnd := len(sender.list())
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{"items": []map[string]any{}}})
	endReqs := sender.list()[beforeEnd:]
	if len(endReqs) != 2 {
		t.Fatalf("expected 2 immediate end LA pushes (legacy desktop + unified bots), got %d: %+v", len(endReqs), endReqs)
	}
	var sawLegacyEnd, sawUnifiedEnd bool
	for _, r := range endReqs {
		endPl, _ := r.Payload.(APNSPayload)
		tbFailIf(t, endPl.APS.Event != "end" || endPl.APS.DismissalDate != clock.Unix(), "expected immediate dismissal-date=%d, got %+v", clock.Unix(), endPl.APS)
		if r.Token == "act-tok-remote-alias" {
			sawLegacyEnd = true
		}
		if r.Token == "act-tok-unified" {
			sawUnifiedEnd = true
		}
	}
	tbFailIf(t, !sawLegacyEnd || !sawUnifiedEnd, "expected both legacy and unified tokens ended: %+v", endReqs)

	dev, ok, err := store.GetPushDevice("iphone-1")
	tbFailIf(t, err != nil || !ok, "GetPushDevice failed: ok=%v err=%v", ok, err)
	tbGotEq(t, dev.ActivityTokens["desktop:host:predator-a0c1"], "", "expected desktop activity token cleared after immediate end, got %q")
	tbGotEq(t, dev.ActivityTokens[unifiedBotActivityKey], "", "expected unified bots activity token cleared after immediate end, got %q")
}

func TestTakeoverLiveActivityDelayedTokenRegistrationTriggersImmediateEnd(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-race",
		Platform:               "ios",
		Env:                    "production",
		BundleID:               "local.pebble.mobile",
		PushToken:              "push-tok-race",
		LiveActivityStartToken: "start-tok-race",
		Enabled:                true,
	}))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay, mgr.syncedPushGraceDelay = 0, 0, -1
	defer mgr.Close()

	clock := time.Date(2026, 12, 31, 12, 30, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }
	mgr.SetSelfHostID("predator-a0c1")

	// Start takeover, then immediately revoke BEFORE iOS reports its desktop activity token.
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{
		"items": []map[string]any{{
			"id":           "to_race_1",
			"target":       "local",
			"botId":        "beacon",
			"originHostId": "predator-a0c1",
			"reason":       "CAPTCHA",
		}},
	}})
	clock = clock.Add(2 * time.Second)
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{"items": []map[string]any{}}})
	beforeLate := len(sender.list())

	// Delayed iOS activity token registration arrives 3s later under host alias key.
	clock = clock.Add(3 * time.Second)
	tbMust(t, store.SetPushActivityToken("iphone-race", "desktop:host:predator-a0c1", "late-act-tok"))
	mgr.OnActivityTokenRegistered("iphone-race", "desktop:host:predator-a0c1", "late-act-tok")

	drainTimerQueue := func() {
		t.Helper()
		done := make(chan struct{})
		mgr.enqueueTimerAction(func() { close(done) })
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
			t.Fatal("timed out draining manager timer queue")
		}
	}
	drainTimerQueue()
	lateReqs := sender.list()[beforeLate:]
	if len(lateReqs) != 1 {
		t.Fatalf("expected catch-up immediate end push for delayed token, got %d", len(lateReqs))
	}
	endPl, _ := lateReqs[0].Payload.(APNSPayload)
	tbFailIf(t, lateReqs[0].Token != "late-act-tok" || endPl.APS.Event != "end" || endPl.APS.DismissalDate != clock.Unix(),
		"expected immediate end on late-act-tok with dismissal-date=%d, got req=%+v aps=%+v", clock.Unix(), lateReqs[0], endPl.APS)

	// Unrelated peer desktop token (never ended locally) must NOT trigger spurious end.
	beforeUnrelated := len(sender.list())
	tbMust(t, store.SetPushActivityToken("iphone-race", "desktop:host:other-peer", "other-peer-tok"))
	mgr.OnActivityTokenRegistered("iphone-race", "desktop:host:other-peer", "other-peer-tok")
	drainTimerQueue()
	tbGotEq(t, len(sender.list())-beforeUnrelated, 0, "unrelated peer desktop token must not be ended, got %d pushes")
}

func TestUnifiedSingleCardTakeoverWithRunningBotsDowngradeAndImmediateEnd(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-uni",
		Platform:               "ios",
		Env:                    "production",
		BundleID:               "local.pebble.mobile",
		PushToken:              "push-uni",
		LiveActivityStartToken: "start-uni",
		Enabled:                true,
	}))
	tbMust(t, store.SetPushActivityToken("iphone-uni", unifiedBotActivityKey, "act-uni-1"))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay, mgr.syncedPushGraceDelay = 0, 2*time.Minute, -1
	defer mgr.Close()

	clock := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }
	mgr.SetSelfHostID("mac-mini")
	mgr.SetBotLookup(func(botID string) (BotProfile, bool) {
		switch botID {
		case "forge":
			return BotProfile{ID: "forge", Name: "Forge", Avatar: "pebble-1", Color: "#d9774b", Index: 0}, true
		case "prism":
			return BotProfile{ID: "prism", Name: "Prism", Avatar: "pebble-3", Color: "#5b8bb5", Index: 4}, true
		case "beacon":
			return BotProfile{ID: "beacon", Name: "Beacon", Avatar: "pebble-2", Color: "#c4605e", Index: 6}, true
		}
		return BotProfile{}, false
	})
	mgr.SetTaskLookup(func(taskID string) (TaskProfile, bool) {
		if taskID == "tsk_ph" {
			return TaskProfile{ID: "tsk_ph", BotID: "beacon", Alias: "posthog", Title: "PostHog Login"}, true
		}
		return TaskProfile{}, false
	})

	// 1. Two running bots (plus queued waiting_deps tasks that must stay excluded).
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "forge", Payload: map[string]any{"id": "forge", "name": "Forge", "busy": true}})
	clock = clock.Add(2 * time.Second)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "prism", Payload: map[string]any{"id": "prism", "name": "Prism", "busy": true}})
	mgr.processEvent(rawEvent{Type: "task_created", BotID: "forge", Payload: map[string]any{
		"id": "q-wait-1", "botId": "forge", "status": state.TaskStatusQueued, "currentAction": "waiting_deps",
	}})

	// 2. Takeover arrives with noisy URL + deep path -> MUST update SAME "bots" activity in-place (NEVER push-to-start a second card).
	beforeTakeover := len(sender.list())
	clock = clock.Add(3 * time.Second)
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{
		"items": []map[string]any{{
			"id":           "to_uni_1",
			"target":       "host:predator-a0c1",
			"targetName":   "Predator",
			"botId":        "beacon",
			"botName":      "Beacon",
			"taskId":       "tsk_ph",
			"originHostId": "mac-mini",
			"reason":       "Please solve CAPTCHA at https://us.posthog.com/login?next=/project/999/dashboard (/Users/zippy/Library/Application Support/bot-hub/profile)",
		}},
	}})
	afterTakeover := sender.list()[beforeTakeover:]
	var laStarts, laUpdates int
	var takeoverCS *LiveActivityContentState
	for _, r := range afterTakeover {
		if r.PushType != PushTypeLiveActivity {
			continue
		}
		pl, _ := r.Payload.(APNSPayload)
		switch pl.APS.Event {
		case "start":
			laStarts++
		case "update":
			laUpdates++
			tbGotEq(t, r.Token, "act-uni-1", "unified takeover must update existing bots token, got %q")
			takeoverCS = pl.APS.ContentState
		}
	}
	tbGotEq(t, laStarts, 0, "must NOT push-to-start a second Live Activity when unified card is active, got %d starts")
	tbGotEq(t, laUpdates, 1, "expected 1 in-place update on unified token, got %d")
	tbFailNowIf(t, takeoverCS == nil, "expected takeover content state")
	tbGotEq(t, takeoverCS.Phase, "takeover", "expected phase=takeover, got %q")
	tbGotEq(t, takeoverCS.TakeoverTarget, "host:predator-a0c1", "expected TakeoverTarget preserved, got %q")
	tbGotEq(t, takeoverCS.TakeoverCount, 1, "expected TakeoverCount=1, got %d")
	tbGotEq(t, takeoverCS.TotalActiveBots, 2, "expected 2 other active bots (Forge, Prism), got %d")
	tbFailIf(t, len(takeoverCS.Bots) != 2 || takeoverCS.Bots[0].BotID != "forge" || takeoverCS.Bots[1].BotID != "prism",
		"expected Forge and Prism in other active bots summary, got %+v", takeoverCS.Bots)
	tbFailIf(t, takeoverCS.Bots[0].ActiveSubBotCount != 0, "queued waiting_deps task must remain excluded from ActiveSubBotCount, got %d", takeoverCS.Bots[0].ActiveSubBotCount)
	tbFailIf(t, strings.Contains(takeoverCS.TakeoverReason, "https://") || strings.Contains(takeoverCS.TakeoverReason, "/Users/zippy"),
		"takeoverReason must strip URL query/path noise, got %q", takeoverCS.TakeoverReason)
	tbFailIf(t, !strings.Contains(takeoverCS.TakeoverReason, "us.posthog.com"),
		"takeoverReason should retain clean hostname, got %q", takeoverCS.TakeoverReason)

	// 3. Cancel takeover while Forge & Prism are still running -> immediately downgrades unified card back to running!
	beforeClear := len(sender.list())
	clock = clock.Add(5 * time.Second)
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{"items": []map[string]any{}}})
	clearReqs := sender.list()[beforeClear:]
	if len(clearReqs) != 1 {
		t.Fatalf("expected 1 downgrade update after takeover cancel with running bots, got %d: %+v", len(clearReqs), clearReqs)
	}
	downPl, _ := clearReqs[0].Payload.(APNSPayload)
	tbFailIf(t, downPl.APS.Event != "update" || downPl.APS.ContentState == nil, "expected downgrade update, got %+v", downPl.APS)
	tbGotEq(t, downPl.APS.ContentState.Phase, "running", "expected phase=running after takeover cancel, got %q")
	tbGotEq(t, downPl.APS.ContentState.TotalActiveBots, 2, "expected 2 running bots restored, got %d")
	tbGotEq(t, downPl.APS.ContentState.TakeoverTarget, "", "expected TakeoverTarget cleared, got %q")
}

func TestTakeoverCancelTaskImmediateEndAndDelayedUnifiedTokenCleanup(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{
		DeviceID:               "iphone-cancel",
		Platform:               "ios",
		Env:                    "production",
		BundleID:               "local.pebble.mobile",
		PushToken:              "push-cancel",
		LiveActivityStartToken: "start-cancel",
		Enabled:                true,
	}))
	tbMust(t, store.SetPushActivityToken("iphone-cancel", unifiedBotActivityKey, "act-cancel-1"))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay, mgr.syncedPushGraceDelay = 0, 2*time.Minute, -1
	defer mgr.Close()

	clock := time.Date(2027, 1, 1, 8, 10, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }
	mgr.SetSelfHostID("predator-a0c1")

	// 1. Sub-bot task enters waiting_takeover + takeover event emitted.
	mgr.processEvent(rawEvent{Type: "task_created", BotID: "beacon", Payload: map[string]any{
		"id": "tsk_to_cancel", "botId": "beacon", "alias": "login", "status": state.TaskStatusWaitingTakeover,
	}})
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{
		"items": []map[string]any{{
			"id": "to_c_1", "target": "local", "botId": "beacon", "taskId": "tsk_to_cancel", "originHostId": "predator-a0c1", "reason": "Scan QR",
		}},
	}})

	// 2. CancelTask order: first takeover(items: []), then task_completed(status: cancelled).
	// Even with idleEndDelay = 2m, cancelling a takeover task must IMMEDIATELY end the Live Activity (NOT 2m cooldown).
	clock = clock.Add(10 * time.Second)
	beforeCancel := len(sender.list())
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{"items": []map[string]any{}}})
	mgr.processEvent(rawEvent{Type: "task_completed", BotID: "beacon", Payload: map[string]any{
		"id": "tsk_to_cancel", "botId": "beacon", "status": state.TaskStatusCancelled,
	}})
	cancelReqs := sender.list()[beforeCancel:]
	var sawImmediateEnd bool
	for _, r := range cancelReqs {
		if r.PushType != PushTypeLiveActivity {
			continue
		}
		pl, _ := r.Payload.(APNSPayload)
		if pl.APS.Event == "end" && pl.APS.DismissalDate == clock.Unix() && r.Token == "act-cancel-1" {
			sawImmediateEnd = true
		}
	}
	tbFailIf(t, !sawImmediateEnd, "cancelling waiting_takeover task must immediately end unified LA (dismissal-date=%d), got %+v", clock.Unix(), cancelReqs)

	// 3. Delayed unified "bots" token registration after takeover cancel must trigger catch-up immediate end.
	clock = clock.Add(5 * time.Second)
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{
		"items": []map[string]any{{
			"id": "to_c_2", "target": "local", "botId": "beacon", "originHostId": "predator-a0c1", "reason": "Verify OTP",
		}},
	}})
	clock = clock.Add(2 * time.Second)
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{"items": []map[string]any{}}})
	beforeLate := len(sender.list())

	clock = clock.Add(3 * time.Second)
	tbMust(t, store.SetPushActivityToken("iphone-cancel", unifiedBotActivityKey, "late-unified-tok"))
	mgr.OnActivityTokenRegistered("iphone-cancel", unifiedBotActivityKey, "late-unified-tok")

	done := make(chan struct{})
	mgr.enqueueTimerAction(func() { close(done) })
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out draining manager timer queue")
	}
	lateReqs := sender.list()[beforeLate:]
	if len(lateReqs) != 1 {
		t.Fatalf("expected 1 catch-up immediate end for delayed unified token, got %d: %+v", len(lateReqs), lateReqs)
	}
	latePl, _ := lateReqs[0].Payload.(APNSPayload)
	tbFailIf(t, lateReqs[0].Token != "late-unified-tok" || latePl.APS.Event != "end" || latePl.APS.DismissalDate != clock.Unix(),
		"expected immediate end on late-unified-tok, got req=%+v aps=%+v", lateReqs[0], latePl.APS)

	// 4. Remote host going offline while holding an active takeover clears it and ends unified LA immediately.
	clock = clock.Add(5 * time.Second)
	tbMust(t, store.SetPushActivityToken("iphone-cancel", unifiedBotActivityKey, "act-offline-to"))
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{
		"items": []map[string]any{{
			"id": "to_remote_off", "target": "host:acer", "botId": "beacon", "originHostId": "acer", "reason": "Login",
		}},
	}})
	beforeOffline := len(sender.list())
	clock = clock.Add(4 * time.Second)
	mgr.processEvent(rawEvent{Type: "remote_host_offline", Payload: remoteHostOfflinePayload{HostID: "acer"}})
	offlineReqs := sender.list()[beforeOffline:]
	var sawOfflineEnd bool
	for _, r := range offlineReqs {
		if r.PushType == PushTypeLiveActivity {
			pl, _ := r.Payload.(APNSPayload)
			if pl.APS.Event == "end" && pl.APS.DismissalDate == clock.Unix() && r.Token == "act-offline-to" {
				sawOfflineEnd = true
			}
		}
	}
	tbFailIf(t, !sawOfflineEnd, "remote host offline must immediately clear takeover and end unified LA, got %+v", offlineReqs)
}
