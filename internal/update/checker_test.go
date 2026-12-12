package update

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestCheckerStableAndETag(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if r.URL.Path != "/repos/jarvisluk/pebble/releases/latest" {
			http.NotFound(w, r)
			return
		}
		if n > 1 && r.Header.Get("If-None-Match") == `"etag-v1"` {
			w.Header().Set("ETag", `"etag-v1"`)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"etag-v1"`)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name":     "v0.3.0",
			"name":         "Pebble v0.3.0",
			"body":         "## Highlights\n- Release notes",
			"html_url":     "https://github.com/jarvisluk/pebble/releases/tag/v0.3.0",
			"published_at": "2026-11-26T00:00:00Z",
		})
	}))
	defer srv.Close()

	c := &Checker{APIBase: srv.URL, CurrentVersion: "0.1.0"}
	info, etag, err := c.Check(context.Background(), ChannelStable, "", "", nil)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if info == nil || info.Version != "0.3.0" || info.Tag != "v0.3.0" {
		t.Fatalf("unexpected release info: %+v", info)
	}
	if etag != `"etag-v1"` {
		t.Fatalf("unexpected etag: %q", etag)
	}

	info2, etag2, err := c.Check(context.Background(), ChannelStable, "", etag, info)
	if err != nil {
		t.Fatalf("Check 304 failed: %v", err)
	}
	if info2 == nil || info2.Version != "0.3.0" || etag2 != `"etag-v1"` {
		t.Fatalf("unexpected 304 result: %+v etag=%q", info2, etag2)
	}
}

func TestCheckerPrereleaseAnd404AndRateLimit(t *testing.T) {
	t.Parallel()
	mode := "prerelease"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "404":
			http.NotFound(w, r)
		case "ratelimit":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		case "prerelease":
			if r.URL.Path != "/repos/jarvisluk/pebble/releases" {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"tag_name": "v0.4.0-rc.1", "draft": true, "prerelease": true},
				{"tag_name": "v0.2.0-beta.2", "draft": false, "prerelease": true, "html_url": "https://example/beta2"},
				{"tag_name": "v0.2.0-beta.10", "draft": false, "prerelease": true, "html_url": "https://example/beta10"},
				{"tag_name": "v0.1.0", "draft": false, "prerelease": false},
			})
		}
	}))
	defer srv.Close()

	c := &Checker{APIBase: srv.URL, CurrentVersion: "0.1.0"}
	info, _, err := c.Check(context.Background(), ChannelPrerelease, "", "", nil)
	if err != nil {
		t.Fatalf("prerelease check failed: %v", err)
	}
	if info == nil || info.Version != "0.2.0-beta.10" || !info.Prerelease {
		t.Fatalf("expected v0.2.0-beta.10 (ignoring draft), got %+v", info)
	}

	mode = "404"
	info, _, err = c.Check(context.Background(), ChannelStable, "", "", nil)
	if err != nil || info != nil {
		t.Fatalf("expected (nil, nil) on 404, got info=%+v err=%v", info, err)
	}

	mode = "ratelimit"
	_, _, err = c.Check(context.Background(), ChannelStable, "", "", nil)
	if ErrorCodeOf(err) != ErrCodeRateLimited {
		t.Fatalf("expected ErrCodeRateLimited, got %q (%v)", ErrorCodeOf(err), err)
	}

	if _, _, err := c.Check(context.Background(), ChannelStable, "ftp://bad", "", nil); ErrorCodeOf(err) != ErrCodeInvalidProxy {
		t.Fatalf("expected ErrCodeInvalidProxy, got %q (%v)", ErrorCodeOf(err), err)
	}
}

func TestCheckerManifestStablePrereleaseAndETag(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	manifestDoc := Manifest{
		SchemaVersion: 1,
		Repo:          DefaultRepo,
		GeneratedAt:   "2026-11-30T00:00:00Z",
		Channels: map[string]*ReleaseInfo{
			ChannelStable: {
				Version:     "0.4.0",
				Tag:         "v0.4.0",
				Name:        "Pebble v0.4.0",
				URL:         "https://github.com/jarvisluk/pebble/releases/tag/v0.4.0",
				Notes:       "## Highlights\n- Zero rate limits",
				PublishedAt: "2026-11-30T00:00:00Z",
			},
			ChannelPrerelease: {
				Version:     "0.5.0-rc.1",
				Tag:         "v0.5.0-rc.1",
				Name:        "Pebble v0.5.0-rc.1",
				URL:         "https://github.com/jarvisluk/pebble/releases/tag/v0.5.0-rc.1",
				Notes:       "RC notes",
				PublishedAt: "2026-11-30T01:00:00Z",
				Prerelease:  true,
			},
		},
	}

	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		switch mode.Load() {
		case 2:
			http.NotFound(w, r)
			return
		case 1:
			w.Header().Set("ETag", `"m-empty"`)
			_ = json.NewEncoder(w).Encode(Manifest{
				SchemaVersion: 1,
				Channels:      map[string]*ReleaseInfo{ChannelStable: nil, ChannelPrerelease: nil},
			})
			return
		}
		if n > 1 && r.Header.Get("If-None-Match") == `"m-v1"` {
			w.Header().Set("ETag", `"m-v1"`)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"m-v1"`)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(manifestDoc)
	}))
	defer srv.Close()

	c := &Checker{ManifestURL: srv.URL + "/update.json", CurrentVersion: "0.1.0", DisableGHAuth: true}
	info, etag, err := c.Check(context.Background(), ChannelStable, "", "", nil)
	if err != nil {
		t.Fatalf("manifest stable check failed: %v", err)
	}
	if info == nil || info.Version != "0.4.0" || info.Notes != "## Highlights\n- Zero rate limits" || etag != `"m-v1"` {
		t.Fatalf("unexpected manifest stable result: %+v etag=%q", info, etag)
	}

	info2, etag2, err := c.Check(context.Background(), ChannelStable, "", etag, info)
	if err != nil || info2 == nil || info2.Version != "0.4.0" || etag2 != `"m-v1"` {
		t.Fatalf("unexpected manifest 304 result: info=%+v etag=%q err=%v", info2, etag2, err)
	}

	pre, _, err := c.Check(context.Background(), ChannelPrerelease, "", "", nil)
	if err != nil || pre == nil || pre.Version != "0.5.0-rc.1" || !pre.Prerelease {
		t.Fatalf("unexpected manifest prerelease result: %+v err=%v", pre, err)
	}

	mode.Store(1)
	emptyInfo, emptyETag, err := c.Check(context.Background(), ChannelStable, "", "", nil)
	if err != nil || emptyInfo != nil || emptyETag != `"m-empty"` {
		t.Fatalf("expected empty manifest result, got info=%+v etag=%q err=%v", emptyInfo, emptyETag, err)
	}

	mode.Store(2)
	if _, _, err := c.Check(context.Background(), ChannelStable, "", "", nil); ErrorCodeOf(err) != ErrCodeInvalidResponse {
		t.Fatalf("expected ErrCodeInvalidResponse on explicit manifest 404, got %q (%v)", ErrorCodeOf(err), err)
	}
}

func TestCheckerGitHubWebStableAndAtom(t *testing.T) {
	t.Parallel()
	const atomXML = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Release notes from pebble</title>
  <entry>
    <id>tag:github.com,2008:Repository/1/v0.5.0-beta.2</id>
    <updated>2026-11-30T02:00:00Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/jarvisluk/pebble/releases/tag/v0.5.0-beta.2"/>
    <title>Pebble v0.5.0-beta.2</title>
    <content type="html">&lt;p&gt;Beta &lt;code&gt;2&lt;/code&gt; notes&lt;/p&gt;</content>
  </entry>
  <entry>
    <id>tag:github.com,2008:Repository/1/v0.4.0</id>
    <updated>2026-11-29T10:00:00Z</updated>
    <link rel="alternate" type="text/html" href="https://github.com/jarvisluk/pebble/releases/tag/v0.4.0"/>
    <title>Pebble v0.4.0</title>
    <content type="html">&lt;h2&gt;Features&lt;/h2&gt;&lt;ul&gt;&lt;li&gt;Added &lt;code&gt;manifest&lt;/code&gt;&lt;/li&gt;&lt;li&gt;Fixed &amp;lt;xml&amp;gt; parsing&lt;/li&gt;&lt;/ul&gt;</content>
  </entry>
</feed>`

	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jarvisluk/pebble/releases/latest":
			if mode.Load() == 1 {
				http.Redirect(w, r, "/jarvisluk/pebble/releases", http.StatusFound)
				return
			}
			http.Redirect(w, r, "/jarvisluk/pebble/releases/tag/v0.4.0", http.StatusFound)
		case "/jarvisluk/pebble/releases.atom":
			if mode.Load() == 2 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if mode.Load() == 1 {
				w.Header().Set("ETag", `W/"empty-feed"`)
				_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><feed xmlns="http://www.w3.org/2005/Atom"></feed>`))
				return
			}
			if r.Header.Get("If-None-Match") == `W/"atom-1"` {
				w.Header().Set("ETag", `W/"atom-1"`)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `W/"atom-1"`)
			w.Header().Set("Content-Type", "application/atom+xml")
			_, _ = w.Write([]byte(atomXML))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Checker{WebBase: srv.URL, CurrentVersion: "0.1.0", DisableGHAuth: true}

	stInfo, stETag, err := c.Check(context.Background(), ChannelStable, "", "", nil)
	if err != nil {
		t.Fatalf("web stable check failed: %v", err)
	}
	wantNotes := "Features\n- Added manifest\n- Fixed <xml> parsing"
	if stInfo == nil || stInfo.Version != "0.4.0" || stInfo.Name != "Pebble v0.4.0" || stInfo.Notes != wantNotes || stETag != `W/"atom-1"` {
		t.Fatalf("unexpected web stable result: %+v etag=%q", stInfo, stETag)
	}

	stInfo2, stETag2, err := c.Check(context.Background(), ChannelStable, "", stETag, stInfo)
	if err != nil || stInfo2 == nil || stInfo2.Notes != wantNotes || stETag2 != `W/"atom-1"` {
		t.Fatalf("unexpected web stable 304 result: %+v etag=%q err=%v", stInfo2, stETag2, err)
	}

	preInfo, preETag, err := c.Check(context.Background(), ChannelPrerelease, "", "", nil)
	if err != nil || preInfo == nil || preInfo.Version != "0.5.0-beta.2" || !preInfo.Prerelease || preInfo.Notes != "Beta 2 notes" || preETag != `W/"atom-1"` {
		t.Fatalf("unexpected web prerelease result: %+v etag=%q err=%v", preInfo, preETag, err)
	}

	mode.Store(2)
	degraded, _, err := c.Check(context.Background(), ChannelStable, "", "", nil)
	if err != nil || degraded == nil || degraded.Version != "0.4.0" || degraded.Tag != "v0.4.0" {
		t.Fatalf("expected degraded stable success without atom, got %+v err=%v", degraded, err)
	}

	mode.Store(1)
	noneStable, _, err := c.Check(context.Background(), ChannelStable, "", "", nil)
	if err != nil || noneStable != nil {
		t.Fatalf("expected (nil, nil) for repo with no stable release, got %+v err=%v", noneStable, err)
	}
	nonePre, _, err := c.Check(context.Background(), ChannelPrerelease, "", "", nil)
	if err != nil || nonePre != nil {
		t.Fatalf("expected (nil, nil) for repo with empty atom feed, got %+v err=%v", nonePre, err)
	}
}

func TestCheckerMultiSourceFallbackChain(t *testing.T) {
	t.Parallel()
	var manifestMode atomic.Int32
	var webMode atomic.Int32
	var manifestHits, webHits, apiHits atomic.Int32
	var lastManifestIfNoneMatch, lastAPIAuth string

	manifestSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		manifestHits.Add(1)
		lastManifestIfNoneMatch = r.Header.Get("If-None-Match")
		if manifestMode.Load() == 0 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("ETag", `"man-1"`)
		_ = json.NewEncoder(w).Encode(Manifest{
			SchemaVersion: 1,
			Channels: map[string]*ReleaseInfo{
				ChannelStable: {
					Version: "0.7.0",
					Tag:     "v0.7.0",
					Name:    "Manifest v0.7.0",
					URL:     "https://github.com/jarvisluk/pebble/releases/tag/v0.7.0",
					Notes:   "From CDN manifest",
				},
			},
		})
	}))
	defer manifestSrv.Close()

	webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webHits.Add(1)
		if webMode.Load() == 1 {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case "/jarvisluk/pebble/releases/latest":
			http.Redirect(w, r, "/jarvisluk/pebble/releases/tag/v0.6.0", http.StatusFound)
		case "/jarvisluk/pebble/releases.atom":
			w.Header().Set("ETag", `W/"atom-6"`)
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><feed xmlns="http://www.w3.org/2005/Atom"><entry><id>tag:github.com,2008:Repository/1/v0.6.0</id><title>Web v0.6.0</title><link rel="alternate" href="https://github.com/jarvisluk/pebble/releases/tag/v0.6.0"/><content type="html">&lt;p&gt;From web&lt;/p&gt;</content></entry></feed>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer webSrv.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiHits.Add(1)
		lastAPIAuth = r.Header.Get("Authorization")
		w.Header().Set("ETag", `"api-8"`)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v0.8.0",
			"name":     "Private v0.8.0",
			"html_url": "https://github.com/jarvisluk/pebble/releases/tag/v0.8.0",
		})
	}))
	defer apiSrv.Close()

	c := &Checker{
		ManifestURL:    manifestSrv.URL + "/update.json",
		WebBase:        webSrv.URL,
		APIBase:        apiSrv.URL,
		CurrentVersion: "0.1.0",
		ghTokenFn: func(context.Context) string {
			return "gh-test-token"
		},
	}

	info, etag, err := c.Check(context.Background(), ChannelStable, "", "", nil)
	if err != nil || info == nil || info.Version != "0.6.0" || etag != `atom:W/"atom-6"` {
		t.Fatalf("expected web fallback v0.6.0, got info=%+v etag=%q err=%v", info, etag, err)
	}
	if apiHits.Load() != 0 {
		t.Fatalf("expected 0 API hits when web succeeded, got %d", apiHits.Load())
	}

	manifestMode.Store(1)
	webHitsBefore := webHits.Load()
	info2, etag2, err := c.Check(context.Background(), ChannelStable, "", etag, info)
	if err != nil || info2 == nil || info2.Version != "0.7.0" || etag2 != `manifest:"man-1"` {
		t.Fatalf("expected manifest v0.7.0, got info=%+v etag=%q err=%v", info2, etag2, err)
	}
	if lastManifestIfNoneMatch != "" {
		t.Fatalf("atom ETag leaked to manifest If-None-Match: %q", lastManifestIfNoneMatch)
	}
	if webHits.Load() != webHitsBefore || apiHits.Load() != 0 {
		t.Fatalf("expected manifest hit to short-circuit web and API")
	}

	manifestMode.Store(0)
	webMode.Store(1)
	info3, etag3, err := c.Check(context.Background(), ChannelStable, "", "", nil)
	if err != nil || info3 == nil || info3.Version != "0.8.0" || etag3 != `api:"api-8"` {
		t.Fatalf("expected API fallback v0.8.0, got info=%+v etag=%q err=%v", info3, etag3, err)
	}
	if lastAPIAuth != "Bearer gh-test-token" {
		t.Fatalf("expected gh auth token on API fallback, got %q", lastAPIAuth)
	}
}

func TestHTMLToPlainText(t *testing.T) {
	t.Parallel()
	raw := `<!-- hidden --><h2>Highlights</h2><p>Improved &amp; fixed <code>&lt;tag&gt;</code> handling.<br/>Second line.</p><ul><li>
<p>First item</p></li><li>Second &#39;item&#39;</li></ul><script>alert(1)</script><style>body{}</style>`
	got := htmlToPlainText(raw)
	want := "Highlights\nImproved & fixed <tag> handling.\nSecond line.\n- First item\n- Second 'item'"
	if got != want {
		t.Fatalf("htmlToPlainText mismatch:\ngot:\n%q\nwant:\n%q", got, want)
	}
}
