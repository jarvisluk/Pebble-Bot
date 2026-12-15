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
	tbIf(r.delay > 0, func() { time.Sleep(r.delay) })
	entries, _ := os.ReadDir(filepath.Join(bot.Workspace, ".claude", "commands"))
	out := make([]harness.SlashCommand, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		raw, _ := os.ReadFile(filepath.Join(bot.Workspace, ".claude", "commands", ent.Name()))
		out = append(out, harness.SlashCommand{Name: ent.Name(), Description: string(raw), Source: "workspace"})
	}
	return out, nil
}
func setupPerfHubAndServer(t testing.TB, runner harness.Harness) (*hub.Hub, *HTTPServer, string) {
	t.Helper()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "alpha")
	cmdDir := filepath.Join(ws, ".claude", "commands")
	tbMustf(t, os.MkdirAll(cmdDir, 0o755), "mkdir commands: %v")
	for i := 0; i < 24; i++ {
		p := filepath.Join(cmdDir, fmt.Sprintf("cmd-%02d.md", i))
		tbMustf(t, os.WriteFile(p, []byte(fmt.Sprintf("Command %02d description payload", i)), 0o644), "write cmd: %v")
	}
	st := tbVal(state.NewStore(filepath.Join(tmp, "sessions.json")))(t, "open state: %v")
	t.Cleanup(func() { _ = st.Close() })
	reg := harness.NewRegistry()
	reg.Register(runner)
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "sessions.json"), Bots: []config.BotConfig{{ID: "alpha", Name: "Alpha", Harness: "claude", Workspace: ws}}}
	h := hub.New(cfg, st, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, config.HTTPConfig{Host: "127.0.0.1"})
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return h, srv, ws
}
func TestHandleBotCommandsCacheETagAndInvalidation(t *testing.T) {
	runner := &countingCommandRunner{noopHarness: noopHarness{kind: "claude"}}
	h, srv, _ := setupPerfHubAndServer(t, runner)
	mux, req1 := srv.srv.Handler, httptest.NewRequest(http.MethodGet, "/api/bots/alpha/commands", nil)
	req1.Host = "127.0.0.1"
	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, req1)
	tbLazyF(t, rec1.Code != http.StatusOK, "expected 200, got %d: %s", func() []any { return []any{rec1.Code, rec1.Body.String()} })
	etag1 := rec1.Header().Get("ETag")
	tbFailIf(t, etag1 == "", "expected non-empty ETag header")
	tbGotEq(t, runner.listCalls.Load(), 1, "expected 1 runner ListCommands call, got %d")
	req2 := httptest.NewRequest(http.MethodGet, "/api/bots/alpha/commands", nil)
	req2.Host = "127.0.0.1"
	req2.Header.Set("If-None-Match", etag1)
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	tbFailIf(t, rec2.Code != http.StatusNotModified, "expected 304 Not Modified, got %d", rec2.Code)
	tbGotEq(t, runner.listCalls.Load(), 1, "expected cached hit without extra runner call, got %d")
	req3 := httptest.NewRequest(http.MethodGet, "/api/bots/alpha/commands", nil)
	req3.Host = "127.0.0.1"
	rec3 := httptest.NewRecorder()
	mux.ServeHTTP(rec3, req3)
	tbFailIf(t, rec3.Code != http.StatusOK, "expected 200, got %d", rec3.Code)
	tbGotEq(t, runner.listCalls.Load(), 1, "expected cached hit without extra runner call, got %d")
	var payload struct {
		Commands []harness.SlashCommand `json:"commands"`
	}
	tbMustf(t, json.Unmarshal(rec3.Body.Bytes(), &payload), "decode commands: %v")
	tbLazyF(t, len(payload.Commands) < 24, "expected >= 24 commands, got %d", func() []any { return []any{len(payload.Commands)} })
	newDesc := "Updated description"
	tbMustf(t, tbDrop1(h.UpdateBot("alpha", hub.BotUpdate{Description: &newDesc})), "UpdateBot: %v")
	req4 := httptest.NewRequest(http.MethodGet, "/api/bots/alpha/commands", nil)
	req4.Host = "127.0.0.1"
	rec4 := httptest.NewRecorder()
	mux.ServeHTTP(rec4, req4)
	tbFailIf(t, rec4.Code != http.StatusOK, "expected 200 after invalidation, got %d", rec4.Code)
	tbGotEq(t, runner.listCalls.Load(), 2, "expected cache invalidation on UpdateBot to re-list once (2 total), got %d")
}
func TestBotCommandsAndEngineStatusSpeedupOver100x(t *testing.T) {
	runner := &countingCommandRunner{noopHarness: noopHarness{kind: "claude"}, delay: 1500 * time.Microsecond}
	h, srv, _ := setupPerfHubAndServer(t, runner)
	mux, ctx, coldStart := srv.srv.Handler, context.Background(), time.Now()
	const coldIters = 10
	for i := 0; i < coldIters; i++ {
		h.InvalidateBotCommandsCache("alpha")
		tbMustf(t, tbDrop2(h.ListBotCommandsWithETag(ctx, "alpha")), "cold ListBotCommandsWithETag: %v")
	}
	coldPerOp := time.Since(coldStart) / coldIters
	_, etag, err := h.ListBotCommandsWithETag(ctx, "alpha")
	tbFailIf(t, err != nil, "seed ListBotCommandsWithETag: %v", err)
	const warmIters = 2000
	warmStart := time.Now()
	for i := 0; i < warmIters; i++ {
		tbMustf(t, tbDrop2(h.ListBotCommandsWithETag(ctx, "alpha")), "warm ListBotCommandsWithETag: %v")
	}
	warmPerOp, reqStart := time.Since(warmStart)/warmIters, time.Now()
	for i := 0; i < 500; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/bots/alpha/commands", nil)
		req.Host = "127.0.0.1"
		req.Header.Set("If-None-Match", etag)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		tbFailIf(t, rec.Code != http.StatusNotModified, "expected 304, got %d", rec.Code)
	}
	http304PerOp, speedup := time.Since(reqStart)/500, float64(coldPerOp)/float64(max(warmPerOp, time.Nanosecond))
	httpSpeedup := float64(coldPerOp) / float64(max(http304PerOp, time.Nanosecond))
	t.Logf("ListBotCommands cold=%v warm=%v (%.1fx), HTTP 304=%v (%.1fx)", coldPerOp, warmPerOp, speedup, http304PerOp, httpSpeedup)
	tbFailIf(t, speedup < 100.0, "expected >= 100x command lookup speedup, got %.1fx (cold=%v warm=%v)", speedup, coldPerOp, warmPerOp)
	eng := desktop.NewEngine()
	defer eng.Close()
	st1, err := eng.Status(ctx)
	tbFailIf(t, err != nil || st1 == nil, "Engine.Status: st=%v err=%v", st1, err)
	st1.Backend = "mutated-by-caller"
	st2, err := eng.Status(ctx)
	tbFailIf(t, err != nil || st2 == nil, "Engine.Status cached: st=%v err=%v", st2, err)
	tbFailIf(t, st2.Backend == "mutated-by-caller", "expected Engine.Status cache to return defensive clone")
}
