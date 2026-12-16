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
