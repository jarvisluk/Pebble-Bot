package cli

import (
	"bot-hub/internal/harness"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveRunnerDaemonConfigFromRootCWD(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfgDir, stateDir := filepath.Join(root, "config"), filepath.Join(root, "state")
	tbMust(t, os.MkdirAll(cfgDir, 0o700))
	tbMust(t, os.MkdirAll(stateDir, 0o700))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	cfgJSON := `{
  "stateFile": "./state/sessions.json",
  "bots": [
    {"id": "slate", "name": "Slate", "workspace": "./workspaces/slate", "harness": "agy"}
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(cfgJSON), 0o600))
	gotStateDir, cfg := resolveRunnerDaemonConfig(string(filepath.Separator), stateDir, cfgPath)
	tbFailIf(t, gotStateDir != stateDir, "stateDir = %q, want %q", gotStateDir, stateDir)
	tbFailIf(t, cfg.ProjectRoot != root, "ProjectRoot = %q, want %q", cfg.ProjectRoot, root)
	wantStateFile := filepath.Join(stateDir, "sessions.json")
	tbFailIf(t, cfg.StateFile != wantStateFile, "StateFile = %q, want %q", cfg.StateFile, wantStateFile)
	if wantWS := filepath.Join(root, "workspaces", "slate"); len(cfg.Bots) != 1 || cfg.Bots[0].Workspace != wantWS {
		t.Fatalf("bot workspace = %+v, want %q", cfg.Bots, wantWS)
	}
	reg := harness.NewDefaultRegistry(cfg)
	defer reg.Close()
	tbMustf(t, tbDrop1(reg.Get("agy")), "registry missing agy: %v")
}
func TestResolveRunnerDaemonConfigExplicitStateDirOverridesMissingOrMismatchedConfig(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	customState := filepath.Join(root, "custom-state")
	tbMust(t, os.MkdirAll(customState, 0o700))
	gotStateDir, cfg := resolveRunnerDaemonConfig(string(filepath.Separator), customState, "")
	tbFailIf(t, gotStateDir != customState, "stateDir = %q, want %q", gotStateDir, customState)
	if gotDir := filepath.Dir(cfg.StateFile); gotDir != customState {
		t.Fatalf("filepath.Dir(StateFile) = %q, want %q", gotDir, customState)
	}
	if isFilesystemRoot(cfg.ProjectRoot) {
		t.Fatalf("ProjectRoot must not be filesystem root: %q", cfg.ProjectRoot)
	}
}
func TestLoadWithRunnerInfersProjectRootFromConfigPath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o700))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	cfgJSON := `{
  "stateFile": "./state/sessions.json",
  "bots": [
    {"id": "slate", "name": "Slate", "workspace": "./workspaces/slate", "harness": "agy"}
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(cfgJSON), 0o600))
	h, loadedPath := tbVal2(loadWithRunner(context.Background(), string(filepath.Separator), cfgPath, false))(t, "loadWithRunner: %v")
	defer h.Close()
	tbFailIf(t, loadedPath != cfgPath, "loadedPath = %q, want %q", loadedPath, cfgPath)
	if h.Config().ProjectRoot != root {
		t.Fatalf("ProjectRoot = %q, want %q", h.Config().ProjectRoot, root)
	}
	if want := filepath.Join(root, "state", "sessions.json"); h.Config().StateFile != want {
		t.Fatalf("StateFile = %q, want %q", h.Config().StateFile, want)
	}
}
