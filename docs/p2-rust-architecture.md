# Pebble P2 架构设计 RFC：轻量内网、统一桌面宿主与 OS 级 Harness 沙箱

> **状态**：架构设计 RFC（待评审决策）
> **适用范围**：内网传输层（`internal/tunnel/`、`cmd/libbothub/`、`internal/cluster/`、`internal/channel/`）、跨平台桌面宿主（`internal/desktop/`、`internal/node/`）、多项目 Harness 执行隔离（`internal/harness/`、`internal/config/`、`internal/project/`、`internal/hub/`）及未来 Rust Workspace（`crates/`）。
> **规范对齐**：遵循 [AGENTS.md](../AGENTS.md)、[跨机同步、远程桌面与包体依赖规范](rules/distributed-and-desktop.md)、[编排、Harness 契约与上下文隔离规范](rules/orchestration-and-context.md)、[远程桌面 v2 设计文档](remote-desktop-v2.md)、[项目 Git 同步设计](project-git-sync.md) 与 [记忆系统架构](memory-system.md)。

---

## 0. 背景与 P2 目标总览

P1 已完成 Harness 能力契约统一、多项目 `AllowedProjects` 控制面鉴权、跨机同步时序与 `ClusterManifest` 签名链、以及桌面 `Coordinator` 租约与物理用户 HID 让权。但仍有三项结构性债需要架构级演进，而非继续在 Go 侧堆叠临时补丁：

| 轨道 | 目标组件 | 解决的 P1 遗留结构性问题 | 交互边界 | 建议阶段 |
|---|---|---|---|---|
| **Track 1** | `pebble-net`（`internal/tunnel/transport.go` + 可选 `crates/pebble-net`） | `internal/tunnel` 拖入 **528/686（77.0%）** Go 传递依赖与移动端 **19–23 MB** 重 CGO 隧道库；双轨维护 `tailcat + tsnet` 且 `go.mod` 强锁预发布 `tailscale.com` | Go `Transport` 可插拔接口 + 轻量 `pebble://` 中继/LAN 直连；Phase 2 按门禁升级 `iroh` QUIC + UniFFI | Stage 2 |
| **Track 2** | `crates/pebble-hostd` | 仓库缺失 `bot-host`；macOS 5 个 CGo/ObjC 文件破坏 `CGO_ENABLED=0` 跨编译；Windows 缺内置输入/窗口列表/WGC；Linux 缺 Wayland/PipeWire 与空闲检测 | `--stdio` NDJSON JSON-RPC 2.0 控制面 + 本地 Unix Socket / Named Pipe 承载 Desktop v2 36B 帧头视频流；复用 `libagent_desktop_ffi` | Stage 3 |
| **Track 3** | `crates/pebble-sandbox` | `PermissionModeAuto` 下 `claude`/`codex`/`opencode`/`pi` 与 `node/exec_shell.go` 均以宿主机全用户权限执行，`AllowedProjects`、`cmd.Dir` 与 worktree 边界可被 shell 绕过 | 零常驻轻量 CLI Wrapper（`pebble-sandbox --policy-fd 3 -- <cmd...>`），由 `internal/harness/proc.go`、`opencode.go` 与 `node/exec_shell.go` 统一接入 | Stage 1（优先） |

核心工程原则（对齐 [AGENTS.md](../AGENTS.md)）：
1. **Rust 仅用于 OS 内核/原生图形/零重运行时的窄边界**，绝不重写 Go Hub 控制面、SQLite/Memory、客户端解码器或本地 `llama-server`（详见第 4.3 节）。
2. **禁止空壳配置与长期双轨**：每项新抽象必须在同一交付窗口接通真实生产链路、明确旧栈退场计划，并由 `internal/archcheck` 固化门禁。

---

## 1. Part 1 — `pebble-net`：自研轻量内网替换 `tailcat + tsnet`

### 1.1 实测基线成本

基于当前仓库 `HEAD`（`go.mod`、`scripts/go-build-tags.txt`、`internal/tunnel/`、`cmd/libbothub/`）的 `go list` 与产物缓存实测结果如下：

| 指标 | 实测基线 | 证据定位 |
|---|---|---|
| `cmd/pebble` 总传递依赖包数 | **686** 包（启用 `scripts/go-build-tags.txt` 全部 66 个 `ts_omit_*` tags）；未裁剪时 **725** 包 | `go list -tags=... -deps ./cmd/pebble` |
| `internal/tunnel` 传递依赖包数 | **528 / 686（77.0%）**，其中非标准库 **310** 包（未裁剪时 573 包） | `internal/tunnel/tunnel.go`, `internal/tunnel/tailscale.go` |
| `cmd/libbothub` 传递依赖包数 | **529** 包（整套 Go Runtime + WireGuard + gVisor Netstack 打包进移动端） | `cmd/libbothub/{main,tunnel,tailscale,jni_android}.go` |
| 移动端 FFI 产物体积 | iOS `libbothub.a`：**23 MB**（`ios-arm64`）/ **44 MB**（通用模拟器）；Android `libbothub.so`：**19 MB**（`arm64-v8a`）/ **21 MB**（`x86_64`） | `scripts/build-tunnel-ios.sh`, `scripts/build-tunnel-android.sh` |
| 工具链与版本锁死 | `go.mod` 固定 `go 1.27.1`，强锁预发布 `tailscale.com v1.103.0-pre.0.20260929142145-a0e471a35b8f` 与 `github.com/tailscale/tailcat v0.7.1-0.20261007201807-52fbad323e9d` | `go.mod:3,10,14` |
| 平台脆弱性补丁 | Android 需手写 `netmon.RegisterInterfaceGetter` 通过拨号 `8.8.8.8:53` 伪造网卡接口列表；桌面端 `scripts/go-build-tags.txt` 需长期维护 **66** 个易随上游失效的 `ts_omit_*` tag | `cmd/libbothub/jni_android.go:31-77`, `scripts/go-build-tags.txt:1-66` |
| Desktop v2 传输瓶颈 | `tailcat://` 走 TCP-over-WireGuard/DERP，跨 NAT 存在双层拥塞控制与 TCP 队头阻塞，`desktop_v2_video` 被迫将 DERP 档位上限压制在 `medium`（4 Mbps） | `docs/remote-desktop-v2.md` §2.1, §5.3 |

**为什么“只删 `tsnet`、保留 `tailcat`”几乎没有收益**：
- 实测 `github.com/tailscale/tailcat` 单独拉入 **481** 包（271 非标），`tailscale.com/tsnet` 单独拉入 **526** 包（308 非标），两者**共享 480 个包**。
- 仅移除 `tsnet` 只能减少 **46** 个包（占 `cmd/pebble` 仅 **6.7%**），`gvisor.dev/gvisor`（42 包）、`tailscale.com/net`（41 包）、`tailscale.com/util`（37 包）、`tailscale.com/types`（21 包）、`tailscale.com/wgengine`（10 包）与 `github.com/tailscale/wireguard-go` 全部无法卸载，移动端 `libbothub` 仍需完整 Go CGO 交叉编译链路。
- 同时维护两套内嵌隧道栈（`tailcat` + `tsnet`）也直接触发 [docs/rules/distributed-and-desktop.md](rules/distributed-and-desktop.md) §3 的收敛要求。

**当前调用面盘点**（替换边界清晰且集中）：
- Go 后端（12 个生产文件）：`internal/channel/{tailcat,tailscale,cluster,desktop_peer,sync}.go`、`internal/desktophost/{host,modes,tailscale}.go`、`internal/cli/cli.go`、`internal/scheduler/scheduler.go`、`cmd/libbothub/{tunnel,tailscale}.go`。
- 移动端胶水：`apps/apple/Pebble/API.swift`（`import PebbleTunnelC` / `BothubStartTunnel`）、`apps/android/app/src/main/java/bothub/tunnel/BothubTunnelModule.kt`（JNI `nativeStartTunnel`）。

---

### 1.2 三套架构方案横向对比

| 评估维度 | Option A：`crates/pebble-net`（`iroh` QUIC P2P + Relay） | Option B：轻量 E2E WSS/HTTP2 Relay + LAN mDNS（纯 Go + 原生移动，零 FFI） | Option C：混合分阶段演进（**推荐**） |
|---|---|---|---|
| **核心协议栈** | Rust `iroh`（QUIC/`quinn` + UDP NAT 打洞 + 无状态 `iroh-relay` + Ed25519 TLS 1.3） | LAN：mDNS/Bonjour 直连 HTTP/TLS；WAN：无状态 WSS/H2 Relay 承载 E2E Noise/TLS 隧道 | **Phase 1** = Option B 立即清退 `tailcat+tsnet`；**Phase 2** = 按门禁升级 Option A（`iroh`）或纯 Go QUIC/ICE |
| **移动端产物体积** | Rust + UniFFI 静态/动态库：**~3–5 MB / 架构**（较当前 19–23 MB 下降 ~78%） | **0 MB**（彻底删除 `cmd/libbothub` 与 `scripts/build-tunnel-{ios,android}.sh`） | Phase 1 立即降至 **0 MB**；仅在触发 Phase 2 时引入 ~3–5 MB UniFFI |
| **移动端构建复杂度** | 需维护 Rust iOS/Android 交叉编译 + UniFFI Swift/Kotlin 绑定生成 | 零 FFI：Apple 原生 `URLSession`/`NWBrowser`，Android 原生 `OkHttp`/`NsdManager` | Phase 1 复杂度最低；Phase 2 隔离在单一 `pebble-net` crate |
| **Go Hub 集成成本** | 需 C-ABI（CGo）或本地 Unix Socket Sidecar 桥接（后者保 `CGO_ENABLED=0`） | 100% 纯 Go，零 CGO，零外部进程 | Phase 1 纯 Go 零阻力；Phase 2 可走独立 Sidecar 或按需启用 |
| **WAN 直连与 NAT 穿透** | 强：UDP 打洞成功后直连（典型家庭/移动网直连率 70%–85%），失败自动无缝回落 Relay | 无 WAN P2P：所有跨网流量经 Relay 折返 | Phase 1 LAN 直连 + WAN 中继；Phase 2 补齐 WAN UDP 直连 |
| **Desktop v2 视频体验** | **最优**：天然支持 QUIC 多流与 Unreliable Datagram，根除 TCP 队头阻塞与双层拥塞控制 | LAN 满速无损；WAN 受 Relay 带宽、单 TCP HoL 与额外 1 跳 RTT 限制 | Phase 1 复现并稳于当前 DERP 水平；Phase 2 释放 QUIC Datagram 低延迟潜力 |
| **中继运维与成本** | 需部署无状态 `iroh-relay`（或复用官方/自建节点，仅转发未穿透流量，带宽低） | 需部署轻量无状态 Relay（Cloudflare Workers/自建 Go 节点；WAN 视频全量过中继，带宽成本随视频观看时长线性增长） | Phase 1 小规模自建 Relay 快速验证；带宽达阈值时平滑切 Phase 2 卸载 75%+ 中继流量 |
| **零账号与吊销** | 原生 Ed25519 `NodeID` 零账号；握手期校验 `ClusterManifest` 吊销列表 | 同等支持 Ed25519 `HostIdentity` + E2E 握手吊销校验 | 两阶段共用同一套 `pebble://` URI、Ed25519 身份与 `ClusterManifest` 吊销契约 |

**设计取舍说明**：
- **为何不直接一步到位 Option A**：将 `iroh` + UniFFI 同时引入 Go Hub、macOS、iOS、Android 四个构建系统，周期长且风险集中，会拖慢清理 `tailcat + tsnet` 528 包技术债的节奏。
- **为何不永久停留在 Option B**：Desktop v2 在 WAN 场景下单路 30fps 视频需 `2.5–4 Mbps`，若全部经中继折返，既增加中继出口费用，又在弱网移动场景下受单 TCP 队头阻塞影响；但只要 Phase 1 把 `internal/tunnel/transport.go` 接口与 `pebble://` 身份协议定死，Phase 2 引入 `iroh` 对上层业务（Hub、Syncer、Desktop v2）完全透明。
- **对既有 `tailscale://` 用户的兼容路线**：下线内嵌 `tsnet` 后，若宿主机与客户端已安装系统级 Tailscale 客户端，`tailscale://<magicdns-or-100.x>:3789` 可降级为普通 OS `net.Dialer` 直连（零 `tailscale.com` Go 依赖），仅移除“应用内自带虚拟网卡 + 登录态管理”的重型路径。

---

### 1.3 架构拓扑、接口边界与安全协议

#### 总体分层拓扑

```mermaid
flowchart LR
    subgraph Clients["Clients (Apple / Android / DesktopHost / Peer Hub)"]
        Dial["Transport.Dial / DialDatagram"]
    end

    subgraph Schemes["Pluggable Transports (internal/tunnel/transport.go)"]
        LAN["LAN Direct (mDNS / Bonjour / NSD)"]
        Relay["Phase 1: E2E WSS/H2 Relay (Zero Mobile FFI)"]
        Iroh["Phase 2: crates/pebble-net (iroh QUIC + Relay)"]
        SysTS["Optional: OS-Socket Direct (http / system tailscale)"]
    end

    subgraph Security["Identity & Revocation Gate"]
        Verify["Ed25519 Peer Verify + ClusterManifest Revocation Check"]
    end

    subgraph Hub["Pebble Hub (internal/channel)"]
        HTTP["HTTPServer.guard (viaTunnel + TunnelPeerFromContext)"]
        DV2["Desktop v2 (Video WS / Control WS / Optional QUIC Datagram)"]
        PeerPool["peerTunnelPool"]
    end

    Dial --> LAN
    Dial --> Relay
    Dial --> Iroh
    Dial --> SysTS
    LAN --> Verify
    Relay --> Verify
    Iroh --> Verify
    SysTS --> Verify
    Verify --> HTTP
    Verify --> DV2
    PeerPool --> Dial
```

#### Go 可插拔传输接口（`internal/tunnel/transport.go`，新增）

将 `internal/tunnel` 从直接暴露 `tailcat` / `tsnet` 具体类型收敛为协议无关接口，所有上层（`internal/channel/`、`internal/desktophost/`、`internal/cli/`）仅依赖此边界：

```go
package tunnel

import (
	"context"
	"crypto/ed25519"
	"net"
)

// TransportClass mirrors internal/desktop.TransportClass so QoS v2 auto-tunes bitrate.
type TransportClass string

const (
	ClassLoopback TransportClass = "loopback"
	ClassLAN      TransportClass = "lan"
	ClassWANP2P   TransportClass = "wan_p2p"
	ClassRelay    TransportClass = "relay"
)

type PeerMeta struct {
	ClusterID      string
	HostID         string
	DeviceID       string
	PublicKey      ed25519.PublicKey
	TransportClass TransportClass
	Scheme         string // "pebble", "http", "tailscale"
}

// PeerAuthorizer enforces ClusterManifest revocation before any HTTP/WS traffic flows.
type PeerAuthorizer interface {
	AuthorizePeer(ctx context.Context, peer PeerMeta) error
}

type Listener interface {
	net.Listener
	Link() string // Canonical pairing/connect URI without #token fragment
}

type Dialer interface {
	DialStream(ctx context.Context, alpn string) (net.Conn, PeerMeta, error)
	Close() error
}

// DatagramDialer is optionally implemented by QUIC/iroh transports (Phase 2)
// to carry Desktop v2 VideoPacketV2 without TCP head-of-line blocking.
type DatagramDialer interface {
	SendDatagram(b []byte) error
	ReceiveDatagram(ctx context.Context) ([]byte, error)
	MaxDatagramSize() int
}

type Transport interface {
	Scheme() string
	Listen(ctx context.Context, opts ListenOptions) (Listener, error)
	Connect(ctx context.Context, cleanLink string, opts DialOptions) (Dialer, error)
	ParseLink(raw string) (*ParsedLink, error)
}
```

- **Context 统一收敛**：用 `tunnel.WithPeerMeta(ctx, meta)` 与 `tunnel.PeerMetaFromContext(ctx)` 替代散落在 `internal/channel/tailcat.go:27`（`viaTailcatKey`）与 `internal/channel/tailscale.go:23`（`viaTailscaleKey`）的私有 `ctxKey`；`internal/channel/desktop_v2_control.go:50` 的 `classifyTransportClass` 直接读取 `PeerMeta.TransportClass`，区分 `wan_p2p`（允许上探 `high` 10 Mbps）与 `relay`（保守上限 `medium` 4 Mbps）。

#### 配对 URI 规范（`pebble://join/...`）

```text
pebble://join/<clusterId>/<hostId>?pk=<b64url_ed25519_32B>&relay=<https_url>&lan=<ip:port>&alpn=pebble/2#token=<bootstrap_or_device_token>
```

| 字段 | 语义与安全约束 |
|---|---|
| `<clusterId>` / `<hostId>` | 对应 `ClusterManifest.ClusterID` 与 `HostIdentity.HostID`（`internal/cluster/cluster.go:31-35,117-126`）。 |
| `pk` | 宿主机 Ed25519 公钥的 Raw URL-safe Base64（43 字符）；客户端在 E2E TLS/Noise 握手时**强校验**对端证书/密钥指纹与此完全一致，阻断恶意 Relay 中间人攻击。 |
| `relay` | 无状态中继入口（HTTPS/WSS 或 `iroh-relay` URL），缺省时使用默认公共/自建中继集合。 |
| `lan` | 可选局域网直连提示（`ip:port`），与客户端 mDNS/Bonjour 发现互补；拨号时采用 Happy Eyeballs 并行竞速（LAN 优先，150ms 无响应并发拉起 Relay/P2P）。 |
| `#token=...` | 延续 `tunnel.ExtractTokenFromLink`（`internal/tunnel/tunnel.go:498-512`）的 Fragment 规范：永不随 HTTP Path/Query 发往中继服务器，且不在日志与 `ClusterManifest` 中持久化。 |
| QR 密度预算 | 典型 URI 总长 `~190–230` 字符（低于 QR Version 10 ECC-M 的 213–271 字节承载区），确保手机端扫码一次识别。 |

#### 基于 `ClusterManifest` 的按设备 Ed25519 吊销

当前 `internal/cluster/cluster.go:117-126` 已具备带 Root Ed25519 签名与 `PrevHash` 哈希链的 `ClusterManifest`（包含 `RevokedHostIDs []string`），但尚未覆盖移动端/执行节点的独立设备密钥吊销。P2 将其扩展为双层吊销机制：

1. **Manifest Schema 扩展（`internal/cluster/cluster.go`）**：
   ```go
   type RevokedKeyEntry struct {
       PubKey    string `json:"pubKey"`              // Base64 Ed25519 公钥
       DeviceID  string `json:"deviceId,omitempty"`  // 对应 DeviceTokenConfig.ID 或 NodeID
       RevokedAt string `json:"revokedAt,omitempty"` // RFC3339 UTC
       Reason    string `json:"reason,omitempty"`
   }
   ```
   在 `ClusterManifest` 增加 `RevokedKeys []RevokedKeyEntry`（纳入 `CanonicalBytes()` 排序并受 `SignWithRoot` / `VerifyManifestUpdate` 哈希链保护）。
2. **设备绑定流程**：客户端（iOS/Android/DesktopHost/Node）首次使用配对 URI 中的 `#token=` 注册时，在本地 Keychain/Keystore 生成独立 Ed25519 密钥对，将公钥上报至 Hub 绑定到 `DeviceTokenConfig`（`internal/config/config.go:254-262` 新增 `PubKey string` 字段）。
3. **双层强制拦截**：
   - **传输握手层（`PeerAuthorizer`）**：对端建立 E2E 通道时必须用自身 Ed25519 私钥签名握手挑战；Hub 校验该公钥不在 `ClusterManifest.RevokedKeys` 且对应主机不在 `RevokedHostIDs`，命中吊销立即在传输层断连（返回结构化错误码 `device_revoked`），不进入 HTTP 路由；
   - **HTTP 鉴权层（`internal/channel/auth.go:110`）**：维持 `DeviceTokenConfig.Revoked` 校验；吊销设备时同时原子置位 `DeviceTokenConfig.Revoked = true`、写入 `ClusterManifest.RevokedKeys` 递增 `Epoch`、关闭该公钥对应的所有活跃流与 SSE/WS 连接。
4. **跨机传播**：Standby Peer 经 `/api/cluster/manifest` 同步更高 `Epoch` 的签名链后自动继承吊销列表，避免被吊销设备切连备机绕过封禁。

---

### 1.4 Go / No-Go 决策门禁

| 门禁节点 | 判定指标 | 达标条件（Go） | 未达标动作（No-Go） |
|---|---|---|---|
| **Phase 1 退场 `tailcat + tsnet`** | 传递依赖包数、移动端包体、LAN/WAN 连通率 | `cmd/pebble` 依赖 `< 220` 包（降幅 `> 65%`）；iOS/Android 彻底移除 `libbothub`（减少 `19–23 MB`）；跨 NAT 连通成功率 `>= 99.5%`；现有 `e2e-remote` 全部通过 | 暂缓删除 `tailcat`，保留构建 tag 灰度切换直至连通率达标 |
| **Phase 2 是否启动 `crates/pebble-net`（`iroh`）** | 中继成本与 WAN Desktop v2 实测体验 | 满足任一即触发：(1) WAN Desktop v2 经 Relay 的 P95 端到端帧延迟 `> 180ms` 或弱网丢包下输入卡顿率 `> 2%`；(2) 单活跃远程桌面用户月均 Relay 出口流量 `> 20 GB`；且原型在对称型以外 NAT 上直连率 `>= 70%`、单架构 UniFFI 增量 `<= 5 MB` | 若 Option B + LAN 直连已满足用户延迟与带宽预算，**保持零移动 FFI（不引入 `iroh`）**，避免为假想规模支付长期 UniFFI 维护税 |

---

## 2. Part 2 — `pebble-hostd`：统一跨平台无干扰桌面宿主（Rust）

### 2.1 现状痛点与实测基线

当前 `internal/desktop/` 包含 **50 个文件 / 16,890 LOC**（生产代码 13,115 LOC + 测试 3,775 LOC；连同 `internal/desktophost/`、`internal/channel/desktop*.go`、`internal/node/exec_desktop.go`、`internal/hub/desktop.go` 合计 **32,718 LOC**），存在五类核心工程债务：

1. **外部 `bot-host` 仓库内缺失**：`internal/desktop/bothost.go:34-74` 与 `Makefile:185-197` 查找外部 `bot-host` 均未随仓库源码托管，生产 `Pebble.app` 默认落入 OS fallback 分支。
2. **macOS CGo/ObjC 破坏 `CGO_ENABLED=0` 跨平台编译**：`internal/desktop/` 中存在 5 个 `//go:build darwin && cgo` 文件（`sck_darwin.go`、`input_darwin.go`、`idle_darwin.go`、`display_darwin.go`、`permissions_darwin.go`）及 877 行 `.m`/`.h` 代码。`scripts/release/build-cli.sh:67-74` 只能在 macOS 宿主机上为 darwin 开启 `CGO_ENABLED=1`；任何 Linux CI 交叉编译的 macOS 二进制都会静默退化到 `osascript`（150–400ms/事件）与空实现 `idle_other.go`。
3. **Windows 能力严重缺口**：
   - 无内置输入注入：`injectFallbackInput`（`internal/desktop/fallback.go:262-270`）直接返回错误 `"desktop input requires bot-host on this platform"`；
   - 无窗口列表与聚焦：`listFallbackWindows`（`fallback.go:213-215`）返回 `nil, nil`，`focusFallbackWindow`（`fallback.go:257-259`）为空操作；
   - 截图与显示器尺寸每次 fork `powershell.exe` + WinForms GDI（`fallback.go:64-73,149-203`）；
   - 视频流依赖 `ffmpeg -f gdigrab`（`h264.go:1174-1176`），无 DXGI/WGC 硬件零拷贝采集，且 `idle_other.go` 无法检测 Windows 物理用户活动。
4. **Linux Wayland 与空闲检测缺口**：`virtual_linux.go`、`x11_client.go`、`input_linux.go` 与 `h264.go`（`x11grab`）仅覆盖 X11/Xvfb；现代 Linux 桌面默认 Wayland 会话缺失 PipeWire ScreenCast 采集与 Portal/EIS 输入注入；且 Linux 同样落入 `idle_other.go` 缺少物理用户空闲检测。
5. **macOS / Windows 物理焦点抢占**：`virtual_other.go` 对非 Linux 一律返回 `VirtualSupported: false`（`pool.go:110` 硬编码 `"Linux only"`），`focusFallbackWindow` 在 macOS 调用 `Application(app).activate()`（`fallback.go:255`）直接抢占前台焦点。P1 已在 `coordinator.go` 接入控制租约与 `WaitPhysicalUserIdle` 让权，但仍缺少后台优先动作与跨平台无干扰执行层。

---

### 2.2 `crates/pebble-hostd` 双平面协议架构

新增仓内单一 Rust 守护进程 `crates/pebble-hostd`，**严格分离控制面与媒体面**（与 `docs/remote-desktop-v2.md` §3.1 双通道理念一致）：

```mermaid
flowchart LR
    subgraph GoHub["Go Hub (CGO_ENABLED=0)"]
        Eng["desktop.Engine / EnginePool"]
        Coord["desktop.Coordinator (Leases + Idle Yield)"]
        SH["desktop.StreamHub v2 (CodecConfig + lastIDR)"]
        WS["/api/desktop/v2/{video,control}/ws"]
    end

    subgraph Hostd["crates/pebble-hostd (Rust)"]
        RPC["JSON-RPC 2.0 Server (--stdio)"]
        Cap["OS Capture + HW Encode"]
        In["OS HID Input + Idle Probe"]
        Virt["Virtual Display / Slot Manager"]
        AXBridge["FFI Bridge -> libagent_desktop_ffi"]
    end

    Eng <-->|"NDJSON JSON-RPC 2.0 (stdin/stdout)"| RPC
    Coord -->|"host.idle / lease guard"| RPC
    Cap -->|"Unix Socket / Named Pipe (36B Desktop v2 Frames)"| SH
    SH --> WS
    RPC --> Cap
    RPC --> In
    RPC --> Virt
    RPC --> AXBridge
```

#### 1. 控制面：`--stdio` NDJSON JSON-RPC 2.0（向后兼容演进 `bothost.go`）

复用 `internal/desktop/bothost.go:19-32` 的行分隔 JSON-RPC 骨架，扩展协议版本协商与服务端异步事件通知（无 `id` 字段的 JSON-RPC Notification）：

| RPC 方法 / 通知 | 方向 | 兼容与新增说明 |
|---|---|---|
| `host.status` / `host.capabilities` | Hub → hostd | 返回平台、显示服务（`sck`/`wgc`/`pipewire`/`x11`）、硬件编码器列表、权限状态、虚拟槽位能力与协议版本 `v2` |
| `host.permissions` / `host.requestPermission` | Hub → hostd | 统一 macOS TCC（Screen Recording / Accessibility / Input Monitoring）、Linux Portal 授权、Windows 完整性级别查询，替代 `permissions_darwin.go` |
| `host.idle` | Hub → hostd | 返回 `{ "idleMs": 14200, "supported": true }`，跨三平台喂给 `Coordinator.PhysicalUserIdleDuration` |
| `display.metrics` / `window.list` / `window.focus` | Hub → hostd | 实时逻辑/像素几何、窗口列表（`WindowInfo`）、后台优先或显式激活聚焦 |
| `screen.capture` | Hub → hostd | 单帧 JPEG 抓取（用于 `desktop_frame` / `desktop_thumb` / 兼容模式） |
| `input.inject` | Hub → hostd | 兼容现有 `toBotHostEvents`（`move`/`down`/`up`/`wheel`/`text`/`keydown`/`keyup`），补齐 `clickCount` 与拖拽状态 |
| `stream.start` / `stream.setBitrate` / `stream.forceKeyframe` / `stream.stop` / `stream.setInput` | Hub → hostd | 启动采集编码并连接至 Hub 指定的本地媒体 IPC 端点；实时响应 `QoS v2` 码率调整与 `StreamHub` 强制 IDR 请求 |
| `virtual.probe` / `virtual.create` / `virtual.power` / `virtual.destroy` | Hub → hostd | 统一虚拟显示槽位生命周期（Linux Xvfb 槽位优先，macOS/Windows 实验能力受控接入） |
| `ax.snapshot` / `ax.execute` | Hub → hostd | 经 `libagent_desktop_ffi` 执行后台无障碍快照与 `@ref` 动作（不复制实现，见第 2.4 节） |
| `event.capture_error` / `event.display_changed` / `event.permission_changed` | hostd → Hub | 异步推送采集停止/权限变更/显示器热插拔，替代 `goSCKOnError` 回调并立即驱逐僵死流 |

#### 2. 媒体面：本地 IPC 二进制帧管道（禁止走 stdio JSON）

视频码流**严禁**经 `--stdio` JSON-RPC 传输（Base64 带来 +33% 膨胀、JSON 序列化 CPU 开销以及与 `input.inject` 的控制面队头阻塞）：

- **传输载体**：
  - macOS / Linux：`AF_UNIX` `SOCK_STREAM`（`<runtimeDir>/pebble-hostd-<pid>.sock`，文件权限 `0600`）；
  - Windows：Named Pipe（`\\.\pipe\pebble-hostd-<pid>-<rand>`，DACL 仅允许当前用户 SID）；
  - 可选高帧率零拷贝升级（4K60 局域网）：POSIX `shm_open`/`memfd` 或 Win32 `CreateFileMapping` 环形缓冲 + Socket 仅传 8 字节槽位索引与长度。
- **帧格式直接复用 Desktop v2 线协议**：`pebble-hostd` 直接输出 [docs/remote-desktop-v2.md](remote-desktop-v2.md) §4.1–4.2 定义的 **36 字节大端定长头 + `CodecConfig` / AVCC-HVCC `VideoFrame` 负载**。Go Hub 的 `StreamHub`（`internal/desktop/stream_hub.go`）只需按 `payloadLen` 读入不可变切片即可零转换扇出给所有 `/api/desktop/v2/video/ws` 观众，完全省去 Annex-B 扫描与重复拷贝。

---

### 2.3 三平台底层实现与真实 OS 边界

| 能力维度 | macOS | Windows | Linux（Wayland + X11） |
|---|---|---|---|
| **屏幕采集** | `ScreenCaptureKit`（`SCStream` + `SCScreenshotManager` 300ms 静屏兜底 + `didStopWithError:` 上报） | `Windows.Graphics.Capture`（`windows-capture` / `windows-rs` 获取 `ID3D11Texture2D`） | Wayland：`xdg-desktop-portal` ScreenCast（`ashpd`）→ PipeWire（`pipewire-rs`）；X11：MIT-SHM / XComposite |
| **硬件编码** | `VideoToolbox`（H.264 / HEVC 原生 AVCC/HVCC + `avcC`/`hvcC` 提取，替代 `sck_darwin.m`） | Media Foundation `IMFTransform`（D3D11 表面直通 NVENC / QSV / AMF，软编回退 OpenH264） | VA-API / NVENC（DMA-BUF 零拷贝优先），无硬编环境回退 OpenH264 / `x264` |
| **输入注入** | `CGEventPost`（`kCGHIDEventTap`）+ `AXIsProcessTrusted` 预检 | Win32 `SendInput`（Per-Monitor V2 DPI 坐标映射 + 扫描码 + `KEYEVENTF_UNICODE`） | Wayland：`xdg-desktop-portal` `RemoteDesktop` 或 `libei`/EIS；X11：`x11rb` XTest（可清退 `x11_proto.go`/`x11_client.go`） |
| **物理用户空闲** | `CGEventSourceSecondsSinceLastEventType`（`CombinedSessionState`） | Win32 `GetLastInputInfo`（`GetTickCount64` 差值） | X11：`XScreenSaverQueryInfo`；Wayland：`org.freedesktop.ScreenSaver` / `Mutter.IdleMonitor` / `ext-idle-notify-v1` |
| **后台优先动作** | 经 `libagent_desktop_ffi` 调用 `AXUIElementPerformAction`（`AXPress` / `AXSetValue`） | 经 `libagent_desktop_ffi` 调用 `IUIAutomation`（`InvokePattern` / `ValuePattern`） | 经 `libagent_desktop_ffi` 调用 AT-SPI2 D-Bus Action/Value 接口 |
| **虚拟显示/槽位隔离** | 见下方 **macOS 虚拟屏可行性与红线** | 见下方 **Windows 离屏桌面分析** | 成熟生产方案：`Xvfb` + `openbox` + `dbus-run-session` 多槽位池（接管 `virtual_linux.go`） |

#### 关键 OS 限制与务实工程结论（拒绝纸面乐观）

1. **macOS 虚拟显示器（`CGVirtualDisplay`）与 TCC 签名边界**：
   - **公开 API 缺失**：macOS 不向普通用户态进程提供公开创建无头虚拟显示器的 API；官方支持的路径为 **DriverKit** 虚拟显示扩展（`IOUserVirtualDisplay`），需 Apple 专项 entitlement 审批且用户安装须通过系统扩展授权，不适合作为零门槛单应用默认能力。
   - **私有 SPI（`CGVirtualDisplay`）评估**：通过动态加载 `CoreGraphics` 私有类创建虚拟显示器在技术上可行（与 BetterDisplay / DeskPad 同路线），可提供真正独立的 `CGDirectDisplayID` 供 `SCStream` 采集而不侵占主屏；但**严禁上架 Mac App Store**，且存在 macOS 大/小版本升级后 SPI 变更失效风险。因此 `pebble-hostd` 仅将其实现为 **实验性、默认关闭（opt-in）** 后端，带启动期符号自检与自动降级。
   - **Spaces 隔离不可行**：macOS 无公开 Space 切换或离屏 Space 窗口合成 API，不可作为隔离方案依赖。
   - **TCC 归属与签名一致性**：`pebble-hostd` 打包至 `Pebble.app/Contents/Resources/bin/pebble-hostd`，由 `Makefile:219-225` 使用与主 App 相同的签名身份（Apple Development / Developer ID / `Pebble Local Signing`）统一签名；由 `Pebble.app` 派生时复用主 App 的 Responsible Process TCC 记录，避免用户重复授权。独立 CLI 模式运行则需对终端或 `pebble-hostd` 单独授 TCC。

2. **Windows 离屏桌面（`CreateDesktopW`）评估**：
   - Win32 `CreateDesktopW` + `SetThreadDesktop` 可创建独立桌面对象，使传统 Win32 应用在后台桌面运行、不抢占用户当前物理焦点；
   - **硬性限制**：Windows DWM 与 `Windows.Graphics.Capture`（WGC）**仅合成当前活动输入桌面**，对非活动 `HDESK` 无法使用 WGC 硬件采集（仅能由绑定至该桌面的线程用 GDI `BitBlt` / `PrintWindow` 抓帧，且硬件加速/WinUI3/Electron 窗口常出现黑帧）。若要完整 GPU 虚拟屏，必须安装内核态/UMDF `IddCx` 虚拟显示驱动（需管理员权限与驱动签名）。
   - **结论**：Windows 遵循 [docs/rules/distributed-and-desktop.md](rules/distributed-and-desktop.md) §2 非侵入优先级，默认路径为「隔离 `agent-browser` → UIA 后台无障碍操作 → 物理桌面（`GetLastInputInfo` 物理用户优先让权）」，`CreateDesktopW` 仅作为特定 Win32 后台任务的可选实验能力，不承诺全应用兼容。

---

### 2.4 与已打包 `agent-desktop`（`libagent_desktop_ffi`）的协作边界

当前仓库已通过 `Makefile:19-20,159-183` 在 `Pebble.app/Contents/Resources/bin/` 打包 `agent-desktop`（`v1.0.2`）与 `agent-browser`（`v0.41.0`），并由 `computer_use` worker（`internal/hub/desktop.go:693`）调用。`agent-desktop` 本身已具备 Rust 跨平台无障碍核心及 C-ABI 绑定库 `libagent_desktop_ffi.{dylib,so,dll}`（暴露 `ad_init` → `ad_adapter_create[_with_session]` → `ad_snapshot` → `@s...:e...` 限定引用 → `ad_execute_by_ref` → `ad_free_string` → `ad_adapter_destroy`）。

为避免重复造轮子与跨平台无障碍树兼容性分叉，明确三层职责分工：

| 层级 | 拥有能力 | 明确不做 |
|---|---|---|
| **Go Hub（`internal/desktop/`、`internal/channel/`）** | `StreamHub` v2 多订阅者缓存/扇出、`QoS v2` 码率控制、`Coordinator` 控制租约与让权、`EnginePool` 槽位路由、Desktop v2 WS 协议与权限鉴权 | 不再手写平台 CGo/ObjC 采集代码、不手写 X11 wire 协议、不每事件 fork `osascript`/`powershell` |
| **`crates/pebble-hostd`（Rust）** | 屏幕硬件采集与编码（SCK/VT、WGC/MF、PipeWire/X11）、低延迟原始 HID 输入注入、跨平台物理空闲探测、显示器拓扑与 OS 权限管理、虚拟槽位管理 | **严禁重复实现** macOS AX / Windows UIA / Linux AT-SPI2 无障碍树爬取、节点过滤与 `@ref` 索引 |
| **`agent-desktop` / `libagent_desktop_ffi`** | 跨平台无障碍树 `snapshot`、元素 `@ref` 语义动作（`click`/`type`/`select` 等后台优先操作）、应用启动与窗口枚举 | 不承担高帧率 H.264/HEVC 视频采集编码与远程桌面流控 |

**具体复用方式**：
- **高延迟敏感路径**（如 `window.list`、`ax.snapshot`、`ax.execute`）：`pebble-hostd` 运行时按需动态加载（`libloading`）同目录的 `libagent_desktop_ffi.{dylib,so,dll}`（或在版本对齐后作为 Rust 依赖直链），彻底消除 `internal/desktop/fallback.go:234`（macOS `osascript`）与 `internal/desktop/fallback_linux.go:28-47`（每次 fork `agent-desktop` 进程）的进程启动延迟；
- **`computer_use` Shell 循环**：继续保留已打包的 `agent-desktop` CLI（零破坏现有 Prompt、回归测试 `scripts/ui-regress.sh` 与 `scripts/e2e/remote_regression.py`）；
- **解耦 Go CGo 的最终收益**：待 `pebble-hostd` 在 macOS 达到与 `sck_darwin.m` / `input_darwin.m` / `idle_darwin.go` / `display_darwin.go` / `permissions_darwin.go` 功能与延迟持平后，移除 `internal/desktop/` 全部 5 个 CGo 文件，使 `cmd/pebble` 在全部 6 个目标平台恢复纯净 **`CGO_ENABLED=0`** 构建。

---

## 3. Part 3 — `pebble-sandbox`：OS 级多项目 Harness 执行沙箱（Rust CLI Wrapper）

### 3.1 P1 遗留安全缺口

P1 已交付多项目控制面约束：`BotConfig.AllowedProjects`（`internal/config/config.go:158,199-220`）、`ScopedTokenClaims.AllowedProjects`（`internal/hub/scoped_tokens.go:23`）以及远端节点路径校验 `validateWorkspacePath`（`internal/node/exec_shell.go:342-368`）。但 [docs/rules/orchestration-and-context.md](rules/orchestration-and-context.md) §5 已明确指出控制面策略**不等于** OS 执行边界：

| 执行入口 | 当前代码位置 | 真实权限状态与绕过风险 |
|---|---|---|
| `ClaudeHarness`（`auto` 默认） | `internal/harness/claude.go:137,341-342` | 传入 `--permission-mode bypassPermissions`，仅设 `cmd.Dir = bot.Workspace`；任意 Bash 工具调用可读写全局文件系统 |
| `CodexHarness`（`auto` 默认） | `internal/harness/codex.go:202`, `codex_appserver.go:82-85,145` | 传入 `approvalPolicy="never"`、`sandbox="danger-full-access"`，主动关闭 Codex 自带沙箱 |
| `OpenCodeHarness` | `internal/harness/opencode.go:471,647` | 以当前用户权限启动共享或独立 `opencode serve`，无 OS 文件系统边界 |
| `PiHarness` | `internal/harness/pi.go:124-130,353,375` | 仅支持 `PermissionModeAuto` 且传入 `--approve`，无交互审批也无 OS 边界 |
| `ACP` / `Agy` / `Dsh` | `internal/harness/{acp.go:203,agy_acp.go:72,agy_stream.go:77,dsh.go:251}` | 同上，仅依赖 `cmd.Dir` 约定 |
| `node.Agent.execShell` | `internal/node/exec_shell.go:36-60` | `validateWorkspacePath` 仅校验初始 `args.Cwd`，`shell -lc <command>` 内部仍可执行 `cat ~/.ssh/id_rsa`、`cd ../other-repo` 等任意越界命令 |

**核心风险场景**：
1. 绑定了 `AllowedProjects: ["proj-a"]` 或独立 Git worktree（`internal/hub/tasks_worktree.go`）的 Bot，仍可通过 shell 读写未授权项目 `proj-b`、其他 Bot 的 `workspaces/<other>/`、宿主机 `~/.ssh`/`~/.aws` 或 Pebble 自身敏感文件（`state/hub.db`、`config/bots.json`、`.env`）。
2. 在 worktree 内执行的子任务可通过 `git -C <mainRepo>` 或直接写入共享 `.git/hooks`、`.git/refs/heads/main` 篡改主工作树与受保护分支。

---

### 3.2 `crates/pebble-sandbox` 架构与零常驻设计

设计一个极简、近零依赖的独立 Rust CLI 包装器 `crates/pebble-sandbox`（目标规模 **~500–1,000 LOC**，剥离符号后体积 **~300–600 KB**，仅依赖 OS 系统调用绑定与最小 JSON 解析器）：

#### 为什么选 Rust 而非 Go 实现沙箱启动器
Go 运行时在进入 `main()` 之前即会拉起多个 OS 线程（调度器 `M`、sysmon、GC）。在 Linux 上，`unshare(CLONE_NEWUSER | CLONE_NEWNS)` 要求调用进程严格单线程；`landlock_restrict_self` 与 `prctl(PR_SET_NO_NEW_PRIVS)` 也必须精确作用于即将 `exec` 的子进程而非整个 Hub 进程。即便在 Go 中用 `reexec` 子进程绕过，也同样要维护额外启动入口并承担 ~3–5 MB 运行时与启动开销。单线程静态 Rust 二进制可直接完成「解析策略 → 施加内核限制 → `execvp` 替换自身」，启动开销 `< 2ms`。

#### 调用契约与 FD 传参

```text
# 生产调用（Go Hub / Node 通过 ExtraFiles 匿名管道传入策略，argv 与磁盘均不留敏感路径）
pebble-sandbox --policy-fd 3 -- /path/to/claude -p --input-format stream-json ...

# 人工排障与策略审计模式
pebble-sandbox --policy /path/to/policy.json --dry-run-profile -- /bin/sh -c "id"
```

- **Unix（macOS / Linux）零常驻**：完成内核沙箱配置并关闭 `policy-fd`（`FD_CLOEXEC`）后，直接调用 `execvp` 原地替换为目标 Harness 进程。**沙箱进程不驻留**，PID、进程组（`internal/harness/proc_unix.go:17` 的 `Setpgid: true`）、`killProcessGroup` 与 `lineProc` stdin/stdout 管道对 Go 侧完全透明。
- **Windows 轻量守护**：由于 Win32 Job Object 生命周期绑定句柄，wrapper 以极轻驻留进程（`< 1 MB RSS`）持有 Job 句柄并转发子进程退出码，同时附加 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` 根除 `proc_windows.go` 中 `taskkill /T` 可能遗漏孤儿孙进程的问题。

---

### 3.3 三平台内核强制机制设计

#### 1. macOS：Seatbelt（`sandbox_init_with_parameters` / `sandbox-exec`）

- **入口选择**：优先直接调用 `libSystem` 的 `sandbox_init_with_parameters`（零二次 fork，与 Codex CLI 等 macOS 本地沙箱采用同一底层 Seatbelt 引擎）；若未来 macOS 版本移除或拒绝该私有入口，自动按策略回退 `/usr/bin/sandbox-exec -f -` 或按 `failClosed` 显式报错。
- **默认拒绝写 + 精确白名单策略**：
  1. `(version 1)` + `(allow default)` + `(deny file-write*)`（先锁死全盘写，再按白名单放行读/写并显式剥离敏感读）。
  2. **允许读写（`readWritePaths`）**：
     - 当前绑定的工作目录 / Git worktree 根；
     - 允许访问的 `AllowedProjects` 对应本地仓库路径（仅主 Bot 非 worktree 模式）；
     - 当前 Bot 自身 `workspaces/<botId>`（受限子任务/外部 worktree 仅只读或不授予）；
     - Harness 运行时认证与会话缓存目录（按 Harness 类型精确授予：`~/.claude` / `$CLAUDE_CONFIG_DIR`、`~/.codex` / `$CODEX_HOME`、`~/.config/opencode` + `~/.local/share/opencode` + `OPENCODE_DB`、`~/.pi` / `$PI_CODING_AGENT_DIR`）；
     - 临时目录（`/tmp`、`/private/tmp`、`$TMPDIR`、`/dev/null`、`/dev/tty`）。
  3. **Git Worktree 共享 `.git` 精细防护**（关键边界）：
     - Worktree 根目录下的 `.git` 文件指向 `<commonGitDir>/worktrees/<name>`，正常的 `git status`/`git add`/`git commit` 需要写入 `<commonGitDir>/worktrees/<name>`、`<commonGitDir>/objects` 与当前任务分支 ref（`<commonGitDir>/refs/heads/<taskBranch>`、`<commonGitDir>/logs/refs/heads/<taskBranch>`）；
     - **显式拒绝写**（Seatbelt 后置更高优先级 deny 规则）：`<commonGitDir>/hooks`、`<commonGitDir>/config`、`<commonGitDir>/refs/heads/<defaultBranch>`（如 `main` / `master`）、`<commonGitDir>/packed-refs`（或限制仅允许操作任务分支）以及主仓库工作树路径。
  4. **显式拒绝读与写（`denyPaths`）**：
     - 宿主机凭据：`~/.ssh`、`~/.gnupg`、`~/.aws`、`~/.kube`、`~/.docker/config.json`、`~/Library/Keychains`；
     - Pebble 自身机密与状态：`<stateDir>/hub.db*`、`<stateDir>/tailcat*`、`<stateDir>/cluster*`、`config/bots.json`、仓库及工作区外 `.env`；
     - 其他 Bot 工作区：`workspaces/<otherBotID>`（仅放行只读 `workspaces/_shared/`）；
     - 未列入 `AllowedProjects` 的其他已登记项目根目录。
  5. **网络控制**：`network = "full"`（默认，放行 LLM API 与 loopback MCP Hub）；`network = "loopback"` 仅放行 `(remote ip "localhost:*")`；`network = "deny"` 拒绝所有 `(network-outbound)` / `(network-inbound)`。

#### 2. Linux：Landlock LSM + Seccomp-BPF + 可选 User/Mount Namespace

- **Landlock LSM（Kernel ≥ 5.13，ABI v1–v5，无需 root / `CAP_SYS_ADMIN`）**：
  - **关键架构差异**：Landlock 是**纯正向白名单模型**，不支持“放行 `$HOME` 但排除 `~/.ssh`”这类负向例外规则。因此 `pebble-sandbox` 在 Linux 上**绝不放行 `$HOME` 根目录**，而是精确放行：
    - 只读系统与工具链目录：`/usr`、`/lib`、`/lib64`、`/bin`、`/sbin`、`/etc/ssl`、`/etc/ca-certificates`、`/etc/resolv.conf`、`/etc/hosts`、`/etc/passwd`、`/proc/self`；
    - 显式 `readOnlyPaths`（如 `workspaces/_shared`、已授权只读项目、语言工具链如 `~/.nvm`/`~/.cargo`/`/usr/local/go`）；
    - 显式 `readWritePaths`（绑定 worktree、Harness 精确状态子目录如 `~/.claude`、`/tmp`、Git worktree 允许写入的 `.git` 子目录）。
  - 通过不授予 `$HOME` 根路径，`~/.ssh`、`~/.aws`、未授权 sibling 项目、其他 Bot 工作区与 `<stateDir>/hub.db` 在内核层天然不可读不可写（返回 `EACCES`）。
- **Seccomp-BPF 护栏**：
  - 先置 `prctl(PR_SET_NO_NEW_PRIVS, 1)`，阻止 `setuid` 二进制提权；
  - 拦截 `ptrace`、`process_vm_readv`/`process_vm_writev`、`mount`、`umount2`、`bpf`、`kexec_load`、`keyctl`、`unshare`；
  - `network = "deny"` 时结合 Landlock ABI v4+（`LANDLOCK_ACCESS_NET_CONNECT_TCP` / `BIND_TCP`）或 Seccomp 拒绝非 `AF_UNIX` socket 创建。
- **可选强隔离层（Unprivileged User + Mount Namespace）**：当宿主机内核允许非特权 userns 时，可选在 `mode = "strict"` 下创建独立 Mount Namespace，仅 bind-mount 允许目录并隐藏无关路径（避免目录列表暴露其他项目名）。
- **旧内核兼容**：内核 `< 5.13` 不支持 Landlock 时，由策略 `failClosed` 决定直接拒绝启动（推荐用于多租户/高敏节点）或记录明确告警并降级为 Seccomp + 环境变量隔离。

#### 3. Windows：Job Object + Restricted Token / AppContainer

- **Phase 1 基线（兼容全部 Node.js / Git / Python CLI 工具链）**：
  - **Job Object**：`CreateJobObjectW` + `AssignProcessToJobObject`，强制 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`、最大活跃进程数与内存上限；
  - **Restricted Token**：`CreateRestrictedToken(DISABLE_MAX_PRIVILEGE)` 剥离管理员特权与调试权限（`SeDebugPrivilege`），配合环境清洗剥离非必要凭据变量。
- **Phase 2 严格模式（AppContainer）**：
  - `CreateAppContainerProfile` 创建每 Bot/每任务隔离 SID，仅对绑定 worktree 与 Harness 缓存目录授予显式 NTFS ACE，彻底阻断对 `%USERPROFILE%\.ssh` 与其他项目的读写；
  - **已知适配成本**：AppContainer 默认隔离对全局安装的 `git.exe` / `node.exe` / 命名管道的访问，需要针对常见开发者工具链路径做显式只读 Capability/ACL 预热，故作为 `mode = "strict"` 在 Phase 2 灰度上线。

---

### 3.4 Go 集成接缝与策略 Schema

#### Go 侧精准接入点

1. **统一进程启动接缝（`internal/harness/proc.go`）**：
   - 新增 `SandboxPolicy` 结构与 `wrapCommandWithSandbox(cmd *exec.Cmd, policy *SandboxPolicy) (cleanup func(), err error)`，通过 `os.Pipe()` 将序列化后的 JSON 写入只读端并挂到 `cmd.ExtraFiles`（Unix fd 3），将 `cmd.Path` / `cmd.Args` 重写为 `[pebble-sandbox, --policy-fd, 3, --, origBin, origArgs...]`；
   - 在 `startLineProcWithLimit`（`internal/harness/proc.go:82-108`）统一调用，一次性覆盖 **`claude.go`、`codex_appserver.go`、`codex_turn.go`、`pi.go`、`acp.go`、`agy_acp.go`、`agy_stream.go`、`dsh.go`** 全部 8 条 `lineProc` 链路；
   - `cmd.Start()` 返回后立即关闭父进程持有的管道读端与写端，确保零 FD 泄漏。
2. **`OpenCodeHarness` 特殊处理（`internal/harness/opencode.go`）**：
   - 共享 `opencode serve` 进程（`opencode.go:471`）无法同时满足两个不同 `AllowedProjects` 的 Bot 的 OS 沙箱约束；
   - 当 `opts.Sandbox != nil && opts.Sandbox.Enabled()` 时，`requiresStrictIsolation(opts)`（`opencode.go:195`）必须返回 `true`，强制走 `startIsolatedServer`（`opencode.go:647`）并调用 `wrapCommandWithSandbox`。
3. **进程池回收一致性（`internal/harness/harness.go`）**：
   - 将 `SandboxPolicy` 的规范化 SHA256 摘要并入 `poolEnvDigest(opts)`，保证用户修改 Bot 的 `AllowedProjects` 或沙箱模式后，既有池化 Harness 进程立即失效并按新策略重建（遵循 [docs/rules/orchestration-and-context.md](rules/orchestration-and-context.md) §1）。
4. **远端 Shell 执行接缝（`internal/node/exec_shell.go`）**：
   - `Agent.execShell`（`internal/node/exec_shell.go:45-60`）在节点已配置 `Workspaces` 时，构造仅放行授权 `NodeWorkspace.Path` + `nodeScratchRootDir()` 的 `SandboxPolicy` 并经 `pebble-sandbox` 启动 shell，补齐“仅校验初始 `cwd`”的绕过漏洞。

#### 配置与策略 Schema

在 `BotConfig`（`internal/config/config.go:140`）、`ProjectConfig`（`internal/project/types.go:185`）与 `RunOptions`（`internal/harness/harness.go:173`）新增可选 `Sandbox *SandboxConfig`（零值默认 `workspace` 策略下按 `failClosed: false` 平滑过渡，高敏模式可设 `failClosed: true`）：

```json
{
  "version": 1,
  "mode": "workspace",
  "failClosed": true,
  "cwd": "/Users/alice/.pebble/state/worktrees/task_9f2a",
  "readOnlyPaths": [
    "/Users/alice/pebble/workspaces/_shared",
    "/Users/alice/code/pebble-app/.git"
  ],
  "readWritePaths": [
    "/Users/alice/.pebble/state/worktrees/task_9f2a",
    "/Users/alice/.claude",
    "/tmp"
  ],
  "denyPaths": [
    "/Users/alice/.ssh",
    "/Users/alice/.aws",
    "/Users/alice/pebble/state/hub.db",
    "/Users/alice/pebble/config/bots.json",
    "/Users/alice/pebble/workspaces/other-bot",
    "/Users/alice/code/unrelated-project"
  ],
  "gitWorktree": {
    "commonGitDir": "/Users/alice/code/pebble-app/.git",
    "worktreeGitDir": "/Users/alice/code/pebble-app/.git/worktrees/task_9f2a",
    "allowedRefPrefix": "refs/heads/pebble/task_9f2a",
    "protectedBranches": ["main", "master", "release/*"]
  },
  "network": "full",
  "limits": {
    "maxPids": 128,
    "maxMemoryMb": 4096
  }
}
```

---

### 3.5 远端节点（Remote Node）Worktree 支持路线图

当前 `internal/hub/tasks.go:354-357,847-850` 显式拒绝在远端设备节点上使用 `worktree` / `temp_dir` 隔离（返回 `"isolation %q is not supported for remote device %q"`）。结合 P1 已建成的项目 Git Mirror 同步体系（[docs/project-git-sync.md](project-git-sync.md)、`internal/project/`）与 `pebble-sandbox`，按三步补齐远端节点 worktree 与沙箱闭环：

1. **Step 1 — 节点能力协商与本地 Worktree 生命周期（`internal/protocol/protocol.go` + `internal/node/`）**：
   - 新增节点能力常量 `CapNodeWorktrees = "node.worktrees"`；
   - 在 `internal/node/` 新增 4 个受控 RPC：`worktree_create`（基于已绑定 `NodeWorkspace` 校验 `rootCommit` 后，在 `<nodeScratchRootDir>/worktrees/<taskId>` 创建独立 worktree）、`worktree_diff`（复用 `internal/hub/tasks_worktree.go` 同款安全 git flags 计算有界 diff）、`worktree_checkpoint`（将任务分支推送至 Hub Bare Mirror 的 `refs/nodes/<nodeId>/tasks/<taskId>`，不触碰 `origin` 或 `refs/upstream/*`）与 `worktree_cleanup`。
2. **Step 2 — 远端执行接入 `pebble-sandbox`（`internal/node/exec_agent.go` + `exec_shell.go`）**：
   - 远端 `remoteAgentTask` 绑定远端 worktree 路径后，将 `SandboxPolicy`（严格锁死写权限至该远端 worktree + Harness 缓存目录，拒绝访问节点上其他 `NodeWorkspace` 与宿主机凭据，并遵守 `NodeConfig.MaxPermissionMode`）注入 `harness.RunOptions`；
   - 同步包裹 `exec_shell.go`，确保远端任务无法通过 shell 越权读写节点宿主机。
3. **Step 3 — 解除 Hub 远端限制与跨机 Land/Rollback（`internal/hub/tasks.go` + `tasks_remote.go`）**：
   - 当目标节点广播 `CapNodeWorktrees` 时，解除 `tasks.go:354` 拦截，自动走远端 worktree 创建与 checkpoint 回传；
   - 用户在 Hub 审阅 `task_diff` 并执行 `task_land` 时，Hub 直接从自身 Bare Mirror 的 `refs/nodes/<nodeId>/tasks/<taskId>` 拉取补丁合入本地或目标项目分支，无需跨机共享文件系统。

---

## 4. Part 4 — 实施顺序、工具链影响与明确不重写的边界

### 4.1 推荐分阶段实施顺序

```mermaid
flowchart LR
    S1["Stage 1: crates/pebble-sandbox (Zero FFI + Cargo CI)"]
    S2A["Stage 2a: pebble-net Phase 1 (transport.go + pebble:// Relay/LAN, Drop tailcat/tsnet)"]
    Gate{"WAN Latency >180ms or Relay >20GB/user?"}
    S2B["Stage 2b: crates/pebble-net (iroh QUIC + UniFFI)"]
    S3["Stage 3: crates/pebble-hostd (Win/Wayland/macOS Unified Host, Drop macOS CGo)"]

    S1 --> S2A
    S2A --> Gate
    Gate -->|"Yes (Go)"| S2B
    Gate -->|"No (Keep Zero FFI)"| S3
    S2B --> S3
```

**为何必须按 `pebble-sandbox` → `pebble-net` → `pebble-hostd` 排序**：
1. **`pebble-sandbox` 最先落地**：代码量最小（~500–1,000 LOC）、零 FFI、零网络运维依赖、无移动端构建影响；一方面立刻封堵 P1 最紧迫的 `PermissionModeAuto` 越权缺口，另一方面以最小半径把 Cargo Workspace、6 目标跨平台编译、签名打包与降级机制跑通。
2. **`pebble-net` 第二阶段推进**：Phase 1 先用纯 Go 抽象 + `pebble://` 中继/LAN 直连彻底卸掉 528 包与 19–23 MB `libbothub` 负担，再基于真实 WAN 遥测数据理性决定是否启动 Phase 2 `iroh` + UniFFI，避免过早引入移动端 Rust FFI 复杂度。
3. **`pebble-hostd` 第三阶段收敛**：涉及三平台原生图形/编码/权限 API，研发与测试矩阵最重；放在最后可复用 Stage 1 建立的 Rust 打包与签名基础设施，先补齐 Windows 输入/WGC 与 Linux Wayland/PipeWire 刚需缺口，再平滑替换 macOS `sck_darwin.m` / `input_darwin.m` 实现 `cmd/pebble` 全平台 `CGO_ENABLED=0`。

---

### 4.2 Cargo Workspace、CI 与 `Makefile` 集成影响

#### 目录结构规划

```text
rust-toolchain.toml          # 固定 Rust MSRV/工具链版本（如 1.85+），对齐 CI 与开发者环境
Cargo.toml                   # Cargo Workspace（resolver = "2"）
Cargo.lock                   # 锁定全部 Rust 传递依赖（CI --locked）
crates/
├── pebble-sandbox/          # Stage 1：OS 级 Harness/Shell 执行沙箱 CLI
├── pebble-net/              # Stage 2b（门禁触发后）：iroh QUIC + UniFFI 绑定
└── pebble-hostd/            # Stage 3：跨平台桌面宿主守护进程
```

#### 构建、打包与签名影响

| 环节 | 具体改造点 | 开发者体验保障 |
|---|---|---|
| **本地 Go/Web 开发** | `make build` / `make test` 不强绑定 `cargo`；Go 侧按 `PATH` 与可执行文件同级目录查找 `pebble-sandbox` / `pebble-hostd` | 无 Rust 工具链的纯 Go/Web 开发者仍可直接跑通 `make build && make test`；显式设 `PEBBLE_BUILD_RUST=1` 或执行 `make rust` 时编译对应 crate |
| **macOS `Pebble.app` 打包** | `Makefile`（`app`、`app-ui`、`scripts/release/package-macos.sh`）将 `pebble-sandbox` 与 `pebble-hostd` 一并拷贝至 `Contents/Resources/bin/`，复用 `Makefile:219-225` 的统一 `codesign --force --sign "$IDENTITY"` 循环 | 保持单一 Team/Developer ID 签名与 TCC 继承，不引入额外安装包或后台 LaunchAgent |
| **6 平台 CLI Release** | `scripts/release/build-cli.sh`（当前覆盖 `linux/{amd64,arm64}`、`darwin/{arm64,amd64}`、`windows/{amd64,arm64}`）同步编出对应平台 `pebble-sandbox` / `pebble-hostd` 随包分发；Linux/Windows 交叉编译使用原生 Runner 或 `cargo-zigbuild` | Stage 3 完成后，`cmd/pebble` 在 6 个目标全部回归 `CGO_ENABLED=0` |
| **移动端构建** | Stage 2a 直接删除 `make ios-tunnel` / `make android-tunnel` 的 Go CGO 构建步骤；仅当 Stage 2b 门禁通过时以 `uniffi-bindgen` 生成 Swift XCFramework + Android JNI `.so` | 保留与现有 `scripts/build-tunnel-{ios,android}.sh` 同款内容哈希共享缓存（`~/.cache/pebble-tunnel/`）机制，未改动 Rust 源码时 0s 跳过 |
| **架构防回归门禁** | 扩展 `internal/archcheck/guard_test.go`（`make check-arch`） | (1) Stage 1 校验 `SandboxConfig` 必须接入真实进程启动路径，禁止空壳字段；(2) Stage 2a 退场后禁止 `go.mod` / `internal/` 重新引入 `tailscale.com` 或 `github.com/tailscale/tailcat` |

---

### 4.3 明确不以 Rust 重写的边界（Do NOT Rewrite）

遵循 [AGENTS.md](../AGENTS.md)「最简实现」与「外部工具已具备的通用能力直接复用」，以下子系统**明确维持现状，禁止以 Rust 重写**：

| 子系统 | 仓库定位 | 维持现状的工程理由 |
|---|---|---|
| **Go Hub 控制面与编排引擎** | `internal/hub/`、`internal/channel/`、`internal/syncer/`、`internal/cluster/`、`internal/node/`、`internal/mcp/`、`internal/harness/` | 典型 I/O 密集型 goroutine 编排、HTTP/WS/SSE 路由与子进程管理；Go 编译快、并发模型简洁、GC 对毫秒级请求无感知，重写无收益且回归面巨大 |
| **SQLite 状态存储与 Memory 引擎** | `internal/state/`、`internal/memory/`（`modernc.org/sqlite`） | 纯 Go 零 CGO，FTS5 `unicode61` + `trigram` + 纯 Go 余弦 RRF/MMR 在个人助理数据量级下耗时个位数毫秒（见 [docs/memory-system.md](memory-system.md)），无需换 CGo SQLite 或 Rust 向量库 |
| **Desktop v2 三端客户端视频解码器** | `apps/apple/Pebble/H264StreamView.swift`、`apps/android/app/src/main/java/ai/pebble/android/ui/desktop/H264SurfaceView.kt`、`web/src/components/desktop/wsH264Client.ts` | 已在 [docs/remote-desktop-v2.md](remote-desktop-v2.md) §2.2 明确 ADR 拒绝共享 Rust FFI 解码核心：硬件零拷贝仍须回到平台原生 `VideoToolbox` / `MediaCodec` / `WebCodecs`，v2 自描述 36B 帧头已将各端解析压至 ~350–450 LOC |
| **本地 Embedding 推理运行时（`llama-server`）** | `internal/memory/local_llama.go` | 按需复用上游 `llama.cpp` 预编译 Metal/CUDA/CPU 二进制（`LlamaCppReleaseTag = "b12859"`）并自带空闲自动卸载；严禁在仓内用 `candle`/`burn` 自造 GGUF 推理与 GPU 后端维护负担 |
| **无障碍树抓取与浏览器自动化** | `agent-desktop`（`libagent_desktop_ffi`）、`agent-browser`（`Makefile:19-20`） | 外部成熟工具已随包分发；`pebble-hostd` 通过 FFI/CLI 复用而非重新实现三平台 AX/UIA/AT-SPI 遍历与 CDP 封装 |
| **三端原生 UI 层** | `apps/apple/`、`apps/android/`、`web/` | 遵循 [AGENTS.md](../AGENTS.md) 与 [docs/rules/native-clients.md](rules/native-clients.md)，持续使用各平台原生 SwiftUI / Jetpack Compose Material 3 / React 语义控件，不引入跨端 Rust GUI 框架 |
