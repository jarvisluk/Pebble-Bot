package tunnel

import (
	"fmt"
	"sync/atomic"
	"testing"
)

func BenchmarkPerf20261230aFlowKeyFmt_Before(b *testing.B) {
	var seq atomic.Uint64
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = fmt.Sprintf("out-%d", seq.Add(1))
	}
}

func BenchmarkPerf20261230aFlowKeyStrconv_After(b *testing.B) {
	var seq atomic.Uint64
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = formatFlowKey("out-", seq.Add(1))
	}
}

func TestPerf20261230aFlowKeyParity(t *testing.T) {
	t.Parallel()
	for _, n := range []uint64{0, 1, 42, 123456789} {
		if got, want := formatFlowKey("in-", n), fmt.Sprintf("in-%d", n); got != want {
			t.Fatalf("in key mismatch for %d: got %q want %q", n, got, want)
		}
		if got, want := formatFlowKey("out-", n), fmt.Sprintf("out-%d", n); got != want {
			t.Fatalf("out key mismatch for %d: got %q want %q", n, got, want)
		}
	}
}
