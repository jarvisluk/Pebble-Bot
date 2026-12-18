package terminal

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestR13ReadOutputTailWindowParity(t *testing.T) {
	s := buildBenchTranscriptSession(256 * 1024)
	fullRaw := s.transcript.sliceString(0)
	wantOut, wantTrunc := TailLinesAndBytes(CleanForBot(fullRaw), 120, 16*1024)
	gotOut, _, gotTrunc := s.ReadOutput(120, 16*1024)
	if gotOut != wantOut || gotTrunc != wantTrunc {
		t.Fatalf("ReadOutput(120,16KB) mismatch: trunc got=%v want=%v, len got=%d want=%d", gotTrunc, wantTrunc, len(gotOut), len(wantOut))
	}

	// Cross-boundary private key must still be redacted via fallback.
	sKey := &Session{
		id:         "term-key",
		status:     StatusRunning,
		replay:     newByteRing(defaultReplayCapBytes),
		transcript: newByteRing(defaultTranscriptCapBytes),
	}
	var keyBuf bytes.Buffer
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&keyBuf, "prefix line %04d padding text to exceed tail window\n", i)
	}
	keyBuf.WriteString("-----BEGIN RSA PRIVATE KEY-----\n")
	for i := 0; i < 800; i++ {
		fmt.Fprintf(&keyBuf, "MIIEpAIBAAKCAQEAline%04dSECRETKEYDATA0123456789ABCDEF\n", i)
	}
	keyBuf.WriteString("-----END RSA PRIVATE KEY-----\nafter key line\n")
	sKey.appendOutput(keyBuf.Bytes())
	gotKeyOut, _, _ := sKey.ReadOutput(20, 4096)
	if strings.Contains(gotKeyOut, "SECRETKEYDATA") || !strings.Contains(gotKeyOut, "[REDACTED PRIVATE KEY]") {
		t.Fatalf("cross-boundary private key was not redacted: %q", gotKeyOut)
	}

	// Trailing blank lines must fall back to recover earlier non-blank lines.
	sBlank := &Session{
		id:         "term-blank",
		status:     StatusRunning,
		replay:     newByteRing(defaultReplayCapBytes),
		transcript: newByteRing(defaultTranscriptCapBytes),
	}
	sBlank.appendOutput([]byte("important earlier line\n" + strings.Repeat("\n", 80*1024)))
	gotBlankOut, _, _ := sBlank.ReadOutput(20, 4096)
	if !strings.Contains(gotBlankOut, "important earlier line") {
		t.Fatalf("expected fallback to recover earlier line, got %q", gotBlankOut)
	}
}

func buildBenchTranscriptSession(totalBytes int) *Session {
	s := &Session{
		id:         "term-bench",
		botID:      "bot-1",
		target:     "local",
		cwd:        "/tmp",
		status:     StatusRunning,
		replay:     newByteRing(defaultReplayCapBytes),
		transcript: newByteRing(defaultTranscriptCapBytes),
	}
	var buf bytes.Buffer
	for line := 0; buf.Len() < totalBytes; line++ {
		fmt.Fprintf(&buf, "\x1b[32m[INFO]\x1b[0m build step %05d: compiled package internal/module_%02d in 14.2ms\r\n", line, line%40)
	}
	s.appendOutput(buf.Bytes())
	return s
}

func BenchmarkR13SessionReadOutputLargeTranscript(b *testing.B) {
	s := buildBenchTranscriptSession(256 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, _, trunc := s.ReadOutput(120, 16*1024)
		if out == "" || !trunc {
			b.Fatalf("unexpected ReadOutput result: len=%d trunc=%v", len(out), trunc)
		}
	}
}

func BenchmarkR13SessionReadOutputSmallTail(b *testing.B) {
	s := buildBenchTranscriptSession(256 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, _, trunc := s.ReadOutput(20, 4096)
		if out == "" || !trunc {
			b.Fatalf("unexpected ReadOutput result: len=%d trunc=%v", len(out), trunc)
		}
	}
}
