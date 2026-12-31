package tunnel

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"context"
	"crypto/ed25519"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseAnyLinkAllSchemes(t *testing.T) {
	id, err := mesh.GenerateIdentity()
	tbFailIf(t, err != nil, "GenerateIdentity: %v", err)
	p, err := ParseAnyLink("mesh://" + id.PeerID.String() + "@127.0.0.1:4433#token=m-tok")
	tbFailIf(t, err != nil, "ParseAnyLink mesh: %v", err)
	tbFailIf(t, p.Scheme != "mesh" || p.Token != "m-tok" || p.MeshPeerID == nil || *p.MeshPeerID != id.PeerID || p.Addr != "127.0.0.1:4433", "unexpected parsed mesh link: %+v", p)
	p, err = ParseAnyLink("tailscale://mac-mini.ts.net:3789#token=ts-tok")
	tbFailIf(t, err != nil, "ParseAnyLink tailscale: %v", err)
	tbFailIf(t, p.Scheme != "tailscale" || p.Token != "ts-tok" || p.Addr != "mac-mini.ts.net:3789", "unexpected parsed tailscale link: %+v", p)
	p, err = ParseAnyLink("https://hub.example.com:8443/#token=h-tok")
	tbFailIf(t, err != nil, "ParseAnyLink https: %v", err)
	tbFailIf(t, p.Scheme != "https" || p.Token != "h-tok" || p.CleanLink != "https://hub.example.com:8443", "unexpected parsed https link: %+v", p)
	tbFailNowIf(t, tbDrop1(ParseAnyLink("ftp://invalid.example")) == nil, "expected unsupported scheme error")
}
func TestPeerMetaAndClassifyMeshRemoteAddr(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://mesh.local/api/health", nil)
	tbFailNowIf(t, ViaTunnel(req), "expected ViaTunnel=false without meta")
	ctx := WithPeerMeta(req.Context(), PeerMeta{Scheme: "mesh", TransportClass: ClassLAN})
	req = req.WithContext(ctx)
	tbFailNowIf(t, !ViaTunnel(req), "expected ViaTunnel=true for mesh PeerMeta")
	got, ok := PeerMetaFromContext(req.Context())
	tbFailIf(t, !ok || got.TransportClass != ClassLAN, "unexpected PeerMetaFromContext: ok=%v meta=%+v", ok, got)
	httpReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/health", nil).WithContext(WithPeerMeta(context.Background(), PeerMeta{Scheme: "http"}))
	tbFailNowIf(t, ViaTunnel(httpReq), "expected ViaTunnel=false for http scheme")
	pid := mesh.PeerID{1, 2, 3}
	cases := []struct {
		name string
		addr net.Addr
		want TransportClass
	}{
		{name: "loopback", addr: mesh.MeshPeerAddr{Peer: pid, Underlying: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5000}}, want: ClassLoopback},
		{name: "private lan", addr: mesh.MeshPeerAddr{Peer: pid, Underlying: &net.UDPAddr{IP: net.ParseIP("192.168.1.42"), Port: 5000}}, want: ClassLAN},
		{name: "same subnet lan 192.168.31.86", addr: mesh.MeshPeerAddr{Peer: pid, Underlying: &net.UDPAddr{IP: net.ParseIP("192.168.31.86"), Port: 4433}}, want: ClassLAN},
		{name: "cgnat tailscale", addr: mesh.MeshPeerAddr{Peer: pid, Underlying: &net.UDPAddr{IP: net.ParseIP("100.103.254.44"), Port: 5000}}, want: ClassTailscale},
		{name: "public wan", addr: mesh.MeshPeerAddr{Peer: pid, Underlying: &net.UDPAddr{IP: net.ParseIP("198.51.100.10"), Port: 5000}}, want: ClassWANP2P},
		{name: "clash benchmark tun not lan", addr: mesh.MeshPeerAddr{Peer: pid, Underlying: &net.UDPAddr{IP: net.ParseIP("198.18.0.1"), Port: 4433}}, want: ClassWANP2P},
		{name: "relay", addr: mesh.MeshPeerAddr{Peer: pid, Underlying: mesh.RelayAddr{Peer: pid, RelayURL: "https://relay.example"}}, want: ClassRelay},
		{name: "tailcat server underlay uninspected", addr: mesh.MeshPeerAddr{Peer: pid, Underlying: mesh.UnderlayAddr{Underlay: TailcatServerUnderlayName, Key: "in-3"}}, want: ClassTailcat},
		{name: "tailcat client underlay uninspected", addr: mesh.MeshPeerAddr{Peer: pid, Underlying: mesh.UnderlayAddr{Underlay: TailcatClientUnderlayName, Key: "out-1"}}, want: ClassTailcat},
		{name: "unknown underlay fails safe to relay", addr: mesh.MeshPeerAddr{Peer: pid, Underlying: mesh.UnderlayAddr{Underlay: "custom", Key: "k1"}}, want: ClassRelay},
	}
	for _, tc := range cases {
		if got := ClassifyMeshRemoteAddr(tc.addr); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	if !IsMeshUnderlayAddr(mesh.MeshPeerAddr{Peer: pid, Underlying: mesh.UnderlayAddr{Underlay: TailcatServerUnderlayName, Key: "in-3"}}) {
		t.Error("expected tailcat underlay addr to be reported by IsMeshUnderlayAddr")
	}
	if IsMeshUnderlayAddr(mesh.MeshPeerAddr{Peer: pid, Underlying: &net.UDPAddr{IP: net.ParseIP("192.168.31.86"), Port: 4433}}) {
		t.Error("expected direct LAN UDP addr not to be reported by IsMeshUnderlayAddr")
	}
}
func TestConnectMeshHTTPStreamRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srvTr := tbVal(NewMeshTransport(MeshTransportOptions{ListenAddr: "127.0.0.1:0", StreamKind: mesh.StreamHTTP}))(t, "NewMeshTransport server: %v")
	defer func() { _ = srvTr.Close() }()
	ln := tbVal(srvTr.Listen())(t, "Listen: %v")
	defer func() { _ = ln.Close() }()
	httpSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if meta, ok := PeerMetaFromContext(r.Context()); !ok || meta.Scheme != "mesh" || !ViaTunnel(r) {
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
			return WithPeerMeta(cctx, PeerMeta{Scheme: "mesh", PeerID: pid, PublicKey: ed25519.PublicKey(pid[:]), TransportClass: ClassifyMeshRemoteAddr(c.RemoteAddr())})
		},
	}
	go func() { _ = httpSrv.Serve(ln) }()
	defer httpSrv.Close()
	dial, closeFn := tbVal2(ConnectMesh(ctx, srvTr.Link()+"#token=secret", MeshTransportOptions{ListenAddr: "127.0.0.1:0"}))(t, "ConnectMesh: %v")
	defer func() { _ = closeFn() }()
	cli := &http.Client{Transport: &http.Transport{DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) }}}
	defer cli.CloseIdleConnections()
	resp := tbVal(cli.Get("http://mesh.local/check"))(t, "GET: %v")
	defer resp.Body.Close()
	body := tbVal(io.ReadAll(resp.Body))(t, "ReadAll: %v")
	tbFailIf(t, resp.StatusCode != http.StatusOK || string(body) != "mesh-http-ok", "unexpected response status=%d body=%q", resp.StatusCode, string(body))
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
	tbMust(t, err)
	srvRelay, err := mesh.NewWSSRelayClient(ctx, srvID.PeerID, wsURL, mesh.WSSRelayClientOptions{})
	tbFailIf(t, err != nil, "NewWSSRelayClient server: %v", err)
	srvNode, err := mesh.NewNode(mesh.NodeConfig{Identity: srvID, ListenAddr: "127.0.0.1:0", Relay: srvRelay, DirectDialTimeout: 200 * time.Millisecond})
	tbFailIf(t, err != nil, "NewNode server: %v", err)
	srvTr, err := NewMeshTransport(MeshTransportOptions{Node: srvNode, OwnsNode: true, StreamKind: mesh.StreamHTTP})
	if err != nil {
		_ = srvNode.Close()
		t.Fatalf("NewMeshTransport server: %v", err)
	}
	defer func() { _ = srvTr.Close() }()
	ln := tbVal(srvTr.Listen())(t, "Listen: %v")
	defer func() { _ = ln.Close() }()
	httpSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if meta, ok := PeerMetaFromContext(r.Context()); !ok || meta.TransportClass != ClassRelay {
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
			return WithPeerMeta(cctx, PeerMeta{Scheme: "mesh", PeerID: pid, PublicKey: ed25519.PublicKey(pid[:]), TransportClass: ClassifyMeshRemoteAddr(c.RemoteAddr())})
		},
	}
	go func() { _ = httpSrv.Serve(ln) }()
	defer httpSrv.Close()
	deadPC := tbVal(net.ListenPacket("udp", "127.0.0.1:0"))(t)
	deadAddr := deadPC.LocalAddr().String()
	_ = deadPC.Close()
	hybridLink := FormatMeshLinkWithRelay(srvID.PeerID, deadAddr, wsURL) + "#token=relay-tok"
	cliID, _ := mesh.GenerateIdentity()
	cliNode := tbVal(mesh.NewNode(mesh.NodeConfig{Identity: cliID, ListenAddr: "127.0.0.1:0", DirectDialTimeout: 200 * time.Millisecond}))(t)
	defer func() { _ = cliNode.Close() }()
	dial, closeFn := tbVal2(ConnectMesh(ctx, hybridLink, MeshTransportOptions{Node: cliNode, OwnsNode: false}))(t, "ConnectMesh hybrid fallback: %v")
	defer func() { _ = closeFn() }()
	cli := &http.Client{Transport: &http.Transport{DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dial(dctx) }}}
	defer cli.CloseIdleConnections()
	resp := tbVal(cli.Get("http://mesh.local/check"))(t, "GET over WSS fallback: %v")
	defer resp.Body.Close()
	body := tbVal(io.ReadAll(resp.Body))(t)
	tbFailIf(t, resp.StatusCode != http.StatusOK || string(body) != "mesh-wss-fallback-ok", "unexpected response status=%d body=%q", resp.StatusCode, string(body))
}
