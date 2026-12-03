package project

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MirrorManager manages Hub-hosted bare Git mirrors under <stateDir>/mirrors/<projectId>.git.
type MirrorManager struct {
	mirrorsDir string

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// NewMirrorManager creates a MirrorManager rooted directly at mirrorsDir.
func NewMirrorManager(mirrorsDir string) *MirrorManager {
	return &MirrorManager{
		mirrorsDir: filepath.Clean(strings.TrimSpace(mirrorsDir)),
		locks:      make(map[string]*sync.Mutex),
	}
}

// NewMirrorManagerFromStateDir creates a MirrorManager rooted at <stateDir>/mirrors.
func NewMirrorManagerFromStateDir(stateDir string) *MirrorManager {
	return NewMirrorManager(filepath.Join(strings.TrimSpace(stateDir), "mirrors"))
}

// MirrorsDir returns the root directory containing bare project mirrors.
func (m *MirrorManager) MirrorsDir() string {
	return m.mirrorsDir
}

func (m *MirrorManager) lockProject(projectID string) func() {
	m.mu.Lock()
	pm, ok := m.locks[projectID]
	if !ok {
		pm = &sync.Mutex{}
		m.locks[projectID] = pm
	}
	m.mu.Unlock()
	pm.Lock()
	return pm.Unlock
}

// MirrorPath validates projectID and returns the bare repository directory <mirrorsDir>/<projectID>.git.
func (m *MirrorManager) MirrorPath(projectID string) (string, error) {
	if err := ValidateProjectID(projectID); err != nil {
		return "", err
	}
	if strings.TrimSpace(m.mirrorsDir) == "" || m.mirrorsDir == "." {
		return "", newError(ErrCodeInvalidConfig, "mirrors directory is not configured", nil)
	}
	baseAbs, err := filepath.Abs(m.mirrorsDir)
	if err != nil {
		return "", err
	}
	target := filepath.Join(baseAbs, projectID+".git")
	rel, err := filepath.Rel(baseAbs, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || strings.Contains(rel, string(os.PathSeparator)) {
		return "", newError(ErrCodeInvalidProjectID, fmt.Sprintf("project id %q escapes mirrors directory", projectID), nil)
	}
	return target, nil
}

// MirrorExists reports whether the bare mirror for projectID has been initialized on disk.
func (m *MirrorManager) MirrorExists(projectID string) bool {
	p, err := m.MirrorPath(projectID)
	if err != nil {
		return false
	}
	info, err := os.Stat(filepath.Join(p, "HEAD"))
	return err == nil && !info.IsDir()
}

// EnsureMirror idempotently creates and configures the bare Git mirror for projectID.
func (m *MirrorManager) EnsureMirror(ctx context.Context, projectID string) (string, error) {
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return "", err
	}
	unlock := m.lockProject(projectID)
	defer unlock()
	return m.ensureMirrorLocked(ctx, mirrorPath)
}

func (m *MirrorManager) ensureMirrorLocked(ctx context.Context, mirrorPath string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(mirrorPath), 0o750); err != nil {
		return "", fmt.Errorf("create mirrors directory: %w", err)
	}
	if _, err := os.Stat(filepath.Join(mirrorPath, "HEAD")); os.IsNotExist(err) {
		if _, err := runGit(ctx, "", nil, nil, "init", "--bare", "-b", "main", mirrorPath); err != nil {
			// Fallback for older Git versions without -b on git init.
			if _, err2 := runGit(ctx, "", nil, nil, "init", "--bare", mirrorPath); err2 != nil {
				return "", err2
			}
		}
	}

	settings := [][2]string{
		{"core.logAllRefUpdates", "true"},
		{"core.hooksPath", os.DevNull},
		{"receive.denyNonFastForwards", "false"},
		{"receive.denyDeletes", "false"},
		{"http.receivepack", "true"},
		{"uploadpack.allowFilter", "true"},
		{"uploadpack.allowAnySHA1InWant", "true"},
	}
	for _, kv := range settings {
		if _, err := runGit(ctx, mirrorPath, nil, nil, "config", kv[0], kv[1]); err != nil {
			return "", err
		}
	}
	return mirrorPath, nil
}

// DeleteMirror removes the bare Git mirror for projectID from disk.
func (m *MirrorManager) DeleteMirror(projectID string) error {
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return err
	}
	unlock := m.lockProject(projectID)
	defer unlock()
	if err := os.RemoveAll(mirrorPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// UpstreamFetchResult summarizes an upstream read-only mirror fetch into refs/upstream/*.
type UpstreamFetchResult struct {
	ProjectID     string `json:"projectId"`
	UpstreamURL   string `json:"upstreamUrl"`
	DefaultBranch string `json:"defaultBranch,omitempty"`
	RootCommit    string `json:"rootCommit,omitempty"`
	BranchCount   int    `json:"branchCount"`
	TagCount      int    `json:"tagCount"`
	Changed       bool   `json:"changed"`
	UpdatedAt     string `json:"updatedAt"`
}

// CloneBareFromUpstream initializes a bare mirror for projectID, configures the
// read-only upstream remote (without persisting credentials), and mirrors all
// upstream branches and tags into refs/upstream/heads/* and refs/upstream/tags/*.
func (m *MirrorManager) CloneBareFromUpstream(ctx context.Context, projectID, upstreamURL, credEnvVar string) (*UpstreamFetchResult, error) {
	if strings.TrimSpace(upstreamURL) == "" {
		return nil, newError(ErrCodeInvalidRemoteURL, "upstream URL is required", nil)
	}
	return m.fetchUpstreamInternal(ctx, projectID, upstreamURL, credEnvVar, true)
}

// FetchUpstream fetches read-only updates from upstream into refs/upstream/heads/*
// and refs/upstream/tags/* with --prune. If upstreamURL is non-empty, remote.upstream
// is updated cleanly (never embedding credentials in .git/config).
func (m *MirrorManager) FetchUpstream(ctx context.Context, projectID, upstreamURL, credEnvVar string) (*UpstreamFetchResult, error) {
	return m.fetchUpstreamInternal(ctx, projectID, upstreamURL, credEnvVar, false)
}

func (m *MirrorManager) fetchUpstreamInternal(ctx context.Context, projectID, upstreamURL, credEnvVar string, ensureIfMissing bool) (*UpstreamFetchResult, error) {
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return nil, err
	}
	upstreamURL = strings.TrimSpace(upstreamURL)
	if upstreamURL != "" {
		if err := ValidateRemoteURL(upstreamURL); err != nil {
			return nil, err
		}
	}
	if err := ValidateCredEnvVar(credEnvVar); err != nil {
		return nil, err
	}

	unlock := m.lockProject(projectID)
	defer unlock()

	if _, err := os.Stat(filepath.Join(mirrorPath, "HEAD")); os.IsNotExist(err) {
		if !ensureIfMissing && upstreamURL == "" {
			return nil, newError(ErrCodeMirrorNotFound, fmt.Sprintf("mirror for project %q does not exist", projectID), ErrMirrorNotFound)
		}
		if _, err := m.ensureMirrorLocked(ctx, mirrorPath); err != nil {
			return nil, err
		}
	}

	effectiveURL := upstreamURL
	if effectiveURL == "" {
		existing, err := runGitReadOnly(ctx, mirrorPath, "config", "--get", "remote."+UpstreamRemoteName+".url")
		if err != nil || strings.TrimSpace(existing) == "" {
			return nil, newError(ErrCodeInvalidRemoteURL, fmt.Sprintf("project %q has no upstream remote configured", projectID), err)
		}
		effectiveURL = strings.TrimSpace(existing)
	} else {
		if err := configureUpstreamRemoteLocked(ctx, mirrorPath, effectiveURL); err != nil {
			return nil, err
		}
	}

	beforeDigest := mirrorPrefixDigest(ctx, mirrorPath, UpstreamRefsPrefix)

	authEnv, err := prepareGitAuth(gitAuthConfig{CredEnvVar: credEnvVar})
	if err != nil {
		return nil, err
	}
	defer authEnv.cleanup()

	// Fetch strictly into refs/upstream/* (read-only mirror; never touches refs/nodes/* or refs/heads/*).
	_, err = runGit(ctx, mirrorPath, authEnv.extraEnv, authEnv.secrets,
		"fetch", "--prune", "--no-tags", UpstreamRemoteName,
		"+refs/heads/*:refs/upstream/heads/*",
		"+refs/tags/*:refs/upstream/tags/*",
	)
	if err != nil {
		return nil, newError(ErrCodeUpstreamSyncFailed, fmt.Sprintf("fetch upstream for project %q failed: %s", projectID, err.Error()), err)
	}

	// Best-effort detect upstream's default branch via ls-remote --symref.
	defaultBranch := detectUpstreamDefaultBranch(ctx, mirrorPath, authEnv, effectiveURL)
	if defaultBranch != "" {
		if _, err := runGit(ctx, mirrorPath, nil, nil, "symbolic-ref", "refs/upstream/HEAD", "refs/upstream/heads/"+defaultBranch); err != nil {
			// Ignore if symbolic-ref cannot be written for any non-fatal reason.
		}
	}

	afterDigest := mirrorPrefixDigest(ctx, mirrorPath, UpstreamRefsPrefix)
	branches := listPrefixRefNames(ctx, mirrorPath, "refs/upstream/heads")
	tags := listPrefixRefNames(ctx, mirrorPath, "refs/upstream/tags")
	if defaultBranch == "" {
		defaultBranch = guessDefaultBranch(branches)
	}
	rootCommit := detectMirrorRootCommit(ctx, mirrorPath, defaultBranch)

	return &UpstreamFetchResult{
		ProjectID:     projectID,
		UpstreamURL:   SanitizeURL(effectiveURL),
		DefaultBranch: defaultBranch,
		RootCommit:    rootCommit,
		BranchCount:   len(branches),
		TagCount:      len(tags),
		Changed:       beforeDigest != afterDigest,
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func configureUpstreamRemoteLocked(ctx context.Context, mirrorPath, upstreamURL string) error {
	if _, err := runGitReadOnly(ctx, mirrorPath, "config", "--get", "remote."+UpstreamRemoteName+".url"); err != nil {
		if _, err2 := runGit(ctx, mirrorPath, nil, nil, "remote", "add", UpstreamRemoteName, upstreamURL); err2 != nil {
			return err2
		}
	} else {
		if _, err2 := runGit(ctx, mirrorPath, nil, nil, "remote", "set-url", UpstreamRemoteName, upstreamURL); err2 != nil {
			return err2
		}
	}
	// Configure explicit upstream refspecs and disable implicit tag mirroring into refs/tags/*.
	_, _ = runGit(ctx, mirrorPath, nil, nil, "config", "--unset-all", "remote."+UpstreamRemoteName+".fetch")
	if _, err := runGit(ctx, mirrorPath, nil, nil, "config", "--add", "remote."+UpstreamRemoteName+".fetch", "+refs/heads/*:refs/upstream/heads/*"); err != nil {
		return err
	}
	if _, err := runGit(ctx, mirrorPath, nil, nil, "config", "--add", "remote."+UpstreamRemoteName+".fetch", "+refs/tags/*:refs/upstream/tags/*"); err != nil {
		return err
	}
	if _, err := runGit(ctx, mirrorPath, nil, nil, "config", "remote."+UpstreamRemoteName+".tagOpt", "--no-tags"); err != nil {
		return err
	}
	// Explicitly block accidental pushes to upstream from the Hub bare mirror.
	if _, err := runGit(ctx, mirrorPath, nil, nil, "remote", "set-url", "--push", UpstreamRemoteName, "no_push"); err != nil {
		return err
	}
	return nil
}

func detectUpstreamDefaultBranch(ctx context.Context, mirrorPath string, authEnv *gitExecEnv, _ string) string {
	out, err := runGit(ctx, mirrorPath, authEnv.extraEnv, authEnv.secrets, "ls-remote", "--symref", UpstreamRemoteName, "HEAD")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ref: refs/heads/") {
			rest := strings.TrimPrefix(line, "ref: refs/heads/")
			branch, _, _ := strings.Cut(rest, "\t")
			branch = strings.TrimSpace(branch)
			if branch != "" && ValidateBranchName(branch) == nil {
				return branch
			}
		}
	}
	return ""
}

func mirrorPrefixDigest(ctx context.Context, mirrorPath, prefix string) string {
	out, err := runGitReadOnly(ctx, mirrorPath, "for-each-ref", "--format=%(refname) %(objectname)", prefix)
	if err != nil || strings.TrimSpace(out) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(out))
	return hex.EncodeToString(sum[:])
}

func listPrefixRefNames(ctx context.Context, mirrorPath, prefix string) []string {
	out, err := runGitReadOnly(ctx, mirrorPath, "for-each-ref", "--format=%(refname)", prefix)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	strip := strings.TrimRight(prefix, "/") + "/"
	var names []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, strip) {
			names = append(names, strings.TrimPrefix(line, strip))
		}
	}
	return names
}

func guessDefaultBranch(branches []string) string {
	for _, want := range []string{"main", "master"} {
		for _, b := range branches {
			if b == want {
				return want
			}
		}
	}
	if len(branches) > 0 {
		return branches[0]
	}
	return ""
}

func detectMirrorRootCommit(ctx context.Context, mirrorPath, defaultBranch string) string {
	candidates := make([]string, 0, 4)
	if defaultBranch != "" {
		candidates = append(candidates, "refs/upstream/heads/"+defaultBranch)
	}
	candidates = append(candidates, "refs/upstream/heads/main", "refs/upstream/heads/master")
	for _, ref := range candidates {
		if sha, err := runGitReadOnly(ctx, mirrorPath, "rev-list", "--max-parents=0", "--first-parent", ref, "--"); err == nil {
			if root := lastNonEmptyLine(sha); root != "" {
				return root
			}
		}
	}
	out, err := runGitReadOnly(ctx, mirrorPath, "rev-list", "--max-parents=0", "--all")
	if err != nil {
		return ""
	}
	return lastNonEmptyLine(out)
}

func normalizeTimestampUTC(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return s
}

func isAfterTimestamp(cand, best string) bool {
	if cand == "" {
		return false
	}
	if best == "" {
		return true
	}
	tCand, err1 := time.Parse(time.RFC3339, cand)
	tBest, err2 := time.Parse(time.RFC3339, best)
	if err1 == nil && err2 == nil {
		return tCand.After(tBest)
	}
	return cand > best
}

func equalTimestamp(a, b string) bool {
	if a == b {
		return true
	}
	tA, err1 := time.Parse(time.RFC3339, a)
	tB, err2 := time.Parse(time.RFC3339, b)
	if err1 == nil && err2 == nil {
		return tA.Equal(tB)
	}
	return false
}

func lastNonEmptyLine(s string) string {
	var last string
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			last = t
		}
	}
	return last
}

// RefInfo describes a single branch, tag, or WIP ref inside a mirror.
type RefInfo struct {
	Name        string `json:"name"`
	FullRef     string `json:"fullRef"`
	SHA         string `json:"sha"`
	ShortSHA    string `json:"shortSha"`
	Author      string `json:"author,omitempty"`
	Subject     string `json:"subject,omitempty"`
	CommittedAt string `json:"committedAt,omitempty"`
}

// NodeMirrorState summarizes all synced refs pushed by a single Pebble node.
type NodeMirrorState struct {
	NodeID    string    `json:"nodeId"`
	Branches  []RefInfo `json:"branches"`
	Tags      []RefInfo `json:"tags,omitempty"`
	WIPRefs   []RefInfo `json:"wipRefs,omitempty"`
	UpdatedAt string    `json:"updatedAt,omitempty"`
}

// UpstreamMirrorState summarizes read-only mirrored upstream refs.
type UpstreamMirrorState struct {
	URL           string    `json:"url,omitempty"`
	DefaultBranch string    `json:"defaultBranch,omitempty"`
	Branches      []RefInfo `json:"branches"`
	Tags          []RefInfo `json:"tags,omitempty"`
	UpdatedAt     string    `json:"updatedAt,omitempty"`
}

// BranchNodeComparison captures a node's ahead/behind/diverged status for one branch.
type BranchNodeComparison struct {
	NodeID      string `json:"nodeId"`
	FullRef     string `json:"fullRef"`
	SHA         string `json:"sha"`
	ShortSHA    string `json:"shortSha"`
	Ahead       int    `json:"ahead"`
	Behind      int    `json:"behind"`
	Status      string `json:"status"` // "synced" | "ahead" | "behind" | "diverged"
	CommittedAt string `json:"committedAt,omitempty"`
}

// BranchComparison summarizes cross-node (and upstream) divergence for a single branch name.
type BranchComparison struct {
	Branch       string                 `json:"branch"`
	BaselineRef  string                 `json:"baselineRef"`
	BaselineName string                 `json:"baselineName"` // "upstream" or nodeID
	BaselineSHA  string                 `json:"baselineSha"`
	Diverged     bool                   `json:"diverged"`
	Nodes        []BranchNodeComparison `json:"nodes"`
}

// MirrorStatus is the complete offline-capable inspection snapshot of a project's bare mirror.
type MirrorStatus struct {
	ProjectID     string               `json:"projectId"`
	Exists        bool                 `json:"exists"`
	DefaultBranch string               `json:"defaultBranch,omitempty"`
	RootCommit    string               `json:"rootCommit,omitempty"`
	UpdatedAt     string               `json:"updatedAt,omitempty"`
	Upstream      *UpstreamMirrorState `json:"upstream,omitempty"`
	Nodes         []NodeMirrorState    `json:"nodes"`
	Comparisons   []BranchComparison   `json:"comparisons,omitempty"`
}

// InspectMirror inspects the bare mirror for projectID using DefaultRefNamespace ("refs/nodes").
// Works even when all remote nodes are offline.
func (m *MirrorManager) InspectMirror(ctx context.Context, projectID string) (*MirrorStatus, error) {
	return m.InspectMirrorWithNamespace(ctx, projectID, DefaultRefNamespace)
}

// InspectMirrorWithNamespace inspects the bare mirror for projectID using a custom ref namespace.
func (m *MirrorManager) InspectMirrorWithNamespace(ctx context.Context, projectID, refNamespace string) (*MirrorStatus, error) {
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return nil, err
	}
	ns, err := NormalizeRefNamespace(refNamespace)
	if err != nil {
		return nil, err
	}

	status := &MirrorStatus{
		ProjectID: projectID,
		Nodes:     []NodeMirrorState{},
	}
	if _, err := os.Stat(filepath.Join(mirrorPath, "HEAD")); os.IsNotExist(err) {
		return status, nil
	}
	status.Exists = true

	// Query all refs in a single git invocation using unit separator (\x1f).
	out, err := runGitReadOnly(ctx, mirrorPath, "for-each-ref",
		"--format=%(refname)%1f%(if)%(*objectname)%(then)%(*objectname)%(else)%(objectname)%(end)%1f%(creatordate:iso-strict)%1f%(authorname)%1f%(subject)")
	if err != nil {
		return nil, err
	}

	nodeMap := make(map[string]*NodeMirrorState)
	var upBranches, upTags []RefInfo
	var latestUpdated string

	nsPrefix := ns + "/"
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 5)
		if len(parts) < 2 {
			continue
		}
		fullRef := strings.TrimSpace(parts[0])
		sha := strings.TrimSpace(parts[1])
		committedAt := ""
		author := ""
		subject := ""
		if len(parts) > 2 {
			committedAt = normalizeTimestampUTC(parts[2])
		}
		if len(parts) > 3 {
			author = strings.TrimSpace(parts[3])
		}
		if len(parts) > 4 {
			subject = strings.TrimSpace(parts[4])
		}
		if isAfterTimestamp(committedAt, latestUpdated) {
			latestUpdated = committedAt
		}
		shortSHA := sha
		if len(shortSHA) > 7 {
			shortSHA = shortSHA[:7]
		}

		switch {
		case strings.HasPrefix(fullRef, "refs/upstream/heads/"):
			upBranches = append(upBranches, RefInfo{
				Name:        strings.TrimPrefix(fullRef, "refs/upstream/heads/"),
				FullRef:     fullRef,
				SHA:         sha,
				ShortSHA:    shortSHA,
				Author:      author,
				Subject:     subject,
				CommittedAt: committedAt,
			})
		case strings.HasPrefix(fullRef, "refs/upstream/tags/"):
			upTags = append(upTags, RefInfo{
				Name:        strings.TrimPrefix(fullRef, "refs/upstream/tags/"),
				FullRef:     fullRef,
				SHA:         sha,
				ShortSHA:    shortSHA,
				Author:      author,
				Subject:     subject,
				CommittedAt: committedAt,
			})
		case strings.HasPrefix(fullRef, nsPrefix):
			rest := strings.TrimPrefix(fullRef, nsPrefix)
			nodeID, sub, ok := strings.Cut(rest, "/")
			if !ok || nodeID == "" {
				continue
			}
			nm, exists := nodeMap[nodeID]
			if !exists {
				nm = &NodeMirrorState{
					NodeID:   nodeID,
					Branches: []RefInfo{},
				}
				nodeMap[nodeID] = nm
			}
			if isAfterTimestamp(committedAt, nm.UpdatedAt) {
				nm.UpdatedAt = committedAt
			}
			switch {
			case strings.HasPrefix(sub, "heads/"):
				nm.Branches = append(nm.Branches, RefInfo{
					Name:        strings.TrimPrefix(sub, "heads/"),
					FullRef:     fullRef,
					SHA:         sha,
					ShortSHA:    shortSHA,
					Author:      author,
					Subject:     subject,
					CommittedAt: committedAt,
				})
			case strings.HasPrefix(sub, "tags/"):
				nm.Tags = append(nm.Tags, RefInfo{
					Name:        strings.TrimPrefix(sub, "tags/"),
					FullRef:     fullRef,
					SHA:         sha,
					ShortSHA:    shortSHA,
					Author:      author,
					Subject:     subject,
					CommittedAt: committedAt,
				})
			case strings.HasPrefix(sub, "wip/"):
				nm.WIPRefs = append(nm.WIPRefs, RefInfo{
					Name:        strings.TrimPrefix(sub, "wip/"),
					FullRef:     fullRef,
					SHA:         sha,
					ShortSHA:    shortSHA,
					Author:      author,
					Subject:     subject,
					CommittedAt: committedAt,
				})
			}
		}
	}

	// Upstream state.
	upURL, _ := runGitReadOnly(ctx, mirrorPath, "config", "--get", "remote."+UpstreamRemoteName+".url")
	upURL = SanitizeURL(strings.TrimSpace(upURL))
	if upURL != "" || len(upBranches) > 0 || len(upTags) > 0 {
		upDefault := ""
		if sym, err := runGitReadOnly(ctx, mirrorPath, "symbolic-ref", "-q", "refs/upstream/HEAD"); err == nil {
			upDefault = strings.TrimPrefix(strings.TrimSpace(sym), "refs/upstream/heads/")
		}
		if upDefault == "" {
			var bNames []string
			for _, b := range upBranches {
				bNames = append(bNames, b.Name)
			}
			upDefault = guessDefaultBranch(bNames)
		}
		upUpdated := ""
		for _, r := range upBranches {
			if isAfterTimestamp(r.CommittedAt, upUpdated) {
				upUpdated = r.CommittedAt
			}
		}
		for _, r := range upTags {
			if isAfterTimestamp(r.CommittedAt, upUpdated) {
				upUpdated = r.CommittedAt
			}
		}
		if upBranches == nil {
			upBranches = []RefInfo{}
		}
		status.Upstream = &UpstreamMirrorState{
			URL:           upURL,
			DefaultBranch: upDefault,
			Branches:      upBranches,
			Tags:          upTags,
			UpdatedAt:     upUpdated,
		}
		if status.DefaultBranch == "" {
			status.DefaultBranch = upDefault
		}
	}

	// Sort nodes deterministically.
	nodeIDs := make([]string, 0, len(nodeMap))
	for id := range nodeMap {
		nodeIDs = append(nodeIDs, id)
	}
	sort.Strings(nodeIDs)
	for _, id := range nodeIDs {
		status.Nodes = append(status.Nodes, *nodeMap[id])
	}

	if status.DefaultBranch == "" {
		var allBranches []string
		for _, n := range status.Nodes {
			for _, b := range n.Branches {
				allBranches = append(allBranches, b.Name)
			}
		}
		status.DefaultBranch = guessDefaultBranch(allBranches)
	}

	status.RootCommit = detectMirrorRootCommit(ctx, mirrorPath, status.DefaultBranch)
	status.UpdatedAt = latestUpdated
	status.Comparisons = computeBranchComparisons(ctx, mirrorPath, status.Upstream, status.Nodes)
	return status, nil
}

func computeBranchComparisons(ctx context.Context, mirrorPath string, upstream *UpstreamMirrorState, nodes []NodeMirrorState) []BranchComparison {
	type nodeTip struct {
		nodeID string
		ref    RefInfo
	}
	byBranch := make(map[string][]nodeTip)
	for _, n := range nodes {
		for _, b := range n.Branches {
			byBranch[b.Name] = append(byBranch[b.Name], nodeTip{nodeID: n.NodeID, ref: b})
		}
	}
	upByBranch := make(map[string]RefInfo)
	if upstream != nil {
		for _, b := range upstream.Branches {
			upByBranch[b.Name] = b
			if _, exists := byBranch[b.Name]; !exists {
				byBranch[b.Name] = nil
			}
		}
	}

	branchNames := make([]string, 0, len(byBranch))
	for name := range byBranch {
		branchNames = append(branchNames, name)
	}
	sort.Strings(branchNames)

	out := make([]BranchComparison, 0, len(branchNames))
	for _, bName := range branchNames {
		tips := byBranch[bName]
		upRef, hasUp := upByBranch[bName]

		var baseRef, baseName, baseSHA string
		if hasUp {
			baseRef = upRef.FullRef
			baseName = UpstreamRemoteName
			baseSHA = upRef.SHA
		} else if len(tips) > 0 {
			// Choose the dominating descendant tip (or newest CommittedAt, tie-break by NodeID) as baseline.
			best := tips[0]
			for _, cand := range tips[1:] {
				if cand.ref.SHA != best.ref.SHA && isAncestor(ctx, mirrorPath, best.ref.SHA, cand.ref.SHA) {
					best = cand
					continue
				}
				if cand.ref.SHA != best.ref.SHA && isAncestor(ctx, mirrorPath, cand.ref.SHA, best.ref.SHA) {
					continue
				}
				if isAfterTimestamp(cand.ref.CommittedAt, best.ref.CommittedAt) ||
					(equalTimestamp(cand.ref.CommittedAt, best.ref.CommittedAt) && cand.nodeID < best.nodeID) {
					best = cand
				}
			}
			baseRef = best.ref.FullRef
			baseName = best.nodeID
			baseSHA = best.ref.SHA
		} else {
			continue
		}

		comp := BranchComparison{
			Branch:       bName,
			BaselineRef:  baseRef,
			BaselineName: baseName,
			BaselineSHA:  baseSHA,
			Nodes:        make([]BranchNodeComparison, 0, len(tips)),
		}

		for _, t := range tips {
			ahead, behind := 0, 0
			st := "synced"
			if t.ref.SHA != baseSHA {
				behind, ahead = revListLeftRightCount(ctx, mirrorPath, baseSHA, t.ref.SHA)
				switch {
				case ahead > 0 && behind > 0:
					st = "diverged"
					comp.Diverged = true
				case ahead > 0:
					st = "ahead"
				case behind > 0:
					st = "behind"
				}
			}
			comp.Nodes = append(comp.Nodes, BranchNodeComparison{
				NodeID:      t.nodeID,
				FullRef:     t.ref.FullRef,
				SHA:         t.ref.SHA,
				ShortSHA:    t.ref.ShortSHA,
				Ahead:       ahead,
				Behind:      behind,
				Status:      st,
				CommittedAt: t.ref.CommittedAt,
			})
		}

		// Also flag pairwise divergence between nodes (e.g., two nodes both ahead of upstream
		// on independent commit histories).
		if !comp.Diverged && len(tips) > 1 {
		pairLoop:
			for i := 0; i < len(tips); i++ {
				for j := i + 1; j < len(tips); j++ {
					if tips[i].ref.SHA == tips[j].ref.SHA {
						continue
					}
					left, right := revListLeftRightCount(ctx, mirrorPath, tips[i].ref.SHA, tips[j].ref.SHA)
					if left > 0 && right > 0 {
						comp.Diverged = true
						break pairLoop
					}
				}
			}
		}

		out = append(out, comp)
	}
	return out
}

func revListLeftRightCount(ctx context.Context, dir, leftRef, rightRef string) (leftOnly, rightOnly int) {
	out, err := runGitReadOnly(ctx, dir, "rev-list", "--left-right", "--count", leftRef+"..."+rightRef, "--")
	if err != nil {
		return 0, 0
	}
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) != 2 {
		return 0, 0
	}
	leftOnly, _ = strconv.Atoi(fields[0])
	rightOnly, _ = strconv.Atoi(fields[1])
	return leftOnly, rightOnly
}

// CommitInfo describes a single commit returned by LogRef.
type CommitInfo struct {
	SHA      string `json:"sha"`
	ShortSHA string `json:"shortSha"`
	Author   string `json:"author"`
	Email    string `json:"email"`
	Date     string `json:"date"`
	Subject  string `json:"subject"`
}

// LogRef returns up to limit commits reachable from ref inside the bare mirror for projectID.
func (m *MirrorManager) LogRef(ctx context.Context, projectID, ref string, limit int) ([]CommitInfo, error) {
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return nil, err
	}
	ref = strings.TrimSpace(ref)
	if err := ValidateRefName(ref); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(mirrorPath, "HEAD")); os.IsNotExist(err) {
		return nil, newError(ErrCodeMirrorNotFound, fmt.Sprintf("mirror for project %q does not exist", projectID), ErrMirrorNotFound)
	}
	if limit <= 0 {
		limit = DefaultLogLimit
	}
	if limit > MaxLogLimit {
		limit = MaxLogLimit
	}

	if _, err := runGitReadOnly(ctx, mirrorPath, "rev-parse", "--verify", ref+"^{commit}"); err != nil {
		return nil, newError(ErrCodeInvalidRef, fmt.Sprintf("ref %q not found in project %q", ref, projectID), err)
	}

	out, err := runGitReadOnly(ctx, mirrorPath, "log", "-n", strconv.Itoa(limit),
		"--format=%H%x1f%h%x1f%an%x1f%ae%x1f%aI%x1f%s", ref, "--")
	if err != nil {
		return nil, err
	}
	commits := make([]CommitInfo, 0)
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 6)
		if len(parts) < 6 {
			continue
		}
		commits = append(commits, CommitInfo{
			SHA:      parts[0],
			ShortSHA: parts[1],
			Author:   parts[2],
			Email:    parts[3],
			Date:     parts[4],
			Subject:  parts[5],
		})
	}
	return commits, nil
}

// DiffFile summarizes a single file change between two refs.
type DiffFile struct {
	Path      string `json:"path"`
	Status    string `json:"status,omitempty"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
}

// DiffResult holds the file list and bounded unified patch between two refs in a mirror.
type DiffResult struct {
	ProjectID string     `json:"projectId"`
	FromRef   string     `json:"fromRef"`
	ToRef     string     `json:"toRef"`
	Files     []DiffFile `json:"files"`
	Patch     string     `json:"patch"`
	Truncated bool       `json:"truncated,omitempty"`
}

// DiffRefs computes the changed file summary and bounded unified diff between fromRef and toRef.
func (m *MirrorManager) DiffRefs(ctx context.Context, projectID, fromRef, toRef string, maxBytes int) (*DiffResult, error) {
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return nil, err
	}
	fromRef = strings.TrimSpace(fromRef)
	toRef = strings.TrimSpace(toRef)
	if err := ValidateRefName(fromRef); err != nil {
		return nil, err
	}
	if err := ValidateRefName(toRef); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(mirrorPath, "HEAD")); os.IsNotExist(err) {
		return nil, newError(ErrCodeMirrorNotFound, fmt.Sprintf("mirror for project %q does not exist", projectID), ErrMirrorNotFound)
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxDiffBytes
	}

	if _, err := runGitReadOnly(ctx, mirrorPath, "rev-parse", "--verify", fromRef+"^{tree}"); err != nil {
		return nil, newError(ErrCodeInvalidRef, fmt.Sprintf("fromRef %q not found in project %q", fromRef, projectID), err)
	}
	if _, err := runGitReadOnly(ctx, mirrorPath, "rev-parse", "--verify", toRef+"^{tree}"); err != nil {
		return nil, newError(ErrCodeInvalidRef, fmt.Sprintf("toRef %q not found in project %q", toRef, projectID), err)
	}

	statusOut, err := runGitReadOnly(ctx, mirrorPath, "diff", "--no-ext-diff", "--no-textconv", "--name-status", "--no-renames", fromRef, toRef, "--")
	if err != nil {
		return nil, err
	}
	numOut, err := runGitReadOnly(ctx, mirrorPath, "diff", "--no-ext-diff", "--no-textconv", "--numstat", "--no-renames", fromRef, toRef, "--")
	if err != nil {
		return nil, err
	}
	patchRaw, truncated, err := runGitRaw(ctx, mirrorPath, []string{"GIT_OPTIONAL_LOCKS=0"}, maxBytes,
		"diff", "--no-ext-diff", "--no-textconv", "--no-color", fromRef, toRef, "--")
	if err != nil {
		return nil, err
	}

	statusByPath := make(map[string]string)
	for _, line := range strings.Split(statusOut, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) == 2 {
			statusByPath[parts[1]] = parts[0]
		}
	}

	files := make([]DiffFile, 0)
	for _, line := range strings.Split(numOut, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		addN, _ := strconv.Atoi(parts[0])
		delN, _ := strconv.Atoi(parts[1])
		p := parts[2]
		files = append(files, DiffFile{
			Path:      p,
			Status:    statusByPath[p],
			Additions: addN,
			Deletions: delN,
		})
	}

	return &DiffResult{
		ProjectID: projectID,
		FromRef:   fromRef,
		ToRef:     toRef,
		Files:     files,
		Patch:     string(patchRaw),
		Truncated: truncated,
	}, nil
}

// VerifyRootCommit verifies that expectedRootCommit is among the mirror's root commits
// to reject unrelated histories. Returns nil if expectedRootCommit is empty or the mirror
// has no commits yet.
func (m *MirrorManager) VerifyRootCommit(ctx context.Context, projectID, expectedRootCommit string) error {
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return err
	}
	expected := strings.ToLower(strings.TrimSpace(expectedRootCommit))
	if expected == "" {
		return nil
	}
	if err := ValidateRootCommit(expected); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(mirrorPath, "HEAD")); os.IsNotExist(err) {
		return newError(ErrCodeMirrorNotFound, fmt.Sprintf("mirror for project %q does not exist", projectID), ErrMirrorNotFound)
	}

	out, err := runGitReadOnly(ctx, mirrorPath, "rev-list", "--max-parents=0", "--all")
	if err != nil {
		return err
	}
	roots := strings.Fields(out)
	if len(roots) == 0 {
		return nil
	}
	for _, r := range roots {
		if strings.EqualFold(strings.TrimSpace(r), expected) {
			return nil
		}
	}
	return newError(
		ErrCodeRootCommitMismatch,
		fmt.Sprintf("project %q mirror root commit does not match expected %s", projectID, expected),
		ErrRootCommitMismatch,
	)
}
