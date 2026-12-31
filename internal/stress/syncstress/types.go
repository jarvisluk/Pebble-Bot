package syncstress

import (
	"context"
	"time"
)

// Plane identifies one of the three Pebble cross-machine synchronization surfaces.
type Plane string

const (
	PlaneWorkspaceFiles Plane = "workspace_files"
	PlaneClusterLedger  Plane = "cluster_ledger"
	PlaneGitWorktree    Plane = "git_worktree"
)

// Profile controls workload scale, node count, and chaos intensity.
type Profile string

const (
	ProfileShort    Profile = "short"
	ProfileStandard Profile = "standard"
	ProfileHeavy    Profile = "heavy"
)

// Topology controls how peer sync edges are scheduled across nodes.
type Topology string

const (
	TopologyFullMesh Topology = "full_mesh"
	TopologyChain    Topology = "chain"
	TopologyStar     Topology = "star"
	TopologyRing     Topology = "ring"
)

// ChaosConfig controls deterministic fault injection for HTTP and stream links.
type ChaosConfig struct {
	Seed              int64         `json:"seed"`
	LatencyMin        time.Duration `json:"latencyMinMs"`
	LatencyMax        time.Duration `json:"latencyMaxMs"`
	DropRate          float64       `json:"dropRate"`
	ReorderRate       float64       `json:"reorderRate"`
	EnablePartitions  bool          `json:"enablePartitions"`
	EnableHardKill    bool          `json:"enableHardKill"`
	EnableHeteroPeers bool          `json:"enableHeteroPeers"`
}

// LedgerSyncHook allows integration tests or sibling features (such as HA ledger
// failover) to plug custom cross-node task/ripple/wakeup replication steps into
// Plane 2 scenarios without modifying the core harness.
type LedgerSyncHook func(ctx context.Context, srcNodeID, dstNodeID string) error

// WorktreeSyncHook allows integration tests or sibling features (such as
// zero-push/pull automatic worktree sync) to plug custom worktree replication
// steps into Plane 3 scenarios.
type WorktreeSyncHook func(ctx context.Context, srcNodeID, dstNodeID, worktreePath string) error

// SuiteConfig configures a full or filtered sync stress run.
type SuiteConfig struct {
	Profile          Profile          `json:"profile"`
	Planes           []Plane          `json:"planes,omitempty"`
	ScenarioFilter   string           `json:"scenarioFilter,omitempty"`
	Seed             int64            `json:"seed"`
	ReportDir        string           `json:"reportDir,omitempty"`
	MaxRounds        int              `json:"maxRounds"`
	LedgerSyncHook   LedgerSyncHook   `json:"-"`
	WorktreeSyncHook WorktreeSyncHook `json:"-"`
}

// DefaultSuiteConfig returns sane defaults for the requested profile.
func DefaultSuiteConfig(profile Profile) SuiteConfig {
	if profile == "" {
		profile = ProfileStandard
	}
	maxRounds := 24
	if profile == ProfileShort {
		maxRounds = 16
	} else if profile == ProfileHeavy {
		maxRounds = 48
	}
	return SuiteConfig{
		Profile:   profile,
		Planes:    []Plane{PlaneWorkspaceFiles, PlaneClusterLedger, PlaneGitWorktree},
		Seed:      20270101,
		MaxRounds: maxRounds,
	}
}

// InvariantResult records the outcome of a single hard invariant check.
type InvariantResult struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Details string `json:"details,omitempty"`
}

// LatencySummary reports percentile latency in milliseconds.
type LatencySummary struct {
	Count  int     `json:"count"`
	MeanMs float64 `json:"meanMs"`
	P50Ms  float64 `json:"p50Ms"`
	P95Ms  float64 `json:"p95Ms"`
	P99Ms  float64 `json:"p99Ms"`
	MaxMs  float64 `json:"maxMs"`
}

// ChaosStats records fault injection and wire accounting counters.
type ChaosStats struct {
	RequestsTotal      int64 `json:"requestsTotal"`
	RequestsDropped    int64 `json:"requestsDropped"`
	RequestsPartition  int64 `json:"requestsPartitioned"`
	RequestsReordered  int64 `json:"requestsReordered"`
	Cache304Hits       int64 `json:"cache304Hits"`
	StreamAborts       int64 `json:"streamAborts"`
	HardKillsInjected  int64 `json:"hardKillsInjected"`
	BytesSent          int64 `json:"bytesSent"`
	BytesReceived      int64 `json:"bytesReceived"`
	TotalBytesTransfer int64 `json:"totalBytesTransferred"`
}

// ScenarioMetrics captures quantifiable performance and convergence metrics.
type ScenarioMetrics struct {
	DurationMs          float64        `json:"durationMs"`
	ConvergenceRounds   int            `json:"convergenceRounds"`
	SteadyStateRounds   int            `json:"steadyStateRounds"`
	SteadyStateTransfer int64          `json:"steadyStateTransfers"`
	RecoveryDurationMs  float64        `json:"recoveryDurationMs"`
	OperationsTotal     int64          `json:"operationsTotal"`
	ThroughputOpsPerSec float64        `json:"throughputOpsPerSec"`
	BandwidthMBPerSec   float64        `json:"bandwidthMBPerSec"`
	Latency             LatencySummary `json:"latency"`
	PeakHeapMB          float64        `json:"peakHeapMB"`
	PeakSysMB           float64        `json:"peakSysMB"`
	AllocDeltaMB        float64        `json:"allocDeltaMB"`
	CPUTimeMs           float64        `json:"cpuTimeMs"`
	GoroutineStart      int            `json:"goroutineStart"`
	GoroutineEnd        int            `json:"goroutineEnd"`
	GoroutineDelta      int            `json:"goroutineDelta"`
	Chaos               ChaosStats     `json:"chaos"`
}

// ScenarioResult holds the complete outcome of one stress scenario.
type ScenarioResult struct {
	Name        string            `json:"name"`
	Plane       Plane             `json:"plane"`
	Topology    Topology          `json:"topology"`
	NodeCount   int               `json:"nodeCount"`
	Profile     Profile           `json:"profile"`
	Seed        int64             `json:"seed"`
	Passed      bool              `json:"passed"`
	Error       string            `json:"error,omitempty"`
	Notes       []string          `json:"notes,omitempty"`
	StateHashes map[string]string `json:"stateHashes,omitempty"`
	Metrics     ScenarioMetrics   `json:"metrics"`
	Invariants  []InvariantResult `json:"invariants"`
}

// SuiteReport aggregates all scenarios from a sync stress run.
type SuiteReport struct {
	GeneratedAt   string           `json:"generatedAt"`
	Profile       Profile          `json:"profile"`
	Seed          int64            `json:"seed"`
	GoVersion     string           `json:"goVersion"`
	Platform      string           `json:"platform"`
	Passed        bool             `json:"passed"`
	TotalCount    int              `json:"totalCount"`
	PassedCount   int              `json:"passedCount"`
	FailedCount   int              `json:"failedCount"`
	TotalDuration float64          `json:"totalDurationMs"`
	Scenarios     []ScenarioResult `json:"scenarios"`
}
