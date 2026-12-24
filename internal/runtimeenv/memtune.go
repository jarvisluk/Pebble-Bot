package runtimeenv

import (
	"context"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MemoryProfile identifies the default GC and memory limit tuning profile for
// a long-lived Pebble Go process.
type MemoryProfile int

const (
	// ProfileServer tunes long-lived hub/host-daemon processes (`pebble serve`,
	// `pebble host-daemon`).
	ProfileServer MemoryProfile = iota
	// ProfileDesktop tunes the embedded desktop shell (`bot-hub-desktop`).
	ProfileDesktop
	// ProfileLightDaemon tunes lightweight helper daemons (`runner-daemon`, `mcp`).
	ProfileLightDaemon
)

const (
	defaultServerGCPercent     = 50
	defaultDesktopGCPercent    = 50
	defaultLightDaemonGCPercent = 40

	defaultServerSoftLimitBytes     int64 = 512 << 20 // 512 MiB
	defaultDesktopSoftLimitBytes    int64 = 384 << 20 // 384 MiB
	defaultLightDaemonSoftLimitBytes int64 = 128 << 20 // 128 MiB

	defaultIdleScrubInterval        = 2 * time.Minute
	defaultIdleScrubMinReclaimBytes = 12 << 20 // 12 MiB
)

// MemoryTuningResult describes the effective GC and memory limit policy applied
// by ConfigureProcessMemory.
type MemoryTuningResult struct {
	GCPercentApplied   bool
	GCPercent          int
	MemoryLimitApplied bool
	MemoryLimitBytes   int64
}

func defaultProfileParams(profile MemoryProfile) (gcPercent int, softLimit int64) {
	switch profile {
	case ProfileDesktop:
		return defaultDesktopGCPercent, defaultDesktopSoftLimitBytes
	case ProfileLightDaemon:
		return defaultLightDaemonGCPercent, defaultLightDaemonSoftLimitBytes
	default:
		return defaultServerGCPercent, defaultServerSoftLimitBytes
	}
}

type memTuneHooks struct {
	getenv         func(string) string
	setGCPercent   func(int) int
	setMemoryLimit func(int64) int64
}

func configureProcessMemoryWith(profile MemoryProfile, hooks memTuneHooks) MemoryTuningResult {
	var res MemoryTuningResult
	if hooks.getenv == nil {
		hooks.getenv = os.Getenv
	}
	if hooks.setGCPercent == nil {
		hooks.setGCPercent = debug.SetGCPercent
	}
	if hooks.setMemoryLimit == nil {
		hooks.setMemoryLimit = debug.SetMemoryLimit
	}

	gcPct, limitBytes := defaultProfileParams(profile)

	if strings.TrimSpace(hooks.getenv("GOGC")) == "" {
		hooks.setGCPercent(gcPct)
		res.GCPercentApplied = true
		res.GCPercent = gcPct
	}

	if strings.TrimSpace(hooks.getenv("GOMEMLIMIT")) == "" {
		if rawMB := strings.TrimSpace(hooks.getenv("PEBBLE_MEM_LIMIT_MB")); rawMB != "" {
			if mb, err := strconv.ParseInt(rawMB, 10, 64); err == nil {
				if mb <= 0 {
					limitBytes = 0
				} else {
					limitBytes = mb << 20
				}
			}
		}
		if limitBytes > 0 {
			hooks.setMemoryLimit(limitBytes)
			res.MemoryLimitApplied = true
			res.MemoryLimitBytes = limitBytes
		}
	}
	return res
}

// ConfigureProcessMemory applies conservative background-friendly GC and soft
// memory limits for long-lived Pebble processes while preserving any explicit
// GOGC or GOMEMLIMIT environment overrides.
func ConfigureProcessMemory(profile MemoryProfile) MemoryTuningResult {
	return configureProcessMemoryWith(profile, memTuneHooks{})
}

// IdleMemoryScrubberOptions configures StartIdleMemoryScrubber.
type IdleMemoryScrubberOptions struct {
	Interval        time.Duration
	MinReclaimBytes uint64
	IsIdle          func() bool
	OnIdleTrim      func(context.Context)
	// Optional test hooks.
	ReadMemStats  func(*runtime.MemStats)
	FreeOSMemory  func()
}

// StartIdleMemoryScrubber runs a lightweight background goroutine that trims
// idle caches (such as SQLite page caches) and releases idle Go heap spans back
// to the OS when the process is idle.
func StartIdleMemoryScrubber(ctx context.Context, opts IdleMemoryScrubberOptions) {
	if ctx == nil {
		return
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = defaultIdleScrubInterval
	}
	minReclaim := opts.MinReclaimBytes
	if minReclaim == 0 {
		minReclaim = defaultIdleScrubMinReclaimBytes
	}
	readStats := opts.ReadMemStats
	if readStats == nil {
		readStats = runtime.ReadMemStats
	}
	freeOS := opts.FreeOSMemory
	if freeOS == nil {
		freeOS = debug.FreeOSMemory
	}

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		var ms runtime.MemStats
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if opts.IsIdle != nil && !opts.IsIdle() {
					continue
				}
				if opts.OnIdleTrim != nil {
					trimCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
					opts.OnIdleTrim(trimCtx)
					cancel()
				}
				readStats(&ms)
				if ms.HeapIdle > ms.HeapReleased && (ms.HeapIdle-ms.HeapReleased) >= minReclaim {
					freeOS()
				}
			}
		}
	}()
}

// OnceConfigureProcessMemory ensures ConfigureProcessMemory is applied at most
// once per process if called from multiple entry points (e.g. desktop + serve).
var (
	onceMemTuneMu sync.Mutex
	onceMemTuned  bool
)

func ConfigureProcessMemoryOnce(profile MemoryProfile) MemoryTuningResult {
	onceMemTuneMu.Lock()
	defer onceMemTuneMu.Unlock()
	if onceMemTuned {
		return MemoryTuningResult{}
	}
	onceMemTuned = true
	return ConfigureProcessMemory(profile)
}
