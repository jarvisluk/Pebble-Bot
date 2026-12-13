# 构建入口、隔离联调与合入 `main` 换包规范

> **触发条件**：当需要编译测试特定模块、启动本地服务做联调/性能基准，或将已验证变更合并入 `main` 分支时阅读本文件。

## 1. 按改动范围选择构建与单测入口

只构建和验证与当前任务直接相关的模块，不要为无关改动跑全端编译：

| 改动模块 | 构建与单测命令 |
|---|---|
| 新建 Git Worktree 环境初始化 | `make worktree-bootstrap`（通过 APFS clonefile 零拷贝隔离 `web/node_modules`，按需复制 `Signing.local.xcconfig`；可加 `--warm-xcode` 预热 Xcode DerivedData） |
| Go 后端 / CLI / 协议（`cmd/`、`internal/`） | 日常快速单测 `make test-fast`（跳过 legacy Wails cgo）；完整校验 `make build && make test`；双语门禁 `make check-i18n` |
| Web 前端（`web/`） | 构建 `make web`（产出 `internal/web/dist`），单测 `make test-web`；本地 UI 迭代可设 `PEBBLE_WEB_DIST_DIR=internal/web/dist` 让 `pebble serve` 直接从磁盘加载前端免重编 Go，交付前再执行 `make build` |
| macOS 原生应用（`apps/apple`） | 本地 UI 增量快速回归 `make app-ui`（复用已有 sidecar 与工具）；首次/全量 Debug 构建 `make app-fast`；正式完整签名构建 `make app`；提交前静态门禁 `make check-native` |
| iOS / iPadOS 原生应用（`apps/apple`） | 模拟器快速增量构建 `make ios-sim`（自动复用 `make ios-tunnel` 缓存与当前架构编译缓存）；真机编译仍走 `xcodebuild` + `xcrun devicectl`；提交前静态门禁 `make check-native` |
| Android 原生应用（`apps/android`） | 本地视觉/功能回归 `make android-fast`（`fastRelease`：保留 `ai.pebble.android` 包名与签名，关闭 R8 并默认单 ABI `arm64-v8a`）；单测 `cd apps/android && ./gradlew :app:testDebugUnitTest`；合入 `main` 与正式发包用全量 `make android-native`（`:app:assembleRelease`）；静态门禁 `make check-native` |
| Wails 桌面壳（`cmd/bot-hub-desktop/`） | 无头门禁 `make verify-wails`（若仓库含 `scripts/verify-wails.sh` 会自动调用；Linux 下通过 `-tags purego` 无头执行免装 GTK/WebKit 头文件，macOS 下校验真实 Cocoa/WebKit cgo 并支持 `--bundle`）；隔离窗口打包 `make web && make app-wails APP=<tmp>/Pebble-wails.app`（严禁覆盖 `bin/Pebble.app`） |
| Windows & Linux 跨平台实机回归（Parallels Desktop） | 按需唤醒并测完自动恢复原状态（如 `suspended`）：`make regress-parallels PARALLELS_ARGS="--targets windows,linux --out <Artifact>/scratch --gallery <Artifact>/parallels_regression_gallery.md"`（底层为 [`scripts/parallels-regress.sh`](../../scripts/parallels-regress.sh)）；首次创建轻量 Debian 13 ARM64 Linux VM 可用 `make provision-linux-vm`（[`scripts/parallels-provision-linux.sh`](../../scripts/parallels-provision-linux.sh)） |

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

- **触发时机**：**仅在将已验证的提交合并入 `main` 分支，或用户明确要求更新本机运行包时执行**；普通 worktree 开发、阶段性提交或纯文档/脚本改动，不操作主仓库，也不重启本机常驻应用。
- **单调版本号递增**：向 `main` 合入包含代码/功能/修复的变更并准备更新本机与同构节点时，先在 `main` 运行 `make bump`（默认递增 `patch` 与 `build`；需要抬升互联兼容下限时可加 `BUMP=minor BUMP_ARGS="--raise-compat"`）并提交，使本机新包版本号严格大于旧包，节点网络可自动拉取副本更新；后续 CI 发版会自动复用已递增的版本号（`already_bumped`），不会重复跳号。
- **按受影响端重装**（必须在主仓库 `main` 分支构建，不能只在临时 worktree 内构建或忘记重启主仓库应用，确保实际运行的始终是最新包）：
  - **涉及 Go 后端（`cmd/`、`internal/`）、`web/` 或 macOS 端（`apps/apple`）**：若改了 `web/` 先执行 `make web`，再执行 `make build && make app`，完成本机 `Pebble.app` 的覆盖安装，并使用 `open -g` 平滑重启（不抢焦点）；随后**必须同步更新 Mac mini**（执行 `make deploy-mac-mini`，将已签名的 `bin/Pebble.app` 原子同步至 `mac-mini:/Applications/Pebble.app`，保留 `Apple Development` 签名与 TCC 权限并平滑重启，确认其 sidecar 版本号与本机提交一致）；若涉及 Go 后端或 `web/`，还**必须同步更新 `predator` Linux Host**（执行 `make deploy-predator`，交叉编译静态 `linux/amd64` 二进制并原子替换 `predator:/home/acer/srv/pebble/bin/pebble`（局域网不可达时自动回退 Tailscale 别名 `acer`），重启 `pebble.service` 并校验 `/healthz` 与版本号一致）。
  - **涉及 Android 端（`apps/android`）**：重新构建最新全量 Release APK（`make android-native`，不使用 `android-fast`），并通过 `adb install -r` 覆盖安装到已连接的调试真机。
  - **涉及 iOS / iPadOS 端（`apps/apple`）**：编译真机包并通过 `xcrun devicectl device install app` 覆盖安装到已配对/连接的 iOS 真机。当前有效真机目标为新机 **`iPhone Air`** 与 **`Lu’s iPad`**（`iPad Pro 11-inch (M4)`，`00008132-000244400E99001C`）；**跳过已报废坏屏的旧 `Lu’s iPhone`**（`iPhone 15 Pro`，UDID `00008130-000C58C236F0001C`）。

## 4. 版本号与对外发版流程

全仓统一 SemVer 版本管理（[`version.json`](../../version.json)）、Changelog 生成与多端 Release 打包/GitHub Actions 发布流程见 [版本号管理与发版流程](release-and-versioning.md)。

按需执行的跨端真实远端模型回归流程（含远端 Mac mini 换包与临时 Bot 验证）见 [真实远端模型回归手册](remote-regression.md)。
