package channel

import (
	"bot-hub/internal/cluster"
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTryForwardWarmBotMessageProbesStickyHostOnStaleOfflineFlag(t *testing.T) {
	var hits atomic.Int32
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bots/pebble/message" && r.Method == http.MethodPost {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"async":true,"accepted":true}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer peerSrv.Close()

	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	tbMust(t, err)
	msgStore, err := state.NewMessageStore(filepath.Join(tmp, "messages"))
	tbMust(t, err)
	reg := harness.NewRegistry()
	reg.Register(noopHarness{kind: "opencode"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		MessagesDir: filepath.Join(tmp, "messages"),
		Bots:        []config.BotConfig{{ID: "pebble", Name: "Pebble", Workspace: filepath.Join(tmp, "pebble"), Harness: "opencode"}},
		Sync: &config.SyncConfig{
			Peers: []config.SyncPeerConfig{{ID: "predator-a0c1", URL: peerSrv.URL, Token: "peer-tok"}},
		},
	}
	h := hub.New(cfg, store, msgStore, reg)
	defer h.Close()
	_, err = store.ImportSessions([]state.SyncSessionRow{{
		ID:           "ses_sticky_probe_1",
		BotID:        "pebble",
		Status:       "active",
		Harness:      "opencode",
		OwnerHost:    "predator-a0c1",
		TurnCount:    1,
		CreatedAt:    time.Now().UTC().Add(-10 * time.Minute).Format(state.FixedWidthUTCFormat),
		LastActiveAt: time.Now().UTC().Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat),
	}})
	tbMust(t, err)

	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	defer s.Shutdown(t.Context())

	// Simulate a stale offline flap in fleetPeerObs while the sticky host is actually reachable.
	s.fleetObsMu.Lock()
	if s.fleetPeerObs == nil {
		s.fleetPeerObs = make(map[string]cluster.PeerObservation)
	}
	s.fleetPeerObs["predator-a0c1"] = cluster.PeerObservation{HostID: "predator-a0c1", Online: false}
	s.fleetObsMu.Unlock()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/bots/pebble/message", nil)
	forwarded := s.tryForwardWarmBotMessage(rec, req, "pebble", messageReq{Message: "retry secret card", Async: true})
	tbFailIf(t, !forwarded, "expected sticky host probe to succeed despite stale fleetPeerObs offline flag")
	tbFailIf(t, hits.Load() != 1, "expected 1 hit on predator-a0c1, got %d", hits.Load())
	tbFailIf(t, rec.Header().Get(headerWarmRoutedHost) != "predator-a0c1", "unexpected routed host header: %q", rec.Header().Get(headerWarmRoutedHost))

	// When the sticky host is genuinely unreachable, log the exact fallback reason.
	peerSrv.Close()
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(origOut)

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/bots/pebble/message", nil)
	forwarded2 := s.tryForwardWarmBotMessage(rec2, req2, "pebble", messageReq{Message: "retry secret card 2", Async: true})
	tbFailIf(t, forwarded2, "expected fallback to local when sticky host is genuinely unreachable")
	if !strings.Contains(logBuf.String(), "all_candidates_failed") || !strings.Contains(logBuf.String(), "stickyHost=predator-a0c1") {
		t.Fatalf("expected fallback log with reason and stickyHost, got: %s", logBuf.String())
	}
}
