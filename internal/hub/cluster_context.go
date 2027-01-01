package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/node"
	"cmp"
	"context"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const clusterContextSlowThreshold = 25 * time.Millisecond

// ClusterContextMetrics captures lock-free observability counters for BuildBotClusterContext.
type ClusterContextMetrics struct {
	Calls     uint64
	CacheHits uint64
	SlowCalls uint64
	TotalNs   uint64
	LastNodes int64
}

var (
	clusterCtxCalls     atomic.Uint64
	clusterCtxCacheHits atomic.Uint64
	clusterCtxSlowCalls atomic.Uint64
	clusterCtxTotalNs   atomic.Uint64
	clusterCtxLastNodes atomic.Int64
)

// ClusterContextStats returns a snapshot of BuildBotClusterContext telemetry counters.
func ClusterContextStats() ClusterContextMetrics {
	return ClusterContextMetrics{
		Calls:     clusterCtxCalls.Load(),
		CacheHits: clusterCtxCacheHits.Load(),
		SlowCalls: clusterCtxSlowCalls.Load(),
		TotalNs:   clusterCtxTotalNs.Load(),
		LastNodes: clusterCtxLastNodes.Load(),
	}
}

// FormatClusterNodesContext renders a compact per-node cluster capacity snapshot
// for injection into the dynamic turn prompt (never static system prompt, to preserve
// LLM prompt caching).
func FormatClusterNodesContext(peers []execplane.PeerCapability, reservedFn func(execplane.PeerCapability) int) string {
	eligibleIdx := make([]int, 0, len(peers))
	for i := range peers {
		p := &peers[i]
		if !p.Online || p.IsClientOnly() {
			continue
		}
		eligibleIdx = append(eligibleIdx, i)
	}
	if len(eligibleIdx) == 0 {
		return ""
	}
	if len(eligibleIdx) > 1 {
		sort.SliceStable(eligibleIdx, func(i, j int) bool {
			a, b := &peers[eligibleIdx[i]], &peers[eligibleIdx[j]]
			if a.IsLocal != b.IsLocal {
				return a.IsLocal
			}
			ka := cmp.Or(strings.TrimSpace(a.Name), strings.TrimSpace(a.PeerID))
			kb := cmp.Or(strings.TrimSpace(b.Name), strings.TrimSpace(b.PeerID))
			if ka != kb {
				return ka < kb
			}
			return strings.TrimSpace(a.PeerID) < strings.TrimSpace(b.PeerID)
		})
	}

	var b strings.Builder
	b.Grow(18 + len(eligibleIdx)*72)
	b.WriteString("## Cluster Nodes")
	var numBuf [64]byte

	for _, idx := range eligibleIdx {
		p := &peers[idx]
		b.WriteString("\n- ")
		b.WriteString(p.DisplayName())

		hasMeta := false
		writeMetaSep := func() {
			if !hasMeta {
				b.WriteString(" (")
				hasMeta = true
			} else {
				b.WriteString(", ")
			}
		}

		if p.IsLocal {
			writeMetaSep()
			b.WriteString("local")
		} else if id := strings.TrimSpace(p.PeerID); id != "" {
			writeMetaSep()
			b.WriteString(id)
		}

		osStr := strings.TrimSpace(p.OS)
		archStr := strings.TrimSpace(p.Arch)
		if osStr != "" && archStr != "" {
			writeMetaSep()
			b.WriteString(osStr)
			b.WriteByte('/')
			b.WriteString(archStr)
		} else if osStr != "" {
			writeMetaSep()
			b.WriteString(osStr)
		} else if archStr != "" {
			writeMetaSep()
			b.WriteString(archStr)
		}

		switch {
		case p.CPUCores > 0 && p.MemoryGB > 0:
			writeMetaSep()
			b.Write(strconv.AppendInt(numBuf[:0], int64(p.CPUCores), 10))
			b.WriteString("c/")
			b.Write(strconv.AppendInt(numBuf[:0], int64(p.MemoryGB), 10))
			b.WriteString("GB")
		case p.CPUCores > 0:
			writeMetaSep()
			b.Write(strconv.AppendInt(numBuf[:0], int64(p.CPUCores), 10))
			b.WriteByte('c')
		case p.MemoryGB > 0:
			writeMetaSep()
			b.Write(strconv.AppendInt(numBuf[:0], int64(p.MemoryGB), 10))
			b.WriteString("GB")
		}

		if p.HasDiscreteGPU {
			writeMetaSep()
			gpu := strings.TrimSpace(p.GPUName)
			if gpu == "" {
				gpu = "gpu"
			}
			b.WriteString(gpu)
			if p.GPUMemoryGB > 0 {
				b.WriteByte(' ')
				b.Write(strconv.AppendInt(numBuf[:0], int64(p.GPUMemoryGB), 10))
				b.WriteString("GB")
			}
		}

		if p.OnBattery {
			writeMetaSep()
			b.WriteString("battery")
		}

		if hasMeta {
			b.WriteByte(')')
		}

		reserved := 0
		if reservedFn != nil {
			reserved = reservedFn(*p)
		}
		active := p.ActiveTasks + reserved
		if active < 0 {
			active = 0
		}
		capSlots := p.EffectiveSlotCap()

		b.WriteString(": ")
		b.Write(strconv.AppendInt(numBuf[:0], int64(active), 10))
		b.WriteByte('/')
		b.Write(strconv.AppendInt(numBuf[:0], int64(capSlots), 10))
		b.WriteString(" tasks")
		if active >= capSlots {
			b.WriteString(" [FULL]")
		}
		if p.Load1m > 0 {
			b.WriteString(", load ")
			b.Write(strconv.AppendFloat(numBuf[:0], p.Load1m, 'f', 1, 64))
		}
	}
	return b.String()
}

// clusterContextPeers collects only the lightweight hardware, online, and active-task
// fields needed by FormatClusterNodesContext, avoiding per-turn harness/bin/ASR/embed
// capability probes on the hot turn-prompt path. Returns nil when no online
// non-client-only remote compute peer is present (single-node hub).
func (h *Hub) clusterContextPeers() []execplane.PeerCapability {
	var remotes []execplane.PeerCapability
	seen := map[string]bool{"local": true}
	hasEligibleRemote := false
	if h.nodes != nil {
		for _, info := range h.nodes.List() {
			cap := info.ToPeerCapability()
			remotes = append(remotes, cap)
			if cap.Online && !cap.IsClientOnly() {
				hasEligibleRemote = true
			}
			if id := strings.TrimSpace(cap.PeerID); id != "" {
				seen[strings.ToLower(id)] = true
			}
		}
	}
	meshRemotes := h.snapshotMeshOnlyPeerCapabilities(seen, "")
	for _, cap := range meshRemotes {
		remotes = append(remotes, cap)
		if cap.Online && !cap.IsClientOnly() {
			hasEligibleRemote = true
		}
	}
	if !hasEligibleRemote {
		return nil
	}

	h.lanesMu.RLock()
	var nodeCfg *config.NodeConfig
	if h.cfg != nil {
		nodeCfg = h.cfg.Node
	}
	h.lanesMu.RUnlock()

	tier := nodeCfg.EffectivePriorityTier()
	name := ""
	if nodeCfg != nil {
		if n := strings.TrimSpace(nodeCfg.Name); n != "" {
			name = n
		} else if id := strings.TrimSpace(nodeCfg.ID); id != "" {
			name = id
		}
	}
	if name == "" {
		if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
			name = strings.TrimSpace(hn)
		} else if host := strings.TrimSpace(h.HostID()); host != "" {
			name = host
		}
	}

	st := h.execPlaneState()
	st.mu.Lock()
	battHook := st.localBatteryHook
	st.mu.Unlock()
	onBattery := false
	if battHook != nil {
		onBattery = battHook()
	} else {
		onBattery = node.DetectOnBattery()
	}

	activeLocal := 0
	h.tasksMu.Lock()
	for _, ts := range h.tasks {
		if ts != nil && ts.run != nil && !ts.run.isQueued() && !isRemoteAgentTask(ts.run.kind, ts.run.deviceID) {
			activeLocal++
		}
	}
	h.tasksMu.Unlock()

	compute := node.DetectComputeProfile(onBattery)
	localPeer := execplane.PeerCapability{
		PeerID:         "local",
		Name:           name,
		IsLocal:        true,
		Online:         true,
		PriorityTier:   tier,
		OnBattery:      onBattery,
		ActiveTasks:    activeLocal,
		CPUCores:       compute.CPUCores,
		MemoryGB:       compute.MemoryGB,
		HasDiscreteGPU: compute.HasDiscreteGPU,
		GPUName:        compute.GPUName,
		GPUMemoryGB:    compute.GPUMemoryGB,
		OS:             compute.OS,
		Arch:           compute.Arch,
		SlotCap:        compute.SlotCap,
		Load1m:         compute.Load1m,
	}

	peers := make([]execplane.PeerCapability, 0, 1+len(remotes))
	peers = append(peers, localPeer)
	peers = append(peers, remotes...)
	return peers
}

// BuildBotClusterContext returns the live dynamic cluster snapshot for the current turn
// when running in a multi-node cluster (at least one online non-client-only remote peer).
func (h *Hub) BuildBotClusterContext(ctx context.Context) string {
	if h == nil {
		return ""
	}
	start := time.Now()
	cacheHit := false
	peers := h.clusterContextPeers()
	if len(peers) < 2 {
		elapsed := time.Since(start)
		clusterCtxCalls.Add(1)
		clusterCtxTotalNs.Add(uint64(elapsed))
		clusterCtxLastNodes.Store(int64(len(peers)))
		return ""
	}
	var reservedFn func(execplane.PeerCapability) int
	if ep := h.ExecPlane(); ep != nil {
		if router := ep.Router(); router != nil {
			reservedFn = func(p execplane.PeerCapability) int {
				n := router.ReservedCount(p.PeerID)
				if p.IsLocal && !strings.EqualFold(strings.TrimSpace(p.PeerID), "local") {
					n += router.ReservedCount("local")
				}
				return n
			}
		}
	}
	out := FormatClusterNodesContext(peers, reservedFn)
	elapsed := time.Since(start)
	clusterCtxCalls.Add(1)
	if cacheHit {
		clusterCtxCacheHits.Add(1)
	}
	clusterCtxTotalNs.Add(uint64(elapsed))
	clusterCtxLastNodes.Store(int64(len(peers)))
	if elapsed >= clusterContextSlowThreshold {
		clusterCtxSlowCalls.Add(1)
		h.LogDiag("warn", "cluster", "cluster_context_slow", map[string]string{
			"latencyMs": strconv.FormatInt(elapsed.Milliseconds(), 10),
			"peerCount": strconv.Itoa(len(peers)),
			"cacheHit":  strconv.FormatBool(cacheHit),
		})
	}
	return out
}
