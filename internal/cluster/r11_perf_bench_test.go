package cluster

import (
	"testing"
	"time"
)

func BenchmarkR11RenderedStatusCache_GetEncodedParallel(b *testing.B) {
	rc := NewRenderedStatusCache(42, time.Now(), 1, 7, "base")
	payload := []byte(`{"role":"active","peers":3}`)
	rc.PutEncoded("client-a", payload, 8)
	rc.PutEncoded("client-b", payload, 8)
	rc.PutEncoded("client-c", payload, 8)

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			raw, ok := rc.GetEncoded("client-b")
			if !ok || len(raw) == 0 {
				b.Fatal("expected hit")
			}
		}
	})
}
