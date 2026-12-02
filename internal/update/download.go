package update

import (
	"bot-hub/internal/fetchutil"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxSumsBytes     = 1 << 20   // 1 MiB
	maxDownloadBytes = 512 << 20 // 512 MiB
)

// ParseSHA256Sums parses standard sha256sum / shasum -a 256 text into filename -> lowercase hex digest.
func ParseSHA256Sums(raw string) map[string]string {
	out := make(map[string]string)
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		digest := strings.ToLower(strings.TrimSpace(fields[0]))
		if len(digest) != 64 || !isHexString(digest) {
			continue
		}
		name := strings.TrimSpace(fields[1])
		name = strings.TrimPrefix(name, "*")
		name = strings.TrimPrefix(name, "./")
		name = filepath.Base(name)
		if name != "" && name != "." && name != "/" {
			out[name] = digest
		}
	}
	return out
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return len(s) > 0
}

// SelectAssetForTarget selects the matching release archive and expected SHA-256 from SHA256SUMS.txt.
func SelectAssetForTarget(sums map[string]string, version, installKind, goos, goarch string) (string, string, bool) {
	ver := strings.TrimPrefix(strings.TrimSpace(version), "v")
	ver = strings.TrimPrefix(ver, "V")
	if ver == "" {
		return "", "", false
	}
	var candidates []string
	switch installKind {
	case InstallKindMacOSApp:
		archLabel := goarch
		if goarch == "amd64" {
			archLabel = "x86_64"
		}
		candidates = []string{
			fmt.Sprintf("Pebble_%s_macos_%s.zip", ver, archLabel),
			fmt.Sprintf("Pebble_%s_macos_universal.zip", ver),
		}
	case InstallKindBinary:
		ext := "tar.gz"
		if goos == "windows" {
			ext = "zip"
		}
		candidates = []string{
			fmt.Sprintf("pebble_%s_%s_%s.%s", ver, goos, goarch, ext),
		}
	default:
		return "", "", false
	}
	for _, name := range candidates {
		if sha, ok := sums[name]; ok && sha != "" {
			return name, sha, true
		}
	}
	return "", "", false
}

func (c *Checker) downloadHTTPClient(proxyURL string) (*http.Client, func(), error) {
	cleanProxy, err := ValidateProxyURL(proxyURL)
	if err != nil {
		return nil, nil, err
	}
	if cleanProxy == "" {
		if c.HTTPClient != nil {
			cp := *c.HTTPClient
			cp.Timeout = 0
			cp.Jar = nil
			cp.CheckRedirect = fetchutil.SafeCheckRedirect(c.AllowPrivateHosts, c.HTTPClient.CheckRedirect)
			return &cp, func() {}, nil
		}
		tr := &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			ResponseHeaderTimeout: 30 * time.Second,
			IdleConnTimeout:       30 * time.Second,
		}
		return &http.Client{
			Transport:     tr,
			Jar:           nil,
			CheckRedirect: fetchutil.SafeCheckRedirect(c.AllowPrivateHosts, nil),
		}, tr.CloseIdleConnections, nil
	}
	u, _ := url.Parse(cleanProxy)
	tr := &http.Transport{
		Proxy:                 http.ProxyURL(u),
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       15 * time.Second,
	}
	return &http.Client{
		Transport:     tr,
		Jar:           nil,
		CheckRedirect: fetchutil.SafeCheckRedirect(c.AllowPrivateHosts, nil),
	}, tr.CloseIdleConnections, nil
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

func (c *Checker) fetchReleaseAssetBytes(ctx context.Context, client *http.Client, repo, tag, assetName string, maxBytes int64) ([]byte, error) {
	tmpFile, err := os.CreateTemp("", "pebble-upd-buf-*")
	if err != nil {
		return nil, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)

	if _, err := c.downloadReleaseAssetToFile(ctx, client, repo, tag, assetName, tmpPath, maxBytes, nil); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, &CheckError{Code: ErrCodeApplyFailed, Message: err.Error(), Err: err}
	}
	return raw, nil
}

func (c *Checker) downloadReleaseAssetToFile(
	ctx context.Context,
	client *http.Client,
	repo, tag, assetName, destPath string,
	maxBytes int64,
	onProgress func(pct int),
) (string, error) {
	directURL := c.releaseDownloadURL(repo, tag, assetName)
	sha, statusCode, err := c.streamURLToFile(ctx, client, directURL, "", "", destPath, maxBytes, onProgress)
	if err == nil {
		return sha, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}

	// Private repo fallback: look up release asset via GitHub REST API when direct web download returns 401/403/404.
	apiBase := c.explicitAPIBase()
	if apiBase == "" {
		apiBase = DefaultAPIBase
	}
	if statusCode == http.StatusNotFound || statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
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
	if statusCode == http.StatusNotFound {
		return "", &CheckError{
			Code:    ErrCodeAssetNotFound,
			Message: fmt.Sprintf("release asset %q not found for %s", assetName, tag),
		}
	}
	return "", err
}

// isSafeAssetAPIURL ensures an asset download URL returned by the GitHub Releases API
// matches apiBase's scheme and host (and uses https unless AllowPrivateHosts is explicitly set)
// before any Authorization bearer token is attached.
func isSafeAssetAPIURL(rawAssetURL, apiBase string, allowPrivate bool) bool {
	assetU, err := url.Parse(strings.TrimSpace(rawAssetURL))
	if err != nil || assetU.Host == "" || assetU.User != nil {
		return false
	}
	baseU, err := url.Parse(strings.TrimSpace(apiBase))
	if err != nil || baseU.Host == "" {
		return false
	}
	if !strings.EqualFold(assetU.Host, baseU.Host) {
		return false
	}
	if !strings.EqualFold(assetU.Scheme, baseU.Scheme) {
		return false
	}
	if !allowPrivate && !strings.EqualFold(assetU.Scheme, "https") {
		return false
	}
	return true
}

func (c *Checker) lookupGitHubAPIAssetURL(ctx context.Context, client *http.Client, apiBase, repo, tag, assetName, token string) (string, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/tags/%s", strings.TrimRight(apiBase, "/"), repo, url.PathEscape(tag))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", c.userAgent())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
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
				return "", &CheckError{
					Code:    ErrCodeInvalidResponse,
					Message: fmt.Sprintf("untrusted release asset API URL for %q", assetName),
				}
			}
			return cand, nil
		}
	}
	return "", os.ErrNotExist
}

func (c *Checker) streamURLToFile(
	ctx context.Context,
	client *http.Client,
	targetURL, authHeader, acceptHeader, destPath string,
	maxBytes int64,
	onProgress func(pct int),
) (string, int, error) {
	res, err := fetchutil.DownloadToFile(ctx, fetchutil.DownloadOptions{
		Client:            client,
		URL:               targetURL,
		DestPath:          destPath,
		UserAgent:         c.userAgent(),
		Accept:            acceptHeader,
		Authorization:     authHeader,
		MaxBytes:          maxBytes,
		FileMode:          0o600,
		OnProgress:        fetchutil.PercentProgress(5, onProgress),
		AllowPrivateHosts: c.AllowPrivateHosts,
	})
	if err != nil {
		if ctx.Err() != nil {
			return "", res.StatusCode, ctx.Err()
		}
		var httpErr *fetchutil.HTTPStatusError
		if errors.As(err, &httpErr) {
			if httpErr.StatusCode == http.StatusTooManyRequests {
				return "", httpErr.StatusCode, &CheckError{
					Code:    ErrCodeRateLimited,
					Message: "download rate limit reached; try again later",
				}
			}
			return "", httpErr.StatusCode, &CheckError{
				Code:    ErrCodeNetwork,
				Message: fmt.Sprintf("download returned HTTP %d", httpErr.StatusCode),
			}
		}
		if errors.Is(err, fetchutil.ErrSizeExceeded) {
			return "", res.StatusCode, &CheckError{
				Code:    ErrCodeVerifyFailed,
				Message: fmt.Sprintf("release asset exceeds maximum size (%d bytes)", maxBytes),
			}
		}
		if errors.Is(err, fetchutil.ErrFileOp) {
			return "", res.StatusCode, &CheckError{
				Code:    ErrCodeApplyFailed,
				Message: err.Error(),
				Err:     err,
			}
		}
		return "", res.StatusCode, &CheckError{
			Code:    ErrCodeNetwork,
			Message: fmt.Sprintf("download failed: %v", err),
			Err:     err,
		}
	}
	if onProgress != nil {
		onProgress(100)
	}
	return res.SHA256, res.StatusCode, nil
}
