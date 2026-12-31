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
        if failed > 0 { fputs("DesktopFullscreenTests: \(passed) passed, \(failed) failed\n", stderr); exit(1) }; print("DesktopFullscreenTests: \(passed) passed, 0 failed")
    }
}
