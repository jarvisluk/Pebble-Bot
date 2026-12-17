package terminal

import (
	"strings"
	"testing"
	"time"
)

func TestR8StripANSICleanFastPathAndRedactParity(t *testing.T) {
	t.Parallel()
	clean := "line 1\nline 2\n\nline 3"
	if got := StripANSI(clean); got != clean {
		t.Fatalf("clean fast path mismatch: got %q, want %q", got, clean)
	}
	// Trailing whitespace or triple newline must NOT hit clean fast path.
	dirty := "line 1  \n\n\nline 2\n"
	wantDirty := "line 1\n\nline 2"
	if got := StripANSI(dirty); got != wantDirty {
		t.Fatalf("dirty path mismatch: got %q, want %q", got, wantDirty)
	}

	// RedactSecrets skips regex when '=' has no secret keyword, but still redacts real secrets.
	benign := "GOOS=darwin GOARCH=arm64 elapsed=12ms status=ok"
	if got := RedactSecrets(benign); got != benign {
		t.Fatalf("benign redacted unexpectedly: %q", got)
	}
	secret := "API_KEY=supersecretvalue12345"
	if got := RedactSecrets(secret); got != "API_KEY=[REDACTED]" {
		t.Fatalf("secret not redacted: %q", got)
	}
	passwd := "passwd = mypassword99"
	if got := RedactSecrets(passwd); got != "passwd = [REDACTED]" {
		t.Fatalf("passwd not redacted: %q", got)
	}
}

func BenchmarkR8StripANSIClean256KB(b *testing.B) {
	line := "[INFO] compiling package bot-hub/internal/desktop/stream_hub.go (elapsed=12ms)\n"
	raw := strings.TrimSuffix(strings.Repeat(line, (256*1024)/len(line)), "\n")
	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if StripANSI(raw) == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR8RedactSecretsNoSecret256KB(b *testing.B) {
	line := "GOOS=darwin GOARCH=arm64 pkg=internal/desktop elapsed=12ms status=ok\n"
	raw := strings.Repeat(line, (256*1024)/len(line))
	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if RedactSecrets(raw) == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR8SessionInfo(b *testing.B) {
	now := time.Now().UTC()
	sess := &Session{
		id:             "term_bench_1",
		botID:          "bot-1",
		title:          "workspace",
		target:         "local",
		cwd:            "/tmp",
		shell:          "/bin/zsh",
		status:         StatusRunning,
		cols:           120,
		rows:           40,
		createdAt:      now,
		createdAtStr:   now.Format(time.RFC3339),
		lastActivityAt: now,
	}
	_ = sess.Info()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = sess.Info()
	}
}
