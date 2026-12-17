package runtimeenv

import (
	"os"
	"strings"
	"testing"
)

func BenchmarkR10_LookPathWithDirs_CacheHit(b *testing.B) {
	InvalidateBinDetectCache()
	pathEnv := os.Getenv("PATH")
	if _, ok := lookPathWithDirs("sh", nil, pathEnv); !ok {
		b.Skip("sh not found in PATH")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := lookPathWithDirs("sh", nil, pathEnv); !ok {
			b.Fatal("expected sh to be found")
		}
	}
}

func BenchmarkR10_DetectInstalledBins_ParallelCacheHit(b *testing.B) {
	InvalidateBinDetectCache()
	wd := b.TempDir()
	_ = DetectInstalledBins(nil, wd)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_ = DetectInstalledBins(nil, wd)
		}
	})
}

func BenchmarkR10_PrependPathEnv(b *testing.B) {
	sep := string(os.PathListSeparator)
	paths := make([]string, 24)
	for i := range paths {
		paths[i] = "/usr/local/opt/tool-" + string(rune('a'+i)) + "/bin"
	}
	env := []string{
		"HOME=/Users/test",
		"LANG=en_US.UTF-8",
		"PATH=" + strings.Join(paths, sep),
		"SHELL=/bin/zsh",
	}
	dirs := []string{"/workspace/.venv/bin", "/workspace/node_modules/.bin"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := PrependPathEnv(env, dirs)
		if len(out) != len(env) {
			b.Fatalf("unexpected env len %d", len(out))
		}
	}
}
