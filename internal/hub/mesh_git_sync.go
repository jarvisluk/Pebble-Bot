package hub

import (
	"bot-hub/internal/eventlog"
	"bot-hub/internal/execplane"
	"github.com/jarvisluk/pebble-kit/mesh"
	"bot-hub/internal/project"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

func parseSyncTimestamp(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

func (h *Hub) peerProjectFreshness(ctx context.Context, projectID string) map[string]time.Time {
	fresh := make(map[string]time.Time)
	if h == nil || strings.TrimSpace(projectID) == "" {
		return fresh
	}
	record := func(peerID, rawTS string) {
		key := strings.ToLower(strings.TrimSpace(peerID))
		if key == "" {
			return
		}
		ts := parseSyncTimestamp(rawTS)
		if ts.IsZero() {
			return
		}
		if cur, ok := fresh[key]; !ok || ts.After(cur) {
			fresh[key] = ts
		}
	}
	if proj, ok := h.findProjectConfig(projectID); ok {
		if st, err := h.inspectProjectMirror(ctx, proj); err == nil && st != nil && st.Exists {
			for _, n := range st.Nodes {
				record(n.NodeID, n.UpdatedAt)
				for _, b := range n.Branches {
					record(n.NodeID, b.CommittedAt)
				}
			}
		}
	}
	for _, peer := range h.snapshotMeshPeerWorkspaces() {
		for _, ws := range peer.Workspaces {
			if strings.TrimSpace(ws.ProjectID) == projectID {
				record(peer.PeerID, ws.LastSyncAt)
			}
		}
	}
	prefix := strings.TrimSpace(projectID) + "\x00"
	h.projectsMu.Lock()
	for k, st := range h.projectMounts {
		if !strings.HasPrefix(k, prefix) || st == nil || st.lastSyncAt == "" {
			continue
		}
		rest := strings.TrimPrefix(k, prefix)
		if nodeID, _, ok := strings.Cut(rest, "\x00"); ok {
			record(nodeID, st.lastSyncAt)
		}
	}
	h.projectsMu.Unlock()
	return fresh
}

func (h *Hub) meshGitSyncCandidates(ctx context.Context, projectID string) []execplane.PeerCapability {
	pid := strings.TrimSpace(projectID)
	if h == nil || pid == "" {
		return nil
	}
	peers := h.buildExecPlanePeers(ctx, "")
	freshness := h.peerProjectFreshness(ctx, pid)
	backupPeerSet := make(map[string]bool)
	if proj, ok := h.findProjectConfig(pid); ok {
		for _, bp := range proj.NormalizedBackupPeers() {
			backupPeerSet[strings.ToLower(bp)] = true
		}
	}
	var cands []execplane.PeerCapability
	for _, p := range peers {
		if p.IsLocal || !p.Online || p.IsClientOnly() {
			continue
		}
		if !h.isFullMeshPeerOnline(p.PeerID) {
			continue
		}
		if mp, ok := h.ResolveDeviceMeshPeer(p.PeerID); ok && !mp.IsZero() && h.isMeshPeerRevoked(mp) {
			continue
		}
		isBackup := backupPeerSet[strings.ToLower(strings.TrimSpace(p.PeerID))]
		hasProj := isBackup || p.HasProject(pid) || h.meshPeerHasProjectMount(p.PeerID, pid)
		if hasProj || len(p.Workspaces) == 0 {
			cands = append(cands, p)
		}
	}
	slices.SortFunc(cands, func(a, b execplane.PeerCapability) int {
		aBackup := backupPeerSet[strings.ToLower(strings.TrimSpace(a.PeerID))]
		bBackup := backupPeerSet[strings.ToLower(strings.TrimSpace(b.PeerID))]
		if aBackup != bBackup {
			if aBackup {
				return -1
			}
			return 1
		}
		aHas := a.HasProject(pid) || h.meshPeerHasProjectMount(a.PeerID, pid)
		bHas := b.HasProject(pid) || h.meshPeerHasProjectMount(b.PeerID, pid)
		if aHas != bHas {
			if aHas {
				return -1
			}
			return 1
		}
		aFresh := freshness[strings.ToLower(strings.TrimSpace(a.PeerID))]
		bFresh := freshness[strings.ToLower(strings.TrimSpace(b.PeerID))]
		if !aFresh.Equal(bFresh) {
			if aFresh.After(bFresh) {
				return -1
			}
			return 1
		}
		if aw, bw := a.EffectiveWeight(), b.EffectiveWeight(); aw != bw {
			if aw > bw {
				return -1
			}
			return 1
		}
		if a.RTTMs > 0 && b.RTTMs > 0 && a.RTTMs != b.RTTMs {
			if a.RTTMs < b.RTTMs {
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
	var failedPeers []string
	for _, cand := range cands {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		pid, ok := h.ResolveDeviceMeshPeer(cand.PeerID)
		if !ok || pid.IsZero() || h.isMeshPeerRevoked(pid) {
			continue
		}
		res, err := h.checkoutProjectFromMeshPeerID(ctx, ms, proj, cand.PeerID, pid, targetDir)
		if err == nil {
			if len(failedPeers) > 0 {
				h.LogDiag("info", "mesh", fmt.Sprintf("Mesh project checkout for %q succeeded via failover peer %q after %d failed attempt(s)", proj.ID, cand.PeerID, len(failedPeers)), map[string]string{
					"projectId":   proj.ID,
					"peerId":      cand.PeerID,
					"failedPeers": strings.Join(failedPeers, ","),
				})
			}
			return res, nil
		}
		lastErr = err
		failedPeers = append(failedPeers, cand.PeerID)
	}
	if lastErr != nil {
		h.LogDiag("warn", "mesh", fmt.Sprintf("Mesh project checkout failed for %q across %d peer(s): %v", proj.ID, len(failedPeers), lastErr), map[string]string{
			"projectId":   proj.ID,
			"failedPeers": strings.Join(failedPeers, ","),
			"err":         lastErr.Error(),
		})
		return nil, lastErr
	}
	return nil, fmt.Errorf("failed to fetch project %q from mesh peers", proj.ID)
}
func (h *Hub) checkoutProjectFromMeshPeerID(ctx context.Context, ms *eventlog.MeshSync, proj project.ProjectConfig, peerDeviceID string, pid mesh.PeerID, targetDir string) (*project.CheckoutResult, error) {
	if _, err := os.Stat(targetDir); err == nil {
		if entries, rerr := os.ReadDir(targetDir); rerr != nil || len(entries) > 0 {
			return nil, fmt.Errorf("target directory %q already exists and is not empty", targetDir)
		}
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	snap, err := ms.FetchGitSnapshotToDir(fetchCtx, pid, eventlog.GitPackAuthReq{Workspace: proj.ID}, targetDir)
	if err != nil {
		_ = os.RemoveAll(targetDir)
		return nil, err
	}
	probe, err := project.ProbeRepo(ctx, targetDir)
	if err != nil || probe == nil || !probe.IsGit {
		if _ = os.RemoveAll(targetDir); err != nil {
			return nil, fmt.Errorf("probe mesh-fetched repo: %w", err)
		}
		return nil, errors.New("mesh-fetched directory is not a valid git repository")
	}
	wantRoot := strings.TrimSpace(proj.RootCommit)
	if wantRoot != "" {
		if err := project.VerifyLocalRootCommit(ctx, targetDir, wantRoot); err != nil {
			_ = os.RemoveAll(targetDir)
			if errors.Is(err, project.ErrRootCommitMismatch) {
				return nil, &project.Error{Code: project.ErrCodeRootCommitMismatch, Message: fmt.Sprintf("mesh peer %q project %q root commit %s does not match expected %s", peerDeviceID, proj.ID, probe.RootCommit, wantRoot), Err: project.ErrRootCommitMismatch}
			}
			return nil, err
		}
	}
	headSHA := strings.TrimSpace(probe.HeadSHA)
	zzIf(headSHA == "", func() { headSHA = strings.TrimSpace(snap.CommitSHA) })
	rootCommit := strings.TrimSpace(probe.RootCommit)
	if wantRoot != "" && probe.HasRootCommits() {
		rootCommit = wantRoot
	}
	zzIf(rootCommit == "", func() { rootCommit = strings.TrimSpace(snap.RootCommit) })
	return &project.CheckoutResult{TargetDir: targetDir, ClonedFrom: "mesh://" + peerDeviceID + "/" + proj.ID, OriginURL: probe.OriginURL, CurrentBranch: probe.CurrentBranch, HeadSHA: headSHA, RootCommit: rootCommit}, nil
}
