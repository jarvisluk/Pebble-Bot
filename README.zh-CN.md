<p align="center">
  <img width="64" height="64" alt="Pebble" src="web/public/favicon.svg">
</p>

<h1 align="center">Pebble</h1>

<p align="center"><b>分布式多设备 Bot —— 基于 Multi-Agent Orchestration 编排现有开源与闭源 Harness。</b></p>

<p align="center">
  <b>多端配置与项目同步</b>&nbsp;&nbsp;·&nbsp;&nbsp;<b>复用 10 款 Harness 订阅与 Token</b>&nbsp;&nbsp;·&nbsp;&nbsp;<b>低干扰原生远程桌面</b>&nbsp;&nbsp;·&nbsp;&nbsp;<b>自建轻量 QUIC 内网</b>
</p>

<p align="center">
  <code>Go · 纯用户态 QUIC 内网</code>&nbsp;&nbsp;·&nbsp;&nbsp;<code>macOS · iOS · Android · Web</code>&nbsp;&nbsp;·&nbsp;&nbsp;<a href="LICENSE"><code>MIT 开源许可</code></a>
</p>

<p align="center">
  <a href="README.md">English</a>&nbsp;&nbsp;·&nbsp;&nbsp;<b>简体中文</b>&nbsp;&nbsp;·&nbsp;&nbsp;<a href="site/index.html">宣传网站</a>&nbsp;&nbsp;·&nbsp;&nbsp;<a href="CHANGELOG.md">更新日志</a>
</p>

Pebble 是一个**分布式 Bot**，以 **Multi-Agent Orchestration** 编排你本机已有的开源与闭源 Harness 作为底层引擎。你可以直接复用各工具自带的会员订阅与 Token 额度，让 Bot 在多台设备上分布式持续运行并保持配置、操作与注册项目同步，同时通过自建轻量加密内网与穿透隧道获得尽量不打扰你日常使用的原生桌面操作能力。

---

## 四大核心能力

### 1. 分布式运行与多端同步：`1 Bot = 1 Workspace = 1 Session`

Bot 的配置在你的所有设备端保持一致；不同的 Bot 可以分布式地驻留在最合适的机器上持续运行，而它们的对话历史、操作记录、长期记忆与已注册项目会在多端间自动保持同步。

- **独立工作区与串行队列**：每个 Bot 拥有独立磁盘目录、专属 `AGENTS.md` 规则、长期会话与串行执行队列（`botLane`），交互对话、定时任务与跨 Bot 委派按序推进、互不串味。
- **运行中软插话与排队队列**：任务进行中可直接发送软插话（`steer`）并查看 Bot 已读状态，或在底部以虚线气泡排队待发消息（支持原地编辑、置顶插队与随时中断）。
- **多项目同步与全局共享**：按 Bot 配置 `AllowedProjects` 项目白名单，支持跨设备无冲突 Git 镜像同步与匿名快照（绝不污染本机 `HEAD` 或 `.git/index`）；`_shared/USER.md` 写一次全局偏好，所有 Bot 自动软链共享。

<details>
<summary><b>磁盘布局：</b>工作区、记忆与状态目录结构</summary>

```text
pebble/
├── config/bots.json                 # Bot 列表、模型默认项、对等节点与定时任务（保留 ${VAR} 引用）
├── state/
│   ├── hub.db                       # 纯 Go SQLite 状态库（会话归档、FTS5 检索、记忆与任务状态）
│   └── harnesses/<kind>/            # 各引擎隔离运行时目录
└── workspaces/
    ├── _shared/                     # 全局共享上下文（USER.md 与托管 PEBBLE.md）
    └── assistant/                   # 单个 Bot 的独立工作区
        ├── AGENTS.md                # 职责定义与工作区规则
        ├── memory/                  # 文件优先 Markdown 记忆（items/、daily/、dreams/）
        ├── _shared -> ../_shared    # 自动软链到全局共享目录
        ├── .pebble/context.json     # 0600 本机 CLI/MCP 上下文（禁止跨机同步与文件接口访问）
        └── .agents/skills/          # 托管 Pebble 技能与配置指引
```

</details>

### 2. Multi-Agent Orchestration：编排现有 Harness，复用已有会员与 Token

Pebble 不闭门造车，而是基于多 Agent 编排直接调度你设备上已安装的开源或闭源 Agent Harness 构成底层引擎——原生复用它们自带的会员、OAuth 订阅与 Token 额度，既享受各生态最前沿的编码与工具能力，又避免重复付费购买 API，且绝不在设备间反向代理个人凭据。

- **10 款引擎并行混编**：同一网络下的不同 Bot 可各自选用不同引擎、模型、思考程度与权限模式（`auto` / `ask` / `plan`），并支持为 Codex 与 Claude Code 按需开启原生工作区沙箱（`workspaceSandbox`）。
- **Ripple 多 Agent 协同与 Git Worktree**：面对跨模块或可并行拆解的复杂任务，主 Bot 可按需派生隔离的**子 Bot** 或发起 **Ripple** 多 Agent 协作，每个子任务独占独立 Git Worktree；主对话流以原位演进卡片保持清爽，点开任意子 Bot 即进入无气泡专注会话，支持一键查看 Diff、合入目标分支或回滚。
- **跨 Bot 协作**：每个 Bot 自动获得内置 `pebble mcp` 服务，可通过 `message_bot` 或 `/ask <bot> <消息>` 向其他专家 Bot 委派任务（内置 `hop <= 4` 防环保护）。

<details>
<summary><b>已支持的 10 款 Harness 引擎：</b>协议与运行时隔离方式</summary>

| 引擎 | 运行时 | Pebble 驱动方式 |
| --- | --- | --- |
| `opencode` | OpenCode（默认） | 托管 `opencode serve`（HTTP + SSE），按工作区注入 MCP 与指令。 |
| `claude` | Claude Code | 每 Bot 常驻 `claude -p --input-format stream-json`，桥接 `CLAUDE.md` → `@AGENTS.md`，支持原生 `--settings` 沙箱。 |
| `codex` | Codex | 复用 `codex app-server --stdio` JSON-RPC 2.0（兼容 `codex exec --json` 回退），支持审批、压缩与 `workspace-write` 沙箱。 |
| `pi` | Pi | 每 Bot 常驻 `pi --mode rpc`，由 Pebble 持有会话 ID 实现跨重启续接。 |
| `dsh` | DeepSeek Harness | 通过单一 `dsh --profile acp` 进程复用多个独立 ACP 会话。 |
| `agy` | Antigravity CLI | 通过 `agy acp` JSON-RPC stdio 驱动，支持交互式审批、运行中软插话与模型切换。 |
| `codebuddy` | CodeBuddy CLI | 通过 `codebuddy --acp` 驱动，支持会话池化与工作区隔离 MCP。 |
| `qoder` | Qoder CLI | 通过 `qoderclicn acp` / `qoder acp` 驱动，并以 `--config-dir` 隔离状态。 |
| `trae` | Trae CLI | 通过 `traecli acp serve` 驱动，支持会话池化与工作区隔离 MCP。 |
| `grok` | Grok CLI | 通过 `grok agent stdio` 驱动，支持会话池化与工作区隔离 MCP。 |

受管引擎的运行时状态（数据库、TUI 钩子、重型交互插件）统一隔离至 `state/harnesses/<kind>/` 下并复用宿主机鉴权；严格任务（`ProbeMode`、`TextOnly`、`computer_use`、`Ephemeral`）使用一次性隔离目录，避免宿主插件与规则泄露。

</details>

### 3. 基于穿透与隧道的低干扰原生远程桌面

依托内网穿透与加密隧道，Bot 不仅能写代码和跑命令，还拥有**原生的图形桌面操作能力**，并从机制上尽量避免干扰你正在使用的设备。每个 Bot 旁均配有多标签全屏**工作台（Stage）**，统一承载文件浏览器、交互终端、浏览器预览、子 Bot 总览与**远程桌面 v2**。

- **尽量不打扰你的日常操作**：桌面自动化默认优先使用隔离的 `agent-browser` 与虚拟显示器，仅在必须操作物理桌面时介入，并严格遵守人工键鼠闲置让位租约（HID idle-yield）；遇到扫码登录、验证码、Passkey 或支付时，通过 `request_takeover` 优雅暂停并在远程桌面中交由你接管完成。
- **QUIC Datagram 4K60 硬件串流**：macOS 使用 ScreenCaptureKit + VideoToolbox，Linux 使用 NVENC（H.264/HEVC，最高 4K60），通过 RFC 9221 不可靠 QUIC Datagram 直连传输视频帧与键鼠事件，消除 TCP-over-TCP 拥塞与 WebRTC 冗余开销。

### 4. 自研轻量加密内网：告别臃肿的外部 VPN / Tailnet

要同时支撑多端配置与项目同步、跨机多 Agent 编排以及低延迟远程桌面，传统方案往往需要额外安装并维护 Tailscale / Tailnet 等系统级虚拟组网工具，既臃肿又增加了部署门槛。Pebble 选择将加密内网与穿透隧道直接做进自身二进制——无需公网 IP、无需外部 VPN 账号，也不创建系统 TUN 虚拟网卡。

- **纯 Go 用户态 QUIC 私有内网（`internal/mesh`）**：基于 Ed25519 `PeerID` 双向 TLS 1.3 与后量子密钥交换，配合 `ClusterManifest` 吊销校验与 7 类多路复用流（`ControlRPC`、`EventSync`、`AgentTurn`、`BlobCAS`、`GitPack`、`StreamSSH`、`StreamPTY`），同时支持内置轻量穿透/中继与免账号 UDP 底层回退。
- **零代理能力路由（`internal/execplane`）**：各设备按优先级（`primary` > `standard` > `on_demand` > `client_only`）广播就绪引擎与负载。目标设备具备引擎时直跑；不具备时自动拆分为 **AI 运行设备（Agent Host）** 与 **目标设备（Target Device）**，按场景选择代码匿名快照同步（`split_git_sync`）、固定工作区的持久 `StreamSSH`/SFTP（`split_remote_shell`，终端可直接 `pebble ssh <节点>`）或远程图形桌面执行（`split_remote_tools`）。
- **因果同步与持久化容灾（`internal/eventlog`、`internal/durable`）**：签名混合逻辑时钟（HLC）事件日志通过 Negentropy 区间对账与 BLAKE2b-256 内容寻址 Blob 自动收敛；任务执行采用单调递增 `LeaseEpoch` 租约围栏，休眠或断网恢复后自动断点续跑。
- **零门槛配对**：局域网内通过 mDNS 自动发现，核对 SAS 校验码或扫描短效邀请二维码即可安全入网。

### 原生文件优先记忆与 Dream 整合

Pebble 原生记忆引擎（`internal/memory`）以工作区内的普通 Markdown 文件作为唯一事实源（可读、可编辑、可进 Git），由本地 SQLite FTS5 + 向量索引加速混合检索。

- **三层作用域**：全局（`global`）、Bot 专属（`bot`）与项目级（`project`）。
- **本地与跨节点 Embedding**：支持按需拉起本机 GGUF（`llama-server`）、通过 Mesh 路由到局域网高性能设备计算 Embedding，或接入自定义 OpenAI 兼容接口。
- **每日 Dream 整合**：自动将高价值日常记录提炼沉淀为长期记忆条目，附带来源追溯与防膨胀清理机制。

### 主动定时任务、对话内交互卡与零落库密钥卡

- **定时 Routine 与零 Token 探测**：支持按间隔（`everyMinutes`）、每日定时（`dailyAt`）、Cron 与单次 `runAt`（含时区）唤醒 Bot，并可配置零 Token 的 Watch Probe——仅在监控脚本命中条件时才消耗模型 Token。外部脚本与 CI 亦可通过 `/hooks/{id}` 按需唤醒。
- **原生交互确认与设置卡（`send_card`）**：Bot 可在对话流中直接递交确认卡、单选卡或真实原生设置控件卡，一键修改模型、引擎或全局偏好。
- **零落库密钥请求卡（`request_secret`）**：遇到网站登录、验证码、API Token 或终端/SSH 密钥时，通过隔离卡片向你请求——网站场景支持系统密码库自动填充与 1Password CLI，密文绝不进入聊天记录与 LLM 上下文，提交后仅以 `0600` 临时文件或一次性 `secretRef` 交付并原地收拢为无密文回执。

---

## 全平台原生客户端

全端共享同一套安静克制的视觉体系（纯白浅色 / 纯黑深色、中性灰卡片、Bot 专属釉面鹅卵石头像与中英双语）：

| 平台 | 技术栈 | 核心亮点 |
| --- | --- | --- |
| **macOS** | 原生 SwiftUI（`apps/apple`）+ Go 宿主机守护进程 | 原生 `NSStatusItem` 菜单栏（展示 Bot 头像与待处理角标）、Liquid Glass 顶栏、全屏双列 Stage、ScreenCaptureKit 4K60 采集。 |
| **Windows** | Wails v3（`cmd/bot-hub-desktop`） | 单文件 `Pebble.exe`（`-H=windowsgui` 无黑框启动），内置系统托盘、内嵌 Web UI 与本地 Peer Mesh 服务。 |
| **iOS & iPadOS** | 原生 SwiftUI（`apps/apple`）+ `libbothub` | 灵动岛与锁屏 Live Activity（多 Bot 统一实时活动）、APNs 未读角标、触控板与手势远程桌面 v2。 |
| **Android** | 原生 Kotlin + Jetpack Compose Material 3（`apps/android`） | 系统进行中通知（含近期工具轨迹）、Material 3 自适应布局、MediaCodec 硬件解码远程桌面 v2。 |
| **Web** | Vite + React + TypeScript（`web/`，内嵌至二进制） | 零 CDN 离线秒开、WebCodecs 远程桌面 v2、文件夹/图片拖拽、全局快捷键（`⌘/Ctrl+F`、`⌘⇧D`）。 |
| **CLI 与后台服务** | 单文件 Go 二进制（`cmd/pebble`） | Linux / Windows / macOS 无头守护进程（`pebble serve`）、跨平台独立窗口启动器（`pebble open`，优先 Chromium `--app=`）、终端对话（`pebble chat`）、加密远程终端（`pebble ssh`）与全量 JSON 自动化 CLI。 |

---

## 快速开始

### 方式一：下载安装包（推荐）

前往本仓库的 **Releases** 页面下载已签名的 macOS `.dmg`、Windows 桌面版 `.zip`（`Pebble_<ver>_windows_*.zip`）、Android `.apk` 或 Linux / Windows / macOS CLI 压缩包（`pebble_<ver>_*.tar.gz` / `.zip`）。

首次打开会引导你完成两步：
1. 自动探测本机已安装的 Agent CLI（`opencode`、`claude`、`codex`、`pi`、`dsh`、`agy`、`codebuddy`、`qoder`、`trae`、`grok`）并选择默认引擎与模型。
2. 启动本机节点，或通过局域网 mDNS 自动发现 + SAS 确认 / 邀请链接加入已有设备网络。

### 方式二：从源码编译运行

需要 **Go**（1.24+）、**Node.js 22+**（用于构建 Web UI），以及 `PATH` 中至少一款受支持的 Agent CLI：

```bash
# 1. 构建内嵌 Web UI 与 bin/pebble（自动生成 bin/bot-hub 兼容软链）
make web && make build

# 2. （可选）复制示例配置
cp config/bots.example.json config/bots.json

# 3. 启动 Web UI、HTTP/SSE API、定时调度与 Peer Mesh
./bin/pebble serve
```

浏览器打开 `http://127.0.0.1:3789`（或在 Linux/跨平台终端运行 `./bin/pebble open` 以独立无地址栏窗口打开），或直接在终端交互：

```bash
./bin/pebble open
./bin/pebble chat assistant
./bin/pebble status
```

构建原生客户端：

```bash
make app            # macOS 原生应用 bin/Pebble.app（内置 agent-desktop 与 agent-browser）
make android-native # Android Release APK
```

### 方式三：多设备组网（Peer Capability Mesh）

```bash
# 在主力机上初始化网络或生成短效邀请链接
./bin/pebble mesh init

# 在第二台电脑上通过邀请链接或局域网发现加入
./bin/pebble mesh join '<invite-link>'

# 通过加密 QUIC 通道直连远端 Shell（免开 22 端口、免配 authorized_keys）
./bin/pebble ssh <peer-name-or-id>
```

手机端（iOS / iPadOS / Android）可在局域网内自动发现并核对 SAS 码入网，或在电脑端 **设置 → 连接与设备** 中扫码配对。

---

## 工程参考

<details>
<summary><b>MCP 工具与 CLI 超集：</b>14 个核心 MCP 原语、35+ 全量工具与 <code>pebble</code> CLI</summary>

默认模式（`PEBBLE_MCP_TOOLSET=core`）下，`pebble mcp` 向 Agent 暴露 **14 个核心运行时原语**：

| 工具 | 作用 |
| --- | --- |
| `send_message` | 向用户发送可见 Markdown 文本、图片或文件（支持 `NO_REPLY` 静默）。 |
| `message_bot` | 同步或异步向其他 Bot 委派任务（`hop <= 4` 防环）。 |
| `recall_memory` / `read_memory` / `save_memory` | 混合检索、读取全文与持久化写入 Markdown 长期记忆。 |
| `search_history` / `recall_session` | 跨活跃与归档会话全文检索及切片回溯。 |
| `list_attachments` / `materialize_attachment` | 列出历史附件并将其以只读路径物化到本机供 Agent 检查。 |
| `open_stage` | 在用户工作台打开标签页（`file`、`files`、`desktop`、`task`、`browser`、`artifact`、`mcp-app`）。 |
| `send_card` | 在对话流中投递持久化确认、选择或原生设置建议卡。 |
| `desktop_task` | 将多步桌面或可见浏览器操作委派给独立桌面执行器。 |
| `request_takeover` | 暂停自动化并在远程桌面中请用户完成人工步骤。 |
| `request_secret` | 通过零落库私密卡片请求凭据（绝不进入聊天记录与上下文）。 |

设置 `PEBBLE_MCP_TOOLSET=full` 可开启全部 35+ 工具（包含 `forget_memory`、`node_exec`、`node_file`、`task_*`、`ripple_*` 与条件开启的 `task_approve`）；桌面执行器（`PEBBLE_MCP_ROLE=computer_use`）强制锁定在严格 4 工具白名单内。

**常用 CLI 命令：**
- `pebble serve` · `pebble chat [bot]` · `pebble status` · `pebble health`
- `pebble mesh id|init|join|listen|ping|relay` · `pebble ssh <peer>`
- `pebble mcp [--toolset core|full]`
- 全量 JSON 自动化 CLI：`pebble <bot|settings|session|cache|memory|stage|card|secret|task|ripple|worktree|routine|project|node|desktop> ...`

</details>

<details>
<summary><b>HTTP / SSE API</b>（默认监听 <code>127.0.0.1:3789</code>）</summary>

- `GET /` — 内嵌多 Bot Web UI
- `GET /healthz`、`GET /api/health` — 存活性与运行状态诊断
- `GET /api/events` — 实时 SSE 事件流（含 `hubEpoch` 断线补偿游标）
- `GET / POST /api/bots`、`GET / PATCH / DELETE /api/bots/{id}` — Bot 生命周期、引擎/模型/沙箱配置与项目焦点
- `GET / POST /api/bots/{id}/messages`、`/message`、`/interrupt`、`/reset`、`/rotate` — 对话、软插话、排队与会话轮转
- `GET /api/sessions`、`GET /api/sessions/{sessionId}` — 会话全文检索与切片回溯
- `GET / POST / PATCH / DELETE /api/memory` — 原生 Markdown 记忆、混合检索与 Dream 状态
- `GET / POST /api/projects`、`/api/projects/{id}/context` — 多项目 Git 同步与上下文注入
- `GET / PUT /api/settings`、`GET /api/models` — 全局默认项、权限模式与原生模型发现
- `POST /hooks/{id}` — 外部 Webhook 鉴权唤醒

</details>

<details>
<summary><b>项目文档索引</b></summary>

| 文档 | 内容说明 |
| --- | --- |
| [`AGENTS.md`](AGENTS.md) | 仓库目录、构建与验证矩阵及工程开发纪律。 |
| [`DESIGN.md`](DESIGN.md) | 全端视觉设计规范、颜色 Token、字号标尺与动效约束。 |
| [`docs/peer-capability-mesh.md`](docs/peer-capability-mesh.md) | 对等能力网络规范（QUIC P2P、HLC 事件日志、零代理路由与持久化任务执行器）。 |
| [`docs/remote-desktop-v2.md`](docs/remote-desktop-v2.md) | 远程桌面 v2 硬件视频管线、编解码与控制协议规范。 |
| [`docs/memory-system.md`](docs/memory-system.md) | 文件优先 Markdown 记忆引擎、混合检索与 Dream 整合。 |
| [`docs/project-git-sync.md`](docs/project-git-sync.md) | 多设备 Git 历史同步与非侵入式快照规则。 |
| [`apps/apple/README.md`](apps/apple/README.md) | macOS、iOS 与 iPadOS 原生 SwiftUI 客户端说明。 |
| [`config/bots.example.json`](config/bots.example.json) | 多 Bot 与定时任务入门配置示例。 |

</details>

## 安全边界

- **零信任设备认证**：Mesh 连接采用 Ed25519 `PeerID` 双向 TLS 1.3 + 后量子密钥交换与 `ClusterManifest` 吊销校验，无静态集群密码，无需开放 22 端口。
- **不代理个人凭据**：各引擎的 OAuth 登录态与 API Key 严格留在你实际登录的设备上，宿主机本地运行时绑定绝不跨机复制。
- **HTTP 与 Webhook 防护**：全接口校验 `Origin` 与回环 `Host` 防御 CSRF 与 DNS 重绑定；非回环监听强制要求 `http.apiToken`（Bearer 或 `SameSite=Strict`、`HttpOnly` Cookie）；`/hooks/{id}` 以常量时间校验 `http.webhookSecret`。
- **密钥与执行器隔离**：界面修改配置时保留磁盘上的 `${VAR}` 占位符不落明文；`.pebble/context.json` 以 `0600` 写入且屏蔽文件接口、跨机同步与 Git 快照；`request_secret` 不持久化明文；`computer_use` 执行器与 `StreamSSH` 强制白名单与工作区路径锁定。

## 开源许可

MIT 协议 — 详见 [LICENSE](LICENSE)。
