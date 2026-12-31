# 构建入口、隔离联调与合入 `main` 换包规范

> **触发条件**：当需要编译测试特定模块、启动本地服务做联调/性能基准，或将已验证变更合并入 `main` 分支时阅读本文件。

## 1. 按改动范围选择构建与单测入口

只构建和验证与当前任务直接相关的模块，不要为无关改动跑全端编译：

| 改动模块 | 构建与单测命令 |
|---|---|
| 新建 Git Worktree 环境初始化 | `make worktree-bootstrap`（通过 APFS `clonefile(2)` 零拷贝隔离 `web/node_modules`，按需复制 `Signing.local.xcconfig` / `local.properties`；可加 `--warm-xcode` 预热 Xcode DerivedData） |
| 清理冗余构建缓存与空闲 Worktree 中间产物 | `make clean-caches`（进程安全 GC，可加 `GC_ARGS="--dry-run"` 预览；macOS 可用 `make install-gc-agent` 安装每日 `04:15` 后台低优先级定时清理） |
| Go 后端 / CLI / 协议（`cmd/`、`internal/`） | 日常快速单测 `make test-fast`（跳过 legacy Wails cgo）；完整校验 `make build && make test`；双语门禁 `make check-i18n` |
| Web 前端（`web/`） | 构建 `make web`（产出 `internal/web/dist`），单测 `make test-web`；本地 UI 迭代可设 `PEBBLE_WEB_DIST_DIR=internal/web/dist` 让 `pebble serve` 直接从磁盘加载前端免重编 Go，交付前再执行 `make build` |
| macOS 原生应用（`apps/apple`） | 本地 UI 增量快速回归 `make app-ui`（复用已有 sidecar 与工具）；首次/全量 Debug 构建 `make app-fast`；正式完整签名构建 `make app`；提交前静态门禁 `make check-native` |
| iOS / iPadOS 原生应用（`apps/apple`） | 模拟器快速增量构建 `make ios-sim`（自动复用 `make ios-tunnel` 缓存与当前架构编译缓存）；真机编译仍走 `xcodebuild` + `xcrun devicectl`；提交前静态门禁 `make check-native` |
| Android 原生应用（`apps/android`） | 本地视觉/功能回归 `make android-fast`（`fastRelease`：保留 `ai.pebble.android` 包名与签名，关闭 R8 并默认单 ABI `arm64-v8a`）；单测 `make android-test`（或 `./scripts/android-gradle.sh :app:testDebugUnitTest`）；合入 `main` 与正式发包用全量 `make android-native`（`:app:assembleRelease`）；静态门禁 `make check-native`；**禁止直接裸跑 `cd apps/android && ./gradlew`** |
| Wails 桌面壳（`cmd/bot-hub-desktop/`） | 无头门禁 `make verify-wails`（若仓库含 `scripts/verify-wails.sh` 会自动调用；Linux 下通过 `-tags purego` 无头执行免装 GTK/WebKit 头文件，macOS 下校验真实 Cocoa/WebKit cgo 并支持 `--bundle`）；隔离窗口打包 `make web && make app-wails APP=<tmp>/Pebble-wails.app`（严禁覆盖 `bin/Pebble.app`） |
| Windows & Linux 跨平台实机回归（Parallels Desktop） | 按需唤醒并测完自动恢复原状态（如 `suspended`）：`make regress-parallels PARALLELS_ARGS="--targets windows,linux --out <Artifact>/scratch --gallery <Artifact>/parallels_regression_gallery.md"`（底层为 [`scripts/parallels-regress.sh`](../../scripts/parallels-regress.sh)）；首次创建轻量 Debian 13 ARM64 Linux VM 可用 `make provision-linux-vm`（[`scripts/parallels-provision-linux.sh`](../../scripts/parallels-provision-linux.sh)） |

## 1.5 构建缓存、并发限流与资源占用约束

为保证多 Worktree 并行开发时的编译速度与宿主机低内存/低磁盘占用，仓库内置以下构建约束（由 [`scripts/test_build_cache.py`](../../scripts/test_build_cache.py) 静态门禁守护，禁止无故回退）：

- **跨 Worktree 内容寻址缓存**：`make web`、`make build`、`make app`/`app-fast`/`app-ui`、`make ios-sim`、`make android-fast`/`android-native`/`android-native-debug` 与 Tunnel 构建脚本统一通过 [`scripts/build-cache.py`](../../scripts/build-cache.py) 按 Git 子树与脏文件指纹共享成品（macOS 下使用 APFS `clonefile(2)` 零拷贝恢复）。排查缓存问题或强制全量重编时传 `FORCE_REBUILD=1`（或 `PEBBLE_NO_BUILD_CACHE=1`）。
- **确定性构建元数据**：Go 构建默认使用 `HEAD` 提交时间戳作为 `BUILD_DATE`（确保同提交命中链接缓存）；Android 通过执行期任务生成 `assets/pebble-git-commit.txt`，禁止将 `GIT_COMMIT` 放回 `BuildConfig` 以免每次提交击穿 Kotlin 与 Configuration Cache。
- **Xcode CAS 与中间产物控制**：Apple 项目固定开启 `SWIFT/CLANG_ENABLE_PREFIX_MAPPING`、`SWIFT/CLANG_ENABLE_PROJECT_PREFIX_MAPPING`、`SWIFT_ENABLE_BATCH_MODE=NO`、`COMPILATION_CACHE_LIMIT_SIZE=2048`（MB），CLI 构建关闭 `COMPILER_INDEX_STORE_ENABLE=NO` 并共享 `ModuleCache.noindex` 与 `SDKStatCaches.noindex`；非主 Worktree 构建后自动清理 `Intermediates.noindex` 等重型中间产物（调试保留可设 `PEBBLE_KEEP_DERIVED_DATA=1`）。
- **宿主机重型构建/测试并发槽位锁（macOS + Linux 通用）**：[`scripts/heavy-slot.sh`](../../scripts/heavy-slot.sh)（底层 [`scripts/heavy_slot.py`](../../scripts/heavy_slot.py)）基于 `/tmp/pebble-heavy-build-slots/` 与 Python 标准库内核 `fcntl.flock`（不依赖 macOS 默认缺失的外部 `flock` 二进制；进程异常退出或 `SIGKILL` 由内核自动释放锁），按宿主机 CPU 核数与物理内存自动计算默认并发槽位数（`min(cpus//4, ram_gib//8)` 钳制于 `[1, 4]`，如 10 核 16GB Mac mini 默认 `2`、48GB MBP 默认 `3–4`；可通过 `PEBBLE_HEAVY_SLOTS` 覆盖、`PEBBLE_NO_HEAVY_SLOT=1` 临时绕过、`./scripts/heavy-slot.sh --status` 查看实时占用）。已接入 `Makefile` 重型目标（`test`/`test-fast`/`vet`/`build`/`desktop`/`web`/`test-web`/`app*`/`ios-*`/`android-*`）及 `scripts/pre-push-check.sh` 重型步骤，且均置于缓存快路径之后，不拖慢单任务串行或缓存命中执行。
- **Gradle / Kotlin 硬约束与宿主机并发文件锁**：[`apps/android/gradle.properties`](../../apps/android/gradle.properties) 默认关闭共享守护进程（`org.gradle.daemon=false`、`kotlin.compiler.execution.strategy=in-process`），单 JVM 堆上限 `-Xmx4096m -XX:MaxMetaspaceSize=1024m` 搭配 Generational ZGC（`-XX:+UseZGC -XX:+ZGenerational -XX:+ZUncommit -XX:ZUncommitDelay=15`）并限制 `org.gradle.workers.max=2`、`kotlin.parallel.tasks.in.project=false`，防止多 Worktree 并发构建触发共享 `KotlinCompileDaemon` 死锁或 OOM。所有 Android 编译与单测入口（`make android-test`、`make android-fast`、`make android-native`、`scripts/release/package-android.sh`、`scripts/pre-push-check.sh`）统一经 [`scripts/android-gradle.sh`](../../scripts/android-gradle.sh) 按严格层级锁序执行：**先持一级锁 `/tmp/pebble-android-gradle.lock`**（默认优先 Python 内核 `fcntl.flock`，与 Linux `flock` 同 inode 互通且无 macOS 外部依赖，默认并发上限 `PEBBLE_ANDROID_LOCK_SLOTS=1`，排队中的 Android 构建不占用通用重型槽位），**实际执行 `./gradlew` 前再以 `--priority high` 抢占二级宿主机重型槽位**，彻底杜绝 AB-BA 死锁与持锁优先级反转。独立开发机（如 MBP）如需临时覆盖，可通过 `~/.gradle/gradle.properties`、环境变量（`PEBBLE_GRADLE_DAEMON=1`、`PEBBLE_KOTLIN_EXECUTION_STRATEGY=daemon`、`PEBBLE_GRADLE_WORKERS=6`、`PEBBLE_GRADLE_JVMARGS=...`）或 `apps/android/local.properties`（`pebble.gradle.*`）按需开启。非主 Worktree 产出 Release APK 后自动清理 `app/build/intermediates`（保留可设 `PEBBLE_KEEP_ANDROID_INTERMEDIATES=1`）。
- **并发与定时 GC**：重型编译默认在 `nice -n 10` 下运行并限制并发度（可通过 `PEBBLE_XCODE_JOBS`、`PEBBLE_GO_JOBS`、`PEBBLE_RELEASE_JOBS`、`PEBBLE_CAS_LIMIT_MB` 覆盖）。[`scripts/build-cache.py`](../../scripts/build-cache.py) 与 [`scripts/worktree-bootstrap.sh`](../../scripts/worktree-bootstrap.sh) 内置 24 小时节流自动后台 GC（设 `PEBBLE_DISABLE_AUTO_GC=1` 可关闭）；本机 macOS 可运行 `make install-gc-agent`（[`scripts/install-build-gc-agent.sh`](../../scripts/install-build-gc-agent.sh)）注册每日 `04:15` 低优先级 `launchd` 定时清理。

## 2. 隔离运行实例（联调 / 性能基准 / 回归）

- 本地拉起 `pebble` 做联调、性能压测或视觉回归时，**必须在临时目录使用独立配置与非默认端口**，严禁占用或污染宿主机默认常驻端口 `3789` 与真实运行数据（`config/`、`state/`、`workspaces/`）。
- 优先使用一键隔离沙盒脚本 [`scripts/regression-sandbox.sh`](../../scripts/regression-sandbox.sh)（或 `make regress-sandbox`）：
  ```bash
  # 启动隔离沙盒（自动分配 127.0.0.1 空闲端口、生成代表性 Bot/会话/消息/任务/记忆数据）
  eval "$(./scripts/regression-sandbox.sh start --preset=full --web-dir=internal/web/dist)"
  # ... 联调或运行 ./scripts/ui-regress.sh ...
  # 停止沙盒、确认端口释放并删除临时目录
  ./scripts/regression-sandbox.sh stop "$PEBBLE_SANDBOX_DIR"
  ```
- 需要并行截取多端 UI 截图与生成画廊报告时，使用 [`scripts/ui-regress.sh`](../../scripts/ui-regress.sh)（或 `make regress-ui`，支持 `--auto-sandbox` 自动启停清理）。
- 手动启动的隔离进程同样须在验证完毕后主动终止、删除临时目录并确认测试端口已释放。

## 3. 合并入 `main` 与按需换包重装

- **触发时机**：**除非用户明确说明「等我验收 / 先别合」，否则所有功能开发与缺陷修复在完成对应范围的必做验证后，默认直接合并入主仓库 `main` 分支并执行本节交付步骤**；仅在明确要求等验收的分支、阶段性 WIP 提交或纯文档/规则/CI 脚本改动时，不重装宿主机与远端应用。
- **单调版本号递增**：向 `main` 合入包含代码/功能/修复的变更并准备更新本机与同构节点时，先在 `main` 运行 `make bump`（默认递增 `patch` 与 `build`；需要抬升互联兼容下限时可加 `BUMP=minor BUMP_ARGS="--raise-compat"`）并提交，使本机新包版本号严格大于旧包，节点网络可自动拉取副本更新；后续 CI 发版会自动复用已递增的版本号（`already_bumped`），不会重复跳号。
- **按受影响端重装**（必须在主仓库 `main` 分支构建，不能只在临时 worktree 内构建或忘记重启主仓库应用，确保实际运行的始终是最新包）：
  - **涉及 Go 后端（`cmd/`、`internal/`）、`web/` 或 macOS 端（`apps/apple`）**：若改了 `web/` 先执行 `make web`，再执行 `make build && make app`，完成本机 `Pebble.app` 的覆盖安装，并使用 `open -g` 平滑重启（不抢焦点）；随后**必须同步更新 Mac mini**（执行 `make deploy-mac-mini`，将已签名的 `bin/Pebble.app` 原子同步至 `mac-mini:/Applications/Pebble.app`，保留 `Apple Development` 签名与 TCC 权限并平滑重启，确认其 sidecar 版本号与本机提交一致）；若涉及 Go 后端或 `web/`，还**必须同步更新 `predator` Linux Host**（执行 `make deploy-predator`，交叉编译静态 `linux/amd64` 二进制并原子替换 `predator:/home/acer/srv/pebble/bin/pebble`（局域网不可达时自动回退 Tailscale 别名 `acer`），重启 `pebble.service` 并校验 `/healthz` 与版本号一致）。
  - **涉及 Android 端（`apps/android`）**：重新构建最新全量 Release APK（`make android-native`，不使用 `android-fast`），并通过 `adb install -r` 覆盖安装到已连接的调试真机。
  - **涉及 iOS / iPadOS 端（`apps/apple`）**：编译真机包并通过 `xcrun devicectl device install app` 覆盖安装到已配对/连接的 iOS 真机。当前有效真机目标为新机 **`iPhone Air`** 与 **`Lu’s iPad`**（`iPad Pro 11-inch (M4)`，`00008132-000244400E99001C`）；**跳过已报废坏屏的旧 `Lu’s iPhone`**（`iPhone 15 Pro`，UDID `00008130-000C58C236F0001C`）。
- **推送 `origin/main` 并按阈值追踪 CI / 自动发版**：完成合并、版本号递增与受影响端重装验证后，执行 `git push origin main` 保持远端同步，并运行 `make version-plan`（或 `python3 scripts/version.py plan --auto-release-threshold 30 --json`）确认本次是否达到自动发版阈值（默认累计 `30` 次可发布提交触发 `Auto Release` 提交 `CHANGELOG.md`、打 `vX.Y.Z` tag 并发布多端 GitHub Release，详见 [版本号管理与发版流程](release-and-versioning.md)）：
  - **命中自动发版阈值（`shouldAutoRelease: true`，即第 30 次）或手动发版推送时**：推送后**必须顺带追踪本次提交触发的 GitHub Actions `CI` 与 `Auto Release` / `Release` 工作流**（`gh run list` / `gh run view`）直到确认通过；若本次或累计变更导致 CI / 发版失败，应及时定位修复后再收尾；若为无关外部原因（如 runner 瞬时故障或他人未落地改动），在回复中明确列出失败 run ID 与报错摘要。
  - **未达自动发版阈值的常规推送**：无需每次阻塞等待远端 GitHub Actions 跑完，但修改 Go / 桌面宿主机 / 构建脚本时建议推送前顺手跑通 `make version-check` 与对应跨平台编译检查，避免把编译错误带入后续发版。

## 4. 版本号与对外发版流程

全仓统一 SemVer 版本管理（[`version.json`](../../version.json)）、Changelog 生成与多端 Release 打包/GitHub Actions 发布流程见 [版本号管理与发版流程](release-and-versioning.md)。

按需执行的跨端真实远端模型回归流程（含远端 Mac mini 换包与临时 Bot 验证）见 [真实远端模型回归手册](remote-regression.md)。
