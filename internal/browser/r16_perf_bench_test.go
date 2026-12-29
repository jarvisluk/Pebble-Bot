package browser

import "testing"

func TestR16ParityMarshalCDPRequestInto(t *testing.T) {
	params := map[string]any{
		"expression":    "document.title",
		"returnByValue": true,
		"awaitPromise":  false,
	}
	want, err := marshalCDPRequest(42, "Runtime.evaluate", params)
	if err != nil {
		t.Fatal(err)
	}
	bp := cdpReqBufPool.Get().(*[]byte)
	got, err := marshalCDPRequestInto(*bp, 42, "", "Runtime.evaluate", params)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("marshalCDPRequestInto mismatch:\ngot:  %s\nwant: %s", got, want)
	}
	*bp = got[:0]
	cdpReqBufPool.Put(bp)
}

func BenchmarkR16MarshalCDPRequest(b *testing.B) {
	params := map[string]any{
		"expression":    "document.title",
		"returnByValue": true,
		"awaitPromise":  false,
	}
	b.Run("Baseline_AllocPerCall", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_, _ = marshalCDPRequest(int64(i+1), "Runtime.evaluate", params)
		}
	})
	b.Run("Optimized_PooledBuf", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			bp := cdpReqBufPool.Get().(*[]byte)
			out, _ := marshalCDPRequestInto(*bp, int64(i+1), "", "Runtime.evaluate", params)
			if cap(out) <= 16<<10 {
				*bp = out[:0]
				cdpReqBufPool.Put(bp)
			}
		}
	})
}
