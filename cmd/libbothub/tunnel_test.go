package main

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/tunnel"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/tailscale/tailcat"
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
)

func makeValidTailcatTestLink(t *testing.T, fragToken string) string {
	t.Helper()
	pk := tailcat.NewPrivateKey()
	pk.Public.RegionID = 1
	link := fmt.Sprintf("tailcat://connect/%s?port=%d", pk.Public.Addr(), tunnel.Port)
	tbIf(fragToken != "", func() { link += "#token=" + fragToken })
	return link
}
func TestTunnelProxyAuthHostAndOriginGuards(t *testing.T) {
	var mu sync.Mutex
	var upstreamHits int
	var lastAuthHeader, lastPath string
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
	handler, tr, _ := newTunnelProxyHandler(dial, initialTok)
	defer tr.CloseIdleConnections()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil))
	tbFailIf(t, rec.Code != http.StatusUnauthorized, "unauthenticated status = %d, want 401", rec.Code)
	reqHost := httptest.NewRequest(http.MethodGet, "http://evil.example:41234/api/bots", nil)
	reqHost.Header.Set("Authorization", "Bearer "+initialTok)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqHost)
	tbFailIf(t, rec.Code != http.StatusForbidden, "non-loopback host status = %d, want 403", rec.Code)
	for _, orig := range []string{"https://evil.example", "null", "http://127.0.0.1:41234"} {
		reqOrig := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:41234/api/bots/a/message", strings.NewReader(`{}`))
		reqOrig.Header.Set("Authorization", "Bearer "+initialTok)
		reqOrig.Header.Set("Origin", orig)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, reqOrig)
		tbFailIf(t, rec.Code != http.StatusForbidden, "Origin=%q status = %d, want 403", orig, rec.Code)
	}
	for _, hdr := range []string{"Bearer ", "Basic abc", "raw-token", "Bearer x", "Bearer wrong-token", "Bearer " + initialTok + "x"} {
		reqBad := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil)
		reqBad.Header.Set("Authorization", hdr)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, reqBad)
		tbFailIf(t, rec.Code != http.StatusUnauthorized, "Authorization=%q status = %d, want 401", hdr, rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots?ticket=tk1", nil))
	tbFailIf(t, rec.Code != http.StatusUnauthorized, "non-raw ticket status = %d, want 401", rec.Code)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:41234/api/bots/b1/files/raw?ticket=tk1", nil))
	tbFailIf(t, rec.Code != http.StatusUnauthorized, "POST raw ticket status = %d, want 401", rec.Code)
	mu.Lock()
	tbFailIf(t, upstreamHits != 0, "expected 0 upstream hits for rejected requests, got %d", upstreamHits)
	mu.Unlock()
	reqOK := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil)
	reqOK.Header.Set("Authorization", "Bearer "+initialTok)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqOK)
	tbFailIf(t, rec.Code != http.StatusOK, "valid Bearer request status = %d, want 200", rec.Code)
	mu.Lock()
	tbFailIf(t, lastAuthHeader != "Bearer "+initialTok || lastPath != "/api/bots", "upstream saw auth=%q path=%q", lastAuthHeader, lastPath)
	mu.Unlock()
	reqRotate := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:41234/api/tailcat", strings.NewReader(`{"resetToken":true}`))
	reqRotate.Header.Set("Authorization", "Bearer "+initialTok)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqRotate)
	tbLazyF(t, rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "rotated-caller-token"), "rotation response: code=%d body=%s", func() []any { return []any{rec.Code, rec.Body.String()} })
	reqOld := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil)
	reqOld.Header.Set("Authorization", "Bearer "+initialTok)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqOld)
	tbFailIf(t, rec.Code != http.StatusUnauthorized, "stale token after rotation status = %d, want 401", rec.Code)
	reqNew := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:41234/api/tailscale", strings.NewReader(`{"resetToken":true}`))
	reqNew.Header.Set("Authorization", "Bearer rotated-caller-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqNew)
	tbFailIf(t, rec.Code != http.StatusOK, "rotated token status = %d, want 200", rec.Code)
	reqTSNew := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil)
	reqTSNew.Header.Set("Authorization", "Bearer tailscale-rotated-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, reqTSNew)
	tbFailIf(t, rec.Code != http.StatusOK, "tailscale rotated token status = %d, want 200", rec.Code)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		reqRaw := httptest.NewRequest(method, "http://127.0.0.1:41234/api/bots/b1/files/raw?path=a.txt&ticket=tk-123", nil)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, reqRaw)
		tbFailIf(t, rec.Code != http.StatusOK, "%s raw file ticket status = %d, want 200", method, rec.Code)
		mu.Lock()
		tbFailIf(t, lastAuthHeader != "" || lastPath != "/api/bots/b1/files/raw", "%s raw file ticket saw auth=%q path=%q", method, lastAuthHeader, lastPath)
		mu.Unlock()
	}
	openHandler, openTr, _ := newTunnelProxyHandler(dial, "")
	defer openTr.CloseIdleConnections()
	rec = httptest.NewRecorder()
	openHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil))
	tbFailIf(t, rec.Code != http.StatusUnauthorized, "empty-expected unauthenticated status = %d, want 401", rec.Code)
	reqAny := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:41234/api/bots", nil)
	reqAny.Header.Set("Authorization", "Bearer caller-supplied")
	rec = httptest.NewRecorder()
	openHandler.ServeHTTP(rec, reqAny)
	tbFailIf(t, rec.Code != http.StatusOK, "empty-expected Bearer status = %d, want 200", rec.Code)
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
		tbFailIf(t, err != nil, "startTunnelServerLocked: %v", err)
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
	tbDurLe(t, time.Since(stopStart), 2500*time.Millisecond, "stopTunnelInternal took %v with active SSE stream")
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
	tbGotEq(t, closeCount.Load(), 5, "expected all 5 started instances to close cleanly, got %d")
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
	link, startDone := makeValidTailcatTestLink(t, "frag-secret"), make(chan string, 1)
	go func() { startDone <- startTunnelJSON(link, "") }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for startTunnelInternal to enter Connect")
	}
	stopAt := time.Now()
	stopTunnelInternal()
	tbDurLe(t, time.Since(stopAt), 500*time.Millisecond, "stopTunnelInternal blocked for %v while Connect was in flight")
	select {
	case raw := <-startDone:
		var resp tunnelResp
		tbFailIf(t, (json.Unmarshal([]byte(raw), &resp)) != nil || resp.Error == "", "expected cancelled error JSON, got %s", raw)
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
	var callNum, closedClients atomic.Int32
	tunnelConnectFn = func(ctx context.Context, link string) (func(context.Context) (net.Conn, error), func() error, error) {
		if n := callNum.Add(1); n == 1 {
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
	link1, link2, firstDone := makeValidTailcatTestLink(t, "tok-1"), makeValidTailcatTestLink(t, "tok-2"), make(chan error, 1)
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
	tbFailIf(t, resp.Error != "" || resp.URL == "" || resp.Token != "tok-2", "unexpected startTunnelJSON response: %+v", resp)
	select {
	case err := <-firstDone:
		tbFailIf(t, !errors.Is(err, context.Canceled), "expected first slow connect to fail with context.Canceled, got %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("first slow connect was not cancelled by second start")
	}
	reqBad, _ := http.NewRequest(http.MethodGet, resp.URL+"/api/bots", nil)
	reqBad.Header.Set("Authorization", "Bearer tok-1")
	httpResp, err := (&http.Client{Timeout: 2 * time.Second}).Do(reqBad)
	tbFailIf(t, err != nil, "request with stale token: %v", err)
	httpResp.Body.Close()
	tbFailIf(t, httpResp.StatusCode != http.StatusUnauthorized, "stale token status = %d, want 401", httpResp.StatusCode)
	reqGood, _ := http.NewRequest(http.MethodGet, resp.URL+"/api/bots", nil)
	reqGood.Header.Set("Authorization", "Bearer tok-2")
	httpResp, err = (&http.Client{Timeout: 2 * time.Second}).Do(reqGood)
	tbFailIf(t, err != nil, "request with active token: %v", err)
	httpResp.Body.Close()
	tbFailIf(t, httpResp.StatusCode != http.StatusOK, "active token status = %d, want 200", httpResp.StatusCode)
	stopTunnelInternal()
	tbLazyF(t, closedClients.Load() != 1, "expected active client closed once, got %d", func() []any { return []any{closedClients.Load()} })
}
func TestStartTunnelValidationAndTailscaleLifecycle(t *testing.T) {
	defer func() {
		stopTunnelInternal()
		_ = tailscaleLogoutJSON("")
	}()
	var resp tunnelResp
	tbFailIf(t, (json.Unmarshal([]byte(startTunnelJSON("not-a-link", "")), &resp)) != nil || resp.Error == "", "expected invalid link error, got %+v", resp)
	resp = tunnelResp{}
	tbFailIf(t, (json.Unmarshal([]byte(startTunnelJSON("tailscale://", "")), &resp)) != nil || resp.Error == "", "expected invalid tailscale link error, got %+v", resp)
	resp = tunnelResp{}
	tbFailIf(t, (json.Unmarshal([]byte(startTunnelJSON("tailscale://pebble-mac.ts.net:3789#token=abc", "")), &resp)) != nil || resp.Error == "", "expected unbound tailscale error, got %+v", resp)
	var tsSt tunnel.TailscaleState
	tbFailIf(t, (json.Unmarshal([]byte(tailscaleStartJSON("", "", "", "")), &tsSt)) != nil || tsSt.State != "error", "expected error state for empty stateDir, got %+v", tsSt)
	tsSt = tunnel.TailscaleState{}
	tbFailIf(t, (json.Unmarshal([]byte(tailscaleStatusJSON(false)), &tsSt)) != nil || tsSt.State != "disabled", "expected disabled status, got %+v", tsSt)
	stateDir := filepath.Join(t.TempDir(), "tsnet-keys")
	tbMust(t, os.MkdirAll(stateDir, 0o700))
	keyPath := filepath.Join(stateDir, "tailscaled.state")
	tbMust(t, os.WriteFile(keyPath, []byte("private-key-material"), 0o600))
	tsMu.Lock()
	tsNode, tsStateDir = nil, stateDir
	tsMu.Unlock()
	tsSt = tunnel.TailscaleState{}
	tbFailIf(t, (json.Unmarshal([]byte(tailscaleLogoutJSON("")), &tsSt)) != nil || tsSt.State != "disabled", "expected disabled state after logout, got %+v", tsSt)
	if _, err := os.Stat(stateDir); !os.IsNotExist(err) {
		t.Fatalf("expected remembered stateDir %s removed by logout, stat err=%v", stateDir, err)
	}
	tbFailNowIf(t, tbDrop1(dialTailscaleCheck(context.Background())) == nil, "expected dialTailscaleCheck error when unbound")
	tbFailNowIf(t, tbDrop1(dialTailscale(context.Background(), "100.64.0.1:3789")) == nil, "expected dialTailscale error when unbound")
	reuseDir := filepath.Join(t.TempDir(), "tsnet-reuse")
	existing := tunnel.NewTailscaleNode(tunnel.TailscaleOptions{StateDir: reuseDir, Hostname: "pebble-mobile-test"})
	tsMu.Lock()
	tsNode, tsStateDir = existing, reuseDir
	tsMu.Unlock()
	tsSt = tunnel.TailscaleState{}
	tbMustf(t, json.Unmarshal([]byte(tailscaleStartJSON(reuseDir, "pebble-mobile-test", "", "")), &tsSt), "unmarshal reuse state: %v")
	tbFailIf(t, tsSt.State != "starting", "expected reused node starting state, got %+v", tsSt)
	tbFailIf(t, tsSt.Hostname != "pebble-mobile-test", "expected preserved hostname pebble-mobile-test, got %+v", tsSt)
	// Reuse still works when caller passes an unnormalized equivalent of the same device hostname.
	tsSt = tunnel.TailscaleState{}
	tbMustf(t, json.Unmarshal([]byte(tailscaleStartJSON(reuseDir, "  Pebble__Mobile--Test!! ", "", "")), &tsSt), "unmarshal normalized reuse state: %v")
	tbFailIf(t, tsSt.State != "starting" || tsSt.Hostname != "pebble-mobile-test", "expected normalized reuse match, got %+v", tsSt)
	_ = os.MkdirAll(reuseDir, 0o700)
	_ = tailscaleLogoutJSON("")
	if _, err := os.Stat(reuseDir); !os.IsNotExist(err) {
		t.Fatalf("expected reuseDir removed by logout, stat err=%v", err)
	}
}
func TestStartTunnelInternalMeshLinkAndValidation(t *testing.T) {
	defer stopTunnelInternal()
	var badResp tunnelResp
	tbFailIf(t, (json.Unmarshal([]byte(startTunnelJSON("mesh://not-a-valid-peer@127.0.0.1:4433", "")), &badResp)) != nil || badResp.Error == "", "expected invalid mesh link error, got %+v", badResp)
	srvTr, err := tunnel.NewMeshTransport(tunnel.MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP})
	tbFailIf(t, err != nil, "NewMeshTransport: %v", err)
	defer func() { _ = srvTr.Close() }()
	ln, err := srvTr.Listen()
	tbFailIf(t, err != nil, "Listen: %v", err)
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
	tbFailIf(t, resp.Error != "" || resp.URL == "" || resp.Token != "mesh-secret", "unexpected mesh startTunnelJSON response: %+v", resp)
	reqBad, _ := http.NewRequest(http.MethodGet, resp.URL+"/api/health", nil)
	badHTTPResp := tbVal((&http.Client{Timeout: 3 * time.Second}).Do(reqBad))(t, "unauthenticated request failed: %v")
	badHTTPResp.Body.Close()
	tbFailIf(t, badHTTPResp.StatusCode != http.StatusUnauthorized, "expected 401 without token, got %d", badHTTPResp.StatusCode)
	reqOK, _ := http.NewRequest(http.MethodGet, resp.URL+"/api/health", nil)
	reqOK.Header.Set("Authorization", "Bearer mesh-secret")
	okHTTPResp := tbVal((&http.Client{Timeout: 3 * time.Second}).Do(reqOK))(t, "authenticated request failed: %v")
	defer okHTTPResp.Body.Close()
	if body, _ := io.ReadAll(okHTTPResp.Body); okHTTPResp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"via":"mesh"`) {
		t.Fatalf("unexpected response status=%d body=%q", okHTTPResp.StatusCode, string(body))
	}
}

func TestExtractMeshDirectTimeoutAndFastCancel(t *testing.T) {
	clean, d := extractMeshDirectTimeout("mesh://peer@192.168.1.2:4789?addr=%5B2409%3A%3A1%5D%3A4789&directTimeoutMs=1500")
	if d != 1500*time.Millisecond {
		t.Fatalf("expected 1500ms, got %v", d)
	}
	if strings.Contains(clean, "directTimeoutMs") || !strings.Contains(clean, "addr=") {
		t.Fatalf("unexpected cleaned link: %q", clean)
	}
	_, dLow := extractMeshDirectTimeout("mesh://peer@192.168.1.2:4789?directTimeoutMs=50")
	if dLow != 300*time.Millisecond {
		t.Fatalf("expected lower clamp 300ms, got %v", dLow)
	}
	_, dHigh := extractMeshDirectTimeout("mesh://peer@192.168.1.2:4789?directTimeoutMs=99999")
	if dHigh != 15*time.Second {
		t.Fatalf("expected upper clamp 15s, got %v", dHigh)
	}
	origLink := "mesh://peer@192.168.1.2:4789"
	cleanNoQ, dNone := extractMeshDirectTimeout(origLink)
	if cleanNoQ != origLink || dNone != 0 {
		t.Fatalf("expected untouched link without param, got %q %v", cleanNoQ, dNone)
	}

	origMeshFn := meshConnectFn
	t.Cleanup(func() {
		meshConnectFn = origMeshFn
		stopTunnelInternal()
	})
	var seenDeadline bool
	meshConnectFn = func(ctx context.Context, rawLink string) (func(context.Context) (net.Conn, error), func() error, error) {
		if strings.Contains(rawLink, "directTimeoutMs") {
			t.Errorf("directTimeoutMs was not stripped: %q", rawLink)
		}
		_, seenDeadline = ctx.Deadline()
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}
	id, err := mesh.GenerateIdentity()
	tbMust(t, err)
	link := mesh.FormatPeerLink(id.PeerID, "192.0.2.1:4789") + "?directTimeoutMs=300"
	start := time.Now()
	_, _, err = startTunnelInternal(link, "tok")
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
	if !seenDeadline {
		t.Fatalf("expected deadline on meshConnectFn context")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("fast timeout took too long: %v", elapsed)
	}
}

func TestHasPrivateLANAddr(t *testing.T) {
	if !hasPrivateLANAddr([]string{"192.168.31.86:4433", "[2409:8a55:2a2:b930::264]:4433"}) {
		t.Fatal("expected RFC1918 LAN + public IPv6 peer to be classified as LAN peer")
	}
	if !hasPrivateLANAddr([]string{"Junrongs-Mac-mini.local:4433"}) {
		t.Fatal("expected .local peer to be classified as LAN peer")
	}
	if hasPrivateLANAddr([]string{"[240e:3bd:21b:74b0:fdab:6d58:b2ce:5eb2]:43237"}) {
		t.Fatal("expected public IPv6-only peer to NOT be classified as LAN peer")
	}
	if hasPrivateLANAddr(nil) {
		t.Fatal("expected empty addr slice to return false")
	}
}

func TestTunnelProxyErrorHandlerReturnsStructuredJSON(t *testing.T) {
	cases := []struct {
		name       string
		dialErr    error
		wantStatus int
		wantCode   string
	}{
		{name: "bad_gateway", dialErr: errors.New("connection reset by peer"), wantStatus: http.StatusBadGateway, wantCode: "tunnel_bad_gateway"},
		{name: "timeout", dialErr: context.DeadlineExceeded, wantStatus: http.StatusGatewayTimeout, wantCode: "tunnel_timeout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, tr, _ := newTunnelProxyHandler(func(context.Context) (net.Conn, error) {
				return nil, tc.dialErr
			}, "tok-1")
			defer tr.Close()
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:12345/api/bots/alpha/attachments", strings.NewReader("payload"))
			req.Host = "127.0.0.1:12345"
			req.Header.Set("Authorization", "Bearer tok-1")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d body=%s, want %d", rec.Code, rec.Body.String(), tc.wantStatus)
			}
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("invalid json response: %v raw=%s", err, rec.Body.String())
			}
			if body["code"] != tc.wantCode || body["error"] == "" || body["retryable"] != true {
				t.Fatalf("unexpected error payload: %+v want code=%s retryable=true", body, tc.wantCode)
			}
			if got := rec.Header().Get("X-Pebble-Error-Code"); got != errCodeTunnelTransient {
				t.Fatalf("X-Pebble-Error-Code = %q, want %q", got, errCodeTunnelTransient)
			}
		})
	}
}
