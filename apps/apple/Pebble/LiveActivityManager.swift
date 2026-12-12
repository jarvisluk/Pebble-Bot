import Foundation
import Observation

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
    @ObservationIgnored private var botTaskCounts: [String: Int] = [:]
    @ObservationIgnored private var botQueuedCounts: [String: Int] = [:]
    @ObservationIgnored private var botLastStatus: [String: String] = [:]
    @ObservationIgnored private var botRecentTools: [String: [String]] = [:]
    @ObservationIgnored private var activeApprovalBots: Set<String> = []

    private static let maxRecentTools = 5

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
    @ObservationIgnored private var desktopActivities: [String: Activity<PebbleActivityAttributes>] = [:]
    @ObservationIgnored private var tokenTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored private var startTokenTask: Task<Void, Never>?
    @ObservationIgnored private var activityUpdatesTask: Task<Void, Never>?

    private init() {
        reconcileExistingActivities()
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
        let busyBotIds = Set(bots.filter(\.isBusy).map(\.id))
        let staleIds = botActivities.keys.filter { !busyBotIds.contains($0) }
        for botId in staleIds {
            guard let act = botActivities.removeValue(forKey: botId) else { continue }
            botStartedAt.removeValue(forKey: botId)
            botSteps.removeValue(forKey: botId)
            botTaskCounts.removeValue(forKey: botId)
            botQueuedCounts.removeValue(forKey: botId)
            botLastStatus.removeValue(forKey: botId)
            botRecentTools.removeValue(forKey: botId)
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
        botTaskCounts.removeAll()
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

    func handleBotStatus(_ bot: BotStatus, bots: [BotStatus] = [], latestSummary: String? = nil) {
        guard activitiesEnabled else { return }
        let queued = max(0, bot.queued ?? 0)
        if bot.isBusy {
            let statusText: String = {
                if bot.isCompacting {
                    return L.t("ctxCompactingStatus")
                }
                if let last = botLastStatus[bot.id], !last.isEmpty {
                    return last
                }
                return L.t("thinking")
            }()
            if let existing = botActivities[bot.id] {
                let prevQueued = botQueuedCounts[bot.id] ?? 0
                let prevStatus = botLastStatus[bot.id] ?? ""
                botQueuedCounts[bot.id] = queued
                if (queued != prevQueued || statusText != prevStatus) && !activeApprovalBots.contains(bot.id) {
                    botLastStatus[bot.id] = statusText
                    let started = botStartedAt[bot.id] ?? Date().timeIntervalSince1970
                    let steps = botSteps[bot.id] ?? 0
                    let state = PebbleActivityAttributes.ContentState(
                        phase: "running",
                        statusText: statusText,
                        stepCount: steps,
                        startedAt: started,
                        summary: nil,
                        takeoverReason: nil,
                        activeTaskCount: (botTaskCounts[bot.id] ?? 0) > 0 ? botTaskCounts[bot.id] : nil,
                        queuedCount: queued > 0 ? queued : nil,
                        recentTools: recentToolsPayload(for: bot.id)
                    )
                    Task {
                        await existing.update(.init(state: state, staleDate: nil))
                    }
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
            botStartedAt[bot.id] = startedAt
            let initialSteps = bot.liveTurn?.toolCount ?? bot.liveTurn?.steps?.count ?? 0
            botSteps[bot.id] = initialSteps
            botQueuedCounts[bot.id] = queued
            let initialStatus: String = {
                if bot.isCompacting { return L.t("ctxCompactingStatus") }
                if let tool = bot.liveTurn?.lastTool, !tool.isEmpty {
                    return L.t("callingTool", ["tool": tool])
                }
                return L.t("thinking")
            }()
            botLastStatus[bot.id] = initialStatus
            let seededTools = seedRecentTools(from: bot.liveTurn)
            if !seededTools.isEmpty {
                botRecentTools[bot.id] = seededTools
            } else {
                botRecentTools.removeValue(forKey: bot.id)
            }

            let idx = bots.firstIndex(where: { $0.id == bot.id }) ?? -1
            let resolvedHex = botColorHex(bot.id, idx, custom: bot.color)
            let attrs = PebbleActivityAttributes(
                kind: "bot",
                botId: bot.id,
                botName: bot.displayName,
                botAvatar: bot.avatar,
                botColor: resolvedHex,
                target: nil
            )
            let state = PebbleActivityAttributes.ContentState(
                phase: "running",
                statusText: initialStatus,
                stepCount: initialSteps,
                startedAt: startedAt,
                summary: nil,
                takeoverReason: nil,
                activeTaskCount: (botTaskCounts[bot.id] ?? 0) > 0 ? botTaskCounts[bot.id] : nil,
                queuedCount: queued > 0 ? queued : nil,
                recentTools: recentToolsPayload(for: bot.id)
            )
            if let act = try? Activity.request(
                attributes: attrs,
                content: .init(state: state, staleDate: nil),
                pushType: .token
            ) {
                botActivities[bot.id] = act
                observeActivityToken(act, key: "bot:\(bot.id)")
            }
        } else if let act = botActivities.removeValue(forKey: bot.id) {
            let started = botStartedAt.removeValue(forKey: bot.id) ?? Date().timeIntervalSince1970
            let steps = botSteps.removeValue(forKey: bot.id) ?? 0
            botQueuedCounts.removeValue(forKey: bot.id)
            botLastStatus.removeValue(forKey: bot.id)
            botRecentTools.removeValue(forKey: bot.id)
            activeApprovalBots.remove(bot.id)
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
            tokenTasks.removeValue(forKey: "bot:\(bot.id)")?.cancel()
        }
    }

    func handleToolUse(botId: String, tool: String) {
        guard activitiesEnabled, let act = botActivities[botId] else { return }
        let steps = (botSteps[botId] ?? 0) + 1
        botSteps[botId] = steps
        let started = botStartedAt[botId] ?? Date().timeIntervalSince1970
        let status = tool.isEmpty
            ? L.t("thinking")
            : L.t("callingTool", ["tool": tool])
        botLastStatus[botId] = status
        if !tool.isEmpty {
            botRecentTools[botId] = appendRecentTool(tool, to: botRecentTools[botId] ?? [])
        }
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

    func handleTasks(botId: String, tasks: [BotTask]) {
        let count = tasks.filter(\.isActive).count
        botTaskCounts[botId] = count
        guard activitiesEnabled, let act = botActivities[botId] else { return }
        let started = botStartedAt[botId] ?? Date().timeIntervalSince1970
        let steps = botSteps[botId] ?? 0
        let queued = botQueuedCounts[botId] ?? 0
        let inApproval = activeApprovalBots.contains(botId)
        let currentStatus = inApproval
            ? L.t("approvalTitle")
            : (botLastStatus[botId]?.isEmpty == false ? botLastStatus[botId]! : L.t("thinking"))
        let state = PebbleActivityAttributes.ContentState(
            phase: inApproval ? "approval" : "running",
            statusText: currentStatus,
            stepCount: steps,
            startedAt: started,
            summary: inApproval ? act.content.state.summary : nil,
            takeoverReason: nil,
            activeTaskCount: count > 0 ? count : nil,
            queuedCount: queued > 0 ? queued : nil,
            recentTools: recentToolsPayload(for: botId)
        )
        Task {
            await act.update(.init(state: state, staleDate: nil))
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
        var latestByBot: [String: PendingApproval] = [:]
        for item in items where !item.botId.isEmpty {
            latestByBot[item.botId] = item
        }
        for (botId, item) in latestByBot {
            activeApprovalBots.insert(botId)
            guard let act = botActivities[botId] else { continue }
            let started = botStartedAt[botId] ?? Date().timeIntervalSince1970
            let steps = botSteps[botId] ?? 0
            let queued = botQueuedCounts[botId] ?? 0
            let taskCount = botTaskCounts[botId] ?? 0
            let label = item.toolName.isEmpty ? (item.title ?? "") : item.toolName
            let sum = (item.summary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let body: String? = {
                if !label.isEmpty && !sum.isEmpty { return "\(label): \(sum)" }
                if !label.isEmpty { return label }
                return sum.isEmpty ? nil : sum
            }()
            let state = PebbleActivityAttributes.ContentState(
                phase: "approval",
                statusText: L.t("approvalTitle"),
                stepCount: steps,
                startedAt: started,
                summary: body,
                takeoverReason: nil,
                activeTaskCount: taskCount > 0 ? taskCount : nil,
                queuedCount: queued > 0 ? queued : nil,
                recentTools: recentToolsPayload(for: botId)
            )
            Task { await act.update(.init(state: state, staleDate: nil)) }
        }
        for botId in activeApprovalBots where latestByBot[botId] == nil {
            activeApprovalBots.remove(botId)
            guard let act = botActivities[botId],
                  bots.first(where: { $0.id == botId })?.isBusy == true else { continue }
            let started = botStartedAt[botId] ?? Date().timeIntervalSince1970
            let steps = botSteps[botId] ?? 0
            let queued = botQueuedCounts[botId] ?? 0
            let taskCount = botTaskCounts[botId] ?? 0
            let resumedStatus = botLastStatus[botId]?.isEmpty == false ? botLastStatus[botId]! : L.t("thinking")
            let state = PebbleActivityAttributes.ContentState(
                phase: "running",
                statusText: resumedStatus,
                stepCount: steps,
                startedAt: started,
                summary: nil,
                takeoverReason: nil,
                activeTaskCount: taskCount > 0 ? taskCount : nil,
                queuedCount: queued > 0 ? queued : nil,
                recentTools: recentToolsPayload(for: botId)
            )
            Task { await act.update(.init(state: state, staleDate: nil)) }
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
    func handleTasks(botId: String, tasks: [BotTask]) {}
    func handleTakeovers(_ items: [TakeoverRequest]) {}
    func handleApprovals(_ items: [PendingApproval], bots: [BotStatus] = []) {}
}

#endif
