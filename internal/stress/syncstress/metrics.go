package syncstress

import (
	"math"
	"runtime"
	"slices"
	"sync"
	"time"
)

// LatencyTracker records duration samples and computes P50/P95/P99/Mean/Max.
type LatencyTracker struct {
	mu      sync.Mutex
	samples []time.Duration
}

// NewLatencyTracker allocates a tracker with optional initial capacity.
func NewLatencyTracker(capHint int) *LatencyTracker {
	if capHint < 0 {
		capHint = 0
	}
	return &LatencyTracker{samples: make([]time.Duration, 0, capHint)}
}

// Record appends a single latency sample.
func (lt *LatencyTracker) Record(d time.Duration) {
	if lt == nil {
		return
	}
	lt.mu.Lock()
	lt.samples = append(lt.samples, d)
	lt.mu.Unlock()
}

// Summary computes percentile latency statistics in milliseconds.
func (lt *LatencyTracker) Summary() LatencySummary {
	if lt == nil {
		return LatencySummary{}
	}
	lt.mu.Lock()
	cp := append([]time.Duration(nil), lt.samples...)
	lt.mu.Unlock()
	if len(cp) == 0 {
		return LatencySummary{}
	}
	slices.Sort(cp)
	var sum int64
	for _, d := range cp {
		sum += int64(d)
	}
	pct := func(p float64) float64 {
		idx := int(math.Ceil(p*float64(len(cp)))) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(cp) {
			idx = len(cp) - 1
		}
		return round3(float64(cp[idx]) / float64(time.Millisecond))
	}
	return LatencySummary{
		Count:  len(cp),
		MeanMs: round3(float64(sum) / float64(len(cp)) / float64(time.Millisecond)),
		P50Ms:  pct(0.50),
		P95Ms:  pct(0.95),
		P99Ms:  pct(0.99),
		MaxMs:  round3(float64(cp[len(cp)-1]) / float64(time.Millisecond)),
	}
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

// ResourceSampler tracks peak memory, goroutines, and process CPU usage during a scenario.
type ResourceSampler struct {
	mu             sync.Mutex
	startAlloc     uint64
	peakHeapAlloc  uint64
	peakSys        uint64
	goroutineStart int
	cpuStart       time.Duration
	startedAt      time.Time
	stopCh         chan struct{}
	doneCh         chan struct{}
}

// StartResourceSampler captures baseline resource stats and spawns a lightweight
// periodic sampler until Stop is called.
func StartResourceSampler() *ResourceSampler {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	rs := &ResourceSampler{
		startAlloc:     ms.TotalAlloc,
		peakHeapAlloc:  ms.HeapAlloc,
		peakSys:        ms.Sys,
		goroutineStart: runtime.NumGoroutine(),
		cpuStart:       readProcessCPUTime(),
		startedAt:      time.Now(),
		stopCh:         make(chan struct{}),
		doneCh:         make(chan struct{}),
	}
	go rs.loop()
	return rs
}

func (rs *ResourceSampler) loop() {
	defer close(rs.doneCh)
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-rs.stopCh:
			return
		case <-ticker.C:
			rs.SampleNow()
		}
	}
}

// SampleNow records current heap and system memory peaks.
func (rs *ResourceSampler) SampleNow() {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	rs.mu.Lock()
	if ms.HeapAlloc > rs.peakHeapAlloc {
		rs.peakHeapAlloc = ms.HeapAlloc
	}
	if ms.Sys > rs.peakSys {
		rs.peakSys = ms.Sys
	}
	rs.mu.Unlock()
}

// ResourceSnapshot holds finalized resource utilization metrics for a scenario.
type ResourceSnapshot struct {
	DurationMs     float64
	PeakHeapMB     float64
	PeakSysMB      float64
	AllocDeltaMB   float64
	CPUTimeMs      float64
	GoroutineStart int
	GoroutineEnd   int
	GoroutineDelta int
}

// Stop halts background sampling and returns finalized resource metrics.
func (rs *ResourceSampler) Stop() ResourceSnapshot {
	close(rs.stopCh)
	<-rs.doneCh
	rs.SampleNow()

	// Wait briefly for short-lived HTTP/SQLite cleanup goroutines to settle.
	deadline := time.Now().Add(400 * time.Millisecond)
	curG := runtime.NumGoroutine()
	for curG > rs.goroutineStart+4 && time.Now().Before(deadline) {
		runtime.GC()
		timer := time.NewTimer(20 * time.Millisecond)
		<-timer.C
		curG = runtime.NumGoroutine()
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	cpuEnd := readProcessCPUTime()
	var allocDelta uint64
	if ms.TotalAlloc >= rs.startAlloc {
		allocDelta = ms.TotalAlloc - rs.startAlloc
	}

	rs.mu.Lock()
	peakHeap := rs.peakHeapAlloc
	peakSys := rs.peakSys
	rs.mu.Unlock()

	if ms.HeapAlloc > peakHeap {
		peakHeap = ms.HeapAlloc
	}
	if ms.Sys > peakSys {
		peakSys = ms.Sys
	}

	cpuDelta := cpuEnd - rs.cpuStart
	if cpuDelta < 0 {
		cpuDelta = 0
	}
	const mb = 1024.0 * 1024.0
	return ResourceSnapshot{
		DurationMs:     round3(float64(time.Since(rs.startedAt)) / float64(time.Millisecond)),
		PeakHeapMB:     round3(float64(peakHeap) / mb),
		PeakSysMB:      round3(float64(peakSys) / mb),
		AllocDeltaMB:   round3(float64(allocDelta) / mb),
		CPUTimeMs:      round3(float64(cpuDelta) / float64(time.Millisecond)),
		GoroutineStart: rs.goroutineStart,
		GoroutineEnd:   curG,
		GoroutineDelta: curG - rs.goroutineStart,
	}
}
