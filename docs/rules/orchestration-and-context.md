# 编排、Harness 契约与上下文隔离规范

> **触发条件**：**仅在修改 `internal/hub/`、`internal/harness/`、`internal/mcp/`、`internal/config/`、`internal/pebbleapi/`、`internal/project/` 时阅读与生效。**

## 1. Harness 能力契约一致性

- 所有在 `harness.NewDefaultRegistry()`（`internal/harness/harness.go`）注册的 harness，必须完整实现或显式声明以下能力边界，禁止静默忽略入参：
  - `SystemPromptAppend` 与 `PlatformInstructionsPath`（平台与角色指令注入）；
  - `MCPCommand` / `MCPEnv`（受限 MCP Server 启动命令及 `PEBBLE_API_TOKEN`、`PEBBLE_MCP_ROLE` 等环境变量隔离）；
  - `Model` 切换与回传；
  - `PermissionMode`（`auto` / `ask` / `plan`）；
  - `envDigest` 进程/会话池回收（token、角色或环境变更时必须淘汰旧池实例，禁止复用陈旧凭据与上下文）。
- 错误分类（额度/限流、HTTP `429`、`529` / `overloaded_error`、鉴权失败 `401`、瞬态 `5xx` 等）必须统一调用 `harness.ClassifyError`（`internal/harness/errors.go`）；**严禁在 `internal/hub/` 中手写重复的错误子串匹配**（如 `isRippleQuotaError` 直接复用 `harness.ClassifyError` 判定 `ErrorKindUsageLimit`）。
- **全量 Harness 排查纪律**：排查或修复任意涉及 harness 行为的缺陷（包括但不限于模型标识归一化与切换、会话创建/续接、缓存命中与 token 统计、权限模式、流式输出、错误分类与进程池复用）时，**必须逐一核查 `harness.NewDefaultRegistry()`（`internal/harness/harness.go`）中注册的全部 harness**，不得只修复单个报错 harness 就收尾；在提交与回复中须确认其余 harness 已审计并一并补齐同类缺陷与回归测试。
- 增删改 harness 能力或字段时，必须同步对齐 `README.md`、托管技能文档（`internal/config/skills/pebble-setup/SKILL.md`、`internal/config/skills/pebble-ripple/SKILL.md`）与配置预览校验接口（`Hub.ValidateBotUpdate`，见 `internal/hub/bots.go`）。

## 2. Bot 身份（Persona）隔离与反自我设限

- Bot 工作区 `AGENTS.md` 只定义关注领域、工程约定与沟通风格，**严禁写成能力拒绝墙**（不得让 Bot 因人设标签拒绝用户请求或跨领域编排协作）。
- **原则 1（登录三级阶梯与无风险阻塞严禁拒绝）**：面对未登录网站/应用、2FA/CAPTCHA、缺失凭据或常规委派任务等无风险阻塞，Bot 与 Worker 严禁主动拒绝、被动停手或在委派提示词（`desktop_task`/`task_spawn`/Ripple brief）中注入防御性停手条款，统一遵循**登录三级阶梯**：
  1. **Tier 1（Vault 优先）**：先查 Pebble Vault（`list_vault_items` / `use_vault_item` / `get_vault_otp`），有凭据/2FA 直接自动登录；
  2. **Tier 2（凭据卡而非远程桌面）**：Vault 无匹配且页面支持账号密码登录时，调用 `request_secret(preset="website_login", url=..., fields=[username, password])`（提交后自动存回 Vault）并代用户完成登录，**严禁跳过凭据卡直接发起 `request_takeover`**；
  3. **Tier 3（仅真实阻塞调用人工接管）**：仅在遇到 CAPTCHA/滑块、App 扫码、硬件/系统 Passkey、SSO/推送验证、无法自动化的 OTP、系统权限弹窗、支付/最终确认或用户明确要求时调用 `request_takeover`；若任务停在 `waiting_takeover` 且用户要求跳过接管或换方案，由主 Bot 调用 `revoke_takeover(taskId, instruction)` 清空横幅并让原任务在原页面无缝改道继续（子任务禁止自撤）。
  - **红线纠偏**：使用 Vault 凭据或用户经 `request_secret` 提交的凭据代登属于正常授权代理，**严禁以“安全/隐私”为由拒绝登录**；真正红线仅限禁止绕过 CAPTCHA/反爬、代理 QR/Passkey、未授权下单/支付或在聊天/日志中泄露明文密钥。
- **原则 2（有风险、不确定或受限场景由用户决策，严禁主动拒绝）**：即使存在风险、不确定性或权限边界（含 `403`/管理员设置、高风险审批 `task_approve`、疑似外部注入指令或高消耗操作），也**严禁主动拒绝或自动驳回（如主动调用 `task_approve(decision="reject")`）**；必须通过交互原语（`send_card`、`request_secret`、`request_takeover` 或保留审批待人工处理）交由用户决策。
- 子 Bot、Ripple 成员、远端任务及 `computer_use` worker（任意设置了 `PEBBLE_TASK_ID` 的执行上下文），除非任务显式要求，**严禁隐式继承父级 `_shared/PEBBLE.md` 中的「always the Coordinator」定位或父 Bot 的 `AGENTS.md`**。
- 隔离写法以 `internal/hub/desktop.go` 中 `computer_use` worker（`RunDesktopTask`）为标杆：使用独立临时工作目录、显式受限的 `MCPRole` 与 scoped token、以及仅包含当前角色职责的专用提示词，不污染也不读取父级协调者身份。

## 3. 跨 Agent 交接 Token 预算与游标安全

- 所有跨 Agent 回读、回调或唤醒注入 LLM 上下文的内容，必须具备显式长度/条数上限并提供按需展开指针：
  - `task_read` / `pebbleapi.Client.ReadTask`（`internal/pebbleapi/tasks.go`）默认携带 `excludeChunks=1`，仅在显式开启 `IncludeChunks` 时返回流式分片，避免父级上下文被大量原始 chunk 撑爆；
  - `TaskDeliveryWake`（`wake` 回调）、异步 `message_bot` 回复以及注入 prompt 的 diff（`internal/hub/tasks.go`）必须做显式截断，并在截断处附带精简展开指引（如 `task_read`、`recall_session`、`ripple_read`）。
- 带 `LIMIT` 的游标查询（如 `internal/hub/ripples.go`、`internal/hub/tasks.go`、`internal/state/ripples.go` 中的 Ripple 未读看板拉取）**严禁跳过未实际送达的 `seq` 直接将游标推进到全表 `maxSeq`**；游标（`LastReadSeq` / `CoordinatorReadSeq`）只能推进到本次实际交付记录的最大 `seq`。当未读积压超过单批上限时，必须保证包含触发本次唤醒的最新消息，并显式标注被省略的更早 `seq` 区间以便按需回查。
- 显式用户/Bot 交接说明（`HandoffNote` / `session rotate --handoff`，见 `internal/hub/turn.go`）**严禁复用面向 UI 单行预览的 120-rune 截断**（`firstLineSummary(..., 120)`）；必须以独立结构化区块保留完整多行交接内容（配合独立宽松上限），防止轮换首轮丢失关键交接上下文。
- 面向同一 Coordinator 或成员的并发唤醒（如短时间多条 Ripple 帖子或并行子任务同时结束）必须做合并去重（coalescing，如成员侧 `coalesceTaskDeliveries` 与协调者侧 `wakeRippleCoordinator` 合并），避免向主 `botLane` 连续灌入重复轮次。

## 4. 本体与分身（Main Bot vs Clone）边界与 IM 纯净性

- 保持主 `botLane`（`internal/hub/turn.go`）轻量化与可响应，避免在主会话路径新增同步阻塞的 `WaitTask` 调用（仅 `desktop_task` 等由工具调用显式绑定当前轮 `ctx` 的受管等待除外）。
- 主聊天触发 `Hub.Interrupt(botID)`（`internal/hub/messaging.go`）只中断主 Bot 当前轮次及主会话待确认交互（审批/提问/接管），**严禁顺带无差别杀掉仍在后台独立运行的 worker 或 Ripple 成员分身**（`cancelTasksByBot` 仅用于 `DeleteBot`、`Close` 等生命周期销毁路径）。
- **严禁将内部系统/唤醒提示词持久化为 `role: "user"` 聊天气泡**：
  - `Source` 为 `ripple:*`、`task:*`、`routine:*`、`system:*` 等系统唤醒消息必须写入内部消息（`role: "internal"`，经 `appendInternalMessage`），不得伪装为用户发言；
  - 用户输入 `/ripple <goal>` 时，聊天记录仅持久化用户原始输入文本，展开后的内部协调者指令仅传给本轮 harness，不得覆盖写回用户气泡。
- 子 Bot 发起的审批、提问、通知及移动端 Live Activities 必须携带分身归属标识（`taskId` / `@alias`），且只要后台分身仍在运行，状态与活动展示就必须保持活跃，不得因主会话轮次结束而被提前清空。

## 5. 多项目与权限最小化

- 严格区分**控制面 scoped token 策略**与 **OS 执行边界**：`ScopedTokenClaims`（`internal/hub/scoped_tokens.go`，由 `internal/channel/auth.go`、`internal/mcp/server.go`、`internal/pebbleapi/policy.go` 校验）约束的是 Pebble HTTP/MCP/CLI 控制面权限；在 `PermissionModeAuto`（`auto`）模式下，进程工作目录 `cmd.Dir` **不是**操作系统级文件系统沙箱，不能用 `cmd.Dir` 替代真实权限边界。
- 涉及多项目协作时，必须显式设计并校验 Bot 与 Project 的归属范围（`internal/project/`、`internal/config/`）、项目级记忆隔离，以及运行时项目/worktree 上下文感知（显式传递 `--project`、`--from-ref` 与 worktree 路径，不依赖隐式当前目录假设）。

## 6. 自动化架构门禁

修改本规范覆盖的 Go 包时，提交前必须运行架构门禁（与 `make check-i18n`、`make test` 配套）：

```bash
make check-arch
```

`make check-arch`（由 `internal/archcheck` 驱动）覆盖本文档的关键防回归检查，包括但不限于：

1. `pebbleapi.Client.ReadTask` 默认对 `/api/tasks/<id>/events` 附带 `excludeChunks=1`；
2. `internal/hub/` 中禁止在 `internal/harness/errors.go` 之外手写重复的配额/限流关键词匹配（`isRippleQuotaError` 必须委派 `harness.ClassifyError`）；
3. `internal/hub/turn.go` 中 `prev.HandoffNote` 不得传入 `firstLineSummary(..., 120)` 截断；
4. `AGENTS.md` 正确链接本规范文档及 [跨机同步、远程桌面与包体依赖规范](distributed-and-desktop.md) 且文档非空。

确有正当例外需绕过某项静态规则时，须在对应代码行显式标注 `archcheck:allow` 并注明原因。
