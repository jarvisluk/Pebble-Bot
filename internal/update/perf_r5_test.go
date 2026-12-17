package update

import (
	"archive/zip"
	"bytes"
	"context"
	"hash/crc32"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestCRC32CombineIEEE(t *testing.T) {
	// Build a deterministic 9 MiB buffer with mixed patterns.
	buf := make([]byte, 9*1024*1024+137)
	for i := range buf {
		buf[i] = byte((i*31 + (i >> 8) + 7) & 0xff)
	}
	want := crc32.ChecksumIEEE(buf)

	splits := []int{0, 1, 7, 1024, 4 * 1024 * 1024, len(buf) - 1, len(buf)}
	for _, s := range splits {
		c1 := crc32.ChecksumIEEE(buf[:s])
		c2 := crc32.ChecksumIEEE(buf[s:])
		got := crc32CombineIEEE(c1, c2, int64(len(buf)-s))
		if got != want {
			t.Fatalf("split=%d: crc32CombineIEEE=%#08x want %#08x", s, got, want)
		}
	}

	// Multi-chunk combine (3 chunks).
	c1 := crc32.ChecksumIEEE(buf[:4*1024*1024])
	c2 := crc32.ChecksumIEEE(buf[4*1024*1024 : 8*1024*1024])
	c3 := crc32.ChecksumIEEE(buf[8*1024*1024:])
	got := crc32CombineIEEE(crc32CombineIEEE(c1, c2, 4*1024*1024), c3, int64(len(buf)-8*1024*1024))
	if got != want {
		t.Fatalf("3-chunk crc32CombineIEEE=%#08x want %#08x", got, want)
	}
}

func TestPackageMacOSAppZipFast_ParallelDeflateAndDitto(t *testing.T) {
	tmp := t.TempDir()
	appDir := filepath.Join(tmp, "TestPebble.app")
	macOSDir := filepath.Join(appDir, "Contents", "MacOS")
	resDir := filepath.Join(appDir, "Contents", "Resources")
	if err := os.MkdirAll(macOSDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(resDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 10 MiB compressible payload to exercise parallel multi-chunk DEFLATE (> 4 MiB threshold).
	bigBin := make([]byte, 10*1024*1024+513)
	for i := range bigBin {
		bigBin[i] = byte((i / 17) ^ (i & 0x1f))
	}
	bigBinPath := filepath.Join(macOSDir, "Pebble")
	if err := os.WriteFile(bigBinPath, bigBin, 0o755); err != nil {
		t.Fatal(err)
	}

	// Small incompressible PNG file (should be Stored).
	pngData := bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, 128)
	if err := os.WriteFile(filepath.Join(resDir, "icon.png"), pngData, 0o644); err != nil {
		t.Fatal(err)
	}

	// Tiny Info.plist (< 256B, should be Stored).
	plistData := []byte("<plist><dict><key>CFBundleName</key><string>Pebble</string></dict></plist>")
	if err := os.WriteFile(filepath.Join(appDir, "Contents", "Info.plist"), plistData, 0o644); err != nil {
		t.Fatal(err)
	}

	// Symlink inside bundle.
	if err := os.Symlink("Pebble", filepath.Join(macOSDir, "PebbleLink")); err != nil {
		t.Fatal(err)
	}

	outZip := filepath.Join(tmp, "bundle.zip")
	if _, _, err := packageMacOSAppZipFast(context.Background(), appDir, outZip); err != nil {
		t.Fatalf("packageMacOSAppZipFast: %v", err)
	}

	// Verify archive via Go's archive/zip.
	zr, err := zip.OpenReader(outZip)
	if err != nil {
		t.Fatalf("zip.OpenReader: %v", err)
	}
	defer zr.Close()

	seen := map[string]bool{}
	for _, f := range zr.File {
		seen[f.Name] = true
		switch f.Name {
		case "TestPebble.app/Contents/MacOS/Pebble":
			if f.Method != zip.Deflate {
				t.Errorf("Pebble method=%d want Deflate", f.Method)
			}
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open Pebble: %v", err)
			}
			got, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatalf("read Pebble: %v", err)
			}
			if !bytes.Equal(got, bigBin) {
				t.Fatalf("Pebble content mismatch (len=%d want %d)", len(got), len(bigBin))
			}
		case "TestPebble.app/Contents/Resources/icon.png":
			if f.Method != zip.Store {
				t.Errorf("icon.png method=%d want Store", f.Method)
			}
		case "TestPebble.app/Contents/Info.plist":
			if f.Method != zip.Store {
				t.Errorf("Info.plist method=%d want Store", f.Method)
			}
		}
	}
	for _, wantName := range []string{
		"TestPebble.app/Contents/MacOS/Pebble",
		"TestPebble.app/Contents/Resources/icon.png",
		"TestPebble.app/Contents/Info.plist",
		"TestPebble.app/Contents/MacOS/PebbleLink",
	} {
		if !seen[wantName] {
			t.Errorf("missing expected zip entry %q", wantName)
		}
	}

	// On macOS, verify Apple's /usr/bin/ditto extracts cleanly with exact bytes.
	if runtime.GOOS == "darwin" {
		extractDir := filepath.Join(tmp, "extracted")
		if err := os.MkdirAll(extractDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("/usr/bin/ditto", "-x", "-k", outZip, extractDir).CombinedOutput(); err != nil {
			t.Fatalf("ditto extract failed: %v\n%s", err, string(out))
		}
		gotBin, err := os.ReadFile(filepath.Join(extractDir, "TestPebble.app", "Contents", "MacOS", "Pebble"))
		if err != nil {
			t.Fatalf("read ditto-extracted Pebble: %v", err)
		}
		if !bytes.Equal(gotBin, bigBin) {
			t.Fatalf("ditto-extracted Pebble mismatch")
		}
	}
}

func TestPrepareSelfBundle_SingleflightAndContextCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix-only self-update test")
	}
	tmp := t.TempDir()
	binPath := filepath.Join(tmp, "pebble")
	payload := bytes.Repeat([]byte("pebble-self-bundle-binary-content-"), 8192)
	if err := os.WriteFile(binPath, payload, 0o755); err != nil {
		t.Fatal(err)
	}

	m := NewManager(Options{
		CurrentVersion:    "0.2.286",
		StateDir:          filepath.Join(tmp, "state"),
		InstallTargetPath: binPath,
	})

	// Pre-cancelled context must fail fast without building.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.PrepareSelfBundle(canceledCtx, runtime.GOOS, runtime.GOARCH, InstallKindBinary); err == nil {
		t.Fatalf("expected error for canceled context")
	}

	// Concurrent cold callers must coalesce via singleflight and return identical artifacts.
	const callers = 16
	results := make([]SelfBundle, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	startCh := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startCh
			results[idx], errs[idx] = m.PrepareSelfBundle(context.Background(), runtime.GOOS, runtime.GOARCH, InstallKindBinary)
		}(i)
	}
	close(startCh)
	wg.Wait()

	for i := 0; i < callers; i++ {
		if errs[i] != nil {
			t.Fatalf("caller %d failed: %v", i, errs[i])
		}
		if results[i].Meta.SHA256 == "" || results[i].Meta.Size <= 0 {
			t.Fatalf("caller %d invalid artifact: %+v", i, results[i])
		}
		if results[i].Meta.SHA256 != results[0].Meta.SHA256 || results[i].FilePath != results[0].FilePath {
			t.Fatalf("caller %d mismatch: got %+v want %+v", i, results[i], results[0])
		}
	}
}

func BenchmarkPrepareSelfBundle_WarmCache(b *testing.B) {
	if runtime.GOOS == "windows" {
		b.Skip("unix-only self-update benchmark")
	}
	tmp := b.TempDir()
	binPath := filepath.Join(tmp, "pebble")
	if err := os.WriteFile(binPath, bytes.Repeat([]byte("bench-pebble-bin"), 4096), 0o755); err != nil {
		b.Fatal(err)
	}
	m := NewManager(Options{
		CurrentVersion:    "0.2.286",
		StateDir:          filepath.Join(tmp, "state"),
		InstallTargetPath: binPath,
	})
	if _, err := m.PrepareSelfBundle(context.Background(), runtime.GOOS, runtime.GOARCH, InstallKindBinary); err != nil {
		b.Fatalf("warm setup: %v", err)
	}
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			art, err := m.PrepareSelfBundle(context.Background(), runtime.GOOS, runtime.GOARCH, InstallKindBinary)
			if err != nil || art.Meta.SHA256 == "" {
				b.Fatalf("PrepareSelfBundle: %v", err)
			}
		}
	})
}

func BenchmarkPackageMacOSAppZipFast_16MB(b *testing.B) {
	tmp := b.TempDir()
	appDir := filepath.Join(tmp, "Bench.app")
	macOSDir := filepath.Join(appDir, "Contents", "MacOS")
	if err := os.MkdirAll(macOSDir, 0o755); err != nil {
		b.Fatal(err)
	}
	payload := make([]byte, 16*1024*1024)
	for i := range payload {
		payload[i] = byte((i/13 + (i >> 9)) & 0xff)
	}
	if err := os.WriteFile(filepath.Join(macOSDir, "Pebble"), payload, 0o755); err != nil {
		b.Fatal(err)
	}
	outZip := filepath.Join(tmp, "bench.zip")
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := packageMacOSAppZipFast(context.Background(), appDir, outZip); err != nil {
			b.Fatal(err)
		}
	}
}
