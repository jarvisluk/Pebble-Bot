import Foundation; import UserNotifications; @main
enum NotificationAvatarTests {
    private static var passed = 0; private static var failed = 0
    private static func expect(_ condition: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) { if condition { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n", stderr) } }
    private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == expected { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) } }
    static func main() {
        let pngCoder = PebbleBotAvatarRenderer.renderPNG(botId: "coder", avatar: "pebble-3", color: "#5b8def", index: 1, pixelSize: 192); let pngAssistant = PebbleBotAvatarRenderer.renderPNG(botId: "assistant", avatar: "pebble-1", color: "#7aaa98", index: 0, pixelSize: 192); let pngHeader: [UInt8] = [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]; expect(pngCoder != nil && (pngCoder?.count ?? 0) > 500, "renderPNG returns non-empty PNG for coder"); expect(pngAssistant != nil && (pngAssistant?.count ?? 0) > 500, "renderPNG returns non-empty PNG for assistant"); if let d = pngCoder { expectEqual(Array(d.prefix(8)), pngHeader, "coder output has valid PNG signature") }; expect(pngCoder != pngAssistant, "different bot avatars/colors produce distinct PNGs"); expectEqual(PebbleBotAvatarRenderer.resolveColorHex(botId: "writer", index: 2, custom: nil), "#7fa14a", "index palette color matches cross-client palette")
        expectEqual(PebbleBotAvatarRenderer.resolveColorHex(botId: "writer", index: 2, custom: "#5B8DEF"), "#5b8def", "custom hex color overrides index and normalizes lowercase"); expectEqual(normalizePebbleAvatar("Cat"), "pebble-2", "legacy avatar alias maps to pebble-2"); expectEqual(normalizePebbleAvatar("invalid"), "", "unknown avatar falls back to default"); expectEqual(normalizePebbleAvatar("pebble:K3F9A2QZ"), "pebble:k3f9a2qz", "custom generated avatar is kept"); let msg = PebbleBotNotificationEnhancer.resolveSenderAndSubtitle(title: "Code Reviewer", subtitle: "", botName: "Code Reviewer", botId: "coder"); expectEqual(msg.senderName, "Code Reviewer", "message sender name"); expectEqual(msg.subtitle, "", "message keeps empty subtitle"); let routineErr = PebbleBotNotificationEnhancer.resolveSenderAndSubtitle(title: "Clover · TG Daily Checkin", subtitle: "", botName: "Clover", botId: "clover")
        expectEqual(routineErr.senderName, "Clover", "routine error uses botName as sender"); expectEqual(routineErr.subtitle, "TG Daily Checkin", "routine error moves suffix into subtitle"); let approval = PebbleBotNotificationEnhancer.resolveSenderAndSubtitle(title: "Alpha needs approval", subtitle: "", botName: "Alpha", botId: "alpha"); expectEqual(approval.senderName, "Alpha", "approval uses botName as sender"); expectEqual(approval.subtitle, "needs approval", "approval moves trailing phrase to subtitle"); let suiteName = "pebble.test.notifcache.\(UUID().uuidString)"
        if let defaults = UserDefaults(suiteName: suiteName) {
            defer { defaults.removePersistentDomain(forName: suiteName) }; let saved = [PebbleNotificationBotProfile(id: "coder", name: "Code Reviewer", avatar: "pebble-3", color: "#5b8def", index: 1)]; PebbleNotificationBotCache.save(saved, defaults: defaults); let loaded = PebbleNotificationBotCache.profile(for: "coder", defaults: defaults); expectEqual(loaded, saved[0], "bot cache round-trips profile"); expect(PebbleNotificationBotCache.profile(for: "missing", defaults: defaults) == nil, "missing bot returns nil"); expectEqual(computeAppBadgeCount(unread: ["alpha": 2, "beta": 3, "neg": -1], takeoverCount: 1, approvalCount: 2, questionCount: 1, secretCount: 1), 10, "total badge count sums all unread messages and pending actions"); PebbleNotificationBadgeStore.syncAuthoritative(totalCount: 0, defaults: defaults); expectEqual(PebbleNotificationBadgeStore.currentCount(defaults: defaults), 0, "initial authoritative badge is 0")
            let b1 = PebbleNotificationBadgeStore.recordRemoteNotification(botId: "alpha", kind: "bot_message", defaults: defaults); let b2 = PebbleNotificationBadgeStore.recordRemoteNotification(botId: "alpha", kind: "bot_message", defaults: defaults); let b3 = PebbleNotificationBadgeStore.recordRemoteNotification(botId: "beta", kind: "approval", defaults: defaults); let b4 = PebbleNotificationBadgeStore.recordRemoteNotification(botId: nil, kind: "takeover", defaults: defaults); expectEqual(b1, 1, "first remote push increments badge to 1"); expectEqual(b2, 2, "second remote push increments badge to 2"); expectEqual(b3, 3, "approval push increments badge to 3"); expectEqual(b4, 4, "takeover push without botId increments badge to 4"); expectEqual(PebbleNotificationBadgeStore.currentCount(defaults: defaults), 4, "stored badge count matches 4"); let consumed = PebbleNotificationBadgeStore.consumePendingBotUnread(defaults: defaults)
            expectEqual(consumed, ["alpha": 2], "only message-like pushes accumulate pending bot unread"); expectEqual(PebbleNotificationBadgeStore.consumePendingBotUnread(defaults: defaults), [:], "pending bot unread is cleared after consume"); PebbleNotificationBadgeStore.syncAuthoritative(totalCount: 0, defaults: defaults)
            expectEqual(PebbleNotificationBadgeStore.currentCount(defaults: defaults), 0, "authoritative sync resets badge to 0")
        } else { expect(false, "isolated UserDefaults suite creation") }
        let concSuiteName = "pebble.test.notifcache.conc.\(UUID().uuidString)"
        if let concDefaults = UserDefaults(suiteName: concSuiteName) {
            defer { concDefaults.removePersistentDomain(forName: concSuiteName) }
            let allProfiles = (0..<4).map { i in
                PebbleNotificationBotProfile(id: "bot-\(i)", name: "Bot \(i)", avatar: "pebble-1", color: "#5b8def", index: i)
            }
            let mismatchLock = NSLock()
            var mismatches = 0
            DispatchQueue.concurrentPerform(iterations: 100) { idx in
                let i = idx % 4
                let botId = "bot-\(i)"
                PebbleNotificationBotCache.save(allProfiles, defaults: concDefaults)
                if PebbleNotificationBotCache.profile(for: botId, defaults: concDefaults) != allProfiles[i] {
                    mismatchLock.lock(); mismatches += 1; mismatchLock.unlock()
                }
                _ = PebbleNotificationBadgeStore.recordRemoteNotification(botId: botId, kind: "bot_message", defaults: concDefaults)
                _ = PebbleNotificationBadgeStore.consumePendingBotUnread(defaults: concDefaults)
            }
            expectEqual(mismatches, 0, "concurrent bot cache and badge store codec access is thread-safe")
        } else { expect(false, "isolated concurrent UserDefaults suite creation") }

        // Push notification localization tests
        expectEqual(PebblePushLocalizer.normalizeLocaleCode("zh-Hans-CN"), "zh-CN", "normalizeLocaleCode zh-Hans-CN")
        expectEqual(PebblePushLocalizer.normalizeLocaleCode("zh_Hant_HK"), "zh-TW", "normalizeLocaleCode zh_Hant_HK")
        expectEqual(PebblePushLocalizer.normalizeLocaleCode("ja-JP"), "ja", "normalizeLocaleCode ja-JP")
        expectEqual(PebblePushLocalizer.normalizeLocaleCode("system"), nil, "normalizeLocaleCode system returns nil")
        expectEqual(PebblePushLocalizer.interpolate("Branch: {0} ({1})", args: ["{1}-branch", "Mac mini"]), "Branch: {1}-branch (Mac mini)", "single-pass interpolation prevents placeholder injection")
        expectEqual(PebblePushLocalizer.interpolate("v{1} -> v{0}", args: ["0.3.279", "0.3.280"]), "v0.3.280 -> v0.3.279", "reordered positional args interpolate properly")

        let nsePath = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("PebbleNotificationService")
            .path
        if let nseBundle = Bundle(path: nsePath) {
            let locSuiteName = "pebble.test.pushloc.\(UUID().uuidString)"
            if let locDefaults = UserDefaults(suiteName: locSuiteName) {
                defer { locDefaults.removePersistentDomain(forName: locSuiteName) }

                // Explicit App Group preference overrides system preferredLanguages
                locDefaults.set("zh-CN", forKey: "preferredLang")
                let c1 = UNMutableNotificationContent()
                c1.title = "Repo sync diverged: Pebble"
                c1.body = "Branches: main, dev (Mac mini, Predator)"
                c1.userInfo = [
                    "loc": [
                        "titleKey": "push_project_diverged_title",
                        "titleArgs": ["Pebble"],
                        "bodyKey": "push_project_diverged_body_branches_peers",
                        "bodyArgs": ["main, dev", "Mac mini, Predator"],
                    ]
                ]
                PebblePushLocalizer.apply(to: c1, defaults: locDefaults, bundle: nseBundle, preferredLanguages: ["en-US"])
                expectEqual(c1.title, "仓库同步分叉：Pebble", "zh-CN explicit App Group pref localizes project diverged title")
                expectEqual(c1.body, "分支：main, dev（Mac mini, Predator）", "zh-CN explicit App Group pref localizes project diverged body")

                // "system" App Group value falls back dynamically to preferredLanguages
                locDefaults.set("system", forKey: "preferredLang")
                let c2 = UNMutableNotificationContent()
                c2.title = "Update rolled back after startup crash"
                c2.body = "Restored v0.3.279 after v0.3.280 failed startup health checks."
                c2.userInfo = [
                    "loc": [
                        "titleKey": "push_system_update_rollback_title",
                        "bodyKey": "push_system_update_rollback_body",
                        "bodyArgs": ["0.3.279", "0.3.280"],
                    ]
                ]
                PebblePushLocalizer.apply(to: c2, defaults: locDefaults, bundle: nseBundle, preferredLanguages: ["zh-Hant-TW", "en-US"])
                expectEqual(c2.title, "啟動當機，更新已自動回溯", "system pref resolves zh-TW title")
                expectEqual(c2.body, "v0.3.280 啟動自檢失敗，已自動還原至 v0.3.279。", "system pref resolves zh-TW reordered rollback args")

                // Unknown key gracefully preserves server English fallback
                let c3 = UNMutableNotificationContent()
                c3.title = "Future alert title"
                c3.body = "Future alert body"
                c3.userInfo = [
                    "loc": [
                        "titleKey": "push_future_unknown_key",
                        "bodyKey": "push_future_unknown_body",
                    ]
                ]
                PebblePushLocalizer.apply(to: c3, defaults: locDefaults, bundle: nseBundle, preferredLanguages: ["ja-JP"])
                expectEqual(c3.title, "Future alert title", "unknown titleKey keeps server fallback")
                expectEqual(c3.body, "Future alert body", "unknown bodyKey keeps server fallback")

                // File sync conflict plural localization across locales
                locDefaults.set("zh-CN", forKey: "preferredLang")
                let cFileConflict = UNMutableNotificationContent()
                cFileConflict.title = "35 file sync conflicts"
                cFileConflict.body = "workspaces/amber/notes.md"
                cFileConflict.userInfo = [
                    "loc": [
                        "titleKey": "push_system_file_conflict_title",
                        "titleArgs": ["35"],
                    ]
                ]
                PebblePushLocalizer.apply(to: cFileConflict, defaults: locDefaults, bundle: nseBundle, preferredLanguages: ["en-US"])
                expectEqual(cFileConflict.title, "35 个文件同步冲突", "zh-CN localizes multi file sync conflicts title")
                expectEqual(cFileConflict.body, "workspaces/amber/notes.md", "file conflict preserves path preview body when bodyKey absent")

                // Every one of the 9 locales resolves non-empty localized text
                for lang in ["en", "zh-CN", "zh-TW", "ja", "ko", "ru", "es", "fr", "de"] {
                    let resolved = PebblePushLocalizer.resolve(key: "push_project_diverged_title", args: ["Pebble"], lang: lang, bundle: nseBundle)
                    expect(resolved != nil && resolved!.contains("Pebble"), "NSE bundle resolves push_project_diverged_title for \(lang)")
                    let conflictResolved = PebblePushLocalizer.resolve(key: "push_system_file_conflict_title", args: ["35"], lang: lang, bundle: nseBundle)
                    expect(conflictResolved != nil && conflictResolved!.contains("35"), "NSE bundle resolves push_system_file_conflict_title for \(lang)")
                }
            } else { expect(false, "isolated pushloc UserDefaults suite creation") }
        } else { expect(false, "load PebbleNotificationService bundle at \(nsePath)") }

        print("NotificationAvatarTests: \(passed) passed, \(failed) failed"); if failed > 0 { exit(1) }
    }
}
