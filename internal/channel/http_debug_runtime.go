package channel

import (
	"bot-hub/internal/desktop"
	"bot-hub/internal/diaglog"
	"bot-hub/internal/eventlog"
	"bot-hub/internal/hub"
	"bot-hub/internal/memory"
	"bot-hub/internal/protocol"
	"bot-hub/internal/runtimeenv"
	"bot-hub/internal/state"
	"fmt"
	"net/http"
	httppprof "net/http/pprof"
	"strings"
	"time"

	"github.com/jarvisluk/pebble-kit/mesh"
	"github.com/jarvisluk/pebble-kit/ssebroker"
)

// HealthRuntime is the compact runtime/storage/process/stream/sync summary embedded in /api/health.
type HealthRuntime struct {
	HeapAllocBytes          uint64  `json:"heapAllocBytes"`
	HeapSysBytes            uint64  `json:"heapSysBytes"`
	RSSBytes                uint64  `json:"rssBytes"`
	NativeRSSBytes          uint64  `json:"nativeRssBytes"`
	GoMemLimitBytes         int64   `json:"goMemLimitBytes"`
	NumGoroutine            int     `json:"numGoroutine"`
	OpenFDs                 int     `json:"openFds"`
	MaxFDs                  uint64  `json:"maxFds"`
	FDUsageRatio            float64 `json:"fdUsageRatio"`
	StateWALBytes           int64   `json:"stateWalBytes"`
	EventLogWALBytes        int64   `json:"eventLogWalBytes"`
	SQLiteBusyErrors        uint64  `json:"sqliteBusyErrors"`
	SQLiteSlowOps           uint64  `json:"sqliteSlowOps"`
	ManagedProcsActive      int     `json:"managedProcsActive"`
	ManagedProcsRSSBytes    uint64  `json:"managedProcsRssBytes"`
	ManagedProcsSigkills    uint64  `json:"managedProcsSigkills"`
	ActiveDesktopStreams    int     `json:"activeDesktopStreams"`
	DesktopForwardInFlight  int     `json:"desktopForwardInFlight"`
	DesktopForwardDropped   uint64  `json:"desktopForwardDropped"`
	SSESubscribers          int     `json:"sseSubscribers"`
	SSESlowOverflows        uint64  `json:"sseSlowOverflows"`
	SyncUnresolvedConflicts int     `json:"syncUnresolvedConflicts"`
	MeshReconnects          uint64  `json:"meshReconnects"`
	MeshPathSwitches        uint64  `json:"meshPathSwitches"`
}

// DesktopRuntimeSnapshot summarizes live desktop streaming sessions, virtual displays,
// desktop-owned child processes, and Mesh forwarding queue watermarks.
type DesktopRuntimeSnapshot struct {
	ActiveVideoStreams int                            `json:"activeVideoStreams"`
	ActiveViewers      int                            `json:"activeViewers"`
	EnginePool         desktop.EnginePoolRuntimeStats `json:"enginePool"`
	ManagedProcs       desktop.ManagedProcStats       `json:"managedProcs"`
	MeshBridge         DesktopMeshBridgeStats         `json:"meshBridge"`
}

// StorageRuntimeSnapshot summarizes SQLite WAL/checkpoint/busy/slow/group-commit stats.
type StorageRuntimeSnapshot struct {
	State    state.SQLiteTelemetrySnapshot      `json:"state"`
	EventLog *eventlog.StorageTelemetrySnapshot `json:"eventLog,omitempty"`
}

// MemoryRuntimeTelemetry summarizes memory recall latency and search cache usage.
type MemoryRuntimeTelemetry struct {
	SearchCache     memory.SearchCacheStatsSnapshot `json:"searchCache"`
	SearchTelemetry memory.SearchTelemetrySnapshot  `json:"searchTelemetry"`
}

// DebugRuntimeResponse is the full diagnostics payload returned by GET /api/debug/runtime.
type DebugRuntimeResponse struct {
	CheckedAt   string                            `json:"checkedAt"`
	HostID      string                            `json:"hostId,omitempty"`
	Version     string                            `json:"version,omitempty"`
	Runtime     runtimeenv.RuntimeSamplerSnapshot `json:"runtime"`
	Storage     StorageRuntimeSnapshot            `json:"storage"`
	Processes   runtimeenv.ManagedProcessSnapshot `json:"processes"`
	Desktop     DesktopRuntimeSnapshot            `json:"desktop"`
	SSE         ssebroker.BrokerStats             `json:"sse"`
	Hub         hub.HubTelemetrySnapshot          `json:"hub"`
	Sync        syncStatusWithMesh                `json:"sync"`
	Mesh        *mesh.TransportStats              `json:"mesh,omitempty"`
	Memory      *MemoryRuntimeTelemetry           `json:"memory,omitempty"`
	HTTPLatency map[string]diaglog.LatencyStats   `json:"httpLatency,omitempty"`
}

func (s *HTTPServer) httpLatencyRegistry() *diaglog.LatencyRegistry {
	s.httpLatencyOnce.Do(func() {
		s.httpLatency = diaglog.NewLatencyRegistry(256)
	})
	return s.httpLatency
}

func (s *HTTPServer) observeHTTPRequest(r *http.Request, dur time.Duration, isErr bool) {
	if s == nil || r == nil {
		return
	}
	key := strings.TrimSpace(r.Pattern)
	if key == "" {
		key = normalizeHTTPRouteTemplate(r.Method, r.URL.Path)
	}
	s.httpLatencyRegistry().Observe(key, dur, isErr)
}

func normalizeHTTPRouteTemplate(method, rawPath string) string {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		p = "/"
	}
	if !strings.HasPrefix(p, "/api/") && !strings.HasPrefix(p, "/hooks/") {
		return method + " /_static"
	}
	parts := strings.Split(p, "/")
	for i := 2; i < len(parts); i++ {
		seg := parts[i]
		if seg == "" {
			continue
		}
		if looksLikeDynamicPathSegment(seg) {
			parts[i] = "{id}"
		}
	}
	return method + " " + strings.Join(parts, "/")
}

func looksLikeDynamicPathSegment(seg string) bool {
	if len(seg) >= 16 {
		return true
	}
	if strings.HasPrefix(seg, "tsk_") || strings.HasPrefix(seg, "ses_") ||
		strings.HasPrefix(seg, "rpl_") || strings.HasPrefix(seg, "msg_") ||
		strings.HasPrefix(seg, "mem_") || strings.HasPrefix(seg, "apr_") ||
		strings.HasPrefix(seg, "qst_") || strings.HasPrefix(seg, "sec_") {
		return true
	}
	allDigits := len(seg) > 0
	for i := 0; i < len(seg); i++ {
		if seg[i] < '0' || seg[i] > '9' {
			allDigits = false
			break
		}
	}
	return allDigits
}

func (s *HTTPServer) collectDesktopRuntimeSnapshot() DesktopRuntimeSnapshot {
	snap := DesktopRuntimeSnapshot{
		ManagedProcs: desktop.ManagedProcessSnapshot(),
	}
	if s == nil {
		return snap
	}
	snap.ActiveVideoStreams = int(s.activeVideoStreamsCount.Load())
	s.v2ViewersMu.Lock()
	for _, cnt := range s.v2Viewers {
		snap.ActiveViewers += cnt
	}
	s.v2ViewersMu.Unlock()
	if pool := s.localDeskPool(); pool != nil {
		snap.EnginePool = s.cachedEnginePoolRuntimeStats(pool)
	}
	if br := s.DesktopMeshBridge(); br != nil {
		snap.MeshBridge = br.Stats()
	}
	return snap
}

func (s *HTTPServer) cachedEnginePoolRuntimeStats(pool *desktop.EnginePool) desktop.EnginePoolRuntimeStats {
	const cacheTTL = time.Second
	now := time.Now()
	s.deskPoolStatsMu.Lock()
	if s.deskPoolStatsPool == pool && !s.deskPoolStatsAt.IsZero() && now.Sub(s.deskPoolStatsAt) < cacheTTL {
		val := s.deskPoolStatsVal
		s.deskPoolStatsMu.Unlock()
		return val
	}
	s.deskPoolStatsMu.Unlock()

	val := pool.RuntimeStats()
	s.deskPoolStatsMu.Lock()
	s.deskPoolStatsPool = pool
	s.deskPoolStatsVal = val
	s.deskPoolStatsAt = now
	s.deskPoolStatsMu.Unlock()
	return val
}

func (s *HTTPServer) collectStorageRuntimeSnapshot() StorageRuntimeSnapshot {
	var snap StorageRuntimeSnapshot
	if s == nil || s.hub == nil {
		return snap
	}
	if st := s.hub.Store(); st != nil {
		snap.State = st.TelemetrySnapshot()
	}
	if evLog := s.hub.EventLog(); evLog != nil {
		evSnap := evLog.TelemetrySnapshot()
		snap.EventLog = &evSnap
	}
	return snap
}

func (s *HTTPServer) collectRuntimeHealthSummary(principal authPrincipal) (*HealthRuntime, []HealthIssue) {
	if s == nil || s.hub == nil {
		return nil, nil
	}
	sampler := s.hub.RuntimeSampler()
	rtSnap := sampler.Snapshot(false)
	storageSnap := s.collectStorageRuntimeSnapshot()
	procSnap := s.hub.ManagedProcessesSnapshot(5)
	deskSnap := s.collectDesktopRuntimeSnapshot()
	sseStats := s.hub.SSEStats()
	syncStatus := s.syncService().Status()

	hr := &HealthRuntime{
		HeapAllocBytes:          rtSnap.Current.HeapAllocBytes,
		HeapSysBytes:            rtSnap.Current.HeapSysBytes,
		RSSBytes:                rtSnap.Current.RSSBytes,
		NativeRSSBytes:          rtSnap.Current.NativeRSSBytes,
		GoMemLimitBytes:         rtSnap.Current.GoMemLimitBytes,
		NumGoroutine:            rtSnap.Current.NumGoroutine,
		OpenFDs:                 rtSnap.Current.OpenFDs,
		MaxFDs:                  rtSnap.Current.MaxFDs,
		FDUsageRatio:            rtSnap.Current.FDUsageRatio,
		StateWALBytes:           storageSnap.State.CurrentWALBytes,
		SQLiteBusyErrors:        storageSnap.State.BusyErrors,
		SQLiteSlowOps:           storageSnap.State.SlowWrites + storageSnap.State.SlowQueries,
		ManagedProcsActive:      procSnap.TotalActive,
		ManagedProcsRSSBytes:    procSnap.TotalRSSBytes,
		ManagedProcsSigkills:    procSnap.SigkillExits,
		ActiveDesktopStreams:    deskSnap.ActiveVideoStreams,
		DesktopForwardInFlight:  deskSnap.MeshBridge.ForwardInFlightFrames,
		DesktopForwardDropped:   deskSnap.MeshBridge.VideoFramesDropped,
		SSESubscribers:          sseStats.ActiveSubscribers,
		SSESlowOverflows:        sseStats.SlowConsumerOverflows,
		SyncUnresolvedConflicts: syncStatus.UnresolvedConflicts,
	}
	if storageSnap.EventLog != nil {
		hr.EventLogWALBytes = storageSnap.EventLog.CurrentWALBytes
	}
	if mn := s.hub.MeshNode(); mn != nil {
		ts := mn.TransportStats()
		hr.MeshReconnects = ts.Reconnects
		hr.MeshPathSwitches = ts.PathSwitches
	}

	var issues []HealthIssue
	for _, a := range rtSnap.Alerts {
		detail := ""
		if principal.Kind != principalScoped {
			detail = a.Detail
		}
		issues = append(issues, HealthIssue{
			Severity: healthSeverityWarn,
			Kind:     "runtime",
			Code:     a.Code,
			Message:  a.Message,
			Detail:   detail,
		})
	}
	if hr.SyncUnresolvedConflicts > 0 {
		issues = append(issues, HealthIssue{
			Severity: healthSeverityWarn,
			Kind:     "sync",
			Code:     "sync_unresolved_conflicts",
			TargetID: "sync",
			Message:  fmt.Sprintf("%d unresolved file sync conflict(s)", hr.SyncUnresolvedConflicts),
			Detail:   fmt.Sprintf("unresolvedConflicts=%d", hr.SyncUnresolvedConflicts),
		})
	}
	if storageSnap.State.Maintenance.WALBusy > 0 {
		issues = append(issues, HealthIssue{
			Severity: healthSeverityWarn,
			Kind:     "storage",
			Code:     "sqlite_wal_busy",
			TargetID: "state",
			Message:  fmt.Sprintf("state SQLite WAL checkpoint was blocked (busy=%d)", storageSnap.State.Maintenance.WALBusy),
			Detail:   fmt.Sprintf("walBefore=%d walAfter=%d", storageSnap.State.Maintenance.WALBytesBefore, storageSnap.State.Maintenance.WALBytesAfter),
		})
	}
	if storageSnap.State.CurrentWALBytes >= state.WALWarnThresholdBytes {
		issues = append(issues, HealthIssue{
			Severity: healthSeverityWarn,
			Kind:     "storage",
			Code:     "sqlite_wal_large",
			TargetID: "state",
			Message:  fmt.Sprintf("state SQLite WAL size (%d MiB) exceeded threshold", storageSnap.State.CurrentWALBytes>>20),
			Detail:   fmt.Sprintf("walBytes=%d", storageSnap.State.CurrentWALBytes),
		})
	}
	if storageSnap.State.Maintenance.LastError != "" {
		issues = append(issues, HealthIssue{
			Severity: healthSeverityWarn,
			Kind:     "storage",
			Code:     "sqlite_maintenance_error",
			TargetID: "state",
			Message:  "last state SQLite maintenance failed",
			Detail:   sanitizeHealthSingleLine(storageSnap.State.Maintenance.LastError, 160),
		})
	}
	if storageSnap.EventLog != nil {
		if storageSnap.EventLog.LastMaintenance.WALBusy > 0 {
			issues = append(issues, HealthIssue{
				Severity: healthSeverityWarn,
				Kind:     "storage",
				Code:     "sqlite_wal_busy",
				TargetID: "eventlog",
				Message:  fmt.Sprintf("eventlog SQLite WAL checkpoint was blocked (busy=%d)", storageSnap.EventLog.LastMaintenance.WALBusy),
				Detail:   fmt.Sprintf("walBefore=%d walAfter=%d", storageSnap.EventLog.LastMaintenance.WALBytesBefore, storageSnap.EventLog.LastMaintenance.WALBytesAfter),
			})
		}
		if storageSnap.EventLog.CurrentWALBytes >= state.WALWarnThresholdBytes {
			issues = append(issues, HealthIssue{
				Severity: healthSeverityWarn,
				Kind:     "storage",
				Code:     "sqlite_wal_large",
				TargetID: "eventlog",
				Message:  fmt.Sprintf("eventlog SQLite WAL size (%d MiB) exceeded threshold", storageSnap.EventLog.CurrentWALBytes>>20),
				Detail:   fmt.Sprintf("walBytes=%d", storageSnap.EventLog.CurrentWALBytes),
			})
		}
		if storageSnap.EventLog.LastMaintenance.Error != "" {
			issues = append(issues, HealthIssue{
				Severity: healthSeverityWarn,
				Kind:     "storage",
				Code:     "sqlite_maintenance_error",
				TargetID: "eventlog",
				Message:  "last eventlog SQLite maintenance failed",
				Detail:   sanitizeHealthSingleLine(storageSnap.EventLog.LastMaintenance.Error, 160),
			})
		}
	}
	return hr, issues
}

func (s *HTTPServer) handleDebugRuntime(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
		return
	}
	if rawPeer := s.extractTargetPeerID(r); rawPeer != "" {
		if s.tryProxyPeerRequest(w, r, PeerProxyOptions{}) {
			return
		}
	}
	if s.hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "hub unavailable"})
		return
	}
	includeTrend := true
	if v := strings.TrimSpace(r.URL.Query().Get("trend")); v == "0" || strings.EqualFold(v, "false") {
		includeTrend = false
	}

	sampler := s.hub.RuntimeSampler()
	rtSnap := sampler.Snapshot(includeTrend)
	hubSnap := s.hub.TelemetrySnapshot()

	var meshTransport *mesh.TransportStats
	if mn := s.hub.MeshNode(); mn != nil {
		ts := mn.TransportStats()
		meshTransport = &ts
	}

	var memTele *MemoryRuntimeTelemetry
	if mem := s.hub.Memory(); mem != nil {
		memTele = &MemoryRuntimeTelemetry{
			SearchCache:     mem.SearchCacheStats(),
			SearchTelemetry: mem.SearchTelemetry(),
		}
	}

	resp := DebugRuntimeResponse{
		CheckedAt:   time.Now().UTC().Format(time.RFC3339),
		HostID:      s.selfHostID(),
		Version:     protocol.AppVersion,
		Runtime:     rtSnap,
		Storage:     s.collectStorageRuntimeSnapshot(),
		Processes:   s.hub.ManagedProcessesSnapshot(10),
		Desktop:     s.collectDesktopRuntimeSnapshot(),
		SSE:         hubSnap.SSE,
		Hub:         hubSnap,
		Sync:        syncStatusWithMesh{SyncStatus: s.syncService().Status(), MeshSync: s.meshSyncSnapshot()},
		Mesh:        meshTransport,
		Memory:      memTele,
		HTTPLatency: s.httpLatencyRegistry().Snapshot(),
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *HTTPServer) handleDebugPprof(w http.ResponseWriter, r *http.Request) {
	if p := authPrincipalFromRequest(r); p.Kind == principalScoped {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
		return
	}
	profile := strings.TrimSpace(r.PathValue("profile"))
	if profile == "" {
		profile = strings.TrimPrefix(r.URL.Path, "/api/debug/pprof/")
		profile = strings.Trim(profile, "/")
	}
	switch profile {
	case "", "index":
		httppprof.Index(w, r)
	case "cmdline":
		httppprof.Cmdline(w, r)
	case "profile":
		httppprof.Profile(w, r)
	case "symbol":
		httppprof.Symbol(w, r)
	case "trace":
		httppprof.Trace(w, r)
	case "heap", "goroutine", "allocs", "block", "mutex", "threadcreate":
		httppprof.Handler(profile).ServeHTTP(w, r)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown pprof profile"})
	}
}
