package desktop

import (
	"bytes"
	"context"
	"errors"
	"hash/fnv"
	"image"
	"image/color"
	"image/jpeg"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func makeTestJPEGBytes(tb testing.TB, w, h int) []byte {
	tb.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 75}); err != nil {
		tb.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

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

func TestR8NativeMacFrameCaptureHookAndErrorClassification(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin-only native screenshot hook")
	}
	origSR := screenRecordingGrantedFn
	origActive := captureActiveNativeJPEGFn
	origOneShot := nativeOneShotCaptureJPEGFn
	t.Cleanup(func() {
		screenRecordingGrantedFn = origSR
		captureActiveNativeJPEGFn = origActive
		nativeOneShotCaptureJPEGFn = origOneShot
	})

	screenRecordingGrantedFn = func() (bool, bool) { return true, true }
	captureActiveNativeJPEGFn = func(maxDim, quality int) ([]byte, int, int, bool) { return nil, 0, 0, false }

	sampleJPEG := makeTestJPEGBytes(t, 64, 36)
	nativeOneShotCaptureJPEGFn = func(displayID, windowID uint32, maxDim, quality, timeoutMs int) ([]byte, int, int, error) {
		return sampleJPEG, 64, 36, nil
	}

	fr, handled, err := captureNativeMacFrame(context.Background(), nil, 0, "", 1440, 75)
	if err != nil || !handled || fr == nil {
		t.Fatalf("expected handled native frame, got fr=%v handled=%v err=%v", fr, handled, err)
	}
	if fr.Backend != "sck-screenshot-jpeg" || fr.ImageWidth != 64 || fr.ImageHeight != 36 || fr.JPEGBase64 == "" {
		t.Fatalf("unexpected frame metadata: %+v", fr)
	}

	// Permission denied must be handled immediately without falling back to screencapture.
	nativeOneShotCaptureJPEGFn = func(displayID, windowID uint32, maxDim, quality, timeoutMs int) ([]byte, int, int, error) {
		return nil, 0, 0, ErrScreenRecordingDenied
	}
	_, handled, err = captureNativeMacFrame(context.Background(), nil, 0, "", 1440, 75)
	if !handled || !errors.Is(err, ErrScreenRecordingDenied) {
		t.Fatalf("expected handled ErrScreenRecordingDenied, got handled=%v err=%v", handled, err)
	}

	// Non-permission error must signal handled=false so engine falls back cleanly.
	nativeOneShotCaptureJPEGFn = func(displayID, windowID uint32, maxDim, quality, timeoutMs int) ([]byte, int, int, error) {
		return nil, 0, 0, errors.New("window not found")
	}
	_, handled, _ = captureNativeMacFrame(context.Background(), nil, 0, "w-999999", 1440, 75)
	if handled {
		t.Fatalf("expected handled=false for fallback on non-permission error")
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

func BenchmarkR8LiveNativeMacFrameCapture(b *testing.B) {
	if runtime.GOOS != "darwin" {
		b.Skip("darwin-only")
	}
	if granted, supported := screenRecordingGrantedFn(); supported && !granted {
		b.Skip("screen recording permission not granted")
	}
	ctx := context.Background()
	// Warm shareable content cache once.
	fr, handled, err := captureNativeMacFrame(ctx, nil, 0, "", 1440, 75)
	if !handled || err != nil || fr == nil {
		b.Skipf("native mac capture unavailable in this environment: handled=%v err=%v", handled, err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fr, handled, err := captureNativeMacFrame(ctx, nil, 0, "", 1440, 75)
		if !handled || err != nil || fr == nil {
			b.Fatalf("captureNativeMacFrame failed: handled=%v err=%v", handled, err)
		}
	}
}
