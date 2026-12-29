package browser

import (
	"archive/zip"
	"bot-hub/internal/fetchutil"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

type testZipEntry struct {
	name string
	body string
	mode os.FileMode
}

func buildTestZip(t *testing.T, entries []testZipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{
			Name:   e.name,
			Method: zip.Deflate,
		}
		if e.mode != 0 {
			hdr.SetMode(e.mode)
		} else {
			hdr.SetMode(0o644)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("CreateHeader(%q): %v", e.name, err)
		}
		if !strings.HasSuffix(e.name, "/") {
			if _, err := w.Write([]byte(e.body)); err != nil {
				t.Fatalf("Write(%q): %v", e.name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip Close: %v", err)
	}
	return buf.Bytes()
}

func TestInstallHeadlessShellLifecycleAndIdempotency(t *testing.T) {
	t.Parallel()
	const version = "136.0.7103.92"
	const platform = "mac-arm64"

	zipV1 := buildTestZip(t, []testZipEntry{
		{name: "chrome-headless-shell-" + platform + "/chrome-headless-shell", body: "#!/bin/sh\necho v1\n", mode: 0o755},
		{name: "chrome-headless-shell-" + platform + "/resources/test.pak", body: "pak-v1", mode: 0o644},
	})
	zipV2 := buildTestZip(t, []testZipEntry{
		{name: "chrome-headless-shell-" + platform + "/chrome-headless-shell", body: "#!/bin/sh\necho v2\n", mode: 0o755},
		{name: "chrome-headless-shell-" + platform + "/resources/test.pak", body: "pak-v2", mode: 0o644},
	})

	var metaHits atomic.Int32
	var zipHits atomic.Int32
	var serveV2 atomic.Bool

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/metadata.json":
			metaHits.Add(1)
			payload := map[string]any{
				"channels": map[string]any{
					"Stable": map[string]any{
						"version": version,
						"downloads": map[string]any{
							"chrome-headless-shell": []map[string]string{
								{"platform": platform, "url": srv.URL + "/download.zip"},
							},
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(payload)
		case "/download.zip":
			zipHits.Add(1)
			w.Header().Set("Content-Type", "application/zip")
			if serveV2.Load() {
				_, _ = w.Write(zipV2)
			} else {
				_, _ = w.Write(zipV1)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cacheRoot := t.TempDir()
	var progress bytes.Buffer
	opts := InstallOptions{
		CacheRoot:   cacheRoot,
		MetadataURL: srv.URL + "/metadata.json",
		HTTPClient:  srv.Client(),
		Progress:    &progress,
	}

	// 1. Fresh install
	res1, err := installHeadlessShellFor(context.Background(), opts, "darwin", "arm64")
	if err != nil {
		t.Fatalf("first install failed: %v", err)
	}
	if res1.AlreadyInstalled {
		t.Fatalf("expected AlreadyInstalled=false on fresh install")
	}
	if res1.Version != version || res1.Platform != platform {
		t.Fatalf("unexpected result metadata: %+v", res1)
	}
	wantExe := filepath.Join(cacheRoot, version, "chrome-headless-shell-"+platform, "chrome-headless-shell")
	if res1.ExecutablePath != wantExe {
		t.Fatalf("ExecutablePath = %q, want %q", res1.ExecutablePath, wantExe)
	}

	info, err := os.Stat(res1.ExecutablePath)
	if err != nil {
		t.Fatalf("stat executable: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
		t.Fatalf("expected executable bit set, got mode %v", info.Mode())
	}

	pakPath := filepath.Join(cacheRoot, version, "chrome-headless-shell-"+platform, "resources", "test.pak")
	pakBytes, err := os.ReadFile(pakPath)
	if err != nil || string(pakBytes) != "pak-v1" {
		t.Fatalf("expected resources/test.pak = pak-v1, got %q err=%v", string(pakBytes), err)
	}

	// Verify no leftover .zip or .tmp-* files in cacheRoot.
	entries, err := os.ReadDir(cacheRoot)
	if err != nil {
		t.Fatalf("ReadDir(cacheRoot): %v", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".zip") || strings.Contains(e.Name(), ".tmp-") || strings.Contains(e.Name(), ".old-") {
			t.Fatalf("unexpected leftover temp file/dir in cacheRoot: %q", e.Name())
		}
	}

	// 2. Idempotent second run (no network calls).
	res2, err := installHeadlessShellFor(context.Background(), opts, "darwin", "arm64")
	if err != nil {
		t.Fatalf("second install failed: %v", err)
	}
	if !res2.AlreadyInstalled {
		t.Fatalf("expected AlreadyInstalled=true on second run")
	}
	if res2.ExecutablePath != wantExe {
		t.Fatalf("second ExecutablePath = %q, want %q", res2.ExecutablePath, wantExe)
	}
	if metaHits.Load() != 1 || zipHits.Load() != 1 {
		t.Fatalf("expected idempotent run to skip network, got metaHits=%d zipHits=%d", metaHits.Load(), zipHits.Load())
	}

	// 3. Force reinstall replaces existing files atomically.
	serveV2.Store(true)
	forceOpts := opts
	forceOpts.Force = true
	res3, err := installHeadlessShellFor(context.Background(), forceOpts, "darwin", "arm64")
	if err != nil {
		t.Fatalf("force install failed: %v", err)
	}
	if res3.AlreadyInstalled {
		t.Fatalf("expected AlreadyInstalled=false on --force reinstall")
	}
	if metaHits.Load() != 2 || zipHits.Load() != 2 {
		t.Fatalf("expected force run to re-fetch, got metaHits=%d zipHits=%d", metaHits.Load(), zipHits.Load())
	}
	pakBytes2, err := os.ReadFile(pakPath)
	if err != nil || string(pakBytes2) != "pak-v2" {
		t.Fatalf("expected resources/test.pak = pak-v2 after --force, got %q err=%v", string(pakBytes2), err)
	}
}

func TestInstallHeadlessShellRejectsZipSlipAndSymlinks(t *testing.T) {
	t.Parallel()
	const version = "136.0.7103.92"
	const platform = "mac-arm64"

	cases := []struct {
		name    string
		entries []testZipEntry
	}{
		{
			name: "zip-slip",
			entries: []testZipEntry{
				{name: "../escaped.txt", body: "pwned", mode: 0o644},
				{name: "chrome-headless-shell-" + platform + "/chrome-headless-shell", body: "bin", mode: 0o755},
			},
		},
		{
			name: "symlink",
			entries: []testZipEntry{
				{name: "chrome-headless-shell-" + platform + "/link", body: "/etc/passwd", mode: os.ModeSymlink | 0o777},
				{name: "chrome-headless-shell-" + platform + "/chrome-headless-shell", body: "bin", mode: 0o755},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			zipBytes := buildTestZip(t, tc.entries)
			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/metadata.json":
					payload := map[string]any{
						"channels": map[string]any{
							"Stable": map[string]any{
								"version": version,
								"downloads": map[string]any{
									"chrome-headless-shell": []map[string]string{
										{"platform": platform, "url": srv.URL + "/bad.zip"},
									},
								},
							},
						},
					}
					_ = json.NewEncoder(w).Encode(payload)
				case "/bad.zip":
					_, _ = w.Write(zipBytes)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			parentDir := t.TempDir()
			cacheRoot := filepath.Join(parentDir, "cache")
			_, err := installHeadlessShellFor(context.Background(), InstallOptions{
				CacheRoot:   cacheRoot,
				MetadataURL: srv.URL + "/metadata.json",
				HTTPClient:  srv.Client(),
			}, "darwin", "arm64")
			if err == nil {
				t.Fatalf("expected error for %s archive, got nil", tc.name)
			}
			if !errors.Is(err, fetchutil.ErrUnsafePath) {
				t.Fatalf("expected ErrUnsafePath for %s, got: %v", tc.name, err)
			}
			if _, statErr := os.Stat(filepath.Join(parentDir, "escaped.txt")); statErr == nil {
				t.Fatalf("zip-slip created escaped.txt outside cacheRoot")
			}
			if _, statErr := os.Stat(filepath.Join(cacheRoot, version)); statErr == nil {
				t.Fatalf("failed extraction left final version directory behind")
			}
		})
	}
}

func TestInstallHeadlessShellUnsupportedPlatform(t *testing.T) {
	t.Parallel()
	_, err := installHeadlessShellFor(context.Background(), InstallOptions{
		CacheRoot: t.TempDir(),
	}, "linux", "arm64")
	if err == nil {
		t.Fatalf("expected error for linux/arm64, got nil")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "chromium") {
		t.Fatalf("expected error to suggest system chromium, got: %v", err)
	}
}
