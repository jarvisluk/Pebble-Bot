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

func hasPrefixASCIIFold(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func indexVirtualTagASCIIFold(s string) int {
	const needle = ":virtual:"
	n := len(s)
	if n < len(needle) {
		return -1
	}
	pos := 0
	for pos <= n-len(needle) {
		rel := strings.IndexByte(s[pos:], ':')
		if rel < 0 {
			return -1
		}
		idx := pos + rel
		if idx+len(needle) > n {
			return -1
		}
		if hasPrefixASCIIFold(s[idx:], needle) {
			return idx
		}
		pos = idx + 1
	}
	return -1
}

func ParseTarget(raw string) TargetSpec {
	t := strings.TrimSpace(raw)
	if t == "" || t == "local" || strings.EqualFold(t, "local") {
		return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
	}
	if hasPrefixASCIIFold(t, "local:virtual:") {
		slot := strings.TrimSpace(t[len("local:virtual:"):])
		if slot == "" {
			return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
		}
		return TargetSpec{Raw: "virtual:" + slot, Kind: TargetKindLocal, VirtualSlot: slot, LegacyAlias: true}
	}
	if hasPrefixASCIIFold(t, "virtual:") {
		rawSlot := t[len("virtual:"):]
		slot := strings.TrimSpace(rawSlot)
		if slot == "" {
			return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
		}
		canonical := t
		if !strings.HasPrefix(t, "virtual:") || len(slot) != len(rawSlot) {
			canonical = "virtual:" + slot
		}
		return TargetSpec{Raw: canonical, Kind: TargetKindLocal, VirtualSlot: slot, LegacyAlias: true}
	}
	if hasPrefixASCIIFold(t, "host:") || hasPrefixASCIIFold(t, "peer:") {
		isPeerAlias := hasPrefixASCIIFold(t, "peer:")
		rawRest := t[len("host:"):]
		rest := strings.TrimSpace(rawRest)
		if rest == "" {
			return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
		}
		if idx := indexVirtualTagASCIIFold(rest); idx > 0 {
			rawHost, rawSlot := rest[:idx], rest[idx+len(":virtual:"):]
			hostID, slot := strings.TrimSpace(rawHost), strings.TrimSpace(rawSlot)
			if hostID == "" {
				return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
			}
			if slot == "" {
				return TargetSpec{Raw: "host:" + hostID, Kind: TargetKindHost, HostID: hostID, LegacyAlias: isPeerAlias}
			}
			canonical := t
			if isPeerAlias || !strings.HasPrefix(t, "host:") || len(rest) != len(rawRest) || len(hostID) != len(rawHost) || len(slot) != len(rawSlot) || rest[idx:idx+len(":virtual:")] != ":virtual:" {
				canonical = "host:" + hostID + ":virtual:" + slot
			}
			return TargetSpec{Raw: canonical, Kind: TargetKindHost, HostID: hostID, VirtualSlot: slot, LegacyAlias: isPeerAlias}
		}
		canonical := t
		if isPeerAlias || !strings.HasPrefix(t, "host:") || len(rest) != len(rawRest) {
			canonical = "host:" + rest
		}
		return TargetSpec{Raw: canonical, Kind: TargetKindHost, HostID: rest, LegacyAlias: isPeerAlias}
	}
	if hasPrefixASCIIFold(t, "node:") {
		rawRest := t[len("node:"):]
		rest := strings.TrimSpace(rawRest)
		if rest == "" {
			return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
		}
		if idx := indexVirtualTagASCIIFold(rest); idx > 0 {
			rawNode, rawSlot := rest[:idx], rest[idx+len(":virtual:"):]
			nodeID, slot := strings.TrimSpace(rawNode), strings.TrimSpace(rawSlot)
			if nodeID == "" {
				return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
			}
			if slot == "" {
				return TargetSpec{Raw: "node:" + nodeID, Kind: TargetKindNode, NodeID: nodeID}
			}
			canonical := t
			if !strings.HasPrefix(t, "node:") || len(rest) != len(rawRest) || len(nodeID) != len(rawNode) || len(slot) != len(rawSlot) || rest[idx:idx+len(":virtual:")] != ":virtual:" {
				canonical = "node:" + nodeID + ":virtual:" + slot
			}
			return TargetSpec{Raw: canonical, Kind: TargetKindNode, NodeID: nodeID, VirtualSlot: slot}
		}
		canonical := t
		if !strings.HasPrefix(t, "node:") || len(rest) != len(rawRest) {
			canonical = "node:" + rest
		}
		return TargetSpec{Raw: canonical, Kind: TargetKindNode, NodeID: rest}
	}
	if idx := indexVirtualTagASCIIFold(t); idx > 0 {
		rawNode, rawSlot := t[:idx], t[idx+len(":virtual:"):]
		nodeID, slot := strings.TrimSpace(rawNode), strings.TrimSpace(rawSlot)
		if nodeID == "" || strings.EqualFold(nodeID, "local") {
			if slot == "" {
				return TargetSpec{Raw: "local", Kind: TargetKindLocal, LegacyAlias: true}
			}
			return TargetSpec{Raw: "virtual:" + slot, Kind: TargetKindLocal, VirtualSlot: slot, LegacyAlias: true}
		}
		if slot == "" {
			return TargetSpec{Raw: nodeID, Kind: TargetKindNode, NodeID: nodeID, LegacyAlias: true}
		}
		canonical := t
		if len(nodeID) != len(rawNode) || len(slot) != len(rawSlot) || t[idx:idx+len(":virtual:")] != ":virtual:" {
			canonical = nodeID + ":virtual:" + slot
		}
		return TargetSpec{Raw: canonical, Kind: TargetKindNode, NodeID: nodeID, VirtualSlot: slot, LegacyAlias: true}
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
