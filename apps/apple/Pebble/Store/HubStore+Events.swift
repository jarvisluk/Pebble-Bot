import Foundation

struct PendingTurnChunkBatch {
    var turnId: String
    var sessionId: String?
    var turnNum: Int?
    var startedAt: Int64?
    var chunk: String
    var segSeq: Int?
    var interimKind: String?
    var interimText: String?
    var segments: [LiveTurnSegment]?
}

extension HubStore {
    var totalBadgeCount: Int {
        computeAppBadgeCount(
            unread: unread,
            takeoverCount: takeovers.count,
            approvalCount: approvals.count,
            questionCount: questions.count,
            secretCount: secrets.count
        )
    }

    func syncAppBadge(force: Bool = false) {
        guard !ephemeralPrefs else { return }
        guard force || connState == .connected else { return }
        PushManager.shared.setAppBadgeCount(totalBadgeCount)
    }

    func mergePendingRemoteUnread(validBotIds: Set<String>? = nil) {
        guard !ephemeralPrefs else { return }
        let pending = PebbleNotificationBadgeStore.consumePendingBotUnread()
        guard !pending.isEmpty else { return }
        for (botId, delta) in pending where delta > 0 {
            if let validBotIds, !validBotIds.contains(botId) { continue }
            if isAppActive && activeChat == botId { continue }
            unread[botId, default: 0] += delta
        }
    }

    func setAppActive(_ active: Bool) {
        isAppActive = active
        guard active else { return }
        mergePendingRemoteUnread()
        if let botId = activeChat, !botId.isEmpty {
            if (unread[botId] ?? 0) > 0 {
                unread[botId] = nil
            }
            PushManager.shared.clearDeliveredNotifications(for: botId)
        }
        syncAppBadge()
    }

    func setActiveChat(_ botId: String?) {
        activeChat = botId
        if let botId, isAppActive {
            unread[botId] = nil
            PushManager.shared.clearDeliveredNotifications(for: botId)
        }
    }

    func clearActiveChat(ifMatching botId: String) {
        if activeChat == botId {
            activeChat = nil
        }
    }

    func toggleUnread(_ id: String) {
        if (unread[id] ?? 0) > 0 {
            unread[id] = nil
        } else {
            unread[id] = 1
        }
    }

    func removeBotState(_ id: String) {
        pendingTurnChunks.removeValue(forKey: id)
        bots.removeAll { $0.id == id }
        msgs[id] = nil
        messageSyncSeq[id] = nil
        loadingMessageBots.remove(id)
        last[id] = nil
        unread[id] = nil
        tools[id] = nil
        if let old = liveTurns.removeValue(forKey: id) {
            expandedLiveTurnIds.remove(liveTurnExpandKey(botId: id, turnId: old.turnId))
        }
        cancelPersistTask(for: id)
        hydratedMessageBots.remove(id)
        syncedMessageBots.remove(id)
        messageEtags.removeValue(forKey: id)
        if canPersistChatCache, let scope = activeCacheScope, !scope.isEmpty {
            let cache = chatCache
            Task { await cache.deleteBot(scope: scope, botId: id) }
            scheduleBotSnapshotPersist()
        }
        if let removedTasks = tasks.removeValue(forKey: id) {
            for t in removedTasks {
                pendingTaskChunks.removeValue(forKey: t.id)
                taskEvents.removeValue(forKey: t.id)
                taskTools.removeValue(forKey: t.id)
                taskStreamText.removeValue(forKey: t.id)
                taskUnsequencedToolTick.removeValue(forKey: t.id)
                taskFetchedMaxSeq.removeValue(forKey: t.id)
            }
        }
        if let removedRipples = ripples.removeValue(forKey: id) {
            for r in removedRipples {
                ripplePosts.removeValue(forKey: r.id)
                rippleEventSeq.removeValue(forKey: r.id)
            }
        }
    }

    func liveTurnExpandKey(botId: String, turnId: String) -> String {
        turnId.isEmpty ? "bot:\(botId)" : turnId
    }

    func syncLiveTurns(from list: [BotStatus]) {
        flushAllPendingTurnChunks()
        let validIds = Set(list.map(\.id))
        for key in Array(liveTurns.keys) where !validIds.contains(key) {
            if let old = liveTurns.removeValue(forKey: key) {
                expandedLiveTurnIds.remove(liveTurnExpandKey(botId: key, turnId: old.turnId))
            }
        }
        for st in list {
            if !st.isBusy || st.isCompacting {
                tools.removeValue(forKey: st.id)
                if let old = liveTurns.removeValue(forKey: st.id) {
                    expandedLiveTurnIds.remove(liveTurnExpandKey(botId: st.id, turnId: old.turnId))
                }
            } else if let lt = st.liveTurn {
                mergeLiveTurn(st.id, incoming: lt)
            } else if let old = liveTurns.removeValue(forKey: st.id) {
                expandedLiveTurnIds.remove(liveTurnExpandKey(botId: st.id, turnId: old.turnId))
            }
        }
    }

    func mergeLiveTurn(_ botId: String, incoming: LiveTurn) {
        if let cur = liveTurns[botId] {
            let sameTurn = (cur.turnId == incoming.turnId) || incoming.turnId.isEmpty || cur.turnId.isEmpty
            if sameTurn {
                var merged = cur
                if !incoming.turnId.isEmpty { merged.turnId = incoming.turnId }
                if let sid = incoming.sessionId, !sid.isEmpty { merged.sessionId = sid }
                if let tn = incoming.turn { merged.turn = tn }
                if let sa = incoming.startedAt, sa > 0 { merged.startedAt = sa }

                var steps = cur.steps ?? []
                var maxSeq = steps.map(\.seq).max() ?? 0
                var seen = Set(steps.map(\.seq))
                for rawStep in incoming.sortedSteps {
                    var s = rawStep
                    if s.seq <= 0 {
                        maxSeq += 1
                        s.seq = maxSeq
                    }
                    if seen.insert(s.seq).inserted {
                        steps.append(s)
                        if s.seq > maxSeq { maxSeq = s.seq }
                    }
                }
                steps.sort { $0.seq < $1.seq }
                if steps.count > 200 {
                    steps = Array(steps.suffix(200))
                }
                merged.steps = steps.isEmpty ? nil : steps

                let curToolTotal = cur.toolCount ?? countToolCalls(cur.tools)
                let inToolTotal = incoming.toolCount ?? countToolCalls(incoming.tools)
                let bestCount = max(curToolTotal, inToolTotal, steps.count)
                merged.toolCount = bestCount > 0 ? bestCount : nil

                if countToolCalls(incoming.tools) >= countToolCalls(cur.tools), let inTools = incoming.tools, !inTools.isEmpty {
                    merged.tools = inTools
                } else if merged.tools == nil, let inTools = incoming.tools, !inTools.isEmpty {
                    merged.tools = inTools
                }

                if let latestStepTool = steps.last?.tool, !latestStepTool.isEmpty {
                    merged.lastTool = latestStepTool
                } else if let lt = incoming.lastTool, !lt.isEmpty {
                    merged.lastTool = lt
                }

                let curText = cur.text ?? ""
                let inText = incoming.text ?? ""
                if inText.isEmpty {
                    merged.text = curText.isEmpty ? nil : curText
                } else if curText.isEmpty || inText.count >= curText.count {
                    merged.text = inText
                } else {
                    merged.text = curText
                }

                mergeInterimState(into: &merged, from: incoming)

                liveTurns[botId] = merged
                return
            } else {
                expandedLiveTurnIds.remove(liveTurnExpandKey(botId: botId, turnId: cur.turnId))
            }
        }
        var fresh = incoming
        if (fresh.startedAt ?? 0) <= 0 {
            fresh.startedAt = Int64(Date().timeIntervalSince1970 * 1000)
        }
        if var steps = fresh.steps, !steps.isEmpty {
            for idx in steps.indices where steps[idx].seq <= 0 {
                steps[idx].seq = idx + 1
            }
            steps.sort { $0.seq < $1.seq }
            fresh.steps = steps
        }
        if (fresh.interimText ?? "").isEmpty, let t = fresh.text?.trimmingCharacters(in: .whitespacesAndNewlines), !t.isEmpty {
            fresh.interimText = t
            if (fresh.interimKind ?? "").isEmpty { fresh.interimKind = "prose" }
            if (fresh.segmentSeq ?? 0) == 0 { fresh.segmentSeq = 1 }
        }
        liveTurns[botId] = fresh
    }

    private func mergeInterimState(into target: inout LiveTurn, from incoming: LiveTurn, deltaChunk: String = "") {
        let curSeq = target.segmentSeq ?? 0
        let inSeq = incoming.segmentSeq ?? 0
        let inKind = (incoming.interimKind ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let inInterim = incoming.interimText ?? ""
        let maxLiveChars = 64 * 1024

        if inSeq > curSeq {
            target.segmentSeq = inSeq
            if !inKind.isEmpty { target.interimKind = inKind }
            if !inInterim.isEmpty {
                target.interimText = inInterim
            } else if (target.interimKind ?? "") == "prose", !deltaChunk.isEmpty {
                let startTrimmed = String(deltaChunk.drop(while: { $0.isWhitespace }))
                target.interimText = startTrimmed.count > maxLiveChars ? String(startTrimmed.prefix(maxLiveChars)) : startTrimmed
            } else {
                target.interimText = ""
            }
        } else if inSeq == curSeq, inSeq > 0 {
            if !inKind.isEmpty && (target.interimKind ?? "").isEmpty {
                target.interimKind = inKind
            }
            let curInterim = target.interimText ?? ""
            if inInterim.count >= curInterim.count && inInterim != curInterim {
                target.interimText = inInterim
            } else if inKind == "thought" && !inInterim.isEmpty && inInterim != curInterim {
                target.interimText = inInterim
            } else if (target.interimKind ?? "") == "prose" && inInterim.isEmpty && !deltaChunk.isEmpty {
                if curInterim.count < maxLiveChars {
                    let rem = maxLiveChars - curInterim.count
                    target.interimText = curInterim + (deltaChunk.count > rem ? String(deltaChunk.prefix(rem)) : deltaChunk)
                }
            }
        } else if curSeq == 0, (!inInterim.isEmpty || !deltaChunk.isEmpty) {
            target.segmentSeq = inSeq > 0 ? inSeq : 1
            target.interimKind = inKind.isEmpty ? "prose" : inKind
            if !inInterim.isEmpty {
                target.interimText = inInterim
            } else {
                let startTrimmed = String(deltaChunk.drop(while: { $0.isWhitespace }))
                target.interimText = startTrimmed.count > maxLiveChars ? String(startTrimmed.prefix(maxLiveChars)) : startTrimmed
            }
        }

        if let inSegments = incoming.segments, !inSegments.isEmpty {
            var bySeq: [Int: LiveTurnSegment] = [:]
            for seg in target.segments ?? [] { bySeq[seg.seq] = seg }
            for seg in inSegments where !seg.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                bySeq[seg.seq] = seg
            }
            var mergedSegs = bySeq.values.sorted { $0.seq < $1.seq }
            if mergedSegs.count > 40 {
                mergedSegs = Array(mergedSegs.suffix(40))
            }
            target.segments = mergedSegs.isEmpty ? nil : mergedSegs
        }

        if let inPlan = incoming.plan, inPlan.total > 0 {
            target.plan = inPlan
        }
    }

    private func decodeLiveTurnSegments(_ raw: Any?) -> [LiveTurnSegment]? {
        guard let raw else { return nil }
        return decodeAny(raw, as: [LiveTurnSegment].self)
    }

    private func decodeLiveTurnPlan(_ raw: Any?) -> LiveTurnPlan? {
        guard let raw else { return nil }
        guard let plan = decodeAny(raw, as: LiveTurnPlan.self), plan.total > 0 else { return nil }
        return plan
    }

    func pushIncoming(_ botId: String, _ msg: ChatMessage) {
        var list = msgs[botId] ?? []
        if list.contains(where: { $0.id == msg.id }) { return }
        if msg.role == "context_rotation", let sid = msg.sessionId, !sid.isEmpty, (msg.turn ?? 0) == 0,
           let insertAt = list.firstIndex(where: { $0.sessionId == sid && $0.role != "context_rotation" }) {
            list.insert(msg, at: insertAt)
        } else {
            list.append(msg)
        }
        msgs[botId] = list
        if !isSyntheticLocalMessage(msg) {
            messageEtags.removeValue(forKey: botId)
            scheduleBotCachePersist(botId)
        }
        if msg.role != "system" && msg.role != "context_rotation" {
            let redundantAgentReply = isRedundantAgentReply(msg, in: list, currentLast: last[botId])
            if !redundantAgentReply {
                last[botId] = msg
                if !isSyntheticLocalMessage(msg) {
                    scheduleBotSnapshotPersist()
                }
                if msg.role != "user" && !(isAppActive && activeChat == botId) {
                    unread[botId, default: 0] += 1
                }
                if msg.role != "user" {
                    let botIdx = bots.firstIndex(where: { $0.id == botId }) ?? -1
                    let botObj = botIdx >= 0 ? bots[botIdx] : nil
                    let botName = botObj?.displayName ?? botId
                    let preview = plainPreview(msg.body)
                    let notifBody: String
                    if msg.role == "agent_reply" {
                        let label = L.t("agentReplyLabel")
                        notifBody = preview.isEmpty ? label : "\(label): \(preview)"
                    } else {
                        notifBody = preview.isEmpty ? L.t("newMessage") : preview
                    }
                    PushManager.shared.postLocalNotification(
                        id: "msg-\(msg.id)",
                        botId: botId,
                        title: botName,
                        body: notifBody,
                        deepLink: "pebble://bot/\(enc(botId))",
                        botName: botName,
                        botAvatar: botObj?.avatar,
                        botColor: botObj?.color,
                        botIndex: botIdx,
                        kind: "bot_message",
                        badgeCount: totalBadgeCount
                    )
                }
            }
        }
    }

    func updateIncoming(_ botId: String, _ msg: ChatMessage) {
        markMessageUpdated(msg.id)
        if var list = msgs[botId], let idx = list.firstIndex(where: { $0.id == msg.id }) {
            let merged = mergeMessageUpdate(existing: list[idx], incoming: msg)
            list[idx] = merged
            msgs[botId] = list
            if last[botId]?.id == msg.id {
                last[botId] = merged
            }
        } else if let existingLast = last[botId], existingLast.id == msg.id {
            last[botId] = mergeMessageUpdate(existing: existingLast, incoming: msg)
        }
        messageEtags.removeValue(forKey: botId)
        scheduleBotCachePersist(botId)
    }

    private func upsertBot(_ st: BotStatus) {
        if let i = bots.firstIndex(where: { $0.id == st.id }) { bots[i] = st } else { bots.append(st) }
    }

    func startStream(_ url: String, _ tok: String) {
        let seq = connSeq
        sseGen += 1
        invalidateSyncedMessages()
        stream.start(base: url, token: tok,
                     onStatus: { [weak self] ok in
                         guard let self, self.connSeq == seq else { return }
                         if !ok {
                             self.sseGen += 1
                             self.invalidateSyncedMessages()
                         }
                         if self.online != ok { self.online = ok }
                     },
                     onUnauthorized: { [weak self] in
                         guard let self, self.connSeq == seq else { return }
                         self.sseGen += 1
                         self.invalidateSyncedMessages()
                         #if os(macOS)
                         if self.managedMode && DesktopHostManager.shared.ready {
                             Task { @MainActor [weak self] in
                                 guard let self, self.connSeq == seq, self.managedMode, self.baseURL == url else { return }
                                 await DesktopHostManager.shared.refreshStatus()
                                 guard self.connSeq == seq, self.managedMode, self.baseURL == url else { return }
                                 let snap = DesktopHostManager.shared.snapshot
                                 let snapURL = self.normalizeEndpointURL(snap.activeUrl)
                                 if !snapURL.isEmpty, snapURL == self.baseURL, snap.activeToken != tok {
                                     if self.authToken != snap.activeToken {
                                         self.authToken = snap.activeToken
                                         PushManager.shared.configureConnection(base: self.baseURL, token: snap.activeToken)
                                     }
                                     self.connState = .connected
                                     self.connError = ""
                                     self.startStream(self.baseURL, snap.activeToken)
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
                         self.online = false
                         LiveActivityManager.shared.endAll()
                         self.connState = .unauthorized
                         self.connError = L.t("needsToken")
                     },
                     onResyncNeeded: { [weak self] in
                         guard let self, self.connSeq == seq else { return }
                         self.sseGen += 1
                         self.invalidateSyncedMessages()
                         Task { [weak self] in
                             guard let self, self.connSeq == seq else { return }
                             await self.resyncSnapshot()
                         }
                     },
                     onEvent: { [weak self] type, p in
                         guard let self, self.connSeq == seq else { return }
                         self.handleEvent(type, p, url: url, tok: tok)
                     })
    }

    func clearPendingStreamChunks() {
        turnChunkFlushTask?.cancel()
        turnChunkFlushTask = nil
        pendingTurnChunks.removeAll(keepingCapacity: false)
        taskChunkFlushTask?.cancel()
        taskChunkFlushTask = nil
        pendingTaskChunks.removeAll(keepingCapacity: false)
    }

    func flushPendingTurnChunks(for botId: String) {
        guard let batch = pendingTurnChunks.removeValue(forKey: botId) else { return }
        applyTurnChunkBatch(botId: botId, batch: batch)
        if pendingTurnChunks.isEmpty {
            turnChunkFlushTask?.cancel()
            turnChunkFlushTask = nil
        }
    }

    func flushAllPendingTurnChunks() {
        turnChunkFlushTask?.cancel()
        turnChunkFlushTask = nil
        guard !pendingTurnChunks.isEmpty else { return }
        let batches = pendingTurnChunks
        pendingTurnChunks.removeAll(keepingCapacity: true)
        for (bid, batch) in batches {
            applyTurnChunkBatch(botId: bid, batch: batch)
        }
    }

    private func scheduleTurnChunkFlush() {
        guard turnChunkFlushTask == nil else { return }
        turnChunkFlushTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(50))
            guard let self, !Task.isCancelled else { return }
            self.turnChunkFlushTask = nil
            self.flushAllPendingTurnChunks()
        }
    }

    private func applyTurnChunkBatch(botId bid: String, batch: PendingTurnChunkBatch) {
        let chunk = batch.chunk
        let segSeq = batch.segSeq
        let interimKind = batch.interimKind
        let interimText = batch.interimText
        let segments = batch.segments
        let hasInterim = !(interimText ?? "").isEmpty || (segSeq ?? 0) > 0
        if chunk.isEmpty && !hasInterim { return }

        let turnId = batch.turnId
        let startedAt = batch.startedAt
        let sessionId = batch.sessionId
        let turnNum = batch.turnNum
        let maxLiveChars = 64 * 1024
        if var cur = liveTurns[bid],
           (cur.turnId == turnId || turnId.isEmpty || cur.turnId.isEmpty) {
            if !turnId.isEmpty && cur.turnId.isEmpty { cur.turnId = turnId }
            if (cur.startedAt ?? 0) <= 0, let startedAt, startedAt > 0 { cur.startedAt = startedAt }
            if (cur.sessionId ?? "").isEmpty, let sessionId, !sessionId.isEmpty { cur.sessionId = sessionId }
            if (cur.turn ?? 0) <= 0, let turnNum, turnNum > 0 { cur.turn = turnNum }
            if !chunk.isEmpty {
                let existing = cur.text ?? ""
                if existing.count < maxLiveChars {
                    let rem = maxLiveChars - existing.count
                    cur.text = existing + (chunk.count > rem ? String(chunk.prefix(rem)) : chunk)
                }
            }
            let fallbackInterim = !hasInterim && !chunk.isEmpty
                ? (cur.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                : interimText
            let fallbackKind = !hasInterim && !chunk.isEmpty ? "prose" : interimKind
            mergeInterimState(
                into: &cur,
                from: LiveTurn(
                    turnId: turnId,
                    segmentSeq: segSeq,
                    interimKind: fallbackKind,
                    interimText: fallbackInterim,
                    segments: segments
                ),
                deltaChunk: chunk
            )
            liveTurns[bid] = cur
        } else {
            if let old = liveTurns[bid] {
                expandedLiveTurnIds.remove(liveTurnExpandKey(botId: bid, turnId: old.turnId))
            }
            let trimmedChunk = chunk.count > maxLiveChars ? String(chunk.prefix(maxLiveChars)) : chunk
            let effectiveInterim = (interimText ?? "").isEmpty
                ? trimmedChunk.trimmingCharacters(in: .whitespacesAndNewlines)
                : (interimText ?? "")
            let effectiveKind = (interimKind ?? "").isEmpty && !effectiveInterim.isEmpty ? "prose" : interimKind
            liveTurns[bid] = LiveTurn(
                turnId: turnId,
                sessionId: sessionId,
                turn: turnNum,
                startedAt: startedAt ?? Int64(Date().timeIntervalSince1970 * 1000),
                steps: nil,
                tools: nil,
                toolCount: nil,
                lastTool: nil,
                text: trimmedChunk.isEmpty ? nil : trimmedChunk,
                segmentSeq: segSeq ?? (effectiveInterim.isEmpty ? nil : 1),
                interimKind: effectiveKind,
                interimText: effectiveInterim.isEmpty ? nil : effectiveInterim,
                segments: segments,
                plan: nil
            )
        }
    }

    private func appendBoundedTaskStream(_ taskId: String, chunk: String) {
        let maxTaskStreamChars = 64 * 1024
        let combined = (taskStreamText[taskId] ?? "") + chunk
        if combined.count > maxTaskStreamChars {
            taskStreamText[taskId] = String(combined.suffix(maxTaskStreamChars))
        } else {
            taskStreamText[taskId] = combined
        }
    }

    private func flushPendingTaskChunks(for taskId: String) {
        guard let chunk = pendingTaskChunks.removeValue(forKey: taskId), !chunk.isEmpty else { return }
        appendBoundedTaskStream(taskId, chunk: chunk)
        if pendingTaskChunks.isEmpty {
            taskChunkFlushTask?.cancel()
            taskChunkFlushTask = nil
        }
    }

    private func flushAllPendingTaskChunks() {
        taskChunkFlushTask?.cancel()
        taskChunkFlushTask = nil
        guard !pendingTaskChunks.isEmpty else { return }
        let pending = pendingTaskChunks
        pendingTaskChunks.removeAll(keepingCapacity: true)
        for (taskId, chunk) in pending where !chunk.isEmpty {
            appendBoundedTaskStream(taskId, chunk: chunk)
        }
    }

    private func scheduleTaskChunkFlush() {
        guard taskChunkFlushTask == nil else { return }
        taskChunkFlushTask = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(50))
            guard let self, !Task.isCancelled else { return }
            self.taskChunkFlushTask = nil
            self.flushAllPendingTaskChunks()
        }
    }

    private func handleEvent(_ type: String, _ p: [String: Any], url: String, tok: String) {
        switch type {
        case "message":
            if let bid = p["botId"] as? String, let m = decodeAny(p, as: ChatMessage.self) {
                flushPendingTurnChunks(for: bid)
                if m.role == "agent_reply" {
                    let matchesLive: Bool = {
                        guard let cur = liveTurns[bid] else { return false }
                        let turnMatch = (cur.turn ?? 0) <= 0 || (m.turn ?? 0) <= 0 || m.turn == cur.turn
                        let sessMatch = (cur.sessionId ?? "").isEmpty || (m.sessionId ?? "").isEmpty || cur.sessionId == m.sessionId
                        return turnMatch && sessMatch
                    }()
                    if matchesLive {
                        if let finished = liveTurns.removeValue(forKey: bid) {
                            let key = liveTurnExpandKey(botId: bid, turnId: finished.turnId)
                            if expandedLiveTurnIds.remove(key) != nil {
                                expandedAgentReplyIds.insert(m.id)
                            }
                        }
                        tools.removeValue(forKey: bid)
                    }
                } else if m.role == "assistant" {
                    let isTurnFinal = (m.durationMs ?? 0) > 0
                        || (m.costUsd ?? 0) > 0
                        || (m.contextTokens ?? 0) > 0
                        || !(m.tools ?? []).isEmpty
                    if isTurnFinal,
                       let cur = liveTurns[bid],
                       let turn = cur.turn, turn > 0, m.turn == turn,
                       (cur.sessionId ?? "").isEmpty || cur.sessionId == m.sessionId {
                        if let finished = liveTurns.removeValue(forKey: bid) {
                            expandedLiveTurnIds.remove(liveTurnExpandKey(botId: bid, turnId: finished.turnId))
                        }
                        tools.removeValue(forKey: bid)
                    }
                }
                pushIncoming(bid, m)
            }
        case "message_updated":
            if let bid = p["botId"] as? String, let m = decodeAny(p, as: ChatMessage.self) { updateIncoming(bid, m) }
        case "bot_status":
            if let st = decodeAny(p, as: BotStatus.self) {
                flushPendingTurnChunks(for: st.id)
                upsertBot(st)
                if !st.isBusy || st.isCompacting {
                    tools.removeValue(forKey: st.id)
                    if let finished = liveTurns.removeValue(forKey: st.id) {
                        expandedLiveTurnIds.remove(liveTurnExpandKey(botId: st.id, turnId: finished.turnId))
                    }
                } else if let lt = st.liveTurn {
                    mergeLiveTurn(st.id, incoming: lt)
                } else if let cur = liveTurns[st.id], !cur.turnId.isEmpty {
                    liveTurns.removeValue(forKey: st.id)
                    expandedLiveTurnIds.remove(liveTurnExpandKey(botId: st.id, turnId: cur.turnId))
                }
                let latestPreview: String? = {
                    guard !st.isBusy, let m = last[st.id], m.role != "user" else { return nil }
                    let p = plainPreview(m.body)
                    return p.isEmpty ? nil : p
                }()
                LiveActivityManager.shared.handleBotStatus(st, bots: bots, latestSummary: latestPreview)
            }
        case "tool_use":
            if let bid = p["botId"] as? String {
                flushPendingTurnChunks(for: bid)
                let tool = (p["tool"] as? String) ?? ""
                if tools[bid] != tool { tools[bid] = tool }
                let seqVal = (p["seq"] as? NSNumber)?.intValue ?? 0
                let step = LiveTurnStep(
                    seq: seqVal,
                    kind: "tool",
                    tool: tool,
                    createdAt: epochMsFromAny(p["createdAt"])
                )
                let incoming = LiveTurn(
                    turnId: (p["turnId"] as? String) ?? "",
                    sessionId: p["sessionId"] as? String,
                    turn: (p["turn"] as? NSNumber)?.intValue,
                    startedAt: epochMsFromAny(p["startedAt"]),
                    steps: tool.isEmpty && seqVal <= 0 ? nil : [step],
                    tools: p["tools"] as? [String],
                    toolCount: (p["toolCount"] as? NSNumber)?.intValue,
                    lastTool: tool.isEmpty ? nil : tool,
                    text: nil,
                    segmentSeq: (p["segmentSeq"] as? NSNumber)?.intValue,
                    interimKind: p["interimKind"] as? String,
                    interimText: p["interimText"] as? String,
                    segments: decodeLiveTurnSegments(p["segments"]),
                    plan: decodeLiveTurnPlan(p["plan"])
                )
                mergeLiveTurn(bid, incoming: incoming)
                LiveActivityManager.shared.handleToolUse(botId: bid, tool: tool)
            }
        case "turn_chunk":
            if let bid = p["botId"] as? String {
                let chunk = (p["chunk"] as? String) ?? ""
                let segSeq = (p["segmentSeq"] as? NSNumber)?.intValue
                let interimKind = p["interimKind"] as? String
                let interimText = p["interimText"] as? String
                let segments = decodeLiveTurnSegments(p["segments"])
                let hasInterim = !(interimText ?? "").isEmpty || (segSeq ?? 0) > 0
                if chunk.isEmpty && !hasInterim { break }

                let turnId = (p["turnId"] as? String) ?? ""
                let startedAt = epochMsFromAny(p["startedAt"])
                let sessionId = p["sessionId"] as? String
                let turnNum = (p["turn"] as? NSNumber)?.intValue
                let incomingBatch = PendingTurnChunkBatch(
                    turnId: turnId,
                    sessionId: sessionId,
                    turnNum: turnNum,
                    startedAt: startedAt,
                    chunk: chunk,
                    segSeq: segSeq,
                    interimKind: interimKind,
                    interimText: interimText,
                    segments: segments
                )

                if let cur = liveTurns[bid],
                   (cur.turnId == turnId || turnId.isEmpty || cur.turnId.isEmpty) {
                    let curSeq = pendingTurnChunks[bid]?.segSeq ?? cur.segmentSeq ?? 0
                    let inSeq = segSeq ?? 0
                    if inSeq > curSeq {
                        flushPendingTurnChunks(for: bid)
                        applyTurnChunkBatch(botId: bid, batch: incomingBatch)
                    } else if var existing = pendingTurnChunks[bid] {
                        if existing.turnId.isEmpty && !turnId.isEmpty { existing.turnId = turnId }
                        if (existing.sessionId ?? "").isEmpty, let sessionId, !sessionId.isEmpty { existing.sessionId = sessionId }
                        if (existing.turnNum ?? 0) <= 0, let turnNum, turnNum > 0 { existing.turnNum = turnNum }
                        if (existing.startedAt ?? 0) <= 0, let startedAt, startedAt > 0 { existing.startedAt = startedAt }
                        if !chunk.isEmpty { existing.chunk += chunk }
                        if let segSeq, segSeq > (existing.segSeq ?? 0) { existing.segSeq = segSeq }
                        if let interimKind, !interimKind.isEmpty { existing.interimKind = interimKind }
                        if let interimText, !interimText.isEmpty { existing.interimText = interimText }
                        if let segments, !segments.isEmpty { existing.segments = segments }
                        pendingTurnChunks[bid] = existing
                        scheduleTurnChunkFlush()
                    } else {
                        pendingTurnChunks[bid] = incomingBatch
                        scheduleTurnChunkFlush()
                    }
                } else {
                    flushPendingTurnChunks(for: bid)
                    applyTurnChunkBatch(botId: bid, batch: incomingBatch)
                }
            }
        case "turn_plan":
            if let bid = p["botId"] as? String, let plan = decodeLiveTurnPlan(p["plan"]) {
                flushPendingTurnChunks(for: bid)
                let incoming = LiveTurn(
                    turnId: (p["turnId"] as? String) ?? "",
                    sessionId: p["sessionId"] as? String,
                    turn: (p["turn"] as? NSNumber)?.intValue,
                    startedAt: epochMsFromAny(p["startedAt"]),
                    plan: plan
                )
                mergeLiveTurn(bid, incoming: incoming)
            }
        case "bot_created":
            if let st = decodeAny(p, as: BotStatus.self), !bots.contains(where: { $0.id == st.id }) { bots.append(st) }
        case "bot_deleted":
            if let bid = (p["id"] as? String) ?? (p["botId"] as? String) { removeBotState(bid) }
        case "bot_trash_updated":
            Task { [weak self] in _ = try? await self?.loadTrashedBots() }
        case "nodes_changed":
            if let arr = p["nodes"], let list = decodeAny(arr, as: [NodeInfo].self) { nodes = list }
        case "mesh_join_request":
            if let req = decodeAny(p, as: LANJoinRequestView.self) {
                lanJoinRequests.removeAll { $0.id == req.id }
                lanJoinRequests.append(req)
            }
        case "mesh_join_request_resolved":
            if let id = p["id"] as? String {
                lanJoinRequests.removeAll { $0.id == id }
            }
        case "projects_changed", "project_updated", "project_synced":
            let projectId = (p["projectId"] as? String) ?? (p["id"] as? String) ?? ""
            let action = (p["action"] as? String) ?? ""
            let seq = connSeq
            Task { [weak self] in
                guard let self, self.connSeq == seq else { return }
                if !projectId.isEmpty,
                   action != "deleted",
                   self.projects.contains(where: { $0.id == projectId }) {
                    _ = try? await self.refreshProject(id: projectId)
                    if self.projectStatuses[projectId] != nil {
                        _ = try? await self.refreshProjectStatus(id: projectId)
                    }
                } else {
                    _ = try? await self.refreshProjects(quiet: true)
                }
            }
        case "desktop_target":
            if let at = decodeAny(p, as: ActiveDesktopTarget.self) { activeDesktopTarget = at }
        case "stage_open":
            if let ev = decodeAny(p, as: StageOpenEvent.self) {
                pendingStageOpen = ev
            }
        case "takeover":
            if let arr = p["items"], let list = decodeAny(arr, as: [TakeoverRequest].self) {
                let oldIDs = Set(takeovers.map(\.id))
                takeovers = list
                #if os(macOS)
                for item in list where !oldIDs.contains(item.id) {
                    let botIdx = item.botId.flatMap { bid in bots.firstIndex(where: { $0.id == bid }) } ?? -1
                    let botObj = botIdx >= 0 ? bots[botIdx] : nil
                    let botName = item.botName ?? botObj?.displayName ?? item.botId ?? "Pebble"
                    let reason = (item.reason ?? "").isEmpty ? L.t("remoteDesktop") : (item.reason ?? "")
                    let tgt = (item.target ?? "").isEmpty ? "local" : (item.target ?? "local")
                    let bid = (item.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    let deepLink = bid.isEmpty
                        ? "pebble://desktop?target=\(enc(tgt))"
                        : "pebble://desktop?target=\(enc(tgt))&bot=\(enc(bid))"
                    PushManager.shared.postLocalNotification(
                        id: "takeover-\(item.id)",
                        botId: item.botId,
                        title: botName,
                        body: reason,
                        deepLink: deepLink,
                        botName: botName,
                        botAvatar: botObj?.avatar,
                        botColor: botObj?.color,
                        botIndex: botIdx,
                        kind: "takeover",
                        badgeCount: totalBadgeCount
                    )
                }
                #endif
                LiveActivityManager.shared.handleTakeovers(list)
            }
        case "questions":
            if let arr = p["items"], let list = decodeAny(arr, as: [PendingQuestion].self) { questions = list }
        case "secret_requests":
            if let arr = p["items"], let list = decodeAny(arr, as: [PendingSecretRequest].self) {
                let oldIDs = Set(secrets.map(\.id))
                secrets = list
                #if os(macOS)
                for item in list where !oldIDs.contains(item.id) {
                    let botIdx = bots.firstIndex(where: { $0.id == item.botId }) ?? -1
                    let botObj = botIdx >= 0 ? bots[botIdx] : nil
                    let botName = item.botName ?? botObj?.displayName ?? item.botId
                    PushManager.shared.postLocalNotification(
                        id: "secret-\(item.id)",
                        botId: item.botId,
                        title: "\(botName) · \(L.t("secretWaitingBadge"))",
                        body: L.t("taskWaitingSecretHint"),
                        deepLink: "pebble://bot/\(enc(item.botId))",
                        botName: botName,
                        botAvatar: botObj?.avatar,
                        botColor: botObj?.color,
                        botIndex: botIdx,
                        kind: "secret",
                        badgeCount: totalBadgeCount
                    )
                }
                #endif
            }
        case "approvals":
            if let arr = p["items"], let list = decodeAny(arr, as: [PendingApproval].self) {
                let oldIDs = Set(approvals.map(\.id))
                approvals = list
                #if os(macOS)
                for item in list where !oldIDs.contains(item.id) {
                    let botIdx = bots.firstIndex(where: { $0.id == item.botId }) ?? -1
                    let botObj = botIdx >= 0 ? bots[botIdx] : nil
                    let botName = item.botName ?? botObj?.displayName ?? item.botId
                    let label = item.toolName.isEmpty ? (item.title ?? L.t("approvalTitle")) : item.toolName
                    let summary = (item.summary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    let body = summary.isEmpty ? label : "\(label): \(summary)"
                    PushManager.shared.postLocalNotification(
                        id: "approval-\(item.id)",
                        botId: item.botId,
                        title: "\(botName) · \(L.t("approvalWaitingBadge"))",
                        body: body,
                        deepLink: "pebble://bot/\(enc(item.botId))",
                        subtitle: L.t("approvalWaitingBadge"),
                        botName: botName,
                        botAvatar: botObj?.avatar,
                        botColor: botObj?.color,
                        botIndex: botIdx,
                        kind: "approval",
                        badgeCount: totalBadgeCount
                    )
                }
                #endif
                LiveActivityManager.shared.handleApprovals(list, bots: bots)
            }
        case "routine_updated", "routine_run":
            if type == "routine_run", let run = decodeAny(p, as: RoutineRun.self), run.status == "error" {
                let bid = (p["botId"] as? String) ?? ""
                if !bid.isEmpty {
                    if !(isAppActive && activeChat == bid) {
                        unread[bid, default: 0] += 1
                    }
                    let botIdx = bots.firstIndex(where: { $0.id == bid }) ?? -1
                    let botObj = botIdx >= 0 ? bots[botIdx] : nil
                    let botName = botObj?.displayName ?? bid
                    let rtName = (run.routineName ?? run.routineId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    let title = rtName.isEmpty ? botName : "\(botName) · \(L.t("rtRunErrorTitle", ["name": rtName]))"
                    let subtitle = rtName.isEmpty ? nil : L.t("rtRunErrorTitle", ["name": rtName])
                    let body = (run.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    PushManager.shared.postLocalNotification(
                        id: "routine-err-\(run.id)",
                        botId: bid,
                        title: title,
                        body: body.isEmpty ? L.t("rtStatusError") : plainPreview(body),
                        deepLink: "pebble://bot/\(enc(bid))",
                        subtitle: subtitle,
                        botName: botName,
                        botAvatar: botObj?.avatar,
                        botColor: botObj?.color,
                        botIndex: botIdx,
                        kind: "routine_error",
                        badgeCount: totalBadgeCount
                    )
                }
            }
            if let bid = p["botId"] as? String {
                let seq = connSeq
                Task { [weak self] in
                    guard let self, self.connSeq == seq else { return }
                    if let r: RoutinesResp = try? await self.callAPI("/api/bots/\(enc(bid))/routines"),
                       self.connSeq == seq {
                        self.routines[bid] = (r.routines ?? []).map { item in
                            var copy = item
                            if (copy.botId ?? "").isEmpty { copy.botId = bid }
                            return copy
                        }
                        self.syncBotRoutineErrorCount(bid)
                    }
                }
            }
        case "task_created":
            if let task = decodeAny(p, as: BotTask.self) {
                pendingTaskChunks.removeValue(forKey: task.id)
                taskStreamText[task.id] = task.liveText ?? ""
                taskTools.removeValue(forKey: task.id)
                upsertBotTask(task)
            }
        case "task_updated":
            if let task = decodeAny(p, as: BotTask.self) {
                flushPendingTaskChunks(for: task.id)
                upsertBotTask(task)
            }
        case "task_event":
            if let ev = decodeAny(p, as: BotTaskEvent.self), !ev.taskId.isEmpty {
                var existing = taskEvents[ev.taskId] ?? []
                if let idx = existing.firstIndex(where: { $0.seq == ev.seq }) {
                    existing[idx] = ev
                } else {
                    existing.append(ev)
                    existing.sort { $0.seq < $1.seq }
                }
                taskEvents[ev.taskId] = existing
                if ev.seq > (taskFetchedMaxSeq[ev.taskId] ?? 0) {
                    taskFetchedMaxSeq[ev.taskId] = ev.seq
                }
            }
        case "task_completed":
            if let task = decodeAny(p, as: BotTask.self) {
                pendingTaskChunks.removeValue(forKey: task.id)
                upsertBotTask(task)
                taskTools.removeValue(forKey: task.id)
                taskStreamText.removeValue(forKey: task.id)
            }
        case "task_chunk":
            if let taskId = p["taskId"] as? String, let chunk = p["chunk"] as? String, !chunk.isEmpty {
                pendingTaskChunks[taskId, default: ""] += chunk
                scheduleTaskChunkFlush()
            }
        case "task_tool_use":
            if let taskId = p["taskId"] as? String {
                let tool = (p["tool"] as? String) ?? ""
                if taskTools[taskId] != tool {
                    taskTools[taskId] = tool
                }
                let bid = (p["botId"] as? String) ?? ""
                if !bid.isEmpty {
                    LiveActivityManager.shared.handleTaskToolUse(botId: bid, taskId: taskId, tool: tool)
                }
                if let toolsList = p["tools"] as? [String], !toolsList.isEmpty,
                   !bid.isEmpty,
                   var list = tasks[bid],
                   let idx = list.firstIndex(where: { $0.id == taskId }) {
                    list[idx].tools = toolsList
                    tasks[bid] = list
                }
                if let seqNum = (p["seq"] as? NSNumber)?.int64Value, seqNum > 0 {
                    let createdAt = isoStringFromAnyTimestamp(p["createdAt"])
                    let ev = BotTaskEvent(
                        seq: seqNum,
                        taskId: taskId,
                        botId: bid,
                        eventType: "tool_use",
                        payload: JSONValue.object(["tool": .string(tool)]),
                        createdAt: createdAt
                    )
                    var existing = taskEvents[taskId] ?? []
                    if !existing.contains(where: { $0.seq == ev.seq }) {
                        existing.append(ev)
                        existing.sort { $0.seq < $1.seq }
                        taskEvents[taskId] = existing
                    }
                } else {
                    taskUnsequencedToolTick[taskId, default: 0] += 1
                }
            }
        case "ripple_created", "ripple_updated":
            if let ripple = decodeAny(p, as: Ripple.self) {
                upsertRipple(ripple)
                rippleEventSeq[ripple.id, default: 0] += 1
            }
        case "ripple_post":
            if let post = decodeAny(p, as: RipplePost.self) {
                var list = ripplePosts[post.rippleId] ?? []
                if !list.contains(where: { $0.seq == post.seq }) {
                    list.append(post)
                    list.sort { $0.seq < $1.seq }
                    ripplePosts[post.rippleId] = list
                }
                rippleEventSeq[post.rippleId, default: 0] += 1
            }
        case "update_status":
            if let st = decodeAny(p, as: UpdateStatus.self) {
                updateStatus = st
            }
        case "local_embed_status":
            if let st = decodeAny(p, as: LocalEmbedStatus.self) {
                localEmbedStatus = st
            }
        case "cache_probe_updated":
            let decoded = decodeAny(p, as: CacheProbeJob.self)
                ?? (p["job"].flatMap { decodeAny($0, as: CacheProbeJob.self) })
            if let job = decoded {
                upsertCacheProbe(job)
                if job.isTerminal {
                    Task { [weak self] in
                        _ = try? await self?.loadCacheWindows()
                    }
                }
            }
        case "sync_merged":
            let synced = (p["messagesSynced"] as? Int) ?? 0
            if synced > 0 {
                let seq = connSeq
                sseGen += 1
                invalidateSyncedMessages()
                Task { [weak self] in
                    guard let self, self.connSeq == seq else { return }
                    if let bid = self.activeChat {
                        try? await self.loadMessages(bid, force: true)
                    }
                    try? await self.refreshBots()
                }
            }
        case "resync_required":
            let seq = connSeq
            sseGen += 1
            invalidateSyncedMessages()
            Task { [weak self] in
                guard let self, self.connSeq == seq else { return }
                await self.resyncSnapshot()
            }
        default: break
        }
    }
}
