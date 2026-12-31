# Permissions, Token Boundaries & Tool Discovery

> Reference module for `pebble-setup`. Run `pebble --help` or `pebble <group> <subcmd> --help` for live flags. Every `pebble` subcommand outputs JSON (except `node exec`/`node file`) and auto-discovers context from flags, `PEBBLE_*` env, or `.pebble/context.json`.

## Bot-Scoped Token (`pbl_s_...`) Boundaries

- **Chief / Primary Bot (`isPrimary: true`)**: has **admin-equivalent Hub permissions** directly — `pebble settings get|set`, bot create/update/delete/restore/purge, project admin, memory `dream|reindex|embed`, cache `probe|cancel|delete`, desktop `power`, and task approvals. Owner/OS gates stay owner-only (Vault reveal/export, pairing/cluster removal, offline `desktop setup`/`update`). Sub-tasks (`PEBBLE_TASK_ID`), `computer_use`, and `watch_probe` do not inherit Chief access.
- **Non-Chief bots (`pbl_s_`, self-scoped)**: allowed `pebble bot list|get`, `pebble settings get|models|set` (`GET`/`dryRun` direct; writes need human approval; `primaryBotId` stays Chief/owner-only), desktop focus/targets, own settings/memory/routines, sessions, cache stats, tasks/ripples/worktrees, Stage/terminals, cards, health, and projects (`list|get|status|log|diff|context|focus|sync`; `hub_mirror` `create|add|init|attach` without `credEnvVar`). Cross-bot writes trigger `PendingApproval`; private bots and admin endpoints return `403` with `reason`. On `403`/admin-only boundaries, escalate via `send_card(kind="settings"|"confirm"|"choice")`.
- **Sub-bot boundary (`PEBBLE_TASK_ID` set, `PEBBLE_TASK_KIND != routine`)**: Scoped to its own task/worktree — return plain text to `@coordinator` and use `send_card(kind="confirm"|"choice")`, `request_secret`, or `request_takeover` on blockers; parent-session, bootstrap, routine, update, `send_message`, and `info`/`settings` card mutations stay with `@coordinator`. Exception: cross-bot async handoff workers (`PEBBLE_REPLY_TO_BOT_ID` set, non-Ripple) may call `send_message` to notify the user directly when a handoff requires user visibility/decision. Routine turns (`PEBBLE_TASK_KIND == routine`) return plain text or `NO_REPLY` for text summaries and may toggle the `enabled` flag on same-bot routines.
- **Strict `computer_use` allowlist (`PEBBLE_MCP_ROLE=computer_use`)**: MCP `node_exec`, `node_file`, `request_takeover`, `request_secret` (`delivery="file"`), `send_card`, `list_vault_items`, `use_vault_item`, `use_vault_passkey`, `get_vault_otp`, `propose_vault_save`; CLI `pebble node exec|file`, `pebble desktop takeover`, `pebble secret`, `pebble card`, `pebble vault` (`list|use|passkey|otp|propose-save`).

## MCP Toolsets (`pebble`: Slim Default, Core, Full)

Schemas are served via `tools/list`. By default (`PEBBLE_MCP_TOOLSET=slim`), 13 direct tools are exposed (`discover_tools`, `call_tool`, `send_message`, `task_spawn`, `ripple_start`, `ripple_status`, `ripple_land`, `ripple_close`, `recall_memory`, `save_memory`, `recall_session`, `compact_context`, `expand_compact`), while all deferred Pebble and federated host MCP tools remain callable via `discover_tools` + `call_tool`. Set `PEBBLE_MCP_TOOLSET=core` to expose the Core set directly, or `PEBBLE_MCP_TOOLSET=full` for the full toolset:

- Messaging & Coordination: `send_message`, `list_bots` (compact live bot roster; CLI `pebble bot list --roster`), `list_devices` (online devices, permissions, harnesses, and authorized workspaces), `message_bot` (supports `audience="peer"|"user"`, `notifyUser`, `mode="queue"|"steer"`, and `replyDelivery="wake"|"record"` with default `"wake"` for async/steer callbacks; CLI `pebble bot message --audience --notify-user --mode --reply-delivery`), `task_spawn` (dev/worktree/project sub-tasks default to and enforce `delivery="wake"`; pass `allowNonWake=true` / `--allow-non-wake` only when intentionally skipping wake), `ripple_start` (one-step batch `members`, same-Ripple `dependsOn` auto-handoff, per-member `projectId`/`workdir`/`targetBranch`/`landToMain`), `ripple_status`, `ripple_land`, `ripple_close` (+ `ripple_add`/`ripple_post`/`ripple_read`/`ripple_model`/`ripple_retire` via `discover_tools`/`call_tool` or inside Ripples)
- Memory & Session Recall: `recall_memory`, `read_memory`, `save_memory`, `search_history`, `recall_session`, `compact_context`, `expand_compact`, `list_sessions`
- Attachments: `list_attachments`, `materialize_attachment`
- Interactive UI & Control: `open_stage`, `send_card`, `desktop_task`, `request_takeover`, `revoke_takeover` (coordinator-only; clears `waiting_takeover` and steers the existing task)
- Secrets & Vault: `request_secret`, `list_vault_items`, `propose_vault_save`
- Scheduling & Discovery: `wakeup_schedule`, `wakeup_list`, `wakeup_cancel`, `doc_search`, `discover_tools`, `call_tool`
- Federated Host MCP: `discover_tools` and `call_tool` aggregate local and online cross-node host MCP servers (default-allow with provenance, approval unpacking, and upstream deduplication across harnesses and nodes) alongside deferred Pebble tools.
  - **Policy semantics**: Default-allow applies when the normalized allow list is empty (`len(normAllow) == 0`); passing any allow rule switches to allowlist mode (`DefaultAllow = false`). Set `PEBBLE_MCP_EXTERNAL_STRICT=1` to enforce strict deny-by-default mode (`NewStrictDenyAggregatorPolicy`) even with an empty allow list. Deny rules always take precedence. Policy patterns match exact server/tool names, `server:*` / `server__*`, and `*`.

## CLI Command Groups (`pebble <group> --help`)

- Core & UI: `pebble bot`, `pebble stage`, `pebble terminal`, `pebble card`, `pebble settings`, `pebble session`, `pebble cache`
- Secrets & Memory: `pebble secret`, `pebble vault`, `pebble memory`
- Automation & Work: `pebble routine`, `pebble workload`, `pebble task`, `pebble ripple`, `pebble worktree`, `pebble project`
- Devices, Desktop & Mesh: `pebble node`, `pebble browser`, `pebble gui`, `pebble desktop`, `pebble health`, `pebble update`, `pebble mesh`, `pebble ssh`
