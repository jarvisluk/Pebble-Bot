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
    var forward: PendingForward? = nil
    var status: MessageSendStatus
    var error: String?
    var createdAt: String
    var queueItemId: Int64? = nil
    var serverMsgId: String? = nil
    var appliedMode: String? = nil
    var seenInServerQueue: Bool = false

    init(
        clientMsgId: String,
        scope: String,
        targetKind: String,
        targetId: String,
        botId: String,
        text: String,
        mediaIds: [String],
        media: [MessageMedia],
        attachments: [OutboxAttachmentRef],
        mode: String?,
        replyTo: MessageReplyTo?,
        forward: PendingForward? = nil,
        status: MessageSendStatus,
        error: String?,
        createdAt: String,
        queueItemId: Int64? = nil,
        serverMsgId: String? = nil,
        appliedMode: String? = nil,
        seenInServerQueue: Bool = false
    ) {
        self.clientMsgId = clientMsgId
        self.scope = scope
        self.targetKind = targetKind
        self.targetId = targetId
        self.botId = botId
        self.text = text
        self.mediaIds = mediaIds
        self.media = media
        self.attachments = attachments
        self.mode = mode
        self.replyTo = replyTo
        self.forward = forward
        self.status = status
        self.error = error
        self.createdAt = createdAt
        self.queueItemId = queueItemId
        self.serverMsgId = serverMsgId
        self.appliedMode = appliedMode
        self.seenInServerQueue = seenInServerQueue
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        clientMsgId = try c.decode(String.self, forKey: .clientMsgId)
        scope = try c.decode(String.self, forKey: .scope)
        targetKind = try c.decode(String.self, forKey: .targetKind)
        targetId = try c.decode(String.self, forKey: .targetId)
        botId = try c.decode(String.self, forKey: .botId)
        text = try c.decode(String.self, forKey: .text)
        mediaIds = try c.decode([String].self, forKey: .mediaIds)
        media = try c.decode([MessageMedia].self, forKey: .media)
        attachments = try c.decode([OutboxAttachmentRef].self, forKey: .attachments)
        mode = try c.decodeIfPresent(String.self, forKey: .mode)
        replyTo = try c.decodeIfPresent(MessageReplyTo.self, forKey: .replyTo)
        forward = try c.decodeIfPresent(PendingForward.self, forKey: .forward)
        status = try c.decode(MessageSendStatus.self, forKey: .status)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        createdAt = try c.decode(String.self, forKey: .createdAt)
        queueItemId = try c.decodeIfPresent(Int64.self, forKey: .queueItemId)
        serverMsgId = try c.decodeIfPresent(String.self, forKey: .serverMsgId)
        appliedMode = try c.decodeIfPresent(String.self, forKey: .appliedMode)
        seenInServerQueue = (try? c.decodeIfPresent(Bool.self, forKey: .seenInServerQueue)) ?? false
    }

    var id: String { Self.localMessageId(for: clientMsgId) }

    static func localMessageId(for clientMsgId: String) -> String {
        "local_\(clientMsgId)"
    }

    func toChatMessage() -> ChatMessage {
        let resolvedId: String = {
            if status.isAccepted, let sid = serverMsgId?.trimmingCharacters(in: .whitespacesAndNewlines), !sid.isEmpty {
                return sid
            }
            return id
        }()
        let resolvedText: String
        let resolvedMedia: [MessageMedia]?
        let resolvedForwardedFrom: MessageForwardedFrom?
        if let fwd = forward {
            let fwdText = fwd.text.trimmingCharacters(in: .whitespacesAndNewlines)
            let commentText = text.trimmingCharacters(in: .whitespacesAndNewlines)
            if !commentText.isEmpty && !fwdText.isEmpty {
                resolvedText = "\(commentText)\n\n\(fwdText)"
            } else {
                resolvedText = !commentText.isEmpty ? commentText : fwdText
            }
            if fwd.isMerged, let pendingItems = fwd.items, !pendingItems.isEmpty {
                var allFwdMedia: [MessageMedia] = []
                var seenMedia = Set<String>()
                var projectedItems: [ForwardedMessageItem] = []
                projectedItems.reserveCapacity(pendingItems.count)
                for it in pendingItems {
                    var itemMediaIds: [String] = []
                    for m in it.media ?? [] where !m.id.isEmpty {
                        itemMediaIds.append(m.id)
                        if seenMedia.insert(m.id).inserted {
                            allFwdMedia.append(m)
                        }
                    }
                    projectedItems.append(ForwardedMessageItem(
                        messageId: it.messageId,
                        role: it.role,
                        senderName: it.senderName,
                        createdAt: it.createdAt,
                        text: it.text.trimmingCharacters(in: .whitespacesAndNewlines),
                        mediaIds: itemMediaIds.isEmpty ? nil : itemMediaIds
                    ))
                }
                let mergedMedia = allFwdMedia + media
                resolvedMedia = mergedMedia.isEmpty ? nil : mergedMedia
                resolvedForwardedFrom = MessageForwardedFrom(
                    botId: fwd.sourceBotId,
                    botName: fwd.sourceBotName,
                    messageId: fwd.messageId.isEmpty ? (projectedItems.first?.messageId ?? "") : fwd.messageId,
                    role: "merged",
                    senderName: fwd.sourceBotName,
                    createdAt: fwd.createdAt ?? projectedItems.first?.createdAt,
                    text: fwdText,
                    mediaIds: allFwdMedia.map(\.id).filter { !$0.isEmpty },
                    comment: commentText,
                    hasPayload: true,
                    merged: true,
                    items: projectedItems
                )
            } else {
                let fwdMedia = fwd.media ?? []
                let mergedMedia = fwdMedia + media
                resolvedMedia = mergedMedia.isEmpty ? nil : mergedMedia
                resolvedForwardedFrom = MessageForwardedFrom(
                    botId: fwd.sourceBotId,
                    botName: fwd.sourceBotName,
                    messageId: fwd.messageId,
                    role: fwd.role,
                    senderName: fwd.senderName,
                    createdAt: fwd.createdAt,
                    text: fwdText,
                    mediaIds: fwdMedia.map(\.id).filter { !$0.isEmpty },
                    comment: commentText,
                    hasPayload: true
                )
            }
        } else {
            resolvedText = text
            resolvedMedia = media.isEmpty ? nil : media
            resolvedForwardedFrom = nil
        }
        return ChatMessage(
            id: resolvedId,
            botId: botId,
            sessionId: nil,
            turn: nil,
            role: "user",
            from: nil,
            to: nil,
            text: resolvedText,
            media: resolvedMedia,
            stage: nil,
            replyTo: forward != nil ? nil : replyTo,
            forwardedFrom: resolvedForwardedFrom,
            createdAt: createdAt,
            tools: nil,
            durationMs: nil,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil,
            steered: status == .acceptedQueued ? nil : (mode == "steer" ? true : nil),
            clientMsgId: clientMsgId,
            sendStatus: status,
            sendError: status.isAccepted ? nil : error,
            appliedMode: appliedMode,
            queueItemId: queueItemId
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

struct SendResponseClassification: Equatable, Sendable {
    let isQueued: Bool
    let isInstantCommand: Bool
    let queueItemId: Int64
    let serverMsgId: String
    var appliedMode: String = ""
}

enum MessageOutboxLogic {
    static let maxEntriesPerTarget = 50
    static let pendingMediaPrefix = "pending_"
    static let legacyFallbackBackwardSkewSendingMs: Int64 = 15_000
    static let legacyFallbackBackwardSkewFailedMs: Int64 = 2_000
    static let legacyFallbackForwardWindowMs: Int64 = 120_000

    static func classifySendResponse(
        accepted: Bool?,
        appliedMode: String?,
        queueItemId: Int64?,
        messageId: String?
    ) -> SendResponseClassification {
        let mode = (appliedMode ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let qid = (queueItemId ?? 0) > 0 ? (queueItemId ?? 0) : 0
        let sid = (messageId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let isQueued = mode == "queued" || mode == "queued_front" || qid > 0
        let isInstantCommand = accepted != true && !isQueued && sid.isEmpty
        return SendResponseClassification(
            isQueued: isQueued,
            isInstantCommand: isInstantCommand,
            queueItemId: qid,
            serverMsgId: sid,
            appliedMode: mode
        )
    }

    static func isPendingMediaId(_ mediaId: String) -> Bool {
        let trimmed = mediaId.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty || trimmed.hasPrefix(pendingMediaPrefix)
    }

    static func makeClientMsgId() -> String {
        "cmsg_\(UUID().uuidString.lowercased())"
    }

    @inline(__always)
    private static func fastTrim(_ s: String) -> String {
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

    static func normalizedClientMsgId(of msg: ChatMessage) -> String? {
        if let rawIn = msg.clientMsgId, !rawIn.isEmpty {
            let raw = fastTrim(rawIn)
            if !raw.isEmpty { return raw }
        }
        if msg.id.hasPrefix("local_") {
            let tail = fastTrim(String(msg.id.dropFirst(6)))
            return tail.isEmpty ? nil : tail
        }
        return nil
    }

    static func mediaMatchesForFallback(_ local: [MessageMedia]?, _ remote: [MessageMedia]?) -> Bool {
        let a = local ?? []
        let b = remote ?? []
        guard a.count == b.count else { return false }
        if a.isEmpty { return true }
        var used = [Bool](repeating: false, count: b.count)
        for lhs in a {
            let lhsId = lhs.id.trimmingCharacters(in: .whitespacesAndNewlines)
            let lhsName = (lhs.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            var matchedIdx: Int? = nil
            for (j, rhs) in b.enumerated() where !used[j] {
                let rhsId = rhs.id.trimmingCharacters(in: .whitespacesAndNewlines)
                if !lhsId.isEmpty && !rhsId.isEmpty && lhsId == rhsId {
                    matchedIdx = j
                    break
                }
                if lhs.isImage == rhs.isImage {
                    let rhsName = (rhs.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                    if !lhsName.isEmpty && !rhsName.isEmpty {
                        if lhsName == rhsName {
                            matchedIdx = j
                            break
                        }
                    } else if lhs.size != nil && lhs.size == rhs.size {
                        matchedIdx = j
                        break
                    } else if lhsName.isEmpty && rhsName.isEmpty && lhs.size == nil && rhs.size == nil {
                        matchedIdx = j
                        break
                    }
                }
            }
            guard let idx = matchedIdx else { return false }
            used[idx] = true
        }
        return true
    }

    /// Safe fallback matching when talking to legacy backends (e.g. v0.3.102) that do not
    /// persist or echo `clientMsgId` on `ChatMessage`. Never matches when `remote` carries
    /// a non-empty `clientMsgId` (exact ID matching applies exclusively in that case).
    static func isLegacyFallbackMatch(local: ChatMessage, remote: ChatMessage) -> Bool {
        guard !remote.isLocalOutboxPlaceholder,
              !isSyntheticLocalMessage(remote),
              remote.role == "user" else { return false }
        let remoteCid = (remote.clientMsgId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard remoteCid.isEmpty else { return false }
        guard local.isLocalOutboxPlaceholder, local.role == "user" else { return false }

        let localBot = (local.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let remoteBot = (remote.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !localBot.isEmpty && !remoteBot.isEmpty && localBot != remoteBot { return false }

        let localText = local.body.trimmingCharacters(in: .whitespacesAndNewlines)
        let remoteText = remote.body.trimmingCharacters(in: .whitespacesAndNewlines)
        guard localText == remoteText else { return false }

        let localReply = (local.replyTo?.messageId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let remoteReply = (remote.replyTo?.messageId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard localReply == remoteReply else { return false }

        guard mediaMatchesForFallback(local.media, remote.media) else { return false }

        let localMs = fastEpochMs(local.createdAt)
        let remoteMs = fastEpochMs(remote.createdAt)
        if let localMs, let remoteMs {
            let delta = remoteMs - localMs
            guard delta <= legacyFallbackForwardWindowMs else { return false }
            let minDelta = local.sendStatus == .failed
                ? -legacyFallbackBackwardSkewFailedMs
                : -legacyFallbackBackwardSkewSendingMs
            return delta >= minDelta
        }
        return local.sendStatus != .failed
    }

    static func findMatchingLocalPlaceholderIndex(
        in messages: [ChatMessage],
        forIncoming remote: ChatMessage,
        serverSupportsClientMsgIDEcho: Bool = false
    ) -> Int? {
        guard !remote.isLocalOutboxPlaceholder, !isSyntheticLocalMessage(remote) else { return nil }
        let rawCid = fastTrim(remote.clientMsgId ?? "")
        if !rawCid.isEmpty {
            let localId = OutboxEntry.localMessageId(for: rawCid)
            return messages.lastIndex { m in
                m.id == localId || (m.isLocalOutboxPlaceholder && normalizedClientMsgId(of: m) == rawCid)
            }
        }
        if !remote.id.isEmpty,
           let byServerId = messages.lastIndex(where: { $0.isLocalOutboxPlaceholder && $0.id == remote.id }) {
            return byServerId
        }
        guard !serverSupportsClientMsgIDEcho, remote.role == "user" else { return nil }
        // Prefer actively sending local placeholder over a previously failed one.
        if let sendingIdx = messages.firstIndex(where: { m in
            m.isLocalOutboxPlaceholder && m.sendStatus != .failed && isLegacyFallbackMatch(local: m, remote: remote)
        }) {
            return sendingIdx
        }
        return messages.firstIndex(where: { m in
            m.isLocalOutboxPlaceholder && m.sendStatus == .failed && isLegacyFallbackMatch(local: m, remote: remote)
        })
    }

    static func findFallbackMatchedLocalIndices(
        candidates: [ChatMessage],
        againstServerMessages serverMessages: [ChatMessage],
        preExistingServerIds: Set<String> = [],
        sameListServerOrder: Bool = false
    ) -> Set<Int> {
        guard !candidates.isEmpty, !serverMessages.isEmpty else { return [] }
        var hasSending = false
        var hasFailed = false
        for local in candidates {
            guard local.isLocalOutboxPlaceholder, local.role == "user" else { continue }
            if local.sendStatus == .failed { hasFailed = true } else { hasSending = true }
            if hasSending && hasFailed { break }
        }
        guard hasSending || hasFailed else { return [] }
        var usedServerIndices = Set<Int>()
        var matchedCandidateIndices = Set<Int>()

        // Pass 1: match .sending placeholders first so in-flight sends claim legacy server echoes first.
        // Pass 2: match .failed placeholders with stricter guards against pre-existing server messages.
        func runPass(matchFailed: Bool) {
            for (cIdx, local) in candidates.enumerated() {
                guard !matchedCandidateIndices.contains(cIdx),
                      local.isLocalOutboxPlaceholder,
                      local.role == "user",
                      (local.sendStatus == .failed) == matchFailed else { continue }
                let localMs = fastEpochMs(local.createdAt)
                var chosenServerIdx: Int? = nil
                var bestAbsDelta = Int64.max
                for (sIdx, remote) in serverMessages.enumerated() {
                    guard !usedServerIndices.contains(sIdx),
                          isLegacyFallbackMatch(local: local, remote: remote) else { continue }
                    if matchFailed {
                        if !remote.id.isEmpty && preExistingServerIds.contains(remote.id) { continue }
                        if sameListServerOrder && sIdx < cIdx,
                           let lMs = localMs,
                           let rMs = fastEpochMs(remote.createdAt),
                           rMs < lMs {
                            continue
                        }
                    }
                    let absDelta: Int64 = {
                        if let lMs = localMs, let rMs = fastEpochMs(remote.createdAt) {
                            return abs(rMs - lMs)
                        }
                        return Int64.max - 1
                    }()
                    if absDelta < bestAbsDelta {
                        bestAbsDelta = absDelta
                        chosenServerIdx = sIdx
                    }
                }
                if let sIdx = chosenServerIdx {
                    usedServerIndices.insert(sIdx)
                    matchedCandidateIndices.insert(cIdx)
                }
            }
        }
        if hasSending { runPass(matchFailed: false) }
        if hasFailed { runPass(matchFailed: true) }
        return matchedCandidateIndices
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
        queuedClientMsgIds: Set<String> = [],
        serverSupportsClientMsgIDEcho: Bool = false
    ) -> (messages: [ChatMessage], remainingOutbox: [OutboxEntry], reconciledClientMsgIds: Set<String>) {
        var confirmedClientMsgIds = queuedClientMsgIds
        var durableMsgIds = Set<String>()
        var durableUserMessages: [ChatMessage] = []
        for m in messages where !m.isLocalOutboxPlaceholder && !isSyntheticLocalMessage(m) {
            if !m.id.isEmpty { durableMsgIds.insert(m.id) }
            if let cid = m.clientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines), !cid.isEmpty {
                confirmedClientMsgIds.insert(cid)
            } else if m.role == "user" {
                durableUserMessages.append(m)
            }
        }

        // First match outbox entries against durable server messages (exact clientMsgId / serverMsgId, then legacy fallback).
        var reconciled = Set<String>()
        var remainingOutbox: [OutboxEntry] = []
        remainingOutbox.reserveCapacity(outbox.count)
        var unmatchedOutboxCandidates: [(outboxIdx: Int, msg: ChatMessage)] = []
        for (idx, entry) in outbox.enumerated() {
            let matchedByServerId = !(entry.serverMsgId ?? "").isEmpty && durableMsgIds.contains(entry.serverMsgId!)
            if confirmedClientMsgIds.contains(entry.clientMsgId) || matchedByServerId {
                reconciled.insert(entry.clientMsgId)
            } else {
                unmatchedOutboxCandidates.append((idx, entry.toChatMessage()))
            }
        }
        var fallbackMatchedOutboxIdx = Set<Int>()
        if !serverSupportsClientMsgIDEcho && !durableUserMessages.isEmpty && !unmatchedOutboxCandidates.isEmpty {
            let matchedLocalPos = findFallbackMatchedLocalIndices(
                candidates: unmatchedOutboxCandidates.map(\.msg),
                againstServerMessages: durableUserMessages
            )
            for pos in matchedLocalPos {
                let obIdx = unmatchedOutboxCandidates[pos].outboxIdx
                fallbackMatchedOutboxIdx.insert(obIdx)
                reconciled.insert(outbox[obIdx].clientMsgId)
            }
        }
        for (idx, entry) in outbox.enumerated() {
            if !reconciled.contains(entry.clientMsgId) && !fallbackMatchedOutboxIdx.contains(idx) {
                remainingOutbox.append(entry)
            }
        }

        let fallbackMatchedInMessages = (serverSupportsClientMsgIDEcho || durableUserMessages.isEmpty)
            ? Set<Int>()
            : findFallbackMatchedLocalIndices(
                candidates: messages,
                againstServerMessages: messages,
                sameListServerOrder: true
            )

        var result: [ChatMessage] = []
        result.reserveCapacity(messages.count + remainingOutbox.count)
        var existingLocalClientIds = Set<String>()
        var outboxByClientId: [String: OutboxEntry] = [:]
        for entry in remainingOutbox { outboxByClientId[entry.clientMsgId] = entry }

        for (idx, m) in messages.enumerated() {
            if m.isLocalOutboxPlaceholder {
                let cid = normalizedClientMsgId(of: m) ?? ""
                if !cid.isEmpty && (confirmedClientMsgIds.contains(cid) || reconciled.contains(cid)) {
                    reconciled.insert(cid)
                    continue
                }
                if fallbackMatchedInMessages.contains(idx) {
                    if !cid.isEmpty { reconciled.insert(cid) }
                    continue
                }
                if !cid.isEmpty, let entry = outboxByClientId[cid] {
                    if existingLocalClientIds.insert(cid).inserted {
                        result.append(entry.toChatMessage())
                    }
                    continue
                }
                // Drop orphaned placeholders that are no longer tracked in outbox.
                if m.sendStatus != nil {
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

    static func matchesQueuedItem(_ entry: OutboxEntry, item: QueuedItem) -> Bool {
        if let rawCid = item.clientMsgId {
            let cid = fastTrim(rawCid)
            if !cid.isEmpty && cid == entry.clientMsgId { return true }
        }
        if item.id > 0, let qid = entry.queueItemId, qid > 0, qid == item.id {
            return true
        }
        return false
    }

    /// Reconciles `.acceptedQueued` outbox entries against an authoritative `serverQueuedItems` snapshot.
    /// - When an entry is observed in `serverQueuedItems`, marks `seenInServerQueue = true` and syncs
    ///   queue metadata (`queueItemId`, `appliedMode`, and any edited `text`).
    /// - When an entry was previously observed (`seenInServerQueue == true`) and is absent from a
    ///   subsequent authoritative `serverQueuedItems` snapshot, immediately retires it so local/cross-device
    ///   deletion never resurrects a ghost bubble in the main stream.
    static func syncQueuedObservation(
        outbox: [OutboxEntry],
        serverQueuedItems: [QueuedItem]
    ) -> (updatedOutbox: [OutboxEntry], retiredClientMsgIds: Set<String>) {
        guard !outbox.isEmpty else { return ([], []) }
        var updated: [OutboxEntry] = []
        updated.reserveCapacity(outbox.count)
        var retired = Set<String>()
        for entry in outbox {
            guard entry.status == .acceptedQueued else {
                updated.append(entry)
                continue
            }
            if let matched = serverQueuedItems.first(where: { matchesQueuedItem(entry, item: $0) }) {
                var copy = entry
                copy.seenInServerQueue = true
                if matched.id > 0 && (copy.queueItemId ?? 0) <= 0 {
                    copy.queueItemId = matched.id
                }
                let trimmedMode = fastTrim(matched.mode)
                if !trimmedMode.isEmpty {
                    copy.appliedMode = trimmedMode
                }
                let trimmedText = fastTrim(matched.text)
                if !trimmedText.isEmpty && copy.text != matched.text {
                    copy.text = matched.text
                }
                updated.append(copy)
            } else if entry.seenInServerQueue {
                retired.insert(entry.clientMsgId)
            } else {
                updated.append(entry)
            }
        }
        return (updated, retired)
    }

    /// Writes updated text back to a matching outbox entry when a queued item is edited,
    /// preventing stale text flashback during handoff or re-projection.
    static func updateOutboxEntryText(
        in entries: [OutboxEntry],
        queueItemId: Int64,
        clientMsgId: String?,
        newText: String
    ) -> (entries: [OutboxEntry], changed: Bool) {
        guard !entries.isEmpty else { return (entries, false) }
        let trimmedCid = fastTrim(clientMsgId ?? "")
        var next = entries
        var changed = false
        for idx in next.indices {
            let entry = next[idx]
            let matchesCid = !trimmedCid.isEmpty && entry.clientMsgId == trimmedCid
            let matchesQid = queueItemId > 0 && entry.queueItemId == queueItemId
            guard matchesCid || matchesQid else { continue }
            if next[idx].text != newText {
                next[idx].text = newText
                changed = true
            }
        }
        return (next, changed)
    }

    /// Pure view projection of `(durableMessages, serverQueuedItems, outboxEntries)`.
    /// - Durable messages already carrying an entry's `clientMsgId`/`serverMsgId` hide the outbox entry.
    /// - Visible user `serverQueuedItems` rendered by `QueuedTray` hide the matching outbox entry while queued.
    /// - Once an `.acceptedQueued` entry has been observed in `serverQueuedItems` (`seenInServerQueue == true`),
    ///   it is never projected back into the main stream if it disappears from `serverQueuedItems` (preventing
    ///   ghost bubbles on local/cross-device delete).
    static func projectBotMessages(
        durable: [ChatMessage],
        queuedItems: [QueuedItem],
        outbox: [OutboxEntry],
        serverSupportsClientMsgIDEcho: Bool = false
    ) -> [ChatMessage] {
        guard !outbox.isEmpty else { return durable }
        let durableResult = reconcileBotMessages(
            messages: durable,
            outbox: outbox,
            queuedClientMsgIds: [],
            serverSupportsClientMsgIDEcho: serverSupportsClientMsgIDEcho
        )
        let activeOutbox = durableResult.remainingOutbox
        guard !activeOutbox.isEmpty else { return durable }

        var trayClientMsgIds = Set<String>()
        var trayQueueItemIds = Set<Int64>()
        for q in queuedItems where q.isUserItem {
            if let cid = q.clientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines), !cid.isEmpty {
                trayClientMsgIds.insert(cid)
            }
            if q.id > 0 { trayQueueItemIds.insert(q.id) }
        }

        var visibleOutbox: [OutboxEntry] = []
        visibleOutbox.reserveCapacity(activeOutbox.count)
        for entry in activeOutbox {
            if trayClientMsgIds.contains(entry.clientMsgId) { continue }
            if let qid = entry.queueItemId, qid > 0, trayQueueItemIds.contains(qid) { continue }
            if entry.status == .acceptedQueued && entry.seenInServerQueue { continue }
            visibleOutbox.append(entry)
        }
        guard !visibleOutbox.isEmpty else { return durable }

        var projected = durable
        projected.reserveCapacity(durable.count + visibleOutbox.count)
        for entry in visibleOutbox {
            insertMessageOrdered(&projected, entry.toChatMessage())
        }
        return projected
    }

    static func projectTaskOutboxEntries(
        events: [BotTaskEvent],
        queuedItems: [QueuedItem],
        outbox: [OutboxEntry],
        serverSupportsClientMsgIDEcho: Bool = false
    ) -> [OutboxEntry] {
        guard !outbox.isEmpty else { return [] }
        let durableCheck = reconcileTaskOutbox(
            outbox: outbox,
            events: events,
            queuedClientMsgIds: [],
            serverSupportsClientMsgIDEcho: serverSupportsClientMsgIDEcho
        )
        let activeOutbox = durableCheck.remainingOutbox
        guard !activeOutbox.isEmpty else { return [] }

        var trayClientMsgIds = Set<String>()
        var trayQueueItemIds = Set<Int64>()
        for q in queuedItems where q.isUserItem {
            if let cid = q.clientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines), !cid.isEmpty {
                trayClientMsgIds.insert(cid)
            }
            if q.id > 0 { trayQueueItemIds.insert(q.id) }
        }
        return activeOutbox.filter { entry in
            if trayClientMsgIds.contains(entry.clientMsgId) { return false }
            if let qid = entry.queueItemId, qid > 0, trayQueueItemIds.contains(qid) { return false }
            if entry.status == .acceptedQueued && entry.seenInServerQueue { return false }
            return true
        }
    }

    static func reconcileTaskOutbox(
        outbox: [OutboxEntry],
        events: [BotTaskEvent],
        queuedClientMsgIds: Set<String> = [],
        serverSupportsClientMsgIDEcho: Bool = false
    ) -> (remainingOutbox: [OutboxEntry], reconciledClientMsgIds: Set<String>) {
        guard !outbox.isEmpty else { return ([], []) }
        var confirmed = queuedClientMsgIds
        var legacyUserEvents: [(text: String, mediaCount: Int, createdAt: String?)] = []
        for ev in events {
            if let cid = extractTaskEventClientMsgId(ev) {
                confirmed.insert(cid)
            } else if !serverSupportsClientMsgIDEcho && ev.eventType == "message", case let .object(dict) = ev.payload {
                let role = (dict["role"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                if role == "user" {
                    let txt = (dict["text"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    let mediaCount: Int = {
                        if case let .array(arr) = dict["media"] { return arr.count }
                        return 0
                    }()
                    legacyUserEvents.append((text: txt, mediaCount: mediaCount, createdAt: ev.createdAt))
                }
            }
        }
        guard !confirmed.isEmpty || !legacyUserEvents.isEmpty else { return (outbox, []) }
        var usedLegacy = Set<Int>()
        var remaining: [OutboxEntry] = []
        var reconciled = Set<String>()
        remaining.reserveCapacity(outbox.count)
        for entry in outbox {
            if confirmed.contains(entry.clientMsgId) {
                reconciled.insert(entry.clientMsgId)
                continue
            }
            guard !serverSupportsClientMsgIDEcho else {
                remaining.append(entry)
                continue
            }
            let entryText = entry.text.trimmingCharacters(in: .whitespacesAndNewlines)
            let entryMediaCount = max(entry.mediaIds.count, entry.media.count)
            let localMs = fastEpochMs(entry.createdAt)
            let minDelta = entry.status == .failed
                ? -legacyFallbackBackwardSkewFailedMs
                : -legacyFallbackBackwardSkewSendingMs
            if let matchIdx = legacyUserEvents.indices.first(where: { idx in
                guard !usedLegacy.contains(idx) else { return false }
                let ev = legacyUserEvents[idx]
                guard ev.text == entryText && ev.mediaCount == entryMediaCount else { return false }
                if let lMs = localMs, let rMs = fastEpochMs(ev.createdAt) {
                    let delta = rMs - lMs
                    return delta >= minDelta && delta <= legacyFallbackForwardWindowMs
                }
                return entry.status != .failed
            }) {
                usedLegacy.insert(matchIdx)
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
        inFlightUpload: ((OutboxAttachmentRef) async throws -> InboundAttachmentResponse?)? = nil,
        onAttachmentsRefreshed: ((OutboxEntry) -> Void)? = nil
    ) async -> OutboxSendAttemptResult<Response> {
        var current = entry
        let pendingRefs = current.attachments.filter { isPendingMediaId($0.mediaId) }
        if !pendingRefs.isEmpty {
            var replacements: [String: MessageMedia] = [:]
            for ref in pendingRefs {
                do {
                    if let res = try await inFlightUpload?(ref) {
                        replacements[ref.mediaId] = res.media
                        continue
                    }
                    guard let data = loadAttachmentData(ref) else {
                        if !replacements.isEmpty {
                            current = applyReuploadedAttachments(to: current, replacements: replacements)
                            onAttachmentsRefreshed?(current)
                        }
                        return .failed(entry: current, error: HubError(message: "Attachment data unavailable: \(ref.filename)"))
                    }
                    let res = try await uploadAttachment(current.botId, data, ref.filename, ref.mimeType)
                    replacements[ref.mediaId] = res.media
                } catch {
                    if !replacements.isEmpty {
                        current = applyReuploadedAttachments(to: current, replacements: replacements)
                        onAttachmentsRefreshed?(current)
                    }
                    return .failed(entry: current, error: error)
                }
            }
            if !replacements.isEmpty {
                current = applyReuploadedAttachments(to: current, replacements: replacements)
                onAttachmentsRefreshed?(current)
            }
        }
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
        // Only persist sending/failed entries to disk so cold restart never turns already-accepted
        // (accepted_queued / accepted_durable_pending) items into bogus failed retry bubbles.
        let retryable = entries.filter { !$0.status.isAccepted }
        if retryable.isEmpty {
            try? FileManager.default.removeItem(at: url)
            return
        }
        let capped = retryable.count > MessageOutboxLogic.maxEntriesPerTarget
            ? Array(retryable.suffix(MessageOutboxLogic.maxEntriesPerTarget))
            : retryable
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
