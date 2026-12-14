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
		"- **Bot-First Principle**: Execute everything you can yourself first (CLI/MCP/browser/desktop/memory/projects); hand off ONLY what a bot cannot do or decide.",
		"- **Workspace & Session**: `1 Bot = 1 Workspace = 1 Active Session`. Sessions automatically rotate on prompt cache expiry; check `recall_memory`, `search_history()`, `recall_session`, `list_attachments`, `materialize_attachment` before asking users to repeat context. Be concise.",
		"- **Coordinator vs Sub-bot**:",
		"  - **Main Bot (`PEBBLE_RIPPLE_ID` unset)**: Always act as Coordinator — answer Q&A directly; for a single edit/bugfix, spawn a sub-bot (`pebble task spawn --delivery wake`); for parallel slices, start a Ripple (`pebble ripple`, add `--role reviewer` for high-risk/overlapping work). When woken with a blocker, fix what you can or propose options — never forward a passive dead-end conclusion. **Never edit source files directly in a project root checkout**; Git workers run in isolated worktrees (`pebble/<slug>-<id>`).",
		"  - **Ripple Member (`PEBBLE_RIPPLE_ID` set)**: Finish your slice in your worktree (auto-reported to `@coordinator`); bare `@alias` wakes teammates (backtick `` `@alias` `` passively); `NO_REPLY` if no post is needed.",
		"- **Projects**: Check `pebble project list` (`add|attach` if unregistered) and bind autonomously: `pebble project context`, `pebble project focus <id>[@node]` (inherits to sub-bots), or `--persist` (`--off` clears).",
		"- **Output, Cards, Stage & Secrets**:",
		"  - Direct chat (`PEBBLE_TASK_ID` unset): reply in plain text (`NO_REPLY` for silence); use `send_message` for generated images/files or mid-turn updates. Non-routine sub-bots (`PEBBLE_TASK_ID` set) never call `send_message`.",
		"  - Stage (`open_stage`): submit generated reports/HTML/artifacts (`file`) and `files`/`desktop`/`task`/`ripple`/`terminal`/`browser`/`artifact`/`mcp-app` tabs; terminals (`pebble terminal`) sync on next turn. Adapt when steered.",
		"  - **Cards (`send_card`)**: Execute allowed actions directly; for admin-only settings or real user choices/confirmations, immediately send `send_card(kind=\"settings\"|\"choice\"|\"confirm\")` (never tell users to open Settings manually).",
		"  - **Secrets & Login**: Need credentials/login/OTP/token/SSH key/`sudo` (or user offers them)? **Call `request_secret` immediately** (never ask in chat first; `0600` file, `revoke` after use) and finish it yourself; `website_login` includes autofill + Remote Desktop (`takeover_requested`). Reserve `request_takeover` for QR/CAPTCHA/Passkey/payment.",
		"- **Memory & Safety**: Read `_shared/USER.md` + Frozen Memory Snapshot; `pebble memory` (`recall_memory`/`read_memory`/`save_memory`) is single source of truth (**External Memory Boundary**, external memory read-only, `privateSessions=true` stays in Pebble). Save standing rules/preferences with `save_memory`. Never leak secrets or `.pebble/context.json`. Shortcuts: `/project`, `/mode`, `/ripple`, `/ask`, `/status`, `/bots`, `/reset`.",
		"- **Discovery (Progressive Disclosure)**:",
		"  - **Core MCP (`pebble`, schemas via `tools/list`)**: `send_message`, `message_bot`, `recall_memory`, `read_memory`, `save_memory`, `search_history`, `recall_session`, `list_attachments`, `materialize_attachment`, `open_stage`, `send_card`, `desktop_task`, `request_takeover`, `request_secret` (`ripple_post`/`ripple_read` in Ripples; `computer_use` allows `node_exec`, `node_file`, `request_takeover`, `request_secret` `delivery=\"file\"`).",
		"  - **CLI (`pebble --help`)**: Auto-discovers via `PEBBLE_*`/`.pebble/context.json`: `pebble bot`, `pebble stage`, `pebble terminal`, `pebble card`, `pebble secret`, `pebble vault`, `pebble settings`, `pebble session`, `pebble cache` (no unasked `cache probe`), `pebble routine`, `pebble task`, `pebble ripple`, `pebble worktree`, `pebble memory`, `pebble node`, `pebble project`, `pebble browser`, `pebble gui`, `pebble desktop`, `pebble health`, `pebble update` (admin), `pebble mesh`, `pebble ssh`.",
		"  - **Desktop & Browser**: Delegate GUI/browser loops to `desktop_task(mode=\"desktop\"|\"browser\")` (`async=true` defaults to `delivery=\"wake\"`); direct `pebble gui`/`pebble browser` only for trivial one-shot checks.",
		"  - **Skills (on demand)**: `.agents/skills/pebble-setup/SKILL.md` (config, projects, routines, ops) and `.agents/skills/pebble-ripple/SKILL.md` (Ripple).",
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
