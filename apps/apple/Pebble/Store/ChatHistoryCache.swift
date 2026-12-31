import CryptoKit; import Foundation; let maxCachedChatMessages = 200; private let maxCachedChatFileBytes = 10 * 1024 * 1024; private let botSnapshotFileName = "_bots.json"; struct CachedBotHistory: Codable, Equatable { var version: Int = 1; var scope: String; var botId: String; var etag: String; var updatedAt: TimeInterval; var messages: [ChatMessage] }; struct CachedBotSnapshot: Codable, Equatable { var version: Int = 1; var scope: String; var updatedAt: TimeInterval; var bots: [BotStatus]; var last: [String: ChatMessage] }
func sanitizeCachedBots(_ bots: [BotStatus]) -> [BotStatus] { bots.map { bot in var copy = bot; copy.busy = false; copy.compacting = false; copy.queued = 0; copy.liveTurn = nil; return copy } }; func isSyntheticLocalMessage(_ msg: ChatMessage) -> Bool { if msg.sendStatus != nil { return true }; if msg.role == "system" && (msg.from == "command" || msg.from == "error") { return true }; let id = msg.id; return id.hasPrefix("cmd_") || id.hasPrefix("local-") || id.hasPrefix("local_") || id.hasPrefix("command_") || id.hasPrefix("error_") }; func prepareMessagesForCache(_ messages: [ChatMessage], limit: Int = maxCachedChatMessages) -> [ChatMessage] {
    guard limit > 0, !messages.isEmpty else { return [] }
    if messages.count <= limit {
        var allDurable = true
        for m in messages {
            if m.id.isEmpty || isSyntheticLocalMessage(m) {
                allDurable = false
                break
            }
        }
        if allDurable { return messages }
    }
    var out: [ChatMessage] = []
    out.reserveCapacity(min(messages.count, limit))
    var i = messages.count &- 1
    while i >= 0 && out.count < limit {
        let m = messages[i]
        if !m.id.isEmpty && !isSyntheticLocalMessage(m) {
            out.append(m)
        }
        i &-= 1
    }
    out.reverse()
    return out
}; func mergeMessageUpdate(existing: ChatMessage, incoming: ChatMessage) -> ChatMessage {
    var merged = incoming
    if (incoming.botId ?? "").isEmpty, let old = existing.botId, !old.isEmpty { merged.botId = old }
    if (incoming.sessionId ?? "").isEmpty, let old = existing.sessionId, !old.isEmpty { merged.sessionId = old }
    if incoming.turn == nil, let old = existing.turn { merged.turn = old }
    if (incoming.from ?? "").isEmpty, let old = existing.from, !old.isEmpty { merged.from = old }
    if (incoming.to ?? "").isEmpty, let old = existing.to, !old.isEmpty { merged.to = old }
    if (incoming.text ?? "").isEmpty, let oldText = existing.text, !oldText.isEmpty { merged.text = oldText }
    if (incoming.media?.isEmpty ?? true), let old = existing.media, !old.isEmpty { merged.media = old }
    if incoming.stage == nil, let old = existing.stage { merged.stage = old }
    if incoming.card == nil, let old = existing.card { merged.card = old }
    if incoming.replyTo == nil, let old = existing.replyTo { merged.replyTo = old }
    if incoming.forwardedFrom == nil, let old = existing.forwardedFrom { merged.forwardedFrom = old }
    if incoming.modelFallback == nil, let old = existing.modelFallback { merged.modelFallback = old }
    if incoming.nextSteps == nil, let oldNext = existing.nextSteps { merged.nextSteps = oldNext }
    if (incoming.createdAt ?? "").isEmpty, let old = existing.createdAt, !old.isEmpty { merged.createdAt = old }
    if (incoming.tools?.isEmpty ?? true), let old = existing.tools, !old.isEmpty { merged.tools = old }
    if incoming.durationMs == nil, let old = existing.durationMs { merged.durationMs = old }
    if incoming.generationDurationMs == nil, let old = existing.generationDurationMs { merged.generationDurationMs = old }
    if incoming.costUsd == nil, let old = existing.costUsd { merged.costUsd = old }
    if incoming.outputTokens == nil, let old = existing.outputTokens { merged.outputTokens = old }
    if incoming.contextTokens == nil, let old = existing.contextTokens { merged.contextTokens = old }
    if incoming.cacheReadTokens == nil, let old = existing.cacheReadTokens { merged.cacheReadTokens = old }
    if incoming.cacheWriteTokens == nil, let old = existing.cacheWriteTokens { merged.cacheWriteTokens = old }
    if incoming.cacheHitRate == nil, let old = existing.cacheHitRate { merged.cacheHitRate = old }
    if (incoming.coldReason ?? "").isEmpty, let old = existing.coldReason, !old.isEmpty { merged.coldReason = old }
    if incoming.rotation == nil, let old = existing.rotation { merged.rotation = old }
    if incoming.steered == nil, let old = existing.steered { merged.steered = old }
    if (incoming.botReadAt ?? "").isEmpty, let oldRead = existing.botReadAt, !oldRead.isEmpty { merged.botReadAt = oldRead }
    if (incoming.originHost ?? "").isEmpty, let old = existing.originHost, !old.isEmpty { merged.originHost = old }
    if (incoming.clientMsgId ?? "").isEmpty, let old = existing.clientMsgId, !old.isEmpty { merged.clientMsgId = old }
    return merged
}
internal func insertMessageOrdered(_ list: inout [ChatMessage], _ msg: ChatMessage) {
    if let msgMs = fastEpochMs(msg.createdAt) {
        // Reverse scan from tail: newly arrived messages are nearly always newest,
        // turning O(N) forward scan into O(1) in the common case while placing out-of-order arrivals chronologically.
        var idx = list.count
        var insertAt: Int? = nil
        while idx > 0 {
            let prev = idx &- 1
            if let otherMs = fastEpochMs(list[prev].createdAt) {
                if otherMs > msgMs {
                    insertAt = prev
                } else {
                    break
                }
            }
            idx = prev
        }
        if let insertAt {
            list.insert(msg, at: insertAt)
            return
        }
    }
    list.append(msg)
}
@inline(__always)
private func fastTrimCacheASCIIWS(_ s: String) -> String {
    let utf8 = s.utf8
    guard !utf8.isEmpty else { return s }
    @inline(__always)
    func isASCIIWS(_ b: UInt8) -> Bool { b == 0x20 || (b >= 0x09 && b <= 0x0D) }
    var start = utf8.startIndex
    var end = utf8.endIndex
    let first = utf8[start]
    let last = utf8[utf8.index(before: end)]
    let firstIsWS = first < 0x80 ? isASCIIWS(first) : s.unicodeScalars[start].properties.isWhitespace
    let lastIsWS = last < 0x80 ? isASCIIWS(last) : s.unicodeScalars[s.unicodeScalars.index(before: end)].properties.isWhitespace
    if !firstIsWS && !lastIsWS { return s }
    while start < end {
        let b = utf8[start]
        if b < 0x80 {
            if isASCIIWS(b) { start = utf8.index(after: start) } else { break }
        } else {
            return s.trimmingCharacters(in: .whitespacesAndNewlines)
        }
    }
    while end > start {
        let prev = utf8.index(before: end)
        let b = utf8[prev]
        if b < 0x80 {
            if isASCIIWS(b) { end = prev } else { break }
        } else {
            return s.trimmingCharacters(in: .whitespacesAndNewlines)
        }
    }
    if start == end { return "" }
    return String(utf8[start..<end]) ?? ""
}
func deduplicateDurableMessagesByClientMsgId(_ messages: [ChatMessage]) -> [ChatMessage] {
    guard messages.count > 1 else { return messages }
    var seen: [String: Int] = [:]
    var hasDup = false
    for (idx, m) in messages.enumerated() {
        guard !isSyntheticLocalMessage(m),
              let rawIn = m.clientMsgId, !rawIn.isEmpty else { continue }
        let raw = fastTrimCacheASCIIWS(rawIn)
        guard !raw.isEmpty else { continue }
        if seen.isEmpty { seen.reserveCapacity(messages.count) }
        if seen[raw] != nil {
            hasDup = true
            break
        }
        seen[raw] = idx
    }
    guard hasDup else { return messages }
    var indexByCid: [String: Int] = [:]
    indexByCid.reserveCapacity(seen.count)
    var out: [ChatMessage] = []
    out.reserveCapacity(messages.count)
    for m in messages {
        if !isSyntheticLocalMessage(m),
           let rawIn = m.clientMsgId, !rawIn.isEmpty {
            let raw = fastTrimCacheASCIIWS(rawIn)
            if !raw.isEmpty {
                if let existingPos = indexByCid[raw] {
                    var canon = out[existingPos]
                    if (canon.botReadAt ?? "").isEmpty, let readAt = m.botReadAt, !readAt.isEmpty { canon.botReadAt = readAt }
                    if canon.steered != true, m.steered == true { canon.steered = true }
                    if canon.replyTo == nil, let rt = m.replyTo { canon.replyTo = rt }
                    if canon.modelFallback == nil, let fb = m.modelFallback { canon.modelFallback = fb }
                    out[existingPos] = canon
                    continue
                }
                indexByCid[raw] = out.count
            }
        }
        out.append(m)
    }
    return out
}
func mergeFetchedMessages(
    fetched: [ChatMessage],
    current: [ChatMessage],
    preFetchIds: Set<String>,
    updatedIds: Set<String> = [],
    protectedIds: Set<String> = [],
    protectedClientMsgIds: Set<String> = [],
    serverSupportsClientMsgIDEcho: Bool = false
) -> (messages: [ChatMessage], hasConcurrentDurableChange: Bool) {
    let dedupedFetched = deduplicateDurableMessagesByClientMsgId(fetched)
    guard !current.isEmpty else { return (dedupedFetched, false) }
    var fetchedIds = Set<String>(minimumCapacity: dedupedFetched.count)
    var fetchedClientMsgIds = Set<String>()
    var reservedClientIds = false
    for m in dedupedFetched {
        if !m.id.isEmpty { fetchedIds.insert(m.id) }
        if !isSyntheticLocalMessage(m), let rawCid = m.clientMsgId, !rawCid.isEmpty {
            let cid = fastTrimCacheASCIIWS(rawCid)
            if !cid.isEmpty {
                if !reservedClientIds {
                    fetchedClientMsgIds.reserveCapacity(dedupedFetched.count)
                    reservedClientIds = true
                }
                fetchedClientMsgIds.insert(cid)
            }
        }
    }
    var currentUpdatedById: [String: ChatMessage] = [:]
    if !updatedIds.isEmpty {
        currentUpdatedById.reserveCapacity(updatedIds.count)
        for m in current where updatedIds.contains(m.id) { currentUpdatedById[m.id] = m }
    }
    var hasConcurrentDurableChange = false
    var result: [ChatMessage]
    if !currentUpdatedById.isEmpty {
        result = dedupedFetched.map { m in
            if let newer = currentUpdatedById[m.id] {
                if newer != m { hasConcurrentDurableChange = true }
                return newer
            }
            return m
        }
    } else {
        result = dedupedFetched
    }
    let fallbackMatchedCurrent: Set<Int> = serverSupportsClientMsgIDEcho
        ? []
        : MessageOutboxLogic.findFallbackMatchedLocalIndices(
            candidates: current,
            againstServerMessages: result,
            preExistingServerIds: preFetchIds
        )
    for (idx, m) in current.enumerated() {
        guard !m.id.isEmpty, !fetchedIds.contains(m.id) else { continue }
        let isSynthetic = isSyntheticLocalMessage(m)
        let cid = MessageOutboxLogic.normalizedClientMsgId(of: m) ?? ""
        if !cid.isEmpty && fetchedClientMsgIds.contains(cid) {
            continue
        }
        if isSynthetic && fallbackMatchedCurrent.contains(idx) {
            continue
        }
        let isProtected = protectedIds.contains(m.id) || (!cid.isEmpty && protectedClientMsgIds.contains(cid))
        if !preFetchIds.contains(m.id) || isSynthetic || isProtected {
            insertMessageOrdered(&result, m)
            if !isSynthetic {
                hasConcurrentDurableChange = true
                if !cid.isEmpty { fetchedClientMsgIds.insert(cid) }
            }
        }
    }
    return (result, hasConcurrentDurableChange)
}
struct BootstrapMessageFetchSnapshot: Equatable, Sendable {
    let botId: String
    let preFetchIds: Set<String>
    let fetchStartUpdateSeq: Int

    init(botId: String, messages: [ChatMessage], updateSeq: Int) {
        self.botId = botId
        var ids = Set<String>()
        ids.reserveCapacity(messages.count)
        for m in messages where !m.id.isEmpty { ids.insert(m.id) }
        self.preFetchIds = ids
        self.fetchStartUpdateSeq = updateSeq
    }

    init(botId: String, preFetchIds: Set<String>, fetchStartUpdateSeq: Int) {
        self.botId = botId
        self.preFetchIds = preFetchIds
        self.fetchStartUpdateSeq = fetchStartUpdateSeq
    }
}
struct BootstrapActiveMessagesMergeResult: Equatable {
    let messages: [ChatMessage]
    let effectiveEtag: String
    let hasConcurrentDurableChange: Bool
}
func hasConcurrentDurableChangesSinceBootstrapStart(
    current: [ChatMessage],
    preFetchIds: Set<String>,
    updatedIds: Set<String> = []
) -> Bool {
    if !updatedIds.isEmpty { return true }
    for m in current {
        guard !m.id.isEmpty, !isSyntheticLocalMessage(m) else { continue }
        if !preFetchIds.contains(m.id) { return true }
    }
    return false
}
func resolveBootstrapActiveMessagesMerge(
    fetched: [ChatMessage],
    isDelta: Bool,
    etag: String,
    current: [ChatMessage],
    preFetchIds: Set<String>,
    updatedIds: Set<String> = [],
    protectedIds: Set<String> = [],
    protectedClientMsgIds: Set<String> = [],
    serverSupportsClientMsgIDEcho: Bool = false,
    combineDelta: ([ChatMessage], [ChatMessage]) -> [ChatMessage]
) -> BootstrapActiveMessagesMergeResult {
    let base = isDelta ? combineDelta(current, fetched) : fetched
    let (merged, mergedHasConcurrent) = mergeFetchedMessages(
        fetched: base,
        current: current,
        preFetchIds: preFetchIds,
        updatedIds: updatedIds,
        protectedIds: protectedIds,
        protectedClientMsgIds: protectedClientMsgIds,
        serverSupportsClientMsgIDEcho: serverSupportsClientMsgIDEcho
    )
    var hasConcurrent = mergedHasConcurrent
    if isDelta && !hasConcurrent && !current.isEmpty {
        var deltaIds = Set<String>(minimumCapacity: fetched.count)
        for m in fetched where !m.id.isEmpty { deltaIds.insert(m.id) }
        for m in current {
            guard !m.id.isEmpty, !isSyntheticLocalMessage(m) else { continue }
            if !preFetchIds.contains(m.id) && !deltaIds.contains(m.id) {
                hasConcurrent = true
                break
            }
        }
    }
    return BootstrapActiveMessagesMergeResult(
        messages: merged,
        effectiveEtag: hasConcurrent ? "" : etag,
        hasConcurrentDurableChange: hasConcurrent
    )
}
func mergeCachedWithInMemory(cached: [ChatMessage], inMemory: [ChatMessage]) -> (messages: [ChatMessage], dirty: Bool) {
    if inMemory.isEmpty { return (cached, false) }
    if cached.isEmpty { let dirty = inMemory.contains { !isSyntheticLocalMessage($0) }; return (inMemory, dirty) }
    var liveById: [String: ChatMessage] = [:]
    liveById.reserveCapacity(inMemory.count)
    for m in inMemory where !m.id.isEmpty { liveById[m.id] = m }
    var cachedClientMsgIds = Set<String>()
    var reservedCachedClientIds = false
    var dirty = false
    var seen = Set<String>(minimumCapacity: cached.count + inMemory.count)
    var out: [ChatMessage] = []
    out.reserveCapacity(cached.count + inMemory.count)
    for m in cached {
        if !m.id.isEmpty { seen.insert(m.id) }
        if !isSyntheticLocalMessage(m), let cid = m.clientMsgId, !cid.isEmpty {
            if !reservedCachedClientIds {
                cachedClientMsgIds.reserveCapacity(cached.count)
                reservedCachedClientIds = true
            }
            cachedClientMsgIds.insert(cid)
        }
        if let live = liveById[m.id] {
            let merged = mergeMessageUpdate(existing: m, incoming: live)
            if merged != m && !isSyntheticLocalMessage(merged) { dirty = true }
            out.append(merged)
        } else {
            out.append(m)
        }
    }
    let fallbackMatchedInMemory = MessageOutboxLogic.findFallbackMatchedLocalIndices(
        candidates: inMemory,
        againstServerMessages: cached
    )
    for (idx, m) in inMemory.enumerated() {
        guard !m.id.isEmpty, !seen.contains(m.id) else { continue }
        let isSynthetic = isSyntheticLocalMessage(m)
        if isSynthetic {
            if let cid = MessageOutboxLogic.normalizedClientMsgId(of: m), !cid.isEmpty, cachedClientMsgIds.contains(cid) {
                continue
            }
            if fallbackMatchedInMemory.contains(idx) {
                continue
            }
        }
        seen.insert(m.id)
        insertMessageOrdered(&out, m)
        if !isSynthetic { dirty = true }
    }
    return (out, dirty)
}
func resolveMessageDeltaAfterId(etag: String, isHydrated: Bool, hasSyncGap: Bool, messages: [ChatMessage]) -> String {
    guard !etag.isEmpty, isHydrated, !hasSyncGap else { return "" }
    return messages.last { !$0.id.isEmpty && !isSyntheticLocalMessage($0) }?.id ?? ""
}
private let hexLowerDigits: [UInt8] = [0x30, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37, 0x38, 0x39, 0x61, 0x62, 0x63, 0x64, 0x65, 0x66]
func resolveManagedCacheScope(serverInfo: ServerInfo?, baseURL: String, isRemote: Bool) -> String { let hostId = (serverInfo?.hostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !hostId.isEmpty { return "managed:\(hostId)" }; let clean = baseURL.trimmingCharacters(in: .whitespacesAndNewlines); return isRemote ? "managed:remote:\(clean)" : "managed:local:\(clean)" }
func sha256Hex(_ data: Data) -> String {
    let digest = SHA256.hash(data: data)
    var out = [UInt8](repeating: 0, count: 64)
    var i = 0
    for byte in digest {
        out[i] = hexLowerDigits[Int(byte >> 4)]
        out[i &+ 1] = hexLowerDigits[Int(byte & 0x0F)]
        i &+= 2
    }
    return String(decoding: out, as: UTF8.self)
}
private let sha256StringCacheLock = NSLock()
private var sha256StringCache: [String: String] = [:]
private let sha256StringCacheLimit = 1024
func sha256Hex(_ input: String) -> String {
    sha256StringCacheLock.lock()
    if let hit = sha256StringCache[input] {
        sha256StringCacheLock.unlock()
        return hit
    }
    sha256StringCacheLock.unlock()
    let computed: String = input.utf8.withContiguousStorageIfAvailable { buf -> String in
        let digest = SHA256.hash(data: UnsafeRawBufferPointer(buf))
        var out = [UInt8](repeating: 0, count: 64)
        var i = 0
        for byte in digest {
            out[i] = hexLowerDigits[Int(byte >> 4)]
            out[i &+ 1] = hexLowerDigits[Int(byte & 0x0F)]
            i &+= 2
        }
        return String(decoding: out, as: UTF8.self)
    } ?? sha256Hex(Data(input.utf8))
    sha256StringCacheLock.lock()
    if sha256StringCache.count >= sha256StringCacheLimit {
        sha256StringCache.removeAll(keepingCapacity: true)
    }
    sha256StringCache[input] = computed
    sha256StringCacheLock.unlock()
    return computed
}
private let maxCachedChatScopes = 24
private let maxInMemoryCacheFingerprints = 256
private let maxInMemoryReadCacheEntries = 256
private struct CachedBotReadEntry {
    let size: Int
    let mtime: Date
    let entry: CachedBotHistory
}
private final class BotReadCacheBox: @unchecked Sendable {
    private let lock = NSLock()
    private var entries: [String: CachedBotReadEntry] = [:]
    func get(key: String, size: Int, mtime: Date) -> CachedBotHistory? {
        lock.lock()
        defer { lock.unlock() }
        guard let hit = entries[key], hit.size == size, hit.mtime == mtime else { return nil }
        return hit.entry
    }
    func set(key: String, size: Int, mtime: Date, entry: CachedBotHistory) {
        lock.lock()
        defer { lock.unlock() }
        if entries.count >= maxInMemoryReadCacheEntries && entries[key] == nil,
           let victim = entries.keys.first {
            entries.removeValue(forKey: victim)
        }
        entries[key] = CachedBotReadEntry(size: size, mtime: mtime, entry: entry)
    }
    func remove(key: String) {
        lock.lock()
        defer { lock.unlock() }
        entries.removeValue(forKey: key)
    }
    func removePrefix(_ prefix: String) {
        lock.lock()
        defer { lock.unlock() }
        for key in Array(entries.keys) where key.hasPrefix(prefix) {
            entries.removeValue(forKey: key)
        }
    }
    func pruneScope(_ scope: String, validBotIds: Set<String>) {
        let prefix = "\(scope)::"
        lock.lock()
        defer { lock.unlock() }
        for key in Array(entries.keys) where key.hasPrefix(prefix) {
            let bid = String(key.dropFirst(prefix.count))
            if !validBotIds.contains(bid) { entries.removeValue(forKey: key) }
        }
    }
    func removeAll() {
        lock.lock()
        defer { lock.unlock() }
        entries.removeAll(keepingCapacity: false)
    }
}
actor ChatHistoryCache {
    private struct BotWriteFingerprint: Equatable {
        let etag: String
        let messages: [ChatMessage]
        static func == (lhs: BotWriteFingerprint, rhs: BotWriteFingerprint) -> Bool {
            guard lhs.etag == rhs.etag, lhs.messages.count == rhs.messages.count else { return false }
            // Tail-first comparison: newest messages mutate most frequently, rejecting changed writes in O(1).
            var i = lhs.messages.count &- 1
            while i >= 0 {
                if lhs.messages[i] != rhs.messages[i] { return false }
                i &-= 1
            }
            return true
        }
    }
    private struct SnapshotWriteFingerprint: Equatable {
        let bots: [BotStatus]
        let last: [String: ChatMessage]
    }
    private let baseDirectory: URL
    private let encoder: JSONEncoder
    private let decoder: JSONDecoder
    private var lastWrittenBot: [String: BotWriteFingerprint] = [:]
    private var lastWrittenSnapshot: [String: SnapshotWriteFingerprint] = [:]
    private nonisolated let readCache = BotReadCacheBox()
    private var knownScopes: Set<String> = []
    private var scopeHashCache: [String: String] = [:]
    private var botIdHashCache: [String: String] = [:]
    init(baseDirectory: URL? = nil) {
        if let baseDirectory {
            self.baseDirectory = baseDirectory
        } else {
            let caches = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first ?? FileManager.default.temporaryDirectory
            self.baseDirectory = caches.appendingPathComponent("PebbleChatCache", isDirectory: true)
        }
        self.encoder = JSONEncoder()
        self.decoder = JSONDecoder()
    }
    private nonisolated func botCacheKey(scope: String, botId: String) -> String { "\(scope)::\(botId)" }
    func clearInMemoryFingerprints() {
        lastWrittenBot.removeAll(keepingCapacity: false)
        lastWrittenSnapshot.removeAll(keepingCapacity: false)
        readCache.removeAll()
        scopeHashCache.removeAll(keepingCapacity: false)
        botIdHashCache.removeAll(keepingCapacity: false)
    }
    private func recordBotFingerprint(_ fp: BotWriteFingerprint, forKey key: String) {
        if lastWrittenBot.count >= maxInMemoryCacheFingerprints && lastWrittenBot[key] == nil,
           let victim = lastWrittenBot.keys.first {
            lastWrittenBot.removeValue(forKey: victim)
        }
        lastWrittenBot[key] = fp
    }
    private func cachedScopeHash(_ scope: String) -> String {
        if let hit = scopeHashCache[scope] { return hit }
        let h = sha256Hex(scope)
        if scopeHashCache.count >= 64 { scopeHashCache.removeAll(keepingCapacity: true) }
        scopeHashCache[scope] = h
        return h
    }
    private func cachedBotIdHash(_ botId: String) -> String {
        if let hit = botIdHashCache[botId] { return hit }
        let h = sha256Hex(botId)
        if botIdHashCache.count >= 512 { botIdHashCache.removeAll(keepingCapacity: true) }
        botIdHashCache[botId] = h
        return h
    }
    private func scopeDir(for scope: String) -> URL { baseDirectory.appendingPathComponent(cachedScopeHash(scope), isDirectory: true) }
    private nonisolated func snapshotURL(scope: String) -> URL { baseDirectory.appendingPathComponent(sha256Hex(scope), isDirectory: true).appendingPathComponent(botSnapshotFileName, isDirectory: false) }
    private func fileURL(scope: String, botId: String) -> URL { scopeDir(for: scope).appendingPathComponent("\(cachedBotIdHash(botId)).json", isDirectory: false) }
    private nonisolated func botFileURLSync(scope: String, botId: String) -> URL {
        baseDirectory.appendingPathComponent(sha256Hex(scope), isDirectory: true).appendingPathComponent("\(sha256Hex(botId)).json", isDirectory: false)
    }
    nonisolated func readBotSync(scope: String, botId: String) -> CachedBotHistory? {
        guard !scope.isEmpty, !botId.isEmpty else { return nil }
        return Self.readBotFile(url: botFileURLSync(scope: scope, botId: botId), scope: scope, botId: botId, readCache: readCache)
    }
    nonisolated func readBotSnapshotSync(scope: String) -> CachedBotSnapshot? {
        guard !scope.isEmpty else { return nil }
        let url = snapshotURL(scope: scope)
        guard let attrs = try? FileManager.default.attributesOfItem(atPath: url.path) else { return nil }
        do {
            if let size = attrs[.size] as? Int, size > maxCachedChatFileBytes { try? FileManager.default.removeItem(at: url); return nil }
            let data = try Data(contentsOf: url)
            let snap = try SharedJSONCodec.decode(CachedBotSnapshot.self, from: data)
            guard snap.version == 1, snap.scope == scope else { try? FileManager.default.removeItem(at: url); return nil }
            return snap
        } catch {
            try? FileManager.default.removeItem(at: url)
            return nil
        }
    }
    func writeBotSnapshot(scope: String, bots: [BotStatus], last: [String: ChatMessage]) {
        guard !scope.isEmpty else { return }
        let validIds = Set(bots.map(\.id))
        var cleanLast: [String: ChatMessage] = [:]
        cleanLast.reserveCapacity(last.count)
        for (k, v) in last where validIds.contains(k) && !isSyntheticLocalMessage(v) { cleanLast[k] = v }
        let cleanBots = sanitizeCachedBots(bots)
        let fp = SnapshotWriteFingerprint(bots: cleanBots, last: cleanLast)
        if lastWrittenSnapshot[scope] == fp { return }
        let dir = scopeDir(for: scope)
        let url = dir.appendingPathComponent(botSnapshotFileName, isDirectory: false)
        let snap = CachedBotSnapshot(version: 1, scope: scope, updatedAt: Date().timeIntervalSince1970, bots: cleanBots, last: cleanLast)
        do {
            try ensureDirectory(dir)
            let data = try encoder.encode(snap)
            #if os(iOS)
            try data.write(to: url, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
            #else
            try data.write(to: url, options: [.atomic])
            try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
            #endif
            lastWrittenSnapshot[scope] = fp
            if knownScopes.insert(scope).inserted {
                enforceScopeCap(keepingDirName: dir.lastPathComponent)
            }
        } catch {}
    }
    private func ensureDirectory(_ url: URL) throws { try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700]) }
    private nonisolated static func readBotFile(url: URL, scope: String, botId: String, decoder: JSONDecoder? = nil, readCache: BotReadCacheBox? = nil) -> CachedBotHistory? {
        let key = "\(scope)::\(botId)"
        guard let attrs = try? FileManager.default.attributesOfItem(atPath: url.path) else {
            readCache?.remove(key: key)
            return nil
        }
        let size = (attrs[.size] as? Int) ?? -1
        let mtime = (attrs[.modificationDate] as? Date) ?? .distantPast
        do {
            if size > maxCachedChatFileBytes {
                try? FileManager.default.removeItem(at: url)
                readCache?.remove(key: key)
                return nil
            }
            if let readCache, size >= 0, let cached = readCache.get(key: key, size: size, mtime: mtime) {
                return cached
            }
            let data = try Data(contentsOf: url)
            let entry: CachedBotHistory
            if let decoder {
                entry = try decoder.decode(CachedBotHistory.self, from: data)
            } else {
                entry = try SharedJSONCodec.decode(CachedBotHistory.self, from: data)
            }
            guard entry.version == 1, entry.scope == scope, entry.botId == botId else {
                try? FileManager.default.removeItem(at: url)
                readCache?.remove(key: key)
                return nil
            }
            if let readCache, size >= 0 {
                readCache.set(key: key, size: size, mtime: mtime, entry: entry)
            }
            return entry
        } catch {
            try? FileManager.default.removeItem(at: url)
            readCache?.remove(key: key)
            return nil
        }
    }
    func readBot(scope: String, botId: String) -> CachedBotHistory? {
        guard !scope.isEmpty, !botId.isEmpty else { return nil }
        let key = botCacheKey(scope: scope, botId: botId)
        guard let entry = Self.readBotFile(url: fileURL(scope: scope, botId: botId), scope: scope, botId: botId, decoder: decoder, readCache: readCache) else {
            lastWrittenBot.removeValue(forKey: key)
            return nil
        }
        knownScopes.insert(scope)
        recordBotFingerprint(BotWriteFingerprint(etag: entry.etag, messages: entry.messages), forKey: key)
        return entry
    }
    func readScope(_ scope: String, botIds: [String]) async -> [String: CachedBotHistory] {
        guard !scope.isEmpty, !botIds.isEmpty else { return [:] }
        if botIds.count == 1 {
            let bid = botIds[0]
            if let entry = readBot(scope: scope, botId: bid) { return [bid: entry] }
            return [:]
        }
        let targets: [(botId: String, url: URL)] = botIds.compactMap { bid in
            guard !bid.isEmpty else { return nil }
            return (bid, fileURL(scope: scope, botId: bid))
        }
        guard !targets.isEmpty else { return [:] }
        let results = await withTaskGroup(of: (String, CachedBotHistory?).self, returning: [(String, CachedBotHistory?)].self) { group in
            for target in targets {
                group.addTask {
                    (target.botId, Self.readBotFile(url: target.url, scope: scope, botId: target.botId, readCache: self.readCache))
                }
            }
            var pairs: [(String, CachedBotHistory?)] = []
            pairs.reserveCapacity(targets.count)
            for await pair in group { pairs.append(pair) }
            return pairs
        }
        var out: [String: CachedBotHistory] = [:]
        out.reserveCapacity(results.count)
        for (bid, entry) in results {
            let key = botCacheKey(scope: scope, botId: bid)
            if let entry {
                knownScopes.insert(scope)
                recordBotFingerprint(BotWriteFingerprint(etag: entry.etag, messages: entry.messages), forKey: key)
                out[bid] = entry
            } else {
                lastWrittenBot.removeValue(forKey: key)
            }
        }
        return out
    }
    func writeBot(scope: String, botId: String, messages: [ChatMessage], etag: String) {
        guard !scope.isEmpty, !botId.isEmpty else { return }
        let prepared = prepareMessagesForCache(messages)
        let key = botCacheKey(scope: scope, botId: botId)
        let fp = BotWriteFingerprint(etag: etag, messages: prepared)
        if lastWrittenBot[key] == fp { return }
        let dir = scopeDir(for: scope)
        let url = fileURL(scope: scope, botId: botId)
        let entry = CachedBotHistory(version: 1, scope: scope, botId: botId, etag: etag, updatedAt: Date().timeIntervalSince1970, messages: prepared)
        do {
            try ensureDirectory(dir)
            let data = try encoder.encode(entry)
            #if os(iOS)
            try data.write(to: url, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
            #else
            try data.write(to: url, options: [.atomic])
            try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
            #endif
            recordBotFingerprint(fp, forKey: key)
            if let attrs = try? FileManager.default.attributesOfItem(atPath: url.path),
               let size = attrs[.size] as? Int,
               let mtime = attrs[.modificationDate] as? Date {
                readCache.set(key: key, size: size, mtime: mtime, entry: entry)
            } else {
                readCache.remove(key: key)
            }
            if knownScopes.insert(scope).inserted {
                enforceScopeCap(keepingDirName: dir.lastPathComponent)
            }
        } catch {}
    }
    func deleteBot(scope: String, botId: String) {
        guard !scope.isEmpty, !botId.isEmpty else { return }
        let key = botCacheKey(scope: scope, botId: botId)
        lastWrittenBot.removeValue(forKey: key)
        readCache.remove(key: key)
        let url = fileURL(scope: scope, botId: botId)
        try? FileManager.default.removeItem(at: url)
    }
    func pruneScope(_ scope: String, validBotIds: Set<String>) {
        guard !scope.isEmpty else { return }
        let prefix = "\(scope)::"
        for key in Array(lastWrittenBot.keys) where key.hasPrefix(prefix) {
            let bid = String(key.dropFirst(prefix.count))
            if !validBotIds.contains(bid) { lastWrittenBot.removeValue(forKey: key) }
        }
        readCache.pruneScope(scope, validBotIds: validBotIds)
        let dir = scopeDir(for: scope)
        guard let files = try? FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil) else { return }
        var validNames = Set(validBotIds.map { "\(cachedBotIdHash($0)).json" })
        validNames.insert(botSnapshotFileName)
        for file in files { if !validNames.contains(file.lastPathComponent) { try? FileManager.default.removeItem(at: file) } }
    }
    func removeScope(_ scope: String) {
        guard !scope.isEmpty else { return }
        let prefix = "\(scope)::"
        for key in Array(lastWrittenBot.keys) where key.hasPrefix(prefix) {
            lastWrittenBot.removeValue(forKey: key)
        }
        readCache.removePrefix(prefix)
        lastWrittenSnapshot.removeValue(forKey: scope)
        knownScopes.remove(scope)
        let dir = scopeDir(for: scope)
        try? FileManager.default.removeItem(at: dir)
    }
    private func enforceScopeCap(keepingDirName: String) {
        guard let entries = try? FileManager.default.contentsOfDirectory(at: baseDirectory, includingPropertiesForKeys: [.isDirectoryKey, .contentModificationDateKey], options: [.skipsHiddenFiles]) else { return }
        let dirs = entries.filter { (try? $0.resourceValues(forKeys: [.isDirectoryKey]).isDirectory) == true }
        guard dirs.count > maxCachedChatScopes else { return }
        let sorted = dirs.sorted { lhs, rhs in
            let lDate = (try? lhs.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate) ?? .distantPast
            let rDate = (try? rhs.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate) ?? .distantPast
            return lDate < rDate
        }
        var remaining = dirs.count
        for dir in sorted where remaining > maxCachedChatScopes {
            if dir.lastPathComponent == keepingDirName { continue }
            try? FileManager.default.removeItem(at: dir)
            remaining -= 1
        }
    }
}
