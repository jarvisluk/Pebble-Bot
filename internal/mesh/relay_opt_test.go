package mesh

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestWSSRelayBatchCoalescingAndLegacyCompat(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	idA, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	idLegacy, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	srv := NewWSSRelayServer(WSSRelayConfig{PingInterval: 10 * time.Second})
	defer func() { _ = srv.Close() }()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Modern batch-v1 client A
	cliA, err := NewWSSRelayClient(ctx, idA.PeerID, ts.URL, WSSRelayClientOptions{Identity: idA})
	if err != nil {
		t.Fatalf("cliA: %v", err)
	}
	defer func() { _ = cliA.Close() }()

	// Legacy raw WebSocket client WITHOUT X-Pebble-Relay-Caps header
	normURL, err := NormalizeWSSRelayURL(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	wsLegacy, _, err := websocket.Dial(ctx, normURL, nil)
	if err != nil {
		t.Fatalf("dial legacy ws: %v", err)
	}
	defer func() { _ = wsLegacy.CloseNow() }()

	var reg [relayHeaderRegisterSize]byte
	reg[0] = relayTypeRegister
	copy(reg[1:33], idLegacy.PeerID[:])
	if err := wsLegacy.Write(ctx, websocket.MessageBinary, reg[:]); err != nil {
		t.Fatalf("write legacy reg: %v", err)
	}
	if _, ack, err := wsLegacy.Read(ctx); err != nil || len(ack) < relayHeaderRegisterSize || ack[0] != relayTypeRegisterAck {
		t.Fatalf("expected legacy register ack, got len=%d err=%v", len(ack), err)
	}

	// Send a burst of 16 packets from modern batch-capable cliA -> legacy client.
	// Server must decode cliA's coalesced batch frame AND deliver individual relayTypeForward (0x02) frames to legacy client.
	const burst = 16
	for i := 0; i < burst; i++ {
		if err := cliA.Send(ctx, idLegacy.PeerID, []byte(fmt.Sprintf("pkt-%02d", i))); err != nil {
			t.Fatalf("cliA Send %d: %v", i, err)
		}
	}
	for i := 0; i < burst; i++ {
		mt, frame, err := wsLegacy.Read(ctx)
		if err != nil {
			t.Fatalf("legacy Read %d: %v", i, err)
		}
		if mt != websocket.MessageBinary || len(frame) <= relayHeaderDeliverSize || frame[0] != relayTypeForward {
			t.Fatalf("expected single relayTypeForward (0x02) for legacy client, got type=0x%02x len=%d", frame[0], len(frame))
		}
		want := fmt.Sprintf("pkt-%02d", i)
		if got := string(frame[relayHeaderDeliverSize:]); got != want {
			t.Fatalf("legacy payload[%d] = %q, want %q", i, got, want)
		}
	}
}

func TestWSSRelayStripedPoolingMaxPeersAndAntiHijack(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	idA, _ := GenerateIdentity()
	idB, _ := GenerateIdentity()

	srv := NewWSSRelayServer(WSSRelayConfig{MaxPeers: 2, PingInterval: 10 * time.Second})
	defer func() { _ = srv.Close() }()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	cliA, err := NewWSSRelayClient(ctx, idA.PeerID, ts.URL, WSSRelayClientOptions{Identity: idA, Stripes: 4})
	if err != nil {
		t.Fatalf("striped cliA: %v", err)
	}
	defer func() { _ = cliA.Close() }()

	cliB, err := NewWSSRelayClient(ctx, idB.PeerID, ts.URL, WSSRelayClientOptions{Identity: idB, Stripes: 4})
	if err != nil {
		t.Fatalf("striped cliB: %v", err)
	}
	defer func() { _ = cliB.Close() }()

	// Both striped clients (8 TCP conns total) must count as only 2 ActivePeers.
	if st := srv.Stats(); st.ActivePeers != 2 {
		t.Fatalf("expected ActivePeers=2 for two 4-stripe clients, got %+v", st)
	}

	// Unsigned attacker must NOT supersede authenticated striped peer A.
	if _, err := NewWSSRelayClient(ctx, idA.PeerID, ts.URL, WSSRelayClientOptions{}); err == nil {
		t.Fatal("expected unsigned attacker to be blocked from superseding authenticated striped peer")
	}

	// Deliver 32 packets across striped connections.
	const total = 32
	for i := 0; i < total; i++ {
		if err := cliA.Send(ctx, idB.PeerID, []byte(fmt.Sprintf("stripe-%02d", i))); err != nil {
			t.Fatalf("striped Send %d: %v", i, err)
		}
	}
	seen := make(map[string]bool, total)
	for i := 0; i < total; i++ {
		src, payload, err := cliB.Receive(ctx)
		if err != nil {
			t.Fatalf("striped Receive %d: %v", i, err)
		}
		if src != idA.PeerID {
			t.Fatalf("unexpected src %s", src)
		}
		seen[string(payload)] = true
	}
	if len(seen) != total {
		t.Fatalf("expected %d unique striped packets, got %d", total, len(seen))
	}

	// Signed reconnect replacement must supersede old striped group cleanly.
	cliB2, err := NewWSSRelayClient(ctx, idB.PeerID, ts.URL, WSSRelayClientOptions{Identity: idB})
	if err != nil {
		t.Fatalf("signed cliB2 replacement: %v", err)
	}
	defer func() { _ = cliB2.Close() }()

	if err := cliA.Send(ctx, idB.PeerID, []byte("after-stripe-replace")); err != nil {
		t.Fatalf("cliA Send after replace: %v", err)
	}
	src, got, err := cliB2.Receive(ctx)
	if err != nil || src != idA.PeerID || !bytes.Equal(got, []byte("after-stripe-replace")) {
		t.Fatalf("cliB2 Receive = (%s, %q, %v)", src, string(got), err)
	}
}

func TestDialRelayHappyEyeballsPrefersUDPAndFailsOverFast(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	idA, _ := GenerateIdentity()

	udpSrv, err := StartUDPRelayServerWithConfig(UDPRelayConfig{ListenAddr: "127.0.0.1:0", AuthToken: "he-tok"})
	if err != nil {
		t.Fatalf("udpSrv: %v", err)
	}
	defer func() { _ = udpSrv.Close() }()

	wssSrv := NewWSSRelayServer(WSSRelayConfig{AuthToken: "he-tok", PingInterval: 10 * time.Second})
	defer func() { _ = wssSrv.Close() }()
	ts := httptest.NewServer(wssSrv.Handler())
	defer ts.Close()

	// 1. When UDP is reachable, Happy-Eyeballs must prefer UDP (candidate 0).
	rtUDP, err := DialRelayWithIdentity(ctx, idA, "udp://"+udpSrv.Addr().String()+","+ts.URL, "he-tok")
	if err != nil {
		t.Fatalf("DialRelayWithIdentity(udp+wss alive): %v", err)
	}
	defer func() { _ = rtUDP.Close() }()
	if _, ok := rtUDP.(*UDPRelayClient); !ok {
		t.Fatalf("expected UDP relay to win when reachable, got %T (%s)", rtUDP, rtUDP.URL())
	}

	// 2. When UDP is blackholed (enterprise firewall S2), failover to WSS must be fast (<< 1500ms).
	deadPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadUDPAddr := deadPC.LocalAddr().String()
	_ = deadPC.Close()

	start := time.Now()
	rtWSS, err := DialRelayWithIdentity(ctx, idA, "udp://"+deadUDPAddr+","+ts.URL, "he-tok")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("DialRelayWithIdentity(udp dead + wss alive): %v", err)
	}
	defer func() { _ = rtWSS.Close() }()
	if !strings.HasSuffix(rtWSS.URL(), "/relay") {
		t.Fatalf("expected WSS fallback, got %q", rtWSS.URL())
	}
	if elapsed > 300*time.Millisecond {
		t.Fatalf("expected fast Happy-Eyeballs failover (<300ms), took %v", elapsed)
	}
}

func TestRelayTypedNilCloseSafe(t *testing.T) {
	var nilWSS *WSSRelayClient
	if err := nilWSS.Close(); err != nil {
		t.Fatalf("nil WSSRelayClient.Close: %v", err)
	}
	var nilUDP *UDPRelayClient
	if err := nilUDP.Close(); err != nil {
		t.Fatalf("nil UDPRelayClient.Close: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	idA, _ := GenerateIdentity()
	udpSrv, err := StartUDPRelayServer("127.0.0.1:0")
	if err != nil {
		t.Fatalf("udpSrv: %v", err)
	}
	defer func() { _ = udpSrv.Close() }()

	// Racing alive UDP + unreachable WSS must not panic when draining the failed WSS candidate.
	rt, err := DialRelayWithIdentity(ctx, idA, "udp://"+udpSrv.Addr().String()+",ws://127.0.0.1:1/relay", "")
	if err != nil {
		t.Fatalf("DialRelayWithIdentity: %v", err)
	}
	_ = rt.Close()
	time.Sleep(50 * time.Millisecond) // archcheck:allow intentional timing/network simulation
}

func TestUDPRelayFragmentationAndReassembly(t *testing.T) {
	for _, token := range []string{"", "frag-secret"} {
		name := "unauth"
		if token != "" {
			name = "auth"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			srv, err := StartUDPRelayServerWithConfig(UDPRelayConfig{ListenAddr: "127.0.0.1:0", AuthToken: token})
			if err != nil {
				t.Fatalf("StartUDPRelayServerWithConfig: %v", err)
			}
			defer func() { _ = srv.Close() }()

			idA, _ := GenerateIdentity()
			idB, _ := GenerateIdentity()
			cliA, err := NewUDPRelayClientWithIdentity(idA, srv.Addr().String(), token)
			if err != nil {
				t.Fatalf("cliA: %v", err)
			}
			defer func() { _ = cliA.Close() }()
			cliB, err := NewUDPRelayClientWithIdentity(idB, srv.Addr().String(), token)
			if err != nil {
				t.Fatalf("cliB: %v", err)
			}
			defer func() { _ = cliB.Close() }()
			if err := cliA.WaitRegistered(ctx); err != nil {
				t.Fatalf("cliA WaitRegistered: %v", err)
			}
			if err := cliB.WaitRegistered(ctx); err != nil {
				t.Fatalf("cliB WaitRegistered: %v", err)
			}

			for _, sz := range []int{600, 1200, 1450} {
				want := make([]byte, sz)
				for i := range want {
					want[i] = byte((i*31 + sz) & 0xff)
				}
				if err := cliA.Send(ctx, idB.PeerID, want); err != nil {
					t.Fatalf("Send(%d): %v", sz, err)
				}
				src, got, err := cliB.Receive(ctx)
				if err != nil {
					t.Fatalf("Receive(%d): %v", sz, err)
				}
				if src != idA.PeerID || !bytes.Equal(got, want) {
					t.Fatalf("size %d mismatch: src=%s gotLen=%d wantLen=%d", sz, src, len(got), len(want))
				}
			}
		})
	}
}
