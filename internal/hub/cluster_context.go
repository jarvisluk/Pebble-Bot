package hub

import (
	"bot-hub/internal/execplane"
	"cmp"
	"context"
	"fmt"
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

// BuildBotClusterContext returns the live dynamic cluster snapshot for the current turn.
func (h *Hub) BuildBotClusterContext(ctx context.Context) string {
	if h == nil {
		return ""
	}
	if ctx == nil {
		ctx = context.Background()
	}
	peers := h.PeerCapabilities(ctx)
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
