package archcheck

import (
	"bot-hub/internal/config"
	"bot-hub/internal/syncer"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestSkillMirrorParityAndDistilledIndexBudget(t *testing.T) {
	// 1. Validate distilled offline skill index budget & schema (<=160 chars/entry, <=2500 tok total).
	index := config.DistilledSkillIndex()
	if len(index) < 2 {
		t.Fatalf("expected at least 2 distilled skills, got %d", len(index))
	}
	if err := config.ValidateSkillIndex(index); err != nil {
		t.Fatalf("ValidateSkillIndex failed: %v", err)
	}
	for _, entry := range index {
		if entry.CharCount() > config.SkillIndexMaxEntryChars {
			t.Fatalf("skill %q exceeds %d chars: %d", entry.Name, config.SkillIndexMaxEntryChars, entry.CharCount())
		}
		if entry.SHA256 == "" {
			t.Fatalf("skill %q missing SHA256 digest", entry.Name)
		}
	}

	// 2. Verify .agents/skills and .claude/skills mirror parity against embedded source.
	ws := t.TempDir()
	bot := &config.BotConfig{ID: "parity-bot", Workspace: ws, Harness: "claude"}
	if err := config.EnsureWorkspaceSkill(bot); err != nil {
		t.Fatalf("EnsureWorkspaceSkill failed: %v", err)
	}
	wantFiles := map[string]string{
		config.PebbleSetupSkillName:  config.PebbleSetupSkillText(),
		config.PebbleRippleSkillName: config.PebbleRippleSkillText(),
	}
	for skillName, want := range wantFiles {
		for _, mirror := range []string{".agents", ".claude"} {
			p := filepath.Join(ws, mirror, "skills", skillName, "SKILL.md")
			got, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("missing mirrored skill %s: %v", p, err)
			}
			if string(got) != want {
				t.Fatalf("skill mirror drift detected at %s (got %d bytes, want %d bytes)", p, len(got), len(want))
			}
		}
	}

	// 3. Verify agents/_core/guardrails.md exists and stays lean (<=2048 bytes).
	root := repoRoot(t)
	guardrailsPath := filepath.Join(root, "agents", "_core", "guardrails.md")
	info, err := os.Stat(guardrailsPath)
	if err != nil {
		t.Fatalf("missing agents/_core/guardrails.md: %v", err)
	}
	if info.Size() == 0 || info.Size() > 2048 {
		t.Fatalf("agents/_core/guardrails.md size=%d out of range (1..2048 bytes)", info.Size())
	}
}

func TestAutoMaterializedWorkspaceFilesExcludedFromSync(t *testing.T) {
	projectRoot := t.TempDir()
	sharedDir := filepath.Join(projectRoot, "workspaces", "_shared")
	botWS := filepath.Join(projectRoot, "workspaces", "amber")
	cfg := &config.HubConfig{
		ProjectRoot: projectRoot,
		SharedDir:   sharedDir,
		HTTP:        config.HTTPConfig{Host: "127.0.0.1", Port: 3789},
	}
	bot := &config.BotConfig{
		ID:        "amber",
		Name:      "Amber",
		Workspace: botWS,
		Harness:   "claude",
	}
	if err := config.EnsureWorkspace(bot, cfg, ""); err != nil {
		t.Fatalf("EnsureWorkspace failed: %v", err)
	}
	// Simulate harness-materialized local rule mirrors & CLAUDE.md.
	for _, extra := range []string{
		"workspaces/amber/CLAUDE.md",
		"workspaces/amber/.agents/rules/pebble.md",
		"workspaces/amber/.agents/rules/bot-hub.md",
		"workspaces/amber/.agents/rules/user-prefs.md",
		"workspaces/amber/.agents/mcp_config.json",
		"workspaces/amber/.pi/mcp.json",
	} {
		abs := filepath.Join(projectRoot, filepath.FromSlash(extra))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatalf("MkdirAll %s: %v", extra, err)
		}
		if err := os.WriteFile(abs, []byte("managed"), 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", extra, err)
		}
	}

	secretOrConfigPaths := map[string]bool{
		"workspaces/amber/.pebble/context.json":    true,
		"workspaces/amber/opencode.json":           true,
		"workspaces/amber/.agents/mcp_config.json": true,
		"workspaces/amber/.pi/mcp.json":            true,
	}

	var checked int
	err := filepath.WalkDir(filepath.Join(projectRoot, "workspaces"), func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.Type()&os.ModeSymlink != 0 || d.IsDir() {
			return nil
		}
		rel, rErr := filepath.Rel(projectRoot, p)
		if rErr != nil {
			return rErr
		}
		rel = filepath.ToSlash(rel)
		if rel == "workspaces/amber/AGENTS.md" {
			// AGENTS.md is intentionally user-editable and synced across hosts.
			if !syncer.ShouldSyncPath(rel) {
				t.Errorf("expected %s to remain syncable", rel)
			}
			return nil
		}
		checked++
		if syncer.ShouldSyncPath(rel) {
			t.Errorf("auto-materialized workspace file %q leaked into syncer.ShouldSyncPath (must be excluded to prevent rolling-upgrade conflicts)", rel)
		}
		if secretOrConfigPaths[rel] {
			if syncer.IsPebbleManagedWorkspacePath(rel) {
				t.Errorf("secret/config path %q must NOT be classified as harmless managed workspace path", rel)
			}
		} else {
			if !syncer.IsPebbleManagedWorkspacePath(rel) {
				t.Errorf("expected auto-materialized doc/skill/rule %q to match syncer.IsPebbleManagedWorkspacePath", rel)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir workspaces: %v", err)
	}
	if checked < 10 {
		t.Fatalf("expected at least 10 auto-materialized workspace files checked, got %d", checked)
	}

	// User-authored custom skills and rules must remain syncable.
	for _, userPath := range []string{
		"workspaces/amber/.agents/skills/my-custom-skill/SKILL.md",
		"workspaces/amber/.agents/skills/my-custom-skill/references/guide.md",
		"workspaces/amber/.claude/skills/my-custom-skill/SKILL.md",
		"workspaces/amber/.agents/rules/my-custom-rule.md",
		"workspaces/_shared/USER.md",
	} {
		if !syncer.ShouldSyncPath(userPath) {
			t.Errorf("user-authored path %q must remain syncable", userPath)
		}
		if syncer.IsPebbleManagedWorkspacePath(userPath) {
			t.Errorf("user-authored path %q must NOT be treated as Pebble-managed", userPath)
		}
	}
}
