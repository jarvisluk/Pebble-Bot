import Foundation; enum BotSortMode: String, CaseIterable { case recent; case manual }; struct BotGroup: Identifiable, Codable, Equatable, Hashable { var id: String; var name: String; var botIds: [String]; var collapsed: Bool = false }
enum BotManualEntry: Codable, Equatable, Hashable {
    case bot(String); case group(String); private enum CodingKeys: String, CodingKey { case type; case id }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self); let type = try c.decode(String.self, forKey: .type); let id = try c.decode(String.self, forKey: .id); switch type { case "group": self = .group(id); default: self = .bot(id) }
    }
    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self); switch self { case .bot(let id): try c.encode("bot", forKey: .type); try c.encode(id, forKey: .id); case .group(let id): try c.encode("group", forKey: .type); try c.encode(id, forKey: .id) }
    }
}
enum BotDragPayload: Equatable {
    case pinned(String); case bot(String); case group(String); private static let pinnedPrefix = "pebble-pinned:"; private static let botPrefix = "pebble-bot:"; private static let groupPrefix = "pebble-group:"
    var encoded: String {
        switch self { case .pinned(let id): return Self.pinnedPrefix + id; case .bot(let id): return Self.botPrefix + id; case .group(let id): return Self.groupPrefix + id }
    }
    static func decode(_ raw: String) -> BotDragPayload? {
        if raw.hasPrefix(pinnedPrefix) { let id = String(raw.dropFirst(pinnedPrefix.count)); return id.isEmpty ? nil : .pinned(id) }; if raw.hasPrefix(botPrefix) { let id = String(raw.dropFirst(botPrefix.count)); return id.isEmpty ? nil : .bot(id) }; if raw.hasPrefix(groupPrefix) { let id = String(raw.dropFirst(groupPrefix.count)); return id.isEmpty ? nil : .group(id) }; return nil
    }
}
struct ResolvedBotItem: Identifiable, Equatable {
    let rawIndex: Int; let bot: BotStatus; var id: String { bot.id }; static func == (lhs: ResolvedBotItem, rhs: ResolvedBotItem) -> Bool { lhs.rawIndex == rhs.rawIndex && lhs.bot.id == rhs.bot.id }
}
enum ResolvedManualItem: Identifiable, Equatable {
    case bot(ResolvedBotItem); case group(BotGroup, [ResolvedBotItem])
    var id: String {
        switch self { case .bot(let item): return "bot:\(item.id)"; case .group(let g, _): return "group:\(g.id)" }
    }
}
struct ResolvedBotList: Equatable {
    var pinned: [ResolvedBotItem] = []; var recentUnpinned: [ResolvedBotItem] = []; var manualItems: [ResolvedManualItem] = []; var searchResults: [ResolvedBotItem] = []; var isSearching: Bool = false
    var showPinnedDivider: Bool {
        guard !isSearching, !pinned.isEmpty else { return false }; return !recentUnpinned.isEmpty || !manualItems.isEmpty
    }
    var isEmpty: Bool {
        if isSearching { return searchResults.isEmpty }; return pinned.isEmpty && recentUnpinned.isEmpty && manualItems.isEmpty
    }
    var flattenedItems: [ResolvedBotItem] {
        if isSearching { return searchResults }
        var out: [ResolvedBotItem] = []
        out.reserveCapacity(pinned.count + recentUnpinned.count + manualItems.count)
        out.append(contentsOf: pinned)
        if !recentUnpinned.isEmpty {
            out.append(contentsOf: recentUnpinned)
        } else {
            for entry in manualItems {
                switch entry {
                case .bot(let item): out.append(item)
                case .group(_, let members): out.append(contentsOf: members)
                }
            }
        }
        return out
    }
    var flattenedBots: [BotStatus] { flattenedItems.map(\.bot) }
}
struct BotListLayoutState: Equatable {
    static let pinnedDefaultsKey = "bothub_pinned_bots"; static let legacyManualOrderDefaultsKey = "bothub_manual_order"; static let groupsDefaultsKey = "bothub_bot_groups"; static let entriesDefaultsKey = "bothub_bot_manual_entries"
    private static let jsonDecoder = JSONDecoder()
    private static let jsonEncoder = JSONEncoder()
    var pinnedIds: [String]; var groups: [BotGroup]; var entries: [BotManualEntry]; init(pinnedIds: [String] = [], groups: [BotGroup] = [], entries: [BotManualEntry] = []) { self.pinnedIds = Self.dedupe(pinnedIds); self.groups = groups; self.entries = entries }
    static func load(from defaults: UserDefaults = .standard) -> BotListLayoutState {
        let pinned = defaults.stringArray(forKey: pinnedDefaultsKey) ?? []; var groups: [BotGroup] = []; if let data = defaults.data(forKey: groupsDefaultsKey), let decoded = try? Self.jsonDecoder.decode([BotGroup].self, from: data) { groups = decoded }; var entries: [BotManualEntry] = []
        if let data = defaults.data(forKey: entriesDefaultsKey), let decoded = try? Self.jsonDecoder.decode([BotManualEntry].self, from: data) { entries = decoded } else {
            let legacy = defaults.stringArray(forKey: legacyManualOrderDefaultsKey) ?? []; entries = legacy.map { .bot($0) }
        }
        return BotListLayoutState(pinnedIds: pinned, groups: groups, entries: entries)
    }
    func save(to defaults: UserDefaults = .standard) {
        defaults.set(pinnedIds, forKey: Self.pinnedDefaultsKey); if let gData = try? Self.jsonEncoder.encode(groups) { defaults.set(gData, forKey: Self.groupsDefaultsKey) }; if let eData = try? Self.jsonEncoder.encode(entries) { defaults.set(eData, forKey: Self.entriesDefaultsKey) }; defaults.set(flattenedManualBotIds(), forKey: Self.legacyManualOrderDefaultsKey)
    }
    func groupId(for botId: String) -> String? {
        groups.first(where: { $0.botIds.contains(botId) })?.id
    }
    func flattenedManualBotIds() -> [String] {
        var out: [String] = []; var seen = Set<String>(); let groupMap = Dictionary(uniqueKeysWithValues: groups.map { ($0.id, $0) })
        for entry in entries {
            switch entry {
            case .bot(let id): if seen.insert(id).inserted { out.append(id) }
            case .group(let gid):
                if let g = groupMap[gid] {
                    for bid in g.botIds where seen.insert(bid).inserted { out.append(bid) }
                }
            }
        }
        for g in groups {
            for bid in g.botIds where seen.insert(bid).inserted { out.append(bid) }
        }
        return out
    }
    mutating func togglePin(_ botId: String) {
        if let idx = pinnedIds.firstIndex(of: botId) { pinnedIds.remove(at: idx) } else { pinnedIds.insert(botId, at: 0) }
    }
    @discardableResult mutating func reorderPinned(draggedId: String, targetId: String, validBotIds: [String]) -> Bool {
        guard draggedId != targetId else { return false }; let validSet = Set(validBotIds); pinnedIds = Self.dedupe(pinnedIds.filter { validSet.contains($0) }); guard let from = pinnedIds.firstIndex(of: draggedId), let to = pinnedIds.firstIndex(of: targetId), from != to else { return false }; let item = pinnedIds.remove(at: from); pinnedIds.insert(item, at: to); return true
    }
    @discardableResult mutating func createGroup(name: String, initialBotId: String? = nil, allBotIds: [String]) -> String? {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmed.isEmpty else { return nil }; materializeEntries(allBotIds: allBotIds); let newId = "grp_\(UUID().uuidString.prefix(8).lowercased())"; var insertAt = 0; var initialMembers: [String] = []
        if let bid = initialBotId {
            pinnedIds.removeAll { $0 == bid }
            if let oldGroupIdx = groups.firstIndex(where: { $0.botIds.contains(bid) }) {
                let oldGroupId = groups[oldGroupIdx].id; groups[oldGroupIdx].botIds.removeAll { $0 == bid }; if let entryIdx = entries.firstIndex(of: .group(oldGroupId)) { insertAt = entryIdx + 1 }
            } else if let entryIdx = entries.firstIndex(of: .bot(bid)) { insertAt = entryIdx; entries.remove(at: entryIdx) }
            initialMembers = [bid]
        }
        groups.append(BotGroup(id: newId, name: trimmed, botIds: initialMembers, collapsed: false)); let clamped = min(max(0, insertAt), entries.count); entries.insert(.group(newId), at: clamped); return newId
    }
    @discardableResult mutating func renameGroup(id: String, name: String) -> Bool {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmed.isEmpty, let idx = groups.firstIndex(where: { $0.id == id }) else { return false }; groups[idx].name = trimmed; return true
    }
    @discardableResult mutating func dissolveGroup(id: String) -> Bool {
        guard let idx = groups.firstIndex(where: { $0.id == id }) else { return false }; let members = groups[idx].botIds; groups.remove(at: idx)
        if let entryIdx = entries.firstIndex(of: .group(id)) {
            entries.remove(at: entryIdx); let replacement = members.map { BotManualEntry.bot($0) }; entries.insert(contentsOf: replacement, at: entryIdx)
        } else {
            entries.append(contentsOf: members.map { BotManualEntry.bot($0) })
        }
        entries = Self.dedupeEntries(entries); return true
    }
    @discardableResult mutating func toggleGroupCollapsed(id: String) -> Bool {
        guard let idx = groups.firstIndex(where: { $0.id == id }) else { return false }; groups[idx].collapsed.toggle(); return true
    }
    @discardableResult mutating func moveBotToGroup(botId: String, groupId: String?, allBotIds: [String]) -> Bool {
        materializeEntries(allBotIds: allBotIds); let oldGroupId = self.groupId(for: botId)
        if let targetGroupId = groupId {
            guard let targetIdx = groups.firstIndex(where: { $0.id == targetGroupId }) else { return false }; let wasPinned = pinnedIds.contains(botId); if oldGroupId == targetGroupId && !wasPinned { return false }; pinnedIds.removeAll { $0 == botId }
            for i in groups.indices {
                groups[i].botIds.removeAll { $0 == botId }
            }
            entries.removeAll { $0 == .bot(botId) }; groups[targetIdx].botIds.append(botId)
            return true
        } else {
            guard let oldGid = oldGroupId else { return false }
            for i in groups.indices {
                groups[i].botIds.removeAll { $0 == botId }
            }
            entries.removeAll { $0 == .bot(botId) }; if let entryIdx = entries.firstIndex(of: .group(oldGid)) { entries.insert(.bot(botId), at: entryIdx + 1) } else { entries.append(.bot(botId)) }; return true
        }
    }
    @discardableResult mutating func reorderManualBot(draggedId: String, targetBotId: String, allBotIds: [String]) -> Bool {
        guard draggedId != targetBotId else { return false }; guard !pinnedIds.contains(draggedId), !pinnedIds.contains(targetBotId) else { return false }; materializeEntries(allBotIds: allBotIds)
        if let targetGroupIdx = groups.firstIndex(where: { $0.botIds.contains(targetBotId) }) {
            if let fromInSame = groups[targetGroupIdx].botIds.firstIndex(of: draggedId), let toInSame = groups[targetGroupIdx].botIds.firstIndex(of: targetBotId) {
                guard fromInSame != toInSame else { return false }; let item = groups[targetGroupIdx].botIds.remove(at: fromInSame); groups[targetGroupIdx].botIds.insert(item, at: toInSame); return true
            }
            for i in groups.indices {
                groups[i].botIds.removeAll { $0 == draggedId }
            }
            entries.removeAll { $0 == .bot(draggedId) }; let insertAt = groups[targetGroupIdx].botIds.firstIndex(of: targetBotId) ?? groups[targetGroupIdx].botIds.count; groups[targetGroupIdx].botIds.insert(draggedId, at: insertAt); return true
        }
        for i in groups.indices {
            groups[i].botIds.removeAll { $0 == draggedId }
        }
        if let from = entries.firstIndex(of: .bot(draggedId)), let to = entries.firstIndex(of: .bot(targetBotId)) {
            guard from != to else { return false }; let item = entries.remove(at: from); entries.insert(item, at: to); return true
        }
        entries.removeAll { $0 == .bot(draggedId) }; if let to = entries.firstIndex(of: .bot(targetBotId)) { entries.insert(.bot(draggedId), at: to) } else { entries.append(.bot(draggedId)) }; return true
    }
    @discardableResult mutating func reorderManualGroup(draggedGroupId: String, targetEntry: BotManualEntry, allBotIds: [String]) -> Bool {
        if case .group(let tid) = targetEntry, tid == draggedGroupId { return false }; materializeEntries(allBotIds: allBotIds); guard let from = entries.firstIndex(of: .group(draggedGroupId)), let to = entries.firstIndex(of: targetEntry), from != to else { return false }; let item = entries.remove(at: from); entries.insert(item, at: to); return true
    }
    private static func containsCaseInsensitive(_ haystack: String, lowerNeedle: String, needleBytes: [UInt8], needleIsASCII: Bool) -> Bool {
        guard !haystack.isEmpty else { return false }
        if !needleIsASCII {
            return haystack.localizedCaseInsensitiveContains(lowerNeedle)
        }
        let m = needleBytes.count
        guard m > 0 else { return true }
        let first = needleBytes[0]
        func scan(_ buf: UnsafeBufferPointer<UInt8>) -> Bool {
            let n = buf.count
            guard n >= m else { return false }
            let limit = n - m
            var i = 0
            while i <= limit {
                var b = buf[i]
                if b >= 65 && b <= 90 { b &+= 32 }
                if b == first {
                    var k = 1
                    while k < m {
                        var hb = buf[i + k]
                        if hb >= 65 && hb <= 90 { hb &+= 32 }
                        if hb != needleBytes[k] { break }
                        k += 1
                    }
                    if k == m { return true }
                }
                i += 1
            }
            return false
        }
        if let res = haystack.utf8.withContiguousStorageIfAvailable(scan) { return res }
        return Array(haystack.utf8).withUnsafeBufferPointer(scan)
    }
    private static func fastTrimLowerQuery(_ raw: String) -> String {
        guard !raw.isEmpty else { return "" }
        let u = raw.utf8
        var start = u.startIndex
        var end = u.endIndex
        while start < end {
            let b = u[start]
            if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D { start = u.index(after: start) }
            else if b >= 0x80 { return raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() }
            else { break }
        }
        while end > start {
            let prev = u.index(before: end)
            let b = u[prev]
            if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D { end = prev }
            else if b >= 0x80 { return raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() }
            else { break }
        }
        guard start < end else { return "" }
        var needsLower = false
        var allASCII = true
        var i = start
        while i < end {
            let b = u[i]
            if b >= 0x80 { allASCII = false; break }
            if b >= 0x41 && b <= 0x5A { needsLower = true }
            i = u.index(after: i)
        }
        if !allASCII {
            return String(raw[start..<end]).lowercased()
        }
        if !needsLower {
            return (start == u.startIndex && end == u.endIndex) ? raw : String(raw[start..<end])
        }
        var out: [UInt8] = []
        out.reserveCapacity(u.distance(from: start, to: end))
        i = start
        while i < end {
            let b = u[i]
            out.append((b >= 0x41 && b <= 0x5A) ? (b &+ 32) : b)
            i = u.index(after: i)
        }
        return String(decoding: out, as: UTF8.self)
    }
    func resolve(bots: [BotStatus], lastTimestamps: [String: String], sortMode: BotSortMode, query: String) -> ResolvedBotList {
        let q = Self.fastTrimLowerQuery(query)
        var indexed: [ResolvedBotItem] = []
        indexed.reserveCapacity(bots.count)
        if !q.isEmpty {
            let needleBytes = Array(q.utf8)
            let needleIsASCII = needleBytes.allSatisfy { $0 < 128 }
            var pinnedRank: [String: Int] = [:]
            pinnedRank.reserveCapacity(pinnedIds.count)
            for (i, pid) in pinnedIds.enumerated() where pinnedRank[pid] == nil { pinnedRank[pid] = i }
            var matched: [ResolvedBotItem] = []
            for (idx, b) in bots.enumerated() {
                if Self.containsCaseInsensitive(b.displayName, lowerNeedle: q, needleBytes: needleBytes, needleIsASCII: needleIsASCII) ||
                    (b.tag.map { Self.containsCaseInsensitive($0, lowerNeedle: q, needleBytes: needleBytes, needleIsASCII: needleIsASCII) } ?? false) ||
                    Self.containsCaseInsensitive(b.id, lowerNeedle: q, needleBytes: needleBytes, needleIsASCII: needleIsASCII) ||
                    (b.description.map { Self.containsCaseInsensitive($0, lowerNeedle: q, needleBytes: needleBytes, needleIsASCII: needleIsASCII) } ?? false) {
                    matched.append(ResolvedBotItem(rawIndex: idx, bot: b))
                }
            }
            let flatOrder: [String: Int]
            if sortMode == .manual {
                let flat = flattenedManualBotIds()
                var map: [String: Int] = [:]
                map.reserveCapacity(flat.count)
                for (i, id) in flat.enumerated() where map[id] == nil { map[id] = i }
                flatOrder = map
            } else {
                flatOrder = [:]
            }
            // Schwartzian transform: pre-fetch pinnedRank / lastTimestamps / flatOrder once per item (O(N) vs O(N log N) dictionary lookups).
            let sorted: [ResolvedBotItem]
            switch sortMode {
            case .recent:
                var keyed = matched.map { item in
                    (item: item, pinned: pinnedRank[item.id] ?? Int.max, ts: lastTimestamps[item.id] ?? "")
                }
                keyed.sort { a, b in
                    if a.pinned != b.pinned { return a.pinned < b.pinned }
                    if a.ts != b.ts { return a.ts > b.ts }
                    return a.item.rawIndex < b.item.rawIndex
                }
                sorted = keyed.map { $0.item }
            case .manual:
                var keyed = matched.map { item in
                    (item: item, pinned: pinnedRank[item.id] ?? Int.max, manual: flatOrder[item.id] ?? Int.max)
                }
                keyed.sort { a, b in
                    if a.pinned != b.pinned { return a.pinned < b.pinned }
                    if a.manual != b.manual { return a.manual < b.manual }
                    return a.item.rawIndex < b.item.rawIndex
                }
                sorted = keyed.map { $0.item }
            }
            return ResolvedBotList(searchResults: sorted, isSearching: true)
        }
        var byId: [String: ResolvedBotItem] = [:]
        byId.reserveCapacity(bots.count)
        for (idx, b) in bots.enumerated() {
            let item = ResolvedBotItem(rawIndex: idx, bot: b)
            indexed.append(item)
            if byId[b.id] == nil { byId[b.id] = item }
        }
        var pinned: [ResolvedBotItem] = []
        pinned.reserveCapacity(pinnedIds.count)
        var pinnedSet = Set<String>(minimumCapacity: pinnedIds.count)
        for pid in pinnedIds {
            if let item = byId[pid] {
                pinned.append(item)
                pinnedSet.insert(item.id)
            }
        }
        if sortMode == .recent {
            var keyed: [(item: ResolvedBotItem, ts: String)] = []
            keyed.reserveCapacity(indexed.count)
            for item in indexed where !pinnedSet.contains(item.id) {
                keyed.append((item: item, ts: lastTimestamps[item.id] ?? ""))
            }
            keyed.sort { a, b in
                if a.ts != b.ts { return a.ts > b.ts }
                return a.item.rawIndex < b.item.rawIndex
            }
            let unpinned = keyed.map { $0.item }
            return ResolvedBotList(pinned: pinned, recentUnpinned: unpinned)
        }
        var groupMap: [String: BotGroup] = [:]
        groupMap.reserveCapacity(groups.count)
        var groupedBotSet = Set<String>()
        for g in groups {
            groupMap[g.id] = g
            for bid in g.botIds { groupedBotSet.insert(bid) }
        }
        var emittedGroups = Set<String>(minimumCapacity: groups.count)
        var emittedBots = Set<String>(minimumCapacity: bots.count)
        var manualItems: [ResolvedManualItem] = []
        manualItems.reserveCapacity(entries.count)
        for entry in entries {
            switch entry {
            case .group(let gid):
                guard let g = groupMap[gid], emittedGroups.insert(gid).inserted else { continue }
                let members = g.botIds.compactMap { bid -> ResolvedBotItem? in
                    guard !pinnedSet.contains(bid), emittedBots.insert(bid).inserted else { return nil }; return byId[bid]
                }
                manualItems.append(.group(g, members))
            case .bot(let bid): guard !pinnedSet.contains(bid), !groupedBotSet.contains(bid), let item = byId[bid], emittedBots.insert(bid).inserted else { continue }; manualItems.append(.bot(item))
            }
        }
        for g in groups where emittedGroups.insert(g.id).inserted {
            let members = g.botIds.compactMap { bid -> ResolvedBotItem? in
                guard !pinnedSet.contains(bid), emittedBots.insert(bid).inserted else { return nil }; return byId[bid]
            }
            manualItems.append(.group(g, members))
        }
        for item in indexed where !pinnedSet.contains(item.id) && !emittedBots.contains(item.id) { emittedBots.insert(item.id); manualItems.append(.bot(item)) }; return ResolvedBotList(pinned: pinned, manualItems: manualItems)
    }
    func orderedBots(bots: [BotStatus], lastTimestamps: [String: String], sortMode: BotSortMode, query: String = "") -> [BotStatus] {
        resolve(bots: bots, lastTimestamps: lastTimestamps, sortMode: sortMode, query: query).flattenedBots
    }
    private mutating func materializeEntries(allBotIds: [String]) {
        let validBotSet = Set(allBotIds); let validGroupIds = Set(groups.map(\.id)); let groupedBotSet = Set(groups.flatMap(\.botIds)); var next: [BotManualEntry] = []; var seenEntries = Set<BotManualEntry>()
        for e in entries {
            switch e {
            case .group(let gid): if validGroupIds.contains(gid), seenEntries.insert(e).inserted { next.append(e) }; case .bot(let bid): if validBotSet.contains(bid), !groupedBotSet.contains(bid), seenEntries.insert(e).inserted { next.append(e) }
            }
        }
        for g in groups where seenEntries.insert(.group(g.id)).inserted { next.append(.group(g.id)) }; for bid in allBotIds where !groupedBotSet.contains(bid) && seenEntries.insert(.bot(bid)).inserted { next.append(.bot(bid)) }; entries = next
    }
    private static func dedupe(_ ids: [String]) -> [String] {
        var seen = Set<String>(); return ids.filter { seen.insert($0).inserted }
    }
    private static func dedupeEntries(_ items: [BotManualEntry]) -> [BotManualEntry] {
        var seen = Set<BotManualEntry>(); return items.filter { seen.insert($0).inserted }
    }
}
