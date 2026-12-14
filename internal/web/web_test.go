package web

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
)

var (
	indexAssetRefRE = regexp.MustCompile(`\b(?:src|href)=["'](/[^"']+)["']`)
	scriptTagRE     = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)
	scriptSrcAttrRE = regexp.MustCompile(`(?i)\bsrc=["']([^"']+)["']`)
)

func TestDistFSContainsIndexAndReferencedAssets(t *testing.T) {
	dist := DistFS()

	indexBytes, err := fs.ReadFile(dist, "index.html")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && os.Getenv("PEBBLE_REQUIRE_WEB_DIST") != "1" {
			t.Skip("internal/web/dist/index.html not built; run 'make web' or set PEBBLE_REQUIRE_WEB_DIST=1")
		}
		t.Fatalf("read index.html from DistFS: %v", err)
	}
	if len(indexBytes) == 0 {
		t.Fatal("index.html in DistFS is empty")
	}
	indexHTML := string(indexBytes)

	scriptMatches := scriptTagRE.FindAllStringSubmatch(indexHTML, -1)
	if len(scriptMatches) == 0 {
		t.Fatal("index.html contains no <script> tags")
	}
	var hasThemeInit bool
	for _, sm := range scriptMatches {
		attrs, body := sm[1], strings.TrimSpace(sm[2])
		srcMatch := scriptSrcAttrRE.FindStringSubmatch(attrs)
		if srcMatch == nil || strings.TrimSpace(srcMatch[1]) == "" {
			t.Errorf("index.html contains inline <script> without external src (breaks script-src 'self'): %q", sm[0])
		} else if srcMatch[1] == "/assets/theme-init.js" {
			hasThemeInit = true
		}
		if body != "" {
			t.Errorf("index.html contains non-empty inline <script> body (breaks script-src 'self'): %q", body)
		}
	}
	if !hasThemeInit {
		t.Error("index.html does not load /assets/theme-init.js")
	}

	matches := indexAssetRefRE.FindAllStringSubmatch(indexHTML, -1)
	if len(matches) == 0 {
		t.Fatal("index.html references no local script, icon, or stylesheet assets")
	}

	var hasBundleJS, hasCSS bool
	seen := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		ref := m[1]
		if _, dup := seen[ref]; dup {
			continue
		}
		seen[ref] = struct{}{}

		rel := strings.TrimPrefix(ref, "/")
		data, err := fs.ReadFile(dist, rel)
		if err != nil {
			t.Errorf("referenced asset %q missing from DistFS: %v", ref, err)
			continue
		}
		if len(data) == 0 {
			t.Errorf("referenced asset %q in DistFS is empty", ref)
		}
		if strings.HasPrefix(rel, "assets/") && strings.HasSuffix(rel, ".js") && rel != "assets/theme-init.js" {
			hasBundleJS = true
		}
		if strings.HasPrefix(rel, "assets/") && strings.HasSuffix(rel, ".css") {
			hasCSS = true
		}
	}

	if !hasBundleJS {
		t.Error("index.html does not reference any /assets/*.js app bundle")
	}
	if !hasCSS {
		t.Error("index.html does not reference any /assets/*.css bundle")
	}
	if data, err := fs.ReadFile(dist, "assets/theme-init.js"); err != nil || len(data) == 0 {
		t.Fatalf("assets/theme-init.js missing or empty in DistFS: err=%v len=%d", err, len(data))
	}
}
