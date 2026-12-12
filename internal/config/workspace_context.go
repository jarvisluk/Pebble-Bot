package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const (
	WorkspaceContextDir     = ".pebble"
	WorkspaceContextFile    = "context.json"
	WorkspaceContextRelPath = ".pebble/context.json"
	WorkspaceContextVersion = 1
)

type WorkspaceContext struct {
	Version    int    `json:"version"`
	HubURL     string `json:"hubUrl,omitempty"`
	BotID      string `json:"botId,omitempty"`
	ConfigPath string `json:"configPath,omitempty"`
	APIToken   string `json:"apiToken,omitempty"`
}

func (c WorkspaceContext) IsEmpty() bool {
	return strings.TrimSpace(c.HubURL) == "" &&
		strings.TrimSpace(c.BotID) == "" &&
		strings.TrimSpace(c.ConfigPath) == "" &&
		strings.TrimSpace(c.APIToken) == ""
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

	doc := WorkspaceContext{
		Version:    WorkspaceContextVersion,
		HubURL:     strings.TrimRight(strings.TrimSpace(cfg.HTTP.BaseURL()), "/"),
		BotID:      strings.TrimSpace(bot.ID),
		ConfigPath: strings.TrimSpace(cfg.ConfigPath),
	}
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

	tmpFile, err := os.CreateTemp(dir, ".context-*.tmp")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	cleanup := func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmpFile.Write(out); err != nil {
		cleanup()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func ReadWorkspaceContext(dir string) (WorkspaceContext, bool) {
	if strings.TrimSpace(dir) == "" {
		return WorkspaceContext{}, false
	}
	raw, err := os.ReadFile(filepath.Join(dir, WorkspaceContextDir, WorkspaceContextFile))
	if err != nil {
		return WorkspaceContext{}, false
	}
	var ctx WorkspaceContext
	if err := json.Unmarshal(raw, &ctx); err != nil {
		return WorkspaceContext{}, false
	}
	ctx.HubURL = strings.TrimRight(strings.TrimSpace(ctx.HubURL), "/")
	ctx.BotID = strings.TrimSpace(ctx.BotID)
	ctx.ConfigPath = strings.TrimSpace(ctx.ConfigPath)
	ctx.APIToken = strings.TrimSpace(ctx.APIToken)
	if ctx.IsEmpty() {
		return WorkspaceContext{}, false
	}
	return ctx, true
}
