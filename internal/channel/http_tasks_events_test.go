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
	store, reg, th := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry(), &taskHTTPHarness{}
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux := srv.srv.Handler
	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if req.Host = "127.0.0.1:3789"; body != "" {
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
		if _ = json.Unmarshal(getRec.Body.Bytes(), &spawned); spawned.Status == state.TaskStatusCompleted {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tbFailIf(t, spawned.Status != state.TaskStatusCompleted, "task not completed: %+v", spawned)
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
	fullRec := doJSON(http.MethodGet, "/api/tasks/"+spawned.ID+"/events", "")
	if fullRec.Code != http.StatusOK || !strings.Contains(fullRec.Body.String(), "part1:") {
		t.Fatalf("full events missing chunk: %d %s", fullRec.Code, fullRec.Body.String())
	}
	var fullBody struct {
		Events []state.BotTaskEvent `json:"events"`
	}
	_ = json.Unmarshal(fullRec.Body.Bytes(), &fullBody)
	chunkCount, nonChunkCount := 0, 0
	for _, e := range filteredBody.Events {
		if e.EventType == state.TaskEventChunk {
			chunkCount++
		} else {
			nonChunkCount++
		}
	}
	tbFailIf(t, chunkCount != 0 || nonChunkCount == 0, "excludeChunks: chunkCount=%d nonChunkCount=%d", chunkCount, nonChunkCount)
	if len(filteredBody.Events) >= len(fullBody.Events) {
		t.Fatalf("excludeChunks should return fewer events: %d vs %d", len(filteredBody.Events), len(fullBody.Events))
	}
}
func TestPrivateBotLiveTurnStrippedForScopedPrincipal(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, release, turnStarted, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), make(chan struct{}), make(chan struct{}), harness.NewRegistry()
	th := &taskHTTPHarness{fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		if opts.OnText != nil {
			opts.OnText("secret-chunk")
		}
		if opts.OnToolUse != nil {
			opts.OnToolUse("read_file")
		}
		close(turnStarted)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &harness.TurnResult{BotID: opts.Bot.ID, SessionID: "priv-rt", Text: "secret-reply"}, nil
	}}
	reg.Register(th)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "open", Name: "Open", Workspace: filepath.Join(tmp, "open"), Harness: "opencode"}, {ID: "secret", Name: "Secret", Workspace: filepath.Join(tmp, "secret"), Harness: "opencode", PrivateSessions: true}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux, sendDone := srv.srv.Handler, make(chan struct{})
	go func() {
		defer close(sendDone)
		_, _ = h.Send(context.Background(), "secret", "private prompt", hub.SendOptions{Source: "web"})
	}()
	select {
	case <-turnStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for private bot turn to start")
	}
	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "open"})
	defer h.RevokeScopedToken(scopedTok)
	botSegment := func(body string) string {
		if idx := strings.Index(body, `"id":"secret"`); idx >= 0 {
			segment := body[idx:]
			if end := strings.Index(segment, `,{"id"`); end >= 0 {
				return segment[:end]
			}
			return segment
		}
		return ""
	}
	adminSawLive, adminDeadline := false, time.Now().Add(3*time.Second)
	for time.Now().Before(adminDeadline) {
		adminReq := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
		adminReq.Host = "127.0.0.1:3789"
		adminReq.Header.Set("Origin", "http://127.0.0.1:3789")
		adminRec := httptest.NewRecorder()
		mux.ServeHTTP(adminRec, adminReq)
		if adminRec.Code != http.StatusOK {
			t.Fatalf("admin GET /api/bots = %d: %s", adminRec.Code, adminRec.Body.String())
		}
		if strings.Contains(botSegment(adminRec.Body.String()), `"liveTurn"`) {
			adminSawLive = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	tbFailNowIf(t, !adminSawLive, "expected admin /api/bots to observe liveTurn while private bot turn is in flight")
	sawLive := false
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/bots", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", "Bearer "+scopedTok)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("scoped GET /api/bots = %d: %s", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		tbFailIf(t, strings.Contains(body, "secret-chunk"), "scoped status leaked private liveTurn text: %s", body)
		if strings.Contains(botSegment(body), `"liveTurn"`) {
			sawLive = true
			break
		}
	}
	close(release)
	<-sendDone
	tbFailNowIf(t, sawLive, "liveTurn not stripped for private bot in scoped /api/bots")
}
func TestTaskEventsExcludeChunksFiltersInSQLBeforeLimit(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(&taskHTTPHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux, task := srv.srv.Handler, state.BotTask{ID: "tsk_dense_chunks", BotID: "ops", Kind: state.TaskKindWorker, Title: "Dense Chunks", Prompt: "p", Status: state.TaskStatusCompleted, DeviceID: "local", Delivery: state.TaskDeliverySilent, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	tbMust(t, tbDrop1(store.CreateBotTask(task)))
	for i := 0; i < 210; i++ {
		tbMust(t, tbDrop1(store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventChunk, map[string]any{"chunk": "c"})))
	}
	toolEv, msgEv, req := tbVal(store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventToolUse, map[string]any{"tool": "bash"}))(t), tbVal(store.AppendBotTaskEvent(task.ID, task.BotID, state.TaskEventMessage, map[string]any{"role": "assistant", "text": "done"}))(t), httptest.NewRequest(http.MethodGet, "/api/tasks/"+task.ID+"/events?excludeChunks=1&limit=200", nil)
	req.Host = "127.0.0.1:3789"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET events failed: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Events []state.BotTaskEvent `json:"events"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &body))
	if len(body.Events) != 2 {
		t.Fatalf("expected 2 non-chunk events past 210 chunks, got %d: %+v", len(body.Events), body.Events)
	}
	tbFailIf(t, body.Events[0].Seq != toolEv.Seq || body.Events[0].EventType != state.TaskEventToolUse, "event[0] = %+v, want tool_use seq %d", body.Events[0], toolEv.Seq)
	tbFailIf(t, body.Events[1].Seq != msgEv.Seq || body.Events[1].EventType != state.TaskEventMessage, "event[1] = %+v, want message seq %d", body.Events[1], msgEv.Seq)
}
func TestRoutineRunTaskLookupFallback(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), harness.NewRegistry()
	reg.Register(&taskHTTPHarness{})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "ops", Name: "Ops", Workspace: filepath.Join(tmp, "ops"), Harness: "opencode", Schedules: []config.ScheduleConfig{{ID: "mail-watch", Name: "Mail Watch", Prompt: "Check unread mail"}}}, {ID: "secret-bot", Name: "Secret", Workspace: filepath.Join(tmp, "secret"), Harness: "opencode", PrivateSessions: true}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	runID := "tsk_1797275423724_1_42dc8734"
	tbMustf(t, tbDrop1(store.RecordRoutineRun(state.RoutineRun{ID: runID, BotID: "ops", RoutineID: "mail-watch", RoutineName: "Mail Watch", Trigger: "schedule", Status: "error", Delivery: config.RoutineDeliveryNotify, Harness: "gemini", Model: "gemini-2.5-pro", Output: "partial output", Error: "FAILED_PRECONDITION (code 400)", DurationMs: 4321, CostUSD: 0.012, InputTokens: 1200, OutputTokens: 300, StartedAt: "2026-12-14T03:10:00Z", FinishedAt: "2026-12-14T03:10:04Z"})), "RecordRoutineRun: %v")
	tbMustf(t, tbDrop1(store.RecordRoutineRun(state.RoutineRun{ID: "tsk_private_routine_1", BotID: "secret-bot", RoutineID: "priv", RoutineName: "Private Routine", Status: "ok", Output: "classified"})), "RecordRoutineRun private: %v")
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	defer srv.Shutdown(t.Context())
	mux, req := srv.srv.Handler, httptest.NewRequest(http.MethodGet, "/api/tasks/"+runID, nil)
	req.Host = "127.0.0.1:3789"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/tasks/%s = %d %s, want 200", runID, rec.Code, rec.Body.String())
	}
	var got state.BotTask
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &got))
	tbFailIf(t, got.ID != runID || got.BotID != "ops" || got.Kind != state.TaskKindRoutine, "unexpected task identity: %+v", got)
	tbFailIf(t, got.Status != state.TaskStatusFailed || got.Delivery != state.TaskDeliveryWake, "unexpected status/delivery: status=%q delivery=%q", got.Status, got.Delivery)
	tbFailIf(t, got.Title != "Mail Watch" || got.Prompt != "Check unread mail", "unexpected title/prompt: title=%q prompt=%q", got.Title, got.Prompt)
	tbFailIf(t, got.Output != "partial output" || got.Error != "FAILED_PRECONDITION (code 400)", "unexpected output/error: output=%q error=%q", got.Output, got.Error)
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
	tbMust(t, json.Unmarshal(evRec.Body.Bytes(), &evBody))
	if len(evBody.Events) != 2 {
		t.Fatalf("expected 2 synthesized events, got %d: %+v", len(evBody.Events), evBody.Events)
	}
	tbFailIf(t, evBody.Events[0].EventType != state.TaskEventMessage || evBody.Events[1].EventType != state.TaskEventError, "unexpected event types: %+v", evBody.Events)
	evAfterReq := httptest.NewRequest(http.MethodGet, "/api/tasks/"+runID+"/events?afterSeq=1&limit=1", nil)
	evAfterReq.Host = "127.0.0.1:3789"
	evAfterRec := httptest.NewRecorder()
	mux.ServeHTTP(evAfterRec, evAfterReq)
	if evAfterRec.Code != http.StatusOK {
		t.Fatalf("GET events afterSeq=1 = %d %s", evAfterRec.Code, evAfterRec.Body.String())
	}
	evBody.Events = nil
	tbMust(t, json.Unmarshal(evAfterRec.Body.Bytes(), &evBody))
	if len(evBody.Events) != 1 || evBody.Events[0].Seq != 2 || evBody.Events[0].EventType != state.TaskEventError {
		t.Fatalf("afterSeq=1 events = %+v, want seq 2 error", evBody.Events)
	}
	missReq := httptest.NewRequest(http.MethodGet, "/api/tasks/tsk_does_not_exist", nil)
	missReq.Host = "127.0.0.1:3789"
	missRec := httptest.NewRecorder()
	mux.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusNotFound {
		t.Fatalf("GET missing task = %d %s, want 404", missRec.Code, missRec.Body.String())
	}
	opsTok, privReq := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "ops"}), httptest.NewRequest(http.MethodGet, "/api/tasks/tsk_private_routine_1", nil)
	privReq.Host = "127.0.0.1:3789"
	privReq.Header.Set("Authorization", "Bearer "+opsTok)
	privRec := httptest.NewRecorder()
	mux.ServeHTTP(privRec, privReq)
	if privRec.Code != http.StatusForbidden {
		t.Fatalf("GET private routine task with ops scoped token = %d %s, want 403", privRec.Code, privRec.Body.String())
	}
}
