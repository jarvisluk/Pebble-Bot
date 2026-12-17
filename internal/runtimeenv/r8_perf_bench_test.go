package runtimeenv

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func BenchmarkR8_DetectInstalledBins_CacheHit(b *testing.B) {
	wd := b.TempDir()
	// Warm cache.
	_ = DetectInstalledBins(nil, wd)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		found := DetectInstalledBins(nil, wd)
		if found == nil {
			b.Fatal("expected non-nil slice")
		}
	}
}

func BenchmarkR8_BootstrapIsPending_Cached(b *testing.B) {
	stateDir := b.TempDir()
	wd := b.TempDir()
	if err := os.WriteFile(filepath.Join(wd, "go.mod"), []byte("module example.com/bench\n\ngo 1.24\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	mgr := NewBootstrapManager(stateDir)
	effective := "go version"
	fp := ComputeBootstrapFingerprint(wd, effective)
	if err := mgr.writeStamp(bootstrapStamp{
		BotID:       "bench-bot",
		Workdir:     wd,
		Command:     effective,
		Fingerprint: fp,
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		CompletedAt: "2026-12-18T04:00:00Z",
	}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if mgr.IsPending("bench-bot", wd, effective) {
			b.Fatal("expected not pending")
		}
	}
}

func BenchmarkR8_ResolveAutoSetupCommand_NonPython(b *testing.B) {
	wd := b.TempDir()
	if err := os.WriteFile(filepath.Join(wd, "package.json"), []byte(`{"name":"bench"}`), 0o644); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := ResolveAutoSetupCommand(wd); got != "npm install" {
			b.Fatalf("got %q", got)
		}
	}
}
