package desktophost

import (
	"github.com/jarvisluk/pebble-kit/mesh"
	"os"
	"path/filepath"
	"testing"
)

func TestDetectLocalSiblingMesh(t *testing.T) {
	home := t.TempDir()
	selfDir := t.TempDir()

	if got := DetectLocalSiblingMesh(home, selfDir); got != nil {
		t.Fatalf("expected nil when no sibling identity exists, got %+v", got)
	}

	rdDir := filepath.Join(home, ".pebble-remote-desktop")
	if err := os.MkdirAll(rdDir, 0o700); err != nil {
		t.Fatalf("mkdir sibling dir: %v", err)
	}
	id, err := mesh.LoadOrCreateIdentity(rdDir)
	if err != nil {
		t.Fatalf("create sibling identity: %v", err)
	}

	got := DetectLocalSiblingMesh(home, selfDir)
	if got == nil {
		t.Fatalf("expected sibling mesh to be detected")
	}
	if got.AppName != "Pebble Remote Desktop" {
		t.Fatalf("unexpected AppName: %q", got.AppName)
	}
	if got.PeerIDShort != id.PeerID.ShortString() {
		t.Fatalf("expected PeerIDShort=%q, got %q", id.PeerID.ShortString(), got.PeerIDShort)
	}
}

func TestStartLinkLocalSiblingAdoptsIdentity(t *testing.T) {
	home := t.TempDir()
	selfDir := t.TempDir()

	rdDir := filepath.Join(home, ".pebble-remote-desktop")
	if err := os.MkdirAll(rdDir, 0o700); err != nil {
		t.Fatalf("mkdir sibling dir: %v", err)
	}
	siblingID, err := mesh.LoadOrCreateIdentity(rdDir)
	if err != nil {
		t.Fatalf("create sibling identity: %v", err)
	}

	h := New(selfDir, Hooks{})
	if err := h.startLinkLocalSiblingFromHome(home, "TestMac", ""); err != nil {
		t.Fatalf("startLinkLocalSiblingFromHome: %v", err)
	}

	adopted, err := mesh.LoadIdentity(mesh.IdentityPath(filepath.Join(selfDir, "state")))
	if err != nil {
		t.Fatalf("load adopted identity: %v", err)
	}
	if adopted.PeerID != siblingID.PeerID {
		t.Fatalf("expected adopted PeerID=%s, got %s", siblingID.PeerID, adopted.PeerID)
	}
}
