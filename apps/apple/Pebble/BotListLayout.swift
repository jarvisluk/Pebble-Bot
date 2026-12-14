import Foundation

enum BotSortMode: String, CaseIterable {
    case recent
    case manual
}

struct BotGroup: Identifiable, Codable, Equatable, Hashable {
    var id: String
    var name: String
    var botIds: [String]
    var collapsed: Bool = false
}

enum BotManualEntry: Codable, Equatable, Hashable {
    case bot(String)
    case group(String)

    private enum CodingKeys: String, CodingKey {
        case type
        case id
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let type = try c.decode(String.self, forKey: .type)
        let id = try c.decode(String.self, forKey: .id)
        switch type {
        case "group":
            self = .group(id)
        default:
            self = .bot(id)
        }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        switch self {
        case .bot(let id):
            try c.encode("bot", forKey: .type)
            try c.encode(id, forKey: .id)
        case .group(let id):
            try c.encode("group", forKey: .type)
            try c.encode(id, forKey: .id)
        }
    }
}

enum BotDragPayload: Equatable {
    case pinned(String)
    case bot(String)
    case group(String)

    private static let pinnedPrefix = "pebble-pinned:"
    private static let botPrefix = "pebble-bot:"
    private static let groupPrefix = "pebble-group:"

    var encoded: String {
        switch self {
        case .pinned(let id): return Self.pinnedPrefix + id
        case .bot(let id): return Self.botPrefix + id
        case .group(let id): return Self.groupPrefix + id
        }
    }

    static func decode(_ raw: String) -> BotDragPayload? {
        if raw.hasPrefix(pinnedPrefix) {
            let id = String(raw.dropFirst(pinnedPrefix.count))
            return id.isEmpty ? nil : .pinned(id)
        }
        if raw.hasPrefix(botPrefix) {
            let id = String(raw.dropFirst(botPrefix.count))
            return id.isEmpty ? nil : .bot(id)
        }
        if raw.hasPrefix(groupPrefix) {
            let id = String(raw.dropFirst(groupPrefix.count))
            return id.isEmpty ? nil : .group(id)
        }
        return nil
    }
}

struct ResolvedBotItem: Identifiable, Equatable {
    let rawIndex: Int
    let bot: BotStatus
    var id: String { bot.id }

    static func == (lhs: ResolvedBotItem, rhs: ResolvedBotItem) -> Bool {
        lhs.rawIndex == rhs.rawIndex && lhs.bot.id == rhs.bot.id
    }
}

enum ResolvedManualItem: Identifiable, Equatable {
    case bot(ResolvedBotItem)
    case group(BotGroup, [ResolvedBotItem])

    var id: String {
        switch self {
        case .bot(let item): return "bot:\(item.id)"
        case .group(let g, _): return "group:\(g.id)"
        }
    }
}

struct ResolvedBotList: Equatable {
    var pinned: [ResolvedBotItem] = []
    var recentUnpinned: [ResolvedBotItem] = []
    var manualItems: [ResolvedManualItem] = []
    var searchResults: [ResolvedBotItem] = []
    var isSearching: Bool = false

    var showPinnedDivider: Bool {
        guard !isSearching, !pinned.isEmpty else { return false }
        return !recentUnpinned.isEmpty || !manualItems.isEmpty
    }

    var isEmpty: Bool {
        if isSearching { return searchResults.isEmpty }
        return pinned.isEmpty && recentUnpinned.isEmpty && manualItems.isEmpty
    }
}

struct BotListLayoutState: Equatable {
    static let pinnedDefaultsKey = "bothub_pinned_bots"
    static let legacyManualOrderDefaultsKey = "bothub_manual_order"
    static let groupsDefaultsKey = "bothub_bot_groups"
    static let entriesDefaultsKey = "bothub_bot_manual_entries"

    var pinnedIds: [String]
    var groups: [BotGroup]
    var entries: [BotManualEntry]

    init(pinnedIds: [String] = [], groups: [BotGroup] = [], entries: [BotManualEntry] = []) {
        self.pinnedIds = Self.dedupe(pinnedIds)
        self.groups = groups
        self.entries = entries
    }

    static func load(from defaults: UserDefaults = .standard) -> BotListLayoutState {
        let pinned = defaults.stringArray(forKey: pinnedDefaultsKey) ?? []
        var groups: [BotGroup] = []
        if let data = defaults.data(forKey: groupsDefaultsKey),
           let decoded = try? JSONDecoder().decode([BotGroup].self, from: data) {
            groups = decoded
        }
        var entries: [BotManualEntry] = []
        if let data = defaults.data(forKey: entriesDefaultsKey),
           let decoded = try? JSONDecoder().decode([BotManualEntry].self, from: data) {
            entries = decoded
        } else {
            let legacy = defaults.stringArray(forKey: legacyManualOrderDefaultsKey) ?? []
            entries = legacy.map { .bot($0) }
        }
        return BotListLayoutState(pinnedIds: pinned, groups: groups, entries: entries)
    }

    func save(to defaults: UserDefaults = .standard) {
        defaults.set(pinnedIds, forKey: Self.pinnedDefaultsKey)
        if let gData = try? JSONEncoder().encode(groups) {
            defaults.set(gData, forKey: Self.groupsDefaultsKey)
        }
        if let eData = try? JSONEncoder().encode(entries) {
            defaults.set(eData, forKey: Self.entriesDefaultsKey)
        }
        defaults.set(flattenedManualBotIds(), forKey: Self.legacyManualOrderDefaultsKey)
    }

    func groupId(for botId: String) -> String? {
        groups.first(where: { $0.botIds.contains(botId) })?.id
    }

    func flattenedManualBotIds() -> [String] {
        var out: [String] = []
        var seen = Set<String>()
        let groupMap = Dictionary(uniqueKeysWithValues: groups.map { ($0.id, $0) })
        for entry in entries {
            switch entry {
            case .bot(let id):
                if seen.insert(id).inserted { out.append(id) }
            case .group(let gid):
                if let g = groupMap[gid] {
                    for bid in g.botIds where seen.insert(bid).inserted {
                        out.append(bid)
                    }
                }
            }
        }
        for g in groups {
            for bid in g.botIds where seen.insert(bid).inserted {
                out.append(bid)
            }
        }
        return out
    }

    mutating func togglePin(_ botId: String) {
        if let idx = pinnedIds.firstIndex(of: botId) {
            pinnedIds.remove(at: idx)
        } else {
            pinnedIds.insert(botId, at: 0)
        }
    }

    @discardableResult
    mutating func reorderPinned(draggedId: String, targetId: String, validBotIds: [String]) -> Bool {
        guard draggedId != targetId else { return false }
        let validSet = Set(validBotIds)
        pinnedIds = Self.dedupe(pinnedIds.filter { validSet.contains($0) })
        guard let from = pinnedIds.firstIndex(of: draggedId),
              let to = pinnedIds.firstIndex(of: targetId),
              from != to else {
            return false
        }
        let item = pinnedIds.remove(at: from)
        pinnedIds.insert(item, at: to)
        return true
    }

    @discardableResult
    mutating func createGroup(name: String, initialBotId: String? = nil, allBotIds: [String]) -> String? {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        materializeEntries(allBotIds: allBotIds)

        let newId = "grp_\(UUID().uuidString.prefix(8).lowercased())"
        var insertAt = 0
        var initialMembers: [String] = []

        if let bid = initialBotId {
            pinnedIds.removeAll { $0 == bid }
            if let oldGroupIdx = groups.firstIndex(where: { $0.botIds.contains(bid) }) {
                let oldGroupId = groups[oldGroupIdx].id
                groups[oldGroupIdx].botIds.removeAll { $0 == bid }
                if let entryIdx = entries.firstIndex(of: .group(oldGroupId)) {
                    insertAt = entryIdx + 1
                }
            } else if let entryIdx = entries.firstIndex(of: .bot(bid)) {
                insertAt = entryIdx
                entries.remove(at: entryIdx)
            }
            initialMembers = [bid]
        }

        groups.append(BotGroup(id: newId, name: trimmed, botIds: initialMembers, collapsed: false))
        let clamped = min(max(0, insertAt), entries.count)
        entries.insert(.group(newId), at: clamped)
        return newId
    }

    @discardableResult
    mutating func renameGroup(id: String, name: String) -> Bool {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, let idx = groups.firstIndex(where: { $0.id == id }) else { return false }
        groups[idx].name = trimmed
        return true
    }

    @discardableResult
    mutating func dissolveGroup(id: String) -> Bool {
        guard let idx = groups.firstIndex(where: { $0.id == id }) else { return false }
        let members = groups[idx].botIds
        groups.remove(at: idx)
        if let entryIdx = entries.firstIndex(of: .group(id)) {
            entries.remove(at: entryIdx)
            let replacement = members.map { BotManualEntry.bot($0) }
            entries.insert(contentsOf: replacement, at: entryIdx)
        } else {
            entries.append(contentsOf: members.map { BotManualEntry.bot($0) })
        }
        entries = Self.dedupeEntries(entries)
        return true
    }

    @discardableResult
    mutating func toggleGroupCollapsed(id: String) -> Bool {
        guard let idx = groups.firstIndex(where: { $0.id == id }) else { return false }
        groups[idx].collapsed.toggle()
        return true
    }

    @discardableResult
    mutating func moveBotToGroup(botId: String, groupId: String?, allBotIds: [String]) -> Bool {
        materializeEntries(allBotIds: allBotIds)
        let oldGroupId = self.groupId(for: botId)

        if let targetGroupId = groupId {
            guard let targetIdx = groups.firstIndex(where: { $0.id == targetGroupId }) else { return false }
            let wasPinned = pinnedIds.contains(botId)
            if oldGroupId == targetGroupId && !wasPinned { return false }
            pinnedIds.removeAll { $0 == botId }
            for i in groups.indices {
                groups[i].botIds.removeAll { $0 == botId }
            }
            entries.removeAll { $0 == .bot(botId) }
            groups[targetIdx].botIds.append(botId)
            return true
        } else {
            guard let oldGid = oldGroupId else { return false }
            for i in groups.indices {
                groups[i].botIds.removeAll { $0 == botId }
            }
            entries.removeAll { $0 == .bot(botId) }
            if let entryIdx = entries.firstIndex(of: .group(oldGid)) {
                entries.insert(.bot(botId), at: entryIdx + 1)
            } else {
                entries.append(.bot(botId))
            }
            return true
        }
    }

    @discardableResult
    mutating func reorderManualBot(draggedId: String, targetBotId: String, allBotIds: [String]) -> Bool {
        guard draggedId != targetBotId else { return false }
        guard !pinnedIds.contains(draggedId), !pinnedIds.contains(targetBotId) else { return false }
        materializeEntries(allBotIds: allBotIds)

        if let targetGroupIdx = groups.firstIndex(where: { $0.botIds.contains(targetBotId) }) {
            if let fromInSame = groups[targetGroupIdx].botIds.firstIndex(of: draggedId),
               let toInSame = groups[targetGroupIdx].botIds.firstIndex(of: targetBotId) {
                guard fromInSame != toInSame else { return false }
                let item = groups[targetGroupIdx].botIds.remove(at: fromInSame)
                groups[targetGroupIdx].botIds.insert(item, at: toInSame)
                return true
            }
            for i in groups.indices {
                groups[i].botIds.removeAll { $0 == draggedId }
            }
            entries.removeAll { $0 == .bot(draggedId) }
            let insertAt = groups[targetGroupIdx].botIds.firstIndex(of: targetBotId) ?? groups[targetGroupIdx].botIds.count
            groups[targetGroupIdx].botIds.insert(draggedId, at: insertAt)
            return true
        }

        for i in groups.indices {
            groups[i].botIds.removeAll { $0 == draggedId }
        }
        if let from = entries.firstIndex(of: .bot(draggedId)),
           let to = entries.firstIndex(of: .bot(targetBotId)) {
            guard from != to else { return false }
            let item = entries.remove(at: from)
            entries.insert(item, at: to)
            return true
        }
        entries.removeAll { $0 == .bot(draggedId) }
        if let to = entries.firstIndex(of: .bot(targetBotId)) {
            entries.insert(.bot(draggedId), at: to)
        } else {
            entries.append(.bot(draggedId))
        }
        return true
    }

    @discardableResult
    mutating func reorderManualGroup(draggedGroupId: String, targetEntry: BotManualEntry, allBotIds: [String]) -> Bool {
        if case .group(let tid) = targetEntry, tid == draggedGroupId { return false }
        materializeEntries(allBotIds: allBotIds)
        guard let from = entries.firstIndex(of: .group(draggedGroupId)),
              let to = entries.firstIndex(of: targetEntry),
              from != to else {
            return false
        }
        let item = entries.remove(at: from)
        entries.insert(item, at: to)
        return true
    }

    func resolve(
        bots: [BotStatus],
        lastTimestamps: [String: String],
        sortMode: BotSortMode,
        query: String
    ) -> ResolvedBotList {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let indexed = bots.enumerated().map { ResolvedBotItem(rawIndex: $0.offset, bot: $0.element) }
        let byId = Dictionary(uniqueKeysWithValues: indexed.map { ($0.id, $0) })
        let pinnedRank = Dictionary(uniqueKeysWithValues: pinnedIds.enumerated().map { ($0.element, $0.offset) })

        if !q.isEmpty {
            let matched = indexed.filter { item in
                let b = item.bot
                return b.displayName.lowercased().contains(q)
                    || b.trimmedTag.lowercased().contains(q)
                    || b.id.lowercased().contains(q)
                    || (b.description ?? "").lowercased().contains(q)
            }
            let flatOrder = Dictionary(uniqueKeysWithValues: flattenedManualBotIds().enumerated().map { ($0.element, $0.offset) })
            let sorted = matched.sorted { a, b in
                let ap = pinnedRank[a.id]
                let bp = pinnedRank[b.id]
                if let ap, let bp { return ap < bp }
                if ap != nil { return true }
                if bp != nil { return false }
                switch sortMode {
                case .recent:
                    let ta = lastTimestamps[a.id] ?? ""
                    let tb = lastTimestamps[b.id] ?? ""
                    if ta != tb { return ta > tb }
                    return a.rawIndex < b.rawIndex
                case .manual:
                    let ma = flatOrder[a.id]
                    let mb = flatOrder[b.id]
                    if let ma, let mb { return ma < mb }
                    if ma != nil { return true }
                    if mb != nil { return false }
                    return a.rawIndex < b.rawIndex
                }
            }
            return ResolvedBotList(searchResults: sorted, isSearching: true)
        }

        let pinned = pinnedIds.compactMap { byId[$0] }
        let pinnedSet = Set(pinned.map(\.id))

        if sortMode == .recent {
            let unpinned = indexed
                .filter { !pinnedSet.contains($0.id) }
                .sorted { a, b in
                    let ta = lastTimestamps[a.id] ?? ""
                    let tb = lastTimestamps[b.id] ?? ""
                    if ta != tb { return ta > tb }
                    return a.rawIndex < b.rawIndex
                }
            return ResolvedBotList(pinned: pinned, recentUnpinned: unpinned)
        }

        let groupMap = Dictionary(uniqueKeysWithValues: groups.map { ($0.id, $0) })
        let groupedBotSet = Set(groups.flatMap(\.botIds))
        var emittedGroups = Set<String>()
        var emittedBots = Set<String>()
        var manualItems: [ResolvedManualItem] = []

        for entry in entries {
            switch entry {
            case .group(let gid):
                guard let g = groupMap[gid], emittedGroups.insert(gid).inserted else { continue }
                let members = g.botIds.compactMap { bid -> ResolvedBotItem? in
                    guard !pinnedSet.contains(bid), emittedBots.insert(bid).inserted else { return nil }
                    return byId[bid]
                }
                manualItems.append(.group(g, members))
            case .bot(let bid):
                guard !pinnedSet.contains(bid), !groupedBotSet.contains(bid),
                      let item = byId[bid], emittedBots.insert(bid).inserted else { continue }
                manualItems.append(.bot(item))
            }
        }

        for g in groups where emittedGroups.insert(g.id).inserted {
            let members = g.botIds.compactMap { bid -> ResolvedBotItem? in
                guard !pinnedSet.contains(bid), emittedBots.insert(bid).inserted else { return nil }
                return byId[bid]
            }
            manualItems.append(.group(g, members))
        }

        for item in indexed where !pinnedSet.contains(item.id) && !emittedBots.contains(item.id) {
            emittedBots.insert(item.id)
            manualItems.append(.bot(item))
        }

        return ResolvedBotList(pinned: pinned, manualItems: manualItems)
    }

    private mutating func materializeEntries(allBotIds: [String]) {
        let validBotSet = Set(allBotIds)
        let validGroupIds = Set(groups.map(\.id))
        let groupedBotSet = Set(groups.flatMap(\.botIds))
        var next: [BotManualEntry] = []
        var seenEntries = Set<BotManualEntry>()

        for e in entries {
            switch e {
            case .group(let gid):
                if validGroupIds.contains(gid), seenEntries.insert(e).inserted {
                    next.append(e)
                }
            case .bot(let bid):
                if validBotSet.contains(bid), !groupedBotSet.contains(bid), seenEntries.insert(e).inserted {
                    next.append(e)
                }
            }
        }
        for g in groups where seenEntries.insert(.group(g.id)).inserted {
            next.append(.group(g.id))
        }
        for bid in allBotIds where !groupedBotSet.contains(bid) && seenEntries.insert(.bot(bid)).inserted {
            next.append(.bot(bid))
        }
        entries = next
    }

    private static func dedupe(_ ids: [String]) -> [String] {
        var seen = Set<String>()
        return ids.filter { seen.insert($0).inserted }
    }

    private static func dedupeEntries(_ items: [BotManualEntry]) -> [BotManualEntry] {
        var seen = Set<BotManualEntry>()
        return items.filter { seen.insert($0).inserted }
    }
}
