package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const WorkspaceContextDir, WorkspaceContextFile, WorkspaceContextRelPath, WorkspaceContextVersion = ".pebble", "context.json", ".pebble/context.json", 1

type WorkspaceContext struct {
	Version    int    `json:"version"`
	HubURL     string `json:"hubUrl,omitempty"`
	BotID      string `json:"botId,omitempty"`
	ConfigPath string `json:"configPath,omitempty"`
	APIToken   string `json:"apiToken,omitempty"`
}

func (c WorkspaceContext) IsEmpty() bool {
	return strings.TrimSpace(c.HubURL) == "" && strings.TrimSpace(c.BotID) == "" && strings.TrimSpace(c.ConfigPath) == "" && strings.TrimSpace(c.APIToken) == ""
}
func EnsureWorkspaceContext(bot *BotConfig, cfg *HubConfig) error {
	if bot == nil || cfg == nil || strings.TrimSpace(bot.Workspace) == "" {
		return nil
	}
	dir := filepath.Join(bot.Workspace, WorkspaceContextDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	doc := WorkspaceContext{Version: WorkspaceContextVersion, HubURL: strings.TrimRight(strings.TrimSpace(cfg.HTTP.BaseURL()), "/"), BotID: strings.TrimSpace(bot.ID), ConfigPath: strings.TrimSpace(cfg.ConfigPath)}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	target := filepath.Join(dir, WorkspaceContextFile)
	if cur, err := os.ReadFile(target); err == nil && string(cur) == string(out) {
		if info, serr := os.Stat(target); serr == nil && info.Mode().Perm() != 0o600 {
			return os.Chmod(target, 0o600)
		}
		return nil
	}
	return writeFileAtomic0600(dir, ".context-*.tmp", target, out)
}

type cachedWorkspaceContext struct {
	mtimeNano int64
	size      int64
	ctx       WorkspaceContext
	ok        bool
}

var (
	workspaceContextCacheMu sync.RWMutex
	workspaceContextCache   = make(map[string]cachedWorkspaceContext, 16)
)

func ReadWorkspaceContext(dir string) (WorkspaceContext, bool) {
	if strings.TrimSpace(dir) == "" {
		return WorkspaceContext{}, false
	}
	target := filepath.Join(dir, WorkspaceContextDir, WorkspaceContextFile)
	info, err := os.Stat(target)
	if err != nil {
		return WorkspaceContext{}, false
	}
	mtimeNano, size := info.ModTime().UnixNano(), info.Size()
	workspaceContextCacheMu.RLock()
	ent, hit := workspaceContextCache[target]
	workspaceContextCacheMu.RUnlock()
	if hit && ent.mtimeNano == mtimeNano && ent.size == size {
		return ent.ctx, ent.ok
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		return WorkspaceContext{}, false
	}
	var ctx WorkspaceContext
	if err := json.Unmarshal(raw, &ctx); err != nil {
		storeWorkspaceContextCache(target, mtimeNano, size, WorkspaceContext{}, false)
		return WorkspaceContext{}, false
	}
	ctx.HubURL = strings.TrimRight(strings.TrimSpace(ctx.HubURL), "/")
	ctx.BotID = strings.TrimSpace(ctx.BotID)
	ctx.ConfigPath = strings.TrimSpace(ctx.ConfigPath)
	if ctx.APIToken = strings.TrimSpace(ctx.APIToken); ctx.IsEmpty() {
		storeWorkspaceContextCache(target, mtimeNano, size, WorkspaceContext{}, false)
		return WorkspaceContext{}, false
	}
	storeWorkspaceContextCache(target, mtimeNano, size, ctx, true)
	return ctx, true
}

func storeWorkspaceContextCache(target string, mtimeNano, size int64, ctx WorkspaceContext, ok bool) {
	workspaceContextCacheMu.Lock()
	if len(workspaceContextCache) >= 64 {
		clear(workspaceContextCache)
	}
	workspaceContextCache[target] = cachedWorkspaceContext{mtimeNano: mtimeNano, size: size, ctx: ctx, ok: ok}
	workspaceContextCacheMu.Unlock()
}
