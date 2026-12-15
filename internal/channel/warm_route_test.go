package channel

import (
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"sync"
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
