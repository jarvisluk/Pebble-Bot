# Pebble 远程桌面 v2 协议与架构重构设计文档

> **状态**：已评审确认（D1–D4 已确认，D5 已移除；按 Phase 0 → Phase 1 分步实施）
> **适用范围**：Go Hub 后端（`internal/desktop/`、`internal/channel/`、`internal/desktophost/`、`internal/protocol/`、`internal/node/`）、Apple 原生端（macOS / iOS / iPadOS，`apps/apple/`）、Android 原生端（`apps/android/`）与 Web 前端（`web/`）。
> **规范对齐**：遵循 [AGENTS.md](../AGENTS.md)、[README.md](../README.md) 安全约束、[DESIGN.md](../DESIGN.md) 与 [docs/rules/native-clients.md](rules/native-clients.md)。

---

## 1. 背景与现状根因总结

### 1.1 问题现象

Pebble 远程桌面在**桌面端（macOS `Pebble.app`）与移动端（iOS / Android）**同时出现：
- 长时间或无限卡死在旋转加载态（`"Connecting H.264 video stream…"` / `"正在建立 H.264 视频流…"`）；
- 画面未就绪或卡死期间完全无法交互（鼠标/触控点击、拖拽、键盘输入无响应，且无明确报错或权限引导）。

### 1.2 已核实的跨端核心根因索引

| 维度 | 根因摘要 | 关键代码定位 |
|---|---|---|
| **macOS 采集与静屏挂死** | `ScreenCaptureKit`（`SCStream`）为脏帧驱动，静屏/休眠/锁屏时 `CMSampleBufferGetImageBuffer` 返回 `NULL` 被静默丢弃；`ForceKeyframe()` 仅置 `_forceKey=true` 不重编码上一帧；`stream:didStopWithError:` 仅置 `_stopped=true` 从不通知 Go `errCh`，导致 `StreamHub` 条目永久僵死；`StartVideoStream` 非阻塞唤醒屏幕且在采集启动前就下发 `meta`；`CMBlockBufferGetDataPointer` 未校验连续性；未设 `MaxKeyFrameIntervalDuration`。 | `internal/desktop/sck_darwin.m:46-48, 71, 129-164, 228-243, 289-294, 347-352`<br>`internal/desktop/sck_darwin.go:96-104, 201-206`<br>`internal/desktop/h264.go:322, 365-392` |
| **`StreamHub` 与 WS 拥塞缺陷** | `StreamHub` 不缓存最近 IDR/SPS/PPS，迟到/重连/丢帧订阅者永远等待下一 IDR；`go h.runShared` 早于 `st.subs[sub.id] = sub` 启动存在竞态；`auto` 预设默认以 `high`（2560px / 60fps / **16 Mbps**）起步；单次写 `>200ms` 触发 `applyCongestion` 并在 `streamCtrl==nil`（`ffmpeg` 路径从未回调 `onReady`）时反复杀停重启编码器；3s 写超时直接断开 WS；`frameCh` 丢帧逻辑会将旧关键帧重新压到增量帧之后导致乱序，并继续下发依赖已丢参考帧的增量帧。 | `internal/desktop/stream_hub.go:78-89, 164-167, 184-195, 199-213, 314-345`<br>`internal/channel/desktop_ws.go:101-108, 262, 280-306, 353-386, 452-492, 517-528`<br>`internal/desktop/h264.go:26, 424` |
| **远端目标 / Peer / Linux 缺陷** | 非本地目标进入 `serveRemoteDesktopWS`，下发 `0x11` JPEG、`target_state` 与**缺失宽高的 `meta`**（三端客户端均未处理 `0x11` 与 `target_state`）；`tailcat://` Peer 每帧缩略图和每次输入都新建并关闭一次完整 `tunnel.Connect`；远端代理改写 `Host` 时未安全同步 `Origin` 触发浏览器/Wails `403`；Linux `x11grab` 漏传 `-video_size`（默认截 `640x480` 而 `meta` 报 `1920x1080`）、忽略 `os.Getenv("DISPLAY")`、`h264_vaapi` 落入 `libx264`。 | `internal/channel/desktop_ws.go:87-93, 533-690`<br>`internal/channel/desktop_peer.go:106-158`<br>`internal/desktophost/modes.go:366-384`<br>`internal/channel/http.go:613-619`<br>`internal/desktop/h264.go:477, 496-551`<br>`internal/desktop/fallback.go:72-74` |
| **输入链路失效与阻塞** | 仓库不含外部 `bot-host`（`Pebble.app` 生产包默认走 OS fallback），macOS 每次鼠标移动/点击/按键都 fork 一次 `/usr/bin/osascript -l JavaScript`（150–400ms/次），128 槽 `inputCh` 迅速积压后在非 `move` 事件处阻塞 WS 读协程；未做 `AXIsProcessTrusted()` 预检，`CGEventPost` 无权限时以退出码 `0` 静默丢弃；WS/WebRTC 全盘吞掉 `SendInput` 错误；macOS fallback 缺失拖拽事件、数字/功能/标点/独立修饰键与真正 `keyup`；`UnifiedInput` 缺 `deltaX`；`streamInputDisabled` 仅在 WebRTC 生效。 | `internal/desktop/bothost.go:35-75`<br>`Makefile:162-172`<br>`internal/desktop/fallback.go:266, 269-489`<br>`internal/desktop/fallback_linux.go:164-242`<br>`internal/desktop/engine.go:70-87, 535-558`<br>`internal/channel/desktop_ws.go:134, 156, 181-187, 568-571` |
| **WebRTC 缺陷** | `webrtc.Configuration{}` 无 STUN/TURN、阻塞等待全量 ICE 收集（WAN/Tailcat 必败）；`SubscribeVideoStream` 在 ICE/DTLS 连通前启动导致静屏首帧 IDR 丢失且 `Connected` 不补发关键帧；`Disconnected` 直接销毁会话；无 `InputSession` 修饰键释放；SDP 协商 Baseline 而 SCK 编码 High Profile。 | `internal/desktop/webrtc.go:21, 155, 161, 314-326, 406-409, 426-439, 465-493` |
| **三端客户端共性与平台缺陷** | 三端 WS 视频均**无首帧超时看门狗**，后端静默停流或客户端解码失败时永久转圈不降级；Apple/Android 在 HEVC、轮询、暂停态仍误显示 `"Connecting H.264…"`；`isLocalDesktopTarget` 将 `host:<selfHostId>` 误判为远端；Apple 存在 `activeLayer==nil` 丢首帧竞态、加载态 60Hz `POST /api/desktop/input` 风暴、遮罩吞点击、`Cmd+*` 屏蔽与 `deltaX` 错发；Android 存在 `10ms` `dequeueOutputBuffer` 陷阱、`applyMeta` 跨线程竞态、`.pointerInput` 重置断拖拽；Web 存在 4 阶段串行启动瀑布（含空 ICE WebRTC 阻塞）、硬编码 `'hev1.1.6.L153.B0'`、隐藏 `<canvas>` 与无触控事件。 | `apps/apple/Pebble/H264StreamView.swift:257-285, 484-489, 591-604, 706, 838-964, 1064-1080`<br>`apps/apple/Pebble/Stage/StageDesktopCanvas.swift:211-243, 294-320`<br>`apps/android/app/src/main/java/ai/pebble/android/ui/desktop/H264SurfaceView.kt:385-387, 413-463, 484-491, 690-694, 881, 907-933`<br>`apps/android/app/src/main/java/ai/pebble/android/ui/desktop/StageDesktopCanvas.kt:62-83, 224-293, 324-348`<br>`web/src/components/DesktopStage.tsx:210, 231-291`<br>`web/src/components/desktop/wsH264Client.ts:94, 124-200, 292, 329-335`<br>`web/src/components/desktop/useDesktopStream.ts:215-218, 307, 435-523, 591`<br>`web/src/components/desktop/useDesktopInput.ts:61-91, 190-251` |

---

## 2. 架构决策记录（ADR）

### 2.1 背景与约束

Pebble（`bot-hub`）采用 **MIT 许可证**（[LICENSE](../LICENSE)），交付形态为单 Go 二进制 Hub + 原生 SwiftUI（macOS / iOS / iPadOS）+ 原生 Kotlin（Android）+ 内嵌 React Web UI。远端接入底座是零账号、零自建中继基础设施的 **`tailcat://`**（基于 TCP-over-WireGuard/DERP，`internal/tunnel/tunnel.go:40, 82`，移动端通过 `cmd/libbothub/tunnel.go` 内嵌）。远程桌面必须内联运行于 Stage 标签页、多机网格（`DesktopGrid`）与人机接管（`request_takeover`）流程内。

### 2.2 备选方案对比

| 方案 | 许可证与 Pebble MIT 兼容性 | Tailcat（TCP DERP）与 LAN 适配 | 内联 Stage / Grid / Takeover | 原生硬件解码与包体开销 | 结论 |
|---|---|---|---|---|---|
| **Split-Channel Binary WS v2（选定）** | **MIT**（100% 自主可控） | **原生契合**：直接复用现有 `tailcat://` / Tailscale / LAN，零 TURN/中继基础设施 | 完全内联，无缝支持单机、多机与接管 | 零拷贝 `VideoToolbox` / `MediaCodec` / `WebCodecs`；每端仅 ~350–450 行传输解析 | **采纳** |
| **RustDesk**（内嵌或 Sidecar） | **AGPL-3.0**（禁止内嵌进 MIT 闭源/宽许可工程）；**官方 Web Client V2 仅闭源 Pro 版提供** | 需额外运行 `hbbs`/`hbbr`（端口 21116–21119），与 Tailcat 重复 | **破坏体验**：无 Swift/Kotlin/Web SDK，只能跳外部 Flutter 窗口 | 仍受 macOS `CGDisplayStream` 黑屏（`rustdesk#16402`）与单流 SCTP 队头阻塞（`rustdesk#17271`）困扰 | **拒绝**（仅借鉴优秀机制） |
| **全端原生 WebRTC（`libwebrtc`）/ LiveKit SFU** | MIT（Pion）/ Apache-2.0（LiveKit） | **不适合 Tailcat**：UDP ICE 无法穿透纯 TCP `tailcat://`，跨 NAT 必须部署 TURN | 可内联，但需重构信令与权限体系 | iOS/Android 增重 **30–60 MB/端** C++ `libwebrtc`；LiveKit 仍需自研宿主机采集与输入注入 | **原生端拒绝**；Web 端降为可选/退场 |
| **共享 Rust/C/Go 客户端解码核心（FFI）** | MIT / Apache-2.0 | 与 WS v2 相同 | 可内联 | 硬件零拷贝仍须回传原生 `VT`/`MediaCodec`，Web 仍须独立 TS；为 ~400 行协议解析引入 5 目标 FFI 工具链得不偿失 | **拒绝**（改用自描述二进制头 + Golden Conformance 测试消除漂移） |
| **Sunshine+Moonlight / Selkies / Guacamole / noVNC** | GPLv3 / MPL+GPL / Apache-2.0 / BSD-3 | Sunshine UDP 难过 Tailcat；Guac/noVNC 延迟高 | 外部客户端或仅限 Web | Selkies 仅 Linux；Guacamole 依赖 Java+`guacd`+VNC/RDP | **拒绝** |

### 2.3 借鉴 RustDesk 什么 vs. 超越 RustDesk 什么

| 能力维度 | 借鉴自 RustDesk 的成熟思路 | Pebble v2 对 RustDesk 的关键超越 |
|---|---|---|
| **静屏节能 + 秒出首帧** | 画面未变时跳过重复编码（`would_block_if_equal`），新订阅者接入强制触发 IDR（`video_service.rs`） | `StreamHub` v2 缓存 `(CodecConfig, lastIDR, lastSeq)`，叠加 macOS 保留最近 `CVPixelBufferRef` 立即重编码 + 启动 300ms 首帧兜底，保证静屏首帧 `<100ms` |
| **macOS 采集可靠性** | 虚拟屏与 HiDPI 缩放规划 | 坚持并加固原生 **`ScreenCaptureKit` + `VideoToolbox`**，避免 RustDesk 旧 `CGDisplayStream` 在 macOS 15 黑屏（`rustdesk#16402`）；补齐 `didStopWithError:` 实时驱逐与非连续 `CMBlockBuffer` 拷贝 |
| **传输与输入抗拥塞** | 非阻塞每订阅者 `try_send` 扇出 | **视频 WS 与控制/输入 WS 物理双通道拆分**，根除 RustDesk 单条有序 TCP/SCTP 流在 `hevc_videotoolbox` 突发码率下冻结输入的问题（`rustdesk#17271`），辅以编码器 VBV 上限与 drop-to-next-IDR 队列 |
| **自适应 QoS** | 借鉴 `video_qos.rs` 多包延迟基线与「先降码率、后降帧率/分辨率」策略 | `auto` 保守起步（3 Mbps @ 30fps，LAN 自动上探）杜绝 16 Mbps 首包拥塞；单次写抖动绝不杀停编码器；慢速移动端降级独立迁移档位，不拖累 LAN 观众 |
| **Web 与移动端体验** | 移动端「触控板 / 直接触控」双模式、双指缩放、视图锁定、修饰键快捷栏 | **MIT 开源 WebCodecs**（对比闭源 Pro Web V2）；严格原生 SwiftUI / Material 3 控件；零外部中继服务 |

---

## 3. 总体架构与双通道传输设计

### 3.1 总体架构拓扑

```mermaid
flowchart LR
    subgraph Clients["Clients (Apple / Android / Web)"]
        VClient["Video WS Client (v2-hevc / v2-h264 / v2-jpeg)"]
        CClient["Control & Input WS Client (Independent)"]
    end

    subgraph Transport["Access Layer"]
        Direct["LAN / Tailscale / Tailcat DERP"]
        Proxy["desktophost Remote Proxy (127.0.0.1:3790, Local Origin Check)"]
    end

    subgraph Hub["Pebble Hub (HTTPServer.guard)"]
        VWS["GET /api/desktop/v2/video/ws"]
        CWS["GET /api/desktop/v2/control/ws"]
        SH["StreamHub v2 (CodecConfig + lastIDR Cache + Per-Sub Queue)"]
        QoS["QoS v2 Controller"]
        IDisp["inputDispatcher (Atomic Move Slot + Discrete Queue)"]
        PeerPool["peerTunnelPool (Reusable Tailcat / HTTP Clients)"]
    end

    subgraph LocalHost["Local Host OS"]
        Cap["macOS SCK+VT / Linux X11-PipeWire / Win WGC"]
        InNative["macOS CGo CGEventPost / Linux XTest / Win SendInput"]
    end

    subgraph RemoteTargets["Remote Targets"]
        PeerHost["Standby Peer Host (/api/peer/desktop/v2/*)"]
        ExecNode["Execution Node (/api/nodes/ws)"]
    end

    VClient --> Direct
    CClient --> Direct
    VClient --> Proxy
    CClient --> Proxy
    Direct --> VWS
    Direct --> CWS
    Proxy --> VWS
    Proxy --> CWS

    VWS --> SH
    VWS --> QoS
    QoS --> SH
    SH --> Cap
    CWS --> IDisp
    IDisp --> InNative

    VWS --> PeerPool
    CWS --> PeerPool
    PeerPool --> PeerHost
    VWS --> ExecNode
    CWS --> ExecNode
```

### 3.2 双通道 WebSocket 端点职责

| 通道 | 端点 | 传输内容 | 生命周期隔离 |
|---|---|---|---|
| **Video WS** | `GET /api/desktop/v2/video/ws?target=<id>&codec=<auto\|hevc\|h264\|jpeg>&preset=<auto\|ultra\|high\|medium\|low\|preview>` | **Server → Client**：36 字节定长头二进制帧（`CodecConfig` / `VideoFrame` / `StillJPEG`）+ 极少量控制 JSON（`video_ready` / `video_qos` / `target_state` / `pong` / `error`）。<br>**Client → Server**：`keyframe` / `profile` / `qos_feedback` / `pause` / `resume` / `ping`。 | 视频卡顿、编解码降级（`hevc→h264→jpeg`）、档位切换或重连**绝不中断**输入与状态通道。 |
| **Control & Input WS** | `GET /api/desktop/v2/control/ws?target=<id>` | **双向轻量 JSON**（常规单帧 `<200 B`）：`hello`、`display_metrics`、`permissions`、`screen_state`、`target_state`、`input`、`input_ack`、`blur`、`clipboard_get`/`clipboard_set`、`clipboard_data`、`ping`/`pong`、`error`。 | 与视频 TCP 拥塞完全隔离；视频尚未出帧或重连期间，权限状态、显示几何与输入仍实时可用。 |

### 3.3 建连、静屏秒出首帧与解耦输入时序

```mermaid
sequenceDiagram
    participant C as Client (Unified FSM)
    participant V as Hub /v2/video/ws
    participant K as Hub /v2/control/ws
    participant S as StreamHub v2 & SCK/VT
    participant I as inputDispatcher & CGEventPost

    par Parallel Open (5s Connect Timeout)
        C->>V: WS Upgrade (?target=local&codec=hevc&preset=auto)
        C->>K: WS Upgrade (?target=local)
    end

    K-->>C: JSON hello (displayMetrics, permissions, inputEnabled)
    Note over C: Display bounds & permissions known in <100ms

    V->>S: Subscribe (sub registered BEFORE runShared)
    alt Cached static/live IDR exists
        S-->>V: CodecConfig + cached lastIDR
    else Cold start (3s server first-frame watchdog)
        S-->>V: Capture started -> CodecConfig + Frame#1 IDR (300ms static seed fallback)
    end
    V-->>C: JSON video_ready (streamEpoch=1)
    V-->>C: BIN CodecConfig (msgType=0x01, avcC/hvcC + paramSets)
    V-->>C: BIN VideoFrame IDR (msgType=0x02, flags=0x01)
    Note over C: Hardware decode -> onFrameRendered -> State=Streaming

    loop Independent Interactive Control
        C->>K: JSON input (id=42, move coalesced / click / key)
        K->>I: Non-blocking dispatch + AXIsProcessTrusted check
        I-->>K: OK or accessibility_denied / input_disabled
        K-->>C: JSON input_ack (id=42, ok / code)
    end

    opt Video stall / codec fallback (HEVC -> H.264 -> JPEG)
        Note over C,V: Video WS steps down or reconnects; Control WS stays open
    end
```

### 3.4 协议版本、能力协商与 WebRTC / v1 兼容策略

1. **能力协商（`internal/protocol/protocol.go`）**：
   - 保持 `MinClientProtocol = 2`（`X-Pebble-Protocol` / `?proto=2` 校验规则不变），零破坏性升级。
   - `protocol.ServerInfo` 新增 `HostID string \`json:"hostId,omitempty"\``（由 `HTTPServer.selfHostID()` 填充），使客户端在首包 `/api/meta` 即可准确识别 `host:<selfHostID>` 为本地目标。
   - 新增服务端能力常量并由 `ServerCapabilitiesWithOptions` 广播：
     - `CapDesktopV2 = "desktop.v2"`（支持 `PEBBLE_DESKTOP_V2=0` 环境变量一键回退关闭广告）
     - `CapDesktopV2HEVC = "desktop.v2_hevc"`（当 `HostSupportsDesktopWSHEVC() == true` 时广播）
     - `CapDesktopV2RemoteVideo = "desktop.v2_remote_video"`（支持统一远端节点/Peer v2 流）
   - 新增远端节点能力常量：`CapNodeDesktopV2Video = "node.desktop_v2_video"`（Phase 2 节点原生 H.264 转发）。
2. **v1 端点共存**：
   - Phase 0 / Phase 1 保留所有 v1 端点（`/api/desktop/stream/ws`、`/api/desktop/input`、`/api/desktop/frame`、`/api/desktop/stream/offer`、`/api/desktop/stream/close`）；旧客户端或当服务器未广播 `"desktop.v2"` 时自动走 v1。
3. **WebRTC 处置**：
   - Phase 0 起从 Web 默认启动路径中移除空 ICE WebRTC 瀑布，改为仅在显式 `?transport=webrtc`（实验性 LAN 选项）时启用；原生 Apple / Android **不引入** `libwebrtc`。
   - Phase 1 修复 `internal/desktop/webrtc.go` 的 pre-DTLS 丢首帧（推迟 `SubscribeVideoStream` 至 `PeerConnectionStateConnected`）与 `InputSession` 修饰键泄漏；Phase 2 按评审结论 D2 决定保留为 LAN 可选开关或彻底下线。

### 3.5 安全边界与 CSWSH-Safe Remote Proxy 修复

严格维持 [README.md](../README.md) 安全章节的所有不变量：
1. **鉴权与作用域（`internal/channel/http.go:610-679`、`internal/channel/auth.go:409-511`）**：
   - `/api/desktop/v2/video/ws` 与 `/api/desktop/v2/control/ws` 均受 `HTTPServer.guard` 保护，当配置 `apiToken`、`deviceTokens` 或经 `viaTailcat` / `viaTailscale` 隧道进入时强制校验 `Authorization: Bearer <token>` 或 `SameSite=Strict, HttpOnly` 的 `bot_hub_token` Cookie；非隧道 loopback 监听维持 Host 白名单校验。
   - `principalScoped`（Bot / MCP / `computer_use` 令牌）对 `/api/desktop/v2/*` 保持 **403 Forbidden**；`principalDevice` 仅允许拥有 `*` / `all` / `api` / `hub` 作用域的令牌访问。
2. **Token 轮换与优雅关停**：两条 v2 WS 均纳入 `s.wsWG` 并监听 `s.sseResetChan()`，API Token 轮换或服务停机时立即以 `websocket.StatusPolicyViolation ("token rotated")` 断开。
3. **Remote Proxy `Origin` 安全修复（`internal/desktophost/modes.go:366-399`）**：
   - **绝不削弱**上游 Hub 的 `HTTPServer.guard`（`internal/channel/http.go:613-619`）。
   - 在本地远端代理（`127.0.0.1:3790`，已包裹 `requireLoopbackHost`）进入 `ReverseProxy` 前新增本地 CSWSH 中间件：若请求携带非空 `Origin`，解析其 `Scheme` 与 `Host` 并严格校验 `(originURL.Scheme == "http" || originURL.Scheme == "https") && originURL.Host == r.Host`；不匹配则直接返回 `403 {"error":"cross-origin request rejected"}`。
   - 仅当请求同时通过 `requireLoopbackHost` 与本地 `Origin` 校验、原始 `pr.In.Header.Get("Origin") != ""` 且 `upstream != nil`（`http://` / `tailscale://` 模式）时，才在 `ReverseProxy.Rewrite` 中改写 `pr.Out.Header.Set("Origin", upstream.Scheme+"://"+upstream.Host)`；对原本无 `Origin` 的原生 Apple/Android 请求**绝不**注入伪造 `Origin`。
4. **全局输入禁控与 Peer 权限天花板**：
   - 在 `Engine.SendInput`（`internal/desktop/engine.go:535`）统一校验 `e.streamInputDisabled.Load()`，覆盖 v2 Control WS、v1 WS、HTTP `POST /api/desktop/input` 与 WebRTC DataChannel，禁用时返回 `ErrInputDisabled`（`code: "input_disabled"`）。
   - `/api/peer/desktop/v2/*` 维持 `peerDesktopViewAllowed()`（`peer_view_disabled`）与 `peerDesktopControlAllowed()`（`peer_control_disabled`）本地硬上限。
5. **连接与包长配额**：`video/ws` 设置 `SetReadLimit(64 << 10)`；`control/ws` 设置 `SetReadLimit(256 << 10)`（剪贴板文本上限 `256 KiB`）；单目标最大并发 v2 观众数默认 `16`（超限返回 `too_many_viewers`）。

---

## 4. 线协议规范 v2

### 4.1 固定 36 字节二进制帧头（大端字节序，自然对齐）

`/api/desktop/v2/video/ws` 上**每一条二进制 WebSocket 消息**均由 **36 字节定长头 + `payloadLen` 字节负载**组成（总长严格满足 `len(msg) == 36 + payloadLen`；任意截断、超长或 `ver != 0x02` 的帧必须视为协议错误并断开触发降级/重连）：

| 字节偏移 | 长度 | 字段 | 类型 | 语义 |
|---:|---:|---|---|---|
| `0` | 1 | `ver` | `uint8` | 固定为 `0x02` |
| `1` | 1 | `msgType` | `uint8` | `0x01`=`CodecConfig`；`0x02`=`VideoFrame`；`0x03`=`StillJPEG` |
| `2` | 1 | `codec` | `uint8` | `0x01`=`H.264`；`0x02`=`HEVC`；`0x03`=`JPEG` |
| `3` | 1 | `flags` | `uint8` | 位掩码：`0x01`=Key/IDR、`0x02`=ConfigChanged、`0x04`=Discontinuity（前序有丢帧或迟到重放跳号）、`0x08`=RemoteFallback、`0x10`=IdleHeartbeat（静屏启动种子帧或静屏重编码帧，照常渲染但不计入活跃 FPS） |
| `4` | 2 | `streamEpoch` | `uint16be` | 单调递增会话纪元；采集重启、编解码切换、分辨率/档位或参数集变更时**必须** `+1` 并重置 `seq = 1` |
| `6` | 2 | `reserved` | `uint16be` | 保留字段，发送端写 `0x0000`，v2 解析器忽略（前向兼容） |
| `8` | 8 | `ptsUs` | `uint64be` | 单调采集时间戳（微秒，8 字节自然对齐） |
| `16` | 4 | `seq` | `uint32be` | `streamEpoch` 内单调帧序号（每新纪元从 `1` 开始；`CodecConfig` 同样占位递增） |
| `20` | 4 | `payloadLen` | `uint32be` | 紧随 36 字节头后的有效负载字节数 |
| `24` | 2 | `width` | `uint16be` | 编码图像像素宽度（有效帧恒 `> 0`） |
| `26` | 2 | `height` | `uint16be` | 编码图像像素高度（有效帧恒 `> 0`） |
| `28` | 2 | `logicalW` | `uint16be` | 目标显示器逻辑宽度（用于指针映射） |
| `30` | 2 | `logicalH` | `uint16be` | 目标显示器逻辑高度 |
| `32` | 2 | `logicalX` | `int16be` | 有符号显示器逻辑原点 X（兼容多屏负坐标） |
| `34` | 2 | `logicalY` | `int16be` | 有符号显示器逻辑原点 Y |

### 4.2 负载格式选型与精确定义（显式 `CodecConfig` + AVCC/HVCC 4 字节长度前缀）

**统一格式决定**：视频流采用 **显式 `CodecConfig` 包 + 4 字节大端长度前缀 NALUs（AVCC / HVCC）**，彻底取消客户端 Annex-B 逐字节扫描。

- **Apple（`AVSampleBufferDisplayLayer` / `VideoToolbox`）**：`CodecConfig` 中的原始参数集直接传入 `CMVideoFormatDescriptionCreateFrom{H264,HEVC}ParameterSets(..., nalUnitHeaderLength: 4)`；`VideoFrame` 负载**零拷贝**直接封装为 `CMBlockBuffer`，省去现有「SCK AVCC → Annex-B → Apple AVCC」双重拷贝。
- **Web（`WebCodecs`）**：直接使用 `CodecConfig` 携带的服务端实算 `codecStr` 与原始 ISO BMFF `avcC`/`hvcC` `description` 调用 `VideoDecoder.configure(...)`，`VideoFrame` 负载**零拷贝**传入 `EncodedVideoChunk`，彻底根治 Safari/WebKit HEVC 兼容问题及 `'hev1.1.6.L153.B0'` 硬编码错误。
- **Android（`MediaCodec`）**：从 `CodecConfig` 参数集直接拼装 `csd-0`/`csd-1`；对 `VideoFrame` 仅按 4 字节长度跳转 `k` 次（典型 1–4 个 NALU，复杂度 $O(N_{\text{nalus}})$ 而非 $O(\text{bytes})$），在拷贝进 `MediaCodec.getInputBuffer()` 时将每个 4 字节长度头原地改写为 `0x00 0x00 0x00 0x01`。
- **Go 服务端**：macOS `sck_darwin.m` 从 `VideoToolbox` 直接拿到 AVCC/HVCC 负载与 `CMFormatDescription` 的 `avcC`/`hvcC` atom（零转换）；Linux/Windows `ffmpeg` 路径由 `AnnexBSplitter` 将已拆出的 NALU 改写为 4 字节长度头并用纯 Go 辅助函数生成 `avcC`/`hvcC` 与 RFC 6381 `codecStr`。

各 `msgType` 负载精确定义：

1. **`msgType = 0x01`（`CodecConfig`）** — 每新 `streamEpoch` 首个 IDR 前及参数集/分辨率变化时必发（`flags |= 0x02`）：
   ```text
   [codecStrLen: uint8]                      // RFC 6381 编解码器字符串字节长（如 11 -> "avc1.640028"）
   [codecStr:    codecStrLen bytes UTF-8]    // 服务端根据真实 SPS/VPS 计算，如 "avc1.640033" / "hvc1.1.6.L120.90"
   [descLen:     uint16be]                   // ISO BMFF avcC / hvcC box 字节长（WebCodecs description；无则 0）
   [description: descLen bytes]              // ISO/IEC 14496-15 §5.3.3.1 (avcC) 或 §8.3.3.1 (hvcC)
   [psCount:     uint8]                      // 原始参数集数量（H.264 通常 2: SPS,PPS；HEVC 通常 3: VPS,SPS,PPS）
   repeat psCount times:
     [nalType: uint8]                        // H.264: 7=SPS, 8=PPS；HEVC: 32=VPS, 33=SPS, 34=PPS
     [nalLen:  uint16be]                     // 原始 NALU 字节数（不含起始码或 4B 长度前缀）
     [nalData: nalLen bytes]
   ```
2. **`msgType = 0x02`（`VideoFrame`）** — 单个完整访问单元（Access Unit，仅切片/SEI NALU）：
   ```text
   repeat until payloadLen consumed:
     [nalLen:  uint32be]                     // > 0 且 offset + 4 + nalLen <= payloadLen
     [nalData: nalLen bytes]
   ```
   规则：任何 `flags & 0x01 != 0`（IDR）之前，服务端保证同 `streamEpoch` 的匹配 `CodecConfig` 已下发；凡发生参数集/分辨率/档位变化时，服务端**必须**递增 `streamEpoch` 并重置 `seq = 1`（防止缓存的 `CodecConfig` 回放出现低于先前帧的 `seq`）。迟到订阅者接入时先回放当前 `streamEpoch` 缓存的 `[CodecConfig, lastIDR]`，若期间已有增量帧（`lastSeq > lastIDRSeq`），随后的实时新 IDR 须置位 `FlagDiscontinuity (0x04)`。
3. **`msgType = 0x03`（`StillJPEG`）** — `codec = 0x03`，负载为完整原始 JPEG 字节流；36 字节帧头强制填充合法的 `width`/`height`/`logicalW`/`logicalH`/`logicalX`/`logicalY`（彻底消除 v1 `0x11` 缺失几何坐标的缺陷）。

#### 字节级手算 Golden 示例（`CodecConfig`，H.264 1920×1080，总长 86 字节）

- Header（36B，偏移 `0..35`）：
  `02 01 01 02`（`ver=2, msgType=CodecConfig, codec=H264, flags=ConfigChanged`）
  `00 01 00 00`（`streamEpoch=1, reserved=0`）
  `00 00 00 00 00 0F 42 40`（`ptsUs=1000000`）
  `00 00 00 01`（`seq=1`）
  `00 00 00 32`（`payloadLen=50`）
  `07 80 04 38`（`width=1920, height=1080`）
  `07 80 04 38`（`logicalW=1920, logicalH=1080`）
  `00 00 00 00`（`logicalX=0, logicalY=0`）
- Payload（50B = `12 + 22 + 1 + 8 + 7`）：
  - `0B` + `"avc1.640028"`（`61 76 63 31 2E 36 34 30 30 32 38`，12B）
  - `00 14`（`descLen=20`）+ `01 64 00 28 FF E1 00 05 67 64 00 28 AC 01 00 04 68 CE 38 80`（20B 标准 `avcC`，共 22B）
  - `02`（`psCount=2`，1B）
  - `07 00 05 67 64 00 28 AC`（SPS，8B）
  - `08 00 04 68 CE 38 80`（PPS，7B）

### 4.3 `video/ws` 与 `control/ws` 统一 JSON Schema

#### A. `/api/desktop/v2/video/ws` 文本帧
- **Server → Client**：
  - `video_ready`（仅在采集成功启动或 `streamEpoch` 切换时发送）：
    ```json
    {"type":"video_ready","streamEpoch":1,"codec":"hevc","preset":"medium","fps":30,"bitrateKbps":3000,"backend":"sck/hevc","transportClass":"lan"}
    ```
  - `video_qos`：
    ```json
    {"type":"video_qos","streamEpoch":1,"preset":"medium","fps":30,"bitrateKbps":2250}
    ```
  - `target_state`：
    ```json
    {"type":"target_state","target":"node:mac-mini","state":"live|frozen|stopped|offline|permission_denied","code":"","error":""}
    ```
  - `error`：
    ```json
    {"type":"error","code":"screen_recording_denied","error":"macOS Screen Recording permission is denied...","retryable":false}
    ```
  - `pong`：`{"type":"pong","ts":1733180000000}`
- **Client → Server**：
  - `{"type":"keyframe"}`
  - `{"type":"profile","preset":"auto|ultra|high|medium|low|preview","maxWidth":1920,"maxHeight":1080}`
  - `{"type":"qos_feedback","rttMs":24,"decodeMs":3.8,"decodedFps":30,"droppedFrames":0,"queueDepth":1}`
  - `{"type":"pause"}` / `{"type":"resume"}` / `{"type":"ping","ts":1733180000000}`

#### B. `/api/desktop/v2/control/ws` 文本帧
- **Server → Client**：
  - `hello`（建连立即下发，不等待视频首帧）：
    ```json
    {
      "type": "hello",
      "target": "local",
      "canonicalTarget": "host:macbook-pro",
      "platform": "darwin",
      "targetState": "live",
      "displayMetrics": {
        "logicalX": 0, "logicalY": 0,
        "logicalWidth": 1512, "logicalHeight": 982,
        "pixelWidth": 3024, "pixelHeight": 1964
      },
      "inputEnabled": true,
      "permissions": {
        "screenRecording": "granted",
        "accessibility": "granted"
      },
      "screen": {"target": "local", "owner": "idle"}
    }
    ```
  - `display_metrics`（分辨率/多屏拓扑变化时实时推送）：
    ```json
    {"type":"display_metrics","logicalX":0,"logicalY":0,"logicalWidth":1512,"logicalHeight":982,"pixelWidth":3024,"pixelHeight":1964}
    ```
  - `input_ack`（所有失败输入必回；所有携带 `id > 0` 的离散输入必回；高频 `move` 成功时可省略以省流量）：
    ```json
    {"type":"input_ack","id":42,"ok":true}
    {"type":"input_ack","id":43,"ok":false,"code":"accessibility_denied","error":"macOS Accessibility permission is required to inject input"}
    ```
  - `permissions`：`{"type":"permissions","screenRecording":"granted|denied|not_determined|unsupported","accessibility":"granted|denied|not_determined|unsupported"}`
  - `target_state` / `screen_state` / `clipboard_data`（`{"type":"clipboard_data","id":44,"ok":true,"text":"..."}`）/ `pong` / `error`
- **Client → Server**：
  - `input`：
    ```json
    {
      "type": "input",
      "id": 42,
      "event": {
        "kind": "move|down|up|click|double_click|right_click|wheel|keydown|keyup|key|text",
        "nx": 0.512, "ny": 0.341,
        "x": 774.1, "y": 334.9,
        "button": "left|right|middle",
        "clickCount": 1,
        "dx": 0, "dy": -120,
        "key": "a", "code": "KeyA",
        "shift": false, "ctrl": false, "alt": false, "meta": true,
        "text": ""
      }
    }
    ```
    *坐标解析规则*：若 `nx`/`ny` 同时存在且为有限数，服务端优先以实时 `displayMetrics` 映射为 `x = logicalX + clamp(nx,0,1)*logicalWidth`、`y = logicalY + clamp(ny,0,1)*logicalHeight`（确保即便视频尚未出帧或刚缩放也可精准命中）；否则使用 `x`/`y` 并钳制到显示器逻辑边界内。
  - `{"type":"blur"}`（立即触发 `InputSession.ReleaseEvents()`）、`{"type":"ping","ts":...}`、`{"type":"clipboard_get","id":44}`、`{"type":"clipboard_set","id":45,"text":"..."}`。

### 4.4 结构化错误码与三端双语 i18n 映射表

遵循 `AGENTS.md`：Go 后端仅下发英文规范文案 + 结构化 `code`，三端词典（`apps/apple/Pebble/strings-{en,zh}.json`、`apps/android/app/src/main/java/ai/pebble/android/i18n/Strings{En,Zh}.kt`、`web/src/lib/i18n/{en,zh-CN}.ts`）同步维护，通过 `make check-i18n` 校验零漂移：

| `code` / UI 状态 | 产生方 | i18n Key | English (`en`) | 简体中文 (`zh`) |
|---|---|---|---|---|
| `screen_recording_denied` | Server | `deskScreenRecordingDenied` *(已有)* | `macOS Screen Recording permission is denied. Enable Pebble in System Settings → Privacy & Security → Screen & System Audio Recording, then retry.` | `macOS 屏幕录制权限未开启，请在「系统设置 → 隐私与安全性 → 屏幕与系统音频录制」中允许 Pebble 后重试。` |
| `accessibility_denied` | Server | `deskAccessibilityDenied` | `Accessibility permission is required for mouse and keyboard control.` | `需要开启「辅助功能」权限以控制鼠标和键盘。` |
| `capture_stalled` | Server | `deskCaptureStalled` | `Host screen capture stopped responding.` | `宿主机屏幕采集无响应。` |
| `capture_interrupted` | Server | `deskCaptureInterrupted` | `Host screen capture was interrupted; reconnecting…` | `宿主机屏幕采集已中断，正在重连…` |
| `stream_timeout` | Client | `deskStreamTimeout` | `Timed out waiting for video stream.` | `等待视频流超时。` |
| `decoder_failed` | Client | `deskDecoderFailed` | `Video decoder failed; switching to compatibility mode.` | `视频解码失败，正在切换兼容模式。` |
| `target_offline` | Server | `deskTargetOffline` | `Target desktop is offline.` | `目标桌面当前离线。` |
| `input_disabled` | Server | `deskInputDisabled` | `Remote input is temporarily disabled on this host.` | `宿主机已暂时禁用远程输入。` |
| `input_overloaded` | Server | `deskInputOverloaded` | `Input queue is busy; retry your action.` | `输入队列繁忙，请重试操作。` |
| `too_many_viewers` | Server | `deskTooManyViewers` | `Too many active viewers on this desktop.` | `当前桌面观看连接数已达上限。` |
| `unsupported_slot` | Server | `deskUnsupportedSlot` | `Virtual screen slot is not supported on this host.` | `当前宿主机不支持该虚拟屏幕槽位。` |
| `peer_view_disabled` | Server | `deskPeerViewDisabled` | `Peer screen viewing is disabled on this host.` | `该宿主机已禁止集群对端查看屏幕。` |
| `peer_control_disabled` | Server | `deskPeerControlDisabled` | `Peer desktop control is disabled on this host.` | `该宿主机已禁止集群对端远程控制。` |
| *(state: `Connecting`)* | Client | `deskStateConnecting` | `Connecting to desktop…` | `正在连接桌面…` |
| *(state: `WaitingFirstFrame`)* | Client | `deskStateWaitingFrame` | `Waiting for video frame…` | `正在等待首帧画面…` |
| *(state: `Reconnecting`)* | Client | `deskStateReconnecting` | `Reconnecting…` | `正在重连…` |
| *(state: `Paused`)* | Client | `deskStatePaused` | `Stream paused` | `画面已暂停` |
| *(CTA / Toggle)* | Client | `deskSwitchCompat` | `Compat Mode` | `兼容模式` |
| *(CTA / Toggle)* | Client | `deskRestartToApplyPerm` | `Restart Pebble to apply permission` | `重启 Pebble 以使权限生效` |
| *(CTA / Toggle)* | Client | `deskInputTrackpad` | `Trackpad` | `触控板` |
| *(CTA / Toggle)* | Client | `deskInputDirectTouch` | `Direct Touch` | `直接触控` |
| *(CTA / Toggle)* | Client | `deskLockCanvas` | `Lock View` | `锁定视图` |
| *(CTA / Toggle)* | Client | `deskCaptureShortcuts` | `Capture Shortcuts` | `透传快捷键` |

*(Stage 视图停止引用误导性的 `deskH264Connecting`，在三端词典原子迁移以保持 `internal/i18ncheck` 通过。)*

---

## 5. 服务端采集、`StreamHub` v2、自适应 QoS 与进程内原生输入注入

### 5.1 macOS `ScreenCaptureKit` + `VideoToolbox` 加固（`internal/desktop/sck_darwin.{h,m,go}`）

1. **零拷贝原生 AVCC/HVCC + 显式配置回调**：
   - 新增 C 导出回调：`goSCKOnConfig(handle, payloadPtr, payloadLen)`、`goSCKOnFrame(handle, dataPtr, dataLen, isKey, ptsUs)`、`goSCKOnError(handle, msg, errCode)`。
   - `bh_vt_output_callback` 校验 `CMBlockBufferIsRangeContiguous(dataBuffer, 0, totalLength)`；非连续时经 `CMBlockBufferCopyDataBytes` 拷贝至连续缓冲后原样输出 4 字节 BE 长度前缀 NALUs（不再重写为 Annex-B）。从 `CMFormatDescription` 提取 `avcC`/`hvcC` atom（`kCMFormatDescriptionExtension_SampleDescriptionExtensionAtoms`）与参数集，在首帧 IDR 前及参数集变更时触发 `goSCKOnConfig`。
2. **静屏必出首帧与即时 `ForceKeyframe`**：
   - 在串行队列 `cap.sampleQueue` 上持有并管理最近一帧 `CVPixelBufferRef _lastPixelBuffer`（`CVPixelBufferRetain` / teardown 释放）。
   - 配置 `kVTCompressionPropertyKey_MaxKeyFrameIntervalDuration = 2.0`（秒）与 `MaxKeyFrameInterval = fps * 2`。
   - `bh_sck_force_keyframe`：置 `_forceKey = true` 并异步派发到 `sampleQueue`——若 `_lastPixelBuffer != NULL && !_stopped` 且距上次提交超过 `16ms`，立即以单调 `CACurrentMediaTime()` 时间戳重新提交 `_lastPixelBuffer` 强制编码 IDR，并标记 `flags |= FlagIdleHeartbeat (0x10)`（避免虚高客户端活跃 FPS 统计）！
   - **启动静屏兜底（300ms Seed）**：`startCaptureWithCompletionHandler` 成功后 `dispatch_after(300ms)` 于 `sampleQueue` 检查 `_receivedAnyFrame`；若仍为 `false` 且 `!_stopped`：
     - 在 `@available(macOS 14.0, *)` 上调用 ScreenCaptureKit 原生 `SCScreenshotManager.captureImageWithFilter:configuration:completionHandler:` 抓取单帧填充 `_lastPixelBuffer` 并编码 Frame #1 IDR（置 `FlagKey | FlagIdleHeartbeat`）；
     - 在 macOS 12.3–13 上通过 `SCStream.updateConfiguration:completionHandler:` 触发刷新并等待首帧（**禁止**调用在 macOS 15+/26 SDK 中已标记为 `API_UNAVAILABLE(macos(15.0))` 的 `CGDisplayCreateImage`）。
   - **按需唤醒**：`h264.go` 通过 `CGDisplayIsAsleep(CGMainDisplayID())` 仅在显示器确实休眠时调用 `wakeMacDisplay(true)` 等待 450ms，已唤醒时不引入额外启动延迟。
3. **致命错误上报与服务端首帧看门狗**：
   - `stream:didStopWithError:` 调用 `goSCKOnError` 并置 `_stopped = true`，Go 侧映射 `SCStreamErrorUserDeclined (-3801)` → `ErrScreenRecordingDenied`，其余系统停止/拓扑变化 → `ErrCaptureInterrupted`，立即唤醒 `startNativeVideoStream` 退出并驱逐僵死 `StreamHub` 条目。
   - 检查 `VTCompressionSessionEncodeFrame` 返回的 `OSStatus`：仅 `status == noErr` 时清除 `_forceKey`；连续 3 次编码/回调非 `noErr` 即触发 `goSCKOnError` 重建会话。
   - 仅在 `bh_sck_start` 成功返回后发出 `video_ready`；`StreamHub.runShared` 内置 **3.0s 服务端首帧看门狗**，超时零帧直接取消采集、清理流条目并下发 `capture_stalled`。

### 5.2 `StreamHub` v2（`internal/desktop/stream_hub.go`）

```go
type VideoPacketV2 struct {
    MsgType  uint8  // 0x01 CodecConfig | 0x02 VideoFrame | 0x03 StillJPEG
    Codec    uint8  // 0x01 H264 | 0x02 HEVC | 0x03 JPEG
    Flags    uint8
    Epoch    uint16
    Seq      uint32
    PTSUs    uint64
    Width    uint16
    Height   uint16
    LogicalW uint16
    LogicalH uint16
    LogicalX int16
    LogicalY int16
    Payload  []byte // 不可变共享切片，支持零拷贝多订阅者扇出
}
```

1. **消除启动竞态**：在持有 `h.mu` 与 `st.mu` 时先注册 `st.subs[sub.id] = sub`，再执行 `go h.runShared(sctx, st)`。
2. **缓存 `(lastConfig, lastIDR)` 并严格保障 P 帧参考链安全**：
   - `sharedVideoStream` 缓存当前 `streamEpoch` 的 `lastConfig`、`lastIDR`、`lastIDRSeq`、`lastSeq`；凡发生参数集/分辨率/档位变化，立即递增 `streamEpoch` 并重置 `seq = 1` 后刷新缓存，确保同一纪元内 `seq` 永不倒退。
   - 迟到/重连订阅者接入时若缓存命中，**立刻**投递 `[lastConfig, lastIDR]`（`<1ms` 送达）：
     - 若 `lastSeq == lastIDRSeq`（画面自上次 IDR 起完全静止）：直接置 `sub.needIDR = false`，后续首张增量帧可无损参考 `lastIDR` 解码；
     - 若 `lastSeq > lastIDRSeq`（已有新增量帧产生）：订阅者先用 `lastIDR` 秒出画面，同时保持 `sub.needIDR = true`、标记 `sub.markDiscontinuity = true` 并触发限频 `ForceKeyframe()`，等实时新 IDR 到达时为其置位 `FlagDiscontinuity (0x04)` 后无缝接续实时增量流（绝不将旧参考帧与新 P 帧错配，且客户端可据此平滑接受 `seq` 跳号而不重复请求关键帧）。
3. **单一每订阅者非阻塞 `subQueue`（根除双重缓冲与 IDR 乱序）**：
   - 废除 `StreamHub.sub.ch` + `desktop_ws.frameCh` 两级 channel，改为每订阅者一个受互斥锁保护的 `subQueue`（`pendingConfig` + `pendingKey` + 容量 4 的 `deltas` 环形队列 + 1 缓冲 `notifyCh`）：
     - **收到 `CodecConfig`**：覆盖 `pendingConfig`。
     - **收到 IDR（`Flags & 0x01 != 0`）**：原子**清空**积压的过期 `deltas`，写入 `pendingKey`（保留 `pendingConfig` 在其之前），置 `needIDR = false`；保证 `Seq` 严格递增，**绝不出现增量帧排在 IDR 之前**。
     - **收到 Delta**：若 `needIDR == true` 直接丢弃；若 `len(deltas) < 4` 追加；否则清空 `deltas`、置 `needIDR = true`、标记下一 IDR 携带 `FlagDiscontinuity (0x04)` 并发起限频关键帧请求（`minGap = 1s`）。**丢弃旧 Delta 后绝不继续入队依赖它的新 Delta**。

### 5.3 自适应 QoS v2（`internal/desktop/qos.go`（新增））

1. **传输感知的保守初始档位（杜绝 16 Mbps 首包拥塞）**：
   - `preset=auto` 统一从 **`medium`（1600px / 30fps / 3 Mbps）** 起步：
     - `viaTailcat(r)`（DERP TCP 中继）：初始 `2.5 Mbps @ 30fps`，自动上限 `medium`（`4 Mbps`）；
     - `viaTailscale(r)` / 非本地 WAN：初始 `3 Mbps @ 30fps`，自动上限 `high`（`10 Mbps @ 60fps`）；
     - Loopback / LAN：初始 `4 Mbps @ 30fps`，持续流畅 3s 后升至 `high`（`12 Mbps @ 60fps`），视口 `>1920px` 时可升至 `ultra`（`25 Mbps @ 60fps`）。
2. **码率优先平滑退避 + 多观众隔离**：
   - 忽略 Frame #1 IDR 与单次 `<800ms` 写抖动，WS 单帧写超时由 `3s` 放宽至 `8s`。
   - 仅当持续拥塞（写耗时 EWMA `>80ms` 持续 1.5s，或连续 `>=3` 次写 `>100ms`，或客户端 `qos_feedback` 丢帧率 `>5%`）时按 `25%` 步长下调该订阅者的 `wantBitrateKbps`（最小间隔 `1.5s`）。
   - `sharedVideoStream` 取同档位所有活跃订阅者 `wantBitrateKbps` 的最小值（钳制在档位 `[floor, ceiling]` 内）下发 `SetBitrate`；当单个慢速移动端持续 `>=4s` 低于档位下限时，**仅该订阅者**退订当前档位并迁移至下一档位（`high → medium → low`），LAN 观众零抖动、零重启。

### 5.4 远端目标、集群 Peer 隧道池与 Linux / Windows 采集

1. **Peer 隧道连接池（`internal/channel/desktop_peer.go`）**：
   - 新增 `peerTunnelPool` 按规范化 `peer.URL` 复用持久化 `tailcat.Client`、`*http.Transport` 与 WS Dialer（空闲 2 分钟回收，传输报错自动摘除重建），消除每次缩略图轮询/输入调用重建 WireGuard+DERP 握手的灾难开销。
   - 新增 `/api/peer/desktop/v2/video/ws` 与 `/api/peer/desktop/v2/control/ws`，活跃 Hub 经连接池直接对端透传 v2 H.264/HEVC 流（对旧 Peer 降级为完整几何信息的 `StillJPEG`）。
2. **远端执行节点（`node:*`）**：
   - Phase 1：`/api/desktop/v2/video/ws` 轮询 `desktop_thumb` 时保留 `internal/node/exec_desktop.go:115-120` 已返回的完整像素与逻辑边界，打包为标准 36 字节头 `StillJPEG`（`msgType=0x03, flags=FlagRemoteFallback`）；`/api/desktop/v2/control/ws` 透传 `desktop_input` 并返回真实 `input_ack`。
   - Phase 2：对广播 `node.desktop_v2_video` 能力的节点，经 `/api/nodes/ws` 转发原生 H.264 `VideoPacketV2`，突破 6 FPS JPEG 上限。
3. **Linux 与 Windows 采集计划**：
   - **Linux（`internal/desktop/h264.go`、`display_linux.go`（新增））**：Phase 0/1 通过 X11 根窗口几何（或虚拟屏配置分辨率）获取真实宽高，显式传入 `x11grab -video_size WxH`，Native 模式回退读取 `os.Getenv("DISPLAY")`，补全 `h264_vaapi` 参数分支，`AnnexBSplitter` 输出 4 字节长度前缀 AVCC；Phase 2 接入 Wayland/PipeWire（`xdg-desktop-portal` ScreenCast + `pipewiresrc`）。
   - **Windows（`internal/desktop/capture_windows.go`（新增））**：Phase 1 加固 `gdigrab` 真实虚拟屏边界；Phase 2 升级 DXGI Desktop Duplication / WGC + Media Foundation 硬件 H.264 编码器。

### 5.5 进程内原生输入注入与无阻塞合并调度

1. **macOS CGo `CGEventPost`（`internal/desktop/input_darwin.go`（新增）、`internal/desktop/input_darwin.m`（新增），`//go:build darwin && cgo`）**：
   - 彻底取代每事件 fork `/usr/bin/osascript`（单事件延迟 `<1ms`）。
   - **辅助功能预检**：调用 `AXIsProcessTrusted()`（1s TTL 缓存，调用 `Permissions()`/`RequestPermission()` 时立即失效）；未授权时立即返回 `ErrAccessibilityDenied`（`code: "accessibility_denied"`），绝不静默吞掉。
   - **完整鼠标与拖拽**：跟踪按键按住状态，移动时按住左/右/中键自动发送 `kCGEventLeftMouseDragged` / `RightMouseDragged` / `OtherMouseDragged`；按 `clickCount` 设置 `kCGMouseEventClickState`。
   - **2D 精细滚轮**：`CGEventCreateScrollWheelEvent2(..., kCGScrollEventUnitPixel, 2, dy, dx, 0)`，同时兼容 `dx`/`deltaX` 与 `dy`/`deltaY`（`UnifiedInput` 新增 `DeltaX float64 \`json:"deltaX,omitempty"\``）。
   - **完整键盘与 Unicode/IME**：补全数字 `0-9`、`F1-F12`、ANSI 标点、`ForwardDelete (0x75)` 及左右独立修饰键（`Command`/`Shift`/`Option`/`Control`/`CapsLock`）；真正区分 `keydown`（`keyDown=true`）与 `keyup`（`keyDown=false`）并设置 `CGEventSetFlags`，完整支持 `Cmd+*`、长按与 `InputSession.ReleaseEvents()`；`kind="text"`/`"type"` 使用 `CGEventKeyboardSetUnicodeString`（每包 `<=20` UTF-16 码元），零 AppleScript Automation 依赖、不污染剪贴板。
2. **服务端无阻塞输入合并队列（`internal/channel/desktop_v2_control.go`（新增））**：
   ```go
   type inputDispatcher struct {
       mu          sync.Mutex
       pendingMove *desktop.UnifiedInput // O(1) 原子覆盖最新鼠标位置，永不积压
       moveWake    chan struct{}         // cap 1
       discreteCh  chan queuedInput      // cap 64: down/up/click/wheel/keydown/keyup/text/blur
   }
   ```
   - WS 读协程**永不阻塞**：`move` 写入 `pendingMove` 并唤醒 worker；离散事件非阻塞入队 `discreteCh`，队满直接回 `input_ack{ok:false, code:"input_overloaded"}`。
   - 单顺序 worker 优先消费 `discreteCh`（消费带坐标的离散事件前清空旧 `pendingMove`，防点击回跳），再消费 `pendingMove`；断连或 `blur` 时确定性释放所有按住按键/修饰键。
3. **Linux / Windows 与 `bot-host` 退场**：
   - Linux（`internal/desktop/input_linux.go`（新增），Phase 2）：X11/Xvfb 改用进程内持久化 X11 `XTest`（纯 Go `xgb/xtest`，完整支持拖拽与分体 `keydown`/`keyup`），Wayland 走 `org.freedesktop.portal.RemoteDesktop` / `/dev/uinput`。
   - Windows（`internal/desktop/input_windows.go`（新增），Phase 2）：纯 Go `user32.dll` `SendInput`（`MOUSEEVENTF_ABSOLUTE|MOUSEEVENTF_VIRTUALDESK` + `KEYEVENTF_UNICODE`）。
   - `bot-host`（`internal/desktop/bothost.go`）：Phase 0/1 保留为显式设置 `BOT_HOST_BIN` 时的可选旧钩子，Phase 2 三端原生能力齐备后正式退场（见 D3）。

---

## 6. 三端客户端统一架构（Apple / Android / Web）

### 6.1 统一 9 状态机（`DesktopSessionState`）

三端（Swift / Kotlin / TypeScript）实现完全一致的 9 状态机，配单调 `attemptId` 防止过期回调污染状态或重复跳级降级：

```mermaid
stateDiagram-v2
    [*] --> Disconnected
    Disconnected --> Connecting : userOpen / tabVisible

    Connecting --> WaitingFirstFrame : Video WS onOpen
    Connecting --> BlockedPermission : screen_recording_denied
    Connecting --> Connecting : dial timeout (5s) / fail -> next tier
    Connecting --> DegradedPolling : v2 WS unavailable -> HTTP poll
    Connecting --> Error : tiers exhausted

    WaitingFirstFrame --> Streaming : onFrameRendered
    WaitingFirstFrame --> BlockedPermission : screen_recording_denied
    WaitingFirstFrame --> Connecting : watchdog (4s) / decoder_failed / capture_stalled -> next tier
    WaitingFirstFrame --> DegradedPolling : v2-jpeg failed -> HTTP poll
    WaitingFirstFrame --> Error : target_offline / asleep / exhausted

    Streaming --> Paused : userPause / occluded / background
    Streaming --> BlockedPermission : screen_recording_denied
    Streaming --> Reconnecting : WS drop / pong timeout (15s) / 3x decode fail

    Reconnecting --> Streaming : reconnected & onFrameRendered
    Reconnecting --> BlockedPermission : screen_recording_denied
    Reconnecting --> Connecting : 3x reconnect fail -> next tier
    Reconnecting --> Error : 5x total reconnect fail

    DegradedPolling --> Paused : userPause / background
    DegradedPolling --> BlockedPermission : screen_recording_denied
    DegradedPolling --> Error : >=2 consecutive HTTP errors
    DegradedPolling --> Connecting : manualRetry

    Paused --> Connecting : userResume / visible
    BlockedPermission --> Connecting : permGranted / manualRetry
    Error --> Connecting : manualRetry / wake
    Error --> DegradedPolling : userSwitchCompat
```

#### 统一定时器、退避与降级阶梯（三端常数逐毫秒一致）
- `WS_CONNECT_TIMEOUT = 5_000 ms`（Video WS 与 Control WS HTTP 101 握手截止）；
- `FIRST_FRAME_WATCHDOG = 4_000 ms`（`onOpen` 或 `streamEpoch` 变更至首帧实际绘制 `onFrameRendered`）；
- `PING_INTERVAL = 5_000 ms` / `PONG_TIMEOUT = 15_000 ms`（双通道应用层 JSON `ping`/`pong`，弥补 Apple `hubWebSocketSession` 无自动 Ping 的缺口）；
- `RECONNECT_BACKOFF = [500, 1000, 2000, 4000, 8000] ms`（±20% 抖动；连续 `Streaming` 满 `10_000 ms` 重置索引）；
- `FRAME_POLL_TIMEOUT = 10_000 ms`（替换当前 Apple/Android 的 45s），连续失败 `2` 次即报 `Error`（最坏 ~20s，对比现状 36–135s）；
- **自动降级阶梯（按 `attemptId` 每档仅触发一次）**：
  1. `v2-hevc`（`supports("desktop.v2") && supports("desktop.v2_hevc") && isLocalTarget && clientHWHEVC`）
  2. `v2-h264`（`supports("desktop.v2") && isLocalTarget`）
  3. `v2-jpeg`（远端目标 `node:*` / standby `host:<peer>` 直入此档；本地 `v2-h264` 失败自动回落）
  4. `DegradedPolling`（仅旧版无 `desktop.v2` 服务端或代理封锁 Video WS 时启用）

#### 统一 UI 状态展示映射（彻底消除误导性 `"Connecting H.264…"`）

| 状态 | 画布画面 | 居中覆盖层 / 提示条 | 操作按钮 | 覆盖层点击穿透 |
|---|---|---|---|---|
| `Connecting` | 黑色画布 | Spinner + `deskStateConnecting` | 无 | 穿透（`false`） |
| `WaitingFirstFrame` | 黑底或柔化缩略图 | Spinner + `deskStateWaitingFrame` | 无 | 穿透（`false`） |
| `Streaming` | 实时 GPU 渲染面 | 隐藏（工具栏徽标显示真实编解码 `HEVC`/`H.264`/`JPEG · N fps`） | 工具栏 | N/A |
| `Reconnecting` | **冻结保留最后一帧**（无黑屏闪烁） | 底部胶囊条：Spinner + `deskStateReconnecting` | 胶囊内 `Retry` | 仅胶囊可点 |
| `DegradedPolling` | 实时 JPEG 画布 | 首帧后隐藏，工具栏显示 `Compat Frame · N fps` | 工具栏 | 穿透（`false`） |
| `Paused` | 冻结末帧（压暗） | 居中 `deskStatePaused`（**无** Spinner） | `Resume` | 仅按钮可点（`true`） |
| `BlockedPermission` | 深色画布 | `deskScreenRecordingDenied` + TCC 缓存重启提示（`deskRestartToApplyPerm`） | `System Settings` + `Retry` | 拦截（`true`） |
| `Error` | 深色画布或压暗末帧 | 按 `code` 映射双语文案 | `Retry`（+ `Compat Mode` / `Wake`） | 拦截（`true`） |

- **`accessibility_denied` 不阻断视频**：画面持续流畅播放，底部显示可关闭的非阻塞提示胶囊（`deskAccessibilityDenied` + `System Settings` + `deskRestartToApplyPerm`）。
- **规范目标本地判定（三端统一 `isLocalTarget`）**：
  优先查 `targets` 列表匹配 `id`/`canonicalId` 的 `local == true`；否则判断 `target` 为 `""` / `"local"` / `"virtual:*"` / `"local:virtual:*"`，或 `selfHostId != ""` 且等于 `"host:<selfHostId>"` / 前缀 `"host:<selfHostId>:virtual:"`（利用 `ServerInfo.hostId` 与 `clusterActiveHostId`），根除 `host:<selfHostId>` 误判。

### 6.2 三端解码器与生命周期核心修复

1. **Apple（macOS / iOS / iPadOS，`apps/apple/Pebble/`）**：
   - 修复 `activeLayer == nil` 丢首帧竞态：`H264DecoderWorker` 无条件缓存最新 `(pendingConfig, pendingKeyPacket)`；`attach(layer:owner:)` 发现 `next != nil` 且未报告连接或图层更换时立即回放缓存或调用 `onNeedKeyframe()`。
   - 全量上报 CoreMedia / VideoToolbox `OSStatus` 与 `AVSampleBufferDisplayLayerFailedToDecodeNotification` / `renderer.status == .failed`，首帧前失败或连续 3 次解码失败触发 `decoder_failed` 降级。
   - 替换无条件遮罩拦截：使用 `.allowsHitTesting(overlayHasCTA)`，确保被动 Spinner 不吞点击且 Retry/Settings 按钮可点。
   - 停止加载期 60Hz `POST /api/desktop/input` 风暴（ephemeral `move` 绝不回退 HTTP POST，统一走 Control WS + 60Hz 客户端合并）。
   - 严格遵循 `docs/rules/native-clients.md`：业务视图零 `#if os(...)` 分支（平台差异收口于 `H264StreamView.swift` / `Platform.swift`），使用 `AppFont` 与原生 `.toolbar`/`.bordered`/`.borderedProminent`。
2. **Android（Kotlin / Compose，`apps/android/`）**：
   - 将同步 `10ms` `dequeueOutputBuffer` 彻底重构为**专用 `HandlerThread("pebble-video-decode")` 上的异步 `MediaCodec.Callback`**：`onOutputBufferAvailable` 无论耗时 3ms 还是 45ms 均可直接 `releaseOutputBuffer(idx, true)` 并触发 `onFrameRendered`；`onError` 走统一 `attemptId` 锁定失败回调。
   - 串行化配置与帧处理至同一 `HandlerThread`，彻底消灭 OkHttp 线程与 `mainHandler` 并发 `applyMeta` 竞态。
   - 首连 WS URL 直接携带 `preset`，移除 `onOpen` 立即发 `profile` 导致服务端二次重启编码器的多余开销。
   - `.pointerInput(target, inputMode)` 稳定 key（经 `rememberUpdatedState` 读取最新几何与缩放），根除帧尺寸更新打断拖拽。
   - 严格使用 `PebbleFont` 与 Material 3 原生组件（`TopAppBar`、`FilterChip`、`Button`、`FilledTonalButton`、`ModalBottomSheet`）。
3. **Web（React / TS / WebCodecs，`web/src/`）**：
   - 消除 4 阶段串行启动瀑布：检测到 `"desktop.v2"` 后挂载瞬间并行打开 Video WS + Control WS，后台并发拉取 targets/windows。
   - 删除硬编码 `'hev1.1.6.L153.B0'`，使用 `CodecConfig` 携带的 `codecStr` + `description` 执行 `VideoDecoder.isConfigSupported`（`prefer-hardware` → `no-preference` → 降级），全量捕获 `VideoDecoder.error` 与同步 `decode()` 异常。
   - 原生支持 `StillJPEG`（`createImageBitmap` 绘制到 `<canvas>`）并保持 `<canvas>` 在重连/暂停态挂载不 `hidden`，防止焦点丢失。

### 6.3 桌面与移动端交互体验（借鉴 RustDesk 最佳实践）

- **桌面端输入修复**：
  - macOS `SampleBufferCanvasNSView` 新增工具栏 `Capture Shortcuts`（`Cmd+*` 透传开关，默认关闭避免劫持本地 `Cmd+W/Q/Tab`）、修正 Forward Delete（`keyCode 117 → "Delete"`）、滚轮发送标准 `dx`/`dy`（替换错误字段 `deltaX`）、实现 `NSTextInputClient` 支持中文/日文 IME 输入。
  - Web `useDesktopInput.ts` 迁移至统一 Pointer Events（`onPointerDown/Move/Up/Cancel` + `setPointerCapture` + `touch-action: none`）与 `compositionstart/end`，同步兼容桌面鼠标与移动浏览器触控。
- **移动端触控与键盘（iOS / iPadOS / Android）**：
  - **触控板（Trackpad，窄屏手机默认）vs. 直接触控（Direct Touch，宽屏平板默认）**切换，持久化至本地配置；触控板模式提供可见虚拟光标、单指相对移动、单指点按左键、双指点按右键、双指滑动滚轮、双击按住拖拽。
  - **双指捏合缩放（1.0×–4.0×）+ 双指平移 + 视图锁定（`Lock View`）**：指针映射先逆变换视口缩放与偏移，再投影至显示器逻辑矩形。
  - **原生紧凑修饰键与功能键栏**（SwiftUI `.bordered`/`.borderedProminent` + `AppFont.caption`；Android Material 3 `FilterChip` + `PebbleFont.caption`）：锁存式 `Ctrl` / `Alt` / `Cmd` / `Shift`（单次组合自动抬起，精确发送 `keydown`/`keyup`）+ `Esc` / `Tab` / 方向键 / `Del` / `Home` / `End` / 软键盘切换。
  - **外接硬件键盘**：iPadOS `SampleBufferCanvasView` 支持 `canBecomeFirstResponder` + `pressesBegan/Ended`（`UIKey`）；Android 桌面容器处理 `onPreviewKeyEvent`。

### 6.4 `DesktopGrid` 与侧边栏预览（`BotDetail`）对齐

- `DesktopGrid`（`/api/desktop/grid/ws`，`0x10`）保持轻量 JPEG 缩略图协议不变，在 Swift/Kotlin 客户端补齐 `15s` 心跳超时与清晰状态展示。
- **侧边栏预览（`BotDetailView.swift` / `BotDetailScreen.kt`）改为订阅单目标 `/api/desktop/grid/ws`（`maxDim=640, maxFps=2`）**：零硬件编码/解码槽占用，彻底消除侧边栏与 Stage 争抢 `DesktopStreamHub` 租约和 `preFirstFrameFailureSeq` 的历史竞态。

---

## 7. 性能 SLA、跨端 Golden Conformance 测试与验收门禁

### 7.1 可量化性能与可靠性 SLA（p95）

| 指标 | LAN（`<5ms` RTT） | Tailcat DERP WAN（`30–80ms` RTT） | 蜂窝移动网（`80–200ms` RTT，2–5 Mbps） | 验收条件 |
|---|---|---|---|---|
| **首帧时间 TTFF（动态画面）** | **≤ 250 ms** | **≤ 600 ms** | **≤ 1.2 s** | 点击打开 → 首帧像素完成绘制 |
| **首帧时间 TTFF（静态/空屏，含冷启、迟到、重连）** | **≤ 300 ms** | **≤ 700 ms** | **≤ 1.3 s** | 宿主机屏幕 **0 像素变动**下由缓存 IDR 或保留缓冲重编码送达 |
| **输入端到端延迟（画面空闲）** | **≤ 30 ms** | **≤ 100 ms** | **≤ 220 ms** | 点击/按键 → 宿主机原生注入 + `input_ack` |
| **输入端到端延迟（视频 100% 满载）** | **≤ 50 ms** | **≤ 150 ms** | **≤ 300 ms** | 60fps 全屏滚动下 **0 队头阻塞**（独立 Control WS + 移动合并） |
| **故障检测与降级上限** | **≤ 4 s**（首帧看门狗）/ **≤ 5 s**（建连） | 同左 | 同左 | **零无限转圈**：全阶梯降级或明确报错+重试 **≤ 12 s**（现状 ∞ / 36–135 s） |
| **分辨率/多屏拓扑切换恢复** | **≤ 1.0 s** | **≤ 1.2 s** | **≤ 1.8 s** | 新 `streamEpoch` + `CodecConfig` + IDR 无缝恢复 |
| **短时断网恢复** | **≤ 1.5 s** | **≤ 2.5 s** | **≤ 3.5 s** | 链路恢复起算，退避 `0.5s→1s→2s→4s→8s` + 抖动 |
| **锁屏 / `SCStream` 中断恢复** | 告警 **≤ 2.0 s**；解锁恢复 **≤ 3.0 s** | 同左 | 同左 | `didStopWithError:` 即时驱逐僵死流，下发 `capture_interrupted` |
| **权限缺失提示可见时间** | **≤ 1.0 s** | **≤ 1.0 s** | **≤ 1.0 s** | `screen_recording_denied` / `accessibility_denied` 附直达设置按钮 |
| **静屏带宽与输入 CPU 开销** | 静屏 **≤ 50 Kbps**；60Hz 移鼠 **< 2% CPU** | 同左 | 同左 | 零 `osascript` 进程风暴；100 次连断零 Goroutine/FD 泄漏 |

### 7.2 单一真源跨端 Golden Conformance 测试（替代 Rust FFI 消除漂移）

新增共享夹具目录 `testdata/desktop_v2/`（新增）：
- `testdata/desktop_v2/framing_vectors.json`（新增）：36B 帧头、`CodecConfig`（含 `codecStr`/`avcC`/`hvcC`/`paramSets`）、H.264/HEVC IDR 与增量帧、`Discontinuity` 标志、完整几何 `StillJPEG`，以及截断/非法版本/超长负载拒绝用例。
- `testdata/desktop_v2/control_vectors.json`（新增）：`hello`、`display_metrics`、`input`（含 `nx`/`ny`、`dx`/`dy`、`Cmd+*`、Forward Delete、IME `text`）、`input_ack`、`blur`、`permissions`、`target_state` 与全量结构化错误码。
- `testdata/desktop_v2/state_machine_vectors.json`（新增）：确定性事件序列，验证 5s 建连、4s 首帧看门狗、降级阶梯、退避重置与「不可达无限转圈」不变量。

四端复用仓库现有原生测试入口：
- **Go**：`go test ./internal/desktop/... ./internal/channel/... ./internal/protocol/...`
- **Apple（Swift）**：独立 `@main` 测试 `apps/apple/Tests/DesktopV2ConformanceTests.swift`（新增），直接 `swiftc` 编译执行（与现有 `apps/apple/Tests/DeepLinkRouteTests.swift` 同范式）
- **Android（Kotlin）**：JUnit 测试 `apps/android/app/src/test/java/ai/pebble/android/DesktopV2ConformanceTest.kt`（新增），运行 `./scripts/android-gradle.sh :app:testDebugUnitTest`（或 `make android-test`）
- **Web（TS/JS）**：Node 原生测试 `web/src/lib/desktopV2.test.mjs`（新增），经 `make test-web`（`web/package.json:10`）执行

### 7.3 服务端故障注入集成测试与仓库验收门禁

服务端自动化集成测试必覆盖 5 类故障场景：
1. **静屏首帧与迟到加入测试**：模拟采集器仅产 1 个 IDR 后永久阻塞 → 校验第 1、第 2、重连第 3 观众均在 `<100ms` 内收到完整 `(CodecConfig, IDR)` 且 P 帧参考链合法；
2. **慢速观众隔离与 drop-to-IDR 顺序测试**：1 快 + 1 阻塞观众 → 校验快观众 100% 收到帧且码率不受影响，慢观众跳过增量直至下一 IDR 且 `Seq` 严格单调（绝不先收增量后收 IDR）；
3. **`SCStream` 中断驱逐测试**：注入 `goSCKOnError` → `<100ms` 驱逐 `StreamHub` 条目并推送 `capture_interrupted`，新订阅自动重建；
4. **输入洪峰与错误回传测试**：突发 500 个 `move` + 离散 `click`/`key` → WS 读协程零阻塞、`move` 合并为最新坐标、无权限或禁控时返回 `input_ack{ok:false, code}`；
5. **安全与代理不变量测试**：API Token 轮换同时关闭 Video WS 与 Control WS；`streamInputDisabled` 阻断全路径输入；`desktophost/modes.go` 允许合法本地 `Origin` 透传同时拒绝跨站 `Origin`；`peerTunnelPool` 跨多次缩略图与输入复用同一隧道。

按 `AGENTS.md` 改动范围矩阵执行门禁：
- **纯后端 / 协议 PR**：`make vet && make test && make test-web` + Swift/Kotlin 一致性测试（不跑视觉截图）。
- **含 UI / 文案 / 工具栏 PR**：`make check-native && make check-i18n && make web && make build`，并按 `docs/rules/visual-regression.md` 对改动的远程桌面画布/遮罩/工具栏输出浅深色 + 宽窄屏视觉回归画廊。

---

## 8. 分步迁移与回滚计划（PR 粒度）

### Phase 0（P0 — v1 现网止血，零破坏性变更）

| PR | 核心改动与涉及文件 | 验证与回滚 |
|---|---|---|
| **PR 0.1：macOS 采集与 `StreamHub` 止血** | `internal/desktop/sck_darwin.{h,m,go}`（`didStopWithError:` → `errCh`、VT `OSStatus` 检查、保留 `CVPixelBufferRef` 供 `ForceKeyframe` 重编码、300ms 静屏兜底、`MaxKeyFrameIntervalDuration`、连续 `CMBlockBuffer` 拷贝）；`internal/desktop/h264.go`（采集启动后再发 `meta`、按需唤醒）；`internal/desktop/stream_hub.go`（先注册订阅再 `go runShared`、缓存最近 IDR+SPS/PPS）。 | `make test` + 静屏/中断单测。<br>**回滚**：直接 revert PR（纯服务端向后兼容）。 |
| **PR 0.2：macOS 原生输入、WS 拥塞与代理 `Origin` 修复** | `internal/desktop/input_darwin.go`（新增）、`internal/desktop/input_darwin.m`（新增）（CGo `CGEventPost`、`AXIsProcessTrusted()`、完整拖拽/键码/Unicode/`deltaX`）；`internal/desktop/engine.go`（`DeltaX`、`ErrAccessibilityDenied`、全局 `streamInputDisabled` 门禁）；`internal/channel/desktop_ws.go`（`auto` 3 Mbps 起步、修复 `frameCh` 乱序、禁止单次 200ms 杀重启、`inputDispatcher` 合并队列、上报输入错误）；`internal/desktophost/modes.go`（本地 CSWSH 校验 + 安全改写上游 `Origin`）。 | `make vet && make test` + 输入洪峰与代理 `Origin` 测试。<br>**回滚**：revert PR。 |
| **PR 0.3：三端首帧看门狗、解码竞态与提示文案止血** | Apple：`apps/apple/Pebble/H264StreamView.swift`、`Stage/StageDesktopCanvas.swift`、`API.swift`、`Store.swift`、`strings-{en,zh}.json`；Android：`H264SurfaceView.kt`、`StageDesktopCanvas.kt`、`DesktopScreen.kt`、`PebbleStore.kt`、`ApiClient.kt`、`Strings{En,Zh}.kt`；Web：`wsH264Client.ts`、`useDesktopStream.ts`、`useDesktopInput.ts`、`DesktopStage.tsx`、`en.ts`/`zh-CN.ts`。落地 5s 建连 + 4s 首帧看门狗、Apple `activeLayer` 缓存与停发 60Hz HTTP 风暴、Android 异步 `MediaCodec.Callback` 与 `applyMeta` 串行化、Web 移除默认 3s WebRTC 瀑布并修正 HEVC 编解码串、消除误导 `"Connecting H.264…"`。 | `make test && make test-web && make check-native && make check-i18n && make web && make build` + 桌面遮罩定向截图。<br>**回滚**：按端独立 revert。 |

### Phase 1（P1 — Split-Channel Binary WS v2 核心，能力开关灰度）

| PR | 核心改动与涉及文件 | 验证与回滚 |
|---|---|---|
| **PR 1.1：协议能力与 Golden Conformance 套件** | `internal/protocol/protocol.go`（`HostID`、`CapDesktopV2`、`CapDesktopV2HEVC`、`CapDesktopV2RemoteVideo`、`CapNodeDesktopV2Video`）；`testdata/desktop_v2/*.json`（新增）；`internal/channel/desktop_v2_wire.go`（新增）；`apps/apple/Pebble/DesktopV2Protocol.swift`（新增）+ `apps/apple/Tests/DesktopV2ConformanceTests.swift`（新增）；`apps/android/app/src/main/java/ai/pebble/android/ui/desktop/DesktopV2Protocol.kt`（新增）+ `apps/android/app/src/test/java/ai/pebble/android/DesktopV2ConformanceTest.kt`（新增）；`web/src/components/desktop/desktopV2Protocol.ts`（新增）+ `web/src/lib/desktopV2.test.mjs`（新增）。 | 四端 Golden Conformance 全绿。<br>**回滚**：无运行时行为变更。 |
| **PR 1.2：服务端 v2 双通道 WS、QoS v2 与 Peer 隧道池** | `internal/channel/http.go`（挂载 `/api/desktop/v2/{video,control}/ws` 与 `/api/peer/desktop/v2/{video,control}/ws`）；`internal/channel/desktop_v2_video.go`（新增）；`internal/channel/desktop_v2_control.go`（新增）；`internal/desktop/qos.go`（新增）；`internal/desktop/stream_hub.go`（`VideoPacketV2` + `subQueue`）；`internal/channel/desktop_peer.go`（`peerTunnelPool` + Peer v2 透传）；`internal/desktop/webrtc.go`（pre-DTLS 与 `InputSession` 修复）。 | 全量服务端集成测试 + `make test`。<br>**回滚**：设置 `PEBBLE_DESKTOP_V2=0` 停止广播 `desktop.v2`，客户端即时无感回退至已加固 v1。 |
| **PR 1.3：三端统一 v2 状态机与解耦 Control WS** | Apple：`DesktopControlClient.swift`（新增）、`H264StreamView.swift`、`StageDesktopCanvas.swift`、`HubStore+DesktopNetwork.swift`；Android：`DesktopControlClient.kt`（新增）、`H264SurfaceView.kt`、`StageDesktopCanvas.kt`、`DesktopScreen.kt`、`PebbleStoreDesktopNetwork.kt`；Web：`useDesktopControl.ts`（新增）、`wsH264Client.ts`、`useDesktopStream.ts`、`useDesktopInput.ts`、`DesktopStage.tsx`。 | 四端 Conformance + `make check-native && make check-i18n && make test-web && make web && make build` + LAN/Tailcat 实测。<br>**回滚**：`PEBBLE_DESKTOP_V2=0` 或客户端 revert。 |
| **PR 1.4：`DesktopGrid` 心跳与侧边栏预览对齐** | `DesktopGridClient.swift`、`DesktopGridClient.kt`、`BotDetailView.swift`、`BotDetailScreen.kt`（侧边栏切换单目标 `grid/ws` 预览，补齐 15s 心跳）。 | `make test && make check-native && make check-i18n`。 |

### Phase 2（P2 — 跨平台宿主机补齐、移动端体验升级与旧链路清理）

| PR | 核心改动与涉及文件 |
|---|---|
| **PR 2.1：Linux / Windows 宿主机补齐与节点 H.264 转发** | `internal/desktop/display_linux.go`（新增）、`internal/desktop/h264.go`（`-video_size`/`DISPLAY`/VAAPI/PipeWire）、`internal/desktop/input_linux.go`（新增，XTest/Portal）、`internal/desktop/capture_windows.go`（新增，WGC/DXGI）、`internal/desktop/input_windows.go`（新增，`SendInput`）、`internal/node/exec_desktop.go`（`node.desktop_v2_video` H.264 转发）。 |
| **PR 2.2：移动端与桌面端高阶交互** | 原生 SwiftUI / Material 3 触控板 vs. 直接触控模式、双指缩放与视图锁定、修饰键快捷栏、iPadOS/Android 硬件键盘、macOS `Cmd+*` 透传与 `NSTextInputClient` IME、Web PointerEvents 触控与 IME（按 `docs/rules/visual-regression.md` 执行多端视觉回归）。 |
| **PR 2.3：旧协议与 `bot-host` 清理** | 按评审结论 D2/D3 决定下线 WebRTC 默认代码与 `bot-host` 外部钩子；后续在 `MinClientProtocol = 3` 周期移除 v1 `/api/desktop/stream/ws`。 |

---

## 9. 待评审确认项（Open Decisions）

在进入 Phase 0 / Phase 1 编码前，以下 4 项设计决策（D1–D4）已评审确认：

1. **D1 — v2 NALU 打包格式（推荐：显式 `CodecConfig` + 4 字节大端长度前缀 AVCC/HVCC）**：Apple `CMBlockBuffer` 与 Web `WebCodecs` 零拷贝、彻底解决 Safari HEVC 兼容问题，Android 端仅 $O(N_{\text{nalus}})$ 原地写起始码。是否确认采用？
2. **D2 — WebRTC（`internal/desktop/webrtc.go`）长期去留（推荐：Phase 0 移出 Web 默认链路，Phase 2 彻底移除或仅保留 `?transport=webrtc` 实验开关）**：Split-Channel Binary WS v2 已统一覆盖 LAN + Tailcat DERP + 全端，避免维护两套媒体栈。是否确认？
3. **D3 — 外部 `bot-host`（`internal/desktop/bothost.go`、`Makefile`）退场时机（推荐：Phase 0/1 保留 `BOT_HOST_BIN` 显式开关不破坏自定义环境，Phase 2 全平台进程内原生输入就绪后移除）**：是否同意？
4. **D4 — macOS TCC 缓存与 Ad-Hoc 签名体验风险**：Ad-Hoc 签名（`-`）每次重编都会重置 macOS Screen Recording 与 Accessibility 授权（`Makefile:187`），且 `CGPreflightScreenCaptureAccess()` 进程级缓存需重启 `pebble host-daemon` 才刷新（`internal/desktop/permissions_darwin.go:14`）。建议在 `BlockedPermission` 与 `accessibility_denied` 横幅上明确提供「重启 Pebble 使权限生效」操作，并建议本地开发统一使用固定证书签名。是否确认？

> Related: [Pebble Bot Official Site](https://jarvisluk.github.io/Pebble-Bot/) · [中文官网](https://jarvisluk.github.io/Pebble-Bot/zh/) · [README](../README.md)
