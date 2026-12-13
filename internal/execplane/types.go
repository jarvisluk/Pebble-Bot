package execplane

import (
	"bot-hub/internal/protocol"
	"fmt"
	"sort"
	"strings"
)

const (
	PriorityPrimary    = protocol.PeerPriorityPrimary
	PriorityStandard   = protocol.PeerPriorityStandard
	PriorityOnDemand   = protocol.PeerPriorityOnDemand
	PriorityClientOnly = protocol.PeerPriorityClientOnly

	DefaultWeightPrimary    = protocol.DefaultWeightPrimary
	DefaultWeightStandard   = protocol.DefaultWeightStandard
	DefaultWeightOnDemand   = protocol.DefaultWeightOnDemand
	DefaultWeightClientOnly = protocol.DefaultWeightClientOnly

	DefaultBatteryPenalty = 0
)

const (
	TaskKindCoding  = "coding"
	TaskKindDesktop = "desktop"
	TaskKindShell   = "shell"
	TaskKindGeneral = "general"
)

type PlacementMode string

const (
	ModeLocalSamePeer    PlacementMode = "local_same_peer"
	ModeRemoteSamePeer   PlacementMode = "remote_same_peer"
	ModeSplitGitSync     PlacementMode = "split_git_sync"
	ModeSplitRemoteShell PlacementMode = "split_remote_shell"
	ModeSplitRemoteTools PlacementMode = "split_remote_tools"
)

func (m PlacementMode) IsSplit() bool {
	switch m {
	case ModeSplitGitSync, ModeSplitRemoteShell, ModeSplitRemoteTools:
		return true
	default:
		return false
	}
}

const (
	ErrCodeNoEligibleBrainPeer = "no_eligible_brain_peer"
	ErrCodeTargetPeerNotFound  = "target_peer_not_found"
	ErrCodeTargetPeerOffline   = "target_peer_offline"
	ErrCodeTargetHandsDenied   = "target_hands_denied"
)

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

type PeerCapability struct {
	PeerID         string         `json:"peerId"`
	Name           string         `json:"name,omitempty"`
	IsLocal        bool           `json:"isLocal,omitempty"`
	Online         bool           `json:"online"`
	PriorityTier   string         `json:"priorityTier,omitempty"`
	PriorityWeight int            `json:"priorityWeight,omitempty"`
	OnBattery      bool           `json:"onBattery,omitempty"`
	ActiveTasks    int            `json:"activeTasks,omitempty"`
	RTTMs          int            `json:"rttMs,omitempty"`
	Harnesses      []HarnessCap   `json:"harnesses,omitempty"`
	Workspaces     []WorkspaceCap `json:"workspaces,omitempty"`
	HasDesktop      bool           `json:"hasDesktop,omitempty"`
	HasShell        bool           `json:"hasShell,omitempty"`
	HasAgent        bool           `json:"hasAgent,omitempty"`
	HasEmbedding    bool           `json:"hasEmbedding,omitempty"`
	EmbeddingModels []string       `json:"embeddingModels,omitempty"`
	EmbeddingWarm   bool           `json:"embeddingWarm,omitempty"`
}

func (p PeerCapability) EffectiveTier() string {
	return protocol.EffectivePriorityTier(p.PriorityTier)
}

func (p PeerCapability) EffectiveWeight() int {
	return protocol.EffectivePriorityWeight(p.PriorityTier, p.PriorityWeight)
}

func (p PeerCapability) IsClientOnly() bool {
	return p.EffectiveTier() == PriorityClientOnly
}

func (p PeerCapability) DisplayName() string {
	if n := strings.TrimSpace(p.Name); n != "" {
		return n
	}
	return strings.TrimSpace(p.PeerID)
}

func isAuthReady(status string) bool {
	return strings.EqualFold(strings.TrimSpace(status), "ready")
}

func (p PeerCapability) FindHarness(kind string) (HarnessCap, bool) {
	want := strings.ToLower(strings.TrimSpace(kind))
	if want == "" {
		return HarnessCap{}, false
	}
	for _, h := range p.Harnesses {
		if strings.ToLower(strings.TrimSpace(h.Kind)) == want {
			return h, true
		}
	}
	return HarnessCap{}, false
}

func (p PeerCapability) HasReadyHarness(kind string) bool {
	h, ok := p.FindHarness(kind)
	return ok && h.Installed && isAuthReady(h.AuthStatus)
}

func (p PeerCapability) ReadyHarnesses() []string {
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
		seen[lower] = struct{}{}
		out = append(out, k)
	}
	sort.Strings(out)
	return out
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
	want := strings.ToLower(strings.TrimSpace(model))
	if want == "" {
		return len(p.EmbeddingModels) > 0
	}
	for _, m := range p.EmbeddingModels {
		if strings.ToLower(strings.TrimSpace(m)) == want {
			return true
		}
	}
	return false
}

type PlacementRequest struct {
	RequestedHarness     string `json:"requestedHarness"`
	RequestedModel       string `json:"requestedModel,omitempty"`
	ExplicitDeviceID     string `json:"explicitDeviceId,omitempty"`
	TargetWorkspaceID    string `json:"targetWorkspaceId,omitempty"`
	ProjectID            string `json:"projectId,omitempty"`
	ProjectGitSynced     bool   `json:"projectGitSynced,omitempty"`
	TaskKind             string `json:"taskKind,omitempty"`
	RequireTargetEnv     bool   `json:"requireTargetEnv,omitempty"`
	AllowHarnessFallback bool   `json:"allowHarnessFallback,omitempty"`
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

func (d PlacementDecision) IsSplit() bool {
	return d.Mode.IsSplit()
}
