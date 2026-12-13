package mesh

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"
)

func TestMultiStreamConcurrentMuxNoHeadOfLineBlocking(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	server, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("server node: %v", err)
	}
	defer func() { _ = server.Close() }()

	client, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("client node: %v", err)
	}
	defer func() { _ = client.Close() }()

	// StreamBlobCAS intentionally blocks until released to prove other QUIC streams
	// are completely unaffected (no head-of-line blocking).
	unblockSlow := make(chan struct{})
	slowEntered := make(chan struct{})
	server.HandleStream(StreamBlobCAS, func(sctx context.Context, _ PeerID, stream io.ReadWriteCloser) {
		close(slowEntered)
		select {
		case <-unblockSlow:
		case <-sctx.Done():
			return
		}
		_, _ = io.WriteString(stream, "slow-done")
	})

	// Register echo handlers across multiple stream kinds.
	echoHandler := func(_ context.Context, _ PeerID, stream io.ReadWriteCloser) {
		_, _ = io.Copy(stream, stream)
	}
	for _, kind := range []StreamKind{StreamEventSync, StreamAgentTurn, StreamGitPack, StreamPTY, StreamHTTP} {
		server.HandleStream(kind, echoHandler)
	}

	// Symmetric P2P: register a handler on the client too so the server can open streams back!
	client.HandleStream(StreamEventSync, func(_ context.Context, peer PeerID, stream io.ReadWriteCloser) {
		_, _ = fmt.Fprintf(stream, "reverse-from-%s", peer.ShortString())
	})

	client.AddPeer(server.PeerID(), server.LocalAddr().String())

	// Open the stalled slow stream first.
	slowStream, err := client.OpenStream(ctx, server.PeerID(), StreamBlobCAS)
	if err != nil {
		t.Fatalf("open slow StreamBlobCAS: %v", err)
	}
	defer func() { _ = slowStream.Close() }()

	select {
	case <-slowEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("slow stream handler was not invoked")
	}

	// Concurrently run 16 fast echo streams across 4 different StreamKinds while StreamBlobCAS is stalled.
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

	// Verify server can initiate a reverse stream back to client over the same pooled QUIC connection.
	revStream, err := server.OpenStream(ctx, client.PeerID(), StreamEventSync)
	if err != nil {
		t.Fatalf("server reverse OpenStream: %v", err)
	}
	revData, err := io.ReadAll(revStream)
	_ = revStream.Close()
	if err != nil {
		t.Fatalf("read reverse stream: %v", err)
	}
	wantRev := "reverse-from-" + server.PeerID().ShortString()
	if string(revData) != wantRev {
		t.Fatalf("reverse stream payload = %q, want %q", string(revData), wantRev)
	}

	// Release slow stream and verify it completes cleanly.
	close(unblockSlow)
	slowOut, err := io.ReadAll(slowStream)
	if err != nil {
		t.Fatalf("read slow stream: %v", err)
	}
	if string(slowOut) != "slow-done" {
		t.Fatalf("slow stream payload = %q, want slow-done", string(slowOut))
	}
}

func TestConnectionPoolingAndAutoReconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	server, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("server node: %v", err)
	}
	defer func() { _ = server.Close() }()

	client, err := NewNode(NodeConfig{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("client node: %v", err)
	}
	defer func() { _ = client.Close() }()

	client.AddPeer(server.PeerID(), server.LocalAddr().String())

	conn1, err := client.DialPeer(ctx, server.PeerID())
	if err != nil {
		t.Fatalf("DialPeer 1: %v", err)
	}
	conn2, err := client.DialPeer(ctx, server.PeerID())
	if err != nil {
		t.Fatalf("DialPeer 2: %v", err)
	}
	if conn1 != conn2 {
		t.Fatal("expected DialPeer to reuse pooled QUIC connection")
	}
	// Complete one round-trip so the server has accepted and registered conn1.
	if _, err := client.Ping(ctx, server.PeerID()); err != nil {
		t.Fatalf("initial Ping: %v", err)
	}

	// Simulate an abrupt connection drop from the server side.
	server.DisconnectPeer(client.PeerID())
	// Wait briefly for CONNECTION_CLOSE to propagate to client.
	deadline := time.Now().Add(2 * time.Second)
	for conn1.Context().Err() == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	// OpenStream / Ping must transparently redial and succeed on a fresh QUIC connection.
	if _, err := client.Ping(ctx, server.PeerID()); err != nil {
		t.Fatalf("Ping after forced disconnect failed to auto-reconnect: %v", err)
	}
	conn3, err := client.DialPeer(ctx, server.PeerID())
	if err != nil {
		t.Fatalf("DialPeer after reconnect: %v", err)
	}
	if conn3 == conn1 {
		t.Fatal("expected a brand-new QUIC connection after reconnect")
	}
}

func TestMagicConnStatelessUDPRelayFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	relaySrv, err := StartUDPRelayServer("127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartUDPRelayServer: %v", err)
	}
	defer func() { _ = relaySrv.Close() }()

	idA, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("idA: %v", err)
	}
	idB, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("idB: %v", err)
	}

	relayA, err := NewUDPRelayClient(idA.PeerID, relaySrv.Addr().String())
	if err != nil {
		t.Fatalf("relayA: %v", err)
	}
	relayB, err := NewUDPRelayClient(idB.PeerID, relaySrv.Addr().String())
	if err != nil {
		t.Fatalf("relayB: %v", err)
	}

	nodeA, err := NewNode(NodeConfig{
		Identity:          idA,
		ListenAddr:        "127.0.0.1:0",
		Relay:             relayA,
		DirectDialTimeout: 250 * time.Millisecond,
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

	// Wait briefly for relay registration packets to arrive on localhost.
	time.Sleep(50 * time.Millisecond)

	// Register NO direct UDP address for nodeB: nodeA MUST fall back to RelayAddr!
	nodeB.HandleStream(StreamEventSync, func(_ context.Context, peer PeerID, stream io.ReadWriteCloser) {
		data, _ := io.ReadAll(stream)
		_, _ = fmt.Fprintf(stream, "relayed:%s:%s", peer.ShortString(), string(data))
	})

	st, err := nodeA.OpenStream(ctx, idB.PeerID, StreamEventSync)
	if err != nil {
		t.Fatalf("OpenStream via relay fallback: %v", err)
	}
	if _, err := io.WriteString(st, "hello-over-relay"); err != nil {
		t.Fatalf("write relay stream: %v", err)
	}
	if cw, ok := st.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	got, err := io.ReadAll(st)
	_ = st.Close()
	if err != nil {
		t.Fatalf("read relay stream: %v", err)
	}
	want := fmt.Sprintf("relayed:%s:hello-over-relay", idA.PeerID.ShortString())
	if string(got) != want {
		t.Fatalf("relayed payload = %q, want %q", string(got), want)
	}

	// Verify the pooled connection truly went through RelayAddr.
	conn, err := nodeA.DialPeer(ctx, idB.PeerID)
	if err != nil {
		t.Fatalf("DialPeer over relay: %v", err)
	}
	if conn.RemoteAddr().Network() != "mesh-relay" {
		t.Fatalf("remote addr network = %q, want mesh-relay", conn.RemoteAddr().Network())
	}

	// Ping also succeeds over the relayed QUIC connection.
	if _, err := nodeA.Ping(ctx, idB.PeerID); err != nil {
		t.Fatalf("Ping over relay: %v", err)
	}
}
