package tunnel

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newH2CTestServer(t *testing.T, handler http.Handler) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var protoH2Hits atomic.Int32
	protos := new(http.Protocols)
	protos.SetHTTP1(true)
	protos.SetUnencryptedHTTP2(true)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 2 {
			protoH2Hits.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	srv.Config.Protocols = protos
	srv.Start()
	t.Cleanup(srv.Close)
	return srv, &protoH2Hits
}

func TestAdaptiveTransportH2CMultiplexingAndFallback(t *testing.T) {
	srv, h2Hits := newH2CTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(HeaderPebbleH2C, "1")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok:" + r.Proto))
	}))
	var dials atomic.Int32
	baseDial := func(ctx context.Context) (net.Conn, error) {
		dials.Add(1)
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	tr := NewAdaptiveTransport(baseDial, AdaptiveTransportOptions{})
	defer func() { _ = tr.Close() }()
	cli := &http.Client{Transport: tr}

	resp, err := cli.Get("http://pebble.local/first")
	if err != nil {
		t.Fatalf("first GET: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !tr.IsH2CEnabled() {
		t.Fatalf("expected h2c enabled after observing %s: 1", HeaderPebbleH2C)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, gerr := cli.Get("http://pebble.local/burst")
			if gerr != nil {
				errs <- gerr
				return
			}
			_, _ = io.ReadAll(r.Body)
			_ = r.Body.Close()
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent h2c GET: %v", e)
	}
	if h2Hits.Load() < 12 {
		t.Fatalf("expected >= 12 HTTP/2 requests, got %d", h2Hits.Load())
	}
	if dials.Load() > 2 {
		t.Fatalf("expected multiplexed h2c connections (<=2 dials total), got %d", dials.Load())
	}

	sseStarted := make(chan struct{})
	sseRelease := make(chan struct{})
	sseSrv, _ := newH2CTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(HeaderPebbleH2C, "1")
		if r.URL.Path == "/events" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("event: ping\ndata: {}\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			close(sseStarted)
			<-sseRelease
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("concurrent-ok"))
	}))
	sseTr := NewAdaptiveTransport(func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", sseSrv.Listener.Addr().String())
	}, AdaptiveTransportOptions{})
	defer func() { _ = sseTr.Close() }()
	sseCli := &http.Client{Transport: sseTr}
	r0, err := sseCli.Get("http://pebble.local/warmup")
	if err != nil {
		t.Fatalf("warmup GET: %v", err)
	}
	_, _ = io.ReadAll(r0.Body)
	_ = r0.Body.Close()

	sseDone := make(chan error, 1)
	go func() {
		r, gerr := sseCli.Get("http://pebble.local/events")
		if gerr != nil {
			sseDone <- gerr
			return
		}
		_, _ = io.ReadAll(r.Body)
		_ = r.Body.Close()
		sseDone <- nil
	}()
	select {
	case <-sseStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("SSE did not start")
	}
	rFast, err := sseCli.Get("http://pebble.local/fast")
	if err != nil {
		t.Fatalf("concurrent GET while SSE open failed: %v", err)
	}
	bf, _ := io.ReadAll(rFast.Body)
	_ = rFast.Body.Close()
	if string(bf) != "concurrent-ok" {
		t.Fatalf("concurrent GET body = %q, want concurrent-ok", string(bf))
	}
	close(sseRelease)
	if err := <-sseDone; err != nil {
		t.Fatalf("SSE stream error: %v", err)
	}
}

func TestAdaptiveTransportUpgradeBypassesH2C(t *testing.T) {
	srv, _ := newH2CTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(HeaderPebbleH2C, "1")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(r.Proto))
	}))
	baseDial := func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	tr := NewAdaptiveTransport(baseDial, AdaptiveTransportOptions{})
	defer func() { _ = tr.Close() }()
	cli := &http.Client{Transport: tr}

	resp, err := cli.Get("http://pebble.local/init")
	if err != nil {
		t.Fatalf("init GET: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	req, _ := http.NewRequest(http.MethodGet, "http://pebble.local/ws", nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	upResp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("upgrade GET: %v", err)
	}
	body, _ := io.ReadAll(upResp.Body)
	_ = upResp.Body.Close()
	if !strings.HasPrefix(string(body), "HTTP/1.") {
		t.Fatalf("expected Upgrade request to use HTTP/1.1, got %q", string(body))
	}
}

func TestAdaptiveTransportDirectMeshUpgradeAndFallback(t *testing.T) {
	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}
	advertised := FormatMeshLinkWithOptions(id.PeerID, "192.168.1.9:51234", mesh.PeerLinkOptions{
		ExtraAddrs:  []string{"[2409:8a55::1]:51234"},
		TailcatAddr: "tc-should-be-stripped",
		Relay:       "https://relay-should-be-stripped.example",
	})

	var slowHits, fastHits atomic.Int32
	slowSrv, _ := newH2CTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slowHits.Add(1)
		w.Header().Set(HeaderPebbleH2C, "1")
		w.Header().Set(HeaderPebbleDirectMesh, advertised)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("slow"))
	}))
	fastSrv, _ := newH2CTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fastHits.Add(1)
		w.Header().Set(HeaderPebbleH2C, "1")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fast"))
	}))

	var capturedLink atomic.Value
	var failDirect atomic.Bool
	upgradedCh := make(chan struct{}, 1)

	tr := NewAdaptiveTransport(
		func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", slowSrv.Listener.Addr().String())
		},
		AdaptiveTransportOptions{
			AllowDirectMeshUpgrade: true,
			DirectUpgradeCooldown:  time.Minute,
			DirectMeshConnect: func(ctx context.Context, directLink string) (func(context.Context) (net.Conn, error), func() error, error) {
				capturedLink.Store(directLink)
				select {
				case upgradedCh <- struct{}{}:
				default:
				}
				return func(dctx context.Context) (net.Conn, error) {
					if failDirect.Load() {
						return nil, errors.New("direct path dropped")
					}
					return (&net.Dialer{}).DialContext(dctx, "tcp", fastSrv.Listener.Addr().String())
				}, func() error { return nil }, nil
			},
		},
	)
	defer func() { _ = tr.Close() }()
	cli := &http.Client{Transport: tr}

	resp, err := cli.Get("http://pebble.local/a")
	if err != nil {
		t.Fatalf("first GET: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(b) != "slow" {
		t.Fatalf("first GET body = %q, want slow", string(b))
	}

	select {
	case <-upgradedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("direct mesh upgrade was not triggered")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !tr.IsDirectUpgraded() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !tr.IsDirectUpgraded() {
		t.Fatal("expected IsDirectUpgraded() == true")
	}
	gotLink, _ := capturedLink.Load().(string)
	if strings.Contains(gotLink, "tailcat=") || strings.Contains(gotLink, "relay=") {
		t.Fatalf("direct link must strip tailcat/relay, got %q", gotLink)
	}
	parsedGot, perr := ParseMeshLinkFull(gotLink)
	if perr != nil {
		t.Fatalf("ParseMeshLinkFull(%q): %v", gotLink, perr)
	}
	foundIPv6 := false
	for _, a := range parsedGot.AllAddrs() {
		if a == "[2409:8a55::1]:51234" {
			foundIPv6 = true
		}
	}
	if !foundIPv6 {
		t.Fatalf("direct link must preserve extra IPv6 addr, got addrs=%v", parsedGot.AllAddrs())
	}

	tr.CloseIdleConnections()
	resp2, err := cli.Get("http://pebble.local/b")
	if err != nil {
		t.Fatalf("upgraded GET: %v", err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if string(b2) != "fast" || fastHits.Load() < 1 {
		t.Fatalf("upgraded GET body = %q (fastHits=%d), want fast", string(b2), fastHits.Load())
	}

	failDirect.Store(true)
	tr.CloseIdleConnections()
	resp3, err := cli.Get("http://pebble.local/c")
	if err != nil {
		t.Fatalf("fallback GET: %v", err)
	}
	b3, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if string(b3) != "slow" {
		t.Fatalf("fallback GET body = %q, want slow", string(b3))
	}
	if tr.IsDirectUpgraded() {
		t.Fatal("expected direct upgrade demoted after failure")
	}
}

func TestAdaptiveTransportDisableH2CUsesIndependentStreams(t *testing.T) {
	var dials atomic.Int32
	gate := make(chan struct{})
	blockedCh := make(chan struct{}, 1)
	srv, _ := newH2CTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(HeaderPebbleH2C, "1")
		if r.URL.Path == "/block" {
			select {
			case blockedCh <- struct{}{}:
			default:
			}
			<-gate
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(r.Proto))
	}))
	tr := NewAdaptiveTransport(func(ctx context.Context) (net.Conn, error) {
		dials.Add(1)
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}, AdaptiveTransportOptions{
		MaxIdleConnsPerHost: 4,
		DisableH2C:          true,
	})
	defer func() { _ = tr.Close() }()
	cli := &http.Client{Transport: tr}

	// Prime the transport with an X-Pebble-H2C: 1 response; h2c must stay disabled.
	resp, err := cli.Get("http://pebble.local/prime")
	if err != nil {
		t.Fatalf("prime GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "HTTP/1.1" {
		t.Fatalf("prime proto = %q, want HTTP/1.1", string(body))
	}
	if tr.IsH2CEnabled() {
		t.Fatal("expected IsH2CEnabled() == false when DisableH2C is set")
	}

	// A blocked request must not prevent a concurrent request from opening a second stream.
	doneBlock := make(chan error, 1)
	go func() {
		r, e := cli.Get("http://pebble.local/block")
		if e == nil {
			_ = r.Body.Close()
		}
		doneBlock <- e
	}()
	select {
	case <-blockedCh:
	case <-time.After(2 * time.Second):
		close(gate)
		t.Fatal("blocked GET never reached handler")
	}

	fastResp, err := cli.Get("http://pebble.local/fast")
	if err != nil {
		close(gate)
		t.Fatalf("concurrent fast GET: %v", err)
	}
	fastBody, _ := io.ReadAll(fastResp.Body)
	_ = fastResp.Body.Close()
	close(gate)
	if err := <-doneBlock; err != nil {
		t.Fatalf("blocked GET: %v", err)
	}
	if string(fastBody) != "HTTP/1.1" {
		t.Fatalf("fast proto = %q, want HTTP/1.1", string(fastBody))
	}
	if dials.Load() < 2 {
		t.Fatalf("expected >= 2 independent dials under DisableH2C, got %d", dials.Load())
	}
}
