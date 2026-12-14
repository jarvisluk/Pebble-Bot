package harness

import (
	"errors"
	"sync/atomic"
	"testing"
)

func TestDetectHarnessCachedTTLAndInvalidation(t *testing.T) {
	origLookPath := lookPathFunc
	origExtraDirs := extraBinDirsFunc
	t.Cleanup(func() {
		lookPathFunc = origLookPath
		extraBinDirsFunc = origExtraDirs
		InvalidateDetectCache()
	})
	InvalidateDetectCache()

	extraBinDirsFunc = func() []string { return nil }
	var calls atomic.Int32
	lookPathFunc = func(bin string) (string, error) {
		calls.Add(1)
		if bin == "claude" {
			return "/usr/local/bin/claude", nil
		}
		return "", errors.New("not found")
	}

	for i := 0; i < 20; i++ {
		ok, p := DetectHarnessCached("claude")
		if !ok || p != "/usr/local/bin/claude" {
			t.Fatalf("DetectHarnessCached(claude) = (%v, %q)", ok, p)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 lookPath call with 30s cache, got %d", got)
	}

	InvalidateDetectCache()
	_, _ = DetectHarnessCached("claude")
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected 2nd lookPath call after InvalidateDetectCache, got %d", got)
	}

	InvalidateAuthCache()
	_, _ = DetectHarnessCached("claude")
	if got := calls.Load(); got != 3 {
		t.Fatalf("expected 3rd lookPath call after InvalidateAuthCache, got %d", got)
	}
}

func BenchmarkDetectHarnessUncached(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = DetectHarness("claude")
	}
}

func BenchmarkDetectHarnessCached(b *testing.B) {
	InvalidateDetectCache()
	_, _ = DetectHarnessCached("claude")
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = DetectHarnessCached("claude")
	}
}
