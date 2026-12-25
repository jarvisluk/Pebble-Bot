#if os(macOS)
import AppKit
import SwiftUI
#endif
import CoreGraphics
import Foundation

@main
enum MacWindowFrameStoreTests {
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

    static func main() throws {
        let primaryScreen = CGRect(x: 0, y: 0, width: 1728, height: 1080)
        let secondaryScreen = CGRect(x: 1728, y: 0, width: 2560, height: 1415)
        let smallLaptop = CGRect(x: 0, y: 0, width: 1280, height: 760)

        // 1. No saved frame defaults to 1220x780 centered on primary display (never shrunk to minSize 760x540).
        let fresh = MacWindowFramePolicy.resolveFrame(
            saved: nil,
            defaultSize: MacWindowFramePolicy.defaultMainSize,
            minSize: MacWindowFramePolicy.minMainSize,
            availableVisibleFrames: [primaryScreen],
            fallbackVisibleFrame: primaryScreen
        )
        expectEqual(fresh.frame.size, CGSize(width: 1220, height: 780), "default_main_size_preserved")
        expectEqual(fresh.shouldCenter, true, "default_main_frame_should_center")
        expectTrue(fresh.frame.minX >= primaryScreen.minX && fresh.frame.maxX <= primaryScreen.maxX, "default_main_x_in_bounds")
        expectTrue(fresh.frame.minY >= primaryScreen.minY && fresh.frame.maxY <= primaryScreen.maxY, "default_main_y_in_bounds")

        // 2. Saved frame persists across UserDefaults reload (simulated app restart).
        let suiteName = "com.jarvislu.pebble.tests.windowFrame.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let storeA = MacWindowFrameStore(defaults: defaults)
        expectEqual(storeA.loadMainFrame(), nil, "initially_no_saved_main_frame")

        let customFrame = CGRect(x: 145, y: 120, width: 1380, height: 860)
        storeA.saveMainFrame(customFrame)

        // Fresh store instance reading from the same UserDefaults simulates full App restart.
        let storeB = MacWindowFrameStore(defaults: defaults)
        expectEqual(storeB.loadMainFrame(), customFrame, "saved_main_frame_survives_restart")

        let restored = MacWindowFramePolicy.resolveFrame(
            saved: storeB.loadMainFrame(),
            defaultSize: MacWindowFramePolicy.defaultMainSize,
            minSize: MacWindowFramePolicy.minMainSize,
            availableVisibleFrames: [primaryScreen],
            fallbackVisibleFrame: primaryScreen
        )
        expectEqual(restored.frame, customFrame, "restored_main_frame_exact_match")
        expectEqual(restored.shouldCenter, false, "restored_main_frame_does_not_recenter")

        // 3. Multi-monitor: window saved on secondary display stays on secondary display.
        let onSecondary = CGRect(x: 2000, y: 180, width: 1600, height: 980)
        let resolvedSecondary = MacWindowFramePolicy.resolveFrame(
            saved: onSecondary,
            defaultSize: MacWindowFramePolicy.defaultMainSize,
            minSize: MacWindowFramePolicy.minMainSize,
            availableVisibleFrames: [primaryScreen, secondaryScreen],
            fallbackVisibleFrame: primaryScreen
        )
        expectEqual(resolvedSecondary.frame, onSecondary, "secondary_display_frame_preserved")
        expectEqual(resolvedSecondary.shouldCenter, false, "secondary_display_not_recentered")

        // 4. External display unplugged: saved frame off-screen moves safely onto primary display while keeping preferred size (clamped).
        let afterUnplug = MacWindowFramePolicy.resolveFrame(
            saved: onSecondary,
            defaultSize: MacWindowFramePolicy.defaultMainSize,
            minSize: MacWindowFramePolicy.minMainSize,
            availableVisibleFrames: [primaryScreen],
            fallbackVisibleFrame: primaryScreen
        )
        expectEqual(afterUnplug.frame.size, CGSize(width: 1600, height: 980), "unplugged_display_preserves_fitting_size")
        expectTrue(primaryScreen.contains(afterUnplug.frame), "unplugged_display_frame_fully_inside_primary")

        // 5. Saved oversized frame on smaller screen clamps size and origin safely inside visibleFrame.
        let hugeSaved = CGRect(x: 900, y: 500, width: 2000, height: 1100)
        let clampedSmall = MacWindowFramePolicy.resolveFrame(
            saved: hugeSaved,
            defaultSize: MacWindowFramePolicy.defaultMainSize,
            minSize: MacWindowFramePolicy.minMainSize,
            availableVisibleFrames: [smallLaptop],
            fallbackVisibleFrame: smallLaptop
        )
        expectEqual(clampedSmall.frame.size, smallLaptop.size, "oversized_frame_clamped_to_small_display")
        expectEqual(clampedSmall.frame.origin, smallLaptop.origin, "oversized_frame_origin_clamped_to_small_display")

        // 6. Partially off-edge window on a connected screen clamps minimally back inside visibleFrame.
        let partiallyOff = CGRect(x: 1200, y: -60, width: 1000, height: 700)
        let clampedEdge = MacWindowFramePolicy.resolveFrame(
            saved: partiallyOff,
            defaultSize: MacWindowFramePolicy.defaultMainSize,
            minSize: MacWindowFramePolicy.minMainSize,
            availableVisibleFrames: [primaryScreen],
            fallbackVisibleFrame: primaryScreen
        )
        expectEqual(clampedEdge.frame.size, CGSize(width: 1000, height: 700), "edge_clamped_preserves_size")
        expectEqual(clampedEdge.frame.origin, CGPoint(x: 728, y: 0), "edge_clamped_origin_inside_visible_frame")

        // 7. Persist guard skips fullscreen, miniaturized, programmatic-apply, and ephemeral/regression states.
        expectEqual(
            MacWindowFramePolicy.shouldPersistFrame(isFullScreen: false, isMiniaturized: false, isApplyingProgrammaticFrame: false, isEphemeral: false),
            true,
            "normal_window_persists"
        )
        expectEqual(
            MacWindowFramePolicy.shouldPersistFrame(isFullScreen: true, isMiniaturized: false, isApplyingProgrammaticFrame: false, isEphemeral: false),
            false,
            "fullscreen_window_not_persisted"
        )
        expectEqual(
            MacWindowFramePolicy.shouldPersistFrame(isFullScreen: false, isMiniaturized: true, isApplyingProgrammaticFrame: false, isEphemeral: false),
            false,
            "miniaturized_window_not_persisted"
        )
        expectEqual(
            MacWindowFramePolicy.shouldPersistFrame(isFullScreen: false, isMiniaturized: false, isApplyingProgrammaticFrame: true, isEphemeral: false),
            false,
            "programmatic_apply_not_persisted"
        )
        expectEqual(
            MacWindowFramePolicy.shouldPersistFrame(isFullScreen: false, isMiniaturized: false, isApplyingProgrammaticFrame: false, isEphemeral: true),
            false,
            "ephemeral_regression_not_persisted"
        )

        // 8. Invalid/corrupt frames do not overwrite saved frame.
        storeA.saveMainFrame(CGRect(x: 0, y: 0, width: 0, height: 0))
        storeA.saveMainFrame(CGRect(x: CGFloat.nan, y: 10, width: 1000, height: 700))
        storeA.saveMainFrame(CGRect(x: 10, y: 10, width: 50, height: 50))
        expectEqual(storeB.loadMainFrame(), customFrame, "invalid_frames_rejected")

        // 9. Standalone Remote Desktop per-host frame persistence.
        let deskFrameA = CGRect(x: 80, y: 90, width: 1440, height: 900)
        let deskFrameB = CGRect(x: 200, y: 140, width: 1100, height: 700)
        storeA.saveStandaloneFrame(deskFrameA, forHost: "  Mac-Mini  ")
        storeA.saveStandaloneFrame(deskFrameB, forHost: "predator")
        expectEqual(storeB.loadStandaloneFrame(forHost: "mac-mini"), deskFrameA, "standalone_host_a_roundtrip")
        expectEqual(storeB.loadStandaloneFrame(forHost: "PREDATOR"), deskFrameB, "standalone_host_b_isolated")
        storeA.clearStandaloneFrame(forHost: "mac-mini")
        expectEqual(storeB.loadStandaloneFrame(forHost: "mac-mini"), nil, "standalone_host_a_cleared")
        expectEqual(storeB.loadStandaloneFrame(forHost: "predator"), deskFrameB, "standalone_host_b_preserved")

        // 10. Last selected bot persistence round-trip.
        expectEqual(storeA.loadLastSelectedBotId(), nil, "initially_no_selected_bot")
        storeA.saveLastSelectedBotId("  bot-forge  ")
        expectEqual(storeB.loadLastSelectedBotId(), "bot-forge", "selected_bot_survives_restart")
        storeA.saveLastSelectedBotId("   ")
        expectEqual(storeB.loadLastSelectedBotId(), nil, "blank_selected_bot_clears")

        #if os(macOS)
        // 11. Real AppKit + SwiftUI regression guard: attaching NSHostingController with sizingOptions = []
        // and applying setFrame AFTER contentViewController assignment must NOT shrink NSWindow to 760x540.
        MainActor.assumeIsolated {
            let target = NSRect(x: 120, y: 100, width: 1360, height: 840)
            let win = NSWindow(
                contentRect: target,
                styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
                backing: .buffered,
                defer: false
            )
            win.minSize = MacWindowFramePolicy.minMainSize
            let root = Text("Pebble")
                .frame(
                    minWidth: MacWindowFramePolicy.minMainSize.width,
                    maxWidth: .infinity,
                    minHeight: MacWindowFramePolicy.minMainSize.height,
                    maxHeight: .infinity
                )
            let hosting = NSHostingController(rootView: root)
            hosting.sizingOptions = []
            win.contentViewController = hosting
            win.setFrame(target, display: false)
            win.contentView?.layoutSubtreeIfNeeded()

            expectEqual(round(win.frame.width), 1360, "appkit_hosting_preserves_width_not_shrunk_to_760")
            expectEqual(round(win.frame.height), 840, "appkit_hosting_preserves_height_not_shrunk_to_540")
            expectEqual(round(win.frame.origin.x), 120, "appkit_hosting_preserves_origin_x")
            expectEqual(round(win.frame.origin.y), 100, "appkit_hosting_preserves_origin_y")

            // Simulate close -> persist -> reopen with a fresh NSWindow + NSHostingController.
            storeA.saveMainFrame(win.frame)
            win.contentViewController = nil

            let reopenedTarget = storeB.loadMainFrame()!
            let win2 = NSWindow(
                contentRect: reopenedTarget,
                styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
                backing: .buffered,
                defer: false
            )
            win2.minSize = MacWindowFramePolicy.minMainSize
            let hosting2 = NSHostingController(rootView: root)
            hosting2.sizingOptions = []
            win2.contentViewController = hosting2
            win2.setFrame(reopenedTarget, display: false)
            win2.contentView?.layoutSubtreeIfNeeded()

            expectEqual(win2.frame, win.frame, "appkit_reopened_window_matches_closed_frame")
            win2.contentViewController = nil
        }
        #endif

        // 12. Source contracts verifying PebbleApp & PushManager integration.
        let appSrc = try String(contentsOfFile: "apps/apple/Pebble/PebbleApp.swift", encoding: .utf8)
        expectEqual(appSrc.contains("hosting.sizingOptions = []"), true, "PebbleApp disables NSHostingController auto-shrinking sizingOptions")
        expectEqual(appSrc.contains("win.setFrame(resolved.frame, display: false)"), true, "PebbleApp applies resolved frame after attaching contentViewController")
        expectEqual(appSrc.contains("func windowDidMove("), true, "MacManagedWindowDelegate tracks windowDidMove")
        expectEqual(appSrc.contains("func windowDidResize("), true, "MacManagedWindowDelegate tracks windowDidResize")
        expectEqual(appSrc.contains("func windowDidEndLiveResize("), true, "MacManagedWindowDelegate tracks windowDidEndLiveResize")
        expectEqual(appSrc.contains("onWillTerminateMain"), true, "MacAppRuntime persists window frames on termination")
        expectEqual(appSrc.contains("restoreLastSelectedBotIfNeeded"), true, "Router restores last selected bot on wide layout")

        let pushSrc = try String(contentsOfFile: "apps/apple/Pebble/PushManager.swift", encoding: .utf8)
        expectEqual(pushSrc.contains("onWillTerminateMain?()"), true, "MacAppDelegate invokes onWillTerminateMain before shutdown")

        if failed > 0 {
            fputs("MacWindowFrameStoreTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("MacWindowFrameStoreTests: \(passed) passed, 0 failed")
    }
}
