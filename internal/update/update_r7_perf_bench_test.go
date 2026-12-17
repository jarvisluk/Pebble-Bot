package update

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func createSyntheticMacOSApp(tb testing.TB, dir string, binSizeMB int) string {
	tb.Helper()
	appPath := filepath.Join(dir, "Pebble.app")
	binDir := filepath.Join(appPath, "Contents", "Resources", "bin")
	macOSDir := filepath.Join(appPath, "Contents", "MacOS")
	resDir := filepath.Join(appPath, "Contents", "Resources", "assets")
	for _, d := range []string{binDir, macOSDir, resDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			tb.Fatalf("mkdir %s: %v", d, err)
		}
	}
	// Realistic compressible binary payload (mix of repeated instruction-like blocks + random data).
	binBytes := make([]byte, binSizeMB<<20)
	pattern := bytes.Repeat([]byte("PEBBLE_MACHO_TEXT_SEGMENT_0123456789ABCDEF"), 1024)
	for off := 0; off < len(binBytes); off += len(pattern) {
		n := copy(binBytes[off:], pattern)
		if (off/(64<<10))%4 == 0 && n >= 4096 {
			_, _ = rand.Read(binBytes[off : off+4096])
		}
	}
	if err := os.WriteFile(filepath.Join(binDir, "pebble"), binBytes, 0o755); err != nil {
		tb.Fatalf("write sidecar bin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(macOSDir, "Pebble"), binBytes[:2<<20], 0o755); err != nil {
		tb.Fatalf("write app bin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(appPath, "Contents", "Info.plist"), []byte("<plist></plist>"), 0o644); err != nil {
		tb.Fatalf("write Info.plist: %v", err)
	}
	for i := 0; i < 40; i++ {
		name := fmt.Sprintf("asset-%02d.png", i)
		if i%3 == 0 {
			name = fmt.Sprintf("locale-%02d.json", i)
		}
		if err := os.WriteFile(filepath.Join(resDir, name), bytes.Repeat([]byte("asset-data-"), 200), 0o644); err != nil {
			tb.Fatalf("write asset: %v", err)
		}
	}
	return appPath
}

func BenchmarkR7PrepareSelfBundleMacOSAppWarm(b *testing.B) {
	if runtime.GOOS != "darwin" {
		b.Skip("macOS app bundle benchmark requires darwin")
	}
	tmp := b.TempDir()
	appPath := createSyntheticMacOSApp(b, tmp, 8)
	stateDir := filepath.Join(tmp, "state")
	mgr := NewManager(Options{
		StateDir:          stateDir,
		CurrentVersion:    "1.2.3",
		InstallTargetPath: appPath,
	})
	ctx := context.Background()
	if _, err := mgr.PrepareSelfBundle(ctx, "darwin", runtime.GOARCH, InstallKindMacOSApp); err != nil {
		b.Fatalf("warm setup: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := mgr.PrepareSelfBundle(ctx, "darwin", runtime.GOARCH, InstallKindMacOSApp); err != nil {
			b.Fatalf("PrepareSelfBundle warm: %v", err)
		}
	}
}

func BenchmarkR7PrepareSelfBundleBinaryWarm(b *testing.B) {
	if runtime.GOOS == "windows" {
		b.Skip("self-bundle packaging is only supported on darwin/linux")
	}
	tmp := b.TempDir()
	binPath := filepath.Join(tmp, "pebble")
	if err := os.WriteFile(binPath, bytes.Repeat([]byte("BIN"), 1<<20), 0o755); err != nil {
		b.Fatalf("write bin: %v", err)
	}
	stateDir := filepath.Join(tmp, "state")
	mgr := NewManager(Options{
		StateDir:          stateDir,
		CurrentVersion:    "1.2.3",
		InstallTargetPath: binPath,
	})
	ctx := context.Background()
	if _, err := mgr.PrepareSelfBundle(ctx, runtime.GOOS, runtime.GOARCH, InstallKindBinary); err != nil {
		b.Fatalf("warm setup: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := mgr.PrepareSelfBundle(ctx, runtime.GOOS, runtime.GOARCH, InstallKindBinary); err != nil {
			b.Fatalf("PrepareSelfBundle binary warm: %v", err)
		}
	}
}

func BenchmarkR7PrepareSelfBundleMacOSAppCold(b *testing.B) {
	if runtime.GOOS != "darwin" {
		b.Skip("macOS app bundle benchmark requires darwin")
	}
	tmp := b.TempDir()
	appPath := createSyntheticMacOSApp(b, tmp, 16)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		stateDir := filepath.Join(tmp, fmt.Sprintf("state-%d", i))
		mgr := NewManager(Options{
			StateDir:          stateDir,
			CurrentVersion:    "1.2.3",
			InstallTargetPath: appPath,
		})
		if _, err := mgr.PrepareSelfBundle(ctx, "darwin", runtime.GOARCH, InstallKindMacOSApp); err != nil {
			b.Fatalf("PrepareSelfBundle cold: %v", err)
		}
	}
}

func TestR7ManagerStartPrewarmsSelfBundleImmediately(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("self-bundle packaging is only supported on darwin/linux")
	}
	tmp := t.TempDir()
	binPath := filepath.Join(tmp, "pebble")
	if err := os.WriteFile(binPath, []byte("pebble-binary-payload-for-prewarm"), 0o755); err != nil {
		t.Fatalf("write bin: %v", err)
	}
	stateDir := filepath.Join(tmp, "state")
	mgr := NewManager(Options{
		StateDir:          stateDir,
		CurrentVersion:    "1.2.3",
		InstallTargetPath: binPath,
		InitialDelay:      10 * time.Minute, // Must NOT wait for InitialDelay to prewarm self-bundle.
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx)

	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		mgr.bundleMu.RLock()
		_, warmed := mgr.bundleCache[InstallKindBinary]
		mgr.bundleMu.RUnlock()
		if warmed {
			cancel()
			mgr.Wait()
			return
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			cancel()
			mgr.Wait()
			t.Fatalf("expected Manager.Start to prewarm self-bundle before InitialDelay")
		}
	}
}
