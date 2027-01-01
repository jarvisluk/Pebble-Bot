package node

import (
	"runtime"
	"testing"
)

func TestComputeSlotCap(t *testing.T) {
	tests := []struct {
		name     string
		cpuCores int
		memoryGB int
		want     int
	}{
		{"small ci vm 4c/8g", 4, 8, 1},
		{"mac mini 10c/16g", 10, 16, 1},
		{"low cpu high ram 4c/32g", 4, 32, 1},
		{"linux 8c/24g", 8, 24, 2},
		{"linux 12c/31g", 12, 31, 2},
		{"mbp 14c/40g", 14, 40, 2},
		{"mbp 18c/48g", 18, 48, 2},
		{"zero values", 0, 0, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ComputeSlotCap(tc.cpuCores, tc.memoryGB); got != tc.want {
				t.Fatalf("ComputeSlotCap(%d, %d) = %d, want %d", tc.cpuCores, tc.memoryGB, got, tc.want)
			}
		})
	}
}

func TestDetectLoad1m(t *testing.T) {
	load1 := DetectLoad1m()
	if load1 < 0 {
		t.Fatalf("DetectLoad1m() returned negative value: %f", load1)
	}
	// Second call within TTL should hit cache and remain non-negative.
	load2 := DetectLoad1m()
	if load2 < 0 {
		t.Fatalf("cached DetectLoad1m() returned negative value: %f", load2)
	}
}

func TestDetectComputeProfileFields(t *testing.T) {
	p := DetectComputeProfile(false)
	if p.OS != runtime.GOOS {
		t.Fatalf("OS = %q, want %q", p.OS, runtime.GOOS)
	}
	if p.Arch != runtime.GOARCH {
		t.Fatalf("Arch = %q, want %q", p.Arch, runtime.GOARCH)
	}
	if p.SlotCap < 1 {
		t.Fatalf("SlotCap = %d, want >= 1", p.SlotCap)
	}
	if p.Load1m < 0 {
		t.Fatalf("Load1m = %f, want >= 0", p.Load1m)
	}
	if p.ComputeScore < 1 {
		t.Fatalf("ComputeScore = %d, want >= 1", p.ComputeScore)
	}
}
