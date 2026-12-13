package execplane

import (
	"fmt"
	"slices"
	"strings"
)

type Router struct {
	BatteryPenalty int
}

func NewRouter() *Router {
	return &Router{
		BatteryPenalty: DefaultBatteryPenalty,
	}
}

func (r *Router) batteryPenalty() int {
	if r != nil && r.BatteryPenalty > 0 {
		return r.BatteryPenalty
	}
	return DefaultBatteryPenalty
}

func normalizeTaskKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case TaskKindCoding:
		return TaskKindCoding
	case TaskKindDesktop:
		return TaskKindDesktop
	case TaskKindShell:
		return TaskKindShell
	default:
		return TaskKindGeneral
	}
}

type brainCandidate struct {
	peer            PeerCapability
	selectedHarness string
	harnessFallback bool
	score           int
	isOnDemand      bool
}

func (r *Router) scoreBrainPeer(p PeerCapability) int {
	score := p.EffectiveWeight()
	if score <= 0 {
		return 0
	}
	if p.OnBattery {
		score -= r.batteryPenalty()
		if score < 1 {
			score = 1
		}
	}
	return score
}

func evaluateBrainEligibility(p PeerCapability, wantHarness string, allowFallback bool) (eligible bool, selectedHarness string, isFallback bool, diag string) {
	tier := p.EffectiveTier()
	label := strings.TrimSpace(p.PeerID)
	if label == "" {
		label = p.DisplayName()
	}
	if !p.Online {
		return false, "", false, fmt.Sprintf("%s (%s): offline", label, tier)
	}
	if p.IsClientOnly() {
		return false, "", false, fmt.Sprintf("%s (client_only): client_only peer cannot execute brain tasks", label)
	}
	if !p.HasAgent {
		return false, "", false, fmt.Sprintf("%s (%s): agent execution disabled", label, tier)
	}
	want := strings.TrimSpace(wantHarness)
	if want != "" && !allowFallback {
		hc, found := p.FindHarness(want)
		if !found || !hc.Installed {
			return false, "", false, fmt.Sprintf("%s (%s): missing harness %q", label, tier, want)
		}
		if !isAuthReady(hc.AuthStatus) {
			st := strings.TrimSpace(hc.AuthStatus)
			if st == "" {
				st = "unknown"
			}
			return false, "", false, fmt.Sprintf("%s (%s): harness %q auth is %q (requires ready)", label, tier, want, st)
		}
		return true, hc.Kind, false, ""
	}
	ready := p.ReadyHarnesses()
	if len(ready) == 0 {
		if want != "" {
			return false, "", false, fmt.Sprintf("%s (%s): no ready harness available for fallback from %q", label, tier, want)
		}
		return false, "", false, fmt.Sprintf("%s (%s): no installed ready harness available", label, tier)
	}
	return true, ready[0], want != "" && !strings.EqualFold(ready[0], want), ""
}

func compareBrainCandidates(a, b brainCandidate) int {
	if a.score != b.score {
		if a.score > b.score {
			return -1
		}
		return 1
	}
	if a.peer.ActiveTasks != b.peer.ActiveTasks {
		if a.peer.ActiveTasks < b.peer.ActiveTasks {
			return -1
		}
		return 1
	}
	if a.peer.RTTMs != b.peer.RTTMs {
		if a.peer.RTTMs < b.peer.RTTMs {
			return -1
		}
		return 1
	}
	return strings.Compare(a.peer.PeerID, b.peer.PeerID)
}

func selectBestBrain(cands []brainCandidate) (brainCandidate, bool, bool) {
	if len(cands) == 0 {
		return brainCandidate{}, false, false
	}
	var higher []brainCandidate
	var onDemand []brainCandidate
	for _, c := range cands {
		if c.isOnDemand {
			onDemand = append(onDemand, c)
		} else {
			higher = append(higher, c)
		}
	}
	pool := higher
	usedOnDemandFallback := false
	if len(pool) == 0 {
		pool = onDemand
		usedOnDemandFallback = true
	}
	slices.SortFunc(pool, compareBrainCandidates)
	return pool[0], true, usedOnDemandFallback
}

func findTargetPeer(peers []PeerCapability, explicitDeviceID, targetWorkspaceID, taskKind string) (*PeerCapability, bool, error) {
	dev := strings.TrimSpace(explicitDeviceID)
	if dev != "" {
		wantLocal := strings.EqualFold(dev, "local")
		for i := range peers {
			p := peers[i]
			if wantLocal {
				if p.IsLocal || strings.EqualFold(strings.TrimSpace(p.PeerID), "local") {
					cp := p
					return &cp, true, nil
				}
				continue
			}
			if strings.TrimSpace(p.PeerID) == dev {
				cp := p
				return &cp, true, nil
			}
		}
		return nil, true, &PlacementError{
			Code:         ErrCodeTargetPeerNotFound,
			TargetPeerID: dev,
			Message:      fmt.Sprintf("remote device %q not found", dev),
		}
	}

	wsID := strings.TrimSpace(targetWorkspaceID)
	if wsID != "" {
		var matched []PeerCapability
		for _, p := range peers {
			if p.HasWorkspace(wsID) {
				matched = append(matched, p)
			}
		}
		if len(matched) == 1 {
			cp := matched[0]
			return &cp, false, nil
		}
		if len(matched) > 1 {
			for _, p := range matched {
				if p.IsLocal && p.Online {
					cp := p
					return &cp, false, nil
				}
			}
			for _, p := range matched {
				if p.Online {
					cp := p
					return &cp, false, nil
				}
			}
			cp := matched[0]
			return &cp, false, nil
		}
	}

	if taskKind == TaskKindDesktop {
		for i := range peers {
			if peers[i].IsLocal && peers[i].Online && peers[i].HasDesktop {
				cp := peers[i]
				return &cp, false, nil
			}
		}
	}

	return nil, false, nil
}

func chooseSplitMode(req PlacementRequest, taskKind string, target PeerCapability) (PlacementMode, error) {
	if taskKind == TaskKindDesktop {
		if !target.HasDesktop {
			return "", &PlacementError{
				Code:         ErrCodeTargetHandsDenied,
				TargetPeerID: target.PeerID,
				Message:      fmt.Sprintf("remote device %q does not have desktop permission enabled", target.PeerID),
			}
		}
		return ModeSplitRemoteTools, nil
	}
	if target.IsClientOnly() {
		return "", &PlacementError{
			Code:         ErrCodeTargetHandsDenied,
			TargetPeerID: target.PeerID,
			Message:      fmt.Sprintf("device %q has priorityTier %q and cannot execute agent or shell tasks", target.PeerID, PriorityClientOnly),
		}
	}
	if req.ProjectGitSynced && !req.RequireTargetEnv && taskKind != TaskKindShell {
		return ModeSplitGitSync, nil
	}
	if !target.HasShell {
		return "", &PlacementError{
			Code:         ErrCodeTargetHandsDenied,
			TargetPeerID: target.PeerID,
			Message:      fmt.Sprintf("remote device %q does not have \"Run Agents\" permission enabled and lacks remote shell access for split execution", target.PeerID),
		}
	}
	return ModeSplitRemoteShell, nil
}

func (r *Router) DecidePlacement(peers []PeerCapability, req PlacementRequest) (PlacementDecision, error) {
	wantHarness := strings.TrimSpace(req.RequestedHarness)
	taskKind := normalizeTaskKind(req.TaskKind)

	target, explicitTarget, targetErr := findTargetPeer(peers, req.ExplicitDeviceID, req.TargetWorkspaceID, taskKind)
	if targetErr != nil {
		if pe, ok := targetErr.(*PlacementError); ok {
			pe.RequestedHarness = wantHarness
		}
		return PlacementDecision{}, targetErr
	}
	if target != nil && !target.Online {
		return PlacementDecision{}, &PlacementError{
			Code:             ErrCodeTargetPeerOffline,
			TargetPeerID:     target.PeerID,
			RequestedHarness: wantHarness,
			Message:          fmt.Sprintf("remote device %q is offline", target.PeerID),
		}
	}

	decision, primaryDiags, err := r.decidePass(peers, req, wantHarness, taskKind, target, explicitTarget, false)
	if err == nil {
		return decision, nil
	}
	var pe *PlacementError
	if pe, _ = err.(*PlacementError); pe != nil && pe.Code == ErrCodeNoEligibleBrainPeer && req.AllowHarnessFallback && wantHarness != "" {
		fbDecision, _, fbErr := r.decidePass(peers, req, wantHarness, taskKind, target, explicitTarget, true)
		if fbErr == nil {
			return fbDecision, nil
		}
		if fbPE, ok := fbErr.(*PlacementError); ok && len(primaryDiags) > 0 {
			fbPE.PeerDiagnostics = primaryDiags
			return PlacementDecision{}, fbPE
		}
		return PlacementDecision{}, fbErr
	}
	return PlacementDecision{}, err
}

func (r *Router) decidePass(
	peers []PeerCapability,
	req PlacementRequest,
	wantHarness string,
	taskKind string,
	target *PeerCapability,
	explicitTarget bool,
	allowFallback bool,
) (PlacementDecision, []string, error) {
	// Case 1: Target peer identified (explicit device, workspace owner, or local desktop).
	if target != nil {
		if taskKind == TaskKindDesktop && !target.HasDesktop {
			return PlacementDecision{}, nil, &PlacementError{
				Code:             ErrCodeTargetHandsDenied,
				TargetPeerID:     target.PeerID,
				RequestedHarness: wantHarness,
				Message:          fmt.Sprintf("device %q does not have desktop permission enabled", target.PeerID),
			}
		}
		if taskKind == TaskKindShell {
			if target.IsClientOnly() {
				return PlacementDecision{}, nil, &PlacementError{
					Code:             ErrCodeTargetHandsDenied,
					TargetPeerID:     target.PeerID,
					RequestedHarness: wantHarness,
					Message:          fmt.Sprintf("device %q has priorityTier %q and cannot execute agent or shell tasks", target.PeerID, PriorityClientOnly),
				}
			}
			if !target.HasShell {
				return PlacementDecision{}, nil, &PlacementError{
					Code:             ErrCodeTargetHandsDenied,
					TargetPeerID:     target.PeerID,
					RequestedHarness: wantHarness,
					Message:          fmt.Sprintf("device %q does not have shell execution permission enabled", target.PeerID),
				}
			}
		}
		eligible, selected, isFB, targetDiag := evaluateBrainEligibility(*target, wantHarness, allowFallback)
		if eligible {
			mode := ModeRemoteSamePeer
			if target.IsLocal {
				mode = ModeLocalSamePeer
			}
			score := r.scoreBrainPeer(*target)
			reason := fmt.Sprintf("same-peer execution on %s (%s, score=%d) with ready harness %q", target.PeerID, target.EffectiveTier(), score, selected)
			if isFB {
				reason = fmt.Sprintf("same-peer fallback execution on %s (%s, score=%d) using ready harness %q (requested %q unavailable)", target.PeerID, target.EffectiveTier(), score, selected, wantHarness)
			}
			return PlacementDecision{
				Mode:            mode,
				BrainPeerID:     target.PeerID,
				BrainPeerName:   target.DisplayName(),
				BrainIsLocal:    target.IsLocal,
				HandsPeerID:     target.PeerID,
				HandsPeerName:   target.DisplayName(),
				HandsIsLocal:    target.IsLocal,
				SelectedHarness: selected,
				HarnessFallback: isFB,
				EffectiveScore:  score,
				Reason:          reason,
			}, nil, nil
		}

		// Target peer is NOT eligible as Brain -> Brain-Hands Split!
		splitMode, splitErr := chooseSplitMode(req, taskKind, *target)
		if splitErr != nil {
			if pe, ok := splitErr.(*PlacementError); ok {
				pe.RequestedHarness = wantHarness
				if targetDiag != "" {
					pe.PeerDiagnostics = []string{targetDiag}
				}
			}
			return PlacementDecision{}, []string{targetDiag}, splitErr
		}

		var cands []brainCandidate
		var diags []string
		for _, p := range peers {
			if p.PeerID == target.PeerID && p.IsLocal == target.IsLocal {
				if targetDiag != "" {
					diags = append(diags, targetDiag)
				}
				continue
			}
			ok, sel, fb, d := evaluateBrainEligibility(p, wantHarness, allowFallback)
			if !ok {
				if d != "" {
					diags = append(diags, d)
				}
				continue
			}
			cands = append(cands, brainCandidate{
				peer:            p,
				selectedHarness: sel,
				harnessFallback: fb,
				score:           r.scoreBrainPeer(p),
				isOnDemand:      p.EffectiveTier() == PriorityOnDemand,
			})
		}

		best, found, usedOnDemand := selectBestBrain(cands)
		if !found {
			return PlacementDecision{}, diags, buildNoEligibleBrainError(wantHarness, target.PeerID, diags)
		}

		reason := fmt.Sprintf("brain-hands split (%s): target %s lacks ready harness %q; routed brain to %s (%s, score=%d, active=%d, rtt=%dms)",
			splitMode, target.PeerID, wantHarness, best.peer.PeerID, best.peer.EffectiveTier(), best.score, best.peer.ActiveTasks, best.peer.RTTMs)
		if usedOnDemand {
			reason += " [on_demand fallback: no higher-tier brain peer eligible]"
		}
		if best.harnessFallback {
			reason += fmt.Sprintf(" [harness fallback: %q -> %q]", wantHarness, best.selectedHarness)
		}
		if explicitTarget {
			reason += " [explicit target]"
		}
		return PlacementDecision{
			Mode:            splitMode,
			BrainPeerID:     best.peer.PeerID,
			BrainPeerName:   best.peer.DisplayName(),
			BrainIsLocal:    best.peer.IsLocal,
			HandsPeerID:     target.PeerID,
			HandsPeerName:   target.DisplayName(),
			HandsIsLocal:    target.IsLocal,
			SelectedHarness: best.selectedHarness,
			HarnessFallback: best.harnessFallback,
			EffectiveScore:  best.score,
			Reason:          reason,
		}, diags, nil
	}

	// Case 2: No explicit target peer -> select highest-priority eligible Brain peer across the mesh.
	var cands []brainCandidate
	var diags []string
	for _, p := range peers {
		ok, sel, fb, d := evaluateBrainEligibility(p, wantHarness, allowFallback)
		if !ok {
			if d != "" {
				diags = append(diags, d)
			}
			continue
		}
		if taskKind == TaskKindDesktop && !p.HasDesktop {
			diags = append(diags, fmt.Sprintf("%s (%s): desktop permission disabled", p.PeerID, p.EffectiveTier()))
			continue
		}
		if taskKind == TaskKindShell && !p.HasShell {
			diags = append(diags, fmt.Sprintf("%s (%s): shell execution disabled", p.PeerID, p.EffectiveTier()))
			continue
		}
		cands = append(cands, brainCandidate{
			peer:            p,
			selectedHarness: sel,
			harnessFallback: fb,
			score:           r.scoreBrainPeer(p),
			isOnDemand:      p.EffectiveTier() == PriorityOnDemand,
		})
	}

	best, found, usedOnDemand := selectBestBrain(cands)
	if !found {
		return PlacementDecision{}, diags, buildNoEligibleBrainError(wantHarness, "", diags)
	}

	mode := ModeRemoteSamePeer
	if best.peer.IsLocal {
		mode = ModeLocalSamePeer
	}
	reason := fmt.Sprintf("priority-weighted placement selected %s (%s, score=%d, active=%d, rtt=%dms) with ready harness %q",
		best.peer.PeerID, best.peer.EffectiveTier(), best.score, best.peer.ActiveTasks, best.peer.RTTMs, best.selectedHarness)
	if usedOnDemand {
		reason += " [on_demand fallback: no higher-tier brain peer eligible]"
	}
	if best.harnessFallback {
		reason += fmt.Sprintf(" [harness fallback: %q -> %q]", wantHarness, best.selectedHarness)
	}
	return PlacementDecision{
		Mode:            mode,
		BrainPeerID:     best.peer.PeerID,
		BrainPeerName:   best.peer.DisplayName(),
		BrainIsLocal:    best.peer.IsLocal,
		HandsPeerID:     best.peer.PeerID,
		HandsPeerName:   best.peer.DisplayName(),
		HandsIsLocal:    best.peer.IsLocal,
		SelectedHarness: best.selectedHarness,
		HarnessFallback: best.harnessFallback,
		EffectiveScore:  best.score,
		Reason:          reason,
	}, diags, nil
}

func buildNoEligibleBrainError(wantHarness, targetPeerID string, diags []string) *PlacementError {
	sortedDiags := append([]string(nil), diags...)
	slices.Sort(sortedDiags)
	var b strings.Builder
	if wantHarness != "" {
		fmt.Fprintf(&b, "no eligible peer has harness %q installed with ready authentication (zero-proxy policy prohibits forwarding credentials across peers)", wantHarness)
	} else {
		b.WriteString("no eligible peer has an installed harness with ready authentication")
	}
	if len(sortedDiags) > 0 {
		b.WriteString(": ")
		b.WriteString(strings.Join(sortedDiags, "; "))
	}
	return &PlacementError{
		Code:             ErrCodeNoEligibleBrainPeer,
		Message:          b.String(),
		RequestedHarness: wantHarness,
		TargetPeerID:     targetPeerID,
		PeerDiagnostics:  sortedDiags,
	}
}

type embeddingCandidate struct {
	peer       PeerCapability
	score      int
	isOnDemand bool
}

func compareEmbeddingCandidates(a, b embeddingCandidate) int {
	if a.isOnDemand != b.isOnDemand {
		if !a.isOnDemand {
			return -1
		}
		return 1
	}
	if a.score != b.score {
		if a.score > b.score {
			return -1
		}
		return 1
	}
	if a.peer.EmbeddingWarm != b.peer.EmbeddingWarm {
		if a.peer.EmbeddingWarm {
			return -1
		}
		return 1
	}
	if a.peer.IsLocal != b.peer.IsLocal {
		if a.peer.IsLocal {
			return -1
		}
		return 1
	}
	if a.peer.RTTMs != b.peer.RTTMs {
		if a.peer.RTTMs < b.peer.RTTMs {
			return -1
		}
		return 1
	}
	if a.peer.ActiveTasks != b.peer.ActiveTasks {
		if a.peer.ActiveTasks < b.peer.ActiveTasks {
			return -1
		}
		return 1
	}
	return strings.Compare(a.peer.PeerID, b.peer.PeerID)
}

func (r *Router) SelectEmbeddingPeers(peers []PeerCapability, model string) []PeerCapability {
	var cands []embeddingCandidate
	for _, p := range peers {
		if !p.Online || p.IsClientOnly() || !p.SupportsEmbeddingModel(model) {
			continue
		}
		score := r.scoreBrainPeer(p)
		if score <= 0 {
			continue
		}
		cands = append(cands, embeddingCandidate{
			peer:       p,
			score:      score,
			isOnDemand: p.EffectiveTier() == PriorityOnDemand,
		})
	}
	if len(cands) == 0 {
		return nil
	}
	slices.SortFunc(cands, compareEmbeddingCandidates)
	out := make([]PeerCapability, len(cands))
	for i, c := range cands {
		out[i] = c.peer
	}
	return out
}
