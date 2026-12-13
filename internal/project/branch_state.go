package project

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const (
	branchSyncStateVersion  = 1
	branchSyncStateFileName = "pebble-branch-state.json"
)

type localBranchSyncState struct {
	Version         int               `json:"version"`
	KnownBranches   map[string]string `json:"knownBranches,omitempty"`
	DeletedBranches map[string]string `json:"deletedBranches,omitempty"`
}

func resolveBranchStatePath(ctx context.Context, dir string) string {
	if _, commonDir, ok := resolveGitDirsFast(dir); ok && strings.TrimSpace(commonDir) != "" {
		return filepath.Join(commonDir, branchSyncStateFileName)
	}
	out, err := runGitReadOnly(ctx, dir, "rev-parse", "--git-common-dir")
	if err != nil {
		return ""
	}
	commonDir := strings.TrimSpace(out)
	if commonDir == "" {
		return ""
	}
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(dir, commonDir)
	}
	return filepath.Join(filepath.Clean(commonDir), branchSyncStateFileName)
}

func loadLocalBranchSyncState(ctx context.Context, dir string) (*localBranchSyncState, string) {
	path := resolveBranchStatePath(ctx, dir)
	st := &localBranchSyncState{
		Version:         branchSyncStateVersion,
		KnownBranches:   make(map[string]string),
		DeletedBranches: make(map[string]string),
	}
	if path == "" {
		return st, ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return st, path
	}
	var parsed localBranchSyncState
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return st, path
	}
	st.Version = branchSyncStateVersion
	if parsed.KnownBranches != nil {
		st.KnownBranches = parsed.KnownBranches
	}
	if parsed.DeletedBranches != nil {
		st.DeletedBranches = parsed.DeletedBranches
	}
	return st, path
}

func saveLocalBranchSyncState(path string, st *localBranchSyncState) {
	if path == "" || st == nil {
		return
	}
	st.Version = branchSyncStateVersion
	raw, err := json.Marshal(st)
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".pebble-branch-state-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
	}
}

func readLocalHeadBranches(ctx context.Context, dir string) map[string]string {
	branches := make(map[string]string)
	out, err := runGitReadOnly(ctx, dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads")
	if err != nil {
		return branches
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.HasPrefix(fields[0], "refs/heads/") {
			branches[strings.TrimPrefix(fields[0], "refs/heads/")] = fields[1]
		}
	}
	return branches
}

func reconcileLocalBranchState(st *localBranchSyncState, localBranches map[string]string) bool {
	if st == nil {
		return false
	}
	changed := false
	for b, prevSHA := range st.KnownBranches {
		if _, exists := localBranches[b]; !exists {
			if st.DeletedBranches[b] != prevSHA {
				st.DeletedBranches[b] = prevSHA
			}
			delete(st.KnownBranches, b)
			changed = true
		}
	}
	for b, curSHA := range localBranches {
		if prev, ok := st.KnownBranches[b]; !ok || prev != curSHA {
			st.KnownBranches[b] = curSHA
			changed = true
		}
		if _, wasDeleted := st.DeletedBranches[b]; wasDeleted {
			delete(st.DeletedBranches, b)
			changed = true
		}
	}
	return changed
}

func snapshotAndPersistLocalBranchState(ctx context.Context, dir string) {
	localBranches := readLocalHeadBranches(ctx, dir)
	st, path := loadLocalBranchSyncState(ctx, dir)
	if path == "" {
		return
	}
	if reconcileLocalBranchState(st, localBranches) {
		saveLocalBranchSyncState(path, st)
	}
}

func isBranchResurrectionSuppressed(ctx context.Context, dir, branch, candidateSHA string, st *localBranchSyncState) bool {
	if st == nil {
		return false
	}
	deletedSHA, ok := st.DeletedBranches[branch]
	if !ok || strings.TrimSpace(deletedSHA) == "" {
		return false
	}
	if strings.EqualFold(candidateSHA, deletedSHA) {
		return true
	}
	if isAncestor(ctx, dir, candidateSHA, deletedSHA) {
		return true
	}
	return false
}
