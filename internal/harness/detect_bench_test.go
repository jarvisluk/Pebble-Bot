package harness

import (
	"errors"
	"sync/atomic"
	"testing"
)

func TestDetectHarnessCachedTTLAndInvalidation(t *testing.T) {
	origLookPath, origExtraDirs := lookPathFunc, extraBinDirsFunc
	t.Cleanup(func() {
		lookPathFunc, extraBinDirsFunc = origLookPath, origExtraDirs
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
		tbFailIf(t, !ok || p != "/usr/local/bin/claude", "DetectHarnessCached(claude) = (%v, %q)", ok, p)
	}
	tbGotEq(t, calls.Load(), 1, "expected 1 lookPath call with 30s cache, got %d")
	InvalidateDetectCache()
	_, _ = DetectHarnessCached("claude")
	tbGotEq(t, calls.Load(), 2, "expected 2nd lookPath call after InvalidateDetectCache, got %d")
	InvalidateAuthCache()
	_, _ = DetectHarnessCached("claude")
	tbGotEq(t, calls.Load(), 3, "expected 3rd lookPath call after InvalidateAuthCache, got %d")
}
func stubDetectHarnessForBench(b *testing.B) {
	b.Helper()
	b.Setenv("HOME", b.TempDir())
	origLookPath, origExtraDirs := lookPathFunc, extraBinDirsFunc
	b.Cleanup(func() {
		lookPathFunc, extraBinDirsFunc = origLookPath, origExtraDirs
		InvalidateDetectCache()
	})
	extraBinDirsFunc = func() []string { return nil }
	lookPathFunc = func(bin string) (string, error) {
		if bin == "claude" {
			return "/usr/local/bin/claude", nil
		}
		return "", errors.New("not found")
	}
	InvalidateDetectCache()
}
func BenchmarkDetectHarnessUncached(b *testing.B) {
	stubDetectHarnessForBench(b)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = DetectHarness("claude")
	}
}
func BenchmarkDetectHarnessCached(b *testing.B) {
	stubDetectHarnessForBench(b)
	_, _ = DetectHarnessCached("claude")
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = DetectHarnessCached("claude")
	}
}
