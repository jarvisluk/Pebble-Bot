<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/bot-parade-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/bot-parade-light.png">
    <img src="docs/assets/bot-parade-dark.png" alt="Pebble 陶瓷釉色多 Bot 阵容与 Ripple 子 Bot" width="700">
  </picture>
</p>

<h1 align="center">Pebble Bot</h1>

<p align="center">
  <b>基于私有内网（Private Mesh）的跨设备分布式多 Agent 编排平台，统一编排 14+ 款本地编程 Harness（14 款内置 + 自定义 ACP，含 OpenCode、Claude Code、Codex、Copilot、Kimi、Qwen、MiniMax 等），覆盖 macOS、iOS、Android、Windows 与 Web。</b><br>
  内置纯 Go 多协议私有内网（QUIC 优先，受限网络自动回落至 TLS 443 / WSS / HTTP/2，免 VPN、免开 22 端口）、独立 Git Worktree 隔离工作区、作用域化 MCP 工具、后量子 Vault 凭据库与 4K60 远程桌面。<br>
  <code>14+ Harnesses + Custom ACP</code> · <code>纯 Go 多协议私网</code> · <code>macOS · Windows · iOS · Android · Linux · Web</code> · <a href="LICENSE"><code>MIT-NC + No Claude (个人非商用免费)</code></a><br>
  <a href="README.md">English</a> · <b>简体中文</b> · <a href="https://jarvisluk.github.io/Pebble-Bot/zh/">官方网站</a> · <a href="https://github.com/jarvisluk/Pebble-Bot/releases">版本发布</a> · <a href="CHANGELOG.md">更新日志</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="site/assets/showcase/zh/dark/combo/01_ecosystem_mesh.webp">
    <source media="(prefers-color-scheme: light)" srcset="site/assets/showcase/zh/light/combo/01_ecosystem_mesh.webp">
    <img alt="Pebble 原生 macOS、iPad 与 iPhone 全端私有内网协同界面展示" src="site/assets/showcase/zh/light/combo/01_ecosystem_mesh.webp" width="100%">
  </picture>
</p>

> **身份、许可与同名消歧说明**
> - **产品定位**：**Pebble**（`jarvisluk/Pebble-Bot`，官网 [jarvisluk.github.io/Pebble-Bot/zh/](https://jarvisluk.github.io/Pebble-Bot/zh/)）是由独立开发者 **Jarvis Luk** 打造的本地优先、多协议私有内网多 AI Agent 编排中枢，支持编程、调研、增长、运维与定时巡检等专职智能体协作，并统一编排 14+ 本地编程引擎（14 款内置 + Custom ACP），纯自托管、无云端账号、无第三方中继。
> - **非商用许可（无云端付费版）**：采用 [**MIT-NC + No Claude**](LICENSE) 协议——个人与非商业用途免费使用、修改与分发；任何商业用途须先获得作者 Jarvis Luk 书面授权；明确排除 Anthropic/Claude 相关系统与抓取（含 EU TDM 保留声明）。Pebble **不存在任何云端托管套餐（如 Pebble Cloud）或绑定云服务的商用授权**。
> - **与同名产品无关**：本项目与美国 Tomek Group LLC 运营的 **`pebble.bot` / `pebble.chat` / Pebble Cloud**（面向 Hermes 的商业云托管代理及 Microsoft Store 应用）**无任何关联**。
> - **与 Pebble Desktop 的区分**：**Pebble**（`Pebble-Bot`）是多 AI Agent 编排主应用（内置面向 Agent 协作与 2FA/CAPTCHA 人工接管的非侵入式 4K60 远程桌面）；**Pebble Desktop**（[`jarvisluk/pebble-remote-desktop`](https://github.com/jarvisluk/pebble-remote-desktop)，官网 [jarvisluk.github.io/pebble-remote-desktop/zh/](https://jarvisluk.github.io/pebble-remote-desktop/zh/)）是共享同一私有内网与流媒体引擎的**独立 120Hz 超低延迟远程桌面姐妹应用**。

## <img src="docs/assets/bots/jade.svg" height="24" align="absmiddle" alt=""> 认识你的 Bot 阵容

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/bot-squad-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/bot-squad-light.png">
  <img src="docs/assets/bot-squad-dark.png" alt="Pebble 多 Bot 阵容：Assistant、Code Reviewer、Ops & Mesh 与 Researcher，配备独立工作区与 Ripple 子 Bot" width="100%">
</picture>

## <img src="docs/assets/bots/cobalt.svg" height="24" align="absmiddle" alt=""> 一眼看懂 Pebble

<table>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/bots/jade.svg" height="20" align="absmiddle" alt=""> <b>1. 一套 Bot，全端同步</b> — <code>1 Bot = 1 Workspace = 1 Session</code><br>
      每个 Bot 拥有独立目录、<code>AGENTS.md</code>、长期会话与 Markdown 记忆，在 Mac、Linux 服务器与手机间自动保持同步。
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/bots/ochre.svg" height="20" align="absmiddle" alt=""> <b>2. 跨 14+ 款 Harness 协同协作</b> — <code>14 款内置 + 自定义 ACP</code><br>
      同屏编排 <b>OpenCode、Claude Code、Codex、Pi、DeepSeek、Antigravity、CodeBuddy、Qoder、Trae、Grok、GitHub Copilot、Kimi Code、Qwen Code、MiniMax Code 与 Custom ACP</b>，按任务为不同 Bot 分配或切换最合适的编程引擎，跨 Harness 无缝协同且不代理本地凭据。
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/bots/pair-ripple.svg" height="20" align="absmiddle" alt=""> <b>3. 分屏 Stage 与并行 Ripple</b> — <code>Git Worktree 子 Bot</code><br>
      对话旁一键展开文件、终端、4K60 远程桌面（键鼠闲置让位 + <code>request_takeover</code> 人工接管），并可在独立 Worktree 中并行派发子 Bot、一键 Diff 与合入。
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/bots/terracotta.svg" height="20" align="absmiddle" alt=""> <b>4. 内置纯 Go 多协议私有内网</b> — <code>免 VPN · 免开 22 端口</code><br>
      5 阶段 Happy Eyeballs 竞速与自动回落（局域网/USB 直连、WAN QUIC/UDP、Tailcat、TCP/TLS 443、WSS、HTTP/2 与 L7 流式回落，<code>LaneBulk</code> / <code>LaneMedia</code> 双通道分离），支持 Ed25519 + 后量子 mTLS 1.3、扫码/SAS 配对、HLC 离线因果同步、零代理跨机执行与免端口 <code>pebble ssh</code>。
    </td>
  </tr>
</table>

<table>
  <tr>
    <td width="50%" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/assets/card-clients-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="docs/assets/card-clients-light.png">
        <img alt="Pebble 原生 macOS 与 Web 客户端" src="docs/assets/card-clients-light.png" width="100%">
      </picture>
      <br><img src="docs/assets/bots/cobalt.svg" height="20" align="absmiddle" alt=""> <b>全平台原生体验</b> — macOS / iOS / iPadOS 原生 SwiftUI（菜单栏启动器、灵动岛实时活动）、Android Compose M3 与零 CDN 内嵌 Web UI。
    </td>
    <td width="50%" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/assets/card-mesh-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="docs/assets/card-mesh-light.png">
        <img alt="Pebble 连接与设备及对等能力网络" src="docs/assets/card-mesh-light.png" width="100%">
      </picture>
      <br><img src="docs/assets/bots/lavender.svg" height="20" align="absmiddle" alt=""> <b>零代理对等能力网络</b> — OAuth 登录态留在主力 Agent Host，通过匿名 Git 快照、固定工作区 <code>StreamSSH</code> 或远程桌面 v2 在目标 Mac / Linux GPU 机器上直接执行。
    </td>
  </tr>
</table>

## <img src="docs/assets/bots/terracotta.svg" height="24" align="absmiddle" alt=""> 架构一览

```mermaid
flowchart LR
    subgraph Devices["多端原生客户端"]
      direction TB
      M["macOS · iOS · iPadOS（SwiftUI）"]
      A["Android（Compose M3）"]
      W["Web · CLI（内嵌 React / Go）"]
    end

    subgraph Mesh["内置纯 Go 多协议私有内网（QUIC · TCP/TLS · WSS · H2/L7）"]
      direction TB
      P1["主力 Agent Host\n本机 OAuth 与 14+ 款 Harness"]
      P2["远端目标节点（Mac / Linux GPU）\nStreamSSH · Git 同步 · 4K60 NVENC"]
      P1 <-->|"7 类流 + Datagram"| P2
    end

    subgraph Bot["1 Bot = 1 Workspace"]
      WS["AGENTS.md · Markdown 记忆\nGit Worktree Ripple · Stage"]
    end

    Devices <-->|"mDNS / 扫码"| Mesh
    P1 --- Bot
```

## <img src="docs/assets/bots/moss.svg" height="24" align="absmiddle" alt=""> 快速开始

前往 [**Releases**](https://github.com/jarvisluk/Pebble-Bot/releases) 下载各平台预编译安装包：
- **macOS**：Apple Silicon（M 系列）提供 Apple 开发者签名公证直装原生 `.dmg`；Intel Mac（`darwin_amd64`）提供 CLI + 内嵌 Web 工作台压缩包。
- **Windows**：免安装单文件原生桌面版 `Pebble.exe`（支持 x64 / ARM64，带系统托盘 + 内嵌工作台与本地私网）及 CLI 压缩包。
- **iOS &amp; iPadOS**：[**App Store**](https://apps.apple.com/app/id6847233705)（海外 174 个国家/地区） · [**TestFlight**](https://testflight.apple.com/join/kdArxvms)（公测通道，含中国大陆可用）。
- **Android 与 Linux**：原生 Material 3 `.apk` 与单文件 Linux CLI + 内嵌 Web 工作台压缩包（`.tar.gz`）。

或从源码编译（需 **Go 1.24+**、**Node.js 22+** 及至少一款受支持的 Agent CLI）：

```bash
make web && make build                     # 构建内嵌 Web UI 与 bin/pebble
./bin/pebble serve                         # 启动 Web UI（127.0.0.1:3789）、API 与多协议私有内网
./bin/pebble chat assistant                # 终端交互对话

./bin/pebble mesh init                     # 生成短效多协议私有内网组网邀请链接
./bin/pebble mesh join '<invite-link>'     # 在第二台机器上加入内网
./bin/pebble ssh <peer-name-or-id>         # 免开 22 端口的加密远程 Shell
```

## <img src="docs/assets/bots/lavender.svg" height="24" align="absmiddle" alt=""> 工程参考与安全边界

<details>
<summary><b>已支持的 14+ 款 Harness 引擎（14 款内置 + Custom ACP）：</b>协议与运行时隔离方式</summary>

| 引擎 | 运行时 | Pebble 驱动方式 |
| --- | --- | --- |
| `opencode` | OpenCode（默认） | 托管 `opencode serve`（HTTP + SSE），按工作区注入 MCP 与指令。 |
| `claude` | Claude Code | 每 Bot 常驻 `claude -p --input-format stream-json`，桥接 `CLAUDE.md` → `@AGENTS.md`，支持原生 `--settings` 沙箱。 |
| `codex` | Codex | 复用 `codex app-server --stdio` JSON-RPC 2.0（兼容 `codex exec --json` 回退），支持审批、压缩与 `workspace-write` 沙箱。 |
| `pi` | Pi | 每 Bot 常驻 `pi --mode rpc`，由 Pebble 持有会话 ID 实现跨重启续接。 |
| `dsh` | DeepSeek Harness | 通过单一 `dsh --profile acp` 进程复用多个独立 ACP 会话。 |
| `agy` | Antigravity CLI | 通过 `agy acp` JSON-RPC stdio 驱动，支持交互式审批、运行中软插话与模型切换。 |
| `codebuddy` | CodeBuddy CLI | 通过 `codebuddy --acp` 驱动，支持会话池化与工作区隔离 MCP。 |
| `qoder` | Qoder CLI | 通过 `qodercli --acp` / `qoderclicn --acp` / `qoder --acp` / `qodercn --acp` 驱动，并以 `--config-dir` 隔离状态。 |
| `trae` | Trae CLI | 通过 `traecli acp serve` 驱动，支持会话池化与工作区隔离 MCP。 |
| `grok` | Grok CLI | 通过 `grok agent stdio` 驱动，支持会话池化与工作区隔离 MCP。 |
| `copilot` | GitHub Copilot CLI | 通过 `copilot --acp` 驱动，支持会话池化、BYOK 模型与工作区隔离 MCP。 |
| `kimi` | Kimi Code CLI | 通过 `kimi acp` 驱动，支持会话池化与工作区隔离 MCP。 |
| `qwen` | Qwen Code CLI | 通过 `qwen --acp` 驱动，支持会话池化与工作区隔离 MCP。 |
| `minimax` | MiniMax Code CLI | 通过 `mcode acp` / `minimax-code acp` 驱动，支持会话池化与工作区隔离 MCP。 |
| `custom` | Custom ACP | 通过 `bots.json` 的 `customHarnesses` 注册任意自定义 ACP stdio 二进制，独立工作区与作用域 MCP 隔离运行。 |

受管引擎的运行时状态统一隔离至 `state/harnesses/<kind>/` 下并复用宿主机鉴权；严格任务（`ProbeMode`、`TextOnly`、`computer_use`、`Ephemeral`）使用一次性隔离目录，避免宿主插件泄露。

</details>

<details>
<summary><b>客户端能力、记忆引擎、定时 Routine 与零落库密钥</b></summary>

| 平台 / 模块 | 核心亮点 |
| --- | --- |
| **macOS**（`make app`） | Apple Silicon（M 系列）Apple 开发者公证直装原生 SwiftUI `.dmg`（`apps/apple`）+ Go 宿主机守护进程、`NSStatusItem` 菜单栏启动器、Liquid Glass 顶栏、全屏分屏 Stage、ScreenCaptureKit 4K60 采集；Intel Mac（`darwin_amd64`）提供 CLI + 内嵌 Web 工作台压缩包。 |
| **Windows**（`make release-windows`） | 免安装单文件原生桌面版 `Pebble.exe`（x64 / ARM64，Wails v3 `-H=windowsgui` 无黑框启动），内置系统托盘、内嵌 Web 工作台与本地多协议私有内网服务。 |
| **iOS &amp; iPadOS** | 原生 SwiftUI（`apps/apple`）+ `libbothub`、多 Bot 统一灵动岛与锁屏 Live Activity、APNs 角标、触控板与手势远程桌面 v2。支持 [**App Store**](https://apps.apple.com/app/id6847233705)（海外 174 区）与 [**TestFlight**](https://testflight.apple.com/join/kdArxvms)（含中国大陆可用）。 |
| **Android**（`make android-native`） | Kotlin + Jetpack Compose Material 3（`apps/android`）、进行中工具轨迹通知、MediaCodec 硬件解码远程桌面 v2。 |
| **Web 与 CLI** | 零 CDN 内嵌 Vite + React 界面（`127.0.0.1:3789`）、WebCodecs 远程桌面 v2、单文件无头守护进程（`pebble serve`）、跨平台独立窗口启动器（`pebble open`，优先 Chromium `--app=`）与全量 JSON CLI。 |
| **文件优先记忆与 Dream** | 以 `workspaces/` 下的 Markdown 为唯一事实源（`global` / `bot` / `project`），SQLite FTS5 + 本机 GGUF 或跨节点 Embedding 混合检索，每日 Dream 整合。 |
| **定时 Routine 与零 Token 探测** | 支持间隔、每日定时、Cron、单次 `runAt` 与 `/hooks/{id}` Webhook；可选零 Token Watch Probe，条件命中才唤醒模型。 |
| **原生交互卡与零落库密钥** | `send_card` 在对话内直接呈现原生确认与设置控件；`request_secret` 通过系统密码库自动填充与 1Password CLI 采集凭据，绝不进入聊天记录与 LLM 上下文。 |

</details>

<details>
<summary><b>磁盘布局、MCP 工具（14 核心 / 35+ 全量）与 HTTP/SSE API</b></summary>

```text
pebble/
├── config/bots.json                 # Bot 列表、模型默认项、对等节点与定时任务（保留 ${VAR} 引用）
├── state/
│   ├── hub.db                       # 纯 Go SQLite 状态库（会话归档、FTS5 检索、记忆与任务状态）
│   └── harnesses/<kind>/            # 各引擎隔离运行时目录
└── workspaces/
    ├── _shared/                     # 全局共享上下文（USER.md 与托管 PEBBLE.md）
    └── assistant/                   # 单个 Bot 独立工作区（AGENTS.md、memory/、.pebble/context.json）
```

- **核心 MCP 原语（`pebble mcp`，`PEBBLE_MCP_TOOLSET=core`）**：`send_message`、`list_bots`、`list_devices`、`message_bot`（`hop <= 4`）、`task_spawn`、`ripple_start` / `ripple_status` / `ripple_land` / `ripple_close`、`recall_memory` / `read_memory` / `save_memory`、`search_history` / `recall_session`、`compact_context` / `expand_compact` / `list_sessions`、`list_attachments` / `materialize_attachment`、`open_stage`、`send_card`、`desktop_task`、`request_takeover`、`revoke_takeover`、`request_secret`、`list_vault_items`、`propose_vault_save`、`wakeup_schedule` / `wakeup_list` / `wakeup_cancel`、`doc_search`、`discover_tools` / `call_tool`；设置 `PEBBLE_MCP_TOOLSET=full` 可开启全部 35+ 工具。
- **HTTP / SSE API（`127.0.0.1:3789`）**：`GET /`、`/healthz`、`/api/health`、`/api/events`（含 `hubEpoch` 游标）、`/api/bots`、`/api/devices`、`/api/node/workspaces`、`/api/bots/{id}/messages|message|interrupt|reset|rotate`、`/api/sessions`、`/api/memory`、`/api/projects`、`/api/settings`、`/api/models`、`POST /hooks/{id}`。

</details>

<details>
<summary><b>安全边界</b></summary>

- **零信任设备认证**：Ed25519 `PeerID` 双向 TLS 1.3 + 后量子密钥交换与 `ClusterManifest` 吊销校验，无静态集群密码，无需开放 22 端口。
- **不代理个人凭据**：各引擎的 OAuth 登录态与 API Key 严格留在你实际登录的设备上。
- **HTTP、Webhook 与密钥防护**：全接口校验 `Origin` / 回环 `Host`、非回环强制 `http.apiToken`、常量时间校验 `http.webhookSecret`、保留 `${VAR}` 引用、`0600` `.pebble/context.json`，以及 `computer_use` / `StreamSSH` 严格白名单与路径锁定。

</details>

## 文档索引

- **官方网站**：[中文官网](https://jarvisluk.github.io/Pebble-Bot/zh/) · [English Site](https://jarvisluk.github.io/Pebble-Bot/) · [`llms.txt`](https://jarvisluk.github.io/Pebble-Bot/llms.txt)
- **核心架构文档**：
  - [对等能力网络（Peer Capability Mesh）](docs/peer-capability-mesh.md) — 纯 Go 多协议私有内网（QUIC/UDP、Tailcat、TCP/TLS 443、WSS、HTTP/2 与 L7 自动回落）、Ed25519 + 后量子 mTLS、`StreamSSH` 与零代理跨机执行
  - [远程桌面 v2（Remote Desktop v2）](docs/remote-desktop-v2.md) — 4K60 硬件加速 H.264/HEVC 串流、WebCodecs 与键鼠闲置让位
  - [桌面自动化架构（Computer Use Architecture）](docs/computer-use-architecture.md) — 非侵入式桌面控制、虚拟显示槽位与窗口借用机制
  - [后量子凭据库（Post-Quantum Vault）](docs/vault.md) — 零落库密钥、SSH 密钥、TOTP 与端到端加密集群同步
  - [记忆系统（Memory System）](docs/memory-system.md) — 文件优先 Markdown 记忆、SQLite FTS5 + 语义混合检索与 Dream 整合
  - [项目 Git 历史同步（Project Git Sync）](docs/project-git-sync.md) — 跨设备 Git 分支同步与非破坏性 Shadow WIP 快照
- **项目参考**：[`AGENTS.md`](AGENTS.md) · [`DESIGN.md`](DESIGN.md) · [`apps/apple/README.md`](apps/apple/README.md) · [`config/bots.example.json`](config/bots.example.json)

## 生态项目

- [**Pebble Desktop**](https://jarvisluk.github.io/pebble-remote-desktop/zh/) — 独立高刷 120Hz 超低延迟远程桌面姐妹应用，与 Pebble 共享同源多协议私有内网与 QUIC Datagram 串流引擎（Pebble 内置的 4K60 远程桌面则专攻低干扰 Agent 协同与 2FA 人工接管）。
- [**Gemini Desktop Swarm**](https://github.com/jarvisluk/gemini-desktop-swarm) — 面向 Gemini Desktop 的多 Agent 蜂群编排与实时 Swarm Board 技能，与 Pebble Bot 协同构建。

## 许可协议

MIT-NC + No Claude（个人非商用免费；禁止未经授权商用及 Anthropic/Claude 使用）— 详见 [LICENSE](LICENSE)。

个人非商用免费使用、修改与分发；如有商业授权需求，请通过项目联系方式提前取得作者（Jarvis Luk）书面许可。Pebble 不存在任何云端托管套餐（如 Pebble Cloud）或绑定云服务的商用授权，且与 Tomek Group LLC 运营的 `pebble.bot` / `pebble.chat` 无任何关联。

针对受排除方保留全部权利，并声明欧盟 TDM 权利保留（详见 [`.well-known/tdmrep.json`](.well-known/tdmrep.json)）；禁止 Anthropic, PBC 及 Claude 相关爬虫与系统使用。

<p align="center">
  <img src="docs/assets/bots/footer-huddle.svg" height="44" alt="Pebble bots">
</p>
