package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func setupBootstrapCursorTestServer(t *testing.T, tok string) (*hub.Hub, *HTTPServer) {
	t.Helper()
	tmp := t.TempDir()
	ws := filepath.Join(tmp, "workspaces", "alpha")
	tbMust(t, os.MkdirAll(ws, 0o755))
	store, err := state.NewStore(filepath.Join(tmp, "state", "hub.db"))
	tbMust(t, err)
	t.Cleanup(func() { _ = store.Close() })
	reg := harness.NewRegistry()
	reg.Register(&r4MockHarness{kind: "mock"})
	cfg := &config.HubConfig{
		ProjectRoot: tmp,
		SharedDir:   filepath.Join(tmp, "workspaces", "_shared"),
		StateFile:   filepath.Join(tmp, "state", "hub.db"),
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", APIToken: tok},
		Bots:        []config.BotConfig{{ID: "alpha", Name: "Alpha", Workspace: ws, Harness: "mock", Model: "m1"}},
	}
	h := hub.New(cfg, store, nil, reg)
	t.Cleanup(func() { h.Close() })
	srv := NewHTTPServer(h, cfg.HTTP)
	setFastBootstrapTestOverrides(srv)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	return h, srv
}

func TestBootstrapCursorAlignsWithStatusSnapshotNoDuplicateReplay(t *testing.T) {
	t.Parallel()
	const tok = "bootstrap-align-tok"
	h, srv := setupBootstrapCursorTestServer(t, tok)

	// Emit one baseline event so eventSeq == 1.
	h.BroadcastLocalSSE("bot_status", "alpha", map[string]any{"id": "alpha", "busy": false})
	_, baseSeq, _ := h.CurrentSSECursor()

	// Simulate an in-flight turn_chunk landing right between the initial cursor
	// capture and Status("") on attempt 0. Stabilization must retry so the
	// returned eventSeq includes this chunk and SSE does NOT replay it.
	var hookCalls atomic.Int32
	srv.bootstrapCache.mu.Lock()
	srv.bootstrapCache.beforeStatusHook = func(attempt int) {
		hookCalls.Add(1)
		if attempt == 0 {
			off0 := 0
			intEnd := len("already_in_snapshot")
			raw, _ := json.Marshal(hub.LiveTurnChunkDelta{
				BotID:         "alpha",
				TurnID:        "ses-boot:1:100",
				SessionID:     "ses-boot",
				Turn:          1,
				Chunk:         "already_in_snapshot",
				TextOffset:    &off0,
				StartedAt:     time.Now().UnixMilli(),
				SegmentSeq:    1,
				InterimKind:   "prose",
				InterimText:   "already_in_snapshot",
				InterimOffset: &intEnd,
			})
			h.ApplyRemoteLiveEvent("peer-a", "turn_chunk", "alpha", raw)
		}
	}
	srv.bootstrapCache.mu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/api/bootstrap?activeBot=alpha", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bootstrap status=%d body=%s", rec.Code, rec.Body.String())
	}

	var boot struct {
		Bots        []hub.BotStatus `json:"bots"`
		EventSeq    uint64          `json:"eventSeq"`
		EventCursor string          `json:"eventCursor"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &boot))

	if hookCalls.Load() < 2 {
		t.Fatalf("expected stabilization retry (at least 2 attempts), got %d", hookCalls.Load())
	}
	if len(boot.Bots) != 1 || boot.Bots[0].LiveTurn == nil || boot.Bots[0].LiveTurn.Text != "already_in_snapshot" {
		t.Fatalf("expected bootstrap snapshot to include live chunk, got %+v", boot.Bots)
	}
	_, seqNow, _ := h.CurrentSSECursor()
	if boot.EventSeq <= baseSeq || boot.EventSeq != seqNow {
		t.Fatalf("expected bootstrap EventSeq=%d aligned with current cursor (base=%d), got %d", seqNow, baseSeq, boot.EventSeq)
	}

	// Emit a post-bootstrap event; SSE resuming from boot.EventCursor must NOT
	// replay "already_in_snapshot" and MUST replay "post_bootstrap_event".
	h.BroadcastLocalSSE("message", "alpha", map[string]any{"id": "msg_after_boot", "botId": "alpha", "text": "post_bootstrap_event"})

	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sseReq, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events?since="+url.QueryEscape(boot.EventCursor), nil)
	tbMust(t, err)
	sseReq.Host = "127.0.0.1:3789"
	sseReq.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(sseReq)
	tbMust(t, err)
	defer resp.Body.Close()

	sc := bufio.NewScanner(resp.Body)
	sawPost := false
	for sc.Scan() {
		line := sc.Text()
		if strings.Contains(line, "already_in_snapshot") {
			t.Fatalf("bootstrap cursor %q replayed already-snapshotted chunk: %s", boot.EventCursor, line)
		}
		if strings.Contains(line, "post_bootstrap_event") {
			sawPost = true
			break
		}
	}
	if !sawPost {
		t.Fatalf("expected post_bootstrap_event via SSE cursor %q (err=%v)", boot.EventCursor, sc.Err())
	}
}

func TestBootstrapCursorFallbackNeverDropsUnderContinuousStreaming(t *testing.T) {
	t.Parallel()
	const tok = "bootstrap-fallback-tok"
	h, srv := setupBootstrapCursorTestServer(t, tok)

	h.BroadcastLocalSSE("bot_status", "alpha", map[string]any{"id": "alpha", "busy": false})

	var finalAttemptBeforeSeq atomic.Uint64
	srv.bootstrapCache.mu.Lock()
	srv.bootstrapCache.beforeStatusHook = func(attempt int) {
		_, seq, _ := h.CurrentSSECursor()
		if attempt == maxBootstrapStatusCursorAttempts-1 {
			finalAttemptBeforeSeq.Store(seq)
		}
		h.BroadcastLocalSSE("message", "alpha", map[string]any{"id": "msg_stream_" + string(rune('a'+attempt)), "botId": "alpha", "text": "burst"})
	}
	srv.bootstrapCache.mu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/api/bootstrap?activeBot=alpha", nil)
	req.Host = "127.0.0.1:3789"
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	srv.srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bootstrap status=%d body=%s", rec.Code, rec.Body.String())
	}
	var boot struct {
		EventSeq    uint64 `json:"eventSeq"`
		EventCursor string `json:"eventCursor"`
	}
	tbMust(t, json.Unmarshal(rec.Body.Bytes(), &boot))

	if want := finalAttemptBeforeSeq.Load(); boot.EventSeq != want {
		t.Fatalf("expected fallback EventSeq=%d (seqBefore of final attempt so final event is never dropped), got %d", want, boot.EventSeq)
	}

	// Verify the event emitted during the final attempt IS replayed on SSE resume.
	ts := httptest.NewServer(srv.srv.Handler)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sseReq, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events?since="+url.QueryEscape(boot.EventCursor), nil)
	tbMust(t, err)
	sseReq.Host = "127.0.0.1:3789"
	sseReq.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(sseReq)
	tbMust(t, err)
	defer resp.Body.Close()

	sc := bufio.NewScanner(resp.Body)
	sawFinal := false
	for sc.Scan() {
		if strings.Contains(sc.Text(), `"msg_stream_c"`) {
			sawFinal = true
			break
		}
	}
	if !sawFinal {
		t.Fatalf("expected final burst event msg_stream_c to be replayed (err=%v)", sc.Err())
	}
}
