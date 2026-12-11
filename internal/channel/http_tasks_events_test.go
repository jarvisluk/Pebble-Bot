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

func TestTaskEventsExcludeChunksFiltersInSQLBeforeLimit(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry()
	reg.Register(&taskHTTPHarness{})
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

	task := state.BotTask{
		ID:        "tsk_dense_chunks",
		BotID:     "ops",
		Kind:      state.TaskKindWorker,
		Title:     "Dense Chunks",
		Prompt:    "p",
		Status:    state.TaskStatusCompleted,
		DeviceID:  "local",
		Delivery:  state.TaskDeliverySilent,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	if _, err := store.CreateBotTask(task); err != nil {
		t.Fatal(err)
	}
	// Insert >200 chunk rows BEFORE tool_use and message rows to prove SQL
	// filters chunk rows BEFORE applying LIMIT 200.
	for i := 0; i < 210; i++ {
		if _, err := store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventChunk, map[string]any{"chunk": "c"}); err != nil {
			t.Fatal(err)
		}
	}
	toolEv, err := store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventToolUse, map[string]any{"tool": "bash"})
	if err != nil {
		t.Fatal(err)
	}
	msgEv, err := store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventMessage, map[string]any{"role": "assistant", "text": "done"})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/tasks/"+task.ID+"/events?excludeChunks=1&limit=200", nil)
	req.Host = "127.0.0.1:3789"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET events failed: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Events []state.BotTaskEvent `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Events) != 2 {
		t.Fatalf("expected 2 non-chunk events past 210 chunks, got %d: %+v", len(body.Events), body.Events)
	}
	if body.Events[0].Seq != toolEv.Seq || body.Events[0].EventType != state.TaskEventToolUse {
		t.Fatalf("event[0] = %+v, want tool_use seq %d", body.Events[0], toolEv.Seq)
	}
	if body.Events[1].Seq != msgEv.Seq || body.Events[1].EventType != state.TaskEventMessage {
		t.Fatalf("event[1] = %+v, want message seq %d", body.Events[1], msgEv.Seq)
	}
}
