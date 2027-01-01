# Pebble 跨机同步压测与混沌故障注入框架（Sync Stress & Chaos Framework）

`internal/stress/syncstress/` 是面向 Pebble 跨机同步子系统的独立压测与混沌故障注入框架。它独立于日常 `pre-push` 快门禁运行（由 `scripts/pre-push-check.sh` 自动排除 `internal/stress/`），通过 `Makefile`、CLI 与夜间 GitHub Actions（`.github/workflows/stress.yml`）按档位执行，并输出结构化 JSON + Markdown 基线报告。

## 1. 整体架构

```text
internal/stress/syncstress/
├── types.go                 # 同步面枚举、压测档位、拓扑、混沌配置、指标与报告结构、扩展 Hook
├── chaos_net.go             # ChaosController / ChaosTransport(HTTP) / ChaosStream(Negentropy) / LegacyPeerMiddleware
├── invariants.go            # 强不变量断言引擎与三类规范态 SHA-256 哈希器
├── metrics.go               # P50/P95/P99 时延直方图、Heap/Sys 峰值、Goroutine 泄漏与 CPU 时间采样
├── report.go                # JSON + Markdown 压测报告生成器
├── plane_workspace.go       # 同步面 ①：Workspace / Routine 脚本(+x) / 媒体 / 私密文件隔离
├── plane_ledger.go          # 同步面 ②：EventLog / SQLite Delta / 便携配置与墓碑 / Mesh 异构压实
├── plane_reconnect_storm.go # 同步面 ②(P0 必测)：主机断电重启带 20+ 旧任务与失效授权回连风暴
├── plane_git_worktree.go    # 同步面 ③：Git Mirror / SmartHTTP / Worktree 并发提交与脏改动无缝接管
├── runner.go                # 统一调度器 RunSuite(ctx, SuiteConfig)
├── syncstress_test.go       # 单元测试 + 全量 11 场景回归 + 报告生成测试
└── cmd/syncstress/main.go   # 独立 CLI 入口
```

### 混沌与故障注入能力

- **拓扑调度**：支持 `full_mesh`、`chain`、`star`、`ring` 2–4 节点集群。
- **可控网络混沌（确定性 Seed）**：`ChaosTransport`（HTTP 同步与 Git SmartHTTP）与 `ChaosStream`（EventLog Negentropy 双向流）统一由 `ChaosController` 控制：
  - 人为延迟与抖动（`LatencyMin`–`LatencyMax`）
  - 丢包/请求失败注入（`DropRate`）与并发乱序偏移（`ReorderRate`）
  - 单节点隔离与成对网络分区（`IsolateNode` / `PartitionPair` / `HealAll`）
  - 流传输中途断流/重置（`abortAfterBytes`，模拟同步中途断电或进程硬杀）
  - 节点硬杀与落盘重启（关闭 HTTP Server + SQLite/EventLog 句柄并从磁盘重开）
  - **异构新旧版本混跑**：`LegacyPeerMiddleware`（剥离 `executable` 与 `ETag`）、未压实旧 EventLog 节点（含大量过期 `durable.lease`）与旧 Git 节点（无 WIP 影子 ref）混跑对账。

### 扩展接入点（联合验证）

为方便 `@ha-ledger-failover`、`@worktree-auto-sync` 与 `@verify-sync-ha` 零冲突直连压测新增链路，框架暴露三个可插拔 Hook：
- `SuiteConfig.LedgerSyncHook`：接入新增任务/Ripple/`wakeup_schedule` 跨机持久化同步链路；
- `SuiteConfig.WorktreeSyncHook`：接入新增零 push/pull Worktree 自动同步链路；
- `ReconnectStormHandler`（传入 `RunLedgerRebootReconnectAuthStorm`）：接入生产 `Hub` 重启回连恢复与告警折叠策略，直接复跑同一组 P0 硬断言。

## 2. 场景矩阵（11 个核心场景）

| 同步面 | 场景名 | 测试函数 | 节点/拓扑 | 注入故障 | 核心验证点 |
|---|---|---|---|---|---|
| ① Workspace / 资产 | `workspace_concurrent_storm` | `TestWorkspaceConcurrentStorm` | 3–4 / `full_mesh` | 延迟、8% 丢包、15% 乱序 | 并发增改删改名、`+x` 脚本保留、媒体去执行位、`.env`/`.pebble`/`hub.db` 零泄露、零幽灵复活 |
| ① Workspace / 资产 | `workspace_deep_large_storm` | `TestWorkspaceDeepLargeStorm` | 3 / `chain` | 链式跳传 + 8 层深目录 + 多 MB 大文件 | 吞吐/带宽、`+x` 叶子脚本完整、ETag `304` 稳态命中 |
| ① Workspace / 资产 | `workspace_partition_hardkill` | `TestWorkspacePartitionAndHardKill` | 3 / `full_mesh` | 分区隔离 + 节点硬杀重启 + 脑裂同路径修改 | 分区恢复耗时、墓碑不复活、双边编辑以 `.conflict-*` 零丢失保全 |
| ① Workspace / 资产 | `workspace_heterogeneous_old_new` | `TestWorkspaceHeterogeneousOldNew` | 2 / `full_mesh` | 旧节点剥离 `executable` 与 `ETag` | 4 轮连续双向对账零震荡、新节点自动恢复脚本 `+x` 且媒体保持 `0644` |
| ② 集群账本 / 配置 | `ledger_concurrent_mutation` | `TestLedgerConcurrentMutation` | 3–4 / `full_mesh` | 乱序时间戳交错写入 + 并发删除 Bot | `OriginHost` 防回声、`(created_at, id)` 时间线严格有序、Bot 墓碑零复活 |
| ② 集群账本 / 配置 | `ledger_partition_crash_heal` | `TestLedgerPartitionCrashAndHeal` | 3 / `full_mesh` | 分区 + Negentropy 256B 中途断流 + SQLite 硬杀重开 | 零消息/事件丢失、恢复后三节点状态哈希全等 |
| ② 集群账本 / 配置 | `ledger_heterogeneous_compacted` | `TestLedgerHeterogeneousCompacted` | 2 / `full_mesh` | 真实 `pebble-kit/mesh` + 旧未压实节点大量 `durable.lease` | 首轮预过滤零复活、后续 4 轮双向对账 O(1) 零传输/零重抑 |
| ② 集群账本 / 配置（P0） | `ledger_reboot_reconnect_auth_storm` | `TestLedgerRebootReconnectAuthExpiredStorm` | 2 / `star` | 掉线主机硬杀重启携带 26–52 个旧任务（含 `dependsOn` 与已被接管任务）+ 授权失效（`agy acp session/new error (-32000): Authentication required`） | **强制先对账后恢复**、不盲目批量重跑（0 自动重启）、0 接管撞车、后台失败交回主 Bot 消化、同主机同根因告警折叠 `<=1` 条人话提示且不含原始错误码或 `tsk_...` 内部 ID |
| ③ Git / Worktree | `git_worktree_concurrent_sync` | `TestGitWorktreeConcurrentSync` | 3 / `star` | 并发多隔离 `worktree.Prepare` + 未提交脏改动与 `+x` 脚本 | SmartHTTP Mirror 分支全量一致 + 匿名 `GitSnapshot` 包精确还原脏工作区与权限 |
| ③ Git / Worktree | `git_worktree_partition_failover` | `TestGitWorktreePartitionFailover` | 2 / `star` | 原主机同步后立刻断网/硬杀 | 存活主机离线接手（保留已提交与未提交改动）、续跑并 `land` 至 `main`、原主机恢复后自动快进收敛 |
| ③ Git / Worktree | `git_worktree_heterogeneous_old_new` | `TestGitWorktreeHeterogeneousOldNew` | 2 / `star` | 旧节点仅普通分支 vs 新节点 WIP 影子 ref + 伪造不同 `RootCommit` 仓库 | `RootCommit` 碰撞拦截、4 轮连续拉取零冗余更新 |

补充负向控制单测：`TestReconnectStormInvariantsRejectNaivePushBombAndCollisions` 确认若回连处理未对账、批量重跑或推送包含 `-32000` / `dependency task tsk_... failed`，全部 4 项 P0 断言必被可靠拦截。

## 3. 强不变量与量化指标

- **强不变量**：零数据丢失、零幽灵复活/静默回滚、最终状态规范 SHA-256 全等、收敛轮次有界且稳态 2–4 轮传输归零（无 ping-pong 震荡）、权限与安全边界（脚本 `+x`、媒体无 `+x`、私密文件零泄露）、Goroutine 零泄漏（带 `-race` 检测）以及 P0 回连风暴不盲目重启/不刷屏/告警折叠断言。
- **报告产物**：`sync-stress-report.json` 与 `sync-stress-report.md`，记录每场景收敛轮次、P50/P95/P99 时延、吞吐（ops/s & MB/s）、故障恢复耗时、Heap/Sys 峰值、CPU 耗时、Goroutine 变化与混沌注入计数。

## 4. 一键运行方式

```bash
# 快速冒烟档（short + -race，约 10–15s，自动产出报告至 build/sync-stress-report/）
make stress-sync-fast

# 标准全量压测档（standard + -race）
make stress-sync

# 重度压测档
SYNC_STRESS_PROFILE=heavy make stress-sync

# 独立 CLI（支持按同步面与场景名过滤）
go run ./internal/stress/syncstress/cmd/syncstress \
  --profile standard --planes all --seed 20270101 --report-dir build/sync-stress-report
```

CI 集成：`.github/workflows/stress.yml` 夜间及手动触发时以 `-race` 运行 `./internal/stress/...`，将 `sync-stress-report.md` 写入 GitHub Step Summary 并上传 `sync-stress-report` Artifact。

## 5. 首轮实跑基线（2027-01-01 `standard` + `-race`，`darwin/arm64`）

运行命令：`SYNC_STRESS_REPORT_DIR=/tmp/pebble-sync-stress-baseline make stress-sync`（`Seed=20270101`，11/11 场景全绿，总计 `11.48s`，全场景 Goroutine 泄漏增量 `0`）：

| Scenario | Plane | Nodes / Topo | Rounds (+Steady) | P50 / P95 / P99 (ms) | Throughput | Recovery (ms) | Peak Heap (MB) |
|---|---|---|---:|---|---|---:|---:|
| `workspace_concurrent_storm` | `workspace_files` | 4 / `full_mesh` | 2 (+2) | 9.44 / 62.75 / 88.83 | 114.4 ops/s (1.15 MB/s) | 0.0 | 7.51 |
| `workspace_deep_large_storm` | `workspace_files` | 3 / `chain` | 3 (+2) | 4.64 / 21.13 / 21.26 | 62.8 ops/s (15.06 MB/s) | 0.0 | 10.45 |
| `workspace_partition_hardkill` | `workspace_files` | 3 / `full_mesh` | 2 (+2) | 3.63 / 29.41 / 59.09 | 16.4 ops/s (0.48 MB/s) | 126.2 | 3.89 |
| `workspace_heterogeneous_old_new` | `workspace_files` | 2 / `full_mesh` | 1 (+4) | 1.35 / 31.53 / 31.53 | 21.0 ops/s (0.61 MB/s) | 0.0 | 3.52 |
| `ledger_concurrent_mutation` | `cluster_ledger` | 4 / `full_mesh` | 2 (+2) | 18.96 / 254.94 / 332.17 | 51.2 ops/s | 0.0 | 6.71 |
| `ledger_partition_crash_heal` | `cluster_ledger` | 3 / `full_mesh` | 2 (+2) | 39.33 / 144.21 / 144.21 | 40.8 ops/s | 408.4 | 8.40 |
| `ledger_heterogeneous_compacted` | `cluster_ledger` | 2 / `full_mesh` | 1 (+4) | 0.54 / 186.15 / 186.15 | 1514.5 ops/s | 0.0 | 10.93 |
| `ledger_reboot_reconnect_auth_storm` | `cluster_ledger` | 2 / `star` | 1 (+2) | 62.33 / 62.33 / 62.33 | 112.0 ops/s | 62.3 | 5.73 |
| `git_worktree_concurrent_sync` | `git_worktree` | 3 / `star` | 1 (+2) | 127.74 / 182.14 / 224.41 | 8.1 ops/s | 0.0 | 4.44 |
| `git_worktree_partition_failover` | `git_worktree` | 2 / `star` | 1 (+2) | 300.73 / 300.73 / 300.73 | 5.0 ops/s | 300.7 | 4.34 |
| `git_worktree_heterogeneous_old_new` | `git_worktree` | 2 / `star` | 1 (+4) | 61.45 / 91.75 / 91.75 | 3.1 ops/s | 0.0 | 4.20 |

## 6. 现有同步层巡检发现记录（供后续排期/并行协作参考）

在构建与实跑框架期间，通过对生产同步代码巡检记录到以下 1 项小范围独立隐患（为保持与 `@worktree-auto-sync` 零文件冲突，本次仅记录清单，未改动 `internal/channel/sync.go` 与 `internal/syncer/service.go`）：

1. **`PUT /api/sync/file` 推送路径未透传 `executable=1` 标志**：`internal/syncer/service.go` 的 `PushToPeer` 推送文件时未在 query 中携带 `executable=1`，且 `internal/channel/sync.go` 的 `handleSyncFilePut` 构造 `syncer.FileEntry` 时未填充 `Executable` 字段。带 `#!/...` shebang 的脚本会经 `syncedFilePerm` 自动恢复 `0755`，但无 shebang 的 `+x` 可执行资产仅在 `PullFromPeer` 路径下完整保留权限，纯 `PushToPeer` 推送会丢失 `+x` 位。
