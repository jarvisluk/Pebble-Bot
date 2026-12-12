import Foundation
import Observation

enum LiveActivityCloneTracker {
    static let activeCloneStatuses: Set<String> = [
        "running",
        "queued",
        "waiting_approval",
        "waiting_question",
        "waiting_takeover",
    ]

    static func isActiveClone(_ task: BotTask) -> Bool {
        activeCloneStatuses.contains(task.status)
    }

    static func activeCloneCount(in tasks: [BotTask]) -> Int {
        tasks.reduce(0) { $0 + (isActiveClone($1) ? 1 : 0) }
    }

    static func shouldKeepBotActivityAlive(mainBusy: Bool, activeCloneCount: Int) -> Bool {
        mainBusy || activeCloneCount > 0
    }
}

#if os(iOS)
import ActivityKit

@MainActor
@Observable
final class LiveActivityManager {
    static let shared = LiveActivityManager()

    var activitiesEnabled: Bool {
        ActivityAuthorizationInfo().areActivitiesEnabled
    }

    @ObservationIgnored private var botActivities: [String: Activity<PebbleActivityAttributes>] = [:]
    @ObservationIgnored private var botStartedAt: [String: Double] = [:]
    @ObservationIgnored private var botSteps: [String: Int] = [:]
    @ObservationIgnored private var botBusy: [String: Bool] = [:]
    @ObservationIgnored private var botCompacting: [String: Bool] = [:]
    @ObservationIgnored private var botNames: [String: String] = [:]
    @ObservationIgnored private var botAvatars: [String: String] = [:]
    @ObservationIgnored private var botColors: [String: String] = [:]
    @ObservationIgnored private var botTaskCounts: [String: Int] = [:]
    @ObservationIgnored private var botActiveMainTools: [String: String] = [:]
    @ObservationIgnored private var botActiveCloneTools: [String: String] = [:]
    @ObservationIgnored private var botQueuedCounts: [String: Int] = [:]
    @ObservationIgnored private var botLastStatus: [String: String] = [:]
    @ObservationIgnored private var botRecentTools: [String: [String]] = [:]
    @ObservationIgnored private var activeApprovalBots: Set<String> = []
    @ObservationIgnored private var desktopActivities: [String: Activity<PebbleActivityAttributes>] = [:]
    @ObservationIgnored private var tokenTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored private var startTokenTask: Task<Void, Never>?
    @ObservationIgnored private var activityUpdatesTask: Task<Void, Never>?

    private static let maxRecentTools = 5

    private init() {
        reconcileExistingActivities()
    }

    private func recordBotMetadata(_ bot: BotStatus, index: Int) {
        botBusy[bot.id] = bot.isBusy
        botCompacting[bot.id] = bot.isCompacting
        botNames[bot.id] = bot.displayName
        if let avatar = bot.avatar, !avatar.isEmpty {
            botAvatars[bot.id] = avatar
        } else {
            botAvatars.removeValue(forKey: bot.id)
        }
        botColors[bot.id] = botColorHex(bot.id, index, custom: bot.color)
    }

    private func appendRecentTool(_ tool: String, to list: [String]) -> [String] {
        let trimmed = tool.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return list }
        let compact = trimmed.count > 32 ? String(trimmed.prefix(31)) + "…" : trimmed
        if list.last == compact { return list }
        var next = list
        next.append(compact)
        if next.count > Self.maxRecentTools {
            next = Array(next.suffix(Self.maxRecentTools))
        }
        return next
    }

    private func seedRecentTools(from liveTurn: LiveTurn?) -> [String] {
        var list: [String] = []
        if let steps = liveTurn?.sortedSteps {
            for step in steps {
                if let tool = step.tool, !tool.isEmpty {
                    list = appendRecentTool(tool, to: list)
                }
            }
        }
        if let last = liveTurn?.lastTool, !last.isEmpty {
            list = appendRecentTool(last, to: list)
        }
        return list
    }

    private func recentToolsPayload(for botId: String) -> [String]? {
        guard let list = botRecentTools[botId], !list.isEmpty else { return nil }
        return list
    }

    func startObservingTokens() {
        reconcileExistingActivities()
        if startTokenTask == nil, #available(iOS 17.2, *) {
            startTokenTask = Task {
                for await tokenData in Activity<PebbleActivityAttributes>.pushToStartTokenUpdates {
                    let hex = tokenData.map { String(format: "%02x", $0) }.joined()
                    PushManager.shared.setLiveActivityStartToken(hex)
                }
            }
        }
        if activityUpdatesTask == nil {
            activityUpdatesTask = Task { [weak self] in
                for await act in Activity<PebbleActivityAttributes>.activityUpdates {
                    self?.adoptActivity(act)
                }
            }
        }
    }

    func reconcileExistingActivities() {
        for act in Activity<PebbleActivityAttributes>.activities {
            adoptActivity(act)
        }
    }

    private func adoptActivity(_ act: Activity<PebbleActivityAttributes>) {
        guard act.activityState == .active || act.activityState == .stale else { return }
        if act.attributes.kind == "bot", let botId = act.attributes.botId, !botId.isEmpty {
            if let existing = botActivities[botId], existing.id != act.id {
                Task { await existing.end(nil, dismissalPolicy: .immediate) }
            }
            botActivities[botId] = act
            if let name = act.attributes.botName, !name.isEmpty, botNames[botId] == nil {
                botNames[botId] = name
            }
            if let avatar = act.attributes.botAvatar, !avatar.isEmpty, botAvatars[botId] == nil {
                botAvatars[botId] = avatar
            }
            if let color = act.attributes.botColor, !color.isEmpty, botColors[botId] == nil {
                botColors[botId] = color
            }
            if botStartedAt[botId] == nil {
                botStartedAt[botId] = act.content.state.startedAt
            }
            if botSteps[botId] == nil {
                botSteps[botId] = act.content.state.stepCount
            }
            if botLastStatus[botId] == nil {
                botLastStatus[botId] = act.content.state.statusText
            }
            if botQueuedCounts[botId] == nil, let q = act.content.state.queuedCount {
                botQueuedCounts[botId] = q
            }
            if botRecentTools[botId] == nil, let rt = act.content.state.recentTools, !rt.isEmpty {
                botRecentTools[botId] = rt
            }
            observeActivityToken(act, key: "bot:\(botId)")
        } else if act.attributes.kind == "desktop" {
            let target = (act.attributes.target ?? "").isEmpty ? "local" : act.attributes.target!
            if let existing = desktopActivities[target], existing.id != act.id {
                Task { await existing.end(nil, dismissalPolicy: .immediate) }
            }
            desktopActivities[target] = act
            observeActivityToken(act, key: "desktop:\(target)")
        }
    }

    func syncBots(_ bots: [BotStatus]) {
        reconcileExistingActivities()
        let validIds = Set(bots.map(\.id))
        let busyBotIds = Set(bots.filter(\.isBusy).map(\.id))
        for (idx, b) in bots.enumerated() {
            recordBotMetadata(b, index: idx)
        }
        botBusy = botBusy.filter { validIds.contains($0.key) }
        botCompacting = botCompacting.filter { validIds.contains($0.key) }
        botNames = botNames.filter { validIds.contains($0.key) }
        botAvatars = botAvatars.filter { validIds.contains($0.key) }
        botColors = botColors.filter { validIds.contains($0.key) }
        botTaskCounts = botTaskCounts.filter { validIds.contains($0.key) }
        botActiveMainTools = botActiveMainTools.filter { validIds.contains($0.key) && busyBotIds.contains($0.key) }
        botActiveCloneTools = botActiveCloneTools.filter { validIds.contains($0.key) }

        let staleIds = botActivities.keys.filter { botId in
            !validIds.contains(botId)
                || !LiveActivityCloneTracker.shouldKeepBotActivityAlive(
                    mainBusy: busyBotIds.contains(botId),
                    activeCloneCount: botTaskCounts[botId] ?? 0
                )
        }
        for botId in staleIds {
            guard let act = botActivities.removeValue(forKey: botId) else { continue }
            botStartedAt.removeValue(forKey: botId)
            botSteps.removeValue(forKey: botId)
            botTaskCounts.removeValue(forKey: botId)
            botActiveMainTools.removeValue(forKey: botId)
            botActiveCloneTools.removeValue(forKey: botId)
            botQueuedCounts.removeValue(forKey: botId)
            botLastStatus.removeValue(forKey: botId)
            botRecentTools.removeValue(forKey: botId)
            botCompacting.removeValue(forKey: botId)
            activeApprovalBots.remove(botId)
            tokenTasks.removeValue(forKey: "bot:\(botId)")?.cancel()
            Task {
                await act.end(nil, dismissalPolicy: .immediate)
            }
        }
    }

    func endAll() {
        for (_, task) in tokenTasks {
            task.cancel()
        }
        tokenTasks.removeAll()
        var toEnd: [String: Activity<PebbleActivityAttributes>] = [:]
        for act in botActivities.values { toEnd[act.id] = act }
        for act in desktopActivities.values { toEnd[act.id] = act }
        for act in Activity<PebbleActivityAttributes>.activities { toEnd[act.id] = act }
        botActivities.removeAll()
        botStartedAt.removeAll()
        botSteps.removeAll()
        botBusy.removeAll()
        botCompacting.removeAll()
        botNames.removeAll()
        botAvatars.removeAll()
        botColors.removeAll()
        botTaskCounts.removeAll()
        botActiveMainTools.removeAll()
        botActiveCloneTools.removeAll()
        botQueuedCounts.removeAll()
        botLastStatus.removeAll()
        botRecentTools.removeAll()
        activeApprovalBots.removeAll()
        desktopActivities.removeAll()
        for act in toEnd.values {
            Task {
                await act.end(nil, dismissalPolicy: .immediate)
            }
        }
    }

    private func cloneStatusText(for botId: String, count: Int) -> String {
        if let tool = botActiveCloneTools[botId]?.trimmingCharacters(in: .whitespacesAndNewlines), !tool.isEmpty {
            return L.t("callingTool", ["tool": tool])
        }
        if count == 1 {
            return L.t("subBotsWorkingOne")
        }
        return L.t("subBotsWorkingCount", ["n": max(count, 1)])
    }

    private func activeStatusText(for botId: String) -> String {
        if activeApprovalBots.contains(botId) {
            return L.t("approvalTitle")
        }
        if botBusy[botId] == true {
            if botCompacting[botId] == true {
                return L.t("ctxCompactingStatus")
            }
            if let tool = botActiveMainTools[botId]?.trimmingCharacters(in: .whitespacesAndNewlines), !tool.isEmpty {
                return L.t("callingTool", ["tool": tool])
            }
            if let last = botLastStatus[botId], !last.isEmpty {
                return last
            }
            return L.t("thinking")
        }
        let count = botTaskCounts[botId] ?? 0
        if count > 0 {
            return cloneStatusText(for: botId, count: count)
        }
        return L.t("thinking")
    }

    private func startOrUpdateBotActivity(
        botId: String,
        botName: String?,
        phase: String,
        statusText: String,
        summary: String? = nil,
        activeTaskCount: Int?,
        initialStartedAt: Double? = nil,
        initialSteps: Int? = nil
    ) {
        guard activitiesEnabled else { return }
        if let botName, !botName.isEmpty {
            botNames[botId] = botName
        }
        let countParam = (activeTaskCount ?? 0) > 0 ? activeTaskCount : nil
        let queued = botQueuedCounts[botId] ?? 0
        let queuedParam = queued > 0 ? queued : nil
        if phase != "approval" {
            botLastStatus[botId] = statusText
        }
        if let act = botActivities[botId] {
            let started = botStartedAt[botId] ?? Date().timeIntervalSince1970
            let steps = botSteps[botId] ?? 0
            let state = PebbleActivityAttributes.ContentState(
                phase: phase,
                statusText: statusText,
                stepCount: steps,
                startedAt: started,
                summary: summary,
                takeoverReason: nil,
                activeTaskCount: countParam,
                queuedCount: queuedParam,
                recentTools: recentToolsPayload(for: botId)
            )
            Task {
                await act.update(.init(state: state, staleDate: nil))
            }
            return
        }
        let startedAt = initialStartedAt ?? Date().timeIntervalSince1970
        let steps = initialSteps ?? 0
        botStartedAt[botId] = startedAt
        botSteps[botId] = steps
        let resolvedName = botNames[botId] ?? botId
        let resolvedColor = botColors[botId] ?? botColorHex(botId)
        let attrs = PebbleActivityAttributes(
            kind: "bot",
            botId: botId,
            botName: resolvedName,
            botAvatar: botAvatars[botId],
            botColor: resolvedColor,
            target: nil
        )
        let state = PebbleActivityAttributes.ContentState(
            phase: phase,
            statusText: statusText,
            stepCount: steps,
            startedAt: startedAt,
            summary: summary,
            takeoverReason: nil,
            activeTaskCount: countParam,
            queuedCount: queuedParam,
            recentTools: recentToolsPayload(for: botId)
        )
        if let act = try? Activity.request(
            attributes: attrs,
            content: .init(state: state, staleDate: nil),
            pushType: .token
        ) {
            botActivities[botId] = act
            observeActivityToken(act, key: "bot:\(botId)")
        }
    }

    private func endBotActivity(botId: String, latestSummary: String? = nil) {
        guard let act = botActivities.removeValue(forKey: botId) else { return }
        let started = botStartedAt.removeValue(forKey: botId) ?? Date().timeIntervalSince1970
        let steps = botSteps.removeValue(forKey: botId) ?? 0
        botActiveMainTools.removeValue(forKey: botId)
        botActiveCloneTools.removeValue(forKey: botId)
        botQueuedCounts.removeValue(forKey: botId)
        botLastStatus.removeValue(forKey: botId)
        botRecentTools.removeValue(forKey: botId)
        botCompacting.removeValue(forKey: botId)
        activeApprovalBots.remove(botId)
        let cleanedSummary = (latestSummary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let finalSummary: String = {
            if !cleanedSummary.isEmpty {
                return cleanedSummary.count > 90 ? String(cleanedSummary.prefix(89)) + "…" : cleanedSummary
            }
            return "Task completed"
        }()
        let finalState = PebbleActivityAttributes.ContentState(
            phase: "completed",
            statusText: L.t("taskStatus_completed"),
            stepCount: steps,
            startedAt: started,
            summary: finalSummary,
            takeoverReason: nil,
            activeTaskCount: nil,
            queuedCount: nil
        )
        Task {
            await act.end(
                .init(state: finalState, staleDate: nil),
                dismissalPolicy: .after(Date().addingTimeInterval(180))
            )
        }
        tokenTasks.removeValue(forKey: "bot:\(botId)")?.cancel()
    }

    func handleBotStatus(_ bot: BotStatus, bots: [BotStatus] = [], latestSummary: String? = nil) {
        let wasBusy = botBusy[bot.id] == true
        let idx = bots.firstIndex(where: { $0.id == bot.id }) ?? -1
        recordBotMetadata(bot, index: idx)
        let queued = max(0, bot.queued ?? 0)
        let prevQueued = botQueuedCounts[bot.id] ?? 0
        botQueuedCounts[bot.id] = queued
        if !bot.isBusy {
            botActiveMainTools.removeValue(forKey: bot.id)
        }
        guard activitiesEnabled else { return }
        let activeClones = botTaskCounts[bot.id] ?? 0

        if bot.isBusy {
            if let liveTool = bot.liveTurn?.lastTool?.trimmingCharacters(in: .whitespacesAndNewlines),
               !liveTool.isEmpty,
               botActiveMainTools[bot.id] == nil {
                botActiveMainTools[bot.id] = liveTool
            }
            let statusText: String = {
                if bot.isCompacting {
                    return L.t("ctxCompactingStatus")
                }
                if let tool = botActiveMainTools[bot.id]?.trimmingCharacters(in: .whitespacesAndNewlines), !tool.isEmpty {
                    return L.t("callingTool", ["tool": tool])
                }
                if wasBusy, let last = botLastStatus[bot.id], !last.isEmpty {
                    return last
                }
                return L.t("thinking")
            }()
            if botActivities[bot.id] != nil {
                let prevStatus = botLastStatus[bot.id] ?? ""
                if (!wasBusy || queued != prevQueued || statusText != prevStatus) && !activeApprovalBots.contains(bot.id) {
                    startOrUpdateBotActivity(
                        botId: bot.id,
                        botName: bot.displayName,
                        phase: "running",
                        statusText: statusText,
                        activeTaskCount: activeClones
                    )
                }
                return
            }

            let now = Date().timeIntervalSince1970
            let startedAt: Double = {
                if let ms = bot.liveTurn?.startedAt, ms > 0 {
                    return Double(ms) / 1000.0
                }
                return now
            }()
            let initialSteps = bot.liveTurn?.toolCount ?? bot.liveTurn?.steps?.count ?? 0
            let seededTools = seedRecentTools(from: bot.liveTurn)
            if !seededTools.isEmpty {
                botRecentTools[bot.id] = seededTools
            } else {
                botRecentTools.removeValue(forKey: bot.id)
            }
            let inApproval = activeApprovalBots.contains(bot.id)
            startOrUpdateBotActivity(
                botId: bot.id,
                botName: bot.displayName,
                phase: inApproval ? "approval" : "running",
                statusText: inApproval ? L.t("approvalTitle") : statusText,
                activeTaskCount: activeClones,
                initialStartedAt: startedAt,
                initialSteps: initialSteps
            )
        } else if LiveActivityCloneTracker.shouldKeepBotActivityAlive(mainBusy: false, activeCloneCount: activeClones) {
            let inApproval = activeApprovalBots.contains(bot.id)
            let statusText = activeStatusText(for: bot.id)
            let prevStatus = botLastStatus[bot.id] ?? ""
            if botActivities[bot.id] == nil || wasBusy || queued != prevQueued || (!inApproval && statusText != prevStatus) {
                let existingSummary = inApproval ? botActivities[bot.id]?.content.state.summary : nil
                startOrUpdateBotActivity(
                    botId: bot.id,
                    botName: bot.displayName,
                    phase: inApproval ? "approval" : "running",
                    statusText: statusText,
                    summary: existingSummary,
                    activeTaskCount: activeClones
                )
            }
        } else {
            endBotActivity(botId: bot.id, latestSummary: latestSummary)
        }
    }

    func handleToolUse(botId: String, tool: String) {
        let cleanTool = tool.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanTool.isEmpty {
            botActiveMainTools[botId] = cleanTool
            botRecentTools[botId] = appendRecentTool(cleanTool, to: botRecentTools[botId] ?? [])
        }
        guard activitiesEnabled, let act = botActivities[botId] else { return }
        let steps = (botSteps[botId] ?? 0) + 1
        botSteps[botId] = steps
        let started = botStartedAt[botId] ?? Date().timeIntervalSince1970
        let status = cleanTool.isEmpty
            ? L.t("thinking")
            : L.t("callingTool", ["tool": cleanTool])
        botLastStatus[botId] = status
        let queued = botQueuedCounts[botId] ?? 0
        let taskCount = botTaskCounts[botId] ?? 0
        let state = PebbleActivityAttributes.ContentState(
            phase: "running",
            statusText: status,
            stepCount: steps,
            startedAt: started,
            summary: nil,
            takeoverReason: nil,
            activeTaskCount: taskCount > 0 ? taskCount : nil,
            queuedCount: queued > 0 ? queued : nil,
            recentTools: recentToolsPayload(for: botId)
        )
        Task {
            await act.update(.init(state: state, staleDate: nil))
        }
    }

    func handleTaskToolUse(botId: String, taskId: String, tool: String) {
        guard !botId.isEmpty else { return }
        let cleanTool = tool.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanTool.isEmpty {
            botActiveCloneTools[botId] = cleanTool
            botRecentTools[botId] = appendRecentTool(cleanTool, to: botRecentTools[botId] ?? [])
        }
        let activeClones = botTaskCounts[botId] ?? 0
        guard activitiesEnabled, activeClones > 0 else { return }
        guard botBusy[botId] != true, !activeApprovalBots.contains(botId) else { return }
        let steps = (botSteps[botId] ?? 0) + 1
        botSteps[botId] = steps
        startOrUpdateBotActivity(
            botId: botId,
            botName: nil,
            phase: "running",
            statusText: cloneStatusText(for: botId, count: activeClones),
            activeTaskCount: activeClones
        )
    }

    func handleTasks(botId: String, tasks: [BotTask], botName: String? = nil) {
        if let botName, !botName.isEmpty {
            botNames[botId] = botName
        }
        let count = LiveActivityCloneTracker.activeCloneCount(in: tasks)
        botTaskCounts[botId] = count
        if count == 0 {
            botActiveCloneTools.removeValue(forKey: botId)
        }
        guard activitiesEnabled else { return }
        let mainBusy = botBusy[botId] == true
        let inApproval = activeApprovalBots.contains(botId)
        let approvalSummary = inApproval ? botActivities[botId]?.content.state.summary : nil

        if count > 0 {
            startOrUpdateBotActivity(
                botId: botId,
                botName: botName,
                phase: inApproval ? "approval" : "running",
                statusText: activeStatusText(for: botId),
                summary: approvalSummary,
                activeTaskCount: count
            )
        } else if !LiveActivityCloneTracker.shouldKeepBotActivityAlive(mainBusy: mainBusy, activeCloneCount: 0) {
            endBotActivity(botId: botId, latestSummary: nil)
        } else if botActivities[botId] != nil {
            startOrUpdateBotActivity(
                botId: botId,
                botName: botName,
                phase: inApproval ? "approval" : "running",
                statusText: activeStatusText(for: botId),
                summary: approvalSummary,
                activeTaskCount: nil
            )
        }
    }

    func handleTakeovers(_ items: [TakeoverRequest]) {
        guard activitiesEnabled else { return }
        var activeTargets = Set<String>()
        for item in items {
            let target = (item.target ?? "").isEmpty ? "local" : item.target!
            activeTargets.insert(target)
            let reason = (item.reason ?? "").isEmpty
                ? "Waiting for takeover"
                : item.reason!
            let state = PebbleActivityAttributes.ContentState(
                phase: "takeover",
                statusText: "Waiting for takeover",
                stepCount: 0,
                startedAt: Date().timeIntervalSince1970,
                summary: nil,
                takeoverReason: reason
            )
            if let existing = desktopActivities[target] {
                Task { await existing.update(.init(state: state, staleDate: nil)) }
            } else {
                let attrs = PebbleActivityAttributes(
                    kind: "desktop",
                    botId: nil,
                    botName: nil,
                    botAvatar: nil,
                    botColor: pebbleColor,
                    target: target
                )
                if let act = try? Activity.request(
                    attributes: attrs,
                    content: .init(state: state, staleDate: nil),
                    pushType: .token
                ) {
                    desktopActivities[target] = act
                    observeActivityToken(act, key: "desktop:\(target)")
                }
            }
        }

        for (target, act) in desktopActivities where !activeTargets.contains(target) {
            desktopActivities.removeValue(forKey: target)
            tokenTasks.removeValue(forKey: "desktop:\(target)")?.cancel()
            let doneState = PebbleActivityAttributes.ContentState(
                phase: "completed",
                statusText: "Takeover resolved",
                stepCount: 0,
                startedAt: Date().timeIntervalSince1970,
                summary: "Automation resumed",
                takeoverReason: nil
            )
            Task {
                await act.end(
                    .init(state: doneState, staleDate: nil),
                    dismissalPolicy: .after(Date().addingTimeInterval(60))
                )
            }
        }
    }

    func handleApprovals(_ items: [PendingApproval], bots: [BotStatus] = []) {
        guard activitiesEnabled else { return }
        for (idx, b) in bots.enumerated() {
            recordBotMetadata(b, index: idx)
        }
        var latestByBot: [String: PendingApproval] = [:]
        for item in items where !item.botId.isEmpty {
            latestByBot[item.botId] = item
        }
        for (botId, item) in latestByBot {
            activeApprovalBots.insert(botId)
            guard botActivities[botId] != nil else { continue }
            let label = item.toolName.isEmpty ? (item.title ?? "") : item.toolName
            let sum = (item.summary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let body: String? = {
                if !label.isEmpty && !sum.isEmpty { return "\(label): \(sum)" }
                if !label.isEmpty { return label }
                return sum.isEmpty ? nil : sum
            }()
            startOrUpdateBotActivity(
                botId: botId,
                botName: item.botName,
                phase: "approval",
                statusText: L.t("approvalTitle"),
                summary: body,
                activeTaskCount: botTaskCounts[botId]
            )
        }
        for botId in activeApprovalBots where latestByBot[botId] == nil {
            activeApprovalBots.remove(botId)
            let mainBusy = bots.first(where: { $0.id == botId })?.isBusy ?? (botBusy[botId] == true)
            let activeClones = botTaskCounts[botId] ?? 0
            guard botActivities[botId] != nil,
                  LiveActivityCloneTracker.shouldKeepBotActivityAlive(mainBusy: mainBusy, activeCloneCount: activeClones) else { continue }
            startOrUpdateBotActivity(
                botId: botId,
                botName: nil,
                phase: "running",
                statusText: activeStatusText(for: botId),
                summary: nil,
                activeTaskCount: activeClones
            )
        }
    }

    private func observeActivityToken(_ activity: Activity<PebbleActivityAttributes>, key: String) {
        tokenTasks[key]?.cancel()
        tokenTasks[key] = Task {
            for await data in activity.pushTokenUpdates {
                let hex = data.map { String(format: "%02x", $0) }.joined()
                await PushManager.shared.reportActivityToken(activityKey: key, token: hex)
            }
        }
    }
}

#else

@MainActor
@Observable
final class LiveActivityManager {
    static let shared = LiveActivityManager()
    var activitiesEnabled: Bool { false }
    private init() {}
    func startObservingTokens() {}
    func reconcileExistingActivities() {}
    func syncBots(_ bots: [BotStatus]) {}
    func endAll() {}
    func handleBotStatus(_ bot: BotStatus, bots: [BotStatus] = [], latestSummary: String? = nil) {}
    func handleToolUse(botId: String, tool: String) {}
    func handleTaskToolUse(botId: String, taskId: String, tool: String) {}
    func handleTasks(botId: String, tasks: [BotTask], botName: String? = nil) {}
    func handleTakeovers(_ items: [TakeoverRequest]) {}
    func handleApprovals(_ items: [PendingApproval], bots: [BotStatus] = []) {}
}

#endif
