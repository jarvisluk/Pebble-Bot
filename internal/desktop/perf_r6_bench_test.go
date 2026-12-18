package desktop

import (
	"bytes"
	"context"
	"hash/fnv"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func BenchmarkFindStartCode256KB(b *testing.B) {
	frame := bytes.Repeat([]byte{0x41, 0x9A, 0x23, 0x00, 0x11, 0x7F, 0x80, 0x55}, 32*1024)
	copy(frame[0:4], []byte{0x00, 0x00, 0x00, 0x01})
	copy(frame[128*1024:128*1024+4], []byte{0x00, 0x00, 0x00, 0x01})
	copy(frame[len(frame)-4:], []byte{0x00, 0x00, 0x00, 0x01})
	b.ReportAllocs()
	b.SetBytes(int64(len(frame)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		off := 0
		for {
			idx, scLen := findStartCode(frame, off)
			if idx < 0 {
				break
			}
			off = idx + scLen
		}
	}
}

func BenchmarkFrameHash256KB(b *testing.B) {
	b64 := strings.Repeat("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", 4096)
	b.ReportAllocs()
	b.SetBytes(int64(len(b64)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = FrameHash(b64)
	}
}

func BenchmarkEngineDisplayMetrics(b *testing.B) {
	eng := NewEngine()
	defer eng.Close()
	ctx := context.Background()
	// Warm once.
	_ = eng.DisplayMetrics(ctx)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = eng.DisplayMetrics(ctx)
	}
}

func BenchmarkEngineFrameCacheHit(b *testing.B) {
	eng := NewEngine()
	defer eng.Close()
	eng.captureFrameFn = func(ctx context.Context, env []string, windowID string, maxDim, quality int) (*FrameResult, error) {
		return &FrameResult{
			JPEGBase64:    "AAAA",
			ImageWidth:    1440,
			ImageHeight:   900,
			LogicalWidth:  1440,
			LogicalHeight: 900,
			Backend:       "bench",
			Timestamp:     time.Now().UnixMilli(),
		}, nil
	}
	ctx := context.Background()
	if _, err := eng.Frame(ctx, "", 1440, 75); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := eng.Frame(ctx, "", 1440, 75); err != nil {
			b.Fatal(err)
		}
	}
}

func TestFindStartCodeParity(t *testing.T) {
	cases := [][]byte{
		{},
		{0, 0},
		{0, 0, 1},
		{0, 0, 0, 1},
		{0, 0, 0, 0, 1},
		{1, 2, 0, 0, 1, 9, 0, 0, 0, 1, 7},
	}
	for _, tc := range cases {
		for from := 0; from <= len(tc); from++ {
			gotIdx, gotLen := findStartCode(tc, from)
			wantIdx, wantLen := -1, 0
			for i := from; i+2 < len(tc); i++ {
				if tc[i] == 0 && tc[i+1] == 0 {
					if tc[i+2] == 1 {
						wantIdx, wantLen = i, 3
						break
					}
					if i+3 < len(tc) && tc[i+2] == 0 && tc[i+3] == 1 {
						wantIdx, wantLen = i, 4
						break
					}
				}
			}
			if gotIdx != wantIdx || gotLen != wantLen {
				t.Fatalf("tc=%v from=%d got (%d,%d), want (%d,%d)", tc, from, gotIdx, gotLen, wantIdx, wantLen)
			}
		}
	}
}

func TestFrameHashMatchesFNV64a(t *testing.T) {
	s := "pebble-frame-hash-parity-check-1234567890"
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	want := strconv.FormatUint(h.Sum64(), 16)
	if got := FrameHash(s); got != want {
		t.Fatalf("FrameHash got %q, want %q", got, want)
	}
	if got := FrameBytesHash([]byte(s)); got != want {
		t.Fatalf("FrameBytesHash got %q, want %q", got, want)
	}
}

func TestEngineFrameCacheAndSingleflight(t *testing.T) {
	eng := NewEngine()
	defer eng.Close()
	// Use a generous TTL so slow Windows/Linux CI scheduling jitter between
	// wg.Wait() and the immediate cache-hit check never expires the 80ms default.
	eng.frameCacheTTL = 5 * time.Second
	var calls atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	eng.captureFrameFn = func(ctx context.Context, env []string, windowID string, maxDim, quality int) (*FrameResult, error) {
		n := calls.Add(1)
		if n == 1 {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
		return &FrameResult{JPEGBase64: "FRAME", ImageWidth: maxDim, ImageHeight: 900, Backend: "test", Timestamp: time.Now().UnixMilli()}, nil
	}

	const N = 8
	var wg sync.WaitGroup
	entered := make(chan struct{}, N)
	errs := make(chan error, N)
	for i := 0; i < N; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			entered <- struct{}{}
			fr, err := eng.Frame(context.Background(), "", 1440, 75)
			if err != nil {
				errs <- err
				return
			}
			if fr == nil || fr.JPEGBase64 != "FRAME" {
				errs <- context.DeadlineExceeded
			}
		}()
	}
	for i := 0; i < N; i++ {
		<-entered
	}
	<-started
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Frame error: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("singleflight expected 1 capture call, got %d", got)
	}

	// Immediate follow-up should hit short-TTL cache.
	if _, err := eng.Frame(context.Background(), "", 1440, 75); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("cache hit expected 1 capture call, got %d", got)
	}

	// Invalidation should trigger fresh capture.
	eng.invalidateFrameCache()
	if _, err := eng.Frame(context.Background(), "", 1440, 75); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("post-invalidation expected 2 capture calls, got %d", got)
	}
}
