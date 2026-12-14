package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
)

type httpQueueTestHarness struct {
	noopHarness
	supportsSteer bool
	startedCh     chan struct{}
	releaseCh     chan struct{}
}

func (h *httpQueueTestHarness) SupportsSteer() bool { return h.supportsSteer }
func (h *httpQueueTestHarness) RunTurn(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	if h.startedCh != nil {
		select {
		case h.startedCh <- struct{}{}:
		default:
		}
	}
	if h.releaseCh != nil {
	loop:
		for {
			select {
			case req, ok := <-opts.SteerCh:
				if !ok {
					opts.SteerCh = nil
					continue
				}
				if req.ResultCh != nil {
					req.ResultCh <- nil
				}
			case <-h.releaseCh:
				break loop
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s1", Text: "done:" + opts.Prompt}, nil
}

func TestQueueSteerAndDefaultRunningSendModeHTTPRoutes(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	st, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	th := &httpQueueTestHarness{noopHarness: noopHarness{kind: "httpsteer"}, supportsSteer: true, startedCh: started, releaseCh: release}
	reg := harness.NewRegistry()
	reg.Register(th)

	cfg := &config.HubConfig{
		ProjectRoot:    tmp,
		SharedDir:      filepath.Join(tmp, "_shared"),
		StateFile:      filepath.Join(tmp, "sessions.json"),
		DefaultHarness: th.Kind(),
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "alpha"), Harness: th.Kind()},
		},
	}
	h := hub.New(cfg, st, nil, reg)
	defer func() {
		close(release)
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
		req.Host = "127.0.0.1"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	getSettings := doJSON(http.MethodGet, "/api/settings", nil)
	if getSettings.Code != http.StatusOK {
		t.Fatalf("GET /api/settings status=%d body=%s", getSettings.Code, getSettings.Body.String())
	}
	var settingsResp map[string]any
	_ = json.Unmarshal(getSettings.Body.Bytes(), &settingsResp)
	if settingsResp["defaultRunningSendMode"] != "steer" {
		t.Fatalf("defaultRunningSendMode=%v, want steer", settingsResp["defaultRunningSendMode"])
	}

	patchSettings := doJSON(http.MethodPatch, "/api/settings", map[string]any{"defaultRunningSendMode": "queue"})
	if patchSettings.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings status=%d body=%s", patchSettings.Code, patchSettings.Body.String())
	}
	if h.DefaultRunningSendMode() != "queue" {
		t.Fatalf("hub DefaultRunningSendMode=%q, want queue", h.DefaultRunningSendMode())
	}

	send1 := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{"message": "first", "async": true})
	if send1.Code != http.StatusAccepted {
		t.Fatalf("first send status=%d body=%s", send1.Code, send1.Body.String())
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first turn")
	}

	sendQueue := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{"message": "second", "async": true, "mode": "queue"})
	if sendQueue.Code != http.StatusAccepted {
		t.Fatalf("queue send status=%d body=%s", sendQueue.Code, sendQueue.Body.String())
	}
	var qResp struct {
		AppliedMode string `json:"appliedMode"`
		QueueItemID int64  `json:"queueItemId"`
	}
	_ = json.Unmarshal(sendQueue.Body.Bytes(), &qResp)
	if qResp.AppliedMode != "queued" || qResp.QueueItemID == 0 {
		t.Fatalf("unexpected queue send response: %s", sendQueue.Body.String())
	}

	itemStr := strconv.FormatInt(qResp.QueueItemID, 10)
	upd := doJSON(http.MethodPatch, "/api/bots/alpha/queue/"+itemStr, map[string]any{"text": "second-edited"})
	if upd.Code != http.StatusOK {
		t.Fatalf("PATCH queue item status=%d body=%s", upd.Code, upd.Body.String())
	}

	steer := doJSON(http.MethodPost, "/api/bots/alpha/queue/"+itemStr+"/steer", nil)
	if steer.Code != http.StatusOK {
		t.Fatalf("POST queue steer status=%d body=%s", steer.Code, steer.Body.String())
	}
	var steerResp map[string]any
	_ = json.Unmarshal(steer.Body.Bytes(), &steerResp)
	if steerResp["appliedMode"] != "steered" {
		t.Fatalf("expected appliedMode=steered, got %v", steerResp)
	}

	sendQueue2 := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{"message": "third", "async": true, "mode": "queue"})
	var qResp2 struct {
		QueueItemID int64 `json:"queueItemId"`
	}
	_ = json.Unmarshal(sendQueue2.Body.Bytes(), &qResp2)
	del := doJSON(http.MethodDelete, "/api/bots/alpha/queue/"+strconv.FormatInt(qResp2.QueueItemID, 10), nil)
	if del.Code != http.StatusOK {
		t.Fatalf("DELETE queue item status=%d body=%s", del.Code, del.Body.String())
	}

	resume := doJSON(http.MethodPost, "/api/bots/alpha/queue/resume", nil)
	if resume.Code != http.StatusOK {
		t.Fatalf("POST queue resume status=%d body=%s", resume.Code, resume.Body.String())
	}

	taskWake, err := h.SendAsyncWithReceipt("alpha", "[Task completed: Demo task (id=tsk_http, kind=worker)]\nok", hub.SendOptions{
		Source: "task:tsk_http",
	})
	if err != nil {
		t.Fatalf("enqueue task wake: %v", err)
	}
	forbidEdit := doJSON(http.MethodPatch, "/api/bots/alpha/queue/"+strconv.FormatInt(taskWake.QueueItemID, 10), map[string]any{"text": "modified"})
	if forbidEdit.Code != http.StatusForbidden {
		t.Fatalf("PATCH non-editable queue item status=%d body=%s, want 403", forbidEdit.Code, forbidEdit.Body.String())
	}
}
