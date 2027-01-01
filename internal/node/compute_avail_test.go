package node

import (
	"runtime"
	"testing"
)

func TestParseAvailableMemoryParsers(t *testing.T) {
	linuxSample := `MemTotal:       32768000 kB
MemFree:         2048000 kB
MemAvailable:   16384000 kB
Buffers:          512000 kB
Cached:          4096000 kB
`
	if got := parseLinuxMemAvailableMB(linuxSample); got != 16000 {
		t.Fatalf("parseLinuxMemAvailableMB = %d, want 16000", got)
	}

	linuxFallback := `MemTotal:       32768000 kB
MemFree:         2048000 kB
Buffers:         1024000 kB
Cached:          1024000 kB
`
	if got := parseLinuxMemAvailableMB(linuxFallback); got != 4000 {
		t.Fatalf("parseLinuxMemAvailableMB fallback = %d, want 4000", got)
	}

	darwinSample := `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                               100000.
Pages active:                             200000.
Pages inactive:                            50000.
Pages speculative:                         10000.
Pages purgeable:                            4000.
`
	// (100000 + 50000 + 10000 + 4000) * 16384 / (1024*1024) = 164000 / 64 = 2562 MiB
	if got := parseDarwinVMStatAvailableMB(darwinSample); got != 2562 {
		t.Fatalf("parseDarwinVMStatAvailableMB = %d, want 2562", got)
	}

	prof := DetectComputeProfile(false)
	if (runtime.GOOS == "linux" || runtime.GOOS == "darwin") && prof.AvailableMemoryMB <= 0 {
		t.Fatalf("expected positive AvailableMemoryMB on %s, got %+v", runtime.GOOS, prof)
	}
}
