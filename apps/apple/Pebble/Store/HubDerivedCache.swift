import Foundation; final class ActiveChatOwnerToken {}
enum CachedTimelineMessageSide: Equatable { case user; case bot; case neutral }
enum CachedTimelineEntry: Identifiable, Equatable {
    case message(ChatMessage)
    case collab(id: String, peerId: String, items: [ChatMessage], createdAt: String?)
    var id: String {
        switch self {
        case let .message(m):
            if m.role == "user", let rawCid = m.clientMsgId, !rawCid.isEmpty {
                let cid = fastTrimWhitespace(rawCid)
                if !cid.isEmpty { return cid }
            }
            return m.id
        case let .collab(id, _, _, _):
            return id
        }
    }
    var createdAt: String? { switch self { case let .message(m): return m.createdAt; case let .collab(_, _, _, ts): return ts } }
    var endCreatedAt: String? { switch self { case let .message(m): return m.createdAt; case let .collab(_, _, items, ts): return items.last?.createdAt ?? ts } }
    var side: CachedTimelineMessageSide { switch self { case .collab: return .bot; case let .message(m): switch m.role { case "user", "bot_out": return .user; case "assistant", "agent_reply", "bot_in", "stage", "card": return .bot; default: return m.from == "command" ? .bot : .neutral } } }
    /// Returns the durable message ID used by multi-select (`m.id`), never the stable SwiftUI list identity (`clientMsgId`).
    var multiSelectMessageId: String? {
        switch self {
        case let .message(m): return m.id
        case .collab: return nil
        }
    }
    func isMultiSelected(in selectedMessageIds: Set<String>, multiSelectMode: Bool) -> Bool {
        guard multiSelectMode, case let .message(m) = self, m.isForwardable else { return false }
        return selectedMessageIds.contains(m.id)
    }
}
struct CachedTimelineRow: Identifiable, Equatable {
    let entry: CachedTimelineEntry
    let stampVisible: Bool
    let stampText: String
    let switchedSide: Bool
    let spacingBefore: ChatSpacingTier
    let isFirstRow: Bool
    var id: String { entry.id }

    init(
        entry: CachedTimelineEntry,
        stampVisible: Bool,
        stampText: String,
        switchedSide: Bool,
        spacingBefore: ChatSpacingTier = .tight,
        isFirstRow: Bool = false
    ) {
        self.entry = entry
        self.stampVisible = stampVisible
        self.stampText = stampText
        self.switchedSide = switchedSide
        self.spacingBefore = spacingBefore
        self.isFirstRow = isFirstRow
    }
}
struct HubTimelineCacheKey: Equatable { let count: Int; let firstId: String; let lastId: String; let lastBodyCount: Int; let lastRole: String; let lastToolsCount: Int; let updateSeq: Int; let showContextStats: Bool; let lang: String; let minuteBucket: Int64 }
struct HubTimelineSnapshot {
    var key: HubTimelineCacheKey; var entries: [CachedTimelineEntry]; var rows: [CachedTimelineRow]; var stageTaskIds: Set<String>; var entryIdByMessageId: [String: String]; var latestTurnMsgId: String?; var lastCollabEntryIdByPeer: [String: String] = [:]
    func rowsExcludingHeldAssistant(heldId: String?) -> (entries: [CachedTimelineEntry], rows: [CachedTimelineRow]) {
        guard let heldId, !heldId.isEmpty else { return (entries, rows) }
        if !entryIdByMessageId.isEmpty && entryIdByMessageId[heldId] == nil { return (entries, rows) }
        if rows.count == entries.count, case let .message(lastMsg) = entries.last, lastMsg.role == "assistant", lastMsg.id == heldId {
            // Fast path: held assistant message is almost always the newest (tail) entry;
            // removing it never alters timestamp/side grouping of any preceding row.
            var hasEarlierDup = false
            for i in 0..<(entries.count - 1) {
                if case let .message(m) = entries[i], m.role == "assistant", m.id == heldId { hasEarlierDup = true; break }
            }
            if !hasEarlierDup {
                return (Array(entries.dropLast()), Array(rows.dropLast()))
            }
        }
        var filteredEntries: [CachedTimelineEntry] = []
        filteredEntries.reserveCapacity(entries.count)
        var removed = false
        for entry in entries {
            if case let .message(m) = entry, m.role == "assistant", m.id == heldId { removed = true; continue }
            filteredEntries.append(entry)
        }
        if !removed { return (entries, rows) }
        return (filteredEntries, HubDerivedCacheStore.buildRows(from: filteredEntries))
    }
}
struct HubAttentionSnapshot { let revision: UInt64; let takeoverBotIds: Set<String>; let secretBotIds: Set<String>; let approvalBotIds: Set<String>; let questionBotIds: Set<String>; let allAttentionBotIds: Set<String>; let takeoverTargetIds: Set<String> }
struct HubBotListCacheKey: Equatable { let botsRevision: UInt64; let lastRevision: UInt64; let layout: BotListLayoutState; let sortMode: BotSortMode; let query: String }
struct HubBotPreviewCacheKey: Hashable { let messageId: String; let role: String; let bodyCount: Int; let mediaCount: Int; let lang: String }
struct HubUserMessageStatusesCacheKey: Equatable { let count: Int; let firstId: String; let lastId: String; let lastRole: String; let lastBotReadAt: String; let lastSendStatus: MessageSendStatus?; let updateSeq: Int; let botBusy: Bool; let botCompacting: Bool; let livePresent: Bool; let liveHasOutput: Bool; let liveSession: String; let liveTurnNum: Int }
final class HubDerivedCacheStore {
    var timelines: [String: HubTimelineSnapshot] = [:]; var userMsgStatusesCacheByBot: [String: (key: HubUserMessageStatusesCacheKey, value: [String: UserMessageDeliveryStatus])] = [:]; var botListCache: (key: HubBotListCacheKey, value: ResolvedBotList)? = nil; var botIndexCache: (revision: UInt64, indexById: [String: Int])? = nil; var nodeIndexCache: (revision: UInt64, byId: [String: NodeInfo])? = nil; var desktopTargetIndexCache: (revision: UInt64, byId: [String: DesktopTarget])? = nil; var desktopTargetDescriptorsCache: (revision: UInt64, descriptors: [DesktopTargetDescriptor])? = nil; var taskIndexCacheByBot: [String: (revision: UInt64, byId: [String: BotTask])] = [:]; var rippleIndexCacheByBot: [String: (revision: UInt64, byId: [String: Ripple])] = [:]; var attentionCache: HubAttentionSnapshot? = nil; var rowPreviews: [HubBotPreviewCacheKey: String] = [:]; var activeChatOwners: [(owner: ObjectIdentifier, botId: String, inSidebar: Bool)] = []; var commandsByBot: [String: (fetchedAt: ContinuousClock.Instant, items: [SlashCommandItem])] = [:]; var commandTasksByBot: [String: (UUID, Task<[SlashCommandItem], Error>)] = [:]; var tasksFetchedAtByBot: [String: ContinuousClock.Instant] = [:]
    var taskFetchTasksByBot: [String: (UUID, Task<[BotTask], Error>)] = [:]; var ripplesFetchedAtByBot: [String: ContinuousClock.Instant] = [:]; var rippleFetchTasksByBot: [String: (UUID, Task<[Ripple], Error>)] = [:]; var desktopTargetsFetchedAt: ContinuousClock.Instant? = nil; var desktopTargetsTask: (UUID, Task<[DesktopTarget], Error>)? = nil
    func resetAll() { timelines.removeAll(keepingCapacity: true); userMsgStatusesCacheByBot.removeAll(keepingCapacity: true); botListCache = nil; botIndexCache = nil; nodeIndexCache = nil; desktopTargetIndexCache = nil; desktopTargetDescriptorsCache = nil; taskIndexCacheByBot.removeAll(keepingCapacity: true); rippleIndexCacheByBot.removeAll(keepingCapacity: true); attentionCache = nil; rowPreviews.removeAll(keepingCapacity: true); commandsByBot.removeAll(keepingCapacity: true); for (_, pair) in commandTasksByBot { pair.1.cancel() }; commandTasksByBot.removeAll(keepingCapacity: true); tasksFetchedAtByBot.removeAll(keepingCapacity: true); for (_, pair) in taskFetchTasksByBot { pair.1.cancel() }; taskFetchTasksByBot.removeAll(keepingCapacity: true); ripplesFetchedAtByBot.removeAll(keepingCapacity: true); for (_, pair) in rippleFetchTasksByBot { pair.1.cancel() }; rippleFetchTasksByBot.removeAll(keepingCapacity: true); desktopTargetsFetchedAt = nil; desktopTargetsTask?.1.cancel(); desktopTargetsTask = nil }
    func trimForBackground(keepBotIds: Set<String>) {
        if keepBotIds.isEmpty {
            timelines.removeAll(keepingCapacity: false)
            userMsgStatusesCacheByBot.removeAll(keepingCapacity: false)
            taskIndexCacheByBot.removeAll(keepingCapacity: false)
            rippleIndexCacheByBot.removeAll(keepingCapacity: false)
            commandsByBot.removeAll(keepingCapacity: false)
        } else {
            timelines = timelines.filter { keepBotIds.contains($0.key) }
            userMsgStatusesCacheByBot = userMsgStatusesCacheByBot.filter { keepBotIds.contains($0.key) }
            taskIndexCacheByBot = taskIndexCacheByBot.filter { keepBotIds.contains($0.key) }
            rippleIndexCacheByBot = rippleIndexCacheByBot.filter { keepBotIds.contains($0.key) }
            commandsByBot = commandsByBot.filter { keepBotIds.contains($0.key) }
        }
        botListCache = nil
        botIndexCache = nil
        nodeIndexCache = nil
        desktopTargetIndexCache = nil
        desktopTargetDescriptorsCache = nil
        attentionCache = nil
        rowPreviews.removeAll(keepingCapacity: false)
        tasksFetchedAtByBot.removeAll(keepingCapacity: false)
        ripplesFetchedAtByBot.removeAll(keepingCapacity: false)
        desktopTargetsFetchedAt = nil
    }
    func removeBot(_ botId: String) { timelines.removeValue(forKey: botId); userMsgStatusesCacheByBot.removeValue(forKey: botId); botListCache = nil; taskIndexCacheByBot.removeValue(forKey: botId); rippleIndexCacheByBot.removeValue(forKey: botId); commandsByBot.removeValue(forKey: botId); commandTasksByBot.removeValue(forKey: botId)?.1.cancel(); tasksFetchedAtByBot.removeValue(forKey: botId); taskFetchTasksByBot.removeValue(forKey: botId)?.1.cancel(); ripplesFetchedAtByBot.removeValue(forKey: botId); rippleFetchTasksByBot.removeValue(forKey: botId)?.1.cancel() }
    static func buildRows(from entries: [CachedTimelineEntry]) -> [CachedTimelineRow] {
        guard !entries.isEmpty else { return [] }
        var out: [CachedTimelineRow] = []
        out.reserveCapacity(entries.count)
        var prevEndMs: Int64? = nil
        var prevEntry: CachedTimelineEntry? = nil
        var prevSide: CachedTimelineMessageSide = .neutral
        for entry in entries {
            let startTs = entry.createdAt
            let curStartMs = fastEpochMs(startTs)
            let isFirstRow = (prevEntry == nil)
            let stampVisible: Bool
            if isFirstRow {
                stampVisible = true
            } else if let curStartMs, let prevEndMs {
                stampVisible = (curStartMs - prevEndMs) > 300_000
            } else {
                stampVisible = false
            }
            let curSide = entry.side
            let switchedSide = !stampVisible && !isFirstRow && prevSide != .neutral && curSide != .neutral && prevSide != curSide
            let spacingBefore = isFirstRow ? .tight : ChatTimelineSpacingLogic.spacingBefore(entry: entry, previous: prevEntry)
            let stampText = stampVisible ? fastFormatStamp(startTs) : ""
            out.append(CachedTimelineRow(entry: entry, stampVisible: stampVisible, stampText: stampText, switchedSide: switchedSide, spacingBefore: spacingBefore, isFirstRow: isFirstRow))
            prevEntry = entry
            if case .message = entry {
                prevEndMs = curStartMs
            } else {
                let endTs = entry.endCreatedAt
                prevEndMs = (endTs == startTs) ? curStartMs : fastEpochMs(endTs)
            }
            prevSide = curSide
        }
        return out
    }
    static func tryIncrementalUpdateInPlace(
        previous: inout HubTimelineSnapshot,
        list: [ChatMessage],
        newKey: HubTimelineCacheKey,
        lastMsgUpdatedVer: Int
    ) -> Bool {
        guard !list.isEmpty,
              previous.key.showContextStats == newKey.showContextStats,
              previous.key.lang == newKey.lang,
              previous.key.minuteBucket == newKey.minuteBucket,
              previous.key.firstId == newKey.firstId,
              let lastMsg = list.last else { return false }

        // Fast path A: in-place streaming update of the tail user/assistant message (refcount == 1 when detached from cache).
        if list.count == previous.key.count,
           newKey.lastId == previous.key.lastId,
           newKey.lastRole == previous.key.lastRole,
           (newKey.updateSeq == previous.key.updateSeq || (newKey.updateSeq == previous.key.updateSeq + 1 && lastMsgUpdatedVer == newKey.updateSeq)),
           (lastMsg.role == "assistant" || lastMsg.role == "user"),
           !previous.entries.isEmpty,
           previous.rows.count == previous.entries.count,
           case let .message(oldLast) = previous.entries[previous.entries.count - 1],
           oldLast.id == lastMsg.id,
           oldLast.createdAt == lastMsg.createdAt,
           oldLast.from == lastMsg.from {
            let lastIdx = previous.entries.count - 1
            let newEntry = CachedTimelineEntry.message(lastMsg)
            previous.entries[lastIdx] = newEntry
            let oldRow = previous.rows[lastIdx]
            previous.rows[lastIdx] = CachedTimelineRow(entry: newEntry, stampVisible: oldRow.stampVisible, stampText: oldRow.stampText, switchedSide: oldRow.switchedSide, spacingBefore: oldRow.spacingBefore, isFirstRow: oldRow.isFirstRow)
            previous.key = newKey
            return true
        }

        // Fast path B: single standard message appended at the tail with no prior mutations.
        if list.count == previous.key.count + 1,
           newKey.updateSeq == previous.key.updateSeq,
           list.count >= 2,
           list[list.count - 2].id == previous.key.lastId,
           list[list.count - 2].body.utf8.count == previous.key.lastBodyCount,
           list[list.count - 2].role == previous.key.lastRole,
           (list[list.count - 2].tools?.count ?? 0) == previous.key.lastToolsCount,
           (lastMsg.role == "user" || lastMsg.role == "assistant" || lastMsg.role == "stage" || lastMsg.role == "card" || lastMsg.role == "system"),
           !(lastMsg.role == "assistant" && previous.key.lastRole == "agent_reply") {
            let prevEntry = previous.entries.last
            let prevHasPrev = (prevEntry != nil)
            let prevEndMs = prevEntry.flatMap { fastEpochMs($0.endCreatedAt) }
            let prevSide = prevEntry?.side ?? .neutral
            let newEntry = CachedTimelineEntry.message(lastMsg)
            let startTs = newEntry.createdAt
            let curStartMs = fastEpochMs(startTs)
            let stampVisible: Bool
            if !prevHasPrev {
                stampVisible = true
            } else if let curStartMs, let prevEndMs {
                stampVisible = (curStartMs - prevEndMs) > 300_000
            } else {
                stampVisible = false
            }
            let curSide = newEntry.side
            let isFirstRow = !prevHasPrev
            let switchedSide = !stampVisible && prevHasPrev && prevSide != .neutral && curSide != .neutral && prevSide != curSide
            let spacingBefore = isFirstRow ? .tight : ChatTimelineSpacingLogic.spacingBefore(entry: newEntry, previous: prevEntry)
            let stampText = stampVisible ? fastFormatStamp(startTs) : ""
            previous.entries.append(newEntry)
            previous.rows.append(CachedTimelineRow(entry: newEntry, stampVisible: stampVisible, stampText: stampText, switchedSide: switchedSide, spacingBefore: spacingBefore, isFirstRow: isFirstRow))
            if lastMsg.role == "stage", let ref = lastMsg.stage, ref.resolvedKind == .task, let tid = ref.taskId, !tid.isEmpty {
                previous.stageTaskIds.insert(tid)
            }
            previous.entryIdByMessageId[lastMsg.id] = newEntry.id
            if lastMsg.role == "user" || lastMsg.role == "assistant" {
                previous.latestTurnMsgId = lastMsg.id
            }
            previous.key = newKey
            return true
        }
        return false
    }
}

struct TimelineBuildResult {
    var entries: [CachedTimelineEntry]
    var stageTaskIds: Set<String>
    var entryIdByMessageId: [String: String]
    var latestTurnMsgId: String?
    var lastCollabEntryIdByPeer: [String: String]
}

func buildTimelineEntries(from list: [ChatMessage]) -> TimelineBuildResult {
    var entries: [CachedTimelineEntry] = []
    entries.reserveCapacity(list.count)
    var stageIds: Set<String> = []
    var entryIdByMsgId: [String: String] = [:]
    entryIdByMsgId.reserveCapacity(list.count)
    var latestTurnId: String? = nil
    var lastCollabByPeer: [String: String] = [:]
    let ordered = orderMessagesForDisplay(list)
    for (idx, m) in ordered.enumerated() {
        if m.role == "user" || m.role == "assistant" { latestTurnId = m.id }
        if m.role == "internal" { continue }
        if m.role == "agent_reply" && !shouldDisplayAgentReply(at: idx, in: ordered) { continue }
        if m.role == "stage", let ref = m.stage, ref.resolvedKind == .task, let tid = ref.taskId, !tid.isEmpty {
            stageIds.insert(tid)
        }
        if (m.role == "bot_out" || m.role == "bot_in") && m.card == nil {
            let rawPeer = (m.role == "bot_out" ? (m.to ?? "") : (m.from ?? ""))
            let peerId = rawPeer.hasPrefix("bot:") ? String(rawPeer.dropFirst(4)) : rawPeer
            if case .collab(let popId, let popPeer, var popItems, let popTs) = entries.last, popPeer == peerId {
                _ = entries.removeLast()
                popItems.append(m)
                entries.append(.collab(id: popId, peerId: popPeer, items: popItems, createdAt: popTs))
                entryIdByMsgId[m.id] = popId
                lastCollabByPeer[peerId] = popId
            } else {
                let cid = "collab_\(m.id)"
                entries.append(.collab(id: cid, peerId: peerId, items: [m], createdAt: m.createdAt))
                entryIdByMsgId[m.id] = cid
                lastCollabByPeer[peerId] = cid
            }
        } else {
            let entry = CachedTimelineEntry.message(m)
            entries.append(entry)
            entryIdByMsgId[m.id] = entry.id
        }
    }
    return TimelineBuildResult(
        entries: entries,
        stageTaskIds: stageIds,
        entryIdByMessageId: entryIdByMsgId,
        latestTurnMsgId: latestTurnId,
        lastCollabEntryIdByPeer: lastCollabByPeer
    )
}
private let fastTimeCacheLock = NSLock(); private var fastShortTimeCacheBucket: Int64 = -1; private var fastShortTimeCacheLang: String = ""; private var fastShortTimeCache: [String: String] = [:]; private var fastStampCacheBucket: Int64 = -1; private var fastStampCacheLang: String = ""; private var fastStampCache: [String: String] = [:]; private let fastTimeCacheLimit = 2048
func clearFastTimeCaches() {
    fastTimeCacheLock.lock()
    fastShortTimeCacheBucket = -1
    fastShortTimeCacheLang = ""
    fastShortTimeCache.removeAll(keepingCapacity: false)
    fastStampCacheBucket = -1
    fastStampCacheLang = ""
    fastStampCache.removeAll(keepingCapacity: false)
    fastTimeCacheLock.unlock()
}
func fastEpochMs(_ iso: String?) -> Int64? {
    guard let iso, !iso.isEmpty else { return nil }
    if let ms = parseFastRFC3339EpochMs(iso) { return ms }
    if let d = parseISO(iso) { return Int64(d.timeIntervalSince1970 * 1000.0) }
    return nil
}
func fastFormatShortTime(_ iso: String?) -> String { guard let iso, !iso.isEmpty else { return "" }; let minuteBucket = Int64(Date().timeIntervalSince1970) / 60; let lang = L.lang; fastTimeCacheLock.lock(); if fastShortTimeCacheBucket == minuteBucket && fastShortTimeCacheLang == lang { if let hit = fastShortTimeCache[iso] { fastTimeCacheLock.unlock(); return hit } } else { fastShortTimeCacheBucket = minuteBucket; fastShortTimeCacheLang = lang; fastShortTimeCache.removeAll(keepingCapacity: true) }; fastTimeCacheLock.unlock(); let computed = formatShortTime(iso); fastTimeCacheLock.lock(); if fastShortTimeCacheBucket == minuteBucket && fastShortTimeCacheLang == lang { if fastShortTimeCache.count >= fastTimeCacheLimit { fastShortTimeCache.removeAll(keepingCapacity: true) }; fastShortTimeCache[iso] = computed }; fastTimeCacheLock.unlock(); return computed }
func fastFormatStamp(_ iso: String?) -> String { guard let iso, !iso.isEmpty else { return "" }; let minuteBucket = Int64(Date().timeIntervalSince1970) / 60; let lang = L.lang; fastTimeCacheLock.lock(); if fastStampCacheBucket == minuteBucket && fastStampCacheLang == lang { if let hit = fastStampCache[iso] { fastTimeCacheLock.unlock(); return hit } } else { fastStampCacheBucket = minuteBucket; fastStampCacheLang = lang; fastStampCache.removeAll(keepingCapacity: true) }; fastTimeCacheLock.unlock(); let computed = formatStamp(iso); fastTimeCacheLock.lock(); if fastStampCacheBucket == minuteBucket && fastStampCacheLang == lang { if fastStampCache.count >= fastTimeCacheLimit { fastStampCache.removeAll(keepingCapacity: true) }; fastStampCache[iso] = computed }; fastTimeCacheLock.unlock(); return computed }
extension HubStore {
    private static let commandsCacheTTL: Duration = .seconds(15); private static let subresourceCoalesceTTL: Duration = .milliseconds(2500); private static let desktopTargetsCoalesceTTL: Duration = .seconds(2)
    func setActiveChat(_ botId: String?, owner: ObjectIdentifier, inSidebar: Bool = false) {
        let prevVisible = effectiveVisibleActiveChatId
        derivedCache.activeChatOwners.removeAll { $0.owner == owner }
        if let botId, !botId.isEmpty {
            derivedCache.activeChatOwners.append((owner: owner, botId: botId, inSidebar: inSidebar))
            prehydrateBotFromCacheSync(botId)
            if isAppActive && !serverSupportsReadSync {
                if unread[botId] != nil { unread[botId] = nil }
                PushManager.shared.clearDeliveredNotifications(for: botId)
            }
        }
        activeChat = derivedCache.activeChatOwners.last?.botId
        refreshPresence()
        handleVisibleActiveChatChanged(from: prevVisible, to: effectiveVisibleActiveChatId)
    }
    func clearActiveChat(ifMatching botId: String, owner: ObjectIdentifier) {
        let prevVisible = effectiveVisibleActiveChatId
        derivedCache.activeChatOwners.removeAll { $0.owner == owner && $0.botId == botId }
        activeChat = derivedCache.activeChatOwners.last?.botId
        refreshPresence()
        handleVisibleActiveChatChanged(from: prevVisible, to: effectiveVisibleActiveChatId)
    }
    func cachedCommands(for botId: String) -> [SlashCommandItem] { derivedCache.commandsByBot[botId]?.items ?? [] }
    func cachedCommandsFresh(for botId: String) -> [SlashCommandItem]? { guard let entry = derivedCache.commandsByBot[botId] else { return nil }; if entry.fetchedAt.duration(to: .now) < Self.commandsCacheTTL { return entry.items }; return nil }
    func cachedAttentionSnapshot() -> HubAttentionSnapshot { if let hit = derivedCache.attentionCache, hit.revision == attentionRevision { return hit }; var takeoverIds = Set<String>(minimumCapacity: takeovers.count); var takeoverTargets = Set<String>(minimumCapacity: takeovers.count); for to in takeovers { if let bid = to.botId, !bid.isEmpty { takeoverIds.insert(bid) }; let rawT = fastTrimWhitespace(to.target ?? ""); takeoverTargets.insert(rawT.isEmpty ? "local" : rawT) }; var secretIds = Set<String>(minimumCapacity: secrets.count); for s in secrets where !s.botId.isEmpty { secretIds.insert(s.botId) }; var approvalIds = Set<String>(minimumCapacity: approvals.count); for a in approvals where !a.botId.isEmpty { approvalIds.insert(a.botId) }; var questionIds = Set<String>(minimumCapacity: questions.count); for q in questions where !q.botId.isEmpty { questionIds.insert(q.botId) }; var allIds = takeoverIds; allIds.formUnion(secretIds); allIds.formUnion(approvalIds); allIds.formUnion(questionIds); let snap = HubAttentionSnapshot(revision: attentionRevision, takeoverBotIds: takeoverIds, secretBotIds: secretIds, approvalBotIds: approvalIds, questionBotIds: questionIds, allAttentionBotIds: allIds, takeoverTargetIds: takeoverTargets); derivedCache.attentionCache = snap; return snap }
    func cachedBotIndexById() -> [String: Int] {
        if let hit = derivedCache.botIndexCache, hit.revision == botsRevision { return hit.indexById }
        var map: [String: Int] = [:]
        map.reserveCapacity(bots.count)
        for (i, b) in bots.enumerated() {
            if map[b.id] == nil { map[b.id] = i }
        }
        derivedCache.botIndexCache = (revision: botsRevision, indexById: map)
        return map
    }
    func botIndex(for botId: String) -> Int? { cachedBotIndexById()[botId] }
    func bot(for botId: String) -> BotStatus? {
        guard let idx = botIndex(for: botId), idx < bots.count else { return nil }
        return bots[idx]
    }
    func node(for id: String) -> NodeInfo? {
        guard !id.isEmpty else { return nil }
        if let hit = derivedCache.nodeIndexCache, hit.revision == nodesRevision { return hit.byId[id] }
        var map: [String: NodeInfo] = [:]
        map.reserveCapacity(nodes.count)
        for n in nodes where map[n.id] == nil { map[n.id] = n }
        derivedCache.nodeIndexCache = (revision: nodesRevision, byId: map)
        return map[id]
    }
    func desktopTarget(for id: String) -> DesktopTarget? {
        guard !id.isEmpty else { return nil }
        if let hit = derivedCache.desktopTargetIndexCache, hit.revision == desktopTargetsRevision { return hit.byId[id] }
        var map: [String: DesktopTarget] = [:]
        map.reserveCapacity(desktopTargets.count)
        for t in desktopTargets where map[t.id] == nil { map[t.id] = t }
        derivedCache.desktopTargetIndexCache = (revision: desktopTargetsRevision, byId: map)
        return map[id]
    }
    func cachedDesktopTargetDescriptors() -> [DesktopTargetDescriptor] {
        if let hit = derivedCache.desktopTargetDescriptorsCache, hit.revision == desktopTargetsRevision {
            return hit.descriptors
        }
        let descriptors = desktopTargets.map {
            DesktopTargetDescriptor(id: $0.id, canonicalId: $0.canonicalId, local: $0.local, virtual: $0.virtual, selfControl: $0.selfControl)
        }
        derivedCache.desktopTargetDescriptorsCache = (revision: desktopTargetsRevision, descriptors: descriptors)
        return descriptors
    }
    func task(for taskId: String, botId: String) -> BotTask? {
        guard !taskId.isEmpty else { return nil }
        if let hit = derivedCache.taskIndexCacheByBot[botId], hit.revision == tasksRevision { return hit.byId[taskId] }
        let list = tasks[botId] ?? []
        var map: [String: BotTask] = [:]
        map.reserveCapacity(list.count)
        for tk in list where map[tk.id] == nil { map[tk.id] = tk }
        derivedCache.taskIndexCacheByBot[botId] = (revision: tasksRevision, byId: map)
        return map[taskId]
    }
    func ripple(for rippleId: String, botId: String) -> Ripple? {
        guard !rippleId.isEmpty else { return nil }
        if let hit = derivedCache.rippleIndexCacheByBot[botId], hit.revision == ripplesRevision { return hit.byId[rippleId] }
        let list = ripples[botId] ?? []
        var map: [String: Ripple] = [:]
        map.reserveCapacity(list.count)
        for r in list where map[r.id] == nil { map[r.id] = r }
        derivedCache.rippleIndexCacheByBot[botId] = (revision: ripplesRevision, byId: map)
        return map[rippleId]
    }
    func cachedResolvedBotList(layout: BotListLayoutState, sortMode: BotSortMode, query: String) -> ResolvedBotList { _ = bots.count; _ = last.count; let key = HubBotListCacheKey(botsRevision: botsRevision, lastRevision: lastRevision, layout: layout, sortMode: sortMode, query: query); if let hit = derivedCache.botListCache, hit.key == key { return hit.value }; var lastTs: [String: String] = [:]; lastTs.reserveCapacity(last.count); for (k, v) in last { lastTs[k] = v.createdAt }; let resolved = layout.resolve(bots: bots, lastTimestamps: lastTs, sortMode: sortMode, query: query); derivedCache.botListCache = (key: key, value: resolved); return resolved }
    func orderedBotItems(query: String = "") -> [ResolvedBotItem] { cachedResolvedBotList(layout: botListLayout, sortMode: botSortMode, query: query).flattenedItems }
    func orderedBots(query: String = "") -> [BotStatus] { orderedBotItems(query: query).map(\.bot) }
    func cachedBotRowPreview(for m: ChatMessage) -> String { let key = HubBotPreviewCacheKey(messageId: m.id, role: m.role, bodyCount: m.body.utf8.count, mediaCount: m.media?.count ?? 0, lang: L.lang); if let hit = derivedCache.rowPreviews[key] { return hit }; let computed: String = { if m.role == "card", let card = m.card { let baseTitle: String = { switch card.code { case "task_stalled": return t("cardTaskStalledTitle"); case "task_recovery_confirm": return t("cardTaskRecoveryConfirmTitle"); case "task_recovery_offline": return t("cardTaskRecoveryOfflineTitle"); case "stale_schedule_confirm": return t("cardStaleScheduleTitle"); case "stale_wakeup_confirm": return t("cardStaleWakeupTitle"); default: return card.title } }(); if ActionCardTerminalLogic.isTaskSystemCard(card), let taskName = ActionCardTerminalLogic.resolveTaskAttribution(for: card), !taskName.isEmpty { return fastTrimWhitespace("\(t("cardPreviewPrefix"))\(taskName) · \(baseTitle)") }; return fastTrimWhitespace("\(t("cardPreviewPrefix"))\(baseTitle)") }; if m.role == "stage", let st = m.stage { let lbl = fastTrimWhitespace(st.title ?? st.path ?? ""); return lbl.isEmpty ? st.kind : lbl }; if m.role == "agent_reply" { let snippet = plainPreview(m.body); let label = t("agentReplyLabel"); return snippet.isEmpty ? label : "\(label): \(snippet)" }; let pre = m.role == "user" ? t("youPrefix") : ""; var rawBody = m.body; if rawBody.isEmpty, let first = m.media?.first { if first.isImage { rawBody = "[\(t("imageAltFallback"))]" } else { let fn = (first.name ?? "").isEmpty ? "" : " \(first.name!)"; rawBody = "[\(t("fileAltFallback"))]\(fn)" } }; let s = plainPreview(pre + rawBody); return s.isEmpty ? " " : s }(); if derivedCache.rowPreviews.count >= 512 { derivedCache.rowPreviews.removeAll(keepingCapacity: true) }; derivedCache.rowPreviews[key] = computed; return computed }
    func cachedTimelineSnapshot(for botId: String) -> HubTimelineSnapshot {
        let list = projectedMessages(for: botId); let showCtx = resolvedUIMode.chatFlag("contextCache"); let minuteBucket = Int64(Date().timeIntervalSince1970) / 60; let lastMsg = list.last; let key = HubTimelineCacheKey(count: list.count, firstId: list.first?.id ?? "", lastId: lastMsg?.id ?? "", lastBodyCount: lastMsg?.body.utf8.count ?? 0, lastRole: lastMsg?.role ?? "", lastToolsCount: lastMsg?.tools?.count ?? 0, updateSeq: messageUpdateSeq, showContextStats: showCtx, lang: L.lang, minuteBucket: minuteBucket)
        if let hit = derivedCache.timelines[botId], hit.key == key {
            return hit
        }
        if var previous = derivedCache.timelines.removeValue(forKey: botId) {
            let lastVer = lastMsg.flatMap { messageUpdatedVer[$0.id] } ?? 0
            if HubDerivedCacheStore.tryIncrementalUpdateInPlace(previous: &previous, list: list, newKey: key, lastMsgUpdatedVer: lastVer) {
                derivedCache.timelines[botId] = previous
                return previous
            }
        }
        let built = buildTimelineEntries(from: list)
        let rows = HubDerivedCacheStore.buildRows(from: built.entries)
        let snap = HubTimelineSnapshot(
            key: key,
            entries: built.entries,
            rows: rows,
            stageTaskIds: built.stageTaskIds,
            entryIdByMessageId: built.entryIdByMessageId,
            latestTurnMsgId: built.latestTurnMsgId,
            lastCollabEntryIdByPeer: built.lastCollabEntryIdByPeer
        )
        derivedCache.timelines[botId] = snap
        return snap
    }
    func cachedUserMessageStatuses(
        for botId: String,
        messages: [ChatMessage],
        botBusy: Bool,
        botCompacting: Bool,
        liveTurn: LiveTurn?
    ) -> [String: UserMessageDeliveryStatus] {
        guard !messages.isEmpty else { return [:] }
        let lastMsg = messages.last
        let liveHasOutput = liveTurnHasOutput(liveTurn)
        let liveSession = liveTurn?.sessionId ?? ""
        let liveTurnNum = liveTurn?.turn ?? 0
        let key = HubUserMessageStatusesCacheKey(
            count: messages.count,
            firstId: messages.first?.id ?? "",
            lastId: lastMsg?.id ?? "",
            lastRole: lastMsg?.role ?? "",
            lastBotReadAt: lastMsg?.botReadAt ?? "",
            lastSendStatus: lastMsg?.sendStatus,
            updateSeq: messageUpdateSeq,
            botBusy: botBusy,
            botCompacting: botCompacting,
            livePresent: liveTurn != nil,
            liveHasOutput: liveHasOutput,
            liveSession: liveSession,
            liveTurnNum: liveTurnNum
        )
        if let hit = derivedCache.userMsgStatusesCacheByBot[botId], hit.key == key {
            return hit.value
        }
        let computed = computeUserMessageStatuses(
            messages: messages,
            botBusy: botBusy,
            botCompacting: botCompacting,
            liveTurn: liveTurn
        )
        derivedCache.userMsgStatusesCacheByBot[botId] = (key: key, value: computed)
        return computed
    }
    func prewarmRecentMarkdown(for botId: String, limit: Int = 16) {
        guard let list = msgs[botId], !list.isEmpty else { return }
        var toWarm: [String] = []
        toWarm.reserveCapacity(min(limit, list.count))
        var warmed = 0
        for m in list.reversed() {
            if warmed >= limit { break }
            guard (m.role == "assistant" || m.role == "user" || m.role == "agent_reply"),
                  !m.body.isEmpty,
                  m.body.utf8.count <= 32_768 else { continue }
            if !MarkdownText.hasCachedBlocks(m.body) { toWarm.append(m.body) }
            warmed += 1
        }
        guard !toWarm.isEmpty else { return }
        let isDark = PlatformAppearance.shared.resolvedDark(themePref: themePref)
        let pal = Palette.resolved(dark: isDark)
        Task.detached(priority: .utility) {
            for body in toWarm {
                let blocks = MarkdownText.parseSegments(body, useCache: true).blocks
                for b in blocks {
                    switch b {
                    case let .code(lang, code):
                        _ = SyntaxHighlighter.highlight(code, language: lang, palette: pal)
                    case let .math(expr):
                        _ = MarkdownText.renderMathAttributed(expr, baseColor: pal.text, baseSize: AppFont.body, displayMode: true, colorTag: 1)
                    default:
                        break
                    }
                }
            }
        }
    }
    func shouldCoalesceSubresource(fetchedAt: ContinuousClock.Instant?) -> Bool { guard let fetchedAt else { return false }; return fetchedAt.duration(to: .now) < Self.subresourceCoalesceTTL }
    func shouldCoalesceDesktopTargets() -> Bool { guard let fetchedAt = derivedCache.desktopTargetsFetchedAt else { return false }; return fetchedAt.duration(to: .now) < Self.desktopTargetsCoalesceTTL }
}
