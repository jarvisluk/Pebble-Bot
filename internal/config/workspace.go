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

var platformInstructionsText = strings.Join([]string{"<!-- Managed by Pebble; put prefs in _shared/USER.md. -->", "# Pebble Platform Guide", "", "- **Bot-First Execution**: Complete every step your tools can handle first (CLI/MCP/browser/desktop/memory/projects); hand off credentials, blockers, or decisions via Pebble's interactive tools (`request_secret`, `send_card`, `request_takeover`, or a pending approval).", "- **Workspace & Session**: `1 Bot = 1 Workspace = 1 Active Session`. Prompt cache auto-rotate defaults off; deterministic harnesses run pre-expiry warm compaction; check `recall_memory`, `search_history()`, `recall_session`, `list_attachments`, `materialize_attachment` first. Call `compact_context()` at milestones (especially `[Context: >=50%]`) to checkpoint without breaking warm cache; `expand_compact(blockId)` recovers verbatim details.", "- **Coordinator vs Sub-bot**:", " - **Main Bot (`PEBBLE_RIPPLE_ID` unset)**: Coordinator — answer Q&A directly; use `pebble task spawn --delivery wake` for single edits and `pebble ripple` for parallel work (`--role reviewer` for high-risk). Resolve blockers or propose concrete options; edit Git repos in isolated worktrees (`pebble/<slug>-<id>`).", " - **Ripple Member (`PEBBLE_RIPPLE_ID` set)**: Finish slice in your worktree (auto-reported to `@coordinator`); bare `@alias` wakes teammates; `NO_REPLY` if silent.", "- **Projects**: `pebble project list|add|attach`; bind via `context`, `focus <id>[@node]` (inherited), or `--persist` (`--off` clears).", "- **Routines**: Keep routines Mesh-portable (relative paths, Vault `--env-refs`, `--setup-cmd`, `--requires-bins`, `--failover-policy auto`, `pebble routine preflight`); pin host-bound ones via `--target-device`/`--workload-key`.", "- **Output, Cards, Stage & Secrets**:", " - Direct chat: plain text (`NO_REPLY` silent); `send_message` for files/images, mid-turn updates, or wakeups. Routines: plain text or `NO_REPLY` (`send_message` for local files/images only). Sub-bots reply to `@coordinator`.", " - **IM Reply Style**: Lead with plain-language outcome/next step in short paragraphs or flat bullets. Omit internal IDs (`tsk_*`, hashes, worktrees), raw code symbols, and test commands unless asked; use `` `code` `` sparingly.", " - Stage (`open_stage`): `file`/`files`/`desktop`/`task`/`ripple`/`terminal`/`browser`/`artifact`/`mcp-app`; `pebble terminal` syncs next turn.", " - **Cards**: `send_card(kind=\"settings\"|\"choice\"|\"confirm\")` for settings, choices, or confirmations.", " - **Next Steps**: Append ```` ```pebble-next ```` JSON `{\"title\":\"...\",\"options\":[{\"id\":\"a\",\"label\":\"...\",\"description\":\"...\",\"prompt\":\"...\"}]}` when 2 follow-ups fit.", " - **Secrets & Login**: For creds/OTP/SSH/`sudo`, call `request_secret` (`0600` file, `revoke` after). Login/anti-bot: headed persistent browser (`--headed`/`--auto-connect`, no headless); on QR/CAPTCHA/Passkey/SSO/push verification/OS prompts/payment/final confirmation, foreground + screenshot + `request_takeover`.", "- **Memory & Safety**: Read `_shared/USER.md` + Frozen Memory Snapshot; `pebble memory` is authoritative (**External Memory Boundary**, read-only; `privateSessions=true` stays in Pebble). Never leak secrets/tokens/`.pebble/context.json`. Shortcuts: `/project /mode /ripple /ask /status /bots /reset`.", "- **Discovery**:", " - **Core MCP (`pebble`)**: `send_message`, `message_bot`, `recall_memory`, `read_memory`, `save_memory`, `search_history`, `recall_session`, `compact_context`, `expand_compact`, `list_sessions`, `list_attachments`, `materialize_attachment`, `open_stage`, `send_card`, `desktop_task`, `request_takeover`, `request_secret`, `list_vault_items`, `wakeup_schedule`, `wakeup_list`, `wakeup_cancel`, `doc_search`, `discover_tools`, `call_tool` (`ripple_post`/`ripple_read` in Ripples; `computer_use`: `node_exec`, `node_file`, `request_takeover`, `request_secret` `delivery=\"file\"`, `send_card`).", " - **CLI (`pebble --help`)**: `pebble bot`, `pebble stage`, `pebble terminal`, `pebble card`, `pebble secret`, `pebble vault`, `pebble settings`, `pebble session`, `pebble cache`, `pebble routine`, `pebble workload`, `pebble task`, `pebble ripple`, `pebble worktree`, `pebble memory`, `pebble node`, `pebble project`, `pebble browser`, `pebble gui`, `pebble desktop`, `pebble health`, `pebble update`, `pebble mesh`, `pebble ssh`.", " - **Desktop/Browser**: `desktop_task(mode=\"desktop\"|\"browser\")` (`async=true` defaults to `delivery=\"wake\"`); `pebble gui`/`pebble browser` for quick checks.", " - **Skills**: `.agents/skills/pebble-setup/SKILL.md`, `.agents/skills/pebble-ripple/SKILL.md`.", ""}, "\n")

func PlatformInstructionsText() string { return platformInstructionsText }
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
		content := strings.Join([]string{"# " + bot.Name, "", desc, "", "## Role & Focus", "- Your persona defines your focus and communication style; use your available tools across domains and escalate blockers or user decisions through Pebble's interactive tools.", "- Follow platform conventions in `_shared/" + PlatformInstructionsFilename + "` and shared user preferences in `_shared/USER.md`.", ""}, "\n")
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
	doc, ok := readCachedRawTokenDoc(configPath)
	if !ok {
		return false
	}
	if ContainsEnvRef(doc.DesktopModel) {
		if !allEnvRefsSet(doc.DesktopModel) {
			loadDotEnv(filepath.Dir(filepath.Dir(configPath)))
		}
		return strings.TrimSpace(expandEnv(doc.DesktopModel)) != ""
	}
	return strings.TrimSpace(doc.DesktopModel) != ""
}
func EnsureOpenCodeMCPConfig(bot *BotConfig, cfg *HubConfig, scopedToken string) error {
	if bot == nil || cfg == nil || strings.TrimSpace(bot.Workspace) == "" {
		return nil
	}
	ocPath, doc := filepath.Join(bot.Workspace, "opencode.json"), map[string]any{"$schema": "https://opencode.ai/config.json"}
	prevRaw, prevErr := os.ReadFile(ocPath)
	if prevErr == nil && len(prevRaw) > 0 {
		_ = json.Unmarshal(prevRaw, &doc)
	}
	mcpMap, _ := doc["mcp"].(map[string]any)
	zzSet(mcpMap == nil, &mcpMap, map[string]any{})
	delete(mcpMap, LegacyMCPServerName)
	delete(mcpMap, MCPServerName)
	servers, _ := mcpMap["servers"].(map[string]any)
	zzSet(servers == nil, &servers, map[string]any{})
	delete(servers, LegacyMCPServerName)
	var prevEnv map[string]any
	if prevServer, ok := servers[MCPServerName].(map[string]any); ok {
		prevEnv, _ = prevServer["environment"].(map[string]any)
	}
	server := map[string]any{"type": "local", "command": MCPCommand(cfg, bot.ID)}
	if tok := strings.TrimSpace(scopedToken); strings.HasPrefix(tok, ScopedTokenPrefix) {
		server["environment"] = map[string]string{"PEBBLE_API_TOKEN": tok}
	} else if tok == "" && len(prevEnv) > 0 {
		preserved := map[string]string{}
		if prevTok, ok := prevEnv["PEBBLE_API_TOKEN"].(string); ok {
			if pt := strings.TrimSpace(prevTok); strings.HasPrefix(pt, ScopedTokenPrefix) {
				preserved["PEBBLE_API_TOKEN"] = pt
			}
		}
		if prevFile, ok := prevEnv["PEBBLE_API_TOKEN_FILE"].(string); ok {
			if pf := strings.TrimSpace(prevFile); pf != "" {
				preserved["PEBBLE_API_TOKEN_FILE"] = pf
			}
		}
		if len(preserved) > 0 {
			server["environment"] = preserved
		}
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
	if prevErr == nil && string(prevRaw) == string(out) {
		if info, serr := os.Stat(ocPath); serr == nil && info.Mode().Perm() != 0o600 {
			return os.Chmod(ocPath, 0o600)
		}
		return nil
	}
	return writeFileAtomic0600(bot.Workspace, ".opencode-*.tmp", ocPath, out)
}

func writeFileAtomic0600(dir, pattern, target string, data []byte) error {
	tmpFile, err := os.CreateTemp(dir, pattern)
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
	if _, err := tmpFile.Write(data); err != nil {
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
