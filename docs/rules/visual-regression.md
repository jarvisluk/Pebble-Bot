# UI 改动截图报告与多端视觉回归手册

> **触发条件**：**仅当改动涉及 `web/` 或原生客户端（`apps/apple` / `apps/android`）的 UI、布局、样式、主题、导航、弹窗或可见交互，或涉及 Wails 桌面壳时，按受影响端与改动范围执行。**
>
> **免除范围**：纯后端、协议、构建脚本、性能优化、纯文档改动，以及零布局/样式/交互变动的单端底层改动，**一律不做视觉回归，也不生成截图报告**。

## 1. 总原则：只截改动部分，先单端定稿、再并行扫全端

发生 UI 改动时，在**隔离测试环境**下基于当前最新构建产物，**仅对本次改动直接涉及的页面、组件状态及受影响的主题/视口做实机截图**，优先合成为**拼图或改前/改后对比图**（避免零散多图刷屏），批量自审修复缺陷后，向用户交付一份图文画廊报告 Artifact（并在回复中仅内嵌精简后的拼图）。

- **改前基线 + 改后对比拼图（修改现有界面推荐）**：修改已有页面、组件、样式或布局时，优先在改代码前先截取受影响页面的基线（`--out <Artifact>/scratch/before` 或手工留存 `before_*.png`），改完后以 `--baseline <Artifact>/scratch/before` 运行回归或用 [`scripts/regression_collage.py`](../../scripts/regression_collage.py) `compare` 拼成左右并排的 **改前 Before | 改后 After** 对比图（附像素变化率标注），一眼核对真实变化与副作用。
- **默认去重拼图，最小化视觉 Token 消耗**：多张截图（深/浅双色、宽/窄屏、多路由或多端）统一经 `ui-regress.sh`（默认开启拼图）或 `regression_collage.py` 合成紧凑拼图（默认贴合模型分辨率甜点、零重复归属：每张原图只进 1 张拼图，总数 ≤6 时合为 1 张总览拼图；有基线时默认只出 `Before | After` 对比板，可加 `--only-changed` 跳过 0% 无变化页），通常可减少 **65%–85%** 的图片 Token 与工具调用上下文消耗。原始单图保留在 `<Artifact>/scratch/` 并收进画廊文末折叠索引，仅在只有 1 张独立截图时直接展示原图。

- **先单端定稿、再一次性扫全端**：多端 UI 迭代时，先在单一最快端（如 Web + `PEBBLE_WEB_DIST_DIR`，或 macOS `make app-ui`）把布局与样式一次调稳，再用 [`scripts/ui-regress.sh`](../../scripts/ui-regress.sh) 对所有受影响端一次性并行收口截屏（Web / macOS / iOS / iPadOS / Android 并行执行），避免每修一个小像素就重跑全端编译与截屏。
- **按改动范围裁剪**：单页、单组件或局部交互改动，只需截取该页面及对应的关键状态（如展开/收起、弹窗、浅/深色或受影响的宽/窄屏边界），**不要顺手截取未改动页面**。
- **何时扩大范围**：仅当改动影响全局主题 Token、通用字号体系、顶层导航壳层或公共表单/列表原语，或用户明确要求全量回归时，才按受影响面扩展到代表性页面或完整清单。
- **隔离运行前提**：优先使用 [`scripts/regression-sandbox.sh`](../../scripts/regression-sandbox.sh)（预设 `chat | settings | stage | full`，并支持 `--fixture <json>` 与 `--seed-script <script>` 扩展夹具）在临时目录以 `127.0.0.1` 随机空闲端口拉起隔离服务（严禁占用 `3789`），自动写入代表性 Bot、内联图片消息、Sub-bot 任务（`tsk_regress_parser`）、Ripple 协作板（`rpl_regress_1`）、Markdown 表格/代码块、错误胶囊、折叠 `agent_reply`、上下文轮转统计、记忆条目与工作区文件，确保被核对区域有真实内容。

## 2. 按改动匹配的页面核对参考

无需每次全覆盖；按本次改动命中的模块，从下方挑选对应项截屏与核对（浅/深色、宽/窄屏均按改动是否涉及来覆盖）：

1. **引导 / 连接页**：启动门禁、连接配置与配对入口。
2. **主列表与主对话页**：宽屏多栏或手机窄屏列表/对话页，核对气泡、Markdown、选中胶囊与底栏输入框。
3. **Bot 详情 / Inspector 面板**：展开 `Appearance`、`Technical Details` 等相关 `DisclosureGroup`，核对 `320pt` 最窄 Inspector 容器边界。
4. **新建 Bot 表单 Sheet 与主要弹窗**：核对表单原语、选择器与按钮布局，以及 `375pt` 手机窄屏边界。
5. **工作台 Stage（文件浏览器 + 文件预览 + 远程桌面）**：按改动覆盖对应子视图（文件列表、Markdown/代码预览或远程桌面），含展开/收起左侧聊天栏与左上角返回对话态。
6. **设置页各主要分页与退出恢复态**：覆盖改动涉及的设置分页；若改动涉及设置导航、顶栏或侧栏，再补截**退出设置页后的主界面**，核对侧栏宽度保持、工具栏无异常折叠或多余标题残留。
7. **设备管理 / 配对页**：改动涉及设备管理或扫码/手动配对时覆盖。

## 3. 并行回归编排、统一路由与各端驱动方法

### 一键并行编排与统一路由约定

多端回归优先通过 [`scripts/ui-regress.sh`](../../scripts/ui-regress.sh)（或 `make regress-ui`）并行驱动所选端并自动输出符合 §4 规范的画廊报告：

```bash
./scripts/ui-regress.sh --auto-sandbox \
  --out <Artifact>/scratch \
  --gallery <Artifact>/ui_regression_gallery.md \
  --targets web,macos,ios,ipad,android \
  --routes bot/assistant,settings/general \
  --themes dark,light --lang zh-CN
```

常用扩展选项：
- `--lang <csv>`：支持单语（默认 `zh-CN`）或双语并发回归（如 `--lang zh-CN,en`），自动在多语言输出文件名附加语言后缀防止覆盖。
- `--win-app`：在 Web 目标上启用 Windows Wails 桌面壳模拟（注入 `html.win-app` 并覆盖 `1100×760`、`821×640`、`680×520` 桌面最小宽断点），无需启动 Windows VM 即可验证标题栏控制按钮安全区与布局对齐。
- `--baseline <dir-or-meta>`：传入改前基线输出目录（`ui-regress.sh` 每次均会在 `--out` 下持久化 `run_meta.json`，可直接作为基线；也支持普通散图目录按文件名自动配对）或 `run_meta.json` 路径，自动生成左 `Before` 右 `After` 前后对比拼图与像素变化率摘要表（默认不再重复生成独立跨端图以省 Token）。
- `--only-changed`：与 `--baseline` 配合使用时，仅将存在像素/尺寸变化或新增/缺失的组渲染进对比拼图，`0.00%` 无变化项只保留在文字摘要表，进一步节省图片 Token。
- `--with-cross`：与 `--baseline` 配合使用时，额外输出独立的跨端并排拼图。
- `--diff-panel`：与 `--baseline` 配合使用时，额外增加第 3 栏像素差异高亮图（默认简洁 2 栏 `Before | After`）。
- `--collage-bg <auto|dark|light>`：拼图画布背景主题（默认 `auto`，按图片平均亮度自动选择中性深/浅底板）。
- `--no-collage`：禁用自动拼图，回退为在画廊中逐张嵌入原始单图。
- `--build`：运行前仅对本次 `--targets` 指定的端执行增量构建与安装（`web` 自动执行 `make web` 并默认设 `--web-dir=internal/web/dist`；`macos` 执行 `make app-ui`；`ios`/`ipad` 执行 `make ios-sim` 并向已启动模拟器 `simctl install`；`android` 执行 `make android-fast` 并向在线设备 `adb install -r`），同时在 `run_meta.json` 与报告元数据中记录当前 git commit 及产物 mtime。
- `--fixture <json>` / `--seed-script <script>`：启用 `--auto-sandbox` 时透传给 `scripts/regression-sandbox.sh start`，用于声明式追加测试数据或在沙盒就绪后运行自定义初始化脚本。
- `--after-route <script>`：每条路由导航稳定后、截屏前调用的钩子脚本，通过环境变量传入 `PEBBLE_REGRESS_TARGET`、`PEBBLE_REGRESS_ROUTE`、`PEBBLE_REGRESS_THEME`、`PEBBLE_REGRESS_URL`、`PEBBLE_REGRESS_TOKEN`、`PEBBLE_REGRESS_BROWSER_SESSION`（Web）、`PEBBLE_REGRESS_DEVICE_BIN`（使用 `agent-device` 时）。
- `--ios-agent-device <bin>` / `--ipad-agent-device <bin>` / `--android-agent-device <bin>`（对应环境变量 `PEBBLE_IOS_AGENT_DEVICE` / `PEBBLE_IPAD_AGENT_DEVICE` / `PEBBLE_ANDROID_AGENT_DEVICE`）：可选移动端设备驱动（兼容 T3 Code `agent-device`）；省略时自动回退至 `xcrun simctl` 与 `adb`。

#### 改前 / 改后对比工作流与独立拼图工具

1. **自动化双步对比（推荐）**：
   ```bash
   # 1) 改代码前截取基线（自动产出 run_meta.json）
   ./scripts/ui-regress.sh --auto-sandbox \
     --out <Artifact>/scratch/before \
     --targets web,macos,ipad --routes bot/assistant --themes dark,light

   # 2) 改代码并增量构建后，直接与基线生成前后对比拼图与画廊
   ./scripts/ui-regress.sh --auto-sandbox --build \
     --baseline <Artifact>/scratch/before \
     --out <Artifact>/scratch/after \
     --gallery <Artifact>/ui_regression_gallery.md \
     --targets web,macos,ipad --routes bot/assistant --themes dark,light
   ```
2. **手工 / 局部截屏直接拼图**（[`scripts/regression_collage.py`](../../scripts/regression_collage.py) 或 `make regress-collage`）：
   ```bash
   # 单对或批量改前/改后左右对比（支持 --diff-panel 附加差异高亮栏）
   python3 scripts/regression_collage.py compare \
     --pair "macOS · 对话页（深色）=before_mac_dark.png|after_mac_dark.png" \
     --pair "macOS · 对话页（浅色）=before_mac_light.png|after_mac_light.png" \
     --out <Artifact>/scratch/compare_chat.png

   # 按目录自动配对（支持 run_meta.json 或同名/去 before_ after_ 前缀的 PNG）
   python3 scripts/regression_collage.py compare \
     --before-dir <Artifact>/scratch/before \
     --after-dir <Artifact>/scratch/after \
     --out-dir <Artifact>/scratch/collages

   # 多图网格拼图（如 Web 宽/窄屏 × 深/浅色，或多端同页并排）
   python3 scripts/regression_collage.py grid \
     --title "Web · 设置页（宽窄屏 × 深浅色）" \
     --out <Artifact>/scratch/web_settings_grid.png \
     "宽屏 · 深色=web_wide_dark.png" "宽屏 · 浅色=web_wide_light.png" \
     "窄屏 · 深色=web_narrow_dark.png" "窄屏 · 浅色=web_narrow_light.png"
   ```

各端共享统一回归路由词表（均支持可选 `theme=dark|light|system` 与 `lang=zh-CN|en|system` 参数）：

- **原生端 Deep Link（macOS / iOS / iPadOS / Android）**：
  - `pebble://connect?link=<url>[&token=<tok>][&ephemeral=1]`（回归 runner 默认附带 `ephemeral=1`，仅在内存中切换连接，**不覆盖**本地持久化的真实 Hub 配对与凭证）
  - `pebble://bot/<botId>[?panel=chat|detail|info|files|stage&kind=task|ripple|file|files|desktop|new&taskId=<id>&rippleId=<id>&path=<relpath>&scroll=top|bottom&theme=...&lang=...]`（`panel=stage` 支持直达指定子标签，且 `taskId` / `rippleId` / `path` 存在时自动推断对应 `kind`）
  - `pebble://settings[/<tab>][?sub=<subtab>&theme=...&lang=...]`（`tab`：`general|system|models|quota|context|memory|bots|projects|routines|vault|remote|desktop`）
  - `pebble://close-settings`、`pebble://create-bot`、`pebble://desktop[?target=local&bot=<botId>]`、`pebble://appearance?theme=...&lang=...`
- **Web 端 Hash 路由**：
  - `#/<route>[?theme=dark|light&lang=zh-CN|en]`，支持与原生端一致的 Stage 子标签与滚动参数（如 `#/bot/assistant?panel=stage&kind=task&taskId=tsk_regress_parser`、`#/bot/assistant?panel=stage&kind=ripple&rippleId=rpl_regress_1`、`#/bot/assistant?panel=stage&kind=file&path=README.md&scroll=top`、`#/settings/context?theme=light`、`#/create-bot`、`#/chat`）。
  - **安全约束**：Web 鉴权一律走 `POST /api/login` 设置 Cookie，**严禁将 token 放入 URL 或 Hash**。

### Web 端（仅 `web/` UI 改动）

- 日常快速迭代可执行 `make web`（产出 `internal/web/dist`），启动隔离服务时设 `PEBBLE_WEB_DIST_DIR=internal/web/dist`（或 `--web-dir=internal/web/dist` / `--build`）直接读盘提供静态资源，免重编 Go；最终交付前仍执行 `make web && make build` 将产物编入二进制。
- **零依赖 DOM 几何与 Windows 布局审计（`make check-web-layout`）**：直接运行 `node scripts/web-layout-audit.mjs`（无需启动后端守护进程），在无头 Edge/Chrome 中遍历 `web` 与 `win-app` 双壳层、`zh-CN` / `en` 双语（支持 `--pseudo` 伪本地化膨胀压测）、`1100×760 / 960×720 / 821×640 / 680×520 / 390×844` 多视口及核心路由，模拟 Windows 17px 经典滚动条与 `Microsoft YaHei` 字体度量，自动断言零水平溢出、按钮/胶囊零纵向裁切、`.win-caption-controls` 与顶栏元素零重叠及相邻弹性子项零重叠；失败时自动输出截屏与 JSON 报告至 `/tmp/web-layout-audit-failures/`。跨端图标改动同步运行 `make check-icons`。
- 使用无头浏览器 `agent-browser` 配合独立 `AGENT_BROWSER_SESSION`，通过 `POST /api/login` 登录并切换 `#/<route>`（内置异步稳定等待：检测 `document.readyState === 'complete'`、可见 `<img>` 加载完成且无 `.loading` 占位后再截屏），覆盖改动涉及页面的浅色/深色模式、双语（`--lang zh-CN,en`）、受影响的桌面宽屏（`1440×900`）与窄屏（`390×844` / `≤820`），涉及桌面顶栏/壳层时加测 `--win-app`。

### Wails 桌面壳回归（`cmd/bot-hub-desktop/` 及桌面壳交互改动）

- **触发条件**：仅当改动涉及 `cmd/bot-hub-desktop/`、`web/src/components/DesktopSetup.tsx`、`DragBar.tsx`、`macShell.ts`、`build/darwin/`，或 `desktop` / `app-wails` 构建链路时执行（默认 `make app` 构建原生 SwiftUI `PebbleMac`，不加载 `web/`）。
- **无头门禁**：先执行 `make verify-wails`（若存在 `scripts/verify-wails.sh` 将自动调用，运行 Wails 单测与临时构建检查）。
- **隔离 macOS 窗口回归步骤**：
  1. 使用临时数据目录隔离：`BOT_HUB_DATA_DIR=<tmp> PEBBLE_DATA_DIR=<tmp>`（严禁触碰真实数据与 `3789` 端口）；
  2. 隔离打包：`make web && make app-wails APP=<tmp>/Pebble-wails.app`（**严禁覆盖 `bin/Pebble.app`**）；
  3. 后台无焦点启动并截屏：`open -g -n <tmp>/Pebble-wails.app` 配合 `agent-desktop` 截取窗口（或 `./scripts/ui-regress.sh --targets wails --wails-app <tmp>/Pebble-wails.app ...`），重点核对 `/desktop-setup` 引导向导、`DragBar` 与 macOS 红绿灯安全区，以及系统托盘图标状态；
  4. 收尾时**仅终止该临时 Wails 进程**并删除 `<tmp>` 目录。
- **Windows & Linux 按需 Parallels VM 回归**：涉及 Windows/Linux 跨平台改动、Wails（WebView2 / GTK4+WebKitGTK）桌面壳或 `internal/desktop/` 跨平台捕获链路时，使用 [`scripts/parallels-regress.sh`](../../scripts/parallels-regress.sh)（`make regress-parallels`）按需唤醒宿主机 Parallels VM（默认 `Windows 11` 与 `Pebble Linux`），在 VM 内隔离临时目录与随机端口实测单测、`pebble` 服务、桌面捕获（Windows `fallback-win32`、Linux 原生 X11 `fallback_linux.go` 与虚拟 `Xvfb` `virtual_linux.go`）及 Wails 窗口截屏，并在结束/异常时自动清理临时进程并将 VM 恢复原挂起状态（`suspended`）。

### macOS 原生端（`apps/apple` UI 改动）

- 本地 UI 迭代优先用 `make app-ui` 增量更新 `bin/Pebble.app`（首次或完整验证用 `make app-fast` / `make app`）。
- 以后台不抢焦点、不抢鼠标的方式启动隔离回归实例：`open -g -n -F bin/Pebble.app` 并传入隔离环境变量 `PEBBLE_REGRESSION_URL`（仅允许 loopback）、`PEBBLE_REGRESSION_TOKEN`、`PEBBLE_REGRESSION_THEME`、`PEBBLE_REGRESSION_LANG`、`PEBBLE_REGRESSION_ROUTE`、`PEBBLE_REGRESSION_CMD_FILE`、`PEBBLE_REGRESSION_ACK_FILE`（跳过 `host-daemon` / 引导页且不污染 `UserDefaults`）。
- 路由切换通过向 `PEBBLE_REGRESSION_CMD_FILE` 原子写入 `{"seq": N, "url": "pebble://..."}` 并等待 `PEBBLE_REGRESSION_ACK_FILE` 确认 `"seq": N` 完成（**严禁使用 `open -g -a` 投递路由**，避免触发或干扰宿主机常驻 `Pebble.app`）；使用 `agent-desktop list-windows` 与 `agent-desktop screenshot --window-id <id> <path>` 保存窗口截图（交互操作按需用 `agent-desktop snapshot -i --compact` + `click @ref`）。
- 改动涉及顶栏或窗口壳层时，目视核对标题栏与红绿灯内嵌区表现；收尾仅终止本次拉起的回归实例 PID，不误伤宿主机常驻 `Pebble.app`。

### iPhone & iPad 模拟器（`apps/apple` UI 改动）

- **标准测试机型与并发/常驻生命周期（允许多台并发，空闲每平台最多 1 台常驻）**：
  - 默认标准机型为 **`iPhone Air`** + **`iPad Pro 11-inch (M5)`**（各 1 台）；`scripts/regression_seed.py detect-sim` / `resolve-sim` 与 `scripts/ui-regress.sh` 默认按这两个标准机型优先匹配（可通过环境变量 `PEBBLE_IOS_SIM_NAME` / `PEBBLE_IPAD_SIM_NAME` 或 `--ios-udid` / `--ipad-udid` 覆盖）。
  - **允许多台模拟器同时在线**：`ui-regress.sh` 对 `ios` / `ipad` 目标按平台独立加锁（`${TMPDIR:-/tmp}/pebble-sim-<target>.lock`）并与其他端一起并行执行，不再限制全局仅 1 台模拟器在线。
  - **优先复用常驻，新开必关**：未开机时脚本会自动按需拉起标准机型，跑完自动 `xcrun simctl shutdown` 关闭本运行新拉起的模拟器（显式传 `--keep-sim` 才保留常驻）；若复用的是原本已开机的常驻机型则保持不变。
  - 直接使用 T3 `device_open` 的会话优先复用该平台空闲的标准机型；若标准机型被其他并发会话占用（返回 `DEVICE_IN_USE`），允许从 `device_list` 新开同平台的备用机型（如 `iPad Pro 13-inch (M5)` / `iPad Air 13-inch (M4)` / `iPhone 17`）完成测试。**收尾时必须把本会话新开的模拟器关闭**（`device_close(shutdown=true)`），绝不抢占或关闭其他并发会话正在使用的模拟器，确保空闲后每平台最多保留 1 台常驻（或全部关闭）。
- 使用 `make ios-sim` 增量编译模拟器包，配合 `xcrun simctl list devices booted`、`xcrun simctl install`、`xcrun simctl launch` 安装并启动最新 `Pebble.app`（或在 `ui-regress.sh` 中加 `--build` 自动完成；`simctl install` 仅对已开机设备生效，脚本会在按需开机后自动补装）。
- 通过 `pebble://connect?...&ephemeral=1` 临时连接沙盒（不覆盖真实配对）并直达目标改动页面/主题；默认经 `xcrun simctl openurl` 与 `xcrun simctl io <udid> screenshot` 驱动，也可通过 `--ios-agent-device` / `--ipad-agent-device` 切换至 `agent-device` 驱动。
- 若连有 `xcrun devicectl list devices` 可见的 iOS 真机，同步通过 `xcrun devicectl device install app` 覆盖验证（目标为新机 **`iPhone Air`** 与 **`Lu’s iPad`**，跳过已报废坏屏的旧 `iPhone 15 Pro` / `00008130-000C58C236F0001C`）。
- 涉及侧栏、表单、弹窗或顶栏改动时，执行 **macOS vs iPadOS 改动页同主题并排核对**（核对选中气泡圆角、左右边距对齐、顶栏/弹窗壳层一致）。

### Android 蓝叠与真机（`apps/android` UI 改动）

- 本地视觉/功能回归优先使用 **`make android-fast`**（`fastRelease` 变体：与正式 `release` 相同的 `ai.pebble.android` 包名与签名，可直接 `adb install -r` 覆盖安装，关闭 R8 与资源压缩、默认单 ABI `arm64-v8a`）；**仍严禁安装 `.debug` 变体或复用过期时间戳的旧 APK**。合入 `main` 分支与对外发包仍必须执行全量 `make android-native`（`:app:assembleRelease`）。
- 本机 Android SDK 路径为 `/opt/homebrew/share/android-commandlinetools`（`ANDROID_HOME`），通过 `adb devices`、`adb install -r`、`adb reverse tcp:<port> tcp:<port>`（收尾务必 `adb reverse --remove`）、`pebble://connect?...&ephemeral=1`（仅内存连接不覆写真实配对）、`adb shell am start -a android.intent.action.VIEW -d "pebble://..." ai.pebble.android/.MainActivity` 与 `adb exec-out screencap -p` 驱动蓝叠与已连调试真机；也可通过 `--android-agent-device` 切换至 `agent-device` 驱动。
- 按改动影响范围覆盖**蓝叠手机竖屏浮窗（`364×640 dp`）**与/或**蓝叠平板宽屏（`1280×676 dp`）**的对应浅色/深色模式，并检查系统状态栏、导航栏与安全区表现。

## 4. 拼图画廊报告格式与强制自审流程

### 产物存放与结构

1. 所有原始截图、拼图（`collages/`）与 `run_meta.json` 统一保存到当前会话的 Artifact 目录（如 `<Artifact Directory Path>/scratch/`），**严禁写入仓库目录**；并在 Artifact 目录创建面向用户的画廊报告（如 `ui_regression_gallery.md`）。
2. 报告顶部写明：隔离测试服务端口、对应端字号档位、交付形式（原图→拼图收敛数或前后对比变动汇总）、基线来源（如有）、本次改动覆盖的页面/状态范围及清理状态。
3. **默认展示拼图而非零散原图**（禁止使用 `carousel` 代码块，以免部分客户端不可见）：
   - **前后效果对比**（有 `--baseline` 或手工改前图时置顶）：展示像素变化率汇总表 + `Before | After` 并排对比拼图（每张最多 4 行自动分页，避免纵图过长）；
   - **跨端并排对比**（同路由同主题覆盖 ≥2 端，如 macOS vs iPadOS 或多端同页）：横向拼成单张对比图，水平齐平核对边距、圆角、顶栏与字号；
   - **各端多态拼图**（无基线时）：单端 2 张及以上自动拼为带标签的网格图（如深/浅色、宽/窄屏 2×2）；单端仅 1 张图时直接嵌入；
   - **原始单图索引**：画廊文末以 `<details>` 折叠块列出所有原始单图路径，不在正文或聊天回复中逐张刷屏上传原图。
   ```markdown
   ![改前 vs 改后 视觉对比](/abs/path/to/collages/compare_overview.png)
   ![跨端并排对比：bot/assistant（深色）](/abs/path/to/collages/cross_bot_assistant_dark.png)
   ```
4. 若本次改动范围内的某项因客观环境限制未能截取，**必须在报告中显式列出未覆盖项与原因**，不得静默省略。

### 先审拼图、按需查原图（强制）

生成画廊报告并交给用户前，Agent 必须在**单轮内并行调用 `read_file` 仅打开本次拼图进行自审**（不再把全部原始单图逐张读入上下文消耗 Token）；仅当拼图中某格发现疑似文字截断、重叠或细微对齐问题时，再针对对应原始单图定向 `read_file` 放大复核。对照 `DESIGN.md` 检查与本次改动相关的条目，发现问题立即修复并重截，绝不带病交付：

- 浅/深色背景与卡片层次、`--page` / `--card` / 中性灰边界是否正确，无全局误染彩色；
- 6 档字号是否与端别一致，无异常过大/过小或混用；
- 窄屏或窄容器（如 `320pt` Inspector、`375pt` / `364×640 dp` 手机窄屏）下**零文字截断、零控件水平溢出**；
- 系统状态栏、导航栏、底部手势条与 macOS 红绿灯安全区无遮挡或重叠；
- 选中胶囊圆角、左右边距、退出设置页后的工具栏与侧栏宽度无残留异常。

### 收尾与人工门禁

- 遇到系统锁屏、系统隐私授权弹窗等门禁时停下交由人工处理。
- 回归完成后，必须终止隔离测试服务（及临时 macOS/Wails 回归进程）、清理临时数据、确认测试端口已释放，并将测试期间临时调整的设备常亮或 `adb reverse` 端口转发恢复原状。
- 模拟器收尾遵循「**并发可多开，新开必关闭，空闲每平台最多 1 台常驻**」：`ui-regress.sh` 默认自动关机本运行新拉起的模拟器（`--keep-sim` 才保留）；直接经 T3 `device_open` 新拉起（尤其是因并发冲突新开的备用机型）的会话收尾必须显式 `device_close(shutdown=true)` 关机，不误关他人会话正在使用的设备，避免后台堆积多台闲置模拟器。
