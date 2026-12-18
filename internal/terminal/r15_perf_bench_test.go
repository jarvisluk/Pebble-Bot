package terminal

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func r15TailStartOffsetBefore(r *byteRing, wantNewlines, maxWindowBytes int) int64 {
	if r.count <= 0 || maxWindowBytes <= 0 {
		return 0
	}
	limit := 0
	if r.count > maxWindowBytes {
		limit = r.count - maxWindowBytes
	}
	nlCount := 0
	for i := r.count - 1; i >= limit; i-- {
		if r.byteAt(i) == '\n' {
			nlCount++
			if nlCount >= wantNewlines {
				return int64(i + 1)
			}
		}
	}
	if limit == 0 {
		return 0
	}
	for i := limit; i < r.count; i++ {
		if r.byteAt(i) == '\n' {
			return int64(i + 1)
		}
	}
	return 0
}

func r15TailLinesAndBytesBefore(text string, maxLines, maxBytes int) (string, bool) {
	if text == "" {
		return "", false
	}
	truncated, res := false, text
	if maxLines > 0 {
		nlCount := 0
		for i := len(res) - 1; i >= 0; i-- {
			if res[i] == '\n' {
				nlCount++
				if nlCount == maxLines {
					res = res[i+1:]
					truncated = true
					break
				}
			}
		}
	}
	if maxBytes > 0 && len(res) > maxBytes {
		cut := len(res) - maxBytes
		for cut < len(res) && !utf8.RuneStart(res[cut]) {
			cut++
		}
		res = res[cut:]
		if idx := strings.IndexByte(res, '\n'); idx >= 0 && idx < len(res)-1 {
			res = res[idx+1:]
		}
		truncated = true
	}
	return strings.Trim(res, "\n"), truncated
}

func TestR15TerminalSIMDTailEquivalence(t *testing.T) {
	r := newByteRing(64 * 1024)
	for i := 0; i < 1800; i++ {
		r.write([]byte(fmt.Sprintf("2026-12-18T16:00:00Z [info] worker-%02d processed job #%05d ok\n", i%8, i)))
	}
	for _, want := range []int{1, 10, 120, 500, 5000} {
		for _, win := range []int{512, 8192, 32768, 65536} {
			got := r.tailStartOffset(want, win)
			expected := r15TailStartOffsetBefore(&r, want, win)
			if got != expected {
				t.Fatalf("tailStartOffset(%d, %d) = %d, want %d", want, win, got, expected)
			}
		}
	}

	big := r.sliceString(0)
	for _, maxLines := range []int{1, 20, 120, 1000} {
		gStr, gTrunc := TailLinesAndBytes(big, maxLines, 16*1024)
		wStr, wTrunc := r15TailLinesAndBytesBefore(big, maxLines, 16*1024)
		if gStr != wStr || gTrunc != wTrunc {
			t.Fatalf("TailLinesAndBytes(%d) mismatch: trunc=%v/%v len=%d/%d", maxLines, gTrunc, wTrunc, len(gStr), len(wStr))
		}
	}
}

func BenchmarkR15_ByteRingTailStartOffset_Before(b *testing.B) {
	r := newByteRing(256 * 1024)
	line := []byte("2026-12-18T16:00:00Z [info] compiling package bot-hub/internal/terminal step=ok elapsed=12ms\n")
	for i := 0; i < 4000; i++ {
		r.write(line)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r15TailStartOffsetBefore(&r, 128, 64*1024)
	}
}

func BenchmarkR15_ByteRingTailStartOffset_After(b *testing.B) {
	r := newByteRing(256 * 1024)
	line := []byte("2026-12-18T16:00:00Z [info] compiling package bot-hub/internal/terminal step=ok elapsed=12ms\n")
	for i := 0; i < 4000; i++ {
		r.write(line)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.tailStartOffset(128, 64*1024)
	}
}

func BenchmarkR15_TailLinesAndBytes_Before(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 2000; i++ {
		sb.WriteString("2026-12-18T16:00:00Z [info] compiling package bot-hub/internal/terminal step=ok elapsed=12ms\n")
	}
	text := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = r15TailLinesAndBytesBefore(text, 120, 16*1024)
	}
}

func BenchmarkR15_TailLinesAndBytes_After(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 2000; i++ {
		sb.WriteString("2026-12-18T16:00:00Z [info] compiling package bot-hub/internal/terminal step=ok elapsed=12ms\n")
	}
	text := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = TailLinesAndBytes(text, 120, 16*1024)
	}
}
