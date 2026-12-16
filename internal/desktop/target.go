package desktop

import (
	"cmp"
	"strings"
)

type TargetKind string

const TargetKindLocal, TargetKindHost, TargetKindNode TargetKind = "local", "host", "node"

type TargetSpec struct {
	Raw                         string
	Kind                        TargetKind
	HostID, NodeID, VirtualSlot string
	LegacyAlias                 bool
}

func ParseTarget(raw string) TargetSpec {
	t := strings.TrimSpace(raw)
	if t == "" || strings.EqualFold(t, "local") {
		return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
	}
	lower := strings.ToLower(t)
	if strings.HasPrefix(lower, "local:virtual:") {
		slot := strings.TrimSpace(t[len("local:virtual:"):])
		if slot == "" {
			return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
		}
		return TargetSpec{Raw: "virtual:" + slot, Kind: TargetKindLocal, VirtualSlot: slot, LegacyAlias: true}
	}
	if strings.HasPrefix(lower, "virtual:") {
		slot := strings.TrimSpace(t[len("virtual:"):])
		if slot == "" {
			return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
		}
		return TargetSpec{Raw: "virtual:" + slot, Kind: TargetKindLocal, VirtualSlot: slot, LegacyAlias: true}
	}
	if strings.HasPrefix(lower, "host:") || strings.HasPrefix(lower, "peer:") {
		isPeerAlias := strings.HasPrefix(lower, "peer:")
		rest := strings.TrimSpace(t[len("host:"):])
		if rest == "" {
			return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
		}
		if idx := strings.Index(strings.ToLower(rest), ":virtual:"); idx > 0 {
			hostID, slot := strings.TrimSpace(rest[:idx]), strings.TrimSpace(rest[idx+len(":virtual:"):])
			if hostID == "" {
				return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
			}
			if slot == "" {
				return TargetSpec{Raw: "host:" + hostID, Kind: TargetKindHost, HostID: hostID, LegacyAlias: isPeerAlias}
			}
			return TargetSpec{Raw: "host:" + hostID + ":virtual:" + slot, Kind: TargetKindHost, HostID: hostID, VirtualSlot: slot, LegacyAlias: isPeerAlias}
		}
		return TargetSpec{Raw: "host:" + rest, Kind: TargetKindHost, HostID: rest, LegacyAlias: isPeerAlias}
	}
	if strings.HasPrefix(lower, "node:") {
		rest := strings.TrimSpace(t[len("node:"):])
		if rest == "" {
			return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
		}
		if idx := strings.Index(strings.ToLower(rest), ":virtual:"); idx > 0 {
			nodeID, slot := strings.TrimSpace(rest[:idx]), strings.TrimSpace(rest[idx+len(":virtual:"):])
			if nodeID == "" {
				return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
			}
			if slot == "" {
				return TargetSpec{Raw: "node:" + nodeID, Kind: TargetKindNode, NodeID: nodeID}
			}
			return TargetSpec{Raw: "node:" + nodeID + ":virtual:" + slot, Kind: TargetKindNode, NodeID: nodeID, VirtualSlot: slot}
		}
		return TargetSpec{Raw: "node:" + rest, Kind: TargetKindNode, NodeID: rest}
	}
	if idx := strings.Index(lower, ":virtual:"); idx > 0 {
		nodeID, slot := strings.TrimSpace(t[:idx]), strings.TrimSpace(t[idx+len(":virtual:"):])
		if nodeID == "" || strings.EqualFold(nodeID, "local") {
			if slot == "" {
				return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
			}
			return TargetSpec{Raw: "virtual:" + slot, Kind: TargetKindLocal, VirtualSlot: slot, LegacyAlias: true}
		}
		if slot == "" {
			return TargetSpec{Raw: nodeID, Kind: TargetKindNode, NodeID: nodeID, LegacyAlias: true}
		}
		return TargetSpec{Raw: nodeID + ":virtual:" + slot, Kind: TargetKindNode, NodeID: nodeID, VirtualSlot: slot, LegacyAlias: true}
	}
	return TargetSpec{Raw: t, Kind: TargetKindNode, NodeID: t, LegacyAlias: true}
}
func CanonicalTarget(raw, selfHostID string) string {
	spec := ParseTarget(raw)
	selfHostID = strings.TrimSpace(selfHostID)
	switch spec.Kind {
	case TargetKindLocal:
		if selfHostID == "" {
			return spec.Raw
		}
		if spec.VirtualSlot != "" {
			return "host:" + selfHostID + ":virtual:" + spec.VirtualSlot
		}
		return "host:" + selfHostID
	case TargetKindHost:
		return spec.Raw
	case TargetKindNode:
		if spec.VirtualSlot != "" {
			return "node:" + spec.NodeID + ":virtual:" + spec.VirtualSlot
		}
		return "node:" + spec.NodeID
	default:
		return spec.Raw
	}
}
func EquivalentTarget(a, b, selfHostID string) bool {
	return CanonicalTarget(a, selfHostID) == CanonicalTarget(b, selfHostID)
}
func (t TargetSpec) IsLocal() bool {
	return t.Kind == TargetKindLocal || (t.NodeID == "" && t.HostID == "")
}
func (t TargetSpec) IsLocalFor(selfHostID string) bool {
	if t.IsLocal() {
		return true
	}
	selfHostID = strings.TrimSpace(selfHostID)
	return t.Kind == TargetKindHost && selfHostID != "" && t.HostID == selfHostID
}
func (t TargetSpec) IsPeerHost(selfHostID string) bool {
	if t.Kind != TargetKindHost || t.HostID == "" {
		return false
	}
	return t.HostID != strings.TrimSpace(selfHostID)
}
func (t TargetSpec) IsVirtualSlot() bool { return t.VirtualSlot != "" }
func (t TargetSpec) HostKey() string {
	if t.Kind == TargetKindHost && t.HostID != "" {
		return "host:" + t.HostID
	}
	return cmp.Or(t.NodeID, "local")
}
