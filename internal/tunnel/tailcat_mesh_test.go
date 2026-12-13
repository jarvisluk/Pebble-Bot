package tunnel

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"bot-hub/internal/mesh"
	"github.com/tailscale/tailcat"
	"go4.org/mem"
	"tailscale.com/derp"
	"tailscale.com/envknob"
	"tailscale.com/net/netcheck"
	"tailscale.com/net/stun/stuntest"
	"tailscale.com/syncs"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
	"tailscale.com/types/logger"
)

func TestMain(m *testing.M) {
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

	var (
		mu    sync.Mutex
		peers = make(map[[32]byte]*testDERPPeer)
		conns = make(map[net.Conn]struct{})
		wg    sync.WaitGroup
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/derp/probe", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/derp/latency-check", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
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
			resp := "HTTP/1.1 101 Switching Protocols\r\n" +
				"Upgrade: DERP\r\n" +
				"Connection: Upgrade\r\n" +
				fmt.Sprintf("Derp-Version: %d\r\n", derp.ProtocolVersion) +
				fmt.Sprintf("Derp-Public-Key: %s\r\n\r\n", srvPub.UntypedHexString())
			if _, err := io.WriteString(netConn, resp); err != nil {
				return
			}
		}

		br := brw.Reader
		bw := brw.Writer
		peer := &testDERPPeer{conn: netConn, bw: bw}

		serverKeyFrame := make([]byte, 0, len(derp.Magic)+len(srvPubRaw))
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
		if err == nil {
			err = bw.Flush()
		}
		peer.wmu.Unlock()
		if err != nil {
			return
		}

		mu.Lock()
		peers[cliPubRaw] = peer
		mu.Unlock()
		defer func() {
			mu.Lock()
			if peers[cliPubRaw] == peer {
				delete(peers, cliPubRaw)
			}
			mu.Unlock()
		}()

		var hdr [derp.FrameHeaderLen]byte
		for {
			if _, err := io.ReadFull(br, hdr[:]); err != nil {
				return
			}
			ftype := derp.FrameType(hdr[0])
			flen := binary.BigEndian.Uint32(hdr[1:5])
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

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	httpsrv := httptest.NewUnstartedServer(mux)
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

	return &tailcfg.DERPMap{
		Regions: map[tailcfg.DERPRegionID]*tailcfg.DERPRegion{
			1: {
				RegionID:   1,
				RegionCode: "test",
				Nodes: []*tailcfg.DERPNode{
					{
						Name:             "t1",
						RegionID:         1,
						HostName:         "127.0.0.1",
						IPv4:             "127.0.0.1",
						IPv6:             "none",
						STUNPort:         stunAddr.Port,
						DERPPort:         httpsrv.Listener.Addr().(*net.TCPAddr).Port,
						InsecureForTests: true,
						STUNTestIP:       "127.0.0.1",
					},
				},
			},
		},
	}
}

func TestMeshOverTailcatUDPUnderlayE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	dm := startTestDERPAndSTUN(t)
	reg := dm.Regions[1]
	if reg == nil {
		t.Fatal("missing test DERP region 1")
	}

	tcSrv := &tailcat.Server{Region: reg, Logf: logger.Discard}
	defer func() { _ = tcSrv.Close() }()

	tcpLn, err := tcSrv.Listen(ctx, "tcp", fmt.Sprintf(":%d", Port))
	if err != nil {
		t.Fatalf("tailcat tcp listen: %v", err)
	}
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
	if err != nil {
		t.Fatalf("NewNode server: %v", err)
	}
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
	if err != nil {
		t.Fatalf("Resolve tailcat addr: %v", err)
	}
	detach, err := AttachTailcatMeshUnderlay(ctx, tcSrv, string(tcAddr), srvNode)
	if err != nil {
		t.Fatalf("AttachTailcatMeshUnderlay: %v", err)
	}
	defer detach()

	srvTr, err := NewMeshTransport(MeshTransportOptions{
		Node:       srvNode,
		OwnsNode:   false,
		StreamKind: mesh.StreamHTTP,
	})
	if err != nil {
		t.Fatalf("NewMeshTransport server: %v", err)
	}
	defer func() { _ = srvTr.Close() }()

	httpLn, err := srvTr.Listen()
	if err != nil {
		t.Fatalf("MeshTransport.Listen: %v", err)
	}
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
			return WithPeerMeta(cctx, PeerMeta{
				Scheme:         "mesh",
				PeerID:         pid,
				PublicKey:      ed25519.PublicKey(pid[:]),
				TransportClass: ClassifyMeshRemoteAddr(c.RemoteAddr()),
			})
		},
	}
	go func() { _ = httpSrv.Serve(httpLn) }()
	defer func() { _ = httpSrv.Close() }()

	parsedSrvLink, err := ParseAnyLink(srvNode.Link())
	if err != nil {
		t.Fatalf("ParseAnyLink(%q): %v", srvNode.Link(), err)
	}
	if parsedSrvLink.Scheme != "mesh" || parsedSrvLink.MeshPeerID == nil || *parsedSrvLink.MeshPeerID != srvNode.PeerID() || parsedSrvLink.TailcatAddr != string(tcAddr) {
		t.Fatalf("unexpected parsed server link: %+v", parsedSrvLink)
	}

	deadPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadLANAddr := deadPC.LocalAddr().String()
	_ = deadPC.Close()

	sim5GLink := FormatMeshLinkWithOptions(srvNode.PeerID(), deadLANAddr, mesh.PeerLinkOptions{
		TailcatAddr: string(tcAddr),
	}) + "#token=5g-secret"

	dialA, closeA, err := ConnectMesh(ctx, sim5GLink, MeshTransportOptions{
		ListenAddr:        "127.0.0.1:0",
		DirectDialTimeout: 250 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("ConnectMesh 5G fallback: %v", err)
	}
	defer func() { _ = closeA() }()

	cliA := &http.Client{
		Transport: &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
				return dialA(dctx)
			},
		},
	}
	defer cliA.CloseIdleConnections()

	respA, err := cliA.Get("http://mesh.local/status")
	if err != nil {
		t.Fatalf("HTTP GET via 5G Tailcat fallback: %v", err)
	}
	bodyA, _ := io.ReadAll(respA.Body)
	_ = respA.Body.Close()
	if respA.StatusCode != http.StatusOK || string(bodyA) != "tailcat-mesh-http-ok:"+string(ClassWANP2P) {
		t.Fatalf("5G fallback HTTP response = (%d, %q), want (200, tailcat-mesh-http-ok:%s)", respA.StatusCode, string(bodyA), ClassWANP2P)
	}

	connected := srvNode.ConnectedPeers()
	if len(connected) == 0 {
		t.Fatal("expected connected peer on server after Tailcat mesh dial")
	}
	srvSec, ok := srvNode.PeerSecurityInfo(connected[0])
	if !ok || !srvSec.PostQuantumKEX || srvSec.CurveID != tls.X25519MLKEM768 || !srvSec.HybridPQAuth {
		t.Fatalf("server PeerSecurityInfo over Tailcat unexpected: ok=%v info=%+v", ok, srvSec)
	}

	cliNodeB, err := mesh.NewNode(mesh.NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewNode client B: %v", err)
	}
	defer func() { _ = cliNodeB.Close() }()

	pureTCLink := FormatMeshLinkWithOptions(srvNode.PeerID(), "", mesh.PeerLinkOptions{
		TailcatAddr: string(tcAddr),
	})
	dialB, closeB, err := ConnectMesh(ctx, pureTCLink, MeshTransportOptions{
		Node:       cliNodeB,
		OwnsNode:   false,
		StreamKind: mesh.StreamHTTP,
	})
	if err != nil {
		t.Fatalf("ConnectMesh pure tailcat link: %v", err)
	}
	defer func() { _ = closeB() }()

	cliB := &http.Client{
		Transport: &http.Transport{
			DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
				return dialB(dctx)
			},
		},
	}
	defer cliB.CloseIdleConnections()

	respB, err := cliB.Get("http://mesh.local/direct-tailcat")
	if err != nil {
		t.Fatalf("HTTP GET via pure tailcat link: %v", err)
	}
	bodyB, _ := io.ReadAll(respB.Body)
	_ = respB.Body.Close()
	if respB.StatusCode != http.StatusOK || string(bodyB) != "tailcat-mesh-http-ok:"+string(ClassWANP2P) {
		t.Fatalf("pure tailcat HTTP response = (%d, %q)", respB.StatusCode, string(bodyB))
	}

	if _, err := cliNodeB.Ping(ctx, srvNode.PeerID()); err != nil {
		t.Fatalf("Ping over Tailcat UDP: %v", err)
	}

	cliSec, ok := cliNodeB.PeerSecurityInfo(srvNode.PeerID())
	if !ok || !cliSec.PostQuantumKEX || cliSec.CurveID != tls.X25519MLKEM768 || !cliSec.HybridPQAuth || cliSec.PQAlgorithm != mesh.PQSignatureAlgorithm {
		t.Fatalf("client PeerSecurityInfo over Tailcat unexpected: ok=%v info=%+v", ok, cliSec)
	}

	qconn, err := cliNodeB.DialPeer(ctx, srvNode.PeerID())
	if err != nil {
		t.Fatalf("DialPeer B: %v", err)
	}
	if qconn.RemoteAddr().Network() != "mesh-"+TailcatClientUnderlayName {
		t.Fatalf("qconn.RemoteAddr().Network() = %q, want mesh-%s", qconn.RemoteAddr().Network(), TailcatClientUnderlayName)
	}
	if gotClass := ClassifyMeshRemoteAddr(qconn.RemoteAddr()); gotClass != ClassWANP2P {
		t.Fatalf("ClassifyMeshRemoteAddr = %q, want %q", gotClass, ClassWANP2P)
	}

	wantFrame := bytes.Repeat([]byte("TAILCAT-PQC-QUIC-FRAME-"), 200)
	if err := cliNodeB.SendVideoNALU(ctx, srvNode.PeerID(), 2, 99, true, wantFrame); err != nil {
		t.Fatalf("SendVideoNALU over Tailcat UDP: %v", err)
	}
	select {
	case got := <-videoCh:
		if got.slot != 2 || got.frameID != 99 || !got.keyframe || !bytes.Equal(got.data, wantFrame) {
			t.Fatalf("reassembled video frame mismatch: slot=%d id=%d kf=%v len=%d (want len=%d)", got.slot, got.frameID, got.keyframe, len(got.data), len(wantFrame))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for reassembled 4.6KB video NALU over Tailcat UDP")
	}

	tcCli := &tailcat.Client{Server: tcAddr, Logf: logger.Discard}
	defer func() { _ = tcCli.Close() }()
	tcpConn, err := tcCli.DialTCPPort(ctx, Port)
	if err != nil {
		t.Fatalf("DialTCPPort(%d) alongside Mesh UDP: %v", Port, err)
	}
	defer func() { _ = tcpConn.Close() }()
	tcpBody, err := io.ReadAll(tcpConn)
	if err != nil {
		t.Fatalf("read TCP port %d: %v", Port, err)
	}
	if string(tcpBody) != "tcp-ok" {
		t.Fatalf("TCP port %d body = %q, want tcp-ok", Port, string(tcpBody))
	}
}
