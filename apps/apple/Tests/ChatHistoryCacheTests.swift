import Foundation
#if canImport(AppKit)
import AppKit; typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit; typealias PlatformImage = UIImage
#endif
@main
enum ChatHistoryCacheTests {
    private static var passed = 0; private static var failed = 0; private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) { if cond { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n", stderr) } }; private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == expected { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) } }; private static func msg(_ id: String, role: String = "assistant", from: String? = nil, text: String? = nil, sessionId: String? = nil, turn: Int? = nil, durationMs: Double? = nil) -> ChatMessage { ChatMessage(id: id, botId: "alpha", sessionId: sessionId, turn: turn, role: role, from: from, to: nil, text: text ?? "msg-\(id)", media: nil, stage: nil, createdAt: "2026-12-01T00:00:00Z", tools: nil, durationMs: durationMs, costUsd: nil, contextTokens: nil, cacheReadTokens: nil, cacheWriteTokens: nil, cacheHitRate: nil, rotation: nil) }
    static func main() async {
        let infoWithHost = ServerInfo(protocolVersion: 2, minClientProtocol: 2, minNodeProtocol: 2, version: "1.0", hostId: "mac-mini-01", capabilities: nil); expectEqual(resolveManagedCacheScope(serverInfo: infoWithHost, baseURL: "http://127.0.0.1:54321", isRemote: true), "managed:mac-mini-01", "managed scope uses hostId"); let infoNoHost = ServerInfo(protocolVersion: 2, minClientProtocol: 2, minNodeProtocol: 2, version: "1.0", hostId: nil, capabilities: nil); expectEqual(resolveManagedCacheScope(serverInfo: infoNoHost, baseURL: "http://127.0.0.1:3789", isRemote: false), "managed:local:http://127.0.0.1:3789", "managed scope falls back to local URL"); let rawList = [msg("m1"), msg("cmd_1", role: "system", from: "command", text: "status"), msg("m2"), msg("error_2", role: "system", from: "error", text: "err"), msg("m3"), msg("m4")]; let prepared = prepareMessagesForCache(rawList, limit: 2); expectEqual(prepared.map(\.id), ["m3", "m4"], "prepareMessagesForCache strips synthetic and trims"); let fetched = [msg("m2", durationMs: 10), msg("m3")]
        let current = [msg("m1"), msg("m2", durationMs: 250), msg("m3"), msg("m4"), msg("cmd_9", role: "system", from: "command", text: "/status")]; let (mergedFetched, hadDurableChange) = mergeFetchedMessages(fetched: fetched, current: current, preFetchIds: Set(["m1", "m2", "m3", "cmd_9"]), updatedIds: Set(["m2"])); expectEqual(mergedFetched.map(\.id), ["m2", "m3", "m4", "cmd_9"], "mergeFetchedMessages order & preservation"); expectEqual(mergedFetched[0].durationMs, 250, "mergeFetchedMessages preserves newer updated metadata"); expectEqual(hadDurableChange, true, "mergeFetchedMessages flags concurrent durable changes")
        let chronoM1 = ChatMessage(id: "cm1", botId: "alpha", sessionId: nil, turn: nil, role: "user", from: nil, to: nil, text: "first", media: nil, stage: nil, createdAt: "2026-12-26T10:00:00Z", tools: nil, durationMs: nil, costUsd: nil, contextTokens: nil, cacheReadTokens: nil, cacheWriteTokens: nil, cacheHitRate: nil, rotation: nil)
        let chronoM2Stage = ChatMessage(id: "cm2_stage", botId: "alpha", sessionId: nil, turn: nil, role: "stage", from: "stage", to: nil, text: "worker", media: nil, stage: nil, createdAt: "2026-12-26T10:00:05Z", tools: nil, durationMs: nil, costUsd: nil, contextTokens: nil, cacheReadTokens: nil, cacheWriteTokens: nil, cacheHitRate: nil, rotation: nil)
        let chronoM3 = ChatMessage(id: "cm3", botId: "alpha", sessionId: nil, turn: nil, role: "assistant", from: nil, to: nil, text: "later", media: nil, stage: nil, createdAt: "2026-12-26T10:00:10Z", tools: nil, durationMs: nil, costUsd: nil, contextTokens: nil, cacheReadTokens: nil, cacheWriteTokens: nil, cacheHitRate: nil, rotation: nil)
        let (mergedChrono, chronoDirty) = mergeFetchedMessages(fetched: [chronoM1, chronoM3], current: [chronoM1, chronoM2Stage], preFetchIds: Set(["cm1"]))
        expectEqual(mergedChrono.map(\.id), ["cm1", "cm2_stage", "cm3"], "mergeFetchedMessages inserts concurrent durable messages chronologically")
        expectEqual(chronoDirty, true, "mergeFetchedMessages flags chronological durable insert")
        let cached = [msg("m1", sessionId: "s1", turn: 1), msg("m2", sessionId: "s1", turn: 1, durationMs: 0)]; let live = [msg("m2", sessionId: "s1", turn: 1, durationMs: 300), msg("m3", role: "user", sessionId: "s2", turn: 1), msg("rot1", role: "context_rotation", sessionId: "s2", turn: 0)]; let (hydrated, dirty) = mergeCachedWithInMemory(cached: cached, inMemory: live); expectEqual(dirty, true, "mergeCachedWithInMemory marks dirty on durable diffs"); expectEqual(hydrated.map(\.id), ["m1", "m2", "m3", "rot1"], "mergeCachedWithInMemory merges and preserves arrival order"); expectEqual(hydrated[1].durationMs, 300, "mergeCachedWithInMemory applies live update")
        let tmpDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("pebble-chat-cache-test-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: tmpDir) }; let cache = ChatHistoryCache(baseDirectory: tmpDir); await cache.writeBot(scope: "profile:s1", botId: "alpha", messages: rawList, etag: "\"etag-a\""); await cache.writeBot(scope: "profile:s1", botId: "beta", messages: [msg("b1")], etag: "\"etag-b\""); await cache.writeBot(scope: "profile:s2", botId: "alpha", messages: [msg("other1")], etag: "\"etag-other\""); let loadedScope1 = await cache.readScope("profile:s1", botIds: ["alpha", "beta"]); expectEqual(loadedScope1.count, 2, "readScope loads both bots"); expectEqual(loadedScope1["alpha"]?.etag, "\"etag-a\"", "alpha etag preserved"); expectEqual(loadedScope1["alpha"]?.messages.map(\.id), ["m1", "m2", "m3", "m4"], "synthetic stripped on disk"); expectEqual(loadedScope1["beta"]?.messages.map(\.id), ["b1"], "beta history preserved")
        let loadedScope2 = await cache.readBot(scope: "profile:s2", botId: "alpha"); expectEqual(loadedScope2?.messages.map(\.id), ["other1"], "scopes are isolated"); await cache.pruneScope("profile:s1", validBotIds: Set(["alpha"])); expect(await cache.readBot(scope: "profile:s1", botId: "beta") == nil, "pruneScope removes stale bot"); expect(await cache.readBot(scope: "profile:s1", botId: "alpha") != nil, "pruneScope keeps valid bot"); let busyBot = BotStatus(id: "alpha", name: "Alpha", busy: true, compacting: true, queued: 3, liveTurn: LiveTurn(turnId: "t1", sessionId: "s1", turn: 1, lastTool: "bash", text: "working")); let sanitized = sanitizeCachedBots([busyBot]); expectEqual(sanitized.count, 1, "sanitizeCachedBots keeps bot count"); expectEqual(sanitized[0].busy, false, "sanitizeCachedBots clears busy"); expectEqual(sanitized[0].compacting, false, "sanitizeCachedBots clears compacting"); expectEqual(sanitized[0].queued, 0, "sanitizeCachedBots clears queued"); expect(sanitized[0].liveTurn == nil, "sanitizeCachedBots clears liveTurn")
        await cache.writeBotSnapshot(scope: "profile:s1", bots: [busyBot], last: ["alpha": msg("m4"), "ghost": msg("g1"), "cmd": msg("cmd_1", role: "system", from: "command")]); await cache.pruneScope("profile:s1", validBotIds: Set(["alpha"])); let loadedSnap = cache.readBotSnapshotSync(scope: "profile:s1"); expect(loadedSnap != nil, "readBotSnapshotSync loads persisted snapshot after prune"); expectEqual(loadedSnap?.bots.map(\.id), ["alpha"], "snapshot preserves bots"); expectEqual(loadedSnap?.bots.first?.busy, false, "snapshot persists sanitized busy=false"); expectEqual(loadedSnap?.last.keys.sorted(), ["alpha"], "snapshot filters stale and synthetic last previews"); await cache.deleteBot(scope: "profile:s1", botId: "alpha"); expect(await cache.readBot(scope: "profile:s1", botId: "alpha") == nil, "deleteBot removes target bot"); await cache.removeScope("profile:s2"); expect(await cache.readBot(scope: "profile:s2", botId: "alpha") == nil, "removeScope wipes scope directory"); expectEqual(shouldShowConnectionGate(managedMode: false, hasActiveServer: false, connState: .idle), true, "fresh mobile shows gate"); expectEqual(shouldShowConnectionGate(managedMode: false, hasActiveServer: true, connState: .connecting), false, "configured mobile skips gate while connecting"); expectEqual(shouldShowConnectionGate(managedMode: false, hasActiveServer: true, connState: .error), false, "configured mobile skips gate on transient error")
        expectEqual(shouldShowConnectionGate(managedMode: false, hasActiveServer: true, connState: .unauthorized), true, "mobile shows gate on unauthorized"); expectEqual(shouldShowConnectionGate(managedMode: true, hasActiveServer: false, connState: .connecting), false, "mac managed skips gate while connecting"); expectEqual(shouldShowConnectionGate(managedMode: true, hasActiveServer: false, connState: .error), false, "mac managed skips gate on error"); expectEqual(shouldShowConnectionGate(managedMode: true, hasActiveServer: false, connState: .unauthorized), true, "mac managed shows gate on unauthorized")
        expectEqual(shouldShowMacSetup(isRegressionMode: false, ephemeralPrefs: false, hasReceivedStatus: false, snapshotMode: "", lastConfiguredMode: ""), true, "fresh mac shows setup before status"); expectEqual(shouldShowMacSetup(isRegressionMode: false, ephemeralPrefs: false, hasReceivedStatus: false, snapshotMode: "", lastConfiguredMode: "remote"), false, "returning mac skips setup before status"); expectEqual(shouldShowMacSetup(isRegressionMode: false, ephemeralPrefs: false, hasReceivedStatus: true, snapshotMode: "local", lastConfiguredMode: ""), false, "mac with mode skips setup even before activeUrl"); expectEqual(shouldShowMacSetup(isRegressionMode: false, ephemeralPrefs: false, hasReceivedStatus: true, snapshotMode: "", lastConfiguredMode: "remote"), true, "mac reset mode returns to setup"); expectEqual(shouldShowMacSetup(isRegressionMode: true, ephemeralPrefs: false, hasReceivedStatus: false, snapshotMode: "", lastConfiguredMode: ""), false, "regression mode never shows setup")
        let deltaMsgs = [msg("m1"), msg("m2"), msg("cmd_1", role: "system", from: "command", text: "/status")]
        expectEqual(resolveMessageDeltaAfterId(etag: "\"e1\"", isHydrated: true, hasSyncGap: false, messages: deltaMsgs), "m2", "delta afterId picks last durable message when synced")
        expectEqual(resolveMessageDeltaAfterId(etag: "", isHydrated: true, hasSyncGap: false, messages: deltaMsgs), "", "delta afterId empty without etag")
        expectEqual(resolveMessageDeltaAfterId(etag: "\"e1\"", isHydrated: false, hasSyncGap: false, messages: deltaMsgs), "", "delta afterId empty when not hydrated")
        expectEqual(resolveMessageDeltaAfterId(etag: "\"e1\"", isHydrated: true, hasSyncGap: true, messages: deltaMsgs), "", "delta afterId empty when sync gap flagged")
        expectEqual(resolveMessageDeltaAfterId(etag: "\"e1\"", isHydrated: true, hasSyncGap: false, messages: [msg("cmd_1", role: "system", from: "command")]), "", "delta afterId empty for synthetic-only messages")

        // Dedup & invalidation verification
        let dedupDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("pebble-chat-cache-dedup-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: dedupDir) }
        let dedupCache = ChatHistoryCache(baseDirectory: dedupDir)
        let dedupMsgs = [msg("d1"), msg("d2")]
        await dedupCache.writeBot(scope: "s-dedup", botId: "alpha", messages: dedupMsgs, etag: "\"e1\"")
        let firstRead = await dedupCache.readBot(scope: "s-dedup", botId: "alpha")
        expect(firstRead != nil, "dedup initial write persisted")
        let firstUpdatedAt = firstRead?.updatedAt ?? 0
        try? await Task.sleep(nanoseconds: 10_000_000)
        // Identical write (plus synthetic message) must skip disk rewrite
        await dedupCache.writeBot(scope: "s-dedup", botId: "alpha", messages: dedupMsgs + [msg("cmd_9", role: "system", from: "command")], etag: "\"e1\"")
        let afterNoOp = await dedupCache.readBot(scope: "s-dedup", botId: "alpha")
        expectEqual(afterNoOp?.updatedAt, firstUpdatedAt, "identical writeBot skips redundant disk write")
        // Changed etag must rewrite
        await dedupCache.writeBot(scope: "s-dedup", botId: "alpha", messages: dedupMsgs, etag: "\"e2\"")
        let afterEtag = await dedupCache.readBot(scope: "s-dedup", botId: "alpha")
        expectEqual(afterEtag?.etag, "\"e2\"", "changed etag persists")
        expect((afterEtag?.updatedAt ?? 0) > firstUpdatedAt, "changed etag rewrites disk file")
        // Changed message must rewrite
        let updatedMsgs = [msg("d1"), msg("d2", text: "edited")]
        await dedupCache.writeBot(scope: "s-dedup", botId: "alpha", messages: updatedMsgs, etag: "\"e2\"")
        let afterMsgChange = await dedupCache.readBot(scope: "s-dedup", botId: "alpha")
        expectEqual(afterMsgChange?.messages.last?.text, "edited", "modified message persists")
        // deleteBot invalidates dedup cache so identical rewrite succeeds
        await dedupCache.deleteBot(scope: "s-dedup", botId: "alpha")
        expect(await dedupCache.readBot(scope: "s-dedup", botId: "alpha") == nil, "deleteBot removes file")
        await dedupCache.writeBot(scope: "s-dedup", botId: "alpha", messages: updatedMsgs, etag: "\"e2\"")
        expect(await dedupCache.readBot(scope: "s-dedup", botId: "alpha") != nil, "writeBot after deleteBot persists again")
        // pruneScope invalidates removed bot
        await dedupCache.writeBot(scope: "s-dedup", botId: "beta", messages: [msg("b1")], etag: "\"eb1\"")
        await dedupCache.pruneScope("s-dedup", validBotIds: Set(["alpha"]))
        expect(await dedupCache.readBot(scope: "s-dedup", botId: "beta") == nil, "pruneScope removes beta")
        await dedupCache.writeBot(scope: "s-dedup", botId: "beta", messages: [msg("b1")], etag: "\"eb1\"")
        expect(await dedupCache.readBot(scope: "s-dedup", botId: "beta") != nil, "writeBot after pruneScope persists again")
        // writeBotSnapshot dedup + removeScope invalidation
        let snapBot = BotStatus(id: "alpha", name: "Alpha", busy: true, compacting: false, queued: 1, liveTurn: nil)
        await dedupCache.writeBotSnapshot(scope: "s-dedup", bots: [snapBot], last: ["alpha": msg("d2")])
        let snap1 = dedupCache.readBotSnapshotSync(scope: "s-dedup")
        expect(snap1 != nil, "initial snapshot persisted")
        let snap1UpdatedAt = snap1?.updatedAt ?? 0
        try? await Task.sleep(nanoseconds: 10_000_000)
        await dedupCache.writeBotSnapshot(scope: "s-dedup", bots: [BotStatus(id: "alpha", name: "Alpha", busy: false, compacting: false, queued: 0, liveTurn: nil)], last: ["alpha": msg("d2")])
        let snap2 = dedupCache.readBotSnapshotSync(scope: "s-dedup")
        expectEqual(snap2?.updatedAt, snap1UpdatedAt, "identical writeBotSnapshot skips redundant disk write")
        await dedupCache.removeScope("s-dedup")
        expect(dedupCache.readBotSnapshotSync(scope: "s-dedup") == nil, "removeScope wipes snapshot")
        await dedupCache.writeBotSnapshot(scope: "s-dedup", bots: [snapBot], last: ["alpha": msg("d2")])
        expect(dedupCache.readBotSnapshotSync(scope: "s-dedup") != nil, "writeBotSnapshot after removeScope persists again")

        // readBotSync cold-open safety & corruption/oversize/mismatch handling
        let syncDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("pebble-chat-cache-sync-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: syncDir) }
        let syncCache = ChatHistoryCache(baseDirectory: syncDir)
        let syncScope = "managed:mac-mini-01"
        let syncMsgs = [msg("s1", text: "hello"), msg("s2", text: "world")]
        await syncCache.writeBot(scope: syncScope, botId: "alpha", messages: syncMsgs, etag: "\"etag-sync\"")
        let syncHit = syncCache.readBotSync(scope: syncScope, botId: "alpha")
        expectEqual(syncHit?.scope, syncScope, "readBotSync returns matching scope")
        expectEqual(syncHit?.botId, "alpha", "readBotSync returns matching botId")
        expectEqual(syncHit?.etag, "\"etag-sync\"", "readBotSync preserves etag")
        expectEqual(syncHit?.messages.map(\.id), ["s1", "s2"], "readBotSync returns persisted messages synchronously")
        expect(syncCache.readBotSync(scope: "managed:other-host", botId: "alpha") == nil, "readBotSync isolates different scopes")
        expect(syncCache.readBotSync(scope: "", botId: "alpha") == nil, "readBotSync returns nil for empty scope")
        expect(syncCache.readBotSync(scope: syncScope, botId: "") == nil, "readBotSync returns nil for empty botId")
        expect(syncCache.readBotSync(scope: syncScope, botId: "missing-bot") == nil, "readBotSync returns nil for missing file")

        let scopeFolder = syncDir.appendingPathComponent(sha256Hex(syncScope), isDirectory: true)
        try? FileManager.default.createDirectory(at: scopeFolder, withIntermediateDirectories: true)

        // Corrupt JSON must return nil and delete file
        let corruptURL = scopeFolder.appendingPathComponent("\(sha256Hex("corrupt-bot")).json")
        try? Data("{not valid json".utf8).write(to: corruptURL)
        expect(syncCache.readBotSync(scope: syncScope, botId: "corrupt-bot") == nil, "readBotSync returns nil for corrupt JSON")
        expect(!FileManager.default.fileExists(atPath: corruptURL.path), "readBotSync removes corrupt JSON file")

        // Oversized (> 10MB) file must return nil and delete file
        let hugeURL = scopeFolder.appendingPathComponent("\(sha256Hex("huge-bot")).json")
        FileManager.default.createFile(atPath: hugeURL.path, contents: Data(count: 10 * 1024 * 1024 + 1))
        expect(syncCache.readBotSync(scope: syncScope, botId: "huge-bot") == nil, "readBotSync returns nil for >10MB file")
        expect(!FileManager.default.fileExists(atPath: hugeURL.path), "readBotSync removes oversized file")

        // Mismatched scope/version must return nil and delete file
        let badScopeURL = scopeFolder.appendingPathComponent("\(sha256Hex("bad-scope-bot")).json")
        let badPayload = #"{"version":1,"scope":"wrong-scope","botId":"bad-scope-bot","etag":"e","updatedAt":1,"messages":[]}"#
        try? Data(badPayload.utf8).write(to: badScopeURL)
        expect(syncCache.readBotSync(scope: syncScope, botId: "bad-scope-bot") == nil, "readBotSync returns nil for mismatched scope")
        expect(!FileManager.default.fileExists(atPath: badScopeURL.path), "readBotSync removes mismatched scope file")

        // Cold-open hydration, background flush, and transient-error retry contract guards
        let appleRoot = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
        let botsSwift = (try? String(contentsOf: appleRoot.appendingPathComponent("Pebble/Store/HubStore+Bots.swift"), encoding: .utf8)) ?? ""
        let eventsSwift = (try? String(contentsOf: appleRoot.appendingPathComponent("Pebble/Store/HubStore+Events.swift"), encoding: .utf8)) ?? ""
        let derivedSwift = (try? String(contentsOf: appleRoot.appendingPathComponent("Pebble/Store/HubDerivedCache.swift"), encoding: .utf8)) ?? ""
        expect(botsSwift.contains("func prehydrateBotFromCacheSync(_ botId: String)"), "HubStore+Bots defines prehydrateBotFromCacheSync")
        expect(botsSwift.contains("chatCache.readBotSync(scope: scope, botId: botId)"), "prehydrateBotFromCacheSync reads cache synchronously")
        expect(botsSwift.contains("func flushPendingCachePersists()"), "HubStore+Bots defines flushPendingCachePersists")
        expect(eventsSwift.contains("prehydrateBotFromCacheSync(botId)"), "setActiveChat triggers sync prehydration")
        expect(eventsSwift.contains("flushPendingCachePersists()"), "setAppActive(false) flushes pending cache persists")
        expect(derivedSwift.contains("prehydrateBotFromCacheSync(botId)"), "setActiveChat(owner:) triggers sync prehydration")
        if let retryStart = botsSwift.range(of: "func loadMessagesWithRetry("),
           let catchRange = botsSwift.range(of: "} catch {", range: retryStart.lowerBound..<botsSwift.endIndex),
           let endRange = botsSwift.range(of: "func markMessageUpdated(", range: catchRange.upperBound..<botsSwift.endIndex) {
            let catchBlock = String(botsSwift[catchRange.upperBound..<endRange.lowerBound])
            expect(!catchBlock.contains("messageEtags.removeValue"), "loadMessagesWithRetry transient error preserves ETag")
            expect(!catchBlock.contains("messageGapBots.insert"), "loadMessagesWithRetry transient error preserves messageGapBots")
        } else {
            expect(false, "located loadMessagesWithRetry catch block")
        }

        // Slow bootstrap concurrent SSE race: preFetchIds & fetchStartUpdateSeq captured before request
        let simpleCombineDelta: ([ChatMessage], [ChatMessage]) -> [ChatMessage] = { existing, delta in
            var seen = Set(existing.map(\.id).filter { !$0.isEmpty })
            var out = existing
            for m in delta {
                if !m.id.isEmpty && !seen.insert(m.id).inserted { continue }
                out.append(m)
            }
            return out
        }
        do {
            // 1. Bootstrap starts with [M1]; in-flight SSE pushes new user message M2; slow bootstrap returns stale [M1].
            let m1 = msg("m1", role: "assistant", text: "hello")
            let m2 = msg("m2", role: "user", text: "just sent while bootstrap in flight")
            let preSnapshot = BootstrapMessageFetchSnapshot(botId: "alpha", messages: [m1], updateSeq: 10)
            let inFlightCurrent = [m1, m2]
            let mergeResult = resolveBootstrapActiveMessagesMerge(
                fetched: [m1],
                isDelta: false,
                etag: "\"etag-m1\"",
                current: inFlightCurrent,
                preFetchIds: preSnapshot.preFetchIds,
                updatedIds: [],
                combineDelta: simpleCombineDelta
            )
            expectEqual(mergeResult.messages.map(\.id), ["m1", "m2"], "slow bootstrap preserves in-flight SSE user message M2")
            expectEqual(mergeResult.hasConcurrentDurableChange, true, "slow bootstrap flags concurrent durable change when M2 arrived in flight")
            expectEqual(mergeResult.effectiveEtag, "", "slow bootstrap clears effectiveEtag when concurrent M2 arrived in flight")

            // 2. Concurrent SSE message_updated on M1 (updatedIds non-empty) beats stale bootstrap copy and clears effectiveEtag.
            let m1Stale = msg("m1", role: "assistant", text: "hello", durationMs: 10)
            let m1Updated = msg("m1", role: "assistant", text: "hello", durationMs: 420)
            let updateResult = resolveBootstrapActiveMessagesMerge(
                fetched: [m1Stale],
                isDelta: false,
                etag: "\"etag-m1\"",
                current: [m1Updated],
                preFetchIds: preSnapshot.preFetchIds,
                updatedIds: Set(["m1"]),
                combineDelta: simpleCombineDelta
            )
            expectEqual(updateResult.messages.count, 1, "concurrent update keeps single M1")
            expectEqual(updateResult.messages[0].durationMs, 420, "concurrent message_updated payload beats stale bootstrap snapshot")
            expectEqual(updateResult.hasConcurrentDurableChange, true, "concurrent update flags durable change")
            expectEqual(updateResult.effectiveEtag, "", "concurrent update clears effectiveEtag")

            // 3. Delta bootstrap with concurrent SSE message M3 preserves M3 and clears stale delta ETag.
            let m2Server = msg("m2_srv", role: "assistant", text: "from server delta")
            let m3Sse = msg("m3_sse", role: "user", text: "arrived during delta bootstrap")
            let deltaResult = resolveBootstrapActiveMessagesMerge(
                fetched: [m2Server],
                isDelta: true,
                etag: "\"etag-m2\"",
                current: [m1, m3Sse],
                preFetchIds: preSnapshot.preFetchIds,
                updatedIds: [],
                combineDelta: simpleCombineDelta
            )
            expectEqual(deltaResult.messages.map(\.id), ["m1", "m3_sse", "m2_srv"], "delta bootstrap keeps concurrent SSE M3 alongside server delta")
            expectEqual(deltaResult.hasConcurrentDurableChange, true, "delta bootstrap flags concurrent SSE M3")
            expectEqual(deltaResult.effectiveEtag, "", "delta bootstrap clears effectiveEtag when concurrent M3 arrived")

            // 4. activeMessagesNotModified with concurrent SSE M2 or updatedIds detects concurrent change so stale ETag is cleared.
            expectEqual(
                hasConcurrentDurableChangesSinceBootstrapStart(current: [m1, m2], preFetchIds: preSnapshot.preFetchIds, updatedIds: []),
                true,
                "notModified detects concurrent SSE message M2"
            )
            expectEqual(
                hasConcurrentDurableChangesSinceBootstrapStart(current: [m1], preFetchIds: preSnapshot.preFetchIds, updatedIds: Set(["m1"])),
                true,
                "notModified detects concurrent message_updated"
            )
            expectEqual(
                hasConcurrentDurableChangesSinceBootstrapStart(
                    current: [m1, msg("cmd_1", role: "system", from: "command", text: "/status")],
                    preFetchIds: preSnapshot.preFetchIds,
                    updatedIds: []
                ),
                false,
                "notModified ignores synthetic local command message"
            )

            // 5. Clean bootstrap without concurrent changes still prunes deleted pre-fetch message and keeps ETag.
            let m0 = msg("m0", role: "user", text: "old trimmed")
            let cleanSnap = BootstrapMessageFetchSnapshot(botId: "alpha", messages: [m0, m1], updateSeq: 10)
            let cleanResult = resolveBootstrapActiveMessagesMerge(
                fetched: [m1],
                isDelta: false,
                etag: "\"etag-clean\"",
                current: [m0, m1],
                preFetchIds: cleanSnap.preFetchIds,
                updatedIds: [],
                combineDelta: simpleCombineDelta
            )
            expectEqual(cleanResult.messages.map(\.id), ["m1"], "clean bootstrap prunes server-deleted pre-fetch message M0")
            expectEqual(cleanResult.hasConcurrentDurableChange, false, "clean bootstrap reports no concurrent durable change")
            expectEqual(cleanResult.effectiveEtag, "\"etag-clean\"", "clean bootstrap preserves server ETag")
        }

        // Source-level contract guard: HubStore+Connection must capture pre-fetch snapshot before GET /api/bootstrap
        let connSwift = (try? String(contentsOf: appleRoot.appendingPathComponent("Pebble/Store/HubStore+Connection.swift"), encoding: .utf8)) ?? ""
        expect(connSwift.contains("captureBootstrapMessageFetchSnapshot(for: activeBot)"), "HubStore+Connection captures pre-fetch snapshot before bootstrap")
        expect(connSwift.contains("resolveBootstrapActiveMessagesMerge("), "applyBootstrapSecondary delegates to resolveBootstrapActiveMessagesMerge")
        expect(connSwift.contains("collectUpdatedSince(cur, sinceVer:"), "applyBootstrapSecondary forwards updatedIds since fetchStartUpdateSeq")
        expect(!connSwift.contains("let preIds = Set(cur.map(\\.id)"), "applyBootstrapSecondary never computes preIds from post-fetch cur")

        print("ChatHistoryCacheTests: \(passed) passed, \(failed) failed"); if failed > 0 { exit(1) }
    }
}
