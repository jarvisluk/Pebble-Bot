# 原生客户端开发规范与静态门禁

> **触发条件**：**仅在修改 `apps/apple` 或 `apps/android` 时阅读与生效。**
>
> **范围区分**：若改动仅涉及单端非 UI 底层能力（网络、隧道、Keystore/存储、状态管理、日志、性能或编译优化），且**零布局、零样式、零页面结构与交互变动**，只需完成该端编译、单测及对应能力验证，**不触发**双端同步与视觉回归。

## 1. 双端一致与布局覆盖

- 对 Apple 原生客户端（`apps/apple`）或 Android 原生客户端（`apps/android`）的页面结构、顶栏/按钮样式、导航入口、设置页或字号/间距变更，**严禁单端提交**，必须在同一次任务中对照另一端同步更新。
- 原生端必须同时覆盖**手机窄屏**（iPhone / Android 手机竖屏）与**平板宽屏**（iPad / Android 平板横屏）两种布局，只按视口尺寸 / `horizontalSizeClass` 分支，不按设备类型硬编码分支。

## 2. 6 档字号规范（严格对齐各平台系统原生排版标准）

严格遵循 `DESIGN.md` 第 3 节与第 10 节的 6 档语义角色，禁止在业务视图中散落硬编码字号或使用固定点值绕过系统字号缩放，**各系统使用各自官方原生标尺**：

- **iOS / iPadOS 原生**：对齐 Apple iOS HIG 默认 `Large` 标尺 `12 / 15 / 17 / 17 / 20 / 22`（对应 `.caption` / `.subheadline` / `.body` / `.headline` / `.title3` / `.title2`；分组标题走 `AppFont.sectionHeader` 即 `.footnote` `13pt`），原生响应系统 Dynamic Type；`List(.insetGrouped)` 行内禁止额外叠加 `minHeight: platformMinHitTarget` 避免与系统 `listRowInsets` 叠加撑大行高
- **macOS 原生（`PebbleMac`）**：对齐 Apple macOS HIG 标尺 `11 / 12 / 13 / 13 / 15 / 17`（对应 `.subheadline` / `.callout` / `.body` / `.headline` / `.title3` / `.title2`；分组标题走 `AppFont.sectionHeader` 即 `12pt`）
- **Android 原生**：对齐 Google Material 3 Type Scale `12 / 14 / 16 / 16 / 20 / 22 sp`（`Typography` 严格对齐 M3 `bodyLarge 16sp`、`bodyMedium / labelLarge / titleSmall 14sp`、`titleMedium 16sp`、`titleLarge 22sp`、`bodySmall / labelMedium 12sp`、`labelSmall 11sp`）
- **统一入口**：
  - Apple 端统一使用 `AppFont.font(_:weight:design:)` 与 `AppFont.sectionHeader`（UIKit/AppKit 输入控件用 `AppFont.platformFont(_:)`，定义于 `apps/apple/Pebble/Platform.swift`）；业务视图禁止调用 `.font(.system(size: ...))`（包括 `.font(.system(size: AppFont.xxx))`），避免锁死固定点值破坏 iOS Dynamic Type
  - Android 端统一使用 `PebbleFont`（全 `sp` 单位，行高使用字号比例倍数，定义于 `apps/android/app/src/main/java/ai/pebble/android/ui/theme/Theme.kt`）

## 3. 原生写法优先、Apple 三端单源与原语白名单

- **原生控件与原生态弹层优先**：
  - 优先复用各平台系统原生控件、原生顶栏按钮、原生表单与原生弹层语义，不手写自定义容器、假顶栏或假按钮替代原生能力（仅 `DESIGN.md` 第 10 节明确列出的自绘组件例外）。
  - **Apple 端**：
    - 锚定行内触发元素的轻详情弹窗优先用原生 `.popover`（iPadOS / macOS 自动以原生气泡弹窗锚定呈现，iOS 窄屏自动适配为原生 Sheet）；
    - 表单与结构化详情内容优先使用 `Form { Section { ... } }.hubForm()` 与 `LabeledContent`，不手写裸 `ScrollView` 拼凑假表单；
    - 顶栏、工具栏与弹窗操作按钮优先走系统 `.toolbar`（`ToolbarItem`，自动获得 iOS / iPadOS 26 原生 Liquid Glass 按钮形态）或系统 `.buttonStyle(.bordered)` / `.buttonStyle(.borderedProminent)`，禁止用 `.buttonStyle(.plain)` + 手绘 `Capsule` 背景伪造原生按钮；
    - 弹窗/Sheet/Popover 外壳在业务视图中统一调用 `HubSheetScaffold`（由 `HubPrimitives.swift` 内部在 iOS/iPadOS 收口为原生 `NavigationStack` + `.toolbar`，在 macOS 收口为顶栏 + 原生 `.bordered` / `.borderedProminent` 胶囊按钮）；
    - 除确有半屏抽屉需求的窄屏场景外，禁止给跨端 `.sheet` 强加 `.presentationDetents([.medium, ...])` 导致 iPad 出现异常半高浮卡。
  - **Android 端**：确认与轻详情弹窗优先使用 Material 3 原生 `AlertDialog`，长表单/多步面板使用 `ModalBottomSheet`，操作按钮复用原生 `TextButton` / `Button` / `FilledTonalButton`，禁止用 `Surface` + `clickable` 手绘假按钮。
- `apps/apple/Pebble/` 业务视图（`BotListView`、`BotDetailView`、`CreateBotView`、`DevicesView`、`SettingsView`、`ConnectView` 等）**禁止出现 UI 级 `#if os(macOS)` / `#if os(iOS)`**，只允许按 `hubCompact` 分支；操作系统能力差异收口到 `Platform.swift`、`HubPrimitives.swift` 等专用原语文件。
- 禁止在业务视图中裸用跨端渲染分裂的系统容器：
  - 系统默认 `Form`
  - 宽屏 `!compact` 侧栏 `List(.sidebar)`
  - 直接在业务视图中裸写承载 `.sheet` / `.inspector` 外壳的 `NavigationStack` + `.toolbar`（统一收口在 `HubSheetScaffold` 原语内）
- 必须统一复用 `apps/apple/Pebble/Theme.swift`、`HubPrimitives.swift`、`HubForm.swift` 原语：
  - `HubFormStyle`
  - `HubSheetScaffold`
  - `HubSegmentedPicker`
  - `HubMenuPicker`
  - `HubFormField`
  - `HubSearchBar`
  - 基于 `ScrollView` + `LazyVStack` 的 `12pt` 统一宽屏侧栏

## 4. 触控尺寸、对比度与禁用原语

- **Touch vs Pointer 分级 sizing（Apple 三端 + Android 对等）**：
  - 触控端（iOS / iPadOS）所有可点击图标按钮、胶囊过滤器和圆形图标最小热区 `>= 44×44 pt`（通过 `platformMinHitTarget`、`.hubTouchTarget()`、`.hubCompactPillHitTarget()` 保障），禁止把 `.frame(width: N, height: M)`（`<44pt`）直接加在 `Button`/`Menu` 上；视觉圆点或色块 `<44pt` 时需用 `.frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)` 扩展热区；仅对 `.plain` / `.borderless` 裸图标按钮加 `.hubTouchTarget()`，禁止将其放在 `.buttonStyle(.bordered)` / `.borderedProminent` 的 `label:` 内部（避免 iOS 26 液态玻璃内边距被撑大成巨大圆钮）。
  - Android 对等遵守 Material 3 `48×48 dp` 最小触控热区，禁止给 `IconButton` / `FilledIconButton` / `FilledTonalIconButton` 外层叠加 `<48.dp` 的 `.size()` / `.width()` / `.height()`（视觉高光放在内层 `Box`）。
  - Apple 共享视图禁止裸写 `.controlSize(.small)` 或 `.controlSize(.mini)`（`ProgressView` 与纯 macOS 引导文件除外），必须使用 `platformControlSize` / `platformSwitchControlSize` / `platformInlineProgressControlSize`。
- **禁止手绘主按钮与硬编码色板**：已移除 `HubPrimaryButtonStyle`，统一使用原生 `.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()`（不可缺失前景色修饰以防浅深色 contrast 失效）；`#1c1c1e`、`#1f1d1b`、`#111110`、`#050505`、`#a6a09a` 须统一引用 `Theme.swift` 语义色板（`p.formCard` / `p.stage` / `p.stagePill` / `p.stageText` / `p.stageMute` / `p.onAccent` / `p.busyInk` / `p.swipePinTint`），中性/状态语义配对满足 WCAG AA `>= 4.5:1`。
- **自适应弹层与窄屏约束**：禁止无条件 `.presentationDetents([.medium, ...])`（需走 `platformSheetDetents` 或由 `compact` 判定分支包裹），并确保 `375pt` 窄屏与深/浅双色下的对比度和交互完整度。

## 5. 提交前静态门禁

```bash
make check-ui
```

`make check-ui` 串联执行静态门禁（可按端单独运行 `make check-native` / `make check-web` / `make check-i18n` / `make check-icons`；Web 端构建后配合 `make check-web-layout` 做无头 DOM 几何与 Windows `win-app` 壳层门禁）：

### 5.1 原生端门禁（`make check-native`，30 项核查）

1. Apple 业务视图（`BotListView.swift`、`BotDetailView.swift`、`CreateBotView.swift`、`DevicesView.swift`、`SettingsView.swift`、`ConnectView.swift` 等）中 UI 级 `#if os(...)` = `0`；
2. `!compact` 宽屏侧栏无 `.listStyle(.sidebar)`；
3. 业务视图的 `.sheet` / `.inspector` / `.popover` 外壳无裸写 `SheetToolbar` 或 `.buttonStyle(.plain)` 假胶囊顶栏按钮（统一复用 `HubSheetScaffold`）；
4. 业务视图内无散落硬编码字号或破坏 Dynamic Type 的固定点值调用（Apple 统一走 `AppFont.font(...)`，禁止 `.font(.system(size: ...))`；Android 统一走 `PebbleFont`；确需例外的纯图标尺寸需标注 `nativecheck:allow`）；
5. 共享 Apple 视图无裸写 `.controlSize(.small)` / `.controlSize(.mini)`（`ProgressView` 与 macOS 专属文件除外）；
6. `apps/apple/Pebble/` 无已废弃的 `HubPrimaryButtonStyle`；
7. 共享 Apple 视图无未按 `compact` 条件守卫的 `.presentationDetents([.medium, ...])`；
8. `.buttonStyle(.borderedProminent)` 主按钮必须显式声明前景色对比度保护（`.hubProminentForeground` / `.foregroundStyle` / `role: .destructive` / `p.danger`）；
9. 共享 Apple 视图中 `Button` / `Menu` 无 `<44pt` 无热区保护的固定尺寸 `.frame(...)`；
10. `Theme.swift` 与 `BotAvatar.swift` 之外禁止硬编码 `Color(hex:)` 调色板字面量（`#1c1c1e` / `#1f1d1b` / `#111110` / `#050505` / `#a6a09a`）；
11. Android UI 中的 `IconButton` / `FilledIconButton` / `FilledTonalIconButton` 与通用交互控件禁止加 `<48.dp` 外层尺寸覆盖或 `<48.dp` 可点击 `Box`；
12. Apple `Palette` 与 Android `Palette` 暗/亮双色对比度分级门禁：中性/状态语义配对（`onAccent/accent`、`text/page|card|formCard`、`text2/page|card`、`busyInk/s1|card`、`stageText/stagePill|stage`、`danger/page`、`#ffffff/swipePinTint` 等）`>= 4.5:1`，`#ffffff/danger >= 3.0:1`，以及 `DESIGN.md` 7 色 `botColors` 品牌底色配 `contrastText` 守住 `>= 2.9:1` 下限；
13. Apple `.buttonStyle(.bordered)` / `.borderedProminent` 按钮/菜单的 `label:` 内禁止包含 `.hubTouchTarget()`，防止 iOS 26 原生胶囊外圈被二次扩撑；
14. macOS 与 iPadOS HIG 守卫（`apple_desktop_ipad_guard_test.go`）：macOS `.sheet` 具备 `.frame(minWidth:minHeight:)` 尺寸约束、共享视图禁止裸写 `44pt`、所有 `.controlSize(...)` 经 `platformControlSize` 分派、全端禁止 `.buttonStyle(.plain)` 假胶囊按钮、`.popover` 按 `compact` 适配、macOS `.commands` 与 iPadOS 快捷键同步、纯图标按钮补齐 `.accessibilityLabel` 与 `.help`；
15. Android Material 3 守卫（`android_m3_guard_test.go`）：业务视图禁止 `Theme.kt`/`BotAvatar` 之外硬编码 `Color(0x...)`、`IconButton`/可点击图片强制具备 TalkBack 描述、Edge-to-Edge 页面接入 `consumeWindowInsets`/底部 sheet 内弹窗关闭冗余 insets、禁止已弃用的 `LocalClipboardManager` 与 `Divider(`。

### 5.2 Web 与 Wails 门禁（`make check-web`，9 项核查）

1. `tokens.css` 浅/深色语义配对（含 `--busy-ink`、`--danger`、`--on-accent-bad`、`--pink-ink`、`--sage-ink`、`--lilac-ink`、`--stage-text`/`--stage-danger-ink`）对比度 `>= 4.5:1`；
2. 所有 CSS `var(--*)` 无未定义引用（阻断 `--text2`/`--line` 等拼写漂移）；
3. `tokens.css` 之外禁止硬编码 hex 色值、禁止 `px` 字号、禁止文本前景色直接使用 `--busy`（须走 `--busy-ink`）；
4. TSX `style={{ ... }}` 禁止静态 hex 与静态 `fontSize`/`padding`/`margin` 字面量；
5. 全局具备 `:focus-visible` 与 `prefers-reduced-motion: reduce`（含无限闪烁/呼吸动效），禁止无 `:focus-visible` 配对的裸 `outline: none`；
6. 桌面可点击控件不低于 `24px`，`@media (max-width: 820px), (pointer: coarse)` 下触控目标 `>= 44px`；
7. TSX 无嵌套 `<button>` 或 `<div role="button">` 嵌套交互控件，所有弹窗/灯箱具备 `role="dialog"` + `aria-modal="true"` + 标题关联，表单控件与 `<img>` 具备完整无障碍标签/替代文本；
8. Wails macOS / Windows 壳层一致性：`macShell.ts` 覆盖 `.stage-topbar`、`DragBar.tsx` 支持 `bothubDrag` 与 `aria-hidden`、`.dsetup-drag` `84px` 左边距且仅在 `html.mac-app` 显示、`.dlg-wrap`/`.dsetup-page`/`.img-lightbox` 具备 `52px` 顶部安全区、`theme-init.js` 无遗留 `bothub.accent` 覆写；Windows `html.win-app` 顶栏安全区、DPI 胶囊行高、窄桌面栅格与滚动条收缩由 `make check-web-layout`（`scripts/web-layout-audit.mjs`）做无头 DOM 几何门禁验证；
9. 跨端图标门禁（`make check-icons`）：校验 Web / Apple / Android 三端图标资源命名、可渲染性与无死链引用。
