package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPPersistentClientStaleHopIgnoredOnUserTurnsNewAndEnforcedOnLoops(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	var (
		h            *hub.Hub
		mux          http.Handler
		wakeReceived = make(chan string, 8)
		asyncTurns   atomic.Int32
	)
	doScopedJSON := func(tok, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	th := &taskHTTPHarness{}
	th.fn = func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		tok := opts.MCPEnv["PEBBLE_API_TOKEN"]
		if strings.HasPrefix(opts.Prompt, "[Task completed:") {
			wakeReceived <- opts.Prompt
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_" + opts.Bot.ID, Text: "wake-ok"}, nil
		}
		switch {
		case opts.Bot.ID == "prism" && strings.Contains(opts.Prompt, "user-turn-with-stale-hop-4"):
			// Simulate a persistent MCP/CLI process sending stale frozen hop=4 during a fresh user turn.
			msgRec := doScopedJSON(tok, http.MethodPost, "/api/bots/helper/message", `{"message":"hello from stale client","fromBotId":"prism","hop":4}`)
			if msgRec.Code != http.StatusOK {
				return nil, fmt.Errorf("POST /api/bots/helper/message with stale hop=4 failed (%d): %s", msgRec.Code, msgRec.Body.String())
			}
			// Spawn a wake-delivery task with stale frozen hop=4 -> Hub must reset to hop=0 so wake is NOT degraded!
			taskRec := doScopedJSON(tok, http.MethodPost, "/api/bots/prism/tasks", `{"title":"StaleHopWorker","prompt":"worker-run","delivery":"wake","hop":4}`)
			if taskRec.Code != http.StatusCreated {
				return nil, fmt.Errorf("POST /api/bots/prism/tasks with stale hop=4 failed (%d): %s", taskRec.Code, taskRec.Body.String())
			}
			// Schedule a wakeup with stale frozen hop=4 -> Hub must reset to hop=0 and allow it!
			wkpRec := doScopedJSON(tok, http.MethodPost, "/api/wakeups", `{"targetKind":"bot","targetId":"prism","delaySec":3600,"prompt":"later","hop":4}`)
			if wkpRec.Code != http.StatusOK {
				return nil, fmt.Errorf("POST /api/wakeups with stale hop=4 failed (%d): %s", wkpRec.Code, wkpRec.Body.String())
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_prism", Text: "user-turn-ok"}, nil
		case opts.Bot.ID == "prism" && strings.Contains(opts.Prompt, "deep-wake-at-limit"):
			// Simulate a persistent client sending hop=0 while Hub's active turn is actually at MaxBotHopDepth (4).
			// Hub MUST enforce its authoritative hop=4 and reject the loop!
			msgRec := doScopedJSON(tok, http.MethodPost, "/api/bots/helper/message", `{"message":"try bypass","fromBotId":"prism","hop":0}`)
			if msgRec.Code == http.StatusOK || !strings.Contains(msgRec.Body.String(), "hop limit") {
				return nil, fmt.Errorf("expected hop limit rejection at active hop=4, got (%d): %s", msgRec.Code, msgRec.Body.String())
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_prism", Text: "blocked-at-limit"}, nil
		case strings.Contains(opts.Prompt, "worker-run"):
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_worker", Text: "worker-done"}, nil
		default:
			if strings.Contains(opts.Prompt, "http-async-pingpong") {
				asyncTurns.Add(1)
				next := "helper"
				if opts.Bot.ID == "helper" {
					next = "prism"
				}
				rec := doScopedJSON(tok, http.MethodPost, "/api/bots/"+next+"/message", `{"message":"http-async-pingpong","async":true,"replyDelivery":"record","hop":0}`)
				if rec.Code == http.StatusAccepted {
					var parsed struct {
						Task state.BotTask `json:"task"`
					}
					if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err == nil && parsed.Task.ID != "" {
						_, _ = h.WaitTask(ctx, parsed.Task.ID)
					}
				}
				return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_" + opts.Bot.ID, Text: "pingpong"}, nil
			}
			return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "ses_" + opts.Bot.ID, Text: "ok"}, nil
		}
	}

	reg := harness.NewRegistry()
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "prism", Name: "Prism", Workspace: filepath.Join(tmp, "prism"), Harness: "opencode"},
			{ID: "helper", Name: "Helper", Workspace: filepath.Join(tmp, "helper"), Harness: "opencode"},
		},
	}
	h = hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux = srv.srv.Handler

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1. First hit hop limit (4) on a deep wake turn: sending hop=0 from client MUST still be rejected.
	if res, err := h.Send(ctx, "prism", "deep-wake-at-limit", hub.SendOptions{Source: "task:tsk_deep", Hop: hub.MaxBotHopDepth}); err != nil || res.Text != "blocked-at-limit" {
		t.Fatalf("deep-wake-at-limit failed: res=%+v err=%v", res, err)
	}

	// 2. Next user turn: persistent client sends stale hop=4 -> MUST succeed AND worker wake MUST NOT degrade.
	if res, err := h.HandleInput(ctx, "prism", "user-turn-with-stale-hop-4", hub.SendOptions{Source: "web"}); err != nil || res.Text != "user-turn-ok" {
		t.Fatalf("user-turn-with-stale-hop-4 failed: res=%+v err=%v", res, err)
	}
	select {
	case w := <-wakeReceived:
		if !strings.Contains(w, "StaleHopWorker") {
			t.Fatalf("unexpected wake prompt: %s", w)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for StaleHopWorker wake (hop was not reset)")
	}

	// 3. After /new (RotateSession), persistent client STILL sending stale hop=4 -> MUST succeed & wake cleanly.
	if _, err := h.HandleInput(ctx, "prism", "/new", hub.SendOptions{Source: "web"}); err != nil {
		t.Fatalf("/new failed: %v", err)
	}
	if res, err := h.HandleInput(ctx, "prism", "user-turn-with-stale-hop-4", hub.SendOptions{Source: "web"}); err != nil || res.Text != "user-turn-ok" {
		t.Fatalf("post-/new user-turn-with-stale-hop-4 failed: res=%+v err=%v", res, err)
	}
	select {
	case w := <-wakeReceived:
		if !strings.Contains(w, "StaleHopWorker") {
			t.Fatalf("unexpected post-/new wake prompt: %s", w)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for post-/new StaleHopWorker wake")
	}

	// 4. Real circular async ping-pong over HTTP scoped tokens (even when client sends hop=0) MUST stop at MaxBotHopDepth.
	if _, err := h.HandleInput(ctx, "prism", "http-async-pingpong", hub.SendOptions{Source: "web"}); err != nil {
		t.Fatalf("http-async-pingpong failed: %v", err)
	}
	if got := asyncTurns.Load(); got > int32(hub.MaxBotHopDepth+1) {
		t.Fatalf("async HTTP ping-pong ran %d turns, exceeded MaxBotHopDepth=%d", got, hub.MaxBotHopDepth)
	}
}
