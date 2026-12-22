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

// buildProjectDivergenceSnapshot computes a deterministic state fingerprint for
// all currently diverged branches of a project mirror. When no branches are
// diverged, it returns an empty fingerprint.
func buildProjectDivergenceSnapshot(st *project.MirrorStatus) (branches []string, divergedPeers []string, fingerprint string) {
	if st == nil || !st.Exists || len(st.DivergedBranches) == 0 {
		return nil, nil, ""
	}
	branchSet := make(map[string]struct{}, len(st.DivergedBranches))
	for _, raw := range st.DivergedBranches {
		if b := strings.TrimSpace(raw); b != "" {
			branchSet[b] = struct{}{}
		}
	}
	if len(branchSet) == 0 {
		return nil, nil, ""
	}
	branches = make([]string, 0, len(branchSet))
	for b := range branchSet {
		branches = append(branches, b)
	}
	slices.Sort(branches)

	compByBranch := make(map[string]project.BranchComparison, len(st.Comparisons))
	for _, c := range st.Comparisons {
		if b := strings.TrimSpace(c.Branch); b != "" {
			compByBranch[b] = c
		}
	}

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
		_, _ = hasher.Write([]byte(strings.TrimSpace(comp.BaselineName)))
		_, _ = hasher.Write([]byte{':'})
		_, _ = hasher.Write([]byte(strings.TrimSpace(comp.BaselineSHA)))
		_, _ = hasher.Write([]byte{0})

		for _, p := range comp.DivergedPeers {
			if clean := strings.TrimSpace(p); clean != "" {
				peerSet[clean] = struct{}{}
			}
		}

		nodeTips := make([]string, 0, len(comp.Nodes))
		for _, n := range comp.Nodes {
			nid := strings.TrimSpace(n.NodeID)
			sha := strings.TrimSpace(n.SHA)
			if nid == "" && sha == "" {
				continue
			}
			nodeTips = append(nodeTips, nid+"="+sha)
		}
		slices.Sort(nodeTips)
		for _, tip := range nodeTips {
			_, _ = hasher.Write([]byte(tip))
			_, _ = hasher.Write([]byte{0})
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

	h.projectsMu.Lock()
	if fp == "" {
		delete(h.projectDivergenceFingerprints, projectID)
		h.projectsMu.Unlock()
		return false
	}
	if h.projectDivergenceFingerprints == nil {
		h.projectDivergenceFingerprints = make(map[string]string)
	}
	if h.projectDivergenceFingerprints[projectID] == fp {
		h.projectsMu.Unlock()
		return false
	}
	h.projectDivergenceFingerprints[projectID] = fp
	h.projectsMu.Unlock()

	projectName := cmp.Or(strings.TrimSpace(proj.Name), projectID)
	h.broadcast(Event{
		Type: "project_diverged",
		Payload: ProjectDivergedEvent{
			ProjectID:     projectID,
			ProjectName:   projectName,
			Branches:      branches,
			DivergedPeers: peers,
			Fingerprint:   fp,
			DetectedAt:    time.Now().UTC().Format(time.RFC3339),
		},
	})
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
