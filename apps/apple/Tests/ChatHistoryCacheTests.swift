import Foundation
#if canImport(AppKit)
import AppKit
typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit
typealias PlatformImage = UIImage
#endif

@main
enum ChatHistoryCacheTests {
    private static var passed = 0
    private static var failed = 0

    private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if cond {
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

    private static func msg(
        _ id: String,
        role: String = "assistant",
        from: String? = nil,
        text: String? = nil,
        sessionId: String? = nil,
        turn: Int? = nil,
        durationMs: Double? = nil
    ) -> ChatMessage {
        ChatMessage(
            id: id,
            botId: "alpha",
            sessionId: sessionId,
            turn: turn,
            role: role,
            from: from,
            to: nil,
            text: text ?? "msg-\(id)",
            media: nil,
            stage: nil,
            createdAt: "2026-12-01T00:00:00Z",
            tools: nil,
            durationMs: durationMs,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil
        )
    }

    static func main() async {
        let infoWithHost = ServerInfo(protocolVersion: 2, minClientProtocol: 2, minNodeProtocol: 2, version: "1.0", hostId: "mac-mini-01", capabilities: nil)
        expectEqual(
            resolveManagedCacheScope(serverInfo: infoWithHost, baseURL: "http://127.0.0.1:54321", isRemote: true),
            "managed:mac-mini-01",
            "managed scope uses hostId"
        )
        let infoNoHost = ServerInfo(protocolVersion: 2, minClientProtocol: 2, minNodeProtocol: 2, version: "1.0", hostId: nil, capabilities: nil)
        expectEqual(
            resolveManagedCacheScope(serverInfo: infoNoHost, baseURL: "http://127.0.0.1:3789", isRemote: false),
            "managed:local:http://127.0.0.1:3789",
            "managed scope falls back to local URL"
        )

        let rawList = [
            msg("m1"),
            msg("cmd_1", role: "system", from: "command", text: "status"),
            msg("m2"),
            msg("error_2", role: "system", from: "error", text: "err"),
            msg("m3"),
            msg("m4"),
        ]
        let prepared = prepareMessagesForCache(rawList, limit: 2)
        expectEqual(prepared.map(\.id), ["m3", "m4"], "prepareMessagesForCache strips synthetic and trims")

        let fetched = [msg("m2", durationMs: 10), msg("m3")]
        let current = [
            msg("m1"),
            msg("m2", durationMs: 250),
            msg("m3"),
            msg("m4"),
            msg("cmd_9", role: "system", from: "command", text: "/status"),
        ]
        let (mergedFetched, hadDurableChange) = mergeFetchedMessages(
            fetched: fetched,
            current: current,
            preFetchIds: Set(["m1", "m2", "m3", "cmd_9"]),
            updatedIds: Set(["m2"])
        )
        expectEqual(mergedFetched.map(\.id), ["m2", "m3", "m4", "cmd_9"], "mergeFetchedMessages order & preservation")
        expectEqual(mergedFetched[0].durationMs, 250, "mergeFetchedMessages preserves newer updated metadata")
        expectEqual(hadDurableChange, true, "mergeFetchedMessages flags concurrent durable changes")

        let cached = [msg("m1", sessionId: "s1", turn: 1), msg("m2", sessionId: "s1", turn: 1, durationMs: 0)]
        let live = [
            msg("m2", sessionId: "s1", turn: 1, durationMs: 300),
            msg("m3", role: "user", sessionId: "s2", turn: 1),
            msg("rot1", role: "context_rotation", sessionId: "s2", turn: 0),
        ]
        let (hydrated, dirty) = mergeCachedWithInMemory(cached: cached, inMemory: live)
        expectEqual(dirty, true, "mergeCachedWithInMemory marks dirty on durable diffs")
        expectEqual(hydrated.map(\.id), ["m1", "m2", "rot1", "m3"], "mergeCachedWithInMemory merges and orders rotation")
        expectEqual(hydrated[1].durationMs, 300, "mergeCachedWithInMemory applies live update")

        let tmpDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("pebble-chat-cache-test-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: tmpDir) }
        let cache = ChatHistoryCache(baseDirectory: tmpDir)

        await cache.writeBot(scope: "profile:s1", botId: "alpha", messages: rawList, etag: "\"etag-a\"")
        await cache.writeBot(scope: "profile:s1", botId: "beta", messages: [msg("b1")], etag: "\"etag-b\"")
        await cache.writeBot(scope: "profile:s2", botId: "alpha", messages: [msg("other1")], etag: "\"etag-other\"")

        let loadedScope1 = await cache.readScope("profile:s1", botIds: ["alpha", "beta"])
        expectEqual(loadedScope1.count, 2, "readScope loads both bots")
        expectEqual(loadedScope1["alpha"]?.etag, "\"etag-a\"", "alpha etag preserved")
        expectEqual(loadedScope1["alpha"]?.messages.map(\.id), ["m1", "m2", "m3", "m4"], "synthetic stripped on disk")
        expectEqual(loadedScope1["beta"]?.messages.map(\.id), ["b1"], "beta history preserved")

        let loadedScope2 = await cache.readBot(scope: "profile:s2", botId: "alpha")
        expectEqual(loadedScope2?.messages.map(\.id), ["other1"], "scopes are isolated")

        await cache.pruneScope("profile:s1", validBotIds: Set(["alpha"]))
        expect(await cache.readBot(scope: "profile:s1", botId: "beta") == nil, "pruneScope removes stale bot")
        expect(await cache.readBot(scope: "profile:s1", botId: "alpha") != nil, "pruneScope keeps valid bot")

        let busyBot = BotStatus(
            id: "alpha",
            name: "Alpha",
            busy: true,
            compacting: true,
            queued: 3,
            liveTurn: LiveTurn(turnId: "t1", sessionId: "s1", turn: 1, lastTool: "bash", text: "working")
        )
        let sanitized = sanitizeCachedBots([busyBot])
        expectEqual(sanitized.count, 1, "sanitizeCachedBots keeps bot count")
        expectEqual(sanitized[0].busy, false, "sanitizeCachedBots clears busy")
        expectEqual(sanitized[0].compacting, false, "sanitizeCachedBots clears compacting")
        expectEqual(sanitized[0].queued, 0, "sanitizeCachedBots clears queued")
        expect(sanitized[0].liveTurn == nil, "sanitizeCachedBots clears liveTurn")

        await cache.writeBotSnapshot(
            scope: "profile:s1",
            bots: [busyBot],
            last: [
                "alpha": msg("m4"),
                "ghost": msg("g1"),
                "cmd": msg("cmd_1", role: "system", from: "command"),
            ]
        )
        await cache.pruneScope("profile:s1", validBotIds: Set(["alpha"]))
        let loadedSnap = cache.readBotSnapshotSync(scope: "profile:s1")
        expect(loadedSnap != nil, "readBotSnapshotSync loads persisted snapshot after prune")
        expectEqual(loadedSnap?.bots.map(\.id), ["alpha"], "snapshot preserves bots")
        expectEqual(loadedSnap?.bots.first?.busy, false, "snapshot persists sanitized busy=false")
        expectEqual(loadedSnap?.last.keys.sorted(), ["alpha"], "snapshot filters stale and synthetic last previews")

        await cache.deleteBot(scope: "profile:s1", botId: "alpha")
        expect(await cache.readBot(scope: "profile:s1", botId: "alpha") == nil, "deleteBot removes target bot")

        await cache.removeScope("profile:s2")
        expect(await cache.readBot(scope: "profile:s2", botId: "alpha") == nil, "removeScope wipes scope directory")

        expectEqual(shouldShowConnectionGate(managedMode: false, hasActiveServer: false, connState: .idle), true, "fresh mobile shows gate")
        expectEqual(shouldShowConnectionGate(managedMode: false, hasActiveServer: true, connState: .connecting), false, "configured mobile skips gate while connecting")
        expectEqual(shouldShowConnectionGate(managedMode: false, hasActiveServer: true, connState: .error), false, "configured mobile skips gate on transient error")
        expectEqual(shouldShowConnectionGate(managedMode: false, hasActiveServer: true, connState: .unauthorized), true, "mobile shows gate on unauthorized")
        expectEqual(shouldShowConnectionGate(managedMode: true, hasActiveServer: false, connState: .connecting), false, "mac managed skips gate while connecting")
        expectEqual(shouldShowConnectionGate(managedMode: true, hasActiveServer: false, connState: .error), false, "mac managed skips gate on error")
        expectEqual(shouldShowConnectionGate(managedMode: true, hasActiveServer: false, connState: .unauthorized), true, "mac managed shows gate on unauthorized")

        expectEqual(shouldShowMacSetup(isRegressionMode: false, ephemeralPrefs: false, hasReceivedStatus: false, snapshotMode: "", lastConfiguredMode: ""), true, "fresh mac shows setup before status")
        expectEqual(shouldShowMacSetup(isRegressionMode: false, ephemeralPrefs: false, hasReceivedStatus: false, snapshotMode: "", lastConfiguredMode: "remote"), false, "returning mac skips setup before status")
        expectEqual(shouldShowMacSetup(isRegressionMode: false, ephemeralPrefs: false, hasReceivedStatus: true, snapshotMode: "local", lastConfiguredMode: ""), false, "mac with mode skips setup even before activeUrl")
        expectEqual(shouldShowMacSetup(isRegressionMode: false, ephemeralPrefs: false, hasReceivedStatus: true, snapshotMode: "", lastConfiguredMode: "remote"), true, "mac reset mode returns to setup")
        expectEqual(shouldShowMacSetup(isRegressionMode: true, ephemeralPrefs: false, hasReceivedStatus: false, snapshotMode: "", lastConfiguredMode: ""), false, "regression mode never shows setup")

        print("ChatHistoryCacheTests: \(passed) passed, \(failed) failed")
        if failed > 0 {
            exit(1)
        }
    }
}
