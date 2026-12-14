package mesh

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUDPRelayHardeningTTLMaxPeersSizeRateLimitAndAuth(t *testing.T) {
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
	idC, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	srv, err := StartUDPRelayServerWithConfig(UDPRelayConfig{
		ListenAddr:       "127.0.0.1:0",
		PeerTTL:          450 * time.Millisecond,
		MaxPeers:         2,
		MaxPacketBytes:   64,
		MaxPacketsPerSec: 1000,
		AuthToken:        "udp-secret",
	})
	if err != nil {
		t.Fatalf("StartUDPRelayServerWithConfig: %v", err)
	}
	defer func() { _ = srv.Close() }()

	unauthA, err := NewUDPRelayClient(idA.PeerID, srv.Addr().String())
	if err != nil {
		t.Fatalf("NewUDPRelayClient: %v", err)
	}
	defer func() { _ = unauthA.Close() }()

	wrongA, err := NewUDPRelayClientWithToken(idA.PeerID, srv.Addr().String(), "wrong-secret")
	if err != nil {
		t.Fatalf("NewUDPRelayClientWithToken(wrong): %v", err)
	}
	defer func() { _ = wrongA.Close() }()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && srv.Stats().AuthFailures < 2 {
		time.Sleep(15 * time.Millisecond)
	}
	if st := srv.Stats(); st.AuthFailures < 2 || st.ActivePeers != 0 {
		t.Fatalf("expected >=2 auth failures and 0 active peers, got %+v", st)
	}
	_ = unauthA.Close()
	_ = wrongA.Close()

	cliA, err := NewUDPRelayClientWithToken(idA.PeerID, srv.Addr().String(), "udp-secret")
	if err != nil {
		t.Fatalf("cliA: %v", err)
	}
	defer func() { _ = cliA.Close() }()
	if err := cliA.WaitRegistered(ctx); err != nil {
		t.Fatalf("cliA WaitRegistered: %v", err)
	}

	cliB, err := NewUDPRelayClientWithToken(idB.PeerID, srv.Addr().String(), "udp-secret")
	if err != nil {
		t.Fatalf("cliB: %v", err)
	}
	defer func() { _ = cliB.Close() }()
	if err := cliB.WaitRegistered(ctx); err != nil {
		t.Fatalf("cliB WaitRegistered: %v", err)
	}

	cliC, err := NewUDPRelayClientWithToken(idC.PeerID, srv.Addr().String(), "udp-secret")
	if err != nil {
		t.Fatalf("cliC: %v", err)
	}
	defer func() { _ = cliC.Close() }()

	cctx, ccancel := context.WithTimeout(ctx, 150*time.Millisecond)
	if werr := cliC.WaitRegistered(cctx); werr == nil {
		t.Fatal("expected 3rd peer registration to be dropped under MaxPeers=2")
	}
	ccancel()
	if st := srv.Stats(); st.ActivePeers != 2 {
		t.Fatalf("expected ActivePeers=2 under MaxPeers cap, got %+v", st)
	}

	oversized := bytes.Repeat([]byte("X"), 65)
	if err := cliA.Send(ctx, idB.PeerID, oversized); err != nil {
		t.Fatalf("Send oversized: %v", err)
	}
	valid := []byte("hello-udp-auth")
	if err := cliA.Send(ctx, idB.PeerID, valid); err != nil {
		t.Fatalf("Send valid: %v", err)
	}

	src, got, err := cliB.Receive(ctx)
	if err != nil {
		t.Fatalf("cliB Receive: %v", err)
	}
	if src != idA.PeerID || !bytes.Equal(got, valid) {
		t.Fatalf("unexpected delivered packet src=%s payload=%q", src, string(got))
	}

	time.Sleep(550 * time.Millisecond)
	if st := srv.Stats(); st.ActivePeers != 0 {
		t.Fatalf("expected ActivePeers=0 after PeerTTL expiry, got %+v", st)
	}

	droppedBefore := srv.Stats().PacketsDropped
	if err := cliA.Send(ctx, idB.PeerID, valid); err != nil {
		t.Fatalf("Send after TTL: %v", err)
	}
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) && srv.Stats().PacketsDropped <= droppedBefore {
		time.Sleep(15 * time.Millisecond)
	}
	if srv.Stats().PacketsDropped <= droppedBefore {
		t.Fatalf("expected PacketsDropped to increment when dst expired")
	}

	rlSrv, err := StartUDPRelayServerWithConfig(UDPRelayConfig{
		ListenAddr:       "127.0.0.1:0",
		MaxPacketsPerSec: 1,
	})
	if err != nil {
		t.Fatalf("StartUDPRelayServerWithConfig rate limit: %v", err)
	}
	defer func() { _ = rlSrv.Close() }()

	rlCli, err := NewUDPRelayClient(idA.PeerID, rlSrv.Addr().String())
	if err != nil {
		t.Fatalf("rlCli: %v", err)
	}
	defer func() { _ = rlCli.Close() }()

	for i := 0; i < 40; i++ {
		_ = rlCli.Send(ctx, idB.PeerID, []byte("burst"))
	}
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) && rlSrv.Stats().RateLimited == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if st := rlSrv.Stats(); st.RateLimited == 0 {
		t.Fatalf("expected RateLimited > 0 after burst, got %+v", st)
	}
}

func TestWSSRelayAuthHealthzReconnectAndSlowReceiver(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	idA, _ := GenerateIdentity()
	idB, _ := GenerateIdentity()
	idC, _ := GenerateIdentity()

	wssSrv := NewWSSRelayServer(WSSRelayConfig{
		AuthToken:      "wss-secret",
		MaxPeers:       2,
		MaxPacketBytes: 128,
		SendQueueSize:  2,
		PingInterval:   5 * time.Second,
		ExtraHealthStats: func() map[string]any {
			return map[string]any{
				"udp":        RelayStats{ActivePeers: 3},
				"relayToken": "should-never-leak",
			}
		},
	})
	defer func() { _ = wssSrv.Close() }()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	httpAddr := ln.Addr().String()
	hs := &http.Server{Handler: wssSrv.Handler()}
	go func() { _ = hs.Serve(ln) }()
	defer func() { _ = hs.Close() }()

	resp, err := http.Get("http://" + httpAddr + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	healthRaw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/healthz status = %d", resp.StatusCode)
	}
	if strings.Contains(string(healthRaw), "wss-secret") || strings.Contains(string(healthRaw), "should-never-leak") {
		t.Fatalf("/healthz leaked secret token: %s", string(healthRaw))
	}
	var healthDoc map[string]any
	if err := json.Unmarshal(healthRaw, &healthDoc); err != nil {
		t.Fatalf("decode /healthz: %v", err)
	}
	if healthDoc["ok"] != true || healthDoc["wss"] == nil || healthDoc["udp"] == nil {
		t.Fatalf("unexpected /healthz body: %s", string(healthRaw))
	}

	wsURL := "ws://" + httpAddr + "/relay"
	if _, err := NewWSSRelayClient(ctx, idA.PeerID, wsURL, WSSRelayClientOptions{AuthToken: "wrong"}); err == nil {
		t.Fatal("expected wrong token WSS client dial to fail")
	}

	cliA, err := NewWSSRelayClient(ctx, idA.PeerID, wsURL, WSSRelayClientOptions{AuthToken: "wss-secret"})
	if err != nil {
		t.Fatalf("cliA: %v", err)
	}
	defer func() { _ = cliA.Close() }()

	cliB, err := NewWSSRelayClient(ctx, idB.PeerID, wsURL, WSSRelayClientOptions{AuthToken: "wss-secret"})
	if err != nil {
		t.Fatalf("cliB: %v", err)
	}
	defer func() { _ = cliB.Close() }()

	if _, err := NewWSSRelayClient(ctx, idC.PeerID, wsURL, WSSRelayClientOptions{AuthToken: "wss-secret"}); err == nil {
		t.Fatal("expected 3rd peer rejected under MaxPeers=2")
	}

	cliB2, err := NewWSSRelayClient(ctx, idB.PeerID, wsURL, WSSRelayClientOptions{AuthToken: "wss-secret"})
	if err != nil {
		t.Fatalf("cliB2 reconnect replacement: %v", err)
	}
	defer func() { _ = cliB2.Close() }()

	if err := cliA.Send(ctx, idB.PeerID, []byte("after-replace")); err != nil {
		t.Fatalf("cliA Send: %v", err)
	}
	src, got, err := cliB2.Receive(ctx)
	if err != nil {
		t.Fatalf("cliB2 Receive: %v", err)
	}
	if src != idA.PeerID || string(got) != "after-replace" {
		t.Fatalf("got (%s, %q), want (%s, after-replace)", src, string(got), idA.PeerID)
	}
	_ = cliB.Close()

	slowWSS := NewWSSRelayServer(WSSRelayConfig{
		SendQueueSize: 1,
		PingInterval:  5 * time.Second,
	})
	defer func() { _ = slowWSS.Close() }()
	tsSlow := httptest.NewServer(slowWSS.Handler())
	defer tsSlow.Close()

	sender, err := NewWSSRelayClient(ctx, idA.PeerID, tsSlow.URL, WSSRelayClientOptions{})
	if err != nil {
		t.Fatalf("sender: %v", err)
	}
	defer func() { _ = sender.Close() }()
	for i := 0; i < 8; i++ {
		_ = sender.Send(ctx, idB.PeerID, []byte(fmt.Sprintf("msg-%d", i)))
	}
	dropDeadline := time.Now().Add(2 * time.Second)
	for slowWSS.Stats().PacketsDropped == 0 && time.Now().Before(dropDeadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if slowWSS.Stats().PacketsDropped == 0 {
		t.Fatalf("expected PacketsDropped > 0 when target peer offline")
	}

	_ = hs.Close()
	_ = wssSrv.Close()

	wssSrv2 := NewWSSRelayServer(WSSRelayConfig{AuthToken: "wss-secret", PingInterval: 5 * time.Second})
	defer func() { _ = wssSrv2.Close() }()
	ln2, err := net.Listen("tcp", httpAddr)
	if err != nil {
		t.Fatalf("rebind %s: %v", httpAddr, err)
	}
	hs2 := &http.Server{Handler: wssSrv2.Handler()}
	go func() { _ = hs2.Serve(ln2) }()
	defer func() { _ = hs2.Close() }()

	deadline := time.Now().Add(8 * time.Second)
	var reconnected bool
	for time.Now().Before(deadline) {
		if wssSrv2.Stats().ActivePeers >= 2 {
			reconnected = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !reconnected {
		t.Fatalf("expected cliA and cliB2 to auto-reconnect to restarted WSS relay, stats=%+v", wssSrv2.Stats())
	}

	sendDeadline := time.Now().Add(3 * time.Second)
	for {
		if err := cliA.Send(ctx, idB.PeerID, []byte("after-restart")); err == nil {
			break
		} else if !time.Now().Before(sendDeadline) {
			t.Fatalf("cliA Send after restart: %v", err)
		}
		time.Sleep(30 * time.Millisecond)
	}
	src, got, err = cliB2.Receive(ctx)
	if err != nil {
		t.Fatalf("cliB2 Receive: %v", err)
	}
	if src != idA.PeerID || string(got) != "after-restart" {
		t.Fatalf("got (%s, %q), want (%s, after-restart)", src, string(got), idA.PeerID)
	}
}

func TestDialRelayHybridFallbackAndLinkParsing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	norm, err := NormalizeWSSRelayURL("https://relay.example.com:8443/")
	if err != nil || norm != "wss://relay.example.com:8443/relay" {
		t.Fatalf("NormalizeWSSRelayURL = (%q, %v)", norm, err)
	}
	normSlash, err := NormalizeWSSRelayURL("wss://relay.example.com/relay/")
	if err != nil || normSlash != "wss://relay.example.com/relay" {
		t.Fatalf("NormalizeWSSRelayURL trailing slash = (%q, %v)", normSlash, err)
	}

	id, _ := GenerateIdentity()
	pureLink := FormatPeerLinkWithRelay(id.PeerID, "", "wss://relay.example.com/relay")
	parsedPure, err := ParsePeerTargetFull(pureLink)
	if err != nil {
		t.Fatalf("ParsePeerTargetFull(pure): %v", err)
	}
	if parsedPure.Peer == nil || *parsedPure.Peer != id.PeerID || parsedPure.Addr != "" || parsedPure.Relay != "wss://relay.example.com/relay" {
		t.Fatalf("unexpected parsedPure: %+v", parsedPure)
	}

	hybridLink := FormatPeerLinkWithRelay(id.PeerID, "192.168.1.50:4433", "https://relay.example.com")
	parsedHybrid, err := ParsePeerTargetFull(hybridLink)
	if err != nil {
		t.Fatalf("ParsePeerTargetFull(hybrid): %v", err)
	}
	if parsedHybrid.Peer == nil || *parsedHybrid.Peer != id.PeerID || parsedHybrid.Addr != "192.168.1.50:4433" || parsedHybrid.Relay != "https://relay.example.com" {
		t.Fatalf("unexpected parsedHybrid: %+v", parsedHybrid)
	}

	deadPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadUDPAddr := deadPC.LocalAddr().String()
	_ = deadPC.Close()

	wssSrv := NewWSSRelayServer(WSSRelayConfig{AuthToken: "hyb-tok"})
	defer func() { _ = wssSrv.Close() }()
	ts := httptest.NewServer(wssSrv.Handler())
	defer ts.Close()

	rt, err := DialRelay(ctx, id.PeerID, "udp://"+deadUDPAddr+","+ts.URL, "hyb-tok")
	if err != nil {
		t.Fatalf("DialRelay hybrid fallback: %v", err)
	}
	defer func() { _ = rt.Close() }()
	if !strings.HasSuffix(rt.URL(), "/relay") {
		t.Fatalf("expected fallback to WSS relay URL, got %q", rt.URL())
	}
}

func TestPeerToPeerOverUDPRelayAndWSSRelayQUICE2E(t *testing.T) {
	modes := []struct {
		name string
		wss  bool
	}{
		{name: "udp_auth_relay", wss: false},
		{name: "wss_relay", wss: true},
	}

	for _, tc := range modes {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			idA, _ := GenerateIdentity()
			idB, _ := GenerateIdentity()

			var (
				relayA   RelayTransport
				relayB   RelayTransport
				cleanup  func()
				relayURL string
			)

			if tc.wss {
				wssSrv := NewWSSRelayServer(WSSRelayConfig{PingInterval: 5 * time.Second})
				ts := httptest.NewServer(wssSrv.Handler())
				relayURL = strings.Replace(ts.URL, "http://", "ws://", 1) + "/relay"
				var err error
				relayA, err = NewWSSRelayClient(ctx, idA.PeerID, relayURL, WSSRelayClientOptions{})
				if err != nil {
					t.Fatalf("WSS relayA: %v", err)
				}
				relayB, err = NewWSSRelayClient(ctx, idB.PeerID, relayURL, WSSRelayClientOptions{})
				if err != nil {
					t.Fatalf("WSS relayB: %v", err)
				}
				cleanup = func() {
					ts.Close()
					_ = wssSrv.Close()
				}
			} else {
				udpSrv, err := StartUDPRelayServerWithConfig(UDPRelayConfig{
					ListenAddr: "127.0.0.1:0",
					AuthToken:  "e2e-udp-tok",
				})
				if err != nil {
					t.Fatalf("StartUDPRelayServerWithConfig: %v", err)
				}
				relayURL = udpSrv.Addr().String()
				ua, err := NewUDPRelayClientWithToken(idA.PeerID, relayURL, "e2e-udp-tok")
				if err != nil {
					t.Fatalf("UDP relayA: %v", err)
				}
				if err := ua.WaitRegistered(ctx); err != nil {
					t.Fatalf("WaitRegistered A: %v", err)
				}
				ub, err := NewUDPRelayClientWithToken(idB.PeerID, relayURL, "e2e-udp-tok")
				if err != nil {
					t.Fatalf("UDP relayB: %v", err)
				}
				if err := ub.WaitRegistered(ctx); err != nil {
					t.Fatalf("WaitRegistered B: %v", err)
				}
				relayA = ua
				relayB = ub
				cleanup = func() { _ = udpSrv.Close() }
			}
			defer cleanup()

			nodeA, err := NewNode(NodeConfig{
				Identity:          idA,
				ListenAddr:        "127.0.0.1:0",
				Relay:             relayA,
				DirectDialTimeout: 200 * time.Millisecond,
			})
			if err != nil {
				t.Fatalf("nodeA: %v", err)
			}
			defer func() { _ = nodeA.Close() }()

			nodeB, err := NewNode(NodeConfig{
				Identity:   idB,
				ListenAddr: "127.0.0.1:0",
				Relay:      relayB,
			})
			if err != nil {
				t.Fatalf("nodeB: %v", err)
			}
			defer func() { _ = nodeB.Close() }()

			if !strings.Contains(nodeB.Link(), "relay=") {
				t.Fatalf("expected Node.Link() to contain relay=, got %q", nodeB.Link())
			}

			nodeB.HandleStream(StreamHTTP, func(_ context.Context, peer PeerID, stream io.ReadWriteCloser) {
				reqBytes, _ := io.ReadAll(stream)
				_, _ = fmt.Fprintf(stream, "echo:%s:%s", peer.ShortString(), string(reqBytes))
			})

			dgramCh := make(chan []byte, 4)
			reasm := NewDatagramReassembler(ReassemblerConfig{})
			nodeB.HandleDatagram(DatagramVideoNALU, func(peer PeerID, hdr DatagramHeader, payload []byte) {
				if frame, _ := reasm.PushDecoded(hdr, payload); frame != nil {
					cp := append([]byte(nil), frame.Payload...)
					select {
					case dgramCh <- cp:
					default:
					}
				}
			})

			pureTarget := FormatPeerLinkWithRelay(idB.PeerID, "", relayURL)
			gotPeer, err := nodeA.DialTarget(ctx, pureTarget)
			if err != nil {
				t.Fatalf("DialTarget(pure relay): %v", err)
			}
			if gotPeer != idB.PeerID {
				t.Fatalf("got peer %s, want %s", gotPeer, idB.PeerID)
			}

			conn, err := nodeA.DialPeer(ctx, idB.PeerID)
			if err != nil {
				t.Fatalf("DialPeer: %v", err)
			}
			if conn.RemoteAddr().Network() != "mesh-relay" {
				t.Fatalf("expected mesh-relay addr, got %q", conn.RemoteAddr().Network())
			}

			if _, err := nodeA.Ping(ctx, idB.PeerID); err != nil {
				t.Fatalf("Ping over relay: %v", err)
			}

			st, err := nodeA.OpenStream(ctx, idB.PeerID, StreamHTTP)
			if err != nil {
				t.Fatalf("OpenStream: %v", err)
			}
			_, _ = io.WriteString(st, "http-over-relay")
			if cw, ok := st.(interface{ CloseWrite() error }); ok {
				_ = cw.CloseWrite()
			}
			respBytes, err := io.ReadAll(st)
			_ = st.Close()
			if err != nil {
				t.Fatalf("ReadAll stream: %v", err)
			}
			wantStream := fmt.Sprintf("echo:%s:http-over-relay", idA.PeerID.ShortString())
			if string(respBytes) != wantStream {
				t.Fatalf("stream resp = %q, want %q", string(respBytes), wantStream)
			}

			wantVideo := bytes.Repeat([]byte{0x65, 0x88, 0x21, 0x99}, 64)
			if err := nodeA.SendVideoNALU(ctx, idB.PeerID, 1, 42, true, wantVideo); err != nil {
				t.Fatalf("SendVideoNALU over relay: %v", err)
			}
			select {
			case gotVideo := <-dgramCh:
				if !bytes.Equal(gotVideo, wantVideo) {
					t.Fatalf("video payload mismatch: got %d bytes, want %d bytes", len(gotVideo), len(wantVideo))
				}
			case <-time.After(4 * time.Second):
				t.Fatal("timed out waiting for DatagramVideoNALU over relay")
			}
		})
	}
}
