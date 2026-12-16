package browser

import (
	"archive/zip"
	"bot-hub/internal/fetchutil"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	defaultCfTMetadataURL       = "https://googlechromelabs.github.io/chrome-for-testing/last-known-good-versions-with-downloads.json"
	defaultCfTMetadataTimeout   = 15 * time.Second
	maxCfTMetadataBytes         = 10 << 20  // 10 MiB
	maxHeadlessShellZipBytes    = 300 << 20 // 300 MiB
	maxHeadlessShellExtractByte = 1 << 30   // 1 GiB
	maxHeadlessShellFileBytes   = 512 << 20 // 512 MiB
	maxHeadlessShellZipEntries  = 16384
)

// InstallOptions configures downloading and caching chrome-headless-shell.
type InstallOptions struct {
	Force       bool
	CacheRoot   string
	MetadataURL string
	HTTPClient  *http.Client
	Progress    io.Writer
}

// InstallResult describes the installed or already-present chrome-headless-shell binary.
type InstallResult struct {
	Version          string `json:"version"`
	Platform         string `json:"platform"`
	ExecutablePath   string `json:"executablePath"`
	AlreadyInstalled bool   `json:"alreadyInstalled"`
}

type cftLastKnownGood struct {
	Channels struct {
		Stable struct {
			Version   string `json:"version"`
			Downloads struct {
				ChromeHeadlessShell []struct {
					Platform string `json:"platform"`
					URL      string `json:"url"`
				} `json:"chrome-headless-shell"`
			} `json:"downloads"`
		} `json:"Stable"`
	} `json:"channels"`
}

// DefaultHeadlessShellCacheRoot returns the default cache directory for chrome-headless-shell.
func DefaultHeadlessShellCacheRoot() (string, error) {
	if cacheDir, err := os.UserCacheDir(); err == nil && strings.TrimSpace(cacheDir) != "" {
		return filepath.Join(cacheDir, "pebble", "chrome-headless-shell"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("unable to determine user cache directory")
	}
	return filepath.Join(home, ".cache", "pebble", "chrome-headless-shell"), nil
}

func cftPlatformFor(goos, goarch string) (string, error) {
	switch goos {
	case "darwin":
		switch goarch {
		case "arm64":
			return "mac-arm64", nil
		case "amd64":
			return "mac-x64", nil
		}
	case "linux":
		if goarch == "amd64" {
			return "linux64", nil
		}
	case "windows":
		switch goarch {
		case "amd64":
			return "win64", nil
		case "386":
			return "win32", nil
		}
	}
	return "", fmt.Errorf("chrome-headless-shell is not published by Chrome for Testing for %s/%s; install system chromium and set PEBBLE_BROWSER_EXECUTABLE_PATH if needed", goos, goarch)
}

func headlessShellBinaryName(goos string) string {
	if goos == "windows" {
		return "chrome-headless-shell.exe"
	}
	return "chrome-headless-shell"
}

func isLoopbackURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func isValidExecutableBinary(path, goos string) bool {
	info, err := os.Stat(path)
	if err != nil || info == nil || !info.Mode().IsRegular() {
		return false
	}
	if goos != "windows" && info.Mode()&0o111 == 0 {
		return false
	}
	return true
}

func findExistingCachedHeadlessShell(cacheRoot, platform, goos string) (exePath, version string) {
	exeName := headlessShellBinaryName(goos)
	if direct := filepath.Join(cacheRoot, exeName); isValidExecutableBinary(direct, goos) {
		return direct, ""
	}
	entries, err := os.ReadDir(cacheRoot)
	if err != nil {
		return "", ""
	}
	var dirs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.Contains(name, ".tmp-") || strings.Contains(name, ".old-") {
			continue
		}
		dirs = append(dirs, name)
	}
	sortVersionsDesc(dirs)
	for _, ver := range dirs {
		verDir := filepath.Join(cacheRoot, ver)
		if p := findBinaryInVersionDir(verDir, platform, goos); p != "" {
			return p, ver
		}
	}
	return "", ""
}

func findBinaryInVersionDir(verDir, platform, goos string) string {
	exeName := headlessShellBinaryName(goos)
	candidates := []string{
		filepath.Join(verDir, "chrome-headless-shell-"+platform, exeName),
		filepath.Join(verDir, exeName),
	}
	for _, p := range candidates {
		if isValidExecutableBinary(p, goos) {
			return p
		}
	}
	entries, err := os.ReadDir(verDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(verDir, e.Name(), exeName)
		if isValidExecutableBinary(p, goos) {
			return p
		}
	}
	return ""
}

// InstallHeadlessShell downloads and caches the Chrome for Testing chrome-headless-shell
// binary for the current OS/architecture into CacheRoot.
func InstallHeadlessShell(ctx context.Context, opts InstallOptions) (*InstallResult, error) {
	return installHeadlessShellFor(ctx, opts, runtime.GOOS, runtime.GOARCH)
}

func installHeadlessShellFor(ctx context.Context, opts InstallOptions, goos, goarch string) (*InstallResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	platform, err := cftPlatformFor(goos, goarch)
	if err != nil {
		return nil, err
	}
	cacheRoot := strings.TrimSpace(opts.CacheRoot)
	if cacheRoot == "" {
		cacheRoot, err = DefaultHeadlessShellCacheRoot()
		if err != nil {
			return nil, err
		}
	}

	if !opts.Force {
		if existing, ver := findExistingCachedHeadlessShell(cacheRoot, platform, goos); existing != "" {
			return &InstallResult{
				Version:          ver,
				Platform:         platform,
				ExecutablePath:   existing,
				AlreadyInstalled: true,
			}, nil
		}
	}

	metaURL := strings.TrimSpace(opts.MetadataURL)
	if metaURL == "" {
		metaURL = defaultCfTMetadataURL
	}
	allowPrivate := opts.HTTPClient != nil || (strings.TrimSpace(opts.MetadataURL) != "" && isLoopbackURL(metaURL))

	version, downloadURL, err := fetchCfTDownloadInfo(ctx, metaURL, platform, opts.HTTPClient, allowPrivate)
	if err != nil {
		return nil, err
	}
	if err := validateVersionSegment(version); err != nil {
		return nil, err
	}

	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return nil, fmt.Errorf("create browser cache directory: %w", err)
	}

	zipPath := filepath.Join(cacheRoot, fmt.Sprintf("%s-%s.tmp-%d.zip", version, platform, os.Getpid()))
	defer func() { _ = os.Remove(zipPath) }()

	var onProgress func(written, total int64)
	if opts.Progress != nil {
		onProgress = fetchutil.PercentProgress(10, func(pct int) {
			fmt.Fprintf(opts.Progress, "Downloading chrome-headless-shell %s (%s): %d%%\n", version, platform, pct)
		})
	}

	_, err = fetchutil.DownloadToFile(ctx, fetchutil.DownloadOptions{
		Client:            opts.HTTPClient,
		URL:               downloadURL,
		DestPath:          zipPath,
		UserAgent:         "pebble-browser-installer",
		MaxBytes:          maxHeadlessShellZipBytes,
		OnProgress:        onProgress,
		AllowPrivateHosts: allowPrivate,
	})
	if err != nil {
		return nil, fmt.Errorf("download chrome-headless-shell %s (%s): %w", version, platform, err)
	}

	tmpDir := filepath.Join(cacheRoot, fmt.Sprintf("%s.tmp-%d", version, os.Getpid()))
	_ = os.RemoveAll(tmpDir)
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("create temp extraction directory: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	exeName := headlessShellBinaryName(goos)
	if err := extractZipTree(zipPath, tmpDir, exeName); err != nil {
		return nil, fmt.Errorf("extract chrome-headless-shell %s: %w", version, err)
	}

	if found := findBinaryInVersionDir(tmpDir, platform, goos); found == "" {
		return nil, fmt.Errorf("extracted archive for chrome-headless-shell %s does not contain executable %s", version, exeName)
	}

	finalDir := filepath.Join(cacheRoot, version)
	if err := atomicReplaceDir(tmpDir, finalDir, cacheRoot, version); err != nil {
		return nil, fmt.Errorf("install chrome-headless-shell %s: %w", version, err)
	}
	committed = true
	_ = os.Remove(zipPath)

	exePath := findBinaryInVersionDir(finalDir, platform, goos)
	if exePath == "" {
		return nil, fmt.Errorf("chrome-headless-shell %s binary missing or not executable after install", version)
	}

	return &InstallResult{
		Version:          version,
		Platform:         platform,
		ExecutablePath:   exePath,
		AlreadyInstalled: false,
	}, nil
}

func fetchCfTDownloadInfo(ctx context.Context, metaURL, platform string, baseClient *http.Client, allowPrivate bool) (version, downloadURL string, err error) {
	if _, err := fetchutil.ValidateRemoteURL(metaURL, allowPrivate); err != nil {
		return "", "", fmt.Errorf("invalid metadata URL: %w", err)
	}
	metaCtx, cancel := context.WithTimeout(ctx, defaultCfTMetadataTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(metaCtx, http.MethodGet, metaURL, nil)
	if err != nil {
		return "", "", fmt.Errorf("build metadata request: %w", err)
	}
	req.Header.Set("User-Agent", "pebble-browser-installer")
	req.Header.Set("Accept", "application/json")

	if baseClient == nil {
		baseClient = http.DefaultClient
	}
	client := *baseClient
	client.Jar = nil
	client.Transport = fetchutil.WrapSafeTransport(baseClient.Transport, allowPrivate)
	client.CheckRedirect = fetchutil.SafeCheckRedirect(allowPrivate, baseClient.CheckRedirect)

	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("fetch Chrome for Testing metadata: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("fetch Chrome for Testing metadata: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCfTMetadataBytes+1))
	if err != nil {
		return "", "", fmt.Errorf("read Chrome for Testing metadata: %w", err)
	}
	if int64(len(body)) > maxCfTMetadataBytes {
		return "", "", fmt.Errorf("Chrome for Testing metadata exceeds %d bytes", maxCfTMetadataBytes)
	}

	var meta cftLastKnownGood
	if err := json.Unmarshal(body, &meta); err != nil {
		return "", "", fmt.Errorf("parse Chrome for Testing metadata: %w", err)
	}
	version = strings.TrimSpace(meta.Channels.Stable.Version)
	if version == "" {
		return "", "", errors.New("Chrome for Testing metadata missing Stable version")
	}
	for _, dl := range meta.Channels.Stable.Downloads.ChromeHeadlessShell {
		if strings.EqualFold(strings.TrimSpace(dl.Platform), platform) && strings.TrimSpace(dl.URL) != "" {
			return version, strings.TrimSpace(dl.URL), nil
		}
	}
	return "", "", fmt.Errorf("Chrome for Testing Stable metadata has no chrome-headless-shell download for platform %q", platform)
}

func validateVersionSegment(version string) error {
	if version == "" || version == "." || version == ".." || strings.ContainsAny(version, `/\`) || strings.ContainsRune(version, '\x00') {
		return fmt.Errorf("invalid Chrome for Testing version %q", version)
	}
	return nil
}

func extractZipTree(archivePath, destDir, exeName string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open zip archive: %w", err)
	}
	defer zr.Close()

	if len(zr.File) > maxHeadlessShellZipEntries {
		return fmt.Errorf("%w (%d entries)", fetchutil.ErrTooManyFiles, maxHeadlessShellZipEntries)
	}

	var totalWritten int64
	for _, zf := range zr.File {
		cleaned, ok := fetchutil.CleanArchivePath(zf.Name)
		if !ok {
			return fmt.Errorf("%w %q", fetchutil.ErrUnsafePath, zf.Name)
		}
		if zf.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink entry %q is not allowed", fetchutil.ErrUnsafePath, zf.Name)
		}
		isDir := zf.FileInfo().IsDir() || strings.HasSuffix(zf.Name, "/")
		if !isDir && zf.Mode()&os.ModeType != 0 {
			return fmt.Errorf("%w: unsupported file type for %q", fetchutil.ErrUnsafePath, zf.Name)
		}

		targetPath := filepath.Join(destDir, filepath.FromSlash(cleaned))
		rel, err := filepath.Rel(destDir, targetPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return fmt.Errorf("%w %q", fetchutil.ErrUnsafePath, zf.Name)
		}

		if isDir {
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return err
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return err
		}

		remaining := maxHeadlessShellExtractByte - totalWritten
		if remaining <= 0 || zf.UncompressedSize64 > uint64(remaining) {
			return fmt.Errorf("%w (%d total bytes)", fetchutil.ErrSizeExceeded, maxHeadlessShellExtractByte)
		}
		if zf.UncompressedSize64 > uint64(maxHeadlessShellFileBytes) {
			return fmt.Errorf("%w (%d bytes)", fetchutil.ErrSizeExceeded, maxHeadlessShellFileBytes)
		}

		limit := remaining
		if maxHeadlessShellFileBytes < limit {
			limit = maxHeadlessShellFileBytes
		}

		mode := os.FileMode(0o644)
		if zf.Mode()&0o111 != 0 || strings.EqualFold(filepath.Base(targetPath), exeName) {
			mode = 0o755
		}

		rc, err := zf.Open()
		if err != nil {
			return fmt.Errorf("open zip entry %q: %w", zf.Name, err)
		}
		n, writeErr := fetchutil.WriteFileLimited(targetPath, rc, limit, mode, true, false)
		closeErr := rc.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
		totalWritten += n
	}
	return nil
}

func atomicReplaceDir(srcDir, dstDir, cacheRoot, version string) error {
	if _, err := os.Stat(dstDir); err == nil {
		backupDir := filepath.Join(cacheRoot, fmt.Sprintf("%s.old-%d", version, os.Getpid()))
		_ = os.RemoveAll(backupDir)
		if err := os.Rename(dstDir, backupDir); err != nil {
			return err
		}
		if err := os.Rename(srcDir, dstDir); err != nil {
			_ = os.Rename(backupDir, dstDir)
			return err
		}
		_ = os.RemoveAll(backupDir)
		return nil
	}
	return os.Rename(srcDir, dstDir)
}
