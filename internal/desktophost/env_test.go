package desktophost

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestShellEnvSetsDefaultIdleTimeoutAndSkipsExecutablePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ShellEnv is a no-op on Windows")
	}
	t.Setenv("SHELL", filepath.Join(t.TempDir(), "no-shell"))
	t.Setenv("PATH", os.Getenv("PATH"))
	t.Setenv("AGENT_BROWSER_IDLE_TIMEOUT_MS", "")
	if err := os.Unsetenv("AGENT_BROWSER_IDLE_TIMEOUT_MS"); err != nil {
		t.Fatalf("unset AGENT_BROWSER_IDLE_TIMEOUT_MS: %v", err)
	}
	t.Setenv("AGENT_BROWSER_EXECUTABLE_PATH", "")
	if err := os.Unsetenv("AGENT_BROWSER_EXECUTABLE_PATH"); err != nil {
		t.Fatalf("unset AGENT_BROWSER_EXECUTABLE_PATH: %v", err)
	}

	ShellEnv()

	if got := os.Getenv("AGENT_BROWSER_IDLE_TIMEOUT_MS"); got != "900000" {
		t.Fatalf("AGENT_BROWSER_IDLE_TIMEOUT_MS = %q, want %q", got, "900000")
	}
	if got, ok := os.LookupEnv("AGENT_BROWSER_EXECUTABLE_PATH"); ok || got != "" {
		t.Fatalf("AGENT_BROWSER_EXECUTABLE_PATH unexpectedly set: ok=%v val=%q", ok, got)
	}
}

func TestShellEnvPreservesExistingIdleTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ShellEnv is a no-op on Windows")
	}
	for _, want := range []string{"0", "300000"} {
		t.Run("timeout_"+want, func(t *testing.T) {
			t.Setenv("SHELL", filepath.Join(t.TempDir(), "no-shell"))
			t.Setenv("PATH", os.Getenv("PATH"))
			t.Setenv("AGENT_BROWSER_IDLE_TIMEOUT_MS", want)
			t.Setenv("AGENT_BROWSER_EXECUTABLE_PATH", "")
			if err := os.Unsetenv("AGENT_BROWSER_EXECUTABLE_PATH"); err != nil {
				t.Fatalf("unset AGENT_BROWSER_EXECUTABLE_PATH: %v", err)
			}

			ShellEnv()

			if got := os.Getenv("AGENT_BROWSER_IDLE_TIMEOUT_MS"); got != want {
				t.Fatalf("AGENT_BROWSER_IDLE_TIMEOUT_MS = %q, want %q", got, want)
			}
			if got, ok := os.LookupEnv("AGENT_BROWSER_EXECUTABLE_PATH"); ok || got != "" {
				t.Fatalf("AGENT_BROWSER_EXECUTABLE_PATH unexpectedly set: ok=%v val=%q", ok, got)
			}
		})
	}
}

func TestResolveDefaultDataDirIgnoresZeroByteHubDB(t *testing.T) {
	base := t.TempDir()
	pebbleDir := filepath.Join(base, "pebble")
	legacyDir := filepath.Join(base, "bot-hub")

	if err := os.MkdirAll(filepath.Join(pebbleDir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pebbleDir, "state", "hub.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(legacyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "desktop.json"), []byte(`{"mode":"local"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	got := resolveDefaultDataDir(base)
	if got != legacyDir {
		t.Fatalf("resolveDefaultDataDir(%q) = %q, want legacy initialized dir %q", base, got, legacyDir)
	}
}

func TestResolveDefaultDataDirPrefersActiveLegacyOverStubPebble(t *testing.T) {
	base := t.TempDir()
	pebbleDir := filepath.Join(base, "pebble")
	legacyDir := filepath.Join(base, "bot-hub")

	// Simulate Mac Mini split-dir state: Pebble/ has a stub desktop.json,
	// stale mesh-identity.json, and 0-byte hub.db, while legacy bot-hub/ has
	// the real active hub.db (>4KB) and config/bots.json.
	if err := os.MkdirAll(filepath.Join(pebbleDir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pebbleDir, "desktop.json"), []byte(`{"mode":"local"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pebbleDir, "state", "hub.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pebbleDir, "state", "mesh-identity.json"), []byte(`{"peerId":"stale"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(legacyDir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(legacyDir, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "state", "hub.db"), make([]byte, 8192), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "config", "bots.json"), []byte(`{"bots":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := resolveDefaultDataDir(base); got != legacyDir {
		t.Fatalf("resolveDefaultDataDir(%q) = %q, want active legacy dir %q", base, got, legacyDir)
	}
}

func TestResolveDefaultDataDirPrefersActivePebbleOverStaleLegacy(t *testing.T) {
	base := t.TempDir()
	pebbleDir := filepath.Join(base, "pebble")
	legacyDir := filepath.Join(base, "bot-hub")

	if err := os.MkdirAll(filepath.Join(pebbleDir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pebbleDir, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pebbleDir, "state", "hub.db"), make([]byte, 8192), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pebbleDir, "config", "bots.json"), []byte(`{"bots":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(legacyDir, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "config", "bots.json"), []byte(`{"bots":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := resolveDefaultDataDir(base); got != pebbleDir {
		t.Fatalf("resolveDefaultDataDir(%q) = %q, want active pebble dir %q", base, got, pebbleDir)
	}
}
