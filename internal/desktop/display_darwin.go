//go:build darwin && cgo

package desktop

/*
#cgo LDFLAGS: -framework CoreGraphics
#include <CoreGraphics/CoreGraphics.h>
*/
import "C"

import (
	"context"
	"fmt"
	"strconv"
)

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

func listDisplaysWithEnv(_ context.Context, extraEnv []string) []DisplayInfo {
	if did := virtualDisplayIDFromEnv(extraEnv); did != 0 {
		if pw, ph, b, ok := displayMetricsForID(C.CGDirectDisplayID(did)); ok {
			return []DisplayInfo{{
				ID:            strconv.FormatUint(uint64(did), 10),
				Index:         0,
				Name:          "Virtual Display",
				Width:         pw,
				Height:        ph,
				LogicalWidth:  b.Width,
				LogicalHeight: b.Height,
				LogicalX:      b.X,
				LogicalY:      b.Y,
				Primary:       true,
				Active:        true,
			}}
		}
	}
	var ids [16]C.CGDirectDisplayID
	var count C.uint32_t
	if C.CGGetOnlineDisplayList(16, &ids[0], &count) != C.kCGErrorSuccess || count == 0 {
		mainID := C.CGMainDisplayID()
		if pw, ph, b, ok := displayMetricsForID(mainID); ok {
			return []DisplayInfo{{
				ID:            strconv.FormatUint(uint64(mainID), 10),
				Index:         0,
				Name:          "Display 1",
				Width:         pw,
				Height:        ph,
				LogicalWidth:  b.Width,
				LogicalHeight: b.Height,
				LogicalX:      b.X,
				LogicalY:      b.Y,
				Primary:       true,
				Active:        true,
			}}
		}
		return nil
	}
	mainID := C.CGMainDisplayID()
	out := make([]DisplayInfo, 0, int(count))
	for i := 0; i < int(count); i++ {
		did := ids[i]
		pw, ph, b, ok := displayMetricsForID(did)
		if !ok {
			continue
		}
		isPrimary := did == mainID
		out = append(out, DisplayInfo{
			ID:            strconv.FormatUint(uint64(did), 10),
			Index:         len(out),
			Name:          fmt.Sprintf("Display %d", len(out)+1),
			Width:         pw,
			Height:        ph,
			LogicalWidth:  b.Width,
			LogicalHeight: b.Height,
			LogicalX:      b.X,
			LogicalY:      b.Y,
			Primary:       isPrimary,
			Active:        isPrimary,
		})
	}
	return out
}
