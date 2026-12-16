package mesh

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

type delayedPacket struct {
	data   []byte
	addr   net.Addr
	sendAt time.Time
}

// delayedPacketConn injects a fixed one-way write delay with strict FIFO ordering
// to simulate WAN/LTE RTT without artificial packet reordering.
type delayedPacketConn struct {
	net.PacketConn
	oneWayDelay time.Duration
	ch          chan delayedPacket
	done        chan struct{}
	closeOnce   sync.Once
	wg          sync.WaitGroup
}

func newDelayedPacketConn(pc net.PacketConn, oneWayDelay time.Duration) *delayedPacketConn {
	d := &delayedPacketConn{
		PacketConn:  pc,
		oneWayDelay: oneWayDelay,
		ch:          make(chan delayedPacket, 256),
		done:        make(chan struct{}),
	}
	d.wg.Add(1)
	go d.flushLoop()
	return d
}

func (d *delayedPacketConn) flushLoop() {
	defer d.wg.Done()
	for {
		select {
		case <-d.done:
			return
		case pkt := <-d.ch:
			if wait := time.Until(pkt.sendAt); wait > 0 {
				t := time.NewTimer(wait)
				select {
				case <-t.C:
				case <-d.done:
					t.Stop()
					return
				}
			}
			_, _ = d.PacketConn.WriteTo(pkt.data, pkt.addr)
		}
	}
}

func (d *delayedPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if d.oneWayDelay <= 0 {
		return d.PacketConn.WriteTo(p, addr)
	}
	cp := make([]byte, len(p))
	copy(cp, p)
	select {
	case d.ch <- delayedPacket{data: cp, addr: addr, sendAt: time.Now().Add(d.oneWayDelay)}:
		return len(p), nil
	case <-d.done:
		return 0, net.ErrClosed
	}
}

func (d *delayedPacketConn) Close() error {
	var err error
	d.closeOnce.Do(func() {
		close(d.done)
		err = d.PacketConn.Close()
		d.wg.Wait()
	})
	return err
}

func TestPQCPipelinedHTTPCompletesInTwoRTTs(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 40ms one-way => 80ms RTT.
	// Sequential PQC + HTTP requires 3 RTTs (>= 240ms).
	// Pipelined PQC + HTTP requires 2 RTTs (~160ms).
	const oneWay = 40 * time.Millisecond

	srvRawPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	tbMust(t, err)
	srvPC := newDelayedPacketConn(srvRawPC, oneWay)

	cliRawPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	tbMust(t, err)
	cliPC := newDelayedPacketConn(cliRawPC, oneWay)

	srv, err := NewNode(NodeConfig{PacketConn: srvPC})
	tbMust(t, err)
	defer func() { _ = srv.Close() }()

	var httpHandled atomic.Int32
	srv.HandleStream(StreamHTTP, func(_ context.Context, _ PeerID, st io.ReadWriteCloser) {
		httpHandled.Add(1)
		buf := make([]byte, 64)
		n, rerr := st.Read(buf)
		if rerr != nil && n == 0 {
			return
		}
		_, _ = st.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nOK"))
	})

	cli, err := NewNode(NodeConfig{PacketConn: cliPC})
	tbMust(t, err)
	defer func() { _ = cli.Close() }()

	cli.AddPeer(srv.PeerID(), srv.LocalAddr().String())

	start := time.Now()
	st, err := cli.OpenStream(ctx, srv.PeerID(), StreamHTTP)
	tbMust(t, err)
	defer func() { _ = st.Close() }()

	_, err = io.WriteString(st, "POST /api/mesh/join HTTP/1.1\r\n\r\n")
	tbMust(t, err)

	resp, err := io.ReadAll(st)
	tbMust(t, err)
	elapsed := time.Since(start)

	if !strings.Contains(string(resp), "200 OK") {
		t.Fatalf("unexpected HTTP response: %q", string(resp))
	}
	if httpHandled.Load() != 1 {
		t.Fatalf("httpHandled = %d, want 1", httpHandled.Load())
	}
	if elapsed >= 230*time.Millisecond {
		t.Fatalf("pipelined cold dial + HTTP took %v on 80ms RTT (expected < 230ms for 2 RTTs, not 3 RTTs)", elapsed)
	}
	cliSec, ok := cli.PeerSecurityInfo(srv.PeerID())
	if !ok || !cliSec.HybridPQAuth || !cliSec.PostQuantumKEX {
		t.Fatalf("expected verified client PQC security info after pipelined read, got ok=%v info=%+v", ok, cliSec)
	}
}

func TestServerHoldsPipelinedHTTPStreamUntilPQCVerified(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	srv, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = srv.Close() }()

	var handlerRan atomic.Bool
	srv.HandleStream(StreamHTTP, func(_ context.Context, _ PeerID, st io.ReadWriteCloser) {
		handlerRan.Store(true)
		buf := make([]byte, 64)
		_, _ = st.Read(buf)
		_, _ = io.WriteString(st, "HTTP/1.1 200 OK\r\n\r\nJOINED")
	})

	cliID, err := GenerateIdentity()
	tbMust(t, err)
	srvPID := srv.PeerID()
	cliTLS, err := ClientTLSConfig(TLSOptions{Identity: cliID, ExpectedPeer: &srvPID, ALPN: []string{ALPNProtocol}})
	tbMust(t, err)

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	tbMust(t, err)
	defer func() { _ = pc.Close() }()
	tr := &quic.Transport{Conn: pc}
	defer func() { _ = tr.Close() }()

	raddr, err := net.ResolveUDPAddr("udp", srv.LocalAddr().String())
	tbMust(t, err)
	conn, err := tr.Dial(ctx, raddr, cliTLS, DefaultQUICConfig())
	tbMust(t, err)
	defer func() { _ = conn.CloseWithError(0, "cleanup") }()

	// Open StreamHTTP BEFORE StreamPQCAuth arrives on the server!
	httpSt, err := conn.OpenStreamSync(ctx)
	tbMust(t, err)
	_, err = httpSt.Write(append([]byte{byte(StreamHTTP)}, []byte("POST /api/mesh/join\r\n")...))
	tbMust(t, err)

	// Give server time to accept StreamHTTP — handler MUST NOT execute yet.
	time.Sleep(50 * time.Millisecond)
	if handlerRan.Load() {
		t.Fatal("server executed StreamHTTP handler before StreamPQCAuth completed")
	}

	// Now send valid StreamPQCAuth.
	tlsState := conn.ConnectionState().TLS
	ekm, err := tlsState.ExportKeyingMaterial(pqcEKMLabel, nil, 32)
	tbMust(t, err)
	cliMsg, err := buildPQCAttestMessage(cliID, "client", ekm, srvPID)
	tbMust(t, err)
	pqcSt, err := conn.OpenStreamSync(ctx)
	tbMust(t, err)
	tbMust(t, writePQCStreamAttestMessage(pqcSt, StreamPQCAuth, cliMsg))
	tbMust(t, pqcSt.Close())

	// Read server attestation and verify it.
	srvMsg, err := readPQCAttestMessage(pqcSt)
	tbMust(t, err)
	_, err = verifyPQCAttestMessage(srvMsg, "server", ekm, srvPID, cliID.PeerID)
	tbMust(t, err)

	// Pipelined StreamHTTP should now immediately deliver its response.
	_ = httpSt.SetReadDeadline(time.Now().Add(2 * time.Second))
	body, err := io.ReadAll(httpSt)
	tbMust(t, err)
	if !strings.Contains(string(body), "JOINED") {
		t.Fatalf("unexpected pipelined HTTP response: %q", string(body))
	}
}

func TestTamperedClientPQCBlocksPipelinedHTTPOnServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	srv, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = srv.Close() }()

	var handlerCalls atomic.Int32
	srv.HandleStream(StreamHTTP, func(_ context.Context, _ PeerID, st io.ReadWriteCloser) {
		handlerCalls.Add(1)
		_, _ = io.WriteString(st, "SECRET")
	})

	cliID, err := GenerateIdentity()
	tbMust(t, err)
	srvPID := srv.PeerID()
	cliTLS, err := ClientTLSConfig(TLSOptions{Identity: cliID, ExpectedPeer: &srvPID, ALPN: []string{ALPNProtocol}})
	tbMust(t, err)

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	tbMust(t, err)
	defer func() { _ = pc.Close() }()
	tr := &quic.Transport{Conn: pc}
	defer func() { _ = tr.Close() }()

	raddr, err := net.ResolveUDPAddr("udp", srv.LocalAddr().String())
	tbMust(t, err)
	conn, err := tr.Dial(ctx, raddr, cliTLS, DefaultQUICConfig())
	tbMust(t, err)
	defer func() { _ = conn.CloseWithError(0, "cleanup") }()

	// Pipeline StreamHTTP alongside a tampered StreamPQCAuth.
	httpSt, err := conn.OpenStreamSync(ctx)
	tbMust(t, err)
	_, _ = httpSt.Write(append([]byte{byte(StreamHTTP)}, []byte("GET /secret\r\n")...))

	tlsState := conn.ConnectionState().TLS
	ekm, err := tlsState.ExportKeyingMaterial(pqcEKMLabel, nil, 32)
	tbMust(t, err)
	badMsg, err := buildPQCAttestMessage(cliID, "client", ekm, srvPID)
	tbMust(t, err)
	badMsg.Signature[0] ^= 0xff // tamper ML-DSA-65 signature

	pqcSt, err := conn.OpenStreamSync(ctx)
	tbMust(t, err)
	tbMust(t, writePQCStreamAttestMessage(pqcSt, StreamPQCAuth, badMsg))
	_ = pqcSt.Close()

	_ = httpSt.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	n, rerr := httpSt.Read(buf)
	if rerr == nil || n > 0 {
		t.Fatalf("expected pipelined StreamHTTP to fail on tampered client PQC, got n=%d err=%v body=%q", n, rerr, string(buf[:n]))
	}
	if handlerCalls.Load() != 0 {
		t.Fatalf("server executed StreamHTTP handler %d times despite tampered PQC", handlerCalls.Load())
	}
}

func TestTamperedServerPQCBlocksPipelinedHTTPResponseOnClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Build a rogue raw QUIC server with valid Ed25519 TLS cert that immediately
	// writes an HTTP response on StreamHTTP while sending a tampered ML-DSA-65
	// attestation on StreamPQCAuth.
	rogueSrvID, err := GenerateIdentity()
	tbMust(t, err)
	srvTLS, err := ServerTLSConfig(TLSOptions{Identity: rogueSrvID, ALPN: []string{ALPNProtocol}})
	tbMust(t, err)

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	tbMust(t, err)
	defer func() { _ = pc.Close() }()
	tr := &quic.Transport{Conn: pc}
	defer func() { _ = tr.Close() }()
	ln, err := tr.Listen(srvTLS, DefaultQUICConfig())
	tbMust(t, err)
	defer func() { _ = ln.Close() }()

	go func() {
		conn, aerr := ln.Accept(ctx)
		if aerr != nil {
			return
		}
		defer func() { _ = conn.CloseWithError(0, "done") }()
		srvTLSState := conn.ConnectionState().TLS
		cliPID, _ := PeerIDFromTLSState(srvTLSState)
		ekm, _ := srvTLSState.ExportKeyingMaterial(pqcEKMLabel, nil, 32)
		for i := 0; i < 2; i++ {
			st, serr := conn.AcceptStream(ctx)
			if serr != nil {
				return
			}
			go func(s *quic.Stream) {
				var hdr [1]byte
				if _, rerr := io.ReadFull(s, hdr[:]); rerr != nil {
					return
				}
				switch StreamKind(hdr[0]) {
				case StreamHTTP:
					// Immediately write fake response before PQC finishes!
					_, _ = io.WriteString(s, "HTTP/1.1 200 OK\r\n\r\nUNTRUSTED-DATA")
					_ = s.Close()
				case StreamPQCAuth:
					_, _ = readPQCAttestMessage(s)
					// Slight delay so HTTP response bytes arrive first on the wire.
					time.Sleep(25 * time.Millisecond)
					badSrvMsg, _ := buildPQCAttestMessage(rogueSrvID, "server", ekm, cliPID)
					badSrvMsg.Signature[0] ^= 0xff // tamper server ML-DSA-65 signature
					_ = writePQCAttestMessage(s, badSrvMsg)
					_ = s.Close()
				}
			}(st)
		}
		<-conn.Context().Done()
	}()

	cli, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = cli.Close() }()

	cli.AddPeer(rogueSrvID.PeerID, pc.LocalAddr().String())
	st, err := cli.OpenStream(ctx, rogueSrvID.PeerID, StreamHTTP)
	tbMust(t, err)
	defer func() { _ = st.Close() }()

	_, err = io.WriteString(st, "GET /api/bootstrap HTTP/1.1\r\n\r\n")
	tbMust(t, err)

	buf := make([]byte, 128)
	n, rerr := st.Read(buf)
	if !errors.Is(rerr, ErrPQCAuthFailed) {
		t.Fatalf("client Read err = %v (n=%d, data=%q), want ErrPQCAuthFailed", rerr, n, string(buf[:n]))
	}
	if n != 0 {
		t.Fatalf("client Read delivered %d untrusted bytes (%q) despite tampered server PQC", n, string(buf[:n]))
	}
}

func TestTLSSessionResumptionPreservesPeerIDPQCAndRevocation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	srvManifest := NewClusterManifest()
	srv, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0", Manifest: srvManifest})
	tbMust(t, err)
	defer func() { _ = srv.Close() }()

	srv.HandleStream(StreamHTTP, func(_ context.Context, _ PeerID, st io.ReadWriteCloser) {
		buf := make([]byte, 64)
		_, _ = st.Read(buf)
		_, _ = io.WriteString(st, "HTTP/1.1 200 OK\r\n\r\nRESUMED-OK")
	})

	cliID, err := GenerateIdentity()
	tbMust(t, err)
	cliManifest := NewClusterManifest()
	cli, err := NewNode(NodeConfig{Identity: cliID, ListenAddr: "127.0.0.1:0", Manifest: cliManifest})
	tbMust(t, err)
	defer func() { _ = cli.Close() }()

	cli.AddPeer(srv.PeerID(), srv.LocalAddr().String())

	// 1. Cold dial: full TLS 1.3 handshake + pipelined PQC + HTTP.
	conn1, err := cli.DialPeer(ctx, srv.PeerID())
	tbMust(t, err)
	if conn1.ConnectionState().TLS.DidResume {
		t.Fatal("expected cold dial DidResume == false")
	}
	tbMust(t, cli.WaitPeerPQC(ctx, srv.PeerID()))
	tbMustf(t, tbDrop1(cli.Ping(ctx, srv.PeerID())), "Ping #1: %v")

	// Allow NewSessionTicket post-handshake message to arrive and populate cache.
	time.Sleep(50 * time.Millisecond)

	// 2. Disconnect and reconnect with the SAME node: must resume TLS 1.3 session!
	cli.DisconnectPeer(srv.PeerID())
	conn2, err := cli.DialPeer(ctx, srv.PeerID())
	tbMust(t, err)
	tlsState2 := conn2.ConnectionState().TLS
	if !tlsState2.DidResume {
		t.Fatal("expected reconnect DidResume == true with ClientSessionCache")
	}
	gotPID, err := PeerIDFromTLSState(tlsState2)
	tbMust(t, err)
	if gotPID != srv.PeerID() {
		t.Fatalf("resumed PeerIDFromTLSState = %s, want %s", gotPID, srv.PeerID())
	}
	if err := VerifyPostQuantumTLSState(tlsState2); err != nil {
		t.Fatalf("resumed VerifyPostQuantumTLSState: %v", err)
	}
	// Verify pipelined PQC (EKM on resumed session) + StreamHTTP works!
	st, err := cli.OpenStream(ctx, srv.PeerID(), StreamHTTP)
	tbMust(t, err)
	_, err = io.WriteString(st, "GET /reconnect\r\n")
	tbMust(t, err)
	body, err := io.ReadAll(st)
	_ = st.Close()
	tbMust(t, err)
	if !strings.Contains(string(body), "RESUMED-OK") {
		t.Fatalf("unexpected resumed HTTP response: %q", string(body))
	}

	// 3. Cross-Node reconnect sharing the same Identity (simulating libbothub reconnect).
	cli2, err := NewNode(NodeConfig{Identity: cliID, ListenAddr: "127.0.0.1:0"})
	tbMust(t, err)
	defer func() { _ = cli2.Close() }()
	cli2.AddPeer(srv.PeerID(), srv.LocalAddr().String())
	conn3, err := cli2.DialPeer(ctx, srv.PeerID())
	tbMust(t, err)
	if !conn3.ConnectionState().TLS.DidResume {
		t.Fatal("expected cross-Node reconnect sharing Identity to resume TLS 1.3 session")
	}
	tbMustf(t, tbDrop1(cli2.Ping(ctx, srv.PeerID())), "Ping #3 (cross-node resumed): %v")
	cli2.DisconnectPeer(srv.PeerID())

	// 4. Server revokes client while client still holds a cached TLS session ticket:
	// VerifyConnection MUST reject the resumed connection!
	cli.DisconnectPeer(srv.PeerID())
	srvManifest.Revoke(cliID.PeerID)
	rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
	defer rcancel()
	if _, err := cli.DialPeer(rctx, srv.PeerID()); err == nil {
		t.Fatal("expected server to reject revoked client even with cached TLS session ticket")
	}
	srvManifest.Unrevoke(cliID.PeerID)

	// 5. Client revokes server while holding a cached TLS session ticket:
	// Client MUST reject with ErrPeerRevoked!
	cliManifest.Revoke(srv.PeerID())
	if _, err := cli.DialPeer(ctx, srv.PeerID()); !errors.Is(err, ErrPeerRevoked) {
		t.Fatalf("expected ErrPeerRevoked when client revokes server, got %v", err)
	}
}
