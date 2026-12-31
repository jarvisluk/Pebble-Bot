package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
)

// TestPeerDisconnectFastConfirmTriggersHostOfflineAndReconnectCancels verifies
// that a Mesh peer disconnect triggers fast offline failover after the short
// confirmation grace (instead of stalling 120s), and that reconnecting within
// the grace window cancels the timer with zero false offline transitions.
func TestPeerDisconnectFastConfirmTriggersHostOfflineAndReconnectCancels(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state", "sessions.json")
	store, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	_ = store.GetOrCreateHostID("mac-mini")

	var pid mesh.PeerID
	copy(pid[:], []byte("acer-peer-id-test-00000000000000"))

	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
		StateFile:   stateFile,
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "acer", Label: "Acer", URL: "mesh://" + pid.String()},
			},
		},
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: filepath.Join(dir, "workspaces", "alpha")},
		},
	}
	h := hub.New(cfg, store, nil, harness.NewRegistry())
	defer h.Close()

	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	tk, err := store.CreateBotTask(state.BotTask{
		ID:         "tsk_chan_fast_1",
		BotID:      "alpha",
		Kind:       state.TaskKindWorker,
		Title:      "Acer build",
		Prompt:     "Run build",
		Status:     state.TaskStatusRunning,
		DeviceID:   "acer",
		OriginHost: "acer",
		Delivery:   state.TaskDeliverySilent,
		CreatedAt:  nowStr,
		UpdatedAt:  nowStr,
	})
	if err != nil {
		t.Fatalf("CreateBotTask: %v", err)
	}

	srv := NewHTTPServer(h, config.HTTPConfig{})
	srv.SetPeerOfflineConfirmGrace(400 * time.Millisecond)

	// 1. Transient disconnect followed by quick reconnect cancels the timer.
	srv.schedulePeerOfflineConfirm(pid)
	srv.cancelPeerOfflineConfirmTimer(pid)
	graceWait := time.NewTimer(450 * time.Millisecond)
	<-graceWait.C

	got, ok, err := store.GetBotTask(tk.ID)
	if err != nil || !ok {
		t.Fatalf("GetBotTask after cancelled disconnect: ok=%v err=%v", ok, err)
	}
	if got.Status != state.TaskStatusRunning {
		t.Fatalf("expected task to remain running when peer reconnected in grace, got %q", got.Status)
	}

	// 2. Sustained disconnect triggers fast offline failover promptly.
	srv.SetPeerOfflineConfirmGrace(60 * time.Millisecond)
	srv.schedulePeerOfflineConfirm(pid)
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for {
		got, ok, _ = store.GetBotTask(tk.ID)
		if ok && got.Status == state.TaskStatusPausedOffline {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for fast peer offline confirm to pause task, status=%q", got.Status)
		case <-ticker.C:
		}
	}
}

type stubPausedOfflineHarness struct{}

func (s *stubPausedOfflineHarness) Kind() string                             { return "fake" }
func (s *stubPausedOfflineHarness) Label() string                            { return "Fake" }
func (s *stubPausedOfflineHarness) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }
func (s *stubPausedOfflineHarness) Binary() string                           { return "fake" }
func (s *stubPausedOfflineHarness) Close()                                   {}
func (s *stubPausedOfflineHarness) Available(context.Context) (bool, string) { return true, "" }
func (s *stubPausedOfflineHarness) RunTurn(_ context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
	return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "s-po", Text: "resumed locally"}, nil
}

// TestPausedOfflineHTTPFallbackBypassOfflinePeer verifies that HTTP task endpoints
// (/send, /resume, /cancel) bypass an unreachable/offline origin peer and fall back
// locally when a task is in paused_offline (rather than failing with 502).
func TestPausedOfflineHTTPFallbackBypassOfflinePeer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state", "sessions.json")
	store, err := state.NewStore(stateFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	_ = store.GetOrCreateHostID("mac-mini")

	reg := harness.NewRegistry()
	reg.Register(&stubPausedOfflineHarness{})
	cfg := &config.HubConfig{
		ProjectRoot: dir,
		SharedDir:   filepath.Join(dir, "workspaces", "_shared"),
		StateFile:   stateFile,
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{
				{ID: "acer", Label: "Acer", URL: "http://127.0.0.1:1"},
			},
		},
		Bots: []config.BotConfig{
			{ID: "alpha", Name: "Alpha", Harness: "fake", Workspace: filepath.Join(dir, "workspaces", "alpha")},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	nowStr := time.Now().UTC().Format(state.FixedWidthUTCFormat)
	makeTask := func(id string) state.BotTask {
		tk, cErr := store.CreateBotTask(state.BotTask{
			ID: id, BotID: "alpha", Kind: state.TaskKindWorker, Title: id, Prompt: "work",
			Status: state.TaskStatusPausedOffline, DeviceID: "local", OriginHost: "acer",
			Delivery: state.TaskDeliverySilent, CreatedAt: nowStr, UpdatedAt: nowStr,
		})
		if cErr != nil {
			t.Fatalf("CreateBotTask(%s): %v", id, cErr)
		}
		// Even if a stale remoteLiveTask entry still points to offline "acer",
		// HTTP endpoints must fall back locally instead of returning 502.
		h.ReconcileRemoteLiveHost("acer", nil, []state.BotTask{tk})
		return tk
	}

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "adm-tok"})
	defer srv.Shutdown(t.Context())
	handler := srv.srv.Handler

	// 1. POST /api/tasks/{id}/send falls back locally and starts on this host.
	sendTk := makeTask("tsk_http_po_send")
	reqSend := httptest.NewRequest(http.MethodPost, "/api/tasks/"+sendTk.ID+"/send", bytes.NewReader([]byte(`{"message":"continue locally"}`)))
	reqSend.Host = "127.0.0.1:3789"
	reqSend.Header.Set("Authorization", "Bearer adm-tok")
	reqSend.Header.Set("Content-Type", "application/json")
	recSend := httptest.NewRecorder()
	handler.ServeHTTP(recSend, reqSend)
	if recSend.Code != http.StatusOK {
		t.Fatalf("POST /send on paused_offline returned %d: %s", recSend.Code, recSend.Body.String())
	}

	// 2. POST /api/tasks/{id}/resume falls back locally and resumes on this host.
	resTk := makeTask("tsk_http_po_resume")
	reqRes := httptest.NewRequest(http.MethodPost, "/api/tasks/"+resTk.ID+"/resume", nil)
	reqRes.Host = "127.0.0.1:3789"
	reqRes.Header.Set("Authorization", "Bearer adm-tok")
	recRes := httptest.NewRecorder()
	handler.ServeHTTP(recRes, reqRes)
	if recRes.Code != http.StatusOK {
		t.Fatalf("POST /resume on paused_offline returned %d: %s", recRes.Code, recRes.Body.String())
	}

	// 3. POST /api/tasks/{id}/cancel falls back locally and cancels cleanly.
	cancelTk := makeTask("tsk_http_po_cancel")
	reqCan := httptest.NewRequest(http.MethodPost, "/api/tasks/"+cancelTk.ID+"/cancel", nil)
	reqCan.Host = "127.0.0.1:3789"
	reqCan.Header.Set("Authorization", "Bearer adm-tok")
	recCan := httptest.NewRecorder()
	handler.ServeHTTP(recCan, reqCan)
	if recCan.Code != http.StatusOK {
		t.Fatalf("POST /cancel on paused_offline returned %d: %s", recCan.Code, recCan.Body.String())
	}
	gotCan, _ := h.GetTask(cancelTk.ID)
	if gotCan == nil || gotCan.Status != state.TaskStatusCancelled {
		t.Fatalf("expected cancelled status after local fallback cancel, got %+v", gotCan)
	}
}
