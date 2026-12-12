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
    @ObservationIgnored private var botNames: [String: String] = [:]
    @ObservationIgnored private var botTaskCounts: [String: Int] = [:]
    @ObservationIgnored private var botActiveMainTools: [String: String] = [:]
    @ObservationIgnored private var botActiveCloneTools: [String: String] = [:]
    @ObservationIgnored private var activeApprovalBots: Set<String> = []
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
            if let name = act.attributes.botName, !name.isEmpty, botNames[botId] == nil {
                botNames[botId] = name
            }
            if botStartedAt[botId] == nil {
                botStartedAt[botId] = act.content.state.startedAt
            }
            if botSteps[botId] == nil {
                botSteps[botId] = act.content.state.stepCount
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
        for b in bots {
            botBusy[b.id] = b.isBusy
            botNames[b.id] = b.displayName
        }
        botBusy = botBusy.filter { validIds.contains($0.key) }
        botNames = botNames.filter { validIds.contains($0.key) }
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
        botNames.removeAll()
        botTaskCounts.removeAll()
        botActiveMainTools.removeAll()
        botActiveCloneTools.removeAll()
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
            return L.lang == "en" ? "Approval required" : "等待批准" // i18n:allow-cjk
        }
        if botBusy[botId] == true {
            if let tool = botActiveMainTools[botId]?.trimmingCharacters(in: .whitespacesAndNewlines), !tool.isEmpty {
                return L.t("callingTool", ["tool": tool])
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
        activeTaskCount: Int?
    ) {
        guard activitiesEnabled else { return }
        if let botName, !botName.isEmpty {
            botNames[botId] = botName
        }
        let countParam = (activeTaskCount ?? 0) > 0 ? activeTaskCount : nil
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
                activeTaskCount: countParam
            )
            Task {
                await act.update(.init(state: state, staleDate: nil))
            }
            return
        }
        let now = Date().timeIntervalSince1970
        botStartedAt[botId] = now
        botSteps[botId] = 0
        let resolvedName = botNames[botId] ?? botId
        let attrs = PebbleActivityAttributes(
            kind: "bot",
            botId: botId,
            botName: resolvedName,
            target: nil
        )
        let state = PebbleActivityAttributes.ContentState(
            phase: phase,
            statusText: statusText,
            stepCount: 0,
            startedAt: now,
            summary: summary,
            takeoverReason: nil,
            activeTaskCount: countParam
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

    private func endBotActivity(botId: String) {
        guard let act = botActivities.removeValue(forKey: botId) else { return }
        let started = botStartedAt.removeValue(forKey: botId) ?? Date().timeIntervalSince1970
        let steps = botSteps.removeValue(forKey: botId) ?? 0
        botActiveMainTools.removeValue(forKey: botId)
        botActiveCloneTools.removeValue(forKey: botId)
        activeApprovalBots.remove(botId)
        let finalState = PebbleActivityAttributes.ContentState(
            phase: "completed",
            statusText: L.lang == "en" ? "Completed" : "已完成", // i18n:allow-cjk
            stepCount: steps,
            startedAt: started,
            summary: L.lang == "en" ? "Task finished" : "任务已完成", // i18n:allow-cjk
            takeoverReason: nil
        )
        Task {
            await act.end(
                .init(state: finalState, staleDate: nil),
                dismissalPolicy: .after(Date().addingTimeInterval(180))
            )
        }
        tokenTasks.removeValue(forKey: "bot:\(botId)")?.cancel()
    }

    func handleBotStatus(_ bot: BotStatus) {
        let wasBusy = botBusy[bot.id] == true
        botBusy[bot.id] = bot.isBusy
        botNames[bot.id] = bot.displayName
        if !bot.isBusy {
            botActiveMainTools.removeValue(forKey: bot.id)
        }
        guard activitiesEnabled else { return }
        let activeClones = botTaskCounts[bot.id] ?? 0
        if bot.isBusy {
            if wasBusy && botActivities[bot.id] != nil {
                return
            }
            startOrUpdateBotActivity(
                botId: bot.id,
                botName: bot.displayName,
                phase: activeApprovalBots.contains(bot.id) ? "approval" : "running",
                statusText: activeStatusText(for: bot.id),
                activeTaskCount: activeClones
            )
        } else if LiveActivityCloneTracker.shouldKeepBotActivityAlive(mainBusy: false, activeCloneCount: activeClones) {
            if !wasBusy && botActivities[bot.id] != nil {
                return
            }
            startOrUpdateBotActivity(
                botId: bot.id,
                botName: bot.displayName,
                phase: activeApprovalBots.contains(bot.id) ? "approval" : "running",
                statusText: activeStatusText(for: bot.id),
                activeTaskCount: activeClones
            )
        } else {
            endBotActivity(botId: bot.id)
        }
    }

    func handleToolUse(botId: String, tool: String) {
        let cleanTool = tool.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanTool.isEmpty {
            botActiveMainTools[botId] = cleanTool
        }
        guard activitiesEnabled, let act = botActivities[botId] else { return }
        let steps = (botSteps[botId] ?? 0) + 1
        botSteps[botId] = steps
        let started = botStartedAt[botId] ?? Date().timeIntervalSince1970
        let status = cleanTool.isEmpty
            ? (L.lang == "en" ? "Running tool" : "正在运行工具") // i18n:allow-cjk
            : L.t("callingTool", ["tool": cleanTool])
        let activeClones = botTaskCounts[botId] ?? 0
        let state = PebbleActivityAttributes.ContentState(
            phase: "running",
            statusText: status,
            stepCount: steps,
            startedAt: started,
            summary: nil,
            takeoverReason: nil,
            activeTaskCount: activeClones > 0 ? activeClones : nil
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

        if count > 0 {
            startOrUpdateBotActivity(
                botId: botId,
                botName: botName,
                phase: activeApprovalBots.contains(botId) ? "approval" : "running",
                statusText: activeStatusText(for: botId),
                activeTaskCount: count
            )
        } else if !LiveActivityCloneTracker.shouldKeepBotActivityAlive(mainBusy: mainBusy, activeCloneCount: 0) {
            endBotActivity(botId: botId)
        } else if botActivities[botId] != nil {
            startOrUpdateBotActivity(
                botId: botId,
                botName: botName,
                phase: activeApprovalBots.contains(botId) ? "approval" : "running",
                statusText: activeStatusText(for: botId),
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
                ? (L.lang == "en" ? "Manual action required" : "需要人工接管完成操作") // i18n:allow-cjk
                : item.reason!
            let state = PebbleActivityAttributes.ContentState(
                phase: "takeover",
                statusText: L.lang == "en" ? "Waiting for takeover" : "等待人工接管", // i18n:allow-cjk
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
                statusText: L.lang == "en" ? "Takeover resolved" : "接管已完成", // i18n:allow-cjk
                stepCount: 0,
                startedAt: Date().timeIntervalSince1970,
                summary: L.lang == "en" ? "Automation resumed" : "远程桌面已恢复自动执行", // i18n:allow-cjk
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
        for b in bots {
            botBusy[b.id] = b.isBusy
            botNames[b.id] = b.displayName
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
                statusText: L.lang == "en" ? "Approval required" : "等待批准", // i18n:allow-cjk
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
    func handleBotStatus(_ bot: BotStatus) {}
    func handleToolUse(botId: String, tool: String) {}
    func handleTaskToolUse(botId: String, taskId: String, tool: String) {}
    func handleTasks(botId: String, tasks: [BotTask], botName: String? = nil) {}
    func handleTakeovers(_ items: [TakeoverRequest]) {}
    func handleApprovals(_ items: [PendingApproval], bots: [BotStatus] = []) {}
}

#endif
