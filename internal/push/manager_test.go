package push

import (
	"bot-hub/internal/state"
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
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
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "push-tok", LiveActivityStartToken: "start-tok", Enabled: true}))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 0
	defer mgr.Close()
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "status": "busy"}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 1 || reqs[0].PushType != PushTypeLiveActivity || reqs[0].Token != "start-tok", "expected push-to-start liveactivity, got %+v", reqs)
	_ = store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-tok")
	mgr.OnActivityTokenRegistered("iphone-1", unifiedBotActivityKey, "act-tok")
	mgr.processEvent(rawEvent{Type: "tool_use", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "tool": "bash"}})
	mgr.processEvent(rawEvent{Type: "tool_use", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "tool": "read"}})
	tbLazyF(t, len(sender.list()) != 1, "expected tool_use within 3s to be throttled, got %d requests", func() []any { return []any{len(sender.list())} })
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "status": "idle"}})
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 2 || reqs[1].Token != "act-tok", "expected end liveactivity on act-tok, got %+v", reqs)
	endPayload, _ := reqs[1].Payload.(APNSPayload)
	tbFailIf(t, endPayload.APS.Event != "end" || endPayload.APS.ContentState.StepCount != 2, "unexpected end payload: %+v", endPayload.APS)
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{"items": []map[string]any{{"id": "tk-1", "target": "local", "reason": "需要扫码登录"}}}})
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 4, "expected 4 total requests after takeover, got %d", len(reqs))
	alertPayload, _ := reqs[2].Payload.(APNSPayload)
	tbFailIf(t, alertPayload.APS.InterruptionLevel != "time-sensitive" || alertPayload.DeepLink != "pebble://desktop?target=local", "unexpected takeover alert payload: %+v", alertPayload)
	mgr.processEvent(rawEvent{Type: "questions", Payload: map[string]any{"items": []map[string]any{{"id": "q-1", "botId": "alpha", "prompt": "Proceed?"}}}})
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 5, "expected 5 total requests after question, got %d", len(reqs))
	qPayload, _ := reqs[4].Payload.(APNSPayload)
	tbFailIf(t, qPayload.DeepLink != "pebble://bot/alpha", "expected question deep link pebble://bot/alpha, got %+v", qPayload)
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
	got, wantParts := compactPreview(raw, 500), []string{"周报汇总", "模块 · 状态", "API · 旧版 正常 详见 文档", "完成 deploy.sh 检查", "引用内容 [1]", "[Image: 架构图]", "[Image]", "∑_i=1^n i = (n(n+1))/2", "展开详情 支持 ⌘K 与 H2O", "[Code]", "[1] 脚注说明，价格 $100 - $200 与 snake_case 保留。"}
	for _, part := range wantParts {
		tbFailIf(t, !strings.Contains(got, part), "compactPreview missing %q in %q", part, got)
	}
	for _, forbidden := range []string{"##", "| :---", "~~", "**", "```", "https://example.com", "$$", `\sum`, `\frac`, "<details>", "<kbd>"} {
		tbFailIf(t, strings.Contains(got, forbidden), "compactPreview still contains %q in %q", forbidden, got)
	}
	trunc := compactPreview("**一二三四五六七八九十**", 6)
	tbFailIf(t, trunc != "一二三四五…", "expected truncated preview '一二三四五…', got %q", trunc)
}
func TestManagerApprovalsAndQuestionTitle(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.bothub.mobile", PushToken: "push-tok", LiveActivityStartToken: "start-tok", Enabled: true}))
	_ = store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-tok")
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 0
	defer mgr.Close()
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "status": "busy"}})
	mgr.processEvent(rawEvent{Type: "approvals", Payload: map[string]any{"items": []map[string]any{{"id": "apr-1", "botId": "alpha", "botName": "Alpha", "toolName": "bash", "summary": "rm -rf /tmp/x"}}}})
	reqs := sender.list()
	var sawAlert, sawApprovalLA bool
	for _, r := range reqs {
		pl, ok := r.Payload.(APNSPayload)
		if !ok {
			continue
		}
		tbIf(r.PushType == PushTypeAlert && pl.Kind == "approval" && pl.APS.InterruptionLevel == "time-sensitive", func() { sawAlert = true })
		tbIf(r.PushType == PushTypeLiveActivity && pl.APS.ContentState.Phase == "approval" && pl.APS.ContentState.StatusText == "Approval required", func() { sawApprovalLA = true })
	}
	tbFailIf(t, !sawAlert || !sawApprovalLA, "missing approval alert/LA: reqs=%+v", reqs)
	before := len(sender.list())
	mgr.processEvent(rawEvent{Type: "approvals", Payload: map[string]any{"items": []map[string]any{}}})
	reqsAfter := sender.list()[before:]
	tbFailNowIf(t, len(reqsAfter) == 0, "expected Live Activity restore when approval cleared")
	restorePl, _ := reqsAfter[0].Payload.(APNSPayload)
	tbFailIf(t, restorePl.APS.ContentState.Phase != "running", "expected restored phase=running, got %+v", restorePl.APS.ContentState)
	beforeQ := len(sender.list())
	mgr.processEvent(rawEvent{Type: "questions", Payload: map[string]any{"items": []map[string]any{{"id": "q-1", "botId": "alpha", "botName": "Alpha", "title": "Confirm branch name"}}}})
	reqsQ := sender.list()[beforeQ:]
	tbFailIf(t, len(reqsQ) != 1, "expected 1 question alert, got %d", len(reqsQ))
	qPl, _ := reqsQ[0].Payload.(APNSPayload)
	tbFailIf(t, qPl.APS.Alert == nil || qPl.APS.Alert.Body != "Confirm branch name", "expected alert body from Title, got %+v", qPl.APS.Alert)
	tbFailIf(t, qPl.APS.MutableContent != 1, "expected mutable-content=1 for NSE badge increment, got %d", qPl.APS.MutableContent)
	tbFailIf(t, qPl.APS.Badge == nil || *qPl.APS.Badge != 1, "expected fallback aps.badge=1, got %+v", qPl.APS.Badge)
	beforeTk := len(sender.list())
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{"items": []map[string]any{{"id": "tk-no-bot", "target": "local", "reason": "Sign in required"}}}})
	reqsTk := sender.list()[beforeTk:]
	var sawTakeoverAlert bool
	for _, r := range reqsTk {
		pl, ok := r.Payload.(APNSPayload)
		if !ok || r.PushType != PushTypeAlert {
			continue
		}
		sawTakeoverAlert = true
		tbFailIf(t, pl.APS.MutableContent != 1 || pl.APS.Badge == nil || *pl.APS.Badge != 1, "expected mutable-content=1 and badge=1 even without botId, got %+v", pl.APS)
	}
	tbFailIf(t, !sawTakeoverAlert, "expected takeover alert without botId, got %+v", reqsTk)
}
func TestManagerMessageAgentReplyAndRoutineTaskReceipts(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "push-tok", Enabled: true}))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()
	mgr.mu.Lock()
	mgr.botNames["alpha"] = "Alpha"
	mgr.botRuns["alpha"] = &botRunState{BotID: "alpha", BotName: "Alpha", StartedAt: time.Now().Add(-10 * time.Second), Busy: true}
	mgr.mu.Unlock()
	mgr.processEvent(rawEvent{Type: "message", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "role": "agent_reply", "from": "bot:alpha", "text": "Intermediate trace"}})
	tbLazyF(t, len(sender.list()) != 0, "expected 0 alerts for agent_reply intermediate trace, got %d", func() []any { return []any{len(sender.list())} })
	mgr.processEvent(rawEvent{Type: "message", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "role": "assistant", "from": "bot:alpha", "text": "Task finished cleanly"}})
	tbLazyF(t, len(sender.list()) != 1, "expected 1 alert for long assistant reply, got %d", func() []any { return []any{len(sender.list())} })
	mgr.mu.Lock()
	delete(mgr.botRuns, "alpha")
	mgr.mu.Unlock()
	for i, tc := range []struct {
		role, from, text string
	}{{"assistant", "routine:Morning Brief", "Daily summary"}, {"assistant", "task:Build PR", "Build succeeded"}, {"assistant", "schedule:nightly", "Nightly report"}, {"assistant", "webhook:github", "Webhook handled"}} {
		before := len(sender.list())
		mgr.processEvent(rawEvent{Type: "message", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "role": tc.role, "from": tc.from, "text": tc.text}})
		tbLazyF(t, len(sender.list()) != before+1, "case %d (%s/%s): expected alert sent, got %d total", func() []any { return []any{i, tc.role, tc.from, len(sender.list())} })
	}
	beforeUser := len(sender.list())
	mgr.processEvent(rawEvent{Type: "message", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "role": "user", "from": "routine:fake", "text": "should not notify"}})
	tbFailIf(t, len(sender.list()) != beforeUser, "user message should not send push alert")
}

type blockingSender struct {
	started, canceled chan struct{}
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
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "push-tok", Enabled: true}))
	sender := &blockingSender{started: make(chan struct{}, 1), canceled: make(chan struct{}, 1)}
	mgr := NewManagerWithSender(store, sender)
	mgr.EnqueueEvent("message", "alpha", map[string]any{"botId": "alpha", "role": "assistant", "from": "routine:daily", "text": "in-flight test"})
	select {
	case <-sender.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for worker to start Send")
	}
	closeStart := time.Now()
	mgr.Close()
	tbDurLe(t, time.Since(closeStart), 2*time.Second, "Close() took too long (%v); expected prompt cancel")
	select {
	case <-sender.canceled:
	default:
		t.Fatal("expected in-flight Send context to be canceled before Close() returned")
	}
	tbMustf(t, store.Close(), "store.Close after mgr.Close: %v")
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
	input, start := b.String(), time.Now()
	out, elapsed := compactPreview(input, 120), time.Since(start)
	tbFailIf(t, elapsed > 250*time.Millisecond, "compactPreview took too long on nested LaTeX (%v); expected linear time", elapsed)
	tbLazyF(t, len([]rune(out)) > 120, "compactPreview output exceeded maxRunes=120: len=%d", func() []any { return []any{len([]rune(out))} })
	startDirect, plain := time.Now(), latexToPlain(strings.Repeat("^{", 20000)+"y"+strings.Repeat("}", 20000))
	tbDurLe(t, time.Since(startDirect), 250*time.Millisecond, "latexToPlain took too long (%v)")
	tbFailIf(t, len(plain) > maxLatexOutputBytes, "latexToPlain exceeded output cap: %d", len(plain))
}
func TestLiveActivityUpdateVsStartNoToolStormAndNonIOSTokenPreserved(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	tbMust(t, err)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "aabbccdd", LiveActivityStartToken: "11223344", Enabled: true}))
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "pixel-1", Platform: "android", Env: "production", BundleID: "com.pebble.android", PushToken: "fcm-android-token-keep-me", Enabled: true}))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 0
	defer mgr.Close()
	mgr.processEvent(rawEvent{Type: "tool_use", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "tool": "bash"}})
	tbLazyF(t, len(sender.list()) != 0, "tool_use with no activity token must not send Push-to-Start, got %+v", func() []any { return []any{sender.list()} })
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-tok-hex"))
	mgr.mu.Lock()
	delete(mgr.botRuns, "alpha")
	mgr.mu.Unlock()
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "status": "busy"}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 1 || reqs[0].Token != "act-tok-hex", "expected 1 Live Activity send to act-tok-hex, got %+v", reqs)
	if laPayload, ok := reqs[0].Payload.(APNSPayload); !ok || laPayload.APS.Event != "update" || laPayload.APS.Attributes != nil || laPayload.APS.AttributesType != "" {
		t.Fatalf("existing activity token must receive event=update with nil attributes, got %+v", laPayload.APS)
	}
	sender.mu.Lock()
	sender.err = ErrInvalidToken
	sender.mu.Unlock()
	before := len(sender.list())
	mgr.processEvent(rawEvent{Type: "message", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "role": "assistant", "from": "routine:daily", "text": "Done"}})
	alertReqs := sender.list()[before:]
	tbFailIf(t, len(alertReqs) != 1 || alertReqs[0].Platform != "ios", "expected alert sent only to ios device, got %+v", alertReqs)
	devices := tbVal(store.ListPushDevices())(t)
	var foundAndroid bool
	for _, d := range devices {
		if d.DeviceID == "pixel-1" {
			foundAndroid = true
			tbFailIf(t, d.PushToken != "fcm-android-token-keep-me", "Android push token was unexpectedly wiped or modified: %q", d.PushToken)
		}
	}
	tbFailNowIf(t, !foundAndroid, "Android device missing from store")
}
func TestManagerLiveActivityCloneAwareLifecycle(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "push-tok", LiveActivityStartToken: "start-tok", Enabled: true}))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 0
	defer mgr.Close()
	clock := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "status": "busy"}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 1 || reqs[0].Token != "start-tok", "expected initial push-to-start Live Activity, got %+v", reqs)
	startPayload, _ := reqs[0].Payload.(APNSPayload)
	tbFailIf(t, startPayload.APS.Event != "start" || startPayload.APS.ContentState.Phase != "running", "unexpected start payload: %+v", startPayload.APS)
	initialStartedAt := startPayload.APS.ContentState.StartedAt
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-tok"))
	mgr.OnActivityTokenRegistered("iphone-1", unifiedBotActivityKey, "act-tok")
	mgr.processEvent(rawEvent{Type: "task_created", BotID: "alpha", Payload: map[string]any{"id": "tsk_1", "botId": "alpha", "alias": "parser", "title": "@parser", "status": state.TaskStatusQueued}})
	mgr.processEvent(rawEvent{Type: "task_created", BotID: "alpha", Payload: map[string]any{"id": "tsk_2", "botId": "alpha", "alias": "verifier", "title": "@verifier", "status": state.TaskStatusQueued}})
	mgr.processEvent(rawEvent{Type: "task_updated", BotID: "alpha", Payload: map[string]any{"id": "tsk_1", "botId": "alpha", "alias": "parser", "status": state.TaskStatusRunning}})
	mgr.processEvent(rawEvent{Type: "task_updated", BotID: "alpha", Payload: map[string]any{"id": "tsk_2", "botId": "alpha", "alias": "verifier", "status": state.TaskStatusRunning}})
	tbLazyF(t, len(sender.list()) != 1, "expected no extra pushes while main bot is still busy, got %d", func() []any { return []any{len(sender.list())} })
	clock = clock.Add(1 * time.Second)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "status": "idle"}})
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 2, "expected 1 Live Activity update when main bot went idle with active clones, got %d total", len(reqs))
	cloneHandoverPl, _ := reqs[1].Payload.(APNSPayload)
	tbFailIf(t, cloneHandoverPl.APS.Event != "update" || cloneHandoverPl.APS.ContentState.Phase != "running", "expected running update (not end!) when clones still active, got %+v", cloneHandoverPl.APS)
	tbFailIf(t, cloneHandoverPl.APS.ContentState.StatusText != "2 sub-bots working", "expected StatusText='2 sub-bots working', got %q", cloneHandoverPl.APS.ContentState.StatusText)
	tbFailIf(t, cloneHandoverPl.APS.ContentState.StartedAt != initialStartedAt, "expected StartedAt preserved across handover: got %v want %v", cloneHandoverPl.APS.ContentState.StartedAt, initialStartedAt)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "status": "idle"}})
	tbLazyF(t, len(sender.list()) != 2, "expected duplicate idle status to be ignored, got %d requests", func() []any { return []any{len(sender.list())} })
	clock = clock.Add(1 * time.Second)
	mgr.processEvent(rawEvent{Type: "task_tool_use", BotID: "alpha", Payload: map[string]any{"taskId": "tsk_1", "botId": "alpha", "tool": "read_file"}})
	tbLazyF(t, len(sender.list()) != 2, "expected task_tool_use within throttle window to be rate-limited, got %d", func() []any { return []any{len(sender.list())} })
	clock = clock.Add(4 * time.Second)
	mgr.processEvent(rawEvent{Type: "task_tool_use", BotID: "alpha", Payload: map[string]any{"taskId": "tsk_1", "botId": "alpha", "tool": "bash"}})
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 3, "expected clone tool_use update after throttle window, got %d", len(reqs))
	toolPl, _ := reqs[2].Payload.(APNSPayload)
	tbFailIf(t, toolPl.APS.Event != "update" || toolPl.APS.ContentState.Phase != "running" || toolPl.APS.ContentState.StepCount != 2, "unexpected clone tool_use payload: %+v", toolPl.APS)
	tbLazyF(t, !strings.Contains(toolPl.APS.ContentState.StatusText, "2 sub-bots") || !strings.Contains(toolPl.APS.ContentState.StatusText, "@parser") || !strings.Contains(toolPl.APS.ContentState.StatusText, "bash"), "expected clone tool status text to mention count, alias, and tool, got %q", func() []any { return []any{toolPl.APS.ContentState.StatusText} })
	clock = clock.Add(1 * time.Second)
	mgr.processEvent(rawEvent{Type: "task_updated", BotID: "alpha", Payload: map[string]any{"id": "tsk_1", "botId": "alpha", "alias": "parser", "status": state.TaskStatusWaiting}})
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 4, "expected Live Activity update when active clone count dropped 2->1, got %d", len(reqs))
	oneLeftPl, _ := reqs[3].Payload.(APNSPayload)
	tbFailIf(t, oneLeftPl.APS.Event != "update" || oneLeftPl.APS.ContentState.Phase != "running", "expected running update with 1 clone still active, got %+v", oneLeftPl.APS)
	tbFailIf(t, oneLeftPl.APS.ContentState.StatusText != "1 sub-bot working (@verifier)", "expected StatusText='1 sub-bot working (@verifier)', got %q", oneLeftPl.APS.ContentState.StatusText)
	clock = clock.Add(4 * time.Second)
	mgr.processEvent(rawEvent{Type: "task_tool_use", BotID: "alpha", Payload: map[string]any{"taskId": "tsk_2", "botId": "alpha", "tool": "go test"}})
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 5, "expected single-clone tool update, got %d", len(reqs))
	singleToolPl, _ := reqs[4].Payload.(APNSPayload)
	tbFailIf(t, singleToolPl.APS.ContentState.StatusText != "@verifier: Running go test" || singleToolPl.APS.ContentState.StepCount != 3, "unexpected single-clone tool payload: %+v", singleToolPl.APS.ContentState)
	clock = clock.Add(1 * time.Second)
	mgr.processEvent(rawEvent{Type: "task_completed", BotID: "alpha", Payload: map[string]any{"id": "tsk_2", "botId": "alpha", "alias": "verifier", "status": state.TaskStatusCompleted}})
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 6, "expected end Live Activity when last clone completed, got %d", len(reqs))
	endPl, _ := reqs[5].Payload.(APNSPayload)
	tbFailIf(t, endPl.APS.Event != "end" || endPl.APS.ContentState.Phase != "completed" || endPl.APS.ContentState.StatusText != "Completed" || endPl.APS.ContentState.StepCount != 3 || endPl.APS.ContentState.StartedAt != initialStartedAt, "unexpected end Live Activity payload: %+v", endPl.APS)
	clock = clock.Add(5 * time.Second)
	mgr.processEvent(rawEvent{Type: "task_tool_use", BotID: "alpha", Payload: map[string]any{"taskId": "tsk_2", "botId": "alpha", "tool": "late_tool"}})
	tbLazyF(t, len(sender.list()) != 6, "stray task_tool_use after completion must not send push, got %d", func() []any { return []any{len(sender.list())} })
}
func TestManagerLiveActivityCloneOnlyApprovalAndMainResume(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "push-tok", LiveActivityStartToken: "start-tok", Enabled: true}))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 0
	defer mgr.Close()
	clock := time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }
	mgr.processEvent(rawEvent{Type: "task_created", BotID: "beta", Payload: map[string]any{"id": "tsk_bg", "botId": "beta", "alias": "researcher", "status": state.TaskStatusRunning}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 1 || reqs[0].Token != "start-tok", "expected clone-only start Live Activity, got %+v", reqs)
	bgStart, _ := reqs[0].Payload.(APNSPayload)
	tbFailIf(t, bgStart.APS.Event != "start" || bgStart.APS.ContentState.StatusText != "1 sub-bot working (@researcher)", "unexpected clone-only start payload: %+v", bgStart.APS)
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-beta"))
	mgr.OnActivityTokenRegistered("iphone-1", unifiedBotActivityKey, "act-beta")
	mgr.processEvent(rawEvent{Type: "task_updated", BotID: "beta", Payload: map[string]any{"id": "tsk_bg", "botId": "beta", "alias": "researcher", "status": state.TaskStatusWaitingApproval}})
	tbLazyF(t, len(sender.list()) != 1, "waiting_approval should keep clone active without ending LA, got %+v", func() []any { return []any{sender.list()} })
	mgr.processEvent(rawEvent{Type: "approvals", Payload: map[string]any{"items": []map[string]any{{"id": "apr_bg", "botId": "beta", "botName": "Beta", "taskId": "tsk_bg", "taskAlias": "researcher", "toolName": "bash"}}}})
	beforeClear := len(sender.list())
	mgr.processEvent(rawEvent{Type: "approvals", Payload: map[string]any{"items": []map[string]any{}}})
	afterClear := sender.list()[beforeClear:]
	tbFailIf(t, len(afterClear) != 1, "expected Live Activity restore after clone approval cleared, got %+v", afterClear)
	restorePl, _ := afterClear[0].Payload.(APNSPayload)
	tbFailIf(t, restorePl.APS.Event != "update" || restorePl.APS.ContentState.Phase != "running", "expected restored phase=running for active clone, got %+v", restorePl.APS)
	beforePause := len(sender.list())
	mgr.processEvent(rawEvent{Type: "task_updated", BotID: "beta", Payload: map[string]any{"id": "tsk_bg", "botId": "beta", "alias": "researcher", "status": state.TaskStatusPausedQuota}})
	afterPause := sender.list()[beforePause:]
	tbFailIf(t, len(afterPause) != 1, "expected end Live Activity on paused_quota when main bot idle, got %+v", afterPause)
	pauseEndPl, _ := afterPause[0].Payload.(APNSPayload)
	tbFailIf(t, pauseEndPl.APS.Event != "end" || pauseEndPl.APS.ContentState.Phase != "completed", "unexpected end payload on paused_quota: %+v", pauseEndPl.APS)
	beforeB := len(sender.list())
	mgr.processEvent(rawEvent{Type: "task_created", BotID: "beta", Payload: map[string]any{"id": "tsk_b2", "botId": "beta", "alias": "builder", "status": state.TaskStatusRunning}})
	tbMust(t, store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-beta-2"))
	mgr.OnActivityTokenRegistered("iphone-1", unifiedBotActivityKey, "act-beta-2")
	clock = clock.Add(2 * time.Second)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "beta", Payload: map[string]any{"id": "beta", "name": "Beta", "status": "busy"}})
	bReqs := sender.list()[beforeB:]
	tbFailIf(t, len(bReqs) != 2, "expected start + update when main bot resumed during active clone, got %d", len(bReqs))
	resumePl, _ := bReqs[1].Payload.(APNSPayload)
	tbFailIf(t, resumePl.APS.Event != "update" || resumePl.APS.ContentState.StatusText != "Thinking…", "expected Thinking… update on main bot resume, got %+v", resumePl.APS)
	mgr.processEvent(rawEvent{Type: "task_completed", BotID: "beta", Payload: map[string]any{"id": "tsk_b2", "botId": "beta", "status": state.TaskStatusCompleted}})
	tbLazyF(t, len(sender.list()) != beforeB+2, "clone completion while main bot is busy must not end Live Activity, got %+v", func() []any { return []any{sender.list()[beforeB:]} })
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "beta", Payload: map[string]any{"id": "beta", "name": "Beta", "status": "idle"}})
	finalReqs := sender.list()[beforeB+2:]
	tbFailIf(t, len(finalReqs) != 1, "expected final end Live Activity when main bot went idle, got %+v", finalReqs)
	finalEnd, _ := finalReqs[0].Payload.(APNSPayload)
	tbFailIf(t, finalEnd.APS.Event != "end" || finalEnd.APS.ContentState.Phase != "completed", "unexpected final end payload: %+v", finalEnd.APS)
}
func TestManagerRoutineRunErrorPushesAlert(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "push-tok", Enabled: true}))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "clover", Payload: map[string]any{"id": "clover", "name": "Clover", "status": "idle"}})
	mgr.processEvent(rawEvent{Type: "routine_run", BotID: "clover", Payload: map[string]any{"botId": "clover", "routineId": "tg-checkin", "routineName": "TG Daily Checkin", "status": "ok"}})
	tbGotEq(t, len(sender.list()), 0, "expected no direct push for status=ok routine_run, got %d")
	mgr.processEvent(rawEvent{Type: "routine_run", BotID: "clover", Payload: map[string]any{"botId": "clover", "routineId": "tg-checkin", "routineName": "TG Daily Checkin", "status": "error", "error": "session not authorized"}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 1 || reqs[0].PushType != PushTypeAlert, "expected 1 alert push for routine error, got %+v", reqs)
	pl, ok := reqs[0].Payload.(APNSPayload)
	tbLazyF(t, !ok || pl.Kind != "routine_error" || pl.APS.Alert == nil, "unexpected routine error payload: %+v", func() []any { return []any{reqs[0].Payload} })
	tbFailIf(t, pl.APS.Alert.Title != "Clover · TG Daily Checkin" || pl.APS.Alert.Body != "session not authorized", "unexpected routine error alert: %+v", pl.APS.Alert)
	tbFailIf(t, pl.APS.MutableContent != 1 || pl.APS.ThreadID != "bot-clover" || pl.BotName != "Clover" || pl.BotAvatar != "blob" || pl.BotColor == "", "expected mutable-content and bot avatar metadata on routine error, got %+v", pl)
}
func TestManagerAlertIncludesBotAvatarMetadataAndMutableContent(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "push-tok", Enabled: true}))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	defer mgr.Close()
	mgr.SetBotLookup(func(botID string) (BotProfile, bool) {
		switch botID {
		case "coder":
			return BotProfile{ID: "coder", Name: "Code Reviewer", Avatar: "pebble-3", Color: "#5b8def", Index: 1}, true
		case "writer":
			return BotProfile{ID: "writer", Name: "Writer", Avatar: "", Color: "", Index: 2}, true
		default:
			return BotProfile{}, false
		}
	})
	mgr.processEvent(rawEvent{Type: "message", BotID: "coder", Payload: map[string]any{"botId": "coder", "role": "assistant", "from": "routine:review", "text": "PR #42 looks clean"}})
	mgr.processEvent(rawEvent{Type: "message", BotID: "writer", Payload: map[string]any{"botId": "writer", "role": "assistant", "from": "task:draft", "text": "Draft ready"}})
	mgr.processEvent(rawEvent{Type: "takeover", Payload: map[string]any{"items": []map[string]any{{"id": "tk-bot", "target": "virtual:1", "botId": "coder", "reason": "Sign in"}}}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) < 3, "expected at least 3 push requests, got %d", len(reqs))
	coderPl, _ := reqs[0].Payload.(APNSPayload)
	tbFailIf(t, coderPl.APS.MutableContent != 1 || coderPl.APS.ThreadID != "bot-coder", "expected mutable-content=1 and thread-id=bot-coder, got %+v", coderPl.APS)
	tbFailIf(t, coderPl.BotName != "Code Reviewer" || coderPl.BotAvatar != "pebble-3" || coderPl.BotColor != "#5b8def", "unexpected custom bot avatar metadata: %+v", coderPl)
	if writerPl, _ := reqs[1].Payload.(APNSPayload); writerPl.BotName != "Writer" || writerPl.BotAvatar != "blob" || writerPl.BotColor != botPaletteColors[2] {
		t.Fatalf("expected indexed palette color %s for writer, got %+v", botPaletteColors[2], writerPl)
	}
	tkPl, _ := reqs[2].Payload.(APNSPayload)
	tbFailIf(t, tkPl.Kind != "takeover" || tkPl.BotID != "coder" || tkPl.BotAvatar != "pebble-3" || tkPl.BotColor != "#5b8def", "expected takeover push to inherit bot avatar metadata, got %+v", tkPl)
	tbFailIf(t, tkPl.DeepLink != "pebble://desktop?target=virtual%3A1&bot=coder", "expected escaped takeover deep link with bot, got %q", tkPl.DeepLink)
	if len(reqs) >= 4 {
		laPl, _ := reqs[3].Payload.(APNSPayload)
		tbFailIf(t, laPl.Kind != "desktop" || laPl.BotID != "coder" || laPl.APS.Attributes == nil || laPl.APS.Attributes.BotID != "coder" || laPl.APS.ContentState == nil || laPl.APS.ContentState.BotID != "coder", "expected takeover live activity to carry botId=coder, got %+v", laPl)
	}
}
func TestManagerLiveActivityBotIdentityAndQueuedUpdates(t *testing.T) {
	t.Parallel()
	store := tbVal(state.NewStore(filepath.Join(t.TempDir(), "sessions.json")))(t)
	defer store.Close()
	tbMust(t, store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "push-tok", LiveActivityStartToken: "start-tok", Enabled: true}))
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay, mgr.idleEndDelay = 0, 0
	defer mgr.Close()
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "coder", Payload: map[string]any{"id": "coder", "name": "Code Bot", "avatar": "pebble-3", "color": "#5b8bb5", "busy": true, "queued": 0}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 1 || reqs[0].PushType != PushTypeLiveActivity, "expected 1 push-to-start live activity, got %+v", reqs)
	startPl, _ := reqs[0].Payload.(APNSPayload)
	tbFailIf(t, startPl.APS.Attributes == nil || startPl.APS.Attributes.BotAvatar != "pebble-3" || startPl.APS.Attributes.BotColor != "#5b8bb5", "expected bot avatar & color in attributes, got %+v", startPl.APS.Attributes)
	_ = store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-tok")
	mgr.OnActivityTokenRegistered("iphone-1", unifiedBotActivityKey, "act-tok")
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "coder", Payload: map[string]any{"id": "coder", "name": "Code Bot", "avatar": "pebble-3", "color": "#5b8bb5", "busy": true, "queued": 2}})
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 2, "expected queued count change to push update, got %d requests", len(reqs))
	if updPl, _ := reqs[1].Payload.(APNSPayload); updPl.APS.Event != "update" || updPl.APS.ContentState == nil || updPl.APS.ContentState.QueuedCount != 2 {
		t.Fatalf("expected queuedCount=2 in update payload, got %+v", updPl.APS)
	}
	mgr.mu.Lock()
	mgr.botRuns["coder"].LastPushAt = time.Now().Add(-10 * time.Second)
	mgr.lastBotPushAt = time.Now().Add(-10 * time.Second)
	mgr.mu.Unlock()
	for _, tool := range []string{"read_file", "read_file", "grep", "edit_file", "bash"} {
		mgr.processEvent(rawEvent{Type: "tool_use", BotID: "coder", Payload: map[string]any{"botId": "coder", "tool": tool}})
	}
	mgr.mu.Lock()
	mgr.botRuns["coder"].LastPushAt = time.Now().Add(-10 * time.Second)
	mgr.lastBotPushAt = time.Now().Add(-10 * time.Second)
	mgr.mu.Unlock()
	mgr.processEvent(rawEvent{Type: "tool_use", BotID: "coder", Payload: map[string]any{"botId": "coder", "tool": "web_search"}})
	reqs = sender.list()
	lastPl, _ := reqs[len(reqs)-1].Payload.(APNSPayload)
	tbFailIf(t, lastPl.APS.ContentState == nil, "expected content state on tool_use push, got %+v", lastPl.APS)
	wantTools, gotTools := []string{"read_file", "grep", "edit_file", "bash", "web_search"}, lastPl.APS.ContentState.RecentTools
	tbFailIf(t, len(gotTools) != len(wantTools), "expected recentTools=%v, got %v", wantTools, gotTools)
	for i := range wantTools {
		tbFailIf(t, gotTools[i] != wantTools[i], "expected recentTools[%d]=%q, got %q (all=%v)", i, wantTools[i], gotTools[i], gotTools)
	}
}

func TestManagerCloneHandoverPushToStartAndCompletionAlerts(t *testing.T) {
	t.Parallel()
	store, err := state.NewStore(filepath.Join(t.TempDir(), "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.UpsertPushDevice(state.PushDevice{DeviceID: "iphone-1", Platform: "ios", Env: "sandbox", BundleID: "local.pebble.mobile", PushToken: "push-tok", LiveActivityStartToken: "start-tok", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	sender := &mockSender{}
	mgr := NewManagerWithSender(store, sender)
	mgr.startDebounceDelay = 0
	mgr.idleEndDelay = 0
	defer mgr.Close()
	clock := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return clock }

	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "status": "busy"}})
	mgr.processEvent(rawEvent{Type: "task_created", BotID: "alpha", Payload: map[string]any{"id": "tsk_wake", "botId": "alpha", "alias": "builder", "status": state.TaskStatusRunning, "delivery": state.TaskDeliveryWake}})
	clock = clock.Add(pushToStartCooldown + time.Second)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "status": "idle"}})
	reqs := sender.list()
	tbFailIf(t, len(reqs) != 2 || reqs[1].PushType != PushTypeLiveActivity || reqs[1].Token != "start-tok", "expected handover push-to-start, got %+v", reqs)
	handoverPl, _ := reqs[1].Payload.(APNSPayload)
	tbFailIf(t, handoverPl.APS.Event != "start" || handoverPl.APS.ContentState.StatusText != "1 sub-bot working (@builder)", "unexpected handover payload: %+v", handoverPl.APS)

	if err := store.SetPushActivityToken("iphone-1", unifiedBotActivityKey, "act-tok"); err != nil {
		t.Fatal(err)
	}
	mgr.OnActivityTokenRegistered("iphone-1", unifiedBotActivityKey, "act-tok")
	clock = clock.Add(10 * time.Second)
	mgr.processEvent(rawEvent{Type: "task_completed", BotID: "alpha", Payload: map[string]any{"id": "tsk_wake", "botId": "alpha", "alias": "builder", "status": state.TaskStatusCompleted, "delivery": state.TaskDeliveryWake, "output": "All tests passed"}})
	reqs = sender.list()
	tbFailIf(t, len(reqs) != 3, "expected live activity end on wake completion, got %d", len(reqs))
	endPl, _ := reqs[2].Payload.(APNSPayload)
	tbFailIf(t, endPl.APS.Event != "end" || endPl.APS.ContentState.Summary != "@builder: All tests passed", "expected task summary in ended Live Activity, got %+v", endPl.APS.ContentState)

	clock = clock.Add(1 * time.Second)
	mgr.processEvent(rawEvent{Type: "bot_status", BotID: "alpha", Payload: map[string]any{"id": "alpha", "name": "Alpha", "status": "busy"}})
	clock = clock.Add(2 * time.Second)
	mgr.processEvent(rawEvent{Type: "message", BotID: "alpha", Payload: map[string]any{"botId": "alpha", "role": "assistant", "text": "Builder finished and tests pass."}})
	foundWakeAlert := false
	for _, r := range sender.list() {
		if r.PushType == PushTypeAlert {
			if pl, ok := r.Payload.(APNSPayload); ok && pl.Kind == "bot_message" && pl.APS.Alert != nil && pl.APS.Alert.Body == "Builder finished and tests pass." {
				foundWakeAlert = true
			}
		}
	}
	tbFailIf(t, !foundWakeAlert, "expected fast main-bot reply after wake task completion to send push alert")

	mgr.processEvent(rawEvent{Type: "task_completed", BotID: "alpha", Payload: map[string]any{"id": "tsk_silent", "botId": "alpha", "alias": "scanner", "status": state.TaskStatusCompleted, "delivery": state.TaskDeliverySilent, "output": "Scan complete"}})
	mgr.processEvent(rawEvent{Type: "task_completed", BotID: "alpha", Payload: map[string]any{"id": "tsk_fail", "botId": "alpha", "alias": "deployer", "status": state.TaskStatusFailed, "delivery": state.TaskDeliveryWake, "error": "exit status 1"}})
	foundSilent, foundFailed := false, false
	for _, r := range sender.list() {
		if r.PushType != PushTypeAlert {
			continue
		}
		pl, _ := r.Payload.(APNSPayload)
		if pl.Kind == "task_completed" && pl.APS.Alert != nil && pl.APS.Alert.Title == "Alpha · @scanner" && pl.APS.Alert.Body == "Scan complete" {
			foundSilent = true
		}
		if pl.Kind == "task_failed" && pl.APS.Alert != nil && pl.APS.Alert.Title == "Alpha · @deployer" && pl.APS.Alert.Body == "exit status 1" {
			foundFailed = true
		}
	}
	tbFailIf(t, !foundSilent, "expected task_completed alert for silent sub-bot")
	tbFailIf(t, !foundFailed, "expected task_failed alert for failed sub-bot")
}
