package execplane

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPeerCapabilityEffectiveSlotCap(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		peer PeerCapability
		want int
	}{
		{name: "explicit slot cap overrides inference", peer: PeerCapability{SlotCap: 4, CPUCores: 4, MemoryGB: 8}, want: 4},
		{name: "mbp 18c 48g infers 2", peer: PeerCapability{CPUCores: 18, MemoryGB: 48}, want: 2},
		{name: "predator 8c 31g infers 2", peer: PeerCapability{CPUCores: 8, MemoryGB: 31}, want: 2},
		{name: "mini 10c 16g infers 1", peer: PeerCapability{CPUCores: 10, MemoryGB: 16}, want: 1},
		{name: "small host infers 1", peer: PeerCapability{CPUCores: 4, MemoryGB: 8}, want: 1},
		{name: "unknown specs defaults to 2", peer: PeerCapability{}, want: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.peer.EffectiveSlotCap(); got != tc.want {
				t.Fatalf("EffectiveSlotCap() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestPeerCapabilityMatchesRequiredCapabilities(t *testing.T) {
	t.Parallel()
	mac := PeerCapability{
		OS:            "darwin",
		Arch:          "arm64",
		HasDesktop:    true,
		HasShell:      true,
		HasAgent:      true,
		Capabilities:  []string{"Metal", "xcrun"},
		InstalledBins: []string{"ffmpeg", "xcodebuild"},
	}
	linuxGPU := PeerCapability{
		OS:             "linux",
		Arch:           "amd64",
		HasDiscreteGPU: true,
		HasShell:       true,
		HasAgent:       true,
		InstalledBins:  []string{"nvidia-smi", "docker"},
	}

	if !mac.MatchesRequiredCapabilities(nil) {
		t.Fatal("empty reqs should match")
	}
	if !mac.MatchesRequiredCapabilities([]string{"", "  "}) {
		t.Fatal("whitespace-only reqs should match")
	}
	if !mac.MatchesRequiredCapabilities([]string{"macOS", "ARM64", "desktop", "shell", "agent", "metal", "FFMPEG"}) {
		t.Fatal("expected mac to match all its capabilities case-insensitively")
	}
	if mac.MatchesRequiredCapabilities([]string{"gpu"}) {
		t.Fatal("expected mac without discrete gpu not to match gpu")
	}
	if !linuxGPU.MatchesRequiredCapabilities([]string{"linux", "amd64", "discrete_gpu", "gpu", "Docker"}) {
		t.Fatal("expected linuxGPU to match its capabilities")
	}
	if linuxGPU.MatchesRequiredCapabilities([]string{"darwin"}) {
		t.Fatal("expected linuxGPU not to match darwin")
	}
}

func TestScatterThreeNodeClusterDistribution(t *testing.T) {
	t.Parallel()
	router := NewRouter()
	peers := []PeerCapability{
		{
			PeerID: "mbp", Name: "MacBook Pro", IsLocal: true, Online: true,
			PriorityTier: PriorityPrimary, CPUCores: 18, MemoryGB: 48, ComputeScore: 100,
			OS: "darwin", Arch: "arm64", HasAgent: true, HasShell: true, HasDesktop: true,
			RTTMs: 0, Harnesses: []HarnessCap{readyHarness("claude")},
		},
		{
			PeerID: "mini", Name: "Mac Mini", Online: true,
			PriorityTier: PriorityStandard, CPUCores: 10, MemoryGB: 16, ComputeScore: 60,
			OS: "darwin", Arch: "arm64", HasAgent: true, HasShell: true, HasDesktop: true,
			RTTMs: 2, Harnesses: []HarnessCap{readyHarness("claude")},
		},
		{
			PeerID: "predator", Name: "Predator", Online: true,
			PriorityTier: PriorityStandard, CPUCores: 8, MemoryGB: 31, ComputeScore: 90, HasDiscreteGPU: true,
			OS: "linux", Arch: "amd64", HasAgent: true, HasShell: true, HasDesktop: false,
			RTTMs: 4, Harnesses: []HarnessCap{readyHarness("claude")},
		},
	}

	counts := make(map[string]int)
	var picked []string
	for i := 0; i < 4; i++ {
		dec, err := router.DecidePlacement(peers, PlacementRequest{
			RequestedHarness: "claude",
			PreferredPeerID:  "mbp", // must be ignored in scatter mode
			ScatterMode:      true,
			TaskKind:         TaskKindCoding,
		})
		if err != nil {
			t.Fatalf("task %d: unexpected error: %v", i+1, err)
		}
		if !strings.Contains(dec.Reason, "scatter_least_loaded") {
			t.Fatalf("task %d: expected scatter_least_loaded reason, got %q", i+1, dec.Reason)
		}
		counts[dec.BrainPeerID]++
		picked = append(picked, dec.BrainPeerID)
		router.ReservePeer(dec.BrainPeerID, DefaultReservationTTL)
	}

	if counts["mbp"] != 2 || counts["mini"] != 1 || counts["predator"] != 1 {
		t.Fatalf("unexpected scatter distribution %v (order=%v), want mbp=2 mini=1 predator=1", counts, picked)
	}
	if picked[0] != "mbp" || picked[1] != "mini" || picked[2] != "mbp" || picked[3] != "predator" {
		t.Fatalf("unexpected scatter order %v, want [mbp mini mbp predator]", picked)
	}
}

func TestScatterSaturatedPeerLosesToUnfilled(t *testing.T) {
	t.Parallel()
	router := NewRouter()
	peers := []PeerCapability{
		{
			PeerID: "strong-full", Online: true,
			CPUCores: 32, MemoryGB: 64, SlotCap: 2, ActiveTasks: 2, ComputeScore: 999,
			HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("codex")},
		},
		{
			PeerID: "small-open", Online: true,
			CPUCores: 4, MemoryGB: 16, SlotCap: 1, ActiveTasks: 0, ComputeScore: 10,
			HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("codex")},
		},
	}

	dec, err := router.DecidePlacement(peers, PlacementRequest{
		RequestedHarness: "codex",
		PreferredPeerID:  "strong-full",
		ScatterMode:      true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dec.BrainPeerID != "small-open" {
		t.Fatalf("got %q, want small-open (unfilled beats saturated)", dec.BrainPeerID)
	}
}

func TestScatterLoadAndBatteryDeprioritization(t *testing.T) {
	t.Parallel()
	router := NewRouter()

	t.Run("high load1m deprioritizes busier peer", func(t *testing.T) {
		peers := []PeerCapability{
			{
				PeerID: "busy-cpu", Online: true, CPUCores: 18, MemoryGB: 48, SlotCap: 2,
				Load1m: 20.0, HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("claude")},
			},
			{
				PeerID: "idle-peer", Online: true, CPUCores: 10, MemoryGB: 16, SlotCap: 1,
				Load1m: 0.2, HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("claude")},
			},
		}
		dec, err := router.DecidePlacement(peers, PlacementRequest{RequestedHarness: "claude", ScatterMode: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if dec.BrainPeerID != "idle-peer" {
			t.Fatalf("got %q, want idle-peer", dec.BrainPeerID)
		}
	})

	t.Run("on-battery peer deprioritized vs plugged-in peer in same saturation tier", func(t *testing.T) {
		peers := []PeerCapability{
			{
				PeerID: "laptop-battery", Online: true, CPUCores: 18, MemoryGB: 48, SlotCap: 2,
				OnBattery: true, ComputeScore: 200, HasAgent: true, HasShell: true,
				Harnesses: []HarnessCap{readyHarness("claude")},
			},
			{
				PeerID: "desktop-plugged", Online: true, CPUCores: 8, MemoryGB: 32, SlotCap: 2,
				OnBattery: false, ComputeScore: 100, HasAgent: true, HasShell: true,
				Harnesses: []HarnessCap{readyHarness("claude")},
			},
		}
		dec, err := router.DecidePlacement(peers, PlacementRequest{RequestedHarness: "claude", ScatterMode: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if dec.BrainPeerID != "desktop-plugged" {
			t.Fatalf("got %q, want desktop-plugged", dec.BrainPeerID)
		}
	})
}

func TestScatterFilteringRequiredCapabilitiesAndAllowedPeers(t *testing.T) {
	t.Parallel()
	router := NewRouter()
	peers := []PeerCapability{
		{
			PeerID: "mbp-host", IsLocal: true, Online: true, OS: "darwin", Arch: "arm64",
			CPUCores: 18, MemoryGB: 48, HasAgent: true, HasShell: true,
			InstalledBins: []string{"xcodebuild"}, Harnesses: []HarnessCap{readyHarness("claude")},
		},
		{
			PeerID: "linux-box", Online: true, OS: "linux", Arch: "amd64",
			CPUCores: 8, MemoryGB: 31, HasDiscreteGPU: true, HasAgent: true, HasShell: true,
			InstalledBins: []string{"nvidia-smi"}, Harnesses: []HarnessCap{readyHarness("claude")},
		},
	}

	t.Run("required capability darwin", func(t *testing.T) {
		dec, err := router.DecidePlacement(peers, PlacementRequest{
			RequestedHarness:     "claude",
			ScatterMode:          true,
			RequiredCapabilities: []string{"darwin"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if dec.BrainPeerID != "mbp-host" {
			t.Fatalf("got %q, want mbp-host", dec.BrainPeerID)
		}
	})

	t.Run("required capability linux and gpu", func(t *testing.T) {
		dec, err := router.DecidePlacement(peers, PlacementRequest{
			RequestedHarness:     "claude",
			ScatterMode:          true,
			RequiredCapabilities: []string{"linux", "gpu", "nvidia-smi"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if dec.BrainPeerID != "linux-box" {
			t.Fatalf("got %q, want linux-box", dec.BrainPeerID)
		}
	})

	t.Run("allowedPeers local matches IsLocal peer", func(t *testing.T) {
		dec, err := router.DecidePlacement(peers, PlacementRequest{
			RequestedHarness: "claude",
			ScatterMode:      true,
			AllowedPeers:     []string{"local"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if dec.BrainPeerID != "mbp-host" || dec.Mode != ModeLocalSamePeer {
			t.Fatalf("got %+v, want local_same_peer on mbp-host", dec)
		}
	})

	t.Run("filtering out all peers returns descriptive PlacementError", func(t *testing.T) {
		_, err := router.DecidePlacement(peers, PlacementRequest{
			RequestedHarness:     "claude",
			ScatterMode:          true,
			RequiredCapabilities: []string{"windows"},
		})
		if err == nil {
			t.Fatal("expected error when no peer matches requiredCapabilities")
		}
		var pe *PlacementError
		if !errors.As(err, &pe) || pe.Code != ErrCodeNoEligibleBrainPeer {
			t.Fatalf("expected PlacementError(%s), got %v", ErrCodeNoEligibleBrainPeer, err)
		}
		if !strings.Contains(pe.Message, "windows") {
			t.Fatalf("expected error message to mention missing capability, got %q", pe.Message)
		}
	})
}

func TestReservationTTLAndRelease(t *testing.T) {
	t.Parallel()
	current := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	router := NewRouter()
	router.now = func() time.Time { return current }

	router.ReservePeer("local", 0) // defaults to DefaultReservationTTL (15s)
	router.ReservePeer(" LOCAL ", 5*time.Second)
	if got := router.ReservedCount("local"); got != 2 {
		t.Fatalf("ReservedCount(local) = %d, want 2", got)
	}

	// Ensure no double counting when PeerCapability has both IsLocal=true and PeerID="local".
	localPeer := &PeerCapability{PeerID: "local", IsLocal: true}
	if got := router.reservedForPeer(localPeer); got != 2 {
		t.Fatalf("reservedForPeer(local) = %d, want 2 (no double count)", got)
	}

	// Ensure IsLocal=true with non-"local" PeerID counts both.
	router.ReservePeer("mbp-id", 10*time.Second)
	mbpLocal := &PeerCapability{PeerID: "mbp-id", IsLocal: true}
	if got := router.reservedForPeer(mbpLocal); got != 3 {
		t.Fatalf("reservedForPeer(mbp-id) = %d, want 3", got)
	}

	// Release removes earliest-expiring entry (the 5s reservation).
	router.ReleasePeerReservation("local")
	if got := router.ReservedCount("local"); got != 1 {
		t.Fatalf("ReservedCount(local) after release = %d, want 1", got)
	}

	// Advance past 15s default TTL -> expired.
	current = current.Add(DefaultReservationTTL + time.Second)
	if got := router.ReservedCount("local"); got != 0 {
		t.Fatalf("ReservedCount(local) after expiry = %d, want 0", got)
	}
	if got := router.ReservedCount("mbp-id"); got != 0 {
		t.Fatalf("ReservedCount(mbp-id) after expiry = %d, want 0", got)
	}
}

func TestScatterConcurrentRace(t *testing.T) {
	t.Parallel()
	router := NewRouter()
	peers := []PeerCapability{
		{
			PeerID: "mbp", IsLocal: true, Online: true, CPUCores: 18, MemoryGB: 48, SlotCap: 2,
			HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("claude")},
		},
		{
			PeerID: "mini", Online: true, CPUCores: 10, MemoryGB: 16, SlotCap: 1,
			HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("claude")},
		},
		{
			PeerID: "predator", Online: true, CPUCores: 8, MemoryGB: 31, SlotCap: 2,
			HasAgent: true, HasShell: true, Harnesses: []HarnessCap{readyHarness("claude")},
		},
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				dec, err := router.DecidePlacement(peers, PlacementRequest{
					RequestedHarness: "claude",
					ScatterMode:      true,
				})
				if err != nil {
					t.Errorf("unexpected error: %v", err)
					return
				}
				router.ReservePeer(dec.BrainPeerID, 200*time.Millisecond)
				_ = router.ReservedCount(dec.BrainPeerID)
				router.ReleasePeerReservation(dec.BrainPeerID)
			}
		}()
	}
	wg.Wait()
}
