package harness

import (
	"strings"
	"testing"
)

func BenchmarkStringDigest(b *testing.B) {
	input := strings.Repeat("You are a helpful coding assistant with access to repository tools.\n", 256)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = stringDigest(input)
	}
}
