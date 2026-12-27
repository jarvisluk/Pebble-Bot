package execplane

import (
	"reflect"
	"testing"
)

func BenchmarkPerf20261228aPeerCapabilityHelpers(b *testing.B) {
	peer := PeerCapability{
		InstalledBins: []string{"git", "go", "node", "npm", "python3", "rg", "jq", "make"},
		Harnesses: []HarnessCap{
			{Kind: "claude", Installed: true, AuthStatus: "ready"},
			{Kind: "codex", Installed: true, AuthStatus: "ready"},
			{Kind: "agy", Installed: true, AuthStatus: "ready"},
			{Kind: "Claude", Installed: true, AuthStatus: "ready"},
		},
	}
	req := []string{"git", "go", "rg"}
	b.ReportAllocs()
	for b.Loop() {
		_ = peer.HasAllBins(req)
		_ = peer.ReadyHarnesses()
	}
}

func TestPerf20261228aPeerCapabilityHelpers(t *testing.T) {
	peer := PeerCapability{
		InstalledBins: []string{"git", " go ", "node"},
		Harnesses: []HarnessCap{
			{Kind: "codex", Installed: true, AuthStatus: "ready"},
			{Kind: "claude", Installed: true, AuthStatus: "READY"},
			{Kind: "Claude", Installed: true, AuthStatus: "ready"},
			{Kind: "agy", Installed: false, AuthStatus: "ready"},
		},
	}
	if !peer.HasAllBins([]string{"git", "go", "  "}) {
		t.Fatal("expected HasAllBins true")
	}
	if peer.HasAllBins([]string{"git", "docker"}) {
		t.Fatal("expected HasAllBins false")
	}
	if got := peer.ReadyHarnesses(); !reflect.DeepEqual(got, []string{"claude", "codex"}) {
		t.Fatalf("ReadyHarnesses() = %v", got)
	}
}
