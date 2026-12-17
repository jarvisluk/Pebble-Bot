package intranet

import (
	"bot-hub/internal/config"
	"github.com/jarvisluk/pebble-kit/mesh"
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
)

func TestMeshPortProxyAndSessionIsolation(t *testing.T) {
	t.Parallel()
	upstreamLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	defer upstreamLn.Close()
	upstreamPort := upstreamLn.Addr().(*net.TCPAddr).Port
	var leakedHubCookie, sawExpectedHost atomic.Bool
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
	tbMust(t, err)
	idB, err := mesh.GenerateIdentity()
	tbMust(t, err)
	nodeA, err := mesh.NewNode(mesh.NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = nodeA.Close() }()
	nodeB, err := mesh.NewNode(mesh.NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = nodeB.Close() }()
	nodeA.AddPeer(idB.PeerID, nodeB.LocalAddr().String())
	nodeB.AddPeer(idA.PeerID, nodeA.LocalAddr().String())
	var allowAccess atomic.Bool
	allowAccess.Store(true)
	blockedSelfPort := 3789
	meshSrvB := NewMeshServer(MeshServerOptions{
		AllowAccess: allowAccess.Load, IsPortDenied: func(p int) bool { return p == blockedSelfPort },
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
	tbFailIf(t, err != nil, "DiscoverPeerServices: %v", err)
	tbFailIf(t, len(discovered) != 1 || discovered[0].Port != upstreamPort || discovered[0].Title != "Calo Dev Server", "unexpected discovered services: %+v", discovered)
	if _, err := DialPeerPort(ctx, nodeA, idB.PeerID, blockedSelfPort); err == nil {
		t.Fatal("expected blocked self port to fail")
	} else {
		var ie *IntranetError
		tbFailIf(t, !errors.As(err, &ie) || ie.Code != ErrCodePortBlocked, "expected ErrCodePortBlocked, got %v", err)
	}
	sessMgr := NewSessionManager(func(dctx context.Context, _ string, port int) (net.Conn, error) {
		return DialPeerPort(dctx, nodeA, idB.PeerID, port)
	})
	defer sessMgr.Close()
	sess := tbVal(sessMgr.OpenOrReuse("host:peer-b", "Mac mini", upstreamPort, "127.0.0.1", "127.0.0.1", "/dashboard"))(t, "OpenOrReuse: %v")
	unauthURL := (&url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(sess.LocalPort)), Path: "/dashboard"}).String()
	rawResp := tbVal(http.Get(unauthURL))(t, "unauthenticated session get: %v")
	rawResp.Body.Close()
	tbFailIf(t, rawResp.StatusCode != http.StatusForbidden, "expected 403 without session cookie, got %d", rawResp.StatusCode)
	jar, _ := cookiejar.New(nil)
	cli := &http.Client{Jar: jar, Timeout: 3 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, sess.URL, nil)
	req.AddCookie(&http.Cookie{Name: "bot_hub_token", Value: "secret-admin-tok"})
	resp := tbVal(cli.Do(req))(t, "ticket bootstrap request: %v")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	tbFailIf(t, resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "ok:/dashboard"), "unexpected proxied response: status=%d body=%q", resp.StatusCode, string(body))
	tbFailIf(t, resp.Header.Get("X-Frame-Options") != "", "expected X-Frame-Options stripped for Stage iframe embedding")
	tbFailNowIf(t, leakedHubCookie.Load(), "bot_hub_token or internal session cookie leaked to upstream service!")
	tbFailNowIf(t, !sawExpectedHost.Load(), "expected upstream Host header rewritten to localhost:<remotePort>")
	allowAccess.Store(false)
	meshSrvB.DisconnectAllPeers()
	tbFailNowIf(t, tbDrop1(DiscoverPeerServices(ctx, nodeA, idB.PeerID)) == nil, "expected DiscoverPeerServices to fail when AllowAccess=false")
}
func TestForwardManagerPortConflictDoesNotHijack(t *testing.T) {
	t.Parallel()
	occupiedLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
	defer occupiedLn.Close()
	occupiedPort := occupiedLn.Addr().(*net.TCPAddr).Port
	upstreamLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbMust(t, err)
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
	tbMust(t, err)
	freePort := freeLn.Addr().(*net.TCPAddr).Port
	_ = freeLn.Close()
	mgr := NewForwardManager(func(ctx context.Context, _ string, port int) (net.Conn, error) { return DialLocalLoopback(ctx, port) }, nil)
	defer mgr.Close()
	enabled := true
	mgr.SyncRules([]config.PortForwardConfig{{ID: "conflict", Name: "Occupied", Target: "host:mini", RemotePort: upstreamPort, LocalPort: occupiedPort, Enabled: &enabled}, {ID: "working", Name: "Free", Target: "host:mini", RemotePort: upstreamPort, LocalPort: freePort, Enabled: &enabled}})
	snap := mgr.Snapshot(func(target string) string { return "Mac mini" })
	tbFailIf(t, len(snap) != 2, "expected 2 forward views, got %d", len(snap))
	tbFailIf(t, snap[0].Status != ForwardStatusPortInUse || snap[0].Code != ErrCodePortInUse, "expected port_in_use for occupied port, got %+v", snap[0])
	tbFailIf(t, snap[1].Status != ForwardStatusListening || snap[1].LocalURL == "", "expected listening for free port, got %+v", snap[1])
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort)), 2*time.Second)
	tbFailIf(t, err != nil, "dial forwarded port: %v", err)
	got, _ := io.ReadAll(c)
	_ = c.Close()
	tbFailIf(t, string(got) != "pong-from-remote", "unexpected forwarded payload: %q", string(got))
}
