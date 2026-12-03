//go:build linux

package desktop

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func mainDisplayMetrics(ctx context.Context) (nativeW, nativeH int, bounds displayBounds, ok bool) {
	return mainDisplayMetricsWithEnv(ctx, nil)
}

func mainDisplayMetricsWithEnv(ctx context.Context, extraEnv []string) (nativeW, nativeH int, bounds displayBounds, ok bool) {
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	env := os.Environ()
	if len(extraEnv) > 0 {
		env = mergeEnv(env, extraEnv)
	}
	if envValue(env, "DISPLAY") == "" {
		if d := strings.TrimSpace(os.Getenv("DISPLAY")); d != "" {
			env = append(env, "DISPLAY="+d)
		} else {
			env = append(env, "DISPLAY=:0")
		}
	}

	if path, err := exec.LookPath("xdpyinfo"); err == nil {
		cmd := exec.CommandContext(probeCtx, path)
		cmd.Env = env
		if out, err := cmd.Output(); err == nil {
			if w, h, ok := parseXdpyinfoDimensions(string(out)); ok {
				return w, h, displayBounds{X: 0, Y: 0, Width: float64(w), Height: float64(h)}, true
			}
		}
	}
	if path, err := exec.LookPath("xrandr"); err == nil {
		cmd := exec.CommandContext(probeCtx, path, "--current")
		cmd.Env = env
		if out, err := cmd.Output(); err == nil {
			if w, h, ok := parseXrandrCurrent(string(out)); ok {
				return w, h, displayBounds{X: 0, Y: 0, Width: float64(w), Height: float64(h)}, true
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
		parts := strings.Fields(rest)
		if len(parts) >= 3 && strings.EqualFold(parts[1], "x") {
			w, errW := strconv.Atoi(parts[0])
			h, errH := strconv.Atoi(parts[2])
			if errW == nil && errH == nil && w > 0 && h > 0 {
				return w, h, true
			}
		}
	}
	return 0, 0, false
}

func macDisplayIsAsleep() bool {
	return false
}
