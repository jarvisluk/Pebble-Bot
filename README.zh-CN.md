<h1 align="center">Pebble</h1>

<p align="center"><b>运行在你自己电脑上的 Bot-First 多 Agent 与多设备编排底座。</b></p>

<p align="center">
  <b>1 Bot = 1 Workspace = 1 Session</b>&nbsp;&nbsp;·&nbsp;&nbsp;<b>自带运行时</b>&nbsp;&nbsp;·&nbsp;&nbsp;<b>多设备协同 · 本机优先</b>
</p>

<p align="center">
  <img height="26" alt="Go Standard Library" src="https://img.shields.io/badge/Go-Stdlib%20First-1d1b19?logo=go&logoColor=white&style=for-the-badge">
  <a href="https://github.com/tailscale/tailcat"><img height="26" alt="Remote via Tailcat" src="https://img.shields.io/badge/Tunnel-Tailcat-1d1b19?style=for-the-badge"></a>
  <a href="https://wails.io"><img height="26" alt="Desktop via Wails" src="https://img.shields.io/badge/Desktop-Wails%20v3-1d1b19?style=for-the-badge"></a>
</p>

<p align="center">
  <a href="README.md">English</a>&nbsp;&nbsp;·&nbsp;&nbsp;<b>简体中文</b>
</p>

- **以 Bot 为中心的本机多 Agent 编排。** 严格落实 `1 Bot = 1 Workspace = 1 Session`：每个 Bot 拥有独立目录、`AGENTS.md` 职责规范、串行执行队列与持久会话，互不串味。
- **直接复用已有的 Agent 运行时与订阅。** 原生驱动本机 **OpenCode**（`opencode`）、**Claude Code**（`claude`）、**Codex**（`codex`）、**Pi**（`pi`）、**DeepSeek Harness**（`dsh`）、**Antigravity CLI**（`agy`）、**CodeBuddy CLI**（`codebuddy`）、**Qoder CLI**（`qoder`）、**Trae CLI**（`trae`）与 **Grok CLI**（`grok`），直接使用各 CLI 自身的账号订阅、API Key 与原生模型配置。
- **数据留在自己机器上，跨设备随时可达。** 单个 Go 二进制内嵌 Web UI、原生桌面/移动客户端协议、定时唤醒、远端节点执行与 **Tailcat** 点对点加密隧道——无需公网 IP、无需 Tailscale 账号即可跨设备连接。

## 核心特性

### 隔离工作区与共享记忆：`1 Bot = 1 Workspace = 1 Session`

把日常杂事、深度调研、运维巡检塞进同一个聊天窗口，上下文很快就会腐化。`pebble` 为每个 Bot 分配独立的磁盘工作区、唯一的长期会话与专属串行队列（`botLane`）：同一时刻来自网页、定时任务或其他 Bot 的请求按序执行，支持随时中断当前轮次。

与此同时，每个工作区自动软链 `_shared/` 公共目录并维护各自的 `memory/`：在 `_shared/USER.md` 写一次全局偏好，所有 Bot 都能读到；把关键结论沉淀进 `memory/`，即使重置会话（`/reset`）也不会丢失长期记忆。

<details>
<summary><b>工作区布局：</b>每个 Bot 在磁盘上的目录结构与生命周期</summary>

```text
pebble/
├── config/bots.json              # Bot 列表、模型接入与定时规则（保留 ${VAR} 引用）
├── state/
│   ├── hub.db                    # 单文件 SQLite 状态库（会话归档与 FTS5 检索）
│   ├── sessions.json             # 历史兼容会话快照（首次启动自动导入 hub.db）
│   └── messages/                 # 历史兼容 JSONL 记录（导入后保持只读）
└── workspaces/
    ├── _shared/                  # 共享全局上下文（USER.md 与托管版 PEBBLE.md）
    └── assistant/                # 单个 Bot 的专属工作区
        ├── AGENTS.md             # 该 Bot 的角色定义与行为边界
        ├── memory/               # 原生 Markdown 长期记忆（items/、daily/、dreams/）
        ├── _shared -> ../_shared # 自动创建的共享目录软链
        ├── .pebble/context.json  # Hub 托管的 0600 本地 CLI/MCP 上下文（不参与同步、文件接口与 Git 备份）
        ├── .agents/skills/pebble-setup/SKILL.md # 自动下发的 Pebble 接口与配置 Skill
        └── opencode.json         # 自动注入的 pebble MCP 与 PEBBLE.md 指令
```

调用 `POST /api/bots/{id}/reset` 或发送 `/reset` 时，会将当前会话归档进 `state/hub.db` 并开启干净的新会话；工作区文件、`AGENTS.md`、`memory/` 与历史会话切片召回均保留。

</details>

### 多 Bot 自治与协作：一句话拉起新成员，跨 Bot 委派任务

每个 Bot 启动时都会自动挂载内置的 `pebble mcp`（stdio JSON-RPC 2.0）工具集。当一项任务超出单个 Bot 的职责范围时，它可以查看现有团队成员、热创建一个具备专属指令与模型的新 Bot，或直接向另一个 Bot 发消息请求协助。

跨 Bot 调用自带 `hop <= 4` 防死循环保护，且双方的聊天时间线都会实时展示协作记录；你也可以在对话框里直接用 `/ask <bot> <消息>` 点名协作。

<details>
<summary><b>MCP 核心工具与全量 CLI：</b>11 个核心 MCP 原语 + 全量 <code>pebble</code> CLI 超集</summary>

<table>
  <tr>
    <th align="left" width="160">MCP 核心工具</th>
    <th align="left" width="540">用途</th>
  </tr>
  <tr>
    <td><code>send_message</code></td>
    <td>向 Pebble 用户发送可见的 Markdown 文本、本地图片与文件（普通文本输出默认仅作内部 trace 隐藏）。</td>
  </tr>
  <tr>
    <td><code>message_bot</code></td>
    <td>向目标 Bot 发送任务并同步获取回复（或 <code>async=true</code> 异步派发为后台任务），双方聊天记录同步留痕（最大跳数 <code>hop &lt;= 4</code>）。</td>
  </tr>
  <tr>
    <td><code>recall_memory</code></td>
    <td>在 Pebble 原生 Markdown 记忆索引中执行混合检索（返回精简 L1 命中，可选融合历史对话）。</td>
  </tr>
  <tr>
    <td><code>read_memory</code></td>
    <td>按 ID 读取完整 L2 记忆条目，或按行切片读取工作区记忆文件。</td>
  </tr>
  <tr>
    <td><code>save_memory</code></td>
    <td>创建或更新长期记忆（<code>project</code>、<code>bot</code> 或 <code>global</code>），或追加当日工作日志（<code>daily=true</code>）。</td>
  </tr>
  <tr>
    <td><code>search_history</code></td>
    <td>跨轮转历史会话与当前会话执行全文检索，快速找回过往决策、命令或上下文细节。</td>
  </tr>
  <tr>
    <td><code>recall_session</code></td>
    <td>按切片和单条长度保护读取历史或当前会话（支持 <code>previous</code>、分页与单条全文提取）。</td>
  </tr>
  <tr>
    <td><code>list_attachments</code></td>
    <td>列出 Bot 或指定会话的历史上传附件清单（含 ID、文件名、MIME、尺寸与摘要元数据）。</td>
  </tr>
  <tr>
    <td><code>materialize_attachment</code></td>
    <td>将历史附件按需物化到只读本地路径，便于在交接、压缩或切换 Harness 后继续读取。</td>
  </tr>
  <tr>
    <td><code>open_stage</code></td>
    <td>在用户 Stage 侧栏提交标签页（<code>file</code>、<code>files</code>、<code>desktop</code>、<code>task</code>、<code>browser</code>、<code>artifact</code>、<code>mcp-app</code>）并在聊天中发送跳转卡片。</td>
  </tr>
  <tr>
    <td><code>send_card</code></td>
    <td>在聊天中发送持久化交互卡片，支持一键确认、单选或直接嵌入原生设置控件的设置建议卡（<code>kind="settings"</code> / <code>apply_settings</code> 覆盖所有非密钥设置项并预填推荐值，同时兼容 <code>set_desktop_worker</code>、<code>update_bot_model</code>、<code>set_default_models</code>）。</td>
  </tr>
  <tr>
    <td><code>desktop_task</code></td>
    <td>将多步桌面 GUI 或可见浏览器任务委派给使用已配置 <code>desktopModel</code> 的隔离 computer-use worker（未配置时返回 <code>desktop_model_not_configured</code>）。</td>
  </tr>
  <tr>
    <td><code>request_takeover</code></td>
    <td>遇到扫码登录、图形验证码、Passkey、支付确认或密钥卡片选择回退远程桌面（<code>takeover_requested</code>）时暂停自动化，通知用户到远程桌面页面处理并恢复。</td>
  </tr>
  <tr>
    <td><code>request_secret</code></td>
    <td>优先主动通过不进入聊天记录与 LLM 上下文的私密密钥卡片向用户获取网站账密（内置自动填充与回退远程桌面按钮）、OTP 验证码、API Token 或终端密钥，写入本机或目标节点 <code>0600</code> 临时文件，或返回一次性 <code>secretRef</code>。</td>
  </tr>
</table>

<p><b>MCP 工具集与角色策略：</b>默认（<code>PEBBLE_MCP_TOOLSET=core</code>）在 <code>tools/list</code> 中仅暴露上述 14 个核心运行时原语；设置 <code>PEBBLE_MCP_TOOLSET=full</code>（或 <code>pebble mcp --toolset full</code>）可展开全部 35 个无条件工具（开启 <code>PEBBLE_COORDINATOR_CAN_APPROVE=1</code> 时为 36 个），补充 <code>forget_memory</code>、<code>node_exec</code>、<code>node_file</code>、<code>task_spawn</code>、<code>task_status</code>、<code>task_read</code>、<code>task_send</code>、<code>task_cancel</code>、<code>task_diff</code>、<code>task_land</code>、<code>task_rollback</code>、<code>task_update</code>、<code>ripple_start</code>、<code>ripple_status</code>、<code>ripple_add</code>、<code>ripple_post</code>、<code>ripple_read</code>、<code>ripple_model</code>、<code>ripple_land</code>、<code>ripple_retire</code>、<code>ripple_close</code> 以及条件暴露的 <code>task_approve</code>。在 <code>PEBBLE_MCP_ROLE=computer_use</code> 桌面执行角色下，MCP 与 CLI 均强制收敛为严格白名单（MCP 仅开放 <code>node_exec</code>、<code>node_file</code>、<code>request_takeover</code>、<code>request_secret</code>；CLI 仅开放 <code>node exec</code>、<code>node file</code>、<code>desktop takeover</code>、<code>secret request|revoke|exec</code>）。</p>

<p><b>全量 <code>pebble</code> CLI 超集</b>（按参数、环境变量、<code>.pebble/context.json</code> 与兼容 MCP 配置自动识别当前 Bot 上下文，输出 JSON）：<code>pebble bot list|get|create|update|delete|message|send</code>、<code>pebble settings get|models|set</code>、<code>pebble session list|search|recall|rotate</code>、<code>pebble cache list|probe|cancel|delete</code>、<code>pebble memory search|list|get|save|forget|status|dream|reindex|embed</code>、<code>pebble stage open</code>、<code>pebble card send</code>、<code>pebble secret request|revoke|exec</code>、<code>pebble task list|get|spawn|read|send|cancel|approve|diff|rollback|land</code>、<code>pebble ripple start|list|status|add|post|read|model|land|retire|close</code>、<code>pebble routine list|create|upsert|update|delete|run</code>、<code>pebble node list|exec|file</code>、<code>pebble desktop focus|targets|task|takeover|setup|power</code>。</p>

<p>桌面与网页自动化直接复用 <code>agent-desktop</code> 与 <code>agent-browser</code> CLI（远端设备经 <code>pebble node exec</code> / <code>node_exec</code> 调用）：浏览器优先用 <code>agent-browser --auto-connect --pin-tab</code> 接管正在运行的 Chromium 标签页，连不上时按需回退到无头模式或 <code>--headed --profile ~/.pebble/browsers/&lt;bot-id&gt;</code>。</p>

</details>

### 自带运行时（BYO Harness）

`pebble` 不重复造 Agent Loop，而是直接编排你机器上最成熟的 Agent CLI。同一个 Hub 内的不同 Bot 可以混用不同运行时，各 CLI 直接使用自身的订阅账号、API Key 与原生模型列表，并支持按全局、按 Harness 或按 Bot 覆盖默认模型。

<details>
<summary><b>运行时一览：</b>内置支持的执行后端与通信机制</summary>

<table>
  <tr>
    <th align="left" width="120">Harness</th>
    <th align="left" width="180">运行时</th>
    <th align="left" width="400">长连接与会话机制</th>
  </tr>
  <tr>
    <td><code>opencode</code></td>
    <td>OpenCode（默认）</td>
    <td>托管单个常驻 <code>opencode serve</code>（或按隔离任务独立拉起 / 连接外部实例），通过 HTTP + SSE 驱动多会话并注入受限 <code>opencode.json</code> 与指令。</td>
  </tr>
  <tr>
    <td><code>claude</code></td>
    <td>Claude Code</td>
    <td>每个 Bot 维持常驻 <code>claude -p --input-format stream-json</code> 进程，自动桥接 <code>CLAUDE.md</code> → <code>@AGENTS.md</code>，按进程注入 MCP 与系统提示词，并支持可选原生 CLI 工作区沙箱（<code>workspaceSandbox</code>）。</td>
  </tr>
  <tr>
    <td><code>codex</code></td>
    <td>Codex</td>
    <td>每个 Bot 池化复用 <code>codex app-server --stdio</code> JSON-RPC 2.0 进程（支持 <code>codex exec --json</code> 回退），支持交互式审批、提问、上下文压缩与可选原生工作区沙箱（<code>workspaceSandbox</code> → <code>workspace-write</code>）。</td>
  </tr>
  <tr>
    <td><code>pi</code></td>
    <td>Pi</td>
    <td>每个 Bot 维持常驻 <code>pi --mode rpc</code> 进程，由 Hub 托管 Session ID，进程重启后无缝续接原会话。</td>
  </tr>
  <tr>
    <td><code>dsh</code></td>
    <td>DeepSeek Harness</td>
    <td>复用单个常驻 <code>dsh --profile acp</code> 进程（Agent Client Protocol over stdio），每个 Bot 对应一个独立 ACP Session。</td>
  </tr>
  <tr>
    <td><code>agy</code></td>
    <td>Antigravity CLI</td>
    <td>通过 <code>agy acp</code> JSON-RPC stdio 驱动（支持旧版 stream-json 回退），支持交互审批、模型切换与工作区规则/MCP 同步。</td>
  </tr>
  <tr>
    <td><code>codebuddy</code></td>
    <td>CodeBuddy CLI</td>
    <td>通过 <code>codebuddy --acp</code> 接入 ACP stdio 协议，支持会话池、受限 MCP、首轮指令注入与尽力模型切换。</td>
  </tr>
  <tr>
    <td><code>qoder</code></td>
    <td>Qoder CLI</td>
    <td>通过 <code>qoderclicn acp</code> / <code>qoder acp</code> 接入 ACP stdio 协议，支持会话池、受限 MCP、首轮指令注入与尽力模型切换。</td>
  </tr>
  <tr>
    <td><code>trae</code></td>
    <td>Trae CLI</td>
    <td>通过 <code>traecli acp serve</code> 接入 ACP stdio 协议，支持会话池、受限 MCP、首轮指令注入与尽力模型切换。</td>
  </tr>
  <tr>
    <td><code>grok</code></td>
    <td>Grok CLI</td>
    <td>通过 <code>grok agent stdio</code> 接入 ACP stdio 协议，支持会话池、受限 MCP、首轮指令注入与尽力模型切换。</td>
  </tr>
</table>

<p><b>运行时配置与状态隔离：</b>Pebble 将托管 Harness 的运行时状态（SQLite 会话库、历史记录、外部 TUI hooks 与重型交互插件）统一隔离在 <code>state/harnesses/&lt;kind&gt;/</code> 下（<code>agy</code> 通过 <code>--gemini-dir</code>、<code>codex</code> 通过 <code>CODEX_HOME</code>、<code>qoder</code> 通过 <code>--config-dir</code>、<code>pi</code> 通过 <code>--session-dir</code>、<code>opencode</code> 通过 <code>state/opencode.db</code>），同时复用宿主机登录态与模型中转配置；<code>claude</code> 保留默认配置目录以维持 OAuth/Keychain 登录，改用参数级 <code>--settings</code> / <code>--strict-mcp-config</code> 隔离宿主 hooks 与无关 MCP。严格隔离任务（<code>ProbeMode</code>、<code>TextOnly</code>、<code>computer_use</code>、<code>Ephemeral</code>）使用一次性临时目录，不继承宿主 MCP、规则与插件。</p>

</details>

### 主动唤醒与多通道触达：定时任务与 Webhook

Bot 不必只在浏览器标签页里被动等待输入。通过内置调度器（`schedules`），Bot 可以按固定间隔（`everyMinutes`）或每日指定时刻（`dailyAt`）自动醒来整理待办、巡检状态，并将回执或通知送达主会话；外部脚本、CI 或监控告警也可随时通过 `/hooks/{id}` 唤醒指定 Bot。

<details>
<summary><b>配置示例：</b><code>config/bots.json</code> 中的多 Bot 与定时简报</summary>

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
      "description": "日常助理：待办、日程、信息整理与日常问答",
      "harness": "opencode",
      "schedules": [
        {
          "name": "morning-brief",
          "dailyAt": "09:00",
          "prompt": "检查今天的重要事项与 memory/ 中的待办，给出一份简洁的晨间简报。",
          "enabled": true
        }
      ]
    }
  ]
}
```

支持读取项目根目录 `.env` 文件，所有 `${VAR}` 环境变量引用在界面改配置或热创建新 Bot 后依然原样保留，密钥不会以明文写盘。

</details>

### 更多特性

- **零账号远程访问（Tailcat）**：内置 [tailcat](https://github.com/tailscale/tailcat)，经 WireGuard 与 DERP 中继打洞直连，服务端与客户端均无需注册 Tailscale 账号或开启系统 VPN。点开 Web UI 左上角「远程访问」扫码或复制 `tailcat://` 链接即可在另一台电脑连接。
- **原生桌面应用**：提供系统菜单栏常驻应用，支持**在这台电脑上运行**与**连接远端 Pebble** 两种模式随时切换。
- **单文件零依赖 Web UI**：整个前端内嵌于单个 `internal/web/index.html`，无框架、无 CDN、无外部 Web 字体，离线与隧道环境秒开；自适应浅色与纯黑深色模式，支持实时流式输出、工具调用提示与快捷指令（`/status`、`/reset`、`/bots`、`/ask`）。
- **终端交互与用量统计**：支持 `pebble chat` 终端直连对话与 `pebble status` 状态巡检，持久化记录每个会话的轮次数、耗时与累计成本。

## 快速开始

开始前请确保本机已安装 **Go** 以及至少一种受支持的 Agent CLI（默认使用 `opencode`，也可使用 `claude`、`codex`、`pi`、`dsh`、`agy`、`codebuddy`、`qoder`、`trae`、`grok`）。

### 方式一：命令行与常驻服务

适合在本机或常驻主机（如 Mac mini、家庭服务器）上运行完整 Hub：

```bash
# 1. 编译二进制到 bin/pebble（并自动创建 bin/bot-hub 兼容软链）
make build

# 2. （可选）从模板准备自己的配置与环境变量
cp config/bots.example.json config/bots.json

# 3. 启动 Web UI、HTTP/SSE API 与定时调度器
./bin/pebble serve
```

打开浏览器访问 <http://127.0.0.1:3789>。如果只想在终端快速试聊或查看状态：

```bash
./bin/pebble chat assistant
./bin/pebble status
```

### 方式二：桌面应用

适合日常在单机使用，或作为轻量客户端连接另一台主机上的 `pebble`：

```bash
# macOS：构建签名后的 bin/Pebble.app（自动将 pebble、agent-desktop、agent-browser 与可选 bot-host 打入 Contents/Resources/bin）
make app

# 其他平台：构建原生桌面可执行文件 bin/bot-hub-desktop
make desktop
```

macOS 桌面端采用「系统 `PATH` 优先、App 内置 `Contents/Resources/bin` 兜底」的混合策略，并在未指定 `AGENT_BROWSER_EXECUTABLE_PATH` 时自动探测系统默认 Chromium 浏览器（Edge/Chrome/Brave/Arc）。首次打开桌面端时可选择工作模式（之后可随时从系统菜单栏图标「切换模式…」更改）：

1. **在这台电脑上运行**：在系统用户配置目录自动初始化 `config/bots.json`、`state/` 与 `workspaces/` 并启动本机服务。
2. **连接远端 Pebble**：粘贴远端主机生成的 `tailcat://` 链接直接打开聊天界面，无需安装 Tailscale 或配置端口转发。

### 方式三：跨设备远程连接（Tailcat）

当 `pebble` 运行在家中或办公室主机上，需要在外出笔记本上访问时：

1. 在服务端配置 `PEBBLE_API_TOKEN` 并将 `http.tailcat.enabled` 设为 `true`，启动 `./bin/pebble serve`。
2. 在服务端 Web UI 左上角点开「远程访问」，复制 `tailcat://connect/...` 链接。
3. 在另一台电脑使用桌面应用的「连接远端 Pebble」，或直接运行 CLI 在本地端口打开：

```bash
./bin/pebble connect '<tailcat-link>'
# 连接成功后在浏览器打开 http://127.0.0.1:3790
```

## 参考手册

### CLI 命令

| 命令 | 说明 |
| --- | --- |
| `pebble serve [-config path]` | 启动内嵌 Web UI、HTTP/SSE API 与定时调度器 |
| `pebble chat [-config path] [bot]` | 在终端与指定 Bot 交互对话（支持 `/status`、`/reset`、`/bots`、`/mode`、`/project`、`/ask`、`/exit`） |
| `pebble status [-config path]` | 查看所有已配置 Bot、工作区路径与持久化 Session 统计 |
| `pebble connect [-listen addr] <link>` | 通过 Tailcat 链接将远端 `pebble` 映射到本地地址（默认 `127.0.0.1:3790`） |
| `pebble mcp [--hub-url url] [--bot-id id] [--config path] [--toolset core\|full]` | 启动 stdio MCP 服务（默认暴露 11 个核心工具，`--toolset full` 或 `PEBBLE_MCP_TOOLSET=full` 暴露全量工具） |
| `pebble <bot\|settings\|session\|cache\|memory\|stage\|card\|task\|ripple\|worktree\|routine\|project\|node\|desktop> ...` | 对接运行中 Hub API 的全量 JSON CLI 超集（自动发现 `.pebble/context.json`、环境变量或工作区 MCP 配置） |

### HTTP / SSE API（默认仅监听 `127.0.0.1:3789`）

- `GET  /`：内嵌多 Bot 网页聊天界面
- `GET  /healthz`：存活探针
- `GET  /api/events`：SSE 实时事件流（`message` / `tool_use` / `bot_status` / `bot_created`）
- `GET  /api/bots`（或 `/api/status`）：查看所有 Bot 状态与会话统计
- `POST /api/bots`：热创建新 Bot
- `GET  /api/bots/{id}`：查看 Bot 详情与 `AGENTS.md` 全文
- `PATCH /api/bots/{id}`：在线修改 Bot 名称、简介、Harness、模型、权限模式、可选原生工作区沙箱（`workspaceSandbox`，支持 `codex` / `claude`）、绑定屏幕或焦点项目（`projectTarget`）
- `GET  /api/projects/{id}/context`、`GET /api/project-context`：从本地挂载、远端节点或 Hub 裸仓库镜像读取项目的 `AGENTS.md`/`CLAUDE.md`、规则、技能、子代理与关键文档索引
- `GET  /api/bots/{id}/project-focus`、`POST /api/bots/{id}/project-focus`：查看或设置 Bot 的会话级 / 持久化项目聚焦（聚焦时即时返回 `[Project Context]`；主协调者可通过 Bot scoped token 自主切换，受 `AllowedProjects` 约束）
- `GET  /api/bots/{id}/messages`：获取持久化聊天记录（支持 `?limit=`）
- `POST /api/bots/{id}/message`：发送消息（支持 `fromBotId` / `hop` 跨 Bot 调用）
- `POST /api/bots/{id}/interrupt`：中断该 Bot 正在执行的轮次
- `POST /api/bots/{id}/reset`：归档当前 Session 并开启新会话（保留 Workspace 和 `memory/`）
- `POST /api/bots/{id}/rotate`：立即或预约本轮结束后归档当前会话（支持 `handoffNote` / `defer`）
- `GET  /api/sessions`、`GET /api/bots/{id}/sessions`：检索或列举历史与活跃会话（支持 `?query=&limit=`）
- `GET  /api/sessions/{sessionId}`、`GET /api/bots/{id}/sessions/{sessionId}`：切片召回指定或 `previous` 会话内容
- `GET  /api/memory`、`POST /api/memory`、`GET/PATCH/DELETE /api/memory/{id}`、`GET/PUT /api/memory/index`、`GET /api/memory/status`：Pebble 原生 Markdown 长期记忆、混合检索、Dream 整理与本地/自定义向量管理（全局与单 Bot）
- `GET  /api/settings`、`PUT /api/settings`：读取或更新默认执行后端、权限模式与默认模型
- `GET  /api/models`：列出指定 `?harness=` 可选的原生模型列表
- `POST /api/login`：用 `http.apiToken` 换取 `HttpOnly` 登录 Cookie（Web UI 使用）
- `GET  /api/tailcat`、`GET /api/tailcat/qr.png`：Tailcat 状态、连接链接与二维码
- `POST /hooks/{id}`：外部 Webhook 唤醒指定 Bot（可选 `X-Webhook-Secret` 或 `Bearer` 校验）

### 项目文档

<table>
  <tr>
    <th align="left" width="180">文档</th>
    <th align="left" width="520">内容</th>
  </tr>
  <tr>
    <td><a href="AGENTS.md"><code>AGENTS.md</code></a></td>
    <td>代码目录结构、开发测试命令与工程约束规范。</td>
  </tr>
  <tr>
    <td><a href="DESIGN.md"><code>DESIGN.md</code></a></td>
    <td>Web UI 与桌面端共用的视觉系统、颜色 Token、圆角间距与动效规范。</td>
  </tr>
  <tr>
    <td><a href="docs/peer-capability-mesh.md"><code>docs/peer-capability-mesh.md</code></a></td>
    <td>多设备能力网格架构规范（QUIC 点对点连接、签名事件日志、按设备优先级与能力零代理路由、持久化任务状态机与原生工作区沙箱）。</td>
  </tr>
  <tr>
    <td><a href="config/bots.example.json"><code>config/bots.example.json</code></a></td>
    <td>完整配置模板，包含多 Bot 与定时任务示例。</td>
  </tr>
</table>

## 安全

- **防跨站与防重绑定**：所有请求校验 `Origin`，拒绝跨站请求（防 CSRF）；仅监听回环地址时同时校验 `Host`（防 DNS rebinding）。
- **令牌强校验**：`http.apiToken`（如 `${PEBBLE_API_TOKEN}`）启用后，`/api/*` 需要 `Authorization: Bearer <token>` 或 `SameSite=Strict` 的 `HttpOnly` 登录 Cookie；当 `host` 不是回环地址时必须设置 `apiToken`，否则拒绝启动。Bot 内的 `pebble mcp` 会自动携带令牌。
- **Tailcat 隧道鉴权**：启用 `http.tailcat.enabled` 必须配合 `http.apiToken`，经隧道进入的所有请求一律强制校验令牌。连接链接内含服务端身份密钥，只应发给自己的设备；删除 `state/tailcat-identity.json` 并重启服务即可立即作废旧链接。默认使用 Tailscale 公共 DERP，也可通过 `derpMapURL` 指向自建 DERP。
- **Webhook 签名与密钥保护**：配置 `http.webhookSecret` 后，`/hooks/{id}` 采用常量时间比对校验密钥；新建或修改 Bot 写回 `config/bots.json` 时始终保留原始 `${VAR}` 引用，密钥绝不以明文落盘。各工作区内的 `.pebble/context.json` 以 `0600` 权限写入，并被工作区文件接口、多主机同步、WebDAV 与 Git Checkpoint 屏蔽；`PEBBLE_MCP_ROLE=computer_use` 角色在 MCP 与 CLI 双端执行严格白名单限制。

## 致谢

`Pebble` 站在以下优秀开源项目与工具之上构建：

- **[OpenCode](https://opencode.ai)**、**Claude Code**、**Codex**、**Pi**、**DeepSeek Harness**、**Antigravity CLI**、**CodeBuddy CLI**、**Qoder CLI**、**Trae CLI** 与 **Grok CLI**：提供强大的本地 Agent Loop 与工具执行能力。
- **[Tailcat](https://github.com/tailscale/tailcat)**：提供无需账号体系的 WireGuard + DERP 点对点加密隧道。
- **[Wails](https://wails.io)**：驱动轻量的跨平台原生桌面窗口与系统菜单栏集成。
