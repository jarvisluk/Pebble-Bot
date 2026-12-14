import Foundation

enum MacMenuBarAttentionKind: String, Equatable, Hashable {
    case takeover
    case approval
    case question
    case secret
}

struct MacMenuBarAttentionItem: Identifiable, Equatable {
    var id: String
    var botId: String
    var botName: String
    var botAvatar: String?
    var botColor: String?
    var botIndex: Int
    var kind: MacMenuBarAttentionKind
    var desktopTarget: String?
    var taskId: String?
    var rippleId: String?
    var createdAt: String
}

struct MacMenuBarBotItem: Identifiable, Equatable {
    var id: String
    var name: String
    var avatar: String?
    var color: String?
    var botIndex: Int
    var isBusy: Bool
    var unreadCount: Int
    var isPinned: Bool
    var activeTool: String
}

struct MacMenuBarDesktopItem: Identifiable, Equatable {
    var id: String
    var name: String
    var hasTakeover: Bool
    var isSelfControl: Bool
}

enum MacMenuBarHostBanner: Equatable {
    case none
    case remoteOffline(hostLabel: String)
    case localFailover(hostLabel: String)
}

struct MacMenuBarSnapshot: Equatable {
    var attentionCount: Int
    var hostBanner: MacMenuBarHostBanner
    var attentions: [MacMenuBarAttentionItem]
    var bots: [MacMenuBarBotItem]
    var hasBusyBots: Bool
    var desktopTargets: [MacMenuBarDesktopItem]
}

enum MacMenuBarPlanner {
    static let maxAttentionItems = 5
    static let maxBotItems = 5

    static func hostDisplayName(link: String, fallback: String) -> String {
        let trimmed = link.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return fallback }
        let noFragment = trimmed.split(separator: "#", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? trimmed
        let lower = noFragment.lowercased()
        if lower.hasPrefix("tailcat://") || lower.hasPrefix("mesh://") {
            return fallback
        }
        if let url = URL(string: noFragment), let host = url.host, !host.isEmpty {
            if lower.hasPrefix("tailscale://") {
                if let first = host.split(separator: ".").first, !first.isEmpty {
                    return String(first)
                }
            }
            return host
        }
        return fallback
    }

    static func build(
        bots: [BotStatus],
        unread: [String: Int],
        tools: [String: String],
        lastMessages: [String: ChatMessage],
        tasks: [String: [BotTask]],
        pinnedIds: [String],
        approvals: [PendingApproval],
        questions: [PendingQuestion],
        secrets: [PendingSecretRequest],
        takeovers: [TakeoverRequest],
        desktopTargets: [DesktopTarget],
        resolveDesktopName: (DesktopTarget) -> String,
        isSelfControlDesktop: (String) -> Bool,
        isConnected: Bool,
        connIsError: Bool,
        hostMode: String,
        hostLink: String,
        hostStatusState: String,
        hostDaemonError: String,
        failoverActive: Bool,
        canFailback: Bool,
        remoteFallbackName: String
    ) -> MacMenuBarSnapshot {
        let botNameById = Dictionary(uniqueKeysWithValues: bots.map { ($0.id, $0.displayName) })
        let botMetaById: [String: (avatar: String?, color: String?, index: Int)] = Dictionary(
            uniqueKeysWithValues: bots.enumerated().map { idx, bot in
                (bot.id, (bot.avatar, bot.color, idx))
            }
        )

        var allAttentions: [MacMenuBarAttentionItem] = []
        for to in takeovers {
            let botId = (to.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let resolvedName: String = {
                let raw = (to.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                if !raw.isEmpty { return raw }
                if let mapped = botNameById[botId], !mapped.isEmpty { return mapped }
                return botId.isEmpty ? remoteFallbackName : botId
            }()
            let meta = botMetaById[botId]
            let target = (to.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            allAttentions.append(MacMenuBarAttentionItem(
                id: "takeover:\(to.id)",
                botId: botId,
                botName: resolvedName,
                botAvatar: meta?.avatar,
                botColor: meta?.color,
                botIndex: meta?.index ?? -1,
                kind: .takeover,
                desktopTarget: target.isEmpty ? "local" : target,
                taskId: to.taskId,
                rippleId: nil,
                createdAt: to.createdAt ?? ""
            ))
        }
        for ap in approvals {
            let name = (ap.botName ?? "").isEmpty ? (botNameById[ap.botId] ?? ap.botId) : ap.botName!
            let meta = botMetaById[ap.botId]
            allAttentions.append(MacMenuBarAttentionItem(
                id: "approval:\(ap.id)",
                botId: ap.botId,
                botName: name,
                botAvatar: meta?.avatar,
                botColor: meta?.color,
                botIndex: meta?.index ?? -1,
                kind: .approval,
                desktopTarget: nil,
                taskId: ap.taskId,
                rippleId: ap.rippleId,
                createdAt: ap.createdAt ?? ""
            ))
        }
        for q in questions {
            let name = (q.botName ?? "").isEmpty ? (botNameById[q.botId] ?? q.botId) : q.botName!
            let meta = botMetaById[q.botId]
            allAttentions.append(MacMenuBarAttentionItem(
                id: "question:\(q.id)",
                botId: q.botId,
                botName: name,
                botAvatar: meta?.avatar,
                botColor: meta?.color,
                botIndex: meta?.index ?? -1,
                kind: .question,
                desktopTarget: nil,
                taskId: q.taskId,
                rippleId: q.rippleId,
                createdAt: q.createdAt ?? ""
            ))
        }
        for sec in secrets {
            let name = (sec.botName ?? "").isEmpty ? (botNameById[sec.botId] ?? sec.botId) : sec.botName!
            let meta = botMetaById[sec.botId]
            allAttentions.append(MacMenuBarAttentionItem(
                id: "secret:\(sec.id)",
                botId: sec.botId,
                botName: name,
                botAvatar: meta?.avatar,
                botColor: meta?.color,
                botIndex: meta?.index ?? -1,
                kind: .secret,
                desktopTarget: nil,
                taskId: sec.taskId,
                rippleId: sec.rippleId,
                createdAt: sec.createdAt ?? ""
            ))
        }

        let attentionTotal = allAttentions.count
        let displayedAttentions = Array(allAttentions.prefix(maxAttentionItems))

        let pinnedOrder = Dictionary(uniqueKeysWithValues: pinnedIds.enumerated().map { ($0.element, $0.offset) })
        let botEntries: [(index: Int, item: MacMenuBarBotItem, lastTime: String, pinRank: Int)] = bots.enumerated().map { idx, bot in
            let cloneActive = LiveActivityCloneTracker.activeCloneCount(in: tasks[bot.id] ?? []) > 0
            let busy = bot.isBusy || cloneActive
            let unreadCount = max(0, unread[bot.id] ?? 0)
            let pinRank = pinnedOrder[bot.id] ?? Int.max
            let lastTime = lastMessages[bot.id]?.createdAt ?? bot.session?.lastCacheTouchAt ?? ""
            let tool = (tools[bot.id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return (
                idx,
                MacMenuBarBotItem(
                    id: bot.id,
                    name: bot.displayName,
                    avatar: bot.avatar,
                    color: bot.color,
                    botIndex: idx,
                    isBusy: busy,
                    unreadCount: unreadCount,
                    isPinned: pinRank != Int.max,
                    activeTool: tool
                ),
                lastTime,
                pinRank
            )
        }

        let sortedBots = botEntries.sorted { a, b in
            if a.item.isBusy != b.item.isBusy { return a.item.isBusy }
            let aUnread = a.item.unreadCount > 0
            let bUnread = b.item.unreadCount > 0
            if aUnread != bUnread { return aUnread }
            if a.pinRank != b.pinRank { return a.pinRank < b.pinRank }
            if a.lastTime != b.lastTime { return a.lastTime > b.lastTime }
            return a.index < b.index
        }
        let displayedBots = Array(sortedBots.prefix(maxBotItems).map(\.item))
        let hasBusyBots = displayedBots.contains(where: \.isBusy)

        let takeoverTargets = Set(takeovers.compactMap { to -> String? in
            let t = (to.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return t.isEmpty ? "local" : t
        })
        let mappedDesktops: [MacMenuBarDesktopItem] = desktopTargets
            .map { tr in
                MacMenuBarDesktopItem(
                    id: tr.id,
                    name: resolveDesktopName(tr),
                    hasTakeover: takeoverTargets.contains(tr.id),
                    isSelfControl: isSelfControlDesktop(tr.id)
                )
            }
            .sorted { a, b in
                if a.hasTakeover != b.hasTakeover { return a.hasTakeover }
                if a.isSelfControl != b.isSelfControl { return !a.isSelfControl }
                return false
            }

        let hostLabel = hostDisplayName(link: hostLink, fallback: remoteFallbackName)
        let hostBanner: MacMenuBarHostBanner = {
            if failoverActive && canFailback {
                return .localFailover(hostLabel: hostLabel)
            }
            let isOffline = hostMode == "remote"
                && !isConnected
                && (connIsError || hostStatusState == "error" || !hostDaemonError.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            if isOffline {
                return .remoteOffline(hostLabel: hostLabel)
            }
            return .none
        }()

        return MacMenuBarSnapshot(
            attentionCount: attentionTotal,
            hostBanner: hostBanner,
            attentions: displayedAttentions,
            bots: displayedBots,
            hasBusyBots: hasBusyBots,
            desktopTargets: mappedDesktops
        )
    }
}
