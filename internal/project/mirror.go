package project

import (
	"cmp"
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

const (
	maxMirrorInspectCacheSize    = 256
	DefaultStaleTmpPackThreshold = 10 * time.Minute
)

// CleanStaleTmpPacks removes stale temporary pack files (objects/pack/tmp_*)
// and quarantine directories (objects/tmp_objdir-*) from a bare repository
// whose modification time is at least maxAge old (or all when maxAge <= 0)
// and that are not currently held open by any live process.
func CleanStaleTmpPacks(bareRepoPath string, maxAge time.Duration) (int, int64) {
	return cleanMirrorTmpArtifactsAt(context.Background(), bareRepoPath, maxAge, time.Now(), nil, nil)
}

func snapshotTmpPackNames(bareRepoPath string) map[string]struct{} {
	return SnapshotMirrorTmpArtifacts(bareRepoPath).packFiles
}

func cleanStaleTmpPacksAt(bareRepoPath string, maxAge time.Duration, now time.Time, skip map[string]struct{}) (int, int64) {
	return cleanMirrorTmpArtifactsAt(context.Background(), bareRepoPath, maxAge, now, skip, nil)
}

// CleanStaleTmpPacks removes stale temporary pack files and quarantine object
// directories from the mirror for projectID.
func (m *MirrorManager) CleanStaleTmpPacks(projectID string, maxAge time.Duration) (int, int64) {
	if m == nil {
		return 0, 0
	}
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return 0, 0
	}
	unlock := m.lockProject(projectID)
	defer unlock()
	return CleanStaleTmpPacks(mirrorPath, maxAge)
}

// CleanAllStaleTmpArtifacts sweeps all bare mirrors under m.mirrorsDir for
// stale temporary pack files and quarantine directories. Mirrors currently
// locked by an active git operation are skipped without blocking.
func (m *MirrorManager) CleanAllStaleTmpArtifacts(maxAge time.Duration) (int, int64) {
	if m == nil || strings.TrimSpace(m.mirrorsDir) == "" || m.mirrorsDir == "." {
		return 0, 0
	}
	entries, err := os.ReadDir(m.mirrorsDir)
	if err != nil {
		return 0, 0
	}
	var (
		totalRemoved   int
		totalReclaimed int64
	)
	for _, de := range entries {
		if !de.IsDir() || !strings.HasSuffix(de.Name(), ".git") {
			continue
		}
		projectID := strings.TrimSuffix(de.Name(), ".git")
		if ValidateProjectID(projectID) != nil {
			continue
		}
		mirrorPath, perr := m.MirrorPath(projectID)
		if perr != nil {
			continue
		}
		unlock, acquired := m.TryLockProject(projectID)
		if !acquired {
			continue
		}
		removed, reclaimed := CleanStaleTmpPacks(mirrorPath, maxAge)
		unlock()
		totalRemoved += removed
		totalReclaimed += reclaimed
	}
	return totalRemoved, totalReclaimed
}

type mirrorInspectCacheKey struct {
	projectID    string
	refNamespace string
}

type mirrorInspectCacheEntry struct {
	fingerprint string
	status      *MirrorStatus
}

type mirrorInspectWaiter struct {
	done        chan struct{}
	fingerprint string
	status      *MirrorStatus
	err         error
}

type mirrorRefsDigestKey struct {
	projectID    string
	refNamespace string
	includeHeads bool
}

type cachedMirrorRefsDigest struct {
	mirrorPath string
	tracker    *refsDigestStatTracker
	digest     string
	ok         bool
}

type mirrorLogCacheKey struct {
	projectID string
	commitSHA string
	limit     int
}

type mirrorDiffCacheKey struct {
	projectID string
	fromSHA   string
	toSHA     string
	maxBytes  int
}

type mirrorContextCacheKey struct {
	projectID string
	commitSHA string
	maxChars  int
}

type mirrorDefaultRefCacheKey struct {
	projectID       string
	preferredNodeID string
}

type cachedMirrorDefaultRef struct {
	fingerprint string
	ref         string
}

type cachedMirrorAllRoots struct {
	fingerprint string
	roots       []string
}

type MirrorManager struct {
	mirrorsDir        string
	mirrorsDirAbs     string
	mu                sync.Mutex
	locks             map[string]*sync.Mutex
	configured        map[string]bool
	inspectCacheMu    sync.Mutex
	inspectCache      map[mirrorInspectCacheKey]mirrorInspectCacheEntry
	inspectInFlight   map[mirrorInspectCacheKey]*mirrorInspectWaiter
	refsDigestCacheMu sync.RWMutex
	refsDigestCache   map[mirrorRefsDigestKey]*cachedMirrorRefsDigest
	readCacheMu       sync.RWMutex
	logCache          map[mirrorLogCacheKey][]CommitInfo
	diffCache         map[mirrorDiffCacheKey]*DiffResult
	allRootsCache     map[string]cachedMirrorAllRoots
	contextCache      map[mirrorContextCacheKey]*ProjectContext
	defaultRefCache   map[mirrorDefaultRefCacheKey]cachedMirrorDefaultRef
	cacheEpochMu      sync.RWMutex
	cacheEpoch        map[string]uint64
	fetchMetrics      MirrorFetchMetrics
}

func (m *MirrorManager) FetchMetrics() *MirrorFetchMetrics {
	if m == nil {
		return nil
	}
	return &m.fetchMetrics
}

func (m *MirrorManager) MirrorFetchSummary() MirrorFetchSummary {
	if m == nil {
		return MirrorFetchSummary{Event: MirrorFetchSummaryEvent}
	}
	return m.fetchMetrics.Snapshot()
}

func NewMirrorManager(mirrorsDir string) *MirrorManager {
	cleaned := filepath.Clean(strings.TrimSpace(mirrorsDir))
	var abs string
	if cleaned != "" && cleaned != "." {
		if a, err := filepath.Abs(cleaned); err == nil {
			abs = a
		}
	}
	return &MirrorManager{
		mirrorsDir:      cleaned,
		mirrorsDirAbs:   abs,
		locks:           make(map[string]*sync.Mutex),
		configured:      make(map[string]bool),
		inspectCache:    make(map[mirrorInspectCacheKey]mirrorInspectCacheEntry),
		inspectInFlight: make(map[mirrorInspectCacheKey]*mirrorInspectWaiter),
		refsDigestCache: make(map[mirrorRefsDigestKey]*cachedMirrorRefsDigest),
		logCache:        make(map[mirrorLogCacheKey][]CommitInfo),
		diffCache:       make(map[mirrorDiffCacheKey]*DiffResult),
		allRootsCache:   make(map[string]cachedMirrorAllRoots),
		contextCache:    make(map[mirrorContextCacheKey]*ProjectContext),
		defaultRefCache: make(map[mirrorDefaultRefCacheKey]cachedMirrorDefaultRef),
		cacheEpoch:      make(map[string]uint64),
	}
}
func (m *MirrorManager) InvalidateInspectCache(projectID string) {
	if m == nil {
		return
	}
	m.inspectCacheMu.Lock()
	for k := range m.inspectCache {
		if k.projectID == projectID {
			delete(m.inspectCache, k)
		}
	}
	m.inspectCacheMu.Unlock()

	m.refsDigestCacheMu.Lock()
	for k := range m.refsDigestCache {
		if k.projectID == projectID {
			delete(m.refsDigestCache, k)
		}
	}
	m.refsDigestCacheMu.Unlock()

	m.readCacheMu.Lock()
	for k := range m.logCache {
		if k.projectID == projectID {
			delete(m.logCache, k)
		}
	}
	for k := range m.diffCache {
		if k.projectID == projectID {
			delete(m.diffCache, k)
		}
	}
	delete(m.allRootsCache, projectID)
	for k := range m.contextCache {
		if k.projectID == projectID {
			delete(m.contextCache, k)
		}
	}
	for k := range m.defaultRefCache {
		if k.projectID == projectID {
			delete(m.defaultRefCache, k)
		}
	}
	m.readCacheMu.Unlock()

	m.cacheEpochMu.Lock()
	if m.cacheEpoch == nil {
		m.cacheEpoch = make(map[string]uint64)
	}
	m.cacheEpoch[projectID]++
	m.cacheEpochMu.Unlock()
}
func (m *MirrorManager) mirrorCacheEpoch(projectID string) uint64 {
	if m == nil {
		return 0
	}
	m.cacheEpochMu.RLock()
	epoch := m.cacheEpoch[projectID]
	m.cacheEpochMu.RUnlock()
	return epoch
}
func NewMirrorManagerFromStateDir(stateDir string) *MirrorManager {
	return NewMirrorManager(filepath.Join(strings.TrimSpace(stateDir), "mirrors"))
}
func (m *MirrorManager) MirrorsDir() string { return m.mirrorsDir }

// LockProject acquires the per-project mirror mutex so callers that execute
// direct git operations against a mirror repository serialize against
// FetchUpstream, receive-pack, and concurrent peer mirror syncs.
func (m *MirrorManager) LockProject(projectID string) func() {
	return m.lockProject(projectID)
}

// TryLockProject attempts to acquire the per-project mirror mutex without
// blocking. Returns (unlock, true) when acquired, or (nil, false) if busy.
func (m *MirrorManager) TryLockProject(projectID string) (func(), bool) {
	m.mu.Lock()
	pm, ok := m.locks[projectID]
	if !ok {
		pm = &sync.Mutex{}
		m.locks[projectID] = pm
	}
	m.mu.Unlock()
	if !pm.TryLock() {
		return nil, false
	}
	return pm.Unlock, true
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
func (m *MirrorManager) MirrorPath(projectID string) (string, error) {
	if err := ValidateProjectID(projectID); err != nil {
		return "", err
	}
	if strings.TrimSpace(m.mirrorsDir) == "" || m.mirrorsDir == "." {
		return "", newError(ErrCodeInvalidConfig, "mirrors directory is not configured", nil)
	}
	baseAbs := m.mirrorsDirAbs
	if baseAbs == "" {
		var err error
		baseAbs, err = filepath.Abs(m.mirrorsDir)
		if err != nil {
			return "", err
		}
	}
	target := filepath.Join(baseAbs, projectID+".git")
	if rel, err := filepath.Rel(baseAbs, target); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || strings.Contains(rel, string(os.PathSeparator)) {
		return "", newError(ErrCodeInvalidProjectID, fmt.Sprintf("project id %q escapes mirrors directory", projectID), nil)
	}
	return target, nil
}
func (m *MirrorManager) MirrorExists(projectID string) bool {
	p, err := m.MirrorPath(projectID)
	if err != nil {
		return false
	}
	info, err := os.Stat(filepath.Join(p, "HEAD"))
	return err == nil && !info.IsDir()
}
func (m *MirrorManager) EnsureMirror(ctx context.Context, projectID string) (string, error) {
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	alreadyConfigured := m.configured[mirrorPath]
	m.mu.Unlock()
	if alreadyConfigured {
		if info, serr := os.Stat(filepath.Join(mirrorPath, "HEAD")); serr == nil && !info.IsDir() {
			return mirrorPath, nil
		}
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
			if _, err2 := runGit(ctx, "", nil, nil, "init", "--bare", mirrorPath); err2 != nil {
				return "", err2
			}
		}
	}
	settings := [][2]string{{"core.logAllRefUpdates", "true"}, {"core.hooksPath", os.DevNull}, {"receive.denyNonFastForwards", "false"}, {"receive.denyDeletes", "false"}, {"http.receivepack", "true"}, {"uploadpack.allowFilter", "true"}, {"uploadpack.allowAnySHA1InWant", "true"}}
	for _, kv := range settings {
		if _, err := runGit(ctx, mirrorPath, nil, nil, "config", kv[0], kv[1]); err != nil {
			return "", err
		}
	}
	_, _ = CleanStaleTmpPacks(mirrorPath, DefaultStaleTmpPackThreshold)
	m.mu.Lock()
	zzIf(m.configured == nil, func() { m.configured = make(map[string]bool) })
	m.configured[mirrorPath] = true
	m.mu.Unlock()
	return mirrorPath, nil
}
func (m *MirrorManager) DeleteMirror(projectID string) error {
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return err
	}
	unlock := m.lockProject(projectID)
	defer unlock()
	m.mu.Lock()
	delete(m.configured, mirrorPath)
	m.mu.Unlock()
	m.InvalidateInspectCache(projectID)
	if err := os.RemoveAll(mirrorPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
func (m *MirrorManager) mirrorRefsDigestTracked(projectID, mirrorPath, ns string, includeHeads bool) (string, bool) {
	cacheKey := mirrorRefsDigestKey{projectID: projectID, refNamespace: ns, includeHeads: includeHeads}
	m.refsDigestCacheMu.RLock()
	cached := m.refsDigestCache[cacheKey]
	m.refsDigestCacheMu.RUnlock()
	if cached != nil && cached.mirrorPath == mirrorPath && cached.tracker.isValid() {
		return cached.digest, cached.ok
	}
	var prefixes []string
	if ns == "*" {
		prefixes = []string{"refs"}
	} else if includeHeads {
		prefixes = []string{ns, UpstreamRefsPrefix, "refs/heads"}
	} else {
		prefixes = []string{ns, UpstreamRefsPrefix}
	}
	digest, ok, tracker := computeRefsDigestBareTracked(mirrorPath, prefixes)
	if ok && tracker != nil && tracker.trackable {
		m.refsDigestCacheMu.Lock()
		if m.refsDigestCache == nil {
			m.refsDigestCache = make(map[mirrorRefsDigestKey]*cachedMirrorRefsDigest)
		}
		zzIf(len(m.refsDigestCache) >= maxMirrorInspectCacheSize, func() { clear(m.refsDigestCache) })
		m.refsDigestCache[cacheKey] = &cachedMirrorRefsDigest{
			mirrorPath: mirrorPath,
			tracker:    tracker,
			digest:     digest,
			ok:         ok,
		}
		m.refsDigestCacheMu.Unlock()
	}
	return digest, ok
}
func (m *MirrorManager) MirrorRefsDigest(projectID, refNamespace string) (string, bool) {
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return "", false
	}
	ns, err := NormalizeRefNamespace(refNamespace)
	if err != nil {
		return "", false
	}
	return m.mirrorRefsDigestTracked(projectID, mirrorPath, ns, false)
}

// MirrorPrefixRefsDigest computes a deterministic digest of refs under a
// specific prefix (such as "refs/nodes/<nodeID>") in projectID's bare mirror.
func (m *MirrorManager) MirrorPrefixRefsDigest(ctx context.Context, projectID, prefix string) (string, bool) {
	if m == nil {
		return "", false
	}
	cleanPrefix := strings.TrimRight(strings.TrimSpace(prefix), "/")
	if cleanPrefix == "" {
		return "", false
	}
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return "", false
	}
	if digest, ok := computeRefsDigestFast(mirrorPath, []string{cleanPrefix}); ok {
		return digest, true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return mirrorPrefixDigest(ctx, mirrorPath, cleanPrefix), true
}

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

func (m *MirrorManager) CloneBareFromUpstream(ctx context.Context, projectID, upstreamURL, credEnvVar string) (*UpstreamFetchResult, error) {
	if strings.TrimSpace(upstreamURL) == "" {
		return nil, newError(ErrCodeInvalidRemoteURL, "upstream URL is required", nil)
	}
	return m.fetchUpstreamInternal(ctx, projectID, upstreamURL, credEnvVar, true)
}
func (m *MirrorManager) FetchUpstream(ctx context.Context, projectID, upstreamURL, credEnvVar string) (*UpstreamFetchResult, error) {
	return m.fetchUpstreamInternal(ctx, projectID, upstreamURL, credEnvVar, false)
}
func (m *MirrorManager) fetchUpstreamInternal(ctx context.Context, projectID, upstreamURL, credEnvVar string, ensureIfMissing bool) (res *UpstreamFetchResult, retErr error) {
	fetchStart := time.Now()
	defer func() {
		changed := res != nil && res.Changed
		m.fetchMetrics.RecordFetch(time.Since(fetchStart), changed, retErr)
	}()
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return nil, err
	}
	if upstreamURL = strings.TrimSpace(upstreamURL); upstreamURL != "" {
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
	authCfg := gitAuthConfig{CredEnvVar: credEnvVar}
	if strings.TrimSpace(credEnvVar) != "" {
		authCfg.ForceHTTPURL = effectiveURL
	}
	authEnv, err := prepareGitAuth(authCfg)
	if err != nil {
		return nil, err
	}
	defer func() {
		if authEnv != nil {
			authEnv.cleanup()
		}
	}()
	preTmp := SnapshotMirrorTmpArtifacts(mirrorPath)
	if _, err = runGit(ctx, mirrorPath, authEnv.extraEnv, authEnv.secrets, "fetch", "--prune", "--no-tags", UpstreamRemoteName, "+refs/heads/*:refs/upstream/heads/*", "+refs/tags/*:refs/upstream/tags/*"); err != nil {
		if authCfg.ForceHTTPURL == "" && isLikelySSHRewriteError(err) {
			if _, _, isHTTP := httpInsteadOfOverride(effectiveURL); isHTTP {
				if retryAuth, rerr := prepareGitAuth(gitAuthConfig{CredEnvVar: credEnvVar, ForceHTTPURL: effectiveURL}); rerr == nil {
					if _, retryErr := runGit(ctx, mirrorPath, retryAuth.extraEnv, retryAuth.secrets, "fetch", "--prune", "--no-tags", UpstreamRemoteName, "+refs/heads/*:refs/upstream/heads/*", "+refs/tags/*:refs/upstream/tags/*"); retryErr == nil {
						authEnv.cleanup()
						authEnv = retryAuth
						err = nil
					} else {
						retryAuth.cleanup()
					}
				}
			}
		}
	}
	if err != nil {
		_, _ = CleanOrphanMirrorTmpArtifacts(mirrorPath, preTmp)
		_, _ = CleanStaleTmpPacks(mirrorPath, DefaultStaleTmpPackThreshold)
		return nil, newError(ErrCodeUpstreamSyncFailed, fmt.Sprintf("fetch upstream for project %q failed: %s", projectID, err.Error()), err)
	}
	defaultBranch := detectUpstreamDefaultBranch(ctx, mirrorPath, authEnv, effectiveURL)
	if defaultBranch != "" {
		if _, err := runGit(ctx, mirrorPath, nil, nil, "symbolic-ref", "refs/upstream/HEAD", "refs/upstream/heads/"+defaultBranch); err != nil {
		}
	}
	afterDigest, branches, tags := mirrorPrefixDigest(ctx, mirrorPath, UpstreamRefsPrefix), listPrefixRefNames(ctx, mirrorPath, "refs/upstream/heads"), listPrefixRefNames(ctx, mirrorPath, "refs/upstream/tags")
	m.InvalidateInspectCache(projectID)
	zzIf(defaultBranch == "", func() { defaultBranch = guessDefaultBranch(branches) })
	rootCommit := detectMirrorRootCommit(ctx, mirrorPath, defaultBranch)
	return &UpstreamFetchResult{ProjectID: projectID, UpstreamURL: SanitizeURL(effectiveURL), DefaultBranch: defaultBranch, RootCommit: rootCommit, BranchCount: len(branches), TagCount: len(tags), Changed: beforeDigest != afterDigest, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}, nil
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
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "ref: refs/heads/") {
			rest := strings.TrimPrefix(line, "ref: refs/heads/")
			branch, _, _ := strings.Cut(rest, "\t")
			if branch = strings.TrimSpace(branch); branch != "" && ValidateBranchName(branch) == nil {
				return branch
			}
		}
	}
	return ""
}
func mirrorPrefixDigest(ctx context.Context, mirrorPath, prefix string) string {
	if digest, ok := computeRefsDigestFast(mirrorPath, []string{prefix}); ok {
		return digest
	}
	out, err := runGitReadOnly(ctx, mirrorPath, "for-each-ref", "--format=%(refname) %(objectname)", prefix)
	if err != nil || strings.TrimSpace(out) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(out))
	return hex.EncodeToString(sum[:])
}
func listPrefixRefNames(ctx context.Context, mirrorPath, prefix string) []string {
	if refs, ok := readRefsByPrefixFast(mirrorPath, []string{prefix}); ok {
		if len(refs) == 0 {
			return nil
		}
		strip := strings.TrimRight(prefix, "/") + "/"
		names := make([]string, 0, len(refs))
		for refName := range refs {
			if strings.HasPrefix(refName, strip) {
				names = append(names, strings.TrimPrefix(refName, strip))
			}
		}
		sort.Strings(names)
		return names
	}
	out, err := runGitReadOnly(ctx, mirrorPath, "for-each-ref", "--format=%(refname)", prefix)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	strip := strings.TrimRight(prefix, "/") + "/"
	var names []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		zzIf(strings.HasPrefix(line, strip), func() { names = append(names, strings.TrimPrefix(line, strip)) })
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

type mirrorRootCommitCacheKey struct {
	mirrorPath string
	targetSHA  string
}

const maxMirrorRootCommitCacheSize = 512

var (
	mirrorRootCommitCacheMu sync.RWMutex
	mirrorRootCommitCache   = make(map[mirrorRootCommitCacheKey]string)
)

func detectMirrorRootCommit(ctx context.Context, mirrorPath, defaultBranch string) string {
	candidates := make([]string, 0, 4)
	zzIf(defaultBranch != "", func() { candidates = append(candidates, "refs/upstream/heads/"+defaultBranch) })
	candidates = append(candidates, "refs/upstream/heads/main", "refs/upstream/heads/master")
	for _, ref := range candidates {
		if targetSHA, ok := resolveRefSHAFast(mirrorPath, ref); ok && targetSHA != "" {
			ck := mirrorRootCommitCacheKey{mirrorPath: mirrorPath, targetSHA: targetSHA}
			mirrorRootCommitCacheMu.RLock()
			cached, hit := mirrorRootCommitCache[ck]
			mirrorRootCommitCacheMu.RUnlock()
			if hit {
				return cached
			}
			if sha, err := runGitReadOnly(ctx, mirrorPath, "rev-list", "--max-parents=0", "--first-parent", targetSHA, "--"); err == nil {
				if root := lastNonEmptyLine(sha); root != "" {
					mirrorRootCommitCacheMu.Lock()
					if len(mirrorRootCommitCache) >= maxMirrorRootCommitCacheSize {
						clear(mirrorRootCommitCache)
					}
					mirrorRootCommitCache[ck] = root
					mirrorRootCommitCacheMu.Unlock()
					return root
				}
			}
			continue
		}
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
	if tBest, err2 := time.Parse(time.RFC3339, best); err1 == nil && err2 == nil {
		return tCand.After(tBest)
	}
	return cand > best
}
func equalTimestamp(a, b string) bool {
	if a == b {
		return true
	}
	tA, err1 := time.Parse(time.RFC3339, a)
	if tB, err2 := time.Parse(time.RFC3339, b); err1 == nil && err2 == nil {
		return tA.Equal(tB)
	}
	return false
}
func lastNonEmptyLine(s string) string {
	var last string
	for _, line := range strings.Split(s, "\n") {
		zzSet((strings.TrimSpace(line)) != "", &last, strings.TrimSpace(line))
	}
	return last
}

type RefInfo struct {
	Name        string `json:"name"`
	FullRef     string `json:"fullRef"`
	SHA         string `json:"sha"`
	ShortSHA    string `json:"shortSha"`
	Author      string `json:"author,omitempty"`
	Subject     string `json:"subject,omitempty"`
	CommittedAt string `json:"committedAt,omitempty"`
}
type NodeMirrorState struct {
	NodeID          string    `json:"nodeId"`
	Branches        []RefInfo `json:"branches"`
	Tags            []RefInfo `json:"tags,omitempty"`
	WIPRefs         []RefInfo `json:"wipRefs,omitempty"`
	TaskBases       []RefInfo `json:"taskBases,omitempty"`
	TaskCheckpoints []RefInfo `json:"taskCheckpoints,omitempty"`
	UpdatedAt       string    `json:"updatedAt,omitempty"`
}
type UpstreamMirrorState struct {
	URL           string    `json:"url,omitempty"`
	DefaultBranch string    `json:"defaultBranch,omitempty"`
	Branches      []RefInfo `json:"branches"`
	Tags          []RefInfo `json:"tags,omitempty"`
	UpdatedAt     string    `json:"updatedAt,omitempty"`
}
type BranchNodeComparison struct {
	NodeID      string `json:"nodeId"`
	FullRef     string `json:"fullRef"`
	SHA         string `json:"sha"`
	ShortSHA    string `json:"shortSha"`
	Ahead       int    `json:"ahead"`
	Behind      int    `json:"behind"`
	Status      string `json:"status"`
	CommittedAt string `json:"committedAt,omitempty"`
}
type BranchComparison struct {
	Branch        string                 `json:"branch"`
	BaselineRef   string                 `json:"baselineRef"`
	BaselineName  string                 `json:"baselineName"`
	BaselineSHA   string                 `json:"baselineSha"`
	Diverged      bool                   `json:"diverged"`
	DivergedPeers []string               `json:"divergedPeers,omitempty"`
	WIPPeers      []string               `json:"wipPeers,omitempty"`
	Nodes         []BranchNodeComparison `json:"nodes"`
}
type MirrorStatus struct {
	ProjectID        string               `json:"projectId"`
	Exists           bool                 `json:"exists"`
	DefaultBranch    string               `json:"defaultBranch,omitempty"`
	RootCommit       string               `json:"rootCommit,omitempty"`
	UpdatedAt        string               `json:"updatedAt,omitempty"`
	Upstream         *UpstreamMirrorState `json:"upstream,omitempty"`
	Nodes            []NodeMirrorState    `json:"nodes"`
	Comparisons      []BranchComparison   `json:"comparisons,omitempty"`
	DivergedBranches []string             `json:"divergedBranches,omitempty"`
	WIPRefCount      int                  `json:"wipRefCount,omitempty"`
}

func cloneMirrorStatus(src *MirrorStatus) *MirrorStatus {
	if src == nil {
		return nil
	}
	cp := *src
	if src.Upstream != nil {
		up := *src.Upstream
		if src.Upstream.Branches != nil {
			up.Branches = append([]RefInfo(nil), src.Upstream.Branches...)
		}
		if src.Upstream.Tags != nil {
			up.Tags = append([]RefInfo(nil), src.Upstream.Tags...)
		}
		cp.Upstream = &up
	}
	if src.Nodes != nil {
		cp.Nodes = make([]NodeMirrorState, len(src.Nodes))
		for i, n := range src.Nodes {
			ncp := n
			if n.Branches != nil {
				ncp.Branches = append([]RefInfo(nil), n.Branches...)
			}
			if n.Tags != nil {
				ncp.Tags = append([]RefInfo(nil), n.Tags...)
			}
			if n.WIPRefs != nil {
				ncp.WIPRefs = append([]RefInfo(nil), n.WIPRefs...)
			}
			if n.TaskBases != nil {
				ncp.TaskBases = append([]RefInfo(nil), n.TaskBases...)
			}
			if n.TaskCheckpoints != nil {
				ncp.TaskCheckpoints = append([]RefInfo(nil), n.TaskCheckpoints...)
			}
			cp.Nodes[i] = ncp
		}
	}
	if src.Comparisons != nil {
		cp.Comparisons = make([]BranchComparison, len(src.Comparisons))
		for i, c := range src.Comparisons {
			ccp := c
			if c.Nodes != nil {
				ccp.Nodes = append([]BranchNodeComparison(nil), c.Nodes...)
			}
			if c.DivergedPeers != nil {
				ccp.DivergedPeers = append([]string(nil), c.DivergedPeers...)
			}
			if c.WIPPeers != nil {
				ccp.WIPPeers = append([]string(nil), c.WIPPeers...)
			}
			cp.Comparisons[i] = ccp
		}
	}
	if src.DivergedBranches != nil {
		cp.DivergedBranches = append([]string(nil), src.DivergedBranches...)
	}
	return &cp
}
func (m *MirrorManager) computeMirrorInspectFingerprint(projectID, mirrorPath, ns string) (string, bool) {
	refsDigest, ok := m.mirrorRefsDigestTracked(projectID, mirrorPath, ns, true)
	if !ok {
		return "", false
	}
	var upHeadRaw string
	if raw, err := readSmallFileTrimmed(filepath.Join(mirrorPath, "refs", "upstream", "HEAD")); err == nil {
		upHeadRaw = raw
	}
	var cfgMTime, cfgSize int64
	if fi, err := os.Stat(filepath.Join(mirrorPath, "config")); err == nil {
		cfgMTime = fi.ModTime().UnixNano()
		cfgSize = fi.Size()
	}
	var headRaw string
	if raw, err := readSmallFileTrimmed(filepath.Join(mirrorPath, "HEAD")); err == nil {
		headRaw = raw
	}
	return fmt.Sprintf("%s\x00%s\x00%s\x00%d:%d\x00%s", ns, refsDigest, upHeadRaw, cfgMTime, cfgSize, headRaw), true
}
func (m *MirrorManager) InspectMirror(ctx context.Context, projectID string) (*MirrorStatus, error) {
	return m.InspectMirrorWithNamespace(ctx, projectID, DefaultRefNamespace)
}
func (m *MirrorManager) InspectMirrorWithNamespace(ctx context.Context, projectID, refNamespace string) (*MirrorStatus, error) {
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return nil, err
	}
	ns, err := NormalizeRefNamespace(refNamespace)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(mirrorPath, "HEAD")); os.IsNotExist(err) {
		m.InvalidateInspectCache(projectID)
		return &MirrorStatus{ProjectID: projectID, Nodes: []NodeMirrorState{}}, nil
	}
	cacheKey := mirrorInspectCacheKey{projectID: projectID, refNamespace: ns}
	fp, fpOK := m.computeMirrorInspectFingerprint(projectID, mirrorPath, ns)
	var wait *mirrorInspectWaiter
	if fpOK {
		m.inspectCacheMu.Lock()
		if ent, hit := m.inspectCache[cacheKey]; hit && ent.fingerprint == fp {
			cached := cloneMirrorStatus(ent.status)
			m.inspectCacheMu.Unlock()
			return cached, nil
		}
		if pending, ok := m.inspectInFlight[cacheKey]; ok && pending.fingerprint == fp {
			m.inspectCacheMu.Unlock()
			select {
			case <-pending.done:
				if pending.err != nil {
					return nil, pending.err
				}
				return cloneMirrorStatus(pending.status), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if m.inspectInFlight == nil {
			m.inspectInFlight = make(map[mirrorInspectCacheKey]*mirrorInspectWaiter)
		}
		wait = &mirrorInspectWaiter{done: make(chan struct{}), fingerprint: fp}
		m.inspectInFlight[cacheKey] = wait
		m.inspectCacheMu.Unlock()
	}
	status, inspectErr := inspectMirrorUncached(ctx, mirrorPath, projectID, ns)
	if wait != nil {
		var cachedCopy *MirrorStatus
		if inspectErr == nil {
			cachedCopy = cloneMirrorStatus(status)
		}
		wait.status, wait.err = cachedCopy, inspectErr
		m.inspectCacheMu.Lock()
		if inspectErr == nil {
			if m.inspectCache == nil {
				m.inspectCache = make(map[mirrorInspectCacheKey]mirrorInspectCacheEntry)
			}
			zzIf(len(m.inspectCache) >= maxMirrorInspectCacheSize, func() { clear(m.inspectCache) })
			m.inspectCache[cacheKey] = mirrorInspectCacheEntry{fingerprint: fp, status: cachedCopy}
		}
		if m.inspectInFlight[cacheKey] == wait {
			delete(m.inspectInFlight, cacheKey)
		}
		close(wait.done)
		m.inspectCacheMu.Unlock()
	}
	return status, inspectErr
}
func inspectMirrorUncached(ctx context.Context, mirrorPath, projectID, ns string) (*MirrorStatus, error) {
	status := &MirrorStatus{ProjectID: projectID, Exists: true, Nodes: []NodeMirrorState{}}
	out, err := runGitReadOnly(ctx, mirrorPath, "for-each-ref", "--format=%(refname)%1f%(if)%(*objectname)%(then)%(*objectname)%(else)%(objectname)%(end)%1f%(creatordate:iso-strict)%1f%(authorname)%1f%(subject)")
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
		fullRef, sha, committedAt, author, subject := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), "", "", ""
		zzIf(len(parts) > 2, func() { committedAt = normalizeTimestampUTC(parts[2]) })
		zzIf(len(parts) > 3, func() { author = strings.TrimSpace(parts[3]) })
		zzIf(len(parts) > 4, func() { subject = strings.TrimSpace(parts[4]) })
		zzIf(isAfterTimestamp(committedAt, latestUpdated), func() { latestUpdated = committedAt })
		shortSHA := sha
		zzIf(len(shortSHA) > 7, func() { shortSHA = shortSHA[:7] })
		switch {
		case strings.HasPrefix(fullRef, "refs/upstream/heads/"):
			upBranches = append(upBranches, RefInfo{Name: strings.TrimPrefix(fullRef, "refs/upstream/heads/"), FullRef: fullRef, SHA: sha, ShortSHA: shortSHA, Author: author, Subject: subject, CommittedAt: committedAt})
		case strings.HasPrefix(fullRef, "refs/upstream/tags/"):
			upTags = append(upTags, RefInfo{Name: strings.TrimPrefix(fullRef, "refs/upstream/tags/"), FullRef: fullRef, SHA: sha, ShortSHA: shortSHA, Author: author, Subject: subject, CommittedAt: committedAt})
		case strings.HasPrefix(fullRef, nsPrefix):
			rest := strings.TrimPrefix(fullRef, nsPrefix)
			nodeID, sub, ok := strings.Cut(rest, "/")
			if !ok || nodeID == "" {
				continue
			}
			nm, exists := nodeMap[nodeID]
			if !exists {
				nm = &NodeMirrorState{NodeID: nodeID, Branches: []RefInfo{}}
				nodeMap[nodeID] = nm
			}
			zzIf(isAfterTimestamp(committedAt, nm.UpdatedAt), func() { nm.UpdatedAt = committedAt })
			switch {
			case strings.HasPrefix(sub, "heads/"):
				nm.Branches = append(nm.Branches, RefInfo{Name: strings.TrimPrefix(sub, "heads/"), FullRef: fullRef, SHA: sha, ShortSHA: shortSHA, Author: author, Subject: subject, CommittedAt: committedAt})
			case strings.HasPrefix(sub, "tags/"):
				nm.Tags = append(nm.Tags, RefInfo{Name: strings.TrimPrefix(sub, "tags/"), FullRef: fullRef, SHA: sha, ShortSHA: shortSHA, Author: author, Subject: subject, CommittedAt: committedAt})
			case strings.HasPrefix(sub, "wip/"):
				nm.WIPRefs = append(nm.WIPRefs, RefInfo{Name: strings.TrimPrefix(sub, "wip/"), FullRef: fullRef, SHA: sha, ShortSHA: shortSHA, Author: author, Subject: subject, CommittedAt: committedAt})
			case strings.HasPrefix(sub, MirrorTaskBaseSubPrefix+"/"):
				nm.TaskBases = append(nm.TaskBases, RefInfo{Name: strings.TrimPrefix(sub, MirrorTaskBaseSubPrefix+"/"), FullRef: fullRef, SHA: sha, ShortSHA: shortSHA, Author: author, Subject: subject, CommittedAt: committedAt})
			case strings.HasPrefix(sub, MirrorTaskCheckpointSubPrefix+"/"):
				nm.TaskCheckpoints = append(nm.TaskCheckpoints, RefInfo{Name: strings.TrimPrefix(sub, MirrorTaskCheckpointSubPrefix+"/"), FullRef: fullRef, SHA: sha, ShortSHA: shortSHA, Author: author, Subject: subject, CommittedAt: committedAt})
			}
		}
	}
	var upURL string
	if rawURL, found, ok := readRemoteURLFromCommonDir(mirrorPath, UpstreamRemoteName); ok {
		if found {
			upURL = rawURL
		}
	} else {
		upURL, _ = runGitReadOnly(ctx, mirrorPath, "config", "--get", "remote."+UpstreamRemoteName+".url")
	}
	if upURL = SanitizeURL(strings.TrimSpace(upURL)); upURL != "" || len(upBranches) > 0 || len(upTags) > 0 {
		upDefault := ""
		if !hasReftable(mirrorPath) {
			if _, sym, found := resolveRefValueFast(mirrorPath, "refs/upstream/HEAD"); found && sym != "" {
				upDefault = strings.TrimPrefix(sym, "refs/upstream/heads/")
			}
		} else if sym, err := runGitReadOnly(ctx, mirrorPath, "symbolic-ref", "-q", "refs/upstream/HEAD"); err == nil {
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
			zzIf(isAfterTimestamp(r.CommittedAt, upUpdated), func() { upUpdated = r.CommittedAt })
		}
		for _, r := range upTags {
			zzIf(isAfterTimestamp(r.CommittedAt, upUpdated), func() { upUpdated = r.CommittedAt })
		}
		zzIf(upBranches == nil, func() { upBranches = []RefInfo{} })
		status.Upstream = &UpstreamMirrorState{URL: upURL, DefaultBranch: upDefault, Branches: upBranches, Tags: upTags, UpdatedAt: upUpdated}
		status.DefaultBranch = cmp.Or(status.DefaultBranch, upDefault)
	}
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
	for _, n := range status.Nodes {
		status.WIPRefCount += len(n.WIPRefs)
	}
	for _, c := range status.Comparisons {
		if c.Diverged {
			status.DivergedBranches = append(status.DivergedBranches, c.Branch)
		}
	}
	return status, nil
}
func computeBranchComparisons(ctx context.Context, mirrorPath string, upstream *UpstreamMirrorState, nodes []NodeMirrorState) []BranchComparison {
	type nodeTip struct {
		nodeID string
		ref    RefInfo
	}
	byBranch := make(map[string][]nodeTip)
	wipByBranch := make(map[string]map[string]bool)
	for _, n := range nodes {
		for _, b := range n.Branches {
			byBranch[b.Name] = append(byBranch[b.Name], nodeTip{nodeID: n.NodeID, ref: b})
		}
		for _, w := range n.WIPRefs {
			if wipByBranch[w.Name] == nil {
				wipByBranch[w.Name] = make(map[string]bool)
			}
			wipByBranch[w.Name][n.NodeID] = true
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
	compareBranch := func(bName string) (BranchComparison, bool) {
		tips := byBranch[bName]
		upRef, hasUp := upByBranch[bName]
		var baseRef, baseName, baseSHA string
		if hasUp {
			baseRef, baseName, baseSHA = upRef.FullRef, UpstreamRemoteName, upRef.SHA
		} else if len(tips) > 0 {
			best := tips[0]
			for _, cand := range tips[1:] {
				if cand.ref.SHA != best.ref.SHA {
					leftOnly, rightOnly := revListLeftRightCount(ctx, mirrorPath, best.ref.SHA, cand.ref.SHA)
					if leftOnly == 0 && rightOnly > 0 {
						best = cand
						continue
					}
					if rightOnly == 0 && leftOnly > 0 {
						continue
					}
				}
				zzIf(isAfterTimestamp(cand.ref.CommittedAt, best.ref.CommittedAt) || (equalTimestamp(cand.ref.CommittedAt, best.ref.CommittedAt) && cand.nodeID < best.nodeID), func() { best = cand })
			}
			baseRef, baseName, baseSHA = best.ref.FullRef, best.nodeID, best.ref.SHA
		} else {
			return BranchComparison{}, false
		}
		comp := BranchComparison{Branch: bName, BaselineRef: baseRef, BaselineName: baseName, BaselineSHA: baseSHA, Nodes: make([]BranchNodeComparison, 0, len(tips))}
		if wipSet := wipByBranch[bName]; len(wipSet) > 0 {
			wipPeers := make([]string, 0, len(wipSet))
			for id := range wipSet {
				wipPeers = append(wipPeers, id)
			}
			sort.Strings(wipPeers)
			comp.WIPPeers = wipPeers
		}
		divergedSet := make(map[string]bool)
		for _, t := range tips {
			ahead, behind, st := 0, 0, "synced"
			if t.ref.SHA != baseSHA {
				behind, ahead = revListLeftRightCount(ctx, mirrorPath, baseSHA, t.ref.SHA)
				switch {
				case ahead > 0 && behind > 0:
					st, comp.Diverged = "diverged", true
					divergedSet[t.nodeID] = true
				case ahead > 0:
					st = "ahead"
				case behind > 0:
					st = "behind"
				}
			}
			comp.Nodes = append(comp.Nodes, BranchNodeComparison{NodeID: t.nodeID, FullRef: t.ref.FullRef, SHA: t.ref.SHA, ShortSHA: t.ref.ShortSHA, Ahead: ahead, Behind: behind, Status: st, CommittedAt: t.ref.CommittedAt})
		}
		if len(tips) > 1 {
			for i := 0; i < len(tips); i++ {
				ni := comp.Nodes[i]
				for j := i + 1; j < len(tips); j++ {
					if tips[i].ref.SHA == tips[j].ref.SHA {
						continue
					}
					nj := comp.Nodes[j]
					// If one tip is strictly ahead of baseline and the other is strictly behind (or equal to) baseline,
					// they lie on a linear ancestor chain through baseline and cannot be diverged.
					if (ni.Ahead > 0 && ni.Behind == 0 && nj.Ahead == 0) ||
						(nj.Ahead > 0 && nj.Behind == 0 && ni.Ahead == 0) {
						continue
					}
					if left, right := revListLeftRightCount(ctx, mirrorPath, tips[i].ref.SHA, tips[j].ref.SHA); left > 0 && right > 0 {
						comp.Diverged = true
						divergedSet[tips[i].nodeID] = true
						divergedSet[tips[j].nodeID] = true
					}
				}
			}
		}
		if len(divergedSet) > 0 {
			peers := make([]string, 0, len(divergedSet))
			for id := range divergedSet {
				peers = append(peers, id)
			}
			sort.Strings(peers)
			comp.DivergedPeers = peers
		}
		return comp, true
	}
	if len(branchNames) < 4 {
		for _, bName := range branchNames {
			if comp, ok := compareBranch(bName); ok {
				out = append(out, comp)
			}
		}
		return out
	}
	results := make([]BranchComparison, len(branchNames))
	valid := make([]bool, len(branchNames))
	workers := min(8, len(branchNames))
	jobs := make(chan int, len(branchNames))
	for i := range branchNames {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if comp, ok := compareBranch(branchNames[idx]); ok {
					results[idx] = comp
					valid[idx] = true
				}
			}
		}()
	}
	wg.Wait()
	for i := range branchNames {
		if valid[i] {
			out = append(out, results[i])
		}
	}
	return out
}

type revListCountCacheKey struct {
	dir  string
	shaA string
	shaB string
}

type revListCountCacheVal struct {
	leftOnly  int
	rightOnly int
}

const maxRevListCountCacheSize = 8192

var (
	revListCountCacheMu sync.RWMutex
	revListCountCache   = make(map[revListCountCacheKey]revListCountCacheVal)
)

func revListLeftRightCount(ctx context.Context, dir, leftRef, rightRef string) (leftOnly, rightOnly int) {
	cacheable := isHexSHA(leftRef) && isHexSHA(rightRef)
	var ck revListCountCacheKey
	swapped := false
	if cacheable {
		if leftRef <= rightRef {
			ck = revListCountCacheKey{dir: dir, shaA: leftRef, shaB: rightRef}
		} else {
			ck = revListCountCacheKey{dir: dir, shaA: rightRef, shaB: leftRef}
			swapped = true
		}
		revListCountCacheMu.RLock()
		val, ok := revListCountCache[ck]
		revListCountCacheMu.RUnlock()
		if ok {
			if swapped {
				return val.rightOnly, val.leftOnly
			}
			return val.leftOnly, val.rightOnly
		}
	}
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
	if cacheable {
		val := revListCountCacheVal{leftOnly: leftOnly, rightOnly: rightOnly}
		if swapped {
			val = revListCountCacheVal{leftOnly: rightOnly, rightOnly: leftOnly}
		}
		revListCountCacheMu.Lock()
		if len(revListCountCache) >= maxRevListCountCacheSize {
			clear(revListCountCache)
		}
		revListCountCache[ck] = val
		revListCountCacheMu.Unlock()
	}
	return leftOnly, rightOnly
}

type CommitInfo struct {
	SHA      string `json:"sha"`
	ShortSHA string `json:"shortSha"`
	Author   string `json:"author"`
	Email    string `json:"email"`
	Date     string `json:"date"`
	Subject  string `json:"subject"`
}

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
	zzIf(limit <= 0, func() { limit = DefaultLogLimit })
	limit = min(limit, MaxLogLimit)

	resolvedSHA, shaOK := resolveMirrorObjectSHA(mirrorPath, ref)
	if shaOK {
		ck := mirrorLogCacheKey{projectID: projectID, commitSHA: resolvedSHA, limit: limit}
		m.readCacheMu.RLock()
		cached, hit := m.logCache[ck]
		m.readCacheMu.RUnlock()
		if hit {
			out := make([]CommitInfo, len(cached))
			copy(out, cached)
			return out, nil
		}
	}

	if _, err := runGitReadOnly(ctx, mirrorPath, "rev-parse", "--verify", ref+"^{commit}"); err != nil {
		return nil, newError(ErrCodeInvalidRef, fmt.Sprintf("ref %q not found in project %q", ref, projectID), err)
	}
	out, err := runGitReadOnly(ctx, mirrorPath, "log", "-n", strconv.Itoa(limit), "--format=%H%x1f%h%x1f%an%x1f%ae%x1f%aI%x1f%s", ref, "--")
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
		commits = append(commits, CommitInfo{SHA: parts[0], ShortSHA: parts[1], Author: parts[2], Email: parts[3], Date: parts[4], Subject: parts[5]})
	}
	if shaOK {
		ck := mirrorLogCacheKey{projectID: projectID, commitSHA: resolvedSHA, limit: limit}
		cachedCopy := make([]CommitInfo, len(commits))
		copy(cachedCopy, commits)
		m.readCacheMu.Lock()
		if m.logCache == nil {
			m.logCache = make(map[mirrorLogCacheKey][]CommitInfo)
		}
		if len(m.logCache) >= maxMirrorInspectCacheSize {
			clear(m.logCache)
		}
		m.logCache[ck] = cachedCopy
		m.readCacheMu.Unlock()
	}
	return commits, nil
}

type DiffFile struct {
	Path      string `json:"path"`
	Status    string `json:"status,omitempty"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
}
type DiffResult struct {
	ProjectID string     `json:"projectId"`
	FromRef   string     `json:"fromRef"`
	ToRef     string     `json:"toRef"`
	Files     []DiffFile `json:"files"`
	Patch     string     `json:"patch"`
	Truncated bool       `json:"truncated,omitempty"`
}

func (m *MirrorManager) DiffRefs(ctx context.Context, projectID, fromRef, toRef string, maxBytes int) (*DiffResult, error) {
	mirrorPath, err := m.MirrorPath(projectID)
	if err != nil {
		return nil, err
	}
	fromRef, toRef = strings.TrimSpace(fromRef), strings.TrimSpace(toRef)
	if err := ValidateRefName(fromRef); err != nil {
		return nil, err
	}
	if err := ValidateRefName(toRef); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(mirrorPath, "HEAD")); os.IsNotExist(err) {
		return nil, newError(ErrCodeMirrorNotFound, fmt.Sprintf("mirror for project %q does not exist", projectID), ErrMirrorNotFound)
	}
	zzIf(maxBytes <= 0, func() { maxBytes = DefaultMaxDiffBytes })
	fromSHA, fromOK := resolveMirrorObjectSHA(mirrorPath, fromRef)
	toSHA, toOK := resolveMirrorObjectSHA(mirrorPath, toRef)
	if fromOK && toOK {
		ck := mirrorDiffCacheKey{projectID: projectID, fromSHA: fromSHA, toSHA: toSHA, maxBytes: maxBytes}
		m.readCacheMu.RLock()
		cached, hit := m.diffCache[ck]
		m.readCacheMu.RUnlock()
		if hit && cached != nil {
			filesCopy := make([]DiffFile, len(cached.Files))
			copy(filesCopy, cached.Files)
			return &DiffResult{
				ProjectID: projectID,
				FromRef:   fromRef,
				ToRef:     toRef,
				Files:     filesCopy,
				Patch:     cached.Patch,
				Truncated: cached.Truncated,
			}, nil
		}
	}
	var fromErr, toErr error
	var verifyWG sync.WaitGroup
	verifyWG.Add(2)
	go func() {
		defer verifyWG.Done()
		_, fromErr = runGitReadOnly(ctx, mirrorPath, "rev-parse", "--verify", fromRef+"^{tree}")
	}()
	go func() {
		defer verifyWG.Done()
		_, toErr = runGitReadOnly(ctx, mirrorPath, "rev-parse", "--verify", toRef+"^{tree}")
	}()
	verifyWG.Wait()
	if fromErr != nil {
		return nil, newError(ErrCodeInvalidRef, fmt.Sprintf("fromRef %q not found in project %q", fromRef, projectID), fromErr)
	}
	if toErr != nil {
		return nil, newError(ErrCodeInvalidRef, fmt.Sprintf("toRef %q not found in project %q", toRef, projectID), toErr)
	}
	var (
		statusOut, numOut           string
		patchRaw                    []byte
		truncated                   bool
		statusErr, numErr, patchErr error
	)
	var diffWG sync.WaitGroup
	diffWG.Add(3)
	go func() {
		defer diffWG.Done()
		statusOut, statusErr = runGitReadOnly(ctx, mirrorPath, "diff", "--no-ext-diff", "--no-textconv", "--name-status", "--no-renames", fromRef, toRef, "--")
	}()
	go func() {
		defer diffWG.Done()
		numOut, numErr = runGitReadOnly(ctx, mirrorPath, "diff", "--no-ext-diff", "--no-textconv", "--numstat", "--no-renames", fromRef, toRef, "--")
	}()
	go func() {
		defer diffWG.Done()
		patchRaw, truncated, patchErr = runGitRaw(ctx, mirrorPath, []string{"GIT_OPTIONAL_LOCKS=0"}, maxBytes, "diff", "--no-ext-diff", "--no-textconv", "--no-color", fromRef, toRef, "--")
	}()
	diffWG.Wait()
	if statusErr != nil {
		return nil, statusErr
	}
	if numErr != nil {
		return nil, numErr
	}
	if patchErr != nil {
		return nil, patchErr
	}
	statusByPath := make(map[string]string)
	for _, line := range strings.Split(statusOut, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		zzIf(len(parts) == 2, func() { statusByPath[parts[1]] = parts[0] })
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
		files = append(files, DiffFile{Path: p, Status: statusByPath[p], Additions: addN, Deletions: delN})
	}
	res := &DiffResult{ProjectID: projectID, FromRef: fromRef, ToRef: toRef, Files: files, Patch: string(patchRaw), Truncated: truncated}
	if fromOK && toOK {
		ck := mirrorDiffCacheKey{projectID: projectID, fromSHA: fromSHA, toSHA: toSHA, maxBytes: maxBytes}
		filesCopy := make([]DiffFile, len(files))
		copy(filesCopy, files)
		m.readCacheMu.Lock()
		if m.diffCache == nil {
			m.diffCache = make(map[mirrorDiffCacheKey]*DiffResult)
		}
		if len(m.diffCache) >= maxMirrorInspectCacheSize {
			clear(m.diffCache)
		}
		m.diffCache[ck] = &DiffResult{ProjectID: projectID, Files: filesCopy, Patch: res.Patch, Truncated: truncated}
		m.readCacheMu.Unlock()
	}
	return res, nil
}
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
	var roots []string
	fp, fpOK := m.mirrorRefsDigestTracked(projectID, mirrorPath, "*", true)
	if fpOK && fp != "" {
		m.readCacheMu.RLock()
		ent, hit := m.allRootsCache[projectID]
		m.readCacheMu.RUnlock()
		if hit && ent.fingerprint == fp {
			roots = ent.roots
		}
	}
	if roots == nil {
		out, err := runGitReadOnly(ctx, mirrorPath, "rev-list", "--max-parents=0", "--all")
		if err != nil {
			return err
		}
		roots = strings.Fields(out)
		if fpOK && fp != "" {
			cachedRoots := make([]string, len(roots))
			copy(cachedRoots, roots)
			m.readCacheMu.Lock()
			if m.allRootsCache == nil {
				m.allRootsCache = make(map[string]cachedMirrorAllRoots)
			}
			if len(m.allRootsCache) >= maxMirrorInspectCacheSize {
				clear(m.allRootsCache)
			}
			m.allRootsCache[projectID] = cachedMirrorAllRoots{fingerprint: fp, roots: cachedRoots}
			m.readCacheMu.Unlock()
		}
	}
	if len(roots) == 0 {
		return nil
	}
	for _, r := range roots {
		if strings.EqualFold(strings.TrimSpace(r), expected) {
			return nil
		}
	}
	return newError(ErrCodeRootCommitMismatch, fmt.Sprintf("project %q mirror root commit does not match expected %s", projectID, expected), ErrRootCommitMismatch)
}
