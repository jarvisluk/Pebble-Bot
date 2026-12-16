# Pebble Peer Capability Mesh Architecture

> **Status**: Authoritative Architecture Specification (Locked Decisions)
> **Scope**: `internal/mesh`, `internal/eventlog`, `internal/execplane`, `internal/durable`, and incremental integration with `internal/tunnel`, `internal/state`, `internal/config`, `internal/protocol`, `internal/node`, `internal/hub`, `internal/harness`, `internal/cli`, and `cmd/libbothub`.
> **Normative Alignment**: Follows [AGENTS.md](../AGENTS.md), [Orchestration, Harness Contract & Context Isolation](rules/orchestration-and-context.md), [Cross-Machine Sync, Remote Desktop & Package Discipline](rules/distributed-and-desktop.md), [Project Git Sync](project-git-sync.md), [Remote Desktop v2](remote-desktop-v2.md), and [Memory System](memory-system.md).
> **Supersedes / Refines**: [docs/p2-rust-architecture.md](p2-rust-architecture.md) (see §1.1).

---

## 1. Executive Summary & Architectural Thesis

Pebble's previous multi-device architecture split hosts into a rigid **Master Hub vs. Dumb Node** hierarchy (`internal/hub` + `internal/cluster` active/standby + `internal/node` remote worker), stitched together with dual embedded VPN stacks (`tailcat` + `tsnet` pulling ~528 Go packages), file-polling sync (`internal/syncer/`), hub-proxied peer desktop streams (`internal/channel/desktop_peer.go`), and WebRTC (`internal/desktop/webrtc.go`).

This specification locks Pebble's redesign around a **Symmetric Peer Capability Mesh**:

1. **Symmetric Peers, Not Master/Worker**: Every desktop and server runs the same peer daemon (`pebbled` / `pebble`). Mobile clients (`cmd/libbothub` / native iOS & Android apps) join as `client_only` peers. **Local execution is simply a loopback Peer** behind the same unified execution interface.
2. **Two Hard Red Lines**:
   - **No custom OS sandbox** (`pebble-sandbox` is dropped/deferred): Reuse native CLI sandboxes (Codex `workspace-write`, Claude Code native sandbox) as an opt-in instead of maintaining a 3-OS kernel wrapper that breaks nested CLI sandboxes.
   - **No LLM / subscription reverse-proxying**: Credentials and CLI auth strictly stay on the device where the user legitimately logged in. Never proxy personal subscriptions across peers.
3. **Capability-Weighted Zero-Proxy Routing**: Peers advertise explicit `PriorityTier` weights (`primary` > `standard` > `on_demand` > `client_only`), live runtime metrics, and probed Harness/auth readiness. Tasks run same-peer when eligible, or cleanly split between an **Agent Host** (the highest-priority eligible peer running the AI harness; internal Go field `BrainPeerID`) and a **Target Device** (the device holding the files, runtime environment, or desktop session; internal Go field `HandsPeerID`) via Git snapshot sync, pinned persistent `StreamSSH`/SFTP, or logged-in graphical session.
4. **Four Orthogonal Core Go Packages**: `internal/mesh` (QUIC P2P + relay + Datagrams + embedded SSH/SFTP), `internal/eventlog` (signed HLC SQLite log + Negentropy + CAS blobs + anonymous Git snapshots), `internal/execplane` (unified `Executor` + zero-proxy placement router), and `internal/durable` (event-sourced Durable Task Actor + native CLI sandbox opt-in).

### 1.1 Alignment & Supersession vs. `docs/p2-rust-architecture.md`

| Prior Track in `p2-rust-architecture.md` | Status Under This Spec | Rationale |
|---|---|---|
| **Track 1**: `pebble-net` (WSS/H2 Relay Phase 1 -> Rust `iroh` + UniFFI Phase 2) | **Superseded** by `internal/mesh` (pure-Go userland QUIC via `github.com/quic-go/quic-go` + pluggable stateless relay) | Delivers direct UDP P2P, multiplexed streams, QUIC Unreliable Datagrams, and Ed25519 mTLS in pure Go with zero Rust/UniFFI networking tax; retires both `tailcat + tsnet` (~528 packages) and `pion/webrtc/v4`. |
| **Track 2**: `crates/pebble-hostd` (unified OS capture/HID) | **Unaffected / Orthogonal** | Remains optional future work for native capture/HID on Windows/Wayland and eliminating macOS CGo (`internal/desktop/*_darwin.{go,m}`). Media transport shifts from `desktop_peer.go` WS proxy + WebRTC to direct `mesh` QUIC Datagrams. |
| **Track 3**: `crates/pebble-sandbox` (custom 3-OS kernel wrapper) | **Dropped / Deferred** | Replaced by opt-in native CLI workspace sandboxes (`RunOptions.WorkspaceSandbox` in `internal/harness/`). Avoids 3-OS kernel maintenance and nested Seatbelt/Landlock conflicts. |
| **Remote Node Worktrees** (§3.5) | **Already Landed & Extended** | `CapNodeWorktrees` and `internal/node/exec_worktree.go` are live; `internal/eventlog/git_snapshot.go` extends this with lossless anonymous snapshots for `split_git_sync`. |
| **Master/Standby Cluster + `internal/syncer/`** | **Scheduled for Retirement** (Step 4) | Replaced by symmetric peers + `internal/eventlog` (HLC + Negentropy + CAS blobs) + automatic priority-based failover. |

---

## 2. Locked Architectural Decisions

### 2.1 Decision 1 — Symmetric Peer Capability Mesh

- **Single Symmetric Role Model**: Every desktop/server runs the identical peer daemon (`pebbled` / `pebble`). There is no fixed "Master Hub" or "Dumb Node" binary split and no manual `RoleActive` / `RoleStandby` promotion workflow (`internal/cluster/cluster.go:20-29`).
- **Loopback Peer Invariant**: Local execution on the host receiving a user request is modeled as a loopback Peer (`LocalExecutor`, `IsLocal: true`) in the same `execplane.Registry` and `execplane.Router` as remote peers. Control-plane dispatch never branches on ad-hoc `if local ... else remote ...` logic.
- **Mobile as `client_only` Peer**: Native iOS/Android apps (`apps/apple/`, `apps/android/`, `cmd/libbothub/`) join the mesh with `PriorityTier = "client_only"` (`PriorityWeight = 0`). They participate in event sync, control RPC, and direct P2P QUIC Datagram desktop viewing/input, and are strictly excluded from Agent Host or Shell execution.

```mermaid
flowchart TB
    subgraph Mesh["Userland Encrypted QUIC Mesh (internal/mesh · Ed25519 PeerID mTLS · Direct UDP + Stateless Relay)"]
        direction LR
        P1["Primary Desktop (pebbled · tier=primary · weight=100)\nHarnesses: claude+codex ready · Local=Loopback Peer"]
        P2["Laptop (pebbled · tier=standard · weight=60)\nHarnesses: claude ready · Battery-aware"]
        P3["Linux GPU / VPS (pebbled · tier=on_demand · weight=20)\nHarnesses: none · Target Device via StreamSSH / Git / GUI"]
        M1["Mobile / Tablet (libbothub · tier=client_only · weight=0)\nControl UI · EventLog Sync · QUIC Datagram Desktop"]
    end

    P1 <-->|"StreamEventSync / StreamAgentTurn / StreamGitPack"| P2
    P1 <-->|"StreamSSH (pinned workspace) / DatagramVideoNALU"| P3
    P2 <-->|"StreamEventSync / StreamSSH (failover Agent Host)"| P3
    M1 <-->|"StreamControlRPC / StreamEventSync / Datagrams"| P1
    M1 <-->|"Auto-reconnect to next online peer"| P2
```

### 2.2 Decision 2 — Hard Red Lines (Explicit Non-Goals)

#### Red Line A: No Custom OS Sandbox (`pebble-sandbox` Dropped / Deferred)

Pebble **will not** build or ship a custom 3-OS kernel sandbox wrapper (`crates/pebble-sandbox` using private macOS Seatbelt SPI, Linux Landlock+Seccomp+userns, and Windows AppContainer):

- **Nested sandbox conflict**: Modern coding CLIs (Codex, Claude Code) ship their own OS-level sandboxes; wrapping them inside a second kernel sandbox causes Seatbelt/Landlock/seccomp nesting failures and toolchain breakage.
- **Native CLI sandbox opt-in instead**: Pebble exposes `BotConfig.WorkspaceSandbox` (`internal/config/config.go`, validated in `Hub.ValidateBotUpdate` / `UpdateBot` / `CreateBot` and threaded through `execplane.TurnRequest.WorkspaceSandbox` and `node.AgentStartRequest.WorkspaceSandbox` into `harness.RunOptions.WorkspaceSandbox` across both local and remote execution paths) alongside `PermissionCapabilities.SupportsNativeSandbox bool`:
  - **Codex** (`internal/harness/codex.go`, `codex_appserver.go`, `codex_turn.go`): When `PermissionMode == PermissionModeAuto && WorkspaceSandbox == true`, switch from `sandbox="danger-full-access"` to `approvalPolicy="never"`, `sandbox="workspace-write"`, `sandboxPolicyType="workspaceWrite"`, reusing Codex's built-in Seatbelt/Landlock/Windows sandbox. Default `WorkspaceSandbox == false` remains 100% backward-compatible.
  - **Claude Code** (`internal/harness/claude.go`): When `WorkspaceSandbox == true`, merge/inject `--settings '{"sandbox":{"enabled":true,"autoAllowBashIfSandboxed":true}}'` alongside existing flags without breaking `--permission-mode` or `textOnly` mode.
  - **Process pool invalidation**: Per [docs/rules/orchestration-and-context.md](rules/orchestration-and-context.md) §1, `opts.WorkspaceSandbox` MUST be included in `poolEnvDigest(opts)` (`internal/harness/permission.go`) and pool match predicates so toggling immediately evicts and respawns pooled harness processes.
- **Control-plane boundaries remain explicit**: `ScopedTokenClaims` (`internal/hub/scoped_tokens.go`), `AllowedProjects`, and `SSHPolicy` workspace path pinning govern Pebble's control/SSH surface and are never conflated with an OS sandbox ([docs/rules/orchestration-and-context.md](rules/orchestration-and-context.md) §5).

#### Red Line B: No LLM / Subscription Reverse-Proxying

- **Zero credential mobility**: Personal CLI subscriptions, OAuth sessions, and API keys (`~/.claude`, `~/.codex`, `~/.config/opencode`, environment API keys) **strictly remain on the peer where the user legitimately authenticated**.
- **No tunneling of LLM traffic**: Pebble never forwards, reverse-proxies, exports, or syncs LLM credentials or subscription requests from an unauthenticated peer through an authenticated peer.
- **Host-local runtime bindings**: Local harness `runtime_session_id` bindings (`internal/state/harness_bindings.go`) never replicate across peers ([docs/rules/distributed-and-desktop.md](rules/distributed-and-desktop.md) §1); only logical session metadata and causal events synchronize.
- **Fail closed on missing capability**: If no online peer legitimately has the requested Harness installed with `AuthStatus == "ready"` (and `AllowHarnessFallback` is false), placement MUST fail with structured error code `no_eligible_brain_peer` and an actionable English explanation — never silently downgrade or proxy auth.

---

### 2.3 Decision 3 — Peer Priority Tiers & Capability-Weighted Routing

Every peer declares a `PriorityTier` (configured in `config` / `NodeConfig` with optional `PriorityWeight` override and backward-compatible normalization) and gossips live runtime telemetry (`ActiveTasks`, `OnBattery`, `RTTMs`, probed `Harnesses` with `Kind`/`Installed`/`AuthStatus`, `Workspaces`, `HasDesktop`/`HasShell`/`HasAgent`):

| `PriorityTier` | Default `PriorityWeight` | Typical Hardware | Agent Host Eligibility |
|---|---|---|---|
| `"primary"` | `100` | Always-on, AC-powered high-spec desktop / studio workstation | Preferred Agent Host for local and cross-peer split tasks |
| `"standard"` | `60` | Laptop / daily workstation | Eligible Agent Host (small penalty applied when `OnBattery == true`); automatic failover Agent Host when `primary` is offline |
| `"on_demand"` | `20` | Low-spec VPS / NAS / headless utility box | Same-peer or explicitly targeted execution; **excluded** from acting as Agent Host for *another* peer unless no higher-tier peer is eligible |
| `"client_only"` | `0` | Phone / tablet (`cmd/libbothub`) / viewer | **Never** eligible as Agent Host or Shell executor |

#### Strict Placement Filter & Scoring Order

`execplane.Router.DecidePlacement(req, peers)` evaluates peers in strict deterministic order:

1. **(a) Hard Gate (Zero-Proxy Compliance)**: Keep only peers where `Online == true`, `PriorityTier != "client_only"`, `HasAgent == true`, and the peer legitimately has `RequestedHarness` installed with `AuthStatus == "ready"` (or any ready harness only if `AllowHarnessFallback == true`). If empty -> return error code `no_eligible_brain_peer`.
2. **(b) Explicit User Device Override (`ExplicitDeviceID`)**:
   - If the user targets a specific peer and that peer passes Gate (a) -> run **same-peer** on that target (`local_same_peer` or `remote_same_peer`).
   - If the explicitly targeted peer is online as a valid **Target Device** but fails Gate (a) (e.g., lacks Codex/Claude auth) -> pin `HandsPeerID = ExplicitDeviceID` and pick the **Agent Host** (`BrainPeerID`) from eligible peers via steps (c)–(d) (cross-device split execution; never blind remote failure and never auth proxying).
3. **(c) Highest `PriorityWeight`**: Rank eligible Agent Host peers by effective weight (`primary` 100 > `standard` 60 > `on_demand` 20; `OnBattery == true` subtracts a small battery penalty so AC-powered desktops beat battery laptops). When selecting an Agent Host for *another* peer, `on_demand` peers are excluded whenever any `primary`/`standard` peer is eligible.
4. **(d) Live Runtime Score & Deterministic Tie-Break**: Among equal effective weights, prefer lower `ActiveTasks`, then lower `RTTMs`, then lexicographically smallest `PeerID`.

#### Graceful Automatic Failover

Because state replicates via `internal/eventlog` and tasks persist steps/leases via `internal/durable`, when a `primary` peer disconnects or sleeps:
- New placements immediately score the next highest-priority eligible peer (e.g., `standard` laptop) as Agent Host;
- In-flight durable tasks resume on the failover peer via `durable.ResumeTask` with an incremented `LeaseEpoch` (fencing out the stale peer cleanly on reconnect);
- Zero manual failover commands and zero single-master split-brain recovery.

---

### 2.4 Decision 4 — 3-Mode Zero-Proxy Placement for Multi-Device Subagents

Every subagent / task placement resolves to one of three architectural modes (five concrete `PlacementMode` constants recorded in `PlacementDecision{Mode, BrainPeerID, HandsPeerID, Reason}`, where internal Go fields `BrainPeerID` and `HandsPeerID` represent the user-facing **Agent Host** and **Target Device**):

```mermaid
flowchart TD
    Start["PlacementRequest (Harness, TargetPeer, TaskKind, ProjectGitSynced, RequireTargetEnv)"]
    Gate{"Any online peer with\nlegitimate Harness + Auth ready?"}
    Err["Fail closed:\ncode = no_eligible_brain_peer"]
    Same{"Target peer itself\nhas Harness + Auth ready?"}
    SamePeer["Mode 1: Same-Peer Direct\nlocal_same_peer / remote_same_peer\n(Zero cross-network tool I/O)"]
    PickHost["Select highest-priority eligible Agent Host\n(primary > standard > on_demand; low load/RTT)"]
    IsDesktop{"TaskKind == desktop?"}
    SplitGUI["Mode 3b: Remote Tool Execution · Desktop GUI\nsplit_remote_tools\n(Target logged-in GUI session + A11y + QUIC Datagram video)"]
    IsGit{"ProjectGitSynced &&\n!RequireTargetEnv?"}
    SplitGit["Mode 2: Code Sync Execution · Pure Coding\nsplit_git_sync\n(Anonymous Git snapshot -> Agent Host worktree -> push checkpoint)"]
    SplitSSH["Mode 3a: Remote Shell Execution · Env / CLI / GPU\nsplit_remote_shell\n(Pinned persistent StreamSSH / SFTP to target device)"]

    Start --> Gate
    Gate -->|"No"| Err
    Gate -->|"Yes"| Same
    Same -->|"Yes"| SamePeer
    Same -->|"No (Split Execution)"| PickHost
    PickHost --> IsDesktop
    IsDesktop -->|"Yes"| SplitGUI
    IsDesktop -->|"No"| IsGit
    IsGit -->|"Yes"| SplitGit
    IsGit -->|"No"| SplitSSH
```

| Architectural Mode | `PlacementMode` Value(s) | Trigger Condition | Agent Host / Target Device Split & Execution Mechanics |
|---|---|---|---|
| **1. Same-Peer Direct** | `local_same_peer`, `remote_same_peer` | Target device has requested Harness + `AuthStatus == "ready"` | Agent Host == Target Device. Direct local loopback or `StreamAgentTurn` execution; **zero cross-network file/tool I/O**. |
| **2. Code Sync Execution** | `split_git_sync` | Target lacks Harness+auth, `ProjectGitSynced == true`, `!RequireTargetEnv` | Agent Host runs on highest-priority eligible peer. Target Device exports a lossless anonymous Git tree snapshot (`eventlog/git_snapshot.go`, temporary `GIT_INDEX_FILE` — never touches user `HEAD` or `.git/index`) over `StreamGitPack` / Git mirror into an isolated worktree on the Agent Host; the Agent Host edits locally with full native tools and pushes a checkpoint ref back for `task_diff` / `task_land`. |
| **3a. Remote Shell Execution** | `split_remote_shell` | Target lacks Harness+auth and task requires target OS, GPU, local daemon, or non-Git workspace | Agent Host runs on highest-priority eligible peer, physically bound to a **pinned persistent remote shell / SFTP channel** over `mesh.StreamSSH` to the Target Device. Zero port 22, zero `authorized_keys`, zero TUN; persistent session IDs survive laptop Wi-Fi switches/sleep; workspace root pinning prevents the Agent Host from accidentally mutating its own local disk. Same substrate powers human `pebble ssh <peer>`. |
| **3b. Remote Tool Execution (Desktop GUI)** | `split_remote_tools` | Target lacks Harness+auth and `TaskKind == "desktop"` | Agent Host runs on highest-priority eligible peer; tool actions route to the Target Device's **logged-in graphical session** (because SSH cannot access macOS TCC / WindowServer or Windows interactive DWM sessions). Obeys strict non-invasive priority ([docs/rules/distributed-and-desktop.md](rules/distributed-and-desktop.md) §2): isolated `agent-browser` -> virtual display slot -> background A11y (`agent-desktop` / `libagent_desktop_ffi`) -> physical desktop with `Coordinator` HID yield, streamed P2P via QUIC Datagrams. |

### 2.5 User-Facing Terminology (EN / zh-CN)

Internal Go identifiers (`BrainPeerID`, `HandsPeerID`, `PlacementMode`, `PriorityTier`, `WorkspaceSandbox`) stay backward-compatible in code and wire payloads. All user-facing UI labels, status badges, and documentation across Web, Apple, and Android MUST use the natural human-friendly terms below (never literal translations such as "任务脑 / 任务手" or "脑/手"):

| Internal Code / Value | English UI Label | Simplified Chinese UI Label |
|---|---|---|
| `BrainPeerID` / `HandsPeerID` | Agent Host / Target Device | AI 运行设备 / 目标设备 |
| `local_same_peer` | Local Direct | 本机直跑 |
| `remote_same_peer` | Target Direct | 目标机直跑 |
| `split_git_sync` | Code Sync Execution | 代码同步执行 |
| `split_remote_shell` | Remote Shell Execution | 远程 Shell 执行 |
| `split_remote_tools` | Remote Tool Execution | 远程工具执行 |
| `primary` | Primary Device | 主力设备 |
| `standard` | Standard Device | 常规设备 |
| `on_demand` | On-Demand | 按需执行 |
| `client_only` | Client Only | 仅客户端 |
| `workspaceSandbox` | Workspace Sandbox | 工作区沙箱 |

---

## 3. Four Core Go Packages & Shared Contracts

All four packages are pure Go with narrow, acyclic dependency boundaries so Wave 1 modules develop independently and snap together cleanly in Wave 2:

```mermaid
flowchart LR
    M["internal/mesh\n(QUIC P2P + Relay + mTLS\n+ Datagrams + StreamSSH)"]
    E["internal/eventlog\n(HLC + SQLite Log + Negentropy\n+ CAS Blobs + Git Snapshot)"]
    X["internal/execplane\n(Executor + PeerCapability\n+ Zero-Proxy Router)"]
    D["internal/durable\n(Event-Sourced Task Actor\n+ LeaseEpoch + StepLog)"]
    H["internal/harness\n(+ Native WorkspaceSandbox)"]

    E -.->|"io.ReadWriteCloser\n(StreamEventSync / StreamBlobCAS)"| M
    X -.->|"StreamAgentTurn / StreamSSH\n/ StreamGitPack / StreamControlRPC"| M
    D -.->|"Appender / Reader"| E
    X --> H
    X -.->|"RunStep / AcquireLease"| D
```

### 3.1 `internal/mesh` — Userland Encrypted QUIC P2P Mesh & Embedded SSH/SFTP

**Files**: `internal/mesh/{identity,transport,node,datagram,ssh,ssh_client}.go`, plus adapters `internal/tunnel/mesh_transport.go`, `internal/cli/mesh.go`, `internal/cli/ssh.go`.
**Dependencies**: `github.com/quic-go/quic-go`, `golang.org/x/crypto/ssh`, `github.com/pkg/sftp`, `github.com/creack/pty` (stdlib `crypto/ed25519`, `crypto/tls`).

#### Identity & Mutual TLS (`identity.go`)
- `type PeerID [32]byte` — raw Ed25519 public key (deterministic load/save in state dir with `0600` perms, canonical string encoding/parsing).
- **Zero CA, zero API tokens**: Every peer generates an ephemeral self-signed TLS 1.3 certificate binding its Ed25519 key pair.
- **Custom `VerifyPeerCertificate`**: Extracts and verifies the peer's exact Ed25519 public key and invokes `IsRevoked func(PeerID) bool` (wired to `ClusterManifest` revocation list `RevokedHostIDs` / `RevokedKeys`, returning error code `device_revoked` before any stream opens).

#### Userland QUIC Transport & Multiplexed Streams (`transport.go`, `node.go`)
- **`MagicConn` (`net.PacketConn`)**: Pure userland UDP socket multiplexer supporting direct LAN/WAN UDP peer endpoints plus a pluggable stateless relay fallback. **Never** creates or configures system TUN interfaces (`utun` / `wintun` / `/dev/net/tun`).
- **Connection pool & auto-reconnect**: Reuses long-lived QUIC connections per `PeerID` with automatic redial on path migration or transient loss.
- **Multiplexed Stream Kinds** (1-byte type prefix on every newly opened bidirectional QUIC stream; eliminates head-of-line blocking between control, sync, bulk blobs, and interactive shells):

| Constant | Byte | Purpose |
|---|---|---|
| `StreamControlRPC` | `0x01` | Peer capability gossip, control RPCs, approval prompts, desktop control |
| `StreamEventSync` | `0x02` | `internal/eventlog` Negentropy range reconciliation & signed event exchange |
| `StreamAgentTurn` | `0x03` | Remote subagent turn dispatch & streamed events |
| `StreamBlobCAS` | `0x04` | On-demand BLAKE2b-256 content-addressed blob fetch/serve |
| `StreamGitPack` | `0x05` | Anonymous Git snapshot / packfile streaming for `split_git_sync` |
| `StreamSSH` | `0x06` | Embedded SSH / SFTP & persistent reconnectable remote shells |
| `StreamPTY` | `0x07` | Raw interactive terminal PTY streaming |

- **Decoupled Stream Contract**:
  ```go
  type StreamKind byte
  type StreamHandler func(ctx context.Context, peer PeerID, rw io.ReadWriteCloser) error

  HandleStream(kind StreamKind, fn StreamHandler)
  OpenStream(ctx context.Context, peer PeerID, kind StreamKind) (io.ReadWriteCloser, error)
  ```
  Both `internal/eventlog` and `internal/execplane` operate strictly over `io.ReadWriteCloser` + `[32]byte` peer IDs without importing `quic-go`.

#### QUIC Unreliable Datagrams for Desktop Video & Input (`datagram.go`)
- Enabled via `quic.Config{EnableDatagrams: true}` — zero TCP-over-TCP congestion control and zero head-of-line blocking for real-time desktop streams.
- **12-Byte Big-Endian Wire Header** (followed by `Payload <= 1180 B`, fitting standard 1200 B QUIC MTU without IP fragmentation):

```text
 0                   1                   2                   3
 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|   Kind (1B)   |             FrameID (bytes 1..3)              |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
| FrameID (B4)  |          FragIdx (2B)         |FragTotal (B1) |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|FragTotal (B2) |  Flags (1B)   |        DisplaySlot (2B)       |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|                    Payload (<= 1180 bytes) ...                |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
```

- Exact fields: `[1B Kind][4B FrameID][2B FragIdx][2B FragTotal][1B Flags (bit0 = Keyframe)][2B DisplaySlot][Payload <= 1180B]`.
- Datagram kinds:
  - `DatagramVideoNALU = 0x10`: Fragmented H.264/HEVC NALU payload (carrying Desktop v2 codec frames).
  - `DatagramInputEvent = 0x11`: Low-latency HID pointer/keyboard events (bypassing video queues completely).
  - `DatagramVideoPLI = 0x12`: Picture Loss Indication requesting an immediate IDR keyframe from `StreamHub`.
- Includes a bounded out-of-order reassembler that drops stale incomplete frames and triggers `DatagramVideoPLI` callbacks on packet loss.

#### Embedded SSH / SFTP & Persistent Remote Shell (`ssh.go`, `ssh_client.go`)
- **Zero port 22, zero `authorized_keys`**: Embedded `golang.org/x/crypto/ssh` server accepts connections exclusively from `StreamSSH` streams whose remote `PeerID` is already cryptographically verified by QUIC mTLS.
- **Mandatory Policy Pinning**: Every incoming session invokes `AuthorizeSSH(peer PeerID, req SSHAuthReq) (SSHPolicy, error)`, pinning allowed workspace root / initial `cwd`, permitted command/SFTP capabilities, and path containment (preventing traversal outside authorized workspaces).
- **Persistent Reconnectable Shell Sessions**: Named/ID-keyed PTY/shell sessions outlive transient QUIC disconnects (e.g., laptop lid close or Wi-Fi roam) and reattach cleanly on reconnect without killing in-flight builds.
- **Client & CLI Integration**: Client API (`DialSSH`, `RunCommand`, `OpenSFTP`, `InteractiveShell`) powers both `split_remote_shell` Agent Host execution and human CLI commands `pebble ssh <peer-addr-or-id> [-- <cmd>]` (`internal/cli/ssh.go`) and `pebble mesh id|listen|ping` (`internal/cli/mesh.go`). `internal/tunnel/mesh_transport.go` exposes a `MeshTransport` adapter for incremental tunnel cutover.

---

### 3.2 `internal/eventlog` — Local-First Signed Causal Event Log, Negentropy & CAS Blobs

**Files**: `internal/eventlog/{hlc,store,reconcile,blobs,projector,git_snapshot,mesh_sync}.go`, plus `internal/state/eventlog_bridge.go`.
**Dependencies**: Strictly existing `go.mod` + stdlib (`modernc.org/sqlite`, `github.com/fxamacker/cbor/v2`, `crypto/ed25519`, `golang.org/x/crypto/blake2b`).

#### Hybrid Logical Clock (`hlc.go`)
- `type HLC struct { PhysicalMs int64; Logical uint32; Peer [32]byte }`
- Strict total order: `(PhysicalMs, Logical, Peer)`.
- `Now()` guarantees strictly monotonic local timestamps; `Observe(remote HLC)` performs drift-bounded merging and rejects absurd future clock skew beyond a configurable maximum drift (default **60s**).

#### Signed Append-Only SQLite Store (`store.go`, WAL mode)
- **Canonical Event Signing**: Deterministic canonical CBOR body hashed with BLAKE2b-256 produces `event_id` (32 bytes), signed with `author_peer`'s Ed25519 private key.
- **SQLite Schema**:
  - `events(event_id BLOB PRIMARY KEY, stream_id TEXT, hlc_ms INTEGER, hlc_seq INTEGER, author_peer BLOB, kind TEXT, payload BLOB, sig BLOB)`
    - Indexes: `(hlc_ms, hlc_seq, event_id)` and `(stream_id, hlc_ms, hlc_seq)`.
  - `blobs(hash BLOB PRIMARY KEY, mime TEXT, size INTEGER, created_at INTEGER)` — CAS metadata index.
  - `lww_entities(...)` — deterministic materialized projection table.
- **Hard Invariants (aligned with [docs/rules/distributed-and-desktop.md](rules/distributed-and-desktop.md) §1)**:
  - `Append` verifies Ed25519 signature + `event_id` integrity and idempotently ignores duplicate `event_id`s (**echo-proof** by construction).
  - `QueryStream(ctx, streamID, afterHLC, limit)` orders **strictly** by `(hlc_ms, hlc_seq, event_id)` — **never** by local SQLite `rowid` or `AUTOINCREMENT id`.
  - Exposes minimal `Appender` and `Reader` interfaces so `internal/durable` plugs directly into `eventlog` in Step 2.

#### Negentropy Range Reconciliation (`reconcile.go`)
- Runs over any `io.ReadWriteCloser` via `Reconcile(ctx context.Context, rw io.ReadWriteCloser, remotePeer [32]byte) (ReconcileStats, error)` (directly mounted on `mesh.StreamEventSync`).
- Exchanges `(LowerKey, UpperKey, Count, Fingerprint16)` ranges over the total-ordered keyspace, where `Fingerprint16` is the 16-byte XOR/sum accumulator of `event_id[:16]` inside the range:
  - Identical `Fingerprint16` -> skip entire range in **O(1)** (zero wire transfer for already-converged history);
  - `Count <= threshold` (e.g., 32) -> exchange raw `event_id` list and transmit only missing signed events;
  - Otherwise -> subdivide range (binary / 4-way split) and recurse.
- Verifies every received signature before ingest; returns `ReconcileStats{Sent, Received, SkippedRanges, Rounds}`.

#### Content-Addressed Blob Store (`blobs.go`)
- `PutBlob(ctx, mime, r io.Reader) (BlobRef, error)` computes BLAKE2b-256 hash and writes atomically to `<blobDir>/<hex[:2]>/<hex>`, indexing metadata in `blobs`.
- `GetBlob`, `HasBlob`, `ServeBlobStream(rw)`, and `FetchBlobStream(rw, hash)` perform on-demand P2P blob transfer over `mesh.StreamBlobCAS` with end-to-end hash verification.
- Replaces `state/media/` directory polling while strictly keeping host-private files (`state/hub.db*`, `.pebble`, `.env`, keys, symlinks) outside the CAS.

#### Deterministic LWW-Element-Set + Tombstone Projector (`projector.go`)
- Projects `bot.*`, `project.*`, `msg.*`, and `task.*` events deterministically by `(hlc_ms, hlc_seq, author_peer)`.
- **Tombstones**: `Deleted: true` records propagate and win against older writes, preventing deleted bots/projects from resurrecting after offline reconnect.
- **Project `RootCommit` Safety**: On `project.*` ID collisions, verifies `RootCommit` compatibility and records an explicit conflict rather than silently merging unrelated Git repositories.
- **Origin & Runtime Isolation**: Preserves `OriginHost` / `AuthorPeer`; never replicates host-local `runtime_session_id` bindings (`internal/state/harness_bindings.go`).

#### Anonymous Git Tree Snapshot Helper (`git_snapshot.go`)
- Captures a lossless snapshot of a workspace (including untracked files, respecting `.gitignore` and excluding sensitive paths) using a temporary `GIT_INDEX_FILE` (`git add -A && git write-tree && git commit-tree`) **without ever mutating the user's `HEAD`, branch refs, or real `.git/index`**.
- Exports pack/bundle streams for `StreamGitPack` and restores snapshots into isolated Agent Host worktrees for `split_git_sync`, honoring all non-invasive Git safety flags from [docs/project-git-sync.md](project-git-sync.md) (`core.hooksPath=<os.DevNull>`, `protocol.ext.allow=never`, `GIT_TERMINAL_PROMPT=0`, lock checks).

---

### 3.3 `internal/execplane` — Unified Execution Plane & Zero-Proxy Placement Router

**Files**: `internal/execplane/{types,router,executor}.go`, wired into `internal/config/`, `internal/protocol/`, `internal/node/`, and `internal/hub/{execplane_wiring,tasks,tasks_remote}.go`.

#### Shared Types
```go
type PeerCapability struct {
    PeerID         string         // Canonical peer / node identifier
    Name           string
    IsLocal        bool           // True for the loopback peer
    Online         bool
    PriorityTier   string         // "primary" | "standard" | "on_demand" | "client_only"
    PriorityWeight int            // Defaults: 100 | 60 | 20 | 0
    OnBattery      bool
    ActiveTasks    int
    RTTMs          int
    Harnesses      []HarnessCap   // Kind, Installed, AuthStatus ("ready"|"unauthenticated"|"missing")
    Workspaces     []WorkspaceCap // ID, ProjectID, RootCommit, Path
    HasDesktop     bool
    HasShell       bool
    HasAgent       bool
}

type PlacementRequest struct {
    RequestedHarness     string
    RequestedModel       string
    ExplicitDeviceID     string
    TargetWorkspaceID    string
    ProjectID            string
    ProjectGitSynced     bool
    TaskKind             string // "coding" | "desktop" | "shell" | "general"
    RequireTargetEnv     bool
    AllowHarnessFallback bool
}

type PlacementDecision struct {
    Mode        PlacementMode // local_same_peer | remote_same_peer | split_git_sync | split_remote_shell | split_remote_tools
    BrainPeerID string
    HandsPeerID string
    Reason      string
}
```

#### Unified `Executor` Interface (`Local == Loopback Peer`)
```go
type Executor interface {
    RunTurn(ctx context.Context, req TurnRequest) (TurnResult, error)
    CancelTurn(ctx context.Context, taskID string, reason string) error
    RunShell(ctx context.Context, req ShellRequest) (ShellResult, error)
    InspectCapabilities(ctx context.Context) (PeerCapability, error)
}
```
- `LocalExecutor` implements `Executor` for the local loopback peer.
- `RemoteNodeExecutor` implements `Executor` for remote peers (wrapping `node.Hub` WS during Steps 1–2, then swapping cleanly to `mesh.OpenStream(StreamAgentTurn / StreamSSH)` in Step 3 with zero caller churn).
- `Hub` (`internal/hub/execplane_wiring.go`, `tasks.go`, `tasks_remote.go`) builds the live `[]PeerCapability` catalog, invokes `Router.DecidePlacement` before dispatching every task, attaches target-pinned Target Device context for split modes, and persists `PlacementDecision` metadata to task events for UI/audit visibility.

---

### 3.4 `internal/durable` — Event-Sourced Durable Task Actor & Native Sandbox Opt-In

**Files**: `internal/durable/{types,engine,sqlite_store,eventlog_adapter,eventlog_bridge}.go`, `internal/hub/durable_wiring.go`, plus native CLI sandbox opt-in in `internal/harness/{harness,permission,codex,codex_appserver,codex_turn,claude}.go`.

#### Actor State Machine
```mermaid
stateDiagram-v2
    [*] --> Queued
    Queued --> Placed
    Placed --> Running
    Running --> AwaitingApproval
    AwaitingApproval --> Resuming: Approval granted / re-prompted
    Running --> Resuming: Disconnect / crash / failover
    Resuming --> Running: LeaseEpoch incremented
    Running --> Completed
    Running --> Failed
    Running --> Cancelled
    AwaitingApproval --> Cancelled
    Resuming --> Failed
```

#### Core Contracts
- **`StepLog` Storage Interface**:
  ```go
  type StepLog interface {
      AppendStep(ctx context.Context, evt StepEvent) error
      LoadSteps(ctx context.Context, taskID string) ([]StepEvent, error)
      AcquireLease(ctx context.Context, taskID, peerID string, ttl time.Duration) (uint64, error)
      RenewLease(ctx context.Context, taskID, peerID string, epoch uint64, ttl time.Duration) error
      ReleaseLease(ctx context.Context, taskID, peerID string, epoch uint64) error
  }
  ```
  Backed by `SQLiteStepStore` (`modernc.org/sqlite`) in Step 1 and bridged onto `eventlog.Appender` / `eventlog.Reader` in Step 2 for cross-peer durability.
- **Idempotent Step Execution (`StepID` / `RunStep(ctx, taskID, stepSeq, kind, fn)`)**:
  - Every step is uniquely identified by its `StepID` (`(taskID, stepSeq)`). Before executing `fn`, `RunStep` checks persisted steps for that `StepID`: if already `Done`, it returns the persisted result immediately so side effects execute **strictly once** across crash/sleep/disconnect recovery.
  - Otherwise appends `StepStarted` -> executes `fn` -> appends `StepCompleted` (JSON/CBOR output or error).
- **Monotonic Lease Epoch Fencing (`LeaseEpoch uint64`)**:
  - Every active turn holds a monotonic `LeaseEpoch` renewed by heartbeat.
  - Replaces fragile `defaultDisconnectGracePeriod = 30s` (`internal/node/hub.go:29`) and ad-hoc `DispatchSeq` guards (`internal/hub/tasks_remote.go:26`, `internal/node/exec_agent.go:1108`).
  - When a peer disconnects or sleeps and another peer (or the reconnected peer) resumes execution, `AcquireLease` increments `LeaseEpoch`; any late writes or tool callbacks carrying an older epoch fail immediately with `ErrStaleLease` (error code `stale_lease`).
- **`ResumeTask`**: Replays persisted step events to reconstruct exact state, skips completed steps via the idempotency log, re-emits pending approval prompts if interrupted in `AwaitingApproval`, and resumes cleanly from the exact interruption boundary.

---

## 4. 4-Step Incremental Migration Roadmap

Every step keeps `make build && make test && make check-arch && make check-i18n` green and obeys [AGENTS.md](../AGENTS.md) ("no empty-shell config or fake state machines") and [docs/rules/distributed-and-desktop.md](rules/distributed-and-desktop.md) §3 (explicit retirement boundary, no permanent dual-stack maintenance).

```mermaid
flowchart LR
    S1["Step 1 (Wave 1)\nCore Packages + Non-Breaking Wiring\nmesh · eventlog · execplane · durable\n+ native CLI sandbox opt-in"]
    S2["Step 2 (Wave 2)\nEventLog Sync & Durable Cutover\nNegentropy over StreamEventSync\nLeaseEpoch replaces 30s grace/DispatchSeq"]
    S3["Step 3\nMesh Cutover for Exec, Git & Desktop\nRemoteNodeExecutor -> StreamAgentTurn/SSH\nDesktop v2 -> QUIC Datagrams\nMobile client_only cutover"]
    S4["Step 4\nLegacy Retirement & Archcheck Lock-In\nDelete tailcat+tsnet, WebRTC,\ndesktop_peer.go, tasks_remote.go, syncer/"]

    S1 --> S2 --> S3 --> S4
```

### Step 1 — Core Packages & Non-Breaking Production Wiring (Wave 1)
- **Deliver**:
  - `internal/mesh` (Ed25519 `PeerID` mTLS, `MagicConn` QUIC + relay, typed streams `0x01..0x07`, 12B QUIC Datagrams `0x10..0x12`, embedded SSH/SFTP + persistent sessions) + `internal/tunnel/mesh_transport.go` + `pebble mesh` / `pebble ssh` CLI.
  - `internal/eventlog` (HLC, signed WAL SQLite store, Negentropy over `io.ReadWriteCloser`, BLAKE2b-256 CAS blobs, LWW+tombstone/`RootCommit` projector, anonymous Git snapshot) + `internal/state/eventlog_bridge.go`.
  - `internal/execplane` (`PriorityTier`, `PeerCapability`, zero-proxy `Router.DecidePlacement`, unified `Executor`) wired into `internal/config/`, `internal/protocol/`, `internal/node/`, and `internal/hub/tasks.go`.
  - `internal/durable` (`StepLog`, `SQLiteStepStore`, `RunStep`, `LeaseEpoch`, `ResumeTask`) + `RunOptions.WorkspaceSandbox` opt-in for Codex & Claude Code in `internal/harness/` with `poolEnvDigest` invalidation.
- **Green Gate**: All existing unit/integration tests, `go test -race` on all new and modified packages, `make check-arch`, `make check-i18n`, `make build`. Legacy `tailcat`, `internal/syncer/`, and WS paths remain operational.

### Step 2 — EventLog Replication & Durable Task Lifecycle Cutover (Wave 2)
- **Deliver**:
  - Mount `eventlog.Reconcile` on `mesh.StreamEventSync` and blob transfer on `mesh.StreamBlobCAS`; register peer discovery/capability gossip over `mesh.StreamControlRPC`.
  - Adapt `durable.StepLog` onto `eventlog.Appender` / `eventlog.Reader` so task state and leases replicate across peers automatically.
  - Replace Hub/Node task turn lifecycle (`defaultDisconnectGracePeriod = 30s`, `activeDispatchSeq`) with `durable` `LeaseEpoch` fencing and `ResumeTask` automatic failover.
- **Green Gate**: Multi-peer offline-divergence convergence tests pass bit-for-bit; mid-turn disconnect/failover tests prove side effects execute strictly once and stale writers receive `ErrStaleLease`; dual-run audit confirms `eventlog` projector parity with `state.Store`.

### Step 3 — Mesh Transport Cutover for Execution, Git & Desktop Media
- **Deliver**:
  - Swap `RemoteNodeExecutor` backing transport from `node.Hub` WS bridge to `mesh` (`StreamAgentTurn`, `StreamSSH`, `StreamGitPack`), activating full end-to-end `split_remote_shell` (pinned persistent SSH/SFTP) and `split_git_sync` (anonymous Git snapshot streaming).
  - Route peer-to-peer Desktop v2 video and input directly over `mesh` QUIC Datagrams (`DatagramVideoNALU`, `DatagramInputEvent`, `DatagramVideoPLI`), eliminating hub-relayed proxying and TCP-over-TCP congestion.
  - Cut over Apple and Android (`apps/apple/`, `apps/android/`, `cmd/libbothub/`) `client_only` peers to Mesh QUIC transport and remove WireGuard/gVisor dependencies from mobile FFI builds.
- **Green Gate**: End-to-end multi-peer execution (`local_same_peer`, `remote_same_peer`, `split_git_sync`, `split_remote_shell`, `split_remote_tools`), `pebble ssh`, and Desktop v2 visual/latency regression pass across desktop and mobile clients.

### Step 4 — Legacy Retirement & `archcheck` Lock-In
- **Retire and Remove**:
  1. **`tailcat + tsnet`**: Remove `github.com/tailscale/tailcat`, `tailscale.com`, `internal/tunnel/tailscale.go`, `scripts/go-build-tags.txt` (66 `ts_omit_*` tags), and WireGuard/gVisor bloat in `cmd/libbothub/` (~528 transitive Go packages removed).
  2. **WebRTC**: Remove `github.com/pion/webrtc/v4`, `github.com/pion/rtcp`, `internal/desktop/webrtc.go`, and `internal/desktop/webrtc_test.go`.
  3. **`internal/channel/desktop_peer.go`**: Delete the 1,352 LOC hub-relayed peer desktop proxy (superseded by direct P2P `mesh` QUIC Datagrams and `StreamControlRPC`).
  4. **`internal/hub/tasks_remote.go` duplication**: Delete the 660 LOC ad-hoc remote bridge (superseded by unified `execplane.Executor` + `internal/durable` Actor).
  5. **`internal/syncer/`**: Retire file-polling manifest sync, WebDAV, and vector-clock merge plans (`internal/syncer/*`, legacy `internal/state/sync_cursor.go` row-id watermarks), fully superseded by `internal/eventlog` (HLC + Negentropy + CAS blobs) and `internal/project/` Git sync.
- **Permanent Architecture Guards (`internal/archcheck/guard_test.go`)**:
  - Forbid re-importing `tailscale.com`, `github.com/tailscale/tailcat`, or `github.com/pion/webrtc`;
  - Assert `eventlog` and `state` cross-machine queries never order by local SQLite `rowid` / `AUTOINCREMENT id`;
  - Assert `WorkspaceSandbox` stays wired into `poolEnvDigest` and harness startup, `SSHPolicy` workspace pinning stays wired on `StreamSSH`, and `IsRevoked` stays wired on QUIC mTLS verification.

---

## 5. Security, Isolation & Repo-Rule Invariants

| Invariant | Enforcement Mechanism | Governing Rule |
|---|---|---|
| **Zero-trust peer authentication** | Ed25519 `PeerID [32]byte` mTLS + `ClusterManifest` revocation callback (`IsRevoked`) on every QUIC handshake; zero CA, zero static bearer tokens on mesh streams | [README.md](../README.md) Security |
| **Zero credential / subscription proxying** | Hard gate in `execplane.Router.DecidePlacement` (`no_eligible_brain_peer`); `runtime_session_id` and CLI auth dirs never synced or tunneled | Decision 2 (§2.2), [distributed-and-desktop.md](rules/distributed-and-desktop.md) §1 |
| **SSH workspace containment** | `StreamSSH` opens zero TCP ports and uses zero `authorized_keys`; `AuthorizeSSH` pins workspace root/cwd before exec or SFTP | Decision 4 (§2.4), §3.1 |
| **No dirtying user Git state** | `eventlog/git_snapshot.go` uses ephemeral `GIT_INDEX_FILE` + safe git flags (`core.hooksPath=<os.DevNull>`, `protocol.ext.allow=never`); `RootCommit` checked on project merge | [project-git-sync.md](project-git-sync.md), [distributed-and-desktop.md](rules/distributed-and-desktop.md) §1 |
| **Causal ordering & echo prevention** | Total HLC ordering `(hlc_ms, hlc_seq, event_id)` in all queries; BLAKE2b-256 `event_id` deduplication + `OriginHost`/`AuthorPeer` tracking; tombstones never resurrect | [distributed-and-desktop.md](rules/distributed-and-desktop.md) §1 |
| **Non-invasive desktop & HID yield** | `split_remote_tools` strictly prioritizes isolated browser -> virtual display slot -> background A11y -> physical desktop with `Coordinator` (`ClaimControl` / `WaitHumanYield`) enforced on input path | [distributed-and-desktop.md](rules/distributed-and-desktop.md) §2 |
| **Bot persona & context isolation** | Subagents across peers inherit only task-scoped prompt/role (`PEBBLE_TASK_ID`, `ScopedTokenClaims`), never parent Coordinator persona; task reads default to `excludeChunks=1` and bounded handoffs | [orchestration-and-context.md](rules/orchestration-and-context.md) §§2–4 |
| **Bilingual & i18n discipline** | All Go error strings in `internal/{mesh,eventlog,execplane,durable}` are strictly English with structured error `code`s (`no_eligible_brain_peer`, `device_revoked`, `stale_lease`, etc.) localized by clients (`make check-i18n`) | [AGENTS.md](../AGENTS.md) |

> Related: [Pebble Bot Official Site](https://jarvisluk.github.io/Pebble-Bot/) · [中文官网](https://jarvisluk.github.io/Pebble-Bot/zh/) · [README](../README.md)
