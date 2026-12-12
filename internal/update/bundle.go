package update

import (
	"bot-hub/internal/fetchutil"
	"bot-hub/internal/protocol"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	BundleFormatBinary = "binary"
	BundleFormatZip    = "zip"

	ErrCodeBundleIncompatible = "bundle_incompatible"

	HeaderBundleVersion = "X-Pebble-Update-Version"
	HeaderBundleCommit  = "X-Pebble-Update-Commit"
	HeaderBundleKind    = "X-Pebble-Update-Kind"
	HeaderBundleFormat  = "X-Pebble-Update-Format"
	HeaderBundleSHA256  = "X-Pebble-Update-SHA256"
	HeaderBundleOS      = "X-Pebble-Update-OS"
	HeaderBundleArch    = "X-Pebble-Update-Arch"
)

type BundleMeta struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Kind    string `json:"kind"`
	Format  string `json:"format"`
	SHA256  string `json:"sha256"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Size    int64  `json:"size"`
}

type SelfBundle struct {
	Meta     BundleMeta
	FilePath string
	ModTime  time.Time
}

type cachedSelfBundle struct {
	fingerprint string
	bundle      SelfBundle
}

func CanServeSelfBundleFor(target InstallTarget, hostOS, hostArch, wantOS, wantArch, wantKind string) (string, bool) {
	if !target.Supported || strings.TrimSpace(target.Path) == "" {
		return "", false
	}
	osReq := strings.ToLower(strings.TrimSpace(wantOS))
	if osReq == "" {
		osReq = hostOS
	}
	archReq := strings.ToLower(strings.TrimSpace(wantArch))
	if archReq == "" {
		archReq = hostArch
	}
	if osReq != hostOS || archReq != hostArch {
		return "", false
	}
	kindReq := strings.ToLower(strings.TrimSpace(wantKind))
	if kindReq == "" {
		kindReq = target.Kind
	}
	switch {
	case target.Kind == InstallKindBinary && kindReq == InstallKindBinary:
		return InstallKindBinary, true
	case target.Kind == InstallKindMacOSApp && kindReq == InstallKindMacOSApp:
		return InstallKindMacOSApp, true
	case target.Kind == InstallKindMacOSApp && kindReq == InstallKindBinary:
		return InstallKindBinary, true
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
	target := m.InstallTarget()
	serveKind, ok := CanServeSelfBundleFor(target, runtime.GOOS, runtime.GOARCH, wantOS, wantArch, wantKind)
	if !ok {
		return SelfBundle{}, &CheckError{
			Code:    ErrCodeBundleIncompatible,
			Message: fmt.Sprintf("host cannot serve self-bundle for %s/%s (%s)", strings.TrimSpace(wantOS), strings.TrimSpace(wantArch), strings.TrimSpace(wantKind)),
		}
	}

	m.bundleMu.Lock()
	defer m.bundleMu.Unlock()
	if m.bundleCache == nil {
		m.bundleCache = make(map[string]cachedSelfBundle)
	}

	ver := m.CurrentVersion()
	commit := strings.TrimSpace(protocol.BuildCommit)

	if serveKind == InstallKindBinary {
		srcPath := target.Path
		if target.Kind == InstallKindMacOSApp {
			srcPath = filepath.Join(target.Path, "Contents", "Resources", "bin", "pebble")
		}
		info, err := os.Stat(srcPath)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
			return SelfBundle{}, &CheckError{
				Code:    ErrCodeBundleIncompatible,
				Message: fmt.Sprintf("running binary not available at %s", srcPath),
				Err:     err,
			}
		}
		fp := fmt.Sprintf("bin|%s|%d|%d|%s|%s", srcPath, info.Size(), info.ModTime().UnixNano(), ver, commit)
		if cached, ok := m.bundleCache[serveKind]; ok && cached.fingerprint == fp {
			return cached.bundle, nil
		}
		sum, err := hashFileSHA256(srcPath)
		if err != nil {
			return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("hash running binary: %v", err), Err: err}
		}
		b := SelfBundle{
			Meta: BundleMeta{
				Version: ver,
				Commit:  commit,
				Kind:    InstallKindBinary,
				Format:  BundleFormatBinary,
				SHA256:  sum,
				OS:      runtime.GOOS,
				Arch:    runtime.GOARCH,
				Size:    info.Size(),
			},
			FilePath: srcPath,
			ModTime:  info.ModTime(),
		}
		m.bundleCache[serveKind] = cachedSelfBundle{fingerprint: fp, bundle: b}
		return b, nil
	}

	// InstallKindMacOSApp -> lazy single cached zip at <stateDir>/self-app.zip
	sidecarBin := filepath.Join(target.Path, "Contents", "Resources", "bin", "pebble")
	binInfo, err := os.Stat(sidecarBin)
	if err != nil || !binInfo.Mode().IsRegular() {
		return SelfBundle{}, &CheckError{
			Code:    ErrCodeBundleIncompatible,
			Message: "running app bundle is missing Contents/Resources/bin/pebble",
			Err:     err,
		}
	}
	appInfo, err := os.Stat(target.Path)
	if err != nil || !appInfo.IsDir() {
		return SelfBundle{}, &CheckError{
			Code:    ErrCodeBundleIncompatible,
			Message: "running app bundle not found",
			Err:     err,
		}
	}
	fp := fmt.Sprintf("app|%s|%d|%d|%d|%s|%s", target.Path, binInfo.Size(), binInfo.ModTime().UnixNano(), appInfo.ModTime().UnixNano(), ver, commit)

	cacheDir := os.TempDir()
	if strings.TrimSpace(m.statePath) != "" {
		cacheDir = filepath.Dir(m.statePath)
		_ = os.MkdirAll(cacheDir, 0o755)
	}
	zipPath := filepath.Join(cacheDir, "self-app.zip")

	if cached, ok := m.bundleCache[serveKind]; ok && cached.fingerprint == fp {
		if st, serr := os.Stat(cached.bundle.FilePath); serr == nil && st.Size() == cached.bundle.Meta.Size {
			return cached.bundle, nil
		}
	}

	tmpZip := filepath.Join(cacheDir, ".self-app-"+randomHexToken(6)+".zip")
	_ = os.Remove(tmpZip)
	cmd := exec.CommandContext(ctx, "/usr/bin/ditto", "-c", "-k", "--sequesterRsrc", "--keepParent", target.Path, tmpZip)
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmpZip)
		return SelfBundle{}, &CheckError{
			Code:    ErrCodeApplyFailed,
			Message: fmt.Sprintf("package running app bundle: %s", strings.TrimSpace(string(out))),
			Err:     err,
		}
	}
	sum, err := hashFileSHA256(tmpZip)
	if err != nil {
		_ = os.Remove(tmpZip)
		return SelfBundle{}, &CheckError{Code: ErrCodeApplyFailed, Message: fmt.Sprintf("hash packaged app bundle: %v", err), Err: err}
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
	b := SelfBundle{
		Meta: BundleMeta{
			Version: ver,
			Commit:  commit,
			Kind:    InstallKindMacOSApp,
			Format:  BundleFormatZip,
			SHA256:  sum,
			OS:      runtime.GOOS,
			Arch:    runtime.GOARCH,
			Size:    zipInfo.Size(),
		},
		FilePath: zipPath,
		ModTime:  zipInfo.ModTime(),
	}
	m.bundleCache[serveKind] = cachedSelfBundle{fingerprint: fp, bundle: b}
	return b, nil
}

func hashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func DownloadPeerBundleToFile(
	ctx context.Context,
	client *http.Client,
	endpointURL, authToken, destPath string,
	maxBytes int64,
	onProgress func(int),
) (BundleMeta, string, error) {
	if client == nil {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeNetwork, Message: "peer HTTP client is nil"}
	}
	if maxBytes <= 0 {
		maxBytes = maxDownloadBytes
	}
	safeClient := *client
	safeClient.Timeout = 0
	safeClient.Jar = nil
	safeClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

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
		_ = json.Unmarshal(rawErr, &errDoc)
		if errDoc.Code == ErrCodeBundleIncompatible || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNotImplemented {
			msg := strings.TrimSpace(errDoc.Error)
			if msg == "" {
				msg = fmt.Sprintf("peer bundle incompatible (HTTP %d)", resp.StatusCode)
			}
			return BundleMeta{}, "", &CheckError{Code: ErrCodeBundleIncompatible, Message: msg}
		}
		return BundleMeta{}, "", &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("peer bundle returned HTTP %d", resp.StatusCode)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("peer bundle returned HTTP %d", resp.StatusCode)}
	}

	meta := BundleMeta{
		Version: strings.TrimSpace(resp.Header.Get(HeaderBundleVersion)),
		Commit:  strings.TrimSpace(resp.Header.Get(HeaderBundleCommit)),
		Kind:    strings.ToLower(strings.TrimSpace(resp.Header.Get(HeaderBundleKind))),
		Format:  strings.ToLower(strings.TrimSpace(resp.Header.Get(HeaderBundleFormat))),
		SHA256:  strings.ToLower(strings.TrimSpace(resp.Header.Get(HeaderBundleSHA256))),
		OS:      strings.ToLower(strings.TrimSpace(resp.Header.Get(HeaderBundleOS))),
		Arch:    strings.ToLower(strings.TrimSpace(resp.Header.Get(HeaderBundleArch))),
		Size:    resp.ContentLength,
	}
	if meta.SHA256 == "" || len(meta.SHA256) != 64 || !isHexString(meta.SHA256) {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeVerifyFailed, Message: "peer bundle response missing valid SHA-256 header"}
	}
	if meta.Format != BundleFormatBinary && meta.Format != BundleFormatZip {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("unsupported peer bundle format %q", meta.Format)}
	}
	if resp.ContentLength > maxBytes {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("peer bundle exceeds maximum size (%d bytes)", maxBytes)}
	}

	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
	}
	defer func() {
		if out != nil {
			_ = out.Close()
		}
	}()

	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, maxBytes+1)
	buf := make([]byte, 32*1024)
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
			if progressCb != nil {
				progressCb(written, resp.ContentLength)
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			_ = out.Close()
			out = nil
			_ = os.Remove(destPath)
			if ctx.Err() != nil {
				return BundleMeta{}, "", ctx.Err()
			}
			return BundleMeta{}, "", &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("peer bundle stream failed: %v", rerr), Err: rerr}
		}
	}
	if err := out.Sync(); err != nil {
		return BundleMeta{}, "", &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
	}
	if err := out.Close(); err != nil {
		out = nil
		return BundleMeta{}, "", &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
	}
	out = nil
	if onProgress != nil {
		onProgress(100)
	}
	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if err := fetchutil.VerifySHA256(actualSHA, meta.SHA256); err != nil {
		_ = os.Remove(destPath)
		return BundleMeta{}, "", &CheckError{
			Code:    ErrCodeChecksumMismatch,
			Message: fmt.Sprintf("peer bundle SHA-256 mismatch (expected %s, got %s)", meta.SHA256, actualSHA),
		}
	}
	meta.Size = written
	return meta, actualSHA, nil
}
