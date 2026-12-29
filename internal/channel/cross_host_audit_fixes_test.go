package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
)

func newAuditTestNode(t *testing.T, hostID string, peers []config.SyncPeerConfig) (*hub.Hub, *HTTPServer) {
	t.Helper()
	peersJSON, _ := json.Marshal(peers)
	if peers == nil {
		peersJSON = []byte("[]")
	}
	rawCfg := fmt.Sprintf(`{
  "bots": [
    {"id": "alpha", "name": "Alpha", "workspace": "./workspaces/alpha", "harness": "agy", "model": "gemini-4-neon-medium"}
  ],
  "sync": {
    "autoSync": true,
    "peers": %s
  }
}`, string(peersJSON))
	h, srv, _ := setupLiveSyncNode(t, hostID, rawCfg, &recordingWarmHarness{kind: "agy", host: hostID})
	return h, srv
}

func TestTryForwardRemoteLiveBotControlReturns502WhenPeerMissing(t *testing.T) {
	t.Parallel()
	h, srv := newAuditTestNode(t, "host-a", nil)
	h.ApplyRemoteLiveBotState(hub.RemoteBotLiveState{
		OriginHost: "host-missing",
		BotID:      "alpha",
		Busy:       true,
		UpdatedAt:  time.Now().UnixMilli(),
	})
	req := httptest.NewRequest(http.MethodPost, "/api/bots/alpha/interrupt", nil)
	req.SetPathValue("id", "alpha")
	rec := httptest.NewRecorder()

	srv.handleInterrupt(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway, got %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "remote_control_unavailable") {
		t.Fatalf("expected remote_control_unavailable code, got %s", rec.Body.String())
	}
}

func TestHandleSecretRevokeForwardsToPeerWhenLocalRemovedZero(t *testing.T) {
	t.Parallel()
	var forwarded atomic.Bool
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/secrets/sec_remote_1" && r.Header.Get(headerPeerForwarded) == "1" {
			forwarded.Store(true)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": 1})
			return
		}
		http.NotFound(w, r)
	}))
	defer peerSrv.Close()

	_, srv := newAuditTestNode(t, "host-a", []config.SyncPeerConfig{{ID: "host-b", URL: peerSrv.URL}})
	req := httptest.NewRequest(http.MethodDelete, "/api/secrets/sec_remote_1", nil)
	req.SetPathValue("id", "sec_remote_1")
	rec := httptest.NewRecorder()
	srv.handleSecretRevoke(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d body=%s", rec.Code, rec.Body.String())
	}
	if !forwarded.Load() {
		t.Fatal("expected revoke to be forwarded to peer host-b with X-Pebble-Forwarded: 1")
	}
	var out struct {
		Removed int `json:"removed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if out.Removed != 1 {
		t.Fatalf("expected removed=1, got %d", out.Removed)
	}
}

func TestHandleCancelTaskForwardsToRemoteOriginHost(t *testing.T) {
	t.Parallel()
	var hit atomic.Bool
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/tasks/tsk_rem_1/cancel" && r.Header.Get(headerPeerForwarded) == "1" {
			hit.Store(true)
			writeJSON(w, http.StatusOK, map[string]any{"id": "tsk_rem_1", "status": state.TaskStatusCancelled})
			return
		}
		http.NotFound(w, r)
	}))
	defer peerSrv.Close()

	h, srv := newAuditTestNode(t, "host-a", []config.SyncPeerConfig{{ID: "host-b", URL: peerSrv.URL}})
	rawTask, _ := json.Marshal(state.BotTask{ID: "tsk_rem_1", BotID: "alpha", Status: state.TaskStatusRunning})
	h.ApplyRemoteLiveEvent("host-b", "task_created", "alpha", rawTask)

	req := httptest.NewRequest(http.MethodPost, "/api/tasks/tsk_rem_1/cancel", nil)
	req.SetPathValue("taskId", "tsk_rem_1")
	rec := httptest.NewRecorder()
	srv.handleCancelTask(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d body=%s", rec.Code, rec.Body.String())
	}
	if !hit.Load() {
		t.Fatal("expected cancel to be forwarded to host-b")
	}
	if got := rec.Header().Get(headerWarmRoutedHost); got != "host-b" {
		t.Fatalf("expected %s=host-b, got %q", headerWarmRoutedHost, got)
	}
}

func TestDeliverLivePeerPayloadSetsBackoffOnUnauthorized(t *testing.T) {
	t.Parallel()
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer peerSrv.Close()

	peer := config.SyncPeerConfig{ID: "host-b", URL: peerSrv.URL}
	_, srv := newAuditTestNode(t, "host-a", []config.SyncPeerConfig{peer})

	body := bytes.NewBufferString(`{"originHost":"host-a","sentAt":1}`).Bytes()
	err := srv.deliverLivePeerPayload(context.Background(), peer.ID, livePeerPayload{
		peer:  peer,
		batch: liveSyncBatch{OriginHost: "host-a", SentAt: 1},
		body:  body,
	})
	if err == nil || !strings.Contains(err.Error(), "auth failed") {
		t.Fatalf("expected auth failed error, got %v", err)
	}
	if !srv.isLiveSyncPeerBackedOff(peer.ID, time.Now()) {
		t.Fatal("expected peer backoff to be set after 401 unauthorized")
	}
}
