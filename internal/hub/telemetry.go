package hub

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/runnerd"
	"bot-hub/internal/runtimeenv"
	"bot-hub/internal/state"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jarvisluk/pebble-kit/ssebroker"
)

type hubTelemetry struct {
	// Auto-compact outcomes (P1-7).
	acTriggered       atomic.Uint64
	acSucceeded       atomic.Uint64
	acFailed          atomic.Uint64
	acLowGain         atomic.Uint64
	acCooldownSkipped atomic.Uint64
	acStagedOnCold    atomic.Uint64

	// Warm-route / handoff / circuit-breaker counters (P1-6).
	warmRouteHits       atomic.Uint64
	warmRouteFallbacks  atomic.Uint64
	crossHostHandoffs   atomic.Uint64
	circuitBreakerTrips atomic.Uint64

	// Task watchdog stage trigger counts (P1-6).
	wdStallChecks         atomic.Uint64
	wdEscalations         atomic.Uint64
	wdUserCards           atomic.Uint64
	wdAutoStops           atomic.Uint64
	wdSilentAllows        atomic.Uint64
	wdCrossHostGraces     atomic.Uint64
	wdFencedOrphanSettles atomic.Uint64

	// SSE broker counters aligned with pebble-kit/ssebroker.BrokerStats (P0-4).
	sseSlowOverflows    atomic.Uint64
	sseSlowDrops        atomic.Uint64
	sseHistoryGapResync atomic.Uint64
	ssePublished        atomic.Uint64

	// Mesh RPC latency buckets by RPC kind (P2-10).
	rpcOnce    sync.Once
	rpcLatency *diaglog.LatencyRegistry
}

func (t *hubTelemetry) rpcRegistry() *diaglog.LatencyRegistry {
	t.rpcOnce.Do(func() {
		t.rpcLatency = diaglog.NewLatencyRegistry(128)
	})
	return t.rpcLatency
}

// AutoCompactTelemetry summarizes auto-compact execution outcomes.
type AutoCompactTelemetry struct {
	Triggered       uint64 `json:"triggered"`
	Succeeded       uint64 `json:"succeeded"`
	Failed          uint64 `json:"failed"`
	LowGain         uint64 `json:"lowGain"`
	CooldownSkipped uint64 `json:"cooldownSkipped"`
	StagedOnCold    uint64 `json:"stagedOnCold"`
}

// WarmRouteTelemetry summarizes warm-route and cross-host handoff counters.
type WarmRouteTelemetry struct {
	Hits                uint64 `json:"hits"`
	Fallbacks           uint64 `json:"fallbacks"`
	CrossHostHandoffs   uint64 `json:"crossHostHandoffs"`
	CircuitBreakerTrips uint64 `json:"circuitBreakerTrips"`
}

// TaskWatchdogTelemetry summarizes task_watchdog stage trigger counts.
type TaskWatchdogTelemetry struct {
	StallChecks         uint64 `json:"stallChecks"`
	Escalations         uint64 `json:"escalations"`
	UserCards           uint64 `json:"userCards"`
	AutoStops           uint64 `json:"autoStops"`
	SilentAllows        uint64 `json:"silentAllows"`
	CrossHostGraces     uint64 `json:"crossHostGraces"`
	FencedOrphanSettles uint64 `json:"fencedOrphanSettles"`
}

// TaskQueueTelemetry summarizes live active/queued subtasks and active Ripples.
type TaskQueueTelemetry struct {
	ActiveTurns   int `json:"activeTurns"`
	QueuedTurns   int `json:"queuedTurns"`
	ActiveTasks   int `json:"activeTasks"`
	QueuedTasks   int `json:"queuedTasks"`
	ActiveRipples int `json:"activeRipples"`
}

// HubTelemetrySnapshot is the structured scheduling/runtime telemetry exported to /api/debug/runtime.
type HubTelemetrySnapshot struct {
	WarmRoute   WarmRouteTelemetry              `json:"warmRoute"`
	Tasks       TaskQueueTelemetry              `json:"tasks"`
	Watchdog    TaskWatchdogTelemetry           `json:"watchdog"`
	AutoCompact AutoCompactTelemetry            `json:"autoCompact"`
	SSE         ssebroker.BrokerStats           `json:"sse"`
	MeshRPC     map[string]diaglog.LatencyStats `json:"meshRpc,omitempty"`
}

func (h *Hub) RecordWarmRouteHit() {
	if h != nil {
		h.telemetry.warmRouteHits.Add(1)
	}
}

func (h *Hub) RecordWarmRouteFallback() {
	if h != nil {
		h.telemetry.warmRouteFallbacks.Add(1)
	}
}

func (h *Hub) RecordCrossHostHandoff() {
	if h != nil {
		h.telemetry.crossHostHandoffs.Add(1)
	}
}

func (h *Hub) RecordCircuitBreakerTrip() {
	if h != nil {
		h.telemetry.circuitBreakerTrips.Add(1)
	}
}

func (h *Hub) RecordWatchdogStallCheck() {
	if h != nil {
		h.telemetry.wdStallChecks.Add(1)
	}
}

func (h *Hub) RecordWatchdogEscalation() {
	if h != nil {
		h.telemetry.wdEscalations.Add(1)
	}
}

func (h *Hub) RecordWatchdogUserCard() {
	if h != nil {
		h.telemetry.wdUserCards.Add(1)
	}
}

func (h *Hub) RecordWatchdogAutoStop() {
	if h != nil {
		h.telemetry.wdAutoStops.Add(1)
	}
}

func (h *Hub) RecordWatchdogSilentAllow() {
	if h != nil {
		h.telemetry.wdSilentAllows.Add(1)
	}
}

func (h *Hub) RecordWatchdogCrossHostGrace() {
	if h != nil {
		h.telemetry.wdCrossHostGraces.Add(1)
	}
}

func (h *Hub) RecordWatchdogFencedOrphanSettle() {
	if h != nil {
		h.telemetry.wdFencedOrphanSettles.Add(1)
	}
}

// ObserveMeshRPC records a Mesh RPC call/handler latency sample under kind.
func (h *Hub) ObserveMeshRPC(kind string, d time.Duration, isErr bool) {
	if h == nil {
		return
	}
	h.telemetry.rpcRegistry().Observe(kind, d, isErr)
}

// SSEStats returns a lock-free snapshot of active SSE subscribers and overflow/resync counts.
func (h *Hub) SSEStats() ssebroker.BrokerStats {
	if h == nil {
		return ssebroker.BrokerStats{}
	}
	return ssebroker.BrokerStats{
		ActiveSubscribers:     int(h.sseSubCount.Load()),
		SlowConsumerOverflows: h.telemetry.sseSlowOverflows.Load(),
		SlowConsumerDrops:     h.telemetry.sseSlowDrops.Load(),
		HistoryGapResyncs:     h.telemetry.sseHistoryGapResync.Load(),
		TotalPublished:        h.telemetry.ssePublished.Load(),
	}
}

// RuntimeSampler returns the Hub's RuntimeSampler (falling back to the process default).
func (h *Hub) RuntimeSampler() *runtimeenv.RuntimeSampler {
	if h != nil && h.runtimeSampler != nil {
		return h.runtimeSampler
	}
	return runtimeenv.DefaultRuntimeSampler()
}

// ManagedProcessesSnapshot aggregates managed subprocesses across harness CLIs,
// llama-server, pebble-kit/desktop (Xvfb/ffmpeg/encoder_worker/bothost), and runnerd.
func (h *Hub) ManagedProcessesSnapshot(topN int) runtimeenv.ManagedProcessSnapshot {
	var extras []runtimeenv.ExternalProcessSource

	deskSnap := desktop.ManagedProcessSnapshot()
	if len(deskSnap.Active) > 0 || deskSnap.AbnormalExits > 0 || deskSnap.SigkillExits > 0 {
		deskActive := make([]runtimeenv.ManagedProcessEntry, 0, len(deskSnap.Active))
		for _, ent := range deskSnap.Active {
			deskActive = append(deskActive, runtimeenv.ManagedProcessEntry{
				PID:       ent.PID,
				Kind:      ent.Kind,
				Label:     ent.Label,
				StartedAt: ent.StartedAt,
			})
		}
		extras = append(extras, runtimeenv.ExternalProcessSource{
			Active:        deskActive,
			AbnormalExits: deskSnap.AbnormalExits,
			SigkillExits:  deskSnap.SigkillExits,
		})
	}

	if h != nil {
		if sd := h.stateDir(); sd != "" {
			if meta, err := runnerd.ReadMeta(sd); err == nil && meta.PID > 0 && runtimeenv.IsProcessAlive(meta.PID) {
				var started time.Time
				if ts, perr := time.Parse(time.RFC3339Nano, meta.StartedAt); perr == nil {
					started = ts.UTC()
				} else if ts, perr := time.Parse(time.RFC3339, meta.StartedAt); perr == nil {
					started = ts.UTC()
				}
				extras = append(extras, runtimeenv.ExternalProcessSource{
					Active: []runtimeenv.ManagedProcessEntry{{
						PID:       meta.PID,
						Kind:      "runnerd",
						Label:     meta.Version,
						StartedAt: started,
					}},
				})
			}
		}
	}

	return runtimeenv.SnapshotManagedProcesses(topN, extras...)
}

// TelemetrySnapshot returns a point-in-time snapshot of Hub scheduling,
// watchdog, auto-compact, SSE broker, and Mesh RPC latency metrics.
func (h *Hub) TelemetrySnapshot() HubTelemetrySnapshot {
	if h == nil {
		return HubTelemetrySnapshot{}
	}
	act := h.DrainActivity()
	var queuedTasks, activeRipples int
	if h.store != nil {
		if qTasks, err := h.store.ListBotTasks("", state.TaskListFilter{Statuses: []string{state.TaskStatusQueued}, Limit: 200}); err == nil {
			queuedTasks = len(qTasks)
		}
		if rips, err := h.store.ListRipples("", state.RippleListFilter{Status: state.RippleStatusActive, Limit: 200}); err == nil {
			activeRipples = len(rips)
		}
	}
	return HubTelemetrySnapshot{
		WarmRoute: WarmRouteTelemetry{
			Hits:                h.telemetry.warmRouteHits.Load(),
			Fallbacks:           h.telemetry.warmRouteFallbacks.Load(),
			CrossHostHandoffs:   h.telemetry.crossHostHandoffs.Load(),
			CircuitBreakerTrips: h.telemetry.circuitBreakerTrips.Load(),
		},
		Tasks: TaskQueueTelemetry{
			ActiveTurns:   act.ActiveTurns,
			QueuedTurns:   act.QueuedTurns,
			ActiveTasks:   act.ActiveTasks,
			QueuedTasks:   queuedTasks,
			ActiveRipples: activeRipples,
		},
		Watchdog: TaskWatchdogTelemetry{
			StallChecks:         h.telemetry.wdStallChecks.Load(),
			Escalations:         h.telemetry.wdEscalations.Load(),
			UserCards:           h.telemetry.wdUserCards.Load(),
			AutoStops:           h.telemetry.wdAutoStops.Load(),
			SilentAllows:        h.telemetry.wdSilentAllows.Load(),
			CrossHostGraces:     h.telemetry.wdCrossHostGraces.Load(),
			FencedOrphanSettles: h.telemetry.wdFencedOrphanSettles.Load(),
		},
		AutoCompact: AutoCompactTelemetry{
			Triggered:       h.telemetry.acTriggered.Load(),
			Succeeded:       h.telemetry.acSucceeded.Load(),
			Failed:          h.telemetry.acFailed.Load(),
			LowGain:         h.telemetry.acLowGain.Load(),
			CooldownSkipped: h.telemetry.acCooldownSkipped.Load(),
			StagedOnCold:    h.telemetry.acStagedOnCold.Load(),
		},
		SSE:     h.SSEStats(),
		MeshRPC: h.telemetry.rpcRegistry().Snapshot(),
	}
}
