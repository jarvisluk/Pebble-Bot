package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"bot-hub/internal/mesh"
	"bot-hub/internal/project"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

func (h *Hub) meshGitSyncCandidates(ctx context.Context, projectID string) []execplane.PeerCapability {
	if h == nil || strings.TrimSpace(projectID) == "" {
		return nil
	}
	peers := h.buildExecPlanePeers(ctx, "")
	var cands []execplane.PeerCapability
	for _, p := range peers {
		if p.IsLocal || !p.Online || p.IsClientOnly() {
			continue
		}
		if !h.isFullMeshPeerOnline(p.PeerID) {
			continue
		}
		if p.HasProject(projectID) || len(p.Workspaces) == 0 {
			cands = append(cands, p)
		}
	}
	slices.SortFunc(cands, func(a, b execplane.PeerCapability) int {
		aHas := a.HasProject(projectID)
		bHas := b.HasProject(projectID)
		if aHas != bHas {
			if aHas {
				return -1
			}
			return 1
		}
		aw, bw := a.EffectiveWeight(), b.EffectiveWeight()
		if aw != bw {
			if aw > bw {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.PeerID), strings.ToLower(b.PeerID))
	})
	return cands
}

func (h *Hub) tryCheckoutProjectFromMeshPeer(ctx context.Context, proj project.ProjectConfig, targetDir string) (*project.CheckoutResult, error) {
	if h == nil {
		return nil, errors.New("hub unavailable")
	}
	ms := h.MeshSync()
	if ms == nil {
		return nil, errors.New("mesh sync unavailable")
	}
	cands := h.meshGitSyncCandidates(ctx, proj.ID)
	if len(cands) == 0 {
		return nil, fmt.Errorf("no online mesh peer found for project %q", proj.ID)
	}
	var lastErr error
	for _, cand := range cands {
		pid, ok := h.ResolveDeviceMeshPeer(cand.PeerID)
		if !ok || pid.IsZero() || h.isMeshPeerRevoked(pid) {
			continue
		}
		res, err := h.checkoutProjectFromMeshPeerID(ctx, ms, proj, cand.PeerID, pid, targetDir)
		if err == nil {
			return res, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("failed to fetch project %q from mesh peers", proj.ID)
}

func (h *Hub) checkoutProjectFromMeshPeerID(
	ctx context.Context,
	ms *eventlog.MeshSync,
	proj project.ProjectConfig,
	peerDeviceID string,
	pid mesh.PeerID,
	targetDir string,
) (*project.CheckoutResult, error) {
	if _, err := os.Stat(targetDir); err == nil {
		entries, rerr := os.ReadDir(targetDir)
		if rerr != nil || len(entries) > 0 {
			return nil, fmt.Errorf("target directory %q already exists and is not empty", targetDir)
		}
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	snap, err := ms.FetchGitSnapshotToDir(fetchCtx, pid, eventlog.GitPackAuthReq{
		Workspace: proj.ID,
	}, targetDir)
	if err != nil {
		_ = os.RemoveAll(targetDir)
		return nil, err
	}
	probe, err := project.ProbeRepo(ctx, targetDir)
	if err != nil || probe == nil || !probe.IsGit {
		_ = os.RemoveAll(targetDir)
		if err != nil {
			return nil, fmt.Errorf("probe mesh-fetched repo: %w", err)
		}
		return nil, errors.New("mesh-fetched directory is not a valid git repository")
	}
	if wantRoot := strings.TrimSpace(proj.RootCommit); wantRoot != "" &&
		strings.TrimSpace(probe.RootCommit) != "" &&
		!strings.EqualFold(wantRoot, strings.TrimSpace(probe.RootCommit)) {
		_ = os.RemoveAll(targetDir)
		return nil, &project.Error{
			Code:    project.ErrCodeRootCommitMismatch,
			Message: fmt.Sprintf("mesh peer %q project %q root commit %s does not match expected %s", peerDeviceID, proj.ID, probe.RootCommit, wantRoot),
		}
	}
	headSHA := strings.TrimSpace(probe.HeadSHA)
	if headSHA == "" {
		headSHA = strings.TrimSpace(snap.CommitSHA)
	}
	rootCommit := strings.TrimSpace(probe.RootCommit)
	if rootCommit == "" {
		rootCommit = strings.TrimSpace(snap.RootCommit)
	}
	return &project.CheckoutResult{
		TargetDir:     targetDir,
		ClonedFrom:    "mesh://" + peerDeviceID + "/" + proj.ID,
		OriginURL:     probe.OriginURL,
		CurrentBranch: probe.CurrentBranch,
		HeadSHA:       headSHA,
		RootCommit:    rootCommit,
	}, nil
}
