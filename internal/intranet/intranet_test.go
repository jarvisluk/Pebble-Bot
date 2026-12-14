package intranet

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bot-hub/internal/config"
	"bot-hub/internal/mesh"
)

func TestMeshPortProxyAndSessionIsolation(t *testing.T) {
	t.Parallel()

	upstreamLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstreamLn.Close()
	upstreamPort := upstreamLn.Addr().(*net.TCPAddr).Port

	var leakedHubCookie atomic.Bool
	var sawExpectedHost atomic.Bool
	upstreamMux := http.NewServeMux()
	upstreamMux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Cookie"), "bot_hub_token") || strings.Contains(r.Header.Get("Cookie"), "__pebble_intranet_tok") {
			leakedHubCookie.Store(true)
		}
		if r.Host == net.JoinHostPort("localhost", strconv.Itoa(upstreamPort)) {
			sawExpectedHost.Store(true)
		}
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, "<html><head><title>Calo Dev Server</title></head><body>ok:%s</body></html>", r.URL.Path)
	})
	upstreamSrv := &http.Server{Handler: upstreamMux}
	defer upstreamSrv.Close()
	go func() { _ = upstreamSrv.Serve(upstreamLn) }()

	idA, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	idB, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	nodeA, err := mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = nodeA.Close() }()

	nodeB, err := mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = nodeB.Close() }()

	nodeA.AddPeer(idB.PeerID, nodeB.LocalAddr().String())
	nodeB.AddPeer(idA.PeerID, nodeA.LocalAddr().String())

	var allowAccess atomic.Bool
	allowAccess.Store(true)
	blockedSelfPort := 3789

	meshSrvB := NewMeshServer(MeshServerOptions{
		AllowAccess: allowAccess.Load,
		IsPortDenied: func(p int) bool {
			return p == blockedSelfPort
		},
		Discover: func(_ context.Context) []DiscoveredService {
			title, ok := ProbeLocalHTTPPort(context.Background(), upstreamPort)
			if !ok {
				return nil
			}
			return []DiscoveredService{{Port: upstreamPort, Title: title, Process: "vite", Scheme: "http"}}
		},
	})
	meshSrvB.Attach(nodeB)
	defer meshSrvB.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	discovered, err := DiscoverPeerServices(ctx, nodeA, idB.PeerID)
	if err != nil {
		t.Fatalf("DiscoverPeerServices: %v", err)
	}
	if len(discovered) != 1 || discovered[0].Port != upstreamPort || discovered[0].Title != "Calo Dev Server" {
		t.Fatalf("unexpected discovered services: %+v", discovered)
	}

	if _, err := DialPeerPort(ctx, nodeA, idB.PeerID, blockedSelfPort); err == nil {
		t.Fatal("expected blocked self port to fail")
	} else {
		var ie *IntranetError
		if !errors.As(err, &ie) || ie.Code != ErrCodePortBlocked {
			t.Fatalf("expected ErrCodePortBlocked, got %v", err)
		}
	}

	sessMgr := NewSessionManager(func(dctx context.Context, _ string, port int) (net.Conn, error) {
		return DialPeerPort(dctx, nodeA, idB.PeerID, port)
	})
	defer sessMgr.Close()

	sess, err := sessMgr.OpenOrReuse("host:peer-b", "Mac mini", upstreamPort, "127.0.0.1", "127.0.0.1", "/dashboard")
	if err != nil {
		t.Fatalf("OpenOrReuse: %v", err)
	}

	unauthURL := (&url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort("127.0.0.1", strconv.Itoa(sess.LocalPort)),
		Path:   "/dashboard",
	}).String()
	rawResp, err := http.Get(unauthURL)
	if err != nil {
		t.Fatalf("unauthenticated session get: %v", err)
	}
	rawResp.Body.Close()
	if rawResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without session cookie, got %d", rawResp.StatusCode)
	}

	jar, _ := cookiejar.New(nil)
	cli := &http.Client{Jar: jar, Timeout: 3 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, sess.URL, nil)
	req.AddCookie(&http.Cookie{Name: "bot_hub_token", Value: "secret-admin-tok"})
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatalf("ticket bootstrap request: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "ok:/dashboard") {
		t.Fatalf("unexpected proxied response: status=%d body=%q", resp.StatusCode, string(body))
	}
	if resp.Header.Get("X-Frame-Options") != "" {
		t.Fatalf("expected X-Frame-Options stripped for Stage iframe embedding")
	}
	if leakedHubCookie.Load() {
		t.Fatal("bot_hub_token or internal session cookie leaked to upstream service!")
	}
	if !sawExpectedHost.Load() {
		t.Fatal("expected upstream Host header rewritten to localhost:<remotePort>")
	}

	allowAccess.Store(false)
	meshSrvB.DisconnectAllPeers()
	if _, err := DiscoverPeerServices(ctx, nodeA, idB.PeerID); err == nil {
		t.Fatal("expected DiscoverPeerServices to fail when AllowAccess=false")
	}
}

func TestForwardManagerPortConflictDoesNotHijack(t *testing.T) {
	t.Parallel()

	occupiedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupiedLn.Close()
	occupiedPort := occupiedLn.Addr().(*net.TCPAddr).Port

	upstreamLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstreamLn.Close()
	upstreamPort := upstreamLn.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, err := upstreamLn.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(c, "pong-from-remote")
			_ = c.Close()
		}
	}()

	freeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	freePort := freeLn.Addr().(*net.TCPAddr).Port
	_ = freeLn.Close()

	mgr := NewForwardManager(func(ctx context.Context, _ string, port int) (net.Conn, error) {
		return DialLocalLoopback(ctx, port)
	}, nil)
	defer mgr.Close()

	enabled := true
	mgr.SyncRules([]config.PortForwardConfig{
		{ID: "conflict", Name: "Occupied", Target: "host:mini", RemotePort: upstreamPort, LocalPort: occupiedPort, Enabled: &enabled},
		{ID: "working", Name: "Free", Target: "host:mini", RemotePort: upstreamPort, LocalPort: freePort, Enabled: &enabled},
	})

	snap := mgr.Snapshot(func(target string) string { return "Mac mini" })
	if len(snap) != 2 {
		t.Fatalf("expected 2 forward views, got %d", len(snap))
	}
	if snap[0].Status != ForwardStatusPortInUse || snap[0].Code != ErrCodePortInUse {
		t.Fatalf("expected port_in_use for occupied port, got %+v", snap[0])
	}
	if snap[1].Status != ForwardStatusListening || snap[1].LocalURL == "" {
		t.Fatalf("expected listening for free port, got %+v", snap[1])
	}

	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort)), 2*time.Second)
	if err != nil {
		t.Fatalf("dial forwarded port: %v", err)
	}
	got, _ := io.ReadAll(c)
	_ = c.Close()
	if string(got) != "pong-from-remote" {
		t.Fatalf("unexpected forwarded payload: %q", string(got))
	}
}
