package tunnel

import (
	"context"
	"crypto/ed25519"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bot-hub/internal/mesh"
)

func TestParseAnyLinkAllSchemes(t *testing.T) {
	id, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatalf("GenerateIdentity: %v", err)
	}

	p, err := ParseAnyLink("mesh://" + id.PeerID.String() + "@127.0.0.1:4433#token=m-tok")
	if err != nil {
		t.Fatalf("ParseAnyLink mesh: %v", err)
	}
	if p.Scheme != "mesh" || p.Token != "m-tok" || p.MeshPeerID == nil || *p.MeshPeerID != id.PeerID || p.Addr != "127.0.0.1:4433" {
		t.Fatalf("unexpected parsed mesh link: %+v", p)
	}

	p, err = ParseAnyLink("tailscale://mac-mini.ts.net:3789#token=ts-tok")
	if err != nil {
		t.Fatalf("ParseAnyLink tailscale: %v", err)
	}
	if p.Scheme != "tailscale" || p.Token != "ts-tok" || p.Addr != "mac-mini.ts.net:3789" {
		t.Fatalf("unexpected parsed tailscale link: %+v", p)
	}

	p, err = ParseAnyLink("https://hub.example.com:8443/#token=h-tok")
	if err != nil {
		t.Fatalf("ParseAnyLink https: %v", err)
	}
	if p.Scheme != "https" || p.Token != "h-tok" || p.CleanLink != "https://hub.example.com:8443" {
		t.Fatalf("unexpected parsed https link: %+v", p)
	}

	if _, err := ParseAnyLink("ftp://invalid.example"); err == nil {
		t.Fatal("expected unsupported scheme error")
	}
}

func TestPeerMetaAndClassifyMeshRemoteAddr(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://mesh.local/api/health", nil)
	if ViaTunnel(req) {
		t.Fatal("expected ViaTunnel=false without meta")
	}

	ctx := WithPeerMeta(req.Context(), PeerMeta{
		Scheme:         "mesh",
		TransportClass: ClassLAN,
	})
	req = req.WithContext(ctx)
	if !ViaTunnel(req) {
		t.Fatal("expected ViaTunnel=true for mesh PeerMeta")
	}
	got, ok := PeerMetaFromContext(req.Context())
	if !ok || got.TransportClass != ClassLAN {
		t.Fatalf("unexpected PeerMetaFromContext: ok=%v meta=%+v", ok, got)
	}

	httpReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/health", nil).WithContext(
		WithPeerMeta(context.Background(), PeerMeta{Scheme: "http"}),
	)
	if ViaTunnel(httpReq) {
		t.Fatal("expected ViaTunnel=false for http scheme")
	}

	pid := mesh.PeerID{1, 2, 3}
	cases := []struct {
		name string
		addr net.Addr
		want TransportClass
	}{
		{
			name: "loopback",
			addr: mesh.MeshPeerAddr{Peer: pid, Underlying: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5000}},
			want: ClassLoopback,
		},
		{
			name: "private lan",
			addr: mesh.MeshPeerAddr{Peer: pid, Underlying: &net.UDPAddr{IP: net.ParseIP("192.168.1.42"), Port: 5000}},
			want: ClassLAN,
		},
		{
			name: "public wan",
			addr: mesh.MeshPeerAddr{Peer: pid, Underlying: &net.UDPAddr{IP: net.ParseIP("198.51.100.10"), Port: 5000}},
			want: ClassWANP2P,
		},
		{
			name: "relay",
			addr: mesh.MeshPeerAddr{Peer: pid, Underlying: mesh.RelayAddr{Peer: pid, RelayURL: "https://relay.example"}},
			want: ClassRelay,
		},
	}
	for _, tc := range cases {
		if got := ClassifyMeshRemoteAddr(tc.addr); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestConnectMeshHTTPStreamRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	srvTr, err := NewMeshTransport(MeshTransportOptions{
		ListenAddr: "127.0.0.1:0",
		StreamKind: mesh.StreamHTTP,
	})
	if err != nil {
		t.Fatalf("NewMeshTransport server: %v", err)
	}
	defer func() { _ = srvTr.Close() }()

	ln, err := srvTr.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	httpSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			meta, ok := PeerMetaFromContext(r.Context())
			if !ok || meta.Scheme != "mesh" || !ViaTunnel(r) {
				http.Error(w, "missing peer meta", http.StatusInternalServerError)
				return
			}
			_, _ = io.WriteString(w, "mesh-http-ok")
		}),
		ConnContext: func(cctx context.Context, c net.Conn) context.Context {
			var pid mesh.PeerID
			if mp, ok := c.(interface{ PeerID() mesh.PeerID }); ok {
				pid = mp.PeerID()
			}
			return WithPeerMeta(cctx, PeerMeta{
				Scheme:         "mesh",
				PeerID:         pid,
				PublicKey:      ed25519.PublicKey(pid[:]),
				TransportClass: ClassifyMeshRemoteAddr(c.RemoteAddr()),
			})
		},
	}
	go func() { _ = httpSrv.Serve(ln) }()
	defer httpSrv.Close()

	dial, closeFn, err := ConnectMesh(ctx, srvTr.Link()+"#token=secret", MeshTransportOptions{
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatalf("ConnectMesh: %v", err)
	}
	defer func() { _ = closeFn() }()

	cli := &http.Client{
		Transport: &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
				return dial(dctx)
			},
		},
	}
	defer cli.CloseIdleConnections()

	resp, err := cli.Get("http://mesh.local/check")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if resp.StatusCode != http.StatusOK || string(body) != "mesh-http-ok" {
		t.Fatalf("unexpected response status=%d body=%q", resp.StatusCode, string(body))
	}
}

func TestConnectMeshHybridDeadLANFallsBackToWSSRelay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	wssSrv := mesh.NewWSSRelayServer(mesh.WSSRelayConfig{PingInterval: 5 * time.Second})
	defer func() { _ = wssSrv.Close() }()
	relayHTTP := httptest.NewServer(wssSrv.Handler())
	defer relayHTTP.Close()
	wsURL := strings.Replace(relayHTTP.URL, "http://", "ws://", 1) + "/relay"

	srvID, err := mesh.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	srvRelay, err := mesh.NewWSSRelayClient(ctx, srvID.PeerID, wsURL, mesh.WSSRelayClientOptions{})
	if err != nil {
		t.Fatalf("NewWSSRelayClient server: %v", err)
	}

	srvNode, err := mesh.NewNode(mesh.NodeConfig{
		Identity:          srvID,
		ListenAddr:        "127.0.0.1:0",
		Relay:             srvRelay,
		DirectDialTimeout: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewNode server: %v", err)
	}

	srvTr, err := NewMeshTransport(MeshTransportOptions{
		Node:       srvNode,
		OwnsNode:   true,
		StreamKind: mesh.StreamHTTP,
	})
	if err != nil {
		_ = srvNode.Close()
		t.Fatalf("NewMeshTransport server: %v", err)
	}
	defer func() { _ = srvTr.Close() }()

	ln, err := srvTr.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	httpSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			meta, ok := PeerMetaFromContext(r.Context())
			if !ok || meta.TransportClass != ClassRelay {
				http.Error(w, "expected ClassRelay meta", http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, "mesh-wss-fallback-ok")
		}),
		ConnContext: func(cctx context.Context, c net.Conn) context.Context {
			var pid mesh.PeerID
			if mp, ok := c.(interface{ PeerID() mesh.PeerID }); ok {
				pid = mp.PeerID()
			}
			return WithPeerMeta(cctx, PeerMeta{
				Scheme:         "mesh",
				PeerID:         pid,
				PublicKey:      ed25519.PublicKey(pid[:]),
				TransportClass: ClassifyMeshRemoteAddr(c.RemoteAddr()),
			})
		},
	}
	go func() { _ = httpSrv.Serve(ln) }()
	defer httpSrv.Close()

	deadPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := deadPC.LocalAddr().String()
	_ = deadPC.Close()

	hybridLink := FormatMeshLinkWithRelay(srvID.PeerID, deadAddr, wsURL) + "#token=relay-tok"
	cliID, _ := mesh.GenerateIdentity()
	cliNode, err := mesh.NewNode(mesh.NodeConfig{
		Identity:          cliID,
		ListenAddr:        "127.0.0.1:0",
		DirectDialTimeout: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cliNode.Close() }()

	dial, closeFn, err := ConnectMesh(ctx, hybridLink, MeshTransportOptions{
		Node:     cliNode,
		OwnsNode: false,
	})
	if err != nil {
		t.Fatalf("ConnectMesh hybrid fallback: %v", err)
	}
	defer func() { _ = closeFn() }()

	cli := &http.Client{
		Transport: &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
				return dial(dctx)
			},
		},
	}
	defer cli.CloseIdleConnections()

	resp, err := cli.Get("http://mesh.local/check")
	if err != nil {
		t.Fatalf("GET over WSS fallback: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || string(body) != "mesh-wss-fallback-ok" {
		t.Fatalf("unexpected response status=%d body=%q", resp.StatusCode, string(body))
	}
}
