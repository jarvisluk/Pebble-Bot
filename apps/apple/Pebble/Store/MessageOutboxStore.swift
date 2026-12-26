import Foundation

struct OutboxAttachmentRef: Codable, Equatable, Hashable, Sendable {
    var mediaId: String
    var filename: String
    var mimeType: String
    var isImage: Bool
    var size: Int64?
    var localFileName: String?
}

struct OutboxEntry: Codable, Identifiable, Equatable, Hashable, Sendable {
    var clientMsgId: String
    var scope: String
    var targetKind: String
    var targetId: String
    var botId: String
    var text: String
    var mediaIds: [String]
    var media: [MessageMedia]
    var attachments: [OutboxAttachmentRef]
    var mode: String?
    var replyTo: MessageReplyTo?
    var status: MessageSendStatus
    var error: String?
    var createdAt: String

    var id: String { Self.localMessageId(for: clientMsgId) }

    static func localMessageId(for clientMsgId: String) -> String {
        "local_\(clientMsgId)"
    }

    func toChatMessage() -> ChatMessage {
        ChatMessage(
            id: id,
            botId: botId,
            sessionId: nil,
            turn: nil,
            role: "user",
            from: nil,
            to: nil,
            text: text,
            media: media.isEmpty ? nil : media,
            stage: nil,
            replyTo: replyTo,
            createdAt: createdAt,
            tools: nil,
            durationMs: nil,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil,
            steered: mode == "steer" ? true : nil,
            clientMsgId: clientMsgId,
            sendStatus: status,
            sendError: error
        )
    }
}

private struct PersistedOutboxFile: Codable, Equatable {
    var version: Int = 1
    var scope: String
    var targetKind: String
    var targetId: String
    var updatedAt: TimeInterval
    var entries: [OutboxEntry]
}

enum OutboxSendAttemptResult<Response> {
    case succeeded(entry: OutboxEntry, response: Response)
    case failed(entry: OutboxEntry, error: Error)
}

enum MessageOutboxLogic {
    static let maxEntriesPerTarget = 50

    static func makeClientMsgId() -> String {
        "cmsg_\(UUID().uuidString.lowercased())"
    }

    static func extractTaskEventClientMsgId(_ ev: BotTaskEvent) -> String? {
        guard case let .object(dict) = ev.payload,
              let raw = dict["clientMsgId"]?.stringValue else { return nil }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    static func extractMediaId(fromPath path: String) -> String? {
        let trimmed = path.trimmingCharacters(in: .whitespacesAndNewlines)
        let prefix = "/api/media/"
        guard let range = trimmed.range(of: prefix) else { return nil }
        let tail = trimmed[range.upperBound...]
        let idPart = tail.split(separator: "?", maxSplits: 1, omittingEmptySubsequences: false).first
            .map(String.init) ?? ""
        let decoded = idPart.removingPercentEncoding ?? idPart
        let clean = decoded.trimmingCharacters(in: .whitespacesAndNewlines)
        return clean.isEmpty ? nil : clean
    }

    static func reconcileBotMessages(
        messages: [ChatMessage],
        outbox: [OutboxEntry],
        queuedClientMsgIds: Set<String> = []
    ) -> (messages: [ChatMessage], remainingOutbox: [OutboxEntry], reconciledClientMsgIds: Set<String>) {
        var confirmedClientMsgIds = queuedClientMsgIds
        for m in messages where !m.isLocalOutboxPlaceholder {
            if let cid = m.clientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines), !cid.isEmpty {
                confirmedClientMsgIds.insert(cid)
            }
        }

        var reconciled = Set<String>()
        var remainingOutbox: [OutboxEntry] = []
        remainingOutbox.reserveCapacity(outbox.count)
        for entry in outbox {
            if confirmedClientMsgIds.contains(entry.clientMsgId) {
                reconciled.insert(entry.clientMsgId)
            } else {
                remainingOutbox.append(entry)
            }
        }

        var result: [ChatMessage] = []
        result.reserveCapacity(messages.count + remainingOutbox.count)
        var existingLocalClientIds = Set<String>()
        var outboxByClientId: [String: OutboxEntry] = [:]
        for entry in remainingOutbox { outboxByClientId[entry.clientMsgId] = entry }

        for m in messages {
            if m.isLocalOutboxPlaceholder,
               let cid = m.clientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines),
               !cid.isEmpty {
                if confirmedClientMsgIds.contains(cid) {
                    reconciled.insert(cid)
                    continue
                }
                if let entry = outboxByClientId[cid] {
                    existingLocalClientIds.insert(cid)
                    result.append(entry.toChatMessage())
                    continue
                }
            }
            result.append(m)
        }

        for entry in remainingOutbox where !existingLocalClientIds.contains(entry.clientMsgId) {
            insertMessageOrdered(&result, entry.toChatMessage())
        }

        return (result, remainingOutbox, reconciled)
    }

    static func reconcileTaskOutbox(
        outbox: [OutboxEntry],
        events: [BotTaskEvent],
        queuedClientMsgIds: Set<String> = []
    ) -> (remainingOutbox: [OutboxEntry], reconciledClientMsgIds: Set<String>) {
        guard !outbox.isEmpty else { return ([], []) }
        var confirmed = queuedClientMsgIds
        for ev in events {
            if let cid = extractTaskEventClientMsgId(ev) {
                confirmed.insert(cid)
            }
        }
        guard !confirmed.isEmpty else { return (outbox, []) }
        var remaining: [OutboxEntry] = []
        var reconciled = Set<String>()
        remaining.reserveCapacity(outbox.count)
        for entry in outbox {
            if confirmed.contains(entry.clientMsgId) {
                reconciled.insert(entry.clientMsgId)
            } else {
                remaining.append(entry)
            }
        }
        return (remaining, reconciled)
    }

    static func resolveExpiredMediaIds(error: HubError, entry: OutboxEntry) -> [String] {
        guard error.isAttachmentExpired else { return [] }
        if let missing = error.missingMediaIds?.filter({ !$0.isEmpty }), !missing.isEmpty {
            return missing
        }
        return entry.mediaIds.filter { !$0.isEmpty }
    }

    static func applyReuploadedAttachments(
        to entry: OutboxEntry,
        replacements: [String: MessageMedia]
    ) -> OutboxEntry {
        guard !replacements.isEmpty else { return entry }
        var updated = entry
        updated.mediaIds = entry.mediaIds.map { oldId in
            replacements[oldId]?.id ?? oldId
        }
        updated.media = entry.media.map { item in
            replacements[item.id] ?? item
        }
        updated.attachments = entry.attachments.map { ref in
            guard let newMedia = replacements[ref.mediaId] else { return ref }
            var copy = ref
            copy.mediaId = newMedia.id
            if let sz = newMedia.size { copy.size = sz }
            return copy
        }
        return updated
    }

    @MainActor
    static func executeSendWithAttachmentRecovery<Response>(
        entry: OutboxEntry,
        send: (OutboxEntry) async throws -> Response,
        loadAttachmentData: (OutboxAttachmentRef) -> Data?,
        uploadAttachment: (_ botId: String, _ data: Data, _ filename: String, _ mimeType: String) async throws -> InboundAttachmentResponse,
        onAttachmentsRefreshed: ((OutboxEntry) -> Void)? = nil
    ) async -> OutboxSendAttemptResult<Response> {
        var current = entry
        var hasRecoveredExpired = false
        while true {
            do {
                let response = try await send(current)
                return .succeeded(entry: current, response: response)
            } catch {
                if !hasRecoveredExpired,
                   let hubErr = error as? HubError,
                   hubErr.isAttachmentExpired {
                    let missingIds = resolveExpiredMediaIds(error: hubErr, entry: current)
                    let missingSet = Set(missingIds)
                    let refsToUpload = current.attachments.filter { missingSet.contains($0.mediaId) }
                    if !missingSet.isEmpty && refsToUpload.count == missingSet.count {
                        hasRecoveredExpired = true
                        var replacements: [String: MessageMedia] = [:]
                        var reuploadErr: Error? = nil
                        for ref in refsToUpload {
                            guard let data = loadAttachmentData(ref) else {
                                reuploadErr = hubErr
                                break
                            }
                            do {
                                let res = try await uploadAttachment(current.botId, data, ref.filename, ref.mimeType)
                                replacements[ref.mediaId] = res.media
                            } catch {
                                reuploadErr = error
                                break
                            }
                        }
                        if let reuploadErr {
                            return .failed(entry: current, error: reuploadErr)
                        }
                        current = applyReuploadedAttachments(to: current, replacements: replacements)
                        onAttachmentsRefreshed?(current)
                        continue
                    }
                }
                return .failed(entry: current, error: error)
            }
        }
    }
}

final class MessageOutboxStore: @unchecked Sendable {
    static let failedAttachmentsFolderName = "pebble-failed-attachments"
    private static let maxOutboxFileBytes = 5 * 1024 * 1024

    private let baseDirectory: URL
    let attachmentsDirectory: URL
    private let lock = NSLock()
    private var coldLoadedKeys: Set<String> = []
    private let encoder = JSONEncoder()
    private let decoder = JSONDecoder()

    init(baseDirectory: URL? = nil, attachmentsDirectory: URL? = nil) {
        let fm = FileManager.default
        if let baseDirectory {
            self.baseDirectory = baseDirectory
        } else {
            let support = fm.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
                ?? fm.urls(for: .cachesDirectory, in: .userDomainMask).first
                ?? fm.temporaryDirectory
            self.baseDirectory = support.appendingPathComponent("PebbleOutbox", isDirectory: true)
        }
        if let attachmentsDirectory {
            self.attachmentsDirectory = attachmentsDirectory
        } else {
            let caches = fm.urls(for: .cachesDirectory, in: .userDomainMask).first ?? fm.temporaryDirectory
            self.attachmentsDirectory = caches.appendingPathComponent(Self.failedAttachmentsFolderName, isDirectory: true)
        }
    }

    private func compositeKey(scope: String, targetKind: String, targetId: String) -> String {
        "\(scope)::\(targetKind)::\(targetId)"
    }

    private func scopeDir(for scope: String) -> URL {
        baseDirectory.appendingPathComponent(sha256Hex(scope), isDirectory: true)
    }

    private func fileURL(scope: String, targetKind: String, targetId: String) -> URL {
        scopeDir(for: scope).appendingPathComponent("\(targetKind)_\(sha256Hex(targetId)).json", isDirectory: false)
    }

    private func ensureDirectory(_ dir: URL) throws {
        try FileManager.default.createDirectory(
            at: dir,
            withIntermediateDirectories: true,
            attributes: [.posixPermissions: 0o700]
        )
    }

    private func writeProtected(_ data: Data, to url: URL) throws {
        #if os(iOS)
        try data.write(to: url, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
        #else
        try data.write(to: url, options: [.atomic])
        try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
        #endif
    }

    private func loadRawUnlocked(scope: String, targetKind: String, targetId: String) -> [OutboxEntry] {
        guard !scope.isEmpty, !targetKind.isEmpty, !targetId.isEmpty else { return [] }
        let url = fileURL(scope: scope, targetKind: targetKind, targetId: targetId)
        guard let attrs = try? FileManager.default.attributesOfItem(atPath: url.path) else { return [] }
        if let size = attrs[.size] as? Int, size > Self.maxOutboxFileBytes {
            try? FileManager.default.removeItem(at: url)
            return []
        }
        do {
            let data = try Data(contentsOf: url)
            let parsed = try decoder.decode(PersistedOutboxFile.self, from: data)
            guard parsed.version == 1,
                  parsed.scope == scope,
                  parsed.targetKind == targetKind,
                  parsed.targetId == targetId else {
                try? FileManager.default.removeItem(at: url)
                return []
            }
            return parsed.entries
        } catch {
            try? FileManager.default.removeItem(at: url)
            return []
        }
    }

    private func writeRawUnlocked(entries: [OutboxEntry], scope: String, targetKind: String, targetId: String) {
        guard !scope.isEmpty, !targetKind.isEmpty, !targetId.isEmpty else { return }
        let dir = scopeDir(for: scope)
        let url = fileURL(scope: scope, targetKind: targetKind, targetId: targetId)
        if entries.isEmpty {
            try? FileManager.default.removeItem(at: url)
            return
        }
        let capped = entries.count > MessageOutboxLogic.maxEntriesPerTarget
            ? Array(entries.suffix(MessageOutboxLogic.maxEntriesPerTarget))
            : entries
        let payload = PersistedOutboxFile(
            version: 1,
            scope: scope,
            targetKind: targetKind,
            targetId: targetId,
            updatedAt: Date().timeIntervalSince1970,
            entries: capped
        )
        do {
            try ensureDirectory(dir)
            let data = try encoder.encode(payload)
            try writeProtected(data, to: url)
        } catch {}
    }

    /// Loads entries for `(scope, targetKind, targetId)`. On the first load of a given key
    /// in this process lifetime (cold start), any leftover `.sending` entries are downgraded
    /// to `.failed` and persisted back to disk.
    func loadEntries(scope: String, targetKind: String, targetId: String) -> [OutboxEntry] {
        guard !scope.isEmpty, !targetKind.isEmpty, !targetId.isEmpty else { return [] }
        lock.lock()
        defer { lock.unlock() }
        let key = compositeKey(scope: scope, targetKind: targetKind, targetId: targetId)
        var entries = loadRawUnlocked(scope: scope, targetKind: targetKind, targetId: targetId)
        let isFirstLoad = coldLoadedKeys.insert(key).inserted
        if isFirstLoad && !entries.isEmpty {
            var didDowngrade = false
            for idx in entries.indices where entries[idx].status == .sending {
                entries[idx].status = .failed
                didDowngrade = true
            }
            if didDowngrade {
                writeRawUnlocked(entries: entries, scope: scope, targetKind: targetKind, targetId: targetId)
            }
        }
        return entries
    }

    func saveEntries(_ entries: [OutboxEntry], scope: String, targetKind: String, targetId: String) {
        guard !scope.isEmpty, !targetKind.isEmpty, !targetId.isEmpty else { return }
        lock.lock()
        defer { lock.unlock() }
        let key = compositeKey(scope: scope, targetKind: targetKind, targetId: targetId)
        coldLoadedKeys.insert(key)
        writeRawUnlocked(entries: entries, scope: scope, targetKind: targetKind, targetId: targetId)
    }

    @discardableResult
    func upsertEntry(_ entry: OutboxEntry) -> [OutboxEntry] {
        guard !entry.scope.isEmpty, !entry.targetKind.isEmpty, !entry.targetId.isEmpty else { return [] }
        lock.lock()
        defer { lock.unlock() }
        let key = compositeKey(scope: entry.scope, targetKind: entry.targetKind, targetId: entry.targetId)
        coldLoadedKeys.insert(key)
        var entries = loadRawUnlocked(scope: entry.scope, targetKind: entry.targetKind, targetId: entry.targetId)
        if let idx = entries.firstIndex(where: { $0.clientMsgId == entry.clientMsgId }) {
            entries[idx] = entry
        } else {
            entries.append(entry)
        }
        writeRawUnlocked(entries: entries, scope: entry.scope, targetKind: entry.targetKind, targetId: entry.targetId)
        return entries
    }

    @discardableResult
    func removeEntries(
        clientMsgIds: Set<String>,
        scope: String,
        targetKind: String,
        targetId: String
    ) -> (remaining: [OutboxEntry], removed: [OutboxEntry]) {
        guard !clientMsgIds.isEmpty, !scope.isEmpty, !targetKind.isEmpty, !targetId.isEmpty else { return ([], []) }
        lock.lock()
        let key = compositeKey(scope: scope, targetKind: targetKind, targetId: targetId)
        coldLoadedKeys.insert(key)
        let current = loadRawUnlocked(scope: scope, targetKind: targetKind, targetId: targetId)
        var remaining: [OutboxEntry] = []
        var removed: [OutboxEntry] = []
        for entry in current {
            if clientMsgIds.contains(entry.clientMsgId) {
                removed.append(entry)
            } else {
                remaining.append(entry)
            }
        }
        if !removed.isEmpty {
            writeRawUnlocked(entries: remaining, scope: scope, targetKind: targetKind, targetId: targetId)
        }
        lock.unlock()
        for entry in removed {
            cleanupAttachments(for: entry)
        }
        return (remaining, removed)
    }

    func deleteTarget(scope: String, targetKind: String, targetId: String) {
        guard !scope.isEmpty, !targetKind.isEmpty, !targetId.isEmpty else { return }
        lock.lock()
        let key = compositeKey(scope: scope, targetKind: targetKind, targetId: targetId)
        coldLoadedKeys.remove(key)
        let current = loadRawUnlocked(scope: scope, targetKind: targetKind, targetId: targetId)
        let url = fileURL(scope: scope, targetKind: targetKind, targetId: targetId)
        try? FileManager.default.removeItem(at: url)
        lock.unlock()
        for entry in current {
            cleanupAttachments(for: entry)
        }
    }

    func removeScope(_ scope: String) {
        guard !scope.isEmpty else { return }
        lock.lock()
        let prefix = "\(scope)::"
        for key in Array(coldLoadedKeys) where key.hasPrefix(prefix) {
            coldLoadedKeys.remove(key)
        }
        let dir = scopeDir(for: scope)
        var entriesToClean: [OutboxEntry] = []
        if let files = try? FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil) {
            for file in files where file.pathExtension == "json" {
                if let data = try? Data(contentsOf: file),
                   let parsed = try? decoder.decode(PersistedOutboxFile.self, from: data) {
                    entriesToClean.append(contentsOf: parsed.entries)
                }
            }
        }
        try? FileManager.default.removeItem(at: dir)
        lock.unlock()
        for entry in entriesToClean {
            cleanupAttachments(for: entry)
        }
    }

    func saveAttachmentData(
        _ data: Data,
        clientMsgId: String,
        index: Int,
        filename: String
    ) -> String? {
        guard !data.isEmpty, !clientMsgId.isEmpty else { return nil }
        let ext = URL(fileURLWithPath: filename).pathExtension
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
            .filter { $0.isLetter || $0.isNumber }
        let safePrefix = sha256Hex("\(clientMsgId)#\(index)").prefix(24)
        let fileName = ext.isEmpty ? "\(safePrefix).bin" : "\(safePrefix).\(String(ext.prefix(12)))"
        let dst = attachmentsDirectory.appendingPathComponent(fileName, isDirectory: false)
        do {
            try ensureDirectory(attachmentsDirectory)
            try writeProtected(data, to: dst)
            return fileName
        } catch {
            return nil
        }
    }

    func loadAttachmentData(localFileName: String?) -> Data? {
        guard let name = localFileName?.trimmingCharacters(in: .whitespacesAndNewlines),
              !name.isEmpty,
              !name.contains("/"),
              !name.contains("\\"),
              name != ".",
              name != ".." else { return nil }
        let url = attachmentsDirectory.appendingPathComponent(name, isDirectory: false)
        return try? Data(contentsOf: url)
    }

    func cleanupAttachments(for entry: OutboxEntry) {
        for ref in entry.attachments {
            cleanupAttachment(localFileName: ref.localFileName)
        }
    }

    func cleanupAttachment(localFileName: String?) {
        guard let name = localFileName?.trimmingCharacters(in: .whitespacesAndNewlines),
              !name.isEmpty,
              !name.contains("/"),
              !name.contains("\\"),
              name != ".",
              name != ".." else { return }
        let url = attachmentsDirectory.appendingPathComponent(name, isDirectory: false)
        try? FileManager.default.removeItem(at: url)
    }
}
