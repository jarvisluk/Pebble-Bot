package runtimeenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRuntimeSamplerRingBufferThresholdsAndPprofCooldown(t *testing.T) {
	pprofDir := t.TempDir()
	baseTime := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	var curTime atomic.Int64
	curTime.Store(baseTime.UnixNano())

	var sampleMu sync.Mutex
	curSample := RuntimeSample{
		HeapAllocBytes:  32 << 20,
		HeapSysBytes:    64 << 20,
		RSSBytes:        96 << 20,
		NativeRSSBytes:  32 << 20,
		GoMemLimitBytes: 256 << 20,
		NumGoroutine:    40,
		OpenFDs:         20,
		MaxFDs:          1024,
		FDUsageRatio:    20.0 / 1024.0,
	}

	var alertCalls atomic.Int32
	var dumpCalls atomic.Int32

	s := NewRuntimeSampler(RuntimeSamplerOptions{
		TrendGranularity: time.Minute,
		TrendCapacity:    3,
		PprofDir:         pprofDir,
		PprofCooldown:    10 * time.Minute,
		MaxPprofFiles:    4,
		NowFn: func() time.Time {
			return time.Unix(0, curTime.Load()).UTC()
		},
		CollectFn: func() RuntimeSample {
			sampleMu.Lock()
			cp := curSample
			sampleMu.Unlock()
			cp.Timestamp = time.Unix(0, curTime.Load()).UTC().Format(time.RFC3339)
			return cp
		},
		OnAlert: func(_ RuntimeSample, alerts []RuntimeAlert, dump *PprofDumpRecord) {
			if len(alerts) > 0 {
				alertCalls.Add(1)
			}
			if dump != nil && dump.GoroutineFile != "" && dump.HeapFile != "" {
				dumpCalls.Add(1)
			}
		},
	})

	// Initial sample sets baseline goroutines = 40; no alerts.
	_, alerts := s.SampleOnce()
	if len(alerts) != 0 {
		t.Fatalf("expected 0 alerts on baseline sample, got %+v", alerts)
	}

	// Advance 1m, 2m, 3m to verify ring capacity=3 wraps cleanly.
	for i := 1; i <= 3; i++ {
		curTime.Store(baseTime.Add(time.Duration(i) * time.Minute).UnixNano())
		s.SampleOnce()
	}
	snap := s.Snapshot(true)
	if len(snap.Trend) != 3 {
		t.Fatalf("len(Trend) = %d, want 3", len(snap.Trend))
	}
	if snap.Trend[0].Timestamp != baseTime.Add(1*time.Minute).Format(time.RFC3339) {
		t.Fatalf("unexpected oldest trend timestamp %q", snap.Trend[0].Timestamp)
	}

	// Breach all three thresholds simultaneously (RSS > 1.5*256MiB, Goroutines > 3*40 && > 300, FD > 70%).
	sampleMu.Lock()
	curSample.RSSBytes = 420 << 20
	curSample.NumGoroutine = 350
	curSample.OpenFDs = 800
	curSample.FDUsageRatio = 800.0 / 1024.0
	sampleMu.Unlock()

	curTime.Store(baseTime.Add(4 * time.Minute).UnixNano())
	_, alerts = s.SampleOnce()
	if len(alerts) != 3 {
		t.Fatalf("expected 3 threshold alerts, got %d: %+v", len(alerts), alerts)
	}
	if dumpCalls.Load() != 1 {
		t.Fatalf("expected 1 pprof dump, got %d", dumpCalls.Load())
	}

	// Within cooldown (only +2m later), alerts still fire but pprof dump is suppressed.
	curTime.Store(baseTime.Add(6 * time.Minute).UnixNano())
	_, alerts = s.SampleOnce()
	if len(alerts) != 3 {
		t.Fatalf("expected 3 alerts within cooldown, got %d", len(alerts))
	}
	if dumpCalls.Load() != 1 {
		t.Fatalf("pprof dump should be suppressed by cooldown, got %d", dumpCalls.Load())
	}

	// After cooldown (+11m after first dump), second dump runs and pruning enforces MaxPprofFiles=4.
	curTime.Store(baseTime.Add(15 * time.Minute).UnixNano())
	s.SampleOnce()
	curTime.Store(baseTime.Add(30 * time.Minute).UnixNano())
	s.SampleOnce()
	if dumpCalls.Load() != 3 {
		t.Fatalf("expected 3 pprof dumps after cooldowns, got %d", dumpCalls.Load())
	}
	entries, err := os.ReadDir(pprofDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", pprofDir, err)
	}
	pprofCount := 0
	for _, ent := range entries {
		if filepath.Ext(ent.Name()) == ".pprof" {
			pprofCount++
		}
	}
	if pprofCount > 4 {
		t.Fatalf("expected pruned pprof files <= 4, got %d", pprofCount)
	}
}

func TestRuntimeSamplerBaselineWarmupAvoidsStartupFalsePositive(t *testing.T) {
	baseTime := time.Date(2027, 1, 2, 0, 10, 41, 0, time.UTC)
	var curTime atomic.Int64
	curTime.Store(baseTime.UnixNano())

	var sampleMu sync.Mutex
	curSample := RuntimeSample{
		GoMemLimitBytes: 512 << 20,
		RSSBytes:        113 << 20,
		NumGoroutine:    23, // early NewHub() startup before tailcat/mesh/lanes/scheduler start
		OpenFDs:         12,
		MaxFDs:          1048575,
		FDUsageRatio:    12.0 / 1048575.0,
	}

	s := NewRuntimeSampler(RuntimeSamplerOptions{
		TrendGranularity: time.Minute,
		NowFn:            func() time.Time { return time.Unix(0, curTime.Load()).UTC() },
		CollectFn: func() RuntimeSample {
			sampleMu.Lock()
			cp := curSample
			sampleMu.Unlock()
			cp.Timestamp = time.Unix(0, curTime.Load()).UTC().Format(time.RFC3339)
			return cp
		},
	})

	// t=0s: early boot (23 goroutines). Must not lock baseline prematurely.
	_, alerts := s.SampleOnce()
	if len(alerts) != 0 {
		t.Fatalf("t=0s unexpected alerts: %+v", alerts)
	}

	// t=60s: subsystems finish starting (320 goroutines during warmup) -> no false positive.
	sampleMu.Lock()
	curSample.NumGoroutine = 320
	sampleMu.Unlock()
	curTime.Store(baseTime.Add(60 * time.Second).UnixNano())
	_, alerts = s.SampleOnce()
	if len(alerts) != 0 {
		t.Fatalf("t=60s during warmup should not emit goroutine alert, got %+v", alerts)
	}

	// t=120s: warmup completes at steady-state 260 goroutines -> baseline locks at 260.
	sampleMu.Lock()
	curSample.NumGoroutine = 260
	sampleMu.Unlock()
	curTime.Store(baseTime.Add(2 * time.Minute).UnixNano())
	_, alerts = s.SampleOnce()
	if len(alerts) != 0 {
		t.Fatalf("t=120s warmup lock should not emit alert, got %+v", alerts)
	}
	if snap := s.Snapshot(false); snap.BaselineGoroutines != 260 {
		t.Fatalf("BaselineGoroutines = %d, want 260", snap.BaselineGoroutines)
	}

	// t=180s: normal task burst (340 goroutines, <= 3*260=780) -> must NOT false alarm.
	sampleMu.Lock()
	curSample.NumGoroutine = 340
	sampleMu.Unlock()
	curTime.Store(baseTime.Add(3 * time.Minute).UnixNano())
	_, alerts = s.SampleOnce()
	if len(alerts) != 0 {
		t.Fatalf("t=180s normal burst should not emit alert, got %+v", alerts)
	}

	// t=240s: genuine goroutine leak (800 > 3*260=780) -> MUST fire runtime_goroutines_high.
	sampleMu.Lock()
	curSample.NumGoroutine = 800
	sampleMu.Unlock()
	curTime.Store(baseTime.Add(4 * time.Minute).UnixNano())
	_, alerts = s.SampleOnce()
	if len(alerts) != 1 || alerts[0].Code != "runtime_goroutines_high" {
		t.Fatalf("t=240s expected runtime_goroutines_high alert, got %+v", alerts)
	}
}

func TestRuntimeSamplerConcurrentSampleAndSnapshot(t *testing.T) {
	s := NewRuntimeSampler(RuntimeSamplerOptions{
		TrendGranularity: time.Millisecond,
		TrendCapacity:    16,
	})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				s.SampleOnce()
				_ = s.Snapshot(true)
			}
		}()
	}
	wg.Wait()
	snap := s.Snapshot(true)
	if snap.Current.NumGoroutine <= 0 {
		t.Fatalf("expected NumGoroutine > 0, got %+v", snap.Current)
	}
	if runtime.GOOS == "linux" && snap.Current.RSSBytes == 0 {
		t.Fatalf("expected non-zero RSSBytes on linux, got %+v", snap.Current)
	}
}

func TestManagedProcessLedgerAggregation(t *testing.T) {
	done := RegisterManagedProcess("harness", "claude", os.Getpid())
	defer done(nil)

	ext := ExternalProcessSource{
		Active: []ManagedProcessEntry{
			{PID: 999998, Kind: "xvfb", Label: ":99", StartedAt: time.Now().Add(-30 * time.Second), RSSBytes: 12 << 20},
		},
		AbnormalExits: 2,
		SigkillExits:  1,
	}
	snap := SnapshotManagedProcesses(5, ext)
	if snap.TotalActive < 2 {
		t.Fatalf("TotalActive = %d, want >= 2", snap.TotalActive)
	}
	if snap.CountsByKind["harness"] < 1 || snap.CountsByKind["xvfb"] < 1 {
		t.Fatalf("CountsByKind missing expected entries: %+v", snap.CountsByKind)
	}
	if snap.MaxUptimeSec < 29 {
		t.Fatalf("MaxUptimeSec = %d, want >= 29", snap.MaxUptimeSec)
	}
	if snap.AbnormalExits < 2 || snap.SigkillExits < 1 {
		t.Fatalf("unexpected exit counters: %+v", snap)
	}

	if runtime.GOOS != "windows" {
		beforeAbn := SnapshotManagedProcesses(5).AbnormalExits
		cmd := exec.Command("sh", "-c", "exit 137")
		err := cmd.Run()
		doneKilled := RegisterManagedProcess("llama_server", "test", 999997)
		doneKilled(err)
		after := SnapshotManagedProcesses(5)
		if after.AbnormalExits != beforeAbn+1 {
			t.Fatalf("AbnormalExits = %d, want %d", after.AbnormalExits, beforeAbn+1)
		}
		if after.SigkillExits < 1 {
			t.Fatalf("expected SigkillExits >= 1 for exit code 137, got %+v", after)
		}
	}
}
