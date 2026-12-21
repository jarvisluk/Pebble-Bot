package archcheck

import (
	"bot-hub/internal/config"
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
