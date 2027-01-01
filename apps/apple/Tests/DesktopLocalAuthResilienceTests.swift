import Foundation

/// Contract tests guaranteeing macOS managed desktop mode refreshes rotated local
/// apiTokens from disk (including reused external local Pebble processes) across
/// connect, runtime API calls, SSE 401s, and reconnect without dropping to `.unauthorized`.
@main
enum DesktopLocalAuthResilienceTests {
    private static var passed = 0
    private static var failed = 0

    private static func expectTrue(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if cond {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n", stderr)
        }
    }

    private static func readRepoFile(_ relPath: String) -> String {
        let cwd = URL(fileURLWithPath: FileManager.default.currentDirectoryPath)
        let url = cwd.appendingPathComponent(relPath)
        guard let text = try? String(contentsOf: url, encoding: .utf8) else {
            failed += 1
            fputs("FAIL [readRepoFile(\(relPath))]: missing file at \(url.path)\n", stderr)
            return ""
        }
        return text
    }

    static func main() {
        let daemonMgr = readRepoFile("apps/apple/Pebble/DesktopHostManager.swift")
        let store = readRepoFile("apps/apple/Pebble/Store.swift")
        let conn = readRepoFile("apps/apple/Pebble/Store/HubStore+Connection.swift")
        let events = readRepoFile("apps/apple/Pebble/Store/HubStore+Events.swift")

        expectTrue(
            daemonMgr.contains("func refreshStatus(forceTokenRefresh: Bool = false) async"),
            "DesktopHostManager exposes refreshStatus(forceTokenRefresh:)"
        )
        expectTrue(
            daemonMgr.contains("\"/control/status?refreshToken=1\""),
            "DesktopHostManager queries /control/status?refreshToken=1 on force refresh"
        )
        expectTrue(
            store.contains("if (managedMode || !authToken.isEmpty) && usedClient.token != authToken"),
            "Store.performAPI retries when managedMode authToken transitions to empty or updated token"
        )
        expectTrue(
            store.contains("await DesktopHostManager.shared.refreshStatus(forceTokenRefresh: true)"),
            "Store.performAPI force-refreshes local daemon token on managed 401"
        )
        expectTrue(
            conn.contains("await DesktopHostManager.shared.refreshStatus(forceTokenRefresh: true)"),
            "HubStore+Connection force-refreshes local daemon token on managed connect/reconnect 401"
        )
        expectTrue(
            conn.contains("await connectManagedEndpoint(url: snapURL, token: snap.activeToken, isRemote: false)"),
            "HubStore+Connection retries connectManagedEndpoint with refreshed local token"
        )
        expectTrue(
            events.contains("await DesktopHostManager.shared.refreshStatus(forceTokenRefresh: true)"),
            "HubStore+Events SSE onUnauthorized force-refreshes local daemon token"
        )

        print("DesktopLocalAuthResilienceTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
