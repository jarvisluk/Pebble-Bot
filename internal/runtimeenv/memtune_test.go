package runtimeenv

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func TestConfigureProcessMemoryDefaultsAndEnvOverrides(t *testing.T) {
	var gotGC int
	var gotLimit int64
	res := configureProcessMemoryWith(ProfileServer, memTuneHooks{
		getenv: func(string) string { return "" },
		setGCPercent: func(v int) int {
			gotGC = v
			return 100
		},
		setMemoryLimit: func(v int64) int64 {
			gotLimit = v
			return 0
		},
	})
	if !res.GCPercentApplied || gotGC != defaultServerGCPercent {
		t.Fatalf("expected server GC=%d, got applied=%v val=%d", defaultServerGCPercent, res.GCPercentApplied, gotGC)
	}
	if !res.MemoryLimitApplied || gotLimit != defaultServerSoftLimitBytes {
		t.Fatalf("expected server limit=%d, got applied=%v val=%d", defaultServerSoftLimitBytes, res.MemoryLimitApplied, gotLimit)
	}

	// Explicit GOGC and GOMEMLIMIT must never be overridden.
	gotGC = -1
	gotLimit = -1
	res = configureProcessMemoryWith(ProfileLightDaemon, memTuneHooks{
		getenv: func(k string) string {
			switch k {
			case "GOGC":
				return "200"
			case "GOMEMLIMIT":
				return "1GiB"
			default:
				return ""
			}
		},
		setGCPercent: func(v int) int {
			gotGC = v
			return 100
		},
		setMemoryLimit: func(v int64) int64 {
			gotLimit = v
			return 0
		},
	})
	if res.GCPercentApplied || gotGC != -1 || res.MemoryLimitApplied || gotLimit != -1 {
		t.Fatalf("expected env overrides respected, got res=%+v gc=%d limit=%d", res, gotGC, gotLimit)
	}

	// PEBBLE_MEM_LIMIT_MB=0 disables soft limit; positive value sets MiB limit.
	gotLimit = -1
	res = configureProcessMemoryWith(ProfileDesktop, memTuneHooks{
		getenv: func(k string) string {
			if k == "PEBBLE_MEM_LIMIT_MB" {
				return "256"
			}
			return ""
		},
		setGCPercent:   func(int) int { return 100 },
		setMemoryLimit: func(v int64) int64 { gotLimit = v; return 0 },
	})
	if !res.MemoryLimitApplied || gotLimit != 256<<20 {
		t.Fatalf("expected PEBBLE_MEM_LIMIT_MB=256 -> %d, got %d", 256<<20, gotLimit)
	}
}

func TestIdleMemoryScrubberRespectsIdleAndThreshold(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var idle atomic.Bool
	var trims atomic.Int32
	var frees atomic.Int32
	trimmedCh := make(chan struct{}, 8)
	freedCh := make(chan struct{}, 8)

	StartIdleMemoryScrubber(ctx, IdleMemoryScrubberOptions{
		Interval:        10 * time.Millisecond,
		MinReclaimBytes: 8 << 20,
		IsIdle:          func() bool { return idle.Load() },
		OnIdleTrim: func(context.Context) {
			trims.Add(1)
			select {
			case trimmedCh <- struct{}{}:
			default:
			}
		},
		ReadMemStats: func(ms *runtime.MemStats) {
			ms.HeapIdle = 32 << 20
			ms.HeapReleased = 4 << 20
		},
		FreeOSMemory: func() {
			frees.Add(1)
			select {
			case freedCh <- struct{}{}:
			default:
			}
		},
	})

	// While busy (idle=false), no trim or free should occur.
	select {
	case <-trimmedCh:
		t.Fatalf("expected no trim while busy, got trims=%d", trims.Load())
	case <-freedCh:
		t.Fatalf("expected no free while busy, got frees=%d", frees.Load())
	case <-time.After(40 * time.Millisecond):
	}
	if trims.Load() != 0 || frees.Load() != 0 {
		t.Fatalf("expected no trim/free while busy, got trims=%d frees=%d", trims.Load(), frees.Load())
	}

	// Switch to idle: both trim and FreeOSMemory should trigger.
	idle.Store(true)
	select {
	case <-trimmedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for idle trim callback")
	}
	select {
	case <-freedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for idle FreeOSMemory")
	}
}
