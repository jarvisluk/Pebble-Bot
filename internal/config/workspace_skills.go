package config

import (
	"embed"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const PebbleSetupSkillName, PebbleRippleSkillName = "pebble-setup", "pebble-ripple"

// BuiltinWorkspaceSkillNames returns the canonical names of built-in skills
// automatically materialized by Pebble into bot workspaces (.agents/skills and
// .claude/skills). Single source of truth for sync/worktree exclusion guards.
func BuiltinWorkspaceSkillNames() []string {
	return []string{PebbleSetupSkillName, PebbleRippleSkillName}
}

//go:embed skills/pebble-setup/SKILL.md
var pebbleSetupSkillMD string

//go:embed skills/pebble-setup/references/*.md
var pebbleSetupRefsFS embed.FS

//go:embed skills/pebble-ripple/SKILL.md
var pebbleRippleSkillMD string

var (
	pebbleSetupSkillText  = strings.ReplaceAll(pebbleSetupSkillMD, "\r\n", "\n")
	pebbleRippleSkillText = strings.ReplaceAll(pebbleRippleSkillMD, "\r\n", "\n")
	pebbleSetupRefFiles   = loadEmbeddedRefFiles(pebbleSetupRefsFS, "skills/pebble-setup")
	pebbleSetupDocsText   = buildCombinedDocsText(pebbleSetupSkillText, pebbleSetupRefFiles)
)

func loadEmbeddedRefFiles(fsys embed.FS, prefix string) map[string]string {
	out := map[string]string{}
	entries, err := fs.ReadDir(fsys, prefix+"/references")
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		raw, rerr := fsys.ReadFile(prefix + "/references/" + entry.Name())
		if rerr != nil {
			continue
		}
		out["references/"+entry.Name()] = strings.ReplaceAll(string(raw), "\r\n", "\n")
	}
	return out
}

func buildCombinedDocsText(core string, refs map[string]string) string {
	var b strings.Builder
	b.WriteString(core)
	keys := make([]string, 0, len(refs))
	for k := range refs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteByte('\n')
		b.WriteString(refs[k])
	}
	return b.String()
}

type skillFileCacheEntry struct {
	size      int64
	mtimeNano int64
	content   string
}

var skillFileCache sync.Map // map[string]skillFileCacheEntry

func PebbleSetupSkillText() string  { return pebbleSetupSkillText }
func PebbleRippleSkillText() string { return pebbleRippleSkillText }

// PebbleSetupReferenceFiles returns a copy of embedded reference markdown files
// keyed by their path relative to the pebble-setup skill directory (e.g. "references/config-and-models.md").
func PebbleSetupReferenceFiles() map[string]string {
	out := make(map[string]string, len(pebbleSetupRefFiles))
	maps.Copy(out, pebbleSetupRefFiles)
	return out
}

// PebbleSetupDocsText returns the core pebble-setup SKILL.md concatenated with
// all embedded reference modules for consistency validation and indexing.
func PebbleSetupDocsText() string { return pebbleSetupDocsText }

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

func writePebbleSetupSkillDir(baseDir string) error {
	if err := writeSkillFileIfChanged(filepath.Join(baseDir, PebbleSetupSkillName, "SKILL.md"), PebbleSetupSkillText()); err != nil {
		return err
	}
	for relPath, content := range pebbleSetupRefFiles {
		if err := writeSkillFileIfChanged(filepath.Join(baseDir, PebbleSetupSkillName, filepath.FromSlash(relPath)), content); err != nil {
			return err
		}
	}
	return nil
}

func EnsureClaudeWorkspaceSkill(workspace string) error {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return nil
	}
	if err := writePebbleSetupSkillDir(filepath.Join(ws, ".claude", "skills")); err != nil {
		return err
	}
	return writeSkillFileIfChanged(filepath.Join(ws, ".claude", "skills", PebbleRippleSkillName, "SKILL.md"), PebbleRippleSkillText())
}
func EnsureWorkspaceSkill(bot *BotConfig) error {
	if bot == nil || strings.TrimSpace(bot.Workspace) == "" {
		return nil
	}
	if err := writePebbleSetupSkillDir(filepath.Join(bot.Workspace, ".agents", "skills")); err != nil {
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
