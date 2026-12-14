//go:build windows

package desktop

import (
	"context"
	"strconv"
	"strings"
)

const (
	winSMCXScreen = 0
	winSMCYScreen = 1
)

var procGetSystemMetrics = winUser32.NewProc("GetSystemMetrics")

func mainDisplayMetrics(_ context.Context) (nativeW, nativeH int, bounds displayBounds, ok bool) {
	w, _, _ := procGetSystemMetrics.Call(winSMCXScreen)
	h, _, _ := procGetSystemMetrics.Call(winSMCYScreen)
	if w == 0 || h == 0 {
		return 0, 0, displayBounds{}, false
	}
	return int(w), int(h), displayBounds{
		X:      0,
		Y:      0,
		Width:  float64(w),
		Height: float64(h),
	}, true
}

func mainDisplayMetricsWithEnv(ctx context.Context, extraEnv []string) (nativeW, nativeH int, bounds displayBounds, ok bool) {
	if raw := envLookup(extraEnv, EnvVirtualDisplayBounds); raw != "" {
		parts := strings.Split(raw, ",")
		if len(parts) == 4 {
			x, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
			y, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
			w, err3 := strconv.Atoi(strings.TrimSpace(parts[2]))
			h, err4 := strconv.Atoi(strings.TrimSpace(parts[3]))
			if err1 == nil && err2 == nil && err3 == nil && err4 == nil && w > 0 && h > 0 {
				return w, h, displayBounds{
					X:      float64(x),
					Y:      float64(y),
					Width:  float64(w),
					Height: float64(h),
				}, true
			}
		}
	}
	return mainDisplayMetrics(ctx)
}

func macDisplayIsAsleep() bool {
	return false
}
