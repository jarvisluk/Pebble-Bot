package harness

import (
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
