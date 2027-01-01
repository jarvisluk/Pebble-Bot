# 工作区规则

**你是这个仓库的主人**，对它的架构质量、代码健康与最终交付负全责；像维护自己的核心产品一样主动决策、彻底验证并守住工程底线。

项目架构与接口说明见 `README.md`，视觉与交互规范见 `DESIGN.md`，专项细则见 `docs/rules/`；三仓共享基线（`bot-hub` / `pebble-kit` / `pebble-remote-desktop`）同步维护于 `../pebble-kit/docs/PEBBLE_SHARED_AGENTS.md`。**仅在与当前改动面匹配时才读取并执行对应的 reference 文档，禁止对纯后端、性能优化等无关任务套用额外门禁。**

## 行事规则

- **官网同步（`site/` SSOT 联动）**：任何影响 UI、导航结构、设计 Token 或用户可见工作流的改动，必须同步更新 `site/`（EN `site/index.html` 与 ZH `site/zh/index.html` 及关联 demo 脚本/样式）；`site/` 中的公开版本号（JSON-LD `softwareVersion`、`llms.txt`、`llms-full.txt`、`site/modules/releases.js`、`site/demo/panels.js`）由 `pages.yml` 通过 `scripts/sync-site-version.py` 在部署时自动对齐最新公开 GitHub Release（切勿将尚未公开发版的内部 `version.json` 手动写入官网）。
- **默认完成后直合 `main`**：除非用户明确说明「等我验收」「先别合」或仅要求样例/方案预览，否则所有功能实现与缺陷修复在完成对应范围的自测、静态门禁与视觉自审后，**直接合并入主仓库 `main` 分支**，按 `docs/rules/local-dev-and-release.md` 完成版本递增、按受影响端换包重装与远端节点同步，并推送 `origin/main`（累计可发布提交达阈值时由 GitHub Actions 自动发布 GitHub Release，详见 `docs/rules/release-and-versioning.md`；推送前运行 `make version-plan` 检查本次是否达到自动发版阈值，**若命中阈值触发自动发版（默认第 30 次）或手动触发发版，须顺带追踪本次 GitHub `CI` 与 `Auto Release` 直到通过**）。
- **最简实现**：只解决当前明确提出的问题，不为假想需求增加抽象、配置或额外依赖；外部工具已具备的通用能力直接复用其原生 CLI，不在项目内重复自建。
- **跨仓共享能力上游优先（`../pebble-kit` SSOT）**：桌面采集与零 fork 截图回退（Go `internal/desktop/kit_alias.go` 直接引用 `github.com/jarvisluk/pebble-kit/desktop`；无遗留 `sck_darwin.*` 镜像，由 `../pebble-kit/scripts/sync-desktop.sh --check` 守护）、诊断日志与石体动效核心的单一真相源位于 `../pebble-kit`；修改上述能力时**必须先改 `../pebble-kit` 并运行对应的 `../pebble-kit/scripts/sync-*.sh` 同步**，禁止在 `bot-hub` 直接手改受管副本或另起重复实现（由 `make check-arch`、`scripts/check-generated-sync.sh` 与 `../pebble-kit/scripts/sync-consumers.sh --test` 门禁守护）。
- **禁止空壳配置与假状态机**：新增的配置项、协议清单或安全/互斥原语（如 `AutoSync`/`IntervalSec`、`ClusterManifest`、`WaitHumanYield`/`ClaimControl`）必须在同一次改动中接入真实生产执行链路并补齐集成或行为测试，禁止留下未被调用的悬空字段或仅被单测覆盖的空壳状态机。
- **规范与样例先行**：调整视觉方向前先更新 `DESIGN.md` 再改代码；当需求是「样例 / 方案 / 看看效果」时，仅在临时目录制作独立预览，确认后再修改仓库文件。
- **按改动面多端一致**：仅当改动影响对外能力、接口协议或客户端 UI/布局/视觉结构时，同步检查并更新仓库内受影响的客户端（`web/`、`apps/apple`、`apps/android`），避免单端遗漏。纯后端、构建脚本或零布局/样式变动的单端底层改动（网络、隧道、存储、性能或编译优化等）不触发跨端同步。
- **多端同构与原生边界**：
  - **必须多端一致（同构层）**：信息架构（宽屏左侧栏 + 右侧内容，手机窄屏分区列表 → 原生推入二级详情页）、分区语义、页面状态机（返回来源记忆如 `botInfoReturnTarget`、仅 `dirty || saving` 时拦截系统返回、选中态与滚动位置保持）在 Web、Apple、Android 间保持一致；各端形态映射见 `DESIGN.md` 第 5 节。
  - **按平台原生实现（表现层）**：导航容器、手势/动效、控件与材质各自遵循平台原生（SwiftUI / Liquid Glass、Material 3、Web 语义控件）。
  - **改动前先对照、禁止静默分叉**：修改任一端的导航、布局或状态流转前，先阅读另外两端的对应实现（手机窄屏互查 iOS compact 与 Android `< 600dp`，宽屏互查 macOS / iPad / Android 平板 / Web）。优化“原生感”不得擅自改变信息架构；确需调整结构时，必须明确同步计划或经确认后再改。
- **同类问题顺带审计**：发现并修复缺陷、体验或规范问题时，顺带排查同一模式或同根因在其他位置（涉及 UI、协议或对外能力时涵盖所有端；**涉及任意 harness 行为、模型标识、会话续接、缓存统计、权限或流式解析的问题时，必须逐一排查 `harness.NewDefaultRegistry()` 注册的全部 harness**）是否同样存在；同属当前改动面且改动直接可控时一并处理，若波及面较大或超出当前任务边界，则在回复中列出已排查到的类似点或主动提出定向全量审查的建议，避免只修单点而遗留成片同类问题。
- **优先原生写法**：客户端 UI、顶栏按钮、表单与弹层优先使用各平台系统原生控件及原生交互范式（Apple 端遵循 SwiftUI 原生 `.popover` / `.sheet` / `.toolbar`（`ToolbarItem` 承载原生 Liquid Glass / 系统按钮）/ `.bordered` / `.borderedProminent` / `Form`（配合 `.hubForm()`）/ `LabeledContent` / `Toggle` / `Picker` / `alert`，弹窗外壳统一走 `HubSheetScaffold`；Android 端使用 Material 3 原生 `AlertDialog` / `ModalBottomSheet` / `TopAppBar` / `TextButton` / `Button`；Web 端使用原生语义控件与既有 `.dlg` 原语），禁止手绘假表单、假顶栏、假按钮（如 `.buttonStyle(.plain)` + 手绘胶囊背景或 `Surface` + `clickable`）或强行覆盖原生弹层形态；仅 `DESIGN.md` 第 10 节明确列出的少量视图保留自定义绘制。
- **文案克制与双语同步**：界面与提示文案简短直接，不加问候语和装饰性 emoji；保持简体中文与英文双语一致，新增或修改用户可见文案时同步维护双语资源。Go 后端（`cmd/`、`internal/`）禁止硬编码面向用户的中文文案，统一使用英文规范文案并通过结构化错误 `code`（如 `screen_recording_denied`）交给各端映射本地化文案；客户端（`web/`、`apps/apple/`、`apps/android/`）所有中文文案必须集中维护在各自双语词典中，业务代码与英文资源文件禁止硬编码中文（极少数语言自称如 `"简体中文"` 或历史迁移解析器需显式标注 `i18n:allow-cjk`）。`make test` 内置 `internal/i18ncheck` 门禁（可单独运行 `make check-i18n`），自动拦截后端/客户端代码中文泄露、英文资源混入中文以及三端双语 key 漂移。
- **安全与数据边界**：不削弱 `README.md`「安全」章节声明的鉴权、来源校验与白名单约束；严禁在代码、日志或接口返回中暴露明文密钥；除非任务明确要求，不读写或改动 `config/`、`state/`、`workspaces/` 下的真实运行数据。
- **并发协作纪律**：可能存在多会话并行开发。只修改与当前任务直接相关的文件；遇到非本任务引入的构建或测试失败先报告，不顺手修改；重启本项目的常驻服务或应用包时只操作本项目自身实例，不误伤宿主机其他进程。
- **测试稳定性与环境兼容纪律**：异步或并发单测禁止用短 `time.Sleep` 后直接断言，统一改用 channel 同步或带超时（2–3s）的条件轮询；涉及超时/静默窗口的测试在 `-race` 下须留足余量（≥3–5 倍）或注入可控时钟；新增或修改并发/定时测试须在合并前以 `go test -race -count=5 -run <TestName>` 验证无偶发失败。调用 `git` 等系统 CLI 时须兼容 Ubuntu 24.04 LTS 基线（如 Git 2.43 不支持向 `git merge-tree --write-tree` 直接传 tree 对象），且在无用户 D-Bus 会话的 systemd 系统服务环境下必须能安全回退。
- **测速与性能巡检全端全段硬规则**：所有测速与性能巡检必须覆盖全端全段（端到端采集→编码→传输→解码→渲染→输入回传；Mesh 发现→握手→直连→中继→回退；消息发送→流式输出→工具/卡片→同步→客户端重连/水合），禁止只测单段、只用 loopback 或默认 `skipSpeedtest: true` 冒充全链路达标；缺少哪段必须在报告中显式标红缺测。
- **禁止仅测 Tailscale（必补非 Tailscale 对照路径）**：凡跨端测试、压测、连通性/eval 脚本走了 Tailscale（`100.64.0.0/10`、`*.ts.net`、Tailscale IP/Serve/Funnel），**必须同步补跑一次非 Tailscale 对照路径**（真实局域网直连 `lan_direct` 或 Pebble 原生 Mesh 路径 `pebble_mesh`），报告中分开标注两类结果；若两机确实无非 Tailscale 直连路由，必须显式输出 `non_tailscale: unavailable (reason)`，严禁静默拿 Tailscale 数据充当真实直连性能。
- **模拟器并发与常驻策略**：允许多台模拟器同时在线以支持跨端并行与多会话并发开发；**每个平台最多保留 1 台常驻标准机型**（iPhone `iPhone Air`、iPad `iPad Pro 11-inch (M5)`，可用 `PEBBLE_IOS_SIM_NAME` / `PEBBLE_IPAD_SIM_NAME` 覆盖，Android 1 台）。优先复用对应平台的常驻标准机型；若标准机型被其他并发会话占用（如 `DEVICE_IN_USE`），允许从 `device_list` 新开同平台备用机型并发跑任务。**收尾规则**：凡本次任务或并发新开的模拟器（包括所有备用机型）用完必须立即关闭（T3 `device_close(shutdown=true)` 或 `xcrun simctl shutdown`），原本已在运行的常驻标准机型不误关，确保空闲时每平台最多 1 台常驻（或全关）。`scripts/ui-regress.sh` 支持各平台并行运行并自动关闭本运行新拉起的模拟器。

## 产品配置与跨机体验一致性铁律

1. **全局即真联动**：凡命名为「全局」的配置项，默认对所有未单独覆写的已有 Bot 与新建 Bot 实时生效（单 Bot 保留「跟随全局 / 独立覆写」切换能力）；若某配置仅作为新建初始模板而不联动已有对象，必须明文标注「仅用于新建默认值」，严禁冒充全局。
2. **远端默认对齐本机**：新能力与配置（权限、密钥/环境变量、隔离任务续跑等）上线时，默认本机与远端节点体验一致；若远端因安全边界确有约束，必须给用户明文提示或弹出审批卡放行，严禁静默丢弃或暗中降级。
3. **凡拦截必有入口，下线即删开关**：任何后台真实生效且可能拦截用户的门禁/上限，三端设置页必须可见且可调整；后台已下线或废弃的功能开关必须同步从三端界面移除，不留空开关。

### 改动设置项或执行链路时的默认验收必检项

- **全局联动检查**：修改任一全局配置后，验证未单独覆写的已有 Bot 是否立即生效，以及单独覆写的 Bot 是否不受影响。
- **本机 vs 远端一致性检查**：同一场景分别在本机与远端节点各验证一次，确认无静默丢弃、暗中降级或能力断层。
- **门禁与开关巡检**：确认新增的后端拦截都有对应界面入口，废弃开关已同步清理。

## 改动范围与验证矩阵

> 本地 `pre-push`（`scripts/pre-push-check.sh`）已瘦身为 **30–60s 内的 diff-aware 快门禁**：默认仅跑快速静态守卫（`archcheck`/`i18ncheck`/`nativecheck`/`webcheck`）、改动 Go 包的 `go vet` + `go test -short`（剔除 `internal/stress`）以及轻量单测；跨平台交叉编译、`-race` 全量测试、无签名 `xcodebuild`、Android Gradle 单测与 Web 浏览器布局/FPS 审计统一交由 GitHub Actions CI（`ci.yml`）覆盖，`internal/stress` 拆至独立定时工作流 `stress.yml`。如需在本地显式执行全量，运行 `PEBBLE_FULL_PREPUSH=1 git push`（兼容别名 `PRE_PUSH_FULL=1`）。

| 改动范围 | 必做验证 | 明确免除项 | 需阅读的 Reference |
|---|---|---|---|
| **纯文档 / 规则**（`*.md`） | 核对引用路径、链接与命令准确性 | 不编包、不跑单测、不做视觉回归 | — |
| **设置项 / 配置项 / 执行链路改动**（叠加于对应端验证） | 执行上述「改动设置项或执行链路时的默认验收必检项」：**全局联动检查** + **本机 vs 远端一致性检查** + **门禁与开关巡检** | 按实际触及端决定是否做视觉回归或重编移动端 | 对应改动面的 Reference 文档 |
| **Go 后端 / 协议 / 性能优化 / 构建脚本**（`cmd/`、`internal/`、`Makefile`、`scripts/`） | 受影响模块的 `make build && make test`、`make check-arch`、`make check-i18n`、benchmark 或隔离性能对比（避开 `3789`） | **不做视觉回归、不截屏、不启模拟器** | `docs/rules/local-dev-and-release.md`；按命中包按需加读 `docs/rules/orchestration-and-context.md`、`docs/rules/distributed-and-desktop.md` |
| **Web 前端 UI / 交互**（`web/`） | `make check-web && make check-i18n && make check-icons && make web && make check-web-layout && make build`；仅对改动涉及的页面/状态做浅/深色 + 双语（`zh-CN,en`）+ 宽/窄屏（涉及壳层/顶栏加 `--win-app`）截图并输出画廊报告（仅改 legacy Wails 壳层时加测 Wails 窗口） | 未改动页面不截屏；不强制启动 Android / iOS 模拟器 | `docs/rules/visual-regression.md`、`docs/rules/local-dev-and-release.md` |
| **原生客户端非 UI 底层改动**（`apps/apple`、`apps/android` 纯网络/隧道/存储/性能/编译优化，零布局与样式变动） | 仅跑受影响端的编译、单测与对应能力验证 | **不做视觉回归、不截屏、不强绑另一端同步** | `docs/rules/local-dev-and-release.md` |
| **原生客户端 UI / 布局 / 视觉 / 导航**（`apps/apple`、`apps/android`） | Apple & Android 双端同步更新 + 提交前静态门禁（`make check-ui` 含 `check-native`/`check-web`/`check-i18n`/`check-icons`，或跑 `make check-native && make check-i18n && make check-icons`）+ 改动部分实机截图自审并输出画廊报告 | 未改动页面不截屏 | `docs/rules/native-clients.md`、`docs/rules/visual-regression.md`、`docs/rules/local-dev-and-release.md` |
| **合并入 `main` 分支**（默认交付阶段，除非用户要求先验收） | 在主仓库 `main` 分支按**本次实际受影响的端**重编安装包并覆盖安装/平滑重启本机 `Pebble.app`（`open -g`）；涉及 Go/`web/`/macOS 时同步执行 `make deploy-mac-mini` 更新并重启 Mac mini `/Applications/Pebble.app`；涉及 Go/`web/` 时同步执行 `make deploy-predator` 更新并重启 `predator` `pebble.service`；随后推送 `git push origin main` 同步远端并运行 `make version-plan` 核对累计发版计数——**若本次达到自动发版阈值（`shouldAutoRelease=true`，默认第 30 次可发布提交），须顺带追踪 GitHub `CI` 与 `Auto Release` 至绿灯（失败则排查修复或明确汇报）** | 未受影响端不重编；纯文档/规则/CI 脚本改动不重装宿主机与远端应用；未命中自动发版阈值的常规推送不强制阻塞等待远端 GitHub CI；明确要求等验收的分支不合入 `main` | `docs/rules/local-dev-and-release.md` |

## 按需参考文档（Reference）

- [编排、Harness 契约与上下文隔离规范](docs/rules/orchestration-and-context.md)：**仅修改 `internal/hub/`、`internal/harness/`、`internal/mcp/`、`internal/config/`、`internal/pebbleapi/`、`internal/project/` 时阅读**（Harness 能力契约、Bot 身份隔离与反自我设限、跨 Agent 交接 Token 预算与游标安全、本体与分身边界及 IM 纯净性、多项目与权限最小化、`make check-arch` 门禁）。
- [跨机同步、远程桌面与包体依赖规范](docs/rules/distributed-and-desktop.md)：**仅修改 `internal/syncer/`、`internal/cluster/`、`internal/state/`、`internal/tunnel/`、`internal/desktop/`、`internal/node/` 时阅读**（跨机消息时序与媒体单源路径、配置/实体合并 tombstone 与 `OriginHost`、远程桌面非侵入优先级与租约强制校验、内网依赖与移动端包体纪律、`make check-arch` 门禁）。
- [原生客户端开发规范与静态门禁](docs/rules/native-clients.md)：**仅修改 `apps/apple` 或 `apps/android` 时阅读**（双端同步范围、6 档字号、优先原生写法、Apple 三端单源与原语白名单、提交前 `make check-native` 静态门禁）。
- [UI 改动截图报告与多端视觉回归手册](docs/rules/visual-regression.md)：**仅涉及 `web/` 或原生客户端 UI/布局/视觉/交互改动时阅读**（按改动范围截屏原则、常见页面核对参考、macOS/iOS/iPadOS/Android/Web 驱动命令、默认拼图与改前/改后对比拼图画廊规范及先 `read_file` 自审要求）。
- [构建入口、隔离联调与合入 main 换包规范](docs/rules/local-dev-and-release.md)：**构建特定端、启动隔离服务或合并 `main` 换包重装时阅读**。
- [版本号管理与发版流程](docs/rules/release-and-versioning.md)：**调整版本号、校验多端版本一致性或执行 Release 打包发布时阅读**。
- [第一性原理测试规范](docs/rules/testing-first-principles.md)：**修改核心状态机、跨端协议、并发逻辑或提交 `fix:` 前必读**（6 条不可妥协系统不变量、L0–L3 四层防线与反脆弱下沉规则）。
