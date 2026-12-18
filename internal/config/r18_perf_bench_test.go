package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeSkillFileIfChangedBaseline(target, content string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if cur, err := os.ReadFile(target); err == nil && string(cur) == content {
		return nil
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func TestR18WriteSkillFileIfChangedCacheInvalidation(t *testing.T) {
	ws := t.TempDir()
	bot := &BotConfig{Workspace: ws, Harness: "claude"}
	if err := EnsureWorkspaceSkill(bot); err != nil {
		t.Fatalf("first EnsureWorkspaceSkill: %v", err)
	}
	// Second call hits stat-verified cache.
	if err := EnsureWorkspaceSkill(bot); err != nil {
		t.Fatalf("second EnsureWorkspaceSkill: %v", err)
	}
	// External edit must be detected and restored.
	target := filepath.Join(ws, ".agents", "skills", PebbleSetupSkillName, "SKILL.md")
	if err := os.WriteFile(target, []byte("corrupted"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureWorkspaceSkill(bot); err != nil {
		t.Fatalf("EnsureWorkspaceSkill after external edit: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != PebbleSetupSkillText() {
		t.Fatalf("expected skill content restored after external edit")
	}
	// External deletion must also be restored.
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := EnsureWorkspaceSkill(bot); err != nil {
		t.Fatalf("EnsureWorkspaceSkill after delete: %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("expected deleted skill file recreated: %v", err)
	}
}

func BenchmarkR18_EnsureWorkspaceSkill_Before(b *testing.B) {
	ws := b.TempDir()
	setupPath := filepath.Join(ws, ".agents", "skills", PebbleSetupSkillName, "SKILL.md")
	ripplePath := filepath.Join(ws, ".agents", "skills", PebbleRippleSkillName, "SKILL.md")
	_ = writeSkillFileIfChangedBaseline(setupPath, PebbleSetupSkillText())
	_ = writeSkillFileIfChangedBaseline(ripplePath, PebbleRippleSkillText())
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = writeSkillFileIfChangedBaseline(setupPath, PebbleSetupSkillText())
		_ = writeSkillFileIfChangedBaseline(ripplePath, PebbleRippleSkillText())
	}
}

func BenchmarkR18_EnsureWorkspaceSkill_After(b *testing.B) {
	ws := b.TempDir()
	bot := &BotConfig{Workspace: ws}
	if err := EnsureWorkspaceSkill(bot); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := EnsureWorkspaceSkill(bot); err != nil {
			b.Fatal(err)
		}
	}
}
