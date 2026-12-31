import Foundation

extension HubStore {
    var currentOutboxScope: String {
        if let scope = activeCacheScope?.trimmingCharacters(in: .whitespacesAndNewlines), !scope.isEmpty {
            return scope
        }
        if let sid = activeServerId?.trimmingCharacters(in: .whitespacesAndNewlines), !sid.isEmpty {
            return "profile:\(sid)"
        }
        let cleanURL = baseURL.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanURL.isEmpty {
            return "url:\(cleanURL)"
        }
        return "default"
    }

    var canPersistOutbox: Bool {
        canPersistChatCache && !currentOutboxScope.isEmpty
    }

    func resetInMemoryOutbox() {
        for (_, task) in outboxReconcileTasks { task.cancel() }
        outboxReconcileTasks.removeAll()
        for (_, task) in inFlightOutboxUploads { task.cancel() }
        inFlightOutboxUploads.removeAll()
        botOutbox.removeAll()
        taskOutbox.removeAll()
        inFlightOutboxIds.removeAll()
    }

    func projectedMessages(for botId: String) -> [ChatMessage] {
        let durable = msgs[botId] ?? []
        let outbox = botOutbox[botId] ?? []
        guard !outbox.isEmpty else { return durable }
        return MessageOutboxLogic.projectBotMessages(
            durable: durable,
            queuedItems: bot(for: botId)?.queuedItems ?? [],
            outbox: outbox,
            serverSupportsClientMsgIDEcho: serverSupportsClientMsgIDEcho
        )
    }

    func acceptedPendingIds(for botId: String) -> (serverMsgIds: Set<String>, clientMsgIds: Set<String>) {
        var serverIds = Set<String>()
        var clientIds = Set<String>()
        for entry in botOutbox[botId] ?? [] where entry.status.isAccepted {
            clientIds.insert(entry.clientMsgId)
            if let sid = entry.serverMsgId?.trimmingCharacters(in: .whitespacesAndNewlines), !sid.isEmpty {
                serverIds.insert(sid)
            }
        }
        return (serverIds, clientIds)
    }

    func retireBotOutboxByQueueId(botId: String, itemId: Int64, clientMsgId: String? = nil) {
        guard !botId.isEmpty else { return }
        var toRemove = Set<String>()
        if let cid = clientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines), !cid.isEmpty {
            toRemove.insert(cid)
        }
        if itemId > 0, let list = botOutbox[botId] {
            for entry in list where entry.queueItemId == itemId {
                toRemove.insert(entry.clientMsgId)
            }
        }
        guard !toRemove.isEmpty else { return }
        cleanupConfirmedOutboxEntries(clientMsgIds: toRemove, scope: currentOutboxScope, targetKind: "bot", targetId: botId)
        messageUpdateSeq += 1
    }

    func retireTaskOutboxByQueueId(taskId: String, itemId: Int64, clientMsgId: String? = nil) {
        guard !taskId.isEmpty else { return }
        var toRemove = Set<String>()
        if let cid = clientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines), !cid.isEmpty {
            toRemove.insert(cid)
        }
        if itemId > 0, let list = taskOutbox[taskId] {
            for entry in list where entry.queueItemId == itemId {
                toRemove.insert(entry.clientMsgId)
            }
        }
        guard !toRemove.isEmpty else { return }
        cleanupConfirmedOutboxEntries(clientMsgIds: toRemove, scope: currentOutboxScope, targetKind: "task", targetId: taskId)
    }

    func updateBotOutboxTextByQueueId(botId: String, itemId: Int64, clientMsgId: String? = nil, text: String) {
        guard !botId.isEmpty, let list = botOutbox[botId], !list.isEmpty else { return }
        let res = MessageOutboxLogic.updateOutboxEntryText(
            in: list,
            queueItemId: itemId,
            clientMsgId: clientMsgId,
            newText: text
        )
        guard res.changed else { return }
        botOutbox[botId] = res.entries
        messageUpdateSeq += 1
    }

    func updateTaskOutboxTextByQueueId(taskId: String, itemId: Int64, clientMsgId: String? = nil, text: String) {
        guard !taskId.isEmpty, let list = taskOutbox[taskId], !list.isEmpty else { return }
        let res = MessageOutboxLogic.updateOutboxEntryText(
            in: list,
            queueItemId: itemId,
            clientMsgId: clientMsgId,
            newText: text
        )
        guard res.changed else { return }
        taskOutbox[taskId] = res.entries
    }

    private func loadMergedOutboxEntries(targetKind: String, targetId: String, inMemory: [OutboxEntry]) -> [OutboxEntry] {
        guard !targetId.isEmpty else { return inMemory }
        let persisted: [OutboxEntry] = canPersistOutbox
            ? messageOutbox.loadEntries(scope: currentOutboxScope, targetKind: targetKind, targetId: targetId)
            : []
        if persisted.isEmpty { return inMemory }
        if inMemory.isEmpty { return persisted }
        var byId: [String: OutboxEntry] = [:]
        var order: [String] = []
        for entry in persisted {
            if byId[entry.clientMsgId] == nil { order.append(entry.clientMsgId) }
            byId[entry.clientMsgId] = entry
        }
        for entry in inMemory {
            if byId[entry.clientMsgId] == nil { order.append(entry.clientMsgId) }
            if inFlightOutboxIds.contains(entry.clientMsgId) || byId[entry.clientMsgId] == nil || entry.status == .sending || entry.status.isAccepted {
                byId[entry.clientMsgId] = entry
            }
        }
        return order.compactMap { byId[$0] }
    }

    func hydrateBotOutbox(_ botId: String) {
        guard !botId.isEmpty else { return }
        let cur = msgs[botId] ?? []
        let cleaned = reconcileBotOutbox(botId: botId, messages: cur, queuedItems: nil)
        if msgs[botId] != cleaned {
            msgs[botId] = cleaned
        }
        messageUpdateSeq += 1
    }

    @discardableResult
    func reconcileBotOutbox(
        botId: String,
        messages: [ChatMessage],
        queuedItems: [QueuedItem]? = nil
    ) -> [ChatMessage] {
        _ = queuedItems
        guard !botId.isEmpty else { return messages }
        let durableOnly = messages.filter { !$0.isLocalOutboxPlaceholder }
        let entries = loadMergedOutboxEntries(targetKind: "bot", targetId: botId, inMemory: botOutbox[botId] ?? [])
        let result = MessageOutboxLogic.reconcileBotMessages(
            messages: durableOnly,
            outbox: entries,
            queuedClientMsgIds: [],
            serverSupportsClientMsgIDEcho: serverSupportsClientMsgIDEcho
        )
        if !result.reconciledClientMsgIds.isEmpty {
            cleanupConfirmedOutboxEntries(
                clientMsgIds: result.reconciledClientMsgIds,
                scope: currentOutboxScope,
                targetKind: "bot",
                targetId: botId
            )
        }
        if result.remainingOutbox.isEmpty {
            if botOutbox[botId] != nil {
                botOutbox.removeValue(forKey: botId)
                messageUpdateSeq += 1
            }
        } else if botOutbox[botId] != result.remainingOutbox {
            botOutbox[botId] = result.remainingOutbox
            messageUpdateSeq += 1
        }
        return durableOnly
    }

    func reconcileBotOutboxFromQueuedItems(botId: String, queuedItems: [QueuedItem]?) {
        guard !botId.isEmpty else { return }
        let serverItems = queuedItems ?? []
        if let entries = botOutbox[botId], !entries.isEmpty {
            let sync = MessageOutboxLogic.syncQueuedObservation(
                outbox: entries,
                serverQueuedItems: serverItems
            )
            if !sync.retiredClientMsgIds.isEmpty {
                cleanupConfirmedOutboxEntries(
                    clientMsgIds: sync.retiredClientMsgIds,
                    scope: currentOutboxScope,
                    targetKind: "bot",
                    targetId: botId
                )
            }
            if sync.updatedOutbox.isEmpty {
                botOutbox.removeValue(forKey: botId)
            } else if botOutbox[botId] != sync.updatedOutbox {
                botOutbox[botId] = sync.updatedOutbox
            }
            messageUpdateSeq += 1
        } else if !serverItems.isEmpty {
            messageUpdateSeq += 1
        }
    }

    func reconcileTaskOutboxFromQueuedItems(taskId: String, queuedItems: [QueuedItem]?) {
        guard !taskId.isEmpty, let entries = taskOutbox[taskId], !entries.isEmpty else { return }
        let sync = MessageOutboxLogic.syncQueuedObservation(
            outbox: entries,
            serverQueuedItems: queuedItems ?? []
        )
        if !sync.retiredClientMsgIds.isEmpty {
            cleanupConfirmedOutboxEntries(
                clientMsgIds: sync.retiredClientMsgIds,
                scope: currentOutboxScope,
                targetKind: "task",
                targetId: taskId
            )
        }
        if sync.updatedOutbox.isEmpty {
            taskOutbox.removeValue(forKey: taskId)
        } else if taskOutbox[taskId] != sync.updatedOutbox {
            taskOutbox[taskId] = sync.updatedOutbox
        }
    }

    func reconcileIncomingBotMessage(_ botId: String, _ msg: ChatMessage) -> Bool {
        guard !botId.isEmpty,
              !msg.isLocalOutboxPlaceholder,
              !isSyntheticLocalMessage(msg) else { return false }

        let rawCid = (msg.clientMsgId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        var cleanedCids = Set<String>()
        if !rawCid.isEmpty {
            cleanedCids.insert(rawCid)
        }
        if let entries = botOutbox[botId], !entries.isEmpty {
            if !msg.id.isEmpty {
                for entry in entries where entry.serverMsgId == msg.id {
                    cleanedCids.insert(entry.clientMsgId)
                }
            }
            if rawCid.isEmpty && !serverSupportsClientMsgIDEcho && msg.role == "user" {
                if let sendingMatch = entries.first(where: { $0.status != .failed && MessageOutboxLogic.isLegacyFallbackMatch(local: $0.toChatMessage(), remote: msg) }) {
                    cleanedCids.insert(sendingMatch.clientMsgId)
                } else if let failedMatch = entries.first(where: { $0.status == .failed && MessageOutboxLogic.isLegacyFallbackMatch(local: $0.toChatMessage(), remote: msg) }) {
                    cleanedCids.insert(failedMatch.clientMsgId)
                }
            }
        }
        if !cleanedCids.isEmpty {
            cleanupConfirmedOutboxEntries(
                clientMsgIds: cleanedCids,
                scope: currentOutboxScope,
                targetKind: "bot",
                targetId: botId
            )
            messageUpdateSeq += 1
        }
        return false
    }

    func cleanupOutboxForConfirmedBotMessage(_ botId: String, _ msg: ChatMessage, extraClientMsgId: String? = nil) {
        guard !botId.isEmpty else { return }
        var ids = Set<String>()
        if let cid = msg.clientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines), !cid.isEmpty {
            ids.insert(cid)
        }
        if let extra = extraClientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines), !extra.isEmpty {
            ids.insert(extra)
        }
        if !ids.isEmpty {
            cleanupConfirmedOutboxEntries(
                clientMsgIds: ids,
                scope: currentOutboxScope,
                targetKind: "bot",
                targetId: botId
            )
        }
    }

    private func cleanupConfirmedOutboxEntries(
        clientMsgIds: Set<String>,
        scope: String,
        targetKind: String,
        targetId: String
    ) {
        guard !clientMsgIds.isEmpty else { return }
        for cid in clientMsgIds {
            outboxReconcileTasks.removeValue(forKey: cid)?.cancel()
        }
        if targetKind == "bot" {
            if var list = botOutbox[targetId] {
                let removed = list.filter { clientMsgIds.contains($0.clientMsgId) }
                list.removeAll { clientMsgIds.contains($0.clientMsgId) }
                if list.isEmpty { botOutbox.removeValue(forKey: targetId) } else { botOutbox[targetId] = list }
                for entry in removed {
                    for ref in entry.attachments { inFlightOutboxUploads.removeValue(forKey: ref.mediaId) }
                    messageOutbox.cleanupAttachments(for: entry)
                }
            }
        } else if targetKind == "task" {
            if var list = taskOutbox[targetId] {
                let removed = list.filter { clientMsgIds.contains($0.clientMsgId) }
                list.removeAll { clientMsgIds.contains($0.clientMsgId) }
                if list.isEmpty { taskOutbox.removeValue(forKey: targetId) } else { taskOutbox[targetId] = list }
                for entry in removed {
                    for ref in entry.attachments { inFlightOutboxUploads.removeValue(forKey: ref.mediaId) }
                    messageOutbox.cleanupAttachments(for: entry)
                }
            }
        }
        if canPersistOutbox && !scope.isEmpty {
            _ = messageOutbox.removeEntries(
                clientMsgIds: clientMsgIds,
                scope: scope,
                targetKind: targetKind,
                targetId: targetId
            )
        }
    }

    private func persistOutboxAttachments(
        _ attachments: [PendingAttachment],
        clientMsgId: String
    ) -> (mediaIds: [String], media: [MessageMedia], refs: [OutboxAttachmentRef]) {
        let sendable = attachments.filter { att in
            guard att.error == nil else { return false }
            if att.media != nil { return true }
            if let raw = att.uploadData, !raw.isEmpty { return true }
            return false
        }
        var mediaIds: [String] = []
        var mediaList: [MessageMedia] = []
        var refs: [OutboxAttachmentRef] = []
        mediaIds.reserveCapacity(sendable.count)
        mediaList.reserveCapacity(sendable.count)
        refs.reserveCapacity(sendable.count)
        for (idx, att) in sendable.enumerated() {
            let m: MessageMedia
            if let readyMedia = att.media {
                m = readyMedia
            } else {
                let pendingId = "\(MessageOutboxLogic.pendingMediaPrefix)\(clientMsgId)_\(idx)"
                m = MessageMedia(
                    id: pendingId,
                    kind: att.isImage ? "image" : "file",
                    url: "/api/media/\(pendingId)",
                    mimeType: att.mimeType,
                    name: att.name,
                    alt: nil,
                    size: att.uploadData.map { Int64($0.count) }
                )
                if let task = att.inFlightUploadTask {
                    inFlightOutboxUploads[pendingId] = task
                }
            }
            var localFileName: String? = nil
            if let raw = att.uploadData, !raw.isEmpty {
                localFileName = messageOutbox.saveAttachmentData(
                    raw,
                    clientMsgId: clientMsgId,
                    index: idx,
                    filename: att.name
                )
                seedMediaCacheForOutbox(media: m, data: raw, previewImage: att.previewImage)
            }
            mediaIds.append(m.id)
            mediaList.append(m)
            refs.append(OutboxAttachmentRef(
                mediaId: m.id,
                filename: att.name,
                mimeType: att.mimeType,
                isImage: att.isImage,
                size: m.size,
                localFileName: localFileName
            ))
        }
        return (mediaIds, mediaList, refs)
    }

    private func seedMediaCacheForOutbox(media: MessageMedia, data: Data, previewImage: PlatformImage? = nil) {
        let canonicalPath = media.url.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !canonicalPath.isEmpty else { return }

        // Seed raw bytes once under the canonical original URL so mediaCache cost is charged 1x
        // rather than 3x across thumbnail aliases.
        if !data.isEmpty,
           let target = try? api.resolveRequestTarget(canonicalPath, requireSameOrigin: true) {
            let key = target.url.absoluteString as NSString
            if mediaCache.object(forKey: key) == nil {
                mediaCache.setObject(data as NSData, forKey: key, cost: data.count)
            }
        }

        guard media.isImage else { return }

        let cacheBaseURL = baseURL
        let thumb320Path = media.thumbURL(320)
        let thumb480Path = media.thumbURL(480)

        // Never seed a 160px composer preview under the original `media.url` key (or large thumb key);
        // restrict it strictly to the small thumbnail key when distinct from `media.url`.
        if let previewImage, !thumb320Path.isEmpty, thumb320Path != canonicalPath {
            let smallKey = "\(cacheBaseURL)|\(thumb320Path)"
            if AuthMediaImageCache.image(forKey: smallKey) == nil {
                AuthMediaImageCache.insert(previewImage, forKey: smallKey)
            }
        }

        guard !data.isEmpty, !thumb480Path.isEmpty, thumb480Path != canonicalPath else { return }
        let thumb480Key = "\(cacheBaseURL)|\(thumb480Path)"
        guard AuthMediaImageCache.image(forKey: thumb480Key) == nil else { return }

        // Decode off @MainActor so sending photos never blocks main-thread UI interaction.
        Task(priority: .utility) { @MainActor [weak self] in
            guard let decoded = await decodePlatformImage(from: data, maxPixelSize: 480) else { return }
            guard let self, self.baseURL == cacheBaseURL else { return }
            if AuthMediaImageCache.image(forKey: thumb480Key) == nil {
                AuthMediaImageCache.insert(decoded, forKey: thumb480Key)
            }
        }
    }

    func loadCachedOutboxAttachmentData(forMediaPath path: String) -> Data? {
        guard let mediaId = MessageOutboxLogic.extractMediaId(fromPath: path) else { return nil }
        for entries in botOutbox.values {
            for entry in entries {
                if let ref = entry.attachments.first(where: { $0.mediaId == mediaId }),
                   let data = messageOutbox.loadAttachmentData(localFileName: ref.localFileName) {
                    return data
                }
            }
        }
        for entries in taskOutbox.values {
            for entry in entries {
                if let ref = entry.attachments.first(where: { $0.mediaId == mediaId }),
                   let data = messageOutbox.loadAttachmentData(localFileName: ref.localFileName) {
                    return data
                }
            }
        }
        return nil
    }

    private func upsertLocalBotBubble(_ entry: OutboxEntry) {
        // Pure projection: msgs[botId] stores durable messages only; notify timeline cache to re-project.
        _ = entry
        messageUpdateSeq += 1
    }

    private func removeLocalBotBubble(botId: String, clientMsgId: String) {
        _ = botId
        _ = clientMsgId
        messageUpdateSeq += 1
    }

    func sendBotMessageWithOutbox(
        botId: String,
        text: String,
        attachments: [PendingAttachment] = [],
        mode: String? = nil,
        replyTo: MessageReplyTo? = nil,
        forward: PendingForward? = nil
    ) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let clientMsgId = MessageOutboxLogic.makeClientMsgId()
        let persisted = persistOutboxAttachments(attachments, clientMsgId: clientMsgId)
        guard !trimmed.isEmpty || !persisted.mediaIds.isEmpty || forward != nil else { return }

        let entry = OutboxEntry(
            clientMsgId: clientMsgId,
            scope: currentOutboxScope,
            targetKind: "bot",
            targetId: botId,
            botId: botId,
            text: trimmed,
            mediaIds: persisted.mediaIds,
            media: persisted.media,
            attachments: persisted.refs,
            mode: mode,
            replyTo: forward != nil ? nil : replyTo,
            forward: forward,
            status: .sending,
            error: nil,
            createdAt: formatISO(Date())
        )
        var list = botOutbox[botId] ?? []
        list.append(entry)
        botOutbox[botId] = list
        if canPersistOutbox {
            _ = messageOutbox.upsertEntry(entry)
        }
        upsertLocalBotBubble(entry)
        cancelPendingComposerPredictionTrigger(for: botId)
        Task { @MainActor [weak self] in
            await self?.executeBotOutboxSend(entry: entry)
        }
    }

    func retryFailedBotMessage(botId: String, msg: ChatMessage) {
        let cid = (msg.clientMsgId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !cid.isEmpty {
            retryFailedBotMessage(botId: botId, clientMsgId: cid)
            return
        }
        if msg.id.hasPrefix("local_") {
            retryFailedBotMessage(botId: botId, clientMsgId: String(msg.id.dropFirst(6)))
        }
    }

    func retryFailedBotMessage(botId: String, clientMsgId: String) {
        guard !botId.isEmpty, !clientMsgId.isEmpty, !inFlightOutboxIds.contains(clientMsgId) else { return }
        let entries = loadMergedOutboxEntries(targetKind: "bot", targetId: botId, inMemory: botOutbox[botId] ?? [])
        guard let idx = entries.firstIndex(where: { $0.clientMsgId == clientMsgId }) else { return }
        var updated = entries[idx]
        updated.status = .sending
        updated.error = nil
        var nextEntries = entries
        nextEntries[idx] = updated
        botOutbox[botId] = nextEntries
        if canPersistOutbox {
            _ = messageOutbox.upsertEntry(updated)
        }
        upsertLocalBotBubble(updated)
        Task { @MainActor [weak self] in
            await self?.executeBotOutboxSend(entry: updated)
        }
    }

    func deleteFailedBotMessage(botId: String, msg: ChatMessage) {
        let cid = (msg.clientMsgId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !cid.isEmpty {
            deleteFailedBotMessage(botId: botId, clientMsgId: cid)
            return
        }
        if msg.id.hasPrefix("local_") {
            deleteFailedBotMessage(botId: botId, clientMsgId: String(msg.id.dropFirst(6)))
        }
    }

    func deleteFailedBotMessage(botId: String, clientMsgId: String) {
        guard !botId.isEmpty, !clientMsgId.isEmpty else { return }
        inFlightOutboxIds.remove(clientMsgId)
        cleanupConfirmedOutboxEntries(
            clientMsgIds: [clientMsgId],
            scope: currentOutboxScope,
            targetKind: "bot",
            targetId: botId
        )
        removeLocalBotBubble(botId: botId, clientMsgId: clientMsgId)
    }

    private struct BotOutboxSendAck {
        var accepted: Bool?
        var appliedMode: String?
        var queueItemId: Int64?
        var messageId: String?
        var deduplicated: Bool?
    }

    private func executeBotOutboxSend(entry initialEntry: OutboxEntry) async {
        let cid = initialEntry.clientMsgId
        let botId = initialEntry.botId
        let scopeAtStart = initialEntry.scope
        guard inFlightOutboxIds.insert(cid).inserted else { return }
        defer { inFlightOutboxIds.remove(cid) }

        let result = await MessageOutboxLogic.executeSendWithAttachmentRecovery(
            entry: initialEntry,
            send: { cur -> BotOutboxSendAck in
                if let fwd = cur.forward {
                    let resp: ForwardMessageResp
                    if fwd.isMerged || !(fwd.messageIds?.isEmpty ?? true) {
                        let ids = (fwd.messageIds?.isEmpty == false) ? fwd.messageIds! : [fwd.messageId]
                        resp = try await self.forwardMessages(
                            sourceBotId: fwd.sourceBotId,
                            messageIds: ids,
                            targetBotId: cur.botId,
                            note: cur.text.isEmpty ? nil : cur.text,
                            mediaIds: cur.mediaIds,
                            mode: cur.mode,
                            clientMsgId: cur.clientMsgId
                        )
                    } else {
                        resp = try await self.forwardMessage(
                            sourceBotId: fwd.sourceBotId,
                            messageId: fwd.messageId,
                            targetBotId: cur.botId,
                            note: cur.text.isEmpty ? nil : cur.text,
                            mediaIds: cur.mediaIds,
                            mode: cur.mode,
                            clientMsgId: cur.clientMsgId
                        )
                    }
                    return BotOutboxSendAck(
                        accepted: resp.accepted,
                        appliedMode: resp.appliedMode,
                        queueItemId: resp.queueItemId,
                        messageId: resp.messageId,
                        deduplicated: resp.deduplicated
                    )
                }
                let resp = try await self.sendMessage(
                    cur.botId,
                    cur.text,
                    mediaIds: cur.mediaIds,
                    mode: cur.mode,
                    replyTo: cur.replyTo,
                    clientMsgId: cur.clientMsgId
                )
                return BotOutboxSendAck(
                    accepted: resp.accepted,
                    appliedMode: resp.appliedMode,
                    queueItemId: resp.queueItemId,
                    messageId: resp.messageId,
                    deduplicated: resp.deduplicated
                )
            },
            loadAttachmentData: { ref in
                self.messageOutbox.loadAttachmentData(localFileName: ref.localFileName)
            },
            uploadAttachment: { bid, data, filename, mimeType in
                let res = try await self.uploadAttachment(bid, data: data, filename: filename, mimeType: mimeType)
                self.seedMediaCacheForOutbox(media: res.media, data: data)
                return res
            },
            inFlightUpload: { ref in
                guard let task = self.inFlightOutboxUploads.removeValue(forKey: ref.mediaId) else { return nil }
                let res = try await task.value
                if let data = self.messageOutbox.loadAttachmentData(localFileName: ref.localFileName) {
                    self.seedMediaCacheForOutbox(media: res.media, data: data)
                }
                return res
            },
            onAttachmentsRefreshed: { refreshed in
                if self.currentOutboxScope == scopeAtStart {
                    if var list = self.botOutbox[botId],
                       let idx = list.firstIndex(where: { $0.clientMsgId == cid }) {
                        list[idx] = refreshed
                        self.botOutbox[botId] = list
                    }
                    self.upsertLocalBotBubble(refreshed)
                }
                if self.canPersistOutbox && !refreshed.scope.isEmpty {
                    _ = self.messageOutbox.upsertEntry(refreshed)
                }
            }
        )

        switch result {
        case let .succeeded(finalEntry, resp):
            guard currentOutboxScope == scopeAtStart else {
                if canPersistOutbox && !scopeAtStart.isEmpty {
                    _ = messageOutbox.removeEntries(clientMsgIds: [cid], scope: scopeAtStart, targetKind: "bot", targetId: botId)
                }
                return
            }
            let cls = MessageOutboxLogic.classifySendResponse(
                accepted: resp.accepted,
                appliedMode: resp.appliedMode,
                queueItemId: resp.queueItemId,
                messageId: resp.messageId
            )
            if cls.isInstantCommand {
                cleanupConfirmedOutboxEntries(clientMsgIds: [cid], scope: scopeAtStart, targetKind: "bot", targetId: botId)
                messageUpdateSeq += 1
                return
            }

            // Durable-only retirement check: if durable message already arrived via SSE, retire immediately.
            let localSnapshot = finalEntry.toChatMessage()
            let curList = msgs[botId] ?? []
            let alreadyHasServerMessage = curList.contains { m in
                !m.isLocalOutboxPlaceholder && !isSyntheticLocalMessage(m) && (
                    (!cls.serverMsgId.isEmpty && m.id == cls.serverMsgId) ||
                    (m.clientMsgId == cid) ||
                    (!serverSupportsClientMsgIDEcho && MessageOutboxLogic.isLegacyFallbackMatch(local: localSnapshot, remote: m))
                )
            }
            if alreadyHasServerMessage {
                cleanupConfirmedOutboxEntries(clientMsgIds: [cid], scope: scopeAtStart, targetKind: "bot", targetId: botId)
                messageUpdateSeq += 1
                return
            }

            // Remove retryable disk record (accepted items are kept in memory only until durable arrival).
            if canPersistOutbox && !scopeAtStart.isEmpty {
                _ = messageOutbox.removeEntries(clientMsgIds: [cid], scope: scopeAtStart, targetKind: "bot", targetId: botId)
            }

            if cls.isQueued {
                var acceptedEntry = finalEntry
                acceptedEntry.status = .acceptedQueued
                acceptedEntry.appliedMode = cls.appliedMode.isEmpty ? nil : cls.appliedMode
                acceptedEntry.queueItemId = cls.queueItemId > 0 ? cls.queueItemId : acceptedEntry.queueItemId
                acceptedEntry.error = nil
                if let matched = (bot(for: botId)?.queuedItems ?? []).first(where: { MessageOutboxLogic.matchesQueuedItem(acceptedEntry, item: $0) }) {
                    acceptedEntry.seenInServerQueue = true
                    if matched.id > 0 && (acceptedEntry.queueItemId ?? 0) <= 0 {
                        acceptedEntry.queueItemId = matched.id
                    }
                    if !matched.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        acceptedEntry.text = matched.text
                    }
                    if !matched.mode.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        acceptedEntry.appliedMode = matched.mode
                    }
                }
                var list = botOutbox[botId] ?? []
                if let idx = list.firstIndex(where: { $0.clientMsgId == cid }) {
                    list[idx] = acceptedEntry
                } else {
                    list.append(acceptedEntry)
                }
                botOutbox[botId] = list
                messageUpdateSeq += 1
                return
            }

            var pendingEntry = finalEntry
            pendingEntry.status = .acceptedDurablePending
            pendingEntry.appliedMode = cls.appliedMode.isEmpty ? nil : cls.appliedMode
            pendingEntry.serverMsgId = cls.serverMsgId.isEmpty ? pendingEntry.serverMsgId : cls.serverMsgId
            pendingEntry.error = nil
            var list = botOutbox[botId] ?? []
            if let idx = list.firstIndex(where: { $0.clientMsgId == cid }) {
                list[idx] = pendingEntry
            } else {
                list.append(pendingEntry)
            }
            botOutbox[botId] = list
            messageUpdateSeq += 1

            if resp.deduplicated == true {
                scheduleMessageLoadWithRetry(botId, force: true)
            }
            // Safety reconcile in case SSE message event was missed while reconnecting.
            outboxReconcileTasks[cid]?.cancel()
            outboxReconcileTasks[cid] = Task { @MainActor [weak self] in
                try? await Task.sleep(for: .milliseconds(1500))
                guard !Task.isCancelled, let self, self.currentOutboxScope == scopeAtStart else { return }
                self.outboxReconcileTasks.removeValue(forKey: cid)
                let stillPending = (self.botOutbox[botId] ?? []).contains { $0.clientMsgId == cid }
                if stillPending && self.isConnected {
                    self.scheduleMessageLoadWithRetry(botId, force: true)
                }
            }

        case let .failed(finalEntry, error):
            let existingEntry = currentOutboxScope == scopeAtStart
                ? botOutbox[botId]?.first(where: { $0.clientMsgId == cid })
                : nil
            if currentOutboxScope == scopeAtStart {
                guard let existingEntry, !existingEntry.status.isAccepted else {
                    if existingEntry == nil { messageOutbox.cleanupAttachments(for: finalEntry) }
                    return
                }
            }
            var failedEntry = finalEntry
            failedEntry.status = .failed
            failedEntry.error = errText(error, L.t("msgSendFailed"))
            if canPersistOutbox && !failedEntry.scope.isEmpty {
                _ = messageOutbox.upsertEntry(failedEntry)
            }
            guard currentOutboxScope == scopeAtStart else { return }
            var list = botOutbox[botId] ?? []
            if let idx = list.firstIndex(where: { $0.clientMsgId == cid }) {
                list[idx] = failedEntry
            } else {
                list.append(failedEntry)
            }
            botOutbox[botId] = list
            upsertLocalBotBubble(failedEntry)
        }
    }

    // MARK: - Sub-Bot Task Outbox

    func hydrateTaskOutbox(_ taskId: String) {
        guard !taskId.isEmpty else { return }
        let merged = loadMergedOutboxEntries(targetKind: "task", targetId: taskId, inMemory: taskOutbox[taskId] ?? [])
        let events = taskEvents[taskId] ?? []
        let queuedItems = tasksById[taskId]?.queuedItems
        reconcileTaskOutbox(taskId: taskId, candidateEntries: merged, events: events, queuedItems: queuedItems)
    }

    func reconcileTaskOutbox(
        taskId: String,
        candidateEntries: [OutboxEntry]? = nil,
        events: [BotTaskEvent]? = nil,
        queuedItems: [QueuedItem]? = nil
    ) {
        _ = queuedItems
        guard !taskId.isEmpty else { return }
        let entries = candidateEntries ?? (taskOutbox[taskId] ?? [])
        if entries.isEmpty { return }
        let result = MessageOutboxLogic.reconcileTaskOutbox(
            outbox: entries,
            events: events ?? [],
            queuedClientMsgIds: [],
            serverSupportsClientMsgIDEcho: serverSupportsClientMsgIDEcho
        )
        if !result.reconciledClientMsgIds.isEmpty {
            cleanupConfirmedOutboxEntries(
                clientMsgIds: result.reconciledClientMsgIds,
                scope: currentOutboxScope,
                targetKind: "task",
                targetId: taskId
            )
        }
        if result.remainingOutbox.isEmpty {
            if taskOutbox[taskId] != nil { taskOutbox.removeValue(forKey: taskId) }
        } else if taskOutbox[taskId] != result.remainingOutbox {
            taskOutbox[taskId] = result.remainingOutbox
        }
    }

    func sendTaskMessageWithOutbox(
        botId: String,
        taskId: String,
        text: String,
        attachments: [PendingAttachment] = [],
        mode: String? = nil,
        onAccepted: (@MainActor (BotTask) -> Void)? = nil
    ) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let clientMsgId = MessageOutboxLogic.makeClientMsgId()
        let persisted = persistOutboxAttachments(attachments, clientMsgId: clientMsgId)
        guard !trimmed.isEmpty || !persisted.mediaIds.isEmpty else { return }

        let entry = OutboxEntry(
            clientMsgId: clientMsgId,
            scope: currentOutboxScope,
            targetKind: "task",
            targetId: taskId,
            botId: botId,
            text: trimmed,
            mediaIds: persisted.mediaIds,
            media: persisted.media,
            attachments: persisted.refs,
            mode: mode,
            replyTo: nil,
            status: .sending,
            error: nil,
            createdAt: formatISO(Date())
        )
        var list = taskOutbox[taskId] ?? []
        list.append(entry)
        taskOutbox[taskId] = list
        if canPersistOutbox {
            _ = messageOutbox.upsertEntry(entry)
        }
        Task { @MainActor [weak self] in
            await self?.executeTaskOutboxSend(entry: entry, onAccepted: onAccepted)
        }
    }

    func retryFailedTaskMessage(
        taskId: String,
        clientMsgId: String,
        onAccepted: (@MainActor (BotTask) -> Void)? = nil
    ) {
        guard !taskId.isEmpty, !clientMsgId.isEmpty, !inFlightOutboxIds.contains(clientMsgId) else { return }
        let entries = loadMergedOutboxEntries(targetKind: "task", targetId: taskId, inMemory: taskOutbox[taskId] ?? [])
        guard let idx = entries.firstIndex(where: { $0.clientMsgId == clientMsgId }) else { return }
        var updated = entries[idx]
        updated.status = .sending
        updated.error = nil
        var nextEntries = entries
        nextEntries[idx] = updated
        taskOutbox[taskId] = nextEntries
        if canPersistOutbox {
            _ = messageOutbox.upsertEntry(updated)
        }
        Task { @MainActor [weak self] in
            await self?.executeTaskOutboxSend(entry: updated, onAccepted: onAccepted)
        }
    }

    func deleteFailedTaskMessage(taskId: String, clientMsgId: String) {
        guard !taskId.isEmpty, !clientMsgId.isEmpty else { return }
        inFlightOutboxIds.remove(clientMsgId)
        cleanupConfirmedOutboxEntries(
            clientMsgIds: [clientMsgId],
            scope: currentOutboxScope,
            targetKind: "task",
            targetId: taskId
        )
    }

    private func executeTaskOutboxSend(
        entry initialEntry: OutboxEntry,
        onAccepted: (@MainActor (BotTask) -> Void)? = nil
    ) async {
        let cid = initialEntry.clientMsgId
        let taskId = initialEntry.targetId
        let scopeAtStart = initialEntry.scope
        guard inFlightOutboxIds.insert(cid).inserted else { return }
        defer { inFlightOutboxIds.remove(cid) }

        let result = await MessageOutboxLogic.executeSendWithAttachmentRecovery(
            entry: initialEntry,
            send: { cur in
                try await self.sendToTask(
                    cur.targetId,
                    message: cur.text,
                    mediaIds: cur.mediaIds,
                    mode: cur.mode,
                    clientMsgId: cur.clientMsgId
                )
            },
            loadAttachmentData: { ref in
                self.messageOutbox.loadAttachmentData(localFileName: ref.localFileName)
            },
            uploadAttachment: { bid, data, filename, mimeType in
                let res = try await self.uploadAttachment(bid, data: data, filename: filename, mimeType: mimeType)
                self.seedMediaCacheForOutbox(media: res.media, data: data)
                return res
            },
            inFlightUpload: { ref in
                guard let task = self.inFlightOutboxUploads.removeValue(forKey: ref.mediaId) else { return nil }
                let res = try await task.value
                if let data = self.messageOutbox.loadAttachmentData(localFileName: ref.localFileName) {
                    self.seedMediaCacheForOutbox(media: res.media, data: data)
                }
                return res
            },
            onAttachmentsRefreshed: { refreshed in
                if self.currentOutboxScope == scopeAtStart,
                   var list = self.taskOutbox[taskId],
                   let idx = list.firstIndex(where: { $0.clientMsgId == cid }) {
                    list[idx] = refreshed
                    self.taskOutbox[taskId] = list
                }
                if self.canPersistOutbox && !refreshed.scope.isEmpty {
                    _ = self.messageOutbox.upsertEntry(refreshed)
                }
            }
        )

        switch result {
        case let .succeeded(finalEntry, updatedTask):
            if canPersistOutbox && !scopeAtStart.isEmpty {
                _ = messageOutbox.removeEntries(
                    clientMsgIds: [cid],
                    scope: scopeAtStart,
                    targetKind: "task",
                    targetId: taskId
                )
            }
            guard currentOutboxScope == scopeAtStart else { return }
            let cls = MessageOutboxLogic.classifySendResponse(
                accepted: true,
                appliedMode: updatedTask.appliedMode,
                queueItemId: updatedTask.queueItemId,
                messageId: nil
            )
            if cls.isQueued {
                var acceptedEntry = finalEntry
                acceptedEntry.status = .acceptedQueued
                acceptedEntry.appliedMode = cls.appliedMode.isEmpty ? nil : cls.appliedMode
                acceptedEntry.queueItemId = cls.queueItemId > 0 ? cls.queueItemId : acceptedEntry.queueItemId
                acceptedEntry.error = nil
                let existingQueued = updatedTask.queuedItems ?? tasksById[taskId]?.queuedItems ?? []
                if let matched = existingQueued.first(where: { MessageOutboxLogic.matchesQueuedItem(acceptedEntry, item: $0) }) {
                    acceptedEntry.seenInServerQueue = true
                    if matched.id > 0 && (acceptedEntry.queueItemId ?? 0) <= 0 {
                        acceptedEntry.queueItemId = matched.id
                    }
                    if !matched.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        acceptedEntry.text = matched.text
                    }
                    if !matched.mode.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        acceptedEntry.appliedMode = matched.mode
                    }
                }
                var list = taskOutbox[taskId] ?? []
                if let idx = list.firstIndex(where: { $0.clientMsgId == cid }) {
                    list[idx] = acceptedEntry
                } else {
                    list.append(acceptedEntry)
                }
                taskOutbox[taskId] = list
                onAccepted?(updatedTask)
                return
            }
            var pendingEntry = finalEntry
            pendingEntry.status = .acceptedDurablePending
            pendingEntry.appliedMode = cls.appliedMode.isEmpty ? nil : cls.appliedMode
            pendingEntry.error = nil
            var list = taskOutbox[taskId] ?? []
            if let idx = list.firstIndex(where: { $0.clientMsgId == cid }) {
                list[idx] = pendingEntry
            } else {
                list.append(pendingEntry)
            }
            taskOutbox[taskId] = list
            onAccepted?(updatedTask)
            let lastSeq = taskFetchedMaxSeq[taskId] ?? 0
            _ = try? await fetchTaskEvents(taskId, afterSeq: lastSeq, excludeChunks: true)

        case let .failed(finalEntry, error):
            let existingEntry = currentOutboxScope == scopeAtStart
                ? taskOutbox[taskId]?.first(where: { $0.clientMsgId == cid })
                : nil
            if currentOutboxScope == scopeAtStart {
                guard let existingEntry, !existingEntry.status.isAccepted else {
                    if existingEntry == nil { messageOutbox.cleanupAttachments(for: finalEntry) }
                    return
                }
            }
            var failedEntry = finalEntry
            failedEntry.status = .failed
            failedEntry.error = errText(error, L.t("msgSendFailed"))
            if canPersistOutbox && !failedEntry.scope.isEmpty {
                _ = messageOutbox.upsertEntry(failedEntry)
            }
            guard currentOutboxScope == scopeAtStart else { return }
            var list = taskOutbox[taskId] ?? []
            if let idx = list.firstIndex(where: { $0.clientMsgId == cid }) {
                list[idx] = failedEntry
            } else {
                list.append(failedEntry)
            }
            taskOutbox[taskId] = list
        }
    }
}
