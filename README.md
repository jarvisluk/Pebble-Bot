<h1 align="center">Pebble</h1>

<p align="center"><b>A Bot-First Multi-Agent &amp; Multi-Device Agent Orchestrator running locally on your computer.</b></p>

<p align="center">
  <b>1 Bot = 1 Workspace = 1 Session</b>&nbsp;&nbsp;·&nbsp;&nbsp;<b>Bring Your Own Harness</b>&nbsp;&nbsp;·&nbsp;&nbsp;<b>Multi-Device &amp; Local-First</b>
</p>

<p align="center">
  <img height="26" alt="Go Standard Library" src="https://img.shields.io/badge/Go-Stdlib%20First-1d1b19?logo=go&logoColor=white&style=for-the-badge">
  <a href="https://github.com/tailscale/tailcat"><img height="26" alt="Remote via Tailcat" src="https://img.shields.io/badge/Tunnel-Tailcat-1d1b19?style=for-the-badge"></a>
  <a href="https://wails.io"><img height="26" alt="Desktop via Wails" src="https://img.shields.io/badge/Desktop-Wails%20v3-1d1b19?style=for-the-badge"></a>
</p>

<p align="center">
  <b>English</b>&nbsp;&nbsp;·&nbsp;&nbsp;<a href="README.zh-CN.md">简体中文</a>
</p>

- **Bot-first multi-agent orchestration on your machine.** Built strictly around `1 Bot = 1 Workspace = 1 Session`: every bot gets its own directory, `AGENTS.md` instructions, serialized execution queue, and long-lived session.
- **Bring your own agent runtime.** Drives **OpenCode** (`opencode`), **Claude Code** (`claude`), **Codex** (`codex`), **Pi** (`pi`), **DeepSeek Harness** (`dsh`), **Antigravity CLI** (`agy`), **CodeBuddy CLI** (`codebuddy`), **Qoder CLI** (`qoder`), **Trae CLI** (`trae`), and **Grok CLI** (`grok`) directly on your computer using each CLI's native subscriptions, API keys, and model configuration.
- **Multi-device reach, local data.** One Go binary ships the Web UI, native desktop/mobile companion protocol, scheduled routines, remote node execution, and a **Tailcat** peer-to-peer tunnel—no public IP, no Tailscale account, and no system VPN required.

## Cool features

### Isolated workspaces, shared memory: `1 Bot = 1 Workspace = 1 Session`

Mixing daily tasks, deep research, and ops checks in a single chat thread pollutes context fast. `pebble` gives every bot an isolated workspace on disk, one persistent session, and a dedicated serial lane (`botLane`): messages from the Web UI, schedules, or other bots run in order without stepping on each other, and any running turn can be interrupted on the spot.

Every workspace also symlinks a shared `_shared/` folder while keeping its own `memory/` directory. Write your preferences once in `_shared/USER.md` and every bot reads them; save ongoing decisions in `memory/` and they survive even when a session is reset.

<details>
<summary><b>On disk:</b> how workspaces, memory, and state are laid out</summary>

```text
pebble/
├── config/bots.json              # Bot roster, model access & schedules (keeps ${VAR} refs)
├── state/
│   ├── hub.db                    # SQLite store (active + archived sessions, FTS5 message search)
│   ├── sessions.json             # Legacy session snapshot (auto-imported on first run)
│   └── messages/                 # Legacy JSONL chat logs (kept read-only after import)
└── workspaces/
    ├── _shared/                  # Global context (USER.md + hub-managed PEBBLE.md)
    └── assistant/                # Dedicated workspace for one bot
        ├── AGENTS.md             # Role definition and workspace rules
        ├── memory/               # Durable local Markdown memory (items/, daily/, dreams/)
        ├── _shared -> ../_shared # Automatic symlink to shared context
        ├── .pebble/context.json  # Hub-managed 0600 local CLI/MCP context (excluded from sync/files API)
        ├── .agents/skills/pebble-setup/SKILL.md # Managed Pebble setup/CLI skill
        └── opencode.json         # Auto-wired local pebble MCP & PEBBLE.md instructions
```

Resetting a bot (`POST /api/bots/{id}/reset` or `/reset`) archives the current session into `state/hub.db` so a clean session starts while `AGENTS.md`, `memory/`, workspace files, and sliced session recall remain intact.

</details>

### Self-organizing bots: Spin up specialists and delegate work

Every bot automatically receives the built-in `pebble mcp` server (stdio JSON-RPC 2.0). When a task goes beyond one bot's role, it can inspect existing teammates, hot-create a new persistent specialist bot with its own workspace and instructions, or message another bot directly and wait for its answer.

Bot-to-bot calls enforce `hop <= 4` loop protection and appear live in **both** bots' chat timelines. You can also delegate directly from any chat input with `/ask <bot> <message>`.

<details>
<summary><b>MCP core tools &amp; full CLI:</b> 11 core MCP primitives + full <code>pebble</code> CLI superset</summary>

<table>
  <tr>
    <th align="left" width="160">MCP Core Tool</th>
    <th align="left" width="540">What it does</th>
  </tr>
  <tr>
    <td><code>send_message</code></td>
    <td>Sends visible Markdown text, local images, and/or files to the user in Pebble (ordinary text output stays internal).</td>
  </tr>
  <tr>
    <td><code>message_bot</code></td>
    <td>Sends a task to another bot and returns its reply (or dispatches asynchronously with <code>async=true</code>), recording the exchange in both timelines (capped at <code>hop &lt;= 4</code>).</td>
  </tr>
  <tr>
    <td><code>recall_memory</code></td>
    <td>Hybrid search over Pebble's native Markdown memory index (returns compact L1 hits; optionally fuses past sessions).</td>
  </tr>
  <tr>
    <td><code>read_memory</code></td>
    <td>Reads a full L2 memory item by ID or a line-sliced workspace memory file.</td>
  </tr>
  <tr>
    <td><code>save_memory</code></td>
    <td>Creates or updates a durable memory item (<code>project</code>, <code>bot</code>, or <code>global</code>) or appends to today's daily log (<code>daily=true</code>).</td>
  </tr>
  <tr>
    <td><code>search_history</code></td>
    <td>Full-text search across rotated and active conversation sessions to retrieve older decisions, commands, or details.</td>
  </tr>
  <tr>
    <td><code>recall_session</code></td>
    <td>Fetches sliced messages from a prior (<code>previous</code>) or active session with per-message truncation and single-message full fetch.</td>
  </tr>
  <tr>
    <td><code>list_attachments</code></td>
    <td>Lists historical uploaded attachments for a bot or session with MIME type, dimensions/metadata summary, and IDs.</td>
  </tr>
  <tr>
    <td><code>materialize_attachment</code></td>
    <td>Materializes a historical attachment into a read-only local path so the agent can inspect it after handoff, compaction, or harness switches.</td>
  </tr>
  <tr>
    <td><code>open_stage</code></td>
    <td>Submits a side tab in the user's Stage UI (<code>file</code>, <code>files</code>, <code>desktop</code>, <code>task</code>, <code>browser</code>, <code>artifact</code>, <code>mcp-app</code>) and posts a jump card in chat.</td>
  </tr>
  <tr>
    <td><code>send_card</code></td>
    <td>Posts a persistent inline interactive card in chat for one-click confirmation, option selection, or native Settings proposals (<code>kind="settings"</code> / <code>apply_settings</code> covering all non-secret settings with recommended pre-selections, plus <code>set_desktop_worker</code>, <code>update_bot_model</code>, <code>set_default_models</code>).</td>
  </tr>
  <tr>
    <td><code>desktop_task</code></td>
    <td>Delegates multi-step desktop GUI or visible-browser tasks to an isolated computer-use worker on the configured <code>desktopModel</code> (fails with <code>desktop_model_not_configured</code> when unset).</td>
  </tr>
  <tr>
    <td><code>request_takeover</code></td>
    <td>Pauses automation and asks the user to complete visual/hardware steps (QR login, CAPTCHA, Passkey, payment, or <code>takeover_requested</code> fallback) in the Remote Desktop view until resumed.</td>
  </tr>
  <tr>
    <td><code>request_secret</code></td>
    <td>Proactively prompts the user via a private secret card (never enters chat history or LLM context) for website logins (with autofill and a built-in Remote Desktop fallback), OTP codes, API tokens, or terminal secrets, writing <code>0600</code> temp files on Hub or target nodes or returning a one-time <code>secretRef</code>.</td>
  </tr>
</table>

<p><b>MCP toolset &amp; role policy:</b> By default (<code>PEBBLE_MCP_TOOLSET=core</code>), <code>tools/list</code> exposes the 14 core runtime primitives above. Set <code>PEBBLE_MCP_TOOLSET=full</code> (or run <code>pebble mcp --toolset full</code>) to expose all 35 unconditional tools (36 with conditional <code>task_approve</code> when <code>PEBBLE_COORDINATOR_CAN_APPROVE=1</code>), adding <code>forget_memory</code>, <code>node_exec</code>, <code>node_file</code>, <code>task_spawn</code>, <code>task_status</code>, <code>task_read</code>, <code>task_send</code>, <code>task_cancel</code>, <code>task_diff</code>, <code>task_land</code>, <code>task_rollback</code>, <code>task_update</code>, <code>ripple_start</code>, <code>ripple_status</code>, <code>ripple_add</code>, <code>ripple_post</code>, <code>ripple_read</code>, <code>ripple_model</code>, <code>ripple_land</code>, <code>ripple_retire</code>, <code>ripple_close</code>, and conditional <code>task_approve</code>. Inside computer-use workers (<code>PEBBLE_MCP_ROLE=computer_use</code>), both MCP and CLI enforce a strict allowlist (MCP: <code>node_exec</code>, <code>node_file</code>, <code>request_takeover</code>, <code>request_secret</code>; CLI: <code>node exec</code>, <code>node file</code>, <code>desktop takeover</code>, <code>secret request|revoke|exec</code>).</p>

<p><b>Full <code>pebble</code> CLI superset</b> (auto-discovers bot context from flags, env vars, <code>.pebble/context.json</code>, or legacy workspace MCP configs, outputs JSON): <code>pebble bot list|get|create|update|delete|message|send</code>, <code>pebble settings get|models|set</code>, <code>pebble session list|search|recall|rotate</code>, <code>pebble cache list|probe|cancel|delete</code>, <code>pebble memory search|list|get|save|forget|status|dream|reindex|embed</code>, <code>pebble stage open</code>, <code>pebble card send</code>, <code>pebble secret request|revoke|exec</code>, <code>pebble task list|get|spawn|read|send|cancel|approve|diff|rollback|land</code>, <code>pebble ripple start|list|status|add|post|read|model|land|retire|close</code>, <code>pebble routine list|create|upsert|update|delete|run</code>, <code>pebble node list|exec|file</code>, <code>pebble desktop focus|targets|task|takeover|setup|power</code>.</p>

<p>For GUI and web automation, bots call <code>agent-desktop</code> and <code>agent-browser</code> directly via shell (or via <code>pebble node exec</code> / <code>node_exec</code> on remote nodes), preferring <code>agent-browser --auto-connect --pin-tab</code> to attach to the running Chromium browser before falling back to headless or headed isolated profiles.</p>

</details>

### Bring your own harness: 10 supported agent CLIs

`pebble` does not lock you into a custom agent loop or provider SDK. Different bots in the same hub can run on different harnesses side by side, with each CLI using its own native subscriptions, API keys, and model list—plus per-harness or per-bot default model overrides configurable from the UI and CLI.

<details>
<summary><b>Supported harnesses:</b> process model, protocol, and session persistence</summary>

<table>
  <tr>
    <th align="left" width="120">Harness</th>
    <th align="left" width="180">Runtime</th>
    <th align="left" width="400">How Pebble drives it</th>
  </tr>
  <tr>
    <td><code>opencode</code></td>
    <td>OpenCode (default)</td>
    <td>Manages one shared <code>opencode serve</code> process (or isolated per-task servers / external URL), driving sessions over HTTP + SSE with scoped <code>opencode.json</code> MCP and instruction wiring.</td>
  </tr>
  <tr>
    <td><code>claude</code></td>
    <td>Claude Code</td>
    <td>Keeps one long-lived <code>claude -p --input-format stream-json</code> process per bot, bridging <code>CLAUDE.md</code> → <code>@AGENTS.md</code>, passing MCP config and system prompts per process, and supporting opt-in native CLI workspace sandboxing (<code>workspaceSandbox</code>).</td>
  </tr>
  <tr>
    <td><code>codex</code></td>
    <td>Codex</td>
    <td>Keeps a pooled <code>codex app-server --stdio</code> JSON-RPC 2.0 process per bot (with <code>codex exec --json</code> fallback), supporting interactive approvals, questions, compaction, and opt-in native OS workspace sandboxing (<code>workspaceSandbox</code> → <code>workspace-write</code>).</td>
  </tr>
  <tr>
    <td><code>pi</code></td>
    <td>Pi</td>
    <td>Keeps one long-lived <code>pi --mode rpc</code> process per bot; the hub owns the session ID so restarted processes reopen the exact same session.</td>
  </tr>
  <tr>
    <td><code>dsh</code></td>
    <td>DeepSeek Harness</td>
    <td>Multiplexes bots as independent ACP sessions over a single long-lived <code>dsh --profile acp</code> stdio connection.</td>
  </tr>
  <tr>
    <td><code>agy</code></td>
    <td>Antigravity CLI</td>
    <td>Runs <code>agy acp</code> over JSON-RPC stdio (with legacy stream-json fallback), supporting interactive permissions, model switching, and workspace rules/MCP config.</td>
  </tr>
  <tr>
    <td><code>codebuddy</code></td>
    <td>CodeBuddy CLI</td>
    <td>Drives <code>codebuddy --acp</code> over ACP stdio with pooled sessions, scoped MCP servers, Turn-1 instructions, and best-effort model switching.</td>
  </tr>
  <tr>
    <td><code>qoder</code></td>
    <td>Qoder CLI</td>
    <td>Drives <code>qoderclicn acp</code> / <code>qoder acp</code> over ACP stdio with pooled sessions, scoped MCP servers, Turn-1 instructions, and best-effort model switching.</td>
  </tr>
  <tr>
    <td><code>trae</code></td>
    <td>Trae CLI</td>
    <td>Drives <code>traecli acp serve</code> over ACP stdio with pooled sessions, scoped MCP servers, Turn-1 instructions, and best-effort model switching.</td>
  </tr>
  <tr>
    <td><code>grok</code></td>
    <td>Grok CLI</td>
    <td>Drives <code>grok agent stdio</code> over ACP stdio with pooled sessions, scoped MCP servers, Turn-1 instructions, and best-effort model switching.</td>
  </tr>
</table>

<p><b>Runtime state isolation:</b> Pebble isolates managed harness runtime state (SQLite databases, conversation histories, TUI hooks, and heavy interactive plugins) under <code>state/harnesses/&lt;kind&gt;/</code> (<code>agy</code> via <code>--gemini-dir</code>, <code>codex</code> via <code>CODEX_HOME</code>, <code>qoder</code> via <code>--config-dir</code>, <code>pi</code> via <code>--session-dir</code>, and <code>opencode</code> via <code>state/opencode.db</code>) while reusing host authentication and provider routing; <code>claude</code> keeps its default config dir to preserve OAuth/Keychain login and disables host hooks/extra MCP via CLI flags. Strict runs (<code>ProbeMode</code>, <code>TextOnly</code>, <code>computer_use</code>, <code>Ephemeral</code>) use disposable isolated directories with zero host MCP, rules, or plugin leakage.</p>

</details>

### Proactive routines: It reaches out when it matters

Bots do not just wait in a browser tab. Built-in `schedules` wake a bot up at a fixed interval (`everyMinutes`) or time of day (`dailyAt`) to review `memory/`, check ongoing work, and deliver receipts or notifications to the main session. External scripts, CI pipelines, and monitors can also wake any bot on demand through `/hooks/{id}`.

<details>
<summary><b>Configuration:</b> multi-bot setup and daily briefs in <code>config/bots.json</code></summary>

```json
{
  "defaultModel": "anthropic/claude-sonnet-4-5",
  "http": {
    "host": "127.0.0.1",
    "port": 3789,
    "apiToken": "${PEBBLE_API_TOKEN}",
    "webhookSecret": "${PEBBLE_WEBHOOK_SECRET}",
    "tailcat": { "enabled": false }
  },
  "bots": [
    {
      "id": "assistant",
      "name": "Personal Assistant",
      "description": "Daily tasks, notes, and personal briefings",
      "harness": "opencode",
      "schedules": [
        {
          "name": "morning-brief",
          "dailyAt": "09:00",
          "prompt": "Check today's priorities and open items in memory/, then write a concise morning brief.",
          "enabled": true
        }
      ]
    }
  ]
}
```

`.env` in the project root is loaded automatically. Whenever bots or settings are updated from the UI or MCP tools, `${VAR}` references stay as references on disk—secrets are never rewritten in plaintext.

</details>

### More features

- **Account-free remote access (Tailcat):** Built-in [tailcat](https://github.com/tailscale/tailcat) punches through NAT over WireGuard + DERP without a Tailscale account, login, or system-wide VPN on either machine. Open **Remote Access** in the Web UI to copy the `tailcat://` link or scan the QR code.
- **Native desktop app:** Lives in the system menu bar / tray and switches cleanly between **Run on this computer** and **Connect to remote Pebble**.
- **Single-file embedded Web UI:** Ships inside the binary (`internal/web/index.html`) with zero frontend frameworks, CDNs, or web fonts—instant to load offline or over a tunnel, with light and pure-black dark modes, live SSE streaming, tool-call indicators, and slash commands (`/status`, `/reset`, `/bots`, `/ask`).
- **Terminal CLI & cost tracking:** Chat directly from a shell with `pebble chat` and track per-bot session turns, latency, and cumulative USD cost with `pebble status`.

## Quick start

You need **Go** and at least one supported agent CLI on `PATH` (`opencode` by default, or `claude`, `codex`, `pi`, `dsh`, `agy`, `codebuddy`, `qoder`, `trae`, `grok`).

### Option 1: CLI & background server

Best for running the hub on your workstation, Mac mini, or home server:

```bash
# 1. Build bin/pebble (with bin/bot-hub compatibility symlink)
make build

# 2. (Optional) Create your local config from the example
cp config/bots.example.json config/bots.json

# 3. Start Web UI, HTTP/SSE API, and scheduler
./bin/pebble serve
```

Open <http://127.0.0.1:3789> in your browser. To chat or inspect sessions straight from the terminal:

```bash
./bin/pebble chat assistant
./bin/pebble status
```

### Option 2: the desktop app

Best for everyday single-machine use, or as a native window connected to a remote `pebble` hub:

```bash
# macOS: build ad-hoc signed bin/Pebble.app (bundles agent-desktop, agent-browser, and optional bot-host into Contents/Resources/bin)
make app

# Other platforms: build native bin/bot-hub-desktop binary
make desktop
```

On macOS, the desktop app keeps system `PATH` binaries first and appends `Contents/Resources/bin` as a self-contained fallback, while automatically pointing `AGENT_BROWSER_EXECUTABLE_PATH` at your default Chromium browser (Edge/Chrome/Brave/Arc) when unset. On first launch, pick how this computer should run (you can switch anytime from the menu bar icon):

1. **Run locally:** Initializes `config/bots.json`, `state/`, and `workspaces/` under your OS user config directory and starts the hub in-process.
2. **Connect to a remote Pebble:** Paste a `tailcat://` link from another machine—no Tailscale installation required.

### Option 3: remote access over Tailcat

To reach a `pebble` hub running at home or in the office from your laptop:

1. Set `PEBBLE_API_TOKEN` and `"tailcat": { "enabled": true }` on the server, then start `./bin/pebble serve`.
2. Click **Remote Access** in the server's Web UI and copy the `tailcat://connect/...` link.
3. Paste the link into the Desktop App on your second machine, or forward it to a local port via CLI:

```bash
./bin/pebble connect '<tailcat-link>'
# Open http://127.0.0.1:3790 in your browser
```

## Reference

### CLI commands

| Command | Description |
| --- | --- |
| `pebble serve [-config path]` | Start Web UI, HTTP/SSE API, and scheduler |
| `pebble chat [-config path] [bot]` | Interactive terminal chat (`/status`, `/reset`, `/bots`, `/mode`, `/project`, `/ask`, `/exit`) |
| `pebble status [-config path]` | Show configured bots, workspaces, and persisted session stats |
| `pebble connect [-listen addr] <link>` | Expose a remote Pebble hub over Tailcat on a local address (default `127.0.0.1:3790`) |
| `pebble mcp [--hub-url url] [--bot-id id] [--config path] [--toolset core\|full]` | Run stdio MCP server (defaults to 11 core tools; `--toolset full` or `PEBBLE_MCP_TOOLSET=full` exposes all tools) |
| `pebble <bot\|settings\|session\|cache\|memory\|stage\|card\|task\|ripple\|worktree\|routine\|project\|node\|desktop> ...` | Full JSON CLI superset talking to the running Hub API (auto-discovers `.pebble/context.json`, env vars, or workspace MCP config) |

### HTTP / SSE API (listens on `127.0.0.1:3789` by default)

- `GET  /` — Embedded multi-bot Web UI
- `GET  /healthz` — Liveness check
- `GET  /api/events` — Real-time SSE stream (`message` / `tool_use` / `bot_status` / `bot_created`)
- `GET  /api/bots` (alias `/api/status`) — List all bots and session stats
- `POST /api/bots` — Hot-create and start a new bot
- `GET  /api/bots/{id}` — Bot details and full `AGENTS.md` content
- `PATCH /api/bots/{id}` — Update a bot's name, description, harness, model, permission mode, opt-in native `workspaceSandbox` (`codex`, `claude`), desktop target, or focused `projectTarget`
- `GET  /api/projects/{id}/context`, `GET /api/project-context` — Read a project's `AGENTS.md`/`CLAUDE.md`, rules, skills, subagents, and key doc index from local mount, remote node, or Hub bare Git mirror
- `GET  /api/bots/{id}/project-focus`, `POST /api/bots/{id}/project-focus` — Inspect or set a bot's session-scoped or persistent project focus (returns `[Project Context]` immediately when focused; coordinator self-service under bot token with `AllowedProjects` enforcement)
- `GET  /api/bots/{id}/messages` — Persisted chat history (`?limit=`)
- `POST /api/bots/{id}/message` — Send a message (supports `fromBotId` / `hop` for cross-bot calls)
- `POST /api/bots/{id}/interrupt` — Interrupt the bot's in-flight turn
- `POST /api/bots/{id}/reset` — Archive active session while keeping workspace and `memory/`
- `POST /api/bots/{id}/rotate` — Archive active session immediately or after current turn (`handoffNote`, `defer`)
- `GET  /api/sessions`, `GET /api/bots/{id}/sessions` — List or search archived and active sessions (`?query=&limit=`)
- `GET  /api/sessions/{sessionId}`, `GET /api/bots/{id}/sessions/{sessionId}` — Sliced session transcript recall (`previous` supported)
- `GET  /api/memory`, `POST /api/memory`, `GET/PATCH/DELETE /api/memory/{id}`, `GET/PUT /api/memory/index`, `GET /api/memory/status` — Pebble native file-first Markdown memory, hybrid search, Dream consolidation, and local/custom embeddings (global & bot-scoped)
- `GET  /api/settings`, `PUT /api/settings` — Read or update default harness, permission mode (`auto`, `ask`, or `plan`), and default models
- `GET  /api/models` — List available native model IDs for `?harness=`
- `POST /api/login` — Exchange `http.apiToken` for an `HttpOnly` session cookie (used by Web UI)
- `GET  /api/tailcat`, `GET /api/tailcat/qr.png` — Tailcat tunnel status, link, and QR code
- `POST /hooks/{id}` — Wake a bot from an external webhook (optional `X-Webhook-Secret` or `Bearer` auth)

### Project docs

<table>
  <tr>
    <th align="left" width="180">Document</th>
    <th align="left" width="520">What it covers</th>
  </tr>
  <tr>
    <td><a href="AGENTS.md"><code>AGENTS.md</code></a></td>
    <td>Repository layout, build &amp; test commands, and engineering rules.</td>
  </tr>
  <tr>
    <td><a href="DESIGN.md"><code>DESIGN.md</code></a></td>
    <td>Visual design system, color tokens, spacing, and motion rules for the Web &amp; desktop UI.</td>
  </tr>
  <tr>
    <td><a href="apps/apple/README.md"><code>apps/apple</code></a></td>
    <td>Native SwiftUI client for iPhone and iPad.</td>
  </tr>
  <tr>
    <td><a href="docs/peer-capability-mesh.md"><code>docs/peer-capability-mesh.md</code></a></td>
    <td>Symmetric Peer Capability Mesh specification (QUIC P2P mesh, signed HLC event log, zero-proxy placement, durable task actor, and native CLI workspace sandbox opt-in).</td>
  </tr>
  <tr>
    <td><a href="config/bots.example.json"><code>config/bots.example.json</code></a></td>
    <td>Starter configuration with multiple bots and scheduled routines.</td>
  </tr>
</table>

## Security

- **CSRF & DNS-rebinding protection:** Every request checks `Origin` and rejects cross-origin calls; when bound to a loopback address, the server also validates `Host` against loopback names.
- **API token enforcement:** When `http.apiToken` (e.g. `${PEBBLE_API_TOKEN}`) is set, `/api/*` requires `Authorization: Bearer <token>` or a `SameSite=Strict`, `HttpOnly` login cookie. Binding to a non-loopback `host` without `http.apiToken` refuses to start. Bots' `pebble mcp` subprocesses receive the token automatically.
- **Authenticated Tailcat tunnel:** Enabling `http.tailcat.enabled` requires `http.apiToken`, and every tunneled request must present the token. The `tailcat://` link embeds the server identity key—share it only with your own devices; delete `state/tailcat-identity.json` and restart to revoke old links immediately. Tailscale's public DERP map is used by default, or point `derpMapURL` at a self-hosted DERP server.
- **Webhook & secret hygiene:** `http.webhookSecret` is verified in constant time on `/hooks/{id}`. Creating or updating bots rewrites `config/bots.json` from the unexpanded source so `${VAR}` references never turn into plaintext secrets on disk. Per-bot `.pebble/context.json` is written `0600` and blocked from workspace file APIs, multi-host sync, WebDAV, and Git checkpoints. Computer-use workers (`PEBBLE_MCP_ROLE=computer_use`) are restricted to a strict allowlist across both MCP and CLI.

## Acknowledgements

`Pebble` builds on these projects:

- **[OpenCode](https://opencode.ai)**, **Claude Code**, **Codex**, **Pi**, **DeepSeek Harness**, **Antigravity CLI**, **CodeBuddy CLI**, **Qoder CLI**, **Trae CLI**, and **Grok CLI:** The agent runtimes that execute tools and turns inside each workspace.
- **[Tailcat](https://github.com/tailscale/tailcat):** Account-free peer-to-peer encrypted tunneling over WireGuard and DERP.
- **[Wails](https://wails.io):** Lightweight native desktop window and system tray wrapper.
