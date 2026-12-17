package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func buildR9TestAppBundle(tb testing.TB, largeSize int, smallFiles int) string {
	tb.Helper()
	root := tb.TempDir()
	appDir := filepath.Join(root, "Pebble.app")
	macosDir := filepath.Join(appDir, "Contents", "MacOS")
	resDir := filepath.Join(appDir, "Contents", "Resources", "assets")
	if err := os.MkdirAll(macosDir, 0o755); err != nil {
		tb.Fatalf("mkdir MacOS: %v", err)
	}
	if err := os.MkdirAll(resDir, 0o755); err != nil {
		tb.Fatalf("mkdir Resources: %v", err)
	}

	// Large compressible payload (exercises 1 MiB parallel chunked DEFLATE + pooled buffers).
	large := make([]byte, largeSize)
	pattern := []byte("pebble-host-binary-compressible-section-0123456789abcdef\n")
	for off := 0; off < len(large); off += len(pattern) {
		copy(large[off:], pattern)
	}
	if err := os.WriteFile(filepath.Join(macosDir, "Pebble"), large, 0o755); err != nil {
		tb.Fatalf("write large binary: %v", err)
	}

	// Small compressible text/plist files (exercises single-shot read + pooled comp buffer).
	for i := 0; i < smallFiles; i++ {
		body := fmt.Sprintf("<?xml version=\"1.0\"?><plist><dict><key>id</key><string>item-%04d</string><key>note</key><string>%s</string></dict></plist>\n", i, bytes.Repeat([]byte("abc123-"), 64))
		if err := os.WriteFile(filepath.Join(resDir, fmt.Sprintf("item-%04d.plist", i)), []byte(body), 0o644); err != nil {
			tb.Fatalf("write small plist: %v", err)
		}
	}

	// 0-byte marker file (skips os.ReadFile).
	if err := os.WriteFile(filepath.Join(resDir, "empty.marker"), nil, 0o644); err != nil {
		tb.Fatalf("write empty file: %v", err)
	}

	// Tiny file (<= minDeflateSize, stored directly).
	if err := os.WriteFile(filepath.Join(resDir, "tiny.txt"), []byte("hello"), 0o644); err != nil {
		tb.Fatalf("write tiny file: %v", err)
	}

	// Random incompressible .dat file (<= 256 KiB, exercises automatic zip.Store fallback when deflate expands).
	randBytes := make([]byte, 32*1024)
	if _, err := rand.Read(randBytes); err != nil {
		tb.Fatalf("rand.Read: %v", err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "random.dat"), randBytes, 0o644); err != nil {
		tb.Fatalf("write random.dat: %v", err)
	}

	// Already-compressed extension (.png).
	if err := os.WriteFile(filepath.Join(resDir, "icon.png"), randBytes[:4096], 0o644); err != nil {
		tb.Fatalf("write icon.png: %v", err)
	}

	// Symlink entry (Unix only).
	if runtime.GOOS != "windows" {
		if err := os.Symlink("Pebble", filepath.Join(macosDir, "PebbleLink")); err != nil {
			tb.Fatalf("symlink: %v", err)
		}
	}

	return appDir
}

func TestR9PackageMacOSAppZipFastIntegrityAndStoreFallback(t *testing.T) {
	appDir := buildR9TestAppBundle(t, 3<<20, 24)
	outZip := filepath.Join(t.TempDir(), "pebble.zip")

	gotSHA, gotSize, err := packageMacOSAppZipFast(context.Background(), appDir, outZip)
	if err != nil {
		t.Fatalf("packageMacOSAppZipFast: %v", err)
	}
	rawZip, err := os.ReadFile(outZip)
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}
	if int64(len(rawZip)) != gotSize {
		t.Fatalf("size mismatch: got %d, file has %d", gotSize, len(rawZip))
	}
	sum := sha256.Sum256(rawZip)
	if wantSHA := hex.EncodeToString(sum[:]); gotSHA != wantSHA {
		t.Fatalf("sha256 mismatch: got %s, want %s", gotSHA, wantSHA)
	}

	zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	foundRandom := false
	foundLarge := false
	foundEmpty := false
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open zip entry %s: %v", f.Name, err)
		}
		gotBytes, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read zip entry %s: %v", f.Name, err)
		}
		switch f.Name {
		case "Pebble.app/Contents/Resources/assets/random.dat":
			foundRandom = true
			if f.Method != zip.Store {
				t.Fatalf("expected incompressible random.dat to fall back to zip.Store, got method %d", f.Method)
			}
			want, err := os.ReadFile(filepath.Join(appDir, "Contents", "Resources", "assets", "random.dat"))
			if err != nil || !bytes.Equal(gotBytes, want) {
				t.Fatalf("random.dat content mismatch")
			}
		case "Pebble.app/Contents/MacOS/Pebble":
			foundLarge = true
			want, err := os.ReadFile(filepath.Join(appDir, "Contents", "MacOS", "Pebble"))
			if err != nil || !bytes.Equal(gotBytes, want) {
				t.Fatalf("large binary content mismatch")
			}
		case "Pebble.app/Contents/Resources/assets/empty.marker":
			foundEmpty = true
			if len(gotBytes) != 0 {
				t.Fatalf("expected empty.marker to be 0 bytes, got %d", len(gotBytes))
			}
		}
	}
	if !foundRandom || !foundLarge || !foundEmpty {
		t.Fatalf("missing expected entries: random=%v large=%v empty=%v", foundRandom, foundLarge, foundEmpty)
	}
}

func TestR9CanServeSelfBundleForFastPath(t *testing.T) {
	appTarget := InstallTarget{Supported: true, Kind: InstallKindMacOSApp, Path: "/Applications/Pebble.app"}
	binTarget := InstallTarget{Supported: true, Kind: InstallKindBinary, Path: "/usr/local/bin/pebble"}

	cases := []struct {
		name     string
		target   InstallTarget
		wantOS   string
		wantArch string
		wantKind string
		expKind  string
		expOK    bool
	}{
		{"exact_app", appTarget, "darwin", "arm64", InstallKindMacOSApp, InstallKindMacOSApp, true},
		{"app_serves_binary", appTarget, "darwin", "arm64", InstallKindBinary, InstallKindBinary, true},
		{"empty_defaults", appTarget, "", "", "", InstallKindMacOSApp, true},
		{"trimmed_uppercase", appTarget, " DARWIN ", " ARM64 ", " BINARY ", InstallKindBinary, true},
		{"exact_binary", binTarget, "darwin", "arm64", InstallKindBinary, InstallKindBinary, true},
		{"binary_cannot_serve_app", binTarget, "darwin", "arm64", InstallKindMacOSApp, "", false},
		{"arch_mismatch", appTarget, "darwin", "amd64", InstallKindBinary, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotKind, gotOK := CanServeSelfBundleFor(tc.target, "darwin", "arm64", tc.wantOS, tc.wantArch, tc.wantKind)
			if gotKind != tc.expKind || gotOK != tc.expOK {
				t.Fatalf("got (%q, %v), want (%q, %v)", gotKind, gotOK, tc.expKind, tc.expOK)
			}
		})
	}
}

func BenchmarkR9PackageMacOSAppZipFast_MultiFile(b *testing.B) {
	appDir := buildR9TestAppBundle(b, 8<<20, 120)
	outZip := filepath.Join(b.TempDir(), "bench.zip")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := packageMacOSAppZipFast(context.Background(), appDir, outZip); err != nil {
			b.Fatalf("packageMacOSAppZipFast: %v", err)
		}
	}
}

func BenchmarkR9CanServeSelfBundleFor_ExactMatch(b *testing.B) {
	target := InstallTarget{Supported: true, Kind: InstallKindMacOSApp, Path: "/Applications/Pebble.app"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		kind, ok := CanServeSelfBundleFor(target, "darwin", "arm64", "darwin", "arm64", InstallKindBinary)
		if !ok || kind != InstallKindBinary {
			b.Fatalf("unexpected result: %q %v", kind, ok)
		}
	}
}
