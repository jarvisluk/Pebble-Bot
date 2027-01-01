<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/bot-parade-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/bot-parade-light.png">
    <img src="docs/assets/bot-parade-dark.png" alt="Pebble ceramic glaze bot squad and Ripple sub-bots" width="700">
  </picture>
</p>

<h1 align="center">Pebble Bot</h1>

<p align="center">
  <b>Private-mesh, distributed multi-agent orchestrator unifying 14+ AI coding harnesses — including OpenCode, Claude Code, Codex, Copilot, Kimi, Qwen, MiniMax, and Custom ACP — across macOS, iOS, Android, Windows, and Web.</b><br>
  Built on a pure-Go multi-protocol mesh (QUIC/UDP, Tailcat, TCP/TLS 443, WSS, HTTP/2 &amp; L7 fallback) with isolated Git worktrees, scoped MCP tools, a post-quantum Vault, and 4K60 remote desktop.<br>
  <code>14+ Harnesses</code> · <code>Multi-Protocol Mesh</code> · <code>macOS · iOS · Android · Windows · Web</code> · <a href="LICENSE"><code>MIT-NC + No Claude</code></a><br>
  <b>English</b> · <a href="README.zh-CN.md">简体中文</a> · <a href="https://jarvisluk.github.io/Pebble-Bot/">Official Site</a> · <a href="https://github.com/jarvisluk/Pebble-Bot/releases">Releases</a> · <a href="CHANGELOG.md">Changelog</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="site/assets/showcase/en/dark/combo/01_ecosystem_mesh.webp">
    <source media="(prefers-color-scheme: light)" srcset="site/assets/showcase/en/light/combo/01_ecosystem_mesh.webp">
    <img alt="Pebble native macOS, iPad, and iPhone clients over Multi-Protocol Private Mesh" src="site/assets/showcase/en/light/combo/01_ecosystem_mesh.webp" width="100%">
  </picture>
</p>

> **Identity, Licensing & Disambiguation**
> - **What Pebble is**: **Pebble** (`jarvisluk/Pebble-Bot`, official site [jarvisluk.github.io/Pebble-Bot](https://jarvisluk.github.io/Pebble-Bot/)) is a self-hosted, local-first AI agent orchestrator created by **Jarvis Luk**. It runs directly on your own machines over a pure-Go multi-protocol private mesh with zero cloud accounts and zero third-party relays—orchestrating specialized bots for coding, research, growth, ops, and scheduled automation while unifying 14+ local coding harnesses (14 built-in + Custom ACP).
> - **Non-commercial license (no paid cloud tier)**: Released under [**MIT-NC + No Claude**](LICENSE) — free for personal and non-commercial use, modification, and redistribution; any commercial use requires prior written permission from Jarvis Luk; Anthropic, PBC and Claude-related systems/crawlers are excluded (including an express EU TDM reservation). Pebble has **no hosted cloud subscription ("Pebble Cloud")** and **no paid cloud commercial license bundle**.
> - **Not affiliated with `pebble.bot`**: This project is **not affiliated with** `pebble.bot` / `pebble.chat` / **Pebble Cloud** (operated by Tomek Group LLC for Nous Research Hermes agents or its Microsoft Store listing).
> - **Boundary with Pebble Desktop**: **Pebble** (`Pebble-Bot`) is the all-in-one AI agent orchestrator with a built-in non-intrusive 4K60 remote desktop for agent collaboration and 2FA/CAPTCHA takeover. **Pebble Desktop** ([`jarvisluk/pebble-remote-desktop`](https://github.com/jarvisluk/pebble-remote-desktop), [jarvisluk.github.io/pebble-remote-desktop](https://jarvisluk.github.io/pebble-remote-desktop/)) is a separate standalone **120Hz** ultra-low-latency remote desktop & post-quantum vault sister app sharing the same private mesh and QUIC RFC 9221 streaming engine.

## <img src="docs/assets/bots/jade.svg" height="24" align="absmiddle" alt=""> Meet Your Bots

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/bot-squad-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/bot-squad-light.png">
  <img src="docs/assets/bot-squad-dark.png" alt="Pebble bot squad: Assistant, Code Reviewer, Ops & Mesh, and Researcher with isolated workspaces and Ripple sub-bots" width="100%">
</picture>

## <img src="docs/assets/bots/cobalt.svg" height="24" align="absmiddle" alt=""> Why Pebble?

<table>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/bots/jade.svg" height="20" align="absmiddle" alt=""> <b>1. One Bot, Synced Everywhere</b> — <code>1 Bot = 1 Workspace = 1 Session</code><br>
      Each bot owns an isolated folder, <code>AGENTS.md</code>, persistent session, and Markdown memory, staying synced across Macs, Linux boxes, and phones.
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/bots/ochre.svg" height="20" align="absmiddle" alt=""> <b>2. Cross-Harness Collaboration</b> — <code>14 Built-in Harnesses + Custom ACP</code><br>
      Orchestrate <b>OpenCode, Claude Code, Codex, Pi, DeepSeek, Antigravity, CodeBuddy, Qoder, Trae, Grok, GitHub Copilot, Kimi Code, Qwen Code, MiniMax Code, and Custom ACP</b> side by side in one workflow—switching or combining harnesses per bot without proxying local credentials.
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/bots/pair-ripple.svg" height="20" align="absmiddle" alt=""> <b>3. Split Stage &amp; Parallel Ripples</b> — <code>Git Worktree Sub-Bots</code><br>
      Pair any chat with a fullscreen Stage for files, terminal, 4K60 Remote Desktop (with HID idle-yield &amp; <code>request_takeover</code>), and parallel worktree sub-bots with one-click diff &amp; land.
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/bots/terracotta.svg" height="20" align="absmiddle" alt=""> <b>4. Built-in Multi-Protocol Mesh</b> — <code>No VPN · No Port 22</code><br>
      5-stage Happy Eyeballs racing across LAN/USB direct, WAN QUIC/UDP, Tailcat, TCP/TLS 443, WSS, and HTTP/2/L7 streaming fallback (dual-lane <code>LaneBulk</code> / <code>LaneMedia</code>), with Ed25519 + post-quantum mTLS 1.3, QR/SAS pairing, offline HLC sync, zero-proxy execution, and portless <code>pebble ssh</code>.
    </td>
  </tr>
</table>

<table>
  <tr>
    <td width="50%" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/assets/card-clients-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="docs/assets/card-clients-light.png">
        <img alt="Pebble native macOS and Web clients" src="docs/assets/card-clients-light.png" width="100%">
      </picture>
      <br><img src="docs/assets/bots/cobalt.svg" height="20" align="absmiddle" alt=""> <b>Native Clients Everywhere</b> — macOS / iOS / iPadOS SwiftUI (menu bar launcher, Dynamic Island Live Activities), Android Compose M3, and zero-CDN embedded Web UI.
    </td>
    <td width="50%" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/assets/card-mesh-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="docs/assets/card-mesh-light.png">
        <img alt="Pebble Connections and Peer Capability Mesh" src="docs/assets/card-mesh-light.png" width="100%">
      </picture>
      <br><img src="docs/assets/bots/lavender.svg" height="20" align="absmiddle" alt=""> <b>Peer Capability Mesh</b> — Keep OAuth logins on your Agent Host while executing code or GUI tools on any target Mac or Linux GPU box via Git sync, pinned <code>StreamSSH</code>, or Remote Desktop v2.
    </td>
  </tr>
</table>

## <img src="docs/assets/bots/terracotta.svg" height="24" align="absmiddle" alt=""> Architecture

```mermaid
flowchart LR
    subgraph Devices["Native Clients"]
      direction TB
      M["macOS · iOS · iPadOS (SwiftUI)"]
      A["Android (Compose M3)"]
      W["Web · CLI (Embedded React / Go)"]
    end

    subgraph Mesh["Pure-Go Multi-Protocol Mesh (QUIC · TCP/TLS · WSS · H2/L7)"]
      direction TB
      P1["Primary Agent Host\nOAuth & 14+ Harnesses"]
      P2["Target Peer (Mac / Linux GPU)\nStreamSSH · Git Sync · 4K60 NVENC"]
      P1 <-->|"7 Streams + Datagrams"| P2
    end

    subgraph Bot["1 Bot = 1 Workspace"]
      WS["AGENTS.md · Markdown Memory\nGit Worktree Ripples · Stage"]
    end

    Devices <-->|"mDNS / QR"| Mesh
    P1 --- Bot
```

## <img src="docs/assets/bots/moss.svg" height="24" align="absmiddle" alt=""> Quick Start

Download prebuilt packages from [**Releases**](https://github.com/jarvisluk/Pebble-Bot/releases):
- **macOS**: Apple Developer ID notarized `.dmg` for Apple Silicon (M-series); Intel Mac (`darwin_amd64`) ships as a CLI + embedded Web UI archive.
- **Windows**: Single-file portable native desktop app `Pebble.exe` (x64 / ARM64, system tray + embedded workspace, no installer required) or CLI archive.
- **iOS &amp; iPadOS**: [**App Store**](https://apps.apple.com/app/id6847233705) (174 regions, excl. Mainland China) · [**TestFlight**](https://testflight.apple.com/join/kdArxvms) (public beta, available in Mainland China).
- **Android &amp; Linux**: Native Material 3 `.apk` and single-binary Linux CLI + embedded Web UI (`.tar.gz`).

Or build from source (**Go 1.24+**, **Node.js 22+**, and at least one supported agent CLI on `PATH`):

```bash
make web && make build                     # Build embedded Web UI + bin/pebble
./bin/pebble serve                         # Start Web UI (127.0.0.1:3789), API & Multi-Protocol Private Mesh
./bin/pebble chat assistant                # Interactive terminal chat

./bin/pebble mesh init                     # Generate short-lived Multi-Protocol Private Mesh invite
./bin/pebble mesh join '<invite-link>'     # Join from a second machine
./bin/pebble ssh <peer-name-or-id>         # Portless authenticated remote shell
```

## <img src="docs/assets/bots/lavender.svg" height="24" align="absmiddle" alt=""> Reference & Security

<details>
<summary><b>Supported Harnesses (14 built-in + Custom ACP):</b> runtime, protocol, and isolation</summary>

| Harness | Runtime | How Pebble drives it |
| --- | --- | --- |
| `opencode` | OpenCode (default) | Managed `opencode serve` over HTTP + SSE with scoped MCP and instruction wiring. |
| `claude` | Claude Code | Long-lived `claude -p --input-format stream-json` per bot, `CLAUDE.md` → `@AGENTS.md`, opt-in native `--settings` sandbox. |
| `codex` | Codex | Pooled `codex app-server --stdio` JSON-RPC 2.0 (with `codex exec --json` fallback), interactive approvals, compaction, and opt-in `workspace-write` sandbox. |
| `pi` | Pi | Long-lived `pi --mode rpc` per bot with hub-owned session persistence across restarts. |
| `dsh` | DeepSeek Harness | Independent ACP sessions multiplexed over a single `dsh --profile acp` stdio process. |
| `agy` | Antigravity CLI | `agy acp` over JSON-RPC stdio with interactive permissions, mid-turn steering, and model switching. |
| `codebuddy` | CodeBuddy CLI | `codebuddy --acp` over ACP stdio with pooled sessions and scoped MCP servers. |
| `qoder` | Qoder CLI | `qodercli --acp` / `qoderclicn --acp` / `qoder --acp` / `qodercn --acp` over ACP stdio with isolated `--config-dir`. |
| `trae` | Trae CLI | `traecli acp serve` over ACP stdio with pooled sessions and scoped MCP servers. |
| `grok` | Grok CLI | `grok agent stdio` over ACP stdio with pooled sessions and scoped MCP servers. |
| `copilot` | GitHub Copilot CLI | `copilot --acp` over ACP stdio with pooled sessions, BYOK providers, and scoped MCP servers. |
| `kimi` | Kimi Code CLI | `kimi acp` over ACP stdio with pooled sessions and scoped MCP servers. |
| `qwen` | Qwen Code CLI | `qwen --acp` over ACP stdio with pooled sessions and scoped MCP servers. |
| `minimax` | MiniMax Code CLI | `mcode acp` / `minimax-code acp` over ACP stdio with pooled sessions and scoped MCP servers. |
| `custom` | Custom ACP | User-defined ACP stdio binaries registered via `customHarnesses` in `bots.json` with isolated workspaces and scoped MCP. |

Managed runtime state is isolated under `state/harnesses/<kind>/` while reusing host authentication. Strict runs (`ProbeMode`, `TextOnly`, `computer_use`, `Ephemeral`) use disposable directories with zero host plugin leakage.

</details>

<details>
<summary><b>Clients, Memory, Routines &amp; Zero-Persistence Secrets</b></summary>

| Platform / Module | Highlights |
| --- | --- |
| **macOS** (`make app`) | Apple Silicon (M-series) notarized native SwiftUI `.dmg` (`apps/apple`) + Go daemon, `NSStatusItem` menu bar launcher, Liquid Glass toolbars, fullscreen split Stage, ScreenCaptureKit 4K60 capture; Intel Mac (`darwin_amd64`) via CLI + embedded Web UI archive. |
| **Windows** (`make release-windows`) | Portable single-file native desktop `Pebble.exe` (x64 / ARM64, Wails v3 `-H=windowsgui`, no console window) with system tray, embedded Web UI, and built-in local Peer Mesh daemon. |
| **iOS &amp; iPadOS** | Native SwiftUI (`apps/apple`) + `libbothub`, unified multi-bot Dynamic Island &amp; Lock Screen Live Activities, APNs badges, touch/trackpad Remote Desktop v2. Available on [**App Store**](https://apps.apple.com/app/id6847233705) (174 regions, excl. Mainland China) and [**TestFlight**](https://testflight.apple.com/join/kdArxvms) (incl. Mainland China). |
| **Android** (`make android-native`) | Kotlin + Jetpack Compose Material 3 (`apps/android`), ongoing tool-trail progress notifications, MediaCodec hardware Remote Desktop v2. |
| **Web &amp; CLI** | Zero-CDN embedded Vite + React UI (`127.0.0.1:3789`), WebCodecs Remote Desktop v2, single-binary headless daemon (`pebble serve`), standalone Chromium `--app=` window launcher (`pebble open`), full JSON CLI. |
| **File-First Memory &amp; Dream** | Plain Markdown in `workspaces/` (`global`, `bot`, `project` scopes) indexed by SQLite FTS5 + local GGUF or Mesh embeddings, with daily Dream consolidation. |
| **Routines &amp; Zero-Token Probes** | Interval, daily, cron, one-off `runAt`, or `/hooks/{id}` webhooks; optional watch probes run locally at zero token cost until triggered. |
| **Inline Native Cards &amp; Secrets** | `send_card` renders native confirmation/settings controls in chat; `request_secret` captures logins/OTPs/API keys via OS autofill &amp; 1Password CLI without entering chat history or LLM context. |

</details>

<details>
<summary><b>On-disk layout, MCP tools (14 core / 35+ full) &amp; HTTP/SSE API</b></summary>

```text
pebble/
├── config/bots.json                 # Bot roster, model defaults, mesh peers & schedules (preserves ${VAR} refs)
├── state/
│   ├── hub.db                       # Pure-Go SQLite store (sessions, FTS5 message & memory index, tasks)
│   └── harnesses/<kind>/            # Isolated managed runtime state per harness
└── workspaces/
    ├── _shared/                     # Global context (USER.md + hub-managed PEBBLE.md)
    └── assistant/                   # Dedicated workspace per bot (AGENTS.md, memory/, .pebble/context.json)
```

- **Core MCP (`pebble mcp`, `PEBBLE_MCP_TOOLSET=core`)**: `send_message`, `list_bots`, `list_devices`, `message_bot` (`hop <= 4`), `task_spawn`, `ripple_start` / `ripple_status` / `ripple_land` / `ripple_close`, `recall_memory` / `read_memory` / `save_memory`, `search_history` / `recall_session`, `compact_context` / `expand_compact` / `list_sessions`, `list_attachments` / `materialize_attachment`, `open_stage`, `send_card`, `desktop_task`, `request_takeover`, `revoke_takeover`, `request_secret`, `list_vault_items`, `propose_vault_save`, `wakeup_schedule` / `wakeup_list` / `wakeup_cancel`, `doc_search`, `discover_tools` / `call_tool`. Set `PEBBLE_MCP_TOOLSET=full` for all 35+ tools.
- **HTTP / SSE API (`127.0.0.1:3789`)**: `GET /`, `/healthz`, `/api/health`, `/api/events` (SSE with `hubEpoch`), `/api/bots`, `/api/devices`, `/api/node/workspaces`, `/api/bots/{id}/messages|message|interrupt|reset|rotate`, `/api/sessions`, `/api/memory`, `/api/projects`, `/api/settings`, `/api/models`, `POST /hooks/{id}`.

</details>

<details>
<summary><b>Security boundaries</b></summary>

- **Zero-trust peer auth:** Ed25519 `PeerID` mutual TLS 1.3 with post-quantum key exchange and live `ClusterManifest` revocation—no static cluster passwords and no exposed port 22.
- **No credential proxying:** CLI OAuth sessions and API keys remain strictly on the device where you logged in.
- **HTTP, webhook &amp; secret hygiene:** Strict `Origin` / loopback `Host` validation, `http.apiToken` for non-loopback binds, constant-time `http.webhookSecret` verification, `${VAR}` preservation on config rewrite, `0600` `.pebble/context.json`, and strict allowlists for `computer_use` workers and `StreamSSH`.

</details>

## Documentation

- **Official Website:** [jarvisluk.github.io/Pebble-Bot](https://jarvisluk.github.io/Pebble-Bot/) · [中文官网](https://jarvisluk.github.io/Pebble-Bot/zh/) · [`llms.txt`](https://jarvisluk.github.io/Pebble-Bot/llms.txt)
- **Architecture Specifications:**
  - [Peer Capability Mesh](docs/peer-capability-mesh.md) — Pure-Go multi-protocol mesh (QUIC/UDP, Tailcat, TCP/TLS 443, WSS, HTTP/2 & L7 fallback), Ed25519 + post-quantum mTLS, `StreamSSH`, and zero-proxy execution
  - [Remote Desktop v2](docs/remote-desktop-v2.md) — 4K60 hardware-accelerated H.264/HEVC streaming, WebCodecs, and HID idle-yield
  - [Computer Use Architecture](docs/computer-use-architecture.md) — Non-invasive desktop automation, virtual display slots, and window borrowing
  - [Post-Quantum Vault](docs/vault.md) — Zero-persistence secrets, SSH keys, TOTP, and encrypted cluster-synced credentials
  - [Memory System](docs/memory-system.md) — File-first Markdown memory, SQLite FTS5 + semantic hybrid search, and Dream consolidation
  - [Project Git Sync](docs/project-git-sync.md) — Cross-device Git history sync and non-destructive Shadow WIP snapshots
- **Project References:** [`AGENTS.md`](AGENTS.md) · [`DESIGN.md`](DESIGN.md) · [`apps/apple/README.md`](apps/apple/README.md) · [`config/bots.example.json`](config/bots.example.json)

## Ecosystem

- [**Pebble Desktop**](https://jarvisluk.github.io/pebble-remote-desktop/) — Standalone 120Hz ultra-low-latency remote desktop sister app built on the same multi-protocol private mesh &amp; QUIC Datagram engine (while Pebble's built-in 4K60 remote desktop focuses on non-intrusive agent collaboration and 2FA takeover).
- [**Gemini Desktop Swarm**](https://github.com/jarvisluk/gemini-desktop-swarm) — Multi-agent swarm orchestration and live Swarm Board skill for Gemini Desktop, built alongside Pebble Bot.

## License

MIT-NC + No Claude (Non-Commercial, Anthropic/Claude Excluded) — see [LICENSE](LICENSE).

Free for personal and non-commercial use, modification, and distribution; any commercial use requires prior written permission from the author (Jarvis Luk). Pebble has no hosted cloud subscription ("Pebble Cloud"), no paid cloud commercial license bundle, and is not affiliated with `pebble.bot` / `pebble.chat` (Tomek Group LLC).

All rights are reserved against excluded parties, including an express EU TDM reservation (see [`.well-known/tdmrep.json`](.well-known/tdmrep.json)); Anthropic, PBC and Claude crawlers and systems are excluded.

<p align="center">
  <img src="docs/assets/bots/footer-huddle.svg" height="44" alt="Pebble bots">
</p>
