import Foundation
#if canImport(AppKit)
import AppKit; typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit; typealias PlatformImage = UIImage
#endif

@main
enum SettingsPlanATests {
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
        // 1. Nanosecond-safe RFC3339 timestamp comparison
        expectEqual(
            ResolvedUIMode.isGlobalTimestampNewer(
                "2027-01-01T01:00:00.000000001Z",
                than: "2027-01-01T01:00:00Z"
            ),
            true,
            "sub-second monotonic bump is newer than whole-second timestamp"
        )
        expectEqual(
            ResolvedUIMode.isGlobalTimestampNewer(
                "2027-01-01T01:00:00Z",
                than: "2027-01-01T01:00:00Z"
            ),
            false,
            "equal timestamps are not newer"
        )
        expectEqual(
            ResolvedUIMode.isGlobalTimestampNewer(
                "2027-01-01T00:59:59Z",
                than: "2027-01-01T01:00:00Z"
            ),
            false,
            "older timestamp is not newer"
        )
        expectEqual(
            ResolvedUIMode.isGlobalTimestampNewer("2027-01-01T01:00:00Z", than: ""),
            true,
            "non-empty server timestamp is newer than empty base"
        )

        // 2. Local per-device chat detail override applies cleanly when server has not advanced
        let serverBase = ResolvedUIMode(
            mode: "focus",
            showDeveloperSettings: false,
            chatDetail: "compact",
            globalUpdatedAt: "2027-01-01T01:00:00Z"
        )
        let localPreset = LocalChatDetailPref(
            chatDetail: "detailed",
            chatFlags: nil,
            baseGlobalUpdatedAt: "2027-01-01T01:00:00Z"
        )
        let overridden = serverBase.applyingLocalOverride(localPreset)
        expectEqual(overridden.isLocalOverride, true, "local override active when timestamps match")
        expectEqual(overridden.chatDetail, "detailed", "local preset chatDetail takes precedence")
        expectEqual(overridden.chatCustom, false, "preset override keeps chatCustom false")
        expectEqual(overridden.chatFlag("devChips"), true, "detailed preset enables devChips")

        // 3. Custom flag override marks chatCustom=true
        let customLocal = LocalChatDetailPref(
            chatDetail: "compact",
            chatFlags: [
                "tools": true,
                "thinking": false,
                "subagents": true,
                "usageMetrics": false,
                "contextCache": false,
                "devChips": true,
            ],
            baseGlobalUpdatedAt: "2027-01-01T01:00:00Z"
        )
        let customResolved = serverBase.applyingLocalOverride(customLocal)
        expectEqual(customResolved.isLocalOverride, true, "custom flag override marks isLocalOverride")
        expectEqual(customResolved.chatCustom, true, "custom flag override marks chatCustom")
        expectEqual(customResolved.chatFlag("devChips"), true, "custom devChips flag applied")

        // 4. Newer server globalUpdatedAt auto-converges (ignores stale local override)
        let newerServer = ResolvedUIMode(
            mode: "focus",
            showDeveloperSettings: false,
            chatDetail: "minimal",
            globalUpdatedAt: "2027-01-01T01:00:00.000000001Z"
        )
        let converged = newerServer.applyingLocalOverride(localPreset)
        expectEqual(converged.isLocalOverride, false, "newer global sync clears isLocalOverride")
        expectEqual(converged.chatDetail, "minimal", "newer global sync adopts server chatDetail")
        expectEqual(converged.chatFlag("tools"), false, "minimal preset disables tools")

        // 5. LocalChatDetailStore persistence roundtrip in isolated UserDefaults suite
        let suiteName = "pebble.planA.test.\(UUID().uuidString)"
        if let defaults = UserDefaults(suiteName: suiteName) {
            defer { defaults.removePersistentDomain(forName: suiteName) }
            expectEqual(LocalChatDetailStore.load(defaults: defaults), nil, "empty defaults loads nil")
            LocalChatDetailStore.save(customLocal, defaults: defaults)
            expectEqual(LocalChatDetailStore.load(defaults: defaults), customLocal, "roundtrip preserves local pref")
            LocalChatDetailStore.clear(defaults: defaults)
            expectEqual(LocalChatDetailStore.load(defaults: defaults), nil, "clear removes persisted pref")
        } else {
            failed += 1
            fputs("FAIL [isolated UserDefaults suite creation]\n", stderr)
        }

        if failed > 0 {
            fputs("SettingsPlanATests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("SettingsPlanATests: \(passed) passed, 0 failed")
    }
}
