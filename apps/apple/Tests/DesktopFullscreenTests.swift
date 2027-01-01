import Foundation
#if canImport(AppKit)
import AppKit; typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit; typealias PlatformImage = UIImage
#endif
@main
enum DesktopFullscreenTests {
    private static var passed = 0; private static var failed = 0; private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == expected { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) } }
    static func main() {
        let s0 = DesktopFullscreenState(); let t1 = DesktopFullscreenReducer.reduce(state: s0, action: .togglePage, supportsDisplay: true, windowIsSystemFullscreen: false); expectEqual(t1.next.mode, .page, "enter page fullscreen"); expectEqual(t1.effect, .none, "page fullscreen does not toggle OS fullscreen"); let t2 = DesktopFullscreenReducer.reduce(state: t1.next, action: .togglePage, supportsDisplay: true, windowIsSystemFullscreen: false); expectEqual(t2.next.mode, .none, "exit page fullscreen"); expectEqual(t2.effect, .none, "exit page fullscreen has no OS effect"); let t3 = DesktopFullscreenReducer.reduce(state: t1.next, action: .toggleDisplay, supportsDisplay: true, windowIsSystemFullscreen: false); expectEqual(t3.next.mode, .display, "enter display fullscreen"); expectEqual(t3.next.enteredSystemByStage, true, "tracks stage-owned system fullscreen"); expectEqual(t3.effect, .enterSystemFullscreen, "requests OS fullscreen"); let t4 = DesktopFullscreenReducer.reduce(state: t3.next, action: .togglePage, supportsDisplay: true, windowIsSystemFullscreen: true); expectEqual(t4.next.mode, .page, "switch from display to page fullscreen")
        expectEqual(t4.next.pendingModeAfterSystemExit, .page, "preserves page mode across OS exit"); expectEqual(t4.effect, .exitSystemFullscreen, "exits OS fullscreen when switching to page"); let t5 = DesktopFullscreenReducer.reduce(state: t4.next, action: .systemFullscreenChanged(false), supportsDisplay: true, windowIsSystemFullscreen: false); expectEqual(t5.next.mode, .page, "stays in page fullscreen after OS exit completes"); expectEqual(t5.next.pendingModeAfterSystemExit, nil, "clears pending mode"); let t6 = DesktopFullscreenReducer.reduce(state: t3.next, action: .systemFullscreenChanged(false), supportsDisplay: true, windowIsSystemFullscreen: false); expectEqual(t6.next.mode, .none, "external OS fullscreen exit returns to normal"); expectEqual(t6.next.enteredSystemByStage, false, "clears stage-owned flag"); let t7 = DesktopFullscreenReducer.reduce(state: s0, action: .toggleDisplay, supportsDisplay: true, windowIsSystemFullscreen: true); expectEqual(t7.next.mode, .display, "enters display mode inside pre-existing fullscreen window"); expectEqual(t7.next.enteredSystemByStage, false, "does not claim ownership of pre-existing fullscreen"); expectEqual(t7.effect, .none, "does not double-toggle NSWindow fullscreen"); let t8 = DesktopFullscreenReducer.reduce(state: t7.next, action: .toggleDisplay, supportsDisplay: true, windowIsSystemFullscreen: true); expectEqual(t8.next.mode, .none, "exits display mode cleanly")
        expectEqual(t8.effect, .none, "preserves user's pre-existing macOS fullscreen window"); let t9 = DesktopFullscreenReducer.reduce(state: t3.next, action: .reset, supportsDisplay: true, windowIsSystemFullscreen: true); expectEqual(t9.next.mode, .none, "reset clears mode"); expectEqual(t9.effect, .exitSystemFullscreen, "reset exits stage-owned OS fullscreen"); let t10 = DesktopFullscreenReducer.reduce(state: s0, action: .toggleDisplay, supportsDisplay: false, windowIsSystemFullscreen: false); expectEqual(t10.next.mode, .page, "iOS/iPadOS falls back to page fullscreen"); expectEqual(t10.effect, .none, "iOS/iPadOS has no OS window fullscreen effect"); let l1 = DesktopFullscreenReducer.reduce(state: s0, action: .landscapeChanged(true), supportsDisplay: false, windowIsSystemFullscreen: false, inCompactLandscape: true); expectEqual(l1.next.mode, .page, "compact landscape auto-enters page fullscreen"); expectEqual(l1.next.autoEnteredByLandscape, true, "tracks landscape auto-entered fullscreen"); expectEqual(l1.next.dismissedLandscapeAuto, false, "not dismissed on auto-enter"); let l2 = DesktopFullscreenReducer.reduce(state: l1.next, action: .landscapeChanged(false), supportsDisplay: false, windowIsSystemFullscreen: false, inCompactLandscape: false); expectEqual(l2.next.mode, .none, "rotating back to portrait exits auto-entered fullscreen"); expectEqual(l2.next.autoEnteredByLandscape, false, "clears auto-entered flag")
        let l3 = DesktopFullscreenReducer.reduce(state: l1.next, action: .togglePage, supportsDisplay: false, windowIsSystemFullscreen: false, inCompactLandscape: true); expectEqual(l3.next.mode, .none, "manual exit in compact landscape exits fullscreen"); expectEqual(l3.next.dismissedLandscapeAuto, true, "remembers manual dismiss during current landscape stay"); let l4 = DesktopFullscreenReducer.reduce(state: l3.next, action: .landscapeChanged(true), supportsDisplay: false, windowIsSystemFullscreen: false, inCompactLandscape: true); expectEqual(l4.next.mode, .none, "does not immediately re-enter fullscreen after manual exit in landscape"); let l5 = DesktopFullscreenReducer.reduce(state: l4.next, action: .landscapeChanged(false), supportsDisplay: false, windowIsSystemFullscreen: false, inCompactLandscape: false); expectEqual(l5.next.dismissedLandscapeAuto, false, "returning to portrait resets landscape dismiss flag"); let l6 = DesktopFullscreenReducer.reduce(state: l5.next, action: .landscapeChanged(true), supportsDisplay: false, windowIsSystemFullscreen: false, inCompactLandscape: true)
        expectEqual(l6.next.mode, .page, "re-entering landscape after portrait auto-enters fullscreen again"); let m1 = DesktopFullscreenReducer.reduce(state: s0, action: .togglePage, supportsDisplay: false, windowIsSystemFullscreen: false, inCompactLandscape: false); let m2 = DesktopFullscreenReducer.reduce(state: m1.next, action: .landscapeChanged(true), supportsDisplay: false, windowIsSystemFullscreen: false, inCompactLandscape: true); let m3 = DesktopFullscreenReducer.reduce(state: m2.next, action: .landscapeChanged(false), supportsDisplay: false, windowIsSystemFullscreen: false, inCompactLandscape: false); expectEqual(m3.next.mode, .page, "manual fullscreen in portrait stays fullscreen after landscape round-trip"); expectEqual(m3.next.autoEnteredByLandscape, false, "manual fullscreen does not become auto-entered"); let splitTask = BotTask(id: "tsk_split", botId: "ops", kind: "desktop", title: "Tailscale", prompt: "Update Tailscale", status: "waiting_takeover", deviceId: "predator-a0c1", placement: TaskPlacementView(mode: "split_remote_tools", agentHostId: "predator-a0c1", targetDeviceId: "luks-macbook-pro"))
        let toWithTarget = TakeoverRequest(id: "to1", target: "luks-macbook-pro", botId: "ops", taskId: "tsk_split", deviceId: "predator-a0c1"); expectEqual(StageStateOps.resolveTakeoverTarget(takeover: toWithTarget, task: splitTask), "luks-macbook-pro", "explicit takeover target wins"); let toWithDeviceOnly = TakeoverRequest(id: "to2", target: " ", botId: "ops", taskId: "tsk_split", deviceId: "luks-macbook-pro"); expectEqual(StageStateOps.resolveTakeoverTarget(takeover: toWithDeviceOnly, task: splitTask), "luks-macbook-pro", "blank takeover target falls back to takeover deviceId"); let toEmpty = TakeoverRequest(id: "to3", target: "", botId: "ops", taskId: "tsk_split", deviceId: nil); expectEqual(StageStateOps.resolveTakeoverTarget(takeover: toEmpty, task: splitTask), "luks-macbook-pro", "split task falls back to placement targetDeviceId instead of brain deviceId"); expectEqual(StageStateOps.resolveTakeoverTarget(takeover: nil, task: nil), "local", "nil takeover and task default to local")
        let toLocalFallback = TakeoverRequest(id: "to4", target: "local", botId: "ops", taskId: "tsk_split", deviceId: "local")
        expectEqual(StageStateOps.resolveTakeoverTarget(takeover: toLocalFallback, task: splitTask), "luks-macbook-pro", "non-local task target overrides local takeover target")
        let desktopTargets = [
            DesktopTarget(id: "host:predator-a0c1", canonicalId: "predator-a0c1", name: "Predator", local: false, hostId: "predator-a0c1"),
            DesktopTarget(id: "host:mac-mini", canonicalId: "mac-mini", name: "Mac mini", local: true, isSelf: true, hostId: "mac-mini")
        ]
        let nodes = [NodeInfo(id: "luks-macbook-pro", name: "MacBook Pro")]
        let toExplicitName = TakeoverRequest(id: "to5", target: "predator-a0c1", targetName: "Predator Custom", botId: "ops")
        expectEqual(StageStateOps.resolveTakeoverDeviceName(takeover: toExplicitName, task: splitTask, desktopTargets: desktopTargets, nodes: nodes, selfDeviceName: "Mac mini"), "Predator Custom", "explicit takeover targetName wins")
        let toMatchedDesktop = TakeoverRequest(id: "to6", target: "predator-a0c1", botId: "ops")
        expectEqual(StageStateOps.resolveTakeoverDeviceName(takeover: toMatchedDesktop, task: nil, desktopTargets: desktopTargets, nodes: nodes, selfDeviceName: "Mac mini"), "Predator", "desktopTargets match resolves device name")
        let toMatchedNode = TakeoverRequest(id: "to7", target: "luks-macbook-pro", botId: "ops")
        expectEqual(StageStateOps.resolveTakeoverDeviceName(takeover: toMatchedNode, task: nil, desktopTargets: desktopTargets, nodes: nodes, selfDeviceName: "Mac mini"), "MacBook Pro", "nodes match resolves device name")
        let placementTask = BotTask(id: "tsk_p", botId: "ops", kind: "desktop", prompt: "go", status: "waiting_takeover", placement: TaskPlacementView(mode: "split", targetDeviceId: "win-box", targetDeviceName: "Windows Box"))
        expectEqual(StageStateOps.resolveTakeoverDeviceName(takeover: nil, task: placementTask, desktopTargets: desktopTargets, nodes: nodes, selfDeviceName: "Mac mini"), "Windows Box", "placement targetDeviceName fallback")
        expectEqual(StageStateOps.resolveTakeoverDeviceName(takeover: TakeoverRequest(id: "to8", target: "host:unknown-node", botId: "ops"), task: nil), "unknown-node", "raw non-local target strips host prefix")
        expectEqual(StageStateOps.matchesTakeoverTarget("host:predator-a0c1", "predator-a0c1", desktopTargets: desktopTargets, selfHostId: "mac-mini"), true, "host prefix canonical equivalence")
        expectEqual(StageStateOps.matchesTakeoverTarget("local", "host:mac-mini", desktopTargets: desktopTargets, selfHostId: "mac-mini"), true, "local matches selfHostId desktop target")
        expectEqual(StageStateOps.matchesTakeoverTarget("predator-a0c1", "luks-macbook-pro", desktopTargets: desktopTargets, selfHostId: "mac-mini"), false, "distinct remote targets do not match")
        var tabState = BotStageState(tabs: [StageStateOps.desktopTab(target: "local", title: "Local"), StageStateOps.desktopTab(target: "predator", title: "Predator")], activeTabId: "desktop")
        tabState = StageStateOps.replaceTab(tabState, oldTabId: "desktop", with: StageStateOps.desktopTab(target: "predator", title: "Predator"))
        expectEqual(tabState.tabs.count, 1, "replaceTab deduplicates when switching onto existing desktop target tab")
        expectEqual(tabState.activeTabId, "desktop:predator", "replaceTab activates deduplicated desktop target tab")
        let htmlMedia = MessageMedia(id: "med_1798431373886_a8c99891.html", kind: "file", url: "/api/media/med_1798431373886_a8c99891.html", mimeType: "text/html; charset=utf-8", name: "pebble-chat-motion-preview.html", alt: nil, size: 139025)
        let pendingHTML = MessageMedia(id: "pending_att_1", kind: "file", url: "/api/media/pending_att_1", mimeType: "text/html", name: "draft.html", alt: nil, size: 100)
        let zipMedia = MessageMedia(id: "med_1_abcd.zip", kind: "file", url: "/api/media/med_1_abcd.zip", mimeType: "application/zip", name: "bundle.zip", alt: nil, size: 100)
        expectEqual(htmlMedia.isHTMLAttachment, true, "html attachment detected")
        expectEqual(pendingHTML.isHTMLAttachment, false, "pending outbox html not opened in stage")
        expectEqual(zipMedia.isHTMLAttachment, false, "zip attachment not html")
        let mediaTab = StageStateOps.mediaFileTab(media: htmlMedia, botId: "forge")
        expectEqual(mediaTab.id, "media:med_1798431373886_a8c99891.html", "media tab id")
        expectEqual(mediaTab.kind, .file, "media tab kind")
        expectEqual(mediaTab.title, "pebble-chat-motion-preview.html", "media tab title")
        expectEqual(mediaTab.url, "/api/media/med_1798431373886_a8c99891.html", "media tab url")
        expectEqual(mediaTab.isMediaFile, true, "media tab recognized")
        expectEqual(StageStateOps.fileTab(path: "docs/index.html").isMediaFile, false, "workspace file tab not media")
        let fromRef = StageStateOps.tab(from: StageRef(id: "media:med_1798431373886_a8c99891.html", kind: "file", title: "pebble-chat-motion-preview.html", path: "pebble-chat-motion-preview.html", url: "/api/media/med_1798431373886_a8c99891.html"), botId: "forge", filesTitle: "Files", desktopTitle: "Desktop", newTabTitle: "New Tab")
        expectEqual(fromRef.isMediaFile, true, "stageRef preserves media file url")
        expectEqual(StageStateOps.shouldUseFullscreenMediaPreview(compact: true, verticalIsCompact: false), true, "compact iPhone portrait uses fullscreen media preview")
        expectEqual(StageStateOps.shouldUseFullscreenMediaPreview(compact: false, verticalIsCompact: true), true, "iPhone landscape uses fullscreen media preview")
        expectEqual(StageStateOps.shouldUseFullscreenMediaPreview(compact: false, verticalIsCompact: false), false, "macOS and wide iPad keep Stage tab preview")
        let pres = FullscreenMediaPreviewPresentation(botId: "forge", media: htmlMedia)
        expectEqual(pres.id, "forge:med_1798431373886_a8c99891.html", "fullscreen preview id")
        expectEqual(pres.title, "pebble-chat-motion-preview.html", "fullscreen preview title")
        expectEqual(pres.url, "/api/media/med_1798431373886_a8c99891.html", "fullscreen preview url")
        // ChatCardAction payload Codable/Hashable + takeover_open_desktop target normalization
        let cardActionJSON = Data("""
        {"id":"open_desktop","label":"Take over","style":"primary","kind":"takeover_open_desktop","payload":{"target":"local","originHostId":"predator-a0c1","botId":"ops","takeoverId":"to_99","taskId":"tsk_split"}}
        """.utf8)
        let decodedAction = try! JSONDecoder().decode(ChatCardAction.self, from: cardActionJSON)
        expectEqual(decodedAction.kind, "takeover_open_desktop", "action kind decoded")
        expectEqual(decodedAction.payload?["target"]?.stringValue, "local", "payload target decoded")
        expectEqual(decodedAction.payload?["originHostId"]?.stringValue, "predator-a0c1", "payload originHostId decoded")
        expectEqual(decodedAction.payload?["botId"]?.stringValue, "ops", "payload botId decoded")
        expectEqual(decodedAction.payload?["takeoverId"]?.stringValue, "to_99", "payload takeoverId decoded")
        expectEqual(decodedAction.payload?["taskId"]?.stringValue, "tsk_split", "payload taskId decoded")
        let legacyAction = try! JSONDecoder().decode(ChatCardAction.self, from: Data(#"{"id":"ok","label":"OK"}"#.utf8))
        expectEqual(legacyAction.payload == nil, true, "legacy action without payload decodes cleanly")
        expectEqual(Set([decodedAction, legacyAction]).count, 2, "ChatCardAction remains Hashable")
        expectEqual(
            StageStateOps.resolveTakeoverActionTarget(payload: decodedAction.payload, desktopTargets: desktopTargets, selfHostId: "mac-mini"),
            "host:predator-a0c1",
            "local target with remote originHostId resolves to matched remote desktopTarget id"
        )
        expectEqual(
            StageStateOps.resolveTakeoverActionTarget(payload: decodedAction.payload, desktopTargets: [], selfHostId: "mac-mini"),
            "host:predator-a0c1",
            "local target with remote originHostId falls back to host:<originHostId>"
        )
        expectEqual(
            StageStateOps.resolveTakeoverActionTarget(payload: ["target": .string("local"), "originHostId": .string("mac-mini")], desktopTargets: [], selfHostId: "mac-mini"),
            "local",
            "local target with self originHostId stays local"
        )
        expectEqual(
            StageStateOps.resolveTakeoverActionTarget(payload: ["target": .string("local"), "deviceId": .string("luks-macbook-pro"), "originHostId": .string("mac-mini")], desktopTargets: desktopTargets, selfHostId: "mac-mini"),
            "luks-macbook-pro",
            "non-local deviceId takes precedence over local target and originHostId"
        )
        expectEqual(
            StageStateOps.resolveTakeoverActionTarget(payload: ["target": .string("local:virtual:1"), "originHostId": .string("predator-a0c1")], desktopTargets: desktopTargets, selfHostId: "mac-mini"),
            "host:predator-a0c1:virtual:1",
            "remote local:virtual target rewrites host prefix using originHostId"
        )
        expectEqual(
            StageStateOps.resolveTakeoverActionTarget(payload: ["target": .string("virtual:beacon"), "originHostId": .string("predator-a0c1")], desktopTargets: desktopTargets, selfHostId: "mac-mini"),
            "host:predator-a0c1:virtual:beacon",
            "remote bare virtual target rewrites host prefix using originHostId"
        )
        expectEqual(
            StageStateOps.resolveTakeoverActionTarget(payload: ["target": .string("virtual:beacon"), "originHostId": .string("mac-mini")], desktopTargets: desktopTargets, selfHostId: "mac-mini"),
            "virtual:beacon",
            "self bare virtual target stays local virtual slot"
        )
        expectEqual(
            StageStateOps.resolveTakeoverPayloadDeviceName(payload: decodedAction.payload, desktopTargets: desktopTargets, nodes: nodes, selfDeviceName: "Mac mini", selfHostId: "mac-mini"),
            "Predator",
            "payload device name resolves through desktopTargets"
        )
        expectEqual(StageStateOps.isLongTakeoverReason("Complete 2FA verification in Chrome and click Resume."), false, "typical 1-3 line takeover reason is not collapsed")
        expectEqual(StageStateOps.isLongTakeoverReason(String(repeating: "a", count: 161)), true, "essay >160 chars enables expand toggle")
        expectEqual(StageStateOps.isLongTakeoverReason("line1\nline2\nline3\nline4"), true, "multi-paragraph >=3 newlines enables expand toggle")
        // Same-source takeover deduplication between top banner and bottom task dock
        let dockTakeoverTask = BotTask(id: "tsk_to_1", botId: "b1", kind: "desktop", title: "Virtual Screen Login", prompt: "login", status: "waiting_takeover", deviceId: "host:mac:virtual:1")
        let dockSecondTakeoverTask = BotTask(id: "tsk_to_2", botId: "b1", kind: "desktop", title: "Second Screen", prompt: "login 2", status: "waiting_takeover", deviceId: "host:mac:virtual:2")
        let dockApprovalTask = BotTask(id: "tsk_appr", botId: "b1", kind: "desktop", title: "Approve Desktop Tool", prompt: "approve", status: "waiting_approval", deviceId: "host:mac:virtual:1")
        let topBannerTo = TakeoverRequest(id: "to_1", target: "host:mac:virtual:1", botId: "b1", taskId: "tsk_to_1", reason: "Finish CAPTCHA")
        let otherBotTo = TakeoverRequest(id: "to_other", target: "local", botId: "b2", taskId: "tsk_other", reason: "Other bot")
        let secondBannerTo = TakeoverRequest(id: "to_2", target: "host:mac:virtual:2", botId: "b1", taskId: "tsk_to_2", reason: "2FA")
        let botLevelTo = TakeoverRequest(id: "to_bot", target: "host:mac:virtual:1", botId: "b1", taskId: nil, reason: "Manual login")
        expectEqual(StageStateOps.selectChatBannerTakeover(takeovers: [otherBotTo, topBannerTo], botId: "b1")?.id, "to_1", "top banner prefers active bot takeover")
        expectEqual(StageStateOps.selectChatBannerTakeover(takeovers: [otherBotTo], botId: "b1")?.id, "to_other", "top banner falls back to first takeover")
        expectEqual(StageStateOps.selectChatBannerTakeover(takeovers: [], botId: "b1")?.id, nil, "empty takeovers returns nil")
        expectEqual(StageStateOps.visibleBlockedTasksForDock(blockedTasks: [dockTakeoverTask], takeovers: [topBannerTo], botId: "b1").map(\.id), [], "same-source takeover task hidden from bottom dock")
        expectEqual(StageStateOps.visibleBlockedTasksForDock(blockedTasks: [dockTakeoverTask, dockApprovalTask], takeovers: [topBannerTo], botId: "b1").map(\.id), ["tsk_appr"], "non-takeover desktop task remains visible in bottom dock")
        expectEqual(StageStateOps.visibleBlockedTasksForDock(blockedTasks: [dockTakeoverTask, dockSecondTakeoverTask], takeovers: [topBannerTo, secondBannerTo], botId: "b1").map(\.id), ["tsk_to_2"], "distinct takeover task not on top banner remains visible")
        expectEqual(StageStateOps.visibleBlockedTasksForDock(blockedTasks: [dockTakeoverTask], takeovers: [botLevelTo], botId: "b1").map(\.id), [], "bot-level takeover hides same-bot waiting_takeover task")
        expectEqual(StageStateOps.visibleBlockedTasksForDock(blockedTasks: [dockTakeoverTask], takeovers: [botLevelTo, topBannerTo], botId: "b1").map(\.id), ["tsk_to_1"], "bot-level top takeover does not hide task explicitly owned by another takeover")
        expectEqual(StageStateOps.visibleBlockedTasksForDock(blockedTasks: [dockTakeoverTask], takeovers: [], botId: "b1").map(\.id), ["tsk_to_1"], "empty takeovers keeps waiting_takeover task visible")
        expectEqual(StageStateOps.visibleBlockedTasksForDock(blockedTasks: [dockTakeoverTask], takeovers: [otherBotTo], botId: "b1").map(\.id), ["tsk_to_1"], "other-bot takeover does not hide active bot takeover task")
        // Slim default-collapsed takeover banner presentation model (mobile compact vs wide desktop)
        let longTakeoverReason = "Complete auth at https://example.com/auth/callback?file=/Users/dev/long/path\nLine 2\nLine 3"
        let mobileCollapsed = StageStateOps.buildChatTakeoverBannerModel(titleBase: "人工接管", deviceName: "Mac mini 虚拟屏", botName: "OpsBot", takeoverBotId: "ops", activeBotId: "ops", reason: longTakeoverReason, compact: true, expanded: false)
        expectEqual(mobileCollapsed.headerTitle, "人工接管", "mobile collapsed shows only short title")
        expectEqual(mobileCollapsed.canExpand, true, "mobile collapsed is expandable")
        expectEqual(mobileCollapsed.showExpandedDetails, false, "mobile collapsed hides details")
        expectEqual(mobileCollapsed.showReason, false, "mobile collapsed hides reason and URLs")
        expectEqual(mobileCollapsed.showHeaderActions, true, "mobile collapsed keeps Resume + Handle on top row")
        expectEqual(mobileCollapsed.showHeaderCancel, false, "mobile collapsed tucks Cancel into expanded view")
        expectEqual(mobileCollapsed.showExpandedActions, false, "mobile collapsed does not duplicate action row")
        let mobileExpanded = StageStateOps.buildChatTakeoverBannerModel(titleBase: "人工接管", deviceName: "Mac mini 虚拟屏", botName: "OtherBot", takeoverBotId: "other", activeBotId: "ops", reason: longTakeoverReason, compact: true, expanded: true)
        expectEqual(mobileExpanded.deviceInfo, "Mac mini 虚拟屏 · OtherBot", "mobile expanded includes full device and cross-bot info")
        expectEqual(mobileExpanded.showExpandedDetails, true, "mobile expanded reveals detail section")
        expectEqual(mobileExpanded.showExpandedDeviceInfo, true, "mobile expanded shows device/screen line")
        expectEqual(mobileExpanded.showReason, true, "mobile expanded shows full reason")
        expectEqual(mobileExpanded.showHeaderActions, false, "mobile expanded moves action group to expanded bottom row")
        expectEqual(mobileExpanded.showExpandedActions, true, "mobile expanded shows full 3-button action group")
        let wideCollapsed = StageStateOps.buildChatTakeoverBannerModel(titleBase: "人工接管", deviceName: "Mac mini 虚拟屏", botName: "OpsBot", takeoverBotId: "ops", activeBotId: "ops", reason: longTakeoverReason, compact: false, expanded: false)
        expectEqual(wideCollapsed.headerTitle, "人工接管 · Mac mini 虚拟屏", "desktop collapsed shows title + device/screen name on 1 line")
        expectEqual(wideCollapsed.showExpandedDetails, false, "desktop collapsed hides reason")
        expectEqual(wideCollapsed.showHeaderActions, true, "desktop collapsed shows top row actions")
        expectEqual(wideCollapsed.showHeaderCancel, true, "desktop collapsed keeps Cancel + Resume + Handle on 1 line")
        expectEqual(wideCollapsed.showExpandedActions, false, "desktop collapsed does not show duplicate bottom action row")
        let wideExpanded = StageStateOps.buildChatTakeoverBannerModel(titleBase: "人工接管", deviceName: "Mac mini 虚拟屏", botName: "OpsBot", takeoverBotId: "ops", activeBotId: "ops", reason: longTakeoverReason, compact: false, expanded: true)
        expectEqual(wideExpanded.showExpandedDetails, true, "desktop expanded reveals detail section")
        expectEqual(wideExpanded.showExpandedDeviceInfo, false, "desktop expanded unwraps header title instead of duplicating device line")
        expectEqual(wideExpanded.showReason, true, "desktop expanded shows full multi-line reason")
        expectEqual(wideExpanded.showHeaderActions, true, "desktop expanded keeps all 3 actions in top row")
        expectEqual(wideExpanded.showHeaderCancel, true, "desktop expanded keeps Cancel in top row")
        expectEqual(wideExpanded.showExpandedActions, false, "desktop expanded does not duplicate action row")
        if failed > 0 { fputs("DesktopFullscreenTests: \(passed) passed, \(failed) failed\n", stderr); exit(1) }; print("DesktopFullscreenTests: \(passed) passed, 0 failed")
    }
}
