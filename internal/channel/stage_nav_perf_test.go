package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/desktop"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type countingCommandRunner struct {
	noopHarness
	listCalls atomic.Int64
	delay     time.Duration
}

func (r *countingCommandRunner) ListCommands(_ context.Context, bot config.BotConfig) ([]harness.SlashCommand, error) {
	r.listCalls.Add(1)
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	entries, _ := os.ReadDir(filepath.Join(bot.Workspace, ".claude", "commands"))
	out := make([]harness.SlashCommand, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		raw, _ := os.ReadFile(filepath.Join(bot.Workspace, ".claude", "commands", ent.Name()))
		out = append(out, harness.SlashCommand{
			Name:        ent.Name(),
			Description: string(raw),
			Source:      "workspace",
		})
	}
	return out, nil
}

func setupPerfHubAndServer(t testing.TB, runner harness.Harness) (*hub.Hub, *HTTPServer, string) {
	t.Helper()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "alpha")
	cmdDir := filepath.Join(ws, ".claude", "commands")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatalf("mkdir commands: %v", err)
	}
	for i := 0; i < 24; i++ {
		p := filepath.Join(cmdDir, fmt.Sprintf("cmd-%02d.md", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("Command %02d description payload", i)), 0o644); err != nil {
			t.Fatalf("write cmd: %v", err)
		}
	}

	st, err := state.NewStore(filepath.Join(tmp, "sessions.json"))
	if err != nil {
		t.Fatalf("open state: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	reg := harness.NewRegistry()
	reg.Register(runner)

	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "sessions.json"),
		Bots: []config.BotConfig{
			{
				ID:        "alpha",
				Name:      "Alpha",
				Harness:   "claude",
				Workspace: ws,
			},
		},
	}
	h := hub.New(cfg, st, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return h, srv, ws
}

func TestHandleBotCommandsCacheETagAndInvalidation(t *testing.T) {
	runner := &countingCommandRunner{noopHarness: noopHarness{kind: "claude"}}
	h, srv, _ := setupPerfHubAndServer(t, runner)
	mux := srv.srv.Handler

	req1 := httptest.NewRequest(http.MethodGet, "/api/bots/alpha/commands", nil)
	req1.Host = "127.0.0.1"
	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec1.Code, rec1.Body.String())
	}
	etag1 := rec1.Header().Get("ETag")
	if etag1 == "" {
		t.Fatalf("expected non-empty ETag header")
	}
	if got := runner.listCalls.Load(); got != 1 {
		t.Fatalf("expected 1 runner ListCommands call, got %d", got)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/bots/alpha/commands", nil)
	req2.Host = "127.0.0.1"
	req2.Header.Set("If-None-Match", etag1)
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", rec2.Code)
	}
	if got := runner.listCalls.Load(); got != 1 {
		t.Fatalf("expected cached hit without extra runner call, got %d", got)
	}

	req3 := httptest.NewRequest(http.MethodGet, "/api/bots/alpha/commands", nil)
	req3.Host = "127.0.0.1"
	rec3 := httptest.NewRecorder()
	mux.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec3.Code)
	}
	if got := runner.listCalls.Load(); got != 1 {
		t.Fatalf("expected cached hit without extra runner call, got %d", got)
	}
	var payload struct {
		Commands []harness.SlashCommand `json:"commands"`
	}
	if err := json.Unmarshal(rec3.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode commands: %v", err)
	}
	if len(payload.Commands) < 24 {
		t.Fatalf("expected >= 24 commands, got %d", len(payload.Commands))
	}

	newDesc := "Updated description"
	if _, err := h.UpdateBot("alpha", hub.BotUpdate{Description: &newDesc}); err != nil {
		t.Fatalf("UpdateBot: %v", err)
	}
	req4 := httptest.NewRequest(http.MethodGet, "/api/bots/alpha/commands", nil)
	req4.Host = "127.0.0.1"
	rec4 := httptest.NewRecorder()
	mux.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusOK {
		t.Fatalf("expected 200 after invalidation, got %d", rec4.Code)
	}
	if got := runner.listCalls.Load(); got != 2 {
		t.Fatalf("expected cache invalidation on UpdateBot to re-list once (2 total), got %d", got)
	}
}

func TestBotCommandsAndEngineStatusSpeedupOver100x(t *testing.T) {
	runner := &countingCommandRunner{
		noopHarness: noopHarness{kind: "claude"},
		delay:       1500 * time.Microsecond,
	}
	h, srv, _ := setupPerfHubAndServer(t, runner)
	mux := srv.srv.Handler
	ctx := context.Background()

	coldStart := time.Now()
	const coldIters = 10
	for i := 0; i < coldIters; i++ {
		h.InvalidateBotCommandsCache("alpha")
		if _, _, err := h.ListBotCommandsWithETag(ctx, "alpha"); err != nil {
			t.Fatalf("cold ListBotCommandsWithETag: %v", err)
		}
	}
	coldPerOp := time.Since(coldStart) / coldIters

	_, etag, err := h.ListBotCommandsWithETag(ctx, "alpha")
	if err != nil {
		t.Fatalf("seed ListBotCommandsWithETag: %v", err)
	}

	const warmIters = 2000
	warmStart := time.Now()
	for i := 0; i < warmIters; i++ {
		if _, _, err := h.ListBotCommandsWithETag(ctx, "alpha"); err != nil {
			t.Fatalf("warm ListBotCommandsWithETag: %v", err)
		}
	}
	warmPerOp := time.Since(warmStart) / warmIters

	reqStart := time.Now()
	for i := 0; i < 500; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/bots/alpha/commands", nil)
		req.Host = "127.0.0.1"
		req.Header.Set("If-None-Match", etag)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotModified {
			t.Fatalf("expected 304, got %d", rec.Code)
		}
	}
	http304PerOp := time.Since(reqStart) / 500

	speedup := float64(coldPerOp) / float64(max(warmPerOp, time.Nanosecond))
	httpSpeedup := float64(coldPerOp) / float64(max(http304PerOp, time.Nanosecond))
	t.Logf("ListBotCommands cold=%v warm=%v (%.1fx), HTTP 304=%v (%.1fx)", coldPerOp, warmPerOp, speedup, http304PerOp, httpSpeedup)
	if speedup < 100.0 {
		t.Fatalf("expected >= 100x command lookup speedup, got %.1fx (cold=%v warm=%v)", speedup, coldPerOp, warmPerOp)
	}

	eng := desktop.NewEngine()
	defer eng.Close()
	st1, err := eng.Status(ctx)
	if err != nil || st1 == nil {
		t.Fatalf("Engine.Status: st=%v err=%v", st1, err)
	}
	st1.Backend = "mutated-by-caller"
	st2, err := eng.Status(ctx)
	if err != nil || st2 == nil {
		t.Fatalf("Engine.Status cached: st=%v err=%v", st2, err)
	}
	if st2.Backend == "mutated-by-caller" {
		t.Fatalf("expected Engine.Status cache to return defensive clone")
	}
}
