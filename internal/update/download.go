package update

import (
	"archive/tar"
	"bot-hub/internal/fetchutil"
	"bufio"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const maxSumsBytes, maxDownloadBytes = 1 << 20, 512 << 20

var (
	updateTarGzBufReaderPool = sync.Pool{New: func() any { return bufio.NewReaderSize(nil, 256*1024) }}
	updateTarGzGzipPool      sync.Pool
)

func ParseSHA256Sums(raw string) map[string]string {
	est := strings.Count(raw, "\n") + 1
	if est > 64 {
		est = 64
	}
	out := make(map[string]string, est)
	for rem := raw; len(rem) > 0; {
		var line string
		if nl := strings.IndexByte(rem, '\n'); nl >= 0 {
			line, rem = rem[:nl], rem[nl+1:]
		} else {
			line, rem = rem, ""
		}
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		sep := 0
		for sep < len(line) && line[sep] != ' ' && line[sep] != '\t' {
			sep++
		}
		if sep != 64 || sep >= len(line) {
			continue
		}
		digest := line[:sep]
		hasUpper := false
		validHex := true
		for i := 0; i < 64; i++ {
			c := digest[i]
			if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
				continue
			}
			if c >= 'A' && c <= 'F' {
				hasUpper = true
				continue
			}
			validHex = false
			break
		}
		if !validHex {
			continue
		}
		if hasUpper {
			digest = strings.ToLower(digest)
		}
		rest := strings.TrimLeft(line[sep:], " \t")
		if rest == "" {
			continue
		}
		nameEnd := 0
		for nameEnd < len(rest) && rest[nameEnd] != ' ' && rest[nameEnd] != '\t' {
			nameEnd++
		}
		name := rest[:nameEnd]
		name = strings.TrimPrefix(name, "*")
		name = strings.TrimPrefix(name, "./")
		if slash := strings.LastIndexAny(name, "/\\"); slash >= 0 {
			name = filepath.Base(name)
		}
		zzIf(name != "" && name != "." && name != "/", func() { out[name] = digest })
	}
	return out
}
func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return len(s) > 0
}
func SelectAssetForTarget(sums map[string]string, version, installKind, goos, goarch string) (string, string, bool) {
	ver := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if ver = strings.TrimPrefix(ver, "V"); ver == "" {
		return "", "", false
	}
	goos = strings.ToLower(strings.TrimSpace(goos))
	goarch = strings.ToLower(strings.TrimSpace(goarch))
	installKind = strings.ToLower(strings.TrimSpace(installKind))
	var candidates []string
	switch installKind {
	case InstallKindMacOSApp:
		archLabel := goarch
		zzIf(goarch == "amd64", func() { archLabel = "x86_64" })
		candidates = []string{fmt.Sprintf("Pebble_%s_macos_%s.zip", ver, archLabel), fmt.Sprintf("Pebble_%s_macos_universal.zip", ver)}
	case InstallKindWindowsApp:
		candidates = []string{fmt.Sprintf("Pebble_%s_windows_desktop_%s.zip", ver, goarch), fmt.Sprintf("Pebble_%s_windows_%s.zip", ver, goarch)}
	case InstallKindAPK:
		abi := androidABIFromArch(goarch)
		if abi != "" {
			candidates = append(candidates, fmt.Sprintf("Pebble_%s_android_%s.apk", ver, abi))
		}
		if goarch != "" && goarch != abi {
			candidates = append(candidates, fmt.Sprintf("Pebble_%s_android_%s.apk", ver, goarch))
		}
		if abi != "" {
			candidates = append(candidates, fmt.Sprintf("pebble-%s-%s.apk", ver, abi))
		}
		if goarch != "" && goarch != abi {
			candidates = append(candidates, fmt.Sprintf("pebble-%s-%s.apk", ver, goarch))
		}
		candidates = append(candidates,
			fmt.Sprintf("Pebble_%s_android_universal.apk", ver),
			fmt.Sprintf("Pebble_%s_android.apk", ver),
			"universal.apk",
		)
	case InstallKindBinary:
		ext := "tar.gz"
		zzIf(goos == "windows", func() { ext = "zip" })
		candidates = []string{fmt.Sprintf("pebble_%s_%s_%s.%s", ver, goos, goarch, ext)}
		if goos == "windows" {
			candidates = append(candidates, fmt.Sprintf("Pebble_%s_windows_desktop_%s.zip", ver, goarch))
		}
	default:
		if goos == "android" {
			return SelectAssetForTarget(sums, ver, InstallKindAPK, goos, goarch)
		}
		return "", "", false
	}
	for _, name := range candidates {
		if sha, ok := sums[name]; ok && sha != "" {
			return name, sha, true
		}
	}
	return "", "", false
}

func androidABIFromArch(goarch string) string {
	switch strings.ToLower(strings.TrimSpace(goarch)) {
	case "arm64", "arm64-v8a", "aarch64":
		return "arm64-v8a"
	case "amd64", "x86_64":
		return "x86_64"
	case "arm", "armeabi-v7a":
		return "armeabi-v7a"
	case "386", "x86":
		return "x86"
	default:
		return strings.ToLower(strings.TrimSpace(goarch))
	}
}

var defaultDownloadHTTPTransport = &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	MaxIdleConns:          32,
	MaxIdleConnsPerHost:   8,
	ResponseHeaderTimeout: 30 * time.Second,
	IdleConnTimeout:       60 * time.Second,
	DisableCompression:    true,
}

func (c *Checker) downloadHTTPClient(proxyURL string) (*http.Client, func(), error) {
	cleanProxy, err := ValidateProxyURL(proxyURL)
	if err != nil {
		return nil, nil, err
	}
	if cleanProxy == "" {
		if c.HTTPClient != nil {
			cp := *c.HTTPClient
			cp.Timeout, cp.Jar = 0, nil
			cp.CheckRedirect = fetchutil.SafeCheckRedirect(c.AllowPrivateHosts, c.HTTPClient.CheckRedirect)
			return &cp, func() {}, nil
		}
		return &http.Client{Transport: defaultDownloadHTTPTransport, Jar: nil, CheckRedirect: fetchutil.SafeCheckRedirect(c.AllowPrivateHosts, nil)}, func() {}, nil
	}
	u, _ := url.Parse(cleanProxy)
	tr := &http.Transport{Proxy: http.ProxyURL(u), MaxIdleConns: 16, MaxIdleConnsPerHost: 8, ResponseHeaderTimeout: 30 * time.Second, IdleConnTimeout: 30 * time.Second, DisableCompression: true}
	return &http.Client{Transport: tr, Jar: nil, CheckRedirect: fetchutil.SafeCheckRedirect(c.AllowPrivateHosts, nil)}, tr.CloseIdleConnections, nil
}
func (c *Checker) effectiveDownloadWebBase() string {
	if v := strings.TrimSpace(os.Getenv("PEBBLE_UPDATE_DOWNLOAD_BASE")); v != "" {
		return strings.TrimRight(v, "/")
	}
	if v := c.explicitWebBase(); v != "" {
		return v
	}
	return DefaultWebBase
}
func (c *Checker) releaseDownloadURL(repo, tag, assetName string) string {
	base := c.effectiveDownloadWebBase()
	return fmt.Sprintf("%s/%s/releases/download/%s/%s", base, repo, url.PathEscape(tag), url.PathEscape(assetName))
}
func (c *Checker) fetchReleaseAssetBytes(ctx context.Context, client *http.Client, repo, tag, assetName string, maxBytes int64, fallbackURLs ...string) ([]byte, error) {
	candidates := c.candidateDownloadURLs(repo, tag, assetName, fallbackURLs)
	var lastErr error
	var lastStatus int
	for _, targetURL := range candidates {
		raw, statusCode, err := c.streamURLToBytes(ctx, client, targetURL, "", "", maxBytes)
		if err == nil {
			return raw, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		lastErr, lastStatus = err, statusCode
	}
	apiBase := c.explicitAPIBase()
	if apiBase = cmp.Or(apiBase, DefaultAPIBase); lastStatus == http.StatusNotFound || lastStatus == http.StatusUnauthorized || lastStatus == http.StatusForbidden {
		if tok := c.effectiveToken(ctx, apiBase); tok != "" {
			assetAPIURL, aerr := c.lookupGitHubAPIAssetURL(ctx, client, apiBase, repo, tag, assetName, tok)
			if aerr != nil && ErrorCodeOf(aerr) == ErrCodeInvalidResponse {
				return nil, aerr
			}
			if aerr == nil && assetAPIURL != "" {
				raw2, _, err2 := c.streamURLToBytes(ctx, client, assetAPIURL, "Bearer "+tok, "application/octet-stream", maxBytes)
				if err2 == nil {
					return raw2, nil
				}
				return nil, err2
			}
		}
	}
	if lastStatus == http.StatusNotFound {
		return nil, &CheckError{Code: ErrCodeAssetNotFound, Message: fmt.Sprintf("release asset %q not found for %s", assetName, tag)}
	}
	return nil, lastErr
}

func (c *Checker) streamURLToBytes(ctx context.Context, client *http.Client, targetURL, authHeader, acceptHeader string, maxBytes int64) ([]byte, int, error) {
	if _, err := fetchutil.ValidateRemoteURL(targetURL, c.AllowPrivateHosts); err != nil {
		return nil, 0, &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("download failed: %v", err), Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, 0, &CheckError{Code: ErrCodeNetwork, Message: err.Error(), Err: err}
	}
	req.Header.Set("User-Agent", c.userAgent())
	zzIf(acceptHeader != "", func() { req.Header.Set("Accept", acceptHeader) })
	zzIf(authHeader != "", func() { req.Header.Set("Authorization", authHeader) })
	baseClient := client
	zzIf(baseClient == nil, func() { baseClient = http.DefaultClient })
	dlClient := *baseClient
	dlClient.Jar = nil
	dlClient.Transport = fetchutil.WrapSafeTransport(baseClient.Transport, c.AllowPrivateHosts)
	dlClient.CheckRedirect = fetchutil.SafeCheckRedirect(c.AllowPrivateHosts, baseClient.CheckRedirect)
	resp, err := dlClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("download failed: %v", err), Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusTooManyRequests {
			return nil, resp.StatusCode, &CheckError{Code: ErrCodeRateLimited, Message: "download rate limit reached; try again later"}
		}
		return nil, resp.StatusCode, &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("download returned HTTP %d", resp.StatusCode)}
	}
	if maxBytes > 0 && resp.ContentLength > maxBytes {
		return nil, resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("release asset exceeds maximum size (%d bytes)", maxBytes)}
	}
	var reader io.Reader = resp.Body
	if maxBytes > 0 {
		reader = io.LimitReader(resp.Body, maxBytes+1)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		if ctx.Err() != nil {
			return nil, resp.StatusCode, ctx.Err()
		}
		return nil, resp.StatusCode, &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("download failed: %v", err), Err: err}
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("release asset exceeds maximum size (%d bytes)", maxBytes)}
	}
	return data, resp.StatusCode, nil
}

// downloadAndExtractBinaryTarGz streams a .tar.gz release asset directly from
// HTTP through SHA-256 hashing, gzip decompression, and tar extraction into
// destDir/.pebble-update-* in a single pass with zero intermediate archive disk I/O.
func (c *Checker) downloadAndExtractBinaryTarGz(ctx context.Context, client *http.Client, repo, tag, assetName, destDir string, maxBytes int64, onProgress func(pct int), fallbackURLs ...string) (stagedPath, actualSHA string, err error) {
	candidates := c.candidateDownloadURLs(repo, tag, assetName, fallbackURLs)
	var lastStatus int
	var lastErr error
	for _, targetURL := range candidates {
		stagedPath, actualSHA, statusCode, dlErr := c.streamTarGzBinaryToDir(ctx, client, targetURL, "", "", destDir, maxBytes, onProgress)
		if dlErr == nil {
			return stagedPath, actualSHA, nil
		}
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		lastStatus, lastErr = statusCode, dlErr
	}
	apiBase := c.explicitAPIBase()
	if apiBase = cmp.Or(apiBase, DefaultAPIBase); lastStatus == http.StatusNotFound || lastStatus == http.StatusUnauthorized || lastStatus == http.StatusForbidden {
		if tok := c.effectiveToken(ctx, apiBase); tok != "" {
			assetAPIURL, aerr := c.lookupGitHubAPIAssetURL(ctx, client, apiBase, repo, tag, assetName, tok)
			if aerr != nil && ErrorCodeOf(aerr) == ErrCodeInvalidResponse {
				return "", "", aerr
			}
			if aerr == nil && assetAPIURL != "" {
				p2, sha2, _, err2 := c.streamTarGzBinaryToDir(ctx, client, assetAPIURL, "Bearer "+tok, "application/octet-stream", destDir, maxBytes, onProgress)
				if err2 == nil {
					return p2, sha2, nil
				}
				return "", "", err2
			}
		}
	}
	if lastStatus == http.StatusNotFound {
		return "", "", &CheckError{Code: ErrCodeAssetNotFound, Message: fmt.Sprintf("release asset %q not found for %s", assetName, tag)}
	}
	return "", "", lastErr
}

type progressCountingReader struct {
	r          io.Reader
	total      int64
	read       int64
	maxBytes   int64
	onProgress func(written, total int64)
}

func (p *progressCountingReader) Read(buf []byte) (int, error) {
	n, err := p.r.Read(buf)
	if n > 0 {
		p.read += int64(n)
		if p.maxBytes > 0 && p.read > p.maxBytes {
			return n, fetchutil.ErrSizeExceeded
		}
		if p.onProgress != nil {
			p.onProgress(p.read, p.total)
		}
	}
	return n, err
}

func (c *Checker) streamTarGzBinaryToDir(ctx context.Context, client *http.Client, targetURL, authHeader, acceptHeader, destDir string, maxBytes int64, onProgress func(pct int)) (string, string, int, error) {
	if _, err := fetchutil.ValidateRemoteURL(targetURL, c.AllowPrivateHosts); err != nil {
		return "", "", 0, &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("download failed: %v", err), Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", "", 0, &CheckError{Code: ErrCodeNetwork, Message: err.Error(), Err: err}
	}
	req.Header.Set("User-Agent", c.userAgent())
	zzIf(acceptHeader != "", func() { req.Header.Set("Accept", acceptHeader) })
	zzIf(authHeader != "", func() { req.Header.Set("Authorization", authHeader) })
	baseClient := client
	zzIf(baseClient == nil, func() { baseClient = http.DefaultClient })
	dlClient := *baseClient
	dlClient.Jar = nil
	dlClient.Transport = fetchutil.WrapSafeTransport(baseClient.Transport, c.AllowPrivateHosts)
	dlClient.CheckRedirect = fetchutil.SafeCheckRedirect(c.AllowPrivateHosts, baseClient.CheckRedirect)
	resp, err := dlClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", "", 0, ctx.Err()
		}
		return "", "", 0, &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("download failed: %v", err), Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusTooManyRequests {
			return "", "", resp.StatusCode, &CheckError{Code: ErrCodeRateLimited, Message: "download rate limit reached; try again later"}
		}
		return "", "", resp.StatusCode, &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("download returned HTTP %d", resp.StatusCode)}
	}
	if maxBytes > 0 && resp.ContentLength > maxBytes {
		return "", "", resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("release asset exceeds maximum size (%d bytes)", maxBytes)}
	}

	hasher := sha256.New()
	pcr := &progressCountingReader{
		r:          io.TeeReader(resp.Body, hasher),
		total:      resp.ContentLength,
		maxBytes:   maxBytes,
		onProgress: fetchutil.PercentProgress(5, onProgress),
	}
	br := updateTarGzBufReaderPool.Get().(*bufio.Reader)
	br.Reset(pcr)
	defer func() {
		br.Reset(nil)
		updateTarGzBufReaderPool.Put(br)
	}()
	var gz *gzip.Reader
	if pooled := updateTarGzGzipPool.Get(); pooled != nil {
		gz = pooled.(*gzip.Reader)
		err = gz.Reset(br)
	} else {
		gz, err = gzip.NewReader(br)
	}
	if err != nil {
		if gz != nil {
			updateTarGzGzipPool.Put(gz)
		}
		return "", "", resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("invalid gzip archive: %v", err), Err: err}
	}
	defer func() {
		_ = gz.Close()
		updateTarGzGzipPool.Put(gz)
	}()

	tr := tar.NewReader(io.LimitReader(gz, 2<<30))
	stagedPath := filepath.Join(destDir, ".pebble-update-"+randomHexToken(6))
	found := false
	for {
		hdr, terr := tr.Next()
		if errors.Is(terr, io.EOF) {
			break
		}
		if terr != nil {
			if errors.Is(terr, fetchutil.ErrSizeExceeded) {
				return "", "", resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("release asset exceeds maximum size (%d bytes)", maxBytes)}
			}
			return "", "", resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("invalid tar archive: %v", terr), Err: terr}
		}
		cleaned, ok := fetchutil.CleanArchivePath(hdr.Name)
		if !ok {
			return "", "", resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("unsafe archive path %q", hdr.Name)}
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		if path.Base(cleaned) != "pebble" {
			continue
		}
		if hdr.Size <= 0 || hdr.Size > maxBinaryExtractBytes {
			return "", "", resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("extracted binary invalid size %d", hdr.Size)}
		}
		n, werr := fetchutil.WriteFileLimited(stagedPath, tr, maxBinaryExtractBytes, 0o755, true, false)
		if werr != nil {
			if errors.Is(werr, fetchutil.ErrSizeExceeded) {
				return "", "", resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: "extracted binary exceeds maximum size"}
			}
			var fileErr *fetchutil.FileOpError
			if errors.As(werr, &fileErr) {
				if fileErr.Op == "create" {
					return "", "", resp.StatusCode, &CheckError{Code: ErrCodeNotWritable, Message: fmt.Sprintf("cannot stage binary in %s: %v", destDir, fileErr.Err), Err: fileErr.Err}
				}
				return "", "", resp.StatusCode, &CheckError{Code: ErrCodeApplyFailed, Message: fileErr.Error(), Err: fileErr.Err}
			}
			return "", "", resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: werr.Error(), Err: werr}
		}
		if n <= 0 {
			_ = os.Remove(stagedPath)
			return "", "", resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: "extracted binary is empty"}
		}
		found = true
		break
	}
	// Drain remaining compressed bytes so SHA-256 covers the full HTTP payload.
	if _, derr := io.Copy(io.Discard, br); derr != nil {
		_ = os.Remove(stagedPath)
		if errors.Is(derr, fetchutil.ErrSizeExceeded) {
			return "", "", resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("release asset exceeds maximum size (%d bytes)", maxBytes)}
		}
		if ctx.Err() != nil {
			return "", "", resp.StatusCode, ctx.Err()
		}
		return "", "", resp.StatusCode, &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("download stream failed: %v", derr), Err: derr}
	}
	if !found {
		return "", "", resp.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: "pebble binary not found inside release archive"}
	}
	zzIf(onProgress != nil, func() { onProgress(100) })
	return stagedPath, hex.EncodeToString(hasher.Sum(nil)), resp.StatusCode, nil
}
func (c *Checker) downloadReleaseAssetToFile(ctx context.Context, client *http.Client, repo, tag, assetName, destPath string, maxBytes int64, onProgress func(pct int), fallbackURLs ...string) (string, error) {
	candidates := c.candidateDownloadURLs(repo, tag, assetName, fallbackURLs)
	var lastStatus int
	var lastErr error
	for _, targetURL := range candidates {
		sha, statusCode, dlErr := c.streamURLToFile(ctx, client, targetURL, "", "", destPath, maxBytes, onProgress)
		if dlErr == nil {
			return sha, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		lastStatus, lastErr = statusCode, dlErr
	}
	apiBase := c.explicitAPIBase()
	if apiBase = cmp.Or(apiBase, DefaultAPIBase); lastStatus == http.StatusNotFound || lastStatus == http.StatusUnauthorized || lastStatus == http.StatusForbidden {
		if tok := c.effectiveToken(ctx, apiBase); tok != "" {
			assetAPIURL, aerr := c.lookupGitHubAPIAssetURL(ctx, client, apiBase, repo, tag, assetName, tok)
			if aerr != nil && ErrorCodeOf(aerr) == ErrCodeInvalidResponse {
				return "", aerr
			}
			if aerr == nil && assetAPIURL != "" {
				sha2, _, err2 := c.streamURLToFile(ctx, client, assetAPIURL, "Bearer "+tok, "application/octet-stream", destPath, maxBytes, onProgress)
				if err2 == nil {
					return sha2, nil
				}
				return "", err2
			}
		}
	}
	if lastStatus == http.StatusNotFound {
		return "", &CheckError{Code: ErrCodeAssetNotFound, Message: fmt.Sprintf("release asset %q not found for %s", assetName, tag)}
	}
	return "", lastErr
}
func isSafeAssetAPIURL(rawAssetURL, apiBase string, allowPrivate bool) bool {
	assetU, err := url.Parse(strings.TrimSpace(rawAssetURL))
	if err != nil || assetU.Host == "" || assetU.User != nil {
		return false
	}
	baseU, err := url.Parse(strings.TrimSpace(apiBase))
	return zzPick(err != nil || baseU.Host == "" || !strings.EqualFold(assetU.Host, baseU.Host) || !strings.EqualFold(assetU.Scheme, baseU.Scheme) || !allowPrivate && !strings.EqualFold(assetU.Scheme, "https"), false, true)
}
func (c *Checker) lookupGitHubAPIAssetURL(ctx context.Context, client *http.Client, apiBase, repo, tag, assetName, token string) (string, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/tags/%s", strings.TrimRight(apiBase, "/"), repo, url.PathEscape(tag))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", c.userAgent())
	zzIf(token != "", func() { req.Header.Set("Authorization", "Bearer "+token) })
	safeClient := *client
	safeClient.Jar = nil
	safeClient.CheckRedirect = fetchutil.SafeCheckRedirect(c.AllowPrivateHosts, client.CheckRedirect)
	resp, err := safeClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("release lookup returned HTTP %d", resp.StatusCode)
	}
	var doc struct {
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&doc); err != nil {
		return "", err
	}
	for _, a := range doc.Assets {
		if a.Name == assetName && strings.TrimSpace(a.URL) != "" {
			cand := strings.TrimSpace(a.URL)
			if !isSafeAssetAPIURL(cand, apiBase, c.AllowPrivateHosts) {
				return "", &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("untrusted release asset API URL for %q", assetName)}
			}
			return cand, nil
		}
	}
	return "", os.ErrNotExist
}
func (c *Checker) streamURLToFile(ctx context.Context, client *http.Client, targetURL, authHeader, acceptHeader, destPath string, maxBytes int64, onProgress func(pct int)) (string, int, error) {
	res, err := fetchutil.DownloadToFile(ctx, fetchutil.DownloadOptions{Client: client, URL: targetURL, DestPath: destPath, UserAgent: c.userAgent(), Accept: acceptHeader, Authorization: authHeader, MaxBytes: maxBytes, FileMode: 0o600, OnProgress: fetchutil.PercentProgress(5, onProgress), AllowPrivateHosts: c.AllowPrivateHosts})
	if err != nil {
		if ctx.Err() != nil {
			return "", res.StatusCode, ctx.Err()
		}
		var httpErr *fetchutil.HTTPStatusError
		if errors.As(err, &httpErr) {
			if httpErr.StatusCode == http.StatusTooManyRequests {
				return "", httpErr.StatusCode, &CheckError{Code: ErrCodeRateLimited, Message: "download rate limit reached; try again later"}
			}
			return "", httpErr.StatusCode, &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("download returned HTTP %d", httpErr.StatusCode)}
		}
		if errors.Is(err, fetchutil.ErrSizeExceeded) {
			return "", res.StatusCode, &CheckError{Code: ErrCodeVerifyFailed, Message: fmt.Sprintf("release asset exceeds maximum size (%d bytes)", maxBytes)}
		}
		if errors.Is(err, fetchutil.ErrFileOp) {
			return "", res.StatusCode, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
		}
		return "", res.StatusCode, &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("download failed: %v", err), Err: err}
	}
	zzIf(onProgress != nil, func() { onProgress(100) })
	return res.SHA256, res.StatusCode, nil
}
