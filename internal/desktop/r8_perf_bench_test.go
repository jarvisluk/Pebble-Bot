package desktop

import (
	"context"
	"hash/fnv"
	"strconv"
	"strings"
	"testing"
)

func TestR8FrameHashParity(t *testing.T) {
	t.Parallel()
	cases := []string{
		"",
		"A",
		"pebble-r8-frame-hash-check",
		strings.Repeat("ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+/", 4096),
	}
	for _, s := range cases {
		want := ""
		if s != "" {
			h := fnv.New64a()
			_, _ = h.Write([]byte(s))
			want = strconv.FormatUint(h.Sum64(), 16)
		}
		if got := FrameHash(s); got != want {
			t.Fatalf("FrameHash len=%d got %q, want %q", len(s), got, want)
		}
		if got := FrameBytesHash([]byte(s)); got != want {
			t.Fatalf("FrameBytesHash len=%d got %q, want %q", len(s), got, want)
		}
	}
}

func BenchmarkR8FrameHash256KB(b *testing.B) {
	b64 := strings.Repeat("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", 4096)
	b.ReportAllocs()
	b.SetBytes(int64(len(b64)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = FrameHash(b64)
	}
}

func BenchmarkR8EngineDisplayMetrics(b *testing.B) {
	eng := NewEngine()
	defer eng.Close()
	ctx := context.Background()
	_ = eng.DisplayMetrics(ctx)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = eng.DisplayMetrics(ctx)
	}
}
