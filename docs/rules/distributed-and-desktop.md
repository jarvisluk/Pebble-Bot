# 跨机同步、远程桌面与包体依赖规范

> **触发条件**：**仅在修改 `internal/eventlog/`、`internal/syncer/`、`internal/cluster/`、`internal/state/`、`internal/tunnel/`、`internal/desktop/`、`internal/node/` 时阅读与生效。**

## 1. 跨机同步与状态合并铁律

- **禁止用本机自增 `id` 决定跨机消息时序**：跨机同步表（如 `messages`，见 `internal/state/store_messages.go`、`internal/state/sync_cursor.go`）在用户聊天时间线、协作回溯、交接摘要与 LLM 上下文查询（`ListMessages`、`RecentContextMessagesBefore`、`ListCollabMessages`、`RecentMessagesForHandoff` 等）中，**严禁仅按本机 SQLite `AUTOINCREMENT id` 排序或翻页**。后导入的远端历史消息会获得更大的本地 `id`，仅按 `id` 排序会导致旧消息跃至底部并挤出最新上下文。所有面向用户与上下文的查询必须按 `(created_at, id)` / 逻辑时间戳排序；本地 `id` **严格仅作为本机增量同步水位游标**（如 `ExportMessagesSince` 的 `id > afterRowID ORDER BY id ASC`）。
- **媒体目录单一真源（Single Source of Truth）**：Hub 媒体写入目录（`internal/hub/hub.go`、`internal/hub/media.go`，标准相对路径 `state/media/`）与 `syncer` 扫描/同步白名单（`internal/syncer/manifest.go`、`internal/syncer/service.go`）必须复用同一个路径 helper，禁止两侧各拼一套根目录导致附件漏同步。`syncer.ShouldSyncPath` 在放行 `workspaces/**` 与 `state/media/**` 的同时，必须持续严格拦截 `state/hub.db*`、`state/tailcat*`、`state/mirrors/**`、`.pebble`、`.env` 及符号链接，绝不泄露本机私密状态文件。
- **便携配置与实体合并必须带 `UpdatedAt` 与删除墓碑（Tombstone）**：跨机配置/实体同步（`internal/config/portable.go`、`internal/hub/sync_config.go`、`internal/syncer/conflicts.go`）必须通过 `UpdatedAt` 与显式删除墓碑（`Deleted` / tombstone）判定新旧与删除传播，**禁止在 Bot 或 Project ID 碰撞时静默远端覆盖（silent remote-wins）**；Project 发生 ID 碰撞时必须校验 `rootCommit`（`RootCommit`），防止不同 Git 仓库被误合并。
- **跨机写入记录 `OriginHost` 防回声**：跨节点产生或导入的消息与状态必须记录 `OriginHost`（`internal/state/messages.go`、`internal/state/sync_cursor.go`），在增量拉推与事件广播中识别来源节点，防止多机回声循环。
- **逻辑 `sessions` 元数据与本机 `runtime_session_id` 分离同步**：跨机同步仅同步逻辑会话元数据（`internal/state/sessions.go`，如会话标题、状态、交接备注、活跃时间等），严禁将宿主机本地 harness 的 `runtime_session_id` 跨机覆盖或当作远端有效运行时会话复用（本机运行时句柄绑定保持宿主机局部，见 `internal/state/harness_bindings.go`）。
- **异构新旧双节点多轮收敛测试硬门禁**：凡修改 `internal/eventlog/`、`internal/syncer/`、`internal/state/` 等涉及跨机同步、数据压实（compaction）、接收端过滤丢弃或墓碑删除（tombstone）的改动，**禁止仅通过单机或单轮同步断言验收**；必须补齐「异构新旧双节点连续多轮（≥3 轮）对账收敛测试」，硬断言第二轮起重复拉取、重复验签与带宽开销归零，杜绝新旧版本混跑死循环；同时确认压实/维护任务在升级后首次启动即可异步收敛，不留长周期窗口。

## 2. 远程桌面非侵入与物理用户优先

- **非侵入路径严格优先级**：桌面与浏览器任务（`internal/hub/desktop.go`、`internal/desktop/`、`internal/node/exec_desktop.go`）必须遵循以下优先级选路，上层可满足时禁止降级占用用户物理屏幕：
  1. **已有浏览器优先附着（Attach-First）与持久化隔离浏览器**：访问网页、登录、注册、支付或易触发风控的站点时，**一律先尝试附着到运行中的 Chrome/Edge/Chromium**（`pebble browser --auto-connect --pin-tab` 或 `--cdp <endpoint>`，必要时用 `pebble browser doctor` 诊断；`browserMode="attach"` 自动注入 `PEBBLE_BROWSER_AUTO_CONNECT=1`），**严禁跳过附着直接降级 `pebble gui` 坐标点击**，也禁止另起空白/临时无头 Profile 替代已登录或反爬/指纹浏览器；仅在新建 Pebble 托管会话时使用 `pebble browser --headed --profile <dir>`，无头 `headless` 仅限非登录、只读后台检查；
  2. 虚拟显示槽位（Virtual Display Slot，`internal/desktop/virtual.go`、`internal/desktop/pool.go`）；
  3. 后台无障碍树操作与 HiDPI 坐标点击（Background Accessibility / `pebble gui`）：优先 `pebble gui snapshot --app <App> -i -c`（穿透 Web/Electron 子树并优先 `@eN` 引用）与 `pebble gui focus`；确需根据 `pebble gui screenshot` 视觉坐标点击时，必须携带 `--coord-space screenshot_pixel --app <App> [--window-id <id>] --image-width <W> --image-height <H>` 或 `--coord-space window_logical`（远端 WS/Mesh 同步透传 `coordSpace`/`imageWidth`/`imageHeight`），由底层自动处理 HiDPI 缩放、窗口偏移与点击前聚焦；表单/复选框/自定义下拉点击失败时默认回退键盘导航（`Tab`/`Shift+Tab`、`Space`/`Enter`、`ArrowUp`/`ArrowDown` 或键入筛选、`Enter` 确认、`Escape` 关闭），严禁因点偏直接发起 `request_takeover`；
  4. 物理桌面（Physical Desktop，仅用于确需可见物理界面，或无法自动化的视觉/硬件/交互屏幕阻塞场景——如 QR、CAPTCHA、图片问答、滑块、Passkey/生物识别、SSO/短信/推送验证、系统弹窗、支付/最终确认等——保持可见浏览器窗口在前台并截图，直接经 `request_takeover` 交由用户接管；常规账号密码登录与 2FA/OTP 优先经 `request_secret` 凭据卡由 Bot 自主完成，严禁主动拒绝或被动中止）。
- **远程桌面采集单一真源（`../pebble-kit/desktop`）与零 fork 截图回退**：
  - `internal/desktop/kit_alias.go` 直接引用 `github.com/jarvisluk/pebble-kit/desktop`（由 `../pebble-kit/scripts/sync-desktop.sh --check` 守护无遗留受管副本）；严禁在 `bot-hub` 复制或分叉桌面采集/输入/音频实现，必须先在 `../pebble-kit/desktop/` 修改并运行 `make check-arch`、`../pebble-kit/scripts/sync-consumers.sh --test` 验证零漂移。
  - macOS 活跃 `ScreenCaptureKit` 会话存在时，静帧/回退截图必须优先走内存 `CaptureActiveNativeJPEG`（直接编码当前 `CVPixelBuffer`），禁止在流活跃期间高频 `exec` `/usr/sbin/screencapture` + `/usr/bin/sips` 导致菜单栏录屏紫标闪烁与 500ms+ 进程抖动。
- **物理桌面输入注入必须强制校验租约与物理用户优先**：
  - `Coordinator` 控制租约与让权原语（`ClaimControl`、`WaitHumanYield`、`BeginAITask` / `EndAITask`，见 `internal/desktop/coordinator.go`）必须在真实输入处理与执行链路（`internal/channel/desktop.go`、`internal/desktop/input_darwin.go`、`internal/desktop/input_linux.go`、`internal/node/exec_desktop.go`）中实际拦截与强制执行，禁止仅用于前端 UI 状态提示或仅存在于单元测试的假状态机；
  - 物理桌面键鼠注入必须尊重宿主机物理用户的实时 HID 活动，物理用户操作始终优先。

## 3. 内网依赖与移动端包体纪律

- 新增或升级重型网络、隧道或 CGo 依赖前，必须评估传递 Go 包依赖图膨胀以及对移动端 FFI 共享库（`cmd/libbothub/`）产物体积、构建耗时与双端（iOS / Android）兼容性的影响。
- 避免在 `internal/tunnel/` 与 `cmd/libbothub/` 中长期双轨维护功能重叠的多套内嵌隧道栈（如重叠承载 `tailcat` 与全量 `tsnet` 栈而缺乏单一收敛路线）；引入替代方案时必须同步明确收敛边界与清理计划。
- **跨端连通性与性能测试双路径规则**：凡涉及 Tailscale（`100.64.0.0/10`、`*.ts.net`、Tailscale IP/Serve/Funnel）的跨端测试、压测或 eval，必须同步补跑非 Tailscale 对照路径（真实局域网直连 `lan_direct` 或 Pebble 原生 Mesh 路径 `pebble_mesh`）并在报告中分开标注；若两机确实无非 Tailscale 直连路由，必须显式输出 `non_tailscale: unavailable (reason)`，严禁静默以 Tailscale 结果充当真实直连性能。

## 4. 自动化架构门禁

修改本规范覆盖的 Go 包时，提交前必须运行架构门禁（与 `make build && make test`、`make check-i18n` 配套）：

```bash
make check-arch
```

`make check-arch`（由 `internal/archcheck` 驱动）覆盖本文档的关键防回归检查，包括但不限于：

1. `internal/state/store_messages.go` 与 `internal/state/sync_cursor.go` 中除本地游标导出（`ExportMessagesSince`）外，面向用户与上下文的 `FROM messages` 查询不得仅按 `ORDER BY id` 排序；
2. `internal/syncer/manifest.go` 与 Hub 对齐 `state/media/` 单一真源路径，`syncer.ShouldSyncPath` 放行 `state/media/**` 且拒绝 `state/hub.db`、`state/tailcat-identity.json` 等本机私密状态；
3. `AGENTS.md` 正确链接本规范文档及 [编排、Harness 契约与上下文隔离规范](orchestration-and-context.md) 且文档非空；
4. `internal/desktop/kit_alias.go` 必须直接引用 `github.com/jarvisluk/pebble-kit/desktop` 且目录内不得残留旧的 `.go/.h/.m` 拷贝镜像（`TestPebbleKitDesktopSyncHeaders`），防止静默分叉。

确有正当例外需绕过某项静态规则时，须在对应代码行显式标注 `archcheck:allow` 并注明原因。
