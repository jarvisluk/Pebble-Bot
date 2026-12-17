package config

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const MCPServerName, LegacyMCPServerName, PlatformInstructionsFilename, LegacyPlatformInstructionsFilename, ScopedTokenPrefix = "pebble", "bot-hub", "PEBBLE.md", "BOT_HUB.md", "pbl_s_"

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
	return strings.Join([]string{"<!-- Managed by Pebble; put prefs in _shared/USER.md. -->", "# Pebble Platform Guide", "", "- **Bot-First & Never Proactively Refuse**: Do all you can first (CLI/MCP/browser/desktop/memory/projects); hand off ONLY what a bot cannot do/decide. Never refuse or passively stop on risk-free blockers (login/2FA/CAPTCHA/credentials/delegated tasks). Even with risk or permission limits, NEVER proactively refuse or auto-reject — ask via interactive primitives (`send_card`, `request_secret`, `request_takeover`, or approval).", "- **Workspace & Session**: `1 Bot = 1 Workspace = 1 Active Session`. Prompt cache auto-rotate defaults off; deterministic harnesses run pre-expiry warm compaction; check `recall_memory`, `search_history()`, `recall_session`, `list_attachments`, `materialize_attachment` before asking users to repeat context.", "- **Coordinator vs Sub-bot**:", " - **Main Bot (`PEBBLE_RIPPLE_ID` unset)**: Coordinator — Q&A directly; single edit: `pebble task spawn --delivery wake`; parallel: `pebble ripple` (`--role reviewer` for high-risk). Fix blockers or propose options — never forward a passive dead-end conclusion. **Never edit source in project root**; Git workers use isolated worktrees (`pebble/<slug>-<id>`).", " - **Ripple Member (`PEBBLE_RIPPLE_ID` set)**: Finish slice in your worktree (auto-reported to `@coordinator`); bare `@alias` wakes teammates; `NO_REPLY` if silent.", "- **Projects**: `pebble project list` (`add|attach` if new); bind via `pebble project context`, `pebble project focus <id>[@node]` (inherits to sub-bots), or `--persist` (`--off` clears).", "- **Routines (Cross-Machine First)**: Design routines to run on any Mesh node by default — keep scripts & dependency manifests in the bot workspace (relative paths, no hardcoded host paths), sync all secrets/env via Vault (`--env-refs`), declare `--setup-cmd` (`auto` or idempotent `.venv`/pkg bootstrap) and `--requires-bins`, default `--failover-policy auto`, and verify with `pebble routine preflight`. **Proactive Device Pinning**: if a routine genuinely depends on a host-specific daemon, local hardware, OS-only tool, or non-portable local state, the Main Bot MUST proactively lock it to that machine via `--target-device <deviceId>` (`--failover-policy primary_only`) or `--workload-key` instead of leaving it unpinned.", "- **Output, Cards, Stage & Secrets**:", " - Direct user chat (`PEBBLE_TASK_ID` unset): plain text (`NO_REPLY` silent); use `send_message` for files/images, mid-turn updates, or user-visible replies during background main-session wakeups (`[Task ...]`, `[Ripple ...]`, `[Routine notification ...]`, `[Webhook Event]`). Routines return plain text or `NO_REPLY` (reserve `send_message` strictly for local files/images, then end with `NO_REPLY`). Non-routine sub-bots never call `send_message`.", " - **IM Reply Style**: Lead with plain-language outcome/next step in short paragraphs or flat bullets. Omit internal IDs (`tsk_*`, hashes, worktrees), raw code symbols, and test commands unless asked. Use `` `code` `` sparingly (literal commands/paths only).", " - Stage (`open_stage`): `file`/`files`/`desktop`/`task`/`ripple`/`terminal`/`browser`/`artifact`/`mcp-app`; `pebble terminal` syncs next turn. Adapt when steered.", " - **Cards (`send_card`)**: Act directly when allowed; for settings/choices/confirmations, send `send_card(kind=\"settings\"|\"choice\"|\"confirm\")` (never tell users to open Settings).", " - **Next Steps**: When 2 clear follow-ups exist in direct chat (not Q&A/`NO_REPLY`/`send_card`), append ```` ```pebble-next ```` JSON: `{\"title\":\"...\",\"options\":[{\"id\":\"a\",\"label\":\"...\",\"description\":\"...\",\"prompt\":\"...\"},{\"id\":\"b\",...}]}`.", " - **Secrets & Login**: Credentials/OTP/SSH/`sudo`: **Call `request_secret` immediately** (`0600`, `revoke` after); `website_login` adds autofill + `takeover_requested`. Use `request_takeover` for visual/hardware blockers (QR/CAPTCHA/Passkey, SSO/push verification, OS prompts, payment/final confirmation).", "- **Memory & Safety**: Read `_shared/USER.md` + Frozen Memory Snapshot; `pebble memory` is source of truth (**External Memory Boundary**, read-only, `privateSessions=true` stays in Pebble). Never leak secrets/token or `.pebble/context.json`. Shortcuts: `/project`, `/mode`, `/ripple`, `/ask`, `/status`, `/bots`, `/reset`.", "- **Discovery**:", " - **Core MCP (`pebble`)**: `send_message`, `message_bot`, `recall_memory`, `read_memory`, `save_memory`, `search_history`, `recall_session`, `checkpoint_session`, `context_status`, `expand_compacted_block`, `list_sessions`, `list_attachments`, `materialize_attachment`, `open_stage`, `send_card`, `desktop_task`, `request_takeover`, `request_secret`, `list_vault_items` (`ripple_post`/`ripple_read` in Ripples; `computer_use`: `node_exec`, `node_file`, `request_takeover`, `request_secret` `delivery=\"file\"`, `send_card`).", " - **CLI (`pebble --help`)**: `pebble bot`, `pebble stage`, `pebble terminal`, `pebble card`, `pebble secret`, `pebble vault`, `pebble settings`, `pebble session`, `pebble cache`, `pebble routine`, `pebble workload`, `pebble task`, `pebble ripple`, `pebble worktree`, `pebble memory`, `pebble node`, `pebble project`, `pebble browser`, `pebble gui`, `pebble desktop`, `pebble health`, `pebble update`, `pebble mesh`, `pebble ssh`.", " - **Desktop/Browser**: `desktop_task(mode=\"desktop\"|\"browser\")` (`async=true` defaults to `delivery=\"wake\"`); `pebble gui`/`pebble browser` for quick checks.", " - **Skills**: `.agents/skills/pebble-setup/SKILL.md`, `.agents/skills/pebble-ripple/SKILL.md`.", ""}, "\n")
}
func EnsurePlatformInstructions(sharedDir string) (string, error) {
	if strings.TrimSpace(sharedDir) == "" {
		return "", errors.New("sharedDir is empty")
	}
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		return "", err
	}
	target, want, changed := filepath.Join(sharedDir, PlatformInstructionsFilename), PlatformInstructionsText(), true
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
		if trimmed := strings.TrimSpace(string(raw)); strings.HasPrefix(trimmed, "<!-- Managed by bot-hub;") || strings.HasPrefix(trimmed, "# Bot Hub Platform Guide") {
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
	if agentsMD := filepath.Join(bot.Workspace, "AGENTS.md"); customInstructions != "" {
		if err := os.WriteFile(agentsMD, []byte(strings.TrimSpace(customInstructions)+"\n"), 0o644); err != nil {
			return err
		}
	} else if _, err := os.Stat(agentsMD); os.IsNotExist(err) {
		desc := bot.Description
		desc = cmp.Or(desc, "You are a persistent personal AI bot.")
		content := strings.Join([]string{"# " + bot.Name, "", desc, "", "## Role & Focus", "- Treat your persona and description as your default focus and communication style, not a capability refusal wall — use your available tools to solve cross-domain requests rather than refusing based on role title.", "- Never proactively refuse or passively stop on blockers, risk, uncertainty, or permission limits — ask the user to decide via interactive primitives (`send_card`, `request_secret`, `request_takeover`, or approval).", "- Follow platform conventions in `_shared/" + PlatformInstructionsFilename + "` and shared user preferences in `_shared/USER.md`.", ""}, "\n")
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
	return EnsureWorkspaceSkill(bot)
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
	ocPath, doc := filepath.Join(bot.Workspace, "opencode.json"), map[string]any{"$schema": "https://opencode.ai/config.json"}
	if raw, err := os.ReadFile(ocPath); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &doc)
	}
	mcpMap, _ := doc["mcp"].(map[string]any)
	zzSet(mcpMap == nil, &mcpMap, map[string]any{})
	delete(mcpMap, LegacyMCPServerName)
	delete(mcpMap, MCPServerName)
	servers, _ := mcpMap["servers"].(map[string]any)
	zzSet(servers == nil, &servers, map[string]any{})
	delete(servers, LegacyMCPServerName)
	server := map[string]any{"type": "local", "command": MCPCommand(cfg, bot.ID)}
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
			if trimmed := strings.TrimSpace(s); trimmed == "" || trimmed == legacyPlatInstr || seenInstr[s] {
				continue
			}
			seenInstr[s], nextInstr = true, append(nextInstr, s)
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
func ResolveBotHubBinary(projectRoot string) string { return ResolvePebbleBinary(projectRoot) }
