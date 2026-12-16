//go:build linux

package desktop

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const linuxDisplayMetricsCacheTTL = 3 * time.Second

type cachedLinuxMetrics struct {
	nativeW, nativeH int
	bounds           displayBounds
	at               time.Time
}

var linuxDisplayCacheMu sync.Mutex
var linuxDisplayCache = make(map[string]cachedLinuxMetrics)

func mainDisplayMetrics(ctx context.Context) (nativeW, nativeH int, bounds displayBounds, ok bool) {
	return mainDisplayMetricsWithEnv(ctx, nil)
}
func mainDisplayMetricsWithEnv(ctx context.Context, extraEnv []string) (nativeW, nativeH int, bounds displayBounds, ok bool) {
	display, xauthPath, effExtra := resolveLinuxX11Env(extraEnv)
	cacheKey := display + "\x00" + xauthPath
	linuxDisplayCacheMu.Lock()
	if cached, found := linuxDisplayCache[cacheKey]; found && time.Since(cached.at) < linuxDisplayMetricsCacheTTL {
		linuxDisplayCacheMu.Unlock()
		return cached.nativeW, cached.nativeH, cached.bounds, true
	}
	linuxDisplayCacheMu.Unlock()
	storeCache := func(w, h int) (int, int, displayBounds, bool) {
		b := displayBounds{X: 0, Y: 0, Width: float64(w), Height: float64(h)}
		linuxDisplayCacheMu.Lock()
		linuxDisplayCache[cacheKey] = cachedLinuxMetrics{nativeW: w, nativeH: h, bounds: b, at: time.Now()}
		linuxDisplayCacheMu.Unlock()
		return w, h, b, true
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if w, h, ok := x11DisplayDimensions(probeCtx, effExtra); ok {
		return storeCache(w, h)
	}
	env := mergeEnv(os.Environ(), effExtra)
	if path, err := exec.LookPath("xdpyinfo"); err == nil {
		cmd := exec.CommandContext(probeCtx, path)
		cmd.Env = env
		if out, err := cmd.Output(); err == nil {
			if w, h, ok := parseXdpyinfoDimensions(string(out)); ok {
				return storeCache(w, h)
			}
		}
	}
	if path, err := exec.LookPath("xrandr"); err == nil {
		cmd := exec.CommandContext(probeCtx, path, "--current")
		cmd.Env = env
		if out, err := cmd.Output(); err == nil {
			if w, h, ok := parseXrandrCurrent(string(out)); ok {
				return storeCache(w, h)
			}
		}
	}
	return 0, 0, displayBounds{}, false
}
func parseXdpyinfoDimensions(out string) (int, int, bool) {
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "dimensions:") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "dimensions:"))
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		if w, h, ok := parseWxH(fields[0]); ok {
			return w, h, true
		}
	}
	return 0, 0, false
}
func parseXrandrCurrent(out string) (int, int, bool) {
	for _, line := range strings.Split(out, "\n") {
		idx := strings.Index(line, "current ")
		if idx < 0 {
			continue
		}
		rest := line[idx+len("current "):]
		if comma := strings.IndexByte(rest, ','); comma >= 0 {
			rest = rest[:comma]
		}
		if parts := strings.Fields(rest); len(parts) >= 3 && strings.EqualFold(parts[1], "x") {
			w, errW := strconv.Atoi(parts[0])
			if h, errH := strconv.Atoi(parts[2]); errW == nil && errH == nil && w > 0 && h > 0 {
				return w, h, true
			}
		}
	}
	return 0, 0, false
}
func macDisplayIsAsleep() bool { return false }

func listDisplaysWithEnv(ctx context.Context, extraEnv []string) []DisplayInfo {
	pw, ph, b, ok := mainDisplayMetricsWithEnv(ctx, extraEnv)
	if !ok || b.Width <= 0 || b.Height <= 0 {
		return nil
	}
	return []DisplayInfo{{
		ID:            "0",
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
