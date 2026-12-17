//go:build !darwin || !cgo

// GENERATED FROM pebble-kit/desktop/sck_other.go
// DO NOT EDIT DIRECTLY — edit pebble-kit/desktop/sck_other.go and run pebble-kit/scripts/sync-desktop.sh.

package desktop

import (
	"context"
	"errors"
)

func nativeCaptureAvailable() bool  { return false }
func prewarmNativeCapture()         {}
func PrewarmNativeCapture()         {}
func HasCachedNativeDisplays() bool { return false }
func CaptureActiveNativeJPEG(_, _ int) ([]byte, int, int, bool) {
	return nil, 0, 0, false
}
func startNativeVideoStream(_ context.Context, _, _, _, _ int, _ string, _ func(StreamControl), _ func(H264Chunk) error) error {
	return errors.New("native ScreenCaptureKit unavailable on this platform")
}
