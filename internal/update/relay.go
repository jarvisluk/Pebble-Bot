package update

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"bot-hub/internal/fetchutil"
)

const (
	// DefaultRelayCacheMaxBytes caps the disk LRU cache for relayed release artifacts at 512 MiB.
	DefaultRelayCacheMaxBytes int64 = 512 << 20
	relayCacheDirName               = "update-relay-cache"
	relayCacheIndexFile             = "index.json"
)

type relayCacheEntry struct {
	Key        string     `json:"key"`
	FileName   string     `json:"fileName"`
	Meta       BundleMeta `json:"meta"`
	Size       int64      `json:"size"`
	LastAccess int64      `json:"lastAccess"`
}

type relayCacheIndex struct {
	Entries map[string]relayCacheEntry `json:"entries"`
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
	m.relayMu.Lock()
	defer m.relayMu.Unlock()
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

	go func() {
		// Use a background context bounded by timeout so one caller disconnecting doesn't kill shared downloads.
		dlCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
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

func (m *Manager) lookupRelayCache(cacheDir, cacheKey string) (SelfBundle, bool) {
	m.relayMu.Lock()
	defer m.relayMu.Unlock()
	idx := loadRelayCacheIndex(cacheDir)
	entry, ok := idx.Entries[cacheKey]
	if !ok || entry.FileName == "" || entry.Size <= 0 {
		return SelfBundle{}, false
	}
	fullPath := filepath.Join(cacheDir, filepath.Base(entry.FileName))
	info, err := os.Stat(fullPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() != entry.Size {
		delete(idx.Entries, cacheKey)
		_ = saveRelayCacheIndex(cacheDir, idx)
		return SelfBundle{}, false
	}
	entry.LastAccess = time.Now().UnixNano()
	idx.Entries[cacheKey] = entry
	_ = saveRelayCacheIndex(cacheDir, idx)
	meta := entry.Meta
	meta.Source = BundleSourceRelayCache
	return SelfBundle{Meta: meta, FilePath: fullPath, ModTime: info.ModTime()}, true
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
	sumsRaw, err := m.checker.fetchReleaseAssetBytes(ctx, client, repo, targetTag, "SHA256SUMS.txt", maxSumsBytes, fallbackURLs...)
	if err != nil {
		return SelfBundle{}, err
	}
	sums := ParseSHA256Sums(string(sumsRaw))
	assetName, expectedSHA, ok := SelectAssetForTarget(sums, targetVer, wantKind, wantOS, wantArch)
	if !ok {
		return SelfBundle{}, &CheckError{Code: ErrCodeAssetNotFound, Message: fmt.Sprintf("no release asset for %s (%s/%s) in %s", wantKind, wantOS, wantArch, targetTag)}
	}

	// Ensure tmp file is created inside cacheDir so rename is atomic on the same filesystem.
	tmpFile, err := os.CreateTemp(cacheDir, ".relay-tmp-*")
	if err != nil {
		return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("create relay temp file: %v", err), Err: err}
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	actualSHA, err := m.checker.downloadReleaseAssetToFile(ctx, client, repo, targetTag, assetName, tmpPath, maxDownloadBytes, nil, fallbackURLs...)
	if err != nil {
		return SelfBundle{}, err
	}
	if err := fetchutil.VerifySHA256(actualSHA, expectedSHA); err != nil {
		return SelfBundle{}, &CheckError{Code: ErrCodeChecksumMismatch, Message: fmt.Sprintf("SHA-256 mismatch for %s (expected %s, got %s)", assetName, expectedSHA, actualSHA)}
	}
	info, err := os.Stat(tmpPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: "downloaded relay artifact is invalid or empty", Err: err}
	}

	format := RelayFormatForAsset(assetName, wantKind)
	safeName := relayCacheFileName(targetVer, wantOS, wantArch, wantKind, actualSHA, format)
	finalPath := filepath.Join(cacheDir, safeName)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("commit relay artifact to cache: %v", err), Err: err}
	}
	committed = true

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
	idx := loadRelayCacheIndex(cacheDir)
	idx.Entries[cacheKey] = relayCacheEntry{
		Key:        cacheKey,
		FileName:   safeName,
		Meta:       meta,
		Size:       info.Size(),
		LastAccess: time.Now().UnixNano(),
	}
	evictRelayCacheLRU(cacheDir, &idx, maxBytes, cacheKey)
	_ = saveRelayCacheIndex(cacheDir, idx)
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

func loadRelayCacheIndex(cacheDir string) relayCacheIndex {
	idx := relayCacheIndex{Entries: make(map[string]relayCacheEntry)}
	raw, err := os.ReadFile(filepath.Join(cacheDir, relayCacheIndexFile))
	if err != nil {
		return idx
	}
	_ = json.Unmarshal(raw, &idx)
	if idx.Entries == nil {
		idx.Entries = make(map[string]relayCacheEntry)
	}
	return idx
}

func saveRelayCacheIndex(cacheDir string, idx relayCacheIndex) error {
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
	entries := make([]relayCacheEntry, 0, len(idx.Entries))
	for _, e := range idx.Entries {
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

// ClearRelayCache removes cached relayed artifacts and index from disk.
func (m *Manager) ClearRelayCache() error {
	cacheDir := m.relayCacheDir()
	m.relayMu.Lock()
	defer m.relayMu.Unlock()
	return os.RemoveAll(cacheDir)
}

// RelayCacheSize returns the total bytes currently tracked in the relay cache index.
func (m *Manager) RelayCacheSize() int64 {
	cacheDir := m.relayCacheDir()
	m.relayMu.Lock()
	defer m.relayMu.Unlock()
	idx := loadRelayCacheIndex(cacheDir)
	var total int64
	for _, e := range idx.Entries {
		total += e.Size
	}
	return total
}
