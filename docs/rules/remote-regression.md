# 真实远端模型回归手册（按需触发）

> **触发定位**：本流程为**按需执行（Opt-in）**的真实端到端回归，**不纳入**日常 `make test` 或轻量提交门禁。适合在以下时机执行：
> - 本机或远端主机（如 Mac mini）完成 App / 服务端更新后；
> - 改动涉及隧道（Tailcat / Tailscale）、远端连接/鉴权、Deep Link、SSE 实时流、聊天输入框、模型选择或 Harness 调度链路时；
> - 发版前冒烟验证。

## 1. 工作流概览

编排入口为 [`scripts/e2e/remote_regression.py`](../../scripts/e2e/remote_regression.py)（纯 Python 标准库，零额外依赖），执行顺序：

1. **按需更新本机与远端**：
   - `--build`：重新构建受影响端（Web / macOS / Android）；
   - `--update-remote --remote-ssh <host>`：将本机已正式签名的 `bin/Pebble.app` 原子同步至远端 `/Applications/Pebble.app`（**保留原签名与 TCC 权限，不在无证书的远端重新 ad-hoc 签名**）并平滑重启，等待 `/healthz` 与 Tailcat 就绪。
2. **远端前置校验（Fail-Fast）**：核对远端版本、协议号、目标 `harness` 已安装且目标 `model` 可用。
3. **临时隔离 Bot**：通过 `POST /api/bots?validate=1` 在远端创建带 `e2e-reg-` 前缀、`privateSessions=true`、`permissionMode=auto` 的临时 Bot，绝不触碰生产 Bot。
4. **真实客户端直连并执行任务**：
   - **macOS**：以临时 `PEBBLE_DATA_DIR` + `PEBBLE_E2E_SKIP_UNBOX=1` + `PEBBLE_E2E_BOT_ID` 隔离拉起新包，**不覆盖本机日常 `~/Library/Application Support/pebble/desktop.json`**，通过 `agent-desktop` 驱动真实输入框发送任务；
   - **iOS / iPadOS**：优先复用标准机型（`iPhone Air` / `iPad Pro 11-inch (M5)`），被并发占用时可临时新开同平台备用机型；本任务新开的模拟器用完必须关闭（T3 `device_close(shutdown=true)`），空闲每平台最多 1 台常驻；通过组合 Deep Link `pebble://connect?link=<encoded>&bot=<id>` 直连远端并自动进入临时 Bot，使用 `agent-device` 驱动发送；
   - **Android**：`adb install -r` 安装最新 Release APK，通过 `ACTION_VIEW` 打开组合 Deep Link，用 `uiautomator` + `testTag` 定位并驱动发送；
   - **Web**：经 `pebble connect` 真实 Tailcat 代理打开 `/?bot=<id>`，`/api/login` 登录，使用 `agent-browser` 驱动发送。
5. **双源校验与自动清理**：
   - 同时断言远端 `/api/bots/{id}/messages`（`role=assistant` 含唯一确定性口令、无错误消息、`harness`/`model` 匹配、耗时 > 0）与客户端实时 UI 渲染并留存截图；
   - `finally` 阶段强制删除 `e2e-reg-*` 临时 Bot、回收临时数据目录与隧道代理，输出脱敏后的 `report.json` 与 `report.md`（含分阶段耗时表）。

## 2. 快速用法

可选将常用参数保存在本机未入库文件 `~/.config/pebble/e2e.env`：

```bash
PEBBLE_E2E_REMOTE_SSH="mac-mini"
PEBBLE_E2E_HARNESS="opencode"
PEBBLE_E2E_MODEL="magpie/acer/auto/hy4flash-free"
```

### 任务预设（`--task`）

| 预设 | 说明 | 覆盖能力 |
|---|---|---|
| `desktop`（默认） | 打开 Mac 计算器、`agent-desktop` 点击屏幕按钮计算并截屏、关闭计算器、`send_message` 回传口令与截图 | 模型推理 + 工具调用 + 远端 Accessibility 与 Screen Recording TCC + 图片气泡渲染 |
| `screen` | 打开 Mac 计算器、真实截屏回传并关闭（不依赖 Accessibility 按钮点击） | 模型推理 + 工具调用 + Screen Recording TCC + 图片气泡渲染 |
| `tool` | 写入并读取临时工作区探针文件后经 `send_message` 回传 | 模型推理 + 文件/工作区工具调用（不碰桌面窗口） |
| `smoke` | 轻量单轮确定性计算后经 `send_message` 回传 | 模型通路 + MCP `send_message` + SSE 渲染 |

### 常用命令

```bash
# 快速冒烟（仅 macOS + Web，不重编，使用真工具 + 屏幕截屏）
make e2e-remote E2E_ARGS="--remote-ssh mac-mini --platforms macos,web --harness opencode --model magpie/acer/auto/hy4flash-free --task screen"

# 更新远端 Mac mini 后，执行默认 desktop（含辅助功能点击屏幕）回归
make e2e-remote E2E_ARGS="--update-remote --remote-ssh mac-mini --platforms macos,web --harness opencode --model magpie/acer/auto/hy4flash-free --task desktop"

# 同时测试 App 内 ChatSettingsSheet 切换模型 UI
python3 scripts/e2e/remote_regression.py \
  --remote-ssh mac-mini \
  --platforms macos \
  --harness opencode \
  --model magpie/acer/auto/hy4flash-free \
  --ui-switch-model \
  --task desktop
```

## 3. 实测耗时与分层触发建议

基于 MacBook Pro（本地）→ Mac mini（远端 Tailcat）使用 `opencode` / `magpie/acer/auto/hy4flash-free` 执行 `--task screen` 的实测数据：

| 档位 | 典型命令 / 范围 | 实测耗时 | 适用时机 |
|---|---|---:|---|
| 轻量双端验证（不重编） | `--platforms macos,web --task screen` | ~1.5–2 min | 验证远端连接、模型调用或单端修复 |
| 更新远端 + 双端验证 | 增量 `make web && make app` + `--update-remote --platforms macos,web` | ~3 min | 合并重要改动并更新 Mac mini 后 |
| 全量 5 端回归（不重编） | `--platforms macos,web,android,ios,ipad --task screen` | ~3.5–5.2 min | 协议 / 隧道 / Deep Link / 跨端聊天大改动 |
| 全量冷编译 5 端 + 发版 + 5 端回归 | 含 iOS/Android 重编 + 远端部署 + 5 端验证 | ~8–9 min | 正式发版前或跨端大重构合入前 |

> 说明：远端运行 `--task desktop`（通过 `agent-desktop` 点击屏幕按钮）前，需先在远端 Mac 的「系统设置 → 隐私与安全性 → 辅助功能」中勾选 `Pebble`；若仅开启了屏幕录制权限，请先使用 `--task screen`。

## 4. 安全与防污染边界

- 所有 `#token=...` 与 `Bearer ...` 在日志、`report.json`、`report.md` 中自动脱敏为 `***`，绝不写入仓库目录；
- 删除 Bot 前严格校验 `e2e-reg-` 前缀白名单；
- 报告与截图默认输出到系统临时目录或调用方指定的 Artifact 目录，严禁写入 Git 工作区。
- 若回归链路使用了 Tailscale（`100.64.0.0/10`、`*.ts.net`、Tailscale IP/Serve/Funnel），必须同步补跑一次非 Tailscale 对照路径（`lan_direct` 或 `pebble_mesh` / `tailcat://`），并在报告中分开标注两类结果；若远端无非 Tailscale 可用路径，必须在报告中显式输出 `non_tailscale: unavailable (reason)`。
