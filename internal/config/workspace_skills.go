package config

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
)

const PebbleSetupSkillName, PebbleRippleSkillName = "pebble-setup", "pebble-ripple"

//go:embed skills/pebble-setup/SKILL.md
var pebbleSetupSkillMD string

//go:embed skills/pebble-ripple/SKILL.md
var pebbleRippleSkillMD string

var (
	pebbleSetupSkillText  = strings.ReplaceAll(pebbleSetupSkillMD, "\r\n", "\n")
	pebbleRippleSkillText = strings.ReplaceAll(pebbleRippleSkillMD, "\r\n", "\n")
)

func PebbleSetupSkillText() string  { return pebbleSetupSkillText }
func PebbleRippleSkillText() string { return pebbleRippleSkillText }
func writeSkillFileIfChanged(target, content string) error {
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
func EnsureClaudeWorkspaceSkill(workspace string) error {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return nil
	}
	if err := writeSkillFileIfChanged(filepath.Join(ws, ".claude", "skills", PebbleSetupSkillName, "SKILL.md"), PebbleSetupSkillText()); err != nil {
		return err
	}
	return writeSkillFileIfChanged(filepath.Join(ws, ".claude", "skills", PebbleRippleSkillName, "SKILL.md"), PebbleRippleSkillText())
}
func EnsureWorkspaceSkill(bot *BotConfig) error {
	if bot == nil || strings.TrimSpace(bot.Workspace) == "" {
		return nil
	}
	if err := writeSkillFileIfChanged(filepath.Join(bot.Workspace, ".agents", "skills", PebbleSetupSkillName, "SKILL.md"), PebbleSetupSkillText()); err != nil {
		return err
	}
	if err := writeSkillFileIfChanged(filepath.Join(bot.Workspace, ".agents", "skills", PebbleRippleSkillName, "SKILL.md"), PebbleRippleSkillText()); err != nil {
		return err
	}
	if bot.Harness == "claude" {
		if err := EnsureClaudeWorkspaceSkill(bot.Workspace); err != nil {
			return err
		}
	}
	return nil
}
