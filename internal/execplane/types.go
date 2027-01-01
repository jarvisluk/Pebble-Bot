package execplane

import (
	"bot-hub/internal/protocol"
	"fmt"
	"sort"
	"strings"
)

const PriorityPrimary, PriorityStandard, PriorityOnDemand, PriorityClientOnly, DefaultWeightPrimary, DefaultWeightStandard, DefaultWeightOnDemand, DefaultWeightClientOnly, DefaultBatteryPenalty = protocol.PeerPriorityPrimary, protocol.PeerPriorityStandard, protocol.PeerPriorityOnDemand, protocol.PeerPriorityClientOnly, protocol.DefaultWeightPrimary, protocol.DefaultWeightStandard, protocol.DefaultWeightOnDemand, protocol.DefaultWeightClientOnly, 0
const TaskKindCoding, TaskKindDesktop, TaskKindShell, TaskKindGeneral = "coding", "desktop", "shell", "general"

type PlacementMode string

const ModeLocalSamePeer, ModeRemoteSamePeer, ModeSplitGitSync, ModeSplitRemoteShell, ModeSplitRemoteTools PlacementMode = "local_same_peer", "remote_same_peer", "split_git_sync", "split_remote_shell", "split_remote_tools"

func (m PlacementMode) IsSplit() bool {
	switch m {
	case ModeSplitGitSync, ModeSplitRemoteShell, ModeSplitRemoteTools:
		return true
	default:
		return false
	}
}

const ErrCodeNoEligibleBrainPeer, ErrCodeTargetPeerNotFound, ErrCodeTargetPeerOffline, ErrCodeTargetHandsDenied = "no_eligible_brain_peer", "target_peer_not_found", "target_peer_offline", "target_hands_denied"

type PlacementError struct {
	Code             string   `json:"code"`
	Message          string   `json:"message"`
	RequestedHarness string   `json:"requestedHarness,omitempty"`
	TargetPeerID     string   `json:"targetPeerId,omitempty"`
	PeerDiagnostics  []string `json:"peerDiagnostics,omitempty"`
}

func (e *PlacementError) Error() string {
	if e == nil {
		return ""
	}
	if strings.TrimSpace(e.Message) != "" {
		return e.Message
	}
	return fmt.Sprintf("placement failed (%s)", e.Code)
}

type HarnessCap struct {
	Kind       string `json:"kind"`
	Label      string `json:"label,omitempty"`
	Installed  bool   `json:"installed"`
	AuthStatus string `json:"authStatus,omitempty"`
	AuthDetail string `json:"authDetail,omitempty"`
}
type WorkspaceCap struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Path        string `json:"path,omitempty"`
	ProjectID   string `json:"projectId,omitempty"`
	IsGit       bool   `json:"isGit,omitempty"`
	SyncEnabled bool   `json:"syncEnabled,omitempty"`
}
const (
	PermissionClampReasonDeviceCeiling = "device_max_permission_mode"
	PermissionClampReasonParentCeiling = "parent_task_ceiling"
)

type PermissionClampInfo struct {
	RequestedMode string `json:"requestedMode" cbor:"1,keyasint"`
	EffectiveMode string `json:"effectiveMode" cbor:"2,keyasint"`
	CeilingMode   string `json:"ceilingMode" cbor:"3,keyasint"`
	DeviceID      string `json:"deviceId,omitempty" cbor:"4,keyasint,omitempty"`
	DeviceName    string `json:"deviceName,omitempty" cbor:"5,keyasint,omitempty"`
	Reason        string `json:"reason" cbor:"6,keyasint"`
}
type PeerCapability struct {
	PeerID              string         `json:"peerId"`
	Name                string         `json:"name,omitempty"`
	Version             string         `json:"version,omitempty"`
	ProtocolVersion     int            `json:"protocolVersion,omitempty"`
	MinSupportedVersion string         `json:"minSupportedVersion,omitempty"`
	ClusterFingerprint  string         `json:"clusterFingerprint,omitempty"`
	ManifestEpoch       int64          `json:"manifestEpoch,omitempty"`
	IsLocal             bool           `json:"isLocal,omitempty"`
	Online          bool           `json:"online"`
	PriorityTier    string         `json:"priorityTier,omitempty"`
	PriorityWeight  int            `json:"priorityWeight,omitempty"`
	OnBattery       bool           `json:"onBattery,omitempty"`
	ActiveTasks     int            `json:"activeTasks,omitempty"`
	RTTMs           int            `json:"rttMs,omitempty"`
	Harnesses          []HarnessCap   `json:"harnesses,omitempty"`
	Workspaces         []WorkspaceCap `json:"workspaces,omitempty"`
	RestrictWorkspaces bool           `json:"restrictWorkspaces,omitempty"`
	HasDesktop       bool           `json:"hasDesktop,omitempty"`
	AllowPeerView    *bool          `json:"allowPeerView,omitempty"`
	AllowPeerControl *bool          `json:"allowPeerControl,omitempty"`
	HasShell         bool           `json:"hasShell,omitempty"`
	HasAgent        bool           `json:"hasAgent,omitempty"`
	HasEmbedding        bool           `json:"hasEmbedding,omitempty"`
	EmbeddingModels     []string       `json:"embeddingModels,omitempty"`
	EmbeddingWarm       bool           `json:"embeddingWarm,omitempty"`
	HasASR              bool           `json:"hasAsr,omitempty"`
	ASRModels           []string       `json:"asrModels,omitempty"`
	ASRWarm             bool           `json:"asrWarm,omitempty"`
	CPUCores            int            `json:"cpuCores,omitempty"`
	MemoryGB            int            `json:"memoryGb,omitempty"`
	AvailableMemoryMB   int            `json:"availableMemoryMb,omitempty"`
	HasDiscreteGPU      bool           `json:"hasDiscreteGpu,omitempty"`
	GPUName             string         `json:"gpuName,omitempty"`
	GPUMemoryGB         int            `json:"gpuMemoryGb,omitempty"`
	ComputeScore        int            `json:"computeScore,omitempty"`
	OS                  string         `json:"os,omitempty"`
	Arch                string         `json:"arch,omitempty"`
	SlotCap             int            `json:"slotCap,omitempty"`
	Load1m              float64        `json:"load1m,omitempty"`
	InstalledBins       []string       `json:"installedBins,omitempty"`
	Permissions       []string       `json:"permissions,omitempty"`
	PermsKnown        bool           `json:"permsKnown,omitempty"`
	MaxPermissionMode string         `json:"maxPermissionMode,omitempty"`
	Capabilities      []string       `json:"capabilities,omitempty"`
}

func (p PeerCapability) HasCapability(capName string) bool {
	return protocol.HasCapability(p.Capabilities, capName)
}
func (p PeerCapability) EffectiveTier() string { return protocol.EffectivePriorityTier(p.PriorityTier) }
func (p PeerCapability) EffectiveWeight() int {
	return protocol.EffectivePriorityWeight(p.PriorityTier, p.PriorityWeight)
}
func (p PeerCapability) IsClientOnly() bool { return p.EffectiveTier() == PriorityClientOnly }
func (p PeerCapability) EffectiveSlotCap() int {
	if p.SlotCap > 0 {
		return p.SlotCap
	}
	switch {
	case p.MemoryGB >= 40 && p.CPUCores >= 14:
		return 2
	case p.MemoryGB >= 24 && p.CPUCores >= 8:
		return 2
	case p.MemoryGB > 0 || p.CPUCores > 0:
		return 1
	default:
		return 2
	}
}
func (p PeerCapability) MatchesRequiredCapabilities(reqs []string) bool {
	if len(reqs) == 0 {
		return true
	}
	osLower := strings.ToLower(strings.TrimSpace(p.OS))
	archLower := strings.ToLower(strings.TrimSpace(p.Arch))
	for _, raw := range reqs {
		req := strings.ToLower(strings.TrimSpace(raw))
		if req == "" {
			continue
		}
		matched := false
		switch req {
		case "darwin", "macos":
			matched = osLower == "darwin" || osLower == "macos"
		case "linux":
			matched = osLower == "linux"
		case "windows":
			matched = osLower == "windows"
		case "arm64":
			matched = archLower == "arm64" || archLower == "aarch64"
		case "amd64":
			matched = archLower == "amd64" || archLower == "x86_64"
		case "gpu", "discrete_gpu":
			matched = p.HasDiscreteGPU
		case "desktop":
			matched = p.HasDesktop
		case "shell":
			matched = p.HasShell
		case "agent":
			matched = p.HasAgent
		}
		if !matched {
			for _, capName := range p.Capabilities {
				if strings.ToLower(strings.TrimSpace(capName)) == req {
					matched = true
					break
				}
			}
		}
		if !matched {
			for _, bin := range p.InstalledBins {
				if strings.ToLower(strings.TrimSpace(bin)) == req {
					matched = true
					break
				}
			}
		}
		if !matched {
			return false
		}
	}
	return true
}
func (p PeerCapability) BinsKnown() bool    { return len(p.InstalledBins) > 0 }
func (p PeerCapability) HasAllBins(required []string) bool {
	if len(required) == 0 {
		return true
	}
	if len(p.InstalledBins) == 0 {
		return false
	}
	if len(p.InstalledBins) <= 16 || len(required) <= 3 {
		for _, req := range required {
			req = strings.TrimSpace(req)
			if req == "" {
				continue
			}
			found := false
			for _, b := range p.InstalledBins {
				if strings.TrimSpace(b) == req {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	have := make(map[string]struct{}, len(p.InstalledBins))
	for _, b := range p.InstalledBins {
		if b = strings.TrimSpace(b); b != "" {
			have[b] = struct{}{}
		}
	}
	for _, req := range required {
		if req = strings.TrimSpace(req); req == "" {
			continue
		}
		if _, ok := have[req]; !ok {
			return false
		}
	}
	return true
}
func (p PeerCapability) DisplayName() string {
	if n := strings.TrimSpace(p.Name); n != "" {
		return n
	}
	return strings.TrimSpace(p.PeerID)
}
func fastTrimASCII(s string) string {
	n := len(s)
	if n == 0 {
		return ""
	}
	first, last := s[0], s[n-1]
	if first > ' ' && first < 0x7f && last > ' ' && last < 0x7f {
		return s
	}
	return strings.TrimSpace(s)
}
func isAuthReady(status string) bool {
	return status == "ready" || strings.EqualFold(fastTrimASCII(status), "ready")
}
func (p PeerCapability) FindHarness(kind string) (HarnessCap, bool) {
	want := fastTrimASCII(kind)
	if want == "" {
		return HarnessCap{}, false
	}
	for i := range p.Harnesses {
		h := &p.Harnesses[i]
		if h.Kind == want || strings.EqualFold(fastTrimASCII(h.Kind), want) {
			return *h, true
		}
	}
	return HarnessCap{}, false
}
func (p PeerCapability) HasReadyHarness(kind string) bool {
	h, ok := p.FindHarness(kind)
	return ok && h.Installed && isAuthReady(h.AuthStatus)
}
func (p PeerCapability) ReadyHarnesses() []string {
	if len(p.Harnesses) <= 8 {
		var out []string
		for _, h := range p.Harnesses {
			if !h.Installed || !isAuthReady(h.AuthStatus) {
				continue
			}
			k := strings.TrimSpace(h.Kind)
			if k == "" {
				continue
			}
			dup := false
			for _, prev := range out {
				if strings.EqualFold(prev, k) {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			out = append(out, k)
		}
		if len(out) > 1 {
			sort.Strings(out)
		}
		return out
	}
	seen := make(map[string]struct{}, len(p.Harnesses))
	var out []string
	for _, h := range p.Harnesses {
		if !h.Installed || !isAuthReady(h.AuthStatus) {
			continue
		}
		k := strings.TrimSpace(h.Kind)
		if k == "" {
			continue
		}
		lower := strings.ToLower(k)
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower], out = struct{}{}, append(out, k)
	}
	sort.Strings(out)
	return out
}
// FirstReadyHarness returns the lexicographically first unique ready harness kind
// matching ReadyHarnesses()[0], without allocating a map or slice.
func (p PeerCapability) FirstReadyHarness() (string, bool) {
	best := ""
	found := false
	for i := range p.Harnesses {
		h := &p.Harnesses[i]
		if !h.Installed || !isAuthReady(h.AuthStatus) {
			continue
		}
		k := fastTrimASCII(h.Kind)
		if k == "" {
			continue
		}
		dup := false
		for j := 0; j < i; j++ {
			prev := &p.Harnesses[j]
			if !prev.Installed || !isAuthReady(prev.AuthStatus) {
				continue
			}
			if prev.Kind == k || strings.EqualFold(fastTrimASCII(prev.Kind), k) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		if !found || k < best {
			best = k
			found = true
		}
	}
	return best, found
}

func (p PeerCapability) HasWorkspace(workspaceID string) bool {
	want := strings.TrimSpace(workspaceID)
	if want == "" {
		return false
	}
	for _, ws := range p.Workspaces {
		if strings.TrimSpace(ws.ID) == want {
			return true
		}
	}
	return false
}
func (p PeerCapability) HasProject(projectID string) bool {
	want := strings.TrimSpace(projectID)
	if want == "" {
		return false
	}
	for _, ws := range p.Workspaces {
		if strings.TrimSpace(ws.ProjectID) == want {
			return true
		}
	}
	return false
}
func (p PeerCapability) SupportsEmbeddingModel(model string) bool {
	if !p.HasEmbedding {
		return false
	}
	want := strings.TrimSpace(model)
	if want == "" {
		return len(p.EmbeddingModels) > 0
	}
	for _, m := range p.EmbeddingModels {
		if strings.EqualFold(strings.TrimSpace(m), want) {
			return true
		}
	}
	return false
}
func (p PeerCapability) SupportsASRModel(model string) bool {
	if !p.HasASR {
		return false
	}
	want := strings.TrimSpace(model)
	if want == "" {
		return len(p.ASRModels) > 0
	}
	for _, m := range p.ASRModels {
		if strings.EqualFold(strings.TrimSpace(m), want) {
			return true
		}
	}
	return false
}

type PlacementRequest struct {
	RequestedHarness      string `json:"requestedHarness"`
	RequestedModel        string `json:"requestedModel,omitempty"`
	ExplicitDeviceID      string `json:"explicitDeviceId,omitempty"`
	PreferredPeerID       string `json:"preferredPeerId,omitempty"`
	WarmCacheRemainingSec int    `json:"warmCacheRemainingSec,omitempty"`
	TargetWorkspaceID     string `json:"targetWorkspaceId,omitempty"`
	ProjectID             string `json:"projectId,omitempty"`
	ProjectGitSynced      bool   `json:"projectGitSynced,omitempty"`
	TaskKind              string   `json:"taskKind,omitempty"`
	RequireTargetEnv      bool     `json:"requireTargetEnv,omitempty"`
	AllowHarnessFallback  bool     `json:"allowHarnessFallback,omitempty"`
	ScatterMode           bool     `json:"scatterMode,omitempty"`
	AllowedPeers          []string `json:"allowedPeers,omitempty"`
	RequiredCapabilities  []string `json:"requiredCapabilities,omitempty"`
}
type PlacementDecision struct {
	Mode            PlacementMode `json:"mode"`
	BrainPeerID     string        `json:"brainPeerId"`
	BrainPeerName   string        `json:"brainPeerName,omitempty"`
	BrainIsLocal    bool          `json:"brainIsLocal,omitempty"`
	HandsPeerID     string        `json:"handsPeerId"`
	HandsPeerName   string        `json:"handsPeerName,omitempty"`
	HandsIsLocal    bool          `json:"handsIsLocal,omitempty"`
	SelectedHarness string        `json:"selectedHarness"`
	HarnessFallback bool          `json:"harnessFallback,omitempty"`
	EffectiveScore  int           `json:"effectiveScore,omitempty"`
	Reason          string        `json:"reason"`
}

func (d PlacementDecision) IsSplit() bool { return d.Mode.IsSplit() }
