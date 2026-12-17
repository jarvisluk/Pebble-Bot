package desktophost

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkHostSnapshot(b *testing.B) {
	dir := b.TempDir()
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "cluster-identity.json"), []byte(`{"hostId":"mac-mini-bench"}`), 0o600); err != nil {
		b.Fatal(err)
	}
	h := New(dir, Hooks{})
	h.mu.Lock()
	h.prefs.Mode = "local"
	h.prefs.DeviceName = "Mac Mini"
	h.mu.Unlock()
	_ = h.Snapshot()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = h.Snapshot()
	}
}

func TestHostSnapshotHostIDCacheInvalidatesOnChange(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	idPath := filepath.Join(stateDir, "cluster-identity.json")
	if err := os.WriteFile(idPath, []byte(`{"hostId":"host-alpha"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h := New(dir, Hooks{})
	h.mu.Lock()
	h.prefs.Mode = "local"
	h.prefs.DeviceName = "TestHost"
	h.mu.Unlock()
	if got := h.Snapshot().HostID; got != "host-alpha" {
		t.Fatalf("initial HostID got %q, want %q", got, "host-alpha")
	}
	if err := os.WriteFile(idPath, []byte(`{"hostId":"host-beta-updated"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(idPath, future, future)
	if got := h.Snapshot().HostID; got != "host-beta-updated" {
		t.Fatalf("updated HostID got %q, want %q", got, "host-beta-updated")
	}
	if err := os.Remove(idPath); err != nil {
		t.Fatal(err)
	}
	if got := h.Snapshot().HostID; got != "" {
		t.Fatalf("removed HostID got %q, want empty", got)
	}
}
