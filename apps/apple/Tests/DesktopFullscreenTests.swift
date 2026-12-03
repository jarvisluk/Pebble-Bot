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
        // 1. Toggle page fullscreen on and off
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

        // 2. Enter display fullscreen from page fullscreen, then switch directly back to page fullscreen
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

        // 3. External OS exit from display fullscreen restores normal mode
        let t6 = DesktopFullscreenReducer.reduce(
            state: t3.next,
            action: .systemFullscreenChanged(false),
            supportsDisplay: true,
            windowIsSystemFullscreen: false
        )
        expectEqual(t6.next.mode, .none, "external OS fullscreen exit returns to normal")
        expectEqual(t6.next.enteredSystemByStage, false, "clears stage-owned flag")

        // 4. Pre-existing macOS fullscreen window is not force-exited when leaving display fullscreen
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

        // 5. Reset exits stage-owned system fullscreen
        let t9 = DesktopFullscreenReducer.reduce(
            state: t3.next,
            action: .reset,
            supportsDisplay: true,
            windowIsSystemFullscreen: true
        )
        expectEqual(t9.next.mode, .none, "reset clears mode")
        expectEqual(t9.effect, .exitSystemFullscreen, "reset exits stage-owned OS fullscreen")

        // 6. Platforms without display fullscreen fall back cleanly to page fullscreen
        let t10 = DesktopFullscreenReducer.reduce(
            state: s0,
            action: .toggleDisplay,
            supportsDisplay: false,
            windowIsSystemFullscreen: false
        )
        expectEqual(t10.next.mode, .page, "iOS/iPadOS falls back to page fullscreen")
        expectEqual(t10.effect, .none, "iOS/iPadOS has no OS window fullscreen effect")

        if failed > 0 {
            fputs("DesktopFullscreenTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("DesktopFullscreenTests: \(passed) passed, 0 failed")
    }
}
