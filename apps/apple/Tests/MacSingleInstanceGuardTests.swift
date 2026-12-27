import Foundation

// Minimal stub for standalone compilation alongside MacSingleInstanceGuard.swift.
@MainActor final class ClientDiagnosticsLogger {
    static let shared = ClientDiagnosticsLogger()
    func markCleanExit() {}
}

@main
enum MacSingleInstanceGuardTests {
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
        // 1. Policy enforcement & bypasses.
        expectEqual(
            MacSingleInstancePolicy.shouldEnforce(environment: [:], isRegressionMode: false),
            true,
            "default_enforces"
        )
        expectEqual(
            MacSingleInstancePolicy.shouldEnforce(environment: [:], isRegressionMode: true),
            false,
            "regression_flag_bypasses"
        )
        expectEqual(
            MacSingleInstancePolicy.shouldEnforce(environment: ["PEBBLE_UITEST_MODE": "1"], isRegressionMode: false),
            false,
            "uitest_mode_bypasses"
        )
        expectEqual(
            MacSingleInstancePolicy.shouldEnforce(environment: ["PEBBLE_REGRESSION_MODE": "true"], isRegressionMode: false),
            false,
            "regression_mode_env_bypasses"
        )
        expectEqual(
            MacSingleInstancePolicy.shouldEnforce(environment: ["PEBBLE_REGRESSION_URL": "http://127.0.0.1:43210"], isRegressionMode: false),
            false,
            "regression_url_bypasses"
        )
        expectEqual(
            MacSingleInstancePolicy.shouldEnforce(environment: ["PEBBLE_UITEST_VOICE_STUB": "1"], isRegressionMode: false),
            false,
            "uitest_voice_stub_bypasses"
        )
        expectEqual(
            MacSingleInstancePolicy.shouldEnforce(environment: ["XCTestConfigurationFilePath": "/tmp/test.xctestconfiguration"], isRegressionMode: false),
            false,
            "xctest_host_bypasses"
        )
        expectEqual(
            MacSingleInstancePolicy.shouldEnforce(environment: ["PEBBLE_DESKTOP_SINGLE_INSTANCE": "off"], isRegressionMode: false),
            false,
            "desktop_opt_out_bypasses"
        )
        expectEqual(
            MacSingleInstancePolicy.shouldEnforce(environment: ["PEBBLE_SINGLE_INSTANCE": "0"], isRegressionMode: false),
            false,
            "single_instance_opt_out_bypasses"
        )
        expectEqual(
            MacSingleInstancePolicy.shouldEnforce(environment: ["PEBBLE_UITEST_MODE": "0", "PEBBLE_REGRESSION_MODE": "false"], isRegressionMode: false),
            true,
            "false_test_flags_still_enforce"
        )

        // 2. Scope isolation between default and custom PEBBLE_DATA_DIR.
        let defScope = MacSingleInstancePolicy.scope(bundleIdentifier: "local.pebble.desktop", environment: [:])
        expectEqual(defScope.isDefaultDataDir, true, "default_scope_flag")
        expectEqual(defScope.key, "local.pebble.desktop.default", "default_scope_key")

        let customA = MacSingleInstancePolicy.scope(bundleIdentifier: "local.pebble.desktop", environment: ["PEBBLE_DATA_DIR": "/tmp/pebble-a"])
        let customA2 = MacSingleInstancePolicy.scope(bundleIdentifier: "local.pebble.desktop", environment: ["BOT_HUB_DATA_DIR": "/tmp/pebble-a/"])
        let customB = MacSingleInstancePolicy.scope(bundleIdentifier: "local.pebble.desktop", environment: ["PEBBLE_DATA_DIR": "/tmp/pebble-b"])
        expectEqual(customA.isDefaultDataDir, false, "custom_scope_flag")
        expectEqual(customA.key, customA2.key, "custom_scope_normalized_match")
        expectEqual(customA.key != customB.key, true, "different_dirs_different_scopes")
        expectEqual(customA.key != defScope.key, true, "custom_differs_from_default")

        // 3. Reveal policy on second launch.
        expectEqual(MacSingleInstancePolicy.shouldRevealExistingWindow(arguments: ["/Applications/Pebble.app/Contents/MacOS/Pebble"], environment: [:]), true, "normal_launch_reveals")
        expectEqual(MacSingleInstancePolicy.shouldRevealExistingWindow(arguments: ["Pebble", "--background"], environment: [:]), false, "background_arg_suppresses_reveal")
        expectEqual(MacSingleInstancePolicy.shouldRevealExistingWindow(arguments: ["Pebble", "--hidden"], environment: [:]), false, "hidden_arg_suppresses_reveal")
        expectEqual(MacSingleInstancePolicy.shouldRevealExistingWindow(arguments: ["Pebble", "--start-hidden"], environment: [:]), false, "start_hidden_arg_suppresses_reveal")
        expectEqual(MacSingleInstancePolicy.shouldRevealExistingWindow(arguments: ["Pebble"], environment: ["PEBBLE_START_HIDDEN": "1"]), false, "start_hidden_env_suppresses_reveal")

        // 4. Activation notification filtering.
        expectEqual(
            MacSingleInstancePolicy.shouldHandleActivationNotification(
                notificationObject: defScope.key,
                userInfo: ["senderPid": 99999, "reveal": true],
                expectedScopeKey: defScope.key,
                currentPID: 12345
            ),
            true,
            "peer_activation_accepted"
        )
        expectEqual(
            MacSingleInstancePolicy.shouldHandleActivationNotification(
                notificationObject: defScope.key,
                userInfo: ["senderPid": 12345, "reveal": true],
                expectedScopeKey: defScope.key,
                currentPID: 12345
            ),
            false,
            "self_activation_ignored"
        )
        expectEqual(
            MacSingleInstancePolicy.shouldHandleActivationNotification(
                notificationObject: customA.key,
                userInfo: ["senderPid": 99999, "reveal": true],
                expectedScopeKey: defScope.key,
                currentPID: 12345
            ),
            false,
            "mismatched_scope_ignored"
        )
        expectEqual(
            MacSingleInstancePolicy.shouldHandleActivationNotification(
                notificationObject: defScope.key,
                userInfo: ["senderPid": 99999, "reveal": false],
                expectedScopeKey: defScope.key,
                currentPID: 12345
            ),
            false,
            "hidden_activation_ignored"
        )

        #if os(macOS)
        // 5. Real flock mutual exclusion & PID handoff.
        let tmpDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("pebble-single-instance-test-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: tmpDir) }
        let lockURL = tmpDir.appendingPathComponent("instance.lock")

        var primaryLock: MacSingleInstanceFileLock?
        switch MacSingleInstanceFileLock.tryAcquire(at: lockURL, pid: 4242) {
        case .acquired(let lock):
            primaryLock = lock
            expectEqual(true, true, "primary_flock_acquired")
        default:
            expectEqual(false, true, "primary_flock_acquired")
        }

        switch MacSingleInstanceFileLock.tryAcquire(at: lockURL, pid: 5353) {
        case .alreadyLocked(let ownerPID):
            expectEqual(ownerPID, 4242, "secondary_sees_primary_pid")
        default:
            expectEqual(false, true, "secondary_rejected_by_flock")
        }

        primaryLock?.release()
        primaryLock = nil

        switch MacSingleInstanceFileLock.tryAcquire(at: lockURL, pid: 6464) {
        case .acquired(let lock):
            lock.release()
            expectEqual(true, true, "reacquire_after_release_succeeds")
        default:
            expectEqual(false, true, "reacquire_after_release_succeeds")
        }
        #endif

        // 6. Source wiring contracts ensuring guard runs BEFORE daemon & window startup.
        let appSrc = try String(contentsOfFile: "apps/apple/Pebble/PebbleApp.swift", encoding: .utf8)
        let guardIdx = appSrc.range(of: "MacSingleInstanceGuard.shared.acquireOrExitExistingInstance")?.lowerBound
        let daemonIdx = appSrc.range(of: "DesktopHostManager.shared.startDaemonIfNeeded()")?.lowerBound
        expectEqual(guardIdx != nil && daemonIdx != nil && guardIdx! < daemonIdx!, true, "guard_runs_before_startDaemonIfNeeded")
        expectEqual(appSrc.contains("MacSingleInstanceGuard.shared.startObservingActivationRequests"), true, "primary_observes_activation_requests")

        let delegateSrc = try String(contentsOfFile: "apps/apple/Pebble/PushManager.swift", encoding: .utf8)
        expectEqual(delegateSrc.contains("MacSingleInstanceGuard.shared.release()"), true, "delegate_releases_single_instance_lock_on_terminate")

        if failed > 0 {
            fputs("MacSingleInstanceGuardTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("MacSingleInstanceGuardTests: \(passed) passed, 0 failed")
    }
}
