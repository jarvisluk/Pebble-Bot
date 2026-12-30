package intranet

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"

	"github.com/jarvisluk/pebble-kit/mesh"
)

type fixedReqRWC struct {
	data []byte
	pos  int
}

func (r *fixedReqRWC) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	return n, nil
}
func (r *fixedReqRWC) Write(p []byte) (int, error) { return len(p), nil }
func (r *fixedReqRWC) Close() error                { return nil }

func BenchmarkPerf20261230fHandleStreamDiscover(b *testing.B) {
	srv := NewMeshServer(MeshServerOptions{
		Discover: func(context.Context) []DiscoveredService {
			return []DiscoveredService{
				{Port: 3000, Scheme: "http", Title: "Vite Dev"},
				{Port: 8080, Scheme: "http", Title: "API Server"},
			}
		},
	})
	ctx := context.Background()
	var peer mesh.PeerID
	req := []byte("{\"action\":\"discover\"}\n")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st := &fixedReqRWC{data: req}
		srv.HandleStream(ctx, peer, st)
	}
}

func BenchmarkPerf20261230fHandleStreamDialCoalesced(b *testing.B) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go func(conn net.Conn) {
				_, _ = io.Copy(io.Discard, conn)
				_ = conn.Close()
			}(c)
		}
	}()

	srv := NewMeshServer(MeshServerOptions{})
	ctx := context.Background()
	var peer mesh.PeerID
	req := []byte("{\"action\":\"dial\",\"port\":" + itoa(port) + "}\nGET / HTTP/1.1\r\nHost: localhost\r\n\r\n")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st := &fixedReqRWC{data: req}
		srv.HandleStream(ctx, peer, st)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestPerf20261230fHandleStreamDialCoalescedPrefix(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port

	gotCh := make(chan []byte, 1)
	go func() {
		c, aerr := ln.Accept()
		if aerr != nil {
			gotCh <- nil
			return
		}
		defer func() { _ = c.Close() }()
		raw, _ := io.ReadAll(c)
		gotCh <- raw
	}()

	payload := "GET /health HTTP/1.1\r\nHost: localhost\r\n\r\n"
	req := []byte("{\"action\":\"dial\",\"port\":" + itoa(port) + "}\n" + payload)
	srv := NewMeshServer(MeshServerOptions{})
	var peer mesh.PeerID
	srv.HandleStream(context.Background(), peer, &fixedReqRWC{data: req})

	got := <-gotCh
	if string(got) != payload {
		t.Fatalf("coalesced payload mismatch: got %q, want %q", string(got), payload)
	}
}

func TestPerf20261230fHandshakeLineBufferPool(t *testing.T) {
	t.Parallel()
	// Normal short line
	pr := handshakeReaderPool.Get().(*pooledHandshakeReader)
	pr.resetLimited(bytes.NewReader([]byte("{\"ok\":true}\nrest")), 4096)
	line, err := readHandshakeLine(pr.br)
	if err != nil {
		pr.release()
		t.Fatalf("unexpected err: %v", err)
	}
	if string(line) != "{\"ok\":true}\n" {
		pr.release()
		t.Fatalf("got %q", string(line))
	}
	if pr.br.Buffered() != len("rest") {
		pr.release()
		t.Fatalf("expected 4 buffered bytes, got %d", pr.br.Buffered())
	}
	pr.release()

	// Oversized line exceeding 4096-byte bufio buffer (ErrBufferFull fallback)
	longPayload := append(bytes.Repeat([]byte("a"), 5000), '\n')
	pr = handshakeReaderPool.Get().(*pooledHandshakeReader)
	pr.resetLimited(bytes.NewReader(longPayload), 8192)
	line, err = readHandshakeLine(pr.br)
	if err != nil {
		pr.release()
		t.Fatalf("long line err: %v", err)
	}
	if !bytes.Equal(line, longPayload) {
		pr.release()
		t.Fatalf("long line mismatch: got len %d, want %d", len(line), len(longPayload))
	}
	pr.release()
}
