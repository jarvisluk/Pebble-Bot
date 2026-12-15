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
		req.Host = "127.0.0.1:3789"
		tbIf(body != "", func() { req.Header.Set("Content-Type", "application/json") })
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	spawnRec := doJSON(http.MethodPost, "/api/bots/ops/tasks", `{"title":"Chunked","prompt":"stream please","delivery":"silent"}`)
	tbLazyF(t, spawnRec.Code != http.StatusCreated, "spawn failed: %d %s", func() []any { return []any{spawnRec.Code, spawnRec.Body.String()} })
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
	tbFailIf(t, spawned.Status != state.TaskStatusCompleted, "task not completed: %+v", spawned)
	fullRec := doJSON(http.MethodGet, "/api/tasks/"+spawned.ID+"/events", "")
	tbLazyF(t, fullRec.Code != http.StatusOK || !strings.Contains(fullRec.Body.String(), "part1:"), "full events missing chunk: %d %s", func() []any { return []any{fullRec.Code, fullRec.Body.String()} })
	var fullBody struct {
		Events []state.BotTaskEvent `json:"events"`
	}
	_ = json.Unmarshal(fullRec.Body.Bytes(), &fullBody)
	filteredRec := doJSON(http.MethodGet, "/api/tasks/"+spawned.ID+"/events?excludeChunks=1", "")
	tbLazyF(t, filteredRec.Code != http.StatusOK, "excludeChunks failed: %d %s", func() []any { return []any{filteredRec.Code, filteredRec.Body.String()} })
	tbLazyF(t, strings.Contains(filteredRec.Body.String(), "part1:") || strings.Contains(filteredRec.Body.String(), `"chunk"`), "excludeChunks still returned chunk events: %s", func() []any { return []any{filteredRec.Body.String()} })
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
	tbFailIf(t, chunkCount != 0 || nonChunkCount == 0, "excludeChunks: chunkCount=%d nonChunkCount=%d", chunkCount, nonChunkCount)
	tbLazyF(t, len(filteredBody.Events) >= len(fullBody.Events), "excludeChunks should return fewer events: %d vs %d", func() []any { return []any{len(filteredBody.Events), len(fullBody.Events)} })
}
func TestPrivateBotLiveTurnStrippedForScopedPrincipal(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	store, release, reg := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t), make(chan struct{}), harness.NewRegistry()
	th := &taskHTTPHarness{fn: func(ctx context.Context, opts harness.RunOptions) (*harness.TurnResult, error) {
		tbIf(opts.OnText != nil, func() { opts.OnText("secret-chunk") })
		tbIf(opts.OnToolUse != nil, func() { opts.OnToolUse("read_file") })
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
	scopedTok := h.IssueScopedToken(hub.ScopedTokenClaims{BotID: "open"})
	defer h.RevokeScopedToken(scopedTok)
	deadline, sawLive := time.Now().Add(3*time.Second), false
	for time.Now().Before(deadline) {
		req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Origin", "http://127.0.0.1:3789")
		req.Header.Set("Authorization", "Bearer "+scopedTok)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		tbLazyF(t, rec.Code != http.StatusOK, "scoped GET /api/status = %d: %s", func() []any { return []any{rec.Code, rec.Body.String()} })
		body := rec.Body.String()
		tbFailIf(t, strings.Contains(body, "secret-chunk"), "scoped status leaked private liveTurn text: %s", body)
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
	tbFailNowIf(t, sawLive, "liveTurn not stripped for private bot in scoped /api/status")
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
	tbLazyF(t, rec.Code != http.StatusOK, "GET events failed: %d %s", func() []any { return []any{rec.Code, rec.Body.String()} })
	var body struct {
		Events []state.BotTaskEvent `json:"events"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &body))
	tbLazyF(t, len(body.Events) != 2, "expected 2 non-chunk events past 210 chunks, got %d: %+v", func() []any { return []any{len(body.Events), body.Events} })
	tbFailIf(t, body.Events[0].Seq != toolEv.Seq || body.Events[0].EventType != state.TaskEventToolUse, "event[0] = %+v, want tool_use seq %d", body.Events[0], toolEv.Seq)
	tbFailIf(t, body.Events[1].Seq != msgEv.Seq || body.Events[1].EventType != state.TaskEventMessage, "event[1] = %+v, want message seq %d", body.Events[1], msgEv.Seq)
}
