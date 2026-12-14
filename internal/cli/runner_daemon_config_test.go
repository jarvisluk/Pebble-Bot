package cli

import (
	"os"
	"path/filepath"
	"testing"

	"bot-hub/internal/harness"
)

func TestResolveRunnerDaemonConfigFromRootCWD(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "bots.json")
	cfgJSON := `{
  "stateFile": "./state/sessions.json",
  "bots": [
    {"id": "slate", "name": "Slate", "workspace": "./workspaces/slate", "harness": "agy"}
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	gotStateDir, cfg := resolveRunnerDaemonConfig(string(filepath.Separator), stateDir, cfgPath)
	if gotStateDir != stateDir {
		t.Fatalf("stateDir = %q, want %q", gotStateDir, stateDir)
	}
	if cfg.ProjectRoot != root {
		t.Fatalf("ProjectRoot = %q, want %q", cfg.ProjectRoot, root)
	}
	wantStateFile := filepath.Join(stateDir, "sessions.json")
	if cfg.StateFile != wantStateFile {
		t.Fatalf("StateFile = %q, want %q", cfg.StateFile, wantStateFile)
	}
	wantWS := filepath.Join(root, "workspaces", "slate")
	if len(cfg.Bots) != 1 || cfg.Bots[0].Workspace != wantWS {
		t.Fatalf("bot workspace = %+v, want %q", cfg.Bots, wantWS)
	}

	reg := harness.NewDefaultRegistry(cfg)
	defer reg.Close()
	if _, err := reg.Get("agy"); err != nil {
		t.Fatalf("registry missing agy: %v", err)
	}
}

func TestResolveRunnerDaemonConfigExplicitStateDirOverridesMissingOrMismatchedConfig(t *testing.T) {
	root := t.TempDir()
	customState := filepath.Join(root, "custom-state")
	if err := os.MkdirAll(customState, 0o700); err != nil {
		t.Fatal(err)
	}

	gotStateDir, cfg := resolveRunnerDaemonConfig(string(filepath.Separator), customState, "")
	if gotStateDir != customState {
		t.Fatalf("stateDir = %q, want %q", gotStateDir, customState)
	}
	if gotDir := filepath.Dir(cfg.StateFile); gotDir != customState {
		t.Fatalf("filepath.Dir(StateFile) = %q, want %q", gotDir, customState)
	}
	if isFilesystemRoot(cfg.ProjectRoot) {
		t.Fatalf("ProjectRoot must not be filesystem root: %q", cfg.ProjectRoot)
	}
}

func TestLoadWithRunnerInfersProjectRootFromConfigPath(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "bots.json")
	cfgJSON := `{
  "stateFile": "./state/sessions.json",
  "bots": [
    {"id": "slate", "name": "Slate", "workspace": "./workspaces/slate", "harness": "agy"}
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	h, loadedPath, err := loadWithRunner(string(filepath.Separator), cfgPath, false)
	if err != nil {
		t.Fatalf("loadWithRunner: %v", err)
	}
	defer h.Close()

	if loadedPath != cfgPath {
		t.Fatalf("loadedPath = %q, want %q", loadedPath, cfgPath)
	}
	if h.Config().ProjectRoot != root {
		t.Fatalf("ProjectRoot = %q, want %q", h.Config().ProjectRoot, root)
	}
	if want := filepath.Join(root, "state", "sessions.json"); h.Config().StateFile != want {
		t.Fatalf("StateFile = %q, want %q", h.Config().StateFile, want)
	}
}
