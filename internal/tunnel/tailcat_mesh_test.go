package tunnel

import (
	"bot-hub/internal/testenv"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"github.com/tailscale/tailcat"
	"go4.org/mem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"tailscale.com/derp"
	"tailscale.com/envknob"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/net/netcheck"
	"tailscale.com/net/stun/stuntest"
	"tailscale.com/syncs"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
	"tailscale.com/types/logger"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	testenv.ScrubHostEnv()
	envknob.Setenv("IN_TS_TEST", "true")
	netcheck.HookStartCaptivePortalDetection.SetForTest(func(ctx context.Context, c *netcheck.Client, dm *tailcfg.DERPMap, preferredDERP tailcfg.DERPRegionID, setCaptivePortal func(bool)) (done <-chan struct{}, stop func()) {
		return syncs.ClosedChan(), func() {}
	})
	os.Exit(m.Run())
}

type testDERPPeer struct {
	conn net.Conn
	bw   *bufio.Writer
	wmu  sync.Mutex
}

func startTestDERPAndSTUN(t testing.TB) *tailcfg.DERPMap {
	t.Helper()
	srvPriv := key.NewNode()
	srvPub := srvPriv.Public()
	srvPubRaw := srvPub.Raw32()
	var mu sync.Mutex
	var peers, conns = make(map[[32]byte]*testDERPPeer), make(map[net.Conn]struct{})
	var wg sync.WaitGroup
	mux := http.NewServeMux()
	mux.HandleFunc("/derp/probe", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/derp/latency-check", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "derp") {
			http.Error(w, "DERP upgrade required", http.StatusUpgradeRequired)
			return
		}
		h, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "hijack unsupported", http.StatusInternalServerError)
			return
		}
		netConn, brw, err := h.Hijack()
		if err != nil {
			return
		}
		wg.Add(1)
		defer wg.Done()
		mu.Lock()
		conns[netConn] = struct{}{}
		mu.Unlock()
		defer func() {
			mu.Lock()
			delete(conns, netConn)
			mu.Unlock()
			_ = netConn.Close()
		}()
		if r.Header.Get(derp.FastStartHeader) != "1" {
			resp := "HTTP/1.1 101 Switching Protocols\r\n" + "Upgrade: DERP\r\n" + "Connection: Upgrade\r\n" + fmt.Sprintf("Derp-Version: %d\r\n", derp.ProtocolVersion) + fmt.Sprintf("Derp-Public-Key: %s\r\n\r\n", srvPub.UntypedHexString())
			if _, err := io.WriteString(netConn, resp); err != nil {
				return
			}
		}
		br, bw := brw.Reader, brw.Writer
		peer, serverKeyFrame := &testDERPPeer{conn: netConn, bw: bw}, make([]byte, 0, len(derp.Magic)+len(srvPubRaw))
		serverKeyFrame = append(serverKeyFrame, derp.Magic...)
		serverKeyFrame = append(serverKeyFrame, srvPubRaw[:]...)
		if err := derp.WriteFrame(bw, derp.FrameServerKey, serverKeyFrame); err != nil {
			return
		}
		if err := bw.Flush(); err != nil {
			return
		}
		cliLen, err := derp.ReadFrameTypeHeader(br, derp.FrameClientInfo)
		if err != nil || cliLen < 32 || cliLen > 1<<20 {
			return
		}
		cliBody := make([]byte, cliLen)
		if _, err := io.ReadFull(br, cliBody); err != nil {
			return
		}
		var cliPubRaw [32]byte
		copy(cliPubRaw[:], cliBody[:32])
		cliPub := key.NodePublicFromRaw32(mem.B(cliPubRaw[:]))
		srvInfoBox := srvPriv.SealTo(cliPub, []byte(`{"version":2}`))
		peer.wmu.Lock()
		err = derp.WriteFrame(bw, derp.FrameServerInfo, srvInfoBox)
		tbIf(err == nil, func() { err = bw.Flush() })
		peer.wmu.Unlock()
		if err != nil {
			return
		}
		mu.Lock()
		peers[cliPubRaw] = peer
		mu.Unlock()
		defer func() {
			mu.Lock()
			tbIf(peers[cliPubRaw] == peer, func() { delete(peers, cliPubRaw) })
			mu.Unlock()
		}()
		var hdr [derp.FrameHeaderLen]byte
		for {
			if _, err := io.ReadFull(br, hdr[:]); err != nil {
				return
			}
			ftype, flen := derp.FrameType(hdr[0]), binary.BigEndian.Uint32(hdr[1:5])
			if flen > 1<<20 {
				return
			}
			body := make([]byte, flen)
			if flen > 0 {
				if _, err := io.ReadFull(br, body); err != nil {
					return
				}
			}
			switch ftype {
			case derp.FrameSendPacket:
				if len(body) < 32 {
					continue
				}
				var dst [32]byte
				copy(dst[:], body[:32])
				pkt := body[32:]
				mu.Lock()
				target := peers[dst]
				mu.Unlock()
				if target != nil {
					out := make([]byte, 32+len(pkt))
					copy(out[:32], cliPubRaw[:])
					copy(out[32:], pkt)
					target.wmu.Lock()
					_ = derp.WriteFrame(target.bw, derp.FrameRecvPacket, out)
					_ = target.bw.Flush()
					target.wmu.Unlock()
				}
			case derp.FramePing:
				peer.wmu.Lock()
				_ = derp.WriteFrame(peer.bw, derp.FramePong, body)
				_ = peer.bw.Flush()
				peer.wmu.Unlock()
			}
		}
	})
	ln, httpsrv := tbVal(net.Listen("tcp", "127.0.0.1:0"))(t), httptest.NewUnstartedServer(mux)
	_ = httpsrv.Listener.Close()
	httpsrv.Listener = ln
	httpsrv.Config.ErrorLog = logger.StdLogger(logger.Discard)
	httpsrv.Config.TLSNextProto = make(map[string]func(*http.Server, *tls.Conn, http.Handler))
	httpsrv.StartTLS()
	stunAddr, stunCleanup := stuntest.Serve(t)
	t.Cleanup(func() {
		mu.Lock()
		for c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
		httpsrv.CloseClientConnections()
		httpsrv.Close()
		wg.Wait()
		stunCleanup()
	})
	return &tailcfg.DERPMap{Regions: map[tailcfg.DERPRegionID]*tailcfg.DERPRegion{1: {RegionID: 1, RegionCode: "test", Nodes: []*tailcfg.DERPNode{{Name: "t1", RegionID: 1, HostName: "127.0.0.1", IPv4: "127.0.0.1", IPv6: "none", STUNPort: stunAddr.Port, DERPPort: httpsrv.Listener.Addr().(*net.TCPAddr).Port, InsecureForTests: true, STUNTestIP: "127.0.0.1"}}}}}
}
func TestMeshOverTailcatUDPUnderlayE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dm := startTestDERPAndSTUN(t)
	reg := dm.Regions[1]
	tbFailNowIf(t, reg == nil, "missing test DERP region 1")
	tcSrv := &tailcat.Server{Region: reg, Logf: logger.Discard}
	defer func() { _ = tcSrv.Close() }()
	tcpLn, err := tcSrv.Listen(ctx, "tcp", fmt.Sprintf(":%d", Port))
	tbFailIf(t, err != nil, "tailcat tcp listen: %v", err)
	defer func() { _ = tcpLn.Close() }()
	go func() {
		for {
			c, aerr := tcpLn.Accept()
			if aerr != nil {
				return
			}
			_, _ = io.WriteString(c, "tcp-ok")
			_ = c.Close()
		}
	}()
	srvNode, err := mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "NewNode server: %v", err)
	defer func() { _ = srvNode.Close() }()
	reasm := mesh.NewDatagramReassembler(mesh.ReassemblerConfig{})
	type videoFrame struct {
		slot     uint16
		frameID  uint32
		keyframe bool
		data     []byte
	}
	videoCh := make(chan videoFrame, 4)
	srvNode.HandleDatagram(mesh.DatagramVideoNALU, func(_ mesh.PeerID, hdr mesh.DatagramHeader, payload []byte) {
		if frame, err := reasm.PushDecoded(hdr, payload); err == nil && frame != nil {
			cp := make([]byte, len(frame.Payload))
			copy(cp, frame.Payload)
			select {
			case videoCh <- videoFrame{slot: frame.DisplaySlot, frameID: frame.FrameID, keyframe: frame.Keyframe, data: cp}:
			default:
			}
		}
	})
	tcAddr, err := tcSrv.TailcatAddr().Resolve(ctx)
	tbFailIf(t, err != nil, "Resolve tailcat addr: %v", err)
	detach, err := AttachTailcatMeshUnderlay(ctx, tcSrv, string(tcAddr), srvNode)
	tbFailIf(t, err != nil, "AttachTailcatMeshUnderlay: %v", err)
	defer detach()
	srvTr, err := NewMeshTransport(MeshTransportOptions{Node: srvNode, OwnsNode: false, StreamKind: mesh.StreamHTTP})
	tbFailIf(t, err != nil, "NewMeshTransport server: %v", err)
	defer func() { _ = srvTr.Close() }()
	httpLn, err := srvTr.Listen()
	tbFailIf(t, err != nil, "MeshTransport.Listen: %v", err)
	defer func() { _ = httpLn.Close() }()
	httpSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			meta, ok := PeerMetaFromContext(r.Context())
			if !ok || !ViaTunnel(r) {
				http.Error(w, "missing peer meta", http.StatusInternalServerError)
				return
			}
			_, _ = fmt.Fprintf(w, "tailcat-mesh-http-ok:%s", meta.TransportClass)
		}),
		ConnContext: func(cctx context.Context, c net.Conn) context.Context {
			var pid mesh.PeerID
			if mp, ok := c.(interface{ PeerID() mesh.PeerID }); ok {
				pid = mp.PeerID()
			}
			return WithPeerMeta(cctx, PeerMeta{Scheme: "mesh", PeerID: pid, PublicKey: ed25519.PublicKey(pid[:]), TransportClass: ClassifyMeshRemoteAddr(c.RemoteAddr())})
		},
	}
	go func() { _ = httpSrv.Serve(httpLn) }()
	defer func() { _ = httpSrv.Close() }()
	parsedSrvLink, err := ParseAnyLink(srvNode.Link())
	tbLazyF(t, err != nil, "ParseAnyLink(%q): %v", func() []any { return []any{srvNode.Link(), err} })
	tbFailIf(t, parsedSrvLink.Scheme != "mesh" || parsedSrvLink.MeshPeerID == nil || *parsedSrvLink.MeshPeerID != srvNode.PeerID() || parsedSrvLink.TailcatAddr != string(tcAddr), "unexpected parsed server link: %+v", parsedSrvLink)
	deadPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	tbMust(t, err)
	deadLANAddr := deadPC.LocalAddr().String()
	_ = deadPC.Close()
	sim5GLink := FormatMeshLinkWithOptions(srvNode.PeerID(), deadLANAddr, mesh.PeerLinkOptions{TailcatAddr: string(tcAddr)}) + "#token=5g-secret"
	dialA, closeA, err := ConnectMesh(ctx, sim5GLink, MeshTransportOptions{ListenAddr: "127.0.0.1:0", DirectDialTimeout: 250 * time.Millisecond})
	tbFailIf(t, err != nil, "ConnectMesh 5G fallback: %v", err)
	defer func() { _ = closeA() }()
	cliA := &http.Client{Transport: &http.Transport{DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dialA(dctx) }}}
	defer cliA.CloseIdleConnections()
	respA, err := cliA.Get("http://mesh.local/status")
	tbFailIf(t, err != nil, "HTTP GET via 5G Tailcat fallback: %v", err)
	bodyA, _ := io.ReadAll(respA.Body)
	_ = respA.Body.Close()
	tbFailIf(t, respA.StatusCode != http.StatusOK || string(bodyA) != "tailcat-mesh-http-ok:"+string(ClassTailcat), "5G fallback HTTP response = (%d, %q), want (200, tailcat-mesh-http-ok:%s)", respA.StatusCode, string(bodyA), ClassTailcat)
	connected := srvNode.ConnectedPeers()
	tbFailNowIf(t, len(connected) == 0, "expected connected peer on server after Tailcat mesh dial")
	srvSec, ok := srvNode.PeerSecurityInfo(connected[0])
	tbFailIf(t, !ok || !srvSec.PostQuantumKEX || srvSec.CurveID != tls.X25519MLKEM768 || !srvSec.HybridPQAuth, "server PeerSecurityInfo over Tailcat unexpected: ok=%v info=%+v", ok, srvSec)
	cliNodeB, err := mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "NewNode client B: %v", err)
	defer func() { _ = cliNodeB.Close() }()
	pureTCLink := FormatMeshLinkWithOptions(srvNode.PeerID(), "", mesh.PeerLinkOptions{TailcatAddr: string(tcAddr)})
	dialB, closeB, err := ConnectMesh(ctx, pureTCLink, MeshTransportOptions{Node: cliNodeB, OwnsNode: false, StreamKind: mesh.StreamHTTP})
	tbFailIf(t, err != nil, "ConnectMesh pure tailcat link: %v", err)
	defer func() { _ = closeB() }()
	cliB := &http.Client{Transport: &http.Transport{DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) { return dialB(dctx) }}}
	defer cliB.CloseIdleConnections()
	respB, err := cliB.Get("http://mesh.local/direct-tailcat")
	tbFailIf(t, err != nil, "HTTP GET via pure tailcat link: %v", err)
	bodyB, _ := io.ReadAll(respB.Body)
	_ = respB.Body.Close()
	tbFailIf(t, respB.StatusCode != http.StatusOK || string(bodyB) != "tailcat-mesh-http-ok:"+string(ClassTailcat), "pure tailcat HTTP response = (%d, %q)", respB.StatusCode, string(bodyB))
	tbMustf(t, tbDrop1(cliNodeB.Ping(ctx, srvNode.PeerID())), "Ping over Tailcat UDP: %v")
	cliSec, ok := cliNodeB.PeerSecurityInfo(srvNode.PeerID())
	tbFailIf(t, !ok || !cliSec.PostQuantumKEX || cliSec.CurveID != tls.X25519MLKEM768 || !cliSec.HybridPQAuth || cliSec.PQAlgorithm != mesh.PQSignatureAlgorithm, "client PeerSecurityInfo over Tailcat unexpected: ok=%v info=%+v", ok, cliSec)
	qconn, err := cliNodeB.DialPeer(ctx, srvNode.PeerID())
	tbFailIf(t, err != nil, "DialPeer B: %v", err)
	tbLazyF(t, qconn.RemoteAddr().Network() != "mesh-"+TailcatClientUnderlayName, "qconn.RemoteAddr().Network() = %q, want mesh-%s", func() []any { return []any{qconn.RemoteAddr().Network(), TailcatClientUnderlayName} })
	if gotClass := ClassifyMeshRemoteAddr(qconn.RemoteAddr()); gotClass != ClassTailcat {
		t.Fatalf("ClassifyMeshRemoteAddr = %q, want %q", gotClass, ClassTailcat)
	}
	if nodeClass := ClassifyMeshRemoteAddrOnNode(cliNodeB, qconn.RemoteAddr()); nodeClass == ClassWANP2P {
		info, ok := cliNodeB.MagicConn().InspectUnderlayPath(qconn.RemoteAddr())
		t.Fatalf("ClassifyMeshRemoteAddrOnNode over local DERP/Tailcat = %q (info=%+v ok=%v), must not misclassify as wan_p2p", nodeClass, info, ok)
	}
	wantFrame := bytes.Repeat([]byte("TAILCAT-PQC-QUIC-FRAME-"), 200)
	tbMustf(t, cliNodeB.SendVideoNALU(ctx, srvNode.PeerID(), 2, 99, true, wantFrame), "SendVideoNALU over Tailcat UDP: %v")
	select {
	case got := <-videoCh:
		tbLazyF(t, got.slot != 2 || got.frameID != 99 || !got.keyframe || !bytes.Equal(got.data, wantFrame), "reassembled video frame mismatch: slot=%d id=%d kf=%v len=%d (want len=%d)", func() []any { return []any{got.slot, got.frameID, got.keyframe, len(got.data), len(wantFrame)} })
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for reassembled 4.6KB video NALU over Tailcat UDP")
	}
	tcCli := &tailcat.Client{Server: tcAddr, Logf: logger.Discard}
	defer func() { _ = tcCli.Close() }()
	tcpConn, err := tcCli.DialTCPPort(ctx, Port)
	tbFailIf(t, err != nil, "DialTCPPort(%d) alongside Mesh UDP: %v", Port, err)
	defer func() { _ = tcpConn.Close() }()
	tcpBody, err := io.ReadAll(tcpConn)
	tbFailIf(t, err != nil, "read TCP port %d: %v", Port, err)
	tbFailIf(t, string(tcpBody) != "tcp-ok", "TCP port %d body = %q, want tcp-ok", Port, string(tcpBody))
}

type fakeTailcatPacketConn struct {
	net.Conn
}

func (f fakeTailcatPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	n, err := f.Conn.Read(p)
	return n, f.Conn.RemoteAddr(), err
}

func (f fakeTailcatPacketConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	return f.Conn.Write(p)
}

func TestTailcatClientUnderlayDialFlowUsesFullBudgetWithoutSplitRetry(t *testing.T) {
	pk := tailcat.NewPrivateKey()
	tcAddr := pk.Public.Addr()

	u := newTailcatClientUnderlay().(*tailcatClientUnderlay)
	defer func() { _ = u.Close() }()

	parentCtx, parentCancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer parentCancel()
	parentDL, _ := parentCtx.Deadline()

	var attempts int
	var gotDL time.Time
	c1, c2 := net.Pipe()
	defer func() { _ = c2.Close() }()

	u.dialFlowFn = func(dctx context.Context, cli *tailcat.Client, gotAddr tailcat.Addr, gotPort uint16) (*tailcat.Client, tailcat.ConnPacketConn, error) {
		attempts++
		tbFailIf(t, cli != nil, "expected cold dial on first attempt")
		tbFailIf(t, gotAddr != tcAddr || gotPort != MeshTailcatUDPPort, "unexpected dial args: %v %d", gotAddr, gotPort)
		gotDL, _ = dctx.Deadline()
		// Simulate a dial completing just past the old 4s split cap without burning 4s wall time.
		return nil, fakeTailcatPacketConn{Conn: c1}, nil
	}

	addr, err := u.DialFlow(parentCtx, tcAddr, MeshTailcatUDPPort)
	tbFailIf(t, err != nil, "DialFlow expected success, got: %v", err)
	tbFailIf(t, attempts != 1, "DialFlow attempts = %d, want 1 (no 4s split retry)", attempts)
	tbFailIf(t, addr.Underlay != TailcatClientUnderlayName || addr.Key == "", "unexpected underlay addr: %+v", addr)
	tbFailIf(t, gotDL.Before(parentDL.Add(-100*time.Millisecond)), "dial deadline %v should preserve full parent deadline %v", gotDL, parentDL)
	u.Release(addr)
}

func TestTailcatClientUnderlayDialFlowReusesWarmClientAndEvictsOnError(t *testing.T) {
	pk := tailcat.NewPrivateKey()
	tcAddr := pk.Public.Addr()

	u := newTailcatClientUnderlay().(*tailcatClientUnderlay)
	defer func() { _ = u.Close() }()

	warm1 := &tailcat.Client{Server: tcAddr}
	warm2 := &tailcat.Client{Server: tcAddr}
	var seen []*tailcat.Client
	var pipes []net.Conn
	defer func() {
		for _, p := range pipes {
			_ = p.Close()
		}
	}()

	call := 0
	u.dialFlowFn = func(_ context.Context, cli *tailcat.Client, _ tailcat.Addr, _ uint16) (*tailcat.Client, tailcat.ConnPacketConn, error) {
		call++
		seen = append(seen, cli)
		switch call {
		case 1:
			c1, c2 := net.Pipe()
			pipes = append(pipes, c2)
			return warm1, fakeTailcatPacketConn{Conn: c1}, nil
		case 2:
			c1, c2 := net.Pipe()
			pipes = append(pipes, c2)
			return cli, fakeTailcatPacketConn{Conn: c1}, nil
		case 3:
			return cli, nil, context.DeadlineExceeded
		default:
			c1, c2 := net.Pipe()
			pipes = append(pipes, c2)
			return warm2, fakeTailcatPacketConn{Conn: c1}, nil
		}
	}

	// 1st dial: cold -> stores warm1.
	a1, err := u.DialFlow(context.Background(), tcAddr, MeshTailcatUDPPort)
	tbFailIf(t, err != nil, "1st DialFlow failed: %v", err)
	tbFailIf(t, seen[0] != nil, "1st dial must be cold (nil client)")

	// 2nd dial: reuses warm1 even after releasing flow 1.
	u.Release(a1)
	a2, err := u.DialFlow(context.Background(), tcAddr, MeshTailcatUDPPort)
	tbFailIf(t, err != nil, "2nd DialFlow failed: %v", err)
	tbFailIf(t, seen[1] != warm1, "2nd dial should reuse warm1 client")
	u.Release(a2)

	// 3rd dial: fails with timeout -> evicts warm1.
	_, err = u.DialFlow(context.Background(), tcAddr, MeshTailcatUDPPort)
	tbFailIf(t, err == nil, "3rd DialFlow expected error")
	tbFailIf(t, seen[2] != warm1, "3rd dial should attempt warm1 before eviction")

	// 4th dial: must be cold again (warm1 evicted) -> stores warm2.
	a4, err := u.DialFlow(context.Background(), tcAddr, MeshTailcatUDPPort)
	tbFailIf(t, err != nil, "4th DialFlow failed: %v", err)
	tbFailIf(t, seen[3] != nil, "4th dial should be cold after error eviction")
	u.Release(a4)
}

type noopPacketListener struct {
	closed chan struct{}
}

func (l *noopPacketListener) Accept() (net.Conn, error) {
	<-l.closed
	return nil, net.ErrClosed
}
func (l *noopPacketListener) Close() error {
	select {
	case <-l.closed:
	default:
		close(l.closed)
	}
	return nil
}
func (l *noopPacketListener) Addr() net.Addr { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4433} }

func TestTailcatUnderlayPathInspectionClassifiesDERPvsDirect(t *testing.T) {
	node, err := mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = node.Close() }()

	// Server underlay path inspection (e.g. mesh-tailcat-in://in-3).
	srvUnderlay := newTailcatServerUnderlay(nil, &noopPacketListener{closed: make(chan struct{})})
	c1, c2 := net.Pipe()
	defer func() { _ = c1.Close(); _ = c2.Close() }()
	srvUnderlay.mu.Lock()
	srvUnderlay.flows["in-3"] = &tailcatServerFlow{conn: c1}
	srvUnderlay.publishFlowsLocked()
	srvUnderlay.mu.Unlock()
	node.MagicConn().SetUnderlay(srvUnderlay)
	defer node.MagicConn().RemoveUnderlay(TailcatServerUnderlayName)

	inAddr := mesh.MeshPeerAddr{
		Peer:       mesh.PeerID{7, 8, 9},
		Underlying: mesh.UnderlayAddr{Underlay: TailcatServerUnderlayName, Key: "in-3"},
	}

	// Uninspected (no status yet): fail-safe to ClassTailcat, never ClassWANP2P.
	if got := ClassifyMeshRemoteAddrOnNode(node, inAddr); got != ClassTailcat {
		t.Fatalf("uninspected tailcat-in class = %q, want %q", got, ClassTailcat)
	}

	// Relayed via Tailcat Tokyo DERP (CurAddr empty, Relay="tok") -> ClassRelay.
	srvUnderlay.inspectStatusFn = func(net.Addr) (*ipnstate.PeerStatus, bool) {
		return &ipnstate.PeerStatus{Relay: "tok"}, true
	}
	if got := ClassifyMeshRemoteAddrOnNode(node, inAddr); got != ClassRelay {
		t.Fatalf("DERP-relayed tailcat-in class = %q, want %q", got, ClassRelay)
	}
	if info, ok := node.MagicConn().InspectUnderlayPath(inAddr); !ok || info.Kind != mesh.UnderlayPathRelay || info.RelayName != "derp-tok" {
		t.Fatalf("InspectUnderlayPath(DERP) = (%+v, %v), want relay derp-tok", info, ok)
	}

	// Direct LAN via Tailcat Disco -> ClassLAN.
	srvUnderlay.inspectStatusFn = func(net.Addr) (*ipnstate.PeerStatus, bool) {
		return &ipnstate.PeerStatus{CurAddr: "192.168.31.6:41641", Relay: "tok"}, true
	}
	if got := ClassifyMeshRemoteAddrOnNode(node, inAddr); got != ClassLAN {
		t.Fatalf("Disco LAN tailcat-in class = %q, want %q", got, ClassLAN)
	}

	// Direct public WAN via Tailcat Disco -> ClassWANP2P.
	srvUnderlay.inspectStatusFn = func(net.Addr) (*ipnstate.PeerStatus, bool) {
		return &ipnstate.PeerStatus{CurAddr: "203.0.113.9:41641", Relay: "tok"}, true
	}
	if got := ClassifyMeshRemoteAddrOnNode(node, inAddr); got != ClassWANP2P {
		t.Fatalf("Disco WAN tailcat-in class = %q, want %q", got, ClassWANP2P)
	}

	// Clash/Mihomo fake-IP TUN address (198.18.0.0/15) must never be misclassified as ClassWANP2P or ClassLAN.
	srvUnderlay.inspectStatusFn = func(net.Addr) (*ipnstate.PeerStatus, bool) {
		return &ipnstate.PeerStatus{CurAddr: "198.18.0.1:41641", Relay: "tok"}, true
	}
	if got := ClassifyMeshRemoteAddrOnNode(node, inAddr); got != ClassTailcat {
		t.Fatalf("Clash TUN tailcat-in class = %q, want %q", got, ClassTailcat)
	}

	// Client underlay path inspection (mesh-tailcat-out://out-1).
	cliUnderlay := newTailcatClientUnderlay().(*tailcatClientUnderlay)
	p1, p2 := net.Pipe()
	defer func() { _ = p1.Close(); _ = p2.Close() }()
	cliFlow := &tailcatClientFlow{conn: fakeTailcatPacketConn{Conn: p1}}
	cliFlow.setPathInfo(mesh.UnderlayPathInfo{Kind: mesh.UnderlayPathRelay, RelayName: "derp-tok"})
	cliUnderlay.mu.Lock()
	cliUnderlay.flows["out-1"] = cliFlow
	cliUnderlay.publishFlowsLocked()
	cliUnderlay.mu.Unlock()
	node.MagicConn().SetUnderlay(cliUnderlay)
	defer node.MagicConn().RemoveUnderlay(TailcatClientUnderlayName)

	outAddr := mesh.MeshPeerAddr{
		Peer:       mesh.PeerID{7, 8, 9},
		Underlying: mesh.UnderlayAddr{Underlay: TailcatClientUnderlayName, Key: "out-1"},
	}
	if got := ClassifyMeshRemoteAddrOnNode(node, outAddr); got != ClassRelay {
		t.Fatalf("initial DERP tailcat-out class = %q, want %q", got, ClassRelay)
	}

	// DiscoPing confirms DERP Tokyo with 260ms RTT -> stays ClassRelay.
	if info, ok := tailcatPathInfoFromDiscoPing(&ipnstate.PingResult{DERPRegionID: 8, DERPRegionCode: "tok", LatencySeconds: 0.26}); !ok {
		t.Fatal("expected DERP DiscoPing info")
	} else {
		cliFlow.setPathInfo(info)
	}
	if got := ClassifyMeshRemoteAddrOnNode(node, outAddr); got != ClassRelay {
		t.Fatalf("DERP DiscoPing tailcat-out class = %q, want %q", got, ClassRelay)
	}

	// DiscoPing confirms direct LAN endpoint -> ClassLAN.
	if info, ok := tailcatPathInfoFromDiscoPing(&ipnstate.PingResult{Endpoint: "192.168.31.86:41641", LatencySeconds: 0.006}); !ok {
		t.Fatal("expected direct LAN DiscoPing info")
	} else {
		cliFlow.setPathInfo(info)
	}
	if got := ClassifyMeshRemoteAddrOnNode(node, outAddr); got != ClassLAN {
		t.Fatalf("LAN DiscoPing tailcat-out class = %q, want %q", got, ClassLAN)
	}

	// DiscoPing confirms direct public WAN endpoint -> ClassWANP2P.
	if info, ok := tailcatPathInfoFromDiscoPing(&ipnstate.PingResult{Endpoint: "198.51.100.42:41641", LatencySeconds: 0.032}); !ok {
		t.Fatal("expected direct WAN DiscoPing info")
	} else {
		cliFlow.setPathInfo(info)
	}
	if got := ClassifyMeshRemoteAddrOnNode(node, outAddr); got != ClassWANP2P {
		t.Fatalf("WAN DiscoPing tailcat-out class = %q, want %q", got, ClassWANP2P)
	}
}
