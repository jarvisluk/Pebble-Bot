package channel

import (
	"bot-hub/internal/config"
	"bot-hub/internal/web"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebDistFSDefaultAndOverride(t *testing.T) {
	s := NewHTTPServer(nil, config.HTTPConfig{Host: "127.0.0.1"})
	defer s.Shutdown(t.Context())
	mux := s.srv.Handler

	doGet := func(reqPath string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, reqPath, nil)
		req.Host = "127.0.0.1:3789"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	t.Setenv("PEBBLE_WEB_DIST_DIR", "")
	embeddedIndex, err := fs.ReadFile(web.DistFS(), "index.html")
	hasEmbedded := err == nil
	if err != nil && (!errors.Is(err, fs.ErrNotExist) || os.Getenv("PEBBLE_REQUIRE_WEB_DIST") == "1") {
		t.Fatalf("read embedded index.html: %v", err)
	}
	if hasEmbedded {
		rec := doGet("/")
		if rec.Code != http.StatusOK {
			t.Fatalf("default GET / status = %d, want 200", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("default GET / Content-Type = %q, want text/html", ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Fatalf("default GET / Cache-Control = %q, want no-cache", cc)
		}
		if rec.Body.String() != string(embeddedIndex) {
			t.Fatalf("default GET / did not match embedded index.html")
		}
	}

	parentDir := t.TempDir()
	distDir := filepath.Join(parentDir, "dist")
	if err := os.MkdirAll(filepath.Join(distDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parentDir, "secret.txt"), []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	const customIndex = "<!doctype html><html><body>pebble-override-dist</body></html>"
	const customAsset = "console.log('pebble-override-asset');"
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte(customIndex), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "assets", "app.js"), []byte(customAsset), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PEBBLE_WEB_DIST_DIR", "  "+distDir+"  ")

	idxRec := doGet("/")
	if idxRec.Code != http.StatusOK || idxRec.Body.String() != customIndex {
		t.Fatalf("override GET / = (%d, %q), want (200, %q)", idxRec.Code, idxRec.Body.String(), customIndex)
	}
	if cc := idxRec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("override GET / Cache-Control = %q, want no-cache", cc)
	}

	assetRec := doGet("/assets/app.js")
	if assetRec.Code != http.StatusOK || assetRec.Body.String() != customAsset {
		t.Fatalf("override GET /assets/app.js = (%d, %q), want (200, %q)", assetRec.Code, assetRec.Body.String(), customAsset)
	}
	if cc := assetRec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("override GET /assets/app.js Cache-Control = %q, want immutable header", cc)
	}

	if missRec := doGet("/assets/missing.js"); missRec.Code != http.StatusNotFound {
		t.Fatalf("override GET /assets/missing.js = %d, want 404", missRec.Code)
	}
	travReq := httptest.NewRequest(http.MethodGet, "/../secret.txt", nil)
	travReq.Host = "127.0.0.1:3789"
	travRec := httptest.NewRecorder()
	s.handleIndex(travRec, travReq)
	if travRec.Code != http.StatusNotFound || strings.Contains(travRec.Body.String(), "top-secret") {
		t.Fatalf("override handleIndex /../secret.txt = (%d, %q), want 404 without secret", travRec.Code, travRec.Body.String())
	}

	if hasEmbedded {
		t.Setenv("PEBBLE_WEB_DIST_DIR", filepath.Join(distDir, "does-not-exist"))
		fbMissing := doGet("/")
		if fbMissing.Code != http.StatusOK || fbMissing.Body.String() != string(embeddedIndex) {
			t.Fatalf("nonexistent PEBBLE_WEB_DIST_DIR did not fall back to embedded index.html: code=%d", fbMissing.Code)
		}

		notADir := filepath.Join(distDir, "index.html")
		t.Setenv("PEBBLE_WEB_DIST_DIR", notADir)
		fbFile := doGet("/")
		if fbFile.Code != http.StatusOK || fbFile.Body.String() != string(embeddedIndex) {
			t.Fatalf("file PEBBLE_WEB_DIST_DIR did not fall back to embedded index.html: code=%d", fbFile.Code)
		}
	}
}
