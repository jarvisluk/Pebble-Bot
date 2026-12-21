#if os(macOS)
import AppKit
#endif
import CoreGraphics
import Foundation

@main
enum DesktopWindowSizingTests {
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

    private static func expectTrue(
        _ condition: Bool,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if condition {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n", stderr)
        }
    }

    static func main() {
        let laptop = CGRect(x: 0, y: 0, width: 1728, height: 1080)
        let smallDisplay = CGRect(x: 0, y: 0, width: 1024, height: 640)
        let largeMonitor = CGRect(x: 0, y: 0, width: 2560, height: 1415)

        // 1. Exact 1:1 when remote frame fits inside visibleFrame * 0.92
        let exact = DesktopWindowSizing.initialOneToOneSize(
            videoWidth: 1280,
            videoHeight: 720,
            visibleFrame: laptop
        )
        expectEqual(exact, CGSize(width: 1280, height: 720), "exact 1:1 size when frame fits")

        // 2. Proportional clamp when remote frame exceeds visibleFrame * 0.92
        let clamped4k = DesktopWindowSizing.initialOneToOneSize(
            videoWidth: 3840,
            videoHeight: 2160,
            visibleFrame: laptop
        )
        let maxLaptopW = floor(laptop.width * 0.92)
        let maxLaptopH = floor(laptop.height * 0.92)
        expectTrue(clamped4k.width <= maxLaptopW, "4K clamped width fits laptop visibleFrame")
        expectTrue(clamped4k.height <= maxLaptopH, "4K clamped height fits laptop visibleFrame")
        let ratio4k = clamped4k.width / clamped4k.height
        expectTrue(abs(ratio4k - (16.0 / 9.0)) < 0.02, "4K clamp preserves 16:9 ratio")

        // 3. Portrait remote display clamps cleanly to height
        let portrait = DesktopWindowSizing.initialOneToOneSize(
            videoWidth: 1080,
            videoHeight: 1920,
            visibleFrame: laptop
        )
        expectTrue(portrait.height <= maxLaptopH, "portrait height clamped to laptop visibleFrame")
        expectTrue(abs((portrait.width / portrait.height) - (9.0 / 16.0)) < 0.02, "portrait preserves 9:16 ratio")

        // 4. Fallback size when remote resolution not yet known
        let fallback = DesktopWindowSizing.initialOneToOneSize(
            videoWidth: 0,
            videoHeight: 0,
            visibleFrame: laptop
        )
        expectEqual(fallback, CGSize(width: 1280, height: 720), "0x0 falls back to 1280x720")

        // 5. Saved manual resize precedence over default 1:1 size
        let manual = CGSize(width: 980, height: 610)
        let resolvedManual = DesktopWindowSizing.resolveWindowSize(
            savedSize: manual,
            videoWidth: 3840,
            videoHeight: 2160,
            visibleFrame: largeMonitor
        )
        expectEqual(resolvedManual, manual, "saved manual resize wins over 1:1 default")

        // 6. Saved manual resize clamped when reopened on a smaller display
        let bigSaved = CGSize(width: 2100, height: 1200)
        let clampedSaved = DesktopWindowSizing.resolveWindowSize(
            savedSize: bigSaved,
            videoWidth: 3840,
            videoHeight: 2160,
            visibleFrame: smallDisplay
        )
        expectTrue(clampedSaved.width <= floor(smallDisplay.width * 0.92), "saved size width clamped on smaller display")
        expectTrue(clampedSaved.height <= floor(smallDisplay.height * 0.92), "saved size height clamped on smaller display")
        let savedRatio = bigSaved.width / bigSaved.height
        let clampedRatio = clampedSaved.width / clampedSaved.height
        expectTrue(abs(clampedRatio - savedRatio) < 0.02, "clamped saved size preserves user aspect ratio")

        // 7. Centered frame stays strictly inside visibleFrame
        let centered = DesktopWindowSizing.centeredFrame(
            size: CGSize(width: 800, height: 500),
            around: CGPoint(x: 10000, y: -500),
            visibleFrame: smallDisplay
        )
        expectTrue(centered.minX >= smallDisplay.minX && centered.maxX <= smallDisplay.maxX, "centered frame X stays in visibleFrame")
        expectTrue(centered.minY >= smallDisplay.minY && centered.maxY <= smallDisplay.maxY, "centered frame Y stays in visibleFrame")

        // 8. Per-host persistence separation & normalization
        let suiteName = "com.jarvislu.pebble.tests.windowSizing.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let store = DesktopWindowSizeStore(defaults: defaults, keyPrefix: "test.windowSize")
        expectEqual(store.savedSize(forHost: "Mac-Mini"), nil, "initially empty for host A")
        store.saveSize(CGSize(width: 1111, height: 777), forHost: "  Mac-Mini  ")
        store.saveSize(CGSize(width: 1500, height: 900), forHost: "predator")

        expectEqual(store.savedSize(forHost: "mac-mini"), CGSize(width: 1111, height: 777), "normalized host A round-trip")
        expectEqual(store.savedSize(forHost: "PREDATOR"), CGSize(width: 1500, height: 900), "host B stored separately")

        store.saveSize(CGSize(width: -10, height: 0), forHost: "mac-mini")
        expectEqual(store.savedSize(forHost: "mac-mini"), CGSize(width: 1111, height: 777), "invalid size does not overwrite saved size")

        store.clearSize(forHost: "mac-mini")
        expectEqual(store.savedSize(forHost: "mac-mini"), nil, "clear removes only host A")
        expectEqual(store.savedSize(forHost: "predator"), CGSize(width: 1500, height: 900), "clearing host A keeps host B")

        // 9. Empty host key normalizes to "local"
        expectEqual(DesktopWindowSizing.normalizeHostKey("   "), "local", "blank host key normalizes to local")

        // 10. Titlebar-compensated frame/content sizing preserves 1:1 video area in windowed mode
        let content1080 = CGSize(width: 1920, height: 1080)
        let frameWithBar = DesktopWindowSizing.frameSize(forContentSize: content1080, titlebarHeight: 28)
        expectEqual(frameWithBar, CGSize(width: 1920, height: 1108), "outer frame adds titlebar height")
        expectEqual(
            DesktopWindowSizing.contentSize(forFrameSize: frameWithBar, titlebarHeight: 28),
            content1080,
            "content size round-trips cleanly without shrinking video"
        )
        expectEqual(
            DesktopWindowSizing.frameSize(forContentSize: content1080, titlebarHeight: -10),
            content1080,
            "negative titlebar height clamped to 0"
        )
        expectEqual(
            DesktopWindowSizing.frameSize(forContentSize: content1080, titlebarHeight: .nan),
            content1080,
            "non-finite titlebar height clamped to 0"
        )

        // 11. Safe-area inset respected in windowed mode, ignored only in fullscreen
        expectEqual(DesktopWindowSizing.shouldIgnoreSafeArea(isFullScreen: false), false, "windowed mode respects titlebar safe area")
        expectEqual(DesktopWindowSizing.shouldIgnoreSafeArea(isFullScreen: true), true, "fullscreen mode fills edge-to-edge")

        #if os(macOS)
        // 12. AppKit aspect-ratio unlock must restore resizeIncrements to (1, 1) so exiting fullscreen never hits NSWindow.m:1086
        MainActor.assumeIsolated {
            let win = NSWindow(
                contentRect: NSRect(x: 100, y: 100, width: 800, height: 600),
                styleMask: [.titled, .closable, .resizable],
                backing: .buffered,
                defer: false
            )
            DesktopWindowSizing.applyContentAspectRatio(videoWidth: 1920, videoHeight: 1080, unlocked: false, to: win)
            expectEqual(win.contentAspectRatio, NSSize(width: 1920, height: 1080), "1:1 lock sets positive contentAspectRatio")

            DesktopWindowSizing.clearContentAspectRatio(on: win)
            expectEqual(win.contentAspectRatio, .zero, "clearContentAspectRatio resets contentAspectRatio to zero")
            expectEqual(win.resizeIncrements, NSSize(width: 1, height: 1), "clearContentAspectRatio restores resizeIncrements to (1,1)")
            expectEqual(win.contentResizeIncrements, NSSize(width: 1, height: 1), "clearContentAspectRatio restores contentResizeIncrements to (1,1)")

            DesktopWindowSizing.applyContentAspectRatio(videoWidth: 1920, videoHeight: 1080, unlocked: true, to: win)
            expectEqual(win.resizeIncrements, NSSize(width: 1, height: 1), "unlocked applyContentAspectRatio keeps resizeIncrements at (1,1)")

            DesktopWindowSizing.applyContentAspectRatio(videoWidth: 0, videoHeight: 0, unlocked: false, to: win)
            expectEqual(win.resizeIncrements, NSSize(width: 1, height: 1), "zero video dimensions keep resizeIncrements at (1,1)")

            var dismissedImmediately = false
            DesktopWindowSizing.registerRemoteDesktopWindow(win, forHost: "test-host")
            DesktopWindowSizing.dismissRemoteDesktopWindowSafely(hostKey: "test-host") {
                dismissedImmediately = true
            }
            expectTrue(dismissedImmediately, "non-fullscreen remote desktop window dismisses immediately")
            DesktopWindowSizing.unregisterRemoteDesktopWindow(win)
        }
        #endif

        if failed > 0 {
            fputs("DesktopWindowSizingTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("DesktopWindowSizingTests: \(passed) passed, 0 failed")
    }
}
