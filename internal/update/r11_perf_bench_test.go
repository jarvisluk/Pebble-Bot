package update

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkR11IsNewer(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !IsNewer("0.2.296", "0.2.295") {
			b.Fatal("expected newer")
		}
	}
}

func BenchmarkR11ParseVersion_Clean(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v, ok := ParseVersion("0.2.296")
		if !ok || v.Patch != 296 {
			b.Fatal("unexpected version")
		}
	}
}

func BenchmarkR11ParseSHA256Sums(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&sb, "%064x  pebble_0.2.296_asset_%02d.tar.gz\n", i+1, i)
	}
	raw := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sums := ParseSHA256Sums(raw)
		if len(sums) != 20 {
			b.Fatalf("expected 20 sums, got %d", len(sums))
		}
	}
}
