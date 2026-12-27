package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/harness"
	"bot-hub/internal/hub"
	"bot-hub/internal/state"
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/http2"
)

type deadlineRecordingSSEWriter struct {
	mu        sync.Mutex
	hdr       http.Header
	deadlines []time.Time
	writes    int
	firstCh   chan struct{}
	once      sync.Once
}

func newDeadlineRecordingSSEWriter() *deadlineRecordingSSEWriter {
	return &deadlineRecordingSSEWriter{
		hdr:     make(http.Header),
		firstCh: make(chan struct{}),
	}
}

func (w *deadlineRecordingSSEWriter) Header() http.Header { return w.hdr }
func (w *deadlineRecordingSSEWriter) WriteHeader(int)     {}
func (w *deadlineRecordingSSEWriter) Flush()              {}
func (w *deadlineRecordingSSEWriter) SetWriteDeadline(t time.Time) error {
	w.mu.Lock()
	w.deadlines = append(w.deadlines, t)
	w.mu.Unlock()
	return nil
}
func (w *deadlineRecordingSSEWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.writes++
	w.mu.Unlock()
	w.once.Do(func() { close(w.firstCh) })
	return len(p), nil
}

func TestSSESetWriteDeadlineClearedAfterFlush(t *testing.T) {
	t.Parallel()
	srv, _ := newTestServer(t, `{"http":{"apiToken":"tok"},"bots":[{"id":"ops","name":"Ops"}]}`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(ctx)
	w := newDeadlineRecordingSSEWriter()
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.handleEvents(w, req)
	}()

	select {
	case <-w.firstCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial SSE ready frame")
	}

	// Poll briefly for flushSSE to invoke clearWriteDeadline.
	deadline := time.Now().Add(2 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	var snap []time.Time
	for time.Now().Before(deadline) {
		w.mu.Lock()
		snap = append([]time.Time(nil), w.deadlines...)
		w.mu.Unlock()
		if len(snap) >= 2 && snap[len(snap)-1].IsZero() {
			break
		}
		<-ticker.C
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handleEvents did not exit after cancel")
	}

	if len(snap) < 2 {
		t.Fatalf("expected at least 2 SetWriteDeadline calls (set + clear), got %d: %v", len(snap), snap)
	}
	if snap[0].IsZero() {
		t.Fatalf("expected first SetWriteDeadline to be non-zero timeout, got zero")
	}
	if !snap[len(snap)-1].IsZero() {
		t.Fatalf("expected last SetWriteDeadline after flush to be zero time.Time{}, got %v", snap[len(snap)-1])
	}
}

func TestSSEH2CIdleStreamSurvivesPastWriteTimeout(t *testing.T) {
	// Not parallel because we temporarily shorten sseWriteTimeout to verify
	// a real HTTP/2 (h2c) SSE stream survives idle silence longer than sseWriteTimeout.
	origTimeout := sseWriteTimeout
	sseWriteTimeout = 80 * time.Millisecond
	t.Cleanup(func() { sseWriteTimeout = origTimeout })

	srv, h := newTestServer(t, `{"http":{"apiToken":"tok"},"bots":[{"id":"ops","name":"Ops"}]}`)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	go func() { _ = srv.srv.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	tr := &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}
	t.Cleanup(tr.CloseIdleConnections)
	client := &http.Client{Transport: tr}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/api/events", nil)
	tbMust(t, err)
	req.Header.Set("Authorization", "Bearer tok")

	resp, err := client.Do(req)
	tbMust(t, err)
	defer resp.Body.Close()
	if resp.ProtoMajor != 2 {
		t.Fatalf("expected HTTP/2 (h2c) response, got %s", resp.Proto)
	}

	sc := bufio.NewScanner(resp.Body)
	gotReady := false
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "event: ready" {
			gotReady = true
			break
		}
	}
	if !gotReady {
		t.Fatalf("did not receive initial ready event, scan err=%v", sc.Err())
	}

	// Remain completely idle for > 3x sseWriteTimeout (260ms > 80ms).
	// Without SetWriteDeadline(time.Time{}) after flush, HTTP/2 kills this stream with RST_STREAM.
	select {
	case <-time.After(260 * time.Millisecond):
	case <-ctx.Done():
		t.Fatalf("context cancelled during idle silence wait: %v", ctx.Err())
	}

	h.BroadcastLocalSSE("bot_status", "ops", map[string]any{"id": "ops", "busy": true})

	gotEvent := false
	for sc.Scan() {
		if strings.Contains(sc.Text(), `"id":"ops"`) {
			gotEvent = true
			break
		}
	}
	if !gotEvent {
		t.Fatalf("h2c SSE stream died during idle silence (err=%v)", sc.Err())
	}
}

func TestBootstrapEventCursorEliminatesColdStartGap(t *testing.T) {
	t.Parallel()
	const tok = "bootstrap-cursor-tok"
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

	// Emit one baseline event before bootstrap so eventSeq > 0.
	h.BroadcastLocalSSE("bot_status", "alpha", map[string]any{"id": "alpha", "busy": false})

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
	if boot.EventSeq == 0 || boot.EventCursor == "" {
		t.Fatalf("expected non-empty eventSeq and eventCursor in bootstrap, got %+v", boot)
	}

	// Simulate an event occurring in the cold-start gap AFTER bootstrap but BEFORE SSE connects.
	h.BroadcastLocalSSE("message", "alpha", map[string]any{"id": "msg_gap_1", "botId": "alpha", "text": "no gap"})

	// Connect SSE using the cursor returned by bootstrap.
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
	replayed := false
	for sc.Scan() {
		if strings.Contains(sc.Text(), `"msg_gap_1"`) {
			replayed = true
			break
		}
	}
	if !replayed {
		t.Fatalf("expected gap event msg_gap_1 to be replayed via bootstrap cursor %q (err=%v)", boot.EventCursor, sc.Err())
	}
}
