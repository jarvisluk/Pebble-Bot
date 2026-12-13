package fetchutil

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func assertNoDownloadTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir %s: %v", dir, err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".download-") {
			t.Fatalf("leaked temp download file: %s", e.Name())
		}
	}
}

func TestDownloadToFileSuccessSHA256AndProgress(t *testing.T) {
	payload := bytes.Repeat([]byte("pebble-chunk-"), 1024)
	wantSHA := sha256Hex(payload)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != "TestAgent/1.0" {
			t.Errorf("unexpected User-Agent: %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/octet-stream" {
			t.Errorf("unexpected Accept: %q", got)
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	dest := filepath.Join(dir, "artifact.bin")
	var pcts []int

	res, err := DownloadToFile(context.Background(), DownloadOptions{
		URL:               srv.URL + "/artifact.bin",
		DestPath:          dest,
		UserAgent:         "TestAgent/1.0",
		Accept:            "application/octet-stream",
		ExpectedSHA256:    strings.ToUpper(wantSHA),
		MaxBytes:          int64(len(payload)),
		FileMode:          0o600,
		OnProgress:        PercentProgress(5, func(pct int) { pcts = append(pcts, pct) }),
		AllowPrivateHosts: true,
	})
	if err != nil {
		t.Fatalf("DownloadToFile: %v", err)
	}
	if res.StatusCode != http.StatusOK || res.BytesWritten != int64(len(payload)) || res.SHA256 != wantSHA {
		t.Fatalf("unexpected result: %+v", res)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("dest content mismatch: err=%v len=%d", err, len(got))
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(dest)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 perm, got %v err=%v", info.Mode().Perm(), err)
		}
	}
	if len(pcts) == 0 || pcts[len(pcts)-1] != 100 {
		t.Fatalf("expected progress ending at 100, got %v", pcts)
	}
	assertNoDownloadTempFiles(t, dir)
}

func TestDownloadToFileChecksumMismatchIsAtomic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("actual-body"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	dest := filepath.Join(dir, "existing.bin")
	if err := os.WriteFile(dest, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := DownloadToFile(context.Background(), DownloadOptions{
		URL:               srv.URL + "/bad",
		DestPath:          dest,
		ExpectedSHA256:    strings.Repeat("0", 64),
		AllowPrivateHosts: true,
	})
	if !errors.Is(err, ErrChecksumMismatch) || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected ErrChecksumMismatch, got %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "original" {
		t.Fatalf("existing file must stay intact on checksum failure, got %q err=%v", string(got), err)
	}
	assertNoDownloadTempFiles(t, dir)
}

func TestDownloadToFileMaxBytesHeaderAndStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/known-large":
			w.Header().Set("Content-Length", "1024")
			_, _ = w.Write(bytes.Repeat([]byte("a"), 1024))
		case "/chunked-large":
			flusher, _ := w.(http.Flusher)
			for i := 0; i < 4; i++ {
				_, _ = w.Write(bytes.Repeat([]byte("b"), 256))
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
	}))
	defer srv.Close()

	for _, p := range []string{"/known-large", "/chunked-large"} {
		dir := t.TempDir()
		dest := filepath.Join(dir, "out.bin")
		_, err := DownloadToFile(context.Background(), DownloadOptions{
			URL:               srv.URL + p,
			DestPath:          dest,
			MaxBytes:          512,
			AllowPrivateHosts: true,
		})
		if !errors.Is(err, ErrSizeExceeded) {
			t.Fatalf("%s: expected ErrSizeExceeded, got %v", p, err)
		}
		if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
			t.Fatalf("%s: dest file must not exist after size exceeded", p)
		}
		assertNoDownloadTempFiles(t, dir)
	}
}

func TestDownloadToFileStripsAuthOnCrossHostRedirect(t *testing.T) {
	var targetAuth string
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("redirected-payload"))
	}))
	defer targetSrv.Close()

	var sameHostAuth string
	var originSrv *httptest.Server
	originSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cross":
			http.Redirect(w, r, targetSrv.URL+"/blob", http.StatusFound)
		case "/same":
			http.Redirect(w, r, originSrv.URL+"/same-final", http.StatusFound)
		case "/same-final":
			sameHostAuth = r.Header.Get("Authorization")
			_, _ = w.Write([]byte("same-host-payload"))
		}
	}))
	defer originSrv.Close()

	dir := t.TempDir()
	if _, err := DownloadToFile(context.Background(), DownloadOptions{
		URL:               originSrv.URL + "/cross",
		DestPath:          filepath.Join(dir, "cross.bin"),
		Authorization:     "Bearer secret-token",
		AllowPrivateHosts: true,
	}); err != nil {
		t.Fatalf("cross redirect download: %v", err)
	}
	if targetAuth != "" {
		t.Fatalf("Authorization header leaked across hosts: %q", targetAuth)
	}

	if _, err := DownloadToFile(context.Background(), DownloadOptions{
		URL:               originSrv.URL + "/same",
		DestPath:          filepath.Join(dir, "same.bin"),
		Authorization:     "Bearer secret-token",
		AllowPrivateHosts: true,
	}); err != nil {
		t.Fatalf("same-host redirect download: %v", err)
	}
	if sameHostAuth != "Bearer secret-token" {
		t.Fatalf("expected Authorization preserved on same host, got %q", sameHostAuth)
	}
}

func TestDownloadToFileContextCancelAndHTTPStatus(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/404":
			http.NotFound(w, r)
		case "/slow":
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("first"))
			if flusher != nil {
				flusher.Flush()
			}
			close(started)
			<-release
		}
	}))
	defer srv.Close()
	defer close(release)

	dir := t.TempDir()
	res, err := DownloadToFile(context.Background(), DownloadOptions{
		URL:               srv.URL + "/404",
		DestPath:          filepath.Join(dir, "missing.bin"),
		AllowPrivateHosts: true,
	})
	var httpErr *HTTPStatusError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusNotFound || res.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 HTTPStatusError, got res=%+v err=%v", res, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, dlErr := DownloadToFile(ctx, DownloadOptions{
			URL:               srv.URL + "/slow",
			DestPath:          filepath.Join(dir, "slow.bin"),
			AllowPrivateHosts: true,
		})
		errCh <- dlErr
	}()
	<-started
	cancel()
	if dlErr := <-errCh; !errors.Is(dlErr, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", dlErr)
	}
	assertNoDownloadTempFiles(t, dir)
}

func TestCleanArchivePathAndSymlinkSafety(t *testing.T) {
	good := []string{
		".",
		"./",
		"pebble",
		"./dir/pebble",
		"llama-b12859/libggml..v2.dylib",
	}
	for _, p := range good {
		if _, ok := CleanArchivePath(p); !ok {
			t.Errorf("expected CleanArchivePath(%q) to succeed", p)
		}
	}

	bad := []string{
		"",
		"   ",
		"/etc/passwd",
		"../evil",
		"a/../../evil",
		"a/../b",
		`..\..\evil.dll`,
		`C:\Windows\evil.dll`,
		"dir/bad\x00name",
	}
	for _, p := range bad {
		if cleaned, ok := CleanArchivePath(p); ok {
			t.Errorf("expected CleanArchivePath(%q) to fail, got %q", p, cleaned)
		}
	}

	if target, ok := SafeFlatSymlinkTarget("./libggml.0.dylib"); !ok || target != "libggml.0.dylib" {
		t.Fatalf("expected valid flat symlink target, got (%q, %v)", target, ok)
	}
	for _, badLink := range []string{"", ".", "..", "/etc/passwd", "../outside.so", `..\outside.dll`, "C:/evil.dll"} {
		if target, ok := SafeFlatSymlinkTarget(badLink); ok {
			t.Errorf("expected SafeFlatSymlinkTarget(%q) rejected, got %q", badLink, target)
		}
	}
}

type tarTestEntry struct {
	name     string
	body     []byte
	mode     int64
	typeflag byte
	linkname string
}

func writeTestTarGz(t *testing.T, path string, entries []tarTestEntry) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     mode,
			Size:     int64(len(e.body)),
			Typeflag: tf,
			Linkname: e.linkname,
		}
		if tf == tar.TypeSymlink || tf == tar.TypeDir {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if tf == tar.TypeReg && len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExtractSingleFromTarGz(t *testing.T) {
	dir := t.TempDir()

	goodArchive := filepath.Join(dir, "good.tar.gz")
	writeTestTarGz(t, goodArchive, []tarTestEntry{
		{name: "pebble_0.1.0/README.md", body: []byte("readme")},
		{name: "pebble_0.1.0/pebble", body: []byte("#!/bin/sh\necho ok\n"), mode: 0o755},
	})

	dest := filepath.Join(dir, "staged-pebble")
	err := ExtractSingleFromTarGz(goodArchive, dest, ExtractOptions{
		MaxFileBytes:      1024,
		RejectUnsafePaths: true,
		RequireNonEmpty:   true,
		SyncFiles:         true,
		Exclusive:         true,
		Filter:            func(_, base string) bool { return base == "pebble" },
		FileMode:          func(string, os.FileMode) os.FileMode { return 0o755 },
	})
	if err != nil {
		t.Fatalf("ExtractSingleFromTarGz good: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "#!/bin/sh\necho ok\n" {
		t.Fatalf("unexpected extracted content: %q err=%v", string(got), err)
	}

	evilArchive := filepath.Join(dir, "evil.tar.gz")
	writeTestTarGz(t, evilArchive, []tarTestEntry{
		{name: "../escape", body: []byte("bad")},
		{name: "pebble", body: []byte("bin")},
	})
	err = ExtractSingleFromTarGz(evilArchive, filepath.Join(dir, "never"), ExtractOptions{
		RejectUnsafePaths: true,
		Filter:            func(_, base string) bool { return base == "pebble" },
	})
	if !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath, got %v", err)
	}

	bigDest := filepath.Join(dir, "too-big")
	err = ExtractSingleFromTarGz(goodArchive, bigDest, ExtractOptions{
		MaxFileBytes: 4,
		Filter:       func(_, base string) bool { return base == "pebble" },
	})
	if !errors.Is(err, ErrSizeExceeded) {
		t.Fatalf("expected ErrSizeExceeded, got %v", err)
	}
	if _, statErr := os.Stat(bigDest); !os.IsNotExist(statErr) {
		t.Fatalf("oversized dest must not exist")
	}

	err = ExtractSingleFromTarGz(goodArchive, filepath.Join(dir, "missing"), ExtractOptions{
		Filter: func(_, base string) bool { return base == "nonexistent" },
	})
	if !errors.Is(err, ErrArchiveEntryNotFound) {
		t.Fatalf("expected ErrArchiveEntryNotFound, got %v", err)
	}
}

func TestExtractFlatTarGzAndZipGuards(t *testing.T) {
	dir := t.TempDir()

	tgz := filepath.Join(dir, "runtime.tar.gz")
	writeTestTarGz(t, tgz, []tarTestEntry{
		{name: "pkg/llama-server", body: []byte("bin"), mode: 0o755},
		{name: "pkg/libggml.0.dylib", body: []byte("lib"), mode: 0o644},
		{name: "pkg/libggml.dylib", typeflag: tar.TypeSymlink, linkname: "./libggml.0.dylib"},
		{name: "pkg/evil.dylib", typeflag: tar.TypeSymlink, linkname: "../../etc/passwd"},
		{name: "../../escape.dylib", body: []byte("evil"), mode: 0o644},
		{name: "pkg/README.md", body: []byte("doc"), mode: 0o644},
	})

	stageTar := filepath.Join(dir, "stage-tar")
	if err := os.MkdirAll(stageTar, 0o755); err != nil {
		t.Fatal(err)
	}
	err := ExtractFlatTarGz(tgz, stageTar, ExtractOptions{
		MaxFileBytes:  1024,
		AllowSymlinks: true,
		Filter: func(_, base string) bool {
			return base == "llama-server" || strings.HasSuffix(base, ".dylib")
		},
	})
	if err != nil {
		t.Fatalf("ExtractFlatTarGz: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stageTar, "llama-server")); err != nil {
		t.Fatalf("missing llama-server: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(stageTar, "evil.dylib")); !os.IsNotExist(err) {
		t.Fatalf("escaping symlink must be skipped")
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.dylib")); !os.IsNotExist(err) {
		t.Fatalf("zip-slip file must not escape")
	}
	if _, err := os.Stat(filepath.Join(stageTar, "README.md")); !os.IsNotExist(err) {
		t.Fatalf("unmatched README.md must be filtered out")
	}
	if runtime.GOOS != "windows" {
		link, err := os.Readlink(filepath.Join(stageTar, "libggml.dylib"))
		if err != nil || link != "libggml.0.dylib" {
			t.Fatalf("expected safe flat symlink to libggml.0.dylib, got %q err=%v", link, err)
		}
	}

	zipPath := filepath.Join(dir, "runtime.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	writeZipEntry := func(name, content string, mode os.FileMode) {
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
		hdr.SetMode(mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	writeZipEntry("bin/llama-server.exe", "mz-binary", 0o755)
	writeZipEntry(`..\..\escape.dll`, "evil", 0o644)
	writeZipEntry("bin/ggml.dll", "dll-data", 0o644)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}

	stageZip := filepath.Join(dir, "stage-zip")
	if err := os.MkdirAll(stageZip, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ExtractFlatZip(zipPath, stageZip, ExtractOptions{
		MaxFileBytes: 1024,
		Filter: func(_, base string) bool {
			return base == "llama-server.exe" || strings.HasSuffix(base, ".dll")
		},
	}); err != nil {
		t.Fatalf("ExtractFlatZip: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stageZip, "llama-server.exe")); err != nil {
		t.Fatalf("missing llama-server.exe: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stageZip, "ggml.dll")); err != nil {
		t.Fatalf("missing ggml.dll: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.dll")); !os.IsNotExist(err) {
		t.Fatalf("backslash zip-slip must not escape")
	}

	stageReject := filepath.Join(dir, "stage-zip-reject")
	if err := os.MkdirAll(stageReject, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ExtractFlatZip(zipPath, stageReject, ExtractOptions{
		RejectUnsafePaths: true,
	}); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath on zip traversal, got %v", err)
	}

	stageSmall := filepath.Join(dir, "stage-zip-small")
	if err := os.MkdirAll(stageSmall, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ExtractFlatZip(zipPath, stageSmall, ExtractOptions{
		MaxFileBytes: 3,
	}); !errors.Is(err, ErrSizeExceeded) {
		t.Fatalf("expected ErrSizeExceeded on zip entry, got %v", err)
	}
}

func TestPercentProgressThrottling(t *testing.T) {
	if PercentProgress(5, nil) != nil {
		t.Fatal("expected nil callback when onPct is nil")
	}
	var got []int
	cb := PercentProgress(5, func(pct int) { got = append(got, pct) })
	cb(50, 0)
	for _, w := range []int64{1, 3, 4, 6, 8, 9, 50, 99, 100} {
		cb(w, 100)
	}
	want := []int{4, 9, 50, 99, 100}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestWriteFileLimitedBoundsAndExclusive(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "file.bin")

	n, err := WriteFileLimited(dst, strings.NewReader("hello"), 10, 0o755, true, true)
	if err != nil || n != 5 {
		t.Fatalf("WriteFileLimited valid: n=%d err=%v", n, err)
	}
	_, err = WriteFileLimited(dst, strings.NewReader("again"), 10, 0o755, true, false)
	var fileErr *FileOpError
	if !errors.As(err, &fileErr) || fileErr.Op != "create" {
		t.Fatalf("expected create FileOpError on exclusive conflict, got %v", err)
	}
	overDst := filepath.Join(dir, "over.bin")
	_, err = WriteFileLimited(overDst, strings.NewReader("0123456789abcdef"), 8, 0o644, true, false)
	if !errors.Is(err, ErrSizeExceeded) {
		t.Fatalf("expected ErrSizeExceeded, got %v", err)
	}
	if _, statErr := os.Stat(overDst); !os.IsNotExist(statErr) {
		t.Fatalf("oversized destination must be removed")
	}
}

func TestDownloadToFileBlocksPrivateAndLoopbackSSRF(t *testing.T) {
	t.Parallel()
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = w.Write([]byte("secret-local"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	blockedURLs := []string{
		srv.URL + "/payload",
		"http://localhost:3789/api/bots",
		"http://127.0.0.1:3789/api/bots",
		"http://[::1]:3789/api/bots",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/internal",
		"http://100.64.0.1/tailnet",
		"http://[::ffff:127.0.0.1]:80/mapped",
		"http://[::ffff:169.254.169.254]/imds",
		"http://host.local/foo",
	}
	for _, raw := range blockedURLs {
		_, err := DownloadToFile(context.Background(), DownloadOptions{
			URL:      raw,
			DestPath: filepath.Join(dir, "out.bin"),
		})
		if !errors.Is(err, ErrBlockedAddress) {
			t.Fatalf("URL %q: expected ErrBlockedAddress, got %v", raw, err)
		}
	}
	if hits != 0 {
		t.Fatalf("loopback server should never be dialed when AllowPrivateHosts is false, got %d hits", hits)
	}

	for _, pub := range []string{"1.1.1.1", "8.8.8.8", "140.82.121.4", "2606:4700:4700::1111"} {
		if err := ValidatePublicIP(net.ParseIP(pub)); err != nil {
			t.Fatalf("expected public IP %s allowed, got %v", pub, err)
		}
	}
	for _, priv := range []string{"127.0.0.1", "::1", "169.254.169.254", "10.1.2.3", "172.16.0.1", "192.168.1.1", "100.64.1.1", "0.0.0.0", "224.0.0.1", "fc00::1", "fe80::1", "64:ff9b::7f00:1"} {
		if err := ValidatePublicIP(net.ParseIP(priv)); !errors.Is(err, ErrBlockedAddress) {
			t.Fatalf("expected disallowed IP %s blocked, got %v", priv, err)
		}
	}

	dial := SafeDialContext(func(ctx context.Context, network, addr string) (net.Conn, error) {
		t.Fatalf("base dialer must not be invoked for blocked address %s", addr)
		return nil, errors.New("should not dial")
	})
	if _, err := dial(context.Background(), "tcp", "127.0.0.1:80"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("SafeDialContext literal loopback: expected ErrBlockedAddress, got %v", err)
	}
	if _, err := dial(context.Background(), "tcp", "localhost:80"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("SafeDialContext localhost: expected ErrBlockedAddress, got %v", err)
	}
}

func TestDownloadToFileRejectsHTTPSDowngradeAndDetachesJar(t *testing.T) {
	t.Parallel()
	var httpHits int
	plainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits++
		_, _ = w.Write([]byte("cleartext-downgrade"))
	}))
	defer plainSrv.Close()

	var targetCookie, targetAuth, targetProxyAuth string
	tlsTarget := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetCookie = r.Header.Get("Cookie")
		targetAuth = r.Header.Get("Authorization")
		targetProxyAuth = r.Header.Get("Proxy-Authorization")
		_, _ = w.Write([]byte("tls-target-ok"))
	}))
	defer tlsTarget.Close()

	tlsOrigin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/downgrade":
			http.Redirect(w, r, plainSrv.URL+"/payload", http.StatusFound)
		case "/cross-tls":
			http.Redirect(w, r, tlsTarget.URL+"/blob", http.StatusFound)
		}
	}))
	defer tlsOrigin.Close()

	tr := tlsOrigin.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.InsecureSkipVerify = true
	jar, _ := cookiejar.New(nil)
	uTarget, _ := url.Parse(tlsTarget.URL)
	jar.SetCookies(uTarget, []*http.Cookie{{Name: "session", Value: "secret-cookie"}})
	client := &http.Client{Transport: tr, Jar: jar}

	dir := t.TempDir()
	_, err := DownloadToFile(context.Background(), DownloadOptions{
		Client:            client,
		URL:               tlsOrigin.URL + "/downgrade",
		DestPath:          filepath.Join(dir, "downgrade.bin"),
		AllowPrivateHosts: true,
	})
	if !errors.Is(err, ErrInsecureRedirect) {
		t.Fatalf("expected ErrInsecureRedirect on https->http downgrade, got %v", err)
	}
	if httpHits != 0 {
		t.Fatalf("cleartext server must not be reached after https->http downgrade, got %d hits", httpHits)
	}

	if _, err := DownloadToFile(context.Background(), DownloadOptions{
		Client:            client,
		URL:               tlsOrigin.URL + "/cross-tls",
		DestPath:          filepath.Join(dir, "cross.bin"),
		Authorization:     "Bearer top-secret",
		AllowPrivateHosts: true,
	}); err != nil {
		t.Fatalf("cross-tls download failed: %v", err)
	}
	if targetCookie != "" || targetAuth != "" || targetProxyAuth != "" {
		t.Fatalf("expected detached Jar and stripped auth headers, got cookie=%q auth=%q proxyAuth=%q", targetCookie, targetAuth, targetProxyAuth)
	}
}

func TestExtractBombCapsSymlinkProtectionAndNonRegularZipFilter(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	if runtime.GOOS != "windows" {
		victim := filepath.Join(dir, "victim.txt")
		if err := os.WriteFile(victim, []byte("precious"), 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "link.txt")
		if err := os.Symlink(victim, link); err != nil {
			t.Fatal(err)
		}
		_, err := WriteFileLimited(link, strings.NewReader("attacker"), 1024, 0o644, false, false)
		if !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("expected ErrUnsafePath when overwriting symlink, got %v", err)
		}
		got, err := os.ReadFile(victim)
		if err != nil || string(got) != "precious" {
			t.Fatalf("symlink target was modified: got %q err=%v", string(got), err)
		}
	}

	multiTar := filepath.Join(dir, "multi.tar.gz")
	writeTestTarGz(t, multiTar, []tarTestEntry{
		{name: "a.bin", body: bytes.Repeat([]byte("a"), 100)},
		{name: "b.bin", body: bytes.Repeat([]byte("b"), 100)},
		{name: "c.bin", body: bytes.Repeat([]byte("c"), 100)},
	})
	outTarBytes := filepath.Join(dir, "out-tar-bytes")
	_ = os.MkdirAll(outTarBytes, 0o755)
	if err := ExtractFlatTarGz(multiTar, outTarBytes, ExtractOptions{
		MaxFileBytes:  150,
		MaxTotalBytes: 250,
	}); !errors.Is(err, ErrSizeExceeded) {
		t.Fatalf("expected ErrSizeExceeded on tar MaxTotalBytes, got %v", err)
	}
	outTarFiles := filepath.Join(dir, "out-tar-files")
	_ = os.MkdirAll(outTarFiles, 0o755)
	if err := ExtractFlatTarGz(multiTar, outTarFiles, ExtractOptions{
		MaxFiles: 2,
	}); !errors.Is(err, ErrTooManyFiles) {
		t.Fatalf("expected ErrTooManyFiles on tar MaxFiles, got %v", err)
	}

	bombTar := filepath.Join(dir, "bomb.tar.gz")
	writeTestTarGz(t, bombTar, []tarTestEntry{
		{name: "ignored-bomb.bin", body: bytes.Repeat([]byte{0}, 128*1024)},
		{name: "pebble", body: []byte("ok")},
	})
	if err := ExtractSingleFromTarGz(bombTar, filepath.Join(dir, "pebble-out"), ExtractOptions{
		MaxFileBytes:         1024,
		MaxDecompressedBytes: 32 * 1024,
		Filter:               func(_, base string) bool { return base == "pebble" },
	}); !errors.Is(err, ErrSizeExceeded) {
		t.Fatalf("expected ErrSizeExceeded on gzip decompressed bomb, got %v", err)
	}

	zipPath := filepath.Join(dir, "multi.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	addZip := func(name string, body []byte, mode os.FileMode) {
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
		hdr.SetMode(mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if len(body) > 0 {
			if _, err := w.Write(body); err != nil {
				t.Fatal(err)
			}
		}
	}
	addZip("f1.bin", bytes.Repeat([]byte("1"), 100), 0o644)
	addZip("f2.bin", bytes.Repeat([]byte("2"), 100), 0o644)
	addZip("f3.bin", bytes.Repeat([]byte("3"), 100), 0o644)
	addZip("named.pipe", []byte("fifo"), os.ModeNamedPipe|0o644)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}

	stageBytes := filepath.Join(dir, "zip-bytes")
	_ = os.MkdirAll(stageBytes, 0o755)
	if err := ExtractFlatZip(zipPath, stageBytes, ExtractOptions{
		MaxFileBytes:  150,
		MaxTotalBytes: 250,
	}); !errors.Is(err, ErrSizeExceeded) {
		t.Fatalf("expected ErrSizeExceeded on zip MaxTotalBytes, got %v", err)
	}

	stageFiles := filepath.Join(dir, "zip-files")
	_ = os.MkdirAll(stageFiles, 0o755)
	if err := ExtractFlatZip(zipPath, stageFiles, ExtractOptions{
		MaxFiles: 2,
	}); !errors.Is(err, ErrTooManyFiles) {
		t.Fatalf("expected ErrTooManyFiles on zip MaxFiles, got %v", err)
	}

	stageFifo := filepath.Join(dir, "zip-fifo")
	_ = os.MkdirAll(stageFifo, 0o755)
	if err := ExtractFlatZip(zipPath, stageFifo, ExtractOptions{
		MaxFileBytes:  1024,
		MaxTotalBytes: 1024,
		MaxFiles:      10,
	}); err != nil {
		t.Fatalf("ExtractFlatZip with FIFO entry: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(stageFifo, "named.pipe")); !os.IsNotExist(err) {
		t.Fatalf("non-regular FIFO zip entry must be skipped")
	}
}

func TestSafeDialContextAllowsResolvedTunnelFakeIPAndStillBlocksUnsafe(t *testing.T) {
	t.Parallel()

	allowCases := []struct {
		name string
		host string
		ips  []string
	}{
		{
			name: "clash ipv4 fake-ip",
			host: "github.com:443",
			ips:  []string{"198.18.0.137"},
		},
		{
			name: "dual-stack sing-box fake-ip",
			host: "github.com:443",
			ips:  []string{"fdfe:dcba:9876::59", "198.18.0.137"},
		},
		{
			name: "dual-stack mihomo fc00 fake-ip paired with 198.18",
			host: "huggingface.co:443",
			ips:  []string{"fc00::12", "198.18.0.19"},
		},
	}

	for _, tc := range allowCases {
		t.Run(tc.name, func(t *testing.T) {
			var dialed []string
			dial := safeDialContextWithLookup(
				func(ctx context.Context, network, addr string) (net.Conn, error) {
					dialed = append(dialed, addr)
					c1, c2 := net.Pipe()
					_ = c2.Close()
					return c1, nil
				},
				func(ctx context.Context, host string) ([]net.IPAddr, error) {
					out := make([]net.IPAddr, 0, len(tc.ips))
					for _, s := range tc.ips {
						out = append(out, net.IPAddr{IP: net.ParseIP(s)})
					}
					return out, nil
				},
			)
			conn, err := dial(context.Background(), "tcp", tc.host)
			if err != nil {
				t.Fatalf("expected allowed fake-ip dial, got %v", err)
			}
			_ = conn.Close()
			if len(dialed) == 0 {
				t.Fatalf("expected base dialer to be invoked")
			}
		})
	}

	blockCases := []struct {
		name string
		host string
		ips  []string
	}{
		{
			name: "literal fake-ip ipv4",
			host: "198.18.0.137:443",
		},
		{
			name: "literal sing-box fake-ip ipv6",
			host: "[fdfe:dcba:9876::59]:443",
		},
		{
			name: "literal mihomo fc00 ipv6",
			host: "[fc00::12]:443",
		},
		{
			name: "blocked local hostname even if fake-ip returned",
			host: "nas.local:443",
			ips:  []string{"198.18.0.137"},
		},
		{
			name: "blocked internal hostname",
			host: "metadata.google.internal:80",
			ips:  []string{"198.18.0.137"},
		},
		{
			name: "standalone fc00 without 198.18",
			host: "example.com:443",
			ips:  []string{"fc00::1"},
		},
		{
			name: "mixed fake-ip and loopback",
			host: "evil.example:443",
			ips:  []string{"198.18.0.137", "127.0.0.1"},
		},
		{
			name: "mixed fake-ip and imds",
			host: "evil.example:443",
			ips:  []string{"198.18.0.137", "169.254.169.254"},
		},
		{
			name: "mixed fake-ip and rfc1918",
			host: "evil.example:443",
			ips:  []string{"198.18.0.137", "192.168.1.1"},
		},
	}

	for _, tc := range blockCases {
		t.Run(tc.name, func(t *testing.T) {
			dial := safeDialContextWithLookup(
				func(ctx context.Context, network, addr string) (net.Conn, error) {
					t.Fatalf("base dialer must not be called for %s (dialed %s)", tc.host, addr)
					return nil, errors.New("should not dial")
				},
				func(ctx context.Context, host string) ([]net.IPAddr, error) {
					out := make([]net.IPAddr, 0, len(tc.ips))
					for _, s := range tc.ips {
						out = append(out, net.IPAddr{IP: net.ParseIP(s)})
					}
					return out, nil
				},
			)
			if _, err := dial(context.Background(), "tcp", tc.host); !errors.Is(err, ErrBlockedAddress) {
				t.Fatalf("expected ErrBlockedAddress for %s, got %v", tc.host, err)
			}
		})
	}
}
