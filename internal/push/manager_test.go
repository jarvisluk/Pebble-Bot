package push

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/state"
)

type mockSender struct {
	mu   sync.Mutex
	reqs []SendRequest
	err  error
}

func (m *mockSender) Mode() string { return "direct" }

func (m *mockSender) Send(_ context.Context, req SendRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reqs = append(m.reqs, req)
	return m.err
}

func (m *mockSender) list() []SendRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]SendRequest, len(m.reqs))
	copy(out, m.reqs)
	return out
}

func TestManagerLiveActivityThrottleAndTakeover(t *testing.T) {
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

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()

	mgr.processEvent(rawEvent{
		Type:  "bot_status",
		BotID: "alpha",
		Payload: map[string]any{
			"id":     "alpha",
			"name":   "Alpha",
			"status": "busy",
		},
	})
	reqs := sender.list()
	if len(reqs) != 1 || reqs[0].PushType != PushTypeLiveActivity || reqs[0].Token != "start-tok" {
		t.Fatalf("expected push-to-start liveactivity, got %+v", reqs)
	}

	_ = store.SetPushActivityToken("iphone-1", "bot:alpha", "act-tok")
	mgr.processEvent(rawEvent{Type: "tool_use", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "tool": "bash"}})
	mgr.processEvent(rawEvent{Type: "tool_use", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "tool": "read"}})
	if len(sender.list()) != 1 {
		t.Fatalf("expected tool_use within 3s to be throttled, got %d requests", len(sender.list()))
	}

	mgr.processEvent(rawEvent{
		Type:  "bot_status",
		BotID: "alpha",
		Payload: map[string]any{
			"id":     "alpha",
			"name":   "Alpha",
			"status": "idle",
		},
	})
	reqs = sender.list()
	if len(reqs) != 2 || reqs[1].Token != "act-tok" {
		t.Fatalf("expected end liveactivity on act-tok, got %+v", reqs)
	}
	endPayload, _ := reqs[1].Payload.(APNSPayload)
	if endPayload.APS.Event != "end" || endPayload.APS.ContentState.StepCount != 2 {
		t.Fatalf("unexpected end payload: %+v", endPayload.APS)
	}

	mgr.processEvent(rawEvent{
		Type: "takeover",
		Payload: map[string]any{
			"items": []map[string]any{
				{"id": "tk-1", "target": "local", "reason": "需要扫码登录"},
			},
		},
	})
	reqs = sender.list()
	if len(reqs) != 4 {
		t.Fatalf("expected 4 total requests after takeover, got %d", len(reqs))
	}
	alertPayload, _ := reqs[2].Payload.(APNSPayload)
	if alertPayload.APS.InterruptionLevel != "time-sensitive" || alertPayload.DeepLink != "pebble://desktop?target=local" {
		t.Fatalf("unexpected takeover alert payload: %+v", alertPayload)
	}

	mgr.processEvent(rawEvent{
		Type: "questions",
		Payload: map[string]any{
			"items": []map[string]any{
				{"id": "q-1", "botId": "alpha", "prompt": "Proceed?"},
			},
		},
	})
	reqs = sender.list()
	if len(reqs) != 5 {
		t.Fatalf("expected 5 total requests after question, got %d", len(reqs))
	}
	qPayload, _ := reqs[4].Payload.(APNSPayload)
	if qPayload.DeepLink != "pebble://bot/alpha" {
		t.Fatalf("expected question deep link pebble://bot/alpha, got %+v", qPayload)
	}
}

func TestCompactPreviewStripsMarkdown(t *testing.T) {
	t.Parallel()
	raw := `## 周报汇总

| 模块 | 状态 |
| :--- | ---: |
| **API** | ~~旧版~~ *正常*<br>详见 [文档](https://example.com) |

- [x] 完成 ` + "`deploy.sh`" + ` 检查
> 引用内容 [^1]

![架构图](https://example.com/a.png) ![](local.png)

$$
\sum_{i=1}^{n} i = \frac{n(n+1)}{2}
$$

<details><summary>展开详情</summary>支持 <kbd>⌘K</kbd> 与 H<sub>2</sub>O</details>

` + "```go\nfmt.Println(1)\n```" + `

[^1]: 脚注说明，价格 $100 - $200 与 snake_case 保留。`

	got := compactPreview(raw, 500)
	wantParts := []string{
		"周报汇总",
		"模块 · 状态",
		"API · 旧版 正常 详见 文档",
		"完成 deploy.sh 检查",
		"引用内容 [1]",
		"[Image: 架构图]",
		"[Image]",
		"∑_i=1^n i = (n(n+1))/2",
		"展开详情 支持 ⌘K 与 H2O",
		"[Code]",
		"[1] 脚注说明，价格 $100 - $200 与 snake_case 保留。",
	}
	for _, part := range wantParts {
		if !strings.Contains(got, part) {
			t.Fatalf("compactPreview missing %q in %q", part, got)
		}
	}
	for _, forbidden := range []string{"##", "| :---", "~~", "**", "```", "https://example.com", "$$", `\sum`, `\frac`, "<details>", "<kbd>"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("compactPreview still contains %q in %q", forbidden, got)
		}
	}

	trunc := compactPreview("**一二三四五六七八九十**", 6)
	if trunc != "一二三四五…" {
		t.Fatalf("expected truncated preview '一二三四五…', got %q", trunc)
	}
}

func TestManagerApprovalsAndQuestionTitle(t *testing.T) {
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
		BundleID:               "local.bothub.mobile",
		PushToken:              "push-tok",
		LiveActivityStartToken: "start-tok",
		Enabled:                true,
	}); err != nil {
		t.Fatal(err)
	}
	_ = store.SetPushActivityToken("iphone-1", "bot:alpha", "act-tok")

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()

	mgr.processEvent(rawEvent{
		Type:    "bot_status",
		BotID:   "alpha",
		Payload: map[string]any{"id": "alpha", "name": "Alpha", "status": "busy"},
	})

	mgr.processEvent(rawEvent{
		Type: "approvals",
		Payload: map[string]any{
			"items": []map[string]any{
				{"id": "apr-1", "botId": "alpha", "botName": "Alpha", "toolName": "bash", "summary": "rm -rf /tmp/x"},
			},
		},
	})

	reqs := sender.list()
	var sawAlert, sawApprovalLA bool
	for _, r := range reqs {
		pl, ok := r.Payload.(APNSPayload)
		if !ok {
			continue
		}
		if r.PushType == PushTypeAlert && pl.Kind == "approval" && pl.APS.InterruptionLevel == "time-sensitive" {
			sawAlert = true
		}
		if r.PushType == PushTypeLiveActivity && pl.APS.ContentState.Phase == "approval" && pl.APS.ContentState.StatusText == "Approval required" {
			sawApprovalLA = true
		}
	}
	if !sawAlert || !sawApprovalLA {
		t.Fatalf("missing approval alert/LA: reqs=%+v", reqs)
	}

	before := len(sender.list())
	mgr.processEvent(rawEvent{
		Type:    "approvals",
		Payload: map[string]any{"items": []map[string]any{}},
	})
	reqsAfter := sender.list()[before:]
	if len(reqsAfter) == 0 {
		t.Fatal("expected Live Activity restore when approval cleared")
	}
	restorePl, _ := reqsAfter[0].Payload.(APNSPayload)
	if restorePl.APS.ContentState.Phase != "running" {
		t.Fatalf("expected restored phase=running, got %+v", restorePl.APS.ContentState)
	}

	beforeQ := len(sender.list())
	mgr.processEvent(rawEvent{
		Type: "questions",
		Payload: map[string]any{
			"items": []map[string]any{
				{"id": "q-1", "botId": "alpha", "botName": "Alpha", "title": "Confirm branch name"},
			},
		},
	})
	reqsQ := sender.list()[beforeQ:]
	if len(reqsQ) != 1 {
		t.Fatalf("expected 1 question alert, got %d", len(reqsQ))
	}
	qPl, _ := reqsQ[0].Payload.(APNSPayload)
	if qPl.APS.Alert == nil || qPl.APS.Alert.Body != "Confirm branch name" {
		t.Fatalf("expected alert body from Title, got %+v", qPl.APS.Alert)
	}
}

func TestManagerMessageAgentReplyAndRoutineTaskReceipts(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if err := store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-1",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "push-tok",
		Enabled:   true,
	}); err != nil {
		t.Fatal(err)
	}

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()

	mgr.mu.Lock()
	mgr.botNames["alpha"] = "Alpha"
	mgr.botRuns["alpha"] = &botRunState{
		BotID:     "alpha",
		BotName:   "Alpha",
		StartedAt: time.Now().Add(-10 * time.Second),
		Busy:      true,
	}
	mgr.mu.Unlock()

	mgr.processEvent(rawEvent{
		Type:  "message",
		BotID: "alpha",
		Payload: map[string]any{
			"botId": "alpha",
			"role":  "agent_reply",
			"from":  "bot:alpha",
			"text":  "Task finished cleanly",
		},
	})
	if len(sender.list()) != 1 {
		t.Fatalf("expected 1 alert for long agent_reply, got %d", len(sender.list()))
	}

	mgr.mu.Lock()
	delete(mgr.botRuns, "alpha")
	mgr.mu.Unlock()

	for i, tc := range []struct {
		role string
		from string
		text string
	}{
		{"assistant", "routine:Morning Brief", "Daily summary"},
		{"assistant", "task:Build PR", "Build succeeded"},
		{"agent_reply", "schedule:nightly", "Nightly report"},
		{"assistant", "webhook:github", "Webhook handled"},
	} {
		before := len(sender.list())
		mgr.processEvent(rawEvent{
			Type:  "message",
			BotID: "alpha",
			Payload: map[string]any{
				"botId": "alpha",
				"role":  tc.role,
				"from":  tc.from,
				"text":  tc.text,
			},
		})
		if len(sender.list()) != before+1 {
			t.Fatalf("case %d (%s/%s): expected alert sent, got %d total", i, tc.role, tc.from, len(sender.list()))
		}
	}

	beforeUser := len(sender.list())
	mgr.processEvent(rawEvent{
		Type:  "message",
		BotID: "alpha",
		Payload: map[string]any{
			"botId": "alpha",
			"role":  "user",
			"from":  "routine:fake",
			"text":  "should not notify",
		},
	})
	if len(sender.list()) != beforeUser {
		t.Fatalf("user message should not send push alert")
	}
}

type blockingSender struct {
	started  chan struct{}
	canceled chan struct{}
}

func (b *blockingSender) Mode() string { return "direct" }

func (b *blockingSender) Send(ctx context.Context, _ SendRequest) error {
	select {
	case b.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	select {
	case b.canceled <- struct{}{}:
	default:
	}
	return ctx.Err()
}

func TestManagerCloseCancelsInFlightSendAndWaits(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-1",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "push-tok",
		Enabled:   true,
	}); err != nil {
		t.Fatal(err)
	}

	sender := &blockingSender{
		started:  make(chan struct{}, 1),
		canceled: make(chan struct{}, 1),
	}
	mgr := NewManagerWithSender(store, sender)

	mgr.EnqueueEvent("message", "alpha", map[string]any{
		"botId": "alpha",
		"role":  "assistant",
		"from":  "routine:daily",
		"text":  "in-flight test",
	})

	select {
	case <-sender.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for worker to start Send")
	}

	closeStart := time.Now()
	mgr.Close()
	if elapsed := time.Since(closeStart); elapsed > 2*time.Second {
		t.Fatalf("Close() took too long (%v); expected prompt cancel", elapsed)
	}

	select {
	case <-sender.canceled:
	default:
		t.Fatal("expected in-flight Send context to be canceled before Close() returned")
	}

	if err := store.Close(); err != nil {
		t.Fatalf("store.Close after mgr.Close: %v", err)
	}

	nilMgr := NewManagerWithSender(nil, nil)
	nilMgr.Close()
}

func TestCompactPreviewNestedLatexRunsInLinearTime(t *testing.T) {
	t.Parallel()
	const depth = 30000
	var b strings.Builder
	b.Grow(depth*3 + 16)
	b.WriteString("$$")
	for i := 0; i < depth; i++ {
		b.WriteString("^{")
	}
	b.WriteByte('x')
	for i := 0; i < depth; i++ {
		b.WriteByte('}')
	}
	b.WriteString("$$")
	input := b.String()

	start := time.Now()
	out := compactPreview(input, 120)
	elapsed := time.Since(start)
	if elapsed > 250*time.Millisecond {
		t.Fatalf("compactPreview took too long on nested LaTeX (%v); expected linear time", elapsed)
	}
	if len([]rune(out)) > 120 {
		t.Fatalf("compactPreview output exceeded maxRunes=120: len=%d", len([]rune(out)))
	}
	startDirect := time.Now()
	plain := latexToPlain(strings.Repeat("^{", 20000) + "y" + strings.Repeat("}", 20000))
	if d := time.Since(startDirect); d > 250*time.Millisecond {
		t.Fatalf("latexToPlain took too long (%v)", d)
	}
	if len(plain) > maxLatexOutputBytes {
		t.Fatalf("latexToPlain exceeded output cap: %d", len(plain))
	}
}

func TestLiveActivityUpdateVsStartNoToolStormAndNonIOSTokenPreserved(t *testing.T) {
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
		PushToken:              "aabbccdd",
		LiveActivityStartToken: "11223344",
		Enabled:                true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "pixel-1",
		Platform:  "android",
		Env:       "production",
		BundleID:  "com.pebble.android",
		PushToken: "fcm-android-token-keep-me",
		Enabled:   true,
	}); err != nil {
		t.Fatal(err)
	}

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()

	mgr.processEvent(rawEvent{
		Type:    "tool_use",
		BotID:   "alpha",
		Payload: map[string]any{"botId": "alpha", "tool": "bash"},
	})
	if len(sender.list()) != 0 {
		t.Fatalf("tool_use with no activity token must not send Push-to-Start, got %+v", sender.list())
	}

	if err := store.SetPushActivityToken("iphone-1", "bot:alpha", "act-tok-hex"); err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	delete(mgr.botRuns, "alpha")
	mgr.mu.Unlock()
	mgr.processEvent(rawEvent{
		Type:    "bot_status",
		BotID:   "alpha",
		Payload: map[string]any{"id": "alpha", "name": "Alpha", "status": "busy"},
	})
	reqs := sender.list()
	if len(reqs) != 1 || reqs[0].Token != "act-tok-hex" {
		t.Fatalf("expected 1 Live Activity send to act-tok-hex, got %+v", reqs)
	}
	laPayload, ok := reqs[0].Payload.(APNSPayload)
	if !ok || laPayload.APS.Event != "update" || laPayload.APS.Attributes != nil || laPayload.APS.AttributesType != "" {
		t.Fatalf("existing activity token must receive event=update with nil attributes, got %+v", laPayload.APS)
	}

	sender.mu.Lock()
	sender.err = ErrInvalidToken
	sender.mu.Unlock()

	before := len(sender.list())
	mgr.processEvent(rawEvent{
		Type:  "message",
		BotID: "alpha",
		Payload: map[string]any{
			"botId": "alpha",
			"role":  "assistant",
			"from":  "routine:daily",
			"text":  "Done",
		},
	})
	alertReqs := sender.list()[before:]
	if len(alertReqs) != 1 || alertReqs[0].Platform != "ios" {
		t.Fatalf("expected alert sent only to ios device, got %+v", alertReqs)
	}
	devices, err := store.ListPushDevices()
	if err != nil {
		t.Fatal(err)
	}
	var foundAndroid bool
	for _, d := range devices {
		if d.DeviceID == "pixel-1" {
			foundAndroid = true
			if d.PushToken != "fcm-android-token-keep-me" {
				t.Fatalf("Android push token was unexpectedly wiped or modified: %q", d.PushToken)
			}
		}
	}
	if !foundAndroid {
		t.Fatal("Android device missing from store")
	}
}

func TestManagerRoutineRunErrorPushesAlert(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if err := store.UpsertPushDevice(state.PushDevice{
		DeviceID:  "iphone-1",
		Platform:  "ios",
		Env:       "sandbox",
		BundleID:  "local.pebble.mobile",
		PushToken: "push-tok",
		Enabled:   true,
	}); err != nil {
		t.Fatal(err)
	}

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()

	mgr.processEvent(rawEvent{
		Type:    "bot_status",
		BotID:   "clover",
		Payload: map[string]any{"id": "clover", "name": "Clover", "status": "idle"},
	})
	mgr.processEvent(rawEvent{
		Type:  "routine_run",
		BotID: "clover",
		Payload: map[string]any{
			"botId":       "clover",
			"routineId":   "tg-checkin",
			"routineName": "TG Daily Checkin",
			"status":      "ok",
		},
	})
	if got := len(sender.list()); got != 0 {
		t.Fatalf("expected no direct push for status=ok routine_run, got %d", got)
	}

	mgr.processEvent(rawEvent{
		Type:  "routine_run",
		BotID: "clover",
		Payload: map[string]any{
			"botId":       "clover",
			"routineId":   "tg-checkin",
			"routineName": "TG Daily Checkin",
			"status":      "error",
			"error":       "session not authorized",
		},
	})
	reqs := sender.list()
	if len(reqs) != 1 || reqs[0].PushType != PushTypeAlert {
		t.Fatalf("expected 1 alert push for routine error, got %+v", reqs)
	}
	pl, ok := reqs[0].Payload.(APNSPayload)
	if !ok || pl.Kind != "routine_error" || pl.APS.Alert == nil {
		t.Fatalf("unexpected routine error payload: %+v", reqs[0].Payload)
	}
	if pl.APS.Alert.Title != "Clover · TG Daily Checkin" || pl.APS.Alert.Body != "session not authorized" {
		t.Fatalf("unexpected routine error alert: %+v", pl.APS.Alert)
	}
}

func TestManagerLiveActivityBotIdentityAndQueuedUpdates(t *testing.T) {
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

	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()

	mgr.processEvent(rawEvent{
		Type:  "bot_status",
		BotID: "coder",
		Payload: map[string]any{
			"id":     "coder",
			"name":   "Code Bot",
			"avatar": "pebble-3",
			"color":  "#5b8bb5",
			"busy":   true,
			"queued": 0,
		},
	})
	reqs := sender.list()
	if len(reqs) != 1 || reqs[0].PushType != PushTypeLiveActivity {
		t.Fatalf("expected 1 push-to-start live activity, got %+v", reqs)
	}
	startPl, _ := reqs[0].Payload.(APNSPayload)
	if startPl.APS.Attributes == nil ||
		startPl.APS.Attributes.BotAvatar != "pebble-3" ||
		startPl.APS.Attributes.BotColor != "#5b8bb5" {
		t.Fatalf("expected bot avatar & color in attributes, got %+v", startPl.APS.Attributes)
	}

	_ = store.SetPushActivityToken("iphone-1", "bot:coder", "act-tok")
	mgr.processEvent(rawEvent{
		Type:  "bot_status",
		BotID: "coder",
		Payload: map[string]any{
			"id":     "coder",
			"name":   "Code Bot",
			"avatar": "pebble-3",
			"color":  "#5b8bb5",
			"busy":   true,
			"queued": 2,
		},
	})
	reqs = sender.list()
	if len(reqs) != 2 {
		t.Fatalf("expected queued count change to push update, got %d requests", len(reqs))
	}
	updPl, _ := reqs[1].Payload.(APNSPayload)
	if updPl.APS.Event != "update" || updPl.APS.ContentState == nil || updPl.APS.ContentState.QueuedCount != 2 {
		t.Fatalf("expected queuedCount=2 in update payload, got %+v", updPl.APS)
	}

	mgr.mu.Lock()
	mgr.botRuns["coder"].LastPushAt = time.Now().Add(-10 * time.Second)
	mgr.mu.Unlock()
	for _, tool := range []string{"read_file", "read_file", "grep", "edit_file", "bash"} {
		mgr.processEvent(rawEvent{
			Type:    "tool_use",
			BotID:   "coder",
			Payload: map[string]any{"botId": "coder", "tool": tool},
		})
	}
	mgr.mu.Lock()
	mgr.botRuns["coder"].LastPushAt = time.Now().Add(-10 * time.Second)
	mgr.mu.Unlock()
	mgr.processEvent(rawEvent{
		Type:    "tool_use",
		BotID:   "coder",
		Payload: map[string]any{"botId": "coder", "tool": "web_search"},
	})
	reqs = sender.list()
	lastPl, _ := reqs[len(reqs)-1].Payload.(APNSPayload)
	if lastPl.APS.ContentState == nil {
		t.Fatalf("expected content state on tool_use push, got %+v", lastPl.APS)
	}
	wantTools := []string{"read_file", "grep", "edit_file", "bash", "web_search"}
	gotTools := lastPl.APS.ContentState.RecentTools
	if len(gotTools) != len(wantTools) {
		t.Fatalf("expected recentTools=%v, got %v", wantTools, gotTools)
	}
	for i := range wantTools {
		if gotTools[i] != wantTools[i] {
			t.Fatalf("expected recentTools[%d]=%q, got %q (all=%v)", i, wantTools[i], gotTools[i], gotTools)
		}
	}
}
