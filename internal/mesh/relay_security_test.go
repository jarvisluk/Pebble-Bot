package mesh

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestNodeIsTrustedPeerAllowlistAndManifestRevokeEviction(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	srvID, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	trustedID, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	untrustedID, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	manifest := NewClusterManifest()
	srv, err := NewNode(NodeConfig{
		Identity:   srvID,
		ListenAddr: "127.0.0.1:0",
		Manifest:   manifest,
		IsTrustedPeer: func(p PeerID) bool {
			return p == trustedID.PeerID
		},
	})
	if err != nil {
		t.Fatalf("server node: %v", err)
	}
	defer func() { _ = srv.Close() }()

	untrusted, err := NewNode(NodeConfig{Identity: untrustedID, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("untrusted node: %v", err)
	}
	defer func() { _ = untrusted.Close() }()

	dialCtx, dialCancel := context.WithTimeout(ctx, 2*time.Second)
	defer dialCancel()
	if _, err := untrusted.DialAddr(dialCtx, srv.LocalAddr().String(), &srvID.PeerID); err == nil {
		// Even if TLS completed before server rejected, opening a stream/ping must fail.
		if _, perr := untrusted.Ping(dialCtx, srvID.PeerID); perr == nil {
			t.Fatal("expected untrusted peer to be rejected by IsTrustedPeer allowlist")
		}
	}

	trusted, err := NewNode(NodeConfig{Identity: trustedID, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("trusted node: %v", err)
	}
	defer func() { _ = trusted.Close() }()

	if _, err := trusted.DialAddr(ctx, srv.LocalAddr().String(), &srvID.PeerID); err != nil {
		t.Fatalf("trusted DialAddr: %v", err)
	}
	if _, err := trusted.Ping(ctx, srvID.PeerID); err != nil {
		t.Fatalf("trusted Ping before revoke: %v", err)
	}

	// Revoking via ClusterManifest must immediately evict the active connection on srv.
	manifest.Revoke(trustedID.PeerID)

	for _, p := range srv.ConnectedPeers() {
		if p == trustedID.PeerID {
			t.Fatal("expected revoked peer to be evicted from server ConnectedPeers immediately")
		}
	}

	postCtx, postCancel := context.WithTimeout(ctx, 2*time.Second)
	defer postCancel()
	if _, err := trusted.Ping(postCtx, srvID.PeerID); err == nil {
		t.Fatal("expected Ping to fail after ClusterManifest.Revoke")
	}
}

func TestWSSRelaySignedPeerAuthAntiHijackAndReplayRejection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	idA, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	idB, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	// 1. RequirePeerAuth=true rejects unsigned registration and accepts signed registration.
	strictSrv := NewWSSRelayServer(WSSRelayConfig{RequirePeerAuth: true, PingInterval: 5 * time.Second})
	defer func() { _ = strictSrv.Close() }()
	tsStrict := httptest.NewServer(strictSrv.Handler())
	defer tsStrict.Close()

	if _, err := NewWSSRelayClient(ctx, idA.PeerID, tsStrict.URL, WSSRelayClientOptions{}); err == nil {
		t.Fatal("expected unsigned WSS client to be rejected when RequirePeerAuth=true")
	}
	cliA, err := NewWSSRelayClient(ctx, idA.PeerID, tsStrict.URL, WSSRelayClientOptions{Identity: idA})
	if err != nil {
		t.Fatalf("signed cliA failed: %v", err)
	}
	defer func() { _ = cliA.Close() }()

	cliB, err := NewWSSRelayClient(ctx, idB.PeerID, tsStrict.URL, WSSRelayClientOptions{Identity: idB})
	if err != nil {
		t.Fatalf("signed cliB failed: %v", err)
	}
	defer func() { _ = cliB.Close() }()

	if err := cliA.Send(ctx, idB.PeerID, []byte("signed-wss-ok")); err != nil {
		t.Fatalf("cliA Send: %v", err)
	}
	src, payload, err := cliB.Receive(ctx)
	if err != nil || src != idA.PeerID || string(payload) != "signed-wss-ok" {
		t.Fatalf("cliB Receive = (%s, %q, %v)", src, string(payload), err)
	}

	// 2. Replaying a captured signed WSS registration frame must be rejected.
	normURL, err := NormalizeWSSRelayURL(tsStrict.URL)
	if err != nil {
		t.Fatal(err)
	}
	capturedFrame, err := buildSignedRelayRegisterFrame(idA.PeerID, idA.PrivateKey, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ws1, _, err := websocket.Dial(ctx, normURL, nil)
	if err != nil {
		t.Fatalf("dial ws1: %v", err)
	}
	if err := ws1.Write(ctx, websocket.MessageBinary, capturedFrame); err != nil {
		t.Fatalf("write ws1: %v", err)
	}
	if _, ack, err := ws1.Read(ctx); err != nil || len(ack) < relayHeaderRegisterSize || ack[0] != relayTypeRegisterAck {
		t.Fatalf("expected ws1 register ack, got len=%d err=%v", len(ack), err)
	}
	defer func() { _ = ws1.CloseNow() }()

	ws2, _, err := websocket.Dial(ctx, normURL, nil)
	if err != nil {
		t.Fatalf("dial ws2: %v", err)
	}
	defer func() { _ = ws2.CloseNow() }()
	if err := ws2.Write(ctx, websocket.MessageBinary, capturedFrame); err != nil {
		t.Fatalf("write ws2 replay: %v", err)
	}
	if _, _, err := ws2.Read(ctx); err == nil {
		t.Fatal("expected replayed signed WSS registration frame to be rejected")
	}

	// 3. In compat mode (RequirePeerAuth=false), an unsigned attacker cannot supersede an authenticated peer slot.
	compatSrv := NewWSSRelayServer(WSSRelayConfig{PingInterval: 5 * time.Second})
	defer func() { _ = compatSrv.Close() }()
	tsCompat := httptest.NewServer(compatSrv.Handler())
	defer tsCompat.Close()

	authA, err := NewWSSRelayClient(ctx, idA.PeerID, tsCompat.URL, WSSRelayClientOptions{Identity: idA})
	if err != nil {
		t.Fatalf("compat signed authA: %v", err)
	}
	defer func() { _ = authA.Close() }()

	if _, err := NewWSSRelayClient(ctx, idA.PeerID, tsCompat.URL, WSSRelayClientOptions{}); err == nil {
		t.Fatal("expected unsigned attacker to be blocked from superseding authenticated peer slot")
	}
}

func TestUDPRelaySignedPeerAuthAntiHijackAndReplayCache(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	idA, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	idB, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	// 1. RequirePeerAuth=true + AuthToken requires Ed25519 signature + HMAC.
	srv, err := StartUDPRelayServerWithConfig(UDPRelayConfig{
		ListenAddr:      "127.0.0.1:0",
		AuthToken:       "udp-strict-secret",
		RequirePeerAuth: true,
	})
	if err != nil {
		t.Fatalf("start strict udp relay: %v", err)
	}
	defer func() { _ = srv.Close() }()

	unsignedCli, err := NewUDPRelayClientWithToken(idA.PeerID, srv.Addr().String(), "udp-strict-secret")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unsignedCli.Close() }()
	shortCtx, shortCancel := context.WithTimeout(ctx, 200*time.Millisecond)
	if err := unsignedCli.WaitRegistered(shortCtx); err == nil {
		t.Fatal("expected unsigned UDP registration to fail when RequirePeerAuth=true")
	}
	shortCancel()

	signedA, err := NewUDPRelayClientWithIdentity(idA, srv.Addr().String(), "udp-strict-secret")
	if err != nil {
		t.Fatalf("signedA: %v", err)
	}
	defer func() { _ = signedA.Close() }()
	if err := signedA.WaitRegistered(ctx); err != nil {
		t.Fatalf("signedA WaitRegistered: %v", err)
	}

	signedB, err := NewUDPRelayClientWithIdentity(idB, srv.Addr().String(), "udp-strict-secret")
	if err != nil {
		t.Fatalf("signedB: %v", err)
	}
	defer func() { _ = signedB.Close() }()
	if err := signedB.WaitRegistered(ctx); err != nil {
		t.Fatalf("signedB WaitRegistered: %v", err)
	}

	if err := signedA.Send(ctx, idB.PeerID, []byte("udp-signed-ok")); err != nil {
		t.Fatalf("signedA Send: %v", err)
	}
	src, got, err := signedB.Receive(ctx)
	if err != nil || src != idA.PeerID || !bytes.Equal(got, []byte("udp-signed-ok")) {
		t.Fatalf("signedB Receive = (%s, %q, %v)", src, string(got), err)
	}

	// 2. Replaying an identical captured relayTypeForwardAuth packet within the 60s window must be blocked.
	rawPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rawPC.Close() }()

	// Register a fresh compat server with AuthToken to test raw forward replay cleanly.
	replaySrv, err := StartUDPRelayServerWithConfig(UDPRelayConfig{
		ListenAddr: "127.0.0.1:0",
		AuthToken:  "replay-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = replaySrv.Close() }()

	rA, err := NewUDPRelayClientWithIdentity(idA, replaySrv.Addr().String(), "replay-secret")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rA.Close() }()
	if err := rA.WaitRegistered(ctx); err != nil {
		t.Fatal(err)
	}
	rB, err := NewUDPRelayClientWithIdentity(idB, replaySrv.Addr().String(), "replay-secret")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rB.Close() }()
	if err := rB.WaitRegistered(ctx); err != nil {
		t.Fatal(err)
	}

	// Craft a valid relayTypeForwardAuth packet from idC -> idB and send it twice.
	idC, _ := GenerateIdentity()
	msgPayload := []byte("once-only-payload")
	headerEnd := relayHeaderForwardSize + relayAuthTimestampSize
	bodyEnd := headerEnd + len(msgPayload)
	pkt := make([]byte, bodyEnd+relayAuthTagSize)
	pkt[0] = relayTypeForwardAuth
	copy(pkt[1:33], idC.PeerID[:])
	copy(pkt[33:65], idB.PeerID[:])
	binary.BigEndian.PutUint64(pkt[relayHeaderForwardSize:headerEnd], uint64(time.Now().Unix()))
	copy(pkt[headerEnd:bodyEnd], msgPayload)
	copy(pkt[bodyEnd:], computeRelayAuthTag([]byte("replay-secret"), pkt[:bodyEnd]))

	if _, err := rawPC.WriteTo(pkt, replaySrv.Addr()); err != nil {
		t.Fatal(err)
	}
	gotSrc, gotPayload, err := rB.Receive(ctx)
	if err != nil || gotSrc != idC.PeerID || !bytes.Equal(gotPayload, msgPayload) {
		t.Fatalf("first forward delivery failed: src=%s payload=%q err=%v", gotSrc, string(gotPayload), err)
	}
	authFailsBefore := replaySrv.Stats().AuthFailures
	if _, err := rawPC.WriteTo(pkt, replaySrv.Addr()); err != nil {
		t.Fatal(err)
	}
	// Wait via channel timeout for replay failure counter to increment (no flaky sleep).
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for replaySrv.Stats().AuthFailures <= authFailsBefore {
		select {
		case <-deadline:
			t.Fatalf("expected replayed UDP forward packet to increment AuthFailures, stats=%+v", replaySrv.Stats())
		case <-tick.C:
		}
	}
}
