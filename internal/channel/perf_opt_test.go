package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGzipMiddlewareCompressionAndSkipRules(t *testing.T) {
	t.Parallel()
	const tok = "gzip-test-tok"
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "a")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), HTTP: config.HTTPConfig{Host: "127.0.0.1", APIToken: tok}, Bots: []config.BotConfig{{ID: "a", Name: "Bot A", Workspace: ws, Harness: "mock", Model: "m1"}}}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	s := NewHTTPServer(h, cfg.HTTP)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	})
	for i := 0; i < 60; i++ {
		tbMust(t, tbDrop1(store.AppendMessage(state.ChatMessage{BotID: "a", Role: "assistant", Text: fmt.Sprintf("Message #%d: this is a representative assistant reply with markdown, code blocks, and JSON metadata for gzip ratio testing.", i)})))
	}
	reqRaw := httptest.NewRequest(http.MethodGet, "/api/bots/a/messages?limit=200", nil)
	reqRaw.Host = "127.0.0.1:3789"
	reqRaw.Header.Set("Authorization", "Bearer "+tok)
	recRaw := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(recRaw, reqRaw)
	tbFailIf(t, recRaw.Code != http.StatusOK, "raw status = %d", recRaw.Code)
	tbLazyF(t, recRaw.Header().Get("Content-Encoding") != "", "unexpected Content-Encoding without Accept-Encoding: %q", func() []any { return []any{recRaw.Header().Get("Content-Encoding")} })
	rawLen, reqGz := recRaw.Body.Len(), httptest.NewRequest(http.MethodGet, "/api/bots/a/messages?limit=200", nil)
	reqGz.Host = "127.0.0.1:3789"
	reqGz.Header.Set("Authorization", "Bearer "+tok)
	reqGz.Header.Set("Accept-Encoding", "gzip, deflate")
	recGz := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(recGz, reqGz)
	tbFailIf(t, recGz.Code != http.StatusOK, "gzip status = %d", recGz.Code)
	tbGotEq(t, recGz.Header().Get("Content-Encoding"), "gzip", "Content-Encoding = %q, want gzip")
	tbLazyF(t, !strings.Contains(recGz.Header().Get("Vary"), "Accept-Encoding"), "expected Vary: Accept-Encoding, got %q", func() []any { return []any{recGz.Header().Get("Vary")} })
	gzLen := recGz.Body.Len()
	tbFailIf(t, gzLen*3 >= rawLen, "expected >3x compression ratio, raw=%d gz=%d", rawLen, gzLen)
	gr, err := gzip.NewReader(recGz.Body)
	tbFailIf(t, err != nil, "gzip.NewReader: %v", err)
	defer gr.Close()
	unzipped, err := io.ReadAll(gr)
	tbFailIf(t, err != nil, "gunzip: %v", err)
	var parsed struct {
		Messages []state.ChatMessage `json:"messages"`
	}
	if err := json.Unmarshal(unzipped, &parsed); err != nil || len(parsed.Messages) != 60 {
		t.Fatalf("decoded gzip payload invalid: len=%d err=%v", len(parsed.Messages), err)
	}
	etag, req304 := recGz.Header().Get("ETag"), httptest.NewRequest(http.MethodGet, "/api/bots/a/messages?limit=200", nil)
	req304.Host = "127.0.0.1:3789"
	req304.Header.Set("Authorization", "Bearer "+tok)
	req304.Header.Set("Accept-Encoding", "gzip")
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(rec304, req304)
	tbFailIf(t, rec304.Code != http.StatusNotModified, "304 status = %d, want 304", rec304.Code)
	tbLazyF(t, rec304.Body.Len() != 0, "304 body len = %d, want 0", func() []any { return []any{rec304.Body.Len()} })
	tbLazyF(t, rec304.Header().Get("Content-Encoding") != "", "304 must not set Content-Encoding, got %q", func() []any { return []any{rec304.Header().Get("Content-Encoding")} })
	reqSmall := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	reqSmall.Host = "127.0.0.1:3789"
	reqSmall.Header.Set("Accept-Encoding", "gzip")
	recSmall := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(recSmall, reqSmall)
	tbFailIf(t, recSmall.Code != http.StatusOK, "healthz status = %d", recSmall.Code)
	tbLazyF(t, recSmall.Header().Get("Content-Encoding") != "", "small response < 1024B must not be gzipped, got %q", func() []any { return []any{recSmall.Header().Get("Content-Encoding")} })
	reqQ0 := httptest.NewRequest(http.MethodGet, "/api/bots/a/messages?limit=200", nil)
	reqQ0.Host = "127.0.0.1:3789"
	reqQ0.Header.Set("Authorization", "Bearer "+tok)
	reqQ0.Header.Set("Accept-Encoding", "gzip;q=0")
	recQ0 := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(recQ0, reqQ0)
	tbLazyF(t, recQ0.Header().Get("Content-Encoding") != "", "gzip;q=0 must not be compressed, got %q", func() []any { return []any{recQ0.Header().Get("Content-Encoding")} })
	sseCtx, sseCancel := context.WithCancel(context.Background())
	reqSSE := httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(sseCtx)
	reqSSE.Host = "127.0.0.1:3789"
	reqSSE.Header.Set("Authorization", "Bearer "+tok)
	reqSSE.Header.Set("Accept-Encoding", "gzip")
	recSSE, done := httptest.NewRecorder(), make(chan struct{})
	go func() {
		defer close(done)
		s.srv.Handler.ServeHTTP(recSSE, reqSSE)
	}()
	time.Sleep(50 * time.Millisecond)
	sseCancel()
	<-done
	tbLazyF(t, recSSE.Header().Get("Content-Encoding") != "", "SSE must not be compressed, got %q", func() []any { return []any{recSSE.Header().Get("Content-Encoding")} })
	tbLazyF(t, !strings.Contains(recSSE.Body.String(), "event: ready"), "expected SSE ready frame, got %q", func() []any { return []any{recSSE.Body.String()} })
}
func TestReplayCursorForSyncRewindsOnlyToMinReceivedHLC(t *testing.T) {
	t.Parallel()
	var peerA, peerB [32]byte
	peerA[0], peerB[0] = 1, 2
	cur := eventlog.HLC{PhysicalMs: 5000, Logical: 10, Peer: peerA}
	got := replayCursorForSync(cur, true, eventlog.ReconcileStats{Received: 0})
	tbFailIf(t, got != cur, "zero received should keep cursor, got %+v", got)
	gotFwd := replayCursorForSync(cur, true, eventlog.ReconcileStats{Received: 3, MinReceivedHLC: eventlog.HLC{PhysicalMs: 6000, Logical: 0, Peer: peerB}})
	tbFailIf(t, gotFwd != cur, "forward arrival should keep cursor %+v, got %+v", cur, gotFwd)
	gotLate, wantLate := replayCursorForSync(cur, true, eventlog.ReconcileStats{Received: 2, MinReceivedHLC: eventlog.HLC{PhysicalMs: 4200, Logical: 5, Peer: peerB}}), eventlog.HLC{PhysicalMs: 4200, Logical: 4}
	tbFailIf(t, gotLate != wantLate, "late arrival cursor = %+v, want %+v", gotLate, wantLate)
	gotLogicalZero, wantLogicalZero := predecessorHLC(eventlog.HLC{PhysicalMs: 4200, Logical: 0, Peer: peerB}), eventlog.HLC{PhysicalMs: 4199, Logical: math.MaxUint32}
	tbFailIf(t, gotLogicalZero != wantLogicalZero, "predecessor(logical=0) = %+v, want %+v", gotLogicalZero, wantLogicalZero)
}
func BenchmarkBotMessagesETag304(b *testing.B) {
	const tok = "bench-tok"
	tmp := b.TempDir()
	ws := filepath.Join(tmp, "workspaces", "a")
	_ = os.MkdirAll(ws, 0o755)
	store := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(b)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), HTTP: config.HTTPConfig{Host: "127.0.0.1", APIToken: tok}, Bots: []config.BotConfig{{ID: "a", Name: "Bot A", Workspace: ws, Harness: "mock", Model: "m1"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	s := NewHTTPServer(h, cfg.HTTP)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	}()
	for i := 0; i < 200; i++ {
		_, _ = store.AppendMessage(state.ChatMessage{BotID: "a", Role: "assistant", Text: fmt.Sprintf("Benchmark message %d with typical chat payload length.", i)})
	}
	initReq := httptest.NewRequest(http.MethodGet, "/api/bots/a/messages?limit=200", nil)
	initReq.Host = "127.0.0.1:3789"
	initReq.Header.Set("Authorization", "Bearer "+tok)
	initRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(initRec, initReq)
	etag := initRec.Header().Get("ETag")
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/bots/a/messages?limit=200", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("If-None-Match", etag)
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		tbFailIf(b, rec.Code != http.StatusNotModified, "status = %d, want 304", rec.Code)
	}
}
func BenchmarkBotMessagesGzip200(b *testing.B) {
	const tok = "bench-tok"
	tmp := b.TempDir()
	ws := filepath.Join(tmp, "workspaces", "a")
	_ = os.MkdirAll(ws, 0o755)
	store := tbVal(state.NewStore(filepath.Join(tmp, "state", "hub.db")))(b)
	defer store.Close()
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{ProjectRoot: tmp, SharedDir: filepath.Join(tmp, "workspaces", "_shared"), StateFile: filepath.Join(tmp, "state", "hub.db"), HTTP: config.HTTPConfig{Host: "127.0.0.1", APIToken: tok}, Bots: []config.BotConfig{{ID: "a", Name: "Bot A", Workspace: ws, Harness: "mock", Model: "m1"}}}
	h := hub.New(cfg, store, nil, reg)
	defer h.Close()
	s := NewHTTPServer(h, cfg.HTTP)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	}()
	for i := 0; i < 200; i++ {
		_, _ = store.AppendMessage(state.ChatMessage{BotID: "a", Role: "assistant", Text: fmt.Sprintf("Benchmark message %d with realistic assistant response body and structured markdown text.", i)})
	}
	rawReq := httptest.NewRequest(http.MethodGet, "/api/bots/a/messages?limit=200", nil)
	rawReq.Host = "127.0.0.1:3789"
	rawReq.Header.Set("Authorization", "Bearer "+tok)
	rawRec := httptest.NewRecorder()
	s.srv.Handler.ServeHTTP(rawRec, rawReq)
	rawBytes := rawRec.Body.Len()
	var gzBytes int
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/bots/a/messages?limit=200", nil)
		req.Host = "127.0.0.1:3789"
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		s.srv.Handler.ServeHTTP(rec, req)
		tbLazyF(b, rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip", "unexpected response code=%d enc=%q", func() []any { return []any{rec.Code, rec.Header().Get("Content-Encoding")} })
		gzBytes = rec.Body.Len()
	}
	b.ReportMetric(float64(rawBytes), "raw_bytes")
	b.ReportMetric(float64(gzBytes), "gz_bytes")
	b.ReportMetric(float64(rawBytes)/float64(gzBytes), "ratio_x")
}
func TestGzipWeakensStrongETagAndMatchesIfNoneMatch(t *testing.T) {
	payload := strings.Repeat(`{"msg":"hello world from pebble gzip pool test"},`, 40)
	h := withGzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const etag = `"m-bot-epoch-1-200"`
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if etagMatches(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, payload)
	}))
	req1 := httptest.NewRequest(http.MethodGet, "/api/bots/a/messages", nil)
	req1.Header.Set("Accept-Encoding", "gzip")
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	tbFailIf(t, rec1.Code != http.StatusOK, "first status = %d, want 200", rec1.Code)
	tbLazyF(t, rec1.Header().Get("Content-Encoding") != "gzip", "Content-Encoding = %q, want gzip", func() []any { return []any{rec1.Header().Get("Content-Encoding")} })
	gotETag := rec1.Header().Get("ETag")
	tbFailIf(t, gotETag != `W/"m-bot-epoch-1-200"`, "ETag = %q, want weak ETag W/\"m-bot-epoch-1-200\"", gotETag)
	req2 := httptest.NewRequest(http.MethodGet, "/api/bots/a/messages", nil)
	req2.Header.Set("Accept-Encoding", "gzip")
	req2.Header.Set("If-None-Match", gotETag)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	tbFailIf(t, rec2.Code != http.StatusNotModified, "second status = %d, want 304", rec2.Code)
}
