package project

import (
	"sync/atomic"
	"time"
)

const MirrorFetchSummaryEvent = "daemon_mirror_fetch_summary"

// MirrorFetchSummary is the JSON-serializable snapshot of daemon mirror fetch metrics.
type MirrorFetchSummary struct {
	Event                string `json:"event"`
	FetchCount           int64  `json:"fetch_count"`
	NoopCount            int64  `json:"noop_count"`
	ErrorCount           int64  `json:"error_count"`
	TotalDurationMS      int64  `json:"total_duration_ms"`
	BatteryDeferredCount int64  `json:"battery_deferred_count"`
}

// MirrorFetchMetrics is a lock-free, thread-safe aggregator for mirror git fetch calls.
type MirrorFetchMetrics struct {
	fetchCount           atomic.Int64
	noopCount            atomic.Int64
	errorCount           atomic.Int64
	totalDurationMS      atomic.Int64
	batteryDeferredCount atomic.Int64
}

// RecordFetch records the outcome and duration of a single upstream mirror fetch.
func (m *MirrorFetchMetrics) RecordFetch(duration time.Duration, changed bool, err error) {
	if m == nil {
		return
	}
	m.fetchCount.Add(1)
	if ms := duration.Milliseconds(); ms > 0 {
		m.totalDurationMS.Add(ms)
	}
	if err != nil {
		m.errorCount.Add(1)
		return
	}
	if !changed {
		m.noopCount.Add(1)
	}
}

// RecordBatteryDeferred increments the counter for fetches deferred due to battery power backoff.
func (m *MirrorFetchMetrics) RecordBatteryDeferred() {
	if m == nil {
		return
	}
	m.batteryDeferredCount.Add(1)
}

// Snapshot returns a consistent-schema summary suitable for structured logging or JSON export.
func (m *MirrorFetchMetrics) Snapshot() MirrorFetchSummary {
	if m == nil {
		return MirrorFetchSummary{Event: MirrorFetchSummaryEvent}
	}
	return MirrorFetchSummary{
		Event:                MirrorFetchSummaryEvent,
		FetchCount:           m.fetchCount.Load(),
		NoopCount:            m.noopCount.Load(),
		ErrorCount:           m.errorCount.Load(),
		TotalDurationMS:      m.totalDurationMS.Load(),
		BatteryDeferredCount: m.batteryDeferredCount.Load(),
	}
}

// Reset zeroes all counters. Intended for tests or periodic flush cycles.
func (m *MirrorFetchMetrics) Reset() {
	if m == nil {
		return
	}
	m.fetchCount.Store(0)
	m.noopCount.Store(0)
	m.errorCount.Store(0)
	m.totalDurationMS.Store(0)
	m.batteryDeferredCount.Store(0)
}
