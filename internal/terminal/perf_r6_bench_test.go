package terminal

import (
	"bytes"
	"strings"
	"testing"
)

func makeBenchTerminalOutput(totalBytes int) string {
	line := "\x1b[32m[INFO]\x1b[0m compiling package bot-hub/internal/desktop/stream_hub.go (elapsed 12ms)\r\n"
	var b strings.Builder
	b.Grow(totalBytes + len(line))
	for b.Len() < totalBytes {
		b.WriteString(line)
	}
	return b.String()
}

func BenchmarkSessionAppendOutputSteadyState(b *testing.B) {
	sess := &Session{
		id:     "bench_term",
		status: StatusRunning,
		subs:   make(map[uint64]chan []byte),
		doneCh: make(chan struct{}),
	}
	chunk := bytes.Repeat([]byte("a"), 4096)
	// Fill ring/scrollback to full 256KB steady state.
	for i := 0; i < (defaultReplayCapBytes/len(chunk))+4; i++ {
		sess.appendOutput(chunk)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(chunk)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sess.appendOutput(chunk)
	}
}

func BenchmarkSessionAppendOutputSmallChunksSteadyState(b *testing.B) {
	sess := &Session{
		id:     "bench_term_small",
		status: StatusRunning,
		subs:   make(map[uint64]chan []byte),
		doneCh: make(chan struct{}),
	}
	seed := bytes.Repeat([]byte("x"), 4096)
	for i := 0; i < (defaultReplayCapBytes/len(seed))+4; i++ {
		sess.appendOutput(seed)
	}
	line := []byte("2026-12-18T03:00:00Z INFO compiling module chunk_42.go ok (1.2ms)\r\n")
	b.ReportAllocs()
	b.SetBytes(int64(len(line)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sess.appendOutput(line)
	}
}

func BenchmarkCleanForBot256KB(b *testing.B) {
	raw := makeBenchTerminalOutput(256 * 1024)
	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = CleanForBot(raw)
	}
}

func BenchmarkTailLinesAndBytes256KB(b *testing.B) {
	raw := strings.Repeat("INFO line payload with some realistic terminal log text here\n", 4200)
	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = TailLinesAndBytes(raw, 120, 16*1024)
	}
}

func BenchmarkReadOutput256KB(b *testing.B) {
	sess := &Session{
		id:     "bench_read",
		status: StatusRunning,
		subs:   make(map[uint64]chan []byte),
		doneCh: make(chan struct{}),
	}
	raw := []byte(makeBenchTerminalOutput(256 * 1024))
	sess.appendOutput(raw)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _ = sess.ReadOutput(120, 16*1024)
	}
}

func TestByteRingWrapAroundAndOversized(t *testing.T) {
	r := byteRing{cap: 6}
	r.write([]byte("abcd"))
	if got := string(r.snapshot()); got != "abcd" {
		t.Fatalf("got %q, want %q", got, "abcd")
	}
	r.write([]byte("efgh"))
	if got := string(r.snapshot()); got != "cdefgh" {
		t.Fatalf("wrapped got %q, want %q", got, "cdefgh")
	}
	r.write([]byte("0123456789"))
	if got := string(r.snapshot()); got != "456789" {
		t.Fatalf("oversized got %q, want %q", got, "456789")
	}
	r.write([]byte("xy"))
	if got := string(r.snapshot()); got != "6789xy" {
		t.Fatalf("post-oversized got %q, want %q", got, "6789xy")
	}
}

func TestSanitizeAndTailEdgeCases(t *testing.T) {
	in := "\x1b]0;Window Title\x07\x1b[32mhello\x1b[0m\rworld\n\n\n\nline2\r\nAuthorization: Bearer secret_token_1234567890\n"
	got := CleanForBot(in)
	if strings.Contains(got, "Window Title") || strings.Contains(got, "\x1b") {
		t.Fatalf("ANSI/OSC leaked: %q", got)
	}
	if !strings.Contains(got, "world\n\nline2\n") {
		t.Fatalf("CR/blank-line collapse mismatch: %q", got)
	}
	if strings.Contains(got, "secret_token_1234567890") || !strings.Contains(got, "Bearer [REDACTED]") {
		t.Fatalf("secret not redacted: %q", got)
	}

	tail, trunc := TailLinesAndBytes("a\nb\nc\nd", 2, 1024)
	if !trunc || tail != "c\nd" {
		t.Fatalf("TailLinesAndBytes lines got (%q, %v), want (%q, true)", tail, trunc, "c\nd")
	}
	tail2, trunc2 := TailLinesAndBytes("abcdef", 10, 3)
	if !trunc2 || tail2 != "def" {
		t.Fatalf("TailLinesAndBytes bytes got (%q, %v), want (%q, true)", tail2, trunc2, "def")
	}
}
