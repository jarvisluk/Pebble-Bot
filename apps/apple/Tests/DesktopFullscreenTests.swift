import Foundation
#if canImport(AppKit)
import AppKit
typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit
typealias PlatformImage = UIImage
#endif

@main
enum DesktopFullscreenTests {
    private static var passed = 0
    private static var failed = 0

    private static func expectEqual<T: Equatable>(
        _ actual: T,
        _ expected: T,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    static func main() {
        let s0 = DesktopFullscreenState()
        let t1 = DesktopFullscreenReducer.reduce(
            state: s0,
            action: .togglePage,
            supportsDisplay: true,
            windowIsSystemFullscreen: false
        )
        expectEqual(t1.next.mode, .page, "enter page fullscreen")
        expectEqual(t1.effect, .none, "page fullscreen does not toggle OS fullscreen")

        let t2 = DesktopFullscreenReducer.reduce(
            state: t1.next,
            action: .togglePage,
            supportsDisplay: true,
            windowIsSystemFullscreen: false
        )
        expectEqual(t2.next.mode, .none, "exit page fullscreen")
        expectEqual(t2.effect, .none, "exit page fullscreen has no OS effect")

        let t3 = DesktopFullscreenReducer.reduce(
            state: t1.next,
            action: .toggleDisplay,
            supportsDisplay: true,
            windowIsSystemFullscreen: false
        )
        expectEqual(t3.next.mode, .display, "enter display fullscreen")
        expectEqual(t3.next.enteredSystemByStage, true, "tracks stage-owned system fullscreen")
        expectEqual(t3.effect, .enterSystemFullscreen, "requests OS fullscreen")

        let t4 = DesktopFullscreenReducer.reduce(
            state: t3.next,
            action: .togglePage,
            supportsDisplay: true,
            windowIsSystemFullscreen: true
        )
        expectEqual(t4.next.mode, .page, "switch from display to page fullscreen")
        expectEqual(t4.next.pendingModeAfterSystemExit, .page, "preserves page mode across OS exit")
        expectEqual(t4.effect, .exitSystemFullscreen, "exits OS fullscreen when switching to page")

        let t5 = DesktopFullscreenReducer.reduce(
            state: t4.next,
            action: .systemFullscreenChanged(false),
            supportsDisplay: true,
            windowIsSystemFullscreen: false
        )
        expectEqual(t5.next.mode, .page, "stays in page fullscreen after OS exit completes")
        expectEqual(t5.next.pendingModeAfterSystemExit, nil, "clears pending mode")

        let t6 = DesktopFullscreenReducer.reduce(
            state: t3.next,
            action: .systemFullscreenChanged(false),
            supportsDisplay: true,
            windowIsSystemFullscreen: false
        )
        expectEqual(t6.next.mode, .none, "external OS fullscreen exit returns to normal")
        expectEqual(t6.next.enteredSystemByStage, false, "clears stage-owned flag")

        let t7 = DesktopFullscreenReducer.reduce(
            state: s0,
            action: .toggleDisplay,
            supportsDisplay: true,
            windowIsSystemFullscreen: true
        )
        expectEqual(t7.next.mode, .display, "enters display mode inside pre-existing fullscreen window")
        expectEqual(t7.next.enteredSystemByStage, false, "does not claim ownership of pre-existing fullscreen")
        expectEqual(t7.effect, .none, "does not double-toggle NSWindow fullscreen")

        let t8 = DesktopFullscreenReducer.reduce(
            state: t7.next,
            action: .toggleDisplay,
            supportsDisplay: true,
            windowIsSystemFullscreen: true
        )
        expectEqual(t8.next.mode, .none, "exits display mode cleanly")
        expectEqual(t8.effect, .none, "preserves user's pre-existing macOS fullscreen window")

        let t9 = DesktopFullscreenReducer.reduce(
            state: t3.next,
            action: .reset,
            supportsDisplay: true,
            windowIsSystemFullscreen: true
        )
        expectEqual(t9.next.mode, .none, "reset clears mode")
        expectEqual(t9.effect, .exitSystemFullscreen, "reset exits stage-owned OS fullscreen")

        let t10 = DesktopFullscreenReducer.reduce(
            state: s0,
            action: .toggleDisplay,
            supportsDisplay: false,
            windowIsSystemFullscreen: false
        )
        expectEqual(t10.next.mode, .page, "iOS/iPadOS falls back to page fullscreen")
        expectEqual(t10.effect, .none, "iOS/iPadOS has no OS window fullscreen effect")

        let l1 = DesktopFullscreenReducer.reduce(
            state: s0,
            action: .landscapeChanged(true),
            supportsDisplay: false,
            windowIsSystemFullscreen: false,
            inCompactLandscape: true
        )
        expectEqual(l1.next.mode, .page, "compact landscape auto-enters page fullscreen")
        expectEqual(l1.next.autoEnteredByLandscape, true, "tracks landscape auto-entered fullscreen")
        expectEqual(l1.next.dismissedLandscapeAuto, false, "not dismissed on auto-enter")

        let l2 = DesktopFullscreenReducer.reduce(
            state: l1.next,
            action: .landscapeChanged(false),
            supportsDisplay: false,
            windowIsSystemFullscreen: false,
            inCompactLandscape: false
        )
        expectEqual(l2.next.mode, .none, "rotating back to portrait exits auto-entered fullscreen")
        expectEqual(l2.next.autoEnteredByLandscape, false, "clears auto-entered flag")

        let l3 = DesktopFullscreenReducer.reduce(
            state: l1.next,
            action: .togglePage,
            supportsDisplay: false,
            windowIsSystemFullscreen: false,
            inCompactLandscape: true
        )
        expectEqual(l3.next.mode, .none, "manual exit in compact landscape exits fullscreen")
        expectEqual(l3.next.dismissedLandscapeAuto, true, "remembers manual dismiss during current landscape stay")

        let l4 = DesktopFullscreenReducer.reduce(
            state: l3.next,
            action: .landscapeChanged(true),
            supportsDisplay: false,
            windowIsSystemFullscreen: false,
            inCompactLandscape: true
        )
        expectEqual(l4.next.mode, .none, "does not immediately re-enter fullscreen after manual exit in landscape")

        let l5 = DesktopFullscreenReducer.reduce(
            state: l4.next,
            action: .landscapeChanged(false),
            supportsDisplay: false,
            windowIsSystemFullscreen: false,
            inCompactLandscape: false
        )
        expectEqual(l5.next.dismissedLandscapeAuto, false, "returning to portrait resets landscape dismiss flag")

        let l6 = DesktopFullscreenReducer.reduce(
            state: l5.next,
            action: .landscapeChanged(true),
            supportsDisplay: false,
            windowIsSystemFullscreen: false,
            inCompactLandscape: true
        )
        expectEqual(l6.next.mode, .page, "re-entering landscape after portrait auto-enters fullscreen again")

        let m1 = DesktopFullscreenReducer.reduce(
            state: s0,
            action: .togglePage,
            supportsDisplay: false,
            windowIsSystemFullscreen: false,
            inCompactLandscape: false
        )
        let m2 = DesktopFullscreenReducer.reduce(
            state: m1.next,
            action: .landscapeChanged(true),
            supportsDisplay: false,
            windowIsSystemFullscreen: false,
            inCompactLandscape: true
        )
        let m3 = DesktopFullscreenReducer.reduce(
            state: m2.next,
            action: .landscapeChanged(false),
            supportsDisplay: false,
            windowIsSystemFullscreen: false,
            inCompactLandscape: false
        )
        expectEqual(m3.next.mode, .page, "manual fullscreen in portrait stays fullscreen after landscape round-trip")
        expectEqual(m3.next.autoEnteredByLandscape, false, "manual fullscreen does not become auto-entered")

        let splitTask = BotTask(
            id: "tsk_split",
            botId: "ops",
            kind: "desktop",
            title: "Tailscale",
            prompt: "Update Tailscale",
            status: "waiting_takeover",
            deviceId: "predator-a0c1",
            placement: TaskPlacementView(
                mode: "split_remote_tools",
                agentHostId: "predator-a0c1",
                targetDeviceId: "luks-macbook-pro"
            )
        )
        let toWithTarget = TakeoverRequest(id: "to1", target: "luks-macbook-pro", botId: "ops", taskId: "tsk_split", deviceId: "predator-a0c1")
        expectEqual(StageStateOps.resolveTakeoverTarget(takeover: toWithTarget, task: splitTask), "luks-macbook-pro", "explicit takeover target wins")
        let toWithDeviceOnly = TakeoverRequest(id: "to2", target: " ", botId: "ops", taskId: "tsk_split", deviceId: "luks-macbook-pro")
        expectEqual(StageStateOps.resolveTakeoverTarget(takeover: toWithDeviceOnly, task: splitTask), "luks-macbook-pro", "blank takeover target falls back to takeover deviceId")
        let toEmpty = TakeoverRequest(id: "to3", target: "", botId: "ops", taskId: "tsk_split", deviceId: nil)
        expectEqual(StageStateOps.resolveTakeoverTarget(takeover: toEmpty, task: splitTask), "luks-macbook-pro", "split task falls back to placement targetDeviceId instead of brain deviceId")
        expectEqual(StageStateOps.resolveTakeoverTarget(takeover: nil, task: nil), "local", "nil takeover and task default to local")

        if failed > 0 {
            fputs("DesktopFullscreenTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("DesktopFullscreenTests: \(passed) passed, 0 failed")
    }
}
