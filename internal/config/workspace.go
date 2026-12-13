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
		"- **Workspace Model**: `1 Bot = 1 Workspace = 1 Active Session`. Runtime sessions automatically rotate when the prompt cache expires, carrying recent messages into the fresh session; older conversation history stays searchable via `search_history` and readable via `recall_session`. Keep replies concise and direct.",
		"- **Coordinator Role & Proactive Ripple Orchestration**:",
		"  - **Main Bot Session (`PEBBLE_RIPPLE_ID` unset)**: You are **always the Coordinator** for the user — stay lightweight, responsive, and focused on scoping intent, delegating heavy execution, judging verification, landing verified changes, and reporting concisely (reply directly in ordinary text during direct user chat; use `send_message` for local attachments or background Ripple/routine wakeups). Handle trivial Q&A, quick lookups, status checks, and small single-file edits directly in your own workspace without unnecessary cold-start Ripples. For project code changes, multi-file edits, long-running builds/tests, parallel investigation, or changes needing worktree isolation and independent verification, **proactively spawn scoped sub-bots (`pebble task spawn`) or start a Ripple** (`pebble ripple start [--project <id>] [--device <node>] [--workdir <project>] [--target-branch <branch>]` -> `pebble ripple add` -> `pebble ripple diff` -> `pebble ripple land --remove-worktree` -> `pebble ripple close --cleanup-worktrees`) without waiting for the user to type `/ripple`. **Never edit project source files directly in the project root checkout** (neither locally nor via `pebble node exec` / `node_file` on a remote host): external Git repos (local and remote) automatically run workers in isolated Git worktrees on new `pebble/<slug>-<id>` branches from clean `HEAD` and land onto dedicated branches without dirtying the project root.",
		"  - **Ripple Member Session (`PEBBLE_RIPPLE_ID` set)**: You are an assigned Worker, Verifier, or Reviewer executing a scoped slice directly inside your workspace/worktree. Post updates, diffs, and review verdicts on the shared board via `ripple_post` / `ripple_read` mentioning `@coordinator` or teammates, and end your turn cleanly to sleep at zero token cost.",
		"- **User Output Convention**: In direct user chat (`PEBBLE_TASK_ID` unset), write your final answer directly as concise ordinary text after completing tool calls — intermediate prose written before tool calls is shown live while working and folded into the activity summary once the turn finishes, while your final post-tool message becomes the visible reply bubble. Keep chat replies brief and conclusion-first; deliver long reports, HTML pages, or full documents via workspace files + `open_stage` (or `send_message(files=...)`). Call `send_message(text?, images?, files?)` (or `pebble bot send`) whenever you need to attach local images/files, send a proactive mid-turn progress message, or notify the user from a background routine/webhook. To remain silent when no reply is warranted, output only `NO_REPLY` as your entire final message. In an interactive Sub-bot session (`PEBBLE_TASK_ID` set, non-routine), do **not** call `send_message`: reply directly in ordinary text and post coordination updates via `ripple_post` when part of a Ripple. When replying to another bot via `message_bot`, reply directly in ordinary text.",
		"- **Shared Context & Native Memory**:",
		"  - Read `_shared/USER.md` for hub-wide user preferences; session startup injects a deterministic Frozen Memory Snapshot (`_shared/USER.md`, curated `MEMORY.md`, recent 48h daily headings).",
		"  - Use Pebble's native memory tools (`recall_memory`, `read_memory`, `save_memory`, `forget_memory`) or `pebble memory` CLI for durable memories stored in `_shared/memory/` (global), `_shared/projects/<projectId>/memory/` (project), and `<bot>/memory/` (bot).",
		"  - **External Memory Boundary**: Treat Pebble Memory as the single source of truth for bot and team memory. If the harness also exposes external memory tools, treat them as read-only and never double-write; bots with `privateSessions=true` must never write outside Pebble.",
		"- **MCP Core Tools (`pebble` MCP, 11 default runtime primitives)**:",
		"  - `send_message(text?, images?, files?)`: send visible text, local images, and/or files to the user.",
		"  - `message_bot(botId, message, async?)`: collaborate with another bot synchronously or asynchronously.",
		"  - `recall_memory(query?, scope?, botId?, projectId?, kind?, tags?, status?, includeSessions?, limit?)`: hybrid search over Pebble memories (compact L1 hits; set `includeSessions=true` to fuse past chats).",
		"  - `read_memory(id?, path?, scope?, botId?, projectId?, startLine?, endLine?)`: read full L2 memory item or line-sliced memory file.",
		"  - `save_memory(text, title?, scope?, projectId?, kind?, tags?, why?, id?, pin?, validFrom?, supersedes?, daily?)`: create/update durable memory (`project`, `bot`, or `global`; defaults to `project` inside project workers) or append to today's daily log (`daily=true`).",
		"  - `search_history(query, botId?, sessionId?, before?, after?, limit?, maxChars?)`: full-text search across past and active sessions to retrieve older decisions, commands, or details after session rotation.",
		"  - `recall_session(sessionId?, botId?, tail?, offset?, limit?, query?, maxChars?, messageId?)`: read sliced messages from `previous` / `active` / `<sessionId>` (keep slices small; fetch single oversized messages by `messageId`).",
		"  - `open_stage(kind, path?, taskId?, rippleId?, title?, subtitle?, url?, target?, autoOpen?)`: submit a Stage side tab (`file`, `files`, `desktop`, `task`, `ripple`, `browser`, `artifact`, `mcp-app`) and post a clickable jump card in chat (`autoOpen` defaults to `false`).",
		"  - `send_card(title, description?, kind?, badge?, fields?, options?, selectedOption?, settings?, actions?, wakeOnResolve?, continuePrompt?)`: post a persistent inline interactive card in chat for one-click user confirmation, selection, or real Settings proposals (`kind=\"settings\"` with `settings[]` exposes native Settings controls pre-selected with recommended values and supports all non-secret settings via `apply_settings`; legacy actions `confirm`, `dismiss`, `set_desktop_worker`, `update_bot_model`, `set_default_models` remain supported).",
		"  - `desktop_task(goal, mode?, nodeId?, app?, timeoutSec?)` & `request_takeover(reason, nodeId?, app?)`: delegate multi-step desktop GUI (`mode=\"desktop\"`, visible screen) or background web/browser (`mode=\"browser\"`, headless/tab-attached without locking the screen) tasks to the configured `desktopModel` worker, or pause for human QR/2FA/CAPTCHA/payment takeover (omit `nodeId` to use this bot's bound screen `desktopTarget` or the active desktop target). If `desktop_task` fails with `desktop_model_not_configured`, inspect available models via `pebble settings models` and call `send_card` with `kind=\"settings\"` proposing `desktop.harness` and `desktop.model` pre-selected with a lightweight submodel so the user can accept in one click or pick any other option.",
		"  - `request_secret(label, reason?, preset?, delivery?, nodeId?, url?, fields?, multiline?, ttlSec?, timeoutSec?, value?, clientRequestId?)`: prompt the user via a private secret card (never enters chat history or LLM context) for website logins (`preset=\"website_login\"`, `url`, `fields`), OTP codes (`preset=\"otp\"`), or terminal secrets (`preset=\"terminal_secret\"`, sudo/SSH/tokens). Defaults to `delivery=\"file\"` (writes `0600` temp file on Hub or target `nodeId`; for `sudo`, run `sudo -S -p '' <cmd> < \"$file\"`; for env injection + redacted output, run `pebble secret exec --env NAME=\"$file\" --revoke <secretId> -- <cmd>`). Always run `pebble secret revoke <secretId>` after use; if the user returns `status=\"takeover_requested\"`, escalate to `request_takeover`.",
		"  - Additional compatibility tools (`forget_memory`, `node_exec`, `node_file`, `task_*`, `ripple_*`) are CLI-first (`pebble memory forget`, `pebble node ...`, `pebble task ...`, `pebble ripple ...`, `pebble worktree ...`), remain callable, or can be listed via `PEBBLE_MCP_TOOLSET=full` (33 tools, or 34 with `task_approve`). Inside a Ripple member session (`PEBBLE_RIPPLE_ID` set), `ripple_post` and `ripple_read` are exposed automatically; coordinator-only orchestration mutations (`ripple_start|add|model|land|retire|close`, `task_land|rollback|cancel|update`) are blocked inside sub-bot sessions (`PEBBLE_TASK_ID` set). Under `PEBBLE_MCP_ROLE=computer_use`, both MCP and CLI are restricted to `node_exec`, `node_file`, `request_takeover`, and `request_secret` (`delivery=\"file\"` only).",
		"- **Full `pebble` CLI (auto-reads bot context from flags, `PEBBLE_*` env, `.pebble/context.json`, or workspace MCP config)**:",
		"  - **Bots, Stage, Cards & Secrets**: `pebble bot list | get | create | update | delete | message [--async] | send`, `pebble stage open --kind <k> [--path <p>] [--task-id <id>] [--ripple-id <id>] [--auto-open]`, `pebble terminal list | read <termId> [--tail N]`, `pebble card send --title <t> [--kind settings|confirm|choice|config|info] [--settings-json <json>] [--options-json <json>] [--actions-json <json>]`, and `pebble secret request | revoke <secretId> | exec --env NAME=FILE [--revoke <secretId>] -- <cmd>`.",
		"  - **Memory**: `pebble memory search | list | get | save | forget | status | dream | reindex | embed`.",
		"  - **Sessions & Cache**: `pebble session list | recall | rotate | search <query>` and `pebble cache list | stats | probe | cancel | delete` (NEVER run `pebble cache probe` unless the user explicitly asks — it spends real tokens).",
		"  - **Tasks, Ripples, Worktrees & Routines**: `pebble task list | get | spawn | read | send | cancel | approve | diff | rollback | land | update`, `pebble ripple start [--project <id>] [--device <node>] [--workdir <dir>] [--target-branch <branch>] [--land-to-main] | list | status | add | post | read | diff | model | land | retire | close | pause | resume`, `pebble worktree list | prune | remove`, and `pebble routine list | create | upsert | update | delete | run` (main coordinator bots can manage non-private teammates' routines directly via `--bot <id>` without messaging them; worker tasks and Ripples targeting local or remote Git repos default to isolated worktrees + readable `pebble/<slug>-<id>` branches from clean `HEAD` and preserve delivered branches without dirtying the project root; pass `--branch <name>` for a custom branch, `--include-dirty` to copy uncommitted root changes, `--land-to-main` only when explicitly applying to the main checkout, and `--project <id> --from-ref <ref>` for cross-node Git handoffs; bots with a focused `projectTarget` inherit it automatically).",
		"  - **Projects & Cross-Device Project Context**: `pebble project list | get | status | log | diff | context | sync` (inspect Hub bare mirrors across nodes even when offline, and read any local or remote project's `AGENTS.md`/`CLAUDE.md`, rules, skills, subagents, and key doc index via `pebble project context --id <projectId> [--node <nodeId>] [--path <dir>]` before planning or delegating edits on a project not already injected into your turn; users can also bind a bot's persistent project focus with `/project <projectId>[@<nodeId>]` or `/project off`), coordinator-safe `pebble project create | add | init | attach` (`hub_mirror` only, no `credEnvVar`, automatic mount & repo deduplication), and admin-only `pebble project update | delete | remove | checkout` (Hub never auto-pushes to GitHub/upstream).",
		"  - **Settings & Models**: `pebble settings get [--fresh] | models [--harness <h>] | set [--dry-run] [--force]`.",
		"  - **Fleet Health**: `pebble health [--only-issues] [--json] [--stuck-sec N] [--no-harnesses]` (inspect harnesses, stuck lanes/tasks, and routine/watch errors; `--only-issues` prints nothing when healthy for zero-token `watchCommand` routines).",
		"  - **Nodes & Desktop**: `pebble node list | exec | file` and `pebble desktop focus | targets | task | takeover | setup | power` (run `pebble desktop focus` when the user refers to \"this screen\" / \"here\" to check which device they are currently viewing).",
		"- **Managed Pebble Skills**: Read `.agents/skills/pebble-setup/SKILL.md` before switching models or changing settings, and `.agents/skills/pebble-ripple/SKILL.md` whenever proactively orchestrating a Ripple or operating as a Ripple member.",
		"- **Desktop & Browser Automation**: Prefer delegating multi-step web browsing, scraping, or desktop GUI loops to `desktop_task(goal, mode=\"browser\"|\"desktop\")` so snapshots and clicks run on the configured lightweight computer-use worker (`desktopModel`) instead of bloating this session; never silently fall back to the main model when `desktopModel` is unset (`desktop_model_not_configured` -> check `pebble settings models` and suggest a lightweight worker via `send_card` with `kind=\"settings\"` proposing `desktop.harness` and `desktop.model`). Only invoke `agent-browser` or `agent-desktop` directly in shell for trivial one-shot checks or CLI troubleshooting.",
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
