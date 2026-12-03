package config

import (
	"bot-hub/internal/project"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectsLoadValidateAndEnvRefPreservation(t *testing.T) {
	t.Setenv("TEST_EXT_RELAY_URL", "https://git.example.com/team/relay.git")
	t.Setenv("TEST_UPSTREAM_URL", "https://github.com/org/demo.git")

	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "bots.json")
	rawJSON := `{
  "node": {
    "enabled": true,
    "id": "mac-dev",
    "workspaces": [
      {
        "id": "ws-demo",
        "name": "demo",
        "path": "./repos/demo",
        "isGit": true,
        "defaultBranch": "main",
        "projectId": "demo-app",
        "syncEnabled": true,
        "autoFastForward": "non_current",
        "shadowWip": false,
        "rootCommit": "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678",
        "canonicalOrigin": "github.com/org/demo",
        "upstreamUrl": "${TEST_UPSTREAM_URL}"
      }
    ]
  },
  "projects": [
    {
      "id": "demo-app",
      "name": "Demo App",
      "defaultBranch": "main",
      "rootCommit": "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678",
      "relay": {
        "mode": "external",
        "url": "${TEST_EXT_RELAY_URL}",
        "refNamespace": "refs/heads/pebble",
        "credEnvVar": "GITEA_TOKEN"
      },
      "upstream": {
        "url": "${TEST_UPSTREAM_URL}",
        "mirrorFetch": true,
        "intervalSec": 120,
        "credEnvVar": "GITHUB_TOKEN"
      },
      "sync": {
        "autoPush": true,
        "autoFetch": true,
        "intervalSec": 45,
        "autoFastForward": "non_current"
      }
    }
  ],
  "bots": [
    {
      "id": "assistant",
      "name": "Assistant",
      "workspace": "./workspaces/assistant"
    }
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(rawJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, _, err := Load(root, cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(cfg.Projects) != 1 {
		t.Fatalf("expected 1 project, got %d", len(cfg.Projects))
	}
	p := cfg.Projects[0]
	if p.Relay.URL != "https://git.example.com/team/relay.git" {
		t.Fatalf("expected expanded relay URL in memory, got %q", p.Relay.URL)
	}
	if p.Upstream == nil || p.Upstream.URL != "https://github.com/org/demo.git" {
		t.Fatalf("expected expanded upstream URL in memory, got %+v", p.Upstream)
	}
	if cfg.Node == nil || len(cfg.Node.Workspaces) != 1 {
		t.Fatalf("expected 1 node workspace, got %+v", cfg.Node)
	}
	ws := cfg.Node.Workspaces[0]
	if ws.ProjectID != "demo-app" || !ws.IsSyncEnabled() || ws.AutoFastForward != "non_current" {
		t.Fatalf("unexpected workspace metadata: %+v", ws)
	}
	if ws.UpstreamURL != "https://github.com/org/demo.git" {
		t.Fatalf("expected expanded workspace upstreamUrl, got %q", ws.UpstreamURL)
	}

	// Update via UpdateRaw must preserve ${VAR} refs on disk.
	if err := UpdateRaw(cfg, func(raw *HubConfig) error {
		raw.Projects[0].Description = "Updated description"
		return nil
	}); err != nil {
		t.Fatalf("UpdateRaw failed: %v", err)
	}
	onDiskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	onDisk := string(onDiskBytes)
	if !strings.Contains(onDisk, "${TEST_EXT_RELAY_URL}") {
		t.Fatalf("expected ${TEST_EXT_RELAY_URL} preserved on disk, got:\n%s", onDisk)
	}
	if !strings.Contains(onDisk, "${TEST_UPSTREAM_URL}") {
		t.Fatalf("expected ${TEST_UPSTREAM_URL} preserved on disk, got:\n%s", onDisk)
	}
	if strings.Contains(onDisk, "git.example.com") {
		t.Fatalf("expanded relay URL leaked to bots.json:\n%s", onDisk)
	}
}

func TestValidateProjectsAndPortableSync(t *testing.T) {
	// Reject invalid configs.
	if err := ValidateProjectConfig(project.ProjectConfig{
		ID:    "bad-ext",
		Relay: project.RelayConfig{Mode: project.RelayModeExternal},
	}); err == nil {
		t.Fatal("expected error for external relay without URL")
	}
	if err := ValidateProjectConfig(project.ProjectConfig{
		ID:    "bad-cred",
		Relay: project.RelayConfig{Mode: project.RelayModeExternal, URL: "https://user:secret@git.example.com/repo.git"},
	}); err == nil {
		t.Fatal("expected error for embedded HTTP credentials in relay URL")
	}
	if err := ValidateProjects([]project.ProjectConfig{
		{ID: "dup"},
		{ID: "dup"},
	}); err == nil {
		t.Fatal("expected duplicate project ID validation error")
	}

	// Portable export strips local file paths, preserves env var names and HTTPS URLs.
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	_ = os.MkdirAll(cfgDir, 0o755)
	cfgPath := filepath.Join(cfgDir, "bots.json")
	raw := `{
  "projects": [
    {
      "id": "proj-a",
      "name": "Proj A Local",
      "relay": {
        "mode": "external",
        "url": "${LOCAL_RELAY}",
        "refNamespace": "refs/nodes",
        "credEnvVar": "RELAY_TOKEN"
      },
      "upstream": {
        "url": "${LOCAL_UPSTREAM}",
        "credEnvVar": "GITHUB_TOKEN"
      }
    }
  ],
  "bots": [
    { "id": "a", "name": "A", "workspace": "./workspaces/a" }
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	sourceCfg := &HubConfig{
		Projects: []project.ProjectConfig{
			{
				ID:          "proj-a",
				Name:        "Proj A Remote",
				Description: "Synced description",
				Relay: project.RelayConfig{
					Mode:         project.RelayModeExternal,
					URL:          "https://git.remote.example.com/a.git",
					RefNamespace: project.DefaultRefNamespace,
					CredEnvVar:   "RELAY_TOKEN",
				},
				Upstream: &project.UpstreamConfig{
					URL:        "https://github.com/org/proj-a.git",
					CredEnvVar: "GITHUB_TOKEN",
				},
			},
			{
				ID:   "proj-local-only",
				Name: "Local Path Project",
				Relay: project.RelayConfig{
					Mode: project.RelayModeExternal,
					URL:  "/tmp/local-bare.git",
				},
				Upstream: &project.UpstreamConfig{
					URL: "file:///Users/alice/upstream.git",
				},
			},
		},
		Bots: []BotConfig{{ID: "a", Name: "A"}},
	}

	bundle := ExportPortable(sourceCfg, "host-1")
	if len(bundle.Projects) != 2 {
		t.Fatalf("expected 2 exported projects, got %d", len(bundle.Projects))
	}
	// Machine-local paths must be stripped from portable export.
	if bundle.Projects[1].Relay.URL != "" || bundle.Projects[1].Relay.Mode != project.RelayModeHubMirror {
		t.Fatalf("expected machine-local relay path stripped, got %+v", bundle.Projects[1].Relay)
	}
	if bundle.Projects[1].Upstream != nil {
		t.Fatalf("expected file:// upstream stripped, got %+v", bundle.Projects[1].Upstream)
	}

	// ApplyPortable onto targetCfg must merge by ID while strictly preserving local ${VAR} refs on disk.
	t.Setenv("LOCAL_RELAY", "https://local.relay.example.com/a.git")
	t.Setenv("LOCAL_UPSTREAM", "https://github.com/local/proj-a.git")
	targetCfg, _, err := Load(root, cfgPath)
	if err != nil {
		t.Fatalf("Load target failed: %v", err)
	}
	changed, _, _, err := ApplyPortable(targetCfg, bundle)
	if err != nil {
		t.Fatalf("ApplyPortable failed: %v", err)
	}
	if !changed {
		t.Fatal("expected ApplyPortable to report changed=true")
	}
	if len(targetCfg.Projects) != 2 {
		t.Fatalf("expected 2 merged projects, got %d", len(targetCfg.Projects))
	}
	diskRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	diskStr := string(diskRaw)
	if !strings.Contains(diskStr, "${LOCAL_RELAY}") || !strings.Contains(diskStr, "${LOCAL_UPSTREAM}") {
		t.Fatalf("expected local ${VAR} refs strictly preserved on disk after ApplyPortable:\n%s", diskStr)
	}
	if !strings.Contains(diskStr, "Synced description") {
		t.Fatalf("expected portable description merged to disk:\n%s", diskStr)
	}
}
