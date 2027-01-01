package execplane

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Router struct {
	BatteryPenalty int
	resMu          sync.Mutex
	reservations   map[string][]time.Time
	now            func() time.Time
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
	peer            *PeerCapability
	selectedHarness string
	harnessFallback bool
	score           int
	isOnDemand      bool
	isPreferred     bool
}

func matchesPreferredPeer(p PeerCapability, preferredPeerID string) bool {
	pref := strings.TrimSpace(preferredPeerID)
	if pref == "" {
		return false
	}
	return matchesPreferredPeerTrimmed(&p, pref, strings.EqualFold(pref, "local"))
}

func matchesPreferredPeerTrimmed(p *PeerCapability, pref string, prefIsLocal bool) bool {
	if pref == "" {
		return false
	}
	if prefIsLocal {
		return p.IsLocal || p.PeerID == "local" || strings.EqualFold(fastTrimASCII(p.PeerID), "local")
	}
	return p.PeerID == pref || fastTrimASCII(p.PeerID) == pref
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
func (r *Router) scoreBrainPeerWithTier(p *PeerCapability, effTier string) int {
	var score int
	if effTier == PriorityClientOnly {
		score = DefaultWeightClientOnly
	} else if p.PriorityWeight > 0 {
		if p.PriorityWeight > 1000 {
			score = 1000
		} else {
			score = p.PriorityWeight
		}
	} else {
		switch effTier {
		case PriorityPrimary:
			score = DefaultWeightPrimary
		case PriorityOnDemand:
			score = DefaultWeightOnDemand
		default:
			score = DefaultWeightStandard
		}
	}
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
	return evaluateBrainEligibilityOpt(p, fastTrimASCII(wantHarness), allowFallback, true)
}

func evaluateBrainEligibilityOpt(p PeerCapability, want string, allowFallback, needDiag bool) (eligible bool, selectedHarness string, isFallback bool, diag string) {
	return evaluateBrainEligibilityWithTier(&p, p.EffectiveTier(), want, allowFallback, needDiag)
}

func evaluateBrainEligibilityWithTier(p *PeerCapability, tier, want string, allowFallback, needDiag bool) (eligible bool, selectedHarness string, isFallback bool, diag string) {
	if !p.Online {
		if !needDiag {
			return false, "", false, ""
		}
		label := cmp.Or(fastTrimASCII(p.PeerID), p.DisplayName())
		return false, "", false, fmt.Sprintf("%s (%s): offline", label, tier)
	}
	if tier == PriorityClientOnly {
		if !needDiag {
			return false, "", false, ""
		}
		label := cmp.Or(fastTrimASCII(p.PeerID), p.DisplayName())
		return false, "", false, fmt.Sprintf("%s (client_only): client_only peer cannot execute brain tasks", label)
	}
	if !p.HasAgent {
		if !needDiag {
			return false, "", false, ""
		}
		label := cmp.Or(fastTrimASCII(p.PeerID), p.DisplayName())
		return false, "", false, fmt.Sprintf("%s (%s): agent execution disabled", label, tier)
	}
	if want != "" && !allowFallback {
		hc, found := p.FindHarness(want)
		if !found || !hc.Installed {
			if !needDiag {
				return false, "", false, ""
			}
			label := cmp.Or(fastTrimASCII(p.PeerID), p.DisplayName())
			return false, "", false, fmt.Sprintf("%s (%s): missing harness %q", label, tier, want)
		}
		if !isAuthReady(hc.AuthStatus) {
			if !needDiag {
				return false, "", false, ""
			}
			label := cmp.Or(fastTrimASCII(p.PeerID), p.DisplayName())
			st := cmp.Or(fastTrimASCII(hc.AuthStatus), "unknown")
			return false, "", false, fmt.Sprintf("%s (%s): harness %q auth is %q (requires ready)", label, tier, want, st)
		}
		return true, hc.Kind, false, ""
	}
	firstReady, ok := p.FirstReadyHarness()
	if !ok {
		if !needDiag {
			return false, "", false, ""
		}
		label := cmp.Or(fastTrimASCII(p.PeerID), p.DisplayName())
		if want != "" {
			return false, "", false, fmt.Sprintf("%s (%s): no ready harness available for fallback from %q", label, tier, want)
		}
		return false, "", false, fmt.Sprintf("%s (%s): no installed ready harness available", label, tier)
	}
	return true, firstReady, want != "" && !strings.EqualFold(firstReady, want), ""
}
func compareBrainCandidates(a, b brainCandidate) int {
	if a.isPreferred != b.isPreferred {
		if a.isPreferred {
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
		if c.isOnDemand && !c.isPreferred {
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
		return bestHigher, true, bestHigher.isOnDemand
	}
	if hasOnDemand {
		return bestOnDemand, true, true
	}
	return brainCandidate{}, false, false
}
func findTargetPeer(peers []PeerCapability, explicitDeviceID, preferredPeerID, targetWorkspaceID, taskKind string) (*PeerCapability, bool, error) {
	if dev := fastTrimASCII(explicitDeviceID); dev != "" {
		wantLocal := strings.EqualFold(dev, "local")
		for i := range peers {
			p := &peers[i]
			if wantLocal {
				if p.IsLocal || p.PeerID == "local" || strings.EqualFold(fastTrimASCII(p.PeerID), "local") {
					return p, true, nil
				}
				continue
			}
			if p.PeerID == dev || fastTrimASCII(p.PeerID) == dev {
				return p, true, nil
			}
		}
		return nil, true, &PlacementError{Code: ErrCodeTargetPeerNotFound, TargetPeerID: dev, Message: fmt.Sprintf("remote device %q not found", dev)}
	}
	pref := fastTrimASCII(preferredPeerID)
	prefIsLocal := pref != "" && strings.EqualFold(pref, "local")
	if wsID := fastTrimASCII(targetWorkspaceID); wsID != "" {
		firstIdx, firstOnlineIdx, localOnlineIdx, preferredOnlineIdx := -1, -1, -1, -1
		for i := range peers {
			if !peers[i].HasWorkspace(wsID) {
				continue
			}
			if firstIdx < 0 {
				firstIdx = i
			}
			if peers[i].Online {
				if pref != "" && preferredOnlineIdx < 0 && matchesPreferredPeerTrimmed(&peers[i], pref, prefIsLocal) {
					preferredOnlineIdx = i
				}
				if firstOnlineIdx < 0 {
					firstOnlineIdx = i
				}
				if peers[i].IsLocal && localOnlineIdx < 0 {
					localOnlineIdx = i
				}
			}
		}
		if preferredOnlineIdx >= 0 {
			return &peers[preferredOnlineIdx], false, nil
		}
		if localOnlineIdx >= 0 {
			return &peers[localOnlineIdx], false, nil
		}
		if firstOnlineIdx >= 0 {
			return &peers[firstOnlineIdx], false, nil
		}
		if firstIdx >= 0 {
			return &peers[firstIdx], false, nil
		}
	}
	if taskKind == TaskKindDesktop {
		if pref != "" {
			for i := range peers {
				if peers[i].Online && peers[i].HasDesktop && matchesPreferredPeerTrimmed(&peers[i], pref, prefIsLocal) {
					return &peers[i], false, nil
				}
			}
		}
		for i := range peers {
			if peers[i].IsLocal && peers[i].Online && peers[i].HasDesktop {
				return &peers[i], false, nil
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
	if req.ScatterMode && strings.TrimSpace(req.ExplicitDeviceID) == "" {
		return r.decideScatterPlacement(peers, req, wantHarness, taskKind)
	}
	target, explicitTarget, targetErr := findTargetPeer(peers, req.ExplicitDeviceID, req.PreferredPeerID, req.TargetWorkspaceID, taskKind)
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
		eligible, selected, isFB, _ := evaluateBrainEligibilityOpt(*target, wantHarness, allowFallback, false)
		if eligible {
			mode, score := zzPick(target.IsLocal, ModeLocalSamePeer, ModeRemoteSamePeer), r.scoreBrainPeer(*target)
			reason := formatSamePeerReason(target.PeerID, target.EffectiveTier(), score, selected, wantHarness, isFB)
			return PlacementDecision{Mode: mode, BrainPeerID: target.PeerID, BrainPeerName: target.DisplayName(), BrainIsLocal: target.IsLocal, HandsPeerID: target.PeerID, HandsPeerName: target.DisplayName(), HandsIsLocal: target.IsLocal, SelectedHarness: selected, HarnessFallback: isFB, EffectiveScore: score, Reason: reason}, nil, nil
		}
		splitMode, splitErr := chooseSplitMode(req, taskKind, *target)
		if splitErr != nil {
			_, _, _, targetDiag := evaluateBrainEligibilityOpt(*target, wantHarness, allowFallback, true)
			if pe, ok := splitErr.(*PlacementError); ok {
				pe.RequestedHarness = wantHarness
				zzIf(targetDiag != "", func() { pe.PeerDiagnostics = []string{targetDiag} })
			}
			return PlacementDecision{}, []string{targetDiag}, splitErr
		}
		var bestHigher, bestOnDemand brainCandidate
		hasHigher, hasOnDemand := false, false
		pref := strings.TrimSpace(req.PreferredPeerID)
		prefIsLocal := pref != "" && strings.EqualFold(pref, "local")
		for i := range peers {
			p := &peers[i]
			if p.PeerID == target.PeerID && p.IsLocal == target.IsLocal {
				continue
			}
			effTier := p.EffectiveTier()
			ok, sel, fb, _ := evaluateBrainEligibilityWithTier(p, effTier, wantHarness, allowFallback, false)
			if !ok {
				continue
			}
			c := brainCandidate{peer: p, selectedHarness: sel, harnessFallback: fb, score: r.scoreBrainPeerWithTier(p, effTier), isOnDemand: effTier == PriorityOnDemand, isPreferred: matchesPreferredPeerTrimmed(p, pref, prefIsLocal)}
			if c.isOnDemand && !c.isPreferred {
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
			best, found, usedOnDemand = bestHigher, true, bestHigher.isOnDemand
		} else if hasOnDemand {
			best, found, usedOnDemand = bestOnDemand, true, true
		}
		if !found {
			if deferDiags {
				return PlacementDecision{}, nil, &PlacementError{Code: ErrCodeNoEligibleBrainPeer, RequestedHarness: wantHarness, TargetPeerID: target.PeerID}
			}
			_, _, _, targetDiag := evaluateBrainEligibilityOpt(*target, wantHarness, allowFallback, true)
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
		reason := formatSplitReason(splitMode, target.PeerID, wantHarness, best, usedOnDemand, explicitTarget)
		return PlacementDecision{Mode: splitMode, BrainPeerID: best.peer.PeerID, BrainPeerName: best.peer.DisplayName(), BrainIsLocal: best.peer.IsLocal, HandsPeerID: target.PeerID, HandsPeerName: target.DisplayName(), HandsIsLocal: target.IsLocal, SelectedHarness: best.selectedHarness, HarnessFallback: best.harnessFallback, EffectiveScore: best.score, Reason: reason}, nil, nil
	}
	var bestHigher, bestOnDemand brainCandidate
	hasHigher, hasOnDemand := false, false
	pref := strings.TrimSpace(req.PreferredPeerID)
	prefIsLocal := pref != "" && strings.EqualFold(pref, "local")
	for i := range peers {
		p := &peers[i]
		if taskKind == TaskKindDesktop && !p.HasDesktop {
			continue
		}
		if taskKind == TaskKindShell && !p.HasShell {
			continue
		}
		effTier := p.EffectiveTier()
		ok, sel, fb, _ := evaluateBrainEligibilityWithTier(p, effTier, wantHarness, allowFallback, false)
		if !ok {
			continue
		}
		c := brainCandidate{peer: p, selectedHarness: sel, harnessFallback: fb, score: r.scoreBrainPeerWithTier(p, effTier), isOnDemand: effTier == PriorityOnDemand, isPreferred: matchesPreferredPeerTrimmed(p, pref, prefIsLocal)}
		if c.isOnDemand && !c.isPreferred {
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
		best, found, usedOnDemand = bestHigher, true, bestHigher.isOnDemand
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
	reason := formatPriorityReason(best, wantHarness, usedOnDemand)
	return PlacementDecision{Mode: mode, BrainPeerID: best.peer.PeerID, BrainPeerName: best.peer.DisplayName(), BrainIsLocal: best.peer.IsLocal, HandsPeerID: best.peer.PeerID, HandsPeerName: best.peer.DisplayName(), HandsIsLocal: best.peer.IsLocal, SelectedHarness: best.selectedHarness, HarnessFallback: best.harnessFallback, EffectiveScore: best.score, Reason: reason}, nil, nil
}

func appendQuotedString(b *strings.Builder, s string) {
	var scratch [64]byte
	b.Write(strconv.AppendQuote(scratch[:0], s))
}

func appendIntStr(b *strings.Builder, v int) {
	var scratch [24]byte
	b.Write(strconv.AppendInt(scratch[:0], int64(v), 10))
}

func formatSamePeerReason(peerID, tier string, score int, selected, wantHarness string, isFB bool) string {
	var b strings.Builder
	b.Grow(96 + len(peerID) + len(selected) + len(wantHarness))
	if isFB {
		b.WriteString("same-peer fallback execution on ")
	} else {
		b.WriteString("same-peer execution on ")
	}
	b.WriteString(peerID)
	b.WriteString(" (")
	b.WriteString(string(tier))
	b.WriteString(", score=")
	appendIntStr(&b, score)
	if isFB {
		b.WriteString(") using ready harness ")
		appendQuotedString(&b, selected)
		b.WriteString(" (requested ")
		appendQuotedString(&b, wantHarness)
		b.WriteString(" unavailable)")
	} else {
		b.WriteString(") with ready harness ")
		appendQuotedString(&b, selected)
	}
	return b.String()
}

func formatSplitReason(splitMode PlacementMode, targetPeerID, wantHarness string, best brainCandidate, usedOnDemand, explicitTarget bool) string {
	var b strings.Builder
	b.Grow(256 + len(targetPeerID) + len(wantHarness) + len(best.peer.PeerID) + len(best.selectedHarness))
	b.WriteString("brain-hands split (")
	b.WriteString(string(splitMode))
	b.WriteString("): target ")
	b.WriteString(targetPeerID)
	b.WriteString(" lacks ready harness ")
	appendQuotedString(&b, wantHarness)
	b.WriteString("; routed brain to ")
	b.WriteString(best.peer.PeerID)
	b.WriteString(" (")
	b.WriteString(string(best.peer.EffectiveTier()))
	b.WriteString(", score=")
	appendIntStr(&b, best.score)
	b.WriteString(", active=")
	appendIntStr(&b, best.peer.ActiveTasks)
	b.WriteString(", rtt=")
	appendIntStr(&b, best.peer.RTTMs)
	b.WriteString("ms)")
	if usedOnDemand {
		b.WriteString(" [on_demand fallback: no higher-tier brain peer eligible]")
	}
	if best.harnessFallback {
		b.WriteString(" [harness fallback: ")
		appendQuotedString(&b, wantHarness)
		b.WriteString(" -> ")
		appendQuotedString(&b, best.selectedHarness)
		b.WriteByte(']')
	}
	if best.isPreferred {
		b.WriteString(" [warm-host affinity]")
	}
	if explicitTarget {
		b.WriteString(" [explicit target]")
	}
	return b.String()
}

func formatPriorityReason(best brainCandidate, wantHarness string, usedOnDemand bool) string {
	var b strings.Builder
	b.Grow(240 + len(best.peer.PeerID) + len(best.selectedHarness) + len(wantHarness))
	b.WriteString("priority-weighted placement selected ")
	b.WriteString(best.peer.PeerID)
	b.WriteString(" (")
	b.WriteString(string(best.peer.EffectiveTier()))
	b.WriteString(", score=")
	appendIntStr(&b, best.score)
	b.WriteString(", active=")
	appendIntStr(&b, best.peer.ActiveTasks)
	b.WriteString(", rtt=")
	appendIntStr(&b, best.peer.RTTMs)
	b.WriteString("ms) with ready harness ")
	appendQuotedString(&b, best.selectedHarness)
	if usedOnDemand {
		b.WriteString(" [on_demand fallback: no higher-tier brain peer eligible]")
	}
	if best.harnessFallback {
		b.WriteString(" [harness fallback: ")
		appendQuotedString(&b, wantHarness)
		b.WriteString(" -> ")
		appendQuotedString(&b, best.selectedHarness)
		b.WriteByte(']')
	}
	if best.isPreferred {
		b.WriteString(" [warm-host affinity]")
	}
	return b.String()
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
	peer        PeerCapability
	score       int
	isOnDemand  bool
	isPreferred bool
	warm        bool
}

func compareModelHostCandidates(a, b embeddingCandidate) int {
	if a.isPreferred != b.isPreferred {
		if a.isPreferred {
			return -1
		}
		return 1
	}
	if a.isOnDemand != b.isOnDemand {
		if !a.isOnDemand {
			return -1
		}
		return 1
	}
	if a.peer.OnBattery != b.peer.OnBattery {
		if !a.peer.OnBattery {
			return -1
		}
		return 1
	}
	if a.peer.HasDiscreteGPU != b.peer.HasDiscreteGPU {
		if a.peer.HasDiscreteGPU {
			return -1
		}
		return 1
	}
	if a.peer.ComputeScore != b.peer.ComputeScore {
		if a.peer.ComputeScore > b.peer.ComputeScore {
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
	if a.warm != b.warm {
		if a.warm {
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

func peerMatchesHostTarget(p PeerCapability, target string) bool {
	want := strings.TrimSpace(target)
	if want == "" {
		return false
	}
	if strings.EqualFold(want, "local") {
		return p.IsLocal
	}
	return strings.EqualFold(strings.TrimSpace(p.PeerID), want) || strings.EqualFold(strings.TrimSpace(p.Name), want)
}

func (r *Router) SelectEmbeddingPeers(peers []PeerCapability, model string) []PeerCapability {
	return r.SelectEmbeddingPeersWithPref(peers, model, "", "")
}

func (r *Router) SelectEmbeddingPeersWithPref(peers []PeerCapability, model, preferredHost, ownerHostID string) []PeerCapability {
	var stackCands [8]embeddingCandidate
	cands := stackCands[:0]
	owner := strings.TrimSpace(ownerHostID)
	pref := strings.TrimSpace(preferredHost)
	for i := range peers {
		p := &peers[i]
		if !p.Online || p.IsClientOnly() {
			continue
		}
		if owner != "" {
			if !peerMatchesHostTarget(*p, owner) {
				continue
			}
			// Owner host of a loopback custom embedding service may serve even if
			// embeddingModels hasn't echoed the custom model name yet.
		} else if !p.SupportsEmbeddingModel(model) {
			continue
		}
		score := r.scoreBrainPeer(*p)
		if score <= 0 && owner == "" {
			continue
		}
		cands = append(cands, embeddingCandidate{
			peer:        *p,
			score:       score,
			isOnDemand:  p.EffectiveTier() == PriorityOnDemand,
			isPreferred: pref != "" && peerMatchesHostTarget(*p, pref),
			warm:        p.EmbeddingWarm,
		})
	}
	if len(cands) == 0 {
		return nil
	}
	slices.SortFunc(cands, compareModelHostCandidates)
	out := make([]PeerCapability, len(cands))
	for i := range cands {
		out[i] = cands[i].peer
	}
	return out
}

func (r *Router) SelectASRPeers(peers []PeerCapability, model, preferredHost, ownerHostID string) []PeerCapability {
	var stackCands [8]embeddingCandidate
	cands := stackCands[:0]
	owner := strings.TrimSpace(ownerHostID)
	pref := strings.TrimSpace(preferredHost)
	for i := range peers {
		p := &peers[i]
		if !p.Online || p.IsClientOnly() {
			continue
		}
		if owner != "" {
			if !peerMatchesHostTarget(*p, owner) {
				continue
			}
		} else if !p.SupportsASRModel(model) {
			continue
		}
		score := r.scoreBrainPeer(*p)
		if score <= 0 && owner == "" {
			continue
		}
		cands = append(cands, embeddingCandidate{
			peer:        *p,
			score:       score,
			isOnDemand:  p.EffectiveTier() == PriorityOnDemand,
			isPreferred: pref != "" && peerMatchesHostTarget(*p, pref),
			warm:        p.ASRWarm,
		})
	}
	if len(cands) == 0 {
		return nil
	}
	slices.SortFunc(cands, compareModelHostCandidates)
	out := make([]PeerCapability, len(cands))
	for i := range cands {
		out[i] = cands[i].peer
	}
	return out
}

// RecommendPrimaryModelHost selects the strongest online non-client-only host
// in the mesh to serve as the primary host for local ASR and vector models
// (preferring plugged-in, discrete-GPU, high-compute hosts).
func (r *Router) RecommendPrimaryModelHost(peers []PeerCapability) (PeerCapability, bool) {
	var stackCands [8]embeddingCandidate
	cands := stackCands[:0]
	for i := range peers {
		p := &peers[i]
		if !p.Online || p.IsClientOnly() {
			continue
		}
		score := r.scoreBrainPeer(*p)
		if score <= 0 {
			score = 1
		}
		cands = append(cands, embeddingCandidate{
			peer:       *p,
			score:      score,
			isOnDemand: p.EffectiveTier() == PriorityOnDemand,
			warm:       p.EmbeddingWarm || p.ASRWarm,
		})
	}
	if len(cands) == 0 {
		return PeerCapability{}, false
	}
	slices.SortFunc(cands, compareModelHostCandidates)
	return cands[0].peer, true
}

type scatterCandidate struct {
	peer            *PeerCapability
	selectedHarness string
	harnessFallback bool
	effectiveActive int
	slotCap         int
	unfilled        bool
	headroom        float64
}

func normalizeAllowedPeers(raw []string) ([]string, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func peerMatchesAllowedList(p *PeerCapability, allowed []string) bool {
	for _, entry := range allowed {
		if matchesPreferredPeerTrimmed(p, entry, strings.EqualFold(entry, "local")) {
			return true
		}
	}
	return false
}

func scatterHeadroomScore(p *PeerCapability, effectiveActive int) float64 {
	cores := float64(p.CPUCores)
	if cores <= 0 {
		cores = 4.0
	}
	loadRatio := 0.0
	if p.Load1m > 0 {
		loadRatio = p.Load1m / cores
	}
	return cores / (float64(effectiveActive+1) * (1.0 + loadRatio))
}

func compareScatterCandidates(a, b scatterCandidate) int {
	if a.unfilled != b.unfilled {
		if a.unfilled {
			return -1
		}
		return 1
	}
	if a.peer.OnBattery != b.peer.OnBattery {
		if !a.peer.OnBattery {
			return -1
		}
		return 1
	}
	const eps = 1e-9
	if diff := a.headroom - b.headroom; math.Abs(diff) > eps {
		if diff > 0 {
			return -1
		}
		return 1
	}
	if a.effectiveActive != b.effectiveActive {
		if a.effectiveActive < b.effectiveActive {
			return -1
		}
		return 1
	}
	if a.peer.ComputeScore != b.peer.ComputeScore {
		if a.peer.ComputeScore > b.peer.ComputeScore {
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

func (r *Router) decideScatterPlacement(peers []PeerCapability, req PlacementRequest, wantHarness, taskKind string) (PlacementDecision, error) {
	allowed, hasAllowed := normalizeAllowedPeers(req.AllowedPeers)
	tryFallback := req.AllowHarnessFallback && wantHarness != ""
	decision, diags, err := r.decideScatterPass(peers, req, wantHarness, taskKind, allowed, hasAllowed, false, tryFallback)
	if err == nil {
		return decision, nil
	}
	if pe, ok := err.(*PlacementError); ok && pe.Code == ErrCodeNoEligibleBrainPeer && tryFallback {
		fbDecision, _, fbErr := r.decideScatterPass(peers, req, wantHarness, taskKind, allowed, hasAllowed, true, false)
		if fbErr == nil {
			return fbDecision, nil
		}
		if fbPE, ok := fbErr.(*PlacementError); ok {
			if len(diags) == 0 {
				_, diags, _ = r.decideScatterPass(peers, req, wantHarness, taskKind, allowed, hasAllowed, false, false)
			}
			if len(diags) > 0 {
				fbPE.PeerDiagnostics = diags
				return PlacementDecision{}, fbPE
			}
		}
		return PlacementDecision{}, fbErr
	}
	return PlacementDecision{}, err
}

func (r *Router) decideScatterPass(peers []PeerCapability, req PlacementRequest, wantHarness, taskKind string, allowed []string, hasAllowed, allowFallback, deferDiags bool) (PlacementDecision, []string, error) {
	var best scatterCandidate
	found := false
	for i := range peers {
		p := &peers[i]
		if taskKind == TaskKindDesktop && !p.HasDesktop {
			continue
		}
		if taskKind == TaskKindShell && !p.HasShell {
			continue
		}
		if hasAllowed && !peerMatchesAllowedList(p, allowed) {
			continue
		}
		if !p.MatchesRequiredCapabilities(req.RequiredCapabilities) {
			continue
		}
		effTier := p.EffectiveTier()
		ok, sel, fb, _ := evaluateBrainEligibilityWithTier(p, effTier, wantHarness, allowFallback, false)
		if !ok {
			continue
		}
		effActive := p.ActiveTasks + r.reservedForPeer(p)
		if effActive < 0 {
			effActive = 0
		}
		slotCap := p.EffectiveSlotCap()
		c := scatterCandidate{
			peer:            p,
			selectedHarness: sel,
			harnessFallback: fb,
			effectiveActive: effActive,
			slotCap:         slotCap,
			unfilled:        effActive < slotCap,
			headroom:        scatterHeadroomScore(p, effActive),
		}
		if !found || compareScatterCandidates(c, best) < 0 {
			best = c
			found = true
		}
	}
	if !found {
		if deferDiags {
			return PlacementDecision{}, nil, &PlacementError{Code: ErrCodeNoEligibleBrainPeer, RequestedHarness: wantHarness}
		}
		diags := make([]string, 0, len(peers))
		for i := range peers {
			p := &peers[i]
			label := cmp.Or(fastTrimASCII(p.PeerID), p.DisplayName())
			effTier := p.EffectiveTier()
			if hasAllowed && !peerMatchesAllowedList(p, allowed) {
				diags = append(diags, fmt.Sprintf("%s (%s): excluded by allowedPeers filter", label, effTier))
				continue
			}
			if !p.MatchesRequiredCapabilities(req.RequiredCapabilities) {
				diags = append(diags, fmt.Sprintf("%s (%s): missing required capabilities %v", label, effTier, req.RequiredCapabilities))
				continue
			}
			ok, _, _, d := evaluateBrainEligibilityOpt(*p, wantHarness, allowFallback, true)
			if !ok {
				if d != "" {
					diags = append(diags, d)
				}
				continue
			}
			if taskKind == TaskKindDesktop && !p.HasDesktop {
				diags = append(diags, fmt.Sprintf("%s (%s): desktop permission disabled", label, effTier))
				continue
			}
			if taskKind == TaskKindShell && !p.HasShell {
				diags = append(diags, fmt.Sprintf("%s (%s): shell execution disabled", label, effTier))
				continue
			}
		}
		return PlacementDecision{}, diags, buildNoScatterEligibleError(wantHarness, req.RequiredCapabilities, hasAllowed, allowed, diags)
	}
	mode := ModeRemoteSamePeer
	if best.peer.IsLocal {
		mode = ModeLocalSamePeer
	}
	reason := formatScatterReason(best, wantHarness)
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
		EffectiveScore:  int(math.Round(best.headroom * 10)),
		Reason:          reason,
	}, nil, nil
}

func formatScatterReason(best scatterCandidate, wantHarness string) string {
	var b strings.Builder
	b.Grow(192 + len(best.peer.PeerID) + len(best.selectedHarness) + len(wantHarness))
	b.WriteString("scatter_least_loaded selected ")
	b.WriteString(best.peer.PeerID)
	fmt.Fprintf(&b, " (active=%d/%d, headroom=%.2f, load1m=%.2f, battery=%t, rtt=%dms) with ready harness ",
		best.effectiveActive, best.slotCap, best.headroom, best.peer.Load1m, best.peer.OnBattery, best.peer.RTTMs)
	appendQuotedString(&b, best.selectedHarness)
	if best.harnessFallback {
		b.WriteString(" [harness fallback: ")
		appendQuotedString(&b, wantHarness)
		b.WriteString(" -> ")
		appendQuotedString(&b, best.selectedHarness)
		b.WriteByte(']')
	}
	return b.String()
}

func buildNoScatterEligibleError(wantHarness string, reqCaps []string, hasAllowed bool, allowed, diags []string) *PlacementError {
	sortedDiags := append([]string(nil), diags...)
	slices.Sort(sortedDiags)
	var b strings.Builder
	b.WriteString("no eligible scatter peer found")
	if wantHarness != "" {
		fmt.Fprintf(&b, " for harness %q", wantHarness)
	}
	if len(reqCaps) > 0 {
		fmt.Fprintf(&b, " matching requiredCapabilities=%v", reqCaps)
	}
	if hasAllowed {
		fmt.Fprintf(&b, " within allowedPeers=%v", allowed)
	}
	if len(sortedDiags) > 0 {
		b.WriteString(": ")
		b.WriteString(strings.Join(sortedDiags, "; "))
	}
	return &PlacementError{
		Code:             ErrCodeNoEligibleBrainPeer,
		Message:          b.String(),
		RequestedHarness: wantHarness,
		PeerDiagnostics:  sortedDiags,
	}
}
