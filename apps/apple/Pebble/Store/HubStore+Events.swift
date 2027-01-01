import Foundation
import UserNotifications
struct PendingTurnChunkBatch {
    var turnId: String; var sessionId: String?; var turnNum: Int?; var startedAt: Int64?; var afterMessageId: String?; var chunk: String; var segSeq: Int?; var interimKind: String?; var interimText: String?; var interimOrder: Int64?; var rawSegmentsData: Data?; var textOffset: Int? = nil; var interimOffset: Int? = nil
}
@inline(__always)
private func canCoalescePendingTurnChunk(_ existing: PendingTurnChunkBatch, with incoming: PendingTurnChunkBatch) -> Bool {
    let existingLen = existing.chunk.utf16.count
    let textOk: Bool = {
        switch (existing.textOffset, incoming.textOffset) {
        case (nil, nil): return true
        case let (a?, b?): return a >= 0 && b >= 0 && (a + existingLen == b)
        default: return false
        }
    }()
    guard textOk else { return false }
    switch (existing.interimOffset, incoming.interimOffset) {
    case (nil, nil): return true
    case let (a?, b?):
        if !(existing.interimText ?? "").isEmpty || !(incoming.interimText ?? "").isEmpty {
            return false
        }
        return a >= 0 && b >= 0 && (a + existingLen == b)
    default: return false
    }
}
@inline(__always)
private func mergePendingTurnChunk(
    _ existing: inout PendingTurnChunkBatch,
    turnId: String,
    sessionId: String?,
    turnNum: Int?,
    startedAt: Int64?,
    afterMessageId: String?,
    chunk: String,
    segSeq: Int?,
    interimKind: String?,
    interimText: String?,
    interimOrder: Int64?,
    rawSegmentsData: Data?
) {
    if existing.turnId.isEmpty && !turnId.isEmpty { existing.turnId = turnId }
    if (existing.sessionId ?? "").isEmpty, let sessionId, !sessionId.isEmpty { existing.sessionId = sessionId }
    if (existing.turnNum ?? 0) <= 0, let turnNum, turnNum > 0 { existing.turnNum = turnNum }
    if (existing.startedAt ?? 0) <= 0, let startedAt, startedAt > 0 { existing.startedAt = startedAt }
    if let afterMessageId, !afterMessageId.isEmpty { existing.afterMessageId = afterMessageId }
    if !chunk.isEmpty { existing.chunk.append(chunk) }
    if let segSeq, segSeq > (existing.segSeq ?? 0) { existing.segSeq = segSeq }
    if let interimKind, !interimKind.isEmpty { existing.interimKind = interimKind }
    if let interimText, !interimText.isEmpty { existing.interimText = interimText }
    if let interimOrder, interimOrder > 0, (existing.interimOrder ?? 0) <= 0 { existing.interimOrder = interimOrder }
    if let rawSegmentsData { existing.rawSegmentsData = rawSegmentsData }
}
extension HubStore {
    var totalBadgeCount: Int { computeAppBadgeCount(unread: unread, takeoverCount: takeovers.count, approvalCount: approvals.count, questionCount: questions.count, secretCount: secrets.count) }
    func syncAppBadge(force: Bool = false) {
        guard !ephemeralPrefs else { return }; guard force || connState == .connected else { return }; PushManager.shared.setAppBadgeCount(totalBadgeCount)
    }
    func syncTakeoverActivitiesAndNotifications(_ list: [TakeoverRequest]) {
        LiveActivityManager.shared.handleTakeovers(list, bots: bots, tasksByBot: tasks)
        let activeIds = Set(list.map(\.id))
        let activeTargets = Set(list.map { LiveActivityTakeoverPlanner.normalizedTarget($0.target) })
        PushManager.shared.clearDeliveredTakeoverNotifications(keepingActiveIds: activeIds, keepingActiveTargets: activeTargets)
    }
    func mergePendingRemoteUnread(validBotIds: Set<String>? = nil) {
        guard !ephemeralPrefs else { return }; let pending = PebbleNotificationBadgeStore.consumePendingBotUnread(); guard !pending.isEmpty, !serverSupportsReadSync else { return }
        for (botId, delta) in pending where delta > 0 {
            if let validBotIds, !validBotIds.contains(botId) { continue }; if isAppActive && activeChat == botId { continue }; unread[botId, default: 0] += delta
        }
    }
    func setAppActive(_ active: Bool) {
        isAppActive = active
        refreshPresence()
        guard active else { flushPendingCachePersists(); return }
        if serverSupportsReadSync {
            if !ephemeralPrefs { _ = PebbleNotificationBadgeStore.consumePendingBotUnread() }
            if let botId = activeChat, !botId.isEmpty,
               isChatAtBottom[botId] == true,
               !messageWindow(for: botId).isDetachedHistoryWindow {
                scheduleMarkBotRead(botId)
            }
        } else {
            mergePendingRemoteUnread()
            if let botId = activeChat, !botId.isEmpty {
                if (unread[botId] ?? 0) > 0 { unread[botId] = nil }; PushManager.shared.clearDeliveredNotifications(for: botId)
            }
        }
        syncAppBadge()
    }
    func trimMemoryForBackground(aggressive: Bool = false, windowClosed: Bool = false) {
        flushPendingCachePersists()
        chatCacheHydrationTask?.cancel()
        chatCacheHydrationTask = nil
        mediaCache.removeAllObjects()
        AuthMediaImageCache.removeAll()
        MarkdownText.clearCaches()
        SyntaxHighlighter.clearCache()
        clearPlatformMarkdownCaches()
        clearBotAvatarMenuImageCache()
        clearChatErrorCache()
        clearStoreHelperCaches()
        clearFastTimeCaches()
        TaskStreamItemsCache.shared.clear()
        desktopStream.releaseIdleResources()
        URLCache.shared.removeAllCachedResponses()
        guard aggressive else { return }
        groupedModelsCache.removeAll(keepingCapacity: false)
        modelCatalogRowsCache.removeAll(keepingCapacity: false)
        modelCatalogIndexCache.removeAll(keepingCapacity: false)
        compactModelDisplayCache.removeAll(keepingCapacity: false)
        let busyBotIds = Set(bots.filter { $0.isBusy || $0.isCompacting }.map(\.id))
        let keepBotId: String? = windowClosed ? nil : activeChat
        if windowClosed && busyBotIds.isEmpty {
            msgs.removeAll(keepingCapacity: false)
            liveMessageIds.removeAll(keepingCapacity: false)
            hydratedMessageBots.removeAll(keepingCapacity: false)
            syncedMessageBots.removeAll(keepingCapacity: false)
            messageEtags.removeAll(keepingCapacity: false)
        } else {
            let evictIds = msgs.keys.filter { bid in
                bid != keepBotId && !busyBotIds.contains(bid)
            }
            for bid in evictIds {
                msgs.removeValue(forKey: bid)
                liveMessageIds.removeValue(forKey: bid)
                hydratedMessageBots.remove(bid)
                syncedMessageBots.remove(bid)
                messageEtags.removeValue(forKey: bid)
                derivedCache.removeBot(bid)
            }
        }
        let cacheToClear = chatCache
        Task(priority: .utility) {
            await cacheToClear.clearInMemoryFingerprints()
            await MainActor.run { platformReleaseMallocMemory() }
        }
        if windowClosed {
            derivedCache.activeChatOwners.removeAll(keepingCapacity: false)
            activeChat = nil
            derivedCache.trimForBackground(keepBotIds: busyBotIds)
            var activeTaskIds = Set<String>()
            for list in tasks.values {
                for tk in list where tk.status == "running" || tk.status == "queued" {
                    activeTaskIds.insert(tk.id)
                }
            }
            if activeTaskIds.isEmpty {
                taskEvents.removeAll(keepingCapacity: false)
                taskTools.removeAll(keepingCapacity: false)
                taskStreamText.removeAll(keepingCapacity: false)
                taskLiveChannels.removeAll(keepingCapacity: false)
                taskUnsequencedToolTick.removeAll(keepingCapacity: false)
                taskFetchedMaxSeq.removeAll(keepingCapacity: false)
            } else {
                taskEvents = taskEvents.filter { activeTaskIds.contains($0.key) }
                taskTools = taskTools.filter { activeTaskIds.contains($0.key) }
                taskStreamText = taskStreamText.filter { activeTaskIds.contains($0.key) }
                taskLiveChannels = taskLiveChannels.filter { activeTaskIds.contains($0.key) }
                taskUnsequencedToolTick = taskUnsequencedToolTick.filter { activeTaskIds.contains($0.key) }
                taskFetchedMaxSeq = taskFetchedMaxSeq.filter { activeTaskIds.contains($0.key) }
            }
            ripplePosts.removeAll(keepingCapacity: false)
            rippleEventSeq.removeAll(keepingCapacity: false)
            rippleFetchedMaxSeq.removeAll(keepingCapacity: false)
            projects.removeAll(keepingCapacity: false)
            projectStatuses.removeAll(keepingCapacity: false)
            projectsEtag = ""
            vaultItems.removeAll(keepingCapacity: false)
            contextStats = nil
            trashedBots.removeAll(keepingCapacity: false)
            cacheWindowProfiles.removeAll(keepingCapacity: false)
            #if os(macOS)
            MacStatusBarController.shared.clearIdleCaches()
            #endif
            hubAPISession.flush {}
        }
        platformReleaseMallocMemory()
    }
    func setActiveChat(_ botId: String?) {
        activeChat = botId
        if let botId, !botId.isEmpty { prehydrateBotFromCacheSync(botId) }
        if let botId, isAppActive, !serverSupportsReadSync {
            if unread[botId] != nil { unread[botId] = nil }; PushManager.shared.clearDeliveredNotifications(for: botId)
        }
        refreshPresence()
    }
    func clearActiveChat(ifMatching botId: String) {
        derivedCache.activeChatOwners.removeAll { $0.botId == botId }; if activeChat == botId { activeChat = derivedCache.activeChatOwners.last?.botId }; refreshPresence()
    }
    func toggleUnread(_ id: String) {
        toggleUnreadWithSync(id)
    }
    func removeBotState(_ id: String) {
        resetTelegramP0BotState(id)
        liveTurnHandoffTasks.removeValue(forKey: id)?.cancel()
        pendingTurnChunks.removeValue(forKey: id); bots.removeAll { $0.id == id }; msgs[id] = nil; liveMessageIds[id] = nil; messageSyncSeq[id] = nil; loadingMessageBots.remove(id); last[id] = nil; unread[id] = nil; setBotTool(id, nil); if let old = removeLiveTurn(id) { finalizeRemovedLiveTurn(botId: id, finished: old) }; cancelPersistTask(for: id); cancelMessageRetry(for: id); hydratedMessageBots.remove(id); syncedMessageBots.remove(id); messageGapBots.remove(id); messageEtags.removeValue(forKey: id); derivedCache.removeBot(id)
        if canPersistChatCache, let scope = activeCacheScope, !scope.isEmpty {
            let cache = chatCache; Task { await cache.deleteBot(scope: scope, botId: id) }; scheduleBotSnapshotPersist()
            messageOutbox.deleteTarget(scope: scope, targetKind: "bot", targetId: id)
        }
        if let removedOutbox = botOutbox.removeValue(forKey: id) {
            for entry in removedOutbox {
                outboxReconcileTasks.removeValue(forKey: entry.clientMsgId)?.cancel()
                inFlightOutboxIds.remove(entry.clientMsgId)
                messageOutbox.cleanupAttachments(for: entry)
            }
        }
        if let removedTasks = tasks.removeValue(forKey: id) {
            for t in removedTasks {
                pendingTaskChunks.removeValue(forKey: t.id); clearTaskLiveChannel(t.id); taskUnsequencedToolTick.removeValue(forKey: t.id); taskFetchedMaxSeq.removeValue(forKey: t.id); wakeupsByTarget.removeValue(forKey: wakeupKey(targetKind: "task", targetId: t.id))
                if let removedTaskOutbox = taskOutbox.removeValue(forKey: t.id) {
                    for entry in removedTaskOutbox {
                        inFlightOutboxIds.remove(entry.clientMsgId)
                        messageOutbox.cleanupAttachments(for: entry)
                    }
                }
                if canPersistOutbox {
                    messageOutbox.deleteTarget(scope: currentOutboxScope, targetKind: "task", targetId: t.id)
                }
            }
        }
        wakeupsByTarget.removeValue(forKey: wakeupKey(targetKind: "bot", targetId: id))
        if let removedRipples = ripples.removeValue(forKey: id) {
            for r in removedRipples { ripplePosts.removeValue(forKey: r.id); rippleEventSeq.removeValue(forKey: r.id) }
        }
    }
    func liveTurnExpandKey(botId: String, turnId: String) -> String { turnId.isEmpty ? "bot:\(botId)" : turnId }
    func liveProseExpandKey(botId: String, turnId: String, seq: Int) -> String {
        LiveProseFoldState.expandKey(botId: botId, turnId: turnId, seq: seq)
    }
    func finalizeRemovedLiveTurn(
        botId: String,
        finished: LiveTurn,
        settledAssistantId: String? = nil,
        carryAgentReplyId: String? = nil
    ) {
        let key = liveTurnExpandKey(botId: botId, turnId: finished.turnId)
        let wasTurnExpanded = expandedLiveTurnIds.remove(key) != nil
        if wasTurnExpanded, let agentReplyId = carryAgentReplyId, !agentReplyId.isEmpty {
            expandedAgentReplyIds.insert(agentReplyId)
        }
        LiveProseFoldState.finishLiveTurn(
            botId: botId,
            liveTurn: finished,
            settledAssistantId: settledAssistantId,
            expandedBubbleIds: &expandedBubbleIds
        )
    }
    func reconcileLiveTurnWithDurableMessages(botId: String, messages: [ChatMessage]) {
        if let curLive = liveTurns[botId],
           hasDurableReplyForLiveTurn(messages: messages, liveTurn: curLive) {
            liveTurnHandoffTasks.removeValue(forKey: botId)?.cancel()
            pendingTurnChunks.removeValue(forKey: botId)
            if let finished = removeLiveTurn(botId) {
                let assistantId = durableAssistantIdForLiveTurn(messages: messages, liveTurn: finished)
                finalizeRemovedLiveTurn(botId: botId, finished: finished, settledAssistantId: assistantId)
            }
            setBotTool(botId, nil)
            if let idx = botIndex(for: botId), bots[idx].isBusy, !bots[idx].isCompacting {
                let botLive = bots[idx].liveTurn
                let botLiveSettled = (botLive == nil)
                    || (botLive?.turnId == curLive.turnId && !curLive.turnId.isEmpty)
                    || hasDurableReplyForLiveTurn(messages: messages, liveTurn: botLive)
                if botLiveSettled {
                    bots[idx].busy = false
                    bots[idx].liveTurn = nil
                }
            }
            return
        }
        if let idx = botIndex(for: botId),
           bots[idx].isBusy,
           !bots[idx].isCompacting,
           let botLive = bots[idx].liveTurn,
           hasDurableReplyForLiveTurn(messages: messages, liveTurn: botLive) {
            liveTurnHandoffTasks.removeValue(forKey: botId)?.cancel()
            pendingTurnChunks.removeValue(forKey: botId)
            setBotTool(botId, nil)
            bots[idx].busy = false
            bots[idx].liveTurn = nil
        }
    }
    private func convergeStaleBusyStateForTerminalMessage(botId: String, message: ChatMessage, clearedLiveTurn: Bool) {
        guard liveTurns[botId] == nil else { return }
        guard let idx = botIndex(for: botId), bots[idx].isBusy, !bots[idx].isCompacting else { return }
        let mTurn = message.turn ?? 0
        let mSid = fastTrimWhitespace(message.sessionId ?? "")
        if !clearedLiveTurn, let botLive = bots[idx].liveTurn {
            let blSid = fastTrimWhitespace(botLive.sessionId ?? "")
            let sameOrUnscoped = blSid.isEmpty || mSid.isEmpty || blSid == mSid
            if !sameOrUnscoped { return }
            let blTurn = botLive.turn ?? 0
            if blTurn > 0 && mTurn > 0 && blTurn > mTurn { return }
        }
        if !clearedLiveTurn, mTurn > 0, let sess = bots[idx].session {
            let sSid = fastTrimWhitespace(sess.sessionId ?? sess.id ?? "")
            let sameSession = sSid.isEmpty || mSid.isEmpty || sSid == mSid
            if sameSession, let tc = sess.turnCount, tc > mTurn { return }
        }
        bots[idx].busy = false
        bots[idx].liveTurn = nil
        setBotTool(botId, nil)
    }
    func syncLiveTurns(from list: [BotStatus]) {
        flushAllPendingTurnChunks(); let validIds = Set(list.map(\.id))
        for key in Array(liveTurns.keys) where !validIds.contains(key) {
            if let old = removeLiveTurn(key) { finalizeRemovedLiveTurn(botId: key, finished: old) }
        }
        for st in list {
            if !st.isBusy || st.isCompacting {
                setBotTool(st.id, nil)
                if let old = removeLiveTurn(st.id) {
                    let assistantId = st.isCompacting ? nil : durableAssistantIdForLiveTurn(messages: msgs[st.id] ?? [], liveTurn: old)
                    finalizeRemovedLiveTurn(botId: st.id, finished: old, settledAssistantId: assistantId)
                }
            } else if let lt = st.liveTurn {
                let botMsgs = msgs[st.id] ?? []
                if hasTerminalAssistantReplyForTurn(
                    messages: botMsgs,
                    turn: lt.turn,
                    sessionId: lt.sessionId ?? st.session?.sessionId ?? st.session?.id,
                    afterMessageId: lt.afterMessageId,
                    turnId: lt.turnId
                ) {
                    liveTurnHandoffTasks.removeValue(forKey: st.id)?.cancel()
                    pendingTurnChunks.removeValue(forKey: st.id)
                    setBotTool(st.id, nil)
                    if let old = removeLiveTurn(st.id) {
                        let assistantId = durableAssistantIdForLiveTurn(messages: botMsgs, liveTurn: old)
                        finalizeRemovedLiveTurn(botId: st.id, finished: old, settledAssistantId: assistantId)
                    }
                    if let idx = botIndex(for: st.id), bots[idx].isBusy, !bots[idx].isCompacting {
                        bots[idx].busy = false
                        bots[idx].liveTurn = nil
                    }
                } else {
                    mergeLiveTurn(st.id, incoming: lt)
                }
            } else if let old = removeLiveTurn(st.id) {
                liveTurnHandoffTasks.removeValue(forKey: st.id)?.cancel()
                pendingTurnChunks.removeValue(forKey: st.id)
                setBotTool(st.id, nil)
                let assistantId = durableAssistantIdForLiveTurn(messages: msgs[st.id] ?? [], liveTurn: old)
                finalizeRemovedLiveTurn(botId: st.id, finished: old, settledAssistantId: assistantId)
            }
        }
    }
    func mergeLiveTurn(_ botId: String, incoming: LiveTurn, wasInHandoff: Bool = false) {
        let hadHandoffTask = liveTurnHandoffTasks.removeValue(forKey: botId).map { $0.cancel(); return true } ?? false
        let inHandoff = wasInHandoff || hadHandoffTask
        let maxLiveChars = 64 * 1024
        if let cur = liveTurns[botId] {
            let sameTurn = isSameLiveTurnIdentity(
                current: cur,
                incomingTurnId: incoming.turnId,
                incomingSessionId: incoming.sessionId,
                incomingTurn: incoming.turn,
                incomingAfterMessageId: incoming.afterMessageId,
                currentInHandoff: inHandoff
            )
            if sameTurn {
                var merged = cur
                if !incoming.turnId.isEmpty {
                    if cur.turnId.isEmpty {
                        LiveProseFoldState.migrateTurnKeys(botId: botId, fromTurnId: cur.turnId, toTurnId: incoming.turnId, expandedBubbleIds: &expandedBubbleIds)
                    }
                    merged.turnId = incoming.turnId
                }
                if let sid = incoming.sessionId, !sid.isEmpty { merged.sessionId = sid }; if let tn = incoming.turn { merged.turn = tn }; if let sa = incoming.startedAt, sa > 0 { merged.startedAt = sa }; if let aid = incoming.afterMessageId, !aid.isEmpty { merged.afterMessageId = aid }
                let steps = mergeLiveTurnSteps(existing: cur.steps ?? [], incoming: incoming.sortedSteps)
                merged.steps = steps.isEmpty ? nil : steps; let curToolTotal = cur.toolCount ?? countToolCalls(cur.tools); let inToolTotal = incoming.toolCount ?? countToolCalls(incoming.tools); let bestCount = max(curToolTotal, inToolTotal, steps.count); merged.toolCount = bestCount > 0 ? bestCount : nil; if countToolCalls(incoming.tools) >= countToolCalls(cur.tools), let inTools = incoming.tools, !inTools.isEmpty { merged.tools = inTools } else if merged.tools == nil, let inTools = incoming.tools, !inTools.isEmpty { merged.tools = inTools }; if let latestStepTool = steps.last?.tool, !latestStepTool.isEmpty { merged.lastTool = latestStepTool } else if let lt = incoming.lastTool, !lt.isEmpty { merged.lastTool = lt }; let curText = cur.text ?? ""; let inText = incoming.text ?? ""
                let isTailShifted = inText.utf8.count >= maxLiveChars && inText != curText
                if inText.isEmpty {
                    merged.text = curText.isEmpty ? nil : curText
                } else if let inOff = incoming.textOffset {
                    let curEffOff = max(cur.textOffset ?? 0, curText.utf16.count)
                    let inEffOff = max(inOff, inText.utf16.count)
                    if curText.isEmpty || inEffOff >= curEffOff {
                        merged.text = inText
                        merged.textOffset = max(inEffOff, curEffOff)
                    } else {
                        merged.text = curText
                        merged.textOffset = curEffOff
                    }
                } else if curText.isEmpty || isTextLongerOrEqual(inText, than: curText) || isTailShifted {
                    merged.text = inText
                    if let curOff = cur.textOffset {
                        merged.textOffset = max(curOff, inText.utf16.count)
                    }
                } else {
                    merged.text = curText
                }
                mergeInterimState(into: &merged, from: incoming); setLiveTurn(botId, merged)
                return
            } else {
                if isStaleLiveTurnEvent(current: cur, incomingTurnId: incoming.turnId, incomingSessionId: incoming.sessionId, incomingTurn: incoming.turn) { return }
                pendingTurnChunks.removeValue(forKey: botId)
                let assistantId = durableAssistantIdForLiveTurn(messages: msgs[botId] ?? [], liveTurn: cur)
                finalizeRemovedLiveTurn(botId: botId, finished: cur, settledAssistantId: assistantId)
                if (incoming.lastTool ?? "").isEmpty { setBotTool(botId, nil) }
            }
        }
        var fresh = incoming; if (fresh.startedAt ?? 0) <= 0 { fresh.startedAt = Int64(Date().timeIntervalSince1970 * 1000) }
        if var steps = fresh.steps, !steps.isEmpty {
            for idx in steps.indices where steps[idx].seq <= 0 { steps[idx].seq = idx + 1 }; steps.sort { $0.seq < $1.seq }; fresh.steps = steps
        }
        if (fresh.interimText ?? "").isEmpty, let rawText = fresh.text, !rawText.isEmpty {
            let t = fastTrimWhitespace(rawText)
            if !t.isEmpty {
                fresh.interimText = t; if (fresh.interimKind ?? "").isEmpty { fresh.interimKind = "prose" }; if (fresh.segmentSeq ?? 0) == 0 { fresh.segmentSeq = 1 }
                if fresh.interimOffset == nil { fresh.interimOffset = fresh.textOffset }
            }
        }
        setLiveTurn(botId, fresh)
    }
    private func mergeInterimState(into target: inout LiveTurn, from incoming: LiveTurn, deltaChunk: String = "", deltaInterimOffset: Int? = nil) {
        let curSeq = target.segmentSeq ?? 0; let inSeq = incoming.segmentSeq ?? 0; let inKind = fastTrimWhitespace(incoming.interimKind ?? ""); let inInterim = incoming.interimText ?? ""; let maxLiveChars = 64 * 1024
        if inSeq > curSeq {
            target.segmentSeq = inSeq; if !inKind.isEmpty { target.interimKind = inKind }; target.interimOrder = (incoming.interimOrder ?? 0) > 0 ? incoming.interimOrder : nil
            target.interimOffset = nil
            if !inInterim.isEmpty {
                target.interimText = inInterim
                if let inOff = incoming.interimOffset {
                    target.interimOffset = max(inOff, inInterim.utf16.count)
                } else if let dOff = deltaInterimOffset, dOff >= 0 {
                    target.interimOffset = max(dOff, inInterim.utf16.count)
                }
            } else if (target.interimKind ?? "") == "prose", !deltaChunk.isEmpty {
                let startTrimmed = String(deltaChunk.drop(while: { $0.isWhitespace }))
                target.interimText = startTrimmed.utf8.count <= maxLiveChars ? startTrimmed : (startTrimmed.count > maxLiveChars ? String(startTrimmed.suffix(maxLiveChars)) : startTrimmed)
                if let dOff = deltaInterimOffset, dOff >= 0 {
                    target.interimOffset = dOff + startTrimmed.utf16.count
                }
            } else {
                target.interimText = ""
                target.interimOffset = incoming.interimOffset
            }
        } else if inSeq == curSeq, inSeq > 0 {
            if !inKind.isEmpty && (target.interimKind ?? "").isEmpty { target.interimKind = inKind }
            if (target.interimOrder ?? 0) <= 0, let inOrder = incoming.interimOrder, inOrder > 0 { target.interimOrder = inOrder }
            let curInterim = target.interimText ?? ""
            let curEffOff = max(target.interimOffset ?? 0, curInterim.utf16.count)
            let isTailShifted = inInterim.utf8.count >= maxLiveChars && inInterim != curInterim
            if !inInterim.isEmpty {
                let isOlderOffsetSnapshot = deltaChunk.isEmpty
                    && incoming.interimOffset != nil
                    && target.interimOffset != nil
                    && max(incoming.interimOffset!, inInterim.utf16.count) < curEffOff
                if inKind == "thought" && inInterim != curInterim {
                    target.interimText = inInterim
                    if let inOff = incoming.interimOffset { target.interimOffset = max(inOff, inInterim.utf16.count) }
                } else if !isOlderOffsetSnapshot && inInterim != curInterim && (isTextLongerOrEqual(inInterim, than: curInterim) || isTailShifted || (incoming.interimOffset != nil && incoming.interimOffset! >= curEffOff)) {
                    target.interimText = inInterim
                    if let inOff = incoming.interimOffset {
                        target.interimOffset = max(inOff, inInterim.utf16.count)
                    } else if target.interimOffset != nil {
                        target.interimOffset = max(curEffOff, inInterim.utf16.count)
                    }
                } else if inInterim == curInterim, let inOff = incoming.interimOffset, inOff > (target.interimOffset ?? 0) {
                    target.interimOffset = inOff
                }
            } else if (target.interimKind ?? "") == "prose" && !deltaChunk.isEmpty {
                let res = mergeStreamChunkByUTF16Offset(
                    existing: curInterim,
                    currentOffset: target.interimOffset,
                    chunk: deltaChunk,
                    chunkOffset: deltaInterimOffset,
                    maxChars: maxLiveChars
                )
                target.interimText = res.text
                target.interimOffset = res.nextOffset
            }
        } else if curSeq == 0, (!inInterim.isEmpty || !deltaChunk.isEmpty) {
            target.segmentSeq = inSeq > 0 ? inSeq : 1; target.interimKind = inKind.isEmpty ? "prose" : inKind
            if let inOrder = incoming.interimOrder, inOrder > 0 { target.interimOrder = inOrder }
            if !inInterim.isEmpty {
                target.interimText = inInterim
                if let inOff = incoming.interimOffset {
                    target.interimOffset = max(inOff, inInterim.utf16.count)
                } else if let dOff = deltaInterimOffset, dOff >= 0 {
                    target.interimOffset = max(dOff, inInterim.utf16.count)
                }
            } else {
                let startTrimmed = String(deltaChunk.drop(while: { $0.isWhitespace }))
                target.interimText = startTrimmed.utf8.count <= maxLiveChars ? startTrimmed : (startTrimmed.count > maxLiveChars ? String(startTrimmed.suffix(maxLiveChars)) : startTrimmed)
                if let dOff = deltaInterimOffset, dOff >= 0 {
                    target.interimOffset = dOff + startTrimmed.utf16.count
                }
            }
        }
        if let inSegments = incoming.segments, !inSegments.isEmpty {
            let existing = mergeLiveTurnSegments(existing: target.segments ?? [], incoming: inSegments)
            target.segments = existing.isEmpty ? nil : existing
        }
        if let inPlan = incoming.plan, inPlan.total > 0 { target.plan = inPlan }
        if let inRetry = incoming.retry, inRetry.attempt > 0 { target.retry = inRetry }
    }
    func pushIncoming(_ botId: String, _ msg: ChatMessage) {
        if !msg.id.isEmpty, liveMessageIds[botId]?.contains(msg.id) == true { return }
        if !isSyntheticLocalMessage(msg), messageWindow(for: botId).isDetachedHistoryWindow {
            if !msg.id.isEmpty { liveMessageIds[botId, default: []].insert(msg.id) }
            if msg.role != "context_rotation" && msg.role != "internal" {
                var win = messageWindow(for: botId)
                win.detachedNewMessageCount += 1
                messageWindows[botId] = win
            }
            if msg.role != "system" && msg.role != "context_rotation" && msg.role != "agent_reply" && msg.role != "internal" {
                let inMs = fastEpochMs(msg.createdAt)
                let existingLastIsNewer: Bool = {
                    guard let cur = last[botId],
                          let curMs = fastEpochMs(cur.createdAt),
                          let inMs else { return false }
                    return curMs > inMs
                }()
                if !existingLastIsNewer {
                    last[botId] = msg
                    scheduleBotSnapshotPersist()
                }
                let coveredByRead = serverSupportsReadSync && ChatUnreadLogic.isMessageCoveredByReadCursor(msg, readState: botReadStates[botId])
                if msg.role != "user" && !coveredByRead {
                    if serverSupportsReadSync {
                        if ChatUnreadLogic.isCountableUnreadRole(msg.role) {
                            var st = botReadStates[botId] ?? BotReadStateSnapshot()
                            if st.unreadCount == 0 && (st.firstUnreadMsgId ?? "").isEmpty && !msg.id.isEmpty {
                                st.firstUnreadMsgId = msg.id
                            }
                            st.unreadCount = min(100, st.unreadCount + 1)
                            botReadStates[botId] = st
                            unread[botId] = st.effectiveUnreadBadgeCount
                        }
                    } else {
                        unread[botId, default: 0] += 1
                    }
                }
                if msg.role == "assistant" && !coveredByRead {
                    let botIdx = botIndex(for: botId) ?? -1; let botObj = botIdx >= 0 ? bots[botIdx] : nil; let botName = botObj?.displayName ?? botId; let preview = plainPreview(msg.body); let notifBody = preview.isEmpty ? L.t("newMessage") : preview
                    PushManager.shared.postLocalNotification(id: "msg-\(msg.id)", botId: botId, title: botName, body: notifBody, deepLink: "pebble://bot/\(enc(botId))", botName: botName, botAvatar: botObj?.avatar, botColor: botObj?.color, botIndex: botIdx, kind: "bot_message", badgeCount: totalBadgeCount)
                }
            }
            return
        }
        let incomingClientId: String = {
            guard !isSyntheticLocalMessage(msg), let raw = msg.clientMsgId, !raw.isEmpty else { return "" }
            return fastTrimWhitespace(raw)
        }()
        let matchedIdx: Int? = {
            guard let list = msgs[botId] else { return nil }
            if !msg.id.isEmpty, let byId = list.lastIndex(where: { $0.id == msg.id }) {
                return byId
            }
            if !incomingClientId.isEmpty {
                return list.lastIndex(where: {
                    guard !isSyntheticLocalMessage($0), let raw = $0.clientMsgId, !raw.isEmpty else { return false }
                    return fastTrimWhitespace(raw) == incomingClientId
                })
            }
            return nil
        }()
        if let existingIdx = matchedIdx,
           var existing = msgs.removeValue(forKey: botId) {
            let isCrossHostClientDup = existing[existingIdx].id != msg.id
            var merged = mergeMessageUpdate(existing: existing[existingIdx], incoming: msg)
            if isCrossHostClientDup {
                merged.id = existing[existingIdx].id
                merged.createdAt = existing[existingIdx].createdAt
                merged.originHost = existing[existingIdx].originHost
            }
            var mutated = (merged != existing[existingIdx])
            if mutated { existing[existingIdx] = merged }
            // Also strip any lingering local placeholder matching this confirmed server message.
            var extraDupCid: String? = nil
            if let dupIdx = MessageOutboxLogic.findMatchingLocalPlaceholderIndex(in: existing, forIncoming: merged, serverSupportsClientMsgIDEcho: serverSupportsClientMsgIDEcho),
               dupIdx != existingIdx {
                extraDupCid = MessageOutboxLogic.normalizedClientMsgId(of: existing[dupIdx])
                existing.remove(at: dupIdx)
                mutated = true
            }
            msgs[botId] = existing
            cleanupOutboxForConfirmedBotMessage(botId, merged, extraClientMsgId: extraDupCid)
            if mutated {
                markMessageUpdated(merged.id)
                messageEtags.removeValue(forKey: botId)
                scheduleBotCachePersist(botId)
            }
            if !isSyntheticLocalMessage(merged) {
                liveMessageIds[botId, default: []].insert(merged.id)
                if !msg.id.isEmpty { liveMessageIds[botId, default: []].insert(msg.id) }
                if last[botId]?.id == merged.id && last[botId] != merged {
                    last[botId] = merged
                    scheduleBotSnapshotPersist()
                }
            }
            return
        }
        let inMs = fastEpochMs(msg.createdAt)
        let replacedPlaceholder = reconcileIncomingBotMessage(botId, msg)
        if !replacedPlaceholder {
            if msgs[botId] != nil {
                if let tail = msgs[botId]!.last,
                   let inMs,
                   let tailMs = fastEpochMs(tail.createdAt),
                   inMs < tailMs {
                    let insertIdx: Int = {
                        let list = msgs[botId]!
                        var idx = list.count
                        while idx > 0 {
                            if let prevMs = fastEpochMs(list[idx - 1].createdAt), prevMs <= inMs { break }
                            idx -= 1
                        }
                        return idx
                    }()
                    msgs[botId]!.insert(msg, at: insertIdx)
                } else { msgs[botId]!.append(msg) }
            } else { msgs[botId] = [msg] }
            if !msg.id.isEmpty && !isSyntheticLocalMessage(msg) { liveMessageIds[botId, default: []].insert(msg.id) }
            if !isSyntheticLocalMessage(msg) { messageEtags.removeValue(forKey: botId); scheduleBotCachePersist(botId) }
        }
        if msg.role == "context_rotation", let rot = msg.rotation, let idx = botIndex(for: botId) {
            let nextSess = applyContextRotationToSession(session: bots[idx].session, rotation: rot)
            if bots[idx].session != nextSess {
                bots[idx].session = nextSess
                scheduleBotSnapshotPersist()
            }
        }
        if msg.role != "system" && msg.role != "context_rotation" && msg.role != "agent_reply" && msg.role != "internal" {
            let existingLastIsNewer: Bool = {
                guard let cur = last[botId],
                      let curMs = fastEpochMs(cur.createdAt),
                      let inMs else { return false }
                return curMs > inMs
            }()
            if !existingLastIsNewer {
                last[botId] = msg; if !isSyntheticLocalMessage(msg) { scheduleBotSnapshotPersist() }
            }
            let coveredByRead = serverSupportsReadSync && ChatUnreadLogic.isMessageCoveredByReadCursor(msg, readState: botReadStates[botId])
            if msg.role != "user" && !coveredByRead {
                let activelyReadingBottom = isAppActive
                    && effectiveVisibleActiveChatId == botId
                    && (isChatAtBottom[botId] ?? true)
                    && !messageWindow(for: botId).isDetachedHistoryWindow
                if activelyReadingBottom {
                    if serverSupportsReadSync && ChatUnreadLogic.isCountableUnreadRole(msg.role) {
                        var st = botReadStates[botId] ?? BotReadStateSnapshot()
                        st.unreadCount = min(100, st.unreadCount + 1)
                        if (st.firstUnreadMsgId ?? "").isEmpty && !msg.id.isEmpty {
                            st.firstUnreadMsgId = msg.id
                        }
                        botReadStates[botId] = st
                        scheduleMarkBotRead(botId)
                    }
                } else {
                    if serverSupportsReadSync {
                        if ChatUnreadLogic.isCountableUnreadRole(msg.role) {
                            var st = botReadStates[botId] ?? BotReadStateSnapshot()
                            if st.unreadCount == 0 && (st.firstUnreadMsgId ?? "").isEmpty && !msg.id.isEmpty {
                                st.firstUnreadMsgId = msg.id
                            }
                            st.unreadCount = min(100, st.unreadCount + 1)
                            botReadStates[botId] = st
                            unread[botId] = st.effectiveUnreadBadgeCount
                        }
                    } else {
                        unread[botId, default: 0] += 1
                    }
                }
            }
            if msg.role == "assistant" && !coveredByRead {
                let botIdx = botIndex(for: botId) ?? -1; let botObj = botIdx >= 0 ? bots[botIdx] : nil; let botName = botObj?.displayName ?? botId; let preview = plainPreview(msg.body); let notifBody = preview.isEmpty ? L.t("newMessage") : preview
                PushManager.shared.postLocalNotification(id: "msg-\(msg.id)", botId: botId, title: botName, body: notifBody, deepLink: "pebble://bot/\(enc(botId))", botName: botName, botAvatar: botObj?.avatar, botColor: botObj?.color, botIndex: botIdx, kind: "bot_message", badgeCount: totalBadgeCount)
            }
        }
    }
    func updateIncoming(_ botId: String, _ msg: ChatMessage) {
        markMessageUpdated(msg.id)
        if let existing = msgs[botId], let idx = existing.lastIndex(where: { $0.id == msg.id }) {
            let merged = mergeMessageUpdate(existing: existing[idx], incoming: msg)
            if merged != existing[idx] {
                msgs[botId]![idx] = merged
                if last[botId]?.id == msg.id { last[botId] = merged }
                messageEtags.removeValue(forKey: botId); scheduleBotCachePersist(botId)
            }
        } else if let existingLast = last[botId], existingLast.id == msg.id {
            let merged = mergeMessageUpdate(existing: existingLast, incoming: msg)
            if merged != existingLast {
                last[botId] = merged
                messageEtags.removeValue(forKey: botId); scheduleBotCachePersist(botId)
            }
        } else {
            messageEtags.removeValue(forKey: botId); scheduleBotCachePersist(botId)
        }
    }
    private func upsertBot(_ st: BotStatus) {
        let reconciled = ComposerPredictionLogic.reconcileBotStatus(st, epochs: &composerPredEpochs)
        if let i = botIndex(for: reconciled.id) {
            if bots[i] != reconciled { bots[i] = reconciled }
        } else { bots.append(reconciled) }
    }
    func startStream(_ url: String, _ tok: String) {
        let seq = connSeq; sseGen += 1; invalidateSyncedMessages()
        stream.start(base: url, token: tok, clientId: presenceClientId,
                     onStatus: { [weak self] ok in
                         guard let self, self.connSeq == seq else { return }
                         if !ok {
                             self.sseGen += 1
                             self.invalidateSyncedMessages()
                             self.cancelAllMessageRetries()
                             self.presenceHeartbeatTask?.cancel()
                             self.presenceHeartbeatTask = nil
                         }
                         if self.online != ok { self.online = ok }
                         if ok {
                             self.ensureActiveChatSynced()
                             self.refreshPresence(force: true)
                         }
                     },
                     onUnauthorized: { [weak self] err in
                         guard let self, self.connSeq == seq else { return }
                         self.sseGen += 1
                         self.invalidateSyncedMessages()
                         self.cancelAllMessageRetries()
                         #if os(macOS)
                         if self.managedMode && DesktopHostManager.shared.ready {
                             Task { @MainActor [weak self] in
                                 guard let self, self.connSeq == seq, self.managedMode, self.baseURL == url else { return }
                                 await DesktopHostManager.shared.refreshStatus(forceTokenRefresh: true)
                                 guard self.connSeq == seq, self.managedMode, self.baseURL == url else { return }
                                 let snap = DesktopHostManager.shared.snapshot
                                 let snapURL = self.normalizeEndpointURL(snap.activeUrl)
                                 let curURL = self.normalizeEndpointURL(self.baseURL)
                                 if !snapURL.isEmpty, snapURL == curURL, snap.activeToken != tok {
                                     if self.authToken != snap.activeToken {
                                         self.authToken = snap.activeToken
                                         PushManager.shared.configureConnection(base: curURL, token: snap.activeToken)
                                     }
                                     self.connState = .connected
                                     self.connError = ""
                                     self.startStream(curURL, snap.activeToken)
                                     return
                                 }
                                 self.online = false
                                 LiveActivityManager.shared.endAll()
                                 self.connState = .unauthorized
                                 self.connError = L.t("needsToken")
                             }
                             return
                         }
                         #endif
                         self.handleRuntimeUnauthorized(seq: seq, usedToken: tok, error: err)
                     },
                     onResyncNeeded: { [weak self] in
                         guard let self, self.connSeq == seq else { return }
                         self.sseGen += 1
                         self.invalidateSyncedMessages(clearEtags: true)
                         Task { [weak self] in
                             guard let self, self.connSeq == seq else { return }
                             await self.resyncSnapshot()
                         }
                     },
                     onConsecutiveFailure: { [weak self] failures, idleTimedOut in
                         guard let self, self.connSeq == seq else { return }
                         guard ForegroundFailoverPolicy.shouldTriggerFailover(
                             consecutiveFailures: failures,
                             idleTimedOut: idleTimedOut,
                             isAppActive: self.isAppActive,
                             hasActiveServer: self.activeServer != nil,
                             isManagedMode: self.managedMode,
                             lastFailoverAt: self.lastSilentFailoverAt
                         ) else { return }
                         self.lastSilentFailoverAt = Date()
                         if let active = self.activeServer {
                             ProfileRouteHintsStore.shared.invalidateWinner(profileId: active.id)
                             if let deadHostId = self.serverInfo?.hostId?.trimmingCharacters(in: .whitespacesAndNewlines), !deadHostId.isEmpty {
                                 ProfileRouteHintsStore.shared.demotePeer(profileId: active.id, peerId: deadHostId, cooldownSec: 20)
                             }
                         }
                         Task { @MainActor [weak self] in
                             guard let self, self.connSeq == seq else { return }
                             await self.reconnect(silent: true)
                         }
                     },
                     onEvent: { [weak self] ev in
                         guard let self, self.connSeq == seq else { return }
                         self.handleEvent(ev, url: url, tok: tok)
                     })
    }
    func clearPendingStreamChunks() { turnChunkFlushTask?.cancel(); turnChunkFlushTask = nil; lastTurnChunkFlushAt = 0; pendingTurnChunks.removeAll(keepingCapacity: false); for task in liveTurnHandoffTasks.values { task.cancel() }; liveTurnHandoffTasks.removeAll(keepingCapacity: false); taskChunkFlushTask?.cancel(); taskChunkFlushTask = nil; lastTaskChunkFlushAt = 0; pendingTaskChunks.removeAll(keepingCapacity: false); syncMergedRefreshTask?.cancel(); syncMergedRefreshTask = nil }
    func flushPendingTurnChunks(for botId: String) {
        guard let batch = pendingTurnChunks.removeValue(forKey: botId) else { return }; lastTurnChunkFlushAt = Date().timeIntervalSinceReferenceDate; applyTurnChunkBatch(botId: botId, batch: batch); if pendingTurnChunks.isEmpty { turnChunkFlushTask?.cancel(); turnChunkFlushTask = nil }
    }
    func flushAllPendingTurnChunks() {
        turnChunkFlushTask?.cancel(); turnChunkFlushTask = nil; guard !pendingTurnChunks.isEmpty else { return }; lastTurnChunkFlushAt = Date().timeIntervalSinceReferenceDate; let batches = pendingTurnChunks; pendingTurnChunks.removeAll(keepingCapacity: true); for (bid, batch) in batches { applyTurnChunkBatch(botId: bid, batch: batch) }
    }
    private func scheduleTurnChunkFlush() {
        guard turnChunkFlushTask == nil else { return }
        let trailingWindow: TimeInterval = 0.045
        let now = Date().timeIntervalSinceReferenceDate
        let elapsed = now - lastTurnChunkFlushAt
        if elapsed >= trailingWindow {
            flushAllPendingTurnChunks()
            return
        }
        let delayMs = max(1, Int(((trailingWindow - elapsed) * 1000).rounded(.up)))
        turnChunkFlushTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(delayMs)); guard let self, !Task.isCancelled else { return }; self.turnChunkFlushTask = nil; self.flushAllPendingTurnChunks()
        }
    }
    func applyTurnChunkBatch(botId bid: String, batch: PendingTurnChunkBatch, wasInHandoff: Bool = false) {
        let chunk = batch.chunk; let segSeq = batch.segSeq; let interimKind = batch.interimKind; let interimText = batch.interimText; let interimOrder = batch.interimOrder; let hasInterim = !(interimText ?? "").isEmpty || (segSeq ?? 0) > 0; if chunk.isEmpty && !hasInterim { return }; let segments = batch.rawSegmentsData.flatMap { SSEEventDecoder.decodeTurnChunkSegments(from: $0) }; let turnId = batch.turnId; let startedAt = batch.startedAt; let afterMessageId = batch.afterMessageId; let sessionId = batch.sessionId; let turnNum = batch.turnNum; let maxLiveChars = 64 * 1024
        let existingLive = liveTurns[bid]
        let sameAsExistingLive = existingLive != nil && isSameLiveTurnIdentity(
            current: existingLive!,
            incomingTurnId: turnId,
            incomingSessionId: sessionId,
            incomingTurn: turnNum,
            incomingAfterMessageId: afterMessageId,
            currentInHandoff: wasInHandoff
        )
        if hasTerminalAssistantReplyForTurn(
            messages: msgs[bid] ?? [],
            turn: turnNum ?? (sameAsExistingLive ? existingLive?.turn : nil),
            sessionId: sessionId ?? (sameAsExistingLive ? existingLive?.sessionId : nil),
            afterMessageId: afterMessageId ?? (sameAsExistingLive ? existingLive?.afterMessageId : nil),
            turnId: turnId.isEmpty ? (sameAsExistingLive ? existingLive?.turnId : nil) : turnId
        ) {
            return
        }
        if sameAsExistingLive,
           var cur = liveTurns.removeValue(forKey: bid) {
            if !turnId.isEmpty && cur.turnId.isEmpty {
                LiveProseFoldState.migrateTurnKeys(botId: bid, fromTurnId: cur.turnId, toTurnId: turnId, expandedBubbleIds: &expandedBubbleIds)
                cur.turnId = turnId
            }; if (cur.startedAt ?? 0) <= 0, let startedAt, startedAt > 0 { cur.startedAt = startedAt }; if let afterMessageId, !afterMessageId.isEmpty { cur.afterMessageId = afterMessageId }; if (cur.sessionId ?? "").isEmpty, let sessionId, !sessionId.isEmpty { cur.sessionId = sessionId }; if (cur.turn ?? 0) <= 0, let turnNum, turnNum > 0 { cur.turn = turnNum }
            if !chunk.isEmpty {
                let textRes = mergeStreamChunkByUTF16Offset(
                    existing: cur.text ?? "",
                    currentOffset: cur.textOffset,
                    chunk: chunk,
                    chunkOffset: batch.textOffset,
                    maxChars: maxLiveChars
                )
                cur.text = textRes.text
                cur.textOffset = textRes.nextOffset
            }
            if !hasInterim && !chunk.isEmpty {
                if (cur.segmentSeq ?? 0) > 0 && (cur.interimKind ?? "") == "prose" {
                    let interimRes = mergeStreamChunkByUTF16Offset(
                        existing: cur.interimText ?? "",
                        currentOffset: cur.interimOffset,
                        chunk: chunk,
                        chunkOffset: batch.interimOffset,
                        maxChars: maxLiveChars
                    )
                    cur.interimText = interimRes.text
                    cur.interimOffset = interimRes.nextOffset
                } else {
                    let fallbackInterim = fastTrimWhitespace(cur.text ?? "")
                    mergeInterimState(
                        into: &cur,
                        from: LiveTurn(turnId: turnId, segmentSeq: segSeq, interimKind: "prose", interimText: fallbackInterim, interimOrder: interimOrder, segments: segments, interimOffset: batch.interimOffset),
                        deltaChunk: chunk,
                        deltaInterimOffset: batch.interimOffset
                    )
                }
            } else {
                mergeInterimState(
                    into: &cur,
                    from: LiveTurn(turnId: turnId, segmentSeq: segSeq, interimKind: interimKind, interimText: interimText, interimOrder: interimOrder, segments: segments, interimOffset: batch.interimOffset),
                    deltaChunk: chunk,
                    deltaInterimOffset: batch.interimOffset
                )
            }
            setLiveTurn(bid, cur)
        } else {
            if let old = liveTurns[bid], isStaleLiveTurnEvent(current: old, incomingTurnId: turnId, incomingSessionId: sessionId, incomingTurn: turnNum) { return }
            if let old = liveTurns[bid] {
                let assistantId = durableAssistantIdForLiveTurn(messages: msgs[bid] ?? [], liveTurn: old)
                finalizeRemovedLiveTurn(botId: bid, finished: old, settledAssistantId: assistantId)
            }; let trimmedChunk = chunk.utf8.count <= maxLiveChars ? chunk : (chunk.count > maxLiveChars ? String(chunk.suffix(maxLiveChars)) : chunk)
            let effectiveInterim = (interimText ?? "").isEmpty
                ? fastTrimWhitespace(trimmedChunk)
                : (interimText ?? "")
            let effectiveKind = (interimKind ?? "").isEmpty && !effectiveInterim.isEmpty ? "prose" : interimKind
            let initialTextOffset: Int? = batch.textOffset.flatMap { $0 >= 0 ? ($0 + chunk.utf16.count) : nil }
            let initialInterimOffset: Int? = batch.interimOffset.flatMap { off -> Int? in
                guard off >= 0 else { return nil }
                if !(interimText ?? "").isEmpty {
                    return max(off, effectiveInterim.utf16.count)
                }
                return off + effectiveInterim.utf16.count
            }
            setLiveTurn(bid, LiveTurn(turnId: turnId, sessionId: sessionId, turn: turnNum, startedAt: startedAt ?? Int64(Date().timeIntervalSince1970 * 1000), afterMessageId: afterMessageId, steps: nil, tools: nil, toolCount: nil, lastTool: nil, text: trimmedChunk.isEmpty ? nil : trimmedChunk, segmentSeq: segSeq ?? (effectiveInterim.isEmpty ? nil : 1), interimKind: effectiveKind, interimText: effectiveInterim.isEmpty ? nil : effectiveInterim, interimOrder: interimOrder, segments: segments, plan: nil, textOffset: initialTextOffset, interimOffset: initialInterimOffset))
        }
    }
    private func appendBoundedTaskStream(_ taskId: String, chunk: String) {
        let maxTaskStreamChars = 64 * 1024
        var buf = taskStreamText.removeValue(forKey: taskId) ?? ""
        fastBoundedSuffixAppendInPlace(&buf, chunk: chunk, maxChars: maxTaskStreamChars)
        setTaskStreamText(taskId, buf)
    }
    private func flushPendingTaskChunks(for taskId: String) {
        guard let chunk = pendingTaskChunks.removeValue(forKey: taskId), !chunk.isEmpty else { return }; lastTaskChunkFlushAt = Date().timeIntervalSinceReferenceDate; appendBoundedTaskStream(taskId, chunk: chunk); if pendingTaskChunks.isEmpty { taskChunkFlushTask?.cancel(); taskChunkFlushTask = nil }
    }
    private func flushAllPendingTaskChunks() {
        taskChunkFlushTask?.cancel(); taskChunkFlushTask = nil; guard !pendingTaskChunks.isEmpty else { return }; lastTaskChunkFlushAt = Date().timeIntervalSinceReferenceDate; let pending = pendingTaskChunks; pendingTaskChunks.removeAll(keepingCapacity: true); for (taskId, chunk) in pending where !chunk.isEmpty { appendBoundedTaskStream(taskId, chunk: chunk) }
    }
    private func scheduleTaskChunkFlush() {
        guard taskChunkFlushTask == nil else { return }
        let trailingWindow: TimeInterval = 0.050
        let now = Date().timeIntervalSinceReferenceDate
        let elapsed = now - lastTaskChunkFlushAt
        if elapsed >= trailingWindow {
            flushAllPendingTaskChunks()
            return
        }
        let delayMs = max(1, Int(((trailingWindow - elapsed) * 1000).rounded(.up)))
        taskChunkFlushTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(delayMs)); guard let self, !Task.isCancelled else { return }; self.taskChunkFlushTask = nil; self.flushAllPendingTaskChunks()
        }
    }
    private func scheduleClusterStatusRefresh(seq: Int) {
        let cooldown: TimeInterval = 0.6
        let now = Date().timeIntervalSinceReferenceDate
        let elapsed = now - lastClusterStatusRefreshAt
        if elapsed >= cooldown {
            clusterStatusRefreshTask?.cancel()
            clusterStatusRefreshTask = nil
            lastClusterStatusRefreshAt = now
            Task { [weak self] in
                guard let self, self.connSeq == seq else { return }
                _ = try? await self.fetchClusterStatus()
            }
            return
        }
        guard clusterStatusRefreshTask == nil else { return }
        let delayMs = max(1, Int(((cooldown - elapsed) * 1000).rounded(.up)))
        clusterStatusRefreshTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(delayMs))
            guard let self, !Task.isCancelled, self.connSeq == seq else { return }
            self.clusterStatusRefreshTask = nil
            self.lastClusterStatusRefreshAt = Date().timeIntervalSinceReferenceDate
            _ = try? await self.fetchClusterStatus()
        }
    }
    private func scheduleSyncMergedRefresh(seq: Int) {
        let cooldown: TimeInterval = 1.0
        let now = Date().timeIntervalSinceReferenceDate
        let elapsed = now - lastSyncMergedRefreshAt
        if elapsed >= cooldown {
            syncMergedRefreshTask?.cancel()
            syncMergedRefreshTask = nil
            lastSyncMergedRefreshAt = now
            Task { [weak self] in
                guard let self, self.connSeq == seq else { return }
                async let s: Void = { _ = try? await self.loadSettings() }()
                async let c: Void = { _ = try? await self.fetchClusterStatus() }()
                _ = await (s, c)
            }
            return
        }
        guard syncMergedRefreshTask == nil else { return }
        let delayMs = max(1, Int(((cooldown - elapsed) * 1000).rounded(.up)))
        syncMergedRefreshTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(delayMs))
            guard let self, !Task.isCancelled, self.connSeq == seq else { return }
            self.syncMergedRefreshTask = nil
            self.lastSyncMergedRefreshAt = Date().timeIntervalSinceReferenceDate
            async let s: Void = { _ = try? await self.loadSettings() }()
            async let c: Void = { _ = try? await self.fetchClusterStatus() }()
            _ = await (s, c)
        }
    }
    func handleEvent(_ ev: DecodedSSEEvent, url: String = "", tok: String = "") {
        switch ev {
        case let .message(bid, m):
            flushPendingTurnChunks(for: bid)
            let isBeforeLiveAnchor: (String, String?) -> Bool = { msgId, afterId in
                guard !msgId.isEmpty, let afterId, !afterId.isEmpty, msgId != afterId,
                      let list = self.msgs[bid], !list.isEmpty else { return false }
                var msgIdx = -1
                var afterIdx = -1
                for idx in list.indices.reversed() {
                    let id = list[idx].id
                    if afterIdx < 0 && id == afterId { afterIdx = idx }
                    if msgIdx < 0 && id == msgId { msgIdx = idx }
                    if afterIdx >= 0 && msgIdx >= 0 { break }
                }
                return afterIdx >= 0 && msgIdx >= 0 && msgIdx < afterIdx
            }
            if m.role == "user" && !isSyntheticLocalMessage(m) && m.steered != true {
                if liveTurnHandoffTasks[bid] != nil,
                   let cur = liveTurns[bid],
                   fastTrimWhitespace(cur.afterMessageId ?? "").isEmpty {
                    liveTurnHandoffTasks.removeValue(forKey: bid)?.cancel()
                    pendingTurnChunks.removeValue(forKey: bid)
                    if let finished = removeLiveTurn(bid) {
                        let assistantId = durableAssistantIdForLiveTurn(messages: msgs[bid] ?? [], liveTurn: finished)
                        finalizeRemovedLiveTurn(botId: bid, finished: finished, settledAssistantId: assistantId)
                    }
                    setBotTool(bid, nil)
                }
            } else if m.role == "agent_reply" {
                let matchesLive: Bool = {
                    guard let cur = liveTurns[bid] else { return false }; if isBeforeLiveAnchor(m.id, cur.afterMessageId) { return false }; let turnMatch = (cur.turn ?? 0) <= 0 || (m.turn ?? 0) <= 0 || m.turn == cur.turn; let sessMatch = (cur.sessionId ?? "").isEmpty || (m.sessionId ?? "").isEmpty || cur.sessionId == m.sessionId
                    return turnMatch && sessMatch
                }()
                if matchesLive {
                    liveTurnHandoffTasks.removeValue(forKey: bid)?.cancel()
                    if let finished = removeLiveTurn(bid) {
                        let assistantId = durableAssistantIdForLiveTurn(messages: msgs[bid] ?? [], liveTurn: finished)
                        finalizeRemovedLiveTurn(botId: bid, finished: finished, settledAssistantId: assistantId, carryAgentReplyId: m.id)
                    }
                    setBotTool(bid, nil)
                }
            } else if m.role == "assistant" {
                let isTurnFinal = isTurnFinalAssistantMessage(m)
                var clearedLiveForFinal = false
                if let cur = liveTurns[bid], !isBeforeLiveAnchor(m.id, cur.afterMessageId) {
                    let curSid = fastTrimWhitespace(cur.sessionId ?? "")
                    let mSid = fastTrimWhitespace(m.sessionId ?? "")
                    let sameOrUnscopedSession = curSid.isEmpty || mSid.isEmpty || curSid == mSid
                    let curTurn = cur.turn ?? 0
                    let mTurn = m.turn ?? 0
                    let turnCompatible = sameOrUnscopedSession && (curTurn <= 0 || mTurn <= 0 || mTurn == curTurn)
                    let inHandoffGrace = liveTurnHandoffTasks[bid] != nil
                    if (isTurnFinal && turnCompatible) || (inHandoffGrace && turnCompatible) {
                        liveTurnHandoffTasks.removeValue(forKey: bid)?.cancel()
                        if let finished = removeLiveTurn(bid) {
                            finalizeRemovedLiveTurn(botId: bid, finished: finished, settledAssistantId: m.id)
                        }
                        setBotTool(bid, nil)
                        clearedLiveForFinal = true
                    }
                }
                if isTurnFinal && !isSyntheticLocalMessage(m) {
                    convergeStaleBusyStateForTerminalMessage(botId: bid, message: m, clearedLiveTurn: clearedLiveForFinal)
                }
            }
            pushIncoming(bid, m)
            _ = ComposerPredictionLogic.clearStaleOnMessage(m, in: &bots)
            if m.role == "assistant", !isSyntheticLocalMessage(m), effectiveVisibleActiveChatId == bid {
                scheduleComposerPredictionTrigger(for: bid, debounceMs: 0, resetHold: false)
            }
        case let .messageUpdated(bid, m): updateIncoming(bid, m)
        case let .liveUsage(payload):
            guard let bid = payload.botId, !bid.isEmpty, let idx = botIndex(for: bid) else { break }
            if let sess = payload.session {
                if bots[idx].session != sess { bots[idx].session = sess }
            } else {
                let ctx = payload.contextTokens ?? 0
                let win = payload.contextWindowTokens ?? 0
                guard ctx > 0 || win > 0 else { break }
                let payloadSid = fastTrimWhitespace(payload.sessionId ?? "")
                let curSess = bots[idx].session
                let curId = fastTrimWhitespace(curSess?.id ?? "")
                let curSessionId = fastTrimWhitespace(curSess?.sessionId ?? "")
                let hasCurSid = !curId.isEmpty || !curSessionId.isEmpty
                if !payloadSid.isEmpty && hasCurSid && curId != payloadSid && curSessionId != payloadSid {
                    break
                }
                var sess = curSess ?? SessionRecord(
                    id: payloadSid.isEmpty ? nil : payloadSid,
                    sessionId: payloadSid.isEmpty ? nil : payloadSid
                )
                if ctx > 0 { sess.lastContextTokens = ctx }
                if win > 0 {
                    sess.lastContextWindowTokens = win
                    sess.contextWindowTokens = win
                }
                if bots[idx].session != sess {
                    bots[idx].session = sess
                }
            }
        case let .composerPrediction(pred):
            let applied = ComposerPredictionLogic.applyEvent(pred, to: &bots, epochs: &composerPredEpochs)
            let predBotId = pred.botId.trimmingCharacters(in: .whitespacesAndNewlines)
            ComposerPredictionLogic.recordIncomingEvent(
                pred,
                applied: applied,
                bot: bot(for: predBotId),
                latestVisibleMessage: ComposerPredictionLogic.findLatestVisibleMessage(msgs[predBotId]),
                tracker: &composerPredTriggerTracker
            )
        case let .botStatus(st):
            flushPendingTurnChunks(for: st.id)
            if st.isBusy && !st.isCompacting,
               let lt = st.liveTurn,
               hasTerminalAssistantReplyForTurn(
                   messages: msgs[st.id] ?? [],
                   turn: lt.turn,
                   sessionId: lt.sessionId ?? st.session?.sessionId ?? st.session?.id,
                   afterMessageId: lt.afterMessageId,
                   turnId: lt.turnId
               ) {
                pendingTurnChunks.removeValue(forKey: st.id)
                if let active = liveTurns[st.id],
                   isSameLiveTurnIdentity(
                       current: active,
                       incomingTurnId: lt.turnId,
                       incomingSessionId: lt.sessionId,
                       incomingTurn: lt.turn,
                       incomingAfterMessageId: lt.afterMessageId
                   ) {
                    liveTurnHandoffTasks.removeValue(forKey: st.id)?.cancel()
                    if let finished = removeLiveTurn(st.id) {
                        let assistantId = durableAssistantIdForLiveTurn(messages: msgs[st.id] ?? [], liveTurn: finished)
                        finalizeRemovedLiveTurn(botId: st.id, finished: finished, settledAssistantId: assistantId)
                    }
                    setBotTool(st.id, nil)
                }
                break
            }
            let prevBot = bot(for: st.id)
            let prevQueued = prevBot?.queuedItems
            let wasActiveTurn = (prevBot?.isBusy == true) || (prevBot?.isCompacting == true) || liveTurns[st.id] != nil
            upsertBot(st)
            applyBotReadStateFromStatus(st)
            if prevQueued != st.queuedItems || !(botOutbox[st.id] ?? []).isEmpty {
                reconcileBotOutboxFromQueuedItems(botId: st.id, queuedItems: st.queuedItems)
            }
            if let pw = st.pendingWakeups { wakeupsByTarget[wakeupKey(targetKind: "bot", targetId: st.id)] = pw }
            if !st.isBusy || st.isCompacting {
                setBotTool(st.id, nil)
                if st.isCompacting {
                    liveTurnHandoffTasks.removeValue(forKey: st.id)?.cancel()
                    if let finished = removeLiveTurn(st.id) { finalizeRemovedLiveTurn(botId: st.id, finished: finished) }
                } else if let cur = liveTurns[st.id], liveTurnHasOutput(cur) {
                    // Cross-node end-of-turn atomic handoff: if bot_status(busy=false) races ahead of
                    // durable assistant/agent_reply, hold liveTurn and probe via loadMessages(force: true)
                    // until the durable reply lands (or the bounded safety cap elapses).
                    let hasDurableReply = hasDurableReplyForLiveTurn(messages: msgs[st.id] ?? [], liveTurn: cur)
                    if hasDurableReply {
                        liveTurnHandoffTasks.removeValue(forKey: st.id)?.cancel()
                        if let finished = removeLiveTurn(st.id) {
                            let assistantId = durableAssistantIdForLiveTurn(messages: msgs[st.id] ?? [], liveTurn: finished)
                            finalizeRemovedLiveTurn(botId: st.id, finished: finished, settledAssistantId: assistantId)
                        }
                    } else if liveTurnHandoffTasks[st.id] == nil {
                        let holdTurnId = cur.turnId
                        let bid = st.id
                        let seqAtStart = connSeq
                        liveTurnHandoffTasks[bid] = Task { @MainActor [weak self] in
                            guard let self else { return }
                            defer {
                                self.liveTurnHandoffTasks.removeValue(forKey: bid)
                            }
                            await runLiveTurnHandoff(
                                isStillHolding: { [weak self] in
                                    guard let self, self.connSeq == seqAtStart else { return false }
                                    return self.liveTurns[bid]?.turnId == holdTurnId
                                },
                                hasDurableReply: { [weak self] in
                                    guard let self else { return false }
                                    return hasDurableReplyForLiveTurn(messages: self.msgs[bid] ?? [], liveTurn: self.liveTurns[bid])
                                },
                                refreshMessages: { [weak self] in
                                    guard let self, self.connSeq == seqAtStart else { return }
                                    _ = try? await self.loadMessages(bid, force: true)
                                },
                                clearLiveTurn: { [weak self] in
                                    guard let self, let stillCur = self.liveTurns[bid], stillCur.turnId == holdTurnId else { return }
                                    if let finished = self.removeLiveTurn(bid) {
                                        let assistantId = durableAssistantIdForLiveTurn(messages: self.msgs[bid] ?? [], liveTurn: finished)
                                        self.finalizeRemovedLiveTurn(botId: bid, finished: finished, settledAssistantId: assistantId)
                                        if self.effectiveVisibleActiveChatId == bid {
                                            self.scheduleComposerPredictionTrigger(for: bid, debounceMs: 0, resetHold: false)
                                        }
                                    }
                                }
                            )
                        }
                    }
                } else if let finished = removeLiveTurn(st.id) {
                    liveTurnHandoffTasks.removeValue(forKey: st.id)?.cancel()
                    let assistantId = durableAssistantIdForLiveTurn(messages: msgs[st.id] ?? [], liveTurn: finished)
                    finalizeRemovedLiveTurn(botId: st.id, finished: finished, settledAssistantId: assistantId)
                }
            } else if let lt = st.liveTurn {
                let wasInHandoff = liveTurnHandoffTasks.removeValue(forKey: st.id).map { $0.cancel(); return true } ?? false
                mergeLiveTurn(st.id, incoming: lt, wasInHandoff: wasInHandoff)
            } else {
                liveTurnHandoffTasks.removeValue(forKey: st.id)?.cancel()
                pendingTurnChunks.removeValue(forKey: st.id)
                if let cur = removeLiveTurn(st.id) {
                    let assistantId = durableAssistantIdForLiveTurn(messages: msgs[st.id] ?? [], liveTurn: cur)
                    finalizeRemovedLiveTurn(botId: st.id, finished: cur, settledAssistantId: assistantId)
                    setBotTool(st.id, nil)
                }
            }
            if wasActiveTurn,
               !st.isBusy,
               !st.isCompacting,
               liveTurns[st.id] == nil,
               effectiveVisibleActiveChatId == st.id {
                scheduleComposerPredictionTrigger(for: st.id, debounceMs: 0, resetHold: false)
            }
            let latestPreview: String? = {
                guard !st.isBusy, let m = last[st.id], m.role != "user" else { return nil }; let p = plainPreview(m.body)
                return p.isEmpty ? nil : p
            }()
            LiveActivityManager.shared.handleBotStatus(st, bots: bots, latestSummary: latestPreview)
        case let .toolUse(payload):
            guard let bid = payload.botId, !bid.isEmpty else { break }
            if hasTerminalAssistantReplyForTurn(
                messages: msgs[bid] ?? [],
                turn: payload.turn,
                sessionId: payload.sessionId,
                afterMessageId: payload.afterMessageId,
                turnId: payload.turnId
            ) { break }
            let wasInHandoff = liveTurnHandoffTasks.removeValue(forKey: bid).map { $0.cancel(); return true } ?? false
            let incomingTurnId = payload.turnId ?? ""
            if let cur = liveTurns[bid],
               !isSameLiveTurnIdentity(
                   current: cur,
                   incomingTurnId: incomingTurnId,
                   incomingSessionId: payload.sessionId,
                   incomingTurn: payload.turn,
                   incomingAfterMessageId: payload.afterMessageId,
                   currentInHandoff: wasInHandoff
               ) {
                pendingTurnChunks.removeValue(forKey: bid)
            } else {
                flushPendingTurnChunks(for: bid)
            }
            let tool = payload.tool ?? ""; setBotTool(bid, tool); let seqVal = payload.seq ?? 0; let step = LiveTurnStep(seq: seqVal, kind: "tool", tool: tool, createdAt: payload.createdAt, order: payload.order); let incoming = LiveTurn(turnId: incomingTurnId, sessionId: payload.sessionId, turn: payload.turn, startedAt: payload.startedAt, afterMessageId: payload.afterMessageId, steps: tool.isEmpty && seqVal <= 0 ? nil : [step], tools: payload.tools, toolCount: payload.toolCount, lastTool: tool.isEmpty ? nil : tool, text: nil, segmentSeq: payload.segmentSeq, interimKind: payload.interimKind, interimText: payload.interimText, interimOrder: payload.interimOrder, segments: payload.segments, plan: payload.plan, textOffset: payload.textOffset, interimOffset: payload.interimOffset); mergeLiveTurn(bid, incoming: incoming, wasInHandoff: wasInHandoff)
            LiveActivityManager.shared.handleToolUse(botId: bid, tool: tool)
        case let .turnChunk(payload, rawSegmentsData):
            guard let bid = payload.botId, !bid.isEmpty else { break }; let chunk = payload.chunk ?? ""; let segSeq = payload.segmentSeq; let interimKind = payload.interimKind; let interimText = payload.interimText; let interimOrder = payload.interimOrder; let hasInterim = !(interimText ?? "").isEmpty || (segSeq ?? 0) > 0; if chunk.isEmpty && !hasInterim { break }; let turnId = payload.turnId ?? ""; let startedAt = payload.startedAt; let afterMessageId = payload.afterMessageId; let sessionId = payload.sessionId; let turnNum = payload.turn
            let existingLive = liveTurns[bid]
            let wasInHandoff = liveTurnHandoffTasks[bid] != nil
            let sameAsExistingLive = existingLive != nil && isSameLiveTurnIdentity(
                current: existingLive!,
                incomingTurnId: turnId,
                incomingSessionId: sessionId,
                incomingTurn: turnNum,
                incomingAfterMessageId: afterMessageId,
                currentInHandoff: wasInHandoff
            )
            if hasTerminalAssistantReplyForTurn(
                messages: msgs[bid] ?? [],
                turn: turnNum ?? (sameAsExistingLive ? existingLive?.turn : nil),
                sessionId: sessionId ?? (sameAsExistingLive ? existingLive?.sessionId : nil),
                afterMessageId: afterMessageId ?? (sameAsExistingLive ? existingLive?.afterMessageId : nil),
                turnId: turnId.isEmpty ? (sameAsExistingLive ? existingLive?.turnId : nil) : turnId
            ) { break }
            liveTurnHandoffTasks.removeValue(forKey: bid)?.cancel(); let incomingBatch = PendingTurnChunkBatch(turnId: turnId, sessionId: sessionId, turnNum: turnNum, startedAt: startedAt, afterMessageId: afterMessageId, chunk: chunk, segSeq: segSeq, interimKind: interimKind, interimText: interimText, interimOrder: interimOrder, rawSegmentsData: rawSegmentsData, textOffset: payload.textOffset, interimOffset: payload.interimOffset)
            if sameAsExistingLive, let cur = existingLive {
                let curSeq = pendingTurnChunks[bid]?.segSeq ?? cur.segmentSeq ?? 0; let inSeq = segSeq ?? 0
                if inSeq > curSeq {
                    flushPendingTurnChunks(for: bid)
                    applyTurnChunkBatch(botId: bid, batch: incomingBatch, wasInHandoff: wasInHandoff)
                } else if let pendingExisting = pendingTurnChunks[bid] {
                    if canCoalescePendingTurnChunk(pendingExisting, with: incomingBatch) {
                        mergePendingTurnChunk(
                            &pendingTurnChunks[bid]!,
                            turnId: turnId,
                            sessionId: sessionId,
                            turnNum: turnNum,
                            startedAt: startedAt,
                            afterMessageId: afterMessageId,
                            chunk: chunk,
                            segSeq: segSeq,
                            interimKind: interimKind,
                            interimText: interimText,
                            interimOrder: interimOrder,
                            rawSegmentsData: rawSegmentsData
                        )
                        scheduleTurnChunkFlush()
                    } else {
                        flushPendingTurnChunks(for: bid)
                        pendingTurnChunks[bid] = incomingBatch
                        scheduleTurnChunkFlush()
                    }
                } else { pendingTurnChunks[bid] = incomingBatch; scheduleTurnChunkFlush() }
            } else {
                if let cur = liveTurns[bid], isStaleLiveTurnEvent(current: cur, incomingTurnId: turnId, incomingSessionId: sessionId, incomingTurn: turnNum) { break }
                pendingTurnChunks.removeValue(forKey: bid)
                applyTurnChunkBatch(botId: bid, batch: incomingBatch, wasInHandoff: wasInHandoff)
            }
        case let .turnPlan(payload):
            guard let bid = payload.botId, !bid.isEmpty, let plan = payload.plan else { break }
            if hasTerminalAssistantReplyForTurn(
                messages: msgs[bid] ?? [],
                turn: payload.turn,
                sessionId: payload.sessionId,
                afterMessageId: payload.afterMessageId,
                turnId: payload.turnId
            ) { break }
            flushPendingTurnChunks(for: bid); let incoming = LiveTurn(turnId: payload.turnId ?? "", sessionId: payload.sessionId, turn: payload.turn, startedAt: payload.startedAt, afterMessageId: payload.afterMessageId, plan: plan)
            mergeLiveTurn(bid, incoming: incoming)
        case let .turnRetry(payload):
            guard let bid = payload.botId, !bid.isEmpty else { break }
            if hasTerminalAssistantReplyForTurn(
                messages: msgs[bid] ?? [],
                turn: payload.turn,
                sessionId: payload.sessionId,
                afterMessageId: payload.afterMessageId,
                turnId: payload.turnId
            ) { break }
            let incomingTurnId = payload.turnId ?? ""
            if let cur = liveTurns[bid], isStaleLiveTurnEvent(current: cur, incomingTurnId: incomingTurnId, incomingSessionId: payload.sessionId, incomingTurn: payload.turn) { break }
            flushPendingTurnChunks(for: bid)
            if let retry = payload.retry, retry.attempt > 0 {
                let incoming = LiveTurn(turnId: incomingTurnId, sessionId: payload.sessionId, turn: payload.turn, startedAt: payload.startedAt, afterMessageId: payload.afterMessageId, retry: retry)
                mergeLiveTurn(bid, incoming: incoming)
            } else if var cur = liveTurns[bid], cur.turnId == incomingTurnId || cur.turnId.isEmpty {
                if cur.retry != nil {
                    cur.retry = nil
                    setLiveTurn(bid, cur)
                }
            }
        case let .botRead(payload):
            applyBotReadPayload(payload)
        case let .botPinnedArtifacts(payload):
            pinnedArtifacts[payload.botId] = payload.artifacts
        case let .botCreated(st):
            if botIndex(for: st.id) == nil { bots.append(st) }
            applyBotReadStateFromStatus(st)
        case let .botDeleted(bid): removeBotState(bid)
        case .botTrashUpdated: Task { [weak self] in _ = try? await self?.loadTrashedBots() }
        case let .nodesChanged(list):
            if nodes != list { nodes = list }
            scheduleClusterStatusRefresh(seq: connSeq)
        case let .meshJoinRequest(req):
            lanJoinRequests.removeAll { $0.id == req.id }
            lanJoinRequests.append(req)
        case let .meshJoinRequestResolved(id):
            lanJoinRequests.removeAll { $0.id == id }
            scheduleClusterStatusRefresh(seq: connSeq)
        case let .meshInviteUsed(ev):
            lastMeshInviteUsed = ev; let name = ev.deviceName.trimmingCharacters(in: .whitespacesAndNewlines)
            showToast(t("meshInviteJoinedToast", ["name": name.isEmpty ? "Pebble" : name]))
            scheduleClusterStatusRefresh(seq: connSeq)
        case .meshDeviceRevoked:
            scheduleClusterStatusRefresh(seq: connSeq)
        case let .projectChanged(projectId, action):
            guard isMainWindowOpen || !projects.isEmpty else { break }
            let seq = connSeq
            Task { [weak self] in
                guard let self, self.connSeq == seq else { return }
                if !projectId.isEmpty,
                   action != "deleted",
                   self.projects.contains(where: { $0.id == projectId }) {
                    _ = try? await self.refreshProject(id: projectId)
                    if self.projectStatuses[projectId] != nil { _ = try? await self.refreshProjectStatus(id: projectId) }
                } else { _ = try? await self.refreshProjects(quiet: true) }
            }
        case .vaultUpdated:
            vaultRefreshSeq &+= 1; let seq = connSeq
            if vaultStatus != nil || !vaultItems.isEmpty {
                Task { [weak self] in
                    guard let self, self.connSeq == seq else { return }; await self.refreshVault(quiet: true)
                }
            }
        case let .desktopTarget(at): if activeDesktopTarget != at { activeDesktopTarget = at }
        case let .stageOpen(ev): pendingStageOpen = ev
        case let .terminalUpdated(term):
            if !term.id.isEmpty {
                terminalsById[term.id] = term
            }
        case let .terminalClosed(term):
            if !term.id.isEmpty {
                terminalsById.removeValue(forKey: term.id)
                pendingClosedTerminalId = term.id
            }
        case let .takeover(list):
            let oldIDs = Set(takeovers.map(\.id))
            let newIDs = Set(list.map(\.id))
            let removedIDs = oldIDs.subtracting(newIDs)
            let changed = takeovers != list
            if changed {
                takeovers = list
                if !list.isEmpty {
                    _ = ComposerPredictionLogic.clearForBots(list.compactMap(\.botId), in: &bots)
                }
            }
            if changed || list.isEmpty {
                if !removedIDs.isEmpty, Bundle.main.bundleURL.pathExtension == "app" {
                    UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: removedIDs.map { "takeover-\($0)" })
                }
                #if os(macOS)
                if changed {
                    for item in list where !oldIDs.contains(item.id) {
                        let botIdx = item.botId.flatMap { botIndex(for: $0) } ?? -1; let botObj = botIdx >= 0 ? bots[botIdx] : nil; let botName = item.botName ?? botObj?.displayName ?? item.botId ?? "Pebble"; let reason = (item.reason ?? "").isEmpty ? L.t("remoteDesktop") : (item.reason ?? ""); let matchedTask = item.taskId.flatMap { tid in item.botId.flatMap { task(for: tid, botId: $0) } }; let tgt = StageStateOps.resolveTakeoverTarget(takeover: item, task: matchedTask); let bid = (item.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                        let subLabel: String? = {
                            if let matchedTask { return LiveActivityCloneTracker.formatSubBotLabel(matchedTask) }
                            if let tid = item.taskId?.trimmingCharacters(in: .whitespacesAndNewlines), !tid.isEmpty { return tid }
                            return nil
                        }()
                        let targetDisplay = LiveActivityTakeoverPlanner.resolvedTargetDisplayName(target: tgt, targetName: item.targetName)
                        let subtitleParts = [subLabel, targetDisplay].compactMap { $0 }.filter { !$0.isEmpty }
                        let subtitle = subtitleParts.isEmpty ? nil : subtitleParts.joined(separator: " · ")
                        let deepLink = bid.isEmpty
                            ? "pebble://desktop?target=\(enc(tgt))"
                            : "pebble://desktop?target=\(enc(tgt))&bot=\(enc(bid))"
                        PushManager.shared.postLocalNotification(id: "takeover-\(item.id)", botId: item.botId, title: botName, body: reason, deepLink: deepLink, subtitle: subtitle, botName: botName, botAvatar: botObj?.avatar, botColor: botObj?.color, botIndex: botIdx, kind: "takeover", badgeCount: totalBadgeCount)
                    }
                }
                #endif
                syncTakeoverActivitiesAndNotifications(list)
            }
        case let .questions(list):
            if questions != list {
                questions = list
                if !list.isEmpty {
                    _ = ComposerPredictionLogic.clearForBots(list.map(\.botId), in: &bots)
                }
            }
        case let .secretRequests(list):
            if secrets != list {
                let oldIDs = Set(secrets.map(\.id))
                secrets = list
                if !list.isEmpty {
                    _ = ComposerPredictionLogic.clearForBots(list.map(\.botId), in: &bots)
                }
                #if os(macOS)
                for item in list where !oldIDs.contains(item.id) {
                    let botIdx = botIndex(for: item.botId) ?? -1; let botObj = botIdx >= 0 ? bots[botIdx] : nil; let botName = item.botName ?? botObj?.displayName ?? item.botId; PushManager.shared.postLocalNotification(id: "secret-\(item.id)", botId: item.botId, title: "\(botName) · \(L.t("secretWaitingBadge"))", body: L.t("taskWaitingSecretHint"), deepLink: "pebble://bot/\(enc(item.botId))", botName: botName, botAvatar: botObj?.avatar, botColor: botObj?.color, botIndex: botIdx, kind: "secret", badgeCount: totalBadgeCount)
                }
                #endif
            }
        case let .approvals(list):
            if approvals != list {
                let oldIDs = Set(approvals.map(\.id))
                approvals = list
                if !list.isEmpty {
                    _ = ComposerPredictionLogic.clearForBots(list.map(\.botId), in: &bots)
                }
                #if os(macOS)
                for item in list where !oldIDs.contains(item.id) {
                    let botIdx = botIndex(for: item.botId) ?? -1; let botObj = botIdx >= 0 ? bots[botIdx] : nil; let botName = item.botName ?? botObj?.displayName ?? item.botId; let label = item.toolName.isEmpty ? (item.title ?? L.t("approvalTitle")) : item.toolName; let summary = (item.summary ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let body = summary.isEmpty ? label : "\(label): \(summary)"; PushManager.shared.postLocalNotification(id: "approval-\(item.id)", botId: item.botId, title: "\(botName) · \(L.t("approvalWaitingBadge"))", body: body, deepLink: "pebble://bot/\(enc(item.botId))", subtitle: L.t("approvalWaitingBadge"), botName: botName, botAvatar: botObj?.avatar, botColor: botObj?.color, botIndex: botIdx, kind: "approval", badgeCount: totalBadgeCount)
                }
                #endif
                LiveActivityManager.shared.handleApprovals(list, bots: bots)
            }
        case let .routineUpdated(bid): reloadBotRoutines(bid)
        case let .routineRun(bid, run):
            if let run, run.status == "error", !bid.isEmpty {
                if !(isAppActive && activeChat == bid) { unread[bid, default: 0] += 1 }; let botIdx = botIndex(for: bid) ?? -1; let botObj = botIdx >= 0 ? bots[botIdx] : nil; let botName = botObj?.displayName ?? bid; let rtName = (run.routineName ?? run.routineId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let title = rtName.isEmpty ? botName : "\(botName) · \(L.t("rtRunErrorTitle", ["name": rtName]))"; let subtitle = rtName.isEmpty ? nil : L.t("rtRunErrorTitle", ["name": rtName]); let body = (run.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                PushManager.shared.postLocalNotification(id: "routine-err-\(run.id)", botId: bid, title: title, body: body.isEmpty ? L.t("rtStatusError") : plainPreview(body), deepLink: "pebble://bot/\(enc(bid))", subtitle: subtitle, botName: botName, botAvatar: botObj?.avatar, botColor: botObj?.color, botIndex: botIdx, kind: "routine_error", badgeCount: totalBadgeCount)
            }
            if !bid.isEmpty { reloadBotRoutines(bid) }
        case let .taskCreated(task):
            pendingTaskChunks.removeValue(forKey: task.id); setTaskStreamText(task.id, task.liveText ?? ""); setTaskTool(task.id, nil)
            if task.isActive && !task.isCrossBotCollab && !(task.kind == "routine" && task.delivery == "silent") {
                _ = ComposerPredictionLogic.clearForBots([task.botId], in: &bots)
            }
            upsertBotTask(task)
        case let .taskUpdated(task):
            flushPendingTaskChunks(for: task.id)
            upsertBotTask(task)
        case let .taskEvent(ev):
            guard !ev.taskId.isEmpty else { break }; var existing = taskEvents.removeValue(forKey: ev.taskId) ?? []
            upsertSortedBySeq(&existing, item: ev, seq: { $0.seq }, replaceExisting: true)
            setTaskEvents(ev.taskId, existing)
            if ev.seq > (taskFetchedMaxSeq[ev.taskId] ?? 0) { taskFetchedMaxSeq[ev.taskId] = ev.seq }
            reconcileTaskOutbox(taskId: ev.taskId, events: [ev], queuedItems: tasksById[ev.taskId]?.queuedItems)
        case let .taskCompleted(task):
            pendingTaskChunks.removeValue(forKey: task.id)
            let taskLabel: String = {
                let alias = (task.alias ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                if !alias.isEmpty { return alias.hasPrefix("@") ? alias : "@\(alias)" }
                return (task.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            }()
            let rawTaskBody = task.status == "failed" ? plainPreview(task.error ?? "") : plainPreview(task.output ?? "")
            let finishedSummary: String? = rawTaskBody.isEmpty ? nil : (taskLabel.isEmpty ? rawTaskBody : "\(taskLabel): \(rawTaskBody)")
            upsertBotTask(task, finishedSummary: task.isCrossBotCollab ? nil : finishedSummary); setTaskTool(task.id, nil); setTaskStreamText(task.id, nil)
            let shouldNotifyFailed = task.status == "failed" && task.delivery != "receipt"
            let shouldNotifySilentDone = task.status == "completed" && task.delivery == "silent" && !task.isCrossBotCollab
            if (shouldNotifyFailed || shouldNotifySilentDone), !task.botId.isEmpty {
                let botIdx = botIndex(for: task.botId) ?? -1
                let botObj = botIdx >= 0 ? bots[botIdx] : nil
                let botName = botObj?.displayName ?? task.botId
                let title = taskLabel.isEmpty ? botName : "\(botName) · \(taskLabel)"
                let fallbackBody = shouldNotifyFailed ? L.t("taskStatus_failed") : L.t("taskStatus_completed")
                PushManager.shared.postLocalNotification(id: "task-\(task.id)", botId: task.botId, title: title, body: rawTaskBody.isEmpty ? fallbackBody : rawTaskBody, deepLink: "pebble://bot/\(enc(task.botId))", subtitle: taskLabel.isEmpty ? nil : taskLabel, botName: botName, botAvatar: botObj?.avatar, botColor: botObj?.color, botIndex: botIdx, kind: shouldNotifyFailed ? "task_failed" : "task_completed", badgeCount: totalBadgeCount)
            }
        case let .taskChunk(taskId, chunk):
            pendingTaskChunks[taskId, default: ""] += chunk
            scheduleTaskChunkFlush()
        case let .taskToolUse(payload):
            guard let taskId = payload.taskId, !taskId.isEmpty else { break }; let tool = payload.tool ?? ""; setTaskTool(taskId, tool); let bid = payload.botId ?? ""; let isCrossBot = tasksById[taskId]?.isCrossBotCollab == true; if !bid.isEmpty && !isCrossBot { LiveActivityManager.shared.handleTaskToolUse(botId: bid, taskId: taskId, tool: tool) }
            if let toolsList = payload.tools, !toolsList.isEmpty,
               var cached = tasksById[taskId],
               cached.tools != toolsList {
                cached.tools = toolsList
                tasksById[taskId] = cached
                taskLiveChannels[taskId]?.latestTask = cached
            }
            if let seqNum = payload.seq, seqNum > 0 {
                let ev = BotTaskEvent(seq: seqNum, taskId: taskId, botId: bid, eventType: "tool_use", payload: JSONValue.object(["tool": .string(tool)]), createdAt: payload.createdAt); var existing = taskEvents.removeValue(forKey: taskId) ?? []
                if upsertSortedBySeq(&existing, item: ev, seq: { $0.seq }, replaceExisting: false) {
                    setTaskEvents(taskId, existing)
                } else {
                    taskEvents[taskId] = existing
                }
            } else { taskUnsequencedToolTick[taskId, default: 0] += 1 }
        case let .rippleUpdated(ripple):
            let wasActive = (ripples[ripple.botId] ?? []).contains { $0.id == ripple.id && $0.status == "active" }
            upsertRipple(ripple)
            if ripple.status == "active" && !wasActive {
                _ = ComposerPredictionLogic.clearForBots([ripple.botId], in: &bots)
            }
            rippleEventSeq[ripple.id, default: 0] += 1
        case let .ripplePost(post):
            var list = ripplePosts.removeValue(forKey: post.rippleId) ?? []
            upsertSortedBySeq(&list, item: post, seq: { $0.seq }, replaceExisting: false)
            ripplePosts[post.rippleId] = list
            rippleEventSeq[post.rippleId, default: 0] += 1
        case let .updateStatus(st): if updateStatus != st { updateStatus = st }
        case let .localEmbedStatus(st): if localEmbedStatus != st { localEmbedStatus = st }
        case .settingsChanged:
            let seq = connSeq
            Task { [weak self] in
                guard let self, self.connSeq == seq else { return }
                _ = try? await self.loadSettings()
                try? await self.refreshBots()
            }
        case .clusterStatusChanged:
            let seq = connSeq
            scheduleClusterStatusRefresh(seq: seq)
            Task { [weak self] in
                guard let self, self.connSeq == seq else { return }
                if let st = try? await self.fetchClusterStatus() {
                    self.liveOfflinePrimaryHosts = st.offlinePrimaryHosts ?? []
                }
            }
        case let .primaryHostOfflineAlerts(alerts):
            self.liveOfflinePrimaryHosts = alerts
        case let .systemAlerts(alerts):
            self.systemAlerts = alerts
        case let .cacheProbeUpdated(job):
            upsertCacheProbe(job)
            if job.isTerminal {
                Task { [weak self] in _ = try? await self?.loadCacheWindows() }
            }
        case let .syncMerged(synced, botIds):
            let seq = connSeq
            scheduleSyncMergedRefresh(seq: seq)
            if synced > 0 {
                let targeted = Set(botIds.filter { !$0.isEmpty })
                if targeted.isEmpty {
                    sseGen += 1
                    invalidateSyncedMessages(clearEtags: true)
                } else {
                    for bid in targeted { syncedMessageBots.remove(bid); messageGapBots.insert(bid); messageEtags.removeValue(forKey: bid) }
                }
                Task { [weak self] in
                    guard let self, self.connSeq == seq else { return }
                    if let bid = self.activeChat, targeted.isEmpty || targeted.contains(bid) { self.scheduleMessageLoadWithRetry(bid, force: true) }
                    try? await self.refreshBots()
                }
            }
        case .resyncRequired:
            let seq = connSeq; sseGen += 1; invalidateSyncedMessages(clearEtags: true)
            Task { [weak self] in
                guard let self, self.connSeq == seq else { return }; await self.resyncSnapshot()
            }
        case let .wakeupUpdated(targetKind, targetId, wakeups):
            applyWakeupsUpdate(targetKind: targetKind, targetId: targetId, wakeups: wakeups)
        case let .turnSteered(payload):
            guard let bid = payload.botId, !bid.isEmpty, (payload.taskId ?? "").isEmpty else { break }
            let nextAfterId = [payload.afterMessageId, payload.messageId]
                .compactMap { $0.map(fastTrimWhitespace) }
                .first { !$0.isEmpty }
            let nextTurnId = fastTrimWhitespace(payload.turnId ?? "")
            guard nextAfterId != nil || !nextTurnId.isEmpty else { break }
            if hasTerminalAssistantReplyForTurn(
                messages: msgs[bid] ?? [],
                turn: payload.turn,
                sessionId: payload.sessionId,
                afterMessageId: nextAfterId,
                turnId: nextTurnId.isEmpty ? nil : nextTurnId
            ) { break }
            let wasInHandoff = liveTurnHandoffTasks.removeValue(forKey: bid).map { $0.cancel(); return true } ?? false
            if let cur = liveTurns[bid] {
                if !nextTurnId.isEmpty && isStaleLiveTurnEvent(current: cur, incomingTurnId: nextTurnId, incomingSessionId: payload.sessionId, incomingTurn: payload.turn) {
                    break
                }
                if isSameLiveTurnIdentity(
                    current: cur,
                    incomingTurnId: nextTurnId,
                    incomingSessionId: payload.sessionId,
                    incomingTurn: payload.turn,
                    incomingAfterMessageId: nextAfterId,
                    currentInHandoff: wasInHandoff
                ) {
                    flushPendingTurnChunks(for: bid)
                    var updated = liveTurns[bid] ?? cur
                    if !nextTurnId.isEmpty {
                        if updated.turnId.isEmpty {
                            LiveProseFoldState.migrateTurnKeys(botId: bid, fromTurnId: updated.turnId, toTurnId: nextTurnId, expandedBubbleIds: &expandedBubbleIds)
                        }
                        updated.turnId = nextTurnId
                    }
                    if let sid = payload.sessionId, !sid.isEmpty { updated.sessionId = sid }
                    if let tn = payload.turn, tn > 0 { updated.turn = tn }
                    if let sa = payload.startedAt, sa > 0, (updated.startedAt ?? 0) <= 0 { updated.startedAt = sa }
                    if let aid = nextAfterId { updated.afterMessageId = aid }
                    setLiveTurn(bid, updated)
                } else {
                    pendingTurnChunks.removeValue(forKey: bid)
                    finalizeRemovedLiveTurn(botId: bid, finished: cur)
                    setBotTool(bid, nil)
                    let fresh = LiveTurn(
                        turnId: nextTurnId,
                        sessionId: payload.sessionId ?? cur.sessionId,
                        turn: payload.turn ?? cur.turn,
                        startedAt: payload.startedAt ?? Int64(Date().timeIntervalSince1970 * 1000),
                        afterMessageId: nextAfterId ?? cur.afterMessageId,
                        steps: nil, tools: nil, toolCount: nil, lastTool: nil, text: nil,
                        segmentSeq: nil, interimKind: nil, interimText: nil, interimOrder: nil, segments: nil, plan: nil
                    )
                    setLiveTurn(bid, fresh)
                }
            } else {
                pendingTurnChunks.removeValue(forKey: bid)
                let fresh = LiveTurn(
                    turnId: nextTurnId,
                    sessionId: payload.sessionId,
                    turn: payload.turn,
                    startedAt: payload.startedAt ?? Int64(Date().timeIntervalSince1970 * 1000),
                    afterMessageId: nextAfterId,
                    steps: nil, tools: nil, toolCount: nil, lastTool: nil, text: nil,
                    segmentSeq: nil, interimKind: nil, interimText: nil, interimOrder: nil, segments: nil, plan: nil
                )
                setLiveTurn(bid, fresh)
            }
        case .ignored: break
        }
    }
    private func reloadBotRoutines(_ bid: String) {
        let seq = connSeq
        Task { [weak self] in
            guard let self, self.connSeq == seq else { return }
            if let r: RoutinesResp = try? await self.callAPI("/api/bots/\(enc(bid))/routines"),
               self.connSeq == seq {
                self.routines[bid] = (r.routines ?? []).map { item in
                    var copy = item; if (copy.botId ?? "").isEmpty { copy.botId = bid }; return copy
                }
                self.syncBotRoutineErrorCount(bid)
            }
        }
    }
}
