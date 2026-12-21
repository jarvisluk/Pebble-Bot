# Pebble 聊天界面全量交互、冷热启动生命周期、长连接故障与跨端组合测试矩阵

> 版本：2026-12-21  
> 适用端：Web (`web/`) · Apple (`apps/apple/` — iOS / iPadOS / macOS) · Android (`apps/android/`) · Go Hub (`internal/channel/`, `internal/pebbleapi/`, `internal/hub/`, `internal/syncer/`)  
> 目的：穷举聊天界面所有单端/跨端/前后台杀进程冷热启动/长连接断流重连与高危组合交互场景，作为自动化 E2E（`scripts/e2e/chat_cross_device_lifecycle_e2e.py`）与回归审计的单一真相源。

---

## 代码基线锚点

| 子系统 | Web | Apple (iOS / iPadOS / macOS) | Android | Go Backend |
|---|---|---|---|---|
| 聊天主视图 / 列表 | `web/src/components/chat/ChatMessageList.tsx`、`MessageRow.tsx` | `apps/apple/Pebble/ChatView.swift`、`Chat/MessageBubble.swift` | `apps/android/.../ui/chat/ChatScreen.kt`、`ChatMessageList.kt` | `internal/channel/http.go` |
| 输入框 / 草稿 / 队列 | `ChatComposer.tsx`、`ChatComposerController.tsx`、`QueuedTray.tsx`、`useChatAutocomplete.ts`、`web/src/lib/chatDrafts.ts` | `Chat/ChatComposerView.swift`、`Chat/QueuedTrayView.swift` | `ui/chat/ChatComposer.kt`、`ui/chat/QueuedTray.kt` | `POST /api/bots/{id}/message`、`/api/bots/{id}/interrupt` |
| 流式状态机 / Drip | `web/src/lib/liveTurn.ts`、`streamDrip.ts`、`LiveTurnCard.tsx` | `Chat/LiveTurnCardView.swift`、`Store.swift` | `ui/chat/LiveTurnCard.kt` | `internal/hub/` (SSE 广播) |
| 持久化缓存 / 对账 | `web/src/lib/chatCache.ts`、`hubSync.ts` | `apps/apple/Pebble/Store/ChatHistoryCache.swift` | `ChatHistoryCacheTest.kt` | `/api/bots/{id}/messages` |
| 虚拟窗口 / 搜索 | `web/src/lib/chatVirtualWindow.ts`、`ChatSearchBar.tsx`、`useSearchHighlight.ts` | `Chat/ChatSearchLogic.swift`、`Chat/ChatSearchViews.swift` | `ui/chat/ChatSearchLogic.kt`、`ui/chat/ChatSearchUi.kt` | — |
| SSE 长连接 / 游标 | `web/src/hooks/useHubEvents.ts`、`hubSync.ts` | `apps/apple/Pebble/API.swift` (`EventStream`)、`PebbleApp.swift` (`scenePhase`) | `MobileSyncReconnectTest.kt`、`SseCursorTrackerTest.kt` | `internal/channel/http.go` (`Last-Event-ID` / `?since=`) |
| 跨节点同步 | — | `DeepLinkRoute.swift` (`ephemeral=1`) | — | `internal/syncer/` (`OriginHost`, vclock) |

---

## 汇总统计

| 维度 | 编号范围 | 用例数 | 说明 |
|---|---|---|---|
| 1. 单端输入与发送全模态（Composer & Input） | `CMP-01` .. `CMP-16` | **16** | 撑高回缩、10k+ 大文本、CJK IME、附件、补全、排队、草稿隔离、重试 |
| 2. AI 流式回吐全阶段与富交互卡片（Streaming & Rich Cards） | `STR-01` .. `STR-18` | **18** | 乐观气泡、脉冲、工具组、多段切分、Markdown 闭合、审批/凭据/接管/唤醒/轮转、刹停、交接 |
| 3. 滚动、视口几何、搜索与虚拟窗口（Scroll & Geometry） | `SCR-01` .. `SCR-13` | **13** | 贴底跟随、上滑锁定、浮标、分页锚点、虚拟窗口、搜索高亮、旋转/键盘/分屏裁切 |
| 4. 前后台生命周期：后台挂起、杀进程、冷启动与热启动 | `LCF-01` .. `LCF-12` | **12** | 空闲冷启动、流中杀进程续流、离线结束对账、短后台突发帧、长后台半开热恢复 |
| 5. 长连接故障与网络拓扑切换 | `NET-01` .. `NET-11` | **11** | SSE 瞬断、TCP 黑洞、抖动分片、游标过期、网络切换、Hub 重启、401 Token |
| 6. 跨端/跨机多设备并发协同 | `XDV-01` .. `XDV-10` | **10** | A 发 B 看、双端抢发、跨端 Stop、在线+冷启动对齐、双 Hub Mesh 防回声 |
| 7. 高危组合正交矩阵 | `CMB-01` .. `CMB-24` | **24** | 三元/四元高危叠加场景及 `XTC-01`..`XTC-08` 覆盖映射 |
| **合计** | — | **104** | **覆盖 80 个原子/专项用例 + 24 个正交高危组合用例** |

---

## 1. 单端输入与发送全模态（`CMP-01` .. `CMP-16`）

| ID | 场景名称 | 前置 / 操作 | 预期不变量 | 重点端 |
|---|---|---|---|---|
| `CMP-01` | 单行输入与发送 | 聚焦输入框，键入短文本，回车/点发送 | 立即清空输入、挂载乐观气泡（`local-*`）、不抖动高度 | 全端 |
| `CMP-02` | 多行自适应撑高与回缩 | 连续换行至超过最大高度再全删 | 输入框平滑增高至上限后内部滚动；发送或清空后精准回缩至单行 | 全端 |
| `CMP-03` | 10k+ 大文本粘贴 | 粘贴 12,000+ 字符（含中文/代码/换行） | 不卡死主线程、可滚动编辑、完整送达后端、持久化无截断 | 全端 |
| `CMP-04` | CJK IME 组合态防误发 | 输入法 `isComposing=true` 时按 Enter 选词 | **绝不触发发送**；仅在组合结束后的 Enter 才发送 | Web / macOS |
| `CMP-05` | 纯空白/仅换行发送拦截 | 键入空格/Tab/回车 | 发送按钮禁用或回车不发出空消息，不产生幽灵气泡 | 全端 |
| `CMP-06` | 单图/多图上传与独立图片卡 | 选择或粘贴图片，附文或纯图发送 | 缩略图预览、上传进度、独立图片卡渲染，跨端同步可见 | 全端 |
| `CMP-07` | 非图片文件附件上传 | 拖拽/选择 `.pdf` / `.txt` / `.zip` | 显示文件名/体积芯片、支持发送前移除、消息卡可下载 | 全端 |
| `CMP-08` | `@mention` 补全交互 | 输入 `@` 触发列表，方向键/点击选中 | 正确替换 token、关闭弹层、Esc 取消不丢失正文 | 全端 |
| `CMP-09` | `/slash` 命令补全交互 | 行首输入 `/` 触发命令菜单并执行 | 过滤匹配命令、选中插入/触发命令卡（`command_*`），不污染缓存 | 全端 |
| `CMP-10` | AI 忙碌期排队入队（`QueuedTray`） | Bot 流式忙碌时连发 2 条消息 | 不打断当前流、进入 `QueuedTray` 队列并展示顺序号 | 全端 |
| `CMP-11` | `QueuedTray` 编辑与撤回 | 在排队条目中点击编辑/撤回 | 撤回条目消失或回填输入框；编辑保存后按新文本顺序续发 | 全端 |
| `CMP-12` | `QueuedTray` 自动续发 | 当前流结束瞬间 | 队首自动发出，与上一轮回复顺序严格递增，不丢不重 | 全端 |
| `CMP-13` | 跨 Bot 草稿隔离（`ChatDrafts`） | Bot A 输入草稿未发 → 切 Bot B → 切回 A | Bot B 输入框为空；切回 Bot A 完整保留草稿与光标 | 全端 |
| `CMP-14` | 发送失败回填与重试 | 断网/500 时点发送 | 不静默吞掉消息；展示错误提示/回填草稿或提供一键重试 | 全端 |
| `CMP-15` | 快捷键组合（Shift+Enter / Cmd+Enter） | 桌面端分别按 Enter、Shift+Enter、Cmd/Ctrl+Enter | 遵循用户发送键设置，换行与发送边界清晰 | Web / macOS |
| `CMP-16` | 移动端软键盘弹起与安全区 | iOS / Android 聚焦输入框、切换表情/语音键盘 | 输入框紧贴键盘顶部不遮挡、最后一条消息可滚动可见 | iOS / Android |

---

## 2. AI 流式回吐全阶段与富交互卡片（`STR-01` .. `STR-18`）

| ID | 场景名称 | 阶段 / 触发 | 预期不变量 | 重点端 |
|---|---|---|---|---|
| `STR-01` | 乐观气泡 → 服务端确认交接 | 用户发出后后端回推 `message` | `local-*` 替换为正式 ID，**零双气泡、零闪烁消失** | 全端 |
| `STR-02` | `InterimShimmerFooter` 思考脉冲 | `busy=true` 且尚无正文输出 | 展示脉冲状态，首字到达后平滑让位，结束后立即卸除 | 全端 |
| `STR-03` | 工具调用折叠组 | `tool_use` 连续触发 1..N 个工具 | 聚合成 `tool_burst`；默认折叠/可展开，单调递增不乱序 | 全端 |
| `STR-04` | 多段切分（`prose → tool → prose`） | 流式交替输出文本与工具调用 | 严格按 `seq` / `order` 线性呈现（`mergeSegmentsMonotonic`） | 全端 |
| `STR-05` | 未闭合代码块逐帧渲染 | 逐字吐出 ```` ```python ... ```` 直到闭合 | 未闭合期间不破坏后续 DOM，闭合后语法高亮无跳屏 | 全端 |
| `STR-06` | 宽表格与长 URL 横向溢出保护 | 流式吐出超宽 Markdown 表格/长串 | 表格内部横向滚动，**不撑破聊天气泡和外层视口** | 全端 |
| `STR-07` | 列表/行内代码/引用块/公式 | 混合 Markdown 语法流式吐出 | 逐帧解析稳定、无 raw markdown 闪跳报错 | 全端 |
| `STR-08` | `SubBotCard` 子代理卡片 | 派生 sub-bot 执行任务 | 实时状态/摘要更新、点击跳转对应会话或详情 | 全端 |
| `STR-09` | `TaskStrip` 后台任务条 | Bot 启动长时后台任务 | 顶部/消息内任务条进度同步、完成后可收起/跳 Stage | 全端 |
| `STR-10` | Permission 审批卡 | 收到 `session/request_permission` | 展示 Allow/Deny 选项，点击一次即锁态防连点、后端收到回执 | 全端 |
| `STR-11` | `request_secret` 凭据请求卡 | Bot 请求私密凭据 | 掩码输入、提交后不明文落盘/回显到消息气泡 | 全端 |
| `STR-12` | `request_takeover` 接管横幅 | 桌面/任务请求人工接管 | 展示醒目接管入口，点击跳往对应 Stage/Desktop 视图 | 全端 |
| `STR-13` | `WakeupModal` 定时唤醒卡片 | 触发唤醒弹窗/表单 | 可配置时间与指令、取消不副作用、提交后正确回显 | 全端 |
| `STR-14` | `NextStepCard` 推荐下一步 | 回复附带 `nextSteps` 建议按钮 | 点击建议按钮直接填入/发送；历史缓存合并保留 `nextSteps` | 全端 |
| `STR-15` | 上下文自动/手动轮转分割线 | 收到 `context_rotation`（`turn=0`） | 精准插入对应 `sessionId` 首条消息之前（`insertMessageOrdered`） | 全端 |
| `STR-16` | `Interrupt / Stop` 中途刹停 | 流式吐字中点击停止 | 立即发 `/api/bots/{id}/interrupt`、保留已输出内容、解除 `busy` | 全端 |
| `STR-17` | 错误胶囊 `ChatErrorCard` | 后端报错/Harness 崩溃 | 展示本地化错误卡片与重试入口，`error_*` 不混入持久化缓存 | 全端 |
| `STR-18` | `LiveTurn` → 持久化 `Message` 原子交接 | 流结束，收到终态 `message` 并清除 `liveTurn` | **0 双气泡重影帧、0 空帧消失、0 高度塌陷抖动** | 全端 |

---

## 3. 滚动、视口几何、搜索与虚拟窗口（`SCR-01` .. `SCR-13`）

| ID | 场景名称 | 交互 / 条件 | 预期不变量 | 重点端 |
|---|---|---|---|---|
| `SCR-01` | 贴底自动跟随 | 位于底部区域时 AI 持续流式吐字 | 自动紧贴底部跟随，无剧烈抽搐或延迟露白 | 全端 |
| `SCR-02` | 上滑阅读锚点锁定 | 流式期间用户主动上滑至历史消息 | **立即停止自动拉底**，当前视口阅读位置纹丝不动 | 全端 |
| `SCR-03` | 「新消息 / 回到底部」浮标 | 非贴底状态下到达新消息/流式更新 | 显示浮标，点击平滑滚动到底部并恢复贴底跟随 | 全端 |
| `SCR-04` | 上滑 `beforeId` 历史分页锚点补偿 | 滚至顶部触发加载更早一页消息 | 插入历史后保持原顶部可见消息位置，**防跳屏** | 全端 |
| `SCR-05` | `chatVirtualWindow` 高度估算校正 | 超过 `MAIN_MIN_VIRTUALIZE_COUNT` (44) 条消息 | 前缀和偏移 `Float64Array` 动态校正，无空白断裂或重叠 | Web |
| `SCR-06` | 页内搜索触发与高亮跳转 | 打开 `ChatSearchBar` 输入关键词 | 高亮匹配词、上/下切换命中并准确滚动定位到对应气泡（含虚拟区） | 全端 |
| `SCR-07` | 搜索关闭恢复视图 | 关闭搜索栏 | 清除高亮、不丢失滚动位置与输入草稿 | 全端 |
| `SCR-08` | 桌面窗口动态缩放 | 从宽屏拖窄到 compact 再拉宽 | 消息换行重排、无水平溢出、顶栏操作不裁切 | Web / macOS |
| `SCR-09` | 移动端横竖屏切换 | iPhone / iPad 旋转屏幕 | 安全区正确适配、输入框不被遮挡、尽量维持锚点 | iOS / iPadOS / Android |
| `SCR-10` | Stage 面板分屏挤压重排 | 展开/收起右侧 Stage/Info 边栏 | 聊天列自适应收缩，宽代码/表格保持内部滚动 | Web / macOS / iPadOS |
| `SCR-11` | 顶栏裁切边界审计 | 长 Bot 名、多状态徽章、搜索展开 | 标题截断省略，右侧按钮均完整处于视口内（0 px 裁切） | 全端 |
| `SCR-12` | 底部输入框遮挡边界审计 | 最末条消息高度变化、浮标同时出现 | 最末条消息底边始终位于 Composer 顶边之上或可滚达 | 全端 |
| `SCR-13` | 快速切 Bot 的滚动状态隔离 | Bot A 上滑阅读 → 切 Bot B → 切回 A | Bot B 独立定位底部；切回 A 稳定无串屏 | 全端 |

---

## 4. 前后台生命周期：后台挂起、杀进程、冷启动与热启动（`LCF-01` .. `LCF-12`）

| ID | 场景名称 | 生命周期事件 | 预期不变量 | 重点端 |
|---|---|---|---|---|
| `LCF-01` | 空闲态后台被杀 → 冷启动 | OS 终止进程后重新启动 | 磁盘缓存（`ChatHistoryCache` / IndexedDB）秒开历史，随后 SSE 静默增量对账无闪屏 | Web / iOS / Android |
| `LCF-02` | **流式回吐中途后台被杀 → 流仍在进行时冷启动** | 流中 `simctl terminate` / 关闭 Tab 后重开 | 冷启动后先展缓存历史，连上 SSE 自动挂载活跃 `liveTurn` 继续吐字，**零丢字、零卡死** | Web / iOS / Android |
| `LCF-03` | **流式回吐中途后台被杀 → 流已结束且他端追发后冷启动** | 流中杀进程，离线期间流结束并由他端完成 Turn 2 | 冷启动清除陈旧 `busy`/`liveTurn`（`sanitizeCachedBots`），按 `(created_at, id)` 完整追平全部轮次 | Web / iOS / Android |
| `LCF-04` | 短后台挂起热启动（积压 SSE 帧突发涌入） | 切后台 0.5–1.5s，期间积累大量 `turn_chunk` | 回前台时 `streamDrip` 限幅（`dtMs <= 50`）平滑消化，防 UI 掉帧卡死 | 全端 |
| `LCF-05` | 长后台休眠热启动（TCP 半开僵尸连接） | 进程存活但 TCP 被 NAT/Proxy 静默冻结并断开 | `scenePhase` / `visibilitychange` / `ON_START` 立即感知并重连 SSE + 游标补洞 | 全端 |
| `LCF-06` | 热启动保留未发草稿与上滑位置 | 输入半截草稿并上滑后冻结/断流恢复 | 重连完成后草稿文本一字不差、滚动位置不强行拉底 | 全端 |
| `LCF-07` | 连续多次后台杀进程 + 冷启动 | 流中杀 2 次并连续冷启动 | 无缓存损坏、无重复 ID、无残留 `local-*` 幽灵消息 | Web / iOS / Android |
| `LCF-08` | 磁盘缓存损坏/版本不匹配兜底 | `localStorage` / `_bots.json` 写入畸形 JSON | 自动剔除损坏缓存并回退全量拉取，不崩溃白屏 | Web / iOS / Android |
| `LCF-09` | 合成局部消息（`local-*` / `error_*` / `cmd_*`）不污染冷启动缓存 | 产生错误卡或命令消息后冷启动 | `isSyntheticLocalMessage` 拦截，重启后不复活过期临时卡 | Web / iOS / Android |
| `LCF-10` | `ephemeral=1` 临时连接不覆盖用户凭据 | 通过回归/临时深链拉起 App | 仅内存态连接测试 Hub，**绝不写入或覆盖用户持久化 Hub 配置** | iOS / macOS |
| `LCF-11` | 多标签页同时打开后的单标签关闭重建 | Web Tab A 存活，Tab B 关闭重开 | Shared/localStorage + IndexedDB 读取安全，无写竞争丢失 | Web |
| `LCF-12` | 冷启动时后端尚不可达（重试退避） | 断网/Hub 停止状态下冷启动 | 展示缓存历史与轻量重连态，恢复后按退避自动恢复（Android 1s/2s/4s，Web 3s–30s 指数退避） | 全端 |

---

## 5. 长连接故障与网络拓扑切换（`NET-01` .. `NET-11`）

| ID | 场景名称 | 注入故障 | 预期不变量 | 重点端 |
|---|---|---|---|---|
| `NET-01` | SSE 瞬断（RST/FIN） | 代理立即关闭 SSE TCP 连接 | 客户端自动重连并携带 `Last-Event-ID` / `?since=` 无缝续接 | 全端 |
| `NET-02` | TCP 半开黑洞（无 FIN 静默丢包） | `FaultProxy.freeze()` 冻结字节流不关连接 | 客户端空闲超时（Apple 38s / stale 35s）或唤醒探测后主动重建连接 | 全端 |
| `NET-03` | 高抖动突发分片 | 将单个 SSE JSON 拆分为多字节碎片延迟送达 | `SSEFrameParser` 跨 chunk 正确拼接，无解析丢帧 | 全端 |
| `NET-04` | 游标过期 / `epoch` 变化回退全量对账 | 服务端返回 `resync_required` 或新 `epoch` | `SseCursorTracker` 识别缺口并触发消息全量/增量 resync | 全端 |
| `NET-05` | `slow_consumer` 丢弃触发重同步 | 客户端消费过慢导致 `resume.Dropped` | 后端下发 `ResyncReasonSlowConsumer`，客户端无声补齐历史 | 全端 |
| `NET-06` | Wi-Fi ↔ 蜂窝 / 网络接口切换 | 断开旧网口、切新出口 IP | 自动重连、不陷入永久离线横幅（`ConnectionBannerPolicy` 宽限 2.5s/5.5s） | 移动端 |
| `NET-07` | LAN ↔ Tailcat / QUIC P2P Mesh 切换 | 直连失败切换中继或反向回切 | `ForegroundFailoverPolicy` 遵守阈值/前台/冷却时间约束 | 全端 |
| `NET-08` | 远端 Mac Mini Hub 进程重启自愈 | 保持客户端存活，kill 并重启远端 `pebble` | `epoch` 更新，客户端自动重连并完成后续多轮对话无需手动刷新 | 全端 |
| `NET-09` | 401 Token 变更 / 过期处理 | Hub 更换 API Token | 立即停止盲目重试循环、回调 `onUnauthorized` 提示重鉴权 | 全端 |
| `NET-10` | 并发 REST 拉取与 SSE 到达竞态 | `GET /messages` 在飞期间到达新 SSE `message` | `mergeFetchedMessages` 通过 `preFetchIds` + `updatedIds` 保留并发新消息 | Web / iOS |
| `NET-11` | `GET /messages` 返回 304 / 空 delta | 携带有效 `etag` 与 `afterId` 重连 | 零无效重绘、保持现有 DOM 与滚动位置稳定 | 全端 |

---

## 6. 跨端/跨机多设备并发协同（`XDV-01` .. `XDV-10`）

| ID | 场景名称 | 多端协同拓扑 | 预期不变量 |
|---|---|---|---|
| `XDV-01` | A 发 B 看同步流式 | Web 发送 → Web + iOS 原生跨 LAN 同步看流 | 双端同步渲染流式文本，完成后消息 ID 与文本完全一致 |
| `XDV-02` | 双端交替接力对话 | Web 发 Turn 1 → iOS/端 B 发 Turn 2 → Web 发 Turn 3 | 三端时序一致、无丢轮次、无乱序 |
| `XDV-03` | 双端同时抢发 / 忙碌入队广播 | 端 A 正在流式，端 B 立即追发 | 服务端严格串行排队，所有端最终展示相同顺序与完整回复 |
| `XDV-04` | A 发长流，B 点 Stop 中断 | 端 A 发起 `SLOW_STREAM`，端 B 调 `/interrupt` | 双端均立即解除 `busy`、零僵尸 `LiveTurn`、下一轮正常恢复 |
| `XDV-05` | A 在线流式，B 经历冷启动追平 | 端 B 在流中途 kill 后重开，期间 A 继续收流 | B 重开后与 A 最终收敛至完全相同的 `(id, role, text)` 列表 |
| `XDV-06` | A 在线收发，B 经历热启动断流恢复 | 端 B 冻结并断流，期间 A 发出新轮次 | B 恢复后自动补齐缺失消息且不丢本地草稿 |
| `XDV-07` | 跨端已读态（`botReadAt`）同步 | 一端触发已读回执 | 其余端 `mergeMessageUpdate` 保留非空 `botReadAt` 不被旧数据覆盖 |
| `XDV-08` | 跨端删除/撤回队列项同步 | 一端撤回排队消息 | 所有端 `queued` 计数与 `QueuedTray` 同步归零/更新 |
| `XDV-09` | 跨节点双 Hub Mesh 时序与防回声 | MacBook Pro Hub ↔ Mac Mini Hub | 按 `(created_at, id)` 全序收敛，`OriginHost` 防止回声重复广播 |
| `XDV-10` | 跨端权限审批互斥 | A/B 两端同时看到同一 Permission 卡，A 点击允许 | B 端卡片同步变为已处理/关闭，不会重复提交冲突决策 |

---

## 7. 高危组合正交矩阵（Top 24 Combinatorial Stress Cases: `CMB-01` .. `CMB-24`）

| ID | 组合维度（前置态 × 用户操作 × 故障/生命周期） | 核心风险 / 不变量 | 自动化映射 |
|---|---|---|---|
| `CMB-01` | 跨机 Web+iOS × Web 发 Turn 1 → 端 B 接力 Turn 2 × 正常 LAN 流 | 跨网时序一致性、无重影、几何无裁切 | **`XTC-01`** |
| `CMB-02` | `SLOW_STREAM` 进行中 × 后台 kill（Web Tab / iOS `terminate`） × 流未结束即冷启动 | 冷启动挂载活跃 `liveTurn` 继续吐字，零丢字 | **`XTC-02`** |
| `CMB-03` | `SLOW_STREAM` 进行中 × 端 B 后台 kill × 离线期间流结束+端 A 追发 Turn 2 × 端 B 冷启动 | `sanitizeCachedBots` 清理陈旧活跃态 + 全量追平无乱序 | **`XTC-03`** |
| `CMB-04` | 草稿已键入 + 列表上滑锁定 × 热启动冻结 TCP + 断流重连 × 恢复后直接发送 | 草稿零丢失、滚动锚点不拉底、重连后秒发成功 | **`XTC-04`** |
| `CMB-05` | 端 A `SLOW_STREAM` 忙碌 × 端 B 并发追发新消息 × 广播排队 | 严格串行化，双端最终消息数量与顺序 100% 一致 | **`XTC-05`** |
| `CMB-06` | 端 A 启动长流 × 端 B 发起 Interrupt × 紧接着发 Turn 2 | 双端零僵尸 `LiveTurn`，下一轮干净往返 | **`XTC-06`** |
| `CMB-07` | 客户端热态存活 × 远端 Mac Mini Hub 进程重启 × 不刷新直接发 Turn 2 | SSE 自动重连、epoch 更新、零人工介入自愈 | **`XTC-07`** |
| `CMB-08` | `MULTI_SEGMENT`（代码+工具+宽表）× 端 A 热态 TCP 黑洞 × 端 B 冷启动 kill × 快速追发 | 四元叠加：FPS 达标、0 双气泡/0 空帧、0 顶底裁切 | **`XTC-08`** |
| `CMB-09` | CJK IME `isComposing` × `QueuedTray` 已有排队 × Enter 选词 | 不误入队/不误发 | 单元测试 / 手工 |
| `CMB-10` | 10k+ 大文本粘贴 × 移动端软键盘弹起 × 切后台热恢复 | 文本不截断、键盘布局不塌陷 | 专项压测 |
| `CMB-11` | `context_rotation` 分割线 × 历史分页 `beforeId` × 磁盘缓存合并 | 分割线精准锚定到 `sessionId` 首条之前 | `hubSync` / `ChatHistoryCache` 单测 |
| `CMB-12` | 未闭合代码块吐字 × 用户上滑阅读 × 突然断流重连 | 代码块不破坏排版、不强行拉回底部 | Web/Apple 回归 |
| `CMB-13` | Permission 审批卡出现 × 端 A/B 同时点击 × 网络瞬断 | 幂等锁态，无重复执行 | 后端集成测试 |
| `CMB-14` | `request_secret` 凭据卡 × 提交时断网重试 × 冷启动检查缓存 | 密文不明文落入 `ChatHistoryCache` | 安全测试 |
| `CMB-15` | 44+ 消息启用 `chatVirtualWindow` × 搜索高亮跳转 × 动态窗口缩放 | 虚拟窗口偏移准确命中目标气泡 | `chatVirtualWindow` 单测 |
| `CMB-16` | 多图上传中 × 切 Bot 再切回 × 断流恢复 | 草稿与附件归属不串 Bot | 手工 / E2E |
| `CMB-17` | `BURST_STALL` 突发帧 × `visibilitychange` 后台切回前台 × `streamDrip` | 突发帧平滑吐出，主线程无长任务卡顿 | `streamDrip` / `XTC-08` |
| `CMB-18` | 合成 `error_*` 胶囊 × 网络恢复 × 后台杀进程冷启动 | 过期错误卡不随缓存复活 | `chatCache` / `ChatHistoryCache` 单测 |
| `CMB-19` | `GET /messages` 并发拉取 × 新 SSE `message` 到达 × `NextStepCard` 更新 | `mergeFetchedMessages` 不丢新消息、`nextSteps` 不被置空 | `hubSync` 单测 |
| `CMB-20` | 损坏 `localStorage` 快照 × 首次冷启动 × Hub 短暂重启 | 优雅丢弃损坏快照并全量恢复，零白屏 | `chatCache` 单测 |
| `CMB-21` | `slow_consumer` 被后端踢出 × 客户端收到 `resync_required` × 正在流式 | 自动无感对账补齐，不卡在残缺流上 | `http_sse_resync_test.go` |
| `CMB-22` | 401 Token 变更 × 多端同时重连 | 立即停止重连风暴并弹出鉴权提示 | `API.swift` / `hubSync` |
| `CMB-23` | `ephemeral=1` 临时深链连接测试 Hub × 后台杀进程冷启动 | 真实用户配对凭据零篡改 | `PebbleApp.swift` 审计 |
| `CMB-24` | 双 Hub Mesh 双向并发 × 单节点短暂失联后恢复 | `(created_at, id)` 全序一致且 `OriginHost` 零回声重复 | `internal/syncer/` 测试 |

---

## 自动化执行入口

- **实机跨机跨端套件**：`python3 scripts/e2e/chat_cross_device_lifecycle_e2e.py --remote-ssh mac-mini --out-dir /tmp/pebble-cross-device-report`
- **代理/矩阵/断言单元测试**：`python3 -m unittest scripts/e2e/test_chat_cross_device_lifecycle.py`
- **可选真机 iOS 探针**：附加 `--physical-ios auto` 或 `--physical-ios <udid>`（仅使用 `ephemeral=1`，若设备锁屏或未安装则优雅标记 `SKIPPED_*`）。
