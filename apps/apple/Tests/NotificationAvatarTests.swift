import Foundation

@main
enum NotificationAvatarTests {
    private static var passed = 0
    private static var failed = 0

    private static func expect(_ condition: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if condition {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n", stderr)
        }
    }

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
        // 1. PNG rendering produces valid PNG header & distinct images per bot/color/avatar
        let pngCoder = PebbleBotAvatarRenderer.renderPNG(
            botId: "coder",
            avatar: "pebble-3",
            color: "#5b8def",
            index: 1,
            pixelSize: 192
        )
        let pngAssistant = PebbleBotAvatarRenderer.renderPNG(
            botId: "assistant",
            avatar: "pebble-1",
            color: "#7aaa98",
            index: 0,
            pixelSize: 192
        )
        let pngHeader: [UInt8] = [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]
        expect(pngCoder != nil && (pngCoder?.count ?? 0) > 500, "renderPNG returns non-empty PNG for coder")
        expect(pngAssistant != nil && (pngAssistant?.count ?? 0) > 500, "renderPNG returns non-empty PNG for assistant")
        if let d = pngCoder {
            expectEqual(Array(d.prefix(8)), pngHeader, "coder output has valid PNG signature")
        }
        expect(pngCoder != pngAssistant, "different bot avatars/colors produce distinct PNGs")

        // 2. Color & avatar normalization parity
        expectEqual(
            PebbleBotAvatarRenderer.resolveColorHex(botId: "writer", index: 2, custom: nil),
            "#7fa14a",
            "index palette color matches cross-client palette"
        )
        expectEqual(
            PebbleBotAvatarRenderer.resolveColorHex(botId: "writer", index: 2, custom: "#5B8DEF"),
            "#5b8def",
            "custom hex color overrides index and normalizes lowercase"
        )
        expectEqual(normalizePebbleAvatar("Cat"), "pebble-2", "legacy avatar alias maps to pebble-2")
        expectEqual(normalizePebbleAvatar("invalid"), "", "unknown avatar falls back to default")
        expectEqual(normalizePebbleAvatar("pebble:K3F9A2QZ"), "pebble:k3f9a2qz", "custom generated avatar is kept")

        // 3. Sender & subtitle splitting for Communication Notifications
        let msg = PebbleBotNotificationEnhancer.resolveSenderAndSubtitle(
            title: "Code Reviewer",
            subtitle: "",
            botName: "Code Reviewer",
            botId: "coder"
        )
        expectEqual(msg.senderName, "Code Reviewer", "message sender name")
        expectEqual(msg.subtitle, "", "message keeps empty subtitle")

        let routineErr = PebbleBotNotificationEnhancer.resolveSenderAndSubtitle(
            title: "Clover · TG Daily Checkin",
            subtitle: "",
            botName: "Clover",
            botId: "clover"
        )
        expectEqual(routineErr.senderName, "Clover", "routine error uses botName as sender")
        expectEqual(routineErr.subtitle, "TG Daily Checkin", "routine error moves suffix into subtitle")

        let approval = PebbleBotNotificationEnhancer.resolveSenderAndSubtitle(
            title: "Alpha needs approval",
            subtitle: "",
            botName: "Alpha",
            botId: "alpha"
        )
        expectEqual(approval.senderName, "Alpha", "approval uses botName as sender")
        expectEqual(approval.subtitle, "needs approval", "approval moves trailing phrase to subtitle")

        // 4. App Group cache round-trip using isolated suite
        let suiteName = "pebble.test.notifcache.\(UUID().uuidString)"
        if let defaults = UserDefaults(suiteName: suiteName) {
            defer { defaults.removePersistentDomain(forName: suiteName) }
            let saved = [
                PebbleNotificationBotProfile(id: "coder", name: "Code Reviewer", avatar: "pebble-3", color: "#5b8def", index: 1),
            ]
            PebbleNotificationBotCache.save(saved, defaults: defaults)
            let loaded = PebbleNotificationBotCache.profile(for: "coder", defaults: defaults)
            expectEqual(loaded, saved[0], "bot cache round-trips profile")
            expect(PebbleNotificationBotCache.profile(for: "missing", defaults: defaults) == nil, "missing bot returns nil")

            expectEqual(
                computeAppBadgeCount(
                    unread: ["alpha": 2, "beta": 3, "neg": -1],
                    takeoverCount: 1,
                    approvalCount: 2,
                    questionCount: 1,
                    secretCount: 1
                ),
                10,
                "total badge count sums all unread messages and pending actions"
            )

            PebbleNotificationBadgeStore.syncAuthoritative(totalCount: 0, defaults: defaults)
            expectEqual(PebbleNotificationBadgeStore.currentCount(defaults: defaults), 0, "initial authoritative badge is 0")

            let b1 = PebbleNotificationBadgeStore.recordRemoteNotification(botId: "alpha", kind: "bot_message", defaults: defaults)
            let b2 = PebbleNotificationBadgeStore.recordRemoteNotification(botId: "alpha", kind: "bot_message", defaults: defaults)
            let b3 = PebbleNotificationBadgeStore.recordRemoteNotification(botId: "beta", kind: "approval", defaults: defaults)
            let b4 = PebbleNotificationBadgeStore.recordRemoteNotification(botId: nil, kind: "takeover", defaults: defaults)
            expectEqual(b1, 1, "first remote push increments badge to 1")
            expectEqual(b2, 2, "second remote push increments badge to 2")
            expectEqual(b3, 3, "approval push increments badge to 3")
            expectEqual(b4, 4, "takeover push without botId increments badge to 4")
            expectEqual(PebbleNotificationBadgeStore.currentCount(defaults: defaults), 4, "stored badge count matches 4")

            let consumed = PebbleNotificationBadgeStore.consumePendingBotUnread(defaults: defaults)
            expectEqual(consumed, ["alpha": 2], "only message-like pushes accumulate pending bot unread")
            expectEqual(PebbleNotificationBadgeStore.consumePendingBotUnread(defaults: defaults), [:], "pending bot unread is cleared after consume")

            PebbleNotificationBadgeStore.syncAuthoritative(totalCount: 0, defaults: defaults)
            expectEqual(PebbleNotificationBadgeStore.currentCount(defaults: defaults), 0, "authoritative sync resets badge to 0")
        } else {
            expect(false, "isolated UserDefaults suite creation")
        }

        print("NotificationAvatarTests: \(passed) passed, \(failed) failed")
        if failed > 0 {
            exit(1)
        }
    }
}
