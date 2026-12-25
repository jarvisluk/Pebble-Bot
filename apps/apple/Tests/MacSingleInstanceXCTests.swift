import XCTest
@testable import Pebble

final class MacSingleInstanceXCTests: XCTestCase {
    func testPolicyBypassesForTestAndRegressionModes() {
        XCTAssertTrue(MacSingleInstancePolicy.shouldEnforce(environment: [:], isRegressionMode: false))
        XCTAssertFalse(MacSingleInstancePolicy.shouldEnforce(environment: [:], isRegressionMode: true))
        XCTAssertFalse(MacSingleInstancePolicy.shouldEnforce(environment: ["PEBBLE_UITEST_MODE": "1"], isRegressionMode: false))
        XCTAssertFalse(MacSingleInstancePolicy.shouldEnforce(environment: ["PEBBLE_REGRESSION_MODE": "1"], isRegressionMode: false))
        XCTAssertFalse(MacSingleInstancePolicy.shouldEnforce(environment: ["PEBBLE_REGRESSION_URL": "http://127.0.0.1:41234"], isRegressionMode: false))
        XCTAssertFalse(MacSingleInstancePolicy.shouldEnforce(environment: ["XCTestConfigurationFilePath": "/tmp/x.xctestconfiguration"], isRegressionMode: false))
        XCTAssertFalse(MacSingleInstancePolicy.shouldEnforce(environment: ["PEBBLE_DESKTOP_SINGLE_INSTANCE": "off"], isRegressionMode: false))
        XCTAssertTrue(MacSingleInstancePolicy.shouldEnforce(environment: ["PEBBLE_UITEST_MODE": "0"], isRegressionMode: false))
    }

    func testScopeKeySeparatesCustomDataDirectories() {
        let defScope = MacSingleInstancePolicy.scope(bundleIdentifier: "local.pebble.desktop", environment: [:])
        XCTAssertTrue(defScope.isDefaultDataDir)
        XCTAssertEqual(defScope.key, "local.pebble.desktop.default")

        let dirA = MacSingleInstancePolicy.scope(bundleIdentifier: "local.pebble.desktop", environment: ["PEBBLE_DATA_DIR": "/tmp/pebble-data-a"])
        let dirASlash = MacSingleInstancePolicy.scope(bundleIdentifier: "local.pebble.desktop", environment: ["BOT_HUB_DATA_DIR": "/tmp/pebble-data-a/"])
        let dirB = MacSingleInstancePolicy.scope(bundleIdentifier: "local.pebble.desktop", environment: ["PEBBLE_DATA_DIR": "/tmp/pebble-data-b"])
        XCTAssertFalse(dirA.isDefaultDataDir)
        XCTAssertEqual(dirA.key, dirASlash.key)
        XCTAssertNotEqual(dirA.key, dirB.key)
        XCTAssertNotEqual(dirA.key, defScope.key)
    }

    func testActivationNotificationFiltering() {
        let scope = "local.pebble.desktop.default"
        XCTAssertTrue(MacSingleInstancePolicy.shouldHandleActivationNotification(
            notificationObject: scope,
            userInfo: ["senderPid": 8888, "reveal": true],
            expectedScopeKey: scope,
            currentPID: 1001
        ))
        XCTAssertFalse(MacSingleInstancePolicy.shouldHandleActivationNotification(
            notificationObject: scope,
            userInfo: ["senderPid": 1001, "reveal": true],
            expectedScopeKey: scope,
            currentPID: 1001
        ))
        XCTAssertFalse(MacSingleInstancePolicy.shouldHandleActivationNotification(
            notificationObject: "local.pebble.desktop.d123456",
            userInfo: ["senderPid": 8888, "reveal": true],
            expectedScopeKey: scope,
            currentPID: 1001
        ))
        XCTAssertFalse(MacSingleInstancePolicy.shouldHandleActivationNotification(
            notificationObject: scope,
            userInfo: ["senderPid": 8888, "reveal": false],
            expectedScopeKey: scope,
            currentPID: 1001
        ))
    }

    func testRevealWindowRespectsHiddenFlags() {
        XCTAssertTrue(MacSingleInstancePolicy.shouldRevealExistingWindow(arguments: ["Pebble"], environment: [:]))
        XCTAssertFalse(MacSingleInstancePolicy.shouldRevealExistingWindow(arguments: ["Pebble", "--background"], environment: [:]))
        XCTAssertFalse(MacSingleInstancePolicy.shouldRevealExistingWindow(arguments: ["Pebble", "--hidden"], environment: [:]))
        XCTAssertFalse(MacSingleInstancePolicy.shouldRevealExistingWindow(arguments: ["Pebble", "--start-hidden"], environment: [:]))
        XCTAssertFalse(MacSingleInstancePolicy.shouldRevealExistingWindow(arguments: ["Pebble"], environment: ["PEBBLE_START_HIDDEN": "1"]))
    }

    #if os(macOS)
    func testFileLockPreventsConcurrentAcquisitionAndReportsOwnerPID() {
        let tmpDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("pebble-xctest-lock-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: tmpDir) }
        let lockURL = tmpDir.appendingPathComponent("instance.lock")

        guard case .acquired(let primary) = MacSingleInstanceFileLock.tryAcquire(at: lockURL, pid: 7777) else {
            return XCTFail("expected primary lock acquisition to succeed")
        }
        defer { primary.release() }

        switch MacSingleInstanceFileLock.tryAcquire(at: lockURL, pid: 8888) {
        case .alreadyLocked(let ownerPID):
            XCTAssertEqual(ownerPID, 7777)
        default:
            XCTFail("expected second lock acquisition to fail with .alreadyLocked")
        }

        primary.release()
        guard case .acquired(let next) = MacSingleInstanceFileLock.tryAcquire(at: lockURL, pid: 9999) else {
            return XCTFail("expected lock re-acquisition to succeed after release")
        }
        next.release()
    }
    #endif
}
