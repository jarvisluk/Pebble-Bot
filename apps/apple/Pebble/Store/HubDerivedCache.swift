import Foundation

final class ActiveChatOwnerToken {}

enum CachedTimelineMessageSide {
    case user
    case bot
    case neutral
}

enum CachedTimelineEntry: Identifiable {
    case message(ChatMessage)
    case collab(id: String, peerId: String, items: [ChatMessage], createdAt: String?)

    var id: String {
        switch self {
        case let .message(m): return m.id
        case let .collab(id, _, _, _): return id
        }
    }

    var createdAt: String? {
        switch self {
        case let .message(m): return m.createdAt
        case let .collab(_, _, _, ts): return ts
        }
    }

    var endCreatedAt: String? {
        switch self {
        case let .message(m): return m.createdAt
        case let .collab(_, _, items, ts): return items.last?.createdAt ?? ts
        }
    }

    var side: CachedTimelineMessageSide {
        switch self {
        case .collab:
            return .bot
        case let .message(m):
            switch m.role {
            case "user", "bot_out":
                return .user
            case "assistant", "agent_reply", "bot_in", "stage", "card":
                return .bot
            default:
                return m.from == "command" ? .bot : .neutral
            }
        }
    }
}

struct CachedTimelineRow: Identifiable {
    let entry: CachedTimelineEntry
    let stampVisible: Bool
    let stampText: String
    let switchedSide: Bool

    var id: String { entry.id }
}

struct HubTimelineCacheKey: Equatable {
    let count: Int
    let firstId: String
    let lastId: String
    let lastBodyCount: Int
    let lastRole: String
    let lastToolsCount: Int
    let updateSeq: Int
    let showContextStats: Bool
    let lang: String
    let minuteBucket: Int64
}

struct HubTimelineSnapshot {
    let key: HubTimelineCacheKey
    let entries: [CachedTimelineEntry]
    let rows: [CachedTimelineRow]
    let stageTaskIds: Set<String>
    let entryIdByMessageId: [String: String]

    func rowsExcludingHeldAssistant(heldId: String?) -> (entries: [CachedTimelineEntry], rows: [CachedTimelineRow]) {
        guard let heldId, !heldId.isEmpty else {
            return (entries, rows)
        }
        var filteredEntries: [CachedTimelineEntry] = []
        filteredEntries.reserveCapacity(entries.count)
        var removed = false
        for entry in entries {
            if case let .message(m) = entry, m.role == "assistant", m.id == heldId {
                removed = true
                continue
            }
            filteredEntries.append(entry)
        }
        if !removed {
            return (entries, rows)
        }
        return (filteredEntries, HubDerivedCacheStore.buildRows(from: filteredEntries))
    }
}

struct HubAttentionSnapshot {
    let revision: UInt64
    let takeoverBotIds: Set<String>
    let secretBotIds: Set<String>
    let approvalBotIds: Set<String>
    let questionBotIds: Set<String>
    let allAttentionBotIds: Set<String>
    let takeoverTargetIds: Set<String>
}

struct HubBotListCacheKey: Equatable {
    let botsRevision: UInt64
    let lastRevision: UInt64
    let layout: BotListLayoutState
    let sortMode: BotSortMode
    let query: String
}

struct HubBotPreviewCacheKey: Hashable {
    let messageId: String
    let role: String
    let bodyCount: Int
    let mediaCount: Int
    let lang: String
}

final class HubDerivedCacheStore {
    var timelines: [String: HubTimelineSnapshot] = [:]
    var botListCache: (key: HubBotListCacheKey, value: ResolvedBotList)? = nil
    var attentionCache: HubAttentionSnapshot? = nil
    var rowPreviews: [HubBotPreviewCacheKey: String] = [:]

    var activeChatOwners: [(owner: ObjectIdentifier, botId: String)] = []

    var commandsByBot: [String: (fetchedAt: ContinuousClock.Instant, items: [SlashCommandItem])] = [:]
    var commandTasksByBot: [String: (UUID, Task<[SlashCommandItem], Error>)] = [:]

    var tasksFetchedAtByBot: [String: ContinuousClock.Instant] = [:]
    var taskFetchTasksByBot: [String: (UUID, Task<[BotTask], Error>)] = [:]

    var ripplesFetchedAtByBot: [String: ContinuousClock.Instant] = [:]
    var rippleFetchTasksByBot: [String: (UUID, Task<[Ripple], Error>)] = [:]

    var desktopTargetsFetchedAt: ContinuousClock.Instant? = nil
    var desktopTargetsTask: (UUID, Task<[DesktopTarget], Error>)? = nil

    func resetAll() {
        timelines.removeAll(keepingCapacity: true)
        botListCache = nil
        attentionCache = nil
        rowPreviews.removeAll(keepingCapacity: true)
        commandsByBot.removeAll(keepingCapacity: true)
        for (_, pair) in commandTasksByBot { pair.1.cancel() }
        commandTasksByBot.removeAll(keepingCapacity: true)
        tasksFetchedAtByBot.removeAll(keepingCapacity: true)
        for (_, pair) in taskFetchTasksByBot { pair.1.cancel() }
        taskFetchTasksByBot.removeAll(keepingCapacity: true)
        ripplesFetchedAtByBot.removeAll(keepingCapacity: true)
        for (_, pair) in rippleFetchTasksByBot { pair.1.cancel() }
        rippleFetchTasksByBot.removeAll(keepingCapacity: true)
        desktopTargetsFetchedAt = nil
        desktopTargetsTask?.1.cancel()
        desktopTargetsTask = nil
    }

    func removeBot(_ botId: String) {
        timelines.removeValue(forKey: botId)
        botListCache = nil
        commandsByBot.removeValue(forKey: botId)
        commandTasksByBot.removeValue(forKey: botId)?.1.cancel()
        tasksFetchedAtByBot.removeValue(forKey: botId)
        taskFetchTasksByBot.removeValue(forKey: botId)?.1.cancel()
        ripplesFetchedAtByBot.removeValue(forKey: botId)
        rippleFetchTasksByBot.removeValue(forKey: botId)?.1.cancel()
    }

    static func buildRows(from entries: [CachedTimelineEntry]) -> [CachedTimelineRow] {
        guard !entries.isEmpty else { return [] }
        var out: [CachedTimelineRow] = []
        out.reserveCapacity(entries.count)
        var prevEndMs: Int64? = nil
        var prevHasPrev = false
        var prevSide: CachedTimelineMessageSide = .neutral

        for entry in entries {
            let curStartMs = fastEpochMs(entry.createdAt)
            let stampVisible: Bool
            if !prevHasPrev {
                stampVisible = true
            } else if let curStartMs, let prevEndMs {
                stampVisible = (curStartMs - prevEndMs) > 300_000
            } else {
                stampVisible = false
            }
            let curSide = entry.side
            let switchedSide = !stampVisible && prevHasPrev && prevSide != .neutral && curSide != .neutral && prevSide != curSide
            let stampText = stampVisible ? fastFormatStamp(entry.createdAt) : ""
            out.append(
                CachedTimelineRow(
                    entry: entry,
                    stampVisible: stampVisible,
                    stampText: stampText,
                    switchedSide: switchedSide
                )
            )
            prevHasPrev = true
            prevEndMs = fastEpochMs(entry.endCreatedAt)
            prevSide = curSide
        }
        return out
    }
}

private let fastTimeCacheLock = NSLock()
private var fastShortTimeCacheBucket: Int64 = -1
private var fastShortTimeCacheLang: String = ""
private var fastShortTimeCache: [String: String] = [:]
private var fastStampCacheBucket: Int64 = -1
private var fastStampCacheLang: String = ""
private var fastStampCache: [String: String] = [:]
private let fastTimeCacheLimit = 2048

@inline(__always)
private func asciiDigit(_ b: UInt8) -> Int? {
    guard b >= 48 && b <= 57 else { return nil }
    return Int(b - 48)
}

private func parseDigits(_ bytes: [UInt8], offset: Int, count: Int) -> Int? {
    guard offset + count <= bytes.count else { return nil }
    var acc = 0
    for i in 0..<count {
        guard let d = asciiDigit(bytes[offset + i]) else { return nil }
        acc = acc * 10 + d
    }
    return acc
}

private func daysFromCivil(year: Int, month: Int, day: Int) -> Int64 {
    var y = year
    if month <= 2 { y -= 1 }
    let era = (y >= 0 ? y : y - 399) / 400
    let yoe = y - era * 400
    let mp = month + (month > 2 ? -3 : 9)
    let doy = (153 * mp + 2) / 5 + day - 1
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy
    return Int64(era) * 146097 + Int64(doe) - 719468
}

/// Lock-free O(1) ISO-8601 timestamp -> Unix epoch milliseconds parser (~35 ns vs ~4,500 ns for ISO8601DateFormatter + NSLock).
func fastEpochMs(_ iso: String?) -> Int64? {
    guard let iso, !iso.isEmpty else { return nil }
    let bytes = Array(iso.utf8)
    // Minimum "YYYY-MM-DDTHH:MM:SSZ" is 20 bytes.
    if bytes.count >= 20,
       bytes[4] == 45, // '-'
       bytes[7] == 45, // '-'
       (bytes[10] == 84 || bytes[10] == 116 || bytes[10] == 32), // 'T', 't', or ' '
       bytes[13] == 58, // ':'
       bytes[16] == 58, // ':'
       let year = parseDigits(bytes, offset: 0, count: 4),
       let month = parseDigits(bytes, offset: 5, count: 2),
       let day = parseDigits(bytes, offset: 8, count: 2),
       let hour = parseDigits(bytes, offset: 11, count: 2),
       let minute = parseDigits(bytes, offset: 14, count: 2),
       let second = parseDigits(bytes, offset: 17, count: 2),
       (1...12).contains(month),
       (1...31).contains(day),
       (0...23).contains(hour),
       (0...59).contains(minute),
       (0...60).contains(second) {
        var idx = 19
        var millis: Int64 = 0
        if idx < bytes.count && bytes[idx] == 46 { // '.'
            idx += 1
            let fracStart = idx
            var fracVal: Int64 = 0
            var fracDigits = 0
            while idx < bytes.count, let d = asciiDigit(bytes[idx]) {
                if fracDigits < 3 {
                    fracVal = fracVal * 10 + Int64(d)
                }
                fracDigits += 1
                idx += 1
            }
            if idx == fracStart {
                if let fallback = parseISO(iso) {
                    return Int64((fallback.timeIntervalSince1970 * 1000.0).rounded())
                }
                return nil
            }
            if fracDigits == 1 {
                millis = fracVal * 100
            } else if fracDigits == 2 {
                millis = fracVal * 10
            } else {
                millis = fracVal
            }
        }

        var tzOffsetSeconds: Int64 = 0
        var validTZ = false
        if idx == bytes.count - 1 && (bytes[idx] == 90 || bytes[idx] == 122) { // 'Z' or 'z'
            validTZ = true
        } else if idx < bytes.count && (bytes[idx] == 43 || bytes[idx] == 45) { // '+' or '-'
            let sign: Int64 = bytes[idx] == 45 ? -1 : 1
            idx += 1
            if idx + 5 == bytes.count,
               bytes[idx + 2] == 58,
               let tzH = parseDigits(bytes, offset: idx, count: 2),
               let tzM = parseDigits(bytes, offset: idx + 3, count: 2),
               (0...23).contains(tzH),
               (0...59).contains(tzM) {
                tzOffsetSeconds = sign * Int64(tzH * 3600 + tzM * 60)
                validTZ = true
            } else if idx + 4 == bytes.count,
                      let tzH = parseDigits(bytes, offset: idx, count: 2),
                      let tzM = parseDigits(bytes, offset: idx + 2, count: 2),
                      (0...23).contains(tzH),
                      (0...59).contains(tzM) {
                tzOffsetSeconds = sign * Int64(tzH * 3600 + tzM * 60)
                validTZ = true
            }
        }

        if validTZ {
            let days = daysFromCivil(year: year, month: month, day: day)
            let totalSec = days * 86_400 + Int64(hour * 3600 + minute * 60 + min(second, 59)) - tzOffsetSeconds
            return totalSec * 1000 + millis
        }
    }

    if let d = parseISO(iso) {
        return Int64((d.timeIntervalSince1970 * 1000.0).rounded())
    }
    return nil
}

func fastFormatShortTime(_ iso: String?) -> String {
    guard let iso, !iso.isEmpty else { return "" }
    let minuteBucket = Int64(Date().timeIntervalSince1970) / 60
    let lang = L.lang
    fastTimeCacheLock.lock()
    if fastShortTimeCacheBucket == minuteBucket && fastShortTimeCacheLang == lang {
        if let hit = fastShortTimeCache[iso] {
            fastTimeCacheLock.unlock()
            return hit
        }
    } else {
        fastShortTimeCacheBucket = minuteBucket
        fastShortTimeCacheLang = lang
        fastShortTimeCache.removeAll(keepingCapacity: true)
    }
    fastTimeCacheLock.unlock()

    let computed = formatShortTime(iso)

    fastTimeCacheLock.lock()
    if fastShortTimeCacheBucket == minuteBucket && fastShortTimeCacheLang == lang {
        if fastShortTimeCache.count >= fastTimeCacheLimit {
            fastShortTimeCache.removeAll(keepingCapacity: true)
        }
        fastShortTimeCache[iso] = computed
    }
    fastTimeCacheLock.unlock()
    return computed
}

func fastFormatStamp(_ iso: String?) -> String {
    guard let iso, !iso.isEmpty else { return "" }
    let minuteBucket = Int64(Date().timeIntervalSince1970) / 60
    let lang = L.lang
    fastTimeCacheLock.lock()
    if fastStampCacheBucket == minuteBucket && fastStampCacheLang == lang {
        if let hit = fastStampCache[iso] {
            fastTimeCacheLock.unlock()
            return hit
        }
    } else {
        fastStampCacheBucket = minuteBucket
        fastStampCacheLang = lang
        fastStampCache.removeAll(keepingCapacity: true)
    }
    fastTimeCacheLock.unlock()

    let computed = formatStamp(iso)

    fastTimeCacheLock.lock()
    if fastStampCacheBucket == minuteBucket && fastStampCacheLang == lang {
        if fastStampCache.count >= fastTimeCacheLimit {
            fastStampCache.removeAll(keepingCapacity: true)
        }
        fastStampCache[iso] = computed
    }
    fastTimeCacheLock.unlock()
    return computed
}

extension HubStore {
    private static let commandsCacheTTL: Duration = .seconds(15)
    private static let subresourceCoalesceTTL: Duration = .milliseconds(2500)
    private static let desktopTargetsCoalesceTTL: Duration = .seconds(2)

    func setActiveChat(_ botId: String?, owner: ObjectIdentifier) {
        derivedCache.activeChatOwners.removeAll { $0.owner == owner }
        if let botId, !botId.isEmpty {
            derivedCache.activeChatOwners.append((owner: owner, botId: botId))
            if isAppActive {
                if unread[botId] != nil {
                    unread[botId] = nil
                }
                PushManager.shared.clearDeliveredNotifications(for: botId)
            }
        }
        activeChat = derivedCache.activeChatOwners.last?.botId
    }

    func clearActiveChat(ifMatching botId: String, owner: ObjectIdentifier) {
        derivedCache.activeChatOwners.removeAll { $0.owner == owner && $0.botId == botId }
        activeChat = derivedCache.activeChatOwners.last?.botId
    }

    func cachedCommands(for botId: String) -> [SlashCommandItem] {
        derivedCache.commandsByBot[botId]?.items ?? []
    }

    func cachedCommandsFresh(for botId: String) -> [SlashCommandItem]? {
        guard let entry = derivedCache.commandsByBot[botId] else { return nil }
        if entry.fetchedAt.duration(to: .now) < Self.commandsCacheTTL {
            return entry.items
        }
        return nil
    }

    func cachedAttentionSnapshot() -> HubAttentionSnapshot {
        if let hit = derivedCache.attentionCache, hit.revision == attentionRevision {
            return hit
        }
        var takeoverIds = Set<String>(minimumCapacity: takeovers.count)
        var takeoverTargets = Set<String>(minimumCapacity: takeovers.count)
        for to in takeovers {
            if let bid = to.botId, !bid.isEmpty {
                takeoverIds.insert(bid)
            }
            let rawT = (to.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            takeoverTargets.insert(rawT.isEmpty ? "local" : rawT)
        }
        var secretIds = Set<String>(minimumCapacity: secrets.count)
        for s in secrets where !s.botId.isEmpty { secretIds.insert(s.botId) }
        var approvalIds = Set<String>(minimumCapacity: approvals.count)
        for a in approvals where !a.botId.isEmpty { approvalIds.insert(a.botId) }
        var questionIds = Set<String>(minimumCapacity: questions.count)
        for q in questions where !q.botId.isEmpty { questionIds.insert(q.botId) }

        var allIds = takeoverIds
        allIds.formUnion(secretIds)
        allIds.formUnion(approvalIds)
        allIds.formUnion(questionIds)

        let snap = HubAttentionSnapshot(
            revision: attentionRevision,
            takeoverBotIds: takeoverIds,
            secretBotIds: secretIds,
            approvalBotIds: approvalIds,
            questionBotIds: questionIds,
            allAttentionBotIds: allIds,
            takeoverTargetIds: takeoverTargets
        )
        derivedCache.attentionCache = snap
        return snap
    }

    func cachedResolvedBotList(
        layout: BotListLayoutState,
        sortMode: BotSortMode,
        query: String
    ) -> ResolvedBotList {
        let key = HubBotListCacheKey(
            botsRevision: botsRevision,
            lastRevision: lastRevision,
            layout: layout,
            sortMode: sortMode,
            query: query
        )
        if let hit = derivedCache.botListCache, hit.key == key {
            return hit.value
        }
        var lastTs: [String: String] = [:]
        lastTs.reserveCapacity(last.count)
        for (k, v) in last {
            lastTs[k] = v.createdAt
        }
        let resolved = layout.resolve(
            bots: bots,
            lastTimestamps: lastTs,
            sortMode: sortMode,
            query: query
        )
        derivedCache.botListCache = (key: key, value: resolved)
        return resolved
    }

    func cachedBotRowPreview(for m: ChatMessage) -> String {
        let key = HubBotPreviewCacheKey(
            messageId: m.id,
            role: m.role,
            bodyCount: m.body.utf8.count,
            mediaCount: m.media?.count ?? 0,
            lang: L.lang
        )
        if let hit = derivedCache.rowPreviews[key] {
            return hit
        }
        let computed: String = {
            if m.role == "card", let card = m.card {
                return "\(t("cardPreviewPrefix"))\(card.title)".trimmingCharacters(in: .whitespacesAndNewlines)
            }
            if m.role == "stage", let st = m.stage {
                let lbl = (st.title ?? st.path ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                return lbl.isEmpty ? st.kind : lbl
            }
            if m.role == "agent_reply" {
                let snippet = plainPreview(m.body)
                let label = t("agentReplyLabel")
                return snippet.isEmpty ? label : "\(label): \(snippet)"
            }
            let pre = m.role == "user" ? t("youPrefix") : ""
            var rawBody = m.body
            if rawBody.isEmpty, let first = m.media?.first {
                if first.isImage {
                    rawBody = "[\(t("imageAltFallback"))]"
                } else {
                    let fn = (first.name ?? "").isEmpty ? "" : " \(first.name!)"
                    rawBody = "[\(t("fileAltFallback"))]\(fn)"
                }
            }
            let s = plainPreview(pre + rawBody)
            return s.isEmpty ? " " : s
        }()
        if derivedCache.rowPreviews.count >= 512 {
            derivedCache.rowPreviews.removeAll(keepingCapacity: true)
        }
        derivedCache.rowPreviews[key] = computed
        return computed
    }

    func cachedTimelineSnapshot(for botId: String) -> HubTimelineSnapshot {
        let list = msgs[botId] ?? []
        let showCtx = showContextStatsInChat(for: botId)
        let minuteBucket = Int64(Date().timeIntervalSince1970) / 60
        let lastMsg = list.last
        let key = HubTimelineCacheKey(
            count: list.count,
            firstId: list.first?.id ?? "",
            lastId: lastMsg?.id ?? "",
            lastBodyCount: lastMsg?.body.utf8.count ?? 0,
            lastRole: lastMsg?.role ?? "",
            lastToolsCount: lastMsg?.tools?.count ?? 0,
            updateSeq: messageUpdateSeq,
            showContextStats: showCtx,
            lang: L.lang,
            minuteBucket: minuteBucket
        )
        if let hit = derivedCache.timelines[botId], hit.key == key {
            return hit
        }

        var entries: [CachedTimelineEntry] = []
        entries.reserveCapacity(list.count)
        var stageIds: Set<String> = []
        var entryIdByMsgId: [String: String] = [:]
        entryIdByMsgId.reserveCapacity(list.count)
        var brokeCollabChain = false

        for m in orderMessagesForDisplay(list) {
            if m.role == "stage", let ref = m.stage, ref.resolvedKind == .task, let tid = ref.taskId, !tid.isEmpty {
                stageIds.insert(tid)
            }
            if m.role == "context_rotation" {
                brokeCollabChain = true
                if showCtx || m.rotation?.reason == "auto_compact" {
                    entries.append(.message(m))
                    entryIdByMsgId[m.id] = m.id
                }
                continue
            }
            if m.role == "bot_out" || m.role == "bot_in" {
                let rawPeer = (m.role == "bot_out" ? (m.to ?? "") : (m.from ?? ""))
                let peerId = rawPeer.hasPrefix("bot:") ? String(rawPeer.dropFirst(4)) : rawPeer
                var mergedIntoLast = false
                if !brokeCollabChain,
                   case let .collab(eid, lastPeer, items, ts) = entries.last,
                   lastPeer == peerId,
                   let prevItem = items.last,
                   (prevItem.sessionId ?? "") == (m.sessionId ?? ""),
                   (prevItem.turn ?? 0) == (m.turn ?? 0) {
                    let withinWindow: Bool = {
                        if let t1 = fastEpochMs(prevItem.createdAt), let t2 = fastEpochMs(m.createdAt) {
                            return abs(t2 - t1) <= 300_000
                        }
                        return true
                    }()
                    if withinWindow {
                        entries[entries.count - 1] = .collab(id: eid, peerId: lastPeer, items: items + [m], createdAt: ts)
                        entryIdByMsgId[m.id] = eid
                        mergedIntoLast = true
                    }
                }
                if !mergedIntoLast {
                    let cid = "collab_\(m.id)"
                    entries.append(.collab(id: cid, peerId: peerId, items: [m], createdAt: m.createdAt))
                    entryIdByMsgId[m.id] = cid
                }
                brokeCollabChain = false
            } else {
                entries.append(.message(m))
                entryIdByMsgId[m.id] = m.id
                brokeCollabChain = false
            }
        }

        let rows = HubDerivedCacheStore.buildRows(from: entries)
        let snap = HubTimelineSnapshot(
            key: key,
            entries: entries,
            rows: rows,
            stageTaskIds: stageIds,
            entryIdByMessageId: entryIdByMsgId
        )
        derivedCache.timelines[botId] = snap
        return snap
    }

    func prewarmRecentMarkdown(for botId: String, limit: Int = 16) {
        guard let list = msgs[botId], !list.isEmpty else { return }
        var warmed = 0
        for m in list.reversed() {
            if warmed >= limit { break }
            guard (m.role == "assistant" || m.role == "user" || m.role == "agent_reply"),
                  !m.body.isEmpty,
                  m.body.utf8.count <= 32_768 else { continue }
            if !MarkdownText.hasCachedBlocks(m.body) {
                _ = MarkdownText.parse(m.body, useCache: true)
            }
            warmed += 1
        }
    }

    func shouldCoalesceSubresource(fetchedAt: ContinuousClock.Instant?) -> Bool {
        guard let fetchedAt else { return false }
        return fetchedAt.duration(to: .now) < Self.subresourceCoalesceTTL
    }

    func shouldCoalesceDesktopTargets() -> Bool {
        guard let fetchedAt = derivedCache.desktopTargetsFetchedAt else { return false }
        return fetchedAt.duration(to: .now) < Self.desktopTargetsCoalesceTTL
    }
}
