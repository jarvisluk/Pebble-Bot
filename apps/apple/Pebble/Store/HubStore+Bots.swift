import Foundation
extension HubStore {
    nonisolated static let sendRequestTimeout: TimeInterval = 20
    func applyBotPreviews(from list: [BotStatus]) {
        var changed = false
        for b in list {
            guard let m = b.lastMessage else { continue }; if last[b.id] == m { continue }
            let existingIsNewer: Bool = {
                guard let cur = last[b.id],
                      let curMs = fastEpochMs(cur.createdAt),
                      let inMs = fastEpochMs(m.createdAt) else { return false }
                return curMs > inMs
            }()
            if !existingIsNewer { last[b.id] = m; changed = true }
        }
        if changed { scheduleBotSnapshotPersist() }
    }
    func refreshBots() async throws {
        guard !baseURL.isEmpty else { return }; let seq = connSeq; let d: BotsResp = try await callAPI("/api/bots"); guard seq == connSeq else { return }; if serverInfo != d.server { serverInfo = d.server }; let list = ComposerPredictionLogic.reconcileBotList(d.bots ?? [], epochs: &composerPredEpochs); if bots != list { bots = list }; syncReadStatesFromBots(list); for b in list { reconcileBotOutboxFromQueuedItems(botId: b.id, queuedItems: b.queuedItems); if let pw = b.pendingWakeups { let wk = wakeupKey(targetKind: "bot", targetId: b.id); if wakeupsByTarget[wk] != pw { wakeupsByTarget[wk] = pw } } }; applyBotPreviews(from: list); syncLiveTurns(from: list); scheduleBotSnapshotPersist()
        Task { [weak self] in
            guard let self, self.connSeq == seq else { return }; _ = try? await self.loadSettings()
        }
        Task { [weak self] in
            guard let self else { return }
            await withTaskGroup(of: Void.self) { group in
                for bot in list {
                    let bid = bot.id; group.addTask { _ = try? await self.fetchBotTasks(bid, limit: 30); _ = try? await self.fetchBotRipples(bid, limit: 20) }
                }
            }
        }
    }
    var canPersistChatCache: Bool { !ephemeralPrefs && ephemeralServer == nil }; func cancelPersistTask(for botId: String) { persistCacheTasks.removeValue(forKey: botId)?.cancel() }
    func cancelAllPersistTasks() {
        for (_, task) in persistCacheTasks { task.cancel() }; persistCacheTasks.removeAll(); persistBotSnapshotTask?.cancel(); persistBotSnapshotTask = nil; chatCacheHydrationTask?.cancel(); chatCacheHydrationTask = nil
    }
    func persistBotSnapshotImmediate() {
        guard canPersistChatCache, let scope = activeCacheScope, !scope.isEmpty else { return }; persistBotSnapshotTask?.cancel(); persistBotSnapshotTask = nil; let cache = chatCache; let snapshotBots = bots; let snapshotLast = last; Task { await cache.writeBotSnapshot(scope: scope, bots: snapshotBots, last: snapshotLast) }
    }
    func scheduleBotSnapshotPersist() {
        guard canPersistChatCache, let scope = activeCacheScope, !scope.isEmpty else { return }; persistBotSnapshotTask?.cancel()
        persistBotSnapshotTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 400_000_000); guard !Task.isCancelled, let self else { return }; guard self.canPersistChatCache, self.activeCacheScope == scope else { return }; self.persistBotSnapshotTask = nil; await self.chatCache.writeBotSnapshot(scope: scope, bots: self.bots, last: self.last)
        }
    }
    func prehydrateBotFromCacheSync(_ botId: String) {
        guard canPersistChatCache,
              let scope = activeCacheScope, !scope.isEmpty,
              !botId.isEmpty,
              !hydratedMessageBots.contains(botId),
              !syncedMessageBots.contains(botId) else {
            if !botId.isEmpty { hydrateBotOutbox(botId) }
            return
        }
        guard let entry = chatCache.readBotSync(scope: scope, botId: botId) else {
            hydrateBotOutbox(botId)
            return
        }
        let inMem = msgs[botId] ?? []
        let (merged, dirty) = mergeCachedWithInMemory(cached: entry.messages, inMemory: inMem)
        let withOutbox = reconcileBotOutbox(botId: botId, messages: merged, queuedItems: bot(for: botId)?.queuedItems)
        hydratedMessageBots.insert(botId)
        if !dirty && !entry.etag.isEmpty { messageEtags[botId] = entry.etag } else { messageEtags.removeValue(forKey: botId) }
        if msgs[botId] != withOutbox { msgs[botId] = withOutbox }
        prewarmRecentMarkdown(for: botId, limit: 16)
        if last[botId] == nil, let prev = pickLastPreviewMessage(from: withOutbox) { last[botId] = prev }
        if dirty { persistBotCacheImmediate(botId: botId, messages: withOutbox, etag: "") }
    }
    func flushPendingCachePersists() {
        guard canPersistChatCache, let scope = activeCacheScope, !scope.isEmpty else { return }
        let cache = chatCache
        if persistBotSnapshotTask != nil {
            persistBotSnapshotTask?.cancel()
            persistBotSnapshotTask = nil
            let snapshotBots = bots
            let snapshotLast = last
            Task { await cache.writeBotSnapshot(scope: scope, bots: snapshotBots, last: snapshotLast) }
        }
        let dirtyBotIds = Array(persistCacheTasks.keys)
        for bid in dirtyBotIds {
            persistCacheTasks.removeValue(forKey: bid)?.cancel()
            guard hydratedMessageBots.contains(bid), let latest = msgs[bid] else { continue }
            let etag = messageEtags[bid] ?? ""
            Task { await cache.writeBot(scope: scope, botId: bid, messages: latest, etag: etag) }
        }
    }
    func prehydrateCachedScope(_ scope: String) {
        guard canPersistChatCache, !scope.isEmpty else { return }; activeCacheScope = scope; guard let snap = chatCache.readBotSnapshotSync(scope: scope) else { return }; let cachedBots = sanitizeCachedBots(snap.bots); bots = cachedBots; last = snap.last
        if let activeBot = activeChat, !activeBot.isEmpty, cachedBots.contains(where: { $0.id == activeBot }) {
            prehydrateBotFromCacheSync(activeBot)
        }
    }
    func invalidateSyncedMessages(clearEtags: Bool = false) {
        syncedMessageBots.removeAll()
        if clearEtags {
            messageEtags.removeAll()
            bootstrapEtag = ""
            messageGapBots.formUnion(msgs.keys)
            if let bid = activeChat, !bid.isEmpty { messageGapBots.insert(bid) }
        }
        derivedCache.tasksFetchedAtByBot.removeAll()
        derivedCache.ripplesFetchedAtByBot.removeAll()
        derivedCache.desktopTargetsFetchedAt = nil
    }
    func cancelMessageRetry(for botId: String) {
        messageRetryTaskTokens.removeValue(forKey: botId)
        messageRetryTasks.removeValue(forKey: botId)?.cancel()
    }
    func cancelAllMessageRetries() {
        for (_, task) in messageRetryTasks { task.cancel() }
        messageRetryTasks.removeAll()
        messageRetryTaskTokens.removeAll()
    }
    func scheduleMessageLoadWithRetry(_ botId: String, force: Bool = false) {
        guard !botId.isEmpty else { return }
        cancelMessageRetry(for: botId)
        let token = UUID()
        messageRetryTaskTokens[botId] = token
        messageRetryTasks[botId] = Task { @MainActor [weak self] in
            guard let self else { return }
            await self.loadMessagesWithRetry(botId, force: force)
            if self.messageRetryTaskTokens[botId] == token {
                self.messageRetryTaskTokens.removeValue(forKey: botId)
                self.messageRetryTasks.removeValue(forKey: botId)
            }
        }
    }
    func ensureActiveChatSynced(force: Bool = false) {
        guard isConnected, !baseURL.isEmpty, let bid = activeChat, !bid.isEmpty else { return }
        if !force && syncedMessageBots.contains(bid) && hydratedMessageBots.contains(bid) && !messageGapBots.contains(bid) { return }
        if !force && loadingMessageBots.contains(bid) { return }
        scheduleMessageLoadWithRetry(bid, force: force || messageGapBots.contains(bid))
    }
    func loadMessagesWithRetry(_ botId: String, force: Bool = false) async {
        guard !botId.isEmpty else { return }
        let connSeqAtStart = connSeq
        let scopeAtStart = activeCacheScope
        var attempt = 0
        while !Task.isCancelled {
            guard connSeq == connSeqAtStart, activeCacheScope == scopeAtStart, !baseURL.isEmpty, isConnected || force else { return }
            if attempt > 0 && !force && online && syncedMessageBots.contains(botId) && hydratedMessageBots.contains(botId) && !messageGapBots.contains(botId) { return }
            do {
                try await loadMessages(botId, force: force || attempt > 0)
                return
            } catch {
                if isCancellationError(error) || Task.isCancelled { return }
                if (error as? HubError)?.unauthorized == true { return }
                guard connSeq == connSeqAtStart, activeCacheScope == scopeAtStart, !baseURL.isEmpty, isConnected || force else { return }
                guard let delayNs = MessageLoadRetryPolicy.delayNanoseconds(forAttempt: attempt) else { return }
                attempt += 1
                try? await Task.sleep(nanoseconds: delayNs)
            }
        }
    }
    func markMessageUpdated(_ msgId: String) {
        guard !msgId.isEmpty else { return }; messageUpdateSeq += 1; messageUpdatedVer[msgId] = messageUpdateSeq
        if messageUpdatedVer.count > 2000 {
            let cutoff = messageUpdateSeq - 1500; messageUpdatedVer = messageUpdatedVer.filter { $0.value > cutoff }
        }
    }
    func collectUpdatedSince(_ items: [ChatMessage], sinceVer: Int) -> Set<String> {
        guard messageUpdateSeq > sinceVer, !items.isEmpty else { return [] }; var out: Set<String> = []
        for m in items {
            if !m.id.isEmpty, (messageUpdatedVer[m.id] ?? 0) > sinceVer { out.insert(m.id) }
        }
        return out
    }
    func persistBotCacheImmediate(botId: String, messages: [ChatMessage], etag: String) {
        guard canPersistChatCache, let scope = activeCacheScope, !scope.isEmpty, !botId.isEmpty, !messageWindow(for: botId).isDetachedHistoryWindow else { return }; cancelPersistTask(for: botId); let cache = chatCache; Task { await cache.writeBot(scope: scope, botId: botId, messages: messages, etag: etag) }
    }
    func scheduleBotCachePersist(_ botId: String) {
        guard canPersistChatCache,
              let scope = activeCacheScope, !scope.isEmpty,
              !botId.isEmpty,
              !messageWindow(for: botId).isDetachedHistoryWindow,
              hydratedMessageBots.contains(botId) else { return }
        cancelPersistTask(for: botId)
        persistCacheTasks[botId] = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 300_000_000); guard !Task.isCancelled, let self else { return }
            guard self.canPersistChatCache,
                  self.activeCacheScope == scope,
                  self.hydratedMessageBots.contains(botId),
                  let latest = self.msgs[botId] else { return }
            self.persistCacheTasks.removeValue(forKey: botId); let etag = self.messageEtags[botId] ?? ""; await self.chatCache.writeBot(scope: scope, botId: botId, messages: latest, etag: etag)
        }
    }
    func scheduleBackgroundChatCacheHydration(scope: String?, bots list: [BotStatus], seq: Int) {
        chatCacheHydrationTask?.cancel()
        chatCacheHydrationTask = nil
        guard isMainWindowOpen, canPersistChatCache, let scope, !scope.isEmpty else { return }
        chatCacheHydrationTask = Task(priority: .utility) { [weak self] in
            guard let self else { return }
            await self.hydrateChatCache(scope: scope, bots: list, seq: seq)
        }
    }
    func hydrateChatCache(scope: String?, bots list: [BotStatus], seq: Int) async {
        guard canPersistChatCache, let scope, !scope.isEmpty else { return }
        let botIds = list.map(\.id)
        let pendingIds = botIds.filter { !hydratedMessageBots.contains($0) && !syncedMessageBots.contains($0) }
        if !pendingIds.isEmpty {
            let entries = await chatCache.readScope(scope, botIds: pendingIds)
            guard !Task.isCancelled, seq == connSeq, activeCacheScope == scope else { return }
            for b in list {
                if hydratedMessageBots.contains(b.id) { continue }; guard let entry = entries[b.id] else { hydrateBotOutbox(b.id); continue }; let inMem = msgs[b.id] ?? []; let (merged, dirty) = mergeCachedWithInMemory(cached: entry.messages, inMemory: inMem); let withOutbox = reconcileBotOutbox(botId: b.id, messages: merged, queuedItems: b.queuedItems); hydratedMessageBots.insert(b.id); if !dirty && !entry.etag.isEmpty { messageEtags[b.id] = entry.etag } else { messageEtags.removeValue(forKey: b.id) }; if msgs[b.id] != withOutbox { msgs[b.id] = withOutbox }; prewarmRecentMarkdown(for: b.id, limit: 8); if last[b.id] == nil, let prev = pickLastPreviewMessage(from: withOutbox) { last[b.id] = prev }; if dirty { persistBotCacheImmediate(botId: b.id, messages: withOutbox, etag: "") }
            }
        }
        guard !Task.isCancelled, seq == connSeq, activeCacheScope == scope else { return }
        let validIds = Set(botIds); let cache = chatCache; Task.detached(priority: .utility) { await cache.pruneScope(scope, validBotIds: validIds) }
    }
    func ensureBotHydratedFromCache(_ botId: String) async {
        guard canPersistChatCache,
              let scope = activeCacheScope, !scope.isEmpty,
              !botId.isEmpty,
              !hydratedMessageBots.contains(botId),
              !syncedMessageBots.contains(botId) else { return }
        let entry = await chatCache.readBot(scope: scope, botId: botId)
        guard activeCacheScope == scope,
              !hydratedMessageBots.contains(botId),
              !syncedMessageBots.contains(botId) else { return }
        guard let entry else { hydrateBotOutbox(botId); return }
        let inMem = msgs[botId] ?? []; let (merged, dirty) = mergeCachedWithInMemory(cached: entry.messages, inMemory: inMem); let withOutbox = reconcileBotOutbox(botId: botId, messages: merged, queuedItems: bot(for: botId)?.queuedItems); hydratedMessageBots.insert(botId); if !dirty && !entry.etag.isEmpty { messageEtags[botId] = entry.etag } else { messageEtags.removeValue(forKey: botId) }; if msgs[botId] != withOutbox { msgs[botId] = withOutbox }; prewarmRecentMarkdown(for: botId, limit: 16); if last[botId] == nil, let prev = pickLastPreviewMessage(from: withOutbox) { last[botId] = prev }; if dirty { persistBotCacheImmediate(botId: botId, messages: withOutbox, etag: "") }
    }
    func combineDeltaMessages(existing: [ChatMessage], delta: [ChatMessage], limit: Int = 200) -> [ChatMessage] {
        combineDeltaMessagesList(existing: existing, delta: delta, limit: limit)
    }
    func loadMessages(_ botId: String, force: Bool = false) async throws {
        await ensureBotHydratedFromCache(botId); guard !baseURL.isEmpty, isConnected || force else { return }; if !force && online && syncedMessageBots.contains(botId) && hydratedMessageBots.contains(botId) && !messageGapBots.contains(botId) { return }; let seq = (messageLoadSeq[botId] ?? 0) + 1; messageLoadSeq[botId] = seq; let connSeqAtStart = connSeq; let scopeAtStart = activeCacheScope; let sseOnlineAtStart = online; let sseGenAtStart = sseGen; let hasSyncGap = messageGapBots.contains(botId); let sentEtag = hasSyncGap ? "" : (messageEtags[botId] ?? ""); let sentAfterId = resolveMessageDeltaAfterId(etag: sentEtag, isHydrated: hydratedMessageBots.contains(botId), hasSyncGap: hasSyncGap, messages: msgs[botId] ?? []); let fetchStartUpdateSeq = messageUpdateSeq; let preFetchIds = Set((msgs[botId] ?? []).map(\.id).filter { !$0.isEmpty }); loadingMessageBots.insert(botId)
        defer {
            if messageLoadSeq[botId] == seq && connSeq == connSeqAtStart && activeCacheScope == scopeAtStart { loadingMessageBots.remove(botId) }
        }
        let res = try await performAPI { try await $0.fetchMessages(botId: botId, limit: 200, etag: sentEtag, afterId: sentAfterId) }
        guard messageLoadSeq[botId] == seq,
              connSeq == connSeqAtStart,
              activeCacheScope == scopeAtStart,
              !Task.isCancelled else { return }
        switch res {
        case .notModified:
            hydrateBotOutbox(botId)
            messageGapBots.remove(botId); hydratedMessageBots.insert(botId); if sseOnlineAtStart && online && sseGen == sseGenAtStart { syncedMessageBots.insert(botId) }; if last[botId] == nil, let cur = msgs[botId], let m = pickLastPreviewMessage(from: cur) { last[botId] = m }
            if messageSyncSeq[botId] == nil { messageSyncSeq[botId] = 1 }
        case let .modified(list, etag, isDelta, hasMoreBefore, hasMoreAfter, oldestId, newestId):
            let cur = msgs[botId] ?? []; let updatedIds = collectUpdatedSince(cur, sinceVer: fetchStartUpdateSeq); let deltaLimit = max(200, cur.count + list.count); let baseFetched = isDelta ? combineDeltaMessages(existing: cur, delta: list, limit: deltaLimit) : list; let pendingIds = acceptedPendingIds(for: botId); let (rawMerged, hasConcurrentDurableChange) = mergeFetchedMessages(fetched: baseFetched, current: cur, preFetchIds: preFetchIds, updatedIds: updatedIds, protectedIds: pendingIds.serverMsgIds, protectedClientMsgIds: pendingIds.clientMsgIds, serverSupportsClientMsgIDEcho: serverSupportsClientMsgIDEcho); let merged = reconcileBotOutbox(botId: botId, messages: rawMerged, queuedItems: nil); let effectiveEtag = hasConcurrentDurableChange ? "" : etag; if !effectiveEtag.isEmpty { messageEtags[botId] = effectiveEtag } else { messageEtags.removeValue(forKey: botId) }; messageGapBots.remove(botId); hydratedMessageBots.insert(botId); if sseOnlineAtStart && online && sseGen == sseGenAtStart { syncedMessageBots.insert(botId) }; if var live = liveMessageIds[botId], !live.isEmpty { live.formIntersection(Set(merged.map(\.id))); liveMessageIds[botId] = live.isEmpty ? nil : live }; if msgs[botId] != merged { msgs[botId] = merged }; updateMessageWindowFromLatest(botId, hasMoreBefore: hasMoreBefore, hasMoreAfter: hasMoreAfter, oldestId: oldestId ?? ChatPaginationLogic.firstDurableServerMessageId(in: merged), newestId: newestId ?? ChatPaginationLogic.lastDurableServerMessage(in: merged)?.id, preserveHasMoreBeforeIfNil: isDelta); prewarmRecentMarkdown(for: botId, limit: 16)
            if let curLive = liveTurns[botId],
               (liveTurnHandoffTasks[botId] != nil || bot(for: botId)?.isBusy != true),
               hasDurableReplyForLiveTurn(messages: merged, liveTurn: curLive) {
                liveTurnHandoffTasks.removeValue(forKey: botId)?.cancel()
                if let finished = removeLiveTurn(botId) {
                    let assistantId = durableAssistantIdForLiveTurn(messages: merged, liveTurn: finished)
                    finalizeRemovedLiveTurn(botId: botId, finished: finished, settledAssistantId: assistantId)
                }
            }
            if let m = pickLastPreviewMessage(from: merged) {
                if last[botId] != m { last[botId] = m }
            } else if let curLast = last[botId], preFetchIds.contains(curLast.id) { last.removeValue(forKey: botId) }
            messageSyncSeq[botId, default: 0] += 1; persistBotCacheImmediate(botId: botId, messages: merged, etag: effectiveEtag)
        }
        if effectiveVisibleActiveChatId == botId {
            scheduleComposerPredictionTrigger(for: botId, debounceMs: 0, resetHold: false)
        }
    }
    func loadCollabMessages(_ botId: String, peerId: String, limit: Int = 200) async throws -> [ChatMessage] {
        guard !baseURL.isEmpty else { return [] }; let d: MessagesResp = try await callAPI("/api/bots/\(enc(botId))/collab/\(enc(peerId))?limit=\(limit)"); return d.messages ?? []
    }
    func fetchMediaData(_ path: String) async throws -> Data {
        if let target = try? api.resolveRequestTarget(path, requireSameOrigin: true) {
            let key = target.url.absoluteString as NSString
            if let cached = mediaCache.object(forKey: key) { return Data(referencing: cached) }
            do {
                let data = try await rawAPI(path, requireSameOrigin: true)
                mediaCache.setObject(data as NSData, forKey: key, cost: data.count)
                return data
            } catch {
                if let local = loadCachedOutboxAttachmentData(forMediaPath: path) {
                    mediaCache.setObject(local as NSData, forKey: key, cost: local.count)
                    return local
                }
                throw error
            }
        }
        if let local = loadCachedOutboxAttachmentData(forMediaPath: path) {
            return local
        }
        let target = try api.resolveRequestTarget(path, requireSameOrigin: true)
        let key = target.url.absoluteString as NSString
        if let cached = mediaCache.object(forKey: key) { return Data(referencing: cached) }
        let data = try await rawAPI(path, requireSameOrigin: true)
        mediaCache.setObject(data as NSData, forKey: key, cost: data.count)
        return data
    }
    func fetchCommands(_ botId: String, force: Bool = false) async throws -> [SlashCommandItem] {
        guard !botId.isEmpty, !baseURL.isEmpty else { return [] }
        if !force {
            if let hit = cachedCommandsFresh(for: botId) { return hit }; if let existing = derivedCache.commandTasksByBot[botId] { return try await existing.1.value }
        }
        let token = UUID()
        let task = Task<[SlashCommandItem], Error> { @MainActor in
            let resp: CommandsResp = try await self.callAPI("/api/bots/\(enc(botId))/commands"); let list = resp.commands ?? []; self.derivedCache.commandsByBot[botId] = (fetchedAt: .now, items: list); return list
        }
        derivedCache.commandTasksByBot[botId] = (token, task)
        defer {
            if derivedCache.commandTasksByBot[botId]?.0 == token { derivedCache.commandTasksByBot.removeValue(forKey: botId) }
        }
        return try await task.value
    }
    func fetchMentions(_ botId: String, query: String) async throws -> [MentionCandidate] {
        let resp: MentionsResp = try await callAPI("/api/bots/\(enc(botId))/mentions?q=\(enc(query))"); return resp.items ?? []
    }
    func searchChatHistory(_ botId: String, query: String) async throws -> [ChatHistoryHit] {
        let resp: ChatHistorySearchResp = try await callAPI("/api/bots/\(enc(botId))/history?query=\(enc(query))&limit=\(ChatSearchLogic.limit)&maxChars=\(ChatSearchLogic.maxChars)"); return resp.hits ?? []
    }
    func uploadAttachment(_ botId: String, data: Data, filename: String, mimeType: String, onProgress: (@Sendable (Double) -> Void)? = nil) async throws -> InboundAttachmentResponse {
        do {
            return try await performAPI { try await $0.uploadAttachmentSmart(botId: botId, data: data, filename: filename, mimeType: mimeType, onProgress: onProgress) }
        } catch {
            if !isCancellationError(error) && isRetryableUploadError(error) && !managedMode && activeServer != nil {
                ClientDiagnosticsLogger.shared.log(
                    "warn",
                    category: "api",
                    "attachment upload failed over active tunnel, triggering silent reconnect and retry",
                    fields: ["botId": botId, "bytes": "\(data.count)", "error": error.localizedDescription]
                )
                await reconnect(silent: true)
                if isConnected && !baseURL.isEmpty {
                    do {
                        return try await performAPI { try await $0.uploadAttachmentSmart(botId: botId, data: data, filename: filename, mimeType: mimeType, onProgress: onProgress) }
                    } catch let retryErr {
                        if !isCancellationError(retryErr) {
                            ClientDiagnosticsLogger.shared.log(
                                "warn",
                                category: "api",
                                "attachment upload failed after reconnect",
                                fields: ["botId": botId, "bytes": "\(data.count)", "error": retryErr.localizedDescription]
                            )
                        }
                        throw retryErr
                    }
                }
            }
            if !isCancellationError(error) {
                ClientDiagnosticsLogger.shared.log(
                    "warn",
                    category: "api",
                    "attachment upload failed",
                    fields: ["botId": botId, "bytes": "\(data.count)", "error": error.localizedDescription]
                )
            }
            throw error
        }
    }
    func deleteStagedAttachment(_ botId: String, attachmentId: String) async {
        _ = try? await performAPI { await $0.deleteStagedAttachment(botId: botId, attachmentId: attachmentId); return true }
    }
    @discardableResult func sendMessage(_ botId: String, _ text: String, mediaIds: [String] = [], mode: String? = nil, replyTo: MessageReplyTo? = nil, clientMsgId: String? = nil) async throws -> TextResp {
        await waitForSilentReconnectIfNeeded()
        guard isConnected && !baseURL.isEmpty else { throw HubError(message: connState == .connecting ? L.t("connectingHost") : L.t("connFailed")) }
        let effectiveClientMsgId = (clientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false) ? clientMsgId!.trimmingCharacters(in: .whitespacesAndNewlines) : "cmsg_\(UUID().uuidString.lowercased())"
        var body: [String: Any] = ["message": text, "source": "mobile", "async": true, "clientMsgId": effectiveClientMsgId]
        if !mediaIds.isEmpty { body["mediaIds"] = mediaIds }
        if let mode, !mode.isEmpty { body["mode"] = mode }
        if let replyTo, !replyTo.messageId.isEmpty { body["replyTo"] = replyTo.jsonDictionary }
        let path = "/api/bots/\(enc(botId))/message"
        let d: TextResp = try await callAPI(path, method: "POST", body: body, timeout: Self.sendRequestTimeout)
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if (["/bots", "/status", "/reset", "/clear", "/mode", "/project"].contains(trimmed) || trimmed.hasPrefix("/mode ") || trimmed.hasPrefix("/project ")),
           let out = d.text, !out.isEmpty { pushIncoming(botId, ChatMessage(id: "cmd_\(Int(Date().timeIntervalSince1970 * 1000))", botId: botId, role: "system", from: "command", text: out, createdAt: formatISO(Date()), notice: d.notice)) }
        if trimmed == "/reset" || trimmed == "/clear" || trimmed.hasPrefix("/mode ") || trimmed.hasPrefix("/project ") { try await refreshBots() }; return d
    }
    @discardableResult func forwardMessage(
        sourceBotId: String,
        messageId: String,
        targetBotId: String,
        note: String? = nil,
        mediaIds: [String] = [],
        mode: String? = nil,
        clientMsgId: String? = nil
    ) async throws -> ForwardMessageResp {
        await waitForSilentReconnectIfNeeded()
        guard isConnected && !baseURL.isEmpty else { throw HubError(message: connState == .connecting ? L.t("connectingHost") : L.t("connFailed")) }
        let effectiveClientMsgId = (clientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false)
            ? clientMsgId!.trimmingCharacters(in: .whitespacesAndNewlines)
            : "cmsg_\(UUID().uuidString.lowercased())"
        var body: [String: Any] = [
            "targetBotId": targetBotId,
            "source": "mobile",
            "async": true,
            "clientMsgId": effectiveClientMsgId,
        ]
        if let cleanNote = note?.trimmingCharacters(in: .whitespacesAndNewlines), !cleanNote.isEmpty {
            body["note"] = cleanNote
        }
        if !mediaIds.isEmpty {
            body["mediaIds"] = mediaIds
        }
        if let mode, !mode.isEmpty {
            body["mode"] = mode
        }
        let path = "/api/bots/\(enc(sourceBotId))/messages/\(enc(messageId))/forward"
        return try await callAPI(path, method: "POST", body: body, timeout: Self.sendRequestTimeout)
    }
    @discardableResult func forwardMessages(
        sourceBotId: String,
        messageIds: [String],
        targetBotId: String,
        note: String? = nil,
        mediaIds: [String] = [],
        mode: String? = nil,
        clientMsgId: String? = nil
    ) async throws -> ForwardMessageResp {
        await waitForSilentReconnectIfNeeded()
        guard isConnected && !baseURL.isEmpty else { throw HubError(message: connState == .connecting ? L.t("connectingHost") : L.t("connFailed")) }
        let effectiveClientMsgId = (clientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false)
            ? clientMsgId!.trimmingCharacters(in: .whitespacesAndNewlines)
            : "cmsg_\(UUID().uuidString.lowercased())"
        var body: [String: Any] = [
            "messageIds": messageIds,
            "targetBotId": targetBotId,
            "source": "mobile",
            "async": true,
            "clientMsgId": effectiveClientMsgId,
        ]
        if let cleanNote = note?.trimmingCharacters(in: .whitespacesAndNewlines), !cleanNote.isEmpty {
            body["note"] = cleanNote
        }
        if !mediaIds.isEmpty {
            body["mediaIds"] = mediaIds
        }
        if let mode, !mode.isEmpty {
            body["mode"] = mode
        }
        let path = "/api/bots/\(enc(sourceBotId))/messages/forward"
        return try await callAPI(path, method: "POST", body: body, timeout: Self.sendRequestTimeout)
    }
    func deleteBotQueueItem(_ botId: String, itemId: Int64) async throws {
        let deletedCid = bot(for: botId)?.queuedItems?.first(where: { $0.id == itemId })?.clientMsgId
        _ = try await rawAPI("/api/bots/\(enc(botId))/queue/\(itemId)", method: "DELETE")
        retireBotOutboxByQueueId(botId: botId, itemId: itemId, clientMsgId: deletedCid)
        if let idx = botIndex(for: botId), var items = bots[idx].queuedItems {
            let beforeCount = items.count
            items.removeAll { $0.id == itemId }
            if items.count != beforeCount {
                bots[idx].queuedItems = items
                if let q = bots[idx].queued, q > 0 {
                    bots[idx].queued = max(items.count, q - 1)
                }
            }
        }
    }
    func updateBotQueueItem(_ botId: String, itemId: Int64, text: String) async throws {
        let editedCid = bot(for: botId)?.queuedItems?.first(where: { $0.id == itemId })?.clientMsgId
        _ = try await rawAPI("/api/bots/\(enc(botId))/queue/\(itemId)", method: "PATCH", body: ["text": text])
        updateBotOutboxTextByQueueId(botId: botId, itemId: itemId, clientMsgId: editedCid, text: text)
        if let idx = botIndex(for: botId), var items = bots[idx].queuedItems,
           let qIdx = items.firstIndex(where: { $0.id == itemId }) {
            items[qIdx].text = text
            bots[idx].queuedItems = items
        }
    }
    @discardableResult func steerBotQueueItem(_ botId: String, itemId: Int64) async throws -> String? {
        let r: TextResp = try await callAPI("/api/bots/\(enc(botId))/queue/\(itemId)/steer", method: "POST"); return r.appliedMode
    }
    func resumeBotQueue(_ botId: String) async throws {
        _ = try await rawAPI("/api/bots/\(enc(botId))/queue/resume", method: "POST")
    }
    func interruptBot(_ botId: String) async throws -> Bool {
        let r: InterruptResp = try await callAPI("/api/bots/\(enc(botId))/interrupt", method: "POST"); return r.interrupted ?? false
    }
    func resetBot(_ botId: String) async throws {
        _ = try await rawAPI("/api/bots/\(enc(botId))/reset", method: "POST"); try await refreshBots()
    }
    func rotateBot(_ botId: String) async throws {
        _ = try await rawAPI("/api/bots/\(enc(botId))/rotate", method: "POST", body: ["handoffNote": "", "defer": false]); try await refreshBots()
    }
    func botDetail(_ botId: String) async throws -> BotStatus {
        try await callAPI("/api/bots/\(enc(botId))")
    }
    func createBot(_ body: [String: Any]) async throws -> BotStatus {
        let st: BotStatus = try await callAPI("/api/bots", method: "POST", body: body); if !bots.contains(where: { $0.id == st.id }) { bots.append(st) }; scheduleBotSnapshotPersist(); return st
    }
    @discardableResult func updateBot(_ botId: String, _ body: [String: Any], sessionContext: SessionContextConfig? = nil, clearSessionContext: Bool = false, allowedProjects: [String]? = nil) async throws -> BotStatus {
        var payload = body; if let allowedProjects { payload["allowedProjects"] = allowedProjects }
        if clearSessionContext { payload["clearSessionContext"] = true } else if let sc = sessionContext {
            var scDict: [String: Any] = [:]
            if let autoRotate = sc.autoRotate { scDict["autoRotate"] = autoRotate }
            if let harnessAutoRotate = sc.harnessAutoRotate, !harnessAutoRotate.isEmpty { scDict["harnessAutoRotate"] = harnessAutoRotate }
            if let recentMessages = sc.recentMessages { scDict["recentMessages"] = recentMessages }
            if let minRotateTokens = sc.minRotateTokens { scDict["minRotateTokens"] = minRotateTokens }
            if let seedMaxChars = sc.seedMaxChars { scDict["seedMaxChars"] = seedMaxChars }
            if let fallbackTtlSec = sc.fallbackTtlSec { scDict["fallbackTtlSec"] = fallbackTtlSec }
            if let harnessDefaultTtlSec = sc.harnessDefaultTtlSec, !harnessDefaultTtlSec.isEmpty { scDict["harnessDefaultTtlSec"] = harnessDefaultTtlSec }
            if let showContextStats = sc.showContextStats { scDict["showContextStats"] = showContextStats }
            if let contextWindowTokens = sc.contextWindowTokens { scDict["contextWindowTokens"] = contextWindowTokens }
            if let autoCompactThresholdPct = sc.autoCompactThresholdPct { scDict["autoCompactThresholdPct"] = autoCompactThresholdPct }
            payload["sessionContext"] = scDict
        }
        let st: BotStatus = try await callAPI("/api/bots/\(enc(botId))", method: "PATCH", body: payload); if let i = botIndex(for: st.id) { bots[i] = st }; scheduleBotSnapshotPersist(); return st
    }
    func deleteBot(_ botId: String) async throws {
        _ = try await rawAPI("/api/bots/\(enc(botId))", method: "DELETE"); removeBotState(botId); try? await loadTrashedBots()
    }
    @discardableResult func loadTrashedBots() async throws -> [TrashedBotSummary] {
        let resp: TrashedBotsResp = try await callAPI("/api/bots/trash"); let items = resp.bots ?? []; trashedBots = items; return items
    }
    @discardableResult func restoreTrashedBot(_ botId: String) async throws -> BotStatus {
        let st: BotStatus = try await callAPI("/api/bots/trash/\(enc(botId))/restore", method: "POST"); if let idx = botIndex(for: st.id) { bots[idx] = st } else { bots.append(st) }; trashedBots.removeAll { $0.id == botId }; scheduleBotSnapshotPersist(); return st
    }
    func purgeTrashedBot(_ botId: String) async throws {
        _ = try await rawAPI("/api/bots/trash/\(enc(botId))", method: "DELETE"); trashedBots.removeAll { $0.id == botId }
    }
    @discardableResult func fetchRoutines(_ botId: String) async throws -> [RoutineItem] {
        let r: RoutinesResp = try await callAPI("/api/bots/\(enc(botId))/routines")
        let items = (r.routines ?? []).map { item -> RoutineItem in
            var copy = item; if (copy.botId ?? "").isEmpty { copy.botId = botId }; return copy
        }
        routines[botId] = items; syncBotRoutineErrorCount(botId); return items
    }
    var totalRoutineErrors: Int {
        bots.reduce(0) { $0 + $1.failingRoutineCount }
    }
    func syncBotRoutineErrorCount(_ botId: String) {
        guard let idx = botIndex(for: botId) else { return }; let items = routines[botId] ?? []
        let count = items.reduce(0) { acc, rt in
            guard rt.enabled != false else { return acc }; return acc + (rt.isErrorActive ? 1 : 0)
        }
        let next: Int? = count > 0 ? count : nil; if bots[idx].routineErrorCount != next { bots[idx].routineErrorCount = next }
    }
    @discardableResult func fetchAllRoutines() async throws -> [RoutineItem] {
        do {
            let r: RoutinesResp = try await callAPI("/api/routines"); let list = r.routines ?? []; var grouped: [String: [RoutineItem]] = [:]; for b in bots { grouped[b.id] = [] }
            for item in list {
                let bid = (item.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); guard !bid.isEmpty else { continue }; grouped[bid, default: []].append(item)
            }
            for (bid, items) in grouped { routines[bid] = items; syncBotRoutineErrorCount(bid) }
            return list
        } catch let err as HubError where err.isUnsupportedCapability {
            var all: [RoutineItem] = []
            for b in bots {
                if let items = try? await fetchRoutines(b.id) { all.append(contentsOf: items) }
            }
            return all
        }
    }
    func createRoutine(_ botId: String, _ body: [String: Any]) async throws {
        _ = try await rawAPI("/api/bots/\(enc(botId))/routines", method: "POST", body: body); try await fetchRoutines(botId)
    }
    func updateRoutine(_ botId: String, _ rid: String, _ body: [String: Any]) async throws {
        _ = try await rawAPI("/api/bots/\(enc(botId))/routines/\(enc(rid))", method: "PATCH", body: body); try await fetchRoutines(botId)
    }
    func deleteRoutine(_ botId: String, _ rid: String) async throws {
        _ = try await rawAPI("/api/bots/\(enc(botId))/routines/\(enc(rid))", method: "DELETE"); try await fetchRoutines(botId)
    }
    func runRoutine(_ botId: String, _ rid: String) async throws {
        _ = try await rawAPI("/api/bots/\(enc(botId))/routines/\(enc(rid))/run?async=1", method: "POST"); try await fetchRoutines(botId)
    }
    func ackRoutineError(_ botId: String, _ rid: String, clear: Bool = false) async throws {
        let body: [String: Any] = clear ? ["clear": true] : [:]; _ = try await rawAPI("/api/bots/\(enc(botId))/routines/\(enc(rid))/ack-error", method: "POST", body: body); try await fetchRoutines(botId)
    }
    func ackAllRoutineErrors(_ botId: String) async throws {
        _ = try await rawAPI("/api/bots/\(enc(botId))/routines/ack-errors", method: "POST", body: [:]); try await fetchRoutines(botId)
    }
    func fetchRoutineRuns(_ botId: String, _ rid: String, limit: Int = 6) async throws -> [RoutineRun] {
        let r: RunsResp = try await callAPI("/api/bots/\(enc(botId))/routine-runs?routineId=\(enc(rid))&limit=\(limit)"); return r.runs ?? []
    }
    func syncTaskLiveState(_ task: BotTask) {
        if !task.isActive || task.status != "running" { setTaskTool(task.id, nil); setTaskStreamText(task.id, nil); return }
        if let live = task.liveText, !live.isEmpty,
           live.count > (taskStreamText[task.id]?.count ?? 0) { setTaskStreamText(task.id, live) }
    }
    func upsertBotTask(_ task: BotTask, finishedSummary: String? = nil) {
        let existingList = tasks[task.botId] ?? []
        var merged = task
        if let idx = existingList.firstIndex(where: { $0.id == task.id }) {
            if merged.placement == nil { merged.placement = existingList[idx].placement }
            if merged.permissionClamp == nil { merged.permissionClamp = existingList[idx].permissionClamp }
            let prevStatus = existingList[idx].status
            if prevStatus != "running" && merged.status == "running" { setTaskStreamText(merged.id, merged.liveText ?? ""); setTaskTool(merged.id, nil) }
        }
        let list = upsertBotTaskOrdered(existingList, merged)
        tasks[merged.botId] = list; syncSingleTaskChannel(merged, botTaskList: list); syncTaskLiveState(merged); reconcileTaskOutbox(taskId: merged.id, events: taskEvents[merged.id], queuedItems: merged.queuedItems); reconcileTaskOutboxFromQueuedItems(taskId: merged.id, queuedItems: merged.queuedItems); let botName = bot(for: merged.botId)?.displayName; LiveActivityManager.shared.handleTasks(botId: merged.botId, tasks: list, botName: botName, finishedSummary: finishedSummary)
    }
    @discardableResult func fetchBotTasks(_ botId: String, kind: String? = nil, status: String? = nil, limit: Int = 50) async throws -> [BotTask] {
        let isUnfiltered = (kind ?? "").isEmpty && (status ?? "").isEmpty
        if isUnfiltered && limit == 50 {
            if let existing = tasks[botId], shouldCoalesceSubresource(fetchedAt: derivedCache.tasksFetchedAtByBot[botId]) { return existing }; if let inflight = derivedCache.taskFetchTasksByBot[botId] { return try await inflight.1.value }; let seq = (taskLoadSeq[botId] ?? 0) + 1; taskLoadSeq[botId] = seq; let token = UUID()
            let task = Task<[BotTask], Error> { @MainActor in
                let r: TasksResp = try await self.callAPI("/api/bots/\(enc(botId))/tasks?limit=\(limit)"); let list = r.tasks ?? []
                if self.taskLoadSeq[botId] == seq, !Task.isCancelled {
                    self.derivedCache.tasksFetchedAtByBot[botId] = .now; if self.tasks[botId] != list { self.tasks[botId] = list }; self.syncBotTaskChannels(for: botId, tasks: list); for tk in list { self.syncTaskLiveState(tk); self.reconcileTaskOutboxFromQueuedItems(taskId: tk.id, queuedItems: tk.queuedItems) }; let botName = self.bot(for: botId)?.displayName; LiveActivityManager.shared.handleTasks(botId: botId, tasks: list, botName: botName)
                }
                return list
            }
            derivedCache.taskFetchTasksByBot[botId] = (token, task)
            defer {
                if derivedCache.taskFetchTasksByBot[botId]?.0 == token { derivedCache.taskFetchTasksByBot.removeValue(forKey: botId) }
            }
            return try await task.value
        }
        var items = [URLQueryItem(name: "limit", value: "\(limit)")]; if let kind, !kind.isEmpty { items.append(URLQueryItem(name: "kind", value: kind)) }; if let status, !status.isEmpty { items.append(URLQueryItem(name: "status", value: status)) }; var comps = URLComponents(); comps.queryItems = items; let qs = comps.percentEncodedQuery.map { "?\($0)" } ?? ""; let r: TasksResp = try await callAPI("/api/bots/\(enc(botId))/tasks\(qs)"); return r.tasks ?? []
    }
    @discardableResult func spawnBotTask(_ botId: String, title: String? = nil, prompt: String, kind: String = "worker", deviceId: String = "local", harness: String? = nil, model: String? = nil, permissionMode: String? = nil, workdir: String? = nil, delivery: String = "receipt") async throws -> BotTask {
        var body: [String: Any] = ["prompt": prompt, "kind": kind.isEmpty ? "worker" : kind, "deviceId": deviceId.isEmpty ? "local" : deviceId, "delivery": delivery.isEmpty ? "receipt" : delivery]; if let title = title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty { body["title"] = title }; if let harness = harness?.trimmingCharacters(in: .whitespacesAndNewlines), !harness.isEmpty { body["harness"] = harness }; if let model = model?.trimmingCharacters(in: .whitespacesAndNewlines), !model.isEmpty { body["model"] = model }; if let permissionMode = permissionMode?.trimmingCharacters(in: .whitespacesAndNewlines), !permissionMode.isEmpty { body["permissionMode"] = permissionMode }; if let workdir = workdir?.trimmingCharacters(in: .whitespacesAndNewlines), !workdir.isEmpty { body["workdir"] = workdir }; let created: BotTask = try await callAPI("/api/bots/\(enc(botId))/tasks", method: "POST", body: body)
        upsertBotTask(created); return created
    }
    @discardableResult func fetchTaskEvents(_ taskId: String, afterSeq: Int64 = 0, limit: Int = 200, excludeChunks: Bool = false) async throws -> [BotTaskEvent] {
        var qs = "?limit=\(limit)"; if afterSeq > 0 { qs += "&afterSeq=\(afterSeq)" }; if excludeChunks { qs += "&excludeChunks=1" }; let r: TaskEventsResp = try await callAPI("/api/tasks/\(enc(taskId))/events\(qs)"); let incoming = r.events ?? []; if let maxIn = incoming.map(\.seq).max(), maxIn > (taskFetchedMaxSeq[taskId] ?? 0) { taskFetchedMaxSeq[taskId] = maxIn }
        if afterSeq <= 0 {
            let maxIn = incoming.map(\.seq).max() ?? 0; let extraLive = (taskEvents[taskId] ?? []).filter { $0.seq > maxIn }
            if extraLive.isEmpty { setTaskEvents(taskId, incoming) } else {
                var merged = incoming; let seen = Set(merged.map(\.seq)); for ev in extraLive where !seen.contains(ev.seq) { merged.append(ev) }; merged.sort { $0.seq < $1.seq }; setTaskEvents(taskId, merged)
            }
            let finalEvents = taskEvents[taskId] ?? []
            reconcileTaskOutbox(taskId: taskId, events: finalEvents, queuedItems: tasksById[taskId]?.queuedItems)
            return finalEvents
        }
        if !incoming.isEmpty {
            var existing = taskEvents[taskId] ?? []; let seen = Set(existing.map(\.seq)); for ev in incoming where !seen.contains(ev.seq) { existing.append(ev) }; existing.sort { $0.seq < $1.seq }; setTaskEvents(taskId, existing)
        }
        let finalEvents = taskEvents[taskId] ?? []
        reconcileTaskOutbox(taskId: taskId, events: finalEvents, queuedItems: tasksById[taskId]?.queuedItems)
        return finalEvents
    }
    @discardableResult func sendToTask(_ taskId: String, message: String, mediaIds: [String] = [], mode: String? = nil, clientMsgId: String? = nil) async throws -> BotTask {
        var body: [String: Any] = ["message": message]; if !mediaIds.isEmpty { body["mediaIds"] = mediaIds }; if let mode, !mode.isEmpty { body["mode"] = mode }; if let clientMsgId, !clientMsgId.isEmpty { body["clientMsgId"] = clientMsgId }; let updated: BotTask = try await callAPI("/api/tasks/\(enc(taskId))/send", method: "POST", body: body, timeout: Self.sendRequestTimeout); upsertBotTask(updated); return updated
    }
    @discardableResult func deleteTaskQueueItem(_ taskId: String, itemId: Int64) async throws -> BotTask {
        let deletedCid = tasksById[taskId]?.queuedItems?.first(where: { $0.id == itemId })?.clientMsgId
        let updated: BotTask = try await callAPI("/api/tasks/\(enc(taskId))/queue/\(itemId)", method: "DELETE")
        retireTaskOutboxByQueueId(taskId: taskId, itemId: itemId, clientMsgId: deletedCid)
        upsertBotTask(updated)
        return updated
    }
    @discardableResult func updateTaskQueueItem(_ taskId: String, itemId: Int64, text: String) async throws -> BotTask {
        let editedCid = tasksById[taskId]?.queuedItems?.first(where: { $0.id == itemId })?.clientMsgId
        let res: TaskQueueUpdateResp = try await callAPI("/api/tasks/\(enc(taskId))/queue/\(itemId)", method: "PATCH", body: ["text": text])
        let resolvedCid = editedCid ?? res.task.queuedItems?.first(where: { $0.id == itemId })?.clientMsgId
        updateTaskOutboxTextByQueueId(taskId: taskId, itemId: itemId, clientMsgId: resolvedCid, text: text)
        upsertBotTask(res.task)
        return res.task
    }
    @discardableResult func steerTaskQueueItem(_ taskId: String, itemId: Int64) async throws -> BotTask {
        let updated: BotTask = try await callAPI("/api/tasks/\(enc(taskId))/queue/\(itemId)/steer", method: "POST"); upsertBotTask(updated); return updated
    }
    @discardableResult func resumeTaskQueue(_ taskId: String) async throws -> BotTask {
        let updated: BotTask = try await callAPI("/api/tasks/\(enc(taskId))/queue/resume", method: "POST"); upsertBotTask(updated); return updated
    }
    @discardableResult func updateTask(_ taskId: String, _ patch: [String: Any]) async throws -> BotTask {
        let updated: BotTask = try await callAPI("/api/tasks/\(enc(taskId))", method: "PATCH", body: patch); upsertBotTask(updated); return updated
    }
    @discardableResult func cancelTask(_ taskId: String) async throws -> BotTask {
        let updated: BotTask = try await callAPI("/api/tasks/\(enc(taskId))/cancel", method: "POST"); upsertBotTask(updated); taskTools.removeValue(forKey: taskId); return updated
    }
    @discardableResult func keepWaitingTask(_ taskId: String) async throws -> BotTask {
        let updated: BotTask = try await callAPI("/api/tasks/\(enc(taskId))/keep-waiting", method: "POST"); upsertBotTask(updated); return updated
    }
    @discardableResult func redispatchTask(_ taskId: String) async throws -> BotTask {
        let spawned: BotTask = try await callAPI("/api/tasks/\(enc(taskId))/redispatch", method: "POST"); upsertBotTask(spawned); return spawned
    }
    @discardableResult func resumeInterruptedTask(_ taskId: String) async throws -> BotTask {
        let updated: BotTask = try await callAPI("/api/tasks/\(enc(taskId))/resume", method: "POST"); upsertBotTask(updated); return updated
    }
    @discardableResult func fetchTask(_ taskId: String) async throws -> BotTask {
        let fetched: BotTask = try await callAPI("/api/tasks/\(enc(taskId))"); upsertBotTask(fetched); return fetched
    }
    func fetchTaskDiff(_ taskId: String) async throws -> TaskDiffResult {
        try await callAPI("/api/tasks/\(enc(taskId))/diff")
    }
    @discardableResult func rollbackTask(_ taskId: String, removeWorktree: Bool = false) async throws -> TaskRollbackResult {
        try await callAPI("/api/tasks/\(enc(taskId))/rollback", method: "POST", body: ["removeWorktree": removeWorktree])
    }
    @discardableResult func landTask(_ taskId: String, removeWorktree: Bool = false) async throws -> TaskLandResult {
        try await callAPI("/api/tasks/\(enc(taskId))/land", method: "POST", body: ["removeWorktree": removeWorktree])
    }
    func upsertRipple(_ ripple: Ripple) {
        var list = ripples[ripple.botId] ?? []; if let idx = list.firstIndex(where: { $0.id == ripple.id }) { list[idx] = ripple } else { list.insert(ripple, at: 0) }; ripples[ripple.botId] = list
    }
    @discardableResult func fetchBotRipples(_ botId: String, status: String? = nil, limit: Int = 30) async throws -> [Ripple] {
        let isUnfiltered = (status ?? "").isEmpty
        if isUnfiltered && limit == 30 {
            if let existing = ripples[botId], shouldCoalesceSubresource(fetchedAt: derivedCache.ripplesFetchedAtByBot[botId]) { return existing }; if let inflight = derivedCache.rippleFetchTasksByBot[botId] { return try await inflight.1.value }; let seq = (rippleLoadSeq[botId] ?? 0) + 1; rippleLoadSeq[botId] = seq; let token = UUID()
            let task = Task<[Ripple], Error> { @MainActor in
                let r: RipplesResp = try await self.callAPI("/api/bots/\(enc(botId))/ripples?limit=\(limit)"); let list = r.ripples ?? []
                if self.rippleLoadSeq[botId] == seq, !Task.isCancelled {
                    self.derivedCache.ripplesFetchedAtByBot[botId] = .now; if self.ripples[botId] != list { self.ripples[botId] = list }
                }
                return list
            }
            derivedCache.rippleFetchTasksByBot[botId] = (token, task)
            defer {
                if derivedCache.rippleFetchTasksByBot[botId]?.0 == token { derivedCache.rippleFetchTasksByBot.removeValue(forKey: botId) }
            }
            return try await task.value
        }
        var items = [URLQueryItem(name: "limit", value: "\(limit)")]; if let status, !status.isEmpty { items.append(URLQueryItem(name: "status", value: status)) }; var comps = URLComponents(); comps.queryItems = items; let qs = comps.percentEncodedQuery.map { "?\($0)" } ?? ""; let r: RipplesResp = try await callAPI("/api/bots/\(enc(botId))/ripples\(qs)"); return r.ripples ?? []
    }
    @discardableResult func fetchRipple(_ rippleId: String) async throws -> Ripple {
        let r: Ripple = try await callAPI("/api/ripples/\(enc(rippleId))"); upsertRipple(r); return r
    }
    @discardableResult func updateRipple(_ rippleId: String, title: String? = nil, status: String? = nil, cleanupWorktrees: Bool? = nil) async throws -> Ripple {
        var body: [String: Any] = [:]; if let title { body["title"] = title }; if let status { body["status"] = status }; if let cleanupWorktrees { body["cleanupWorktrees"] = cleanupWorktrees }; let updated: Ripple = try await callAPI("/api/ripples/\(enc(rippleId))", method: "PATCH", body: body); upsertRipple(updated); return updated
    }
    @discardableResult func addRippleMembers(_ rippleId: String, _ body: [String: Any]) async throws -> [BotTask] {
        let resp: RippleMembersResp = try await callAPI("/api/ripples/\(enc(rippleId))/members", method: "POST", body: body); let list = resp.members ?? []; for m in list { upsertBotTask(m) }; return list
    }
    @discardableResult func fetchRipplePosts(_ rippleId: String, afterSeq: Int64 = 0, limit: Int = 300) async throws -> [RipplePost] {
        var qs = "?limit=\(limit)"; if afterSeq > 0 { qs += "&afterSeq=\(afterSeq)" }; let r: RipplePostsResp = try await callAPI("/api/ripples/\(enc(rippleId))/posts\(qs)"); let incoming = r.posts ?? []; if let maxIn = incoming.map(\.seq).max(), maxIn > (rippleFetchedMaxSeq[rippleId] ?? 0) { rippleFetchedMaxSeq[rippleId] = maxIn }
        if afterSeq <= 0 {
            let maxIn = incoming.map(\.seq).max() ?? 0; let extraLive = (ripplePosts[rippleId] ?? []).filter { $0.seq > maxIn }
            if extraLive.isEmpty { ripplePosts[rippleId] = incoming } else {
                var merged = incoming; let seen = Set(incoming.map(\.seq)); for p in extraLive where !seen.contains(p.seq) { merged.append(p) }; merged.sort { $0.seq < $1.seq }; ripplePosts[rippleId] = merged
            }
            return ripplePosts[rippleId] ?? incoming
        }
        if !incoming.isEmpty {
            var existing = ripplePosts[rippleId] ?? []; let seen = Set(existing.map(\.seq)); for p in incoming where !seen.contains(p.seq) { existing.append(p) }; existing.sort { $0.seq < $1.seq }; ripplePosts[rippleId] = existing
        }
        return ripplePosts[rippleId] ?? []
    }
    @discardableResult func postRippleBoard(_ rippleId: String, body: String, authorKind: String = "user", authorAlias: String = "user") async throws -> RipplePost {
        let post: RipplePost = try await callAPI("/api/ripples/\(enc(rippleId))/posts", method: "POST", body: ["authorKind": authorKind, "authorAlias": authorAlias, "body": body], timeout: Self.sendRequestTimeout); var existing = ripplePosts[rippleId] ?? []
        if !existing.contains(where: { $0.seq == post.seq }) {
            existing.append(post); existing.sort { $0.seq < $1.seq }; ripplePosts[rippleId] = existing
        }
        return post
    }
    @discardableResult func switchRippleMemberModel(_ rippleId: String, alias: String, harness: String? = nil, model: String? = nil, reason: String? = nil) async throws -> BotTask {
        var body: [String: Any] = [:]; if let harness = harness?.trimmingCharacters(in: .whitespacesAndNewlines), !harness.isEmpty { body["harness"] = harness }; if let model = model?.trimmingCharacters(in: .whitespacesAndNewlines), !model.isEmpty { body["model"] = model }; if let reason = reason?.trimmingCharacters(in: .whitespacesAndNewlines), !reason.isEmpty { body["reason"] = reason }; let updated: BotTask = try await callAPI("/api/ripples/\(enc(rippleId))/members/\(enc(alias))/model", method: "POST", body: body); upsertBotTask(updated); return updated
    }
    @discardableResult func landRippleMember(_ rippleId: String, alias: String, removeWorktree: Bool = false) async throws -> TaskLandResult {
        try await callAPI("/api/ripples/\(enc(rippleId))/members/\(enc(alias))/land", method: "POST", body: ["removeWorktree": removeWorktree])
    }
    @discardableResult func retireRippleMember(_ rippleId: String, alias: String, force: Bool = false) async throws -> BotTask {
        let updated: BotTask = try await callAPI("/api/ripples/\(enc(rippleId))/members/\(enc(alias))/retire", method: "POST", body: ["force": force]); upsertBotTask(updated); return updated
    }
    func listWorkspaceFiles(botId: String, path: String = "", showHidden: Bool = false) async throws -> WorkspaceListResult {
        try await performAPI { try await $0.listWorkspaceFiles(botId: botId, path: path, showHidden: showHidden) }
    }
    func readWorkspaceFile(botId: String, path: String, maxBytes: Int? = nil) async throws -> WorkspaceFileContent {
        try await performAPI { try await $0.readWorkspaceFile(botId: botId, path: path, maxBytes: maxBytes) }
    }
    func readMediaPreview(mediaURL: String, name: String? = nil, full: Bool = false) async throws -> WorkspaceFileContent {
        try await performAPI { try await $0.readMediaPreview(mediaURL: mediaURL, name: name, full: full) }
    }
    @discardableResult func fetchPinnedArtifacts(_ botId: String) async throws -> [PinnedArtifact] {
        let items = try await performAPI { try await $0.listPinnedArtifacts(botId: botId) }
        pinnedArtifacts[botId] = items
        return items
    }
    @discardableResult func pinArtifact(botId: String, path: String? = nil, mediaId: String? = nil, filename: String? = nil, title: String? = nil) async throws -> PinnedArtifact {
        let saved = try await performAPI { try await $0.pinArtifact(botId: botId, path: path, mediaId: mediaId, filename: filename, title: title) }
        var cur = (pinnedArtifacts[botId] ?? []).filter { $0.path != saved.path }
        cur.insert(saved, at: 0)
        pinnedArtifacts[botId] = cur
        return saved
    }
    func unpinArtifact(botId: String, path: String) async throws {
        try await performAPI { try await $0.unpinArtifact(botId: botId, path: path) }
        pinnedArtifacts[botId] = (pinnedArtifacts[botId] ?? []).filter { $0.path != path }
    }
    func isArtifactPinned(botId: String, path: String) -> Bool {
        (pinnedArtifacts[botId] ?? []).contains { $0.path == path }
    }
    func workspaceFileRawURL(botId: String, path: String, download: Bool = false) async throws -> URL? {
        let tk = try await performAPI { try await $0.issueWorkspaceFileTicket(botId: botId, path: path) }
        return api.workspaceFileRawURL(botId: botId, path: path, ticket: tk.ticket, download: download)
    }
    func workspaceFileImageURL(botId: String, path: String) async throws -> URL? {
        let tk = try await performAPI { try await $0.issueWorkspaceFileTicket(botId: botId, path: path) }; return api.workspaceFileRawURL(botId: botId, path: path, ticket: tk.ticket, download: false)
    }
    func downloadWorkspaceFileToTemp(botId: String, path: String, fileName: String) async throws -> URL {
        try await performAPI { try await $0.downloadWorkspaceFileToTemp(botId: botId, path: path, fileName: fileName) }
    }
    func fetchBotPreflight(_ botId: String) async throws -> RuntimePreflightResult {
        try await callAPI("/api/bots/\(enc(botId))/preflight")
    }
    @discardableResult func runBotBootstrap(_ botId: String, setupCommand: String? = nil, force: Bool = true) async throws -> RuntimeBootstrapResult {
        var body: [String: Any] = ["force": force]
        if let cmd = setupCommand?.trimmingCharacters(in: .whitespacesAndNewlines), !cmd.isEmpty {
            body["setupCommand"] = cmd
        }
        return try await callAPI("/api/bots/\(enc(botId))/bootstrap", method: "POST", body: body)
    }
    func insertIntoChat(_ text: String, botId: String? = nil) { let nextSeq = (pendingChatInsert?.seq ?? 0) + 1; pendingChatInsert = PendingChatInsert(seq: nextSeq, text: text, botId: botId) }
    func consumePendingChatInsert(seq: Int) {
        if pendingChatInsert?.seq == seq { pendingChatInsert = nil }
    }
    func wakeupKey(targetKind: String, targetId: String) -> String { "\(targetKind):\(targetId)" }
    func pendingWakeups(targetKind: String, targetId: String) -> [DeferredWakeup] {
        let key = wakeupKey(targetKind: targetKind, targetId: targetId)
        let raw: [DeferredWakeup]
        if let list = wakeupsByTarget[key] {
            raw = list
        } else if targetKind == "bot" {
            raw = bot(for: targetId)?.pendingWakeups ?? []
        } else {
            raw = []
        }
        return raw.filter(\.isActivePending)
    }
    func applyWakeupsUpdate(targetKind: String, targetId: String, wakeups: [DeferredWakeup]) {
        let key = wakeupKey(targetKind: targetKind, targetId: targetId)
        wakeupsByTarget[key] = wakeups
        if targetKind == "bot", let idx = botIndex(for: targetId) {
            if bots[idx].pendingWakeups != wakeups {
                bots[idx].pendingWakeups = wakeups
            }
        }
    }
    @discardableResult func fetchWakeups(targetKind: String, targetId: String) async throws -> [DeferredWakeup] {
        let seq = connSeq
        let list = try await performAPI { try await $0.listWakeups(targetKind: targetKind, targetId: targetId, status: "pending") }
        guard seq == connSeq else { return list }
        applyWakeupsUpdate(targetKind: targetKind, targetId: targetId, wakeups: list)
        return list
    }
    @discardableResult func createWakeup(targetKind: String, targetId: String, waitTargets: [WakeupWaitTarget]? = nil, waitMode: String? = nil, fireAt: String? = nil, timeoutAt: String? = nil, prompt: String, passSummary: Bool? = nil) async throws -> DeferredWakeup {
        let created = try await performAPI { try await $0.createWakeup(targetKind: targetKind, targetId: targetId, waitTargets: waitTargets, waitMode: waitMode, fireAt: fireAt, timeoutAt: timeoutAt, prompt: prompt, passSummary: passSummary) }
        var cur = pendingWakeups(targetKind: targetKind, targetId: targetId)
        cur.removeAll { $0.id == created.id }
        if created.isActivePending { cur.append(created) }
        applyWakeupsUpdate(targetKind: targetKind, targetId: targetId, wakeups: cur)
        return created
    }
    @discardableResult func fireWakeupNow(id: String, targetKind: String, targetId: String) async throws -> DeferredWakeup {
        let updated = try await performAPI { try await $0.fireWakeupNow(id: id) }
        var cur = pendingWakeups(targetKind: targetKind, targetId: targetId)
        cur.removeAll { $0.id == id }
        if updated.isActivePending { cur.append(updated) }
        applyWakeupsUpdate(targetKind: targetKind, targetId: targetId, wakeups: cur)
        return updated
    }
    func cancelWakeup(id: String, targetKind: String, targetId: String) async throws {
        try await performAPI { try await $0.cancelWakeup(id: id) }
        var cur = pendingWakeups(targetKind: targetKind, targetId: targetId)
        cur.removeAll { $0.id == id }
        applyWakeupsUpdate(targetKind: targetKind, targetId: targetId, wakeups: cur)
    }
}
