package tunnel

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestMeshTransportListenDialAndServeForward(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	revokedID, err := mesh.GenerateIdentity()
	tbFailIf(t, err != nil, "revoked identity: %v", err)
	manifest := mesh.NewClusterManifest(revokedID.PeerID)
	srvTransport, err := NewMeshTransport(MeshTransportOptions{ListenAddr: "127.0.0.1:0", Manifest: manifest})
	tbFailIf(t, err != nil, "NewMeshTransport server: %v", err)
	defer func() { _ = srvTransport.Close() }()
	ln, err := srvTransport.Listen()
	tbFailIf(t, err != nil, "MeshTransport.Listen: %v", err)
	defer func() { _ = ln.Close() }()
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "mesh-http-ok:"+r.URL.Query().Get("n"))
	})
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() {
		sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = httpSrv.Shutdown(sctx)
		scancel()
	}()
	link := srvTransport.Link()
	parsedPeer, parsedAddr, err := ParseMeshLink(link)
	tbFailIf(t, err != nil || parsedPeer == nil || *parsedPeer != srvTransport.PeerID() || parsedAddr == "", "ParseMeshLink(%q) = (%v, %q, %v)", link, parsedPeer, parsedAddr, err)
	cliTransport, err := NewMeshTransport(MeshTransportOptions{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "NewMeshTransport client: %v", err)
	defer func() { _ = cliTransport.Close() }()
	httpClient := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return cliTransport.Dial(dctx, link) }}}
	resp, err := httpClient.Get("http://mesh.local/health?n=direct")
	tbFailIf(t, err != nil, "HTTP GET over MeshTransport: %v", err)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	tbFailIf(t, resp.StatusCode != http.StatusOK || string(body) != "mesh-http-ok:direct", "HTTP response = (%d, %q), want (200, mesh-http-ok:direct)", resp.StatusCode, string(body))
	tcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	tbFailIf(t, err != nil, "tcp listen: %v", err)
	defer func() { _ = tcpLn.Close() }()
	fwdCtx, fwdCancel := context.WithCancel(ctx)
	fwdDone := make(chan error, 1)
	go func() {
		fwdDone <- ServeForward(fwdCtx, tcpLn, cliTransport.DialFunc(link))
	}()
	fwdResp, err := http.Get("http://" + tcpLn.Addr().String() + "/health?n=forward")
	tbFailIf(t, err != nil, "HTTP GET via ServeForward: %v", err)
	fwdBody, _ := io.ReadAll(fwdResp.Body)
	_ = fwdResp.Body.Close()
	tbFailIf(t, fwdResp.StatusCode != http.StatusOK || string(fwdBody) != "mesh-http-ok:forward", "ServeForward response = (%d, %q), want (200, mesh-http-ok:forward)", fwdResp.StatusCode, string(fwdBody))
	fwdCancel()
	_ = tcpLn.Close()
	<-fwdDone
	revokedTransport, err := NewMeshTransport(MeshTransportOptions{Identity: revokedID, ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "NewMeshTransport revoked: %v", err)
	defer func() { _ = revokedTransport.Close() }()
	revokedHTTP := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return revokedTransport.Dial(dctx, link) }}}
	if resp, err := revokedHTTP.Get("http://mesh.local/health?n=revoked"); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("expected revoked peer HTTP request over MeshTransport to fail, got status %d", resp.StatusCode)
	} else if !strings.Contains(err.Error(), "CRYPTO_ERROR") && !strings.Contains(err.Error(), "certificate") && !strings.Contains(err.Error(), "revoked") {
		t.Logf("revoked peer rejected with: %v", err)
	}
}

type nonConnRWC struct {
	closed bool
}

func (n *nonConnRWC) Read([]byte) (int, error)  { return 0, io.EOF }
func (n *nonConnRWC) Write(p []byte) (int, error) { return len(p), nil }
func (n *nonConnRWC) Close() error              { n.closed = true; return nil }

func TestMeshListenerClosesNonConnStream(t *testing.T) {
	ln := &meshListener{
		acceptCh: make(chan *meshAcceptedConn, 1),
		closedCh: make(chan struct{}),
	}
	rwc := &nonConnRWC{}
	ln.handleInboundStream(context.Background(), mesh.PeerID{}, rwc)
	tbFailIf(t, !rwc.closed, "expected non-net.Conn inbound stream to be closed")
}

func TestApplyDefaultMeshQUICConfigAndDirectWANAddr(t *testing.T) {
	var cfg mesh.NodeConfig
	ApplyDefaultMeshQUICConfig(&cfg)
	tbFailIf(t, cfg.QUICConfig == nil, "expected ApplyDefaultMeshQUICConfig to populate QUICConfig")
	tbFailIf(t, cfg.QUICConfig.KeepAlivePeriod != 5*time.Second, "KeepAlivePeriod = %v, want 5s", cfg.QUICConfig.KeepAlivePeriod)
	tbFailIf(t, cfg.QUICConfig.MaxIdleTimeout != 60*time.Second, "MaxIdleTimeout = %v, want 60s", cfg.QUICConfig.MaxIdleTimeout)
	tbFailIf(t, !cfg.QUICConfig.EnableDatagrams, "expected EnableDatagrams preserved")

	// Existing explicit QUICConfig must not be overwritten.
	custom := mesh.DefaultQUICConfig()
	custom.MaxIdleTimeout = 90 * time.Second
	cfg2 := mesh.NodeConfig{QUICConfig: custom}
	ApplyDefaultMeshQUICConfig(&cfg2)
	tbFailIf(t, cfg2.QUICConfig != custom || cfg2.QUICConfig.MaxIdleTimeout != 90*time.Second, "expected explicit QUICConfig preserved")

	peer, err := mesh.GenerateIdentity()
	tbFailIf(t, err != nil, "GenerateIdentity: %v", err)
	cases := []struct {
		name string
		addr net.Addr
		want bool
	}{
		{"public_v4", &net.UDPAddr{IP: net.ParseIP("203.0.113.42"), Port: 43237}, true},
		{"wrapped_public_v6", mesh.MeshPeerAddr{Peer: peer.PeerID, Underlying: &net.UDPAddr{IP: net.ParseIP("2001:db8::1"), Port: 43237}}, true},
		{"loopback", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 43237}, false},
		{"lan_v4", &net.UDPAddr{IP: net.ParseIP("192.168.1.10"), Port: 43237}, false},
		{"tailscale_cgnat", &net.UDPAddr{IP: net.ParseIP("100.64.0.1"), Port: 43237}, false},
		{"relay", mesh.RelayAddr{Peer: peer.PeerID, RelayURL: "wss://relay.example"}, false},
		{"underlay", mesh.UnderlayAddr{Underlay: "tailcat", Key: "k"}, false},
	}
	for _, tc := range cases {
		if got := IsDirectWANMeshAddr(tc.addr); got != tc.want {
			t.Fatalf("IsDirectWANMeshAddr(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
