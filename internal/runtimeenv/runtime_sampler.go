package runtimeenv

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"runtime/pprof"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	DefaultSampleInterval       = 30 * time.Second
	DefaultTrendGranularity     = 60 * time.Second
	DefaultTrendCapacity        = 1440 // 24h at 60s granularity
	DefaultPprofCooldown        = 15 * time.Minute
	DefaultMaxPprofFiles        = 20
	DefaultMaxPprofTotalBytes   = 64 << 20 // 64 MiB
	DefaultRSSLimitMultiplier   = 1.5
	DefaultGoroutineMultiplier  = 3.0
	DefaultGoroutineMinAbsolute = 300
	DefaultBaselineWarmup       = 2 * time.Minute
	DefaultFDRatioThreshold     = 0.70
)

// RuntimeSample captures a single point-in-time Go runtime + OS process resource snapshot.
type RuntimeSample struct {
	Timestamp       string  `json:"timestamp"`
	HeapAllocBytes  uint64  `json:"heapAllocBytes"`
	HeapInuseBytes  uint64  `json:"heapInuseBytes"`
	HeapSysBytes    uint64  `json:"heapSysBytes"`
	HeapObjects     uint64  `json:"heapObjects"`
	NextGCBytes     uint64  `json:"nextGcBytes"`
	PauseTotalNs    uint64  `json:"pauseTotalNs"`
	RSSBytes        uint64  `json:"rssBytes"`
	NativeRSSBytes  uint64  `json:"nativeRssBytes"`
	GoMemLimitBytes int64   `json:"goMemLimitBytes"`
	NumGoroutine    int     `json:"numGoroutine"`
	OpenFDs         int     `json:"openFds"`
	MaxFDs          uint64  `json:"maxFds"`
	FDUsageRatio    float64 `json:"fdUsageRatio"`
}

// RuntimeAlert represents a single threshold breach detected during sampling.
type RuntimeAlert struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Detail   string `json:"detail,omitempty"`
}

// PprofDumpRecord tracks an automated pprof snapshot written to disk.
type PprofDumpRecord struct {
	Timestamp     string `json:"timestamp"`
	Reason        string `json:"reason"`
	GoroutineFile string `json:"goroutineFile,omitempty"`
	HeapFile      string `json:"heapFile,omitempty"`
	BytesWritten  int64  `json:"bytesWritten"`
	Error         string `json:"error,omitempty"`
}

// RuntimeSamplerSnapshot is the JSON-friendly full status exposed by /api/debug/runtime.
type RuntimeSamplerSnapshot struct {
	Current            RuntimeSample     `json:"current"`
	BaselineGoroutines int               `json:"baselineGoroutines"`
	Alerts             []RuntimeAlert    `json:"alerts,omitempty"`
	Trend              []RuntimeSample   `json:"trend,omitempty"`
	TrendCapacity      int               `json:"trendCapacity"`
	PprofDumps         []PprofDumpRecord `json:"pprofDumps,omitempty"`
	PprofDir           string            `json:"pprofDir,omitempty"`
}

// RuntimeSamplerOptions configures RuntimeSampler thresholds, pprof dumping, and hooks.
type RuntimeSamplerOptions struct {
	Interval            time.Duration
	TrendGranularity    time.Duration
	TrendCapacity       int
	PprofDir            string
	PprofCooldown       time.Duration
	MaxPprofFiles       int
	MaxPprofTotalBytes  int64
	RSSLimitMultiplier  float64
	GoroutineMultiplier float64
	GoroutineMinAbs     int
	BaselineWarmup      time.Duration
	FDRatioThreshold    float64
	OnAlert             func(sample RuntimeSample, alerts []RuntimeAlert, dump *PprofDumpRecord)

	// Optional test hooks.
	NowFn          func() time.Time
	CollectFn      func() RuntimeSample
	WritePprofFn   func(dir, reason string, now time.Time) (PprofDumpRecord, error)
}

// RuntimeSampler periodically samples Go runtime metrics, real OS RSS, goroutines,
// and file descriptors, maintaining a bounded 24h ring buffer and triggering
// diaglog alerts + cooldown-gated pprof snapshots on threshold breaches.
type RuntimeSampler struct {
	opts RuntimeSamplerOptions

	mu                 sync.RWMutex
	latest             RuntimeSample
	hasSample          bool
	startedAt          time.Time
	baselineGoroutines int
	baselineLocked     bool
	lastAlerts         []RuntimeAlert
	ring               []RuntimeSample
	ringHead           int
	ringCount          int
	lastTrendAt        time.Time
	lastPprofAt        time.Time
	pprofDumps         []PprofDumpRecord
}

var (
	defaultSamplerMu sync.RWMutex
	defaultSampler   *RuntimeSampler
)

// SetDefaultRuntimeSampler installs the process-wide default RuntimeSampler.
func SetDefaultRuntimeSampler(s *RuntimeSampler) {
	defaultSamplerMu.Lock()
	defaultSampler = s
	defaultSamplerMu.Unlock()
}

// DefaultRuntimeSampler returns the process-wide RuntimeSampler (or nil if not started).
func DefaultRuntimeSampler() *RuntimeSampler {
	defaultSamplerMu.RLock()
	s := defaultSampler
	defaultSamplerMu.RUnlock()
	return s
}

// NewRuntimeSampler creates an initialized RuntimeSampler with safe defaults.
func NewRuntimeSampler(opts RuntimeSamplerOptions) *RuntimeSampler {
	if opts.Interval <= 0 {
		opts.Interval = DefaultSampleInterval
	}
	if opts.TrendGranularity <= 0 {
		opts.TrendGranularity = DefaultTrendGranularity
	}
	if opts.TrendCapacity <= 0 {
		opts.TrendCapacity = DefaultTrendCapacity
	}
	if opts.PprofCooldown <= 0 {
		opts.PprofCooldown = DefaultPprofCooldown
	}
	if opts.MaxPprofFiles <= 0 {
		opts.MaxPprofFiles = DefaultMaxPprofFiles
	}
	if opts.MaxPprofTotalBytes <= 0 {
		opts.MaxPprofTotalBytes = DefaultMaxPprofTotalBytes
	}
	if opts.RSSLimitMultiplier <= 0 {
		opts.RSSLimitMultiplier = DefaultRSSLimitMultiplier
	}
	if opts.GoroutineMultiplier <= 0 {
		opts.GoroutineMultiplier = DefaultGoroutineMultiplier
	}
	if opts.GoroutineMinAbs <= 0 {
		opts.GoroutineMinAbs = DefaultGoroutineMinAbsolute
	}
	if opts.BaselineWarmup == 0 {
		opts.BaselineWarmup = DefaultBaselineWarmup
	}
	if opts.FDRatioThreshold <= 0 {
		opts.FDRatioThreshold = DefaultFDRatioThreshold
	}
	if opts.NowFn == nil {
		opts.NowFn = func() time.Time { return time.Now().UTC() }
	}
	initCap := min(64, opts.TrendCapacity)
	s := &RuntimeSampler{
		opts: opts,
		ring: make([]RuntimeSample, 0, initCap),
	}
	if s.opts.CollectFn == nil {
		s.opts.CollectFn = func() RuntimeSample {
			return CollectRuntimeSample(s.opts.NowFn())
		}
	}
	if s.opts.WritePprofFn == nil {
		s.opts.WritePprofFn = s.writePprofFiles
	}
	return s
}

// Start launches the background sampling loop until ctx is canceled.
// It takes an initial sample synchronously so baseline and current metrics are immediately populated.
func (s *RuntimeSampler) Start(ctx context.Context) {
	if s == nil || ctx == nil {
		return
	}
	s.SampleOnce()
	go func() {
		ticker := time.NewTicker(s.opts.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.SampleOnce()
			}
		}
	}()
}

// SampleOnce performs one runtime/OS sample, updates the 24h ring buffer,
// evaluates thresholds, and writes cooldown-gated pprof snapshots if breached.
func (s *RuntimeSampler) SampleOnce() (RuntimeSample, []RuntimeAlert) {
	if s == nil {
		return RuntimeSample{}, nil
	}
	now := s.opts.NowFn().UTC()
	sample := s.opts.CollectFn()
	if sample.Timestamp == "" {
		sample.Timestamp = now.Format(time.RFC3339)
	}

	s.mu.Lock()
	if !s.hasSample {
		base := sample.NumGoroutine
		if base < 1 {
			base = 1
		}
		s.startedAt = now
		s.baselineGoroutines = base
		s.hasSample = true
		if s.opts.BaselineWarmup <= 0 {
			s.baselineLocked = true
		}
	} else if !s.baselineLocked {
		base := sample.NumGoroutine
		if base < 1 {
			base = 1
		}
		s.baselineGoroutines = base
		if now.Sub(s.startedAt) >= s.opts.BaselineWarmup {
			s.baselineLocked = true
		}
	}
	baseline := s.baselineGoroutines
	baselineLocked := s.baselineLocked
	s.latest = sample

	if s.lastTrendAt.IsZero() || now.Sub(s.lastTrendAt) >= s.opts.TrendGranularity {
		if len(s.ring) < s.opts.TrendCapacity {
			s.ring = append(s.ring, sample)
			s.ringCount = len(s.ring)
			s.ringHead = len(s.ring) % s.opts.TrendCapacity
		} else {
			s.ring[s.ringHead] = sample
			s.ringHead = (s.ringHead + 1) % len(s.ring)
			s.ringCount = len(s.ring)
		}
		s.lastTrendAt = now
	}

	alerts := s.evaluateThresholdsLocked(sample, baseline, baselineLocked)
	s.lastAlerts = alerts

	shouldDump := len(alerts) > 0 && s.opts.PprofDir != "" && (s.lastPprofAt.IsZero() || now.Sub(s.lastPprofAt) >= s.opts.PprofCooldown)
	if shouldDump {
		s.lastPprofAt = now
	}
	onAlert := s.opts.OnAlert
	pprofDir := s.opts.PprofDir
	s.mu.Unlock()

	var dumpPtr *PprofDumpRecord
	if shouldDump {
		reasons := make([]string, 0, len(alerts))
		for _, a := range alerts {
			reasons = append(reasons, a.Code)
		}
		rec, err := s.opts.WritePprofFn(pprofDir, strings.Join(reasons, "+"), now)
		if err != nil && rec.Error == "" {
			rec.Error = err.Error()
		}
		s.mu.Lock()
		s.pprofDumps = append(s.pprofDumps, rec)
		if len(s.pprofDumps) > 20 {
			s.pprofDumps = s.pprofDumps[len(s.pprofDumps)-20:]
		}
		s.mu.Unlock()
		cp := rec
		dumpPtr = &cp
	}

	if len(alerts) > 0 && onAlert != nil {
		onAlert(sample, alerts, dumpPtr)
	}
	return sample, alerts
}

func (s *RuntimeSampler) evaluateThresholdsLocked(sample RuntimeSample, baseline int, baselineLocked bool) []RuntimeAlert {
	var alerts []RuntimeAlert
	if sample.GoMemLimitBytes > 0 && sample.GoMemLimitBytes < math.MaxInt64/2 && sample.RSSBytes > 0 {
		limitThreshold := uint64(float64(sample.GoMemLimitBytes) * s.opts.RSSLimitMultiplier)
		if sample.RSSBytes > limitThreshold {
			alerts = append(alerts, RuntimeAlert{
				Code:     "runtime_rss_high",
				Severity: "warn",
				Message:  fmt.Sprintf("Process RSS (%d MiB) exceeded %.1fx GOMEMLIMIT (%d MiB)", sample.RSSBytes>>20, s.opts.RSSLimitMultiplier, sample.GoMemLimitBytes>>20),
				Detail:   fmt.Sprintf("rssBytes=%d heapSysBytes=%d nativeRssBytes=%d goMemLimitBytes=%d", sample.RSSBytes, sample.HeapSysBytes, sample.NativeRSSBytes, sample.GoMemLimitBytes),
			})
		}
	}
	if baselineLocked && baseline > 0 {
		gThresh := int(math.Ceil(float64(baseline) * s.opts.GoroutineMultiplier))
		if sample.NumGoroutine > gThresh && sample.NumGoroutine > s.opts.GoroutineMinAbs {
			alerts = append(alerts, RuntimeAlert{
				Code:     "runtime_goroutines_high",
				Severity: "warn",
				Message:  fmt.Sprintf("Goroutine count (%d) exceeded %.1fx baseline (%d) and threshold (%d)", sample.NumGoroutine, s.opts.GoroutineMultiplier, baseline, s.opts.GoroutineMinAbs),
				Detail:   fmt.Sprintf("numGoroutine=%d baseline=%d", sample.NumGoroutine, baseline),
			})
		}
	}
	if sample.MaxFDs > 0 && sample.FDUsageRatio > s.opts.FDRatioThreshold {
		alerts = append(alerts, RuntimeAlert{
			Code:     "runtime_fds_high",
			Severity: "warn",
			Message:  fmt.Sprintf("Open file descriptors (%d / %d, %.1f%%) exceeded %.0f%% limit", sample.OpenFDs, sample.MaxFDs, sample.FDUsageRatio*100, s.opts.FDRatioThreshold*100),
			Detail:   fmt.Sprintf("openFds=%d maxFds=%d ratio=%.4f", sample.OpenFDs, sample.MaxFDs, sample.FDUsageRatio),
		})
	}
	return alerts
}

// Snapshot returns the current sample, active alerts, 24h trend ring buffer, and pprof dump history.
func (s *RuntimeSampler) Snapshot(includeTrend bool) RuntimeSamplerSnapshot {
	if s == nil {
		cur := CollectRuntimeSample(time.Now().UTC())
		return RuntimeSamplerSnapshot{Current: cur}
	}
	s.mu.RLock()
	hasSample := s.hasSample
	cur := s.latest
	base := s.baselineGoroutines
	alerts := append([]RuntimeAlert(nil), s.lastAlerts...)
	dumps := append([]PprofDumpRecord(nil), s.pprofDumps...)
	pprofDir := s.opts.PprofDir
	capN := s.opts.TrendCapacity
	var trend []RuntimeSample
	if includeTrend && s.ringCount > 0 {
		if len(s.ring) < s.opts.TrendCapacity {
			trend = append([]RuntimeSample(nil), s.ring...)
		} else {
			trend = make([]RuntimeSample, 0, len(s.ring))
			start := s.ringHead
			for i := 0; i < len(s.ring); i++ {
				idx := (start + i) % len(s.ring)
				trend = append(trend, s.ring[idx])
			}
		}
	}
	s.mu.RUnlock()

	if !hasSample {
		cur = s.opts.CollectFn()
	}
	return RuntimeSamplerSnapshot{
		Current:            cur,
		BaselineGoroutines: base,
		Alerts:             alerts,
		Trend:              trend,
		TrendCapacity:      capN,
		PprofDumps:         dumps,
		PprofDir:           pprofDir,
	}
}

func (s *RuntimeSampler) writePprofFiles(dir, reason string, now time.Time) (PprofDumpRecord, error) {
	rec := PprofDumpRecord{
		Timestamp: now.Format(time.RFC3339),
		Reason:    reason,
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		rec.Error = err.Error()
		return rec, err
	}
	safeReason := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, reason)
	if len(safeReason) > 48 {
		safeReason = safeReason[:48]
	}
	ts := now.UTC().Format("20060102T150405Z")

	var totalBytes int64
	goroutineName := fmt.Sprintf("goroutine-%s-%s.pprof", ts, safeReason)
	goroutinePath := filepath.Join(dir, goroutineName)
	if f, err := os.OpenFile(goroutinePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
		if prof := pprof.Lookup("goroutine"); prof != nil {
			_ = prof.WriteTo(f, 1)
		}
		if info, serr := f.Stat(); serr == nil {
			totalBytes += info.Size()
		}
		_ = f.Close()
		rec.GoroutineFile = goroutineName
	} else {
		rec.Error = err.Error()
	}

	heapName := fmt.Sprintf("heap-%s-%s.pprof", ts, safeReason)
	heapPath := filepath.Join(dir, heapName)
	if f, err := os.OpenFile(heapPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
		_ = pprof.WriteHeapProfile(f)
		if info, serr := f.Stat(); serr == nil {
			totalBytes += info.Size()
		}
		_ = f.Close()
		rec.HeapFile = heapName
	} else if rec.Error == "" {
		rec.Error = err.Error()
	}

	rec.BytesWritten = totalBytes
	prunePprofDir(dir, s.opts.MaxPprofFiles, s.opts.MaxPprofTotalBytes)
	if rec.Error != "" {
		return rec, fmt.Errorf("%s", rec.Error)
	}
	return rec, nil
}

func prunePprofDir(dir string, maxFiles int, maxTotalBytes int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type fileMeta struct {
		path    string
		modTime time.Time
		size    int64
	}
	var files []fileMeta
	var total int64
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".pprof") {
			continue
		}
		info, err := ent.Info()
		if err != nil {
			continue
		}
		files = append(files, fileMeta{
			path:    filepath.Join(dir, ent.Name()),
			modTime: info.ModTime(),
			size:    info.Size(),
		})
		total += info.Size()
	}
	// Oldest first so we prune oldest snapshots.
	sort.Slice(files, func(i, j int) bool {
		if !files[i].modTime.Equal(files[j].modTime) {
			return files[i].modTime.Before(files[j].modTime)
		}
		return files[i].path < files[j].path
	})
	for len(files) > 0 && ((maxFiles > 0 && len(files) > maxFiles) || (maxTotalBytes > 0 && total > maxTotalBytes)) {
		f := files[0]
		files = files[1:]
		total -= f.size
		_ = os.Remove(f.path)
	}
}

// CollectRuntimeSample gathers lock-free Go runtime/metrics counters plus OS RSS and FD counts.
func CollectRuntimeSample(now time.Time) RuntimeSample {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	samples := [8]metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/heap/unused:bytes"},
		{Name: "/memory/classes/heap/free:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
		{Name: "/gc/heap/objects:objects"},
		{Name: "/gc/heap/goal:bytes"},
		{Name: "/gc/gomemlimit:bytes"},
		{Name: "/gc/pauses:seconds"},
	}
	metrics.Read(samples[:])

	getUint := func(idx int) uint64 {
		if samples[idx].Value.Kind() == metrics.KindUint64 {
			return samples[idx].Value.Uint64()
		}
		return 0
	}

	heapObjectsBytes := getUint(0)
	heapUnusedBytes := getUint(1)
	heapFreeBytes := getUint(2)
	heapReleasedBytes := getUint(3)
	heapObjects := getUint(4)
	nextGC := getUint(5)
	var goMemLimit int64
	if samples[6].Value.Kind() == metrics.KindUint64 {
		v := samples[6].Value.Uint64()
		if v <= math.MaxInt64 {
			goMemLimit = int64(v)
		}
	}
	var pauseTotalNs uint64
	if samples[7].Value.Kind() == metrics.KindFloat64Histogram {
		h := samples[7].Value.Float64Histogram()
		pauseTotalNs = estimateHistogramSumNs(h)
	}

	heapInuse := heapObjectsBytes + heapUnusedBytes
	heapSys := heapInuse + heapFreeBytes + heapReleasedBytes

	rssBytes := readSelfRSSBytes()
	var nativeRSS uint64
	if rssBytes > heapSys {
		nativeRSS = rssBytes - heapSys
	}
	openFDs, maxFDs := readSelfFDUsage()
	var fdRatio float64
	if maxFDs > 0 && openFDs > 0 {
		fdRatio = float64(openFDs) / float64(maxFDs)
	}

	return RuntimeSample{
		Timestamp:       now.UTC().Format(time.RFC3339),
		HeapAllocBytes:  heapObjectsBytes,
		HeapInuseBytes:  heapInuse,
		HeapSysBytes:    heapSys,
		HeapObjects:     heapObjects,
		NextGCBytes:     nextGC,
		PauseTotalNs:    pauseTotalNs,
		RSSBytes:        rssBytes,
		NativeRSSBytes:  nativeRSS,
		GoMemLimitBytes: goMemLimit,
		NumGoroutine:    runtime.NumGoroutine(),
		OpenFDs:         openFDs,
		MaxFDs:          maxFDs,
		FDUsageRatio:    fdRatio,
	}
}

func estimateHistogramSumNs(h *metrics.Float64Histogram) uint64 {
	if h == nil || len(h.Counts) == 0 || len(h.Buckets) < len(h.Counts)+1 {
		return 0
	}
	var totalSec float64
	for i, c := range h.Counts {
		if c == 0 {
			continue
		}
		lo := h.Buckets[i]
		hi := h.Buckets[i+1]
		var rep float64
		switch {
		case math.IsInf(lo, -1) && !math.IsInf(hi, 1):
			rep = hi
		case math.IsInf(hi, 1) && !math.IsInf(lo, -1):
			rep = lo
		case !math.IsInf(lo, 0) && !math.IsInf(hi, 0):
			rep = (lo + hi) * 0.5
		}
		if rep > 0 {
			totalSec += rep * float64(c)
		}
	}
	if totalSec <= 0 {
		return 0
	}
	return uint64(totalSec * 1e9)
}
