package execplane

import (
	"errors"
	"strings"
	"testing"
)

func readyHarness(kind string) HarnessCap {
	return HarnessCap{Kind: kind, Installed: true, AuthStatus: "ready"}
}
func TestRouterDecidePlacementTableDriven(t *testing.T) {
	t.Parallel()
	router, desktopPrimary, laptopStandard := NewRouter(), PeerCapability{PeerID: "desktop-primary", Name: "Desktop Primary", Online: true, PriorityTier: PriorityPrimary, ActiveTasks: 0, RTTMs: 8, HasAgent: true, HasShell: true, HasDesktop: true, Harnesses: []HarnessCap{readyHarness("claude"), readyHarness("codex")}}, PeerCapability{PeerID: "local", Name: "MacBook Pro", IsLocal: true, Online: true, PriorityTier: PriorityStandard, ActiveTasks: 0, RTTMs: 0, HasAgent: true, HasShell: true, HasDesktop: true, Harnesses: []HarnessCap{readyHarness("claude")}}
	laptopBattery, laptopPlugged := PeerCapability{PeerID: "laptop-battery", Name: "MacBook Air", Online: true, PriorityTier: PriorityStandard, OnBattery: true, ActiveTasks: 0, RTTMs: 4, HasAgent: true, HasShell: true, HasDesktop: true, Harnesses: []HarnessCap{readyHarness("codex")}}, PeerCapability{PeerID: "laptop-plugged", Name: "ThinkPad", Online: true, PriorityTier: PriorityStandard, OnBattery: false, ActiveTasks: 0, RTTMs: 12, HasAgent: true, HasShell: true, HasDesktop: true, Harnesses: []HarnessCap{readyHarness("codex")}}
	vpsOnDemand, mobileClientOnly, gpuHandsOnly := PeerCapability{PeerID: "vps-ondemand", Name: "NAS / VPS", Online: true, PriorityTier: PriorityOnDemand, ActiveTasks: 0, RTTMs: 2, HasAgent: true, HasShell: true, HasDesktop: false, Harnesses: []HarnessCap{readyHarness("claude"), readyHarness("codex")}}, PeerCapability{PeerID: "iphone", Name: "iPhone", Online: true, PriorityTier: PriorityClientOnly, HasAgent: true, HasShell: true, HasDesktop: false, Harnesses: []HarnessCap{readyHarness("claude")}}, PeerCapability{PeerID: "linux-gpu", Name: "Linux GPU Box", Online: true, PriorityTier: PriorityStandard, HasAgent: true, HasShell: true, HasDesktop: true, Harnesses: []HarnessCap{{Kind: "codex", Installed: true, AuthStatus: "needs_login"}}}
	tests := []struct {
		name                              string
		peers                             []PeerCapability
		req                               PlacementRequest
		wantMode                          PlacementMode
		wantBrain, wantHands, wantHarness string
		wantFallback                      bool
		wantErrCode, wantErrContains      string
	}{
		{name: "mode local_same_peer when local target has ready harness", peers: []PeerCapability{desktopPrimary, laptopStandard, vpsOnDemand}, req: PlacementRequest{RequestedHarness: "claude", ExplicitDeviceID: "local", TaskKind: TaskKindCoding}, wantMode: ModeLocalSamePeer, wantBrain: "local", wantHands: "local", wantHarness: "claude"},
		{name: "mode remote_same_peer when explicit remote target has ready harness", peers: []PeerCapability{desktopPrimary, laptopStandard}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "desktop-primary", TaskKind: TaskKindCoding}, wantMode: ModeRemoteSamePeer, wantBrain: "desktop-primary", wantHands: "desktop-primary", wantHarness: "codex"},
		{name: "same-peer bonus allows explicit on_demand target when it has ready harness", peers: []PeerCapability{desktopPrimary, vpsOnDemand}, req: PlacementRequest{RequestedHarness: "claude", ExplicitDeviceID: "vps-ondemand", TaskKind: TaskKindCoding}, wantMode: ModeRemoteSamePeer, wantBrain: "vps-ondemand", wantHands: "vps-ondemand", wantHarness: "claude"},
		{name: "mode split_git_sync when target lacks harness and project is git synced", peers: []PeerCapability{desktopPrimary, laptopStandard, gpuHandsOnly, vpsOnDemand}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", ProjectID: "app", ProjectGitSynced: true, TaskKind: TaskKindCoding}, wantMode: ModeSplitGitSync, wantBrain: "desktop-primary", wantHands: "linux-gpu", wantHarness: "codex"},
		{name: "mode split_remote_shell when target lacks harness and RequireTargetEnv is true", peers: []PeerCapability{desktopPrimary, laptopStandard, gpuHandsOnly}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", ProjectID: "app", ProjectGitSynced: true, RequireTargetEnv: true, TaskKind: TaskKindCoding}, wantMode: ModeSplitRemoteShell, wantBrain: "desktop-primary", wantHands: "linux-gpu", wantHarness: "codex"},
		{name: "mode split_remote_shell when taskKind is shell even if project is synced", peers: []PeerCapability{desktopPrimary, gpuHandsOnly}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", ProjectGitSynced: true, TaskKind: TaskKindShell}, wantMode: ModeSplitRemoteShell, wantBrain: "desktop-primary", wantHands: "linux-gpu", wantHarness: "codex"},
		{name: "mode split_remote_tools when desktop target lacks harness", peers: []PeerCapability{desktopPrimary, gpuHandsOnly}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", TaskKind: TaskKindDesktop}, wantMode: ModeSplitRemoteTools, wantBrain: "desktop-primary", wantHands: "linux-gpu", wantHarness: "codex"},
		{name: "priority tiers auto placement prefers primary over standard over on_demand", peers: []PeerCapability{vpsOnDemand, laptopStandard, desktopPrimary, mobileClientOnly}, req: PlacementRequest{RequestedHarness: "claude", TaskKind: TaskKindGeneral}, wantMode: ModeRemoteSamePeer, wantBrain: "desktop-primary", wantHands: "desktop-primary", wantHarness: "claude"},
		{name: "primary offline seamlessly fails over to standard", peers: []PeerCapability{func() PeerCapability { p := desktopPrimary; p.Online = false; return p }(), laptopStandard, vpsOnDemand}, req: PlacementRequest{RequestedHarness: "claude", TaskKind: TaskKindGeneral}, wantMode: ModeLocalSamePeer, wantBrain: "local", wantHands: "local", wantHarness: "claude"},
		{name: "battery peer not penalized against plugged-in peer under manual ordering", peers: []PeerCapability{laptopBattery, laptopPlugged, gpuHandsOnly}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", ProjectGitSynced: true, TaskKind: TaskKindCoding}, wantMode: ModeSplitGitSync, wantBrain: "laptop-battery", wantHands: "linux-gpu", wantHarness: "codex"},
		{
			name: "higher manual priority weight beats plugged-in peer even with battery and load",
			peers: []PeerCapability{
				func() PeerCapability {
					p := laptopBattery
					p.PriorityWeight, p.ActiveTasks = 980, 2
					return p
				}(),
				func() PeerCapability {
					p := laptopPlugged
					p.PriorityWeight, p.ActiveTasks = 960, 0
					return p
				}(),
				gpuHandsOnly,
			},
			req:         PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", ProjectGitSynced: true, TaskKind: TaskKindCoding},
			wantMode:    ModeSplitGitSync,
			wantBrain:   "laptop-battery",
			wantHands:   "linux-gpu",
			wantHarness: "codex",
		},
		{name: "on_demand excluded as split brain when higher-tier peer eligible even with higher custom weight", peers: []PeerCapability{func() PeerCapability { p := vpsOnDemand; p.PriorityWeight = 200; return p }(), laptopBattery, gpuHandsOnly}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", TaskKind: TaskKindCoding}, wantMode: ModeSplitRemoteShell, wantBrain: "laptop-battery", wantHands: "linux-gpu", wantHarness: "codex"},
		{name: "on_demand used as last-resort split brain when no higher-tier peer is eligible", peers: []PeerCapability{vpsOnDemand, gpuHandsOnly}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", TaskKind: TaskKindCoding}, wantMode: ModeSplitRemoteShell, wantBrain: "vps-ondemand", wantHands: "linux-gpu", wantHarness: "codex"},
		{name: "tie-break by lower ActiveTasks when weight equal", peers: []PeerCapability{{PeerID: "peer-a", Online: true, PriorityTier: PriorityStandard, ActiveTasks: 3, RTTMs: 2, HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("codex")}}, {PeerID: "peer-b", Online: true, PriorityTier: PriorityStandard, ActiveTasks: 1, RTTMs: 25, HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("codex")}}, gpuHandsOnly}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", ProjectGitSynced: true}, wantMode: ModeSplitGitSync, wantBrain: "peer-b", wantHands: "linux-gpu", wantHarness: "codex"},
		{name: "tie-break by lower RTTMs when weight and ActiveTasks equal", peers: []PeerCapability{{PeerID: "peer-a", Online: true, PriorityTier: PriorityStandard, ActiveTasks: 1, RTTMs: 40, HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("codex")}}, {PeerID: "peer-b", Online: true, PriorityTier: PriorityStandard, ActiveTasks: 1, RTTMs: 7, HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("codex")}}, gpuHandsOnly}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", ProjectGitSynced: true}, wantMode: ModeSplitGitSync, wantBrain: "peer-b", wantHands: "linux-gpu", wantHarness: "codex"},
		{name: "tie-break deterministically by PeerID when score, load, and RTT equal", peers: []PeerCapability{{PeerID: "zeta", Online: true, PriorityTier: PriorityStandard, ActiveTasks: 0, RTTMs: 5, HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("codex")}}, {PeerID: "alpha", Online: true, PriorityTier: PriorityStandard, ActiveTasks: 0, RTTMs: 5, HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("codex")}}, gpuHandsOnly}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", ProjectGitSynced: true}, wantMode: ModeSplitGitSync, wantBrain: "alpha", wantHands: "linux-gpu", wantHarness: "codex"},
		{name: "client_only peer refused for Brain and Shell execution", peers: []PeerCapability{mobileClientOnly}, req: PlacementRequest{RequestedHarness: "claude", TaskKind: TaskKindGeneral}, wantErrCode: ErrCodeNoEligibleBrainPeer, wantErrContains: "client_only"},
		{name: "client_only explicit target refused for remote shell split", peers: []PeerCapability{desktopPrimary, mobileClientOnly}, req: PlacementRequest{RequestedHarness: "claude", ExplicitDeviceID: "iphone", TaskKind: TaskKindCoding}, wantErrCode: ErrCodeTargetHandsDenied, wantErrContains: "client_only"},
		{name: "client_only explicit target refused even when project is git synced", peers: []PeerCapability{desktopPrimary, mobileClientOnly}, req: PlacementRequest{RequestedHarness: "claude", ExplicitDeviceID: "iphone", ProjectID: "app", ProjectGitSynced: true, TaskKind: TaskKindCoding}, wantErrCode: ErrCodeTargetHandsDenied, wantErrContains: "client_only"},
		{name: "client_only explicit target refused for shell task", peers: []PeerCapability{desktopPrimary, mobileClientOnly}, req: PlacementRequest{RequestedHarness: "claude", ExplicitDeviceID: "iphone", TaskKind: TaskKindShell}, wantErrCode: ErrCodeTargetHandsDenied, wantErrContains: "client_only"},
		{name: "explicit target with ready harness but HasShell false refused for shell task", peers: []PeerCapability{desktopPrimary, {PeerID: "agent-no-shell", Name: "Agent Without Shell", Online: true, PriorityTier: PriorityStandard, HasAgent: true, HasShell: false, HasDesktop: false, Harnesses: []HarnessCap{readyHarness("claude")}}}, req: PlacementRequest{RequestedHarness: "claude", ExplicitDeviceID: "agent-no-shell", TaskKind: TaskKindShell}, wantErrCode: ErrCodeTargetHandsDenied, wantErrContains: "shell"},
		{name: "auto desktop placement skips headless peer and picks desktop-enabled peer", peers: []PeerCapability{{PeerID: "local", Name: "Headless Primary", IsLocal: true, Online: true, PriorityTier: PriorityPrimary, HasAgent: true, HasShell: true, HasDesktop: false, Harnesses: []HarnessCap{readyHarness("claude")}}, {PeerID: "mac-desktop", Name: "Mac Desktop", Online: true, PriorityTier: PriorityStandard, HasAgent: true, HasShell: true, HasDesktop: true, Harnesses: []HarnessCap{readyHarness("claude")}}}, req: PlacementRequest{RequestedHarness: "claude", TaskKind: TaskKindDesktop}, wantMode: ModeRemoteSamePeer, wantBrain: "mac-desktop", wantHands: "mac-desktop", wantHarness: "claude"},
		{name: "zero-proxy hard refusal when no peer has requested harness installed or ready", peers: []PeerCapability{laptopStandard, gpuHandsOnly, func() PeerCapability { p := desktopPrimary; p.Online = false; return p }()}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", ProjectGitSynced: true}, wantErrCode: ErrCodeNoEligibleBrainPeer, wantErrContains: "needs_login"},
		{name: "explicit AllowHarnessFallback permits fallback only when no peer has requested harness", peers: []PeerCapability{laptopStandard, gpuHandsOnly}, req: PlacementRequest{RequestedHarness: "codex", ExplicitDeviceID: "linux-gpu", ProjectGitSynced: true, AllowHarnessFallback: true}, wantMode: ModeSplitGitSync, wantBrain: "local", wantHands: "linux-gpu", wantHarness: "claude", wantFallback: true},
		{name: "missing explicit remote device returns target_peer_not_found", peers: []PeerCapability{laptopStandard}, req: PlacementRequest{RequestedHarness: "claude", ExplicitDeviceID: "ghost-node"}, wantErrCode: ErrCodeTargetPeerNotFound, wantErrContains: "not found"},
		{name: "offline explicit remote device returns target_peer_offline", peers: []PeerCapability{laptopStandard, func() PeerCapability { p := desktopPrimary; p.Online = false; return p }()}, req: PlacementRequest{RequestedHarness: "claude", ExplicitDeviceID: "desktop-primary"}, wantErrCode: ErrCodeTargetPeerOffline, wantErrContains: "offline"},
		{name: "hands-only node without shell or agent permission denied for non-synced coding split", peers: []PeerCapability{desktopPrimary, {PeerID: "files-only", Online: true, PriorityTier: PriorityStandard, HasAgent: false, HasShell: false, HasDesktop: false}}, req: PlacementRequest{RequestedHarness: "claude", ExplicitDeviceID: "files-only", TaskKind: TaskKindCoding}, wantErrCode: ErrCodeTargetHandsDenied, wantErrContains: "Run Agents"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := router.DecidePlacement(tc.peers, tc.req)
			if tc.wantErrCode != "" {
				tbLazyF(t, err == nil, "expected PlacementError %q, got decision %+v", func() []any { return []any{tc.wantErrCode, got} })
				var pe *PlacementError
				tbFailIf(t, !errors.As(err, &pe), "expected *PlacementError, got %T: %v", err, err)
				tbFailIf(t, pe.Code != tc.wantErrCode, "PlacementError.Code = %q, want %q (msg=%q)", pe.Code, tc.wantErrCode, pe.Message)
				tbLazyF(t, tc.wantErrContains != "" && !strings.Contains(pe.Message, tc.wantErrContains), "PlacementError.Message = %q, expected substring %q", func() []any { return []any{pe.Message, tc.wantErrContains} })
				return
			}
			tbFailIf(t, err != nil, "unexpected error: %v", err)
			tbFailIf(t, got.Mode != tc.wantMode || got.BrainPeerID != tc.wantBrain || got.HandsPeerID != tc.wantHands, "got decision (mode=%s brain=%s hands=%s reason=%q), want (mode=%s brain=%s hands=%s)", got.Mode, got.BrainPeerID, got.HandsPeerID, got.Reason, tc.wantMode, tc.wantBrain, tc.wantHands)
			tbLazyF(t, tc.wantHarness != "" && got.SelectedHarness != tc.wantHarness, "SelectedHarness = %q, want %q", func() []any { return []any{got.SelectedHarness, tc.wantHarness} })
			tbFailIf(t, got.HarnessFallback != tc.wantFallback, "HarnessFallback = %v, want %v", got.HarnessFallback, tc.wantFallback)
			tbFailIf(t, strings.TrimSpace(got.Reason) == "", "expected non-empty Reason in %+v", got)
		})
	}
}

func TestRouterPreferredPeerWarmHostAffinity(t *testing.T) {
	t.Parallel()
	router := NewRouter()

	localPeer := PeerCapability{
		PeerID: "local", Name: "MacBook", IsLocal: true, Online: true,
		PriorityTier: PriorityPrimary, ActiveTasks: 0, RTTMs: 0,
		HasAgent: true, HasShell: true, HasDesktop: true,
		Harnesses:  []HarnessCap{readyHarness("claude"), readyHarness("agy")},
		Workspaces: []WorkspaceCap{{ID: "ws-shared", Name: "Shared"}},
	}
	remoteWarm := PeerCapability{
		PeerID: "mac-mini", Name: "Mac Mini", IsLocal: false, Online: true,
		PriorityTier: PriorityStandard, ActiveTasks: 3, RTTMs: 45,
		HasAgent: true, HasShell: true, HasDesktop: true,
		Harnesses:  []HarnessCap{readyHarness("claude"), readyHarness("agy")},
		Workspaces: []WorkspaceCap{{ID: "ws-shared", Name: "Shared"}},
	}
	remoteOffline := remoteWarm
	remoteOffline.Online = false

	t.Run("preferred remote peer beats local primary despite higher load and RTT", func(t *testing.T) {
		got, err := router.DecidePlacement([]PeerCapability{localPeer, remoteWarm}, PlacementRequest{
			RequestedHarness:      "claude",
			PreferredPeerID:       "mac-mini",
			WarmCacheRemainingSec: 240,
			TaskKind:              TaskKindGeneral,
		})
		tbFailIf(t, err != nil, "unexpected error: %v", err)
		tbFailIf(t, got.BrainPeerID != "mac-mini" || got.Mode != ModeRemoteSamePeer, "got %+v, want remote_same_peer on mac-mini", got)
	})

	t.Run("preferred remote peer overrides localOnlineIdx for shared workspace", func(t *testing.T) {
		got, err := router.DecidePlacement([]PeerCapability{localPeer, remoteWarm}, PlacementRequest{
			RequestedHarness:  "agy",
			PreferredPeerID:   "mac-mini",
			TargetWorkspaceID: "ws-shared",
			TaskKind:          TaskKindCoding,
		})
		tbFailIf(t, err != nil, "unexpected error: %v", err)
		tbFailIf(t, got.BrainPeerID != "mac-mini" || got.HandsPeerID != "mac-mini" || got.Mode != ModeRemoteSamePeer, "got %+v, want remote_same_peer on mac-mini", got)
	})

	t.Run("preferred peer offline falls back gracefully without error", func(t *testing.T) {
		got, err := router.DecidePlacement([]PeerCapability{localPeer, remoteOffline}, PlacementRequest{
			RequestedHarness:  "claude",
			PreferredPeerID:   "mac-mini",
			TargetWorkspaceID: "ws-shared",
			TaskKind:          TaskKindCoding,
		})
		tbFailIf(t, err != nil, "expected graceful fallback when preferred peer is offline, got err: %v", err)
		tbFailIf(t, got.BrainPeerID != "local" || got.Mode != ModeLocalSamePeer, "got %+v, want fallback to local", got)
	})

	t.Run("preferred peer missing requested harness falls back gracefully", func(t *testing.T) {
		noCodex := remoteWarm
		withCodex := localPeer
		withCodex.Harnesses = append(append([]HarnessCap(nil), localPeer.Harnesses...), readyHarness("codex"))
		got, err := router.DecidePlacement([]PeerCapability{withCodex, noCodex}, PlacementRequest{
			RequestedHarness: "codex",
			PreferredPeerID:  "mac-mini",
			TaskKind:         TaskKindGeneral,
		})
		tbFailIf(t, err != nil, "expected graceful fallback when preferred peer lacks harness, got err: %v", err)
		tbFailIf(t, got.BrainPeerID != "local", "got %+v, want fallback to local", got)
	})
}
