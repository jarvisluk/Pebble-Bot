import Foundation

extension ChatMessage: ChatReadableMessage {
    var isSyntheticLocal: Bool { isSyntheticLocalMessage(self) }
}

extension HubStore {
    func messageWindow(for botId: String) -> ChatMessageWindowState {
        messageWindows[botId] ?? ChatMessageWindowState()
    }

    func updateMessageWindowFromLatest(
        _ botId: String,
        hasMoreBefore: Bool?,
        hasMoreAfter: Bool?,
        oldestId: String?,
        newestId: String?,
        preserveHasMoreBeforeIfNil: Bool = false
    ) {
        guard !botId.isEmpty else { return }
        var win = messageWindows[botId] ?? ChatMessageWindowState()
        if let before = hasMoreBefore {
            win.hasMoreBefore = before
        } else if !preserveHasMoreBeforeIfNil && !serverSupportsMessagePagination {
            win.hasMoreBefore = false
        }
        win.hasMoreAfter = hasMoreAfter ?? false
        if !win.hasMoreAfter {
            win.detachedNewMessageCount = 0
        }
        if let oldestId, !oldestId.isEmpty {
            if !preserveHasMoreBeforeIfNil || (win.oldestId ?? "").isEmpty {
                win.oldestId = oldestId
            }
        }
        if let newestId, !newestId.isEmpty {
            win.newestId = newestId
        }
        if messageWindows[botId] != win {
            messageWindows[botId] = win
        }
    }

    @discardableResult
    func loadOlderMessages(_ botId: String, limit: Int = ChatPaginationLogic.pageSize) async -> Int {
        guard serverSupportsMessagePagination, !botId.isEmpty, !baseURL.isEmpty, isConnected else { return 0 }
        var win = messageWindow(for: botId)
        guard win.hasMoreBefore, !win.isLoadingBefore, !win.isJumpingAround else { return 0 }
        let existing = msgs[botId] ?? []
        let cursor = (win.oldestId?.isEmpty == false ? win.oldestId : nil)
            ?? ChatPaginationLogic.firstDurableServerMessageId(in: existing)
        guard let beforeId = cursor, !beforeId.isEmpty else {
            win.hasMoreBefore = false
            messageWindows[botId] = win
            return 0
        }
        let seqAtStart = connSeq
        let scopeAtStart = activeCacheScope
        let winGenAtStart = messageWindowGen[botId] ?? 0
        win.isLoadingBefore = true
        messageWindows[botId] = win
        defer {
            if connSeq == seqAtStart,
               activeCacheScope == scopeAtStart,
               (messageWindowGen[botId] ?? 0) == winGenAtStart {
                var cur = messageWindow(for: botId)
                if cur.isLoadingBefore {
                    cur.isLoadingBefore = false
                    messageWindows[botId] = cur
                }
            }
        }
        do {
            let page = try await performAPI(idempotent: true) {
                try await $0.fetchMessagesPage(botId: botId, beforeId: beforeId, limit: limit)
            }
            guard connSeq == seqAtStart,
                  activeCacheScope == scopeAtStart,
                  (messageWindowGen[botId] ?? 0) == winGenAtStart,
                  !Task.isCancelled else { return 0 }
            let incoming = page.messages ?? []
            let current = msgs[botId] ?? []
            let (merged, addedCount) = ChatPaginationLogic.mergeOlderMessages(older: incoming, existing: current)
            if addedCount > 0 {
                msgs[botId] = merged
            }
            var updated = messageWindow(for: botId)
            updated.isLoadingBefore = false
            if incoming.isEmpty || addedCount == 0 {
                updated.hasMoreBefore = false
            } else {
                updated.hasMoreBefore = page.hasMoreBefore ?? false
            }
            updated.oldestId = page.oldestId ?? ChatPaginationLogic.firstDurableServerMessageId(in: merged)
            if (updated.newestId ?? "").isEmpty {
                updated.newestId = page.newestId ?? ChatPaginationLogic.lastDurableServerMessage(in: merged)?.id
            }
            messageWindows[botId] = updated
            return addedCount
        } catch let e as HubError where e.isUnsupportedCapability {
            markUnsupported("chat.message_pagination")
            var cur = messageWindow(for: botId)
            cur.hasMoreBefore = false
            cur.isLoadingBefore = false
            messageWindows[botId] = cur
            return 0
        } catch {
            return 0
        }
    }

    @discardableResult
    func loadNewerMessages(_ botId: String, limit: Int = ChatPaginationLogic.pageSize) async -> Int {
        guard serverSupportsMessagePagination, !botId.isEmpty, !baseURL.isEmpty, isConnected else { return 0 }
        var win = messageWindow(for: botId)
        guard win.hasMoreAfter, !win.isLoadingAfter, !win.isJumpingAround else { return 0 }
        let existing = msgs[botId] ?? []
        let cursor = (win.newestId?.isEmpty == false ? win.newestId : nil)
            ?? ChatPaginationLogic.lastDurableServerMessage(in: existing)?.id
        guard let afterId = cursor, !afterId.isEmpty else {
            win.hasMoreAfter = false
            win.detachedNewMessageCount = 0
            messageWindows[botId] = win
            return 0
        }
        let seqAtStart = connSeq
        let scopeAtStart = activeCacheScope
        let winGenAtStart = messageWindowGen[botId] ?? 0
        win.isLoadingAfter = true
        messageWindows[botId] = win
        defer {
            if connSeq == seqAtStart,
               activeCacheScope == scopeAtStart,
               (messageWindowGen[botId] ?? 0) == winGenAtStart {
                var cur = messageWindow(for: botId)
                if cur.isLoadingAfter {
                    cur.isLoadingAfter = false
                    messageWindows[botId] = cur
                }
            }
        }
        do {
            let page = try await performAPI(idempotent: true) {
                try await $0.fetchMessagesPage(botId: botId, afterId: afterId, direction: "after", limit: limit)
            }
            guard connSeq == seqAtStart,
                  activeCacheScope == scopeAtStart,
                  (messageWindowGen[botId] ?? 0) == winGenAtStart,
                  !Task.isCancelled else { return 0 }
            let incoming = page.messages ?? []
            let current = msgs[botId] ?? []
            let (merged, addedCount) = ChatPaginationLogic.mergeNewerMessages(existing: current, newer: incoming)
            var updated = messageWindow(for: botId)
            updated.isLoadingAfter = false
            let stillMoreAfter = (incoming.isEmpty || addedCount == 0) ? false : (page.hasMoreAfter ?? false)
            updated.hasMoreAfter = stillMoreAfter
            updated.newestId = page.newestId ?? ChatPaginationLogic.lastDurableServerMessage(in: merged)?.id
            if (updated.oldestId ?? "").isEmpty {
                updated.oldestId = page.oldestId ?? ChatPaginationLogic.firstDurableServerMessageId(in: merged)
            }
            if !stillMoreAfter {
                updated.detachedNewMessageCount = 0
                let withOutbox = reconcileBotOutbox(botId: botId, messages: merged, queuedItems: nil)
                msgs[botId] = withOutbox
                messageWindows[botId] = updated
                messageEtags.removeValue(forKey: botId)
                messageGapBots.insert(botId)
                if online {
                    syncedMessageBots.remove(botId)
                    scheduleMessageLoadWithRetry(botId, force: false)
                }
            } else {
                if addedCount > 0 {
                    msgs[botId] = merged
                }
                messageWindows[botId] = updated
            }
            return addedCount
        } catch let e as HubError where e.isUnsupportedCapability {
            markUnsupported("chat.message_pagination")
            return 0
        } catch {
            return 0
        }
    }

    func loadMessagesAround(
        _ botId: String,
        messageId: String,
        before: Int = ChatPaginationLogic.aroundBefore,
        after: Int = ChatPaginationLogic.aroundAfter
    ) async -> Bool {
        guard serverSupportsMessagePagination, !botId.isEmpty, !messageId.isEmpty, !baseURL.isEmpty, isConnected else {
            return false
        }
        let seqAtStart = connSeq
        let scopeAtStart = activeCacheScope
        let nextGen = (messageWindowGen[botId] ?? 0) + 1
        messageWindowGen[botId] = nextGen
        var win = messageWindow(for: botId)
        win.isJumpingAround = true
        win.isLoadingBefore = false
        win.isLoadingAfter = false
        messageWindows[botId] = win
        defer {
            if connSeq == seqAtStart,
               activeCacheScope == scopeAtStart,
               (messageWindowGen[botId] ?? 0) == nextGen {
                var cur = messageWindow(for: botId)
                if cur.isJumpingAround {
                    cur.isJumpingAround = false
                    messageWindows[botId] = cur
                }
            }
        }
        do {
            let page = try await performAPI(idempotent: true) {
                try await $0.fetchMessagesPage(botId: botId, aroundId: messageId, before: before, after: after)
            }
            guard connSeq == seqAtStart,
                  activeCacheScope == scopeAtStart,
                  (messageWindowGen[botId] ?? 0) == nextGen,
                  !Task.isCancelled else { return false }
            let fetched = page.messages ?? []
            if page.anchorFound == false || fetched.isEmpty {
                return false
            }
            let hasMoreAfter = page.hasMoreAfter ?? false
            let finalMessages = hasMoreAfter ? fetched : reconcileBotOutbox(botId: botId, messages: fetched, queuedItems: nil)
            msgs[botId] = finalMessages
            hydratedMessageBots.insert(botId)
            messageEtags.removeValue(forKey: botId)
            let updated = ChatMessageWindowState(
                hasMoreBefore: page.hasMoreBefore ?? false,
                hasMoreAfter: hasMoreAfter,
                isLoadingBefore: false,
                isLoadingAfter: false,
                isJumpingAround: false,
                oldestId: page.oldestId ?? ChatPaginationLogic.firstDurableServerMessageId(in: finalMessages),
                newestId: page.newestId ?? ChatPaginationLogic.lastDurableServerMessage(in: finalMessages)?.id,
                detachedNewMessageCount: 0
            )
            messageWindows[botId] = updated
            if !hasMoreAfter {
                persistBotCacheImmediate(botId: botId, messages: finalMessages, etag: "")
            }
            return true
        } catch let e as HubError where e.isUnsupportedCapability {
            markUnsupported("chat.message_pagination")
            return false
        } catch {
            return false
        }
    }

    func returnToLatestMessages(_ botId: String) async {
        guard !botId.isEmpty else { return }
        messageWindowGen[botId] = (messageWindowGen[botId] ?? 0) + 1
        var win = messageWindow(for: botId)
        win.hasMoreAfter = false
        win.isLoadingAfter = false
        win.isLoadingBefore = false
        win.isJumpingAround = false
        win.detachedNewMessageCount = 0
        messageWindows[botId] = win
        messageEtags.removeValue(forKey: botId)
        messageGapBots.insert(botId)
        syncedMessageBots.remove(botId)
        try? await loadMessages(botId, force: true)
    }

    // MARK: - Multi-Device Read Sync

    func syncReadStatesFromBots(_ list: [BotStatus]) {
        guard serverSupportsReadSync else { return }
        let validIds = Set(list.map(\.id))
        var nextStates: [String: BotReadStateSnapshot] = [:]
        nextStates.reserveCapacity(list.count)
        var nextUnread: [String: Int] = [:]
        for b in list {
            let snap = BotReadStateSnapshot(
                unreadCount: max(0, b.unreadCount ?? 0),
                lastReadAt: b.lastReadAt,
                lastReadMsgId: b.lastReadMsgId,
                firstUnreadMsgId: b.firstUnreadMsgId,
                manualUnread: b.manualUnread == true
            )
            nextStates[b.id] = snap
            let badge = snap.effectiveUnreadBadgeCount
            if badge > 0 {
                nextUnread[b.id] = badge
            }
        }
        if botReadStates != nextStates {
            botReadStates = nextStates
        }
        if unread != nextUnread {
            unread = nextUnread
        }
        for (bid, task) in markReadTasks where !validIds.contains(bid) {
            task.cancel()
            markReadTasks.removeValue(forKey: bid)
        }
        lastReportedReadMsgId = lastReportedReadMsgId.filter { validIds.contains($0.key) }
        if !ephemeralPrefs {
            _ = PebbleNotificationBadgeStore.consumePendingBotUnread()
        }
        syncAppBadge()
    }

    func applyBotReadStateFromStatus(_ st: BotStatus) {
        guard serverSupportsReadSync else { return }
        guard st.unreadCount != nil || st.manualUnread != nil || st.lastReadMsgId != nil || st.firstUnreadMsgId != nil else { return }
        let payload = BotReadPayload(
            botId: st.id,
            lastReadAt: st.lastReadAt,
            lastReadMsgId: st.lastReadMsgId,
            firstUnreadMsgId: st.firstUnreadMsgId,
            unreadCount: max(0, st.unreadCount ?? 0),
            manualUnread: st.manualUnread
        )
        applyBotReadPayload(payload, syncBotList: false)
    }

    func applyBotReadPayload(_ payload: BotReadPayload, syncBotList: Bool = true) {
        let bid = payload.botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !bid.isEmpty else { return }
        let snap = BotReadStateSnapshot(
            unreadCount: max(0, payload.unreadCount),
            lastReadAt: payload.lastReadAt,
            lastReadMsgId: payload.lastReadMsgId,
            firstUnreadMsgId: payload.firstUnreadMsgId,
            manualUnread: payload.manualUnread == true
        )
        if botReadStates[bid] != snap {
            botReadStates[bid] = snap
        }
        if syncBotList, let idx = botIndex(for: bid) {
            var updated = bots[idx]
            updated.unreadCount = snap.unreadCount
            updated.lastReadAt = snap.lastReadAt
            updated.lastReadMsgId = snap.lastReadMsgId
            updated.firstUnreadMsgId = snap.firstUnreadMsgId
            updated.manualUnread = snap.manualUnread
            if bots[idx] != updated {
                bots[idx] = updated
            }
        }
        let badge = snap.effectiveUnreadBadgeCount
        if badge > 0 {
            if unread[bid] != badge { unread[bid] = badge }
        } else {
            if unread[bid] != nil { unread[bid] = nil }
            PushManager.shared.clearDeliveredNotifications(for: bid)
        }
        if let msgId = snap.lastReadMsgId, !msgId.isEmpty {
            lastReportedReadMsgId[bid] = msgId
        }
    }

    func scheduleMarkBotRead(_ botId: String, immediate: Bool = false) {
        let bid = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !bid.isEmpty else { return }
        guard serverSupportsReadSync else {
            if unread[bid] != nil { unread[bid] = nil }
            PushManager.shared.clearDeliveredNotifications(for: bid)
            return
        }
        let win = messageWindow(for: bid)
        let latest = ChatPaginationLogic.lastDurableServerMessage(in: msgs[bid] ?? [])
            ?? last[bid].flatMap { isSyntheticLocalMessage($0) ? nil : ($0.id, $0.createdAt) }
        guard ChatUnreadLogic.shouldSendMarkRead(
            supportsReadSync: serverSupportsReadSync,
            isConnected: isConnected && !baseURL.isEmpty,
            isDetachedHistoryWindow: win.isDetachedHistoryWindow,
            readState: botReadStates[bid],
            latestServerMsgId: latest?.id,
            lastReportedMsgId: lastReportedReadMsgId[bid]
        ) else {
            return
        }

        // Optimistically clear local badge & notifications so sidebar updates immediately.
        if unread[bid] != nil { unread[bid] = nil }
        if var st = botReadStates[bid], st.unreadCount > 0 || st.manualUnread {
            st.unreadCount = 0
            st.manualUnread = false
            st.firstUnreadMsgId = nil
            if let latest {
                st.lastReadMsgId = latest.id
                if let ts = latest.createdAt, !ts.isEmpty { st.lastReadAt = ts }
            }
            botReadStates[bid] = st
        }
        PushManager.shared.clearDeliveredNotifications(for: bid)

        markReadTasks[bid]?.cancel()
        let seqAtStart = connSeq
        let delayMs = immediate ? 0 : ChatUnreadLogic.markReadDebounceMs
        markReadTasks[bid] = Task { @MainActor [weak self] in
            if delayMs > 0 {
                try? await Task.sleep(for: .milliseconds(delayMs))
            }
            guard let self, !Task.isCancelled, self.connSeq == seqAtStart, self.isConnected, !self.baseURL.isEmpty else { return }
            self.markReadTasks.removeValue(forKey: bid)
            let curWin = self.messageWindow(for: bid)
            guard !curWin.isDetachedHistoryWindow else { return }
            let targetLatest = ChatPaginationLogic.lastDurableServerMessage(in: self.msgs[bid] ?? [])
                ?? self.last[bid].flatMap { isSyntheticLocalMessage($0) ? nil : ($0.id, $0.createdAt) }
            do {
                let payload = try await self.performAPI(idempotent: true) {
                    try await $0.markBotRead(
                        botId: bid,
                        lastReadMsgId: targetLatest?.id,
                        lastReadAt: targetLatest?.createdAt,
                        unread: false
                    )
                }
                guard self.connSeq == seqAtStart else { return }
                self.applyBotReadPayload(payload)
            } catch let e as HubError where e.isUnsupportedCapability {
                self.markUnsupported("chat.read_sync")
            } catch {
                // Non-fatal: will reconcile on next scroll/bot_status/reconnect.
            }
        }
    }

    func toggleUnreadWithSync(_ botId: String) {
        let bid = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !bid.isEmpty else { return }
        guard serverSupportsReadSync, isConnected, !baseURL.isEmpty else {
            if (unread[bid] ?? 0) > 0 { unread[bid] = nil } else { unread[bid] = 1 }
            return
        }
        let currentlyUnread = (unread[bid] ?? 0) > 0 || (botReadStates[bid]?.manualUnread == true)
        markReadTasks.removeValue(forKey: bid)?.cancel()
        let seqAtStart = connSeq
        if currentlyUnread {
            unread[bid] = nil
            var st = botReadStates[bid] ?? BotReadStateSnapshot()
            st.unreadCount = 0
            st.manualUnread = false
            st.firstUnreadMsgId = nil
            botReadStates[bid] = st
            PushManager.shared.clearDeliveredNotifications(for: bid)
            Task { @MainActor [weak self] in
                guard let self, self.connSeq == seqAtStart else { return }
                do {
                    let payload = try await self.performAPI(idempotent: true) {
                        try await $0.markBotRead(botId: bid, lastReadMsgId: nil, lastReadAt: nil, unread: false)
                    }
                    guard self.connSeq == seqAtStart else { return }
                    self.applyBotReadPayload(payload)
                } catch let e as HubError where e.isUnsupportedCapability {
                    self.markUnsupported("chat.read_sync")
                } catch {}
            }
        } else {
            unread[bid] = 1
            var st = botReadStates[bid] ?? BotReadStateSnapshot()
            st.manualUnread = true
            botReadStates[bid] = st
            Task { @MainActor [weak self] in
                guard let self, self.connSeq == seqAtStart else { return }
                do {
                    let payload = try await self.performAPI(idempotent: true) {
                        try await $0.markBotRead(botId: bid, lastReadMsgId: nil, lastReadAt: nil, unread: true)
                    }
                    guard self.connSeq == seqAtStart else { return }
                    self.applyBotReadPayload(payload)
                } catch let e as HubError where e.isUnsupportedCapability {
                    self.markUnsupported("chat.read_sync")
                } catch {}
            }
        }
    }

    func setChatAtBottom(_ botId: String, atBottom: Bool) {
        guard !botId.isEmpty else { return }
        let prev = isChatAtBottom[botId] ?? false
        isChatAtBottom[botId] = atBottom
        if atBottom && !prev && isAppActive && activeChat == botId {
            scheduleMarkBotRead(botId)
        }
    }

    // MARK: - Active Session Presence

    var effectiveVisibleActiveChatId: String? {
        guard let lastOwner = derivedCache.activeChatOwners.last else {
            return isMainChatOccludedByStage ? nil : activeChat
        }
        if isMainChatOccludedByStage && !lastOwner.inSidebar {
            return nil
        }
        return lastOwner.botId
    }

    func setMainChatOccludedByStage(_ occluded: Bool) {
        guard isMainChatOccludedByStage != occluded else { return }
        isMainChatOccludedByStage = occluded
        refreshPresence()
    }

    func refreshPresence(force: Bool = false) {
        let connected = isConnected && !baseURL.isEmpty
        let desired = PresenceLifecyclePolicy.desiredState(
            isConnected: connected,
            supportsReadSync: serverSupportsReadSync,
            isAppActive: isAppActive,
            isMainWindowOpen: isMainWindowOpen,
            activeChatId: effectiveVisibleActiveChatId
        )
        if PresenceLifecyclePolicy.shouldRunHeartbeat(for: desired, isConnected: connected, supportsReadSync: serverSupportsReadSync) {
            startPresenceHeartbeatIfNeeded()
        } else {
            presenceHeartbeatTask?.cancel()
            presenceHeartbeatTask = nil
        }
        guard connected, serverSupportsReadSync else {
            if !connected {
                presenceLastSentState = nil
                presenceLastSentAt = nil
            }
            return
        }
        let now = Date().timeIntervalSinceReferenceDate
        guard PresenceLifecyclePolicy.shouldSendUpdate(
            previousSent: presenceLastSentState,
            desired: desired,
            lastSentAt: presenceLastSentAt,
            now: now,
            force: force
        ) else { return }
        sendPresenceSnapshot(desired, at: now)
    }

    func stopPresenceHeartbeat(sendIdleIfFocused: Bool = false) {
        presenceHeartbeatTask?.cancel()
        presenceHeartbeatTask = nil
        if sendIdleIfFocused,
           presenceLastSentState?.focused == true,
           !baseURL.isEmpty,
           serverSupportsReadSync {
            let url = baseURL
            let tok = authToken
            let cid = presenceClientId
            let devId = platformPresenceDeviceId
            let plat = platformDiagSource
            Task {
                try? await APIClient(base: url, token: tok).putPresence(
                    clientId: cid,
                    deviceId: devId,
                    platform: plat,
                    activeBotId: "",
                    focused: false
                )
            }
        }
        presenceLastSentState = nil
        presenceLastSentAt = nil
    }

    private func startPresenceHeartbeatIfNeeded() {
        guard presenceHeartbeatTask == nil else { return }
        let seqAtStart = connSeq
        presenceHeartbeatTask = Task { @MainActor [weak self] in
            let intervalNs = UInt64(PresenceLifecyclePolicy.heartbeatIntervalSeconds * 1_000_000_000)
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: intervalNs)
                guard let self, !Task.isCancelled, self.connSeq == seqAtStart else { return }
                let connected = self.isConnected && !self.baseURL.isEmpty
                let desired = PresenceLifecyclePolicy.desiredState(
                    isConnected: connected,
                    supportsReadSync: self.serverSupportsReadSync,
                    isAppActive: self.isAppActive,
                    isMainWindowOpen: self.isMainWindowOpen,
                    activeChatId: self.effectiveVisibleActiveChatId
                )
                guard PresenceLifecyclePolicy.shouldRunHeartbeat(for: desired, isConnected: connected, supportsReadSync: self.serverSupportsReadSync) else {
                    self.presenceHeartbeatTask = nil
                    return
                }
                self.sendPresenceSnapshot(desired, at: Date().timeIntervalSinceReferenceDate)
            }
        }
    }

    private func sendPresenceSnapshot(_ snapshot: PresenceStateSnapshot, at now: TimeInterval) {
        presenceLastSentState = snapshot
        presenceLastSentAt = now
        let seqAtStart = connSeq
        let url = baseURL
        let tok = authToken
        let cid = presenceClientId
        let devId = platformPresenceDeviceId
        let plat = platformDiagSource
        Task { @MainActor [weak self] in
            guard let self, self.connSeq == seqAtStart, !url.isEmpty else { return }
            do {
                try await APIClient(base: url, token: tok).putPresence(
                    clientId: cid,
                    deviceId: devId,
                    platform: plat,
                    activeBotId: snapshot.activeBotId,
                    focused: snapshot.focused
                )
            } catch let e as HubError where e.isUnsupportedCapability {
                guard self.connSeq == seqAtStart else { return }
                self.markUnsupported("chat.read_sync")
                self.presenceHeartbeatTask?.cancel()
                self.presenceHeartbeatTask = nil
            } catch {
                // Best-effort heartbeat; next state transition or 20s tick retries.
            }
        }
    }

    // MARK: - Global Message Search

    func searchGlobalMessages(
        query: String,
        limit: Int = 20,
        before: String? = nil,
        botId: String? = nil,
        maxChars: Int = 140
    ) async throws -> ChatHistorySearchResp {
        do {
            return try await performAPI(idempotent: true) {
                try await $0.searchGlobalMessages(
                    query: query,
                    limit: limit,
                    before: before,
                    botId: botId,
                    maxChars: maxChars
                )
            }
        } catch let e as HubError where e.isUnsupportedCapability {
            markUnsupported("chat.global_search")
            throw e
        }
    }

    func resetTelegramP0BotState(_ botId: String) {
        messageWindows.removeValue(forKey: botId)
        messageWindowGen.removeValue(forKey: botId)
        botReadStates.removeValue(forKey: botId)
        markReadTasks.removeValue(forKey: botId)?.cancel()
        lastReportedReadMsgId.removeValue(forKey: botId)
        isChatAtBottom.removeValue(forKey: botId)
    }

    func resetAllTelegramP0State(keepValidBotIds validIds: Set<String>? = nil) {
        if let validIds {
            messageWindows = messageWindows.filter { validIds.contains($0.key) }
            messageWindowGen = messageWindowGen.filter { validIds.contains($0.key) }
            botReadStates = botReadStates.filter { validIds.contains($0.key) }
            for (bid, task) in markReadTasks where !validIds.contains(bid) {
                task.cancel()
                markReadTasks.removeValue(forKey: bid)
            }
            lastReportedReadMsgId = lastReportedReadMsgId.filter { validIds.contains($0.key) }
            isChatAtBottom = isChatAtBottom.filter { validIds.contains($0.key) }
        } else {
            messageWindows = [:]
            messageWindowGen = [:]
            botReadStates = [:]
            for (_, task) in markReadTasks { task.cancel() }
            markReadTasks = [:]
            lastReportedReadMsgId = [:]
            isChatAtBottom = [:]
        }
    }
}
