//go:build darwin && cgo

package desktop

/*
#cgo LDFLAGS: -framework CoreGraphics
#include <CoreGraphics/CoreGraphics.h>

static double pebbleSecondsSinceLastHIDEvent(void) {
	return CGEventSourceSecondsSinceLastEventType(
		kCGEventSourceStateCombinedSessionState,
		kCGAnyInputEventType
	);
}
*/
import "C"

import (
	"math"
	"time"
)

const maxPhysicalIdleSeconds = 365 * 24 * 3600

func nativePhysicalUserIdleDuration() (time.Duration, bool) {
	secs := float64(C.pebbleSecondsSinceLastHIDEvent())
	if math.IsNaN(secs) || math.IsInf(secs, 0) || secs < 0 {
		return 0, false
	}
	if secs > maxPhysicalIdleSeconds {
		secs = maxPhysicalIdleSeconds
	}
	return time.Duration(secs * float64(time.Second)), true
}
