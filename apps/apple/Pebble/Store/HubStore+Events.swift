import Foundation

extension HubStore {
    // MARK: 事件流与会话状态

    func setActiveChat(_ botId: String?) {
        activeChat = botId
        if let botId { unread[botId] = nil }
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
        bots.removeAll { $0.id == id }
        msgs[id] = nil
        last[id] = nil
        unread[id] = nil
        tools[id] = nil
        liveTurns[id] = nil
        cancelPersistTask(for: id)
        hydratedMessageBots.remove(id)
        syncedMessageBots.remove(id)
        messageEtags.removeValue(forKey: id)
        if canPersistChatCache, let scope = activeCacheScope, !scope.isEmpty {
            let cache = chatCache
            Task { await cache.deleteBot(scope: scope, botId: id) }
        }
        if let removedTasks = tasks.removeValue(forKey: id) {
            for t in removedTasks {
                taskEvents.removeValue(forKey: t.id)
                taskTools.removeValue(forKey: t.id)
                taskStreamText.removeValue(forKey: t.id)
            }
        }
        if let removedRipples = ripples.removeValue(forKey: id) {
            for r in removedRipples {
                ripplePosts.removeValue(forKey: r.id)
                rippleEventSeq.removeValue(forKey: r.id)
            }
        }
    }

    /// 将 SSE tool_use / bot_status.liveTurn 携带的信息单调合并进内存中的 live turn 状态。
    private func mergeLiveTurn(_ botId: String, incoming: LiveTurn) {
        var merged = incoming
        if let cur = liveTurns[botId], cur.turnId == incoming.turnId {
            var steps = cur.steps ?? []
            let seen = Set(steps.map(\.seq))
            for s in incoming.sortedSteps where !seen.contains(s.seq) {
                steps.append(s)
            }
            steps.sort { $0.seq < $1.seq }
            merged.steps = steps.isEmpty ? nil : steps
            if (incoming.text ?? "").isEmpty {
                merged.text = cur.text
            } else if let curText = cur.text, let inText = incoming.text, !curText.isEmpty, !inText.hasPrefix(curText) {
                merged.text = inText.count > curText.count ? inText : curText
            }
        }
        liveTurns[botId] = merged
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
                if activeChat != botId { unread[botId, default: 0] += 1 }
                #if os(macOS)
                if msg.role != "user" {
                    let botName = bots.first(where: { $0.id == botId })?.displayName ?? botId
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
                        deepLink: "pebble://bot/\(enc(botId))"
                    )
                }
                #endif
            }
        }
    }

    private func updateIncoming(_ botId: String, _ msg: ChatMessage) {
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
                     onEvent: { [weak self] type, p in
                         guard let self, self.connSeq == seq else { return }
                         self.handleEvent(type, p, url: url, tok: tok)
                     })
    }

    private func handleEvent(_ type: String, _ p: [String: Any], url: String, tok: String) {
        switch type {
        case "message":
            if let bid = p["botId"] as? String, let m = decodeAny(p, as: ChatMessage.self) {
                pushIncoming(bid, m)
                if m.role == "agent_reply" { liveTurns[bid] = nil }
            }
        case "message_updated":
            if let bid = p["botId"] as? String, let m = decodeAny(p, as: ChatMessage.self) { updateIncoming(bid, m) }
        case "bot_status":
            if let st = decodeAny(p, as: BotStatus.self) {
                upsertBot(st)
                if !st.isBusy {
                    tools[st.id] = nil
                    liveTurns[st.id] = nil
                } else if let lt = st.liveTurn {
                    mergeLiveTurn(st.id, incoming: lt)
                }
                LiveActivityManager.shared.handleBotStatus(st)
            }
        case "tool_use":
            if let bid = p["botId"] as? String {
                let tool = (p["tool"] as? String) ?? ""
                if tools[bid] != tool { tools[bid] = tool }
                let step = LiveTurnStep(
                    seq: (p["seq"] as? Int) ?? 0,
                    kind: "tool",
                    tool: tool,
                    createdAt: p["createdAt"] as? String
                )
                let incoming = LiveTurn(
                    turnId: (p["turnId"] as? String) ?? "",
                    sessionId: p["sessionId"] as? String,
                    turn: p["turn"] as? Int,
                    startedAt: p["startedAt"] as? String,
                    steps: [step],
                    tools: p["tools"] as? [String],
                    toolCount: p["toolCount"] as? Int,
                    lastTool: tool.isEmpty ? nil : tool,
                    text: nil
                )
                mergeLiveTurn(bid, incoming: incoming)
                LiveActivityManager.shared.handleToolUse(botId: bid, tool: tool)
            }
        case "turn_chunk":
            if let bid = p["botId"] as? String,
               let turnId = p["turnId"] as? String,
               let chunk = p["chunk"] as? String, !chunk.isEmpty {
                if let cur = liveTurns[bid], cur.turnId == turnId {
                    liveTurns[bid]?.text = (cur.text ?? "") + chunk
                } else if liveTurns[bid] == nil {
                    liveTurns[bid] = LiveTurn(turnId: turnId, sessionId: p["sessionId"] as? String, turn: p["turn"] as? Int, startedAt: p["startedAt"] as? String, steps: nil, tools: nil, toolCount: nil, lastTool: nil, text: chunk)
                }
            }
        case "bot_created":
            if let st = decodeAny(p, as: BotStatus.self), !bots.contains(where: { $0.id == st.id }) { bots.append(st) }
        case "bot_deleted":
            if let bid = (p["id"] as? String) ?? (p["botId"] as? String) { removeBotState(bid) }
        case "nodes_changed":
            if let arr = p["nodes"], let list = decodeAny(arr, as: [NodeInfo].self) { nodes = list }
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
                #if os(macOS)
                let oldIDs = Set(takeovers.map(\.id))
                for item in list where !oldIDs.contains(item.id) {
                    let botName = item.botName ?? item.botId ?? "Pebble"
                    let reason = (item.reason ?? "").isEmpty ? L.t("remoteDesktop") : (item.reason ?? "")
                    let tgt = (item.target ?? "").isEmpty ? "local" : (item.target ?? "local")
                    PushManager.shared.postLocalNotification(
                        id: "takeover-\(item.id)",
                        botId: nil,
                        title: botName,
                        body: reason,
                        deepLink: "pebble://desktop?target=\(enc(tgt))"
                    )
                }
                #endif
                takeovers = list
                LiveActivityManager.shared.handleTakeovers(list)
            }
        case "questions":
            if let arr = p["items"], let list = decodeAny(arr, as: [PendingQuestion].self) { questions = list }
        case "approvals":
            if let arr = p["items"], let list = decodeAny(arr, as: [PendingApproval].self) {
                #if os(macOS)
                let oldIDs = Set(approvals.map(\.id))
                for item in list where !oldIDs.contains(item.id) {
                    let botName = item.botName ?? bots.first(where: { $0.id == item.botId })?.displayName ?? item.botId
                    let label = item.toolName.isEmpty ? (item.title ?? L.t("approvalTitle")) : item.toolName
                    let summary = (item.summary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    let body = summary.isEmpty ? label : "\(label): \(summary)"
                    PushManager.shared.postLocalNotification(
                        id: "approval-\(item.id)",
                        botId: item.botId,
                        title: "\(botName) · \(L.t("approvalWaitingBadge"))",
                        body: body,
                        deepLink: "pebble://bot/\(enc(item.botId))"
                    )
                }
                #endif
                approvals = list
                LiveActivityManager.shared.handleApprovals(list, bots: bots)
            }
        case "routine_updated", "routine_run":
            if let bid = p["botId"] as? String {
                let seq = connSeq
                Task { [weak self] in
                    guard let self, self.connSeq == seq else { return }
                    if let r: RoutinesResp = try? await self.callAPI("/api/bots/\(enc(bid))/routines"),
                       self.connSeq == seq {
                        self.routines[bid] = r.routines ?? []
                    }
                }
            }
        case "task_created":
            if let task = decodeAny(p, as: BotTask.self) {
                taskStreamText[task.id] = ""
                upsertBotTask(task)
            }
        case "task_updated":
            if let task = decodeAny(p, as: BotTask.self) {
                upsertBotTask(task)
                if !task.isActive || task.status != "running" {
                    taskTools.removeValue(forKey: task.id)
                    liveTurns.removeValue(forKey: task.id)
                }
            }
        case "task_completed":
            if let task = decodeAny(p, as: BotTask.self) {
                upsertBotTask(task)
                taskTools.removeValue(forKey: task.id)
                taskStreamText.removeValue(forKey: task.id)
                liveTurns.removeValue(forKey: task.id)
            }
        case "task_chunk":
            if let taskId = p["taskId"] as? String, let chunk = p["chunk"] as? String, !chunk.isEmpty {
                taskStreamText[taskId, default: ""] += chunk
                if liveTurns[taskId] == nil {
                    liveTurns[taskId] = LiveTurn(
                        turnId: "task_\(taskId)",
                        sessionId: nil,
                        turn: nil,
                        startedAt: nil,
                        steps: nil,
                        tools: nil,
                        toolCount: nil,
                        lastTool: taskTools[taskId],
                        text: ""
                    )
                }
                liveTurns[taskId]?.text = taskStreamText[taskId]
            }
        case "task_tool_use":
            if let taskId = p["taskId"] as? String {
                let tool = (p["tool"] as? String) ?? ""
                if taskTools[taskId] != tool {
                    taskTools[taskId] = tool
                }
                // 将工具步骤同步为事件流里的 tool_use 条目（按 seq 追加、去重），
                // 使 Stage/BotTasks 视图能按时间顺序展示逐步执行过程。
                if let seqNum = p["seq"] as? Int, seqNum > 0 {
                    let bid = (p["botId"] as? String) ?? ""
                    let createdAt = p["createdAt"] as? String
                    let ev = BotTaskEvent(
                        seq: Int64(seqNum),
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
                    if liveTurns[taskId] == nil {
                        liveTurns[taskId] = LiveTurn(
                            turnId: "task_\(taskId)",
                            sessionId: nil,
                            turn: nil,
                            startedAt: nil,
                            steps: nil,
                            tools: nil,
                            toolCount: nil,
                            lastTool: nil,
                            text: taskStreamText[taskId]
                        )
                    }
                    if var lt = liveTurns[taskId], lt.turnId == "task_\(taskId)" {
                        var steps = lt.steps ?? []
                        if !steps.contains(where: { $0.seq == seqNum }) {
                            steps.append(LiveTurnStep(seq: seqNum, kind: "tool", tool: tool, createdAt: createdAt))
                            steps.sort { $0.seq < $1.seq }
                            lt.steps = steps
                            liveTurns[taskId] = lt
                        }
                    }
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
