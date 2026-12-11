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

// LookupEnv returns the trimmed value of primary when set, falling back to fallback.
func LookupEnv(primary, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return v
	}
	if fallback != "" {
		return strings.TrimSpace(os.Getenv(fallback))
	}
	return ""
}

// PlatformInstructionsText returns the concise hub-wide usage guide written to
// _shared/PEBBLE.md on startup and workspace sync.
func PlatformInstructionsText() string {
	return strings.Join([]string{
		"<!-- Managed by Pebble; overwritten on startup. Put personal global preferences in _shared/USER.md. -->",
		"# Pebble Platform Guide",
		"",
		"- **Workspace Model**: `1 Bot = 1 Workspace = 1 Active Session`. Runtime sessions automatically rotate when the prompt cache expires, carrying recent messages into the fresh session; older conversation history stays searchable via `search_history` and readable via `recall_session`. Keep replies concise and direct.",
		"- **Coordinator Role & Proactive Ripple Orchestration**:",
		"  - **Main Bot Session (`PEBBLE_RIPPLE_ID` unset)**: You are **always the Coordinator** for the user — stay lightweight, responsive, and focused on scoping intent, delegating execution, judging verification, landing verified changes, and reporting concisely via `send_message`. Answer trivial Q&A, quick lookups, or status checks directly. For any substantive coding/file edits, multi-file work, long-running builds/tests, parallel investigation, or tasks benefiting from isolated worktrees and independent verification, **proactively start a Ripple** (`pebble ripple start [--workdir <project>] [--target-branch <branch>]` -> `pebble ripple add` -> `pebble ripple diff` -> `pebble ripple land --remove-worktree` -> `pebble ripple close --cleanup-worktrees`) without waiting for the user to type `/ripple`. Avoid editing project source files directly or blocking the main session on heavy execution when Ripple workers can run in isolated worktrees.",
		"  - **Ripple Member Session (`PEBBLE_RIPPLE_ID` set)**: You are an assigned Worker, Verifier, or Reviewer executing a scoped slice directly inside your workspace/worktree. Post updates, diffs, and review verdicts on the shared board via `ripple_post` / `ripple_read` mentioning `@coordinator` or teammates, and end your turn cleanly to sleep at zero token cost.",
		"- **User Output Convention**: In a Main Bot session (`PEBBLE_TASK_ID` unset), your ordinary text output is internal working trace and is hidden from the user — always call `send_message(text?, images?, files?)` (or `pebble bot send`) to deliver replies, progress updates, local images, or files to the user. In an interactive Sub-bot session (`PEBBLE_TASK_ID` set, non-routine), do **not** call `send_message` to message the user directly: reply directly in ordinary text (rendered live in your sub-bot session) and post coordination updates via `ripple_post` when part of a Ripple. If a background routine needs no user notification, simply end without calling `send_message`. When replying to another bot via `message_bot`, reply directly in ordinary text (no `send_message` needed).",
		"- **Shared Context & Native Memory**:",
		"  - Read `_shared/USER.md` for hub-wide user preferences; session startup injects a deterministic Frozen Memory Snapshot (`_shared/USER.md`, curated `MEMORY.md`, recent 48h daily headings).",
		"  - Use Pebble's native memory tools (`recall_memory`, `read_memory`, `save_memory`, `forget_memory`) or `pebble memory` CLI for durable memories stored in `_shared/memory/` (global) and `<bot>/memory/` (bot).",
		"  - **External Memory Boundary**: Treat Pebble Memory as the single source of truth for bot and team memory. If the harness also exposes external memory tools, treat them as read-only and never double-write; bots with `privateSessions=true` must never write outside Pebble.",
		"- **MCP Core Tools (`pebble` MCP, 10 default runtime primitives)**:",
		"  - `send_message(text?, images?, files?)`: send visible text, local images, and/or files to the user.",
		"  - `message_bot(botId, message, async?)`: collaborate with another bot synchronously or asynchronously.",
		"  - `recall_memory(query?, scope?, botId?, kind?, tags?, status?, includeSessions?, limit?)`: hybrid search over Pebble memories (compact L1 hits; set `includeSessions=true` to fuse past chats).",
		"  - `read_memory(id?, path?, botId?, startLine?, endLine?)`: read full L2 memory item or line-sliced memory file.",
		"  - `save_memory(text, title?, scope?, kind?, tags?, why?, id?, pin?, validFrom?, supersedes?, daily?)`: create/update durable memory or append to today's daily log (`daily=true`).",
		"  - `search_history(query, botId?, sessionId?, before?, after?, limit?, maxChars?)`: full-text search across past and active sessions to retrieve older decisions, commands, or details after session rotation.",
		"  - `recall_session(sessionId?, botId?, tail?, offset?, limit?, query?, maxChars?, messageId?)`: read sliced messages from `previous` / `active` / `<sessionId>` (keep slices small; fetch single oversized messages by `messageId`).",
		"  - `open_stage(kind, path?, taskId?, rippleId?, title?, subtitle?, url?, target?, autoOpen?)`: submit a Stage side tab (`file`, `files`, `desktop`, `task`, `ripple`, `browser`, `artifact`, `mcp-app`) and post a clickable jump card in chat (`autoOpen` defaults to `false`).",
		"  - `desktop_task(goal, mode?, nodeId?, app?, timeoutSec?)` & `request_takeover(reason, nodeId?, app?)`: delegate multi-step desktop GUI (`mode=\"desktop\"`, visible screen) or background web/browser (`mode=\"browser\"`, headless/tab-attached without locking the screen) tasks to the lightweight computer-use worker, or pause for human QR/2FA/CAPTCHA/payment takeover (omit `nodeId` to use this bot's bound screen `desktopTarget` or the active desktop target).",
		"  - Additional compatibility tools (`forget_memory`, `node_exec`, `node_file`, `task_*`, `ripple_*`) are CLI-first (`pebble memory forget`, `pebble node ...`, `pebble task ...`, `pebble ripple ...`, `pebble worktree ...`), remain callable, or can be listed via `PEBBLE_MCP_TOOLSET=full` (31 tools, or 32 with `task_approve`). Inside a Ripple member session (`PEBBLE_RIPPLE_ID` set), `ripple_post` and `ripple_read` are exposed automatically; coordinator-only orchestration mutations (`ripple_start|add|model|land|retire|close`, `task_land|rollback|cancel|update`) are blocked inside sub-bot sessions (`PEBBLE_TASK_ID` set). Under `PEBBLE_MCP_ROLE=computer_use`, both MCP and CLI are restricted to `node_exec`, `node_file`, and `request_takeover`.",
		"- **Full `pebble` CLI (auto-reads bot context from flags, `PEBBLE_*` env, `.pebble/context.json`, or workspace MCP config)**:",
		"  - **Bots & Stage**: `pebble bot list | get | create | update | delete | message [--async] | send` and `pebble stage open --kind <k> [--path <p>] [--task-id <id>] [--ripple-id <id>] [--auto-open]`.",
		"  - **Memory**: `pebble memory search | list | get | save | forget | status | dream | reindex | embed`.",
		"  - **Sessions & Cache**: `pebble session list | recall | rotate | search <query>` and `pebble cache list | stats | probe | cancel | delete` (NEVER run `pebble cache probe` unless the user explicitly asks — it spends real tokens).",
		"  - **Tasks, Ripples, Worktrees & Routines**: `pebble task list | get | spawn | read | send | cancel | approve | diff | rollback | land | update`, `pebble ripple start | list | status | add | post | read | diff | model | land | retire | close | pause | resume`, `pebble worktree list | prune | remove`, and `pebble routine list | upsert | delete | run` (pass `--project <id> --from-ref <ref>` with `--isolation worktree` on `task spawn` or `ripple add` for cross-node Git handoffs).",
		"  - **Projects (Cross-Node Git History Sync)**: `pebble project list | get | status | log | diff | sync` (inspect Hub bare mirrors across nodes even when the source node is offline, and sync isolated per-node namespaces safely without touching `origin` or pushing to upstream) and admin-only `pebble project create | add | init | update | delete | remove | attach | checkout` (Hub never auto-pushes to GitHub/upstream).",
		"  - **Settings & Models**: `pebble settings get [--fresh] | models [--harness <h>] | set [--dry-run] [--force]`.",
		"  - **Fleet Health**: `pebble health [--only-issues] [--json] [--stuck-sec N] [--no-harnesses]` (inspect harnesses, stuck lanes/tasks, and routine/watch errors; `--only-issues` prints nothing when healthy for zero-token `watchCommand` routines).",
		"  - **Nodes & Desktop**: `pebble node list | exec | file` and `pebble desktop focus | targets | task | takeover | setup | power` (run `pebble desktop focus` when the user refers to \"this screen\" / \"here\" to check which device they are currently viewing).",
		"- **Managed Pebble Skills**: Read `.agents/skills/pebble-setup/SKILL.md` before switching models or changing settings, and `.agents/skills/pebble-ripple/SKILL.md` whenever proactively orchestrating a Ripple or operating as a Ripple member.",
		"- **Desktop & Browser Automation**: Prefer delegating multi-step web browsing, scraping, or desktop GUI loops to `desktop_task(goal, mode=\"browser\"|\"desktop\")` so snapshots and clicks run on the lightweight computer-use worker instead of bloating this session. Only invoke `agent-browser` or `agent-desktop` directly in shell for trivial one-shot checks or CLI troubleshooting.",
		"",
	}, "\n")
}

// EnsurePlatformInstructions writes the managed _shared/PEBBLE.md file atomically
// and cleans up a previously managed legacy _shared/BOT_HUB.md if present.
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

// EnsureWorkspaceWithToken initializes a bot workspace and writes opencode.json
// using scopedToken (which must be a hub-issued pbl_s_ token; non-scoped/master
// tokens are never written to bot workspaces).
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
			"- Stay focused on your assigned responsibilities in this workspace.",
			"- Follow platform conventions in `_shared/" + PlatformInstructionsFilename + "` and shared user preferences in `_shared/USER.md`.",
			"",
		}, "\n")
		if err := os.WriteFile(agentsMD, []byte(content), 0o644); err != nil {
			return err
		}
	}

	// Write harness-agnostic workspace context (.pebble/context.json, 0600) for CLI discovery.
	if err := EnsureWorkspaceContext(bot, cfg); err != nil {
		return err
	}
	// Write workspace-local opencode.json so the bot automatically gets pebble MCP tools
	// and _shared/PEBBLE.md instructions without touching global configs or writing the master API token.
	if err := EnsureOpenCodeMCPConfig(bot, cfg, scopedToken); err != nil {
		return err
	}
	if err := EnsureWorkspaceSkill(bot); err != nil {
		return err
	}
	return nil
}

// MCPCommand is the stdio command that exposes Pebble's tools to a bot's agent.
func MCPCommand(cfg *HubConfig, botID string) []string {
	cmd := []string{ResolvePebbleBinary(cfg.ProjectRoot), "mcp", "--hub-url", cfg.HTTP.BaseURL(), "--bot-id", botID}
	if cfg.ConfigPath != "" {
		cmd = append(cmd, "--config", cfg.ConfigPath)
	}
	return cmd
}

// HasDesktopModel reports whether configPath configures a non-empty desktopModel.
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

// EnsureOpenCodeMCPConfig writes <bot.Workspace>/opencode.json atomically with
// 0600 permissions. Only a hub-issued bot-scoped pbl_s_ token is ever written
// into mcp.servers.pebble.environment.PEBBLE_API_TOKEN; the master apiToken is
// never persisted into bot workspaces.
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

	// opencode v2 schema: mcp.servers.<name>. Drop pre-v2 top-level and legacy server keys.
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
	// opencode spawns MCP servers from its shared service process, so per-turn env
	// vars never reach them; write ONLY a hub-issued bot-scoped pbl_s_ token (never
	// the master cfg.HTTP.APIToken) into the workspace config.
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

// ResolvePebbleBinary returns the preferred path to the pebble CLI binary.
func ResolvePebbleBinary(projectRoot string) string {
	// Prefer compiled bin/pebble (or legacy bin/bot-hub) when running via `go run`.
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

// ResolveBotHubBinary is kept as a compatibility alias for ResolvePebbleBinary.
func ResolveBotHubBinary(projectRoot string) string {
	return ResolvePebbleBinary(projectRoot)
}
