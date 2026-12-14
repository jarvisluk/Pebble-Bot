import XCTest
@testable import Pebble

final class DesktopShortcutMapperTests: XCTestCase {
    func testMacToLinuxCmdShortcutsMapToCtrl() {
        let input: [String: Any] = ["kind": "key", "key": "c", "code": "KeyC", "meta": true]
        let out = DesktopShortcutMapper.translate(input, clientIsMac: true, remotePlatform: "linux", enabled: true)
        XCTAssertEqual(out["key"] as? String, "c")
        XCTAssertEqual(out["ctrl"] as? Bool, true)
        XCTAssertEqual(out["meta"] as? Bool, false)
    }

    func testMacToWindowsCmdNavigationMapsToHomeEnd() {
        let left: [String: Any] = ["kind": "key", "key": "ArrowLeft", "code": "ArrowLeft", "meta": true, "shift": true]
        let outLeft = DesktopShortcutMapper.translate(left, clientIsMac: true, remotePlatform: "windows", enabled: true)
        XCTAssertEqual(outLeft["key"] as? String, "Home")
        XCTAssertEqual(outLeft["code"] as? String, "Home")
        XCTAssertEqual(outLeft["shift"] as? Bool, true)
        XCTAssertEqual(outLeft["meta"] as? Bool, false)
        XCTAssertNil(outLeft["ctrl"] as? Bool)

        let down: [String: Any] = ["kind": "key", "key": "ArrowDown", "code": "ArrowDown", "meta": true]
        let outDown = DesktopShortcutMapper.translate(down, clientIsMac: true, remotePlatform: "windows", enabled: true)
        XCTAssertEqual(outDown["key"] as? String, "End")
        XCTAssertEqual(outDown["ctrl"] as? Bool, true)
        XCTAssertEqual(outDown["meta"] as? Bool, false)
    }

    func testMacToLinuxOptionWordNavMapsToCtrl() {
        let optBack: [String: Any] = ["kind": "key", "key": "Backspace", "code": "Backspace", "alt": true]
        let out = DesktopShortcutMapper.translate(optBack, clientIsMac: true, remotePlatform: "linux", enabled: true)
        XCTAssertEqual(out["key"] as? String, "Backspace")
        XCTAssertEqual(out["ctrl"] as? Bool, true)
        XCTAssertEqual(out["alt"] as? Bool, false)
    }

    func testMacToLinuxNativeCtrlRemainsPassthrough() {
        let ctrlC: [String: Any] = ["kind": "keydown", "key": "c", "code": "KeyC", "ctrl": true]
        let out = DesktopShortcutMapper.translate(ctrlC, clientIsMac: true, remotePlatform: "linux", enabled: true)
        XCTAssertEqual(out["ctrl"] as? Bool, true)
        XCTAssertNil(out["meta"] as? Bool)
    }

    func testMacToMacRemainsUnchanged() {
        let cmdC: [String: Any] = ["kind": "key", "key": "c", "code": "KeyC", "meta": true]
        let out = DesktopShortcutMapper.translate(cmdC, clientIsMac: true, remotePlatform: "darwin", enabled: true)
        XCTAssertEqual(out["meta"] as? Bool, true)
        XCTAssertNil(out["ctrl"] as? Bool)
        XCTAssertFalse(DesktopShortcutMapper.shouldSuppressStandaloneCommand(clientIsMac: true, remotePlatform: "darwin", enabled: true))
    }

    func testStandaloneCommandSuppressionOnlyForMacToNonMac() {
        XCTAssertTrue(DesktopShortcutMapper.shouldSuppressStandaloneCommand(clientIsMac: true, remotePlatform: "linux", enabled: true))
        XCTAssertTrue(DesktopShortcutMapper.shouldSuppressStandaloneCommand(clientIsMac: true, remotePlatform: "windows", enabled: true))
        XCTAssertFalse(DesktopShortcutMapper.shouldSuppressStandaloneCommand(clientIsMac: true, remotePlatform: "linux", enabled: false))
        XCTAssertFalse(DesktopShortcutMapper.shouldSuppressStandaloneCommand(clientIsMac: true, remotePlatform: "", enabled: true))
        XCTAssertFalse(DesktopShortcutMapper.shouldSuppressStandaloneCommand(clientIsMac: false, remotePlatform: "linux", enabled: true))
    }

    func testNonMacToMacCtrlShortcutsMapToCmd() {
        let ctrlV: [String: Any] = ["kind": "keydown", "key": "v", "code": "KeyV", "ctrl": true]
        let out = DesktopShortcutMapper.translate(ctrlV, clientIsMac: false, remotePlatform: "darwin", enabled: true)
        XCTAssertEqual(out["meta"] as? Bool, true)
        XCTAssertEqual(out["ctrl"] as? Bool, false)
    }
}
