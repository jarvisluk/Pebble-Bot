package hub

import (
	"bot-hub/internal/harness"
	"context"
	"fmt"
	"hash/fnv"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const botCommandsCacheTTL = 15 * time.Second

// conflictingHarnessBuiltinCommands lists engine-native slash commands (source="harness")
// that collide with Pebble's own first-class UI/features (models, memory, routines/schedules,
// session management, permissions, auth, settings) and should be hidden from the slash menu.
// User-installed skills and workflows (source="skill"|"workflow") are never filtered.
var conflictingHarnessBuiltinCommands = map[string]bool{
	"clear":       true,
	"model":       true,
	"models":      true,
	"thinking":    true,
	"memory":      true,
	"memories":    true,
	"schedule":    true,
	"cron":        true,
	"routine":     true,
	"routines":    true,
	"automation":  true,
	"session":     true,
	"sessions":    true,
	"resume":      true,
	"fork":        true,
	"tree":        true,
	"login":       true,
	"logout":      true,
	"settings":    true,
	"config":      true,
	"permissions": true,
	"mcp":         true,
	"agents":      true,
	"subagents":   true,
	"plan":        true,
	"cost":        true,
	"usage":       true,
	"context":     true,
	"exit":        true,
	"quit":        true,
	"bye":         true,
	"upgrade":     true,
	"update":      true,
	"doctor":      true,
	"hotkeys":     true,
	"reload":      true,
	"export":      true,
	"teamwork":    true,
}

type botCommandsCacheEntry struct {
	cacheKey  string
	commands  []harness.SlashCommand
	etag      string
	expiresAt time.Time
}
type MentionCandidate struct {
	Kind        string `json:"kind"`
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

func (h *Hub) InvalidateBotCommandsCache(botID string) {
	if h == nil {
		return
	}
	h.cmdCacheMu.Lock()
	if botID == "" {
		clear(h.cmdCache)
	} else {
		delete(h.cmdCache, botID)
	}
	h.cmdCacheMu.Unlock()
}
func cloneSlashCommands(in []harness.SlashCommand) []harness.SlashCommand {
	if len(in) == 0 {
		return []harness.SlashCommand{}
	}
	out := make([]harness.SlashCommand, len(in))
	copy(out, in)
	return out
}
func computeBotCommandsETag(botID, cacheKey string, cmds []harness.SlashCommand) string {
	hasher := fnv.New64a()
	_, _ = hasher.Write([]byte(cacheKey))
	for _, c := range cmds {
		_, _ = hasher.Write([]byte{0})
		_, _ = hasher.Write([]byte(c.Name))
		_, _ = hasher.Write([]byte{0})
		_, _ = hasher.Write([]byte(c.Description))
		_, _ = hasher.Write([]byte{0})
		_, _ = hasher.Write([]byte(c.ArgumentHint))
		_, _ = hasher.Write([]byte{0})
		_, _ = hasher.Write([]byte(c.Source))
	}
	return fmt.Sprintf(`"cmd-%s-%016x"`, botID, hasher.Sum64())
}
func (h *Hub) ListBotCommands(ctx context.Context, botID string) ([]harness.SlashCommand, error) {
	cmds, _, err := h.ListBotCommandsWithETag(ctx, botID)
	return cmds, err
}
func (h *Hub) ListBotCommandsWithETag(ctx context.Context, botID string) ([]harness.SlashCommand, string, error) {
	bot, ok := h.GetBot(botID)
	if !ok {
		return nil, "", ErrBotNotFound
	}
	inheritHost := !h.StrictHarnessIsolation()
	isoFlag := "1"
	if inheritHost {
		isoFlag = "0"
	}
	cacheKey, now := botID+"\x00"+bot.Harness+"\x00"+bot.Workspace+"\x00"+isoFlag, time.Now()
	h.cmdCacheMu.RLock()
	if entry, ok := h.cmdCache[botID]; ok && entry.cacheKey == cacheKey && now.Before(entry.expiresAt) {
		cmds, etag := cloneSlashCommands(entry.commands), entry.etag
		h.cmdCacheMu.RUnlock()
		return cmds, etag, nil
	}
	h.cmdCacheMu.RUnlock()
	hubBuiltins, hubSet := []harness.SlashCommand{
		{Name: "ripple", Description: "Show active Ripple status, or explicitly start a Ripple", ArgumentHint: "[task]", Source: "hub"},
		{Name: "status", Description: "Show current session status, model, and cost", Source: "hub"},
		{Name: "compact", Description: "Compress current session context", ArgumentHint: "[focus]", Source: "hub"},
		{Name: "new", Description: "Gently rotate context and start a new session", Source: "hub"},
		{Name: "reset", Description: "Stop active work and reset session fresh", Source: "hub"},
		{Name: "mode", Description: "View or switch permission mode", ArgumentHint: "[auto|ask|plan]", Source: "hub"},
		{Name: "project", Description: "View or bind focused project context", ArgumentHint: "[project[@node]|off]", Source: "hub"},
		{Name: "bots", Description: "List all bots", Source: "hub"},
		{Name: "ask", Description: "Delegate a task to another bot", ArgumentHint: "<bot> <message>", Source: "hub"},
	}, map[string]harness.SlashCommand{}
	for _, c := range hubBuiltins {
		hubSet[c.Name] = c
	}
	var harnessCmds []harness.SlashCommand
	if runner, err := h.registry.Get(bot.Harness); err == nil {
		if lister, ok := runner.(harness.CommandLister); ok {
			lctx, cancel := context.WithTimeout(harness.WithInheritHostConfig(ctx, inheritHost), 3*time.Second)
			defer cancel()
			if list, err := lister.ListCommands(lctx, bot); err == nil {
				harnessCmds = list
			}
		}
	}
	seen, out := make(map[string]bool), make([]harness.SlashCommand, 0, len(harnessCmds)+len(hubBuiltins))
	for _, c := range harnessCmds {
		name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		lowName := strings.ToLower(name)
		if name == "" || seen[lowName] {
			continue
		}
		if _, isHub := hubSet[lowName]; isHub {
			continue
		}
		if c.Source == "harness" && conflictingHarnessBuiltinCommands[lowName] {
			continue
		}
		c.Name, seen[lowName] = name, true
		out = append(out, c)
	}
	for _, c := range hubBuiltins {
		lowName := strings.ToLower(c.Name)
		if !seen[lowName] {
			seen[lowName], out = true, append(out, c)
		}
	}
	etag := computeBotCommandsETag(botID, cacheKey, out)
	h.cmdCacheMu.Lock()
	zzIf(h.cmdCache == nil, func() { h.cmdCache = make(map[string]botCommandsCacheEntry) })
	h.cmdCache[botID] = botCommandsCacheEntry{cacheKey: cacheKey, commands: cloneSlashCommands(out), etag: etag, expiresAt: time.Now().Add(botCommandsCacheTTL)}
	h.cmdCacheMu.Unlock()
	return out, etag, nil
}

var skipMentionDirs = map[string]bool{".git": true, "node_modules": true, ".uploads": true, "__pycache__": true, ".next": true, "dist": true, "build": true, ".venv": true}

func isWithinRoot(root, target string) bool {
	if root == "" || target == "" {
		return false
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
const (
	mentionFilesCacheTTL        = 2 * time.Second
	mentionFilesCacheMaxEntries = 64
)

type mentionFilesCacheEntry struct {
	files           []string
	rootMtimeNano   int64
	sharedMtimeNano int64
	hasShared       bool
	cachedAt        time.Time
}

var (
	mentionFilesCacheMu sync.RWMutex
	mentionFilesCache   = make(map[string]mentionFilesCacheEntry)
)

func invalidateMentionFilesCache(workspace string) {
	key := filepath.Clean(workspace)
	mentionFilesCacheMu.Lock()
	delete(mentionFilesCache, key)
	mentionFilesCacheMu.Unlock()
}

func scanWorkspaceMentionFiles(workspace string) []string {
	if workspace == "" {
		return nil
	}
	cacheKey := filepath.Clean(workspace)
	now := time.Now()
	rootInfo, rootErr := os.Stat(workspace)
	if rootErr == nil && rootInfo.IsDir() {
		rootMtime := rootInfo.ModTime().UnixNano()
		hasShared := false
		var sharedMtime int64
		if sInfo, sErr := os.Stat(filepath.Join(workspace, "_shared")); sErr == nil && sInfo.IsDir() {
			hasShared = true
			sharedMtime = sInfo.ModTime().UnixNano()
		}
		mentionFilesCacheMu.RLock()
		ent, ok := mentionFilesCache[cacheKey]
		mentionFilesCacheMu.RUnlock()
		if ok && ent.rootMtimeNano == rootMtime && ent.hasShared == hasShared && ent.sharedMtimeNano == sharedMtime && now.Sub(ent.cachedAt) < mentionFilesCacheTTL {
			out := make([]string, len(ent.files))
			copy(out, ent.files)
			return out
		}
		files := scanWorkspaceMentionFilesUncached(workspace)
		mentionFilesCacheMu.Lock()
		if len(mentionFilesCache) >= mentionFilesCacheMaxEntries {
			clear(mentionFilesCache)
		}
		stored := make([]string, len(files))
		copy(stored, files)
		mentionFilesCache[cacheKey] = mentionFilesCacheEntry{
			files:           stored,
			rootMtimeNano:   rootMtime,
			sharedMtimeNano: sharedMtime,
			hasShared:       hasShared,
			cachedAt:        now,
		}
		mentionFilesCacheMu.Unlock()
		return files
	}
	return scanWorkspaceMentionFilesUncached(workspace)
}

func scanWorkspaceMentionFilesUncached(workspace string) []string {
	if workspace == "" {
		return nil
	}
	wsReal, err := filepath.EvalSymlinks(workspace)
	zzIf(err != nil, func() { wsReal = filepath.Clean(workspace) })
	var sharedReal string
	if s, err := filepath.EvalSymlinks(filepath.Join(workspace, "_shared")); err == nil {
		sharedReal = s
	}
	const maxEntries = 2000
	const maxDepth = 6
	var files []string
	var walkDir func(absDir, relPrefix string, depth int, allowedRoot string)
	walkDir = func(absDir, relPrefix string, depth int, allowedRoot string) {
		if depth > maxDepth || len(files) >= maxEntries {
			return
		}
		entries, err := os.ReadDir(absDir)
		if err != nil {
			return
		}
		for _, ent := range entries {
			if len(files) >= maxEntries {
				return
			}
			name := ent.Name()
			if skipMentionDirs[name] {
				continue
			}
			relPath := name
			zzIf(relPrefix != "", func() { relPath = relPrefix + "/" + name })
			fullPath, isDir, entryRoot := filepath.Join(absDir, name), ent.IsDir(), allowedRoot
			if ent.Type()&fs.ModeSymlink != 0 {
				if depth == 0 && name == "_shared" && sharedReal != "" {
					if info, err := os.Stat(fullPath); err != nil || !info.IsDir() {
						continue
					}
					isDir, entryRoot = true, sharedReal
				} else {
					resolved, err := filepath.EvalSymlinks(fullPath)
					if err != nil || !isWithinRoot(allowedRoot, resolved) {
						continue
					}
					info, err := os.Stat(resolved)
					if err != nil {
						continue
					}
					isDir = info.IsDir()
				}
			}
			if isDir {
				walkDir(fullPath, relPath, depth+1, entryRoot)
			} else {
				files = append(files, relPath)
			}
		}
	}
	walkDir(workspace, "", 0, wsReal)
	return files
}
func (h *Hub) ListBotMentions(ctx context.Context, botID, query string, limit int) ([]MentionCandidate, error) {
	bot, ok := h.GetBot(botID)
	if !ok {
		return nil, ErrBotNotFound
	}
	zzIf(limit <= 0, func() { limit = 30 })
	q := strings.ToLower(strings.TrimSpace(query))
	type scored struct {
		item  MentionCandidate
		score int
	}
	var all []scored
	matchScore := func(value, label string) (int, bool) {
		if q == "" {
			return 0, true
		}
		lv, ll, base := strings.ToLower(value), strings.ToLower(label), strings.ToLower(filepath.Base(value))
		switch {
		case base == q || lv == q || ll == q:
			return 4, true
		case strings.HasPrefix(base, q) || strings.HasPrefix(ll, q):
			return 3, true
		case strings.HasPrefix(lv, q):
			return 2, true
		case strings.Contains(lv, q) || strings.Contains(ll, q):
			return 1, true
		default:
			return 0, false
		}
	}
	for _, rm := range h.ListActiveRippleMentions(botID) {
		if sc, ok := matchScore(rm.Value, rm.Label); ok {
			all = append(all, scored{item: rm, score: sc + 12})
		}
	}
	h.lanesMu.RLock()
	for _, id := range h.order {
		if id == botID {
			continue
		}
		lane := h.lanes[id]
		if lane == nil {
			continue
		}
		b := lane.bot
		if sc, ok := matchScore(b.ID, b.Name); ok {
			all = append(all, scored{item: MentionCandidate{Kind: "bot", Value: b.ID, Label: b.Name, Description: b.Description}, score: sc + 10})
		}
	}
	h.lanesMu.RUnlock()
	if runner, err := h.registry.Get(bot.Harness); err == nil {
		if al, ok := runner.(harness.AgentLister); ok {
			actx, cancel := context.WithTimeout(harness.WithInheritHostConfig(ctx, !h.StrictHarnessIsolation()), 2*time.Second)
			agents, err := al.ListAgents(actx, bot)
			cancel()
			if err == nil {
				for _, a := range agents {
					if sc, ok := matchScore(a.Name, a.Name); ok {
						all = append(all, scored{item: MentionCandidate{Kind: "agent", Value: a.Name, Label: a.Name, Description: a.Description}, score: sc + 8})
					}
				}
			}
		}
	}
	for _, rel := range scanWorkspaceMentionFiles(bot.Workspace) {
		if sc, ok := matchScore(rel, filepath.Base(rel)); ok {
			all = append(all, scored{item: MentionCandidate{Kind: "file", Value: rel, Label: filepath.Base(rel), Description: rel}, score: sc})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].score != all[j].score {
			return all[i].score > all[j].score
		}
		return all[i].item.Value < all[j].item.Value
	})
	zzIf(len(all) > limit, func() { all = all[:limit] })
	out := make([]MentionCandidate, 0, len(all))
	for _, s := range all {
		out = append(out, s.item)
	}
	return out, nil
}
