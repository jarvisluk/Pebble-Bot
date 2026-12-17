# 版本号管理与发版流程（Release Runbook）

> **触发条件**：当需要调整 Pebble 版本号、检查多端版本一致性、打发版 tag 或执行本地/CI 打包发布时阅读本文件。

## 1. 版本号规范（SemVer + 单调构建号）

全仓统一使用 **Semantic Versioning 2.0.0**（从 `0.1.0` 起步）、单调递增整数 `build`（从 `1` 起步）以及**互联兼容下限 `compat`**，单一真源为根目录 [`version.json`](../../version.json)：

```json
{
  "version": "0.1.0",
  "build": 1,
  "compat": {
    "minPeerVersion": "0.1.0",
    "minNodeVersion": "0.1.0",
    "minClientVersion": "0.1.0"
  }
}
```

- **正式版**：`X.Y.Z`（例如 `0.2.0`、`1.0.0`），对应 Git Tag `vX.Y.Z`。
- **预发布通道**：`X.Y.Z-alpha.N`、`X.Y.Z-beta.N`、`X.Y.Z-rc.N`（例如 `0.2.0-rc.1`），对应 Git Tag `vX.Y.Z-rc.1`；发布到 GitHub Release 时自动标记为 `prerelease`。
- **互联兼容下限（`compat`）**：
  - `minPeerVersion`：Peer Hub 集群允许互通同步与选主的最低版本；低于该版本的对端会被排除出跨机同步与集群加入，并提示升级（但保留 `/api/meta`、`/api/cluster/status` 与 `/api/update/self-bundle` 更新逃生通道）。
  - `minNodeVersion`：Remote Device Node 允许调度 Agent 任务与工作区同步的最低版本；低于该版本的节点会被标记为 `incompatible` 并拒绝派单，同时可自动通过 Hub 拉取更新自愈。
  - `minClientVersion`：Web / Apple / Android 客户端的最低推荐兼容版本（随 `ServerInfo` 下发提示升级）。
  - **发版抬升策略**：
    - `patch`（`X.Y.Z`）：默认不抬升 `compat`，保持向后兼容；
    - `minor`（`X.Y.0`）：无跨机协议/同步格式破坏性变更时保持兼容窗口；存在不兼容协议或同步 schema 变更时，通过 `python3 scripts/version.py bump minor --min-peer X.Y.0 --min-node X.Y.0` 或 `--raise-compat` 显式抬升；
    - `major`（`X.0.0`）：破坏性大版本默认随发版抬升 `compat`；
    - CI 的 `make version-check` 强制校验三项下限均 `<= version` 且与 `internal/protocol/protocol.go` 零漂移。
- **Apple 适配规则**：App Store / TestFlight 不允许 `CFBundleShortVersionString` / `MARKETING_VERSION` 携带 `-rc.1` 等预发布后缀，因此 [`scripts/version.py`](../../scripts/version.py) 会自动将 `<base>`（`X.Y.Z`）写入 `MARKETING_VERSION` 与 `CFBundleShortVersionString`，并通过递增 `CURRENT_PROJECT_VERSION`（`build`）区分同一版本的不同构建包。

## 2. 单一真源同步目标

执行 `python3 scripts/version.py sync`（或 `make version-sync`）会自动同步以下文件，禁止手动分散修改：

| 目标文件 | 同步字段 | 来源字段 |
|---|---|---|
| [`internal/protocol/protocol.go`](../../internal/protocol/protocol.go) | `AppVersion`、`MinPeerVersion`、`MinNodeVersion`、`MinClientVersion` | `version` / `compat.*` |
| [`web/package.json`](../../web/package.json) & [`web/package-lock.json`](../../web/package-lock.json) | `version` | `version` |
| [`apps/apple/Config/Version.xcconfig`](../../apps/apple/Config/Version.xcconfig) | `MARKETING_VERSION` / `CURRENT_PROJECT_VERSION` | `base` / `build` |
| [`apps/android/version.properties`](../../apps/android/version.properties) | `VERSION_NAME` / `VERSION_CODE` | `version` / `build` |
| [`build/darwin/Info.plist`](../../build/darwin/Info.plist) | `CFBundleShortVersionString` / `CFBundleVersion` | `base` / `build` |

> [`apps/apple/Pebble.xcodeproj/project.pbxproj`](../../apps/apple/Pebble.xcodeproj/project.pbxproj) 已移除各 target 的硬编码版本覆盖，统一继承 `Config/Signing.xcconfig` 引入的 `Config/Version.xcconfig`。`make version-check` 会自动校验是否出现漂移或残留硬编码。

## 3. 日常版本命令

```bash
# 查看当前版本与构建号
make version
python3 scripts/version.py show --json

# 校验所有端版本是否与 version.json 一致（CI 必检）
make version-check

# 仅同步 version.json 到各端文件
make version-sync

# 根据 Conventional Commits 预览下一次应升的版本号与自动发版进度（不修改文件）
make version-plan
python3 scripts/version.py plan --auto-release-threshold 30 --json

# 本地开发单调递增版本号（默认 patch，同步全端 version 文件；可选 BUMP=minor 或 BUMP_ARGS="--raise-compat"）
make bump
make bump BUMP=minor BUMP_ARGS="--raise-compat"

# 预览手动升级结果与 Changelog（不修改文件）
./scripts/release/prepare.sh minor --dry-run
```

## 4. 自动发版规则与流程（单调本地 Bump + 阈值自动发版 + 滚动 Release PR + Draft-First）

### 4.0 本地开发与 Agent 合入 `main` 的单调版本号递增

参考 Magpie 的全自动单调发版思路，Pebble 支持**本地开发/Agent 合入 `main` 即可递增版本号**：

- 每次有功能或修复合入 `main` 且需要更新本机/局域网同构节点（如 MacBook Pro → Mac mini）时，执行 `make bump`（默认递增 `patch` 与 `build`，也可 `make bump BUMP=minor`）：
  - 同一架构节点会自动识别 `IsNewer` 并通过节点网络 `/api/update/self-bundle` 拉取副本完成自更新；
  - 异构节点（如 Linux Acer 面对未发布到 GitHub 的本地 macOS `patch` 版本）在自动回退 GitHub 遇到 `asset_not_found` 时会静默跳过并按版本熔断，不报红错，等正式发布 GitHub Release 后再自动追平；
  - 后续由 CI 自动发版或人工发版时，`version.py plan` 会检测到 `version.json` 已经高于上一个 `v*` tag，自动返回 `bump: "current"`（`reason: "already_bumped"`），**绝不二次递增版本号**。

### 4.1 阈值自动发版与滚动 Release PR 流程

日常向 `main` 推送时，[`.github/workflows/release-pr.yml`](../../.github/workflows/release-pr.yml) 会根据上次 `v*` tag 至 `HEAD` 的 Conventional Commits 计算最高升级级别（若 `version.json` 已在本地单调递增，则沿用当前版本不重复跳号）与**累计可发布提交数**（`releasableCount = breaking + feat + fix`，含 `perf` / `revert`；不含 `docs`/`chore`/`refactor`/`test`/`ci`/`build`/`[skip release]` 与本地版本 bump 提交）：

| 提交类型 / 标记 | `0.x.y` 早期阶段 | `1.0.0+` 稳定期 | 计入自动发版次数 | 说明 |
|---|---|---|---|---|
| `feat!:` / `fix!:` / `BREAKING CHANGE:` | **Minor**（不自动跳 `1.0.0`） | **Major** | **是** | `1.0.0` 仅由人工决定发版 |
| `feat:` / `feat(scope):` | **Minor** | **Minor** | **是** | 新功能、UI 变更、对外能力 |
| `fix:` / `perf:` / `revert:` | **Patch** | **Patch** | **是** | 缺陷修复、性能优化、回滚 |
| `docs:` / `chore:` / `refactor:` / `style:` / `test:` / `ci:` / `build:` | **不触发** | **不触发** | **否** | 静默跳过，不计入自动发版次数 |
| 提交含 `[skip release]` / `[no-release]` | **跳过该提交** | **跳过该提交** | **否** | 显式排除触发发版与计数 |

- **达阈值自动发版（默认 `30` 次）**：
  - 当 `releasableCount >= AUTO_RELEASE_THRESHOLD`（默认 `30`，可在 GitHub 仓库 `Settings → Secrets and variables → Actions → Variables` 新建 `AUTO_RELEASE_THRESHOLD` 覆盖；设为 `0` 可关闭自动发版、仅保留人工合并 Release PR）时，工作流自动在 `main` 上同步版本号与 `CHANGELOG.md`、提交 `chore(release): vX.Y.Z`、先推送 `main` 再推送附注 tag `vX.Y.Z`（若检测到并发推送则让位给队列中最新 run，绝不推孤儿 tag；若受分支保护拒绝直推则自动回退到 Release PR），自动关闭旧的 `release-pr/main` PR，并直接通过 `workflow_call` 调用 [`.github/workflows/release.yml`](../../.github/workflows/release.yml) 完成全端签名打包、GitHub Release 发布与 `update-manifest` 更新。
- **未达阈值维护滚动 Release PR（支持提前手动合并）**：
  - 当 `releasableCount < AUTO_RELEASE_THRESHOLD` 时，工作流维护唯一滚动 PR（分支 `release-pr/main`，标题 `chore(release): vX.Y.Z`），在 PR 描述中展示当前累计进度（如 `6 / 30 releasable commits`）；如需提前发版，直接合并该 PR（或在 GitHub Actions 手动运行 `Auto Release` 并勾选 `auto_release: true`）即可立即打 tag 并触发全端发布。
- **前置仓库开关（一次性配置）**：需在 GitHub 仓库 `Settings → Actions → General → Workflow permissions` 勾选 **Allow GitHub Actions to create and approve pull requests**，否则工作流无法在未达阈值时创建 Release PR。
- **日常开发构建识别**：Go 后端通过 `-ldflags` 注入 `BuildCommit`（暴露于 `ServerInfo.commit`），Apple / Android 客户端在「设置 → 关于」中展示应用版本号、构建号与短 Commit SHA（例如 `0.2.0 (2 · 0c8a702c)`），Web 端同步展示客户端版本与含短 Commit SHA 的服务端版本，无需为了区分本地真机包而频繁切正式版。

### 4.2 手动在 `main` 分支准备发布提交与 Tag（兜底 / 指定版本）

在工作区干净的 `main` 分支运行：

```bash
# 常规版本发布（patch / minor / major / current）
make release-prepare BUMP=minor
make release-prepare BUMP=current   # 已通过 make bump 提前递增时直接按当前版本打 tag

# 同步抬升互联兼容下限（排除旧版本节点/对端/客户端）
make release-prepare BUMP=minor RELEASE_ARGS="--raise-compat"

# 预发布通道（默认基于下一个 minor 生成 X.Y.0-rc.1；可通过 RELEASE_ARGS="--base patch" 覆盖）
make release-prepare BUMP=rc

# 同一渠道递增预发布序号（rc.1 -> rc.2）或升级通道（alpha -> beta -> rc）
make release-prepare BUMP=rc
make release-prepare BUMP=patch   # 从 0.2.0-rc.2 毕业为正式版 0.2.0

# 仅递增 build 号（例如热修复重传商店）
make release-prepare BUMP=build
```

`prepare.sh` 会自动完成：工作区洁净检查 → `version.py check` → 更新 `version.json` 与所有目标文件（支持 `--raise-compat` / `--min-peer` / `--min-node` / `--min-client`）→ 基于 Conventional Commits 更新 `CHANGELOG.md` → 创建 `chore(release): vX.Y.Z` 提交 → 创建附注 tag `vX.Y.Z`。

确认无误后推送分支与 tag，即可触发 `.github/workflows/release.yml` 自动构建并发布 GitHub Release，同时将静态更新清单 `update.json` 推送到独立 orphan 分支 `update-manifest`（供客户端免 API 限流检查更新；在 GitHub UI 中将草稿发布、编辑或删除 Release 时也会由 `.github/workflows/update-manifest.yml` 自动同步）：

- **Latest 保护守卫**：`.github/workflows/release.yml` 与 `scripts/release/publish-local.sh` 均内置 Magpie 同款 `Latest` 守卫——仅当目标版本为正式版且高于所有已发布正式版时才标记为 GitHub `Latest`，重跑旧 tag 不会抢占最新标签。
- **CI 幂等性**：若某 tag 已由本地 `publish-local.sh` 以 Draft-First 模式上传全部产物与 `SHA256SUMS.txt` 并正式发布，tag 推送触发的 `release.yml` 会检测到 `already_published=true` 并优雅跳过，避免重复构建或覆盖签名产物。

```bash
git push origin main v0.2.0
```

### 4.3 发版产物矩阵

| 产物 | 生成入口 | 说明 |
|---|---|---|
| `pebble_<ver>_linux_amd64.tar.gz`<br>`pebble_<ver>_linux_arm64.tar.gz`<br>`pebble_<ver>_darwin_arm64.tar.gz`<br>`pebble_<ver>_darwin_amd64.tar.gz`<br>`pebble_<ver>_windows_amd64.zip`<br>`pebble_<ver>_windows_arm64.zip` | `make release-cli` | 独立 `pebble` CLI / Server（内嵌 Web UI，支持 `pebble version [--json]`） |
| `Pebble_<ver>_macos_<arch>.dmg`<br>`Pebble_<ver>_macos_<arch>.zip` | `make release-macos` | macOS 原生 `Pebble.app`（内置 `pebble` sidecar、`agent-desktop`、`agent-browser`） |
| `Pebble_<ver>_windows_desktop_amd64.zip`<br>`Pebble_<ver>_windows_desktop_arm64.zip` | `make release-windows` | Windows 桌面端 `Pebble.exe`（Wails v3，`-H=windowsgui` 无黑框，含系统托盘与内嵌 Web UI；使用 `_windows_desktop_` 避免与 `pebble_<ver>_windows_*.zip` CLI 压缩包在 GitHub Releases 大小写不敏感命名空间冲突） |
| `Pebble_<ver>_android.apk` | `make release-android` | Android Release APK（含 `libbothub.so` 隧道库与单测门禁） |
| `SHA256SUMS.txt` | `make release-checksums` | 全量发布产物 SHA-256 校验清单 |
| `Pebble_<ver>_ios_unsigned.ipa` | `make release-ios-ipa` | iOS / iPadOS 无签名 Release IPA（随 GitHub Releases 附带，供 AltStore / SideStore / TrollStore 等侧载使用） |
| `Pebble-iOS-<ver>.xcarchive` | `make release-ios` | 签名版 Xcode Archive / TestFlight 分发（CI 在配置 ASC Secrets 且非草稿发版时自动同步上传 TestFlight） |

### 4.4 本地兜底发布（Draft-First）& iOS TestFlight

- **本地打包并直接通过 `gh` 发布 GitHub Release**（内置 Draft-First：先以草稿上传全量产物与 `SHA256SUMS.txt`，再原子切换为正式版并应用 `Latest` 守卫与推送 `update-manifest`）：
  ```bash
  make release-cli
  make release-macos
  make release-windows
  make release-android
  ./scripts/release/publish-local.sh            # 正式发布（可加 --draft 仅发草稿，或 --target <ref> 指定目标引用）
  ```
- **iOS / iPadOS 本地 Archive / 上传 TestFlight**（需先配置 `apps/apple/Config/Signing.local.xcconfig`）：
  ```bash
  make release-ios                      # 仅生成 .xcarchive
  ./scripts/release/archive-ios.sh --export   # 导出 App Store / TestFlight IPA
  ./scripts/release/archive-ios.sh --upload   # 直接上传 App Store Connect
  ```

## 5. GitHub Secrets 与 Variables 配置

非草稿（正式）GitHub Release 强制要求完成 macOS Developer ID 签名公证与 Android Release 签名（拒绝静默降级为未签名包）；仅在手动触发 `workflow_dispatch` 且同时勾选 `draft=true` 与 `allow_unsigned=true` 时允许回退为 ad-hoc / debug 签名：

| 名称 | 类型 | 用途 |
|---|---|---|
| `AUTO_RELEASE_THRESHOLD` | Repository Variable（可选，默认 `30`） | 距上次 `v*` tag 累计多少次可发布提交后自动发布 GitHub Release；设为 `0` 可关闭自动发版、仅保留 Release PR |
| `APPLE_DEVELOPER_ID_CERT_P12` | Secret | Base64 编码的 `Developer ID Application` `.p12` 证书 |
| `APPLE_DEVELOPER_ID_CERT_PASSWORD` | Secret | `.p12` 证书导出密码 |
| `APPLE_NOTARY_KEY_BASE64` / `APPLE_NOTARY_KEY_ID` / `APPLE_NOTARY_ISSUER_ID` | Secret | App Store Connect API Key（推荐用于 macOS 公证） |
| `APPLE_NOTARY_APPLE_ID` / `APPLE_NOTARY_TEAM_ID` / `APPLE_NOTARY_PASSWORD` | Secret | Apple ID App 专用密码方式公证（备选） |
| `ANDROID_KEYSTORE_BASE64` | Secret | Base64 编码的 Android Release `.jks` / `.keystore` |
| `ANDROID_KEYSTORE_PASSWORD` / `ANDROID_KEY_ALIAS` / `ANDROID_KEY_PASSWORD` | Secret | Android Keystore 密码与密钥别名 |
| `APPLE_TEAM_ID` / `APPLE_IOS_BUNDLE_ID` | Repository Variable（可选） | 覆盖 iOS TestFlight 上传默认的 Apple Developer Team ID 与正式 Bundle ID |
| `APPLE_ASC_KEY_BASE64` / `APPLE_ASC_KEY_ID` / `APPLE_ASC_ISSUER_ID` | Secret（可选） | iOS TestFlight 上传专用 App Store Connect API Key（未单独配置时自动复用 `APPLE_NOTARY_KEY_*`；均未配置时自动跳过 TestFlight，仍发布无签名 IPA） |
