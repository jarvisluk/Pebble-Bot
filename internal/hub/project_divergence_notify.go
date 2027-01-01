package hub

import (
	"bot-hub/internal/project"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"
)

const projectDivergenceInspectTimeout = 15 * time.Second

// ProjectDivergedEvent is broadcast when a project's mirror detects a new or
// updated branch divergence state across nodes or upstream.
type ProjectDivergedEvent struct {
	ProjectID     string   `json:"projectId"`
	ProjectName   string   `json:"projectName"`
	Branches      []string `json:"branches"`
	DivergedPeers []string `json:"divergedPeers,omitempty"`
	Fingerprint   string   `json:"fingerprint"`
	DetectedAt    string   `json:"detectedAt"`
}

// isIgnoredDivergenceBranch reports automated bot branches that should not
// trigger user-facing divergence push notifications.
func isIgnoredDivergenceBranch(branch string) bool {
	b := strings.TrimSpace(branch)
	return b == "update-manifest" || strings.HasPrefix(b, "release-pr/")
}

func isBranchOnUpstream(upstream *project.UpstreamMirrorState, branch string) bool {
	if upstream == nil {
		return false
	}
	for _, ref := range upstream.Branches {
		if strings.TrimSpace(ref.Name) == branch {
			return true
		}
	}
	return false
}

func isBranchMergedIntoBaseline(comp project.BranchComparison, hasComp bool) bool {
	if !hasComp || len(comp.Nodes) == 0 {
		return false
	}
	sawBehind := false
	for _, n := range comp.Nodes {
		if n.Ahead > 0 {
			return false
		}
		if n.Behind > 0 {
			sawBehind = true
		}
	}
	return sawBehind
}

// buildProjectDivergenceSnapshot computes a deterministic state fingerprint for
// all alertable diverged branches of a project mirror. Automated bot branches
// (update-manifest, release-pr/*), branches already merged into baseline
// (ahead == 0 with behind > 0), and non-default branches absent from a
// populated upstream mirror are excluded. The fingerprint hashes only projectID
// and sorted branch names so volatile BaselineSHA and per-node tip SHAs do not
// defeat the 24h push deduplication window.
func buildProjectDivergenceSnapshot(st *project.MirrorStatus) (branches []string, divergedPeers []string, fingerprint string) {
	if st == nil || !st.Exists || len(st.DivergedBranches) == 0 {
		return nil, nil, ""
	}
	defaultBranch := strings.TrimSpace(st.DefaultBranch)
	if defaultBranch == "" {
		defaultBranch = "main"
	}
	hasUpstream := st.Upstream != nil && len(st.Upstream.Branches) > 0

	compByBranch := make(map[string]project.BranchComparison, len(st.Comparisons))
	for _, c := range st.Comparisons {
		if b := strings.TrimSpace(c.Branch); b != "" {
			compByBranch[b] = c
		}
	}

	branchSet := make(map[string]struct{}, len(st.DivergedBranches))
	for _, raw := range st.DivergedBranches {
		b := strings.TrimSpace(raw)
		if b == "" {
			continue
		}
		if isIgnoredDivergenceBranch(b) {
			continue
		}
		comp, hasComp := compByBranch[b]
		if b != defaultBranch {
			if hasUpstream && !isBranchOnUpstream(st.Upstream, b) {
				continue
			}
			if isBranchMergedIntoBaseline(comp, hasComp) {
				continue
			}
		}
		branchSet[b] = struct{}{}
	}
	if len(branchSet) == 0 {
		return nil, nil, ""
	}
	branches = make([]string, 0, len(branchSet))
	for b := range branchSet {
		branches = append(branches, b)
	}
	slices.Sort(branches)

	peerSet := make(map[string]struct{})
	hasher := sha256.New()
	_, _ = hasher.Write([]byte(strings.TrimSpace(st.ProjectID)))
	_, _ = hasher.Write([]byte{0})

	for _, b := range branches {
		_, _ = hasher.Write([]byte(b))
		_, _ = hasher.Write([]byte{0})
		comp, ok := compByBranch[b]
		if !ok {
			continue
		}
		for _, p := range comp.DivergedPeers {
			if clean := strings.TrimSpace(p); clean != "" {
				peerSet[clean] = struct{}{}
			}
		}
	}

	if len(peerSet) > 0 {
		divergedPeers = make([]string, 0, len(peerSet))
		for p := range peerSet {
			divergedPeers = append(divergedPeers, p)
		}
		slices.Sort(divergedPeers)
	}

	sum := hasher.Sum(nil)
	return branches, divergedPeers, hex.EncodeToString(sum[:8])
}

// evaluateProjectDivergence updates the per-project divergence fingerprint and
// broadcasts a project_diverged event only when a new or changed divergence
// state is observed. Resolved divergence clears the cached fingerprint so any
// subsequent divergence alerts again.
func (h *Hub) evaluateProjectDivergence(proj project.ProjectConfig, st *project.MirrorStatus) bool {
	if h == nil || h.isClosed() {
		return false
	}
	projectID := strings.TrimSpace(proj.ID)
	if projectID == "" && st != nil {
		projectID = strings.TrimSpace(st.ProjectID)
	}
	if projectID == "" {
		return false
	}

	branches, peers, fp := buildProjectDivergenceSnapshot(st)
	projectName := cmp.Or(strings.TrimSpace(proj.Name), projectID)
	detectedAt := time.Now().UTC().Format(time.RFC3339)

	h.projectsMu.Lock()
	if fp == "" {
		_, had := h.projectDivergenceFingerprints[projectID]
		delete(h.projectDivergenceFingerprints, projectID)
		delete(h.projectDivergenceStates, projectID)
		h.projectsMu.Unlock()
		if had {
			h.SyncSystemAlerts()
		}
		return false
	}
	if h.projectDivergenceFingerprints == nil {
		h.projectDivergenceFingerprints = make(map[string]string)
	}
	if h.projectDivergenceStates == nil {
		h.projectDivergenceStates = make(map[string]ProjectDivergedEvent)
	}
	evtPayload := ProjectDivergedEvent{
		ProjectID:     projectID,
		ProjectName:   projectName,
		Branches:      branches,
		DivergedPeers: peers,
		Fingerprint:   fp,
		DetectedAt:    detectedAt,
	}
	if h.projectDivergenceFingerprints[projectID] == fp {
		h.projectDivergenceStates[projectID] = evtPayload
		h.projectsMu.Unlock()
		return false
	}
	h.projectDivergenceFingerprints[projectID] = fp
	h.projectDivergenceStates[projectID] = evtPayload
	h.projectsMu.Unlock()

	h.broadcast(Event{
		Type:    "project_diverged",
		Payload: evtPayload,
	})
	h.SyncSystemAlerts()
	return true
}

func (h *Hub) checkProjectDivergenceAsync(proj project.ProjectConfig) {
	if h == nil || h.isClosed() || h.mirrors == nil || strings.TrimSpace(proj.ID) == "" {
		return
	}
	baseCtx := h.bgCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	h.bgWG.Add(1)
	go func() {
		defer h.bgWG.Done()
		if h.isClosed() {
			return
		}
		ctx, cancel := context.WithTimeout(baseCtx, projectDivergenceInspectTimeout)
		defer cancel()
		st, err := h.inspectProjectMirror(ctx, proj)
		if err != nil || st == nil {
			return
		}
		h.evaluateProjectDivergence(proj, st)
	}()
}
