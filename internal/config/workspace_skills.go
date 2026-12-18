package config

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

type skillFileCacheEntry struct {
	size      int64
	mtimeNano int64
	content   string
}

var skillFileCache sync.Map // map[string]skillFileCacheEntry

func PebbleSetupSkillText() string  { return pebbleSetupSkillText }
func PebbleRippleSkillText() string { return pebbleRippleSkillText }
func writeSkillFileIfChanged(target, content string) error {
	if info, err := os.Stat(target); err == nil {
		sz := info.Size()
		mt := info.ModTime().UnixNano()
		if v, ok := skillFileCache.Load(target); ok {
			ent := v.(skillFileCacheEntry)
			if ent.size == sz && ent.mtimeNano == mt && ent.content == content {
				return nil
			}
		}
		if sz == int64(len(content)) {
			if cur, rerr := os.ReadFile(target); rerr == nil && string(cur) == content {
				skillFileCache.Store(target, skillFileCacheEntry{size: sz, mtimeNano: mt, content: content})
				return nil
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if info, err := os.Stat(target); err == nil {
		skillFileCache.Store(target, skillFileCacheEntry{
			size:      info.Size(),
			mtimeNano: info.ModTime().UnixNano(),
			content:   content,
		})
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
