package hub

import "testing"

func TestR11ThoughtSummaryAndNextStepFilter(t *testing.T) {
	plain := "Line one.\nLine two.\n\nParagraph two."
	if got := extractThoughtSummary(plain); got != plain {
		t.Fatalf("plain thought mismatch: got %q want %q", got, plain)
	}
	md := "### Step 1\r\n- **Check** `a`\n- __Verify__ `b`\n\n> Next"
	wantMD := "Step 1\nCheck `a`\nVerify `b`\n\nNext"
	if got := extractThoughtSummary(md); got != wantMD {
		t.Fatalf("markdown thought mismatch:\ngot:  %q\nwant: %q", got, wantMD)
	}
	var lt LiveTurnStatus
	chunk := "Use `readFrame` here.\nAnd `WriteFrame` there.\n"
	if got := lt.filterNextStepLiveChunkLocked(chunk); got != chunk {
		t.Fatalf("inline backtick chunk altered: got %q want %q", got, chunk)
	}
}

func BenchmarkR11ExtractThoughtSummaryPlain(b *testing.B) {
	raw := "Checking the streaming pipeline for allocations.\nComparing runnerd and execplane frame codecs.\n\nNext I will benchmark the hot paths."
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := extractThoughtSummary(raw)
		if len(out) == 0 {
			b.Fatal("empty summary")
		}
	}
}

func BenchmarkR11ExtractThoughtSummaryMarkdown(b *testing.B) {
	raw := "### Step 1\n- **Check** `runnerd` frame decoding\n- __Verify__ `execplane` CBOR fast path\n\n> Next: run benchmarks"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := extractThoughtSummary(raw)
		if len(out) == 0 {
			b.Fatal("empty summary")
		}
	}
}

func BenchmarkR11FilterNextStepCodeChunk(b *testing.B) {
	chunk := "Use `readFrame` with `decodeFastStreamFrame` to avoid reflection.\nThen verify `go test -race` passes.\n"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var lt LiveTurnStatus
		out := lt.filterNextStepLiveChunkLocked(chunk)
		if len(out) != len(chunk) {
			b.Fatalf("unexpected len %d", len(out))
		}
	}
}
