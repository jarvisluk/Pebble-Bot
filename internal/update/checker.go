package update

import (
	"bot-hub/internal/fetchutil"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const DefaultRepo, DefaultAPIBase, ChannelStable, ChannelPrerelease, ErrCodeRateLimited, ErrCodeNetwork, ErrCodeInvalidResponse, ErrCodeInvalidProxy, maxNotesRunes = "jarvisluk/Pebble-Bot", "https://api.github.com", "stable", "prerelease", "rate_limited", "network_error", "invalid_response", "invalid_proxy", 8000

type ReleaseInfo struct {
	Version          string      `json:"version"`
	Tag              string      `json:"tag"`
	Name             string      `json:"name,omitempty"`
	URL              string      `json:"url"`
	Notes            string      `json:"notes,omitempty"`
	PublishedAt      string      `json:"publishedAt,omitempty"`
	Prerelease       bool        `json:"prerelease,omitempty"`
	Build            int64       `json:"build,omitempty"`
	MinClientVersion string      `json:"minClientVersion,omitempty"`
	Compat           *CompatInfo `json:"compat,omitempty"`
	RolloutPercent   int         `json:"rolloutPercent,omitempty"`
	Yanked           bool        `json:"yanked,omitempty"`
	FallbackURLs     []string    `json:"fallbackUrls,omitempty"`
}
type CheckError struct {
	Code, Message string
	Err           error
}

func (e *CheckError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Code
}
func (e *CheckError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type Checker struct {
	Repo, ManifestURL, WebBase, APIBase, CurrentVersion, Token string
	CurrentBuild                                               int64
	ManifestPublicKeys                                         []string
	RequireManifestSignature                                   bool
	FallbackURLs                                               []string
	HTTPClient                                                 *http.Client
	DisableGHAuth, AllowPrivateHosts                           bool
	ghTokenFn                                                  func(context.Context) string
	verMu                                                      sync.RWMutex
}

func (c *Checker) currentVersion() string {
	c.verMu.RLock()
	defer c.verMu.RUnlock()
	return strings.TrimSpace(c.CurrentVersion)
}
func (c *Checker) SetCurrentVersion(v string) {
	c.verMu.Lock()
	c.CurrentVersion = strings.TrimSpace(v)
	c.verMu.Unlock()
}

type githubRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	PublishedAt string `json:"published_at"`
}

func (c *Checker) effectiveRepo() string {
	if v := strings.TrimSpace(os.Getenv("PEBBLE_UPDATE_REPO")); v != "" {
		return strings.Trim(v, "/")
	}
	if v := strings.TrimSpace(c.Repo); v != "" {
		return strings.Trim(v, "/")
	}
	return DefaultRepo
}
func (c *Checker) explicitManifestURL() string {
	if v := strings.TrimSpace(os.Getenv("PEBBLE_UPDATE_MANIFEST_URL")); v != "" {
		return v
	}
	return strings.TrimSpace(c.ManifestURL)
}
func (c *Checker) explicitWebBase() string {
	if v := strings.TrimSpace(os.Getenv("PEBBLE_UPDATE_WEB_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(c.WebBase); v != "" {
		return strings.TrimRight(v, "/")
	}
	return ""
}
func (c *Checker) explicitAPIBase() string {
	if v := strings.TrimSpace(os.Getenv("PEBBLE_UPDATE_API_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(c.APIBase); v != "" {
		return strings.TrimRight(v, "/")
	}
	return ""
}
func (c *Checker) effectiveToken(ctx context.Context, apiBase string) string {
	trustedGH := isTrustedGitHubAuthURL(apiBase)
	allowHTTPSAuth := trustedGH || isHTTPSURL(apiBase) || c.AllowPrivateHosts
	if v := strings.TrimSpace(c.Token); v != "" && allowHTTPSAuth {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("PEBBLE_GITHUB_TOKEN")); v != "" && allowHTTPSAuth {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); v != "" && trustedGH {
		return v
	}
	if c.DisableGHAuth {
		return ""
	}
	if c.ghTokenFn != nil {
		return strings.TrimSpace(c.ghTokenFn(ctx))
	}
	if isOfficialGitHubAPI(apiBase) {
		return resolveGHToken(ctx)
	}
	return ""
}
func ValidateProxyURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", &CheckError{Code: ErrCodeInvalidProxy, Message: fmt.Sprintf("invalid proxy URL %q", raw)}
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return s, nil
	default:
		return "", &CheckError{Code: ErrCodeInvalidProxy, Message: fmt.Sprintf("unsupported proxy scheme %q (use http, https, or socks5)", u.Scheme)}
	}
}

var defaultUpdateHTTPClient = &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, MaxIdleConns: 16, MaxIdleConnsPerHost: 4, IdleConnTimeout: 30 * time.Second}}

func (c *Checker) httpClient(proxyURL string) (*http.Client, func(), error) {
	cleanProxy, err := ValidateProxyURL(proxyURL)
	if err != nil {
		return nil, nil, err
	}
	if cleanProxy == "" {
		base := defaultUpdateHTTPClient
		zzIf(c.HTTPClient != nil, func() { base = c.HTTPClient })
		cp := *base
		cp.Jar = nil
		cp.CheckRedirect = fetchutil.SafeCheckRedirect(c.AllowPrivateHosts, base.CheckRedirect)
		return &cp, func() {}, nil
	}
	u, _ := url.Parse(cleanProxy)
	tr := &http.Transport{Proxy: http.ProxyURL(u), MaxIdleConns: 4, MaxIdleConnsPerHost: 4, IdleConnTimeout: 15 * time.Second}
	return &http.Client{Timeout: 15 * time.Second, Transport: tr, Jar: nil, CheckRedirect: fetchutil.SafeCheckRedirect(c.AllowPrivateHosts, nil)}, tr.CloseIdleConnections, nil
}
func (c *Checker) Check(ctx context.Context, channel, proxyURL, cachedETag string, cached *ReleaseInfo) (*ReleaseInfo, string, error) {
	ch := strings.ToLower(strings.TrimSpace(channel))
	if ch = cmp.Or(ch, ChannelStable); ch != ChannelStable && ch != ChannelPrerelease {
		return nil, "", fmt.Errorf("invalid update channel %q (expected stable or prerelease)", channel)
	}
	client, cleanupClient, err := c.httpClient(proxyURL)
	if err != nil {
		return nil, "", err
	}
	defer cleanupClient()
	repo, expManifest, expWeb, expAPI := c.effectiveRepo(), c.explicitManifestURL(), c.explicitWebBase(), c.explicitAPIBase()
	switch {
	case expManifest != "" && expWeb == "" && expAPI == "":
		info, etag, err := c.checkManifest(ctx, client, repo, ch, expManifest, DefaultWebBase, cachedETag, cached, false)
		if errors.Is(err, errSourceNotFound) {
			return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: "update manifest returned HTTP 404"}
		}
		return info, etag, err
	case expAPI != "" && expManifest == "" && expWeb == "":
		return c.checkGitHubAPI(ctx, client, repo, ch, expAPI, cachedETag, cached, false)
	case expWeb != "" && expManifest == "" && expAPI == "":
		info, etag, err := c.checkGitHubWeb(ctx, client, repo, ch, expWeb, cachedETag, cached, false)
		if errors.Is(err, errSourceNotFound) {
			return nil, "", nil
		}
		return info, etag, err
	}
	useDefaults, manifestURL := expManifest == "" && expWeb == "" && expAPI == "", expManifest
	zzIf(useDefaults, func() { manifestURL = defaultManifestURL(repo) })
	webBase, apiBase := zzPick(useDefaults, DefaultWebBase, expWeb), zzPick(useDefaults, DefaultAPIBase, expAPI)
	var lastErr error
	if manifestURL != "" {
		mctx, cancel := stageContext(ctx, manifestStageTimeout)
		wb := webBase
		wb = cmp.Or(wb, DefaultWebBase)
		info, etag, err := c.checkManifest(mctx, client, repo, ch, manifestURL, wb, cachedETag, cached, true)
		cancel()
		if err == nil {
			if webBase != "" && strings.TrimSpace(c.CurrentVersion) != "" && (info == nil || !IsNewer(info.Version, c.CurrentVersion)) {
				wctx, wcancel := stageContext(ctx, webStageTimeout)
				winfo, wetag, werr := c.checkGitHubWeb(wctx, client, repo, ch, webBase, cachedETag, cached, true)
				wcancel()
				if werr == nil && winfo != nil && (info == nil || IsNewer(winfo.Version, info.Version)) {
					return winfo, wetag, nil
				}
			}
			return info, etag, nil
		}
		if ctx.Err() != nil {
			return nil, "", &CheckError{Code: ErrCodeNetwork, Message: ctx.Err().Error(), Err: ctx.Err()}
		}
		lastErr = err
	}
	if webBase != "" {
		wctx, cancel := stageContext(ctx, webStageTimeout)
		info, etag, err := c.checkGitHubWeb(wctx, client, repo, ch, webBase, cachedETag, cached, true)
		cancel()
		if err == nil {
			return info, etag, nil
		}
		if ctx.Err() != nil {
			return nil, "", &CheckError{Code: ErrCodeNetwork, Message: ctx.Err().Error(), Err: ctx.Err()}
		}
		lastErr = err
	}
	if apiBase != "" {
		return c.checkGitHubAPI(ctx, client, repo, ch, apiBase, cachedETag, cached, true)
	}
	if errors.Is(lastErr, errSourceNotFound) {
		return nil, "", nil
	}
	return nil, "", lastErr
}
func (c *Checker) checkGitHubAPI(ctx context.Context, client *http.Client, repo, ch, base, cachedETag string, cached *ReleaseInfo, taggedETag bool) (*ReleaseInfo, string, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", base, repo)
	zzIf(ch == ChannelPrerelease, func() { endpoint = fmt.Sprintf("%s/repos/%s/releases?per_page=10", base, repo) })
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, "", &CheckError{Code: ErrCodeNetwork, Message: err.Error(), Err: err}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", c.userAgent())
	if tok := c.effectiveToken(ctx, base); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if et := matchETag(cachedETag, etagPrefixAPI, taggedETag); et != "" && cached != nil {
		req.Header.Set("If-None-Match", et)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("unable to reach GitHub: %v", err), Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && cached != nil {
		etag := strings.TrimSpace(resp.Header.Get("ETag"))
		zzIf(etag == "", func() { etag = matchETag(cachedETag, etagPrefixAPI, taggedETag) })
		cp := *cached
		return &cp, tagETag(etag, etagPrefixAPI, taggedETag), nil
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, "", &CheckError{Code: ErrCodeNetwork, Message: err.Error(), Err: err}
	}
	if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode == http.StatusForbidden && isRateLimitResponse(resp, body)) {
		return nil, "", &CheckError{Code: ErrCodeRateLimited, Message: "GitHub API rate limit reached; try again later"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := extractGitHubError(body)
		zzIf(msg == "", func() { msg = fmt.Sprintf("GitHub API returned HTTP %d", resp.StatusCode) })
		return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: msg}
	}
	etag := tagETag(resp.Header.Get("ETag"), etagPrefixAPI, taggedETag)
	if ch == ChannelStable {
		var rel githubRelease
		if err := json.Unmarshal(body, &rel); err != nil {
			return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: "invalid release JSON from GitHub", Err: err}
		}
		if rel.Draft {
			return nil, etag, nil
		}
		info, ok := toReleaseInfo(rel, repo)
		if !ok {
			return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("invalid release metadata for tag %q", rel.TagName)}
		}
		if rel.Prerelease || info.Prerelease {
			return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("prerelease %q is not allowed on stable channel", info.Tag)}
		}
		return info, etag, nil
	}
	var list []githubRelease
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: "invalid releases JSON from GitHub", Err: err}
	}
	var best *ReleaseInfo
	var bestVer Version
	for _, rel := range list {
		if rel.Draft {
			continue
		}
		info, ok := toReleaseInfo(rel, repo)
		if !ok {
			continue
		}
		v, _ := ParseVersion(info.Version)
		zzIf(best == nil || Compare(v, bestVer) > 0, func() { best, bestVer = info, v })
	}
	return best, etag, nil
}
func toReleaseInfo(rel githubRelease, repo string) (*ReleaseInfo, bool) {
	tag := strings.TrimSpace(rel.TagName)
	v, ok := ParseVersion(tag)
	if !ok {
		return nil, false
	}
	urlStr := strings.TrimSpace(rel.HTMLURL)
	if urlStr == "" {
		urlStr = canonicalGitHubReleaseURL(repo, tag)
	} else if !isHTTPSURL(urlStr) {
		return nil, false
	}
	notes := strings.TrimSpace(rel.Body)
	if r := []rune(notes); len(r) > maxNotesRunes {
		notes = string(r[:maxNotesRunes-1]) + "…"
	}
	name := cmp.Or(strings.TrimSpace(rel.Name), tag)
	return &ReleaseInfo{Version: v.Normalized, Tag: tag, Name: name, URL: urlStr, Notes: notes, PublishedAt: strings.TrimSpace(rel.PublishedAt), Prerelease: rel.Prerelease || len(v.Prerelease) > 0}, true
}
func isRateLimitResponse(resp *http.Response, body []byte) bool {
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		return true
	}
	lower := strings.ToLower(string(body))
	return strings.Contains(lower, "rate limit")
}
func extractGitHubError(body []byte) string {
	var doc struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &doc) == nil {
		return strings.TrimSpace(doc.Message)
	}
	return ""
}
func ErrorCodeOf(err error) string {
	var ce *CheckError
	if errors.As(err, &ce) && ce != nil {
		return ce.Code
	}
	return ""
}
