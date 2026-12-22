package update

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

const DefaultWebBase, DefaultRawBase, DefaultManifestBranch, DefaultManifestFile, etagPrefixManifest, etagPrefixAtom, etagPrefixAPI, manifestStageTimeout, webStageTimeout, ghAuthTimeout = "https://github.com", "https://raw.githubusercontent.com", "update-manifest", "update.json", "manifest:", "atom:", "api:", 6 * time.Second, 8 * time.Second, 2 * time.Second

var errSourceNotFound = errors.New("update source not found")

type Manifest struct {
	SchemaVersion int                     `json:"schemaVersion"`
	Repo          string                  `json:"repo,omitempty"`
	GeneratedAt   string                  `json:"generatedAt,omitempty"`
	Channels      map[string]*ReleaseInfo `json:"channels"`
}

func defaultManifestURL(repo string) string {
	return fmt.Sprintf("%s/%s/%s/%s", DefaultRawBase, repo, DefaultManifestBranch, DefaultManifestFile)
}
func stageContext(ctx context.Context, capDuration time.Duration) (context.Context, context.CancelFunc) {
	if capDuration <= 0 {
		return ctx, func() {}
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= capDuration {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, capDuration)
}
func matchETag(cachedETag, prefix string, tagged bool) string {
	if cachedETag == "" {
		return ""
	}
	if !tagged {
		return cachedETag
	}
	if strings.HasPrefix(cachedETag, prefix) {
		return strings.TrimPrefix(cachedETag, prefix)
	}
	return ""
}
func tagETag(etag, prefix string, tagged bool) string {
	if etag = strings.TrimSpace(etag); etag == "" || !tagged {
		return etag
	}
	return prefix + etag
}
func (c *Checker) userAgent() string {
	uaVer := c.currentVersion()
	uaVer = cmp.Or(uaVer, "dev")
	return "Pebble/" + uaVer
}
func isHTTPSURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, "https") && strings.TrimSpace(u.Hostname()) != ""
}
func isTrustedGitHubAuthURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Host))
	return host == "api.github.com" || host == "github.com"
}
func canonicalGitHubReleaseURL(repo, tag string) string {
	return fmt.Sprintf("%s/%s/releases/tag/%s", DefaultWebBase, repo, url.PathEscape(tag))
}
func normalizeReleaseInfo(rel *ReleaseInfo, repo, webBase string) (*ReleaseInfo, bool) {
	if rel == nil {
		return nil, false
	}
	rawTag, rawVer := strings.TrimSpace(rel.Tag), strings.TrimSpace(rel.Version)
	parseTarget := rawVer
	parseTarget = cmp.Or(parseTarget, rawTag)
	v, ok := ParseVersion(parseTarget)
	if !ok && rawTag != "" && rawTag != parseTarget {
		v, ok = ParseVersion(rawTag)
	}
	if !ok {
		return nil, false
	}
	tag := rawTag
	zzSet(tag == "", &tag, "v"+v.Normalized)
	urlStr := strings.TrimSpace(rel.URL)
	if urlStr == "" {
		base := strings.TrimRight(strings.TrimSpace(webBase), "/")
		zzSet(!isHTTPSURL(base), &base, DefaultWebBase)
		urlStr = fmt.Sprintf("%s/%s/releases/tag/%s", base, repo, url.PathEscape(tag))
	} else if !isHTTPSURL(urlStr) {
		return nil, false
	}
	name := cmp.Or(strings.TrimSpace(rel.Name), tag)
	var compat *CompatInfo
	if rel.Compat != nil {
		cp := *rel.Compat
		cp.MinClientVersion = strings.TrimSpace(cp.MinClientVersion)
		cp.MinHubVersion = strings.TrimSpace(cp.MinHubVersion)
		if cp.MinClientVersion != "" || cp.MinHubVersion != "" || cp.HardGate {
			compat = &cp
		}
	}
	minClient := strings.TrimSpace(rel.MinClientVersion)
	if minClient == "" && compat != nil {
		minClient = compat.MinClientVersion
	}
	rollout := rel.RolloutPercent
	if rollout < 0 {
		rollout = 0
	} else if rollout > 100 {
		rollout = 100
	}
	return &ReleaseInfo{
		Version:          v.Normalized,
		Tag:              tag,
		Name:             name,
		URL:              urlStr,
		Notes:            clampNotes(rel.Notes),
		PublishedAt:      strings.TrimSpace(rel.PublishedAt),
		Prerelease:       rel.Prerelease || len(v.Prerelease) > 0,
		Build:            rel.Build,
		MinClientVersion: minClient,
		Compat:           compat,
		RolloutPercent:   rollout,
		Yanked:           rel.Yanked,
		FallbackURLs:     sanitizeFallbackURLs(rel.FallbackURLs),
	}, true
}
func clampNotes(raw string) string {
	notes := strings.TrimSpace(raw)
	if r := []rune(notes); len(r) > maxNotesRunes {
		return string(r[:maxNotesRunes-1]) + "…"
	}
	return notes
}
func (c *Checker) checkManifest(ctx context.Context, client *http.Client, repo, ch, manifestURL, webBase, cachedETag string, cached *ReleaseInfo, taggedETag bool) (*ReleaseInfo, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, "", &CheckError{Code: ErrCodeNetwork, Message: err.Error(), Err: err}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent())
	if et := matchETag(cachedETag, etagPrefixManifest, taggedETag); et != "" && cached != nil {
		req.Header.Set("If-None-Match", et)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("unable to reach update manifest: %v", err), Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && cached != nil {
		etag := strings.TrimSpace(resp.Header.Get("ETag"))
		if etag == "" {
			etag = matchETag(cachedETag, etagPrefixManifest, taggedETag)
		}
		cp := *cached
		return &cp, tagETag(etag, etagPrefixManifest, taggedETag), nil
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", errSourceNotFound
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, "", &CheckError{Code: ErrCodeNetwork, Message: err.Error(), Err: err}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, "", &CheckError{Code: ErrCodeRateLimited, Message: "Update manifest rate limit reached; try again later"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("update manifest returned HTTP %d", resp.StatusCode)}
	}
	if err := c.verifyManifestSignatureIfConfigured(ctx, client, manifestURL, body); err != nil {
		return nil, "", err
	}
	var doc Manifest
	if err := json.Unmarshal(body, &doc); err != nil || doc.SchemaVersion < 1 || doc.Channels == nil {
		return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: "invalid update manifest JSON", Err: err}
	}
	etag := tagETag(resp.Header.Get("ETag"), etagPrefixManifest, taggedETag)
	if ch == ChannelStable {
		info, ok := normalizeReleaseInfo(doc.Channels[ChannelStable], repo, webBase)
		if !ok {
			if doc.Channels[ChannelStable] == nil {
				return nil, etag, nil
			}
			return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: "invalid stable release entry in update manifest"}
		}
		if info.Prerelease {
			return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("prerelease %q is not allowed on stable channel", info.Tag)}
		}
		if info.Yanked {
			return nil, etag, nil
		}
		return info, etag, nil
	}
	var best *ReleaseInfo
	var bestVer Version
	for _, key := range []string{ChannelPrerelease, ChannelStable} {
		info, ok := normalizeReleaseInfo(doc.Channels[key], repo, webBase)
		if !ok || info.Yanked {
			continue
		}
		if v, _ := ParseVersion(info.Version); best == nil || Compare(v, bestVer) > 0 {
			best, bestVer = info, v
		}
	}
	return best, etag, nil
}
func (c *Checker) checkGitHubWeb(ctx context.Context, client *http.Client, repo, ch, webBase, cachedETag string, cached *ReleaseInfo, taggedETag bool) (*ReleaseInfo, string, error) {
	if ch == ChannelPrerelease {
		return c.checkGitHubAtomPrerelease(ctx, client, repo, webBase, cachedETag, cached, taggedETag)
	}
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	latestURL := fmt.Sprintf("%s/%s/releases/latest", webBase, repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return nil, "", &CheckError{Code: ErrCodeNetwork, Message: err.Error(), Err: err}
	}
	req.Header.Set("User-Agent", c.userAgent())
	resp, err := noRedirect.Do(req)
	if err != nil {
		return nil, "", &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("unable to reach GitHub: %v", err), Err: err}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", errSourceNotFound
	}
	if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0") {
		return nil, "", &CheckError{Code: ErrCodeRateLimited, Message: "GitHub rate limit reached; try again later"}
	}
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("GitHub releases endpoint returned HTTP %d", resp.StatusCode)}
	}
	loc := strings.TrimSpace(resp.Header.Get("Location"))
	if loc == "" {
		return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: "GitHub releases redirect missing Location header"}
	}
	targetURL, err := resp.Request.URL.Parse(loc)
	if err != nil {
		return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("invalid redirect URL %q", loc), Err: err}
	}
	if tag, ok := extractTagFromReleasePath(targetURL.Path); ok {
		v, vok := ParseVersion(tag)
		if !vok {
			return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("invalid release tag %q", tag)}
		}
		if len(v.Prerelease) > 0 {
			return nil, "", &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("prerelease tag %q is not allowed on stable channel", tag)}
		}
		releaseURL := targetURL.String()
		if !isHTTPSURL(releaseURL) {
			releaseURL = canonicalGitHubReleaseURL(repo, tag)
		}
		info, sameCached, atomETagReq := &ReleaseInfo{Version: v.Normalized, Tag: tag, Name: tag, URL: releaseURL, Prerelease: false}, cached != nil && (cached.Tag == tag || cached.Version == v.Normalized), ""
		if sameCached {
			atomETagReq = matchETag(cachedETag, etagPrefixAtom, taggedETag)
		}
		if entries, atomETag, notModified, atomErr := c.fetchAtomFeed(ctx, client, repo, webBase, atomETagReq, sameCached); atomErr == nil {
			if notModified && sameCached {
				cp := *cached
				return &cp, tagETag(atomETag, etagPrefixAtom, taggedETag), nil
			}
			for _, e := range entries {
				if e.Tag == tag || e.Version == v.Normalized {
					enriched := *e
					enriched.URL = cmp.Or(enriched.URL, info.URL)
					return &enriched, tagETag(atomETag, etagPrefixAtom, taggedETag), nil
				}
			}
		} else if sameCached {
			cp := *cached
			return &cp, cachedETag, nil
		}
		return info, "", nil
	}
	if cleanPath := strings.TrimRight(targetURL.Path, "/"); strings.HasSuffix(cleanPath, "/releases") {
		return nil, "", nil
	}
	return nil, "", errSourceNotFound
}
func (c *Checker) checkGitHubAtomPrerelease(ctx context.Context, client *http.Client, repo, webBase, cachedETag string, cached *ReleaseInfo, taggedETag bool) (*ReleaseInfo, string, error) {
	atomETagReq := matchETag(cachedETag, etagPrefixAtom, taggedETag)
	entries, atomETag, notModified, err := c.fetchAtomFeed(ctx, client, repo, webBase, atomETagReq, cached != nil)
	if err != nil {
		return nil, "", err
	}
	tagged := tagETag(atomETag, etagPrefixAtom, taggedETag)
	if notModified && cached != nil {
		cp := *cached
		return &cp, tagged, nil
	}
	var best *ReleaseInfo
	var bestVer Version
	for _, info := range entries {
		v, ok := ParseVersion(info.Version)
		if !ok {
			continue
		}
		if best == nil || Compare(v, bestVer) > 0 {
			best, bestVer = info, v
		}
	}
	return best, tagged, nil
}

type atomFeed struct {
	XMLName xml.Name    `xml:"feed"`
	Entries []atomEntry `xml:"entry"`
}
type atomEntry struct {
	ID      string      `xml:"id"`
	Updated string      `xml:"updated"`
	Title   string      `xml:"title"`
	Links   []atomLink  `xml:"link"`
	Content atomContent `xml:"content"`
}
type atomLink struct {
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
}
type atomContent struct {
	Type string `xml:"type,attr"`
	Body string `xml:",chardata"`
}

func (c *Checker) fetchAtomFeed(ctx context.Context, client *http.Client, repo, webBase, ifNoneMatch string, allowNotModified bool) ([]*ReleaseInfo, string, bool, error) {
	endpoint := fmt.Sprintf("%s/%s/releases.atom", webBase, repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, "", false, &CheckError{Code: ErrCodeNetwork, Message: err.Error(), Err: err}
	}
	req.Header.Set("Accept", "application/atom+xml, application/xml;q=0.9, */*;q=0.8")
	req.Header.Set("User-Agent", c.userAgent())
	if ifNoneMatch != "" && allowNotModified {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", false, &CheckError{Code: ErrCodeNetwork, Message: fmt.Sprintf("unable to reach GitHub: %v", err), Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && allowNotModified {
		etag := cmp.Or(strings.TrimSpace(resp.Header.Get("ETag")), ifNoneMatch)
		return nil, etag, true, nil
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", false, errSourceNotFound
	}
	if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0") {
		return nil, "", false, &CheckError{Code: ErrCodeRateLimited, Message: "GitHub rate limit reached; try again later"}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, "", false, &CheckError{Code: ErrCodeNetwork, Message: err.Error(), Err: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", false, &CheckError{Code: ErrCodeInvalidResponse, Message: fmt.Sprintf("GitHub releases feed returned HTTP %d", resp.StatusCode)}
	}
	entries, err := parseAtomReleases(body, repo, webBase)
	if err != nil {
		return nil, "", false, &CheckError{Code: ErrCodeInvalidResponse, Message: "invalid releases Atom feed from GitHub", Err: err}
	}
	return entries, strings.TrimSpace(resp.Header.Get("ETag")), false, nil
}
func parseAtomReleases(data []byte, repo, webBase string) ([]*ReleaseInfo, error) {
	var feed atomFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		return nil, err
	}
	baseURL, _ := url.Parse(strings.TrimRight(webBase, "/") + "/")
	out := make([]*ReleaseInfo, 0, len(feed.Entries))
	for _, entry := range feed.Entries {
		tag, linkHref := extractAtomEntryTagAndURL(entry, baseURL)
		v, ok := ParseVersion(tag)
		if !ok {
			continue
		}
		if linkHref == "" || !isHTTPSURL(linkHref) {
			base := strings.TrimRight(webBase, "/")
			zzSet(!isHTTPSURL(base), &base, DefaultWebBase)
			linkHref = fmt.Sprintf("%s/%s/releases/tag/%s", base, repo, url.PathEscape(tag))
		}
		name, rawBody := cmp.Or(strings.TrimSpace(entry.Title), tag), entry.Content.Body
		var notes string
		if strings.EqualFold(strings.TrimSpace(entry.Content.Type), "html") || strings.Contains(rawBody, "<") {
			notes = htmlToPlainText(rawBody)
		} else {
			notes = strings.TrimSpace(rawBody)
		}
		out = append(out, &ReleaseInfo{Version: v.Normalized, Tag: tag, Name: name, URL: linkHref, Notes: clampNotes(notes), PublishedAt: strings.TrimSpace(entry.Updated), Prerelease: len(v.Prerelease) > 0})
	}
	return out, nil
}
func extractAtomEntryTagAndURL(entry atomEntry, baseURL *url.URL) (string, string) {
	var fallbackTag, fallbackHref string
	for _, link := range entry.Links {
		href := strings.TrimSpace(link.Href)
		if href == "" {
			continue
		}
		parsedRaw, rawErr := url.Parse(href)
		if rawErr != nil {
			continue
		}
		if parsedRaw.Scheme != "" && !strings.EqualFold(parsedRaw.Scheme, "https") {
			continue
		}
		resolved := href
		if baseURL != nil {
			if u, err := baseURL.Parse(href); err == nil {
				resolved = u.String()
			}
		}
		if u, err := url.Parse(resolved); err == nil {
			if tag, ok := extractTagFromReleasePath(u.Path); ok {
				safeHref := zzPick(isHTTPSURL(resolved), resolved, "")
				if link.Rel == "" || strings.EqualFold(link.Rel, "alternate") {
					return tag, safeHref
				}
				if fallbackTag == "" {
					fallbackTag, fallbackHref = tag, safeHref
				}
			}
		}
	}
	if fallbackTag != "" {
		return fallbackTag, fallbackHref
	}
	id := strings.TrimSpace(entry.ID)
	if idx := strings.LastIndexByte(id, '/'); idx >= 0 && idx+1 < len(id) {
		tag := strings.TrimSpace(id[idx+1:])
		if unesc, err := url.PathUnescape(tag); err == nil && unesc != "" {
			tag = unesc
		}
		return tag, ""
	}
	return "", ""
}
func extractTagFromReleasePath(p string) (string, bool) {
	const marker = "/releases/tag/"
	idx := strings.Index(p, marker)
	if idx < 0 {
		return "", false
	}
	rest := p[idx+len(marker):]
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		rest = rest[:slash]
	}
	if rest = strings.TrimSpace(rest); rest == "" {
		return "", false
	}
	if unesc, err := url.PathUnescape(rest); err == nil && unesc != "" {
		rest = unesc
	}
	return rest, true
}
func htmlToPlainText(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	skipDepth, n := 0, len(raw)
	for i := 0; i < n; {
		if raw[i] == '<' && i+1 < n && isHTMLTagStart(raw[i+1]) {
			if strings.HasPrefix(raw[i:], "<!--") {
				end := strings.Index(raw[i+4:], "-->")
				if end < 0 {
					break
				}
				i += 4 + end + 3
				continue
			}
			closeIdx := strings.IndexByte(raw[i+1:], '>')
			if closeIdx < 0 {
				if skipDepth == 0 {
					b.WriteString(html.UnescapeString(raw[i:]))
				}
				break
			}
			tagBody := strings.TrimSpace(raw[i+1 : i+1+closeIdx])
			i += closeIdx + 2
			closing := false
			if strings.HasPrefix(tagBody, "/") {
				closing, tagBody = true, strings.TrimSpace(tagBody[1:])
			}
			name := extractHTMLTagName(tagBody)
			if name == "script" || name == "style" {
				if closing {
					if skipDepth > 0 {
						skipDepth--
					}
				} else if !strings.HasSuffix(tagBody, "/") {
					skipDepth++
				}
				continue
			}
			if skipDepth > 0 {
				continue
			}
			applyHTMLTagBreak(&b, name, closing)
			continue
		}
		next, end := strings.IndexByte(raw[i+1:], '<'), n
		zzSet(next >= 0, &end, i+1+next)
		if skipDepth == 0 {
			text := html.UnescapeString(raw[i:end])
			zzSet(strings.HasSuffix(b.String(), "- "), &text, strings.TrimLeft(text, " \t\r\n"))
			b.WriteString(text)
		}
		i = end
	}
	return normalizePlainText(b.String())
}
func isHTMLTagStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '/' || c == '!' || c == '?'
}
func extractHTMLTagName(tagBody string) string {
	end := 0
	for end < len(tagBody) {
		if c := tagBody[end]; c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '/' {
			break
		}
		end++
	}
	return strings.ToLower(tagBody[:end])
}
func applyHTMLTagBreak(b *strings.Builder, name string, closing bool) {
	ensureNewline := func() {
		if s := b.String(); len(s) == 0 || strings.HasSuffix(s, "\n") || strings.HasSuffix(s, "- ") {
			return
		}
		b.WriteByte('\n')
	}
	switch name {
	case "br":
		if !closing {
			b.WriteByte('\n')
		}
	case "li":
		if closing {
			ensureNewline()
		} else {
			ensureNewline()
			b.WriteString("- ")
		}
	case "h1", "h2", "h3", "h4", "h5", "h6":
		if closing {
			ensureNewline()
		} else {
			if s := b.String(); len(s) > 0 && !strings.HasSuffix(s, "\n\n") {
				if !strings.HasSuffix(s, "\n") {
					b.WriteString("\n\n")
				} else {
					b.WriteByte('\n')
				}
			}
		}
	case "p", "div", "blockquote", "pre", "ul", "ol", "tr", "hr":
		if closing {
			ensureNewline()
		} else {
			ensureNewline()
		}
	}
}
func normalizePlainText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	var out []string
	blankRun := 0
	for _, line := range lines {
		trimmedRight := strings.TrimRight(line, " \t")
		if strings.TrimSpace(trimmedRight) == "" {
			if len(out) == 0 {
				continue
			}
			blankRun++
			if blankRun <= 1 {
				out = append(out, "")
			}
			continue
		}
		blankRun, out = 0, append(out, trimmedRight)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}
func isOfficialGitHubAPI(apiBase string) bool {
	u, err := url.Parse(strings.TrimSpace(apiBase))
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, "https") && strings.EqualFold(u.Host, "api.github.com")
}
func resolveGHToken(ctx context.Context) string {
	ghPath := findGHBinary()
	if ghPath == "" {
		return ""
	}
	tctx, cancel := stageContext(ctx, ghAuthTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, ghPath, "auth", "token", "--hostname", "github.com")
	cmd.Stdin = nil
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
func findGHBinary() string {
	if p, err := exec.LookPath("gh"); err == nil && p != "" {
		return p
	}
	for _, candidate := range []string{"/opt/homebrew/bin/gh", "/usr/local/bin/gh", "/usr/bin/gh"} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return ""
}
