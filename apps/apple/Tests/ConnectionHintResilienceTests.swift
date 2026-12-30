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
        testIsSiblingPeerUnauthorizedError()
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

    private static func extractPeerID(from raw: String) -> String? {
        let lower = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let prefix = "pebble://mesh/"
        guard lower.hasPrefix(prefix) else { return nil }
        let rest = lower.dropFirst(prefix.count)
        let end = rest.firstIndex { $0 == "@" || $0 == "?" || $0 == "#" || $0 == "/" } ?? rest.endIndex
        let pid = String(rest[..<end])
        return pid.isEmpty ? nil : pid
    }

    private static func isSiblingPeerUnauthorizedError(message: String, unauthorized: Bool, primaryAddress: String) -> Bool {
        guard unauthorized,
              let offending = extractUnauthorizedPeerShortID(from: message)?.lowercased(),
              let primary = extractPeerID(from: primaryAddress)?.lowercased() else {
            return false
        }
        return !primary.hasPrefix(offending) && !offending.hasPrefix(primary)
    }

    private static func testIsSiblingPeerUnauthorizedError() {
        let primary = "pebble://mesh/a0c19999deadbeef@192.168.1.50:4433"
        expectTrue(
            isSiblingPeerUnauthorizedError(
                message: "host health probe failed: race health probe unauthorized status 401 from peer:4693abcd@10.0.0.2:4433",
                unauthorized: true,
                primaryAddress: primary
            ),
            "sibling peer 401 is classified as sibling unauthorized"
        )
        expectFalse(
            isSiblingPeerUnauthorizedError(
                message: "host health probe failed: race health probe unauthorized status 401 from peer:a0c19999@192.168.1.50:4433",
                unauthorized: true,
                primaryAddress: primary
            ),
            "primary peer 401 is not classified as sibling unauthorized"
        )
        expectFalse(
            isSiblingPeerUnauthorizedError(
                message: "host health probe failed: race health probe unauthorized status 401 from peer:4693abcd@10.0.0.2:4433",
                unauthorized: true,
                primaryAddress: "https://hub.example.com"
            ),
            "non-mesh primary address does not suppress 401"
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
        expectTrue(iosSrc.contains("demotePeerRouteHint(matchingPeerShortID:"), "iOS demotes offending peer on 401 via ProfileRouteHintsStore v2")
        expectTrue(iosSrc.contains("ProfileRouteHintsStore.shared"), "iOS uses unified ProfileRouteHintsStore v2")
        expectFalse(iosSrc.contains("persistLearnedMeshFallbackHosts("), "iOS stops writing learned links back to ServerProfile.fallbackHosts")
        expectFalse(iosSrc.contains("message: \"race health probe unauthorized status"), "iOS removes fake race health probe string patch")
        expectTrue(iosSrc.contains("isSiblingPeerUnauthorizedError("), "iOS guards sibling peer 401 from triggering unauthorized gate")
        expectTrue(iosSrc.contains("primaryPeerID: primaryPeerID"), "iOS passes primaryPeerID to Tunnel.startRace")
        expectTrue(iosSrc.contains("/api/auth/upgrade-device-token"), "iOS supports silent legacy apiToken upgrade to cluster deviceToken")
        expectFalse(androidSrc.contains("clearMeshEntryHints(profile)"), "Android catch block never clears all meshEntryHints")
        expectFalse(androidSrc.contains("clearDirectMeshHint(primaryNorm.cleanAddress)"), "Android catch block never clears primary directMeshHint")
        expectTrue(androidSrc.contains("routeHintsStore().demotePeer("), "Android demotes offending peer on 401 via ProfileRouteHintsStore v2")
        expectTrue(androidSrc.contains("routeHintsStore().invalidateWinner("), "Android invalidates winner on race failure via ProfileRouteHintsStore v2")
        expectTrue(androidSrc.contains("isSiblingPeerUnauthorizedError("), "Android guards sibling peer 401 from triggering unauthorized gate")
        expectTrue(androidSrc.contains("primaryPeerId ="), "Android passes primaryPeerId to PebbleTunnel.startRace")
        expectTrue(androidSrc.contains("/api/auth/upgrade-device-token"), "Android supports silent legacy apiToken upgrade to cluster deviceToken")
        expectTrue(storeSrc.contains("guard !usedClient.base.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else"), "Store.performAPI guards empty baseURL")
        expectTrue(storeSrc.contains("waitForSilentReconnectIfNeeded"), "Apple Store.performAPI gates requests during silent reconnect")
        expectTrue(storeSrc.contains("func runSilentReconnectOnce("), "Apple Store provides single-flight silent reconnect gate")
        expectTrue(storeSrc.contains("ProfileRouteHintsStore.shared.demotePeer("), "Apple runtime silent reconnect demotes offending peer before reconnecting")
        expectTrue(iosSrc.contains("he.code == HubError.codeAuthRevoked"), "Apple connectProfile preserves explicit auth_revoked without rewriting to peer_token_mismatch")
        expectTrue(iosSrc.contains("privateLanCandidateIDs"), "Apple cellular filtering preserves cached WAN HTTPS routes")
        expectTrue(iosSrc.contains("beginSilentReconnectGate()"), "Apple reconnect(silent: true) engages silent reconnect gate")
        expectTrue(androidSrc.contains("beginSilentReconnectGate()"), "Android reconnectImpl(silent = true) engages silent reconnect gate")
        if let appleBotsSrc = try? String(contentsOfFile: "\(root)/apps/apple/Pebble/Store/HubStore+Bots.swift", encoding: .utf8) {
            expectFalse(appleBotsSrc.contains("sendMessage tunnel error, triggering silent reconnect"), "Apple sendMessage delegates tunnel retry to unified performAPI middleware")
            expectTrue(appleBotsSrc.contains("effectiveClientMsgId"), "Apple sendMessage preserves clientMsgId across tunnel retries")
        }
        if let pushSrc = try? String(contentsOfFile: "\(root)/apps/apple/Pebble/PushManager.swift", encoding: .utf8),
           let guardSrc = try? String(contentsOfFile: "\(root)/apps/apple/Pebble/MacSingleInstanceGuard.swift", encoding: .utf8) {
            expectTrue(pushSrc.contains("SIGTERM") && pushSrc.contains("markCleanExit()"), "macOS installs SIGTERM clean-exit handler")
            expectTrue(guardSrc.contains("markCleanExit()"), "macOS single-instance guard marks clean exit before Darwin.exit(0)")
        }
        if let apiSrc = try? String(contentsOfFile: "\(root)/apps/apple/Pebble/API.swift", encoding: .utf8),
           let meshOnboardSrc = try? String(contentsOfFile: "\(root)/apps/apple/Pebble/Store/HubStore+MeshOnboarding.swift", encoding: .utf8),
           let appSrc = try? String(contentsOfFile: "\(root)/apps/apple/Pebble/PebbleApp.swift", encoding: .utf8) {
            expectTrue(apiSrc.contains("codeTunnelTransient") && apiSrc.contains("codeTunnelUnreachable") && apiSrc.contains("codeTunnelRelayFailed"), "Apple API defines granular tunnel error codes")
            expectTrue(apiSrc.contains("friendlyRawNetworkErrorKey("), "Apple errText sanitizes raw Go tunnel race error strings")
            expectTrue(apiSrc.contains("netTunnelUnavailable") && apiSrc.contains("netRelayFailed"), "Apple errText maps tunnel_transient/unreachable/relay_failed to localized strings")
            expectTrue(meshOnboardSrc.contains("func currentNetworkIsCellularOnly()") && meshOnboardSrc.contains("monitor.currentPath"), "Apple CellularPathState falls back synchronously to NWPathMonitor.currentPath on cold start")
            expectTrue(meshOnboardSrc.contains("onCellular: currentNetworkIsCellularOnly()"), "Apple MeshOnboarding passes onCellular to Tunnel.startRace")
            expectTrue(iosSrc.contains("onCellular: currentNetworkIsCellularOnly()"), "Apple HubStore+Connection uses unified currentNetworkIsCellularOnly()")
            expectTrue(appSrc.contains("ensureNetworkRoamMonitorStarted()"), "Apple PebbleApp prewarms network path monitor at startup")
        }
        if let androidOnboardSrc = try? String(contentsOfFile: "\(root)/apps/android/app/src/main/java/ai/pebble/android/data/PebbleStoreMeshOnboarding.kt", encoding: .utf8) {
            expectTrue(androidOnboardSrc.contains("onCellular = onCellular"), "Android MeshOnboarding passes onCellular to PebbleTunnel.startRace")
        }
    }
}
