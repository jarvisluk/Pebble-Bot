package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTaskEventsExcludeChunks(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	th := &taskHTTPHarness{}
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler

	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1:3789"
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	spawnRec := doJSON(http.MethodPost, "/api/bots/ops/tasks", `{"title":"Chunked","prompt":"stream please","delivery":"silent"}`)
	if spawnRec.Code != http.StatusCreated {
		t.Fatalf("spawn failed: %d %s", spawnRec.Code, spawnRec.Body.String())
	}
	var spawned state.BotTask
	_ = json.Unmarshal(spawnRec.Body.Bytes(), &spawned)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		getRec := doJSON(http.MethodGet, "/api/tasks/"+spawned.ID, "")
		_ = json.Unmarshal(getRec.Body.Bytes(), &spawned)
		if spawned.Status == state.TaskStatusCompleted {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if spawned.Status != state.TaskStatusCompleted {
		t.Fatalf("task not completed: %+v", spawned)
	}

	fullRec := doJSON(http.MethodGet, "/api/tasks/"+spawned.ID+"/events", "")
	if fullRec.Code != http.StatusOK || !strings.Contains(fullRec.Body.String(), "part1:") {
		t.Fatalf("full events missing chunk: %d %s", fullRec.Code, fullRec.Body.String())
	}
	var fullBody struct {
		Events []state.BotTaskEvent `json:"events"`
	}
	_ = json.Unmarshal(fullRec.Body.Bytes(), &fullBody)

	filteredRec := doJSON(http.MethodGet, "/api/tasks/"+spawned.ID+"/events?excludeChunks=1", "")
	if filteredRec.Code != http.StatusOK {
		t.Fatalf("excludeChunks failed: %d %s", filteredRec.Code, filteredRec.Body.String())
	}
	if strings.Contains(filteredRec.Body.String(), "part1:") || strings.Contains(filteredRec.Body.String(), `"chunk"`) {
		t.Fatalf("excludeChunks still returned chunk events: %s", filteredRec.Body.String())
	}
	var filteredBody struct {
		Events []state.BotTaskEvent `json:"events"`
	}
	_ = json.Unmarshal(filteredRec.Body.Bytes(), &filteredBody)
	chunkCount, nonChunkCount := 0, 0
	for _, e := range filteredBody.Events {
		if e.EventType == state.TaskEventChunk {
			chunkCount++
		} else {
			nonChunkCount++
		}
	}
	if chunkCount != 0 || nonChunkCount == 0 {
		t.Fatalf("excludeChunks: chunkCount=%d nonChunkCount=%d", chunkCount, nonChunkCount)
	}
	if len(filteredBody.Events) >= len(fullBody.Events) {
		t.Fatalf("excludeChunks should return fewer events: %d vs %d", len(filteredBody.Events), len(fullBody.Events))
	}
}

func TestPrivateBotLiveTurnStrippedForScopedPrincipal(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	reg := harness.NewRegistry()
	th := &taskHTTPHarness{fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		if opts.OnText != nil {
			opts.OnText("secret-chunk")
		}
		if opts.OnToolUse != nil {
			opts.OnToolUse("read_file")
		}
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "priv-rt", Text: "secret-reply"}, nil
	}}
	reg.Register(th)
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{ID: "open", Name: "Open", Workspace: filepath.Join(tmp, "open"), Harness: "opencode"},
			{ID: "secret", Name: "Secret", Workspace: filepath.Join(tmp, "secret"), Harness: "opencode", PrivateSessions: true},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler

	sendDone := make(chan struct{})
	go func() {
		defer close(sendDone)
		_, _ = h.Send(context.Background(), "secret", "private prompt", hub.SendOptions{Source: "web"})
	}()

	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "open"})
	defer h.RevokeScopedToken(scopedTok)

	deadline := time.Now().Add(3 * time.Second)
	sawLive := false
	for time.Now().Before(deadline) {
		req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", "Bearer "+scopedTok)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("scoped GET /api/status = %d: %s", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if strings.Contains(body, "secret-chunk") {
			t.Fatalf("scoped status leaked private liveTurn text: %s", body)
		}
		// The running private bot's own liveTurn must be stripped; the status
		// should not carry a liveTurn for "secret".
		if idx := strings.Index(body, `"id":"secret"`); idx >= 0 {
			segment := body[idx:]
			if end := strings.Index(segment, `,{"id"`); end >= 0 {
				segment = segment[:end]
			}
			if strings.Contains(segment, `"liveTurn"`) {
				sawLive = true
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(release)
	<-sendDone
	if sawLive {
		t.Fatal("liveTurn not stripped for private bot in scoped /api/status")
	}
}
