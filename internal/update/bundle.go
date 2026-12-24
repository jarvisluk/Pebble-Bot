package update

import (
	"bot-hub/internal/fetchutil"
	"bot-hub/internal/protocol"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const BundleFormatBinary, BundleFormatZip, BundleFormatTarGz, BundleFormatAPK, ErrCodeBundleIncompatible, HeaderBundleVersion, HeaderBundleCommit, HeaderBundleKind, HeaderBundleFormat, HeaderBundleSHA256, HeaderBundleOS, HeaderBundleArch, HeaderBundleSource, BundleSourceSelfBundle, BundleSourceRelayCache = "binary", "zip", "tar.gz", "apk", "bundle_incompatible", "X-Pebble-Update-Version", "X-Pebble-Update-Commit", "X-Pebble-Update-Kind", "X-Pebble-Update-Format", "X-Pebble-Update-SHA256", "X-Pebble-Update-OS", "X-Pebble-Update-Arch", "X-Pebble-Update-Source", "self-bundle", "relay-cache"

type BundleMeta struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Kind    string `json:"kind"`
	Format  string `json:"format"`
	SHA256  string `json:"sha256"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Source  string `json:"source,omitempty"`
	Size    int64  `json:"size"`
}
type SelfBundle struct {
	Meta     BundleMeta
	FilePath string
	ModTime  time.Time
}
type cachedSelfBundle struct {
	fingerprint  string
	srcPath      string
	sidecarPath  string
	srcSize      int64
	srcMTimeNano int64
	appMTimeNano int64
	ver          string
	commit       string
	bundle       SelfBundle
}
type inflightSelfBundle struct {
	fingerprint string
	done        chan struct{}
	bundle      SelfBundle
	err         error
}
type persistedSelfBundleMeta struct {
	Fingerprint string     `json:"fingerprint"`
	Meta        BundleMeta `json:"meta"`
}

var hashCopyBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 512*1024)
		return &buf
	},
}

func CanServeSelfBundleFor(target InstallTarget, hostOS, hostArch, wantOS, wantArch, wantKind string) (string, bool) {
	if !target.Supported || target.Path == "" || strings.TrimSpace(target.Path) == "" {
		return "", false
	}
	if (wantOS == "" || wantOS == hostOS) && (wantArch == "" || wantArch == hostArch) {
		if wantKind == "" || wantKind == target.Kind {
			if target.Kind == InstallKindBinary || target.Kind == InstallKindMacOSApp || target.Kind == InstallKindWindowsApp {
				return target.Kind, true
			}
		} else if target.Kind == InstallKindMacOSApp && wantKind == InstallKindBinary {
			return InstallKindBinary, true
		}
	}
	osReq := strings.ToLower(strings.TrimSpace(wantOS))
	osReq = cmp.Or(osReq, hostOS)
	archReq := strings.ToLower(strings.TrimSpace(wantArch))
	if archReq = cmp.Or(archReq, hostArch); osReq != hostOS || archReq != hostArch {
		return "", false
	}
	kindReq := strings.ToLower(strings.TrimSpace(wantKind))
	kindReq = cmp.Or(kindReq, target.Kind)
	switch {
	case target.Kind == InstallKindBinary && kindReq == InstallKindBinary:
		return InstallKindBinary, true
	case target.Kind == InstallKindMacOSApp && kindReq == InstallKindMacOSApp:
		return InstallKindMacOSApp, true
	case target.Kind == InstallKindMacOSApp && kindReq == InstallKindBinary:
		return InstallKindBinary, true
	case target.Kind == InstallKindWindowsApp && kindReq == InstallKindWindowsApp:
		return InstallKindWindowsApp, true
	default:
		return "", false
	}
}
func (m *Manager) CanServeSelfBundle(wantOS, wantArch, wantKind string) bool {
	target := m.InstallTarget()
	_, ok := CanServeSelfBundleFor(target, runtime.GOOS, runtime.GOARCH, wantOS, wantArch, wantKind)
	return ok
}
func (m *Manager) PrepareSelfBundle(ctx context.Context, wantOS, wantArch, wantKind string) (SelfBundle, error) {
	if err := ctx.Err(); err != nil {
		return SelfBundle{}, err
	}
	target := m.cachedInstallTarget()
	serveKind, ok := CanServeSelfBundleFor(target, runtime.GOOS, runtime.GOARCH, wantOS, wantArch, wantKind)
	if !ok {
		return SelfBundle{}, &CheckError{Code: ErrCodeBundleIncompatible, Message: fmt.Sprintf("host cannot serve self-bundle for %s/%s (%s)", strings.TrimSpace(wantOS), strings.TrimSpace(wantArch), strings.TrimSpace(wantKind))}
	}
	ver, commit := m.currentVersion, strings.TrimSpace(protocol.BuildCommit)
	switch serveKind {
	case InstallKindBinary:
		return m.prepareSelfBinaryBundle(ctx, target, ver, commit)
	case InstallKindMacOSApp:
		return m.prepareSelfMacOSAppBundle(ctx, target, ver, commit)
	case InstallKindWindowsApp:
		return m.prepareSelfWindowsAppBundle(ctx, target, ver, commit)
	default:
		return SelfBundle{}, &CheckError{Code: ErrCodeBundleIncompatible, Message: fmt.Sprintf("host cannot serve self-bundle for %s/%s (%s)", strings.TrimSpace(wantOS), strings.TrimSpace(wantArch), strings.TrimSpace(wantKind))}
	}
}

func (m *Manager) prepareSelfBinaryBundle(ctx context.Context, target InstallTarget, ver, commit string) (SelfBundle, error) {
	srcPath := target.Path
	zzIf(target.Kind == InstallKindMacOSApp, func() { srcPath = filepath.Join(target.Path, "Contents", "Resources", "bin", "pebble") })
	info, err := os.Stat(srcPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return SelfBundle{}, &CheckError{Code: ErrCodeBundleIncompatible, Message: fmt.Sprintf("running binary not available at %s", srcPath), Err: err}
	}
	srcSize := info.Size()
	srcMTimeNano := info.ModTime().UnixNano()

	// Fast path: concurrent RLock cache hit with zero fmt.Sprintf allocations.
	m.bundleMu.RLock()
	if cached, ok := m.bundleCache[InstallKindBinary]; ok &&
		cached.srcPath == srcPath &&
		cached.srcSize == srcSize &&
		cached.srcMTimeNano == srcMTimeNano &&
		cached.ver == ver &&
		cached.commit == commit {
		m.bundleMu.RUnlock()
		return cached.bundle, nil
	}
	m.bundleMu.RUnlock()

	fp := fmt.Sprintf("bin|%s|%d|%d|%s|%s", srcPath, srcSize, srcMTimeNano, ver, commit)
	metaKey := cachedSelfBundle{
		fingerprint:  fp,
		srcPath:      srcPath,
		srcSize:      srcSize,
		srcMTimeNano: srcMTimeNano,
		ver:          ver,
		commit:       commit,
	}

	return m.singleflightSelfBundle(ctx, InstallKindBinary, metaKey, func() (SelfBundle, error) {
		var binMetaPath string
		if strings.TrimSpace(m.statePath) != "" {
			binMetaPath = filepath.Join(filepath.Dir(m.statePath), "self-bin.meta.json")
			if persisted, ok := readSelfBundleMeta(binMetaPath, fp); ok && persisted.Size == info.Size() {
				return SelfBundle{Meta: persisted, FilePath: srcPath, ModTime: info.ModTime()}, nil
			}
		}
		sum, err := hashFileSHA256(srcPath)
		if err != nil {
			return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("hash running binary: %v", err), Err: err}
		}
		b := SelfBundle{Meta: BundleMeta{Version: ver, Commit: commit, Kind: InstallKindBinary, Format: BundleFormatBinary, SHA256: sum, OS: runtime.GOOS, Arch: runtime.GOARCH, Size: info.Size()}, FilePath: srcPath, ModTime: info.ModTime()}
		if binMetaPath != "" {
			_ = os.MkdirAll(filepath.Dir(binMetaPath), 0o755)
			_ = writeSelfBundleMeta(binMetaPath, fp, b.Meta)
		}
		return b, nil
	})
}

func (m *Manager) prepareSelfMacOSAppBundle(ctx context.Context, target InstallTarget, ver, commit string) (SelfBundle, error) {
	// Fast path: check cached entry first so we reuse precomputed sidecarPath without filepath.Join.
	m.bundleMu.RLock()
	cached, hasCached := m.bundleCache[InstallKindMacOSApp]
	m.bundleMu.RUnlock()
	if hasCached && cached.srcPath == target.Path && cached.ver == ver && cached.commit == commit && cached.sidecarPath != "" {
		if binInfo, err := os.Stat(cached.sidecarPath); err == nil && binInfo.Mode().IsRegular() &&
			binInfo.Size() == cached.srcSize && binInfo.ModTime().UnixNano() == cached.srcMTimeNano {
			if appInfo, err := os.Stat(target.Path); err == nil && appInfo.IsDir() &&
				appInfo.ModTime().UnixNano() == cached.appMTimeNano {
				if st, serr := os.Stat(cached.bundle.FilePath); serr == nil && st.Size() == cached.bundle.Meta.Size {
					return cached.bundle, nil
				}
			}
		}
	}

	sidecarBin := filepath.Join(target.Path, "Contents", "Resources", "bin", "pebble")
	binInfo, err := os.Stat(sidecarBin)
	if err != nil || !binInfo.Mode().IsRegular() {
		return SelfBundle{}, &CheckError{Code: ErrCodeBundleIncompatible, Message: "running app bundle is missing Contents/Resources/bin/pebble", Err: err}
	}
	appInfo, err := os.Stat(target.Path)
	if err != nil || !appInfo.IsDir() {
		return SelfBundle{}, &CheckError{Code: ErrCodeBundleIncompatible, Message: "running app bundle not found", Err: err}
	}
	binSize := binInfo.Size()
	binMTimeNano := binInfo.ModTime().UnixNano()
	appMTimeNano := appInfo.ModTime().UnixNano()

	fp, cacheDir := fmt.Sprintf("app|%s|%d|%d|%d|%s|%s", target.Path, binSize, binMTimeNano, appMTimeNano, ver, commit), os.TempDir()
	if strings.TrimSpace(m.statePath) != "" {
		cacheDir = filepath.Dir(m.statePath)
		_ = os.MkdirAll(cacheDir, 0o755)
	}
	zipPath := filepath.Join(cacheDir, "self-app.zip")
	metaPath := zipPath + ".meta.json"
	metaKey := cachedSelfBundle{
		fingerprint:  fp,
		srcPath:      target.Path,
		sidecarPath:  sidecarBin,
		srcSize:      binSize,
		srcMTimeNano: binMTimeNano,
		appMTimeNano: appMTimeNano,
		ver:          ver,
		commit:       commit,
	}

	return m.singleflightSelfBundle(ctx, InstallKindMacOSApp, metaKey, func() (SelfBundle, error) {
		if persisted, ok := readSelfBundleMeta(metaPath, fp); ok {
			if st, serr := os.Stat(zipPath); serr == nil && st.Mode().IsRegular() && st.Size() == persisted.Size {
				return SelfBundle{Meta: persisted, FilePath: zipPath, ModTime: st.ModTime()}, nil
			}
		}
		tmpZip := filepath.Join(cacheDir, ".self-app-"+randomHexToken(6)+".zip")
		_ = os.Remove(tmpZip)
		buildCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		sum, zipSize, err := packageMacOSAppZipFast(buildCtx, target.Path, tmpZip)
		if err != nil {
			_ = os.Remove(tmpZip)
			return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("package running app bundle: %v", err), Err: err}
		}
		zipInfo, err := os.Stat(tmpZip)
		if err != nil {
			_ = os.Remove(tmpZip)
			return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
		}
		if err := os.Rename(tmpZip, zipPath); err != nil {
			_ = os.Remove(tmpZip)
			return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
		}
		b := SelfBundle{Meta: BundleMeta{Version: ver, Commit: commit, Kind: InstallKindMacOSApp, Format: BundleFormatZip, SHA256: sum, OS: runtime.GOOS, Arch: runtime.GOARCH, Size: zipSize}, FilePath: zipPath, ModTime: zipInfo.ModTime()}
		_ = writeSelfBundleMeta(metaPath, fp, b.Meta)
		return b, nil
	})
}

func (m *Manager) prepareSelfWindowsAppBundle(ctx context.Context, target InstallTarget, ver, commit string) (SelfBundle, error) {
	m.bundleMu.RLock()
	cached, hasCached := m.bundleCache[InstallKindWindowsApp]
	m.bundleMu.RUnlock()
	if hasCached && cached.srcPath == target.Path && cached.ver == ver && cached.commit == commit && cached.sidecarPath != "" {
		if binInfo, err := os.Stat(cached.sidecarPath); err == nil && binInfo.Mode().IsRegular() &&
			binInfo.Size() == cached.srcSize && binInfo.ModTime().UnixNano() == cached.srcMTimeNano {
			if appInfo, err := os.Stat(target.Path); err == nil && appInfo.IsDir() &&
				appInfo.ModTime().UnixNano() == cached.appMTimeNano {
				if st, serr := os.Stat(cached.bundle.FilePath); serr == nil && st.Size() == cached.bundle.Meta.Size {
					return cached.bundle, nil
				}
			}
		}
	}

	mainBin := findWindowsAppBinary(target.Path)
	if mainBin == "" {
		return SelfBundle{}, &CheckError{Code: ErrCodeBundleIncompatible, Message: "running Windows app bundle is missing Pebble.exe"}
	}
	binInfo, err := os.Stat(mainBin)
	if err != nil || !binInfo.Mode().IsRegular() {
		return SelfBundle{}, &CheckError{Code: ErrCodeBundleIncompatible, Message: "running Windows app bundle is missing Pebble.exe", Err: err}
	}
	appInfo, err := os.Stat(target.Path)
	if err != nil || !appInfo.IsDir() {
		return SelfBundle{}, &CheckError{Code: ErrCodeBundleIncompatible, Message: "running Windows app bundle not found", Err: err}
	}
	binSize := binInfo.Size()
	binMTimeNano := binInfo.ModTime().UnixNano()
	appMTimeNano := appInfo.ModTime().UnixNano()

	fp, cacheDir := fmt.Sprintf("winapp|%s|%s|%d|%d|%d|%s|%s", target.Path, mainBin, binSize, binMTimeNano, appMTimeNano, ver, commit), os.TempDir()
	if strings.TrimSpace(m.statePath) != "" {
		cacheDir = filepath.Dir(m.statePath)
		_ = os.MkdirAll(cacheDir, 0o755)
	}
	zipPath := filepath.Join(cacheDir, "self-win-app.zip")
	metaPath := zipPath + ".meta.json"
	metaKey := cachedSelfBundle{
		fingerprint:  fp,
		srcPath:      target.Path,
		sidecarPath:  mainBin,
		srcSize:      binSize,
		srcMTimeNano: binMTimeNano,
		appMTimeNano: appMTimeNano,
		ver:          ver,
		commit:       commit,
	}

	return m.singleflightSelfBundle(ctx, InstallKindWindowsApp, metaKey, func() (SelfBundle, error) {
		if persisted, ok := readSelfBundleMeta(metaPath, fp); ok {
			if st, serr := os.Stat(zipPath); serr == nil && st.Mode().IsRegular() && st.Size() == persisted.Size {
				return SelfBundle{Meta: persisted, FilePath: zipPath, ModTime: st.ModTime()}, nil
			}
		}
		tmpZip := filepath.Join(cacheDir, ".self-win-app-"+randomHexToken(6)+".zip")
		_ = os.Remove(tmpZip)
		buildCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		sum, zipSize, err := packageMacOSAppZipFast(buildCtx, target.Path, tmpZip)
		if err != nil {
			_ = os.Remove(tmpZip)
			return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("package running Windows app bundle: %v", err), Err: err}
		}
		zipInfo, err := os.Stat(tmpZip)
		if err != nil {
			_ = os.Remove(tmpZip)
			return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
		}
		if err := os.Rename(tmpZip, zipPath); err != nil {
			_ = os.Remove(tmpZip)
			return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
		}
		b := SelfBundle{Meta: BundleMeta{Version: ver, Commit: commit, Kind: InstallKindWindowsApp, Format: BundleFormatZip, SHA256: sum, OS: runtime.GOOS, Arch: runtime.GOARCH, Size: zipSize}, FilePath: zipPath, ModTime: zipInfo.ModTime()}
		_ = writeSelfBundleMeta(metaPath, fp, b.Meta)
		return b, nil
	})
}

func (m *Manager) singleflightSelfBundle(ctx context.Context, serveKind string, metaKey cachedSelfBundle, build func() (SelfBundle, error)) (SelfBundle, error) {
	fp := metaKey.fingerprint
	for {
		m.bundleMu.Lock()
		if m.bundleCache == nil {
			m.bundleCache = make(map[string]cachedSelfBundle)
		}
		if m.bundleInflight == nil {
			m.bundleInflight = make(map[string]*inflightSelfBundle)
		}
		if cached, ok := m.bundleCache[serveKind]; ok && cached.fingerprint == fp {
			if serveKind != InstallKindMacOSApp && serveKind != InstallKindWindowsApp {
				m.bundleMu.Unlock()
				return cached.bundle, nil
			}
			if st, serr := os.Stat(cached.bundle.FilePath); serr == nil && st.Size() == cached.bundle.Meta.Size {
				m.bundleMu.Unlock()
				return cached.bundle, nil
			}
		}
		if existing := m.bundleInflight[serveKind]; existing != nil {
			m.bundleMu.Unlock()
			select {
			case <-existing.done:
				if existing.fingerprint == fp {
					return existing.bundle, existing.err
				}
				continue
			case <-ctx.Done():
				return SelfBundle{}, ctx.Err()
			}
		}
		call := &inflightSelfBundle{fingerprint: fp, done: make(chan struct{})}
		m.bundleInflight[serveKind] = call
		m.bundleMu.Unlock()

		go func() {
			b, err := build()
			m.bundleMu.Lock()
			if err == nil {
				entry := metaKey
				entry.bundle = b
				m.bundleCache[serveKind] = entry
			}
			if m.bundleInflight[serveKind] == call {
				delete(m.bundleInflight, serveKind)
			}
			call.bundle, call.err = b, err
			close(call.done)
			m.bundleMu.Unlock()
		}()

		select {
		case <-call.done:
			return call.bundle, call.err
		case <-ctx.Done():
			return SelfBundle{}, ctx.Err()
		}
	}
}
func readSelfBundleMeta(metaPath, wantFP string) (BundleMeta, bool) {
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return BundleMeta{}, false
	}
	var doc persistedSelfBundleMeta
	if err := json.Unmarshal(raw, &doc); err != nil {
		return BundleMeta{}, false
	}
	if doc.Fingerprint != wantFP || len(doc.Meta.SHA256) != 64 || !isHexString(doc.Meta.SHA256) || doc.Meta.Size <= 0 {
		return BundleMeta{}, false
	}
	return doc.Meta, true
}
func writeSelfBundleMeta(metaPath, fp string, meta BundleMeta) error {
	raw, err := json.Marshal(persistedSelfBundleMeta{Fingerprint: fp, Meta: meta})
	if err != nil {
		return err
	}
	tmpPath := filepath.Join(filepath.Dir(metaPath), ".self-bundle-meta-"+randomHexToken(6)+".json")
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, metaPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
func hashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	bufPtr := hashCopyBufPool.Get().(*[]byte)
	defer hashCopyBufPool.Put(bufPtr)
	if _, err := io.CopyBuffer(h, f, *bufPtr); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func DownloadPeerBundleToFile(ctx context.Context, client *http.Client, endpointURL, authToken, destPath string, maxBytes int64, onProgress func(int)) (BundleMeta, string, error) {
	if client == nil {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeNetwork, Message: "peer HTTP client is nil"}
	}
	zzIf(maxBytes <= 0, func() { maxBytes = maxDownloadBytes })
	safeClient := *client
	safeClient.Timeout, safeClient.Jar = 0, nil
	safeClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpointURL, nil)
	if err != nil {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeNetwork, Message: err.Error(), Err: err}
	}
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set(protocol.HeaderProtocol, strconv.Itoa(protocol.CurrentProtocol))
	req.Header.Set(protocol.HeaderVersion, protocol.AppVersion)
	if tok := strings.TrimSpace(authToken); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := safeClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return BundleMeta{}, "", ctx.Err()
		}
		return BundleMeta{}, "", &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("peer bundle request failed: %v", err), Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("peer bundle refused redirect HTTP %d", resp.StatusCode)}
	}
	if resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNotImplemented {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var errDoc struct {
			Code  string `json:"code"`
			Error string `json:"error"`
		}
		if _ = json.Unmarshal(rawErr, &errDoc); errDoc.Code == ErrCodeBundleIncompatible || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNotImplemented {
			msg := strings.TrimSpace(errDoc.Error)
			zzIf(msg == "", func() { msg = fmt.Sprintf("peer bundle incompatible (HTTP %d)", resp.StatusCode) })
			return BundleMeta{}, "", &CheckError{Code: ErrCodeBundleIncompatible, Message: msg}
		}
		return BundleMeta{}, "", &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("peer bundle returned HTTP %d", resp.StatusCode)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("peer bundle returned HTTP %d", resp.StatusCode)}
	}
	meta := BundleMeta{Version: strings.TrimSpace(resp.Header.Get(HeaderBundleVersion)), Commit: strings.TrimSpace(resp.Header.Get(HeaderBundleCommit)), Kind: strings.ToLower(strings.TrimSpace(resp.Header.Get(HeaderBundleKind))), Format: strings.ToLower(strings.TrimSpace(resp.Header.Get(HeaderBundleFormat))), SHA256: strings.ToLower(strings.TrimSpace(resp.Header.Get(HeaderBundleSHA256))), OS: strings.ToLower(strings.TrimSpace(resp.Header.Get(HeaderBundleOS))), Arch: strings.ToLower(strings.TrimSpace(resp.Header.Get(HeaderBundleArch))), Source: strings.ToLower(strings.TrimSpace(resp.Header.Get(HeaderBundleSource))), Size: resp.ContentLength}
	if meta.SHA256 == "" || len(meta.SHA256) != 64 || !isHexString(meta.SHA256) {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeVerifyFailed, Message: "peer bundle response missing valid SHA-256 header"}
	}
	if meta.Format != BundleFormatBinary && meta.Format != BundleFormatZip && meta.Format != BundleFormatTarGz && meta.Format != BundleFormatAPK {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("unsupported peer bundle format %q", meta.Format)}
	}
	if resp.ContentLength > maxBytes {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("peer bundle exceeds maximum size (%d bytes)", maxBytes)}
	}
	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
	}
	defer func() { zzIf(out != nil, func() { _ = out.Close() }) }()
	hasher, limited := sha256.New(), io.LimitReader(resp.Body, maxBytes+1)
	bufPtr := hashCopyBufPool.Get().(*[]byte)
	defer hashCopyBufPool.Put(bufPtr)
	buf := *bufPtr
	var written int64
	progressCb := fetchutil.PercentProgress(5, onProgress)
	for {
		n, rerr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxBytes {
				_ = out.Close()
				out = nil
				_ = os.Remove(destPath)
				return BundleMeta{}, "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("peer bundle exceeds maximum size (%d bytes)", maxBytes)}
			}
			if _, werr := out.Write(buf[:n]); werr != nil {
				_ = out.Close()
				out = nil
				_ = os.Remove(destPath)
				return BundleMeta{}, "", &CheckError{Code: ErrCodeApplyFailed, Message: werr.Error(), Err: werr}
			}
			_, _ = hasher.Write(buf[:n])
			zzIf(progressCb != nil, func() { progressCb(written, resp.ContentLength) })
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			_ = out.Close()
			out = nil
			if _ = os.Remove(destPath); ctx.Err() != nil {
				return BundleMeta{}, "", ctx.Err()
			}
			return BundleMeta{}, "", &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("peer bundle stream failed: %v", rerr), Err: rerr}
		}
	}
	if err := out.Close(); err != nil {
		out = nil
		return BundleMeta{}, "", &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
	}
	out = nil
	zzIf(onProgress != nil, func() { onProgress(100) })
	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if err := fetchutil.VerifySHA256(actualSHA, meta.SHA256); err != nil {
		_ = os.Remove(destPath)
		return BundleMeta{}, "", &CheckError{Code: ErrCodeChecksumMismatch, Message: fmt.Sprintf("peer bundle SHA-256 mismatch (expected %s, got %s)", meta.SHA256, actualSHA)}
	}
	meta.Size = written
	return meta, actualSHA, nil
}
