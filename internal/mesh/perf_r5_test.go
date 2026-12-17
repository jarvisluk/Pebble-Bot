package mesh

import (
	"net"
	"sync"
	"testing"
	"time"
)

func TestMagicPathTracker_ConcurrentRecordTXRX(t *testing.T) {
	tracker := newMagicPathTracker()
	addrs := []*net.UDPAddr{
		{IP: net.ParseIP("203.0.113.10"), Port: 41641},
		{IP: net.ParseIP("203.0.113.11"), Port: 41642},
		{IP: net.ParseIP("2001:db8::1"), Port: 41643},
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				a := addrs[(id+i)%len(addrs)]
				tracker.recordTX(a, 1280)
				if i%3 == 0 {
					tracker.recordRX(a, 512)
				}
				_ = tracker.IsMTUClamped(a)
			}
		}(g)
	}
	wg.Wait()

	// Verify MTU clamp still triggers after >=6 large TX with 0 RX.
	blackhole := &net.UDPAddr{IP: net.ParseIP("198.51.100.77"), Port: 5000}
	for i := 0; i < mtuBlackholeLargeThreshold; i++ {
		tracker.recordTX(blackhole, safeEnterpriseMTU+100)
	}
	if !tracker.IsMTUClamped(blackhole) {
		t.Fatalf("expected blackhole addr to be MTU clamped")
	}
	tracker.ClearMTUClamped(blackhole)
	if tracker.IsMTUClamped(blackhole) {
		t.Fatalf("expected blackhole addr clamp to be cleared")
	}
	tracker.MarkMTUClamped(blackhole, time.Minute)
	if !tracker.IsMTUClamped(blackhole) {
		t.Fatalf("expected MarkMTUClamped to clamp addr")
	}
}

func BenchmarkMagicPathTracker_RecordTXRX(b *testing.B) {
	tracker := newMagicPathTracker()
	addr := &net.UDPAddr{IP: net.ParseIP("203.0.113.10"), Port: 41641}
	// Warm the single-entry lock-free cache.
	tracker.recordTX(addr, 1100)
	tracker.recordRX(addr, 1100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tracker.recordTX(addr, 1100)
		tracker.recordRX(addr, 1100)
	}
}
