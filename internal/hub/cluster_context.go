package hub

import (
	"bot-hub/internal/config"
	"bot-hub/internal/execplane"
	"bot-hub/internal/node"
	"cmp"
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
)

// FormatClusterNodesContext renders a compact per-node cluster capacity snapshot
// for injection into the dynamic turn prompt (never static system prompt, to preserve
// LLM prompt caching).
func FormatClusterNodesContext(peers []execplane.PeerCapability, reservedFn func(execplane.PeerCapability) int) string {
	eligible := make([]execplane.PeerCapability, 0, len(peers))
	for _, p := range peers {
		if !p.Online || p.IsClientOnly() {
			continue
		}
		eligible = append(eligible, p)
	}
	if len(eligible) == 0 {
		return ""
	}
	sort.SliceStable(eligible, func(i, j int) bool {
		a, b := eligible[i], eligible[j]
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

	lines := make([]string, 0, len(eligible)+1)
	lines = append(lines, "## Cluster Nodes")
	for _, p := range eligible {
		name := p.DisplayName()
		var meta []string
		if p.IsLocal {
			meta = append(meta, "local")
		} else if id := strings.TrimSpace(p.PeerID); id != "" {
			meta = append(meta, id)
		}

		osStr := strings.TrimSpace(p.OS)
		archStr := strings.TrimSpace(p.Arch)
		if osStr != "" && archStr != "" {
			meta = append(meta, osStr+"/"+archStr)
		} else if osStr != "" {
			meta = append(meta, osStr)
		} else if archStr != "" {
			meta = append(meta, archStr)
		}

		switch {
		case p.CPUCores > 0 && p.MemoryGB > 0:
			meta = append(meta, fmt.Sprintf("%dc/%dGB", p.CPUCores, p.MemoryGB))
		case p.CPUCores > 0:
			meta = append(meta, fmt.Sprintf("%dc", p.CPUCores))
		case p.MemoryGB > 0:
			meta = append(meta, fmt.Sprintf("%dGB", p.MemoryGB))
		}

		if p.HasDiscreteGPU {
			gpu := strings.TrimSpace(p.GPUName)
			if gpu == "" {
				gpu = "gpu"
			}
			if p.GPUMemoryGB > 0 {
				gpu += fmt.Sprintf(" %dGB", p.GPUMemoryGB)
			}
			meta = append(meta, gpu)
		}

		if p.OnBattery {
			meta = append(meta, "battery")
		}

		reserved := 0
		if reservedFn != nil {
			reserved = reservedFn(p)
		}
		active := p.ActiveTasks + reserved
		if active < 0 {
			active = 0
		}
		capSlots := p.EffectiveSlotCap()

		status := fmt.Sprintf("%d/%d tasks", active, capSlots)
		if active >= capSlots {
			status += " [FULL]"
		}
		if p.Load1m > 0 {
			status += fmt.Sprintf(", load %.1f", p.Load1m)
		}

		if len(meta) > 0 {
			lines = append(lines, fmt.Sprintf("- %s (%s): %s", name, strings.Join(meta, ", "), status))
		} else {
			lines = append(lines, fmt.Sprintf("- %s: %s", name, status))
		}
	}
	return strings.Join(lines, "\n")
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
	peers := h.clusterContextPeers()
	if len(peers) < 2 {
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
	return FormatClusterNodesContext(peers, reservedFn)
}
