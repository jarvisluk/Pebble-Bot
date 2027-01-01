package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/state"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func newTestRemoteLiveHub(t *testing.T, hostID string) (*Hub, *time.Time) {
	t.Helper()
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "bots.json")
	raw := `{"primaryBotId":"alpha","bots":[{"id":"alpha","name":"Alpha","workspace":"./workspaces/alpha","harness":"opencode"}]}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, _, err := config.Load(tmp, cfgPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	store, err := state.NewStore(filepath.Join(tmp, "hub.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	_ = store.GetOrCreateHostID(hostID)
	msgStore, _ := state.NewMessageStore(filepath.Join(tmp, "messages"))
	reg := harness.NewRegistry()
	h := New(cfg, store, msgStore, reg)
	curNow := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	h.setNowFunc(func() time.Time { return curNow })
	t.Cleanup(func() { h.Close() })
	return h, &curNow
}

func TestRemoteLiveBotOverlayAndExpiry(t *testing.T) {
	h, initialNow := newTestRemoteLiveHub(t, "node-b")
	baseNow := *initialNow
	var clockNanos atomic.Int64
	clockNanos.Store(baseNow.UnixNano())
	h.setNowFunc(func() time.Time { return time.Unix(0, clockNanos.Load()).UTC() })
	now := &baseNow

	var localLiveHookCalls atomic.Int32
	h.SetOnLocalLiveEvent(func(Event) {
		localLiveHookCalls.Add(1)
	})

	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)

	startedMs := now.UnixMilli()
	h.ApplyRemoteLiveBotState(RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		LiveTurn: &LiveTurnStatus{
			TurnID:    "sess-1:1:100",
			SessionID: "sess-1",
			Turn:      1,
			StartedAt: startedMs,
		},
		UpdatedAt: startedMs,
	})

	if localLiveHookCalls.Load() != 0 {
		t.Fatalf("remote live state must not trigger onLocalLiveEvent (echo), got %d", localLiveHookCalls.Load())
	}

	select {
	case ev := <-ch:
		if ev.Type != "bot_status" || ev.BotID != "alpha" {
			t.Fatalf("unexpected event: %+v", ev)
		}
		st, ok := ev.Payload.(BotStatus)
		if !ok || !st.Busy || st.LiveTurn == nil || st.LiveTurn.TurnID != "sess-1:1:100" {
			t.Fatalf("unexpected bot_status payload: %+v", ev.Payload)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for local SSE bot_status")
	}

	toolPayload, _ := json.Marshal(map[string]any{
		"botId":     "alpha",
		"tool":      "bash",
		"turnId":    "sess-1:1:100",
		"sessionId": "sess-1",
		"turn":      1,
		"seq":       1,
		"tools":     []string{"bash"},
		"toolCount": 1,
		"startedAt": startedMs,
	})
	h.ApplyRemoteLiveEvent("node-a", "tool_use", "alpha", toolPayload)

	chunkPayload, _ := json.Marshal(map[string]any{
		"botId":       "alpha",
		"turnId":      "sess-1:1:100",
		"sessionId":   "sess-1",
		"turn":        1,
		"chunk":       "checking logs...",
		"segmentSeq":  1,
		"interimKind": "prose",
		"interimText": "checking logs...",
		"startedAt":   startedMs,
	})
	h.ApplyRemoteLiveEvent("node-a", "turn_chunk", "alpha", chunkPayload)

	planPayload, _ := json.Marshal(map[string]any{
		"botId":  "alpha",
		"turnId": "sess-1:1:100",
		"plan":   map[string]any{"done": 1, "total": 3, "current": "Run tests"},
	})
	h.ApplyRemoteLiveEvent("node-a", "turn_plan", "alpha", planPayload)

	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 {
		t.Fatalf("Status(alpha): err=%v len=%d", err, len(sts))
	}
	st := sts[0]
	if !st.Busy || st.LiveTurn == nil {
		t.Fatalf("expected overlaid remote busy + liveTurn, got %+v", st)
	}
	if st.LiveTurn.ToolCount != 1 || st.LiveTurn.LastTool != "bash" {
		t.Fatalf("expected tool_use overlay, got %+v", st.LiveTurn)
	}
	if st.LiveTurn.Text != "checking logs..." || st.LiveTurn.InterimText != "checking logs..." {
		t.Fatalf("expected turn_chunk overlay, got %+v", st.LiveTurn)
	}
	if st.LiveTurn.Plan == nil || st.LiveTurn.Plan.Done != 1 || st.LiveTurn.Plan.Total != 3 {
		t.Fatalf("expected turn_plan overlay, got %+v", st.LiveTurn.Plan)
	}

	clockNanos.Store(baseNow.Add(remoteBotLiveTTL + time.Second).UnixNano())
	if reaped := h.ReapExpiredRemoteLiveStates(); reaped != 1 {
		t.Fatalf("ReapExpiredRemoteLiveStates() = %d, want 1", reaped)
	}

	sts, err = h.Status("alpha")
	if err != nil || len(sts) != 1 {
		t.Fatalf("Status(alpha) after reap: err=%v len=%d", err, len(sts))
	}
	if sts[0].Busy || sts[0].LiveTurn != nil {
		t.Fatalf("expected idle after TTL expiry, got %+v", sts[0])
	}
}

func TestRemoteLiveReconcileAndTaskOverlay(t *testing.T) {
	h, initialNow := newTestRemoteLiveHub(t, "node-b")
	baseNow := *initialNow
	var clockNanos atomic.Int64
	clockNanos.Store(baseNow.UnixNano())
	h.setNowFunc(func() time.Time { return time.Unix(0, clockNanos.Load()).UTC() })
	now := &baseNow

	task := state.BotTask{
		ID:        "task-remote-1",
		BotID:     "alpha",
		Kind:      state.TaskKindWorker,
		Title:     "Remote Subtask",
		Status:    state.TaskStatusRunning,
		CreatedAt: now.Format(time.RFC3339),
	}
	rawTask, _ := json.Marshal(task)
	h.ApplyRemoteLiveEvent("node-a", "task_created", "alpha", rawTask)

	rawChunk, _ := json.Marshal(map[string]any{
		"taskId": "task-remote-1",
		"botId":  "alpha",
		"chunk":  "working hard",
	})
	h.ApplyRemoteLiveEvent("node-a", "task_chunk", "alpha", rawChunk)

	gotTask, err := h.GetTask("task-remote-1")
	if err != nil || gotTask == nil {
		t.Fatalf("GetTask(task-remote-1): err=%v", err)
	}
	if gotTask.LiveText != "working hard" {
		t.Fatalf("expected LiveText 'working hard', got %q", gotTask.LiveText)
	}

	list, err := h.ListTasks("alpha", state.TaskListFilter{Limit: 20})
	if err != nil || len(list) != 1 || list[0].ID != "task-remote-1" {
		t.Fatalf("ListTasks unexpected: err=%v list=%+v", err, list)
	}

	h.ReconcileRemoteLiveHost("node-a", nil, nil)
	if h.HasRemoteLiveStates() {
		t.Fatalf("expected empty remote live states after empty reconcile")
	}
	// Remote task ledger records persist across live-state expiry/reconcile clear
	// so surviving nodes never lose visibility or return 404, while ephemeral
	// live streaming buffers are cleared.
	list, err = h.ListTasks("alpha", state.TaskListFilter{Limit: 20})
	if err != nil || len(list) != 1 || list[0].ID != "task-remote-1" {
		t.Fatalf("expected persisted remote task after reconcile clear, got %+v (err=%v)", list, err)
	}
	if list[0].LiveText != "" {
		t.Fatalf("expected ephemeral LiveText cleared after reconcile, got %q", list[0].LiveText)
	}
}

func TestRemoteLiveSecretRequestsOverlayLookupAndExpiry(t *testing.T) {
	if !IsCrossNodeLiveEvent("secret_requests") {
		t.Fatal("expected secret_requests to be classified as a cross-node live event")
	}
	h, initialNow := newTestRemoteLiveHub(t, "node-b")
	baseNow := *initialNow
	var clockNanos atomic.Int64
	clockNanos.Store(baseNow.UnixNano())
	h.setNowFunc(func() time.Time { return time.Unix(0, clockNanos.Load()).UTC() })
	now := &baseNow

	var echoCalls atomic.Int32
	h.SetOnLocalLiveEvent(func(Event) {
		echoCalls.Add(1)
	})

	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)

	remoteItem := PendingSecretRequest{
		ID:        "sec_remote_1",
		BotID:     "alpha",
		BotName:   "Alpha",
		Label:     "Test GitHub Token",
		Preset:    SecretPresetAPIToken,
		Delivery:  SecretDeliveryFile,
		CreatedAt: now.Format(time.RFC3339Nano),
	}
	payload, err := json.Marshal(map[string]any{"items": []PendingSecretRequest{remoteItem}})
	if err != nil {
		t.Fatalf("marshal secret_requests: %v", err)
	}
	h.ApplyRemoteLiveEvent("node-a", "secret_requests", "", payload)

	if echoCalls.Load() != 0 {
		t.Fatalf("remote secret_requests must not echo to onLocalLiveEvent, got %d", echoCalls.Load())
	}

	select {
	case ev := <-ch:
		if ev.Type != "secret_requests" {
			t.Fatalf("expected secret_requests event, got %q", ev.Type)
		}
		p, ok := ev.Payload.(SecretRequestsPayload)
		if !ok {
			t.Fatalf("unexpected payload type: %T", ev.Payload)
		}
		if len(p.Items) != 1 || p.Items[0].ID != "sec_remote_1" {
			t.Fatalf("unexpected secret_requests items: %+v", p.Items)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for local SSE secret_requests")
	}

	if got := h.ListSecrets(""); len(got) != 1 || got[0].ID != "sec_remote_1" {
		t.Fatalf("ListSecrets(\"\") unexpected: %+v", got)
	}
	if got := h.ListSecrets("alpha"); len(got) != 1 || got[0].ID != "sec_remote_1" {
		t.Fatalf("ListSecrets(\"alpha\") unexpected: %+v", got)
	}
	if got := h.ListSecrets("other"); len(got) != 0 {
		t.Fatalf("ListSecrets(\"other\") expected empty, got %+v", got)
	}
	if origin, ok := h.LookupRemoteSecretOrigin("sec_remote_1"); !ok || origin != "node-a" {
		t.Fatalf("LookupRemoteSecretOrigin = (%q, %v), want (node-a, true)", origin, ok)
	}
	if !h.HasRemoteLiveStates() {
		t.Fatal("expected HasRemoteLiveStates() == true while remote secret is pending")
	}

	clockNanos.Store(baseNow.Add(remoteSecretLiveTTL + time.Second).UnixNano())
	if reaped := h.ReapExpiredRemoteLiveStates(); reaped != 1 {
		t.Fatalf("expected 1 reaped secret entry, got %d", reaped)
	}
	if got := h.ListSecrets(""); len(got) != 0 {
		t.Fatalf("expected empty ListSecrets after expiry, got %+v", got)
	}
	if _, ok := h.LookupRemoteSecretOrigin("sec_remote_1"); ok {
		t.Fatal("expected expired secret origin lookup to return false")
	}
}

func TestRemoteLiveQuestionsAndApprovalsOverlayLookupAndExpiry(t *testing.T) {
	if !IsCrossNodeLiveEvent("questions") || !IsCrossNodeLiveEvent("approvals") {
		t.Fatal("expected questions and approvals to be classified as cross-node live events")
	}
	h, initialNow := newTestRemoteLiveHub(t, "node-b")
	baseNow := *initialNow
	var clockNanos atomic.Int64
	clockNanos.Store(baseNow.UnixNano())
	h.setNowFunc(func() time.Time { return time.Unix(0, clockNanos.Load()).UTC() })
	now := &baseNow
	var echoCalls atomic.Int32
	h.SetOnLocalLiveEvent(func(evt Event) {
		echoCalls.Add(1)
	})

	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)

	remoteQ := PendingQuestion{
		ID:        "q_remote_1",
		BotID:     "alpha",
		BotName:   "Alpha",
		Title:     "Choose branch",
		CreatedAt: now.Format(time.RFC3339Nano),
	}
	qPayload, err := json.Marshal(map[string]any{"items": []PendingQuestion{remoteQ}})
	if err != nil {
		t.Fatalf("marshal questions: %v", err)
	}
	h.ApplyRemoteLiveEvent("node-a", "questions", "", qPayload)

	remoteA := PendingApproval{
		ID:        "apr_remote_1",
		BotID:     "alpha",
		BotName:   "Alpha",
		ToolName:  "bash",
		Kind:      "execute",
		Title:     "Run test",
		CreatedAt: now.Format(time.RFC3339Nano),
	}
	aPayload, err := json.Marshal(map[string]any{"items": []PendingApproval{remoteA}})
	if err != nil {
		t.Fatalf("marshal approvals: %v", err)
	}
	h.ApplyRemoteLiveEvent("node-a", "approvals", "", aPayload)

	if echoCalls.Load() != 0 {
		t.Fatalf("remote questions/approvals must not echo to onLocalLiveEvent, got %d", echoCalls.Load())
	}

	gotQEvent, gotAEvent := false, false
	deadline := time.After(time.Second)
	for !(gotQEvent && gotAEvent) {
		select {
		case ev := <-ch:
			if ev.Type == "questions" {
				gotQEvent = true
			} else if ev.Type == "approvals" {
				gotAEvent = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for local SSE events (gotQ=%v gotA=%v)", gotQEvent, gotAEvent)
		}
	}

	if got := h.ListQuestions("alpha"); len(got) != 1 || got[0].ID != "q_remote_1" {
		t.Fatalf("ListQuestions(\"alpha\") unexpected: %+v", got)
	}
	if got := h.ListQuestions("other"); len(got) != 0 {
		t.Fatalf("ListQuestions(\"other\") expected empty, got %+v", got)
	}
	if origin, ok := h.LookupRemoteQuestionOrigin("q_remote_1"); !ok || origin != "node-a" {
		t.Fatalf("LookupRemoteQuestionOrigin = (%q, %v), want (node-a, true)", origin, ok)
	}

	if got := h.ListApprovals("alpha"); len(got) != 1 || got[0].ID != "apr_remote_1" {
		t.Fatalf("ListApprovals(\"alpha\") unexpected: %+v", got)
	}
	if got := h.ListApprovals("other"); len(got) != 0 {
		t.Fatalf("ListApprovals(\"other\") expected empty, got %+v", got)
	}
	if origin, ok := h.LookupRemoteApprovalOrigin("apr_remote_1"); !ok || origin != "node-a" {
		t.Fatalf("LookupRemoteApprovalOrigin = (%q, %v), want (node-a, true)", origin, ok)
	}

	if !h.HasRemoteLiveStates() {
		t.Fatal("expected HasRemoteLiveStates() == true while remote question/approval are pending")
	}

	clockNanos.Store(baseNow.Add(remoteSecretLiveTTL + time.Second).UnixNano())
	if reaped := h.ReapExpiredRemoteLiveStates(); reaped != 2 {
		t.Fatalf("expected 2 reaped entries (question+approval), got %d", reaped)
	}
	if got := h.ListQuestions(""); len(got) != 0 {
		t.Fatalf("expected empty ListQuestions after expiry, got %+v", got)
	}
	if got := h.ListApprovals(""); len(got) != 0 {
		t.Fatalf("expected empty ListApprovals after expiry, got %+v", got)
	}
}

func TestRemoteLiveTakeoversOverlayLookupAndExpiry(t *testing.T) {
	if !IsCrossNodeLiveEvent("takeover") {
		t.Fatal("expected takeover to be classified as a cross-node live event")
	}
	h, initialNow := newTestRemoteLiveHub(t, "node-b")
	baseNow := *initialNow
	var clockNanos atomic.Int64
	clockNanos.Store(baseNow.UnixNano())
	h.setNowFunc(func() time.Time { return time.Unix(0, clockNanos.Load()).UTC() })

	var echoCalls atomic.Int32
	h.SetOnLocalLiveEvent(func(Event) {
		echoCalls.Add(1)
	})

	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)

	remoteTK := desktop.TakeoverRequest{
		ID:        "tk_remote_1",
		Target:    "local",
		BotID:     "alpha",
		BotName:   "Alpha",
		Reason:    "Scan QR code",
		CreatedAt: baseNow.Format(time.RFC3339Nano),
	}
	payload, err := json.Marshal(map[string]any{"items": []desktop.TakeoverRequest{remoteTK}})
	if err != nil {
		t.Fatalf("marshal takeover: %v", err)
	}
	h.ApplyRemoteLiveEvent("node-a", "takeover", "", payload)

	if echoCalls.Load() != 0 {
		t.Fatalf("remote takeover must not echo to onLocalLiveEvent, got %d", echoCalls.Load())
	}

	select {
	case ev := <-ch:
		if ev.Type != "takeover" {
			t.Fatalf("expected takeover event, got %q", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for local SSE takeover event")
	}

	if got := h.ListTakeovers(); len(got) != 1 || got[0].ID != "tk_remote_1" {
		t.Fatalf("ListTakeovers() unexpected: %+v", got)
	}
	if origin, ok := h.LookupRemoteTakeoverOrigin("tk_remote_1"); !ok || origin != "node-a" {
		t.Fatalf("LookupRemoteTakeoverOrigin(id) = (%q, %v), want (node-a, true)", origin, ok)
	}
	if origin, ok := h.LookupRemoteTakeoverOrigin("alpha"); !ok || origin != "node-a" {
		t.Fatalf("LookupRemoteTakeoverOrigin(botId) = (%q, %v), want (node-a, true)", origin, ok)
	}
	if !h.HasRemoteLiveStates() {
		t.Fatal("expected HasRemoteLiveStates() == true while remote takeover is pending")
	}

	clockNanos.Store(baseNow.Add(remoteSecretLiveTTL + time.Second).UnixNano())
	if reaped := h.ReapExpiredRemoteLiveStates(); reaped != 1 {
		t.Fatalf("expected 1 reaped takeover entry, got %d", reaped)
	}
	if got := h.ListTakeovers(); len(got) != 0 {
		t.Fatalf("expected empty ListTakeovers after expiry, got %+v", got)
	}
}

func TestRemoteLiveTakeoverNormalizesTargetsDeviceIDAndTargetName(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "state.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		StateFile:   filepath.Join(tmp, "state.json"),
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{{ID: "node-a", Label: "Mac mini"}},
		},
		Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: tmp, Harness: "opencode"}},
	}
	h := New(cfg, store, nil, harness.NewRegistry())
	t.Cleanup(func() { h.Close() })

	subID, ch := h.Subscribe()
	defer h.Unsubscribe(subID)

	now := time.Now().UTC().Format(time.RFC3339Nano)
	h.ApplyRemoteTakeovers("node-a", []desktop.TakeoverRequest{
		{
			ID:        "tk_local_on_a",
			Target:    "local",
			BotID:     "alpha",
			TaskID:    "tsk_remote_local",
			DeviceID:  "local",
			Reason:    "Scan QR",
			CreatedAt: now,
		},
		{
			ID:        "tk_virt_on_a",
			Target:    "virtual:work",
			BotID:     "alpha",
			TaskID:    "tsk_remote_virt",
			DeviceID:  "",
			Reason:    "Passkey prompt",
			CreatedAt: now,
		},
	})

	select {
	case ev := <-ch:
		if ev.Type != "takeover" {
			t.Fatalf("expected takeover event, got %q", ev.Type)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for takeover SSE broadcast")
	}

	got := h.ListTakeovers()
	if len(got) != 2 {
		t.Fatalf("expected 2 remote takeovers, got %+v", got)
	}
	byID := map[string]desktop.TakeoverRequest{}
	for _, it := range got {
		byID[it.ID] = it
	}
	loc := byID["tk_local_on_a"]
	if loc.Target != "host:node-a" || loc.OriginHostID != "node-a" || loc.DeviceID != "host:node-a" || loc.TargetName != "Mac mini" {
		t.Fatalf("unexpected normalized local remote takeover: %+v", loc)
	}
	virt := byID["tk_virt_on_a"]
	if virt.Target != "host:node-a:virtual:work" || virt.OriginHostID != "node-a" || virt.DeviceID != "host:node-a:virtual:work" || virt.TargetName != "Mac mini · Virtual Screen work" {
		t.Fatalf("unexpected normalized virtual remote takeover: %+v", virt)
	}

	// LookupRemoteTakeoverOrigin must also resolve by TaskID for cross-host revoke forwarding.
	if origin, ok := h.LookupRemoteTakeoverOrigin("tsk_remote_local"); !ok || origin != "node-a" {
		t.Fatalf("LookupRemoteTakeoverOrigin(taskId) = (%q, %v), want (node-a, true)", origin, ok)
	}

	// Updating TargetName must be detected as a change by itemEqual and broadcast SSE.
	h.ApplyRemoteTakeovers("node-a", []desktop.TakeoverRequest{
		{
			ID:         "tk_local_on_a",
			Target:     "local",
			TargetName: "Mac mini Office",
			BotID:      "alpha",
			TaskID:     "tsk_remote_local",
			DeviceID:   "local",
			Reason:     "Scan QR",
			CreatedAt:  now,
		},
		{
			ID:        "tk_virt_on_a",
			Target:    "virtual:work",
			BotID:     "alpha",
			TaskID:    "tsk_remote_virt",
			DeviceID:  "",
			Reason:    "Passkey prompt",
			CreatedAt: now,
		},
	})
	select {
	case ev := <-ch:
		if ev.Type != "takeover" {
			t.Fatalf("expected takeover event on TargetName update, got %q", ev.Type)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for takeover SSE broadcast after TargetName update")
	}
	for _, it := range h.ListTakeovers() {
		if it.ID == "tk_local_on_a" && it.TargetName != "Mac mini Office" {
			t.Fatalf("expected updated TargetName='Mac mini Office', got %+v", it)
		}
	}
}

func TestRemoteLiveBotStatusNilLiveTurnDoesNotClonePreviousTurn(t *testing.T) {
	h, initialNow := newTestRemoteLiveHub(t, "node-b")
	baseNow := *initialNow
	var clockNanos atomic.Int64
	clockNanos.Store(baseNow.UnixNano())
	h.setNowFunc(func() time.Time { return time.Unix(0, clockNanos.Load()).UTC() })

	t1Ms := baseNow.UnixMilli()
	h.ApplyRemoteLiveBotState(RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		LiveTurn: &LiveTurnStatus{
			TurnID:         "sess-1:1:1000",
			SessionID:      "sess-1",
			Turn:           1,
			StartedAt:      t1Ms,
			AfterMessageID: "msg-u1",
			Text:           "Turn 1 reply body",
			SegmentSeq:     1,
			InterimKind:    "prose",
			InterimText:    "Turn 1 reply body",
		},
		UpdatedAt: t1Ms,
	})

	// Next turn begins on remote host: bot_status(busy=true, liveTurn=nil) arrives before startLiveTurn.
	// Must NOT clone Turn 1's LiveTurn text or startedAt onto the new turn!
	t2Ms := baseNow.Add(2 * time.Second).UnixMilli()
	clockNanos.Store(baseNow.Add(2 * time.Second).UnixNano())
	h.ApplyRemoteLiveBotState(RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		LiveTurn:   nil,
		UpdatedAt:  t2Ms,
	})

	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 {
		t.Fatalf("Status(alpha): err=%v len=%d", err, len(sts))
	}
	if !sts[0].Busy {
		t.Fatalf("expected busy=true during turn 2 startup, got %+v", sts[0])
	}
	if sts[0].LiveTurn != nil {
		t.Fatalf("bot_status(busy=true, liveTurn=nil) must NOT clone previous turn's LiveTurn, got %+v", sts[0].LiveTurn)
	}
}

func TestRemoteLiveTurnSteeredAndStaleEventIsolation(t *testing.T) {
	h, initialNow := newTestRemoteLiveHub(t, "node-b")
	baseNow := *initialNow
	var clockNanos atomic.Int64
	clockNanos.Store(baseNow.UnixNano())
	h.setNowFunc(func() time.Time { return time.Unix(0, clockNanos.Load()).UTC() })

	t1Ms := baseNow.UnixMilli()
	h.ApplyRemoteLiveBotState(RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		LiveTurn: &LiveTurnStatus{
			TurnID:         "sess-1:1:1000",
			SessionID:      "sess-1",
			Turn:           1,
			StartedAt:      t1Ms,
			AfterMessageID: "msg-u1",
			Text:           "Turn 1 reply body",
			SegmentSeq:     1,
			InterimKind:    "prose",
			InterimText:    "Turn 1 reply body",
		},
		UpdatedAt: t1Ms,
	})

	// Steer event advances to new anchor msg-u2 and epoch s1 -> must reset remote LiveTurn text/timer.
	t2Ms := baseNow.Add(5 * time.Second).UnixMilli()
	clockNanos.Store(baseNow.Add(5 * time.Second).UnixNano())
	steerPayload, _ := json.Marshal(TurnSteeredPayload{
		BotID:          "alpha",
		MessageID:      "msg-u2",
		SessionID:      "sess-1",
		Turn:           1,
		TurnID:         "sess-1:1:2000:s1",
		AfterMessageID: "msg-u2",
		StartedAt:      t2Ms,
	})
	h.ApplyRemoteLiveEvent("node-a", "turn_steered", "alpha", steerPayload)

	sts, err := h.Status("alpha")
	if err != nil || len(sts) != 1 || sts[0].LiveTurn == nil {
		t.Fatalf("Status(alpha) after turn_steered: err=%v sts=%+v", err, sts)
	}
	if sts[0].LiveTurn.TurnID != "sess-1:1:2000:s1" || sts[0].LiveTurn.AfterMessageID != "msg-u2" {
		t.Fatalf("expected updated turn_steered identity, got %+v", sts[0].LiveTurn)
	}
	if sts[0].LiveTurn.Text != "" || sts[0].LiveTurn.InterimText != "" {
		t.Fatalf("turn_steered must clear pre-steer prose, got %+v", sts[0].LiveTurn)
	}
	if sts[0].LiveTurn.StartedAt != t2Ms {
		t.Fatalf("turn_steered must reset StartedAt=%d, got %d", t2Ms, sts[0].LiveTurn.StartedAt)
	}

	// Delayed pre-steer chunk and tool_use must be dropped and never clobber post-steer LiveTurn.
	staleChunk, _ := json.Marshal(map[string]any{
		"botId":          "alpha",
		"turnId":         "sess-1:1:1000",
		"sessionId":      "sess-1",
		"turn":           1,
		"afterMessageId": "msg-u1",
		"chunk":          "stale pre-steer chunk",
		"segmentSeq":     1,
		"interimKind":    "prose",
		"interimText":    "stale pre-steer chunk",
	})
	h.ApplyRemoteLiveEvent("node-a", "turn_chunk", "alpha", staleChunk)

	staleTool, _ := json.Marshal(map[string]any{
		"botId":          "alpha",
		"turnId":         "sess-1:1:1000",
		"sessionId":      "sess-1",
		"turn":           1,
		"afterMessageId": "msg-u1",
		"tool":           "bash",
		"seq":            1,
	})
	h.ApplyRemoteLiveEvent("node-a", "tool_use", "alpha", staleTool)

	sts, _ = h.Status("alpha")
	if sts[0].LiveTurn.TurnID != "sess-1:1:2000:s1" || sts[0].LiveTurn.Text != "" || sts[0].LiveTurn.ToolCount != 0 {
		t.Fatalf("stale pre-steer events must not clobber post-steer LiveTurn, got %+v", sts[0].LiveTurn)
	}

	// Turn 2 starts -> delayed Turn 1 bot_status must not regress Turn 2.
	t3Ms := baseNow.Add(8 * time.Second).UnixMilli()
	clockNanos.Store(baseNow.Add(8 * time.Second).UnixNano())
	h.ApplyRemoteLiveBotState(RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		LiveTurn: &LiveTurnStatus{
			TurnID:         "sess-1:2:3000",
			SessionID:      "sess-1",
			Turn:           2,
			StartedAt:      t3Ms,
			AfterMessageID: "msg-u3",
		},
		UpdatedAt: t3Ms,
	})
	h.ApplyRemoteLiveBotState(RemoteBotLiveState{
		OriginHost: "node-a",
		BotID:      "alpha",
		Busy:       true,
		LiveTurn: &LiveTurnStatus{
			TurnID:         "sess-1:1:2000:s1",
			SessionID:      "sess-1",
			Turn:           1,
			StartedAt:      t2Ms,
			AfterMessageID: "msg-u2",
			Text:           "late turn 1 snapshot",
		},
		UpdatedAt: t3Ms + 100,
	})
	sts, _ = h.Status("alpha")
	if sts[0].LiveTurn == nil || sts[0].LiveTurn.TurnID != "sess-1:2:3000" || sts[0].LiveTurn.Text != "" {
		t.Fatalf("delayed turn 1 bot_status must not regress active turn 2, got %+v", sts[0].LiveTurn)
	}
}
