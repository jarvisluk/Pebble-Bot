<p align="center">
  <img width="64" height="64" alt="Pebble" src="web/public/favicon.svg">
</p>

<h1 align="center">Pebble</h1>

<p align="center"><b>A distributed bot built on multi-agent orchestration over your existing harnesses.</b></p>

<p align="center">
  <b>Synced Across Devices</b>&nbsp;&nbsp;·&nbsp;&nbsp;<b>Reuse 10 Harness Subscriptions &amp; Tokens</b>&nbsp;&nbsp;·&nbsp;&nbsp;<b>Non-Intrusive Remote Desktop</b>&nbsp;&nbsp;·&nbsp;&nbsp;<b>Built-in QUIC Private Mesh</b>
</p>

<p align="center">
  <code>Go · Userland QUIC Mesh</code>&nbsp;&nbsp;·&nbsp;&nbsp;<code>macOS · iOS · Android · Web</code>&nbsp;&nbsp;·&nbsp;&nbsp;<a href="LICENSE"><code>MIT License</code></a>
</p>

<p align="center">
  <b>English</b>&nbsp;&nbsp;·&nbsp;&nbsp;<a href="README.zh-CN.md">简体中文</a>&nbsp;&nbsp;·&nbsp;&nbsp;<a href="site/index.html">Website</a>&nbsp;&nbsp;·&nbsp;&nbsp;<a href="CHANGELOG.md">Changelog</a>
</p>

Pebble is a **distributed bot** powered by **multi-agent orchestration** over the open- and closed-source agent harnesses you already use. Reuse your existing memberships, subscriptions, and token plans; keep bot configurations, actions, and registered projects continuously synced across devices; and give bots non-intrusive native desktop control over a lightweight built-in private mesh.

---

## Four Core Pillars

### 1. Distributed bots &amp; synced workspaces: `1 Bot = 1 Workspace = 1 Session`

Bot configurations stay consistent across every device you own. Bots run distributed on whichever machine fits best, while their conversation state, actions, Markdown memory, and registered projects stay continuously synced.

- **Isolated workspaces &amp; serialized lanes:** Every bot owns a dedicated directory on disk, its own `AGENTS.md` instructions, a persistent session, and a serialized lane (`botLane`) so interactive chats, scheduled routines, and cross-bot handoffs never collide.
- **Mid-turn steering &amp; priority queue:** Send follow-up guidance mid-turn (`steer`) with live bot-read receipts, queue messages in an editable dashed-bubble queue at the bottom of the thread, or interrupt any running turn immediately.
- **Synced projects &amp; shared context:** Register repositories across devices with per-bot `AllowedProjects` allowlists, conflict-free Git mirror sync, and anonymous snapshots that never dirty your working `HEAD` or `.git/index`. Write global preferences once in `_shared/USER.md` and every bot symlinks it automatically.

<details>
<summary><b>On disk:</b> workspace, memory, and state layout</summary>

```text
pebble/
├── config/bots.json                 # Bot roster, model defaults, mesh peers & schedules (preserves ${VAR} refs)
├── state/
│   ├── hub.db                       # Pure-Go SQLite store (sessions, FTS5 message & memory index, tasks)
│   └── harnesses/<kind>/            # Isolated managed runtime state per harness
└── workspaces/
    ├── _shared/                     # Global context (USER.md + hub-managed PEBBLE.md)
    └── assistant/                   # Dedicated workspace for one bot
        ├── AGENTS.md                # Role definition and workspace rules
        ├── memory/                  # File-first Markdown memory (items/, daily/, dreams/)
        ├── _shared -> ../_shared    # Automatic symlink to shared context
        ├── .pebble/context.json     # 0600 local CLI/MCP context (excluded from sync/files API)
        └── .agents/skills/          # Managed Pebble setup and workflow skills
```

</details>

### 2. Multi-agent orchestration over existing harnesses (reuse your subscriptions &amp; tokens)

Instead of reinventing an isolated agent runtime or forcing duplicate API billing, Pebble orchestrates the open- and closed-source agent harnesses already installed on your machines as its engine—tapping directly into their native capabilities, memberships, OAuth subscriptions, and token quotas without ever proxying personal credentials across devices.

- **10 harnesses side by side:** Different bots can run different harnesses, models, thinking levels, and permission modes (`auto`, `ask`, `plan`), with opt-in native CLI workspace sandboxing (`workspaceSandbox`) for Codex and Claude Code.
- **Ripple orchestration &amp; Git worktrees:** When a task spans multiple modules or benefits from parallel work, a coordinator bot spawns isolated sub-bots or launches a **Ripple** backed by per-task Git worktrees. Main chats stay clean with in-thread evolving cards; click any sub-bot for a focused bubble-less session with diff, land, and rollback controls.
- **Cross-bot collaboration:** Bots automatically receive the built-in `pebble mcp` server and delegate to specialist teammates (`message_bot` / `/ask <bot> <msg>`) with `hop <= 4` loop protection.

<details>
<summary><b>Supported harnesses (10):</b> runtime, protocol, and isolation</summary>

| Harness | Runtime | How Pebble drives it |
| --- | --- | --- |
| `opencode` | OpenCode (default) | Managed `opencode serve` over HTTP + SSE with scoped MCP and instruction wiring. |
| `claude` | Claude Code | Long-lived `claude -p --input-format stream-json` per bot, `CLAUDE.md` → `@AGENTS.md`, opt-in native `--settings` sandbox. |
| `codex` | Codex | Pooled `codex app-server --stdio` JSON-RPC 2.0 (with `codex exec --json` fallback), interactive approvals, compaction, and opt-in `workspace-write` sandbox. |
| `pi` | Pi | Long-lived `pi --mode rpc` per bot with hub-owned session persistence across restarts. |
| `dsh` | DeepSeek Harness | Independent ACP sessions multiplexed over a single `dsh --profile acp` stdio process. |
| `agy` | Antigravity CLI | `agy acp` over JSON-RPC stdio with interactive permissions, mid-turn steering, and model switching. |
| `codebuddy` | CodeBuddy CLI | `codebuddy --acp` over ACP stdio with pooled sessions and scoped MCP servers. |
| `qoder` | Qoder CLI | `qoderclicn acp` / `qoder acp` over ACP stdio with isolated `--config-dir`. |
| `trae` | Trae CLI | `traecli acp serve` over ACP stdio with pooled sessions and scoped MCP servers. |
| `grok` | Grok CLI | `grok agent stdio` over ACP stdio with pooled sessions and scoped MCP servers. |

Managed runtime state (SQLite DBs, TUI hooks, heavy interactive plugins) is isolated under `state/harnesses/<kind>/` while reusing host authentication. Strict runs (`ProbeMode`, `TextOnly`, `computer_use`, `Ephemeral`) use disposable directories with zero host plugin leakage.

</details>

### 3. Non-intrusive native remote desktop over NAT traversal &amp; tunnels

Over peer-to-peer NAT traversal and encrypted tunnels, bots gain native graphical desktop control designed to work alongside you without disrupting the device you are actively using. Every bot pairs its thread with a split-view **Stage** hosting workspace files, terminal, browser preview, Ripple overview, and **Remote Desktop v2**.

- **Built to stay out of your way:** Computer-use workers prioritize isolated `agent-browser` instances and virtual display slots before touching a physical screen, enforce HID idle-yield control leases so they never fight your cursor, and pause cleanly with `request_takeover` whenever QR login, CAPTCHA, Passkey, or payment requires your hands.
- **Hardware-accelerated 4K60 over QUIC Datagrams:** Captures macOS via ScreenCaptureKit + VideoToolbox and Linux via NVENC (H.264/HEVC, up to 4K60) and streams directly over RFC 9221 unreliable QUIC Datagrams—eliminating TCP-over-TCP stalls and WebRTC overhead.

### 4. Built-in lightweight private mesh (no bloated external VPN / Tailnet)

Connecting distributed bots, synced projects, and low-latency remote desktops traditionally requires installing and maintaining external VPN or Tailscale/Tailnet stacks. Pebble builds its own lightweight private mesh and traversal tunnel straight into a single Go binary—no public IP, no third-party VPN account, and no OS TUN virtual network interface.

- **Pure-Go userland QUIC private network (`internal/mesh`):** Ed25519 `PeerID` mutual TLS 1.3 + post-quantum key exchange, `ClusterManifest` revocation, 7 typed multiplexed streams (`ControlRPC`, `EventSync`, `AgentTurn`, `BlobCAS`, `GitPack`, `StreamSSH`, `StreamPTY`), plus built-in traversal/relay and account-free UDP underlay fallback.
- **Zero-proxy capability routing (`internal/execplane`):** Peers advertise priority tiers (`primary` > `standard` > `on_demand` > `client_only`) and ready harnesses. Tasks run locally when eligible, or split cleanly between an **Agent Host** and a **Target Device** via anonymous Git snapshots (`split_git_sync`), pinned persistent `StreamSSH`/SFTP (`split_remote_shell`—also available directly via `pebble ssh <peer>`), or graphical desktop tools (`split_remote_tools`).
- **Causal sync &amp; durable failover (`internal/eventlog`, `internal/durable`):** Signed Hybrid Logical Clock (HLC) SQLite event logs converge via Negentropy range reconciliation and BLAKE2b-256 content-addressed blobs; event-sourced tasks use monotonic `LeaseEpoch` fencing for crash and sleep recovery.
- **Zero-config onboarding:** LAN devices auto-discover via mDNS with Short Authentication String (SAS) approval and short-lived invite links.

### Native file-first memory & Dream consolidation

Pebble's memory engine (`internal/memory`) stores plain Markdown files inside `workspaces/` as the source of truth—human-readable, Git-friendly, and portable—backed by a derived SQLite FTS5 + vector hybrid index.

- **Three scopes:** `global` (`_shared/`), `bot` (per-workspace), and `project` (repo-scoped).
- **Local or Mesh embeddings:** Run optional on-demand local GGUF embeddings (`llama-server`), route embedding requests to a stronger peer over the mesh, or plug in a custom OpenAI-compatible endpoint.
- **Daily Dream consolidation:** Automatically promotes high-signal daily notes into durable memory items with evidence tracking and anti-bloat hygiene.

### Proactive routines, interactive cards & zero-persistence secrets

- **Routines & zero-token watch probes:** Schedule bots by interval (`everyMinutes`), time of day (`dailyAt`), cron, or one-off `runAt` with timezone awareness and optional zero-token watch probes that only invoke an LLM when a condition triggers. External scripts and CI can wake any bot via `/hooks/{id}`.
- **Native inline settings & decision cards (`send_card`):** Bots can propose configuration changes, confirmations, or choices using real platform-native controls rendered directly in chat.
- **Zero-persistence secret cards (`request_secret`):** When an agent needs a website login, OTP, API token, or terminal/SSH secret, Pebble prompts you via an isolated card supporting native OS autofill and 1Password CLI. Secrets never enter chat history or LLM context, are written as `0600` temp files or one-time `secretRef` handles, and collapse into a redacted receipt once submitted.

---

## Native Clients

Pebble ships a cohesive, quiet interface across every platform (pure white / pure black themes, neutral chrome, per-bot ceramic glaze pebble avatars, full EN & zh-CN localization):

| Platform | Implementation | Highlights |
| --- | --- | --- |
| **macOS** | Native SwiftUI (`apps/apple`) + Go host daemon | Native `NSStatusItem` menu bar launcher with bot avatars, Liquid Glass toolbars, fullscreen split Stage, ScreenCaptureKit 4K60 capture. |
| **Windows** | Wails v3 (`cmd/bot-hub-desktop`) | Single-file `Pebble.exe` (`-H=windowsgui`, no console window) with system tray, embedded Web UI, and built-in local Peer Mesh daemon. |
| **iOS & iPadOS** | Native SwiftUI (`apps/apple`) + `libbothub` | Dynamic Island & Lock Screen Live Activities (single unified multi-bot activity), APNs unread badges, touch/trackpad Remote Desktop v2. |
| **Android** | Native Kotlin + Jetpack Compose Material 3 (`apps/android`) | Ongoing progress notifications with tool trails, Material 3 Expressive adaptive layout, MediaCodec hardware Remote Desktop v2. |
| **Web** | Vite + React + TypeScript (`web/`, embedded in binary) | Instant zero-CDN embedded UI, WebCodecs AVCC Remote Desktop v2, drag-and-drop folders/images, keyboard shortcuts (`⌘/Ctrl+F`, `⌘⇧D`). |
| **CLI & Daemon** | Single Go binary (`cmd/pebble`) | Linux/Windows/macOS headless daemon (`pebble serve`), standalone Chromium `--app=` window launcher (`pebble open`), terminal chat (`pebble chat`), remote shell (`pebble ssh`), full JSON automation CLI. |

---

## Quick Start

### Option 1: Download a release (recommended)

Grab the latest signed macOS `.dmg`, Windows desktop `.zip` (`Pebble_<ver>_windows_*.zip`), Android `.apk`, or Linux/Windows/macOS CLI archive (`pebble_<ver>_*.tar.gz` / `.zip`) from the repository's **Releases** page.

On first launch, Pebble walks you through:
1. Detecting installed agent CLIs (`opencode`, `claude`, `codex`, `pi`, `dsh`, `agy`, `codebuddy`, `qoder`, `trae`, `grok`) and picking your default harness/model.
2. Starting a local peer or joining an existing device over LAN auto-discovery (mDNS + SAS) or an invite link.

### Option 2: Build and run from source

Requires **Go** (1.24+), **Node.js 22+** (for Web UI), and at least one supported agent CLI on `PATH`:

```bash
# 1. Build embedded Web UI and bin/pebble (plus bin/bot-hub compatibility symlink)
make web && make build

# 2. (Optional) Start from the example config
cp config/bots.example.json config/bots.json

# 3. Start Web UI, HTTP/SSE API, scheduler, and Peer Mesh
./bin/pebble serve
```

Open `http://127.0.0.1:3789` (or launch a standalone window via `./bin/pebble open`), or interact from the terminal:

```bash
./bin/pebble open
./bin/pebble chat assistant
./bin/pebble status
```

To build the native macOS app (`bin/Pebble.app`) or Android APK:

```bash
make app            # macOS SwiftUI app (bundles agent-desktop & agent-browser)
make android-native # Android Release APK
```

### Option 3: Connect another device (Peer Capability Mesh)

```bash
# On your primary machine: initialize or print a short-lived invite
./bin/pebble mesh init

# On a second computer: join via LAN discovery or invite link
./bin/pebble mesh join '<invite-link>'

# Open an authenticated remote shell over the mesh (zero port 22, zero authorized_keys)
./bin/pebble ssh <peer-name-or-id>
```

Mobile clients (iOS / iPadOS / Android) join automatically via LAN discovery + SAS approval or by scanning the QR code in **Settings → Connections & Devices**.

---

## Reference

<details>
<summary><b>MCP tools &amp; CLI superset:</b> 14 core MCP primitives, 35+ full tools, and <code>pebble</code> CLI</summary>

By default (`PEBBLE_MCP_TOOLSET=core`), `pebble mcp` exposes **14 core runtime primitives**:

| Tool | Purpose |
| --- | --- |
| `send_message` | Post visible Markdown text, images, or files to the user (also supports `NO_REPLY`). |
| `message_bot` | Delegate to another bot synchronously or asynchronously (`hop <= 4`). |
| `recall_memory` / `read_memory` / `save_memory` | Hybrid search, full read, and durable save across Pebble's Markdown memory scopes. |
| `search_history` / `recall_session` | Full-text search and sliced transcript recall across active and archived sessions. |
| `list_attachments` / `materialize_attachment` | Inspect and materialize historical CAS attachments to read-only local paths. |
| `open_stage` | Open a tab in the user's Stage UI (`file`, `files`, `desktop`, `task`, `browser`, `artifact`, `mcp-app`). |
| `send_card` | Post persistent inline confirmation, choice, or native Settings proposal cards. |
| `desktop_task` | Delegate multi-step GUI or visible-browser work to an isolated computer-use worker. |
| `request_takeover` | Suspend automation and hand control to the user in Remote Desktop until resumed. |
| `request_secret` | Prompt the user via a zero-persistence secret card (never enters chat history or LLM context). |

Set `PEBBLE_MCP_TOOLSET=full` to expose all 35+ tools (adding `forget_memory`, `node_exec`, `node_file`, `task_*`, `ripple_*`, and conditional `task_approve`). Computer-use workers (`PEBBLE_MCP_ROLE=computer_use`) are locked to a strict 4-tool allowlist.

**CLI commands:**
- `pebble serve` · `pebble chat [bot]` · `pebble status` · `pebble health`
- `pebble mesh id|init|join|listen|ping|relay` · `pebble ssh <peer>`
- `pebble mcp [--toolset core|full]`
- Full JSON automation superset: `pebble <bot|settings|session|cache|memory|stage|card|secret|task|ripple|worktree|routine|project|node|desktop> ...`

</details>

<details>
<summary><b>HTTP / SSE API</b> (default <code>127.0.0.1:3789</code>)</summary>

- `GET /` — Embedded multi-bot Web UI
- `GET /healthz`, `GET /api/health` — Liveness and runtime diagnostics
- `GET /api/events` — Real-time SSE stream with `hubEpoch` resync cursor
- `GET / POST /api/bots`, `GET / PATCH / DELETE /api/bots/{id}` — Bot lifecycle, model/harness/sandbox config, project focus
- `GET / POST /api/bots/{id}/messages`, `/message`, `/interrupt`, `/reset`, `/rotate` — Chat, steering, queuing, and session rotation
- `GET /api/sessions`, `GET /api/sessions/{sessionId}` — Full-text session search and sliced recall
- `GET / POST / PATCH / DELETE /api/memory` — Native Markdown memory, hybrid search, and Dream status
- `GET / POST /api/projects`, `/api/projects/{id}/context` — Multi-project Git sync and context injection
- `GET / PUT /api/settings`, `GET /api/models` — Defaults, permissions, and native model discovery
- `POST /hooks/{id}` — Authenticated external webhook wakeup

</details>

<details>
<summary><b>Project documentation</b></summary>

| Document | Covers |
| --- | --- |
| [`AGENTS.md`](AGENTS.md) | Repository layout, build & test verification matrix, and engineering rules. |
| [`DESIGN.md`](DESIGN.md) | Cross-platform visual design system, color tokens, typography, and motion specs. |
| [`docs/peer-capability-mesh.md`](docs/peer-capability-mesh.md) | Symmetric Peer Capability Mesh architecture (QUIC P2P, HLC event log, zero-proxy placement, durable actor). |
| [`docs/remote-desktop-v2.md`](docs/remote-desktop-v2.md) | Remote Desktop v2 hardware video pipeline, wire codec, and control protocol. |
| [`docs/memory-system.md`](docs/memory-system.md) | File-first Markdown memory engine, hybrid retrieval, and Dream consolidation. |
| [`docs/project-git-sync.md`](docs/project-git-sync.md) | Multi-device Git history sync and non-invasive snapshot rules. |
| [`apps/apple/README.md`](apps/apple/README.md) | Native SwiftUI client for macOS, iOS, and iPadOS. |
| [`config/bots.example.json`](config/bots.example.json) | Starter multi-bot configuration with scheduled routines. |

</details>

## Security

- **Zero-trust peer auth:** Mesh connections authenticate via Ed25519 `PeerID` mutual TLS 1.3 with post-quantum key exchange and live `ClusterManifest` revocation—no shared static cluster passwords and no exposed port 22.
- **No credential proxying:** CLI OAuth sessions and API keys remain strictly on the device where you logged in. Host-local runtime bindings never replicate across peers.
- **HTTP & webhook hardening:** Strict `Origin` and loopback `Host` validation defends against CSRF and DNS rebinding; non-loopback binds require `http.apiToken` (Bearer token or `SameSite=Strict`, `HttpOnly` cookie); `/hooks/{id}` verifies `http.webhookSecret` in constant time.
- **Secret & worker hygiene:** Config rewrites preserve `${VAR}` references on disk; `.pebble/context.json` is `0600` and blocked from file APIs, sync, and Git snapshots; `request_secret` never persists plaintext secrets; `computer_use` workers and `StreamSSH` sessions enforce strict allowlists and workspace path pinning.

## License

MIT — see [LICENSE](LICENSE).
