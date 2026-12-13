package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bot-hub/internal/mesh"
	"bot-hub/internal/tunnel"
	"github.com/tailscale/tailcat"
)

func makeValidTailcatTestLink(t *testing.T, fragToken string) string {
	t.Helper()
	pk := tailcat.NewPrivateKey()
	pk.Public.RegionID = 1
	link := fmt.Sprintf("tailcat://connect/%s?port=%d", pk.Public.Addr(), tunnel.Port)
	if fragToken != "" {
		link += "#token=" + fragToken
	}
	return link
}

func TestTunnelProxyAuthHostAndOriginGuards(t *testing.T) {
	var (
		mu             sync.Mutex
		upstreamHits   int
		lastAuthHeader string
		lastPath       string
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		upstreamHits++
		lastAuthHeader = r.Header.Get("Authorization")
		lastPath = r.URL.Path
		mu.Unlock()
		if r.Method == http.MethodPost && r.URL.Path == "/api/tailcat" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"state":"running","apiToken":"rotated-caller-token"}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/tailscale" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"state":"running","apiToken":"tailscale-rotated-token"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	dial := func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", upstream.Listener.Addr().String())
	}

	const initialTok = "secret-tunnel-token"
	handler, tr := newTunnelProxyHandler(dial, initialTok)
	defer tr.CloseIdleConnections()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
	}

	reqHost := httptest.NewRequest(http.MethodGet, "http://evil.example:41234/api/bots", nil)
	reqHost.Header.Set("Authorization", "Bearer "+initialTok)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqHost)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback host status = %d, want 403", rec.Code)
	}

	for _, orig := range []string{"https://evil.example", "null", "http://127.0.0.1:41234"} {
		reqOrig := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:41234/api/bots/a/message", strings.NewReader(`{}`))
		reqOrig.Header.Set("Authorization", "Bearer "+initialTok)
		reqOrig.Header.Set("Origin", orig)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, reqOrig)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("Origin=%q status = %d, want 403", orig, rec.Code)
		}
	}

	for _, hdr := range []string{"Bearer ", "Basic abc", "raw-token", "Bearer x", "Bearer wrong-token", "Bearer " + initialTok + "x"} {
		reqBad := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil)
		reqBad.Header.Set("Authorization", hdr)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, reqBad)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("Authorization=%q status = %d, want 401", hdr, rec.Code)
		}
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots?ticket=tk1", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("non-raw ticket status = %d, want 401", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:41234/api/bots/b1/files/raw?ticket=tk1", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("POST raw ticket status = %d, want 401", rec.Code)
	}

	mu.Lock()
	if upstreamHits != 0 {
		t.Fatalf("expected 0 upstream hits for rejected requests, got %d", upstreamHits)
	}
	mu.Unlock()

	reqOK := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil)
	reqOK.Header.Set("Authorization", "Bearer "+initialTok)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqOK)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid Bearer request status = %d, want 200", rec.Code)
	}
	mu.Lock()
	if lastAuthHeader != "Bearer "+initialTok || lastPath != "/api/bots" {
		t.Fatalf("upstream saw auth=%q path=%q", lastAuthHeader, lastPath)
	}
	mu.Unlock()

	reqRotate := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:41234/api/tailcat", strings.NewReader(`{"resetToken":true}`))
	reqRotate.Header.Set("Authorization", "Bearer "+initialTok)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqRotate)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "rotated-caller-token") {
		t.Fatalf("rotation response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	reqOld := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil)
	reqOld.Header.Set("Authorization", "Bearer "+initialTok)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqOld)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("stale token after rotation status = %d, want 401", rec.Code)
	}

	reqNew := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:41234/api/tailscale", strings.NewReader(`{"resetToken":true}`))
	reqNew.Header.Set("Authorization", "Bearer rotated-caller-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqNew)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotated token status = %d, want 200", rec.Code)
	}
	reqTSNew := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil)
	reqTSNew.Header.Set("Authorization", "Bearer tailscale-rotated-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqTSNew)
	if rec.Code != http.StatusOK {
		t.Fatalf("tailscale rotated token status = %d, want 200", rec.Code)
	}

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		reqRaw := httptest.NewRequest(method, "http://127.0.0.1:41234/api/bots/b1/files/raw?path=a.txt&ticket=tk-123", nil)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, reqRaw)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s raw file ticket status = %d, want 200", method, rec.Code)
		}
		mu.Lock()
		if lastAuthHeader != "" || lastPath != "/api/bots/b1/files/raw" {
			t.Fatalf("%s raw file ticket saw auth=%q path=%q", method, lastAuthHeader, lastPath)
		}
		mu.Unlock()
	}

	openHandler, openTr := newTunnelProxyHandler(dial, "")
	defer openTr.CloseIdleConnections()
	rec = httptest.NewRecorder()
	openHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("empty-expected unauthenticated status = %d, want 401", rec.Code)
	}
	reqAny := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil)
	reqAny.Header.Set("Authorization", "Bearer caller-supplied")
	rec = httptest.NewRecorder()
	openHandler.ServeHTTP(rec, reqAny)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty-expected Bearer status = %d, want 200", rec.Code)
	}
}

func TestStopTunnelClosesActiveSSEAndSerializesStarts(t *testing.T) {
	sseStarted := make(chan struct{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/events" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if f, ok := w.(http.Flusher); ok {
				_, _ = io.WriteString(w, ": ready\n\n")
				f.Flush()
			}
			select {
			case sseStarted <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	dial := func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", upstream.Listener.Addr().String())
	}

	var closeCount atomic.Int32
	startOne := func() string {
		tunnelOpMu.Lock()
		defer tunnelOpMu.Unlock()
		stopTunnelInternalLocked()
		ctx, cancel := context.WithCancel(context.Background())
		u, _, err := startTunnelServerLocked(ctx, cancel, dial, func() error {
			closeCount.Add(1)
			return nil
		}, "master-secret", false)
		if err != nil {
			t.Fatalf("startTunnelServerLocked: %v", err)
		}
		return u
	}

	localURL := startOne()
	defer stopTunnelInternal()

	sseDone := make(chan error, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodGet, localURL+"/api/events", nil)
		req.Header.Set("Authorization", "Bearer master-secret")
		resp, err := (&http.Client{}).Do(req)
		if err != nil {
			sseDone <- err
			return
		}
		defer resp.Body.Close()
		_, err = io.Copy(io.Discard, resp.Body)
		sseDone <- err
	}()

	select {
	case <-sseStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE stream to establish")
	}

	stopStart := time.Now()
	stopTunnelInternal()
	if elapsed := time.Since(stopStart); elapsed > 2500*time.Millisecond {
		t.Fatalf("stopTunnelInternal took %v with active SSE stream", elapsed)
	}
	select {
	case <-sseDone:
	case <-time.After(2 * time.Second):
		t.Fatal("SSE client did not unblock after stopTunnelInternal")
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = startOne()
		}()
	}
	wg.Wait()
	stopTunnelInternal()
	if got := closeCount.Load(); got != 5 {
		t.Fatalf("expected all 5 started instances to close cleanly, got %d", got)
	}
}

func TestStopTunnelCancelsInFlightConnectWithoutBlocking(t *testing.T) {
	origConnect := tunnelConnectFn
	defer func() {
		tunnelConnectFn = origConnect
		stopTunnelInternal()
	}()

	entered := make(chan struct{}, 1)
	tunnelConnectFn = func(ctx context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}

	link := makeValidTailcatTestLink(t, "frag-secret")
	startDone := make(chan string, 1)
	go func() {
		startDone <- startTunnelJSON(link, "")
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for startTunnelInternal to enter Connect")
	}

	stopAt := time.Now()
	stopTunnelInternal()
	if elapsed := time.Since(stopAt); elapsed > 500*time.Millisecond {
		t.Fatalf("stopTunnelInternal blocked for %v while Connect was in flight", elapsed)
	}

	select {
	case raw := <-startDone:
		var resp tunnelResp
		if err := json.Unmarshal([]byte(raw), &resp); err != nil || resp.Error == "" {
			t.Fatalf("expected cancelled error JSON, got %s", raw)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("startTunnelJSON did not unblock after stopTunnelInternal")
	}
}

func TestStartTunnelPreemptsSlowConnectAndReturnsToken(t *testing.T) {
	origConnect := tunnelConnectFn
	defer func() {
		tunnelConnectFn = origConnect
		stopTunnelInternal()
	}()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	slowEntered := make(chan struct{}, 1)
	var callNum atomic.Int32
	var closedClients atomic.Int32

	tunnelConnectFn = func(ctx context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
		n := callNum.Add(1)
		if n == 1 {
			select {
			case slowEntered <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return nil, nil, ctx.Err()
		}
		return func(dctx context.Context) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(dctx, "tcp", upstream.Listener.Addr().String())
			}, func() error {
				closedClients.Add(1)
				return nil
			}, nil
	}

	link1 := makeValidTailcatTestLink(t, "tok-1")
	link2 := makeValidTailcatTestLink(t, "tok-2")

	firstDone := make(chan error, 1)
	go func() {
		_, _, err := startTunnelInternal(link1, "")
		firstDone <- err
	}()
	<-slowEntered

	raw := startTunnelJSON(link2, "")
	var resp tunnelResp
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal startTunnelJSON: %v (%s)", err, raw)
	}
	if resp.Error != "" || resp.URL == "" || resp.Token != "tok-2" {
		t.Fatalf("unexpected startTunnelJSON response: %+v", resp)
	}

	select {
	case err := <-firstDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected first slow connect to fail with context.Canceled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first slow connect was not cancelled by second start")
	}

	reqBad, _ := http.NewRequest(http.MethodGet, resp.URL+"/api/bots", nil)
	reqBad.Header.Set("Authorization", "Bearer tok-1")
	httpResp, err := (&http.Client{Timeout: 2 * time.Second}).Do(reqBad)
	if err != nil {
		t.Fatalf("request with stale token: %v", err)
	}
	httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("stale token status = %d, want 401", httpResp.StatusCode)
	}

	reqGood, _ := http.NewRequest(http.MethodGet, resp.URL+"/api/bots", nil)
	reqGood.Header.Set("Authorization", "Bearer tok-2")
	httpResp, err = (&http.Client{Timeout: 2 * time.Second}).Do(reqGood)
	if err != nil {
		t.Fatalf("request with active token: %v", err)
	}
	httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusOK {
		t.Fatalf("active token status = %d, want 200", httpResp.StatusCode)
	}

	stopTunnelInternal()
	if closedClients.Load() != 1 {
		t.Fatalf("expected active client closed once, got %d", closedClients.Load())
	}
}

func TestStartTunnelValidationAndTailscaleLifecycle(t *testing.T) {
	defer func() {
		stopTunnelInternal()
		_ = tailscaleLogoutJSON("")
	}()

	var resp tunnelResp
	if err := json.Unmarshal([]byte(startTunnelJSON("not-a-link", "")), &resp); err != nil || resp.Error == "" {
		t.Fatalf("expected invalid link error, got %+v", resp)
	}

	resp = tunnelResp{}
	if err := json.Unmarshal([]byte(startTunnelJSON("tailscale://", "")), &resp); err != nil || resp.Error == "" {
		t.Fatalf("expected invalid tailscale link error, got %+v", resp)
	}

	resp = tunnelResp{}
	if err := json.Unmarshal([]byte(startTunnelJSON("tailscale://pebble-mac.ts.net:3789#token=abc", "")), &resp); err != nil || resp.Error == "" {
		t.Fatalf("expected unbound tailscale error, got %+v", resp)
	}

	var tsSt tunnel.TailscaleState
	if err := json.Unmarshal([]byte(tailscaleStartJSON("", "", "", "")), &tsSt); err != nil || tsSt.State != "error" {
		t.Fatalf("expected error state for empty stateDir, got %+v", tsSt)
	}

	tsSt = tunnel.TailscaleState{}
	if err := json.Unmarshal([]byte(tailscaleStatusJSON(false)), &tsSt); err != nil || tsSt.State != "disabled" {
		t.Fatalf("expected disabled status, got %+v", tsSt)
	}

	stateDir := filepath.Join(t.TempDir(), "tsnet-keys")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(stateDir, "tailscaled.state")
	if err := os.WriteFile(keyPath, []byte("private-key-material"), 0o600); err != nil {
		t.Fatal(err)
	}

	tsMu.Lock()
	tsNode = nil
	tsStateDir = stateDir
	tsMu.Unlock()

	tsSt = tunnel.TailscaleState{}
	if err := json.Unmarshal([]byte(tailscaleLogoutJSON("")), &tsSt); err != nil || tsSt.State != "disabled" {
		t.Fatalf("expected disabled state after logout, got %+v", tsSt)
	}
	if _, err := os.Stat(stateDir); !os.IsNotExist(err) {
		t.Fatalf("expected remembered stateDir %s removed by logout, stat err=%v", stateDir, err)
	}

	if _, err := dialTailscaleCheck(context.Background()); err == nil {
		t.Fatal("expected dialTailscaleCheck error when unbound")
	}
	if _, err := dialTailscale(context.Background(), "100.64.0.1:3789"); err == nil {
		t.Fatal("expected dialTailscale error when unbound")
	}

	reuseDir := filepath.Join(t.TempDir(), "tsnet-reuse")
	existing := tunnel.NewTailscaleNode(tunnel.TailscaleOptions{
		StateDir: reuseDir,
		Hostname: "pebble-mobile-test",
	})
	tsMu.Lock()
	tsNode = existing
	tsStateDir = reuseDir
	tsMu.Unlock()

	tsSt = tunnel.TailscaleState{}
	if err := json.Unmarshal([]byte(tailscaleStartJSON(reuseDir, "pebble-mobile-test", "", "")), &tsSt); err != nil {
		t.Fatalf("unmarshal reuse state: %v", err)
	}
	if tsSt.State != "starting" {
		t.Fatalf("expected reused node starting state, got %+v", tsSt)
	}

	_ = os.MkdirAll(reuseDir, 0o700)
	_ = tailscaleLogoutJSON("")
	if _, err := os.Stat(reuseDir); !os.IsNotExist(err) {
		t.Fatalf("expected reuseDir removed by logout, stat err=%v", err)
	}
}

func TestStartTunnelInternalMeshLinkAndValidation(t *testing.T) {
	defer stopTunnelInternal()

	var badResp tunnelResp
	if err := json.Unmarshal([]byte(startTunnelJSON("mesh://not-a-valid-peer@127.0.0.1:4433", "")), &badResp); err != nil || badResp.Error == "" {
		t.Fatalf("expected invalid mesh link error, got %+v", badResp)
	}

	srvTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{
		ListenAddr: "127.0.0.1:0",
		StreamKind: mesh.StreamHTTP,
	})
	if err != nil {
		t.Fatalf("NewMeshTransport: %v", err)
	}
	defer func() { _ = srvTr.Close() }()

	ln, err := srvTr.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer mesh-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"ok":true,"via":"mesh"}`)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	raw := startTunnelJSON(srvTr.Link()+"/#token=mesh-secret", "")
	var resp tunnelResp
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal startTunnelJSON: %v (%s)", err, raw)
	}
	if resp.Error != "" || resp.URL == "" || resp.Token != "mesh-secret" {
		t.Fatalf("unexpected mesh startTunnelJSON response: %+v", resp)
	}

	reqBad, _ := http.NewRequest(http.MethodGet, resp.URL+"/api/health", nil)
	badHTTPResp, err := (&http.Client{Timeout: 3 * time.Second}).Do(reqBad)
	if err != nil {
		t.Fatalf("unauthenticated request failed: %v", err)
	}
	badHTTPResp.Body.Close()
	if badHTTPResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", badHTTPResp.StatusCode)
	}

	reqOK, _ := http.NewRequest(http.MethodGet, resp.URL+"/api/health", nil)
	reqOK.Header.Set("Authorization", "Bearer mesh-secret")
	okHTTPResp, err := (&http.Client{Timeout: 3 * time.Second}).Do(reqOK)
	if err != nil {
		t.Fatalf("authenticated request failed: %v", err)
	}
	defer okHTTPResp.Body.Close()
	body, _ := io.ReadAll(okHTTPResp.Body)
	if okHTTPResp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"via":"mesh"`) {
		t.Fatalf("unexpected response status=%d body=%q", okHTTPResp.StatusCode, string(body))
	}
}
