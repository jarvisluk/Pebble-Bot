package runtimeenv

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestDetectInstalledBinsConcurrentAndCacheInvalidation(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	InvalidateBinDetectCache()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			wd := dirA
			if idx%2 == 1 {
				wd = dirB
			}
			bins := DetectInstalledBins([]string{"sh"}, wd)
			if len(bins) == 0 {
				t.Errorf("expected at least one installed bin")
			}
		}(i)
	}
	wg.Wait()
	InvalidateBinDetectCache()
	if bins := DetectInstalledBins([]string{"sh"}, dirA); len(bins) == 0 {
		t.Fatalf("expected installed bins after cache invalidation")
	}
}

func TestComputeBootstrapFingerprintUpdatesOnFileChange(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "package-lock.json")
	if err := os.WriteFile(lockPath, []byte(`{"version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fp1 := ComputeBootstrapFingerprint(dir, "npm ci")
	fp1Again := ComputeBootstrapFingerprint(dir, "npm ci")
	if fp1 != fp1Again {
		t.Fatalf("expected stable fingerprint, got %q vs %q", fp1, fp1Again)
	}
	// Update content and bump mtime to ensure stat-validated hash cache refreshes.
	if err := os.WriteFile(lockPath, []byte(`{"version":"2.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(lockPath, future, future)
	fp2 := ComputeBootstrapFingerprint(dir, "npm ci")
	if fp2 == fp1 {
		t.Fatalf("expected fingerprint to change after lockfile update")
	}
}

func BenchmarkDetectInstalledBinsMultiWorkdir(b *testing.B) {
	dirA := b.TempDir()
	dirB := b.TempDir()
	_ = os.MkdirAll(filepath.Join(dirA, ".venv", "bin"), 0o755)
	_ = os.MkdirAll(filepath.Join(dirB, "node_modules", ".bin"), 0o755)
	InvalidateBinDetectCache()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			_ = DetectInstalledBins(nil, dirA)
		} else {
			_ = DetectInstalledBins(nil, dirB)
		}
	}
}

func BenchmarkComputeBootstrapFingerprint(b *testing.B) {
	dir := b.TempDir()
	payload := bytes.Repeat([]byte("lockfile-entry-0123456789abcdef\n"), 8192) // 256 KB
	if err := os.WriteFile(filepath.Join(dir, "package-lock.json"), payload, 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "uv.lock"), payload, 0o644); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ComputeBootstrapFingerprint(dir, "npm ci")
	}
}

func BenchmarkPreflight(b *testing.B) {
	stateDir := b.TempDir()
	wd := b.TempDir()
	_ = os.MkdirAll(filepath.Join(wd, "node_modules", ".bin"), 0o755)
	payload := bytes.Repeat([]byte("lockfile-entry-0123456789abcdef\n"), 4096) // 128 KB
	if err := os.WriteFile(filepath.Join(wd, "package-lock.json"), payload, 0o644); err != nil {
		b.Fatal(err)
	}
	mgr := NewBootstrapManager(stateDir)
	req := PreflightRequest{
		BotID:        "bench-bot",
		Workdir:      wd,
		RequiresBins: []string{"git", "go", "sh"},
		SetupCommand: "auto",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = mgr.Preflight(req)
	}
}
