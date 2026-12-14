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

func TestRoutineRunTaskLookupFallback(t *testing.T) {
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
			{
				ID:        "ops",
				Name:      "Ops",
				Workspace: filepath.Join(tmp, "ops"),
				Harness:   "opencode",
				Schedules: []config.ScheduleConfig{
					{ID: "mail-watch", Name: "Mail Watch", Prompt: "Check unread mail"},
				},
			},
			{
				ID:              "secret-bot",
				Name:            "Secret",
				Workspace:       filepath.Join(tmp, "secret"),
				Harness:         "opencode",
				PrivateSessions: true,
			},
		},
	}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()

	// Insert a routine_runs record with a tsk_ ID and NO corresponding bot_tasks row
	// (mirrors cross-node synced routine_runs).
	runID := "tsk_1797275423724_1_42dc8734"
	if _, err := store.RecordRoutineRun(state.RoutineRun{
		ID:           runID,
		BotID:        "ops",
		RoutineID:    "mail-watch",
		RoutineName:  "Mail Watch",
		Trigger:      "schedule",
		Status:       "error",
		Delivery:     config.RoutineDeliveryNotify,
		Harness:      "gemini",
		Model:        "gemini-2.5-pro",
		Output:       "partial output",
		Error:        "FAILED_PRECONDITION (code 400)",
		DurationMs:   4321,
		CostUSD:      0.012,
		InputTokens:  1200,
		OutputTokens: 300,
		StartedAt:    "2026-12-14T03:10:00Z",
		FinishedAt:   "2026-12-14T03:10:04Z",
	}); err != nil {
		t.Fatalf("RecordRoutineRun: %v", err)
	}

	if _, err := store.RecordRoutineRun(state.RoutineRun{
		ID:          "tsk_private_routine_1",
		BotID:       "secret-bot",
		RoutineID:   "priv",
		RoutineName: "Private Routine",
		Status:      "ok",
		Output:      "classified",
	}); err != nil {
		t.Fatalf("RecordRoutineRun private: %v", err)
	}

	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler

	// 1. GET /api/tasks/{id} projects routine_runs into a BotTask.
	req := httptest.NewRequest(http.MethodGet, "/api/tasks/"+runID, nil)
	req.Host = "127.0.0.1:3789"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/tasks/%s = %d %s, want 200", runID, rec.Code, rec.Body.String())
	}
	var got state.BotTask
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != runID || got.BotID != "ops" || got.Kind != state.TaskKindRoutine {
		t.Fatalf("unexpected task identity: %+v", got)
	}
	if got.Status != state.TaskStatusFailed || got.Delivery != state.TaskDeliveryWake {
		t.Fatalf("unexpected status/delivery: status=%q delivery=%q", got.Status, got.Delivery)
	}
	if got.Title != "Mail Watch" || got.Prompt != "Check unread mail" {
		t.Fatalf("unexpected title/prompt: title=%q prompt=%q", got.Title, got.Prompt)
	}
	if got.Output != "partial output" || got.Error != "FAILED_PRECONDITION (code 400)" {
		t.Fatalf("unexpected output/error: output=%q error=%q", got.Output, got.Error)
	}

	// 2. GET /api/tasks/{id}/events synthesizes assistant message + error events and honors afterSeq/limit.
	evReq := httptest.NewRequest(http.MethodGet, "/api/tasks/"+runID+"/events", nil)
	evReq.Host = "127.0.0.1:3789"
	evRec := httptest.NewRecorder()
	mux.ServeHTTP(evRec, evReq)
	if evRec.Code != http.StatusOK {
		t.Fatalf("GET /api/tasks/%s/events = %d %s, want 200", runID, evRec.Code, evRec.Body.String())
	}
	var evBody struct {
		Events []state.BotTaskEvent `json:"events"`
	}
	if err := json.Unmarshal(evRec.Body.Bytes(), &evBody); err != nil {
		t.Fatal(err)
	}
	if len(evBody.Events) != 2 {
		t.Fatalf("expected 2 synthesized events, got %d: %+v", len(evBody.Events), evBody.Events)
	}
	if evBody.Events[0].EventType != state.TaskEventMessage || evBody.Events[1].EventType != state.TaskEventError {
		t.Fatalf("unexpected event types: %+v", evBody.Events)
	}

	evAfterReq := httptest.NewRequest(http.MethodGet, "/api/tasks/"+runID+"/events?afterSeq=1&limit=1", nil)
	evAfterReq.Host = "127.0.0.1:3789"
	evAfterRec := httptest.NewRecorder()
	mux.ServeHTTP(evAfterRec, evAfterReq)
	if evAfterRec.Code != http.StatusOK {
		t.Fatalf("GET events afterSeq=1 = %d %s", evAfterRec.Code, evAfterRec.Body.String())
	}
	evBody.Events = nil
	if err := json.Unmarshal(evAfterRec.Body.Bytes(), &evBody); err != nil {
		t.Fatal(err)
	}
	if len(evBody.Events) != 1 || evBody.Events[0].Seq != 2 || evBody.Events[0].EventType != state.TaskEventError {
		t.Fatalf("afterSeq=1 events = %+v, want seq 2 error", evBody.Events)
	}

	// 3. Unknown IDs still return 404.
	missReq := httptest.NewRequest(http.MethodGet, "/api/tasks/tsk_does_not_exist", nil)
	missReq.Host = "127.0.0.1:3789"
	missRec := httptest.NewRecorder()
	mux.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusNotFound {
		t.Fatalf("GET missing task = %d %s, want 404", missRec.Code, missRec.Body.String())
	}

	// 4. Scoped token for ops cannot access private bot's routine-run fallback.
	opsTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"})
	privReq := httptest.NewRequest(http.MethodGet, "/api/tasks/tsk_private_routine_1", nil)
	privReq.Host = "127.0.0.1:3789"
	privReq.Header.Set("Authorization", "Bearer "+opsTok)
	privRec := httptest.NewRecorder()
	mux.ServeHTTP(privRec, privReq)
	if privRec.Code != http.StatusForbidden {
		t.Fatalf("GET private routine task with ops scoped token = %d %s, want 403", privRec.Code, privRec.Body.String())
	}
}
