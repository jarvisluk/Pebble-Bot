//go:build linux

package desktop

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func createTestUnixSocket(t *testing.T, path string) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen unix %s: %v", path, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
}

func TestDetectLinuxNativeDisplayFromSockets(t *testing.T) {
	t.Run("detects native X0 socket even when X9 and X99 exist", func(t *testing.T) {
		x11Dir := t.TempDir()
		createTestUnixSocket(t, filepath.Join(x11Dir, "X0"))
		createTestUnixSocket(t, filepath.Join(x11Dir, "X9"))
		createTestUnixSocket(t, filepath.Join(x11Dir, "X99"))

		hasNative, srv := detectLinuxNativeDisplayFromSockets(x11Dir, t.TempDir())
		if !hasNative || srv != "x11" {
			t.Fatalf("got (%v, %q), want (true, \"x11\")", hasNative, srv)
		}
	})

	t.Run("ignores high-numbered headless Xvfb sockets", func(t *testing.T) {
		x11Dir := t.TempDir()
		createTestUnixSocket(t, filepath.Join(x11Dir, "X9"))
		createTestUnixSocket(t, filepath.Join(x11Dir, "X99"))

		hasNative, srv := detectLinuxNativeDisplayFromSockets(x11Dir, t.TempDir())
		if hasNative || srv != "none" {
			t.Fatalf("got (%v, %q), want (false, \"none\")", hasNative, srv)
		}
	})

	t.Run("detects native wayland socket and ignores lock files", func(t *testing.T) {
		runDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(runDir, "wayland-0.lock"), []byte("1"), 0o600); err != nil {
			t.Fatal(err)
		}
		hasNative, srv := detectLinuxNativeDisplayFromSockets(t.TempDir(), runDir)
		if hasNative || srv != "none" {
			t.Fatalf("lock file only: got (%v, %q), want (false, \"none\")", hasNative, srv)
		}

		createTestUnixSocket(t, filepath.Join(runDir, "wayland-0"))
		hasNative, srv = detectLinuxNativeDisplayFromSockets(t.TempDir(), runDir)
		if !hasNative || srv != "wayland" {
			t.Fatalf("with wayland-0 socket: got (%v, %q), want (true, \"wayland\")", hasNative, srv)
		}
	})
}
