import Foundation

@main
enum NetworkTransitionTrackerTests {
    private static var passed = 0
    private static var failed = 0

    private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func expectTrue(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        expectEqual(cond, true, label, file: file, line: line)
    }

    private static func expectFalse(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        expectEqual(cond, false, label, file: file, line: line)
    }

    static func main() {
        testSuppressesInitialAndDuplicateSnapshots()
        testDetectsInterfaceSwitchesAndRecovery()
        testDebouncerCoalescesBurst()
        testHostWiringContracts()
        print("NetworkTransitionTrackerTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }

    private static func testSuppressesInitialAndDuplicateSnapshots() {
        let tracker = NetworkTransitionTracker()
        let wifi = NetworkPathSignature(isSatisfied: true, interface: "wifi", isExpensive: false, isConstrained: false)
        expectFalse(tracker.observe(wifi), "initial satisfied snapshot does not trigger")
        expectFalse(tracker.observe(wifi), "repeated identical wifi snapshot does not trigger")

        let offlineTracker = NetworkTransitionTracker()
        let offline = NetworkPathSignature(isSatisfied: false, interface: "none", isExpensive: false, isConstrained: false)
        expectFalse(offlineTracker.observe(offline), "initial offline snapshot does not trigger")
        expectTrue(offlineTracker.observe(wifi), "initial offline -> wifi recovery triggers")
    }

    private static func testDetectsInterfaceSwitchesAndRecovery() {
        let tracker = NetworkTransitionTracker()
        let wifi = NetworkPathSignature(isSatisfied: true, interface: "wifi", isExpensive: false, isConstrained: false)
        let cellular = NetworkPathSignature(isSatisfied: true, interface: "cellular", isExpensive: true, isConstrained: false)
        let ethernet = NetworkPathSignature(isSatisfied: true, interface: "ethernet", isExpensive: false, isConstrained: false)
        let offline = NetworkPathSignature(isSatisfied: false, interface: "none", isExpensive: false, isConstrained: false)

        expectFalse(tracker.observe(wifi), "seed wifi")
        expectTrue(tracker.observe(cellular), "wifi -> cellular triggers")
        expectFalse(tracker.observe(cellular), "duplicate cellular suppressed")
        expectTrue(tracker.observe(wifi), "cellular -> wifi triggers")
        expectFalse(tracker.observe(offline), "wifi -> offline does not trigger immediately")
        expectTrue(tracker.observe(wifi), "offline -> wifi recovery triggers")
        expectTrue(tracker.observe(ethernet), "wifi -> ethernet triggers")
    }

    private final class AtomicCounter: @unchecked Sendable {
        private let lock = NSLock()
        private var value = 0
        func increment() {
            lock.lock()
            value += 1
            lock.unlock()
        }
        func get() -> Int {
            lock.lock()
            defer { lock.unlock() }
            return value
        }
    }

    private static func testDebouncerCoalescesBurst() {
        let counter = AtomicCounter()
        let sem = DispatchSemaphore(value: 0)
        let debouncer = NetworkRoamDebouncer(debounceInterval: 0.05) {
            counter.increment()
            sem.signal()
        }
        for _ in 0..<5 {
            debouncer.schedule()
            usleep(5_000)
        }
        let waitResult = sem.wait(timeout: .now() + 1.0)
        expectEqual(waitResult, .success, "debouncer fires once after burst")
        usleep(80_000)
        expectEqual(counter.get(), 1, "rapid 5-event burst coalesces into single trigger")
    }

    private static func testHostWiringContracts() {
        let root = FileManager.default.currentDirectoryPath
        guard let apiSrc = try? String(contentsOfFile: "\(root)/apps/apple/Pebble/API.swift", encoding: .utf8),
              let onboardSrc = try? String(contentsOfFile: "\(root)/apps/apple/Pebble/Store/HubStore+MeshOnboarding.swift", encoding: .utf8),
              let modSrc = try? String(contentsOfFile: "\(root)/apps/android/app/src/main/java/bothub/tunnel/BothubTunnelModule.kt", encoding: .utf8),
              let tunSrc = try? String(contentsOfFile: "\(root)/apps/android/app/src/main/java/ai/pebble/android/data/PebbleTunnel.kt", encoding: .utf8),
              let storeSrc = try? String(contentsOfFile: "\(root)/apps/android/app/src/main/java/ai/pebble/android/data/PebbleStore.kt", encoding: .utf8) else {
            failed += 1
            fputs("FAIL [read sources] could not read target files from \(root)\n", stderr)
            return
        }
        expectTrue(apiSrc.contains("PebbleNotifyNetworkChanged()"), "Apple API.swift calls PebbleNotifyNetworkChanged()")
        expectTrue(apiSrc.contains("ensureNetworkRoamMonitorStarted()"), "Apple Tunnel ensures roam monitor started")
        expectTrue(onboardSrc.contains("Tunnel.notifyNetworkChanged()"), "Apple NWPathMonitor dispatches Tunnel.notifyNetworkChanged()")
        expectTrue(modSrc.contains("external fun nativeNotifyNetworkChanged()"), "Android BothubTunnelModule declares nativeNotifyNetworkChanged")
        expectTrue(tunSrc.contains("BothubTunnelModule.nativeNotifyNetworkChanged()"), "Android PebbleTunnel calls nativeNotifyNetworkChanged")
        expectTrue(storeSrc.contains("PebbleTunnel.notifyNetworkChanged()"), "Android NetworkCallback invokes PebbleTunnel.notifyNetworkChanged()")
        expectTrue(storeSrc.contains("override fun onLost(network: Network)"), "Android NetworkCallback tracks onLost for recovery transitions")
    }
}
