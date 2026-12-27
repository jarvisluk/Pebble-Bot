package runtimeenv

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceBinDirsAndPrependPath(t *testing.T) {
	wd := t.TempDir()
	venvBin := filepath.Join(wd, ".venv", "bin")
	if err := os.MkdirAll(venvBin, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(venvBin, "demo-tool-xyz")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	dirs := WorkspaceBinDirs(wd)
	if len(dirs) != 1 || dirs[0] != venvBin {
		t.Fatalf("expected [%s], got %v", venvBin, dirs)
	}
	if found, ok := LookPathWithWorkspace("demo-tool-xyz", wd); !ok || found != scriptPath {
		t.Fatalf("expected LookPathWithWorkspace to find %s, got %q (%v)", scriptPath, found, ok)
	}

	env := PrependPathEnv([]string{"FOO=1", "PATH=/usr/bin:/bin"}, dirs)
	var pathVal string
	for _, e := range env {
		if strings.HasPrefix(e, "PATH=") {
			pathVal = strings.TrimPrefix(e, "PATH=")
		}
	}
	if !strings.HasPrefix(pathVal, venvBin+string(os.PathListSeparator)) {
		t.Fatalf("expected PATH to start with %s, got %q", venvBin, pathVal)
	}
}

func TestBootstrapCachingFingerprintAndSecretRedaction(t *testing.T) {
	wd := t.TempDir()
	stateDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(wd, "requirements.txt"), []byte("requests==2.32.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := NewBootstrapManager(stateDir)
	req := BootstrapRequest{
		BotID:         "echo",
		Workdir:       wd,
		SetupCommand:  `echo "secret=$DEMO_TOKEN" && mkdir -p .venv/bin && printf '#!/bin/sh\necho hi\n' > .venv/bin/my-venv-bin && chmod +x .venv/bin/my-venv-bin`,
		ExtraEnv:      map[string]string{"DEMO_TOKEN": "sk-super-secret-999"},
		RedactSecrets: []string{"sk-super-secret-999"},
	}

	pfBefore := mgr.Preflight(PreflightRequest{
		BotID:        "echo",
		Workdir:      wd,
		RequiresBins: []string{"my-venv-bin"},
		SetupCommand: req.SetupCommand,
	})
	if pfBefore.Ready || !pfBefore.BootstrapPending || len(pfBefore.MissingBins) != 1 {
		t.Fatalf("expected preflight not ready before bootstrap, got %+v", pfBefore)
	}

	res1, err := mgr.EnsureReady(context.Background(), req)
	if err != nil {
		t.Fatalf("EnsureReady #1 failed: %v", err)
	}
	if !res1.Ran || res1.Cached {
		t.Fatalf("expected first run to execute, got %+v", res1)
	}
	if strings.Contains(res1.Output, "sk-super-secret-999") || !strings.Contains(res1.Output, "[REDACTED]") {
		t.Fatalf("expected secret redacted in bootstrap output, got %q", res1.Output)
	}

	pfAfter := mgr.Preflight(PreflightRequest{
		BotID:        "echo",
		Workdir:      wd,
		RequiresBins: []string{"my-venv-bin"},
		SetupCommand: req.SetupCommand,
	})
	if !pfAfter.Ready || pfAfter.BootstrapPending || len(pfAfter.MissingBins) != 0 {
		t.Fatalf("expected preflight ready after bootstrap, got %+v", pfAfter)
	}

	res2, err := mgr.EnsureReady(context.Background(), req)
	if err != nil {
		t.Fatalf("EnsureReady #2 failed: %v", err)
	}
	if res2.Ran || !res2.Cached {
		t.Fatalf("expected second run to hit cache, got %+v", res2)
	}

	if err := os.WriteFile(filepath.Join(wd, "requirements.txt"), []byte("requests==2.32.3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res3, err := mgr.EnsureReady(context.Background(), req)
	if err != nil {
		t.Fatalf("EnsureReady #3 after manifest change failed: %v", err)
	}
	if !res3.Ran || res3.Cached {
		t.Fatalf("expected manifest change to invalidate cache and re-run, got %+v", res3)
	}

	if err := os.RemoveAll(filepath.Join(wd, ".venv")); err != nil {
		t.Fatal(err)
	}
	if !mgr.IsPending("echo", wd, req.SetupCommand) {
		t.Fatalf("expected deleted .venv to mark bootstrap pending")
	}
}

func TestResolveAutoSetupCommand(t *testing.T) {
	wd := t.TempDir()
	if got := ResolveEffectiveSetupCommand(wd, "auto"); got != "" {
		t.Fatalf("expected empty auto command for empty dir, got %q", got)
	}
	if err := os.WriteFile(filepath.Join(wd, "package-lock.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveEffectiveSetupCommand(wd, "auto"); got != "npm ci" {
		t.Fatalf("expected npm ci, got %q", got)
	}
}

func TestBootstrapManagerEnsureReadyValidatesWorkdir(t *testing.T) {
	mgr := NewBootstrapManager(t.TempDir())
	missingDir := filepath.Join(t.TempDir(), "missing-workdir")
	if _, err := mgr.EnsureReady(context.Background(), BootstrapRequest{
		BotID:        "b1",
		Workdir:      missingDir,
		SetupCommand: "echo hi",
	}); err == nil || !strings.Contains(err.Error(), "not accessible") {
		t.Fatalf("expected EnsureReady to reject missing workdir, got %v", err)
	}
	filePath := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.EnsureReady(context.Background(), BootstrapRequest{
		BotID:        "b1",
		Workdir:      filePath,
		SetupCommand: "echo hi",
	}); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("expected EnsureReady to reject file workdir, got %v", err)
	}
}
