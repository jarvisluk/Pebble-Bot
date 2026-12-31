package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/protocol"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPClientMsgIDIdempotencyAndAttachmentExpired(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer st.Close()

	turn1Entered := make(chan struct{}, 2)
	releaseTurn1 := make(chan struct{})
	turnDone := make(chan struct{}, 8)
	var runCount atomic.Int32
	th := &taskHTTPHarness{
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			n := runCount.Add(1)
			if strings.Contains(opts.Prompt, "block-turn") {
				turn1Entered <- struct{}{}
				<-releaseTurn1
			}
			defer func() { turnDone <- struct{}{} }()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_http_cmsg", Text: "ok:" + opts.Prompt + ":" + string(rune('0'+n))}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DefaultHarness: th.Kind(),
		Bots:           []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "alpha"), Harness: th.Kind()}},
	}
	h := hub.New(cfg, st, nil, reg)
	var closeOnce sync.Once
	release := func() { closeOnce.Do(func() { close(releaseTurn1) }) }
	defer func() {
		release()
		h.Close()
	}()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler

	doJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Invalid clientMsgId (>128 chars) -> 400 Bad Request.
	badRec := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{
		"message":     "too long id",
		"async":       true,
		"clientMsgId": strings.Repeat("x", hub.MaxClientMsgIDLen+1),
	})
	tbLazyF(t, badRec.Code != http.StatusBadRequest, "expected 400 for long clientMsgId, got %d %s", func() []any { return []any{badRec.Code, badRec.Body.String()} })

	// 2. Missing mediaIds -> 410 Gone with code=attachment_expired (both async and sync).
	for _, isAsync := range []bool{true, false} {
		expRec := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{
			"message":  "with expired att",
			"mediaIds": []string{"med_expired_http_1"},
			"async":    isAsync,
		})
		tbLazyF(t, expRec.Code != http.StatusGone, "async=%v expected 410 Gone, got %d %s", func() []any { return []any{isAsync, expRec.Code, expRec.Body.String()} })
		var errBody struct {
			Code            string   `json:"code"`
			Error           string   `json:"error"`
			MissingMediaIDs []string `json:"missingMediaIds"`
		}
		_ = json.Unmarshal(expRec.Body.Bytes(), &errBody)
		tbFailIf(t, errBody.Code != protocol.ErrCodeAttachmentExpired || len(errBody.MissingMediaIDs) != 1 || errBody.MissingMediaIDs[0] != "med_expired_http_1", "unexpected attachment_expired body: %s", expRec.Body.String())
	}

	// 3. Main chat persisted idempotency + busy queue idempotency.
	rec1 := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{
		"message":     "block-turn",
		"async":       true,
		"clientMsgId": "http_cmsg_1",
	})
	tbLazyF(t, rec1.Code != http.StatusAccepted, "send 1 failed: %d %s", func() []any { return []any{rec1.Code, rec1.Body.String()} })
	var resp1 struct {
		Accepted     bool   `json:"accepted"`
		MessageID    string `json:"messageId"`
		AppliedMode  string `json:"appliedMode"`
		Deduplicated bool   `json:"deduplicated"`
	}
	_ = json.Unmarshal(rec1.Body.Bytes(), &resp1)
	tbFailIf(t, !resp1.Accepted || resp1.MessageID == "" || resp1.Deduplicated, "unexpected resp1: %s", rec1.Body.String())

	select {
	case <-turn1Entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for block-turn")
	}

	// Retry persisted message -> 202 + same messageId + deduplicated:true.
	rec1Dup := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{
		"message":     "block-turn",
		"async":       true,
		"clientMsgId": "http_cmsg_1",
	})
	tbLazyF(t, rec1Dup.Code != http.StatusAccepted, "retry 1 failed: %d %s", func() []any { return []any{rec1Dup.Code, rec1Dup.Body.String()} })
	var resp1Dup struct {
		MessageID    string `json:"messageId"`
		Deduplicated bool   `json:"deduplicated"`
	}
	_ = json.Unmarshal(rec1Dup.Body.Bytes(), &resp1Dup)
	tbFailIf(t, resp1Dup.MessageID != resp1.MessageID || !resp1Dup.Deduplicated, "expected deduplicated messageId=%q, got %s", resp1.MessageID, rec1Dup.Body.String())

	// Queue while busy -> 202 + appliedMode=queued + queueItemId.
	qRec1 := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{
		"message":     "queued-follow",
		"async":       true,
		"mode":        "queue",
		"clientMsgId": "http_cmsg_q1",
	})
	tbLazyF(t, qRec1.Code != http.StatusAccepted, "queue send failed: %d %s", func() []any { return []any{qRec1.Code, qRec1.Body.String()} })
	var qResp1 struct {
		AppliedMode  string `json:"appliedMode"`
		QueueItemID  int64  `json:"queueItemId"`
		Deduplicated bool   `json:"deduplicated"`
	}
	_ = json.Unmarshal(qRec1.Body.Bytes(), &qResp1)
	tbFailIf(t, qResp1.AppliedMode != "queued" || qResp1.QueueItemID <= 0 || qResp1.Deduplicated, "unexpected qResp1: %s", qRec1.Body.String())

	// Retry queued message -> 202 + appliedMode=queued + same queueItemId + deduplicated:true.
	qRec2 := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{
		"message":     "queued-follow",
		"async":       true,
		"mode":        "queue",
		"clientMsgId": "http_cmsg_q1",
	})
	tbLazyF(t, qRec2.Code != http.StatusAccepted, "queue retry failed: %d %s", func() []any { return []any{qRec2.Code, qRec2.Body.String()} })
	var qResp2 struct {
		AppliedMode  string `json:"appliedMode"`
		QueueItemID  int64  `json:"queueItemId"`
		Deduplicated bool   `json:"deduplicated"`
	}
	_ = json.Unmarshal(qRec2.Body.Bytes(), &qResp2)
	tbFailIf(t, qResp2.AppliedMode != "queued" || qResp2.QueueItemID != qResp1.QueueItemID || !qResp2.Deduplicated, "expected deduplicated queueItemId=%d, got %s", qResp1.QueueItemID, qRec2.Body.String())

	release()

	// Wait until both turns finish and check GET /api/bots/alpha/messages includes clientMsgId.
	for i := 0; i < 2; i++ {
		select {
		case <-turnDone:
		case <-time.After(4 * time.Second):
			t.Fatalf("timed out waiting for turn %d completion", i+1)
		}
	}
	msgsRec := doJSON(http.MethodGet, "/api/bots/alpha/messages?limit=20", nil)
	tbFailIf(t, !strings.Contains(msgsRec.Body.String(), `"clientMsgId":"http_cmsg_1"`) || !strings.Contains(msgsRec.Body.String(), `"clientMsgId":"http_cmsg_q1"`), "expected both clientMsgIds in messages API, got %s", msgsRec.Body.String())

	// 4. Sub-bot task /api/tasks/{taskId}/send idempotency + attachment_expired.
	spawnRec := doJSON(http.MethodPost, "/api/bots/alpha/tasks", map[string]any{
		"title":    "Task idempotency",
		"prompt":   "init-task",
		"delivery": "silent",
	})
	tbLazyF(t, spawnRec.Code != http.StatusCreated, "spawn task failed: %d %s", func() []any { return []any{spawnRec.Code, spawnRec.Body.String()} })
	var tk state.BotTask
	_ = json.Unmarshal(spawnRec.Body.Bytes(), &tk)
	_, err = h.WaitTask(context.Background(), tk.ID)
	tbMust(t, err)

	// Expired attachment on task send -> 410 + attachment_expired.
	taskExpRec := doJSON(http.MethodPost, "/api/tasks/"+tk.ID+"/send", map[string]any{
		"message":  "task att",
		"mediaIds": []string{"med_task_expired_1"},
	})
	tbLazyF(t, taskExpRec.Code != http.StatusGone, "task expired att expected 410, got %d %s", func() []any { return []any{taskExpRec.Code, taskExpRec.Body.String()} })
	tbFailIf(t, !strings.Contains(taskExpRec.Body.String(), `"code":"attachment_expired"`), "expected attachment_expired code, got %s", taskExpRec.Body.String())

	// Task send with clientMsgId -> 200 OK; wait completion; retry -> 200 OK with deduplicated:true.
	taskSend1 := doJSON(http.MethodPost, "/api/tasks/"+tk.ID+"/send", map[string]any{
		"message":     "task-follow-1",
		"clientMsgId": "http_task_cmsg_1",
	})
	tbLazyF(t, taskSend1.Code != http.StatusOK, "task send 1 failed: %d %s", func() []any { return []any{taskSend1.Code, taskSend1.Body.String()} })
	_, err = h.WaitTask(context.Background(), tk.ID)
	tbMust(t, err)

	beforeRetryRuns := runCount.Load()
	taskSendDup := doJSON(http.MethodPost, "/api/tasks/"+tk.ID+"/send", map[string]any{
		"message":     "task-follow-1",
		"clientMsgId": "http_task_cmsg_1",
	})
	tbLazyF(t, taskSendDup.Code != http.StatusOK, "task send retry failed: %d %s", func() []any { return []any{taskSendDup.Code, taskSendDup.Body.String()} })
	var taskDupResp struct {
		Deduplicated bool `json:"deduplicated"`
	}
	_ = json.Unmarshal(taskSendDup.Body.Bytes(), &taskDupResp)
	tbFailIf(t, !taskDupResp.Deduplicated, "expected deduplicated:true on task retry, got %s", taskSendDup.Body.String())
	tbFailIf(t, runCount.Load() != beforeRetryRuns, "expected no extra harness turn on deduplicated task retry")

	evRec := doJSON(http.MethodGet, "/api/tasks/"+tk.ID+"/events?excludeChunks=1&limit=200", nil)
	tbFailIf(t, evRec.Code != http.StatusOK || !strings.Contains(evRec.Body.String(), `"clientMsgId":"http_task_cmsg_1"`), "expected clientMsgId in task events API, got %d %s", evRec.Code, evRec.Body.String())
}

func TestWarmRouteBotMessageForwardsClientMsgID(t *testing.T) {
	t.Parallel()
	var gotBody map[string]any
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"async":true,"accepted":true,"messageId":"msg_peer_1"}`))
	}))
	defer peerSrv.Close()

	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer st.Close()

	reg := harness.NewRegistry()
	reg.Register(&noopHarness{kind: "fake"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Node:        &config.NodeConfig{ID: "local-host"},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{{ID: "peer-warm", URL: peerSrv.URL, Token: "tok-1"}},
		},
		Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "alpha"), Harness: "fake"}},
	}
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())

	req := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/message", strings.NewReader(`{"message":"hi peer","async":true,"targetHostId":"peer-warm","clientMsgId":"warm_cmsg_1"}`))
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)

	tbLazyF(t, rec.Code != http.StatusAccepted, "expected 202 from warm forward, got %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	tbFailIf(t, gotBody["clientMsgId"] != "warm_cmsg_1", "expected peer to receive clientMsgId=warm_cmsg_1, got %+v", gotBody)
}

func TestHTTPClientMsgIDPropagatesAcrossHTTPResponseSSEAndHistory(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer st.Close()

	turn1Entered := make(chan struct{}, 2)
	releaseTurn1 := make(chan struct{})
	turnDone := make(chan struct{}, 8)
	th := &taskHTTPHarness{
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if strings.Contains(opts.Prompt, "sse-fast-start") {
				turn1Entered <- struct{}{}
				<-releaseTurn1
			}
			defer func() { turnDone <- struct{}{} }()
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_sse_cmsg", Text: "reply:" + opts.Prompt}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DefaultHarness: th.Kind(),
		Bots:           []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "alpha"), Harness: th.Kind()}},
	}
	h := hub.New(cfg, st, nil, reg)
	var closeOnce sync.Once
	release := func() { closeOnce.Do(func() { close(releaseTurn1) }) }
	defer func() {
		release()
		h.Close()
	}()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler

	// Subscribe to Hub SSE frames before sending so we capture exact wire payloads.
	subID, sseCh, _ := h.SubscribeSSEWithResume("")
	defer h.Unsubscribe(subID)

	waitForSSEMessageClientID := func(wantClientMsgID string) state.ChatMessage {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case frame := <-sseCh:
				wire := string(frame.Wire)
				if !strings.Contains(wire, "event: message\n") {
					continue
				}
				idx := strings.Index(wire, "data: ")
				if idx < 0 {
					continue
				}
				line := strings.TrimSpace(strings.SplitN(wire[idx+len("data: "):], "\n", 2)[0])
				var env struct {
					Payload state.ChatMessage `json:"payload"`
				}
				if json.Unmarshal([]byte(line), &env) == nil && env.Payload.ClientMsgID == wantClientMsgID {
					return env.Payload
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE message event with clientMsgId=%q", wantClientMsgID)
			}
		}
	}

	doJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Fast-start message: HTTP 202 echoes clientMsgId + messageId, and SSE message carries clientMsgId.
	rec1 := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{
		"message":     "sse-fast-start",
		"async":       true,
		"clientMsgId": "cmsg_sse_1",
	})
	tbLazyF(t, rec1.Code != http.StatusAccepted, "send 1 failed: %d %s", func() []any { return []any{rec1.Code, rec1.Body.String()} })
	var resp1 struct {
		Accepted    bool   `json:"accepted"`
		MessageID   string `json:"messageId"`
		ClientMsgID string `json:"clientMsgId"`
		AppliedMode string `json:"appliedMode"`
	}
	_ = json.Unmarshal(rec1.Body.Bytes(), &resp1)
	tbFailIf(t, !resp1.Accepted || resp1.MessageID == "" || resp1.ClientMsgID != "cmsg_sse_1", "unexpected HTTP receipt 1: %s", rec1.Body.String())

	sseMsg1 := waitForSSEMessageClientID("cmsg_sse_1")
	tbFailIf(t, sseMsg1.ID != resp1.MessageID || sseMsg1.Role != "user" || sseMsg1.Text != "sse-fast-start", "unexpected SSE msg 1: %+v", sseMsg1)

	select {
	case <-turn1Entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for turn 1 to enter")
	}

	// 2. Queued message while busy: HTTP 202 echoes clientMsgId + queueItemId; once popped, SSE message carries clientMsgId.
	rec2 := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{
		"message":     "sse-queued-second",
		"async":       true,
		"mode":        "queue",
		"clientMsgId": "cmsg_sse_2",
	})
	tbLazyF(t, rec2.Code != http.StatusAccepted, "send 2 failed: %d %s", func() []any { return []any{rec2.Code, rec2.Body.String()} })
	var resp2 struct {
		ClientMsgID string `json:"clientMsgId"`
		AppliedMode string `json:"appliedMode"`
		QueueItemID int64  `json:"queueItemId"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &resp2)
	tbFailIf(t, resp2.ClientMsgID != "cmsg_sse_2" || resp2.AppliedMode != "queued" || resp2.QueueItemID <= 0, "unexpected HTTP receipt 2: %s", rec2.Body.String())

	release()
	sseMsg2 := waitForSSEMessageClientID("cmsg_sse_2")
	tbFailIf(t, sseMsg2.ID == "" || sseMsg2.Role != "user" || sseMsg2.Text != "sse-queued-second", "unexpected SSE msg 2: %+v", sseMsg2)

	for i := 0; i < 2; i++ {
		select {
		case <-turnDone:
		case <-time.After(4 * time.Second):
			t.Fatalf("timed out waiting for turn %d completion", i+1)
		}
	}

	// 3. History GET /api/bots/alpha/messages returns both messages with clientMsgId intact.
	histRec := doJSON(http.MethodGet, "/api/bots/alpha/messages?limit=20", nil)
	tbFailIf(t, histRec.Code != http.StatusOK, "history GET failed: %d %s", histRec.Code, histRec.Body.String())
	var hist struct {
		Messages []state.ChatMessage `json:"messages"`
	}
	tbMust(t, json.Unmarshal(histRec.Body.Bytes(), &hist))
	found1, found2 := false, false
	for _, m := range hist.Messages {
		if m.ID == sseMsg1.ID && m.ClientMsgID == "cmsg_sse_1" {
			found1 = true
		}
		if m.ID == sseMsg2.ID && m.ClientMsgID == "cmsg_sse_2" {
			found2 = true
		}
	}
	tbFailIf(t, !found1 || !found2, "expected both messages with clientMsgId in history, got %+v", hist.Messages)
}

func TestHTTPMessageTooLargeAndAttachmentOnlySubmission(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer st.Close()

	var (
		mu          sync.Mutex
		lastPrompt  string
		lastAtts    []harness.Attachment
		turnDone    = make(chan struct{}, 4)
	)
	th := &taskHTTPHarness{
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			mu.Lock()
			lastPrompt = opts.Prompt
			lastAtts = append([]harness.Attachment(nil), opts.Attachments...)
			mu.Unlock()
			turnDone <- struct{}{}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_http_large", Text: "ok"}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DefaultHarness: th.Kind(),
		Bots:           []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "alpha"), Harness: th.Kind()}},
	}
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler

	doJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Oversized (> 1 MiB) POST /api/bots/{id}/message returns 413 + code=message_too_large.
	hugeMsg := strings.Repeat("a", (1<<20)+1024)
	bigRec := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{
		"message": hugeMsg,
		"async":   true,
	})
	tbLazyF(t, bigRec.Code != http.StatusRequestEntityTooLarge, "expected 413 for oversized bot message, got %d %s", func() []any { return []any{bigRec.Code, bigRec.Body.String()} })
	var errResp struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	tbMust(t, json.Unmarshal(bigRec.Body.Bytes(), &errResp))
	tbFailIf(t, errResp.Code != protocol.ErrCodeMessageTooLarge || errResp.Error == "", "unexpected 413 body: %s", bigRec.Body.String())

	// 2. Oversized (> 1 MiB) POST /api/tasks/{taskId}/send also returns 413 + code=message_too_large.
	tk, err := h.SpawnTask(context.Background(), hub.TaskSpawnRequest{BotID: "alpha", Title: "Oversize Task", Prompt: "hi", Harness: th.Kind(), Delivery: state.TaskDeliverySilent})
	tbMust(t, err)
	select {
	case <-turnDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial task turn")
	}
	bigTaskRec := doJSON(http.MethodPost, "/api/tasks/"+tk.ID+"/send", map[string]any{
		"message": hugeMsg,
	})
	tbLazyF(t, bigTaskRec.Code != http.StatusRequestEntityTooLarge, "expected 413 for oversized task send, got %d %s", func() []any { return []any{bigTaskRec.Code, bigTaskRec.Body.String()} })
	var taskErrResp struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	tbMust(t, json.Unmarshal(bigTaskRec.Body.Bytes(), &taskErrResp))
	tbFailIf(t, taskErrResp.Code != protocol.ErrCodeMessageTooLarge || taskErrResp.Error == "", "unexpected task 413 body: %s", bigTaskRec.Body.String())

	// 3. Attachment-only submission (empty text + .md/.txt mediaIds) succeeds cleanly.
	txtAtt, err := h.SaveInboundAttachment("alpha", "pasted.txt", []byte("line 1\nline 2\n"))
	tbMust(t, err)
	mdAtt, err := h.SaveInboundAttachment("alpha", "notes.md", []byte("# Heading\nBody\n"))
	tbMust(t, err)
	attOnlyRec := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{
		"message":  "",
		"mediaIds": []string{txtAtt.Media.ID, mdAtt.Media.ID},
		"async":    false,
	})
	tbLazyF(t, attOnlyRec.Code != http.StatusOK, "expected 200 for attachment-only message, got %d %s", func() []any { return []any{attOnlyRec.Code, attOnlyRec.Body.String()} })
	mu.Lock()
	gotPrompt := lastPrompt
	gotAtts := append([]harness.Attachment(nil), lastAtts...)
	mu.Unlock()
	tbFailIf(t, len(gotAtts) != 2, "expected 2 attachments, got %+v", gotAtts)
	tbFailIf(t, gotAtts[0].MimeType != "text/plain; charset=utf-8" || gotAtts[1].MimeType != "text/markdown; charset=utf-8", "unexpected attachment mimes: %+v", gotAtts)
	tbFailIf(t, !strings.Contains(gotPrompt, harness.DefaultAttachmentOnlyPrompt), "expected attachment-only prompt instruction, got %q", gotPrompt)
}

func TestHTTPCrossBotAsyncIdempotencyKeyDedup(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	defer st.Close()

	var workerRuns atomic.Int32
	th := &taskHTTPHarness{
		fn: func(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
			if opts.ExtraEnv["PEBBLE_TASK_ID"] != "" {
				workerRuns.Add(1)
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s_http_cb", Text: "cb-ok"}, nil
		},
	}
	reg := harness.NewRegistry()
	reg.Register(th)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DefaultHarness: th.Kind(),
		Bots: []config.BotConfig{
			{ID: "prism", Name: "Prism", Workspace: filepath.Join(tmp, "prism"), Harness: th.Kind()},
			{ID: "forge", Name: "Forge", Workspace: filepath.Join(tmp, "forge"), Harness: th.Kind()},
		},
	}
	h := hub.New(cfg, st, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler

	postCrossBot := func(idemHeader, bodyClientMsgID string) (int, string) {
		payload := map[string]any{
			"fromBotId":     "prism",
			"message":       "Dispatch P0 hardening",
			"async":         true,
			"replyDelivery": state.TaskReplyDeliveryRecord,
		}
		if bodyClientMsgID != "" {
			payload["clientMsgId"] = bodyClientMsgID
		}
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/bots/forge/message", &buf)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Content-Type", "application/json")
		if idemHeader != "" {
			req.Header.Set("Idempotency-Key", idemHeader)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var resp struct {
			Async bool           `json:"async"`
			Task  state.BotTask  `json:"task"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		return rec.Code, resp.Task.ID
	}

	code1, tid1 := postCrossBot("http-cb-idem-1", "")
	tbFailIf(t, code1 != http.StatusAccepted || tid1 == "", "first call failed: code=%d tid=%q", code1, tid1)

	// Retry via Idempotency-Key header AND via JSON clientMsgId body field -> must return same task ID.
	code2, tid2 := postCrossBot("http-cb-idem-1", "")
	tbFailIf(t, code2 != http.StatusAccepted || tid2 != tid1, "header retry mismatch: code=%d tid=%q want %q", code2, tid2, tid1)

	code3, tid3 := postCrossBot("", "http-cb-idem-1")
	tbFailIf(t, code3 != http.StatusAccepted || tid3 != tid1, "body retry mismatch: code=%d tid=%q want %q", code3, tid3, tid1)

	doneTk, err := h.WaitTask(context.Background(), tid1)
	tbFailIf(t, err != nil || doneTk.Status != state.TaskStatusCompleted, "WaitTask: tk=%+v err=%v", doneTk, err)
	tbFailIf(t, workerRuns.Load() != 1, "expected exactly 1 async worker run across 3 HTTP retries, got %d", workerRuns.Load())
}
