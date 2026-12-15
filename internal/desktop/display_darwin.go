//go:build darwin && cgo

package desktop

/*
#cgo LDFLAGS: -framework CoreGraphics
#include <CoreGraphics/CoreGraphics.h>
*/
import "C"

import "context"

func displayMetricsForID(did C.CGDirectDisplayID) (nativeW, nativeH int, bounds displayBounds, ok bool) {
	if did == 0 {
		return 0, 0, displayBounds{}, false
	}
	r := C.CGDisplayBounds(did)
	pw := int(C.CGDisplayPixelsWide(did))
	ph := int(C.CGDisplayPixelsHigh(did))
	if mode := C.CGDisplayCopyDisplayMode(did); mode != 0 {
		if mpw, mph := int(C.CGDisplayModeGetPixelWidth(mode)), int(C.CGDisplayModeGetPixelHeight(mode)); mpw > 0 && mph > 0 {
			pw, ph = mpw, mph
		}
		C.CGDisplayModeRelease(mode)
	}
	if pw <= 0 || ph <= 0 || r.size.width <= 0 || r.size.height <= 0 {
		return 0, 0, displayBounds{}, false
	}
	return pw, ph, displayBounds{X: float64(r.origin.x), Y: float64(r.origin.y), Width: float64(r.size.width), Height: float64(r.size.height)}, true
}

func mainDisplayMetrics(_ context.Context) (nativeW, nativeH int, bounds displayBounds, ok bool) {
	return displayMetricsForID(C.CGMainDisplayID())
}

func mainDisplayMetricsWithEnv(ctx context.Context, extraEnv []string) (nativeW, nativeH int, bounds displayBounds, ok bool) {
	if did := virtualDisplayIDFromEnv(extraEnv); did != 0 {
		if pw, ph, b, found := displayMetricsForID(C.CGDirectDisplayID(did)); found {
			return pw, ph, b, true
		}
	}
	return mainDisplayMetrics(ctx)
}

func macDisplayIsAsleep() bool {
	return C.CGDisplayIsAsleep(C.CGMainDisplayID()) != 0
}
