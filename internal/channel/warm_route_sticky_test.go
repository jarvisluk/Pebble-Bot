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

func TestCardAndNextStepForwardToIdleStickyWarmHost(t *testing.T) {
	var nextStepHits, cardHits atomic.Int32
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(headerPeerForwarded) != "1" {
			http.Error(w, "missing forwarded header", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/messages/msg_ns_1/next-step":
			nextStepHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"wokeBot":true}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/cards/msg_card_1/respond":
			cardHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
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
		ID:           "ses_sticky_cards_1",
		BotID:        "pebble",
		Status:       "active",
		Harness:      "opencode",
		OwnerHost:    "predator-a0c1",
		TurnCount:    1,
		CreatedAt:    time.Now().UTC().Add(-20 * time.Minute).Format(state.FixedWidthUTCFormat),
		LastActiveAt: time.Now().UTC().Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat),
	}})
	tbMust(t, err)

	_, err = store.AppendMessage(state.ChatMessage{
		ID:         "msg_ns_1",
		BotID:      "pebble",
		SessionID:  "ses_sticky_cards_1",
		Turn:       1,
		Role:       "assistant",
		From:       "bot:pebble",
		Text:       "pick next step",
		OriginHost: "predator-a0c1",
		CreatedAt:  time.Now().UTC().Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat),
	})
	tbMust(t, err)
	_, err = store.AppendMessage(state.ChatMessage{
		ID:         "msg_card_1",
		BotID:      "pebble",
		SessionID:  "ses_sticky_cards_1",
		Turn:       1,
		Role:       "assistant",
		From:       "bot:pebble",
		Text:       "confirm action",
		OriginHost: "predator-a0c1",
		CreatedAt:  time.Now().UTC().Add(-2 * time.Minute).Format(state.FixedWidthUTCFormat),
	})
	tbMust(t, err)

	s := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1", APIToken: "admin-tok"})
	defer s.Shutdown(t.Context())

	// Next-step selection while predator-a0c1 is idle must forward to sticky warm host.
	nsReq := httptest.NewRequest(http.MethodPost, "/api/messages/msg_ns_1/next-step", strings.NewReader(`{"optionId":"opt1","source":"mobile"}`))
	nsReq.SetPathValue("id", "msg_ns_1")
	nsRec := httptest.NewRecorder()
	s.handleMessageNextStep(nsRec, nsReq)
	tbFailIf(t, nsRec.Code != http.StatusOK, "expected next-step forward status 200, got %d body=%s", nsRec.Code, nsRec.Body.String())
	tbFailIf(t, nextStepHits.Load() != 1, "expected 1 next-step hit on predator-a0c1, got %d", nextStepHits.Load())
	tbFailIf(t, nsRec.Header().Get(headerWarmRoutedHost) != "predator-a0c1", "unexpected next-step routed host: %q", nsRec.Header().Get(headerWarmRoutedHost))

	// Card response while predator-a0c1 is idle must also forward to sticky warm host.
	cardReq := httptest.NewRequest(http.MethodPost, "/api/cards/msg_card_1/respond", strings.NewReader(`{"actionId":"ok"}`))
	cardReq.SetPathValue("id", "msg_card_1")
	cardRec := httptest.NewRecorder()
	s.handleCardRespond(cardRec, cardReq)
	tbFailIf(t, cardRec.Code != http.StatusOK, "expected card respond forward status 200, got %d body=%s", cardRec.Code, cardRec.Body.String())
	tbFailIf(t, cardHits.Load() != 1, "expected 1 card respond hit on predator-a0c1, got %d", cardHits.Load())
	tbFailIf(t, cardRec.Header().Get(headerWarmRoutedHost) != "predator-a0c1", "unexpected card routed host: %q", cardRec.Header().Get(headerWarmRoutedHost))

	// Already-forwarded requests must execute locally instead of looping.
	loopReq := httptest.NewRequest(http.MethodPost, "/api/messages/msg_ns_1/next-step", strings.NewReader(`{"optionId":"opt1","source":"mobile"}`))
	loopReq.Header.Set(headerPeerForwarded, "1")
	loopReq.SetPathValue("id", "msg_ns_1")
	loopRec := httptest.NewRecorder()
	s.handleMessageNextStep(loopRec, loopReq)
	tbFailIf(t, nextStepHits.Load() != 1, "expected forwarded request not to loop back to peer, got %d hits", nextStepHits.Load())
}
