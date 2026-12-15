package mesh

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func TestMultiStreamConcurrentMuxNoHeadOfLineBlocking(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	server, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "server node: %v", err)
	defer func() { _ = server.Close() }()
	client, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "client node: %v", err)
	defer func() { _ = client.Close() }()
	unblockSlow, slowEntered := make(chan struct{}), make(chan struct{})
	server.HandleStream(StreamBlobCAS, func(sctx context.Context, _ PeerID, stream io.ReadWriteCloser) {
		close(slowEntered)
		select {
		case <-unblockSlow:
		case <-sctx.Done():
			return
		}
		_, _ = io.WriteString(stream, "slow-done")
	})
	echoHandler := func(_ context.Context, _ PeerID, stream io.ReadWriteCloser) { _, _ = io.Copy(stream, stream) }
	for _, kind := range []StreamKind{StreamEventSync, StreamAgentTurn, StreamGitPack, StreamPTY, StreamHTTP} {
		server.HandleStream(kind, echoHandler)
	}
	client.HandleStream(StreamEventSync, func(_ context.Context, peer PeerID, stream io.ReadWriteCloser) {
		_, _ = fmt.Fprintf(stream, "reverse-from-%s", peer.ShortString())
	})
	client.AddPeer(server.PeerID(), server.LocalAddr().String())
	slowStream, err := client.OpenStream(ctx, server.PeerID(), StreamBlobCAS)
	tbFailIf(t, err != nil, "open slow StreamBlobCAS: %v", err)
	defer func() { _ = slowStream.Close() }()
	select {
	case <-slowEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("slow stream handler was not invoked")
	}
	kinds := []StreamKind{StreamEventSync, StreamAgentTurn, StreamGitPack, StreamPTY, StreamHTTP}
	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			k := kinds[idx%len(kinds)]
			st, err := client.OpenStream(ctx, server.PeerID(), k)
			if err != nil {
				errCh <- fmt.Errorf("stream %d (%s) open: %w", idx, k, err)
				return
			}
			defer func() { _ = st.Close() }()
			payload := bytes.Repeat([]byte(fmt.Sprintf("msg-%02d-", idx)), 256)
			if _, err := st.Write(payload); err != nil {
				errCh <- fmt.Errorf("stream %d write: %w", idx, err)
				return
			}
			if cw, ok := st.(interface{ CloseWrite() error }); ok {
				if err := cw.CloseWrite(); err != nil {
					errCh <- fmt.Errorf("stream %d closewrite: %w", idx, err)
					return
				}
			}
			got, err := io.ReadAll(st)
			if err != nil {
				errCh <- fmt.Errorf("stream %d read: %w", idx, err)
				return
			}
			if !bytes.Equal(got, payload) {
				errCh <- fmt.Errorf("stream %d echo mismatch: got %d bytes, want %d", idx, len(got), len(payload))
			}
		}(i)
	}
	fastDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(fastDone)
	}()
	select {
	case <-fastDone:
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent fast streams blocked behind stalled slow stream")
	}
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	revStream, err := server.OpenStream(ctx, client.PeerID(), StreamEventSync)
	tbFailIf(t, err != nil, "server reverse OpenStream: %v", err)
	revData, err := io.ReadAll(revStream)
	_ = revStream.Close()
	tbFailIf(t, err != nil, "read reverse stream: %v", err)
	wantRev := "reverse-from-" + server.PeerID().ShortString()
	tbFailIf(t, string(revData) != wantRev, "reverse stream payload = %q, want %q", string(revData), wantRev)
	close(unblockSlow)
	slowOut := tbVal(io.ReadAll(slowStream))(t, "read slow stream: %v")
	tbFailIf(t, string(slowOut) != "slow-done", "slow stream payload = %q, want slow-done", string(slowOut))
}
func TestConnectionPoolingAndAutoReconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	server := tbVal(NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"}))(t, "server node: %v")
	defer func() { _ = server.Close() }()
	client := tbVal(NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"}))(t, "client node: %v")
	defer func() { _ = client.Close() }()
	client.AddPeer(server.PeerID(), server.LocalAddr().String())
	conn1, conn2 := tbVal(client.DialPeer(ctx, server.PeerID()))(t, "DialPeer 1: %v"), tbVal(client.DialPeer(ctx, server.PeerID()))(t, "DialPeer 2: %v")
	tbFailNowIf(t, conn1 != conn2, "expected DialPeer to reuse pooled QUIC connection")
	tbMustf(t, tbDrop1(client.Ping(ctx, server.PeerID())), "initial Ping: %v")
	server.DisconnectPeer(client.PeerID())
	deadline := time.Now().Add(2 * time.Second)
	for conn1.Context().Err() == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	tbMustf(t, tbDrop1(client.Ping(ctx, server.PeerID())), "Ping after forced disconnect failed to auto-reconnect: %v")
	conn3 := tbVal(client.DialPeer(ctx, server.PeerID()))(t, "DialPeer after reconnect: %v")
	tbFailNowIf(t, conn3 == conn1, "expected a brand-new QUIC connection after reconnect")
}
func TestMagicConnStatelessUDPRelayFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	relaySrv, err := StartUDPRelayServer("127.0.0.1:0")
	tbFailIf(t, err != nil, "StartUDPRelayServer: %v", err)
	defer func() { _ = relaySrv.Close() }()
	idA, err := GenerateIdentity()
	tbFailIf(t, err != nil, "idA: %v", err)
	idB, err := GenerateIdentity()
	tbFailIf(t, err != nil, "idB: %v", err)
	relayA, err := NewUDPRelayClient(idA.PeerID, relaySrv.Addr().String())
	tbFailIf(t, err != nil, "relayA: %v", err)
	relayB, err := NewUDPRelayClient(idB.PeerID, relaySrv.Addr().String())
	tbFailIf(t, err != nil, "relayB: %v", err)
	nodeA, err := NewNode(NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0", Relay: relayA, DirectDialTimeout: 250 * time.Millisecond})
	tbFailIf(t, err != nil, "nodeA: %v", err)
	defer func() { _ = nodeA.Close() }()
	nodeB, err := NewNode(NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0", Relay: relayB})
	tbFailIf(t, err != nil, "nodeB: %v", err)
	defer func() { _ = nodeB.Close() }()
	time.Sleep(50 * time.Millisecond)
	nodeB.HandleStream(StreamEventSync, func(_ context.Context, peer PeerID, stream io.ReadWriteCloser) {
		data, _ := io.ReadAll(stream)
		_, _ = fmt.Fprintf(stream, "relayed:%s:%s", peer.ShortString(), string(data))
	})
	st, err := nodeA.OpenStream(ctx, idB.PeerID, StreamEventSync)
	tbFailIf(t, err != nil, "OpenStream via relay fallback: %v", err)
	tbMustf(t, tbDrop1(io.WriteString(st, "hello-over-relay")), "write relay stream: %v")
	if cw, ok := st.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	got, err := io.ReadAll(st)
	_ = st.Close()
	tbFailIf(t, err != nil, "read relay stream: %v", err)
	want := fmt.Sprintf("relayed:%s:hello-over-relay", idA.PeerID.ShortString())
	tbFailIf(t, string(got) != want, "relayed payload = %q, want %q", string(got), want)
	if conn := tbVal(nodeA.DialPeer(ctx, idB.PeerID))(t, "DialPeer over relay: %v"); conn.RemoteAddr().Network() != "mesh-relay" {
		t.Fatalf("remote addr network = %q, want mesh-relay", conn.RemoteAddr().Network())
	}
	tbMustf(t, tbDrop1(nodeA.Ping(ctx, idB.PeerID)), "Ping over relay: %v")
	nodeA.AddPeer(idB.PeerID, "127.0.0.1:1")
	nodeA.AddPeer(idB.PeerID, nodeB.LocalAddr().String())
	gotAddrs := nodeA.PeerAddrs(idB.PeerID)
	tbFailIf(t, len(gotAddrs) != 1 || gotAddrs[0] != nodeB.LocalAddr().String(), "AddPeer should replace stale port on same IP, got %v", gotAddrs)
	tbFailIf(t, !nodeA.UpgradePeerToDirectLAN(ctx, idB.PeerID), "expected UpgradePeerToDirectLAN to switch from relay to direct UDP")
	if raddr := nodeA.PeerRemoteAddr(idB.PeerID); raddr == nil || raddr.Network() != "udp" {
		t.Fatalf("after UpgradePeerToDirectLAN, PeerRemoteAddr = %v, want udp", raddr)
	}
}
func TestNodeParallelDirectDialRacesPastDeadAddrs(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	idA, idB := tbVal(GenerateIdentity())(t, "idA: %v"), tbVal(GenerateIdentity())(t, "idB: %v")
	nodeA, err := NewNode(NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0", DirectDialTimeout: 2 * time.Second})
	tbFailIf(t, err != nil, "nodeA: %v", err)
	defer func() { _ = nodeA.Close() }()
	nodeB, err := NewNode(NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "nodeB: %v", err)
	defer func() { _ = nodeB.Close() }()
	nodeA.AddPeer(idB.PeerID, "198.51.100.1:4433", "198.51.100.2:4433", nodeB.LocalAddr().String())
	t0 := time.Now()
	_, derr := nodeA.DialPeer(ctx, idB.PeerID)
	elapsed := time.Since(t0)
	tbFailIf(t, derr != nil, "DialPeer parallel race failed: %v", derr)
	tbFailIf(t, elapsed > 1200*time.Millisecond, "parallel direct dial should beat dead addrs quickly, took %v", elapsed)
}
func TestNodeDialPeerDirectAndUnderlayClassification(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	idA, idB := tbVal(GenerateIdentity())(t, "idA: %v"), tbVal(GenerateIdentity())(t, "idB: %v")
	nodeA, err := NewNode(NodeConfig{Identity: idA, ListenAddr: "127.0.0.1:0", DirectDialTimeout: 2 * time.Second})
	tbFailIf(t, err != nil, "nodeA: %v", err)
	defer func() { _ = nodeA.Close() }()
	nodeB, err := NewNode(NodeConfig{Identity: idB, ListenAddr: "127.0.0.1:0"})
	tbFailIf(t, err != nil, "nodeB: %v", err)
	defer func() { _ = nodeB.Close() }()
	nodeA.AddPeer(idB.PeerID, "198.51.100.1:4433", nodeB.LocalAddr().String())
	t0 := time.Now()
	conn, derr := nodeA.DialPeerDirect(ctx, idB.PeerID)
	tbFailIf(t, derr != nil || conn == nil, "DialPeerDirect failed: %v", derr)
	tbFailIf(t, time.Since(t0) > 1200*time.Millisecond, "DialPeerDirect took too long: %v", time.Since(t0))
	tbFailIf(t, !isIndirectMeshAddr(UnderlayAddr{Underlay: "tailcat"}), "UnderlayAddr must be classified as indirect")
	tbFailIf(t, !isIndirectMeshAddr(RelayAddr{Peer: idB.PeerID}), "RelayAddr must be classified as indirect")
	tbFailIf(t, isIndirectMeshAddr(&net.UDPAddr{IP: net.ParseIP("2409::1"), Port: 4789}), "Direct UDPAddr must not be indirect")
}
