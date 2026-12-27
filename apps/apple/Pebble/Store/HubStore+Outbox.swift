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
            if inFlightOutboxIds.contains(entry.clientMsgId) || byId[entry.clientMsgId] == nil || entry.status == .sending {
                byId[entry.clientMsgId] = entry
            }
        }
        return order.compactMap { byId[$0] }
    }

    func hydrateBotOutbox(_ botId: String) {
        guard !botId.isEmpty else { return }
        let cur = msgs[botId] ?? []
        let reconciled = reconcileBotOutbox(botId: botId, messages: cur, queuedItems: bot(for: botId)?.queuedItems)
        if msgs[botId] != reconciled {
            msgs[botId] = reconciled
            if let lastLocal = reconciled.last(where: { $0.isLocalOutboxPlaceholder }) {
                markMessageUpdated(lastLocal.id)
            } else {
                messageUpdateSeq += 1
            }
        }
    }

    @discardableResult
    func reconcileBotOutbox(
        botId: String,
        messages: [ChatMessage],
        queuedItems: [QueuedItem]? = nil
    ) -> [ChatMessage] {
        guard !botId.isEmpty else { return messages }
        let entries = loadMergedOutboxEntries(targetKind: "bot", targetId: botId, inMemory: botOutbox[botId] ?? [])
        let queuedCids = Set((queuedItems ?? []).compactMap { item -> String? in
            let cid = (item.clientMsgId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return cid.isEmpty ? nil : cid
        })
        let result = MessageOutboxLogic.reconcileBotMessages(
            messages: messages,
            outbox: entries,
            queuedClientMsgIds: queuedCids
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
            if botOutbox[botId] != nil { botOutbox.removeValue(forKey: botId) }
        } else if botOutbox[botId] != result.remainingOutbox {
            botOutbox[botId] = result.remainingOutbox
        }
        return result.messages
    }

    func reconcileBotOutboxFromQueuedItems(botId: String, queuedItems: [QueuedItem]?) {
        guard !botId.isEmpty, let queuedItems, !queuedItems.isEmpty else { return }
        let queuedCids = Set(queuedItems.compactMap { item -> String? in
            let cid = (item.clientMsgId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return cid.isEmpty ? nil : cid
        })
        guard !queuedCids.isEmpty else { return }
        let curEntries = botOutbox[botId] ?? []
        let hasMatchInOutbox = curEntries.contains { queuedCids.contains($0.clientMsgId) }
        let curMsgs = msgs[botId] ?? []
        let hasMatchInMsgs = curMsgs.contains { m in
            m.isLocalOutboxPlaceholder && queuedCids.contains(m.clientMsgId ?? "")
        }
        guard hasMatchInOutbox || hasMatchInMsgs else { return }
        let nextMsgs = reconcileBotOutbox(botId: botId, messages: curMsgs, queuedItems: queuedItems)
        if msgs[botId] != nextMsgs {
            msgs[botId] = nextMsgs
            messageUpdateSeq += 1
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

        let list = msgs[botId] ?? []
        if let idx = MessageOutboxLogic.findMatchingLocalPlaceholderIndex(in: list, forIncoming: msg) {
            if let matchedCid = MessageOutboxLogic.normalizedClientMsgId(of: list[idx]), !matchedCid.isEmpty {
                cleanedCids.insert(matchedCid)
            }
            var next: [ChatMessage] = []
            next.reserveCapacity(list.count)
            for (i, item) in list.enumerated() {
                if i == idx {
                    next.append(msg)
                } else if item.isLocalOutboxPlaceholder,
                          let itemCid = MessageOutboxLogic.normalizedClientMsgId(of: item),
                          cleanedCids.contains(itemCid) {
                    continue
                } else {
                    next.append(item)
                }
            }
            if !cleanedCids.isEmpty {
                cleanupConfirmedOutboxEntries(
                    clientMsgIds: cleanedCids,
                    scope: currentOutboxScope,
                    targetKind: "bot",
                    targetId: botId
                )
            }
            msgs[botId] = next
            if !msg.id.isEmpty {
                liveMessageIds[botId, default: []].insert(msg.id)
                markMessageUpdated(msg.id)
            } else {
                messageUpdateSeq += 1
            }
            messageEtags.removeValue(forKey: botId)
            scheduleBotCachePersist(botId)
            return true
        }

        // Even when the local placeholder is not currently in `msgs[botId]`, clean up any matching outbox entry
        // (exact clientMsgId or legacy fallback) so it cannot reappear on subsequent hydration.
        if rawCid.isEmpty, msg.role == "user", let entries = botOutbox[botId], !entries.isEmpty {
            if let sendingMatch = entries.first(where: { $0.status != .failed && MessageOutboxLogic.isLegacyFallbackMatch(local: $0.toChatMessage(), remote: msg) }) {
                cleanedCids.insert(sendingMatch.clientMsgId)
            } else if let failedMatch = entries.first(where: { $0.status == .failed && MessageOutboxLogic.isLegacyFallbackMatch(local: $0.toChatMessage(), remote: msg) }) {
                cleanedCids.insert(failedMatch.clientMsgId)
            }
        }
        if !cleanedCids.isEmpty {
            cleanupConfirmedOutboxEntries(
                clientMsgIds: cleanedCids,
                scope: currentOutboxScope,
                targetKind: "bot",
                targetId: botId
            )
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
        let paths = [media.url, media.thumbURL(320), media.thumbURL(480)]
        let decodedImage: PlatformImage? = media.isImage ? (previewImage ?? decodePlatformImageSync(from: data, maxPixelSize: 1024)) : nil
        for path in paths where !path.isEmpty {
            if let target = try? api.resolveRequestTarget(path, requireSameOrigin: true) {
                let key = target.url.absoluteString as NSString
                mediaCache.setObject(data as NSData, forKey: key, cost: data.count)
            }
            if let decodedImage {
                AuthMediaImageCache.insert(decodedImage, forKey: "\(baseURL)|\(path)")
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
        let bubble = entry.toChatMessage()
        var list = msgs[entry.botId] ?? []
        if let idx = list.firstIndex(where: { $0.id == bubble.id || ($0.isLocalOutboxPlaceholder && $0.clientMsgId == entry.clientMsgId) }) {
            list[idx] = bubble
        } else {
            insertMessageOrdered(&list, bubble)
        }
        msgs[entry.botId] = list
        markMessageUpdated(bubble.id)
    }

    private func removeLocalBotBubble(botId: String, clientMsgId: String) {
        let localId = OutboxEntry.localMessageId(for: clientMsgId)
        guard var list = msgs[botId] else { return }
        let beforeCount = list.count
        list.removeAll { $0.id == localId || ($0.isLocalOutboxPlaceholder && $0.clientMsgId == clientMsgId) }
        if list.count != beforeCount {
            msgs[botId] = list
            messageUpdateSeq += 1
        }
    }

    func sendBotMessageWithOutbox(
        botId: String,
        text: String,
        attachments: [PendingAttachment] = [],
        mode: String? = nil,
        replyTo: MessageReplyTo? = nil
    ) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let clientMsgId = MessageOutboxLogic.makeClientMsgId()
        let persisted = persistOutboxAttachments(attachments, clientMsgId: clientMsgId)
        guard !trimmed.isEmpty || !persisted.mediaIds.isEmpty else { return }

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
            replyTo: replyTo,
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

    private func executeBotOutboxSend(entry initialEntry: OutboxEntry) async {
        let cid = initialEntry.clientMsgId
        let botId = initialEntry.botId
        let scopeAtStart = initialEntry.scope
        guard inFlightOutboxIds.insert(cid).inserted else { return }
        defer { inFlightOutboxIds.remove(cid) }

        let result = await MessageOutboxLogic.executeSendWithAttachmentRecovery(
            entry: initialEntry,
            send: { cur in
                try await self.sendMessage(
                    cur.botId,
                    cur.text,
                    mediaIds: cur.mediaIds,
                    mode: cur.mode,
                    replyTo: cur.replyTo,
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
            cleanupConfirmedOutboxEntries(
                clientMsgIds: [cid],
                scope: scopeAtStart,
                targetKind: "bot",
                targetId: botId
            )
            guard currentOutboxScope == scopeAtStart else { return }
            let appliedMode = (resp.appliedMode ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let isQueued = appliedMode == "queued" || appliedMode == "queued_front" || (resp.queueItemId ?? 0) > 0
            let isInstantCommand = resp.accepted != true && (resp.messageId ?? "").isEmpty && !isQueued
            if isQueued || isInstantCommand {
                removeLocalBotBubble(botId: botId, clientMsgId: cid)
                return
            }
            let serverMsgId = (resp.messageId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let localSnapshot = finalEntry.toChatMessage()
            let curList = msgs[botId] ?? []
            let alreadyHasServerMessage = curList.contains { m in
                !m.isLocalOutboxPlaceholder && !isSyntheticLocalMessage(m) && (
                    (!serverMsgId.isEmpty && m.id == serverMsgId) ||
                    (m.clientMsgId == cid) ||
                    MessageOutboxLogic.isLegacyFallbackMatch(local: localSnapshot, remote: m)
                )
            }
            if alreadyHasServerMessage {
                removeLocalBotBubble(botId: botId, clientMsgId: cid)
                return
            }
            if !serverMsgId.isEmpty {
                let localId = OutboxEntry.localMessageId(for: cid)
                var next = curList
                var upgraded = false
                for i in next.indices {
                    if next[i].id == localId || (next[i].isLocalOutboxPlaceholder && MessageOutboxLogic.normalizedClientMsgId(of: next[i]) == cid) {
                        var copy = next[i]
                        copy.id = serverMsgId
                        if !finalEntry.media.isEmpty { copy.media = finalEntry.media }
                        copy.sendStatus = nil
                        copy.sendError = nil
                        next[i] = copy
                        upgraded = true
                    }
                }
                if upgraded {
                    msgs[botId] = next
                    messageUpdateSeq += 1
                    messageEtags.removeValue(forKey: botId)
                    scheduleBotCachePersist(botId)
                }
                if resp.deduplicated == true {
                    scheduleMessageLoadWithRetry(botId, force: true)
                }
                return
            }
            if resp.deduplicated == true {
                scheduleMessageLoadWithRetry(botId, force: true)
            }
            // Safety reconcile in case SSE message event was missed while reconnecting or backend omitted messageId.
            outboxReconcileTasks[cid]?.cancel()
            outboxReconcileTasks[cid] = Task { @MainActor [weak self] in
                try? await Task.sleep(for: .milliseconds(1500))
                guard !Task.isCancelled, let self, self.currentOutboxScope == scopeAtStart else { return }
                self.outboxReconcileTasks.removeValue(forKey: cid)
                let stillLocal = (self.msgs[botId] ?? []).contains { m in
                    m.isLocalOutboxPlaceholder && (m.clientMsgId == cid || m.id == finalEntry.id)
                }
                if stillLocal && self.isConnected {
                    self.scheduleMessageLoadWithRetry(botId, force: true)
                }
            }

        case let .failed(finalEntry, error):
            let stillTrackedInCurrentScope = currentOutboxScope != scopeAtStart
                || (botOutbox[botId]?.contains(where: { $0.clientMsgId == cid }) ?? false)
            guard stillTrackedInCurrentScope else {
                messageOutbox.cleanupAttachments(for: finalEntry)
                return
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
        guard !taskId.isEmpty else { return }
        let entries = candidateEntries ?? (taskOutbox[taskId] ?? [])
        if entries.isEmpty { return }
        let queuedCids = Set((queuedItems ?? []).compactMap { item -> String? in
            let cid = (item.clientMsgId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return cid.isEmpty ? nil : cid
        })
        let result = MessageOutboxLogic.reconcileTaskOutbox(
            outbox: entries,
            events: events ?? [],
            queuedClientMsgIds: queuedCids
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
            } else {
                messageOutbox.cleanupAttachments(for: finalEntry)
            }
            guard currentOutboxScope == scopeAtStart else { return }
            let applied = (updatedTask.appliedMode ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if applied == "queued" || applied == "queued_front" || (updatedTask.queueItemId ?? 0) > 0 {
                cleanupConfirmedOutboxEntries(clientMsgIds: [cid], scope: scopeAtStart, targetKind: "task", targetId: taskId)
                onAccepted?(updatedTask)
                return
            }
            onAccepted?(updatedTask)
            let lastSeq = taskFetchedMaxSeq[taskId] ?? 0
            _ = try? await fetchTaskEvents(taskId, afterSeq: lastSeq, excludeChunks: true)
            cleanupConfirmedOutboxEntries(clientMsgIds: [cid], scope: scopeAtStart, targetKind: "task", targetId: taskId)

        case let .failed(finalEntry, error):
            let stillTracked = currentOutboxScope != scopeAtStart
                || (taskOutbox[taskId]?.contains(where: { $0.clientMsgId == cid }) ?? false)
            guard stillTracked else {
                messageOutbox.cleanupAttachments(for: finalEntry)
                return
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
