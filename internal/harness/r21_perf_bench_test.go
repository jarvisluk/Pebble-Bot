package harness

import (
	"bot-hub/internal/secretstore"
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func makeR21Secrets(n int) []string {
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = fmt.Sprintf("sk-pebble-secret-token-%02d-abcdef123456", i)
	}
	return out
}

var r21CleanLine = strings.Repeat("assistant streaming output chunk with normal text and code identifiers; ", 8)
var r21CleanBytes = []byte(r21CleanLine)

func BenchmarkR21RedactString_Clean(b *testing.B) {
	secrets := makeR21Secrets(16)
	if got := RedactString(r21CleanLine, secrets); got != r21CleanLine {
		b.Fatal("clean string unexpectedly modified")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := RedactString(r21CleanLine, secrets); len(got) == 0 {
			b.Fatal("empty result")
		}
	}
}

func BenchmarkR21RedactBytes_Clean(b *testing.B) {
	secrets := makeR21Secrets(16)
	if got := RedactBytes(r21CleanBytes, secrets); len(got) != len(r21CleanBytes) {
		b.Fatal("clean bytes unexpectedly modified")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := RedactBytes(r21CleanBytes, secrets); len(got) == 0 {
			b.Fatal("empty result")
		}
	}
}

func BenchmarkR21RedactLineBytes_Clean(b *testing.B) {
	secrets := makeR21Secrets(16)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := redactLineBytes(r21CleanBytes, secrets); len(got) == 0 {
			b.Fatal("empty result")
		}
	}
}

func BenchmarkR21RedactLineBytesExpanded_Clean(b *testing.B) {
	expanded := expandRedactSecrets(makeR21Secrets(16))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := redactBytesWithExpanded(r21CleanBytes, expanded); len(got) == 0 {
			b.Fatal("empty result")
		}
	}
}

func BenchmarkR21RedactStringExpanded_Clean(b *testing.B) {
	expanded := expandRedactSecrets(makeR21Secrets(16))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := redactStringWithExpanded(r21CleanLine, expanded); len(got) == 0 {
			b.Fatal("empty result")
		}
	}
}

func TestR21_RedactParityAndNoLeak(t *testing.T) {
	secrets := append(makeR21Secrets(16), "x", "ab", "123")
	if got := RedactString(r21CleanLine, secrets); got != r21CleanLine {
		t.Fatalf("clean string modified: %q", got)
	}
	if got := RedactBytes(r21CleanBytes, secrets); !bytes.Equal(got, r21CleanBytes) {
		t.Fatalf("clean bytes modified: %q", string(got))
	}

	// Secret present at start, middle, and end.
	for _, idx := range []int{0, 7, 15} {
		sec := secrets[idx]
		input := "prefix " + sec + " suffix"
		out := RedactString(input, secrets)
		if strings.Contains(out, sec) {
			t.Fatalf("secret leaked in RedactString: %q", out)
		}
		outB := RedactBytes([]byte(input), secrets)
		if bytes.Contains(outB, []byte(sec)) {
			t.Fatalf("secret leaked in RedactBytes: %q", string(outB))
		}
		outL := redactLineBytes([]byte(input), secrets)
		if bytes.Contains(outL, []byte(sec)) {
			t.Fatalf("secret leaked in redactLineBytes: %q", string(outL))
		}
	}

	// Short secrets (< minRedactSecretBytes) must not trigger redaction.
	if got := RedactString("value ab and 123 here", secrets); got != "value ab and 123 here" {
		t.Fatalf("short secret unexpectedly redacted: %q", got)
	}

	// Concurrent safety.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			sec := secrets[id%16]
			for i := 0; i < 50; i++ {
				if i%5 == 0 {
					if strings.Contains(RedactString("tok="+sec, secrets), sec) {
						t.Errorf("concurrent secret leak")
						return
					}
				} else {
					if RedactString(r21CleanLine, secrets) != r21CleanLine {
						t.Errorf("concurrent clean modification")
						return
					}
				}
			}
		}(g)
	}
	wg.Wait()
}

func legacyRedactReference(data []byte, secrets []string) []byte {
	norm := NormalizeRedactSecrets(secrets)
	if len(data) == 0 || len(norm) == 0 {
		return data
	}
	var buf bytes.Buffer
	rw := secretstore.NewRedactWriter(&buf, norm)
	_, _ = rw.Write(data)
	_ = rw.Flush()
	return buf.Bytes()
}

func TestR21_RedactTrailingNewlineParity(t *testing.T) {
	cases := []struct {
		name    string
		secrets []string
		inputs  []string
	}{
		{
			name:    "trailing_lf_and_crlf",
			secrets: []string{"super-secret-value\n", "other-token-xyz\r\n"},
			inputs: []string{
				"token=super-secret-value",
				"line1\ntoken=super-secret-value",
				"hdr=other-token-xyz&ok=1",
				"clean output without any token",
			},
		},
		{
			name:    "short_trimmed_after_min_raw_len",
			secrets: []string{"abc\n", "xy\r\n", "z\r\n\n"},
			inputs: []string{
				"token=abc",
				"pair=xy!",
				"char=z.",
				"clean=12345",
			},
		},
		{
			name:    "all_crlf_secret",
			secrets: []string{"\r\n\r\n"},
			inputs: []string{
				"a\r\n\r\nb",
				"single\r\nline",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, in := range tc.inputs {
				want := string(legacyRedactReference([]byte(in), tc.secrets))
				if got := RedactString(in, tc.secrets); got != want {
					t.Fatalf("RedactString(%q) = %q, want %q", in, got, want)
				}
				if gotB := string(RedactBytes([]byte(in), tc.secrets)); gotB != want {
					t.Fatalf("RedactBytes(%q) = %q, want %q", in, gotB, want)
				}
				if gotL := string(redactLineBytes([]byte(in), tc.secrets)); gotL != want {
					t.Fatalf("redactLineBytes(%q) = %q, want %q", in, gotL, want)
				}
			}
		})
	}
}
