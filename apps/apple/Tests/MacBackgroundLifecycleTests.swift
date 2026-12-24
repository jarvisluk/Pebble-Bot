import Foundation

@main
enum MacBackgroundLifecycleTests {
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

    static func main() throws {
        // 1. Active visible foreground window enables UI, content visibility, and animations.
        let active = PebbleVisibilityPolicy.resolve(
            isWindowlessSession: false,
            hasVisibleWindow: true,
            isMiniaturized: false,
            isOccluded: false,
            isAppHidden: false,
            isAppActive: true
        )
        expectEqual(
            active,
            PebbleVisibilitySnapshot(isMainWindowOpen: true, isMainContentVisible: true, isAnimationsActive: true),
            "active_foreground_window"
        )

        // 2. Inactive (unfocused) visible window keeps content mounted & visible, pauses animations.
        let inactive = PebbleVisibilityPolicy.resolve(
            isWindowlessSession: false,
            hasVisibleWindow: true,
            isMiniaturized: false,
            isOccluded: false,
            isAppHidden: false,
            isAppActive: false
        )
        expectEqual(
            inactive,
            PebbleVisibilitySnapshot(isMainWindowOpen: true, isMainContentVisible: true, isAnimationsActive: false),
            "inactive_visible_window"
        )

        // 3. Occluded, miniaturized, or Cmd+H hidden window keeps RootView mounted and schedules hidden grace trim.
        let occluded = PebbleVisibilityPolicy.resolve(
            isWindowlessSession: false,
            hasVisibleWindow: true,
            isMiniaturized: false,
            isOccluded: true,
            isAppHidden: false,
            isAppActive: false
        )
        expectEqual(
            occluded,
            PebbleVisibilitySnapshot(isMainWindowOpen: true, isMainContentVisible: false, isAnimationsActive: false),
            "occluded_window"
        )
        expectEqual(
            PebbleVisibilityPolicy.trimAction(from: active, to: occluded),
            .scheduleHiddenGraceTrim,
            "active_to_occluded_schedules_grace_trim"
        )

        let miniaturized = PebbleVisibilityPolicy.resolve(
            isWindowlessSession: false,
            hasVisibleWindow: true,
            isMiniaturized: true,
            isOccluded: false,
            isAppHidden: false,
            isAppActive: false
        )
        expectEqual(
            miniaturized,
            PebbleVisibilitySnapshot(isMainWindowOpen: true, isMainContentVisible: false, isAnimationsActive: false),
            "miniaturized_window"
        )
        expectEqual(
            PebbleVisibilityPolicy.trimAction(from: active, to: miniaturized),
            .scheduleHiddenGraceTrim,
            "active_to_miniaturized_schedules_grace_trim"
        )

        let hiddenApp = PebbleVisibilityPolicy.resolve(
            isWindowlessSession: false,
            hasVisibleWindow: true,
            isMiniaturized: false,
            isOccluded: false,
            isAppHidden: true,
            isAppActive: false
        )
        expectEqual(
            hiddenApp,
            PebbleVisibilitySnapshot(isMainWindowOpen: true, isMainContentVisible: false, isAnimationsActive: false),
            "hidden_app"
        )
        expectEqual(
            PebbleVisibilityPolicy.trimAction(from: active, to: hiddenApp),
            .scheduleHiddenGraceTrim,
            "active_to_hidden_schedules_grace_trim"
        )

        // 4. Closing main window to menu bar unmounts RootView immediately and triggers closed-window aggressive trim.
        let closed = PebbleVisibilityPolicy.resolve(
            isWindowlessSession: false,
            hasVisibleWindow: false,
            isMiniaturized: false,
            isOccluded: false,
            isAppHidden: false,
            isAppActive: true
        )
        expectEqual(
            closed,
            PebbleVisibilitySnapshot(isMainWindowOpen: false, isMainContentVisible: false, isAnimationsActive: false),
            "closed_to_menu_bar"
        )
        expectEqual(
            PebbleVisibilityPolicy.trimAction(from: active, to: closed),
            .trimForClosedWindow,
            "active_to_closed_triggers_closed_window_trim"
        )
        expectEqual(
            PebbleVisibilityPolicy.trimAction(from: occluded, to: closed),
            .trimForClosedWindow,
            "occluded_to_closed_upgrades_to_closed_window_trim"
        )

        // 5. Windowless login launch starts with RootView unmounted.
        let windowless = PebbleVisibilityPolicy.resolve(
            isWindowlessSession: true,
            hasVisibleWindow: true,
            isMiniaturized: false,
            isOccluded: false,
            isAppHidden: false,
            isAppActive: true
        )
        expectEqual(
            windowless,
            PebbleVisibilitySnapshot(isMainWindowOpen: false, isMainContentVisible: false, isAnimationsActive: false),
            "windowless_login_launch"
        )

        // 6. Reopening from menu bar / Dock / notification / shortcut cancels pending trim and remounts RootView.
        expectEqual(
            PebbleVisibilityPolicy.trimAction(from: closed, to: active),
            .cancelPendingTrim,
            "closed_to_active_cancels_pending_trim"
        )
        expectEqual(
            PebbleVisibilityPolicy.trimAction(from: occluded, to: active),
            .cancelPendingTrim,
            "occluded_to_active_cancels_pending_trim"
        )

        // 7. Three consecutive close -> reopen cycles remain clean and symmetric.
        var current = active
        for round in 1...3 {
            let nextClosed = PebbleVisibilityPolicy.resolve(
                isWindowlessSession: false,
                hasVisibleWindow: false,
                isMiniaturized: false,
                isOccluded: true,
                isAppHidden: false,
                isAppActive: false
            )
            expectEqual(nextClosed.isMainWindowOpen, false, "round_\(round)_closed_unmounts_root")
            expectEqual(
                PebbleVisibilityPolicy.trimAction(from: current, to: nextClosed),
                .trimForClosedWindow,
                "round_\(round)_close_trims"
            )
            current = nextClosed

            let nextOpen = PebbleVisibilityPolicy.resolve(
                isWindowlessSession: false,
                hasVisibleWindow: true,
                isMiniaturized: false,
                isOccluded: false,
                isAppHidden: false,
                isAppActive: true
            )
            expectEqual(nextOpen.isMainWindowOpen, true, "round_\(round)_reopen_mounts_root")
            expectEqual(nextOpen.isMainContentVisible, true, "round_\(round)_reopen_visible")
            expectEqual(nextOpen.isAnimationsActive, true, "round_\(round)_reopen_animations")
            expectEqual(
                PebbleVisibilityPolicy.trimAction(from: current, to: nextOpen),
                .cancelPendingTrim,
                "round_\(round)_reopen_cancels_trim"
            )
            current = nextOpen
        }

        // 8. Regression E2E mode never unmounts RootView.
        let regression = PebbleVisibilityPolicy.resolve(
            isWindowlessSession: true,
            hasVisibleWindow: false,
            isMiniaturized: true,
            isOccluded: true,
            isAppHidden: true,
            isAppActive: true,
            isRegressionMode: true
        )
        expectEqual(
            regression,
            PebbleVisibilitySnapshot(isMainWindowOpen: true, isMainContentVisible: true, isAnimationsActive: true),
            "regression_mode_keeps_root_mounted"
        )

        // 9. Source contracts verifying real integration across PebbleApp, HubStore, PlatformMarkdownSelection, and ChatView.
        let appSrc = try String(contentsOfFile: "apps/apple/Pebble/PebbleApp.swift", encoding: .utf8)
        expectEqual(appSrc.contains("if snap.isMainWindowOpen"), true, "PebbleApp conditionally mounts RootView on isMainWindowOpen")
        expectEqual(appSrc.contains("MacWindowVisibilityAttachView(monitor: runtime.visibility)"), true, "PebbleApp attaches MacWindowVisibilityMonitor")
        expectEqual(appSrc.contains("closing.contentViewController = nil"), true, "MacAppRuntime destroys NSHostingController and AG::Graph when main window closes")
        expectEqual(appSrc.contains("trimMemoryForBackground(aggressive: true, windowClosed: true)"), true, "PebbleApp triggers closed-window aggressive memory trim")
        expectEqual(appSrc.contains("platformReleaseMallocMemory()"), true, "PebbleApp releases freed malloc zones after teardown")
        expectEqual(appSrc.contains("struct SavedChatScrollState"), true, "Router preserves SavedChatScrollState across unmount/remount")

        let eventsSrc = try String(contentsOfFile: "apps/apple/Pebble/Store/HubStore+Events.swift", encoding: .utf8)
        expectEqual(eventsSrc.contains("clearPlatformMarkdownCaches()"), true, "trimMemoryForBackground clears macOS TextKit & Markdown caches")
        expectEqual(eventsSrc.contains("clearFastTimeCaches()"), true, "trimMemoryForBackground clears fast time caches")
        expectEqual(eventsSrc.contains("TaskStreamItemsCache.shared.clear()"), true, "trimMemoryForBackground clears TaskStreamItemsCache")
        expectEqual(eventsSrc.contains("derivedCache.trimForBackground"), true, "trimMemoryForBackground trims HubDerivedCacheStore")
        expectEqual(eventsSrc.contains("clearInMemoryFingerprints()"), true, "trimMemoryForBackground clears ChatHistoryCache in-memory message fingerprints")
        expectEqual(eventsSrc.contains("desktopStream.releaseIdleResources()"), true, "trimMemoryForBackground releases idle desktop decoder resources")
        expectEqual(eventsSrc.contains("platformReleaseMallocMemory()"), true, "trimMemoryForBackground triggers malloc zone pressure relief")

        let chatSrc = try String(contentsOfFile: "apps/apple/Pebble/ChatView.swift", encoding: .utf8)
        expectEqual(chatSrc.contains("router.savedChatScrollStates"), true, "ChatView saves and restores scroll state across remount")
        expectEqual(chatSrc.contains("#if os("), false, "ChatView keeps zero #if os(...) checks")

        if failed > 0 {
            fputs("MacBackgroundLifecycleTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("MacBackgroundLifecycleTests: \(passed) passed, 0 failed")
    }
}
