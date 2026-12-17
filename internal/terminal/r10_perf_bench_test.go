package terminal

import (
	"strings"
	"testing"
)

func BenchmarkR10StripANSIDirty256KB(b *testing.B) {
	line := "\x1b[32m[OK]\x1b[0m \x1b[1mbot-hub/internal/desktop/stream_hub.go\x1b[0m: compiled in 12ms   \r\n"
	raw := strings.Repeat(line, (256*1024)/len(line))
	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if StripANSI(raw) == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkR10RedactSecretsBuildLog256KB(b *testing.B) {
	// Realistic build log containing '=' plus benign words ('keyword', 'bypass', 'tokens')
	// that previously triggered full-buffer regexp NFA scanning even with zero secrets.
	line := "GOOS=darwin GOARCH=arm64 pkg=internal/desktop keyword=stream bypass=false tokens=128 elapsed=12ms\n"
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

func BenchmarkR10CleanForBotDirty256KB(b *testing.B) {
	line := "\x1b[36mbuild\x1b[0m GOOS=darwin keyword=ok bypass=0 tokens=42 status=pass   \r\n"
	raw := strings.Repeat(line, (256*1024)/len(line))
	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if CleanForBot(raw) == "" {
			b.Fatal("empty")
		}
	}
}

func TestR10StripANSIAndRedactParity(t *testing.T) {
	t.Parallel()
	// CSI + CRLF + trailing spaces + blank line collapsing.
	in := "\x1b[32mhello\x1b[0m   \r\n\r\n\r\nfoo\rbar\r\nab\x08c\r\n"
	want := "hello\n\nbar\nac"
	if got := StripANSI(in); got != want {
		t.Fatalf("StripANSI mismatch:\ngot:  %q\nwant: %q", got, want)
	}

	// Multi-line OSC fallback must match full-buffer stripping.
	mlOSC := "before\x1b]0;title\nwith newline\x07after"
	if got := StripANSI(mlOSC); got != "beforeafter" {
		t.Fatalf("multiline OSC mismatch: got %q, want %q", got, "beforeafter")
	}

	// Secret redaction parity across all patterns + benign log pass-through.
	benign := "GOOS=darwin keyword=foo bypass=12345678 tokens=abcdef123456"
	if got := RedactSecrets(benign); got != benign {
		t.Fatalf("benign log unexpectedly redacted: %q", got)
	}
	cases := [][2]string{
		{"Authorization: Bearer abcdef1234567890", "Authorization: Bearer [REDACTED]"},
		{"api_key=supersecret123", "api_key=[REDACTED]"},
		{"PEBBLE_API_TOKEN = tok_123456789", "PEBBLE_API_TOKEN = [REDACTED]"},
		{"passwd=mysecretpw", "passwd=[REDACTED]"},
		{"password=12345", "password=12345"}, // < 6 chars not redacted
		{"my_api_key=supersecret123", "my_api_key=supersecret123"}, // word boundary respected
		{"-----BEGIN RSA PRIVATE KEY-----\nabc\n-----END RSA PRIVATE KEY-----", "[REDACTED PRIVATE KEY]"},
	}
	for _, tc := range cases {
		if got := RedactSecrets(tc[0]); got != tc[1] {
			t.Fatalf("RedactSecrets(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}
