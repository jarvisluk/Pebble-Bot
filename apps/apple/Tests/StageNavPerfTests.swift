import AppKit; import Foundation; import Observation; import SwiftUI; typealias PlatformImage = NSImage; func platformColorToHex(_ c: Color) -> String? { nil }; let platformIsTouch = false; let platformMinHitTarget: CGFloat = 28; func copyToClipboard(_ text: String) {}
enum AppFont {
    enum Role { case caption, secondary, body, cardTitle, title, hero }; static let body: CGFloat = 14; static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font { .system(size: 14, weight: weight, design: design) }; static func scaledPointSize(_ role: Role, for dynamicTypeSize: DynamicTypeSize) -> CGFloat { 14 }
}
enum PushManager {
    struct Impl {
        func clearDeliveredNotifications(for botId: String) {}
    }
    static let shared = Impl()
}
enum LiveActivityManager {
    struct Impl {
        func handleTasks(botId: String, tasks: [BotTask], botName: String?) {}
    }
    static let shared = Impl()
}
@Observable
final class HubStore {
    var bots: [BotStatus] = [] { didSet { botsRevision &+= 1 } }; var msgs: [String: [ChatMessage]] = [:]; var last: [String: ChatMessage] = [:] { didSet { lastRevision &+= 1 } }; var unread: [String: Int] = [:]; var isAppActive = true; var baseURL = "http://127.0.0.1:19999"; var takeovers: [TakeoverRequest] = [] { didSet { attentionRevision &+= 1 } }; var questions: [PendingQuestion] = [] { didSet { attentionRevision &+= 1 } }; var secrets: [PendingSecretRequest] = [] { didSet { attentionRevision &+= 1 } }; var approvals: [PendingApproval] = [] { didSet { attentionRevision &+= 1 } }; var desktopTargets: [DesktopTarget] = []; var tasks: [String: [BotTask]] = [:]; var ripples: [String: [Ripple]] = [:]; @ObservationIgnored var activeChat: String? = nil; @ObservationIgnored var messageUpdateSeq: Int = 0; @ObservationIgnored var taskLoadSeq: [String: Int] = [:]; @ObservationIgnored var rippleLoadSeq: [String: Int] = [:]; @ObservationIgnored var botsRevision: UInt64 = 0; @ObservationIgnored var lastRevision: UInt64 = 0
    @ObservationIgnored var attentionRevision: UInt64 = 0; @ObservationIgnored let derivedCache = HubDerivedCacheStore(); var resolvedUIMode: ResolvedUIMode { .focusDefault }; func t(_ key: String, _ vars: [String: Any] = [:]) -> String { L.t(key, vars) }; func showToast(_ msg: String) {}; func showContextStatsInChat(for botId: String) -> Bool { resolvedUIMode.chatFlag("contextCache") }; func syncTaskLiveState(_ task: BotTask) {}; func callAPI<T: Decodable>(_ path: String, method: String = "GET", body: [String: Any]? = nil, timeout: TimeInterval = 45, as: T.Type = T.self) async throws -> T { throw NSError(domain: "TestStub", code: -1) }
}
@Observable
final class Router {
    var selected: String? = nil; func openStage(botId: String, tab: StageTab, replaceNew: Bool) {}
}
enum StageStateOps {
    static func fileTab(path: String) -> StageTab { StageTab(id: path, kind: .file, rawKind: "file", title: path) }; static func filesTab(title: String, path: String) -> StageTab { StageTab(id: path, kind: .files, rawKind: "files", title: title) }; static func basename(of path: String) -> String { (path as NSString).lastPathComponent }
}
@main
enum StageNavPerfTests {
    private static var passed = 0; private static var failed = 0; private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) { if cond { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n", stderr) } }; private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == expected { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) } }
    private static func uncachedLegacyTimelineBuild(list: [ChatMessage]) -> Int {
        var entries: [CachedTimelineEntry] = []; var broke = false; for m in orderMessagesForDisplay(list) { if m.role == "context_rotation" { broke = true; continue }; if m.role == "bot_out" || m.role == "bot_in" { let rawPeer = (m.role == "bot_out" ? (m.to ?? "") : (m.from ?? "")); let peerId = rawPeer.hasPrefix("bot:") ? String(rawPeer.dropFirst(4)) : rawPeer; var merged = false; if !broke, case let .collab(eid, lastPeer, items, ts) = entries.last, lastPeer == peerId, let prevItem = items.last, (prevItem.sessionId ?? "") == (m.sessionId ?? ""), (prevItem.turn ?? 0) == (m.turn ?? 0), let d1 = parseISO(prevItem.createdAt), let d2 = parseISO(m.createdAt), abs(d2.timeIntervalSince(d1)) <= 300 { entries[entries.count - 1] = .collab(id: eid, peerId: lastPeer, items: items + [m], createdAt: ts); merged = true }; if !merged { entries.append(.collab(id: "collab_\(m.id)", peerId: peerId, items: [m], createdAt: m.createdAt)) }; broke = false } else { entries.append(.message(m)); broke = false } }; var stamps = 0; for i in 0..<entries.count { let prev = i > 0 ? entries[i - 1].endCreatedAt : nil; let show: Bool = { guard let prev else { return true }; guard let a = parseISO(entries[i].createdAt), let b = parseISO(prev) else { return false }; return a.timeIntervalSince(b) > 300 }(); if show { stamps += formatStamp(entries[i].createdAt).count } }; var stageCount = 0; for m in list where m.role == "stage" { stageCount += 1 }; return entries.count + stamps + stageCount
    }
    private static func uncachedLegacyBotListRender(hub: HubStore, layout: BotListLayoutState) -> Int { var lastTs: [String: String] = [:]; for (k, v) in hub.last { lastTs[k] = v.createdAt }; let res = layout.resolve(bots: hub.bots, lastTimestamps: lastTs, sortMode: .recent, query: ""); var chars = 0; for item in res.recentUnpinned { let b = item.bot; _ = hub.takeovers.contains { $0.botId == b.id }; _ = hub.secrets.contains { $0.botId == b.id }; _ = hub.approvals.contains { $0.botId == b.id }; _ = hub.questions.contains { $0.botId == b.id }; if let m = hub.last[b.id] { chars += plainPreview(m.body).count; chars += formatShortTime(m.createdAt).count } }; return chars }
    static func main() {
        let samples = ["2026-12-14T07:14:17Z", "2026-12-14T07:14:17.123Z", "2026-12-14T07:14:17.987654321Z", "2024-02-29T23:59:59.500Z", "2026-06-01T12:30:00+08:00", "2026-06-01T12:30:00-07:30"]; for iso in samples { let expected = parseISO(iso).map { Int64(($0.timeIntervalSince1970 * 1000.0).rounded()) }; let actual = fastEpochMs(iso); expectEqual(actual, expected, "fastEpochMs matches parseISO for \(iso)") }; let hub = HubStore(); let mainChatOwner = ActiveChatOwnerToken(); let stageSidebarOwner = ActiveChatOwnerToken(); hub.unread["bot-1"] = 3; hub.setActiveChat("bot-1", owner: ObjectIdentifier(mainChatOwner)); expectEqual(hub.activeChat, "bot-1", "main ChatView sets activeChat"); expectEqual(hub.unread["bot-1"], nil, "main ChatView clears unread"); hub.setActiveChat("bot-1", owner: ObjectIdentifier(stageSidebarOwner)); expectEqual(hub.activeChat, "bot-1", "Stage sidebar registers second owner for same bot"); hub.clearActiveChat(ifMatching: "bot-1", owner: ObjectIdentifier(stageSidebarOwner))
        expectEqual(hub.activeChat, "bot-1", "Closing Stage sidebar preserves main ChatView activeChat"); hub.setActiveChat("bot-2", owner: ObjectIdentifier(stageSidebarOwner)); expectEqual(hub.activeChat, "bot-2", "Switching bot inside Stage sidebar updates top activeChat"); hub.clearActiveChat(ifMatching: "bot-2", owner: ObjectIdentifier(stageSidebarOwner)); expectEqual(hub.activeChat, "bot-1", "Closing Stage sidebar after bot switch restores underlying main ChatView"); hub.clearActiveChat(ifMatching: "bot-1", owner: ObjectIdentifier(mainChatOwner)); expectEqual(hub.activeChat, nil, "Closing main ChatView clears activeChat"); var msgs: [ChatMessage] = []; let baseSec = 1_765_700_000
        for i in 0..<200 { let ts = formatISO(Date(timeIntervalSince1970: Double(baseSec + i * 240))); let role: String; var from: String? = nil; var to: String? = nil; if i % 19 == 0 { role = "bot_out"; to = "bot:helper" } else if i % 19 == 1 { role = "bot_in"; from = "bot:helper" } else if i % 2 == 0 { role = "user" } else { role = "assistant" }; msgs.append(ChatMessage(id: "m-\(i)", sessionId: "sess-1", turn: i / 2 + 1, role: role, from: from, to: to, text: "Message #\(i) with **Markdown**, [link](https://example.com/\(i)), and `inline code`.", createdAt: ts)) }; hub.msgs["bot-1"] = msgs; let legacyIters = 100; let tLegacy0 = CFAbsoluteTimeGetCurrent(); var legacySink = 0; for _ in 0..<legacyIters { legacySink &+= uncachedLegacyTimelineBuild(list: msgs) }; let legacyPerOpNs = ((CFAbsoluteTimeGetCurrent() - tLegacy0) * 1e9) / Double(legacyIters); let seeded = hub.cachedTimelineSnapshot(for: "bot-1"); expect(seeded.rows.count > 150, "cachedTimelineSnapshot builds rows")
        expectEqual(seeded.entryIdByMessageId["m-1"], "collab_m-0", "collab message maps to merged collab row id"); let warmIters = 50_000; let tWarm0 = CFAbsoluteTimeGetCurrent(); var warmSink = 0; for _ in 0..<warmIters { let snap = hub.cachedTimelineSnapshot(for: "bot-1"); let resolved = snap.rowsExcludingHeldAssistant(heldId: nil); warmSink &+= resolved.rows.count &+ snap.stageTaskIds.count }; let warmPerOpNs = max(1.0, ((CFAbsoluteTimeGetCurrent() - tWarm0) * 1e9) / Double(warmIters)); let timelineSpeedup = legacyPerOpNs / warmPerOpNs; expect(timelineSpeedup >= 100.0, "cachedTimelineSnapshot achieves >= 100x speedup (got \(String(format: "%.1f", timelineSpeedup))x)"); var bots: [BotStatus] = []; var lastMap: [String: ChatMessage] = [:]
        for i in 0..<40 { let bid = "bot-\(i)"; bots.append(BotStatus(id: bid, name: "Agent \(i)", description: "Worker \(i)", harness: "claude", busy: i % 7 == 0)); let ts = formatISO(Date(timeIntervalSince1970: Double(baseSec + i * 3600))); lastMap[bid] = ChatMessage(id: "last-\(i)", role: i % 2 == 0 ? "assistant" : "user", text: "Summary for **Agent \(i)**: check [PR #\(i)](https://example.com/pr/\(i)) and ```swift\nlet x = \(i)\n```", createdAt: ts) }; hub.bots = bots; hub.last = lastMap; let layout = BotListLayoutState(); let botLegacyIters = 200; let tBotLegacy0 = CFAbsoluteTimeGetCurrent(); var botLegacySink = 0; for _ in 0..<botLegacyIters { botLegacySink &+= uncachedLegacyBotListRender(hub: hub, layout: layout) }; let botLegacyPerOpNs = ((CFAbsoluteTimeGetCurrent() - tBotLegacy0) * 1e9) / Double(botLegacyIters); let seededList = hub.cachedResolvedBotList(layout: layout, sortMode: .recent, query: ""); let seededAttn = hub.cachedAttentionSnapshot()
        for item in seededList.recentUnpinned { if let m = hub.last[item.id] { _ = hub.cachedBotRowPreview(for: m); _ = fastFormatShortTime(m.createdAt) } }; expectEqual(seededList.recentUnpinned.count, 40, "resolved all 40 bots"); expectEqual(seededAttn.allAttentionBotIds.count, 0, "empty attention snapshot"); let botWarmIters = 10_000; let tBotWarm0 = CFAbsoluteTimeGetCurrent(); var botWarmSink = 0; for _ in 0..<botWarmIters { let res = hub.cachedResolvedBotList(layout: layout, sortMode: .recent, query: ""); let attn = hub.cachedAttentionSnapshot(); for item in res.recentUnpinned { let bid = item.id; if attn.allAttentionBotIds.contains(bid) { botWarmSink &+= 1 }; if let m = hub.last[bid] { botWarmSink &+= hub.cachedBotRowPreview(for: m).utf8.count; botWarmSink &+= fastFormatShortTime(m.createdAt).utf8.count } } }; let botWarmPerOpNs = max(1.0, ((CFAbsoluteTimeGetCurrent() - tBotWarm0) * 1e9) / Double(botWarmIters)); let botListSpeedup = botLegacyPerOpNs / botWarmPerOpNs
        expect(botListSpeedup >= 15.0, "cachedResolvedBotList + row caches speedup (got \(String(format: "%.1f", botListSpeedup))x)")
        // Stress-test 500-model catalog switching: uncached legacy groupModelVariants + findGroupedModel + displayName vs ModelCatalogIndex O(1)
        var rawModels: [String] = []
        let levels = ["low", "medium", "high", "max"]
        for i in 0..<125 {
            let base = "openrouter/provider-\(i % 7)/model-\(i)-20260301"
            for lvl in levels { rawModels.append("\(base)-\(lvl)") }
        }
        let targetModel = "openrouter/provider-1/model-120-20260301-high"
        let legacyModelIters = 100
        let tModelLegacy0 = CFAbsoluteTimeGetCurrent()
        var modelLegacySink = 0
        for _ in 0..<legacyModelIters {
            let groups = groupModelVariants(rawModels)
            if let m = findGroupedModel(groups, rawModel: targetModel) {
                modelLegacySink &+= resolveGroupDisplayName(m.group, displayNames: nil).utf8.count
            }
            modelLegacySink &+= formatCompactModelSummary(targetModel, catalogModels: rawModels, displayNames: nil).utf8.count
            for g in groups {
                if g.id == targetModel || g.variants.contains(where: { $0.modelId == targetModel }) { modelLegacySink &+= 1 }
            }
        }
        let modelLegacyPerOpNs = ((CFAbsoluteTimeGetCurrent() - tModelLegacy0) * 1e9) / Double(legacyModelIters)
        let catalogIndex = buildModelCatalogIndex(rawModels, displayNames: nil)
        expectEqual(catalogIndex.rows.count, 125, "ModelCatalogIndex groups 500 variants into 125 rows")
        expectEqual(catalogIndex.selectedGroupId(for: targetModel), "openrouter/provider-1/model-120-20260301", "ModelCatalogIndex resolves selectedGroupId in O(1)")
        expect(catalogIndex.matchesExact(targetModel.lowercased()), "ModelCatalogIndex matchesExact in O(1)")
        let warmModelIters = 200_000
        let tModelWarm0 = CFAbsoluteTimeGetCurrent()
        var modelWarmSink = 0
        for _ in 0..<warmModelIters {
            if let m = catalogIndex.match(targetModel) { modelWarmSink &+= m.group.variants.count }
            if let gid = catalogIndex.selectedGroupId(for: targetModel) { modelWarmSink &+= gid.utf8.count }
            if catalogIndex.matchesExact("openrouter/provider-1/model-120-20260301-high") { modelWarmSink &+= 1 }
        }
        let modelWarmPerOpNs = max(1.0, ((CFAbsoluteTimeGetCurrent() - tModelWarm0) * 1e9) / Double(warmModelIters))
        let modelMenuSpeedup = modelLegacyPerOpNs / modelWarmPerOpNs
        expect(modelMenuSpeedup >= 100.0, "ModelCatalogIndex model-menu switching achieves >= 100x speedup (got \(String(format: "%.1f", modelMenuSpeedup))x)")
        if legacySink == -1 || warmSink == -1 || botLegacySink == -1 || botWarmSink == -1 || modelLegacySink == -1 || modelWarmSink == -1 { fputs("", stderr) }
        if failed > 0 { fputs("StageNavPerfTests: \(passed) passed, \(failed) failed\n", stderr); exit(1) }
        print("StageNavPerfTests: \(passed) passed, 0 failed " + "(Timeline 200-msg: \(String(format: "%.0f", legacyPerOpNs))ns -> \(String(format: "%.1f", warmPerOpNs))ns = \(String(format: "%.0f", timelineSpeedup))x; " + "BotList 40-bot: \(String(format: "%.0f", botLegacyPerOpNs))ns -> \(String(format: "%.0f", botWarmPerOpNs))ns = \(String(format: "%.1f", botListSpeedup))x; " + "ModelMenu 500-model: \(String(format: "%.0f", modelLegacyPerOpNs))ns -> \(String(format: "%.1f", modelWarmPerOpNs))ns = \(String(format: "%.0f", modelMenuSpeedup))x)")
    }
}
