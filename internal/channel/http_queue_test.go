package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

type httpQueueTestHarness struct {
	noopHarness
	supportsSteer        bool
	startedCh, releaseCh chan struct{}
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
				tbIf(req.ResultCh != nil, func() { req.ResultCh <- nil })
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
	st, started, release := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), make(chan struct{}, 4), make(chan struct{})
	th, reg := &httpQueueTestHarness{noopHarness: noopHarness{kind: "httpsteer"}, supportsSteer: true, startedCh: started, releaseCh: release}, harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), DefaultHarness: th.Kind(), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: filepath.Join(tmp, "alpha"), Harness: th.Kind()}}}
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
		tbIf(body != nil, func() { _ = json.NewEncoder(&buf).Encode(body) })
		req := httptest.NewRequest(method, path, &buf)
		req.Host = "127.0.0.1"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	getSettings := doJSON(http.MethodGet, "/api/settings", nil)
	tbLazyF(t, getSettings.Code != http.StatusOK, "GET /api/settings status=%d body=%s", func() []any { return []any{getSettings.Code, getSettings.Body.String()} })
	var settingsResp map[string]any
	_ = json.Unmarshal(getSettings.Body.Bytes(), &settingsResp)
	tbFailIf(t, settingsResp["defaultRunningSendMode"] != "steer", "defaultRunningSendMode=%v, want steer", settingsResp["defaultRunningSendMode"])
	if patchSettings := doJSON(http.MethodPatch, "/api/settings", map[string]any{"defaultRunningSendMode": "queue"}); patchSettings.Code != http.StatusOK {
		t.Fatalf("PATCH /api/settings status=%d body=%s", patchSettings.Code, patchSettings.Body.String())
	}
	tbLazyF(t, h.DefaultRunningSendMode() != "queue", "hub DefaultRunningSendMode=%q, want queue", func() []any { return []any{h.DefaultRunningSendMode()} })
	if send1 := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{"message": "first", "async": true}); send1.Code != http.StatusAccepted {
		t.Fatalf("first send status=%d body=%s", send1.Code, send1.Body.String())
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first turn")
	}
	sendQueue := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{"message": "second", "async": true, "mode": "queue"})
	tbLazyF(t, sendQueue.Code != http.StatusAccepted, "queue send status=%d body=%s", func() []any { return []any{sendQueue.Code, sendQueue.Body.String()} })
	var qResp struct {
		AppliedMode string `json:"appliedMode"`
		QueueItemID int64  `json:"queueItemId"`
	}
	_ = json.Unmarshal(sendQueue.Body.Bytes(), &qResp)
	tbLazyF(t, qResp.AppliedMode != "queued" || qResp.QueueItemID == 0, "unexpected queue send response: %s", func() []any { return []any{sendQueue.Body.String()} })
	itemStr := strconv.FormatInt(qResp.QueueItemID, 10)
	if upd := doJSON(http.MethodPatch, "/api/bots/alpha/queue/"+itemStr, map[string]any{"text": "second-edited"}); upd.Code != http.StatusOK {
		t.Fatalf("PATCH queue item status=%d body=%s", upd.Code, upd.Body.String())
	}
	steer := doJSON(http.MethodPost, "/api/bots/alpha/queue/"+itemStr+"/steer", nil)
	tbLazyF(t, steer.Code != http.StatusOK, "POST queue steer status=%d body=%s", func() []any { return []any{steer.Code, steer.Body.String()} })
	var steerResp map[string]any
	_ = json.Unmarshal(steer.Body.Bytes(), &steerResp)
	tbFailIf(t, steerResp["appliedMode"] != "steered", "expected appliedMode=steered, got %v", steerResp)
	sendQueue2 := doJSON(http.MethodPost, "/api/bots/alpha/message", map[string]any{"message": "third", "async": true, "mode": "queue"})
	var qResp2 struct {
		QueueItemID int64 `json:"queueItemId"`
	}
	_ = json.Unmarshal(sendQueue2.Body.Bytes(), &qResp2)
	if del := doJSON(http.MethodDelete, "/api/bots/alpha/queue/"+strconv.FormatInt(qResp2.QueueItemID, 10), nil); del.Code != http.StatusOK {
		t.Fatalf("DELETE queue item status=%d body=%s", del.Code, del.Body.String())
	}
	if resume := doJSON(http.MethodPost, "/api/bots/alpha/queue/resume", nil); resume.Code != http.StatusOK {
		t.Fatalf("POST queue resume status=%d body=%s", resume.Code, resume.Body.String())
	}
	taskWake := tbVal(h.SendAsyncWithReceipt("alpha", "[Task completed: Demo task (id=tsk_http, kind=worker)]\nok", hub.SendOptions{Source: "task:tsk_http"}))(t, "enqueue task wake: %v")
	if forbidEdit := doJSON(http.MethodPatch, "/api/bots/alpha/queue/"+strconv.FormatInt(taskWake.QueueItemID, 10), map[string]any{"text": "modified"}); forbidEdit.Code != http.StatusForbidden {
		t.Fatalf("PATCH non-editable queue item status=%d body=%s, want 403", forbidEdit.Code, forbidEdit.Body.String())
	}
}
