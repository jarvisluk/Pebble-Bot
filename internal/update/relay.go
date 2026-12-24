package update

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"bot-hub/internal/fetchutil"
)

const (
	// DefaultRelayCacheMaxBytes caps the disk LRU cache for relayed release artifacts at 512 MiB.
	DefaultRelayCacheMaxBytes   int64 = 512 << 20
	relayCacheDirName                 = "update-relay-cache"
	relayCacheIndexFile               = "index.json"
	sha256SumsCacheTTL                = 10 * time.Minute
	relayArtifactFetchTimeout         = 5 * time.Minute
	relaySHA256SumsFetchTimeout       = 20 * time.Second
)

type relayCacheEntry struct {
	Key        string     `json:"key"`
	FileName   string     `json:"fileName"`
	Meta       BundleMeta `json:"meta"`
	Size       int64      `json:"size"`
	MTimeNano  int64      `json:"mtimeNano,omitempty"`
	LastAccess int64      `json:"lastAccess"`

	lastAccess atomic.Int64
}

type relayCacheIndex struct {
	Entries map[string]*relayCacheEntry `json:"entries"`
}

type cachedSHA256Sums struct {
	sums      map[string]string
	expiresAt time.Time
}

type inflightSHA256Sums struct {
	done chan struct{}
	sums map[string]string
	err  error
}

type inflightRelay struct {
	done   chan struct{}
	bundle SelfBundle
	err    error
}

// InferKindForOS infers the default release artifact kind for a target OS when kind is omitted.
func InferKindForOS(wantOS, wantKind string) string {
	if k := strings.ToLower(strings.TrimSpace(wantKind)); k != "" {
		return k
	}
	switch strings.ToLower(strings.TrimSpace(wantOS)) {
	case "android":
		return InstallKindAPK
	case "darwin", "windows", "linux":
		return InstallKindBinary
	default:
		return InstallKindBinary
	}
}

// RelayFormatForAsset maps a release asset filename and kind to the X-Pebble-Update-Format header value.
func RelayFormatForAsset(assetName, kind string) string {
	lower := strings.ToLower(strings.TrimSpace(assetName))
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return BundleFormatTarGz
	case strings.HasSuffix(lower, ".zip"):
		return BundleFormatZip
	case strings.HasSuffix(lower, ".apk"):
		return BundleFormatAPK
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case InstallKindAPK:
		return BundleFormatAPK
	case InstallKindMacOSApp, InstallKindWindowsApp:
		return BundleFormatZip
	default:
		return BundleFormatBinary
	}
}

func isSafeRelayToken(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

func (m *Manager) relayCacheDir() string {
	if strings.TrimSpace(m.statePath) != "" {
		return filepath.Join(filepath.Dir(m.statePath), relayCacheDirName)
	}
	return filepath.Join(os.TempDir(), "pebble-"+relayCacheDirName)
}

func (m *Manager) effectiveRelayCacheMaxBytes() int64 {
	m.relayMu.RLock()
	defer m.relayMu.RUnlock()
	if m.relayCacheMaxBytes > 0 {
		return m.relayCacheMaxBytes
	}
	return DefaultRelayCacheMaxBytes
}

// SetRelayCacheMaxBytes overrides the maximum disk size of the release artifact relay cache.
func (m *Manager) SetRelayCacheMaxBytes(maxBytes int64) {
	m.relayMu.Lock()
	m.relayCacheMaxBytes = maxBytes
	m.relayMu.Unlock()
}

// PrepareReleaseArtifact serves a release artifact for (version, wantOS, wantArch, wantKind).
// If the requested tuple matches the running host's install and current version, it uses the
// PrepareSelfBundle fast path (source="self-bundle"). Otherwise it fetches and verifies the
// asset from GitHub Releases / FallbackURLs, caches it in an on-disk LRU cache with singleflight
// deduplication, and returns it (source="relay-cache").
func (m *Manager) PrepareReleaseArtifact(ctx context.Context, version, wantOS, wantArch, wantKind string) (SelfBundle, error) {
	if err := ctx.Err(); err != nil {
		return SelfBundle{}, err
	}
	osReq := strings.ToLower(strings.TrimSpace(wantOS))
	osReq = cmp.Or(osReq, runtime.GOOS)
	archReq := strings.ToLower(strings.TrimSpace(wantArch))
	archReq = cmp.Or(archReq, runtime.GOARCH)
	switch osReq {
	case "darwin", "linux", "windows", "android":
	default:
		return SelfBundle{}, &CheckError{Code: ErrCodeBundleIncompatible, Message: fmt.Sprintf("unsupported target os %q", osReq)}
	}
	if !isSafeRelayToken(archReq) {
		return SelfBundle{}, &CheckError{Code: ErrCodeBundleIncompatible, Message: fmt.Sprintf("invalid target arch %q", archReq)}
	}
	kindReq := strings.ToLower(strings.TrimSpace(wantKind))
	if kindReq == "" {
		if osReq == runtime.GOOS && archReq == runtime.GOARCH {
			target := m.cachedInstallTarget()
			if target.Supported && target.Kind != "" {
				kindReq = target.Kind
			}
		}
		if kindReq == "" {
			kindReq = InferKindForOS(osReq, "")
		}
	}
	switch kindReq {
	case InstallKindBinary, InstallKindMacOSApp, InstallKindWindowsApp, InstallKindAPK:
	default:
		return SelfBundle{}, &CheckError{Code: ErrCodeBundleIncompatible, Message: fmt.Sprintf("unsupported target kind %q", kindReq)}
	}

	rawVer := strings.TrimSpace(version)
	var targetVer, targetTag string
	if rawVer == "" {
		m.mu.Lock()
		rawVer = m.currentVersion
		m.mu.Unlock()
	}
	if v, ok := ParseVersion(rawVer); ok {
		targetVer = v.Normalized
		if strings.HasPrefix(rawVer, "v") || strings.HasPrefix(rawVer, "V") {
			targetTag = rawVer
		} else {
			targetTag = "v" + v.Normalized
		}
	} else {
		return SelfBundle{}, &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("invalid release version %q", version)}
	}

	curNorm := m.currentVersion
	if cv, ok := ParseVersion(curNorm); ok {
		curNorm = cv.Normalized
	}

	// Fast path: matches local running install and version -> serve directly via PrepareSelfBundle.
	if targetVer == curNorm && m.CanServeSelfBundle(osReq, archReq, kindReq) {
		if b, err := m.PrepareSelfBundle(ctx, osReq, archReq, kindReq); err == nil {
			b.Meta.Source = BundleSourceSelfBundle
			return b, nil
		}
	}

	cacheKey := fmt.Sprintf("%s|%s|%s|%s", targetVer, osReq, archReq, kindReq)
	cacheDir := m.relayCacheDir()

	// Fast cache hit check.
	if b, ok := m.lookupRelayCache(cacheDir, cacheKey); ok {
		return b, nil
	}

	// Singleflight deduplication per cache key.
	m.relayMu.Lock()
	if m.relayInflight == nil {
		m.relayInflight = make(map[string]*inflightRelay)
	}
	if existing := m.relayInflight[cacheKey]; existing != nil {
		m.relayMu.Unlock()
		select {
		case <-existing.done:
			return existing.bundle, existing.err
		case <-ctx.Done():
			return SelfBundle{}, ctx.Err()
		}
	}
	call := &inflightRelay{done: make(chan struct{})}
	m.relayInflight[cacheKey] = call
	m.relayMu.Unlock()

	parentCtx := context.WithoutCancel(ctx)
	go func() {
		// Detach from caller cancellation with a bounded timeout so one peer disconnecting
		// does not abort shared singleflight downloads for other peers.
		dlCtx, cancel := context.WithTimeout(parentCtx, relayArtifactFetchTimeout)
		b, err := m.fetchAndCacheRelayArtifact(dlCtx, cacheDir, cacheKey, targetVer, targetTag, osReq, archReq, kindReq)
		cancel()

		m.relayMu.Lock()
		if m.relayInflight[cacheKey] == call {
			delete(m.relayInflight, cacheKey)
		}
		call.bundle, call.err = b, err
		close(call.done)
		m.relayMu.Unlock()
	}()

	select {
	case <-call.done:
		return call.bundle, call.err
	case <-ctx.Done():
		return SelfBundle{}, ctx.Err()
	}
}

func (m *Manager) ensureRelayIndexLocked(cacheDir string) *relayCacheIndex {
	if m.relayIdx != nil && m.relayIdxDir == cacheDir {
		return m.relayIdx
	}
	if len(m.relayInflight) == 0 {
		cleanupOrphanRelayTempFiles(cacheDir)
	}
	idx := loadRelayCacheIndex(cacheDir)
	m.relayIdx = &idx
	m.relayIdxDir = cacheDir
	return m.relayIdx
}

func (m *Manager) lookupRelayCache(cacheDir, cacheKey string) (SelfBundle, bool) {
	// Fast lock-free warm hit path under RLock: never acquires an exclusive write lock.
	m.relayMu.RLock()
	if m.relayIdx != nil && m.relayIdxDir == cacheDir {
		entry, ok := m.relayIdx.Entries[cacheKey]
		if !ok || entry == nil || entry.FileName == "" || entry.Size <= 0 {
			m.relayMu.RUnlock()
			return SelfBundle{}, false
		}
		fullPath := filepath.Join(cacheDir, filepath.Base(entry.FileName))
		info, err := os.Stat(fullPath)
		if err == nil && info.Mode().IsRegular() && info.Size() == entry.Size {
			mtimeNano := info.ModTime().UnixNano()
			if entry.MTimeNano != 0 && entry.MTimeNano == mtimeNano {
				entry.lastAccess.Store(time.Now().UnixNano())
				meta := entry.Meta
				m.relayMu.RUnlock()
				meta.Source = BundleSourceRelayCache
				return SelfBundle{Meta: meta, FilePath: fullPath, ModTime: info.ModTime()}, true
			}
		}
	}
	m.relayMu.RUnlock()

	// Slow path: cold index load, missing/resized file eviction, or SHA-256 verification.
	m.relayMu.Lock()
	idx := m.ensureRelayIndexLocked(cacheDir)
	entry, ok := idx.Entries[cacheKey]
	if !ok || entry == nil || entry.FileName == "" || entry.Size <= 0 {
		m.relayMu.Unlock()
		return SelfBundle{}, false
	}
	fullPath := filepath.Join(cacheDir, filepath.Base(entry.FileName))
	info, err := os.Stat(fullPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() != entry.Size {
		delete(idx.Entries, cacheKey)
		_ = saveRelayCacheIndex(cacheDir, *idx)
		m.relayMu.Unlock()
		return SelfBundle{}, false
	}
	mtimeNano := info.ModTime().UnixNano()
	needVerify := entry.MTimeNano == 0 || entry.MTimeNano != mtimeNano
	expectedSHA := entry.Meta.SHA256
	meta := entry.Meta
	if !needVerify {
		nowNano := time.Now().UnixNano()
		entry.lastAccess.Store(nowNano)
		m.relayMu.Unlock()
		meta.Source = BundleSourceRelayCache
		return SelfBundle{Meta: meta, FilePath: fullPath, ModTime: info.ModTime()}, true
	}
	m.relayMu.Unlock()

	// Cold disk load (MTimeNano unset) or mtime changed: verify SHA-256 once before trusting fast index.
	actualSHA, herr := hashFileSHA256(fullPath)
	if herr != nil || (expectedSHA != "" && !strings.EqualFold(actualSHA, expectedSHA)) {
		m.relayMu.Lock()
		idx := m.ensureRelayIndexLocked(cacheDir)
		delete(idx.Entries, cacheKey)
		_ = saveRelayCacheIndex(cacheDir, *idx)
		m.relayMu.Unlock()
		return SelfBundle{}, false
	}
	m.relayMu.Lock()
	idx = m.ensureRelayIndexLocked(cacheDir)
	if cur, exists := idx.Entries[cacheKey]; exists && cur != nil {
		nowNano := time.Now().UnixNano()
		cur.MTimeNano = mtimeNano
		cur.LastAccess = nowNano
		cur.lastAccess.Store(nowNano)
		_ = saveRelayCacheIndex(cacheDir, *idx)
	}
	m.relayMu.Unlock()
	meta.Source = BundleSourceRelayCache
	return SelfBundle{Meta: meta, FilePath: fullPath, ModTime: info.ModTime()}, true
}

// FetchSHA256SumsCached fetches and parses SHA256SUMS.txt for (repo, tag) with a
// short-TTL (10 min) in-memory cache and singleflight deduplication so fetching
// multiple platform artifacts for the same release only hits upstream once.
func (m *Manager) FetchSHA256SumsCached(ctx context.Context, client *http.Client, repo, targetTag string, fallbackURLs ...string) (map[string]string, error) {
	key := repo + "|" + targetTag
	now := time.Now()

	m.sumsMu.Lock()
	if entry, ok := m.sumsCache[key]; ok && now.Before(entry.expiresAt) {
		sums := entry.sums
		m.sumsMu.Unlock()
		return sums, nil
	}
	if m.sumsInflight == nil {
		m.sumsInflight = make(map[string]*inflightSHA256Sums)
	}
	if existing := m.sumsInflight[key]; existing != nil {
		m.sumsMu.Unlock()
		select {
		case <-existing.done:
			return existing.sums, existing.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &inflightSHA256Sums{done: make(chan struct{})}
	m.sumsInflight[key] = call
	m.sumsMu.Unlock()

	parentCtx := context.WithoutCancel(ctx)
	go func() {
		dlCtx, cancel := context.WithTimeout(parentCtx, relaySHA256SumsFetchTimeout)
		raw, err := m.checker.fetchReleaseAssetBytes(dlCtx, client, repo, targetTag, "SHA256SUMS.txt", maxSumsBytes, fallbackURLs...)
		cancel()
		var parsed map[string]string
		if err == nil {
			parsed = ParseSHA256Sums(string(raw))
		}
		m.sumsMu.Lock()
		if err == nil {
			if m.sumsCache == nil {
				m.sumsCache = make(map[string]cachedSHA256Sums)
			}
			m.sumsCache[key] = cachedSHA256Sums{
				sums:      parsed,
				expiresAt: time.Now().Add(sha256SumsCacheTTL),
			}
		}
		if m.sumsInflight[key] == call {
			delete(m.sumsInflight, key)
		}
		call.sums, call.err = parsed, err
		close(call.done)
		m.sumsMu.Unlock()
	}()

	select {
	case <-call.done:
		return call.sums, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *Manager) fetchAndCacheRelayArtifact(ctx context.Context, cacheDir, cacheKey, targetVer, targetTag, wantOS, wantArch, wantKind string) (SelfBundle, error) {
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("create relay cache dir: %v", err), Err: err}
	}
	m.mu.Lock()
	proxy := m.cfg.Proxy
	var fallbackURLs []string
	if m.latest != nil && (m.latest.Version == targetVer || m.latest.Tag == targetTag) && len(m.latest.FallbackURLs) > 0 {
		fallbackURLs = append([]string(nil), m.latest.FallbackURLs...)
	}
	m.mu.Unlock()

	client, cleanupClient, err := m.checker.downloadHTTPClient(proxy)
	if err != nil {
		return SelfBundle{}, err
	}
	defer cleanupClient()

	repo := m.checker.effectiveRepo()
	sums, err := m.FetchSHA256SumsCached(ctx, client, repo, targetTag, fallbackURLs...)
	if err != nil {
		return SelfBundle{}, err
	}
	assetName, expectedSHA, ok := SelectAssetForTarget(sums, targetVer, wantKind, wantOS, wantArch)
	if !ok {
		return SelfBundle{}, &CheckError{Code: ErrCodeAssetNotFound, Message: fmt.Sprintf("no release asset for %s (%s/%s) in %s", wantKind, wantOS, wantArch, targetTag)}
	}

	format := RelayFormatForAsset(assetName, wantKind)
	safeName := relayCacheFileName(targetVer, wantOS, wantArch, wantKind, expectedSHA, format)
	finalPath := filepath.Join(cacheDir, safeName)

	// Single-pass stream + SHA-256 hash + write directly to temp file inside cacheDir and atomic rename to finalPath.
	actualSHA, err := m.checker.downloadReleaseAssetToFile(ctx, client, repo, targetTag, assetName, finalPath, maxDownloadBytes, nil, fallbackURLs...)
	if err != nil {
		return SelfBundle{}, err
	}
	if err := fetchutil.VerifySHA256(actualSHA, expectedSHA); err != nil {
		_ = os.Remove(finalPath)
		return SelfBundle{}, &CheckError{Code: ErrCodeChecksumMismatch, Message: fmt.Sprintf("SHA-256 mismatch for %s (expected %s, got %s)", assetName, expectedSHA, actualSHA)}
	}
	info, err := os.Stat(finalPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		_ = os.Remove(finalPath)
		return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: "downloaded relay artifact is invalid or empty", Err: err}
	}

	meta := BundleMeta{
		Version: targetVer,
		Kind:    wantKind,
		Format:  format,
		SHA256:  strings.ToLower(actualSHA),
		OS:      wantOS,
		Arch:    wantArch,
		Source:  BundleSourceRelayCache,
		Size:    info.Size(),
	}

	maxBytes := m.effectiveRelayCacheMaxBytes()
	m.relayMu.Lock()
	idx := m.ensureRelayIndexLocked(cacheDir)
	nowNano := time.Now().UnixNano()
	entry := &relayCacheEntry{
		Key:        cacheKey,
		FileName:   safeName,
		Meta:       meta,
		Size:       info.Size(),
		MTimeNano:  info.ModTime().UnixNano(),
		LastAccess: nowNano,
	}
	entry.lastAccess.Store(nowNano)
	idx.Entries[cacheKey] = entry
	evictRelayCacheLRU(cacheDir, idx, maxBytes, cacheKey)
	_ = saveRelayCacheIndex(cacheDir, *idx)
	m.relayMu.Unlock()

	return SelfBundle{Meta: meta, FilePath: finalPath, ModTime: info.ModTime()}, nil
}

func relayCacheFileName(ver, goos, goarch, kind, sha, format string) string {
	ext := ""
	switch format {
	case BundleFormatTarGz:
		ext = ".tar.gz"
	case BundleFormatZip:
		ext = ".zip"
	case BundleFormatAPK:
		ext = ".apk"
	}
	shortSHA := sha
	if len(shortSHA) > 12 {
		shortSHA = shortSHA[:12]
	}
	return fmt.Sprintf("pebble-%s-%s-%s-%s-%s%s", sanitizeFilePart(ver), sanitizeFilePart(goos), sanitizeFilePart(goarch), sanitizeFilePart(kind), shortSHA, ext)
}

func sanitizeFilePart(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func cleanupOrphanRelayTempFiles(cacheDir string) {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return
	}
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".part") {
			_ = os.Remove(filepath.Join(cacheDir, name))
		}
	}
}

func loadRelayCacheIndex(cacheDir string) relayCacheIndex {
	idx := relayCacheIndex{Entries: make(map[string]*relayCacheEntry)}
	idxPath := filepath.Join(cacheDir, relayCacheIndexFile)
	raw, err := os.ReadFile(idxPath)
	if err != nil {
		return idx
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		// Corrupt index.json: remove and rebuild cleanly from scratch.
		_ = os.Remove(idxPath)
		return relayCacheIndex{Entries: make(map[string]*relayCacheEntry)}
	}
	if idx.Entries == nil {
		idx.Entries = make(map[string]*relayCacheEntry)
	}
	for k, e := range idx.Entries {
		if e == nil {
			delete(idx.Entries, k)
			continue
		}
		e.lastAccess.Store(e.LastAccess)
	}
	return idx
}

func saveRelayCacheIndex(cacheDir string, idx relayCacheIndex) error {
	for _, e := range idx.Entries {
		if e != nil {
			if la := e.lastAccess.Load(); la > e.LastAccess {
				e.LastAccess = la
			}
		}
	}
	raw, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(cacheDir, ".relay-idx-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, filepath.Join(cacheDir, relayCacheIndexFile)); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func evictRelayCacheLRU(cacheDir string, idx *relayCacheIndex, maxBytes int64, keepKey string) {
	if maxBytes <= 0 {
		return
	}
	var total int64
	entries := make([]*relayCacheEntry, 0, len(idx.Entries))
	for _, e := range idx.Entries {
		if e == nil {
			continue
		}
		if la := e.lastAccess.Load(); la > e.LastAccess {
			e.LastAccess = la
		}
		total += e.Size
		entries = append(entries, e)
	}
	if total <= maxBytes {
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].LastAccess < entries[j].LastAccess
	})
	for _, e := range entries {
		if total <= maxBytes {
			break
		}
		if e.Key == keepKey {
			continue
		}
		_ = os.Remove(filepath.Join(cacheDir, filepath.Base(e.FileName)))
		delete(idx.Entries, e.Key)
		total -= e.Size
	}
}

// ClearRelayCache removes cached relayed artifacts and index from disk and memory.
func (m *Manager) ClearRelayCache() error {
	cacheDir := m.relayCacheDir()
	m.relayMu.Lock()
	m.relayIdx = nil
	m.relayIdxDir = ""
	m.relayMu.Unlock()
	m.sumsMu.Lock()
	m.sumsCache = nil
	m.sumsMu.Unlock()
	return os.RemoveAll(cacheDir)
}

// RelayCacheSize returns the total bytes currently tracked in the relay cache index.
func (m *Manager) RelayCacheSize() int64 {
	cacheDir := m.relayCacheDir()
	m.relayMu.Lock()
	defer m.relayMu.Unlock()
	idx := m.ensureRelayIndexLocked(cacheDir)
	var total int64
	for _, e := range idx.Entries {
		total += e.Size
	}
	return total
}
