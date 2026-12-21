package eventlog

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type countingConn struct {
	net.Conn
	written atomic.Int64
}

func (c *countingConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.written.Add(int64(n))
	return n, err
}

func TestReconcileCompressedWireSavings(t *testing.T) {
	t.Parallel()
	_, privA, _ := ed25519.GenerateKey(rand.Reader)
	_, privB, _ := ed25519.GenerateKey(rand.Reader)
	dir := t.TempDir()
	logA, err := Open(filepath.Join(dir, "a.db"), privA)
	if err != nil {
		t.Fatalf("open A: %v", err)
	}
	defer func() { _ = logA.Close() }()
	logB, err := Open(filepath.Join(dir, "b.db"), privB)
	if err != nil {
		t.Fatalf("open B: %v", err)
	}
	defer func() { _ = logB.Close() }()

	ctx := context.Background()
	sampleBody := strings.Repeat("The quick brown fox jumps over the lazy dog over WAN. ", 8)
	var rawTotal int
	for i := 0; i < 600; i++ {
		payload := []byte(fmt.Sprintf(`{"botId":"assistant","seq":%d,"content":%q}`, i, sampleBody))
		rawTotal += len(payload)
		if _, err := logA.AppendLocal(ctx, "msg:assistant", "msg.create", payload); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}

	c1, c2 := net.Pipe()
	cc1 := &countingConn{Conn: c1}
	cc2 := &countingConn{Conn: c2}
	defer func() { _ = c1.Close(); _ = c2.Close() }()

	var wg sync.WaitGroup
	var stA, stB ReconcileStats
	var errA, errB error
	wg.Add(2)
	go func() {
		defer wg.Done()
		stA, errA = logA.Reconcile(ctx, cc1, logB.PeerID())
	}()
	go func() {
		defer wg.Done()
		stB, errB = logB.Reconcile(ctx, cc2, logA.PeerID())
	}()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("reconcile errors: A=%v B=%v", errA, errB)
	}
	if stA.Sent != 600 || stB.Received != 600 {
		t.Fatalf("expected 600 sent/received, got sent=%d recv=%d", stA.Sent, stB.Received)
	}
	wireBytes := cc1.written.Load() + cc2.written.Load()
	if wireBytes >= int64(rawTotal/3) {
		t.Fatalf("expected compressed wire bytes (%d) << raw payloads (%d)", wireBytes, rawTotal)
	}
}

func TestReconcileFrameCompressionSafety(t *testing.T) {
	t.Parallel()
	msg := reconcileMsg{WantIDs: make([][32]byte, 32)}
	for i := range msg.WantIDs {
		msg.WantIDs[i][0] = byte(i)
	}
	var buf bytes.Buffer
	if err := writeFramedCBORWithCompress(&buf, msg, true); err != nil {
		t.Fatalf("write compressed: %v", err)
	}
	var decoded reconcileMsg
	if err := readFramedCBORWithCompress(bytes.NewReader(buf.Bytes()), &decoded, false); !errors.Is(err, ErrInvalidReconcileFrame) {
		t.Fatalf("expected ErrInvalidReconcileFrame when allowCompress=false, got %v", err)
	}
	if err := readFramedCBORWithCompress(bytes.NewReader(buf.Bytes()), &decoded, true); err != nil {
		t.Fatalf("read compressed: %v", err)
	}
	if len(decoded.WantIDs) != 32 {
		t.Fatalf("decoded WantIDs = %d, want 32", len(decoded.WantIDs))
	}

	var bomb bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&bomb, gzip.BestSpeed)
	zeros := make([]byte, 1<<20)
	for i := 0; i < 17; i++ {
		_, _ = gz.Write(zeros)
	}
	_ = gz.Close()
	frame := make([]byte, 4+bomb.Len())
	binary.BigEndian.PutUint32(frame[:4], uint32(bomb.Len())|reconcileCompressedMask)
	copy(frame[4:], bomb.Bytes())
	var out reconcileMsg
	if err := readFramedCBORWithCompress(bytes.NewReader(frame), &out, true); !errors.Is(err, ErrInvalidReconcileFrame) {
		t.Fatalf("expected ErrInvalidReconcileFrame for zip bomb, got %v", err)
	}

	var legacyHello [reconcileHelloSize]byte
	copy(legacyHello[0:4], reconcileHelloMagic)
	legacyHello[4] = reconcileProtoVersion
	c1, c2 := net.Pipe()
	defer func() { _ = c1.Close(); _ = c2.Close() }()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	l, err := Open(filepath.Join(t.TempDir(), "legacy.db"), priv)
	if err != nil {
		t.Fatalf("open legacy: %v", err)
	}
	defer func() { _ = l.Close() }()
	_ = c1.SetDeadline(time.Now().Add(3 * time.Second))
	_ = c2.SetDeadline(time.Now().Add(3 * time.Second))
	go func() {
		var tmp [reconcileHelloSize]byte
		_, _ = io.ReadFull(c2, tmp[:])
		_, _ = c2.Write(legacyHello[:])
	}()
	_, _, compress, err := l.reconcileHandshake(c1, [32]byte{})
	if err != nil {
		t.Fatalf("legacy handshake: %v", err)
	}
	if compress {
		t.Fatal("expected compress=false when remote hello has flags=0")
	}
}
