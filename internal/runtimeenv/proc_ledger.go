package runtimeenv

import (
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// ManagedProcessEntry describes a live managed child process tracked in the ledger.
type ManagedProcessEntry struct {
	PID       int       `json:"pid"`
	Kind      string    `json:"kind"`
	Label     string    `json:"label,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	UptimeSec int64     `json:"uptimeSec"`
	RSSBytes  uint64    `json:"rssBytes"`
}

// ExternalProcessSource supplies externally tracked managed child processes
// (e.g. pebble-kit/desktop Xvfb/ffmpeg/bothost or detached runnerd).
type ExternalProcessSource struct {
	Active        []ManagedProcessEntry
	AbnormalExits uint64
	SigkillExits  uint64
}

// ManagedProcessSnapshot aggregates active counts by kind, longest uptime,
// total RSS, Top-N RSS consumers, and cumulative abnormal / SIGKILL(137) exits.
type ManagedProcessSnapshot struct {
	TotalActive   int                   `json:"totalActive"`
	CountsByKind  map[string]int        `json:"countsByKind"`
	MaxUptimeSec  int64                 `json:"maxUptimeSec"`
	TotalRSSBytes uint64                `json:"totalRssBytes"`
	TopByRSS      []ManagedProcessEntry `json:"topByRss,omitempty"`
	AbnormalExits uint64                `json:"abnormalExits"`
	SigkillExits  uint64                `json:"sigkillExits"`
}

type managedProcRecord struct {
	pid       int
	kind      string
	label     string
	startedAt time.Time
}

var (
	procLedgerMu       sync.RWMutex
	procLedgerActive   = make(map[uint64]managedProcRecord)
	procLedgerSeq      atomic.Uint64
	procLedgerAbnormal atomic.Uint64
	procLedgerSigkill  atomic.Uint64
)

// RegisterManagedProcess records a newly spawned managed child process (e.g.
// harness CLI, llama-server) and returns an idempotent completion callback.
// Call the returned callback with cmd.Wait()'s error (or nil if intentionally killed).
func RegisterManagedProcess(kind, label string, pid int) func(waitErr error) {
	if pid <= 0 {
		return func(error) {}
	}
	if kind == "" {
		kind = "unknown"
	}
	id := procLedgerSeq.Add(1)
	procLedgerMu.Lock()
	procLedgerActive[id] = managedProcRecord{
		pid:       pid,
		kind:      kind,
		label:     label,
		startedAt: time.Now().UTC(),
	}
	procLedgerMu.Unlock()

	var once sync.Once
	return func(waitErr error) {
		once.Do(func() {
			procLedgerMu.Lock()
			delete(procLedgerActive, id)
			procLedgerMu.Unlock()
			if waitErr != nil {
				classifyManagedProcessExit(waitErr)
			}
		})
	}
}

// SnapshotManagedProcesses combines locally registered managed child processes
// with any external process sources (desktop, runnerd), queries OS RSS per PID,
// and returns the aggregated ledger with Top-N RSS consumers.
func SnapshotManagedProcesses(topN int, extras ...ExternalProcessSource) ManagedProcessSnapshot {
	if topN <= 0 {
		topN = 10
	}
	now := time.Now().UTC()
	seenPID := make(map[int]struct{}, 32)
	entries := make([]ManagedProcessEntry, 0, 32)

	procLedgerMu.RLock()
	for _, rec := range procLedgerActive {
		if rec.pid <= 0 {
			continue
		}
		seenPID[rec.pid] = struct{}{}
		entries = append(entries, ManagedProcessEntry{
			PID:       rec.pid,
			Kind:      rec.kind,
			Label:     rec.label,
			StartedAt: rec.startedAt,
		})
	}
	procLedgerMu.RUnlock()

	abnormal := procLedgerAbnormal.Load()
	sigkill := procLedgerSigkill.Load()

	for _, ext := range extras {
		abnormal += ext.AbnormalExits
		sigkill += ext.SigkillExits
		for _, ent := range ext.Active {
			if ent.PID <= 0 {
				continue
			}
			if _, dup := seenPID[ent.PID]; dup {
				continue
			}
			seenPID[ent.PID] = struct{}{}
			if ent.Kind == "" {
				ent.Kind = "unknown"
			}
			entries = append(entries, ent)
		}
	}

	byKind := make(map[string]int, 8)
	var maxUptime int64
	var totalRSS uint64
	for i := range entries {
		e := &entries[i]
		byKind[e.Kind]++
		if !e.StartedAt.IsZero() && now.After(e.StartedAt) {
			up := int64(now.Sub(e.StartedAt).Seconds())
			if up > 0 {
				e.UptimeSec = up
			}
		}
		if e.UptimeSec > maxUptime {
			maxUptime = e.UptimeSec
		}
		if e.RSSBytes == 0 {
			e.RSSBytes = ReadProcessRSSBytes(e.PID)
		}
		totalRSS += e.RSSBytes
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].RSSBytes != entries[j].RSSBytes {
			return entries[i].RSSBytes > entries[j].RSSBytes
		}
		if entries[i].UptimeSec != entries[j].UptimeSec {
			return entries[i].UptimeSec > entries[j].UptimeSec
		}
		return entries[i].PID < entries[j].PID
	})

	top := entries
	if len(top) > topN {
		top = entries[:topN]
	}
	return ManagedProcessSnapshot{
		TotalActive:   len(entries),
		CountsByKind:  byKind,
		MaxUptimeSec:  maxUptime,
		TotalRSSBytes: totalRSS,
		TopByRSS:      top,
		AbnormalExits: abnormal,
		SigkillExits:  sigkill,
	}
}

// ReadProcessRSSBytes returns the resident set size in bytes for the given PID
// (0 if unavailable or process has exited).
func ReadProcessRSSBytes(pid int) uint64 {
	return readProcessRSSBytes(pid)
}

// IsProcessAlive reports whether the process with the given PID currently exists.
func IsProcessAlive(pid int) bool {
	return isProcessAlive(pid)
}
