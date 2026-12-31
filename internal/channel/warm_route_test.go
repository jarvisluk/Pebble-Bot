package channel

import (
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type recordingWarmHarness struct {
	kind string
	host string

	mu            sync.Mutex
	calls         []harness.RunOptions
	attachmentLen []int
	runtimeID     string
	block         chan struct{}
	started       chan struct{}
}

func (r *recordingWarmHarness) Kind() string  { return r.kind }
func (r *recordingWarmHarness) Label() string { return r.kind }
func (r *recordingWarmHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	r.mu.Lock()
	r.calls = append(r.calls, opts)
	if len(opts.Attachments) > 0 {
		raw, _ := os.ReadFile(opts.Attachments[0].Path)
		r.attachmentLen = append(r.attachmentLen, len(raw))
	} else {
		r.attachmentLen = append(r.attachmentLen, 0)
	}
	sid := opts.SessionID
	if sid == "" {
		if r.runtimeID == "" {
			r.runtimeID = "rt-" + r.host + "-1"
		}
		sid = r.runtimeID
	}
	blk := r.block
	st := r.started
	r.mu.Unlock()

	if st != nil {
		select {
		case st <- struct{}{}:
		default:
		}
	}
	if blk != nil {
		select {
		case <-blk:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	return &harness.TurnResult{
		Text:       "reply from " + r.host,
		SessionID:  sid,
		DurationMs: 1200,
		Usage: harness.Usage{
			InputTokens:     25000,
			OutputTokens:    400,
			CacheReadTokens: 20000,
		},
	}, nil
}
func (r *recordingWarmHarness) Models(context.Context) ([]string, error) { return nil, nil }
func (r *recordingWarmHarness) Close()                                   {}

func (r *recordingWarmHarness) snapshotCalls() ([]harness.RunOptions, []int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := append([]harness.RunOptions(nil), r.calls...)
	al := append([]int(nil), r.attachmentLen...)
	return cp, al
}

func TestWarmCacheRoutesAcrossNodesWithAttachmentsAndFallback(t *testing.T) {
	t.Parallel()

	hAImpl := &recordingWarmHarness{kind: "agy", host: "host-a"}
	hBImpl := &recordingWarmHarness{kind: "agy", host: "host-b"}

	rawA := `{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {"autoSync": true}
}`
	hubA, _, tsA := setupLiveSyncNode(t, "host-a", rawA, hAImpl)

	rawB := fmt.Sprintf(`{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": %q, "label": "Host A", "url": %q, "token": "sync-tok", "priority": 10}
    ]
  }
}`, hubA.HostID(), tsA.URL)
	hubB, _, tsB := setupLiveSyncNode(t, "host-b", rawB, hBImpl)

	postMsg := func(baseURL string, body map[string]any, extraHeaders map[string]string) (*http.Response, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, err := http.NewRequest(http.MethodPost, baseURL+"/api/bots/pebble/message", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer sync-tok")
		req.Header.Set("Content-Type", "application/json")
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp, out
	}

	resp1, _ := postMsg(tsA.URL, map[string]any{"message": "turn 1 on host A", "source": "mobile", "async": false}, nil)
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("turn 1 on host A status=%d", resp1.StatusCode)
	}

	expSess, _, err := hubA.Store().ExportSessionsSince("", 100)
	if err != nil {
		t.Fatal(err)
	}
	expMsgs, _, err := hubA.Store().ExportMessagesSince(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hubB.Store().ImportSessions(expSess); err != nil {
		t.Fatal(err)
	}
	if _, err := hubB.Store().ImportMessages(expMsgs); err != nil {
		t.Fatal(err)
	}

	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, err := mw.CreateFormFile("file", "note.txt")
	if err != nil {
		t.Fatal(err)
	}
	const sampleContent = "cross-node-warm-cache-attachment"
	_, _ = fw.Write([]byte(sampleContent))
	_ = mw.Close()

	upReq, err := http.NewRequest(http.MethodPost, tsB.URL+"/api/bots/pebble/attachments", &mpBuf)
	if err != nil {
		t.Fatal(err)
	}
	upReq.Header.Set("Authorization", "Bearer sync-tok")
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil {
		t.Fatal(err)
	}
	var uploaded struct {
		Media struct {
			ID string `json:"id"`
		} `json:"media"`
	}
	_ = json.NewDecoder(upResp.Body).Decode(&uploaded)
	_ = upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK || uploaded.Media.ID == "" {
		t.Fatalf("upload attachment to host B failed: status=%d id=%q", upResp.StatusCode, uploaded.Media.ID)
	}

	resp2, out2 := postMsg(tsB.URL, map[string]any{
		"message":  "turn 2 from phone via host B",
		"source":   "mobile",
		"async":    false,
		"mediaIds": []string{uploaded.Media.ID},
	}, nil)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("turn 2 via host B status=%d body=%v", resp2.StatusCode, out2)
	}
	if routed := resp2.Header.Get(headerWarmRoutedHost); routed != hubA.HostID() {
		t.Fatalf("expected turn 2 routed to %q, got header %q", hubA.HostID(), routed)
	}

	callsA, attLensA := hAImpl.snapshotCalls()
	callsB, _ := hBImpl.snapshotCalls()
	if len(callsA) != 2 {
		t.Fatalf("expected host A to execute both turn 1 and routed turn 2, got %d calls", len(callsA))
	}
	if len(callsB) != 0 {
		t.Fatalf("expected host B to execute 0 local turns while host A is warm, got %d", len(callsB))
	}
	if callsA[1].SessionID != "rt-host-a-1" {
		t.Fatalf("expected routed turn 2 to reuse host A warm runtime session rt-host-a-1, got %q", callsA[1].SessionID)
	}
	if attLensA[1] != len(sampleContent) {
		t.Fatalf("expected forwarded attachment bytes=%d on host A, got %d", len(sampleContent), attLensA[1])
	}

	respNoLoop, _ := postMsg(tsB.URL, map[string]any{
		"message": "already forwarded turn",
		"source":  "mobile",
		"async":   false,
	}, map[string]string{headerPeerForwarded: "1"})
	if respNoLoop.StatusCode != http.StatusOK {
		t.Fatalf("forwarded-header turn status=%d", respNoLoop.StatusCode)
	}
	if routed := respNoLoop.Header.Get(headerWarmRoutedHost); routed != "" {
		t.Fatalf("already-forwarded request must never re-forward, got header %q", routed)
	}
	callsB, _ = hBImpl.snapshotCalls()
	if len(callsB) != 1 {
		t.Fatalf("expected host B to run locally when X-Pebble-Forwarded=1, got %d", len(callsB))
	}

	tsA.Close()
	respFallback, _ := postMsg(tsB.URL, map[string]any{
		"message": "turn after host A offline",
		"source":  "mobile",
		"async":   false,
	}, nil)
	if respFallback.StatusCode != http.StatusOK {
		t.Fatalf("expected seamless local fallback when host A is offline, got status=%d", respFallback.StatusCode)
	}
	if routed := respFallback.Header.Get(headerWarmRoutedHost); routed != "" {
		t.Fatalf("expected empty routed header on local fallback, got %q", routed)
	}
}

func TestRemoteLiveInterruptForwardsToActiveHost(t *testing.T) {
	t.Parallel()

	hAImpl := &recordingWarmHarness{
		kind:    "agy",
		host:    "host-a",
		block:   make(chan struct{}),
		started: make(chan struct{}, 1),
	}
	rawA := `{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {"autoSync": true}
}`
	hubA, _, tsA := setupLiveSyncNode(t, "host-a", rawA, hAImpl)

	rawB := fmt.Sprintf(`{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": %q, "label": "Host A", "url": %q, "token": "sync-tok", "priority": 10}
    ]
  }
}`, hubA.HostID(), tsA.URL)
	hubB, _, tsB := setupLiveSyncNode(t, "host-b", rawB, &recordingWarmHarness{kind: "agy", host: "host-b"})

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = hubA.HandleInput(context.Background(), "pebble", "long running turn", hub.SendOptions{Source: "mobile"})
	}()

	select {
	case <-hAImpl.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for host-a turn to start")
	}

	sts, err := hubA.Status("pebble")
	if err != nil || len(sts) == 0 {
		t.Fatalf("hubA status failed: %v", err)
	}
	hubB.ApplyRemoteLiveBotState(hub.RemoteBotLiveStateFromStatus(hubA.HostID(), sts[0], time.Now().UnixMilli()))

	intReq, err := http.NewRequest(http.MethodPost, tsB.URL+"/api/bots/pebble/interrupt", nil)
	if err != nil {
		t.Fatal(err)
	}
	intReq.Header.Set("Authorization", "Bearer sync-tok")
	intResp, err := http.DefaultClient.Do(intReq)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Interrupted bool `json:"interrupted"`
	}
	_ = json.NewDecoder(intResp.Body).Decode(&out)
	_ = intResp.Body.Close()

	if intResp.StatusCode != http.StatusOK || !out.Interrupted {
		t.Fatalf("expected forwarded interrupt to succeed, got status=%d interrupted=%v", intResp.StatusCode, out.Interrupted)
	}
	if routed := intResp.Header.Get(headerWarmRoutedHost); routed != hubA.HostID() {
		t.Fatalf("expected interrupt routed to %q, got %q", hubA.HostID(), routed)
	}

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		close(hAImpl.block)
		t.Fatal("timed out waiting for host-a turn to terminate after forwarded interrupt")
	}
}

func TestBotHostManualSwitchAndOfflinePriorityFallback(t *testing.T) {
	t.Parallel()

	hAImpl := &recordingWarmHarness{kind: "agy", host: "host-a"}
	hBImpl := &recordingWarmHarness{kind: "agy", host: "host-b"}
	hCImpl := &recordingWarmHarness{kind: "agy", host: "host-c"}

	baseBotCfg := `{"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}`
	hubA, _, tsA := setupLiveSyncNode(t, "host-a", fmt.Sprintf(`{"primaryBotId":"pebble","bots":[%s],"sync":{"autoSync":true}}`, baseBotCfg), hAImpl)
	hubB, _, tsB := setupLiveSyncNode(t, "host-b", fmt.Sprintf(`{"primaryBotId":"pebble","bots":[%s],"sync":{"autoSync":true}}`, baseBotCfg), hBImpl)
	hubC, _, tsC := setupLiveSyncNode(t, "host-c", fmt.Sprintf(`{
		"primaryBotId": "pebble",
		"bots": [%s],
		"sync": {
			"autoSync": true,
			"peers": [
				{"id": %q, "label": "Host A", "url": %q, "token": "sync-tok", "priority": 10},
				{"id": %q, "label": "Host B", "url": %q, "token": "sync-tok", "priority": 20}
			]
		}
	}`, baseBotCfg, hubA.HostID(), tsA.URL, hubB.HostID(), tsB.URL), hCImpl)

	if _, err := hubC.SetMeshDeviceSchedule([]string{hubA.HostID(), hubB.HostID(), hubC.HostID()}, nil); err != nil {
		t.Fatalf("SetMeshDeviceSchedule: %v", err)
	}

	doJSON := func(method, url string, body any) (*http.Response, map[string]any) {
		t.Helper()
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, url, rdr)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer sync-tok")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp, out
	}

	// Manually switch pebble on host C -> host B (even though host A has higher deviceOrder priority).
	respSet, outSet := doJSON(http.MethodPost, tsC.URL+"/api/bots/pebble/host", map[string]any{"hostId": hubB.HostID()})
	if respSet.StatusCode != http.StatusOK || outSet["effectiveHostId"] != hubB.HostID() {
		t.Fatalf("manual switch to host B failed: status=%d body=%v", respSet.StatusCode, outSet)
	}

	// Message sent to host C follows manual sticky host B.
	resp1, _ := doJSON(http.MethodPost, tsC.URL+"/api/bots/pebble/message", map[string]any{"message": "run on sticky B", "source": "mobile", "async": false})
	if resp1.StatusCode != http.StatusOK || resp1.Header.Get(headerWarmRoutedHost) != hubB.HostID() {
		t.Fatalf("expected routed to sticky host B (%s), got status=%d header=%q", hubB.HostID(), resp1.StatusCode, resp1.Header.Get(headerWarmRoutedHost))
	}

	// Host B goes offline -> next message on host C falls back by mesh.deviceOrder to host A (rank 1), NOT local host C (rank 3).
	tsB.Close()
	resp2, _ := doJSON(http.MethodPost, tsC.URL+"/api/bots/pebble/message", map[string]any{"message": "host B offline fallback", "source": "mobile", "async": false})
	if resp2.StatusCode != http.StatusOK || resp2.Header.Get(headerWarmRoutedHost) != hubA.HostID() {
		t.Fatalf("expected offline fallback by deviceOrder to host A (%s), got status=%d header=%q", hubA.HostID(), resp2.StatusCode, resp2.Header.Get(headerWarmRoutedHost))
	}

	callsA, _ := hAImpl.snapshotCalls()
	callsB, _ := hBImpl.snapshotCalls()
	callsC, _ := hCImpl.snapshotCalls()
	if len(callsB) != 1 || len(callsA) != 1 || len(callsC) != 0 {
		t.Fatalf("unexpected execution distribution: A=%d B=%d C=%d", len(callsA), len(callsB), len(callsC))
	}
}

func TestWarmRouteAmbiguousPostTransmitDoesNotFallbackLocally(t *testing.T) {
	t.Parallel()

	var (
		mode       atomic.Int32 // 1=drop-then-202, 2=always-500, 3=503-hub_draining
		peerHits   atomic.Int32
		dropOnce   atomic.Bool
	)
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bots/pebble/message" {
			http.NotFound(w, r)
			return
		}
		peerHits.Add(1)
		switch mode.Load() {
		case 1:
			if dropOnce.CompareAndSwap(false, true) {
				if hj, ok := w.(http.Hijacker); ok {
					conn, _, err := hj.Hijack()
					if err == nil {
						_ = conn.Close()
						return
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"async":true,"accepted":true,"messageId":"msg_peer_confirm_1","clientMsgId":"cmsg_drop_1","appliedMode":"started","deduplicated":true}`))
		case 2:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"internal failure after persist"}`))
		case 3:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"hub is draining","code":"hub_draining"}`))
		}
	}))
	defer peerSrv.Close()

	hLocal := &recordingWarmHarness{kind: "agy", host: "host-local"}
	rawLocal := fmt.Sprintf(`{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "host-peer", "label": "Peer", "url": %q, "token": "sync-tok", "priority": 10}
    ]
  }
}`, peerSrv.URL)
	hubLocal, _, tsLocal := setupLiveSyncNode(t, "host-local", rawLocal, hLocal)
	_, err := hubLocal.Store().ImportSessions([]state.SyncSessionRow{{
		ID:           "ses_warm_ambig",
		BotID:        "pebble",
		Status:       "active",
		Harness:      "agy",
		OwnerHost:    "host-peer",
		TurnCount:    1,
		CreatedAt:    time.Now().UTC().Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat),
		LastActiveAt: time.Now().UTC().Add(-10 * time.Second).Format(state.FixedWidthUTCFormat),
	}})
	if err != nil {
		t.Fatal(err)
	}

	postMsg := func(body map[string]any) (*http.Response, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, err := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/bots/pebble/message", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer sync-tok")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp, out
	}

	// 1. Mid-response stream drop after peer received POST: retries idempotently against SAME peer, 0 local turns.
	mode.Store(1)
	resp1, out1 := postMsg(map[string]any{"message": "do", "source": "mobile", "async": true, "clientMsgId": "cmsg_drop_1"})
	if resp1.StatusCode != http.StatusAccepted || out1["messageId"] != "msg_peer_confirm_1" {
		t.Fatalf("expected same-peer confirmation 202, got status=%d body=%v", resp1.StatusCode, out1)
	}
	if calls, _ := hLocal.snapshotCalls(); len(calls) != 0 {
		t.Fatalf("expected 0 local turns after same-peer drop recovery, got %d", len(calls))
	}

	// 2. Post-transmit 500 from peer: MUST return warm_route_ambiguous and NEVER fall back locally.
	mode.Store(2)
	resp2, out2 := postMsg(map[string]any{"message": "do again", "source": "mobile", "async": true, "clientMsgId": "cmsg_500_1"})
	if resp2.StatusCode != http.StatusBadGateway || out2["code"] != errCodeWarmRouteAmbiguous {
		t.Fatalf("expected 502 %s, got status=%d body=%v", errCodeWarmRouteAmbiguous, resp2.StatusCode, out2)
	}
	if resp2.Header.Get(HeaderPebbleErrorCode) != errCodeWarmRouteAmbiguous {
		t.Fatalf("expected header %s=%s, got %q", HeaderPebbleErrorCode, errCodeWarmRouteAmbiguous, resp2.Header.Get(HeaderPebbleErrorCode))
	}
	if calls, _ := hLocal.snapshotCalls(); len(calls) != 0 {
		t.Fatalf("expected 0 local turns after post-transmit 500, got %d", len(calls))
	}

	// 3. Explicit pre-exec 503 hub_draining from peer: SAFE to fall back locally.
	mode.Store(3)
	resp3, out3 := postMsg(map[string]any{"message": "drain fallback", "source": "mobile", "async": false, "clientMsgId": "cmsg_drain_1"})
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("expected local fallback 200 on peer hub_draining, got status=%d body=%v", resp3.StatusCode, out3)
	}
	if calls, _ := hLocal.snapshotCalls(); len(calls) != 1 {
		t.Fatalf("expected 1 local turn on peer hub_draining fallback, got %d", len(calls))
	}
}

func TestIsStaleKeepAliveConnErr(t *testing.T) {
	t.Parallel()
	if isStaleKeepAliveConnErr(nil) {
		t.Fatal("nil must not match")
	}
	if !isStaleKeepAliveConnErr(io.EOF) {
		t.Fatal("io.EOF should match")
	}
	if !isStaleKeepAliveConnErr(fmt.Errorf("wrapped: %w", syscall.ECONNRESET)) {
		t.Fatal("wrapped ECONNRESET should match")
	}
	if !isStaleKeepAliveConnErr(fmt.Errorf("wrapped: %w", syscall.EPIPE)) {
		t.Fatal("wrapped EPIPE should match")
	}
	if !isStaleKeepAliveConnErr(errors.New("read tcp: connection reset by peer")) {
		t.Fatal("connection reset message should match")
	}
	if isStaleKeepAliveConnErr(context.DeadlineExceeded) {
		t.Fatal("context.DeadlineExceeded must not match")
	}
}

func TestWarmRouteStaleKeepAliveConnRetryAndFallback(t *testing.T) {
	t.Parallel()

	var (
		hits     atomic.Int32
		dropNext atomic.Bool
	)
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bots/pebble/message" {
			http.NotFound(w, r)
			return
		}
		n := hits.Add(1)
		if n == 2 && dropNext.CompareAndSwap(true, false) {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true,"reply":"from-peer"}`))
	}))
	defer peerSrv.Close()

	hLocal := &recordingWarmHarness{kind: "agy", host: "host-local"}
	rawLocal := fmt.Sprintf(`{
  "primaryBotId": "pebble",
  "bots": [
    {"id": "pebble", "name": "Pebble", "workspace": "./workspaces/pebble", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {
    "autoSync": true,
    "peers": [
      {"id": "host-peer", "label": "Peer", "url": %q, "token": "sync-tok", "priority": 10}
    ]
  }
}`, peerSrv.URL)
	hubLocal, _, tsLocal := setupLiveSyncNode(t, "host-local", rawLocal, hLocal)
	if _, err := hubLocal.Store().ImportSessions([]state.SyncSessionRow{{
		ID:           "ses_warm_stale_ka",
		BotID:        "pebble",
		Status:       "active",
		Harness:      "agy",
		OwnerHost:    "host-peer",
		TurnCount:    1,
		CreatedAt:    time.Now().UTC().Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat),
		LastActiveAt: time.Now().UTC().Add(-10 * time.Second).Format(state.FixedWidthUTCFormat),
	}}); err != nil {
		t.Fatal(err)
	}

	postMsg := func(msg string) *http.Response {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"message": msg, "source": "mobile", "async": false})
		req, err := http.NewRequest(http.MethodPost, tsLocal.URL+"/api/bots/pebble/message", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer sync-tok")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp
	}

	// 1. Prime keep-alive pool connection.
	resp1 := postMsg("prime")
	if resp1.StatusCode != http.StatusOK || resp1.Header.Get(headerWarmRoutedHost) != "host-peer" {
		t.Fatalf("prime failed: status=%d routed=%q", resp1.StatusCode, resp1.Header.Get(headerWarmRoutedHost))
	}

	// 2. Peer drops reused keep-alive socket before response -> retries once on fresh conn to SAME peer.
	dropNext.Store(true)
	resp2 := postMsg("after-stale-ka")
	if resp2.StatusCode != http.StatusOK || resp2.Header.Get(headerWarmRoutedHost) != "host-peer" {
		t.Fatalf("expected same-peer recovery after stale keep-alive EOF, got status=%d routed=%q", resp2.StatusCode, resp2.Header.Get(headerWarmRoutedHost))
	}
	if calls, _ := hLocal.snapshotCalls(); len(calls) != 0 {
		t.Fatalf("expected 0 local turns after same-peer stale keep-alive retry, got %d", len(calls))
	}
	if hits.Load() != 3 {
		t.Fatalf("expected 3 total peer hits (prime, dropped reused, fresh retry), got %d", hits.Load())
	}

	// 3. Peer closes completely -> fresh retry fails pre-connect and falls back locally (no 502).
	peerSrv.Close()
	resp3 := postMsg("after-peer-close")
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("expected local fallback 200 after peer close, got status=%d", resp3.StatusCode)
	}
	if calls, _ := hLocal.snapshotCalls(); len(calls) != 1 {
		t.Fatalf("expected 1 local turn after peer close fallback, got %d", len(calls))
	}
}
