package execplane

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

type Router struct {
	BatteryPenalty int
}

func NewRouter() *Router { return &Router{BatteryPenalty: DefaultBatteryPenalty} }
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
		score = max(score, 1)
	}
	return score
}
func evaluateBrainEligibility(p PeerCapability, wantHarness string, allowFallback bool) (eligible bool, selectedHarness string, isFallback bool, diag string) {
	return evaluateBrainEligibilityOpt(p, wantHarness, allowFallback, true)
}

func evaluateBrainEligibilityOpt(p PeerCapability, wantHarness string, allowFallback, needDiag bool) (eligible bool, selectedHarness string, isFallback bool, diag string) {
	if !p.Online {
		if !needDiag {
			return false, "", false, ""
		}
		tier, label := p.EffectiveTier(), cmp.Or(strings.TrimSpace(p.PeerID), p.DisplayName())
		return false, "", false, fmt.Sprintf("%s (%s): offline", label, tier)
	}
	if p.IsClientOnly() {
		if !needDiag {
			return false, "", false, ""
		}
		label := cmp.Or(strings.TrimSpace(p.PeerID), p.DisplayName())
		return false, "", false, fmt.Sprintf("%s (client_only): client_only peer cannot execute brain tasks", label)
	}
	if !p.HasAgent {
		if !needDiag {
			return false, "", false, ""
		}
		tier, label := p.EffectiveTier(), cmp.Or(strings.TrimSpace(p.PeerID), p.DisplayName())
		return false, "", false, fmt.Sprintf("%s (%s): agent execution disabled", label, tier)
	}
	want := strings.TrimSpace(wantHarness)
	if want != "" && !allowFallback {
		hc, found := p.FindHarness(want)
		if !found || !hc.Installed {
			if !needDiag {
				return false, "", false, ""
			}
			tier, label := p.EffectiveTier(), cmp.Or(strings.TrimSpace(p.PeerID), p.DisplayName())
			return false, "", false, fmt.Sprintf("%s (%s): missing harness %q", label, tier, want)
		}
		if !isAuthReady(hc.AuthStatus) {
			if !needDiag {
				return false, "", false, ""
			}
			tier, label := p.EffectiveTier(), cmp.Or(strings.TrimSpace(p.PeerID), p.DisplayName())
			st := cmp.Or(strings.TrimSpace(hc.AuthStatus), "unknown")
			return false, "", false, fmt.Sprintf("%s (%s): harness %q auth is %q (requires ready)", label, tier, want, st)
		}
		return true, hc.Kind, false, ""
	}
	firstReady, ok := p.FirstReadyHarness()
	if !ok {
		if !needDiag {
			return false, "", false, ""
		}
		tier, label := p.EffectiveTier(), cmp.Or(strings.TrimSpace(p.PeerID), p.DisplayName())
		if want != "" {
			return false, "", false, fmt.Sprintf("%s (%s): no ready harness available for fallback from %q", label, tier, want)
		}
		return false, "", false, fmt.Sprintf("%s (%s): no installed ready harness available", label, tier)
	}
	return true, firstReady, want != "" && !strings.EqualFold(firstReady, want), ""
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
	var bestHigher, bestOnDemand brainCandidate
	hasHigher, hasOnDemand := false, false
	for i := range cands {
		c := cands[i]
		if c.isOnDemand {
			if !hasOnDemand || compareBrainCandidates(c, bestOnDemand) < 0 {
				bestOnDemand = c
				hasOnDemand = true
			}
		} else {
			if !hasHigher || compareBrainCandidates(c, bestHigher) < 0 {
				bestHigher = c
				hasHigher = true
			}
		}
	}
	if hasHigher {
		return bestHigher, true, false
	}
	if hasOnDemand {
		return bestOnDemand, true, true
	}
	return brainCandidate{}, false, false
}
func findTargetPeer(peers []PeerCapability, explicitDeviceID, targetWorkspaceID, taskKind string) (*PeerCapability, bool, error) {
	if dev := strings.TrimSpace(explicitDeviceID); dev != "" {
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
		return nil, true, &PlacementError{Code: ErrCodeTargetPeerNotFound, TargetPeerID: dev, Message: fmt.Sprintf("remote device %q not found", dev)}
	}
	if wsID := strings.TrimSpace(targetWorkspaceID); wsID != "" {
		firstIdx, firstOnlineIdx, localOnlineIdx := -1, -1, -1
		for i := range peers {
			if !peers[i].HasWorkspace(wsID) {
				continue
			}
			if firstIdx < 0 {
				firstIdx = i
			}
			if peers[i].Online {
				if firstOnlineIdx < 0 {
					firstOnlineIdx = i
				}
				if peers[i].IsLocal && localOnlineIdx < 0 {
					localOnlineIdx = i
				}
			}
		}
		if localOnlineIdx >= 0 {
			cp := peers[localOnlineIdx]
			return &cp, false, nil
		}
		if firstOnlineIdx >= 0 {
			cp := peers[firstOnlineIdx]
			return &cp, false, nil
		}
		if firstIdx >= 0 {
			cp := peers[firstIdx]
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
			return "", &PlacementError{Code: ErrCodeTargetHandsDenied, TargetPeerID: target.PeerID, Message: fmt.Sprintf("remote device %q does not have desktop permission enabled", target.PeerID)}
		}
		return ModeSplitRemoteTools, nil
	}
	if target.IsClientOnly() {
		return "", &PlacementError{Code: ErrCodeTargetHandsDenied, TargetPeerID: target.PeerID, Message: fmt.Sprintf("device %q has priorityTier %q and cannot execute agent or shell tasks", target.PeerID, PriorityClientOnly)}
	}
	if req.ProjectGitSynced && !req.RequireTargetEnv && taskKind != TaskKindShell {
		return ModeSplitGitSync, nil
	}
	if !target.HasShell {
		return "", &PlacementError{Code: ErrCodeTargetHandsDenied, TargetPeerID: target.PeerID, Message: fmt.Sprintf("remote device %q does not have \"Run Agents\" permission enabled and lacks remote shell access for split execution", target.PeerID)}
	}
	return ModeSplitRemoteShell, nil
}
func (r *Router) DecidePlacement(peers []PeerCapability, req PlacementRequest) (PlacementDecision, error) {
	wantHarness, taskKind := strings.TrimSpace(req.RequestedHarness), normalizeTaskKind(req.TaskKind)
	target, explicitTarget, targetErr := findTargetPeer(peers, req.ExplicitDeviceID, req.TargetWorkspaceID, taskKind)
	if targetErr != nil {
		if pe, ok := targetErr.(*PlacementError); ok {
			pe.RequestedHarness = wantHarness
		}
		return PlacementDecision{}, targetErr
	}
	if target != nil && !target.Online {
		return PlacementDecision{}, &PlacementError{Code: ErrCodeTargetPeerOffline, TargetPeerID: target.PeerID, RequestedHarness: wantHarness, Message: fmt.Sprintf("remote device %q is offline", target.PeerID)}
	}
	tryFallback := req.AllowHarnessFallback && wantHarness != ""
	decision, primaryDiags, err := r.decidePass(peers, req, wantHarness, taskKind, target, explicitTarget, false, tryFallback)
	if err == nil {
		return decision, nil
	}
	var pe *PlacementError
	if pe, _ = err.(*PlacementError); pe != nil && pe.Code == ErrCodeNoEligibleBrainPeer && tryFallback {
		fbDecision, _, fbErr := r.decidePass(peers, req, wantHarness, taskKind, target, explicitTarget, true, false)
		if fbErr == nil {
			return fbDecision, nil
		}
		if fbPE, ok := fbErr.(*PlacementError); ok {
			if len(primaryDiags) == 0 {
				_, primaryDiags, _ = r.decidePass(peers, req, wantHarness, taskKind, target, explicitTarget, false, false)
			}
			if len(primaryDiags) > 0 {
				fbPE.PeerDiagnostics = primaryDiags
				return PlacementDecision{}, fbPE
			}
		}
		return PlacementDecision{}, fbErr
	}
	return PlacementDecision{}, err
}
func (r *Router) decidePass(peers []PeerCapability, req PlacementRequest, wantHarness, taskKind string, target *PeerCapability, explicitTarget, allowFallback, deferDiags bool) (PlacementDecision, []string, error) {
	if target != nil {
		if taskKind == TaskKindDesktop && !target.HasDesktop {
			return PlacementDecision{}, nil, &PlacementError{Code: ErrCodeTargetHandsDenied, TargetPeerID: target.PeerID, RequestedHarness: wantHarness, Message: fmt.Sprintf("device %q does not have desktop permission enabled", target.PeerID)}
		}
		if taskKind == TaskKindShell {
			if target.IsClientOnly() {
				return PlacementDecision{}, nil, &PlacementError{Code: ErrCodeTargetHandsDenied, TargetPeerID: target.PeerID, RequestedHarness: wantHarness, Message: fmt.Sprintf("device %q has priorityTier %q and cannot execute agent or shell tasks", target.PeerID, PriorityClientOnly)}
			}
			if !target.HasShell {
				return PlacementDecision{}, nil, &PlacementError{Code: ErrCodeTargetHandsDenied, TargetPeerID: target.PeerID, RequestedHarness: wantHarness, Message: fmt.Sprintf("device %q does not have shell execution permission enabled", target.PeerID)}
			}
		}
		eligible, selected, isFB, targetDiag := evaluateBrainEligibility(*target, wantHarness, allowFallback)
		if eligible {
			mode, score := zzPick(target.IsLocal, ModeLocalSamePeer, ModeRemoteSamePeer), r.scoreBrainPeer(*target)
			reason := fmt.Sprintf("same-peer execution on %s (%s, score=%d) with ready harness %q", target.PeerID, target.EffectiveTier(), score, selected)
			if isFB {
				reason = fmt.Sprintf("same-peer fallback execution on %s (%s, score=%d) using ready harness %q (requested %q unavailable)", target.PeerID, target.EffectiveTier(), score, selected, wantHarness)
			}
			return PlacementDecision{Mode: mode, BrainPeerID: target.PeerID, BrainPeerName: target.DisplayName(), BrainIsLocal: target.IsLocal, HandsPeerID: target.PeerID, HandsPeerName: target.DisplayName(), HandsIsLocal: target.IsLocal, SelectedHarness: selected, HarnessFallback: isFB, EffectiveScore: score, Reason: reason}, nil, nil
		}
		splitMode, splitErr := chooseSplitMode(req, taskKind, *target)
		if splitErr != nil {
			if pe, ok := splitErr.(*PlacementError); ok {
				pe.RequestedHarness = wantHarness
				zzIf(targetDiag != "", func() { pe.PeerDiagnostics = []string{targetDiag} })
			}
			return PlacementDecision{}, []string{targetDiag}, splitErr
		}
		var bestHigher, bestOnDemand brainCandidate
		hasHigher, hasOnDemand := false, false
		for i := range peers {
			p := &peers[i]
			if p.PeerID == target.PeerID && p.IsLocal == target.IsLocal {
				continue
			}
			ok, sel, fb, _ := evaluateBrainEligibilityOpt(*p, wantHarness, allowFallback, false)
			if !ok {
				continue
			}
			c := brainCandidate{peer: *p, selectedHarness: sel, harnessFallback: fb, score: r.scoreBrainPeer(*p), isOnDemand: p.EffectiveTier() == PriorityOnDemand}
			if c.isOnDemand {
				if !hasOnDemand || compareBrainCandidates(c, bestOnDemand) < 0 {
					bestOnDemand, hasOnDemand = c, true
				}
			} else if !hasHigher || compareBrainCandidates(c, bestHigher) < 0 {
				bestHigher, hasHigher = c, true
			}
		}
		var best brainCandidate
		found, usedOnDemand := false, false
		if hasHigher {
			best, found = bestHigher, true
		} else if hasOnDemand {
			best, found, usedOnDemand = bestOnDemand, true, true
		}
		if !found {
			if deferDiags {
				return PlacementDecision{}, nil, &PlacementError{Code: ErrCodeNoEligibleBrainPeer, RequestedHarness: wantHarness, TargetPeerID: target.PeerID}
			}
			diags := make([]string, 0, len(peers))
			for i := range peers {
				p := &peers[i]
				if p.PeerID == target.PeerID && p.IsLocal == target.IsLocal {
					if targetDiag != "" {
						diags = append(diags, targetDiag)
					}
					continue
				}
				if _, _, _, d := evaluateBrainEligibilityOpt(*p, wantHarness, allowFallback, true); d != "" {
					diags = append(diags, d)
				}
			}
			return PlacementDecision{}, diags, buildNoEligibleBrainError(wantHarness, target.PeerID, diags)
		}
		reason := fmt.Sprintf("brain-hands split (%s): target %s lacks ready harness %q; routed brain to %s (%s, score=%d, active=%d, rtt=%dms)", splitMode, target.PeerID, wantHarness, best.peer.PeerID, best.peer.EffectiveTier(), best.score, best.peer.ActiveTasks, best.peer.RTTMs)
		if usedOnDemand {
			reason += " [on_demand fallback: no higher-tier brain peer eligible]"
		}
		if best.harnessFallback {
			reason += fmt.Sprintf(" [harness fallback: %q -> %q]", wantHarness, best.selectedHarness)
		}
		if explicitTarget {
			reason += " [explicit target]"
		}
		return PlacementDecision{Mode: splitMode, BrainPeerID: best.peer.PeerID, BrainPeerName: best.peer.DisplayName(), BrainIsLocal: best.peer.IsLocal, HandsPeerID: target.PeerID, HandsPeerName: target.DisplayName(), HandsIsLocal: target.IsLocal, SelectedHarness: best.selectedHarness, HarnessFallback: best.harnessFallback, EffectiveScore: best.score, Reason: reason}, nil, nil
	}
	var bestHigher, bestOnDemand brainCandidate
	hasHigher, hasOnDemand := false, false
	for i := range peers {
		p := &peers[i]
		if taskKind == TaskKindDesktop && !p.HasDesktop {
			continue
		}
		if taskKind == TaskKindShell && !p.HasShell {
			continue
		}
		ok, sel, fb, _ := evaluateBrainEligibilityOpt(*p, wantHarness, allowFallback, false)
		if !ok {
			continue
		}
		c := brainCandidate{peer: *p, selectedHarness: sel, harnessFallback: fb, score: r.scoreBrainPeer(*p), isOnDemand: p.EffectiveTier() == PriorityOnDemand}
		if c.isOnDemand {
			if !hasOnDemand || compareBrainCandidates(c, bestOnDemand) < 0 {
				bestOnDemand, hasOnDemand = c, true
			}
		} else if !hasHigher || compareBrainCandidates(c, bestHigher) < 0 {
			bestHigher, hasHigher = c, true
		}
	}
	var best brainCandidate
	found, usedOnDemand := false, false
	if hasHigher {
		best, found = bestHigher, true
	} else if hasOnDemand {
		best, found, usedOnDemand = bestOnDemand, true, true
	}
	if !found {
		if deferDiags {
			return PlacementDecision{}, nil, &PlacementError{Code: ErrCodeNoEligibleBrainPeer, RequestedHarness: wantHarness}
		}
		diags := make([]string, 0, len(peers))
		for i := range peers {
			p := &peers[i]
			ok, _, _, d := evaluateBrainEligibilityOpt(*p, wantHarness, allowFallback, true)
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
		}
		return PlacementDecision{}, diags, buildNoEligibleBrainError(wantHarness, "", diags)
	}
	mode := ModeRemoteSamePeer
	if best.peer.IsLocal {
		mode = ModeLocalSamePeer
	}
	reason := fmt.Sprintf("priority-weighted placement selected %s (%s, score=%d, active=%d, rtt=%dms) with ready harness %q", best.peer.PeerID, best.peer.EffectiveTier(), best.score, best.peer.ActiveTasks, best.peer.RTTMs, best.selectedHarness)
	if usedOnDemand {
		reason += " [on_demand fallback: no higher-tier brain peer eligible]"
	}
	if best.harnessFallback {
		reason += fmt.Sprintf(" [harness fallback: %q -> %q]", wantHarness, best.selectedHarness)
	}
	return PlacementDecision{Mode: mode, BrainPeerID: best.peer.PeerID, BrainPeerName: best.peer.DisplayName(), BrainIsLocal: best.peer.IsLocal, HandsPeerID: best.peer.PeerID, HandsPeerName: best.peer.DisplayName(), HandsIsLocal: best.peer.IsLocal, SelectedHarness: best.selectedHarness, HarnessFallback: best.harnessFallback, EffectiveScore: best.score, Reason: reason}, nil, nil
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
	return &PlacementError{Code: ErrCodeNoEligibleBrainPeer, Message: b.String(), RequestedHarness: wantHarness, TargetPeerID: targetPeerID, PeerDiagnostics: sortedDiags}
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
		cands = append(cands, embeddingCandidate{peer: p, score: score, isOnDemand: p.EffectiveTier() == PriorityOnDemand})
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
