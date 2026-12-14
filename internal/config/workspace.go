package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const (
	MCPServerName                      = "pebble"
	LegacyMCPServerName                = "bot-hub"
	PlatformInstructionsFilename       = "PEBBLE.md"
	LegacyPlatformInstructionsFilename = "BOT_HUB.md"
	ScopedTokenPrefix                  = "pbl_s_"
)

func LookupEnv(primary, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return v
	}
	if fallback != "" {
		return strings.TrimSpace(os.Getenv(fallback))
	}
	return ""
}

func PlatformInstructionsText() string {
	return strings.Join([]string{
		"<!-- Managed by Pebble; overwritten on startup. Put personal global preferences in _shared/USER.md. -->",
		"# Pebble Platform Guide",
		"",
		"- **Workspace & Session**: `1 Bot = 1 Workspace = 1 Active Session`. Sessions automatically rotate on prompt cache expiry, seeding recent messages; use `search_history()`, `recall_session`, `list_attachments`, `materialize_attachment`. Keep replies concise.",
		"- **Coordinator vs Sub-bot**:",
		"  - **Main Bot (`PEBBLE_RIPPLE_ID` unset)**: Always act as Coordinator — answer quick Q&A directly; for a single focused edit/bugfix, spawn a one-shot sub-bot (`pebble task spawn --delivery wake`) that auto-completes and wakes you (no Ripple needed); for parallel multi-slice work, start a Ripple (`pebble ripple`) where workers auto-complete and report changed files. Decide yourself when to add `--role reviewer` for core/high-risk or overlapping changes. **Never edit project source files directly in a project root checkout**; Git workers run in isolated worktrees on `pebble/<slug>-<id>` branches.",
		"  - **Ripple Member (`PEBBLE_RIPPLE_ID` set)**: Execute your assigned slice in your worktree and end with a concise summary (automatically reported to `@coordinator`).",
		"- **Output, Cards, Stage & Terminal**:",
		"  - Direct chat (`PEBBLE_TASK_ID` unset): answer concisely in ordinary text; output only `NO_REPLY` to stay silent. Use `send_message` for local attachments, mid-turn updates, or background notifications; interactive sub-bots (`PEBBLE_TASK_ID` set, non-routine) never call `send_message`.",
		"  - Long reports or rich views go via workspace files + `open_stage` (`file`, `files`, `desktop`, `task`, `ripple`, `terminal`, `browser`, `artifact`, `mcp-app`).",
		"  - For **any non-secret setting change** (models, defaults, bot, memory, node priority, updates, running send mode), prefer `send_card(kind=\"settings\")` for one-click native controls — especially when CLI mutation is admin-only (`403`).",
		"  - Clients run shell code blocks in an interactive Stage terminal (`pebble terminal`); new output syncs into your next turn and users can Handback output to wake you. Users can also steer you mid-turn — adapt immediately.",
		"- **Memory & Safety**: Read `_shared/USER.md` and the startup Frozen Memory Snapshot. Use `recall_memory`, `read_memory`, `save_memory` (or `pebble memory`) as single source of truth; treat external harness memory as read-only (**External Memory Boundary**, and `privateSessions=true` never writes outside Pebble). Use `request_secret` / `pebble secret` for logins, OTPs, tokens, or `sudo` (`0600` file, `revoke` after use). Never leak secrets or `.pebble/context.json` tokens. Chat shortcuts: `/project`, `/mode`, `/ripple`, `/ask`, `/status`, `/bots`, `/reset`.",
		"- **Capability Discovery (MCP + CLI + Skills)**:",
		"  - **Core MCP (`pebble`, schemas via `tools/list`)**: `send_message`, `message_bot`, `recall_memory`, `read_memory`, `save_memory`, `search_history`, `recall_session`, `list_attachments`, `materialize_attachment`, `open_stage`, `send_card`, `desktop_task`, `request_takeover`, `request_secret` (plus `ripple_post`/`ripple_read` in Ripples; `PEBBLE_MCP_ROLE=computer_use` allows only `node_exec`, `node_file`, `request_takeover`, `request_secret` with `delivery=\"file\"`).",
		"  - **CLI (`pebble --help` / `pebble <group> <subcmd> --help`)**: Auto-discovers context via `PEBBLE_*` env or `.pebble/context.json`. Groups: `pebble bot` (the configured Primary Bot can directly `create`/`update`/`delete`/`trash`/`restore` non-private bots during direct user turns; deletions go to a 7-day trash), `pebble stage`, `pebble terminal`, `pebble card`, `pebble secret`, `pebble settings`, `pebble session`, `pebble cache` (never run `cache probe` unasked), `pebble routine` (`--watch-command`, `--run-at`, per-routine `--harness`/`--model`), `pebble task`, `pebble ripple`, `pebble worktree`, `pebble memory`, `pebble node`, `pebble project` (`context` reads repo rules before planning), `pebble desktop` (respects host HID leases; `desktop focus` checks active screen), `pebble health`, `pebble update` (admin-only), `pebble mesh`, `pebble ssh`. Run `--help` instead of guessing flags.",
		"  - **Desktop & Browser**: Delegate multi-step GUI/browser loops to `desktop_task(mode=\"desktop\"|\"browser\")`; on `desktop_model_not_configured`, check `pebble settings models` and propose `desktop.harness` + `desktop.model` via `send_card(kind=\"settings\")`. Use `agent-desktop` / `agent-browser` directly only for trivial one-shot checks.",
		"  - **Skills**: `.agents/skills/pebble-setup/SKILL.md` (config, permissions, projects, routines, ops) and `.agents/skills/pebble-ripple/SKILL.md` (Ripple orchestration).",
		"",
	}, "\n")
}

func EnsurePlatformInstructions(sharedDir string) (string, error) {
	if strings.TrimSpace(sharedDir) == "" {
		return "", errors.New("sharedDir is empty")
	}
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(sharedDir, PlatformInstructionsFilename)
	want := PlatformInstructionsText()
	changed := true
	if cur, err := os.ReadFile(target); err == nil && string(cur) == want {
		changed = false
	}
	if changed {
		tmp := target + ".tmp"
		if err := os.WriteFile(tmp, []byte(want), 0o644); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, target); err != nil {
			_ = os.Remove(tmp)
			return "", err
		}
	}
	legacyTarget := filepath.Join(sharedDir, LegacyPlatformInstructionsFilename)
	if raw, err := os.ReadFile(legacyTarget); err == nil {
		trimmed := strings.TrimSpace(string(raw))
		if strings.HasPrefix(trimmed, "<!-- Managed by bot-hub;") || strings.HasPrefix(trimmed, "# Bot Hub Platform Guide") {
			_ = os.Remove(legacyTarget)
		}
	}
	return target, nil
}

func EnsureWorkspace(bot *BotConfig, cfg *HubConfig, customInstructions string) error {
	return EnsureWorkspaceWithToken(bot, cfg, customInstructions, "")
}

func EnsureWorkspaceWithToken(bot *BotConfig, cfg *HubConfig, customInstructions, scopedToken string) error {
	if _, err := EnsurePlatformInstructions(cfg.SharedDir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(cfg.SharedDir, "memory", "items"), 0o755); err != nil {
		return err
	}
	for _, sub := range []string{"items", "daily", "dreams"} {
		if err := os.MkdirAll(filepath.Join(bot.Workspace, "memory", sub), 0o755); err != nil {
			return err
		}
	}

	sharedLink := filepath.Join(bot.Workspace, "_shared")
	if _, err := os.Lstat(sharedLink); os.IsNotExist(err) {
		_ = os.Symlink(cfg.SharedDir, sharedLink)
	}

	agentsMD := filepath.Join(bot.Workspace, "AGENTS.md")
	if customInstructions != "" {
		if err := os.WriteFile(agentsMD, []byte(strings.TrimSpace(customInstructions)+"\n"), 0o644); err != nil {
			return err
		}
	} else if _, err := os.Stat(agentsMD); os.IsNotExist(err) {
		desc := bot.Description
		if desc == "" {
			desc = "You are a persistent personal AI bot."
		}
		content := strings.Join([]string{
			"# " + bot.Name,
			"",
			desc,
			"",
			"## Role & Focus",
			"- Treat your persona and description as your default focus and communication style, not a capability refusal wall — use your available tools to solve reasonable cross-domain requests rather than refusing based on role title.",
			"- Follow platform conventions in `_shared/" + PlatformInstructionsFilename + "` and shared user preferences in `_shared/USER.md`.",
			"",
		}, "\n")
		if err := os.WriteFile(agentsMD, []byte(content), 0o644); err != nil {
			return err
		}
	}

	if err := EnsureWorkspaceContext(bot, cfg); err != nil {
		return err
	}
	if err := EnsureOpenCodeMCPConfig(bot, cfg, scopedToken); err != nil {
		return err
	}
	if err := EnsureWorkspaceSkill(bot); err != nil {
		return err
	}
	return nil
}

func MCPCommand(cfg *HubConfig, botID string) []string {
	cmd := []string{ResolvePebbleBinary(cfg.ProjectRoot), "mcp", "--hub-url", cfg.HTTP.BaseURL(), "--bot-id", botID}
	if cfg.ConfigPath != "" {
		cmd = append(cmd, "--config", cfg.ConfigPath)
	}
	return cmd
}

func HasDesktopModel(configPath string) bool {
	if configPath == "" {
		return false
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return false
	}
	var doc struct {
		DesktopModel string `json:"desktopModel"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	if ContainsEnvRef(doc.DesktopModel) {
		loadDotEnv(filepath.Dir(filepath.Dir(configPath)))
	}
	return strings.TrimSpace(expandEnv(doc.DesktopModel)) != ""
}

func EnsureOpenCodeMCPConfig(bot *BotConfig, cfg *HubConfig, scopedToken string) error {
	if bot == nil || cfg == nil || strings.TrimSpace(bot.Workspace) == "" {
		return nil
	}
	ocPath := filepath.Join(bot.Workspace, "opencode.json")

	doc := map[string]any{
		"$schema": "https://opencode.ai/config.json",
	}
	if raw, err := os.ReadFile(ocPath); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &doc)
	}

	mcpMap, _ := doc["mcp"].(map[string]any)
	if mcpMap == nil {
		mcpMap = map[string]any{}
	}
	delete(mcpMap, LegacyMCPServerName)
	delete(mcpMap, MCPServerName)
	servers, _ := mcpMap["servers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	delete(servers, LegacyMCPServerName)
	server := map[string]any{
		"type":    "local",
		"command": MCPCommand(cfg, bot.ID),
	}
	if tok := strings.TrimSpace(scopedToken); strings.HasPrefix(tok, ScopedTokenPrefix) {
		server["environment"] = map[string]string{"PEBBLE_API_TOKEN": tok}
	}
	servers[MCPServerName] = server
	mcpMap["servers"] = servers
	doc["mcp"] = mcpMap

	const platInstr = "_shared/" + PlatformInstructionsFilename
	const legacyPlatInstr = "_shared/" + LegacyPlatformInstructionsFilename
	var nextInstr []string
	seenInstr := map[string]bool{}
	if rawList, ok := doc["instructions"].([]any); ok {
		for _, item := range rawList {
			s, ok := item.(string)
			if !ok {
				continue
			}
			trimmed := strings.TrimSpace(s)
			if trimmed == "" || trimmed == legacyPlatInstr || seenInstr[s] {
				continue
			}
			seenInstr[s] = true
			nextInstr = append(nextInstr, s)
		}
	}
	if !seenInstr[platInstr] {
		nextInstr = append(nextInstr, platInstr)
	}
	doc["instructions"] = nextInstr

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	if cur, err := os.ReadFile(ocPath); err == nil && string(cur) == string(out) {
		if info, serr := os.Stat(ocPath); serr == nil && info.Mode().Perm() != 0o600 {
			return os.Chmod(ocPath, 0o600)
		}
		return nil
	}
	tmpFile, err := os.CreateTemp(bot.Workspace, ".opencode-*.tmp")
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
	if err := os.Rename(tmp, ocPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func ResolvePebbleBinary(projectRoot string) string {
	for _, name := range []string{"pebble", "bot-hub"} {
		candidate := filepath.Join(projectRoot, "bin", name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	if exe, err := os.Executable(); err == nil && !strings.Contains(exe, "go-build") {
		return exe
	}
	return filepath.Join(projectRoot, "bin", "pebble")
}

func ResolveBotHubBinary(projectRoot string) string {
	return ResolvePebbleBinary(projectRoot)
}
