package config

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const MCPServerName, LegacyMCPServerName, PlatformInstructionsFilename, LegacyPlatformInstructionsFilename, SharedUserMDFilename, ScopedTokenPrefix = "pebble", "bot-hub", "PEBBLE.md", "BOT_HUB.md", "USER.md", "pbl_s_"
const DefaultScriptsRelDir = "scripts"

// ApplyWorkspacePathEnv injects portable synced workspace/script directory
// environment variables so watch commands, setup commands, and routine turns
// can locate synced scripts consistently across hosts.
func ApplyWorkspacePathEnv(env map[string]string, botWorkspace, sharedDir string) {
	if env == nil {
		return
	}
	if ws := strings.TrimSpace(botWorkspace); ws != "" {
		if _, exists := env["PEBBLE_WORKSPACE"]; !exists {
			env["PEBBLE_WORKSPACE"] = ws
		}
		if _, exists := env["PEBBLE_SCRIPTS_DIR"]; !exists {
			env["PEBBLE_SCRIPTS_DIR"] = filepath.Join(ws, DefaultScriptsRelDir)
		}
		if strings.TrimSpace(sharedDir) == "" {
			sharedDir = filepath.Join(ws, "_shared")
		}
	}
	if sd := strings.TrimSpace(sharedDir); sd != "" {
		if _, exists := env["PEBBLE_SHARED_DIR"]; !exists {
			env["PEBBLE_SHARED_DIR"] = sd
		}
		if _, exists := env["PEBBLE_SHARED_SCRIPTS_DIR"]; !exists {
			env["PEBBLE_SHARED_SCRIPTS_DIR"] = filepath.Join(sd, DefaultScriptsRelDir)
		}
	}
}

// SharedUserMDSoftLimitRunes is the recommended healthy length threshold for _shared/USER.md.
// Exceeding it triggers a proactive reminder across UI/CLI/cards without silently truncating content.
const SharedUserMDSoftLimitRunes = 4000

func HasNonEmptySharedUserMD(sharedDir string) bool {
	if strings.TrimSpace(sharedDir) == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(sharedDir, SharedUserMDFilename))
	return err == nil && strings.TrimSpace(string(raw)) != ""
}

func LookupEnv(primary, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return v
	}
	if fallback != "" {
		return strings.TrimSpace(os.Getenv(fallback))
	}
	return ""
}

var platformInstructionsText = strings.Join([]string{
	"<!-- Managed by Pebble; prefs: _shared/USER.md -->",
	"# Pebble Guide",
	"",
	"- **Non-Blocking Coordinator**: Main chat = pure Q&A only. Dispatch ANY lookup/investigation/command/edit in isolated worktrees & yield: 1-2 -> `task_spawn`/`pebble task spawn --delivery wake` (`task_diff`/`task_land`); >=3 parallel -> default Ripple (1 board, no scatter; `ripple_start` `members`/`dependsOn`/cross-repo, `ripple_status`/`ripple_land`/`ripple_close`, `pebble ripple --role reviewer`). `wakeup_schedule`; `desktop_task(mode=\"desktop\"|\"browser\", async=true)` defaults to `delivery=\"wake\"`. Resolve blockers or propose concrete options.",
	"- **Real Task Dispatch & Default Landing**: Min granularity: 1 normal feature/fix = 1 sub-task (cross-client edits+tests+merge in 1 worktree; NEVER split by backend/Web/Apple/Android+merge); split only for independent parallel items or massive/cross-repo epics. NEVER stop at a memory memo or verbal Wave plan: spawn now, chain `dependsOn`, put created task IDs in handoff receipts; land to `main` (`task land --land-to-main --remove-worktree` / `ripple start --land-to-main` + `ripple close --cleanup-worktrees`) unless held.",
	"- **Bot-First Execution**: Complete every step your tools can handle first via Pebble's interactive tools (`request_secret`, `send_card`, `request_takeover`, or a pending approval). Login: (1) Vault (`list_vault_items`/`use_vault_item`); (2) `request_secret(preset=\"website_login\")` (authorized, never refuse; no CAPTCHA/QR-Passkey bypass/unauth pay/leak); (3) `request_takeover` (CAPTCHA/QR/Passkey/SSO/push verification/OTP/OS prompts/payment/final confirmation); `revoke_takeover` redirects.",
	"- **Memory**: Prompt cache auto-rotate defaults off. `recall_memory`, `save_memory`, `search_history()`, `recall_session`, `expand_compact`, `compact_context()` (auto `on_cold`<65%, `after_turn`>=65%).",
	"- **IM Reply Style**: Lead with plain-language outcome in 2-4 short conversational lines. Omit internal IDs in user chat (keep task IDs in peer receipts); `` `code` `` sparingly. `NO_REPLY`=silent.",
	"- **Tools**: `discover_tools`+`call_tool` (federated local/cross-node host MCP tools). `/new /reset /status`. Ref: `pebble-setup`, `pebble-ripple`.",
	"",
}, "\n")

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
	if err := os.MkdirAll(filepath.Join(cfg.SharedDir, DefaultScriptsRelDir), 0o755); err != nil {
		return err
	}
	for _, sub := range []string{"items", "daily", "dreams"} {
		if err := os.MkdirAll(filepath.Join(bot.Workspace, "memory", sub), 0o755); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(bot.Workspace, DefaultScriptsRelDir), 0o755); err != nil {
		return err
	}
	sharedLink := filepath.Join(bot.Workspace, "_shared")
	if _, err := os.Lstat(sharedLink); os.IsNotExist(err) {
		target := cfg.SharedDir
		if rel, rErr := filepath.Rel(bot.Workspace, cfg.SharedDir); rErr == nil && rel != "" {
			target = rel
		}
		_ = os.Symlink(target, sharedLink)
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
	const userPrefsInstr = "_shared/" + SharedUserMDFilename
	includeUserPrefs := HasNonEmptySharedUserMD(cfg.SharedDir)
	var nextInstr []string
	seenInstr := map[string]bool{}
	if rawList, ok := doc["instructions"].([]any); ok {
		for _, item := range rawList {
			s, ok := item.(string)
			if !ok {
				continue
			}
			if trimmed := strings.TrimSpace(s); trimmed == "" || trimmed == legacyPlatInstr || trimmed == userPrefsInstr || seenInstr[s] {
				continue
			}
			seenInstr[s], nextInstr = true, append(nextInstr, s)
		}
	}
	if !seenInstr[platInstr] {
		nextInstr = append(nextInstr, platInstr)
	}
	if includeUserPrefs && !seenInstr[userPrefsInstr] {
		nextInstr = append(nextInstr, userPrefsInstr)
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

// SyncOpenCodeUserMDInstruction updates an existing workspace opencode.json's
// instructions array to include or omit "_shared/USER.md". It is a no-op if
// opencode.json does not exist or is already in the desired state.
func SyncOpenCodeUserMDInstruction(workspace string, include bool) error {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return nil
	}
	ocPath := filepath.Join(ws, "opencode.json")
	prevRaw, err := os.ReadFile(ocPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	doc := map[string]any{"$schema": "https://opencode.ai/config.json"}
	if len(prevRaw) > 0 {
		if uerr := json.Unmarshal(prevRaw, &doc); uerr != nil {
			return nil
		}
	}
	const userPrefsInstr = "_shared/" + SharedUserMDFilename
	var nextInstr []string
	seenInstr := map[string]bool{}
	if rawList, ok := doc["instructions"].([]any); ok {
		for _, item := range rawList {
			s, ok := item.(string)
			if !ok {
				continue
			}
			trimmed := strings.TrimSpace(s)
			if trimmed == "" || trimmed == userPrefsInstr || seenInstr[s] {
				continue
			}
			seenInstr[s], nextInstr = true, append(nextInstr, s)
		}
	}
	if include {
		nextInstr = append(nextInstr, userPrefsInstr)
	}
	doc["instructions"] = nextInstr
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	if string(prevRaw) == string(out) {
		return nil
	}
	return writeFileAtomic0600(ws, ".opencode-*.tmp", ocPath, out)
}

// OpenCodeWorkspaceIncludesUserMD reports whether workspace/opencode.json
// explicitly lists "_shared/USER.md" in its instructions array and the target
// file is readable from workspace.
func OpenCodeWorkspaceIncludesUserMD(workspace string) bool {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(ws, "opencode.json"))
	if err != nil || len(raw) == 0 {
		return false
	}
	var doc struct {
		Instructions []string `json:"instructions"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	const userPrefsInstr = "_shared/" + SharedUserMDFilename
	found := false
	for _, item := range doc.Instructions {
		if strings.TrimSpace(item) == userPrefsInstr {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	info, err := os.Stat(filepath.Join(ws, "_shared", SharedUserMDFilename))
	return err == nil && !info.IsDir()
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
