package mesh

import (
	"context"
	"encoding/binary"
	"net"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func BenchmarkRelayAuthHMAC(b *testing.B) {
	key := []byte("enterprise-relay-secret-token-2026")
	body := make([]byte, 1280)
	for i := range body {
		body[i] = byte(i)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = computeRelayAuthTag(key, body)
	}
}

func BenchmarkRelayAuthHMACPooled(b *testing.B) {
	key := []byte("enterprise-relay-secret-token-2026")
	pool := newRelayHMACPool(key)
	body := make([]byte, 1280)
	for i := range body {
		body[i] = byte(i)
	}
	var tag [relayAuthTagSize]byte
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pool.writeTag(tag[:], body)
	}
}

func BenchmarkRelayWSSLatency(b *testing.B) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	idA, err := GenerateIdentity()
	if err != nil {
		b.Fatal(err)
	}
	idB, err := GenerateIdentity()
	if err != nil {
		b.Fatal(err)
	}

	srv := NewWSSRelayServer(WSSRelayConfig{PingInterval: 30 * time.Second})
	defer func() { _ = srv.Close() }()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	cliA, err := NewWSSRelayClient(ctx, idA.PeerID, ts.URL, WSSRelayClientOptions{Identity: idA})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = cliA.Close() }()

	cliB, err := NewWSSRelayClient(ctx, idB.PeerID, ts.URL, WSSRelayClientOptions{Identity: idB})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = cliB.Close() }()

	payload := make([]byte, 1200)
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if err := cliA.Send(ctx, idB.PeerID, payload); err != nil {
			b.Fatal(err)
		}
		if _, _, err := cliB.Receive(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRelayWSSThroughput(b *testing.B) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	idA, err := GenerateIdentity()
	if err != nil {
		b.Fatal(err)
	}
	idB, err := GenerateIdentity()
	if err != nil {
		b.Fatal(err)
	}

	srv := NewWSSRelayServer(WSSRelayConfig{
		SendQueueSize: 4096,
		PingInterval:  30 * time.Second,
	})
	defer func() { _ = srv.Close() }()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	cliA, err := NewWSSRelayClient(ctx, idA.PeerID, ts.URL, WSSRelayClientOptions{Identity: idA})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = cliA.Close() }()

	cliB, err := NewWSSRelayClient(ctx, idB.PeerID, ts.URL, WSSRelayClientOptions{Identity: idB})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = cliB.Close() }()

	const batchSize = 64
	payload := make([]byte, 1200)
	b.ReportAllocs()
	b.SetBytes(int64(len(payload) * batchSize))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		var wg sync.WaitGroup
		wg.Add(1)
		var recvErr error
		go func() {
			defer wg.Done()
			for j := 0; j < batchSize; j++ {
				if _, _, err := cliB.Receive(ctx); err != nil {
					recvErr = err
					return
				}
			}
		}()
		for j := 0; j < batchSize; j++ {
			if err := cliA.Send(ctx, idB.PeerID, payload); err != nil {
				b.Fatal(err)
			}
		}
		wg.Wait()
		if recvErr != nil {
			b.Fatal(recvErr)
		}
	}
}

func BenchmarkRelayUDPThroughput(b *testing.B) {
	benchmarkRelayUDPThroughput(b, "")
}

func BenchmarkRelayUDPAuthThroughput(b *testing.B) {
	benchmarkRelayUDPThroughput(b, "bench-udp-secret")
}

func benchmarkRelayUDPThroughput(b *testing.B, token string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	idA, err := GenerateIdentity()
	if err != nil {
		b.Fatal(err)
	}
	idB, err := GenerateIdentity()
	if err != nil {
		b.Fatal(err)
	}

	srv, err := StartUDPRelayServerWithConfig(UDPRelayConfig{
		ListenAddr:       "127.0.0.1:0",
		AuthToken:        token,
		MaxPacketsPerSec: 10000000,
	})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = srv.Close() }()

	cliA, err := NewUDPRelayClientWithToken(idA.PeerID, srv.Addr().String(), token)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = cliA.Close() }()
	if err := cliA.WaitRegistered(ctx); err != nil {
		b.Fatal(err)
	}

	cliB, err := NewUDPRelayClientWithToken(idB.PeerID, srv.Addr().String(), token)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = cliB.Close() }()
	if err := cliB.WaitRegistered(ctx); err != nil {
		b.Fatal(err)
	}

	payload := make([]byte, 1200)
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		// Unique sequence to avoid replay cache collision on authenticated UDP forward
		binary.BigEndian.PutUint64(payload[:8], uint64(i+1))
		if err := cliA.Send(ctx, idB.PeerID, payload); err != nil {
			b.Fatal(err)
		}
		if _, _, err := cliB.Receive(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRelayDialFailover(b *testing.B) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	idA, err := GenerateIdentity()
	if err != nil {
		b.Fatal(err)
	}

	// Simulate blackholed UDP port (UDP blocked by enterprise firewall)
	deadPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	deadUDPAddr := deadPC.LocalAddr().String()
	_ = deadPC.Close()

	wssSrv := NewWSSRelayServer(WSSRelayConfig{AuthToken: "failover-tok", PingInterval: 30 * time.Second})
	defer func() { _ = wssSrv.Close() }()
	ts := httptest.NewServer(wssSrv.Handler())
	defer ts.Close()

	spec := "udp://" + deadUDPAddr + "," + ts.URL

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rt, err := DialRelayWithIdentity(ctx, idA, spec, "failover-tok")
		if err != nil {
			b.Fatal(err)
		}
		_ = rt.Close()
	}
}
