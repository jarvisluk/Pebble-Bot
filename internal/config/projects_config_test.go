package config

import (
	"bot-hub/internal/project"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProjectsLoadValidateAndEnvRefPreservation(t *testing.T) {
	t.Setenv("TEST_EXT_RELAY_URL", "https://git.example.com/team/relay.git")
	t.Setenv("TEST_UPSTREAM_URL", "https://github.com/org/demo.git")
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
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
	tbMust(t, os.WriteFile(cfgPath, []byte(rawJSON), 0o600))
	cfg, _, err := Load(root, cfgPath)
	tbFailIf(t, err != nil, "Load failed: %v", err)
	tbLazyF(t, len(cfg.Projects) != 1, "expected 1 project, got %d", func() []any { return []any{len(cfg.Projects)} })
	p := cfg.Projects[0]
	tbFailIf(t, p.Relay.URL != "https://git.example.com/team/relay.git", "expected expanded relay URL in memory, got %q", p.Relay.URL)
	tbFailIf(t, p.Upstream == nil || p.Upstream.URL != "https://github.com/org/demo.git", "expected expanded upstream URL in memory, got %+v", p.Upstream)
	tbFailIf(t, cfg.Node == nil || len(cfg.Node.Workspaces) != 1, "expected 1 node workspace, got %+v", cfg.Node)
	ws := cfg.Node.Workspaces[0]
	tbFailIf(t, ws.ProjectID != "demo-app" || !ws.IsSyncEnabled() || ws.AutoFastForward != "non_current", "unexpected workspace metadata: %+v", ws)
	tbFailIf(t, ws.UpstreamURL != "https://github.com/org/demo.git", "expected expanded workspace upstreamUrl, got %q", ws.UpstreamURL)
	if err := UpdateRaw(cfg, func(raw *HubConfig) error {
		raw.Projects[0].Description = "Updated description"
		return nil
	}); err != nil {
		t.Fatalf("UpdateRaw failed: %v", err)
	}
	onDiskBytes := tbVal(os.ReadFile(cfgPath))(t)
	onDisk := string(onDiskBytes)
	tbFailIf(t, !strings.Contains(onDisk, "${TEST_EXT_RELAY_URL}"), "expected ${TEST_EXT_RELAY_URL} preserved on disk, got:\n%s", onDisk)
	tbFailIf(t, !strings.Contains(onDisk, "${TEST_UPSTREAM_URL}"), "expected ${TEST_UPSTREAM_URL} preserved on disk, got:\n%s", onDisk)
	tbFailIf(t, strings.Contains(onDisk, "git.example.com"), "expanded relay URL leaked to bots.json:\n%s", onDisk)
}
func TestValidateProjectsAndPortableSync(t *testing.T) {
	tbFailNowIf(t, ValidateProjectConfig(project.ProjectConfig{ID: "bad-ext", Relay: project.RelayConfig{Mode: project.RelayModeExternal}}) == nil, "expected error for external relay without URL")
	tbFailNowIf(t, ValidateProjectConfig(project.ProjectConfig{ID: "bad-cred", Relay: project.RelayConfig{Mode: project.RelayModeExternal, URL: "https://user:secret@git.example.com/repo.git"}}) == nil, "expected error for embedded HTTP credentials in relay URL")
	tbFailNowIf(t, ValidateProjects([]project.ProjectConfig{{ID: "dup"}, {ID: "dup"}}) == nil, "expected duplicate project ID validation error")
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
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	sourceCfg := &HubConfig{Projects: []project.ProjectConfig{{ID: "proj-a", Name: "Proj A Remote", Description: "Synced description", Relay: project.RelayConfig{Mode: project.RelayModeExternal, URL: "https://git.remote.example.com/a.git", RefNamespace: project.DefaultRefNamespace, CredEnvVar: "RELAY_TOKEN"}, Upstream: &project.UpstreamConfig{URL: "https://github.com/org/proj-a.git", CredEnvVar: "GITHUB_TOKEN"}}, {ID: "proj-local-only", Name: "Local Path Project", Relay: project.RelayConfig{Mode: project.RelayModeExternal, URL: "/tmp/local-bare.git"}, Upstream: &project.UpstreamConfig{URL: "file:///Users/alice/upstream.git"}}}, Bots: []BotConfig{{ID: "a", Name: "A"}}}
	bundle := ExportPortable(sourceCfg, "host-1")
	tbLazyF(t, len(bundle.Projects) != 2, "expected 2 exported projects, got %d", func() []any { return []any{len(bundle.Projects)} })
	tbFailIf(t, bundle.Projects[1].Relay.URL != "" || bundle.Projects[1].Relay.Mode != project.RelayModeHubMirror, "expected machine-local relay path stripped, got %+v", bundle.Projects[1].Relay)
	tbFailIf(t, bundle.Projects[1].Upstream != nil, "expected file:// upstream stripped, got %+v", bundle.Projects[1].Upstream)
	t.Setenv("LOCAL_RELAY", "https://local.relay.example.com/a.git")
	t.Setenv("LOCAL_UPSTREAM", "https://github.com/local/proj-a.git")
	targetCfg, _, err := Load(root, cfgPath)
	tbFailIf(t, err != nil, "Load target failed: %v", err)
	changed, _, _, err := ApplyPortable(targetCfg, bundle)
	tbFailIf(t, err != nil, "ApplyPortable failed: %v", err)
	tbFailNowIf(t, !changed, "expected ApplyPortable to report changed=true")
	tbLazyF(t, len(targetCfg.Projects) != 2, "expected 2 merged projects, got %d", func() []any { return []any{len(targetCfg.Projects)} })
	diskRaw := tbVal(os.ReadFile(cfgPath))(t)
	diskStr := string(diskRaw)
	tbFailIf(t, !strings.Contains(diskStr, "${LOCAL_RELAY}") || !strings.Contains(diskStr, "${LOCAL_UPSTREAM}"), "expected local ${VAR} refs strictly preserved on disk after ApplyPortable:\n%s", diskStr)
	tbFailIf(t, !strings.Contains(diskStr, "Synced description"), "expected portable description merged to disk:\n%s", diskStr)
}
func TestBotAllowedProjectsNormalizeValidateAndCanAccess(t *testing.T) {
	unrestricted := BotConfig{ID: "open"}
	tbFailNowIf(t, !unrestricted.CanAccessProject("alpha") || !unrestricted.CanAccessProject(""), "expected empty AllowedProjects to be unrestricted")
	blankOnly := BotConfig{ID: "blank", AllowedProjects: []string{"  ", ""}}
	tbFailNowIf(t, !blankOnly.CanAccessProject("alpha"), "expected blank-only AllowedProjects to be treated as unrestricted")
	if norm, err := NormalizeAllowedProjects([]string{" ", ""}); err != nil || norm != nil {
		t.Fatalf("NormalizeAllowedProjects(blank) = (%v, %v), want (nil, nil)", norm, err)
	}
	norm, err := NormalizeAllowedProjects([]string{" alpha ", "beta", "alpha", "", "  Proj_1  "})
	tbFailIf(t, err != nil, "NormalizeAllowedProjects failed: %v", err)
	want := []string{"alpha", "beta", "Proj_1"}
	tbFailIf(t, !slices.Equal(norm, want), "NormalizeAllowedProjects = %v, want %v", norm, want)
	restricted := BotConfig{ID: "qa", AllowedProjects: []string{" alpha ", "Proj_1"}}
	tbFailNowIf(t, !restricted.CanAccessProject("alpha") || !restricted.CanAccessProject(" alpha ") || !restricted.CanAccessProject("Proj_1"), "expected listed project IDs to be permitted")
	tbFailNowIf(t, restricted.CanAccessProject("beta") || restricted.CanAccessProject(""), "expected unlisted or empty project ID to be denied")
	for _, bad := range [][]string{{"../escape"}, {"bad id"}, {"repo.git"}, {".hidden"}, {"alpha", "bad/slash"}} {
		if _, err := NormalizeAllowedProjects(bad); err == nil {
			t.Fatalf("expected NormalizeAllowedProjects(%v) to fail", bad)
		}
	}
	root := t.TempDir()
	cfgDir := filepath.Join(root, "config")
	tbMust(t, os.MkdirAll(cfgDir, 0o755))
	cfgPath := filepath.Join(cfgDir, "bots.json")
	raw := `{
  "bots": [
    {
      "id": "qa",
      "name": "QA",
      "workspace": "./workspaces/qa",
      "allowedProjects": ["demo-app", "mobile-app"]
    }
  ]
}`
	tbMust(t, os.WriteFile(cfgPath, []byte(raw), 0o600))
	cfg, _ := tbVal2(Load(root, cfgPath))(t, "Load failed: %v")
	tbLazyF(t, !slices.Equal(cfg.Bots[0].AllowedProjects, []string{"demo-app", "mobile-app"}), "loaded AllowedProjects = %v", func() []any { return []any{cfg.Bots[0].AllowedProjects} })
	tbLazyF(t, !cfg.Bots[0].CanAccessProject("demo-app") || cfg.Bots[0].CanAccessProject("other"), "unexpected CanAccessProject result on loaded bot: %+v", func() []any { return []any{cfg.Bots[0]} })
}
