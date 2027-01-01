import Foundation; enum MacMenuBarAttentionKind: String, Equatable, Hashable { case takeover; case approval; case question; case secret }; struct MacMenuBarAttentionItem: Identifiable, Equatable { var id: String; var botId: String; var botName: String; var botAvatar: String?; var botColor: String?; var botIndex: Int; var kind: MacMenuBarAttentionKind; var desktopTarget: String?; var taskId: String?; var rippleId: String?; var createdAt: String }; struct MacMenuBarBotItem: Identifiable, Equatable { var id: String; var name: String; var avatar: String?; var color: String?; var botIndex: Int; var isBusy: Bool; var unreadCount: Int; var isPinned: Bool; var activeTool: String }; struct MacMenuBarDesktopItem: Identifiable, Equatable { var id: String; var name: String; var hasTakeover: Bool; var isSelfControl: Bool }; enum MacMenuBarHostBanner: Equatable { case none; case remoteOffline(hostLabel: String); case localFailover(hostLabel: String) }; struct MacMenuBarSnapshot: Equatable { var attentionCount: Int; var hostBanner: MacMenuBarHostBanner; var attentions: [MacMenuBarAttentionItem]; var bots: [MacMenuBarBotItem]; var hasBusyBots: Bool; var desktopTargets: [MacMenuBarDesktopItem] }
enum MacMenuBarPlanner {
    static let maxAttentionItems = 5; static let maxBotItems = 5
    static func hostDisplayName(link: String, fallback: String) -> String {
        let trimmed = link.trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmed.isEmpty else { return fallback }; let noFragment = trimmed.split(separator: "#", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? trimmed; let lower = noFragment.lowercased(); if lower.hasPrefix("tailcat://") || lower.hasPrefix("mesh://") || lower.hasPrefix("pebble://mesh/") { return fallback }
        if let url = URL(string: noFragment), let host = url.host, !host.isEmpty {
            if lower.hasPrefix("tailscale://") {
                if let first = host.split(separator: ".").first, !first.isEmpty { return String(first) }
            }
            return host
        }
        return fallback
    }
    static func build(bots: [BotStatus], unread: [String: Int], tools: [String: String], lastMessages: [String: ChatMessage], tasks: [String: [BotTask]], pinnedIds: [String], approvals: [PendingApproval], questions: [PendingQuestion], secrets: [PendingSecretRequest], takeovers: [TakeoverRequest], desktopTargets: [DesktopTarget], resolveDesktopName: (DesktopTarget) -> String, isSelfControlDesktop: (String) -> Bool, isConnected: Bool, connIsError: Bool, hostMode: String, hostLink: String, hostStatusState: String, hostDaemonError: String, failoverActive: Bool, canFailback: Bool, remoteFallbackName: String) -> MacMenuBarSnapshot {
        let attentionTotal = takeovers.count + approvals.count + questions.count + secrets.count
        var displayedAttentions: [MacMenuBarAttentionItem] = []
        if attentionTotal > 0 {
            var botIndexById: [String: Int] = [:]
            botIndexById.reserveCapacity(bots.count)
            for idx in bots.indices { botIndexById[bots[idx].id] = idx }
            displayedAttentions.reserveCapacity(min(attentionTotal, maxAttentionItems))
            for to in takeovers where displayedAttentions.count < maxAttentionItems {
                let botId = (to.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let botIdx = botIndexById[botId]
                let bot = botIdx.map { bots[$0] }
                let rawName = (to.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let resolvedName: String = !rawName.isEmpty ? rawName : ((bot?.displayName.isEmpty == false ? bot!.displayName : nil) ?? (botId.isEmpty ? remoteFallbackName : botId))
                let target = (to.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                displayedAttentions.append(MacMenuBarAttentionItem(id: "takeover:\(to.id)", botId: botId, botName: resolvedName, botAvatar: bot?.avatar, botColor: bot?.color, botIndex: botIdx ?? -1, kind: .takeover, desktopTarget: target.isEmpty ? "local" : target, taskId: to.taskId, rippleId: nil, createdAt: to.createdAt ?? ""))
            }
            for ap in approvals where displayedAttentions.count < maxAttentionItems {
                let botIdx = botIndexById[ap.botId]
                let bot = botIdx.map { bots[$0] }
                let name = (ap.botName ?? "").isEmpty ? (bot?.displayName ?? ap.botId) : ap.botName!
                displayedAttentions.append(MacMenuBarAttentionItem(id: "approval:\(ap.id)", botId: ap.botId, botName: name, botAvatar: bot?.avatar, botColor: bot?.color, botIndex: botIdx ?? -1, kind: .approval, desktopTarget: nil, taskId: ap.taskId, rippleId: ap.rippleId, createdAt: ap.createdAt ?? ""))
            }
            for q in questions where displayedAttentions.count < maxAttentionItems {
                let botIdx = botIndexById[q.botId]
                let bot = botIdx.map { bots[$0] }
                let name = (q.botName ?? "").isEmpty ? (bot?.displayName ?? q.botId) : q.botName!
                displayedAttentions.append(MacMenuBarAttentionItem(id: "question:\(q.id)", botId: q.botId, botName: name, botAvatar: bot?.avatar, botColor: bot?.color, botIndex: botIdx ?? -1, kind: .question, desktopTarget: nil, taskId: q.taskId, rippleId: q.rippleId, createdAt: q.createdAt ?? ""))
            }
            for sec in secrets where displayedAttentions.count < maxAttentionItems {
                let botIdx = botIndexById[sec.botId]
                let bot = botIdx.map { bots[$0] }
                let name = (sec.botName ?? "").isEmpty ? (bot?.displayName ?? sec.botId) : sec.botName!
                displayedAttentions.append(MacMenuBarAttentionItem(id: "secret:\(sec.id)", botId: sec.botId, botName: name, botAvatar: bot?.avatar, botColor: bot?.color, botIndex: botIdx ?? -1, kind: .secret, desktopTarget: nil, taskId: sec.taskId, rippleId: sec.rippleId, createdAt: sec.createdAt ?? ""))
            }
        }

        var pinnedOrder: [String: Int] = [:]
        if !pinnedIds.isEmpty {
            pinnedOrder.reserveCapacity(pinnedIds.count)
            for idx in pinnedIds.indices { pinnedOrder[pinnedIds[idx]] = idx }
        }

        struct RankedBot {
            var index: Int
            var isBusy: Bool
            var unreadCount: Int
            var pinRank: Int
            var lastTime: String
        }
        @inline(__always)
        func comesBefore(_ a: RankedBot, _ b: RankedBot) -> Bool {
            if a.isBusy != b.isBusy { return a.isBusy }
            let aUnread = a.unreadCount > 0
            let bUnread = b.unreadCount > 0
            if aUnread != bUnread { return aUnread }
            if a.pinRank != b.pinRank { return a.pinRank < b.pinRank }
            if a.lastTime != b.lastTime { return a.lastTime > b.lastTime }
            return a.index < b.index
        }

        var topBots: [RankedBot] = []
        topBots.reserveCapacity(min(bots.count, maxBotItems))
        for idx in bots.indices {
            let bot = bots[idx]
            let cloneActive: Bool
            if bot.isBusy {
                cloneActive = false
            } else if let botTasks = tasks[bot.id], !botTasks.isEmpty {
                cloneActive = botTasks.contains(where: LiveActivityCloneTracker.isActiveClone)
            } else {
                cloneActive = false
            }
            let busy = bot.isBusy || cloneActive
            let unreadCount = max(0, unread[bot.id] ?? 0)
            let pinRank = pinnedOrder.isEmpty ? Int.max : (pinnedOrder[bot.id] ?? Int.max)
            let lastTime = lastMessages[bot.id]?.createdAt ?? bot.session?.lastCacheTouchAt ?? ""
            let candidate = RankedBot(index: idx, isBusy: busy, unreadCount: unreadCount, pinRank: pinRank, lastTime: lastTime)
            if topBots.count == maxBotItems && !comesBefore(candidate, topBots[maxBotItems - 1]) {
                continue
            }
            var insertAt = topBots.count
            while insertAt > 0 && comesBefore(candidate, topBots[insertAt - 1]) {
                insertAt -= 1
            }
            if topBots.count < maxBotItems {
                topBots.insert(candidate, at: insertAt)
            } else {
                topBots.removeLast()
                topBots.insert(candidate, at: insertAt)
            }
        }

        var displayedBots: [MacMenuBarBotItem] = []
        displayedBots.reserveCapacity(topBots.count)
        var hasBusyBots = false
        for entry in topBots {
            let bot = bots[entry.index]
            if entry.isBusy { hasBusyBots = true }
            let tool = (tools[bot.id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            displayedBots.append(MacMenuBarBotItem(id: bot.id, name: bot.displayName, avatar: bot.avatar, color: bot.color, botIndex: entry.index, isBusy: entry.isBusy, unreadCount: entry.unreadCount, isPinned: entry.pinRank != Int.max, activeTool: tool))
        }

        let physicalTargets = DesktopTargetHelpers.filterPhysicalTargets(desktopTargets)
        var takeoverTargets: Set<String> = []
        if !takeovers.isEmpty {
            takeoverTargets.reserveCapacity(takeovers.count * 2)
            for to in takeovers {
                let t = (to.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let norm = t.isEmpty ? "local" : t
                takeoverTargets.insert(norm)
                takeoverTargets.insert(DesktopTargetHelpers.resolveBasePhysicalTarget(norm, targets: physicalTargets, selfHostId: ""))
            }
        }
        var mappedDesktops: [MacMenuBarDesktopItem] = []
        mappedDesktops.reserveCapacity(physicalTargets.count)
        for tr in physicalTargets {
            mappedDesktops.append(MacMenuBarDesktopItem(id: tr.id, name: resolveDesktopName(tr), hasTakeover: takeoverTargets.contains(tr.id), isSelfControl: isSelfControlDesktop(tr.id)))
        }
        if mappedDesktops.count > 1 {
            mappedDesktops.sort { a, b in
                if a.hasTakeover != b.hasTakeover { return a.hasTakeover }
                if a.isSelfControl != b.isSelfControl { return !a.isSelfControl }
                return false
            }
        }
        let hostLabel = hostDisplayName(link: hostLink, fallback: remoteFallbackName)
        let hostBanner: MacMenuBarHostBanner = {
            if failoverActive && canFailback { return .localFailover(hostLabel: hostLabel) }
            let isOffline = hostMode == "remote" && !isConnected && (connIsError || hostStatusState == "error" || !hostDaemonError.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            if isOffline { return .remoteOffline(hostLabel: hostLabel) }
            return .none
        }()
        return MacMenuBarSnapshot(attentionCount: attentionTotal, hostBanner: hostBanner, attentions: displayedAttentions, bots: displayedBots, hasBusyBots: hasBusyBots, desktopTargets: mappedDesktops)
    }
}
