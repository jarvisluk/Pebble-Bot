import Foundation

struct LiveActivitySubBotSnapshot: Equatable {
    var taskId: String
    var label: String
    var avatar: String?
    var color: String?
    var phase: String
    var statusText: String
}

enum LiveActivityCloneTracker {
    static let maxDisplayedSubBots = 3
    static let blockedCloneStatuses: Set<String> = [
        "waiting_approval",
        "waiting_question",
        "waiting_secret",
        "waiting_takeover",
        "waiting_confirm"
    ]
    static let activeCloneStatuses: Set<String> = [
        "running",
        "waiting_approval",
        "waiting_question",
        "waiting_secret",
        "waiting_takeover",
        "waiting_confirm"
    ]
    private static let paletteHexes: [String] = [
        "#d9774b",
        "#e0a23a",
        "#7fa14a",
        "#7aaa98",
        "#5b8bb5",
        "#9a7bc0",
        "#c4605e"
    ]

    static func isActiveClone(_ task: BotTask) -> Bool {
        !task.isCrossBotCollab && activeCloneStatuses.contains(task.status)
    }

    static func isBlockedClone(_ task: BotTask) -> Bool {
        !task.isCrossBotCollab && blockedCloneStatuses.contains(task.status)
    }

    static func activeCloneCount(in tasks: [BotTask]) -> Int {
        tasks.reduce(0) { $0 + (isActiveClone($1) ? 1 : 0) }
    }

    static func blockedCloneCount(in tasks: [BotTask], taskApprovalIds: Set<String> = []) -> Int {
        tasks.reduce(0) { acc, task in
            guard isActiveClone(task) else { return acc }
            return acc + ((isBlockedClone(task) || taskApprovalIds.contains(task.id)) ? 1 : 0)
        }
    }

    static func shouldKeepBotActivityAlive(mainBusy: Bool, activeCloneCount: Int) -> Bool {
        mainBusy || activeCloneCount > 0
    }

    static func subBotColorHex(seed: String, parentColor: String?) -> String {
        let cleanSeed = seed.trimmingCharacters(in: .whitespacesAndNewlines)
        var h: UInt32 = 2166136261
        for scalar in (cleanSeed.isEmpty ? "?" : cleanSeed).unicodeScalars {
            h = (h ^ scalar.value) &* 16777619
        }
        var idx = Int(h % UInt32(paletteHexes.count))
        let cleanParent = (parentColor ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if paletteHexes[idx] == cleanParent {
            idx = (idx + 1) % paletteHexes.count
        }
        return paletteHexes[idx]
    }

    static func formatSubBotLabel(_ task: BotTask) -> String {
        if let rawAlias = task.alias?.trimmingCharacters(in: .whitespacesAndNewlines), !rawAlias.isEmpty {
            let stripped = rawAlias.hasPrefix("@") ? String(rawAlias.dropFirst()).trimmingCharacters(in: .whitespacesAndNewlines) : rawAlias
            if !stripped.isEmpty {
                let capped = stripped.count > 22 ? String(stripped.prefix(21)) + "…" : stripped
                return "@" + capped
            }
        }
        let title = task.displayTitle.trimmingCharacters(in: .whitespacesAndNewlines)
        if !title.isEmpty {
            return title.count > 26 ? String(title.prefix(25)) + "…" : title
        }
        return task.id
    }

    static func buildSubBotSnapshots(
        tasks: [BotTask],
        liveToolsByTaskId: [String: String] = [:],
        taskApprovalSummaries: [String: String] = [:],
        authoritativeApprovals: Bool = false,
        parentBotColor: String? = nil,
        maxDisplay: Int = maxDisplayedSubBots
    ) -> (displayed: [LiveActivitySubBotSnapshot], totalActive: Int, blockedCount: Int) {
        let activeTasks = tasks.filter(isActiveClone)
        guard !activeTasks.isEmpty else { return ([], 0, 0) }

        struct Candidate {
            var order: Int
            var isBlocked: Bool
            var snapshot: LiveActivitySubBotSnapshot
        }

        var candidates: [Candidate] = []
        candidates.reserveCapacity(activeTasks.count)
        var blockedCount = 0

        for (idx, task) in activeTasks.enumerated() {
            let aprSummary = taskApprovalSummaries[task.id]?.trimmingCharacters(in: .whitespacesAndNewlines)
            let hasApproval = (aprSummary?.isEmpty == false)
            let statusBlocked: Bool = {
                if task.status == "waiting_approval" && authoritativeApprovals {
                    return false
                }
                return isBlockedClone(task)
            }()
            let blocked = statusBlocked || hasApproval
            if blocked { blockedCount += 1 }

            let statusText: String = {
                if let aprSummary, !aprSummary.isEmpty {
                    return aprSummary.count > 48 ? String(aprSummary.prefix(47)) + "…" : aprSummary
                }
                switch task.status {
                case "waiting_approval" where !authoritativeApprovals:
                    return "Approval required"
                case "waiting_question":
                    return "Waiting for reply"
                case "waiting_secret":
                    return "Waiting for input"
                case "waiting_takeover":
                    return "Waiting for takeover"
                default:
                    if let liveTool = liveToolsByTaskId[task.id]?.trimmingCharacters(in: .whitespacesAndNewlines), !liveTool.isEmpty {
                        return liveTool.count > 44 ? String(liveTool.prefix(43)) + "…" : liveTool
                    }
                    if let lastTool = task.tools?.last(where: { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty })?.trimmingCharacters(in: .whitespacesAndNewlines), !lastTool.isEmpty {
                        return lastTool.count > 44 ? String(lastTool.prefix(43)) + "…" : lastTool
                    }
                    return "Thinking…"
                }
            }()

            let label = formatSubBotLabel(task)
            let color = subBotColorHex(seed: task.id.isEmpty ? label : task.id, parentColor: parentBotColor)
            let snap = LiveActivitySubBotSnapshot(
                taskId: task.id,
                label: label,
                avatar: nil,
                color: color,
                phase: blocked ? "approval" : "running",
                statusText: statusText
            )
            candidates.append(Candidate(order: idx, isBlocked: blocked, snapshot: snap))
        }

        candidates.sort { lhs, rhs in
            if lhs.isBlocked != rhs.isBlocked { return lhs.isBlocked }
            return lhs.order < rhs.order
        }

        let limit = max(0, min(maxDisplay, candidates.count))
        let displayed = candidates.prefix(limit).map(\.snapshot)
        return (displayed, activeTasks.count, blockedCount)
    }
}

struct LiveActivityBotSnapshot: Equatable {
    var botId: String
    var botName: String
    var botAvatar: String?
    var botColor: String?
    var phase: String
    var statusText: String
    var startedAt: Double
    var stepCount: Int
    var activeTaskCount: Int
    var queuedCount: Int
    var summary: String?
    var recentTools: [String]
    var subBots: [LiveActivitySubBotSnapshot] = []
    var blockedSubBotCount: Int = 0
}

struct LiveActivitySessionSnapshot: Equatable {
    var phase: String
    var statusText: String
    var stepCount: Int
    var startedAt: Double
    var summary: String?
    var takeoverReason: String? = nil
    var takeoverTarget: String? = nil
    var takeoverCount: Int? = nil
    var targetName: String? = nil
    var activeTaskCount: Int?
    var queuedCount: Int?
    var recentTools: [String]?
    var botId: String
    var botName: String
    var botAvatar: String?
    var botColor: String?
    var bots: [LiveActivityBotSnapshot]
    var totalActiveBots: Int
    var subBots: [LiveActivitySubBotSnapshot]? = nil
    var overflowSubBotCount: Int? = nil
    var blockedSubBotCount: Int? = nil
}

enum LiveActivityReuseDecision: Equatable {
    case startNew
    case reuseExisting
    case noop
}

enum LiveActivityStatePlanner {
    static let unifiedActivityKey = "bots"
    static let maxDisplayBots = 4
    static let idleDismissDelaySeconds: TimeInterval = 120
    static let updateCoalesceNanoseconds: UInt64 = 150_000_000

    static func aggregateUnified(
        takeovers: [LiveActivityTakeoverSnapshot],
        bots: [LiveActivityBotSnapshot],
        now: Double
    ) -> LiveActivitySessionSnapshot? {
        guard !takeovers.isEmpty else {
            return aggregateActive(bots, now: now)
        }
        let sortedTakeovers = takeovers.sorted { lhs, rhs in
            if lhs.startedAt != rhs.startedAt { return lhs.startedAt < rhs.startedAt }
            if lhs.target != rhs.target { return lhs.target < rhs.target }
            return (lhs.botId ?? "") < (rhs.botId ?? "")
        }
        let primary = sortedTakeovers[0]
        let primaryBotId = (primary.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)

        let otherBots = bots
            .filter { primaryBotId.isEmpty || $0.botId != primaryBotId }
            .sorted { lhs, rhs in
                let lhsApr = lhs.phase == "approval" || lhs.blockedSubBotCount > 0
                let rhsApr = rhs.phase == "approval" || rhs.blockedSubBotCount > 0
                if lhsApr != rhsApr { return lhsApr }
                if lhs.startedAt != rhs.startedAt { return lhs.startedAt < rhs.startedAt }
                return lhs.botId < rhs.botId
            }

        let displayedOtherBots = Array(otherBots.prefix(maxDisplayBots)).map { item -> LiveActivityBotSnapshot in
            var copy = item
            copy.recentTools = []
            copy.subBots = []
            return copy
        }
        let totalSteps = bots.reduce(0) { $0 + $1.stepCount }
        let resolvedStart = primary.startedAt > 0 ? primary.startedAt : now
        let cleanedReason = LiveActivityTakeoverPlanner.compactReason(primary.takeoverReason)
        let resolvedReason = cleanedReason.isEmpty ? primary.takeoverReason : cleanedReason
        let resolvedSubBots: [LiveActivitySubBotSnapshot]? = primary.subBots?.map { sub in
            var copy = sub
            copy.statusText = resolvedReason
            return copy
        }

        return LiveActivitySessionSnapshot(
            phase: "takeover",
            statusText: primary.statusText,
            stepCount: totalSteps,
            startedAt: resolvedStart,
            summary: nil,
            takeoverReason: resolvedReason,
            takeoverTarget: primary.target,
            takeoverCount: sortedTakeovers.count,
            targetName: primary.targetName,
            activeTaskCount: primary.activeTaskCount,
            queuedCount: nil,
            recentTools: nil,
            botId: primaryBotId,
            botName: primary.botName ?? primaryBotId,
            botAvatar: primary.botAvatar,
            botColor: primary.botColor,
            bots: displayedOtherBots,
            totalActiveBots: otherBots.count,
            subBots: resolvedSubBots,
            overflowSubBotCount: nil,
            blockedSubBotCount: primary.blockedSubBotCount
        )
    }

    static func aggregateActive(_ inputs: [LiveActivityBotSnapshot], now: Double) -> LiveActivitySessionSnapshot? {
        let total = inputs.count
        guard total > 0 else { return nil }

        @inline(__always)
        func isApprovalLike(_ snap: LiveActivityBotSnapshot) -> Bool {
            snap.phase == "approval" || snap.blockedSubBotCount > 0
        }

        @inline(__always)
        func comesBefore(_ lhs: LiveActivityBotSnapshot, _ rhs: LiveActivityBotSnapshot) -> Bool {
            let lhsApproval = isApprovalLike(lhs)
            let rhsApproval = isApprovalLike(rhs)
            if lhsApproval != rhsApproval { return lhsApproval }
            if lhs.startedAt != rhs.startedAt { return lhs.startedAt < rhs.startedAt }
            return lhs.botId < rhs.botId
        }

        var topIndices: [Int] = []
        topIndices.reserveCapacity(min(total, maxDisplayBots))
        var anyApproval = false
        var hasPositiveStart = false
        var earliestStarted = Double.greatestFiniteMagnitude
        var totalSteps = 0
        var totalSubBots = 0
        var totalBlockedSubBots = 0

        for idx in inputs.indices {
            let item = inputs[idx]
            if isApprovalLike(item) { anyApproval = true }
            if item.startedAt > 0 {
                if !hasPositiveStart || item.startedAt < earliestStarted {
                    earliestStarted = item.startedAt
                    hasPositiveStart = true
                }
            }
            totalSteps += item.stepCount
            totalSubBots += max(item.activeTaskCount, item.subBots.count)
            totalBlockedSubBots += max(0, item.blockedSubBotCount)

            if topIndices.count == maxDisplayBots && !comesBefore(item, inputs[topIndices[maxDisplayBots - 1]]) {
                continue
            }
            var insertAt = topIndices.count
            while insertAt > 0 && comesBefore(item, inputs[topIndices[insertAt - 1]]) {
                insertAt -= 1
            }
            if topIndices.count < maxDisplayBots {
                topIndices.insert(idx, at: insertAt)
            } else {
                topIndices.removeLast()
                topIndices.insert(idx, at: insertAt)
            }
        }

        var displayed: [LiveActivityBotSnapshot] = []
        displayed.reserveCapacity(topIndices.count)
        for idx in topIndices {
            var copy = inputs[idx]
            if isApprovalLike(copy) { copy.phase = "approval" }
            if total > 1 {
                copy.recentTools = []
                copy.subBots = []
            }
            displayed.append(copy)
        }

        let primary = displayed[0]
        let resolvedEarliest = hasPositiveStart ? earliestStarted : now
        let aggPhase = anyApproval ? "approval" : "running"
        let aggSummary: String?
        let aggActiveTasks: Int?
        let aggQueued: Int?
        let aggRecentTools: [String]?
        let aggSubBots: [LiveActivitySubBotSnapshot]?
        let aggOverflowSubBots: Int?
        let aggBlockedSubBots: Int?

        if total == 1 {
            let primaryActiveTasks = max(primary.activeTaskCount, primary.subBots.count)
            let overflow = max(0, primaryActiveTasks - primary.subBots.count)
            aggSummary = primary.summary
            aggActiveTasks = primaryActiveTasks > 0 ? primaryActiveTasks : nil
            aggQueued = primary.queuedCount > 0 ? primary.queuedCount : nil
            aggRecentTools = primary.recentTools.isEmpty ? nil : primary.recentTools
            aggSubBots = primary.subBots.isEmpty ? nil : primary.subBots
            aggOverflowSubBots = overflow > 0 ? overflow : nil
            aggBlockedSubBots = primary.blockedSubBotCount > 0 ? primary.blockedSubBotCount : nil
        } else {
            aggSummary = anyApproval ? primary.summary : nil
            aggActiveTasks = totalSubBots > 0 ? totalSubBots : nil
            aggQueued = nil
            aggRecentTools = nil
            aggSubBots = nil
            aggOverflowSubBots = nil
            aggBlockedSubBots = totalBlockedSubBots > 0 ? totalBlockedSubBots : nil
        }

        return LiveActivitySessionSnapshot(
            phase: aggPhase,
            statusText: primary.statusText,
            stepCount: totalSteps,
            startedAt: resolvedEarliest,
            summary: aggSummary,
            activeTaskCount: aggActiveTasks,
            queuedCount: aggQueued,
            recentTools: aggRecentTools,
            botId: primary.botId,
            botName: primary.botName,
            botAvatar: primary.botAvatar,
            botColor: primary.botColor,
            bots: displayed,
            totalActiveBots: total,
            subBots: aggSubBots,
            overflowSubBotCount: aggOverflowSubBots,
            blockedSubBotCount: aggBlockedSubBots
        )
    }

    static func completedSnapshot(lastBot: LiveActivityBotSnapshot, completedStatusText: String, latestSummary: String?, fallbackSummary: String = "Task completed") -> LiveActivitySessionSnapshot {
        let cleaned = (latestSummary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedSummary: String = {
            if !cleaned.isEmpty { return cleaned.count > 90 ? String(cleaned.prefix(89)) + "…" : cleaned }
            return fallbackSummary
        }()
        return LiveActivitySessionSnapshot(
            phase: "completed",
            statusText: completedStatusText,
            stepCount: lastBot.stepCount,
            startedAt: lastBot.startedAt,
            summary: resolvedSummary,
            activeTaskCount: nil,
            queuedCount: nil,
            recentTools: nil,
            botId: lastBot.botId,
            botName: lastBot.botName,
            botAvatar: lastBot.botAvatar,
            botColor: lastBot.botColor,
            bots: [],
            totalActiveBots: 0,
            subBots: nil,
            overflowSubBotCount: nil,
            blockedSubBotCount: nil
        )
    }

    static func planActiveUpdate(hasReusableActivity: Bool, next: LiveActivitySessionSnapshot, lastApplied: LiveActivitySessionSnapshot?) -> LiveActivityReuseDecision {
        guard hasReusableActivity else { return .startNew }
        if lastApplied == next { return .noop }
        return .reuseExisting
    }
}

struct LiveActivityTakeoverSnapshot: Equatable {
    var target: String
    var targetName: String?
    var botId: String?
    var botName: String?
    var botAvatar: String?
    var botColor: String?
    var phase: String
    var statusText: String
    var takeoverReason: String
    var startedAt: Double
    var subBots: [LiveActivitySubBotSnapshot]?
    var activeTaskCount: Int?
    var blockedSubBotCount: Int?
}

enum LiveActivityTakeoverPlanner {
    private static let urlRegex = try? NSRegularExpression(pattern: #"https?://[^\s)\]>,"']+"#, options: [.caseInsensitive])
    private static let parenPathRegex = try? NSRegularExpression(pattern: #"\s*\(\s*(?:(?:/[A-Za-z0-9._~@%+-]+){3,}(?:/[^\s)\]>,"']*)?|[A-Za-z]:\\(?:[^\s\\)\]>,"']+\\){2,}[^\s)\]>,"']*)\s*\)"#, options: [])
    private static let unixPathRegex = try? NSRegularExpression(pattern: #"(?:/[A-Za-z0-9._~@%+-]+){3,}(?:/[^\s)\]>,"']*)?"#, options: [])
    private static let winPathRegex = try? NSRegularExpression(pattern: #"[A-Za-z]:\\(?:[^\s\\)\]>,"']+\\){2,}[^\s)\]>,"']*"#, options: [])
    private static let emptyParensRegex = try? NSRegularExpression(pattern: #"\(\s*\)|\[\s*\]"#, options: [])
    private static let multiSpaceRegex = try? NSRegularExpression(pattern: #"\s+"#, options: [])

    static func compactReason(_ raw: String, maxChars: Int = 120) -> String {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else { return "" }

        if let re = urlRegex {
            let matches = re.matches(in: s, range: NSRange(s.startIndex..., in: s))
            for m in matches.reversed() {
                guard let r = Range(m.range, in: s) else { continue }
                let token = String(s[r])
                let trimmed = token.trimmingCharacters(in: CharacterSet(charactersIn: ".,;:!?"))
                let suffix = String(token.dropFirst(trimmed.count))
                if let url = URL(string: trimmed), let host = url.host?.lowercased(), !host.isEmpty {
                    let cleanHost = host.hasPrefix("www.") ? String(host.dropFirst(4)) : host
                    s.replaceSubrange(r, with: cleanHost + suffix)
                }
            }
        }

        if let re = parenPathRegex {
            s = re.stringByReplacingMatches(in: s, range: NSRange(s.startIndex..., in: s), withTemplate: "")
        }

        for re in [unixPathRegex, winPathRegex].compactMap({ $0 }) {
            let matches = re.matches(in: s, range: NSRange(s.startIndex..., in: s))
            for m in matches.reversed() {
                guard let r = Range(m.range, in: s) else { continue }
                let token = String(s[r])
                let clean = token.trimmingCharacters(in: CharacterSet(charactersIn: "/\\.,;:!?"))
                let sep: Character = clean.contains("\\") ? "\\" : "/"
                let base = clean.split(separator: sep).last.map(String.init) ?? ""
                let replacement = (!base.isEmpty && base.count <= 36) ? base : ""
                s.replaceSubrange(r, with: replacement)
            }
        }

        if let re = emptyParensRegex {
            s = re.stringByReplacingMatches(in: s, range: NSRange(s.startIndex..., in: s), withTemplate: "")
        }
        if let re = multiSpaceRegex {
            s = re.stringByReplacingMatches(in: s, range: NSRange(s.startIndex..., in: s), withTemplate: " ")
        }
        s = s.trimmingCharacters(in: .whitespacesAndNewlines)
        if maxChars > 0, s.count > maxChars {
            return String(s.prefix(maxChars - 1)).trimmingCharacters(in: .whitespacesAndNewlines) + "…"
        }
        return s
    }

    static func normalizedTarget(_ raw: String?) -> String {
        let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "local" : trimmed
    }

    static func resolvedTargetDisplayName(target: String, targetName: String?) -> String? {
        let cleanName = (targetName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanName.isEmpty && cleanName.lowercased() != "local" {
            return cleanName
        }
        let cleanTarget = normalizedTarget(target)
        return cleanTarget.lowercased() == "local" ? nil : cleanTarget
    }

    static func buildSnapshot(
        item: TakeoverRequest,
        botName: String?,
        botAvatar: String?,
        botColor: String?,
        task: BotTask?,
        startedAt: Double
    ) -> LiveActivityTakeoverSnapshot {
        let target = normalizedTarget(item.target)
        let targetDisplay = resolvedTargetDisplayName(target: target, targetName: item.targetName)
        let rawReason = (item.reason ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let compactedReason = compactReason(rawReason)
        let reason = compactedReason.isEmpty ? (rawReason.isEmpty ? "Waiting for takeover" : rawReason) : compactedReason

        let cleanBotId = (item.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedBotId: String? = cleanBotId.isEmpty ? nil : cleanBotId
        let cleanBotName = (botName ?? item.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedBotName: String? = cleanBotName.isEmpty ? resolvedBotId : cleanBotName
        let cleanBotAvatar = (botAvatar ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedBotAvatar: String? = cleanBotAvatar.isEmpty ? nil : cleanBotAvatar
        let cleanBotColor = (botColor ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedBotColor: String? = cleanBotColor.isEmpty ? nil : cleanBotColor

        let cleanTaskId = (item.taskId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        var subBots: [LiveActivitySubBotSnapshot]? = nil
        if !cleanTaskId.isEmpty {
            let label: String = {
                if let task {
                    return LiveActivityCloneTracker.formatSubBotLabel(task)
                }
                return cleanTaskId.count > 24 ? String(cleanTaskId.prefix(23)) + "…" : cleanTaskId
            }()
            let subColor = LiveActivityCloneTracker.subBotColorHex(seed: cleanTaskId, parentColor: resolvedBotColor)
            subBots = [
                LiveActivitySubBotSnapshot(
                    taskId: cleanTaskId,
                    label: label,
                    avatar: nil,
                    color: subColor,
                    phase: "takeover",
                    statusText: reason
                )
            ]
        }

        return LiveActivityTakeoverSnapshot(
            target: target,
            targetName: targetDisplay,
            botId: resolvedBotId,
            botName: resolvedBotName,
            botAvatar: resolvedBotAvatar,
            botColor: resolvedBotColor,
            phase: "takeover",
            statusText: "Waiting for takeover",
            takeoverReason: reason,
            startedAt: startedAt,
            subBots: subBots,
            activeTaskCount: subBots?.count,
            blockedSubBotCount: subBots?.count
        )
    }
}

struct LiveActivityTokenRelayState: Equatable {
    private(set) var latestTokens: [String: String] = [:]
    private(set) var reportedTokens: [String: String] = [:]
    private(set) var registeredBase: String = ""

    mutating func recordToken(key: String, token: String) -> Bool {
        let cleanKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanToken = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanKey.isEmpty else { return false }
        if cleanToken.isEmpty {
            let hadReported = (reportedTokens[cleanKey]?.isEmpty == false)
            if hadReported {
                latestTokens[cleanKey] = ""
                return true
            }
            latestTokens.removeValue(forKey: cleanKey)
            reportedTokens.removeValue(forKey: cleanKey)
            return false
        }
        latestTokens[cleanKey] = cleanToken
        return reportedTokens[cleanKey] != cleanToken
    }

    mutating func onConnectionConfigured(base: String) {
        let cleanBase = base.trimmingCharacters(in: .whitespacesAndNewlines)
        if cleanBase != registeredBase {
            registeredBase = ""
            reportedTokens.removeAll()
        }
        if cleanBase.isEmpty {
            latestTokens = latestTokens.filter { !$0.value.isEmpty }
        }
    }

    mutating func markRegistered(base: String) {
        let cleanBase = base.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanBase.isEmpty else { return }
        registeredBase = cleanBase
    }

    func needsRegistration(for base: String) -> Bool {
        let cleanBase = base.trimmingCharacters(in: .whitespacesAndNewlines)
        return !cleanBase.isEmpty && registeredBase != cleanBase
    }

    func pendingTokensToReport() -> [(key: String, token: String)] {
        latestTokens
            .filter { key, token in reportedTokens[key] != token }
            .sorted { $0.key < $1.key }
            .map { (key: $0.key, token: $0.value) }
    }

    mutating func markReported(key: String, token: String) {
        let cleanKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanToken = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanKey.isEmpty else { return }
        if cleanToken.isEmpty {
            if latestTokens[cleanKey] == "" {
                latestTokens.removeValue(forKey: cleanKey)
            }
            reportedTokens.removeValue(forKey: cleanKey)
        } else if latestTokens[cleanKey] == cleanToken {
            reportedTokens[cleanKey] = cleanToken
        }
    }
}

enum PebbleHex {
    private static let digits: [UInt8] = Array("0123456789abcdef".utf8)

    static func encode(_ data: Data) -> String {
        let count = data.count
        guard count > 0 else { return "" }
        return String(unsafeUninitializedCapacity: count * 2) { out in
            digits.withUnsafeBufferPointer { lut in
                var i = 0
                for byte in data {
                    out[i] = lut[Int(byte >> 4)]
                    out[i &+ 1] = lut[Int(byte & 0x0F)]
                    i &+= 2
                }
            }
            return count * 2
        }
    }
}
