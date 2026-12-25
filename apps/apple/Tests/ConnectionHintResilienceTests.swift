import Foundation

/// Unit & contract tests for connection hint preservation, durable mesh fallback persistence,
/// and reconnect empty-baseURL API guarding.
@main
enum ConnectionHintResilienceTests {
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
        testExtractUnauthorizedPeerShortID()
        testNoCacheWipeOnRaceErrorContracts()
        print("ConnectionHintResilienceTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }

    private static func extractUnauthorizedPeerShortID(from msgRaw: String) -> String? {
        let msg = msgRaw.lowercased()
        guard msg.contains("race health probe unauthorized status 401")
                || msg.contains("race health probe unauthorized status 403"),
              let range = msg.range(of: "from peer:") else {
            return nil
        }
        let rest = msg[range.upperBound...]
        let end = rest.firstIndex { !$0.isLetter && !$0.isNumber } ?? rest.endIndex
        let id = String(rest[..<end]).trimmingCharacters(in: .whitespacesAndNewlines)
        return id.isEmpty ? nil : id
    }

    private static func testExtractUnauthorizedPeerShortID() {
        expectEqual(
            extractUnauthorizedPeerShortID(from: "host health probe failed: race health probe unauthorized status 401 from peer:4908b6be@100.103.254.44:4433"),
            "4908b6be",
            "extract 401 peer short ID with host:port"
        )
        expectEqual(
            extractUnauthorizedPeerShortID(from: "race health probe unauthorized status 403 from peer:12d3koow(relay)"),
            "12d3koow",
            "extract 403 peer short ID with relay suffix"
        )
        expectEqual(
            extractUnauthorizedPeerShortID(from: "tailcat dial udp 4433: context deadline exceeded"),
            nil,
            "ignore transient timeout error"
        )
    }

    private static func testNoCacheWipeOnRaceErrorContracts() {
        let root = FileManager.default.currentDirectoryPath
        guard let iosSrc = try? String(contentsOfFile: "\(root)/apps/apple/Pebble/Store/HubStore+Connection.swift", encoding: .utf8),
              let androidSrc = try? String(contentsOfFile: "\(root)/apps/android/app/src/main/java/ai/pebble/android/data/PebbleStoreConnection.kt", encoding: .utf8),
              let storeSrc = try? String(contentsOfFile: "\(root)/apps/apple/Pebble/Store.swift", encoding: .utf8) else {
            failed += 1
            fputs("FAIL [read sources] could not read target files from \(root)\n", stderr)
            return
        }
        expectFalse(iosSrc.contains("clearMeshEntryHints(for: routeKey)"), "iOS catch block never clears all meshEntryHints")
        expectFalse(iosSrc.contains("clearDirectMeshHint(for: primaryNorm.cleanAddress)"), "iOS catch block never clears primary directMeshHint")
        expectTrue(iosSrc.contains("demoteMeshEntryHint(matchingPeerShortID:"), "iOS demotes offending peer on 401")
        expectTrue(iosSrc.contains("persistLearnedMeshFallbackHosts("), "iOS durably persists learned mesh fallbackHosts")
        expectTrue(iosSrc.contains("mergeLearnedMeshFallbackHosts("), "iOS defines mergeLearnedMeshFallbackHosts helper")
        expectFalse(androidSrc.contains("clearMeshEntryHints(profile)"), "Android catch block never clears all meshEntryHints")
        expectFalse(androidSrc.contains("clearDirectMeshHint(primaryNorm.cleanAddress)"), "Android catch block never clears primary directMeshHint")
        expectTrue(storeSrc.contains("guard !usedClient.base.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else"), "Store.performAPI guards empty baseURL")
    }
}
