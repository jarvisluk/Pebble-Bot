import Foundation
import Observation

#if os(iOS)
import ActivityKit

@MainActor @Observable
final class LiveActivityManager {
    static let shared = LiveActivityManager()
    private(set) var activitiesEnabled: Bool = false

    @ObservationIgnored private var botActivity: Activity<PebbleActivityAttributes>?
    @ObservationIgnored private var botActivityStateTask: Task<Void, Never>?
    @ObservationIgnored private var enablementTask: Task<Void, Never>?
    @ObservationIgnored private var didInitialReconcile = false
    @ObservationIgnored private var lastAppliedBotState: LiveActivitySessionSnapshot?
    @ObservationIgnored private var lastFinishedBotSnapshot: LiveActivityBotSnapshot?
    @ObservationIgnored private var pendingBotSyncTask: Task<Void, Never>?
    @ObservationIgnored private var idleEndTask: Task<Void, Never>?
    @ObservationIgnored private var activityOpTask: Task<Void, Never>?
    @ObservationIgnored private var isStartingBotActivity = false

    @ObservationIgnored private var botStartedAt: [String: Double] = [:]
    @ObservationIgnored private var botSteps: [String: Int] = [:]
    @ObservationIgnored private var botBusy: [String: Bool] = [:]
    @ObservationIgnored private var botCompacting: [String: Bool] = [:]
    @ObservationIgnored private var botNames: [String: String] = [:]
    @ObservationIgnored private var botAvatars: [String: String] = [:]
    @ObservationIgnored private var botColors: [String: String] = [:]
    @ObservationIgnored private var botTaskCounts: [String: Int] = [:]
    @ObservationIgnored private var botActiveTasks: [String: [BotTask]] = [:]
    @ObservationIgnored private var botActiveMainTools: [String: String] = [:]
    @ObservationIgnored private var botActiveCloneTools: [String: String] = [:]
    @ObservationIgnored private var botTaskTools: [String: [String: String]] = [:]
    @ObservationIgnored private var botQueuedCounts: [String: Int] = [:]
    @ObservationIgnored private var botLastStatus: [String: String] = [:]
    @ObservationIgnored private var botRecentTools: [String: [String]] = [:]
    @ObservationIgnored private var activeApprovalBots: Set<String> = []
    @ObservationIgnored private var mainApprovalBots: Set<String> = []
    @ObservationIgnored private var approvalSummaries: [String: String] = [:]
    @ObservationIgnored private var taskApprovalSummaries: [String: [String: String]] = [:]
    @ObservationIgnored private var hasSyncedApprovals = false
    @ObservationIgnored private var desktopActivities: [String: Activity<PebbleActivityAttributes>] = [:]
    @ObservationIgnored private var latestActiveTakeoverTargets: Set<String> = []
    @ObservationIgnored private var tokenTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored private var startTokenTask: Task<Void, Never>?
    @ObservationIgnored private var activityUpdatesTask: Task<Void, Never>?

    private static let maxRecentTools = 5

    private init() {
        refreshActivitiesEnabledAsync()
        reconcileExistingActivitiesAsync()
    }

    private func refreshActivitiesEnabledAsync() {
        guard enablementTask == nil else { return }
        enablementTask = Task.detached(priority: .utility) { [weak self] in
            let info = ActivityAuthorizationInfo()
            let initial = info.areActivitiesEnabled
            await MainActor.run { [weak self] in
                self?.activitiesEnabled = initial
            }
            for await enabled in info.activityEnablementUpdates {
                await MainActor.run { [weak self] in
                    self?.activitiesEnabled = enabled
                }
            }
        }
    }

    private func reconcileExistingActivitiesAsync() {
        Task.detached(priority: .utility) { [weak self] in
            let acts = Activity<PebbleActivityAttributes>.activities
            await MainActor.run { [weak self] in
                guard let self else { return }
                self.didInitialReconcile = true
                for act in acts {
                    self.adoptActivity(act)
                }
            }
        }
    }

    private func enqueueActivityOp(_ work: @escaping @Sendable () async -> Void) {
        let prev = activityOpTask
        activityOpTask = Task {
            await prev?.value
            await work()
        }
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
        botQueuedCounts[bot.id] = max(0, bot.queued ?? 0)
    }

    private func appendRecentToolInPlace(_ tool: String, to list: inout [String]) {
        let trimmed = tool.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        let compact = trimmed.count > 32 ? String(trimmed.prefix(31)) + "…" : trimmed
        if list.last == compact { return }
        list.append(compact)
        if list.count > Self.maxRecentTools {
            list.removeFirst(list.count - Self.maxRecentTools)
        }
    }

    private func appendRecentTool(_ tool: String, to list: [String]) -> [String] {
        var next = list
        appendRecentToolInPlace(tool, to: &next)
        return next
    }

    private func seedRecentTools(from liveTurn: LiveTurn?) -> [String] {
        var list: [String] = []
        list.reserveCapacity(Self.maxRecentTools + 1)
        if let steps = liveTurn?.sortedSteps {
            for step in steps {
                if let tool = step.tool, !tool.isEmpty {
                    appendRecentToolInPlace(tool, to: &list)
                }
            }
        }
        if let last = liveTurn?.lastTool, !last.isEmpty {
            appendRecentToolInPlace(last, to: &list)
        }
        return list
    }

    func startObservingTokens() {
        refreshActivitiesEnabledAsync()
        reconcileExistingActivitiesAsync()
        if startTokenTask == nil, #available(iOS 17.2, *) {
            startTokenTask = Task {
                for await tokenData in Activity<PebbleActivityAttributes>.pushToStartTokenUpdates {
                    let hex = PebbleHex.encode(tokenData)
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

    private func isReusable(_ act: Activity<PebbleActivityAttributes>) -> Bool {
        act.activityState == .active || act.activityState == .stale
    }

    private func clearBotActivityReference(notifyServer: Bool) {
        botActivity = nil
        lastAppliedBotState = nil
        botActivityStateTask?.cancel()
        botActivityStateTask = nil
        idleEndTask?.cancel()
        idleEndTask = nil
        tokenTasks.removeValue(forKey: LiveActivityStatePlanner.unifiedActivityKey)?.cancel()
        if notifyServer {
            Task { await PushManager.shared.reportActivityToken(activityKey: LiveActivityStatePlanner.unifiedActivityKey, token: "") }
        }
    }

    private func currentLiveBotActivity() -> Activity<PebbleActivityAttributes>? {
        if let existing = botActivity {
            if isReusable(existing) { return existing }
            clearBotActivityReference(notifyServer: true)
        }
        return nil
    }

    private func dismissLingeringEndedBotActivities(keeping keepId: String?) {
        enqueueActivityOp {
            for act in Activity<PebbleActivityAttributes>.activities where act.attributes.kind == "bot" {
                if let keepId, act.id == keepId { continue }
                if act.activityState == .ended || !(act.activityState == .active || act.activityState == .stale) {
                    await act.end(nil, dismissalPolicy: .immediate)
                }
            }
        }
    }

    private func observeBotActivityState(_ act: Activity<PebbleActivityAttributes>) {
        botActivityStateTask?.cancel()
        let trackedId = act.id
        botActivityStateTask = Task { [weak self] in
            for await state in act.activityStateUpdates {
                guard let self else { return }
                if state == .dismissed || state == .ended {
                    if self.botActivity?.id == trackedId {
                        self.clearBotActivityReference(notifyServer: true)
                    }
                    return
                }
            }
        }
    }

    private func adoptActivity(_ act: Activity<PebbleActivityAttributes>) {
        if act.attributes.kind == "bot" {
            if !isReusable(act) {
                if act.activityState == .ended {
                    enqueueActivityOp { await act.end(nil, dismissalPolicy: .immediate) }
                }
                return
            }
            if let existing = botActivity, isReusable(existing) {
                if existing.id == act.id { return }
                enqueueActivityOp { await act.end(nil, dismissalPolicy: .immediate) }
                return
            }
            botActivity = act
            if let botId = act.content.state.botId ?? act.attributes.botId, !botId.isEmpty {
                if let name = act.content.state.botName ?? act.attributes.botName, !name.isEmpty, botNames[botId] == nil {
                    botNames[botId] = name
                }
                if let avatar = act.content.state.botAvatar ?? act.attributes.botAvatar, !avatar.isEmpty, botAvatars[botId] == nil {
                    botAvatars[botId] = avatar
                }
                if let color = act.content.state.botColor ?? act.attributes.botColor, !color.isEmpty, botColors[botId] == nil {
                    botColors[botId] = color
                }
                if botStartedAt[botId] == nil { botStartedAt[botId] = act.content.state.startedAt }
                if botSteps[botId] == nil { botSteps[botId] = act.content.state.stepCount }
                if botLastStatus[botId] == nil { botLastStatus[botId] = act.content.state.statusText }
            }
            observeActivityToken(act, key: LiveActivityStatePlanner.unifiedActivityKey)
            observeBotActivityState(act)
            return
        }
        if act.attributes.kind == "desktop" {
            if !isReusable(act) {
                if act.activityState == .ended {
                    enqueueActivityOp { await act.end(nil, dismissalPolicy: .immediate) }
                }
                return
            }
            let target = LiveActivityTakeoverPlanner.normalizedTarget(act.attributes.target)
            if let existing = desktopActivities[target], existing.id != act.id {
                if isReusable(existing) {
                    enqueueActivityOp { await act.end(nil, dismissalPolicy: .immediate) }
                    return
                }
            }
            desktopActivities[target] = act
            observeActivityToken(act, key: "desktop:\(target)")
        }
    }

    func syncBots(_ bots: [BotStatus], deferIdleEnd: Bool = false) {
        if !didInitialReconcile { reconcileExistingActivitiesAsync() }
        let validIds = Set(bots.map(\.id))
        var busyBotIds = Set<String>()
        busyBotIds.reserveCapacity(bots.count)
        let now = Date().timeIntervalSince1970
        for (idx, b) in bots.enumerated() {
            recordBotMetadata(b, index: idx)
            if let serverTaskCount = b.activeTaskCount {
                let knownActiveCount = LiveActivityCloneTracker.activeCloneCount(in: botActiveTasks[b.id] ?? [])
                botTaskCounts[b.id] = max(knownActiveCount, max(0, serverTaskCount))
                if serverTaskCount > 0 && botStartedAt[b.id] == nil {
                    botStartedAt[b.id] = now
                }
            }
            if b.isBusy {
                busyBotIds.insert(b.id)
                if botStartedAt[b.id] == nil {
                    if let ms = b.liveTurn?.startedAt, ms > 0 {
                        botStartedAt[b.id] = Double(ms) / 1000.0
                    } else {
                        botStartedAt[b.id] = now
                    }
                }
                let liveStepCount = b.liveTurn?.toolCount ?? b.liveTurn?.steps?.count ?? 0
                botSteps[b.id] = max(botSteps[b.id] ?? 0, liveStepCount)
                if let liveTool = b.liveTurn?.lastTool?.trimmingCharacters(in: .whitespacesAndNewlines), !liveTool.isEmpty {
                    if botActiveMainTools[b.id] != liveTool || botLastStatus[b.id] == nil {
                        botActiveMainTools[b.id] = liveTool
                        botLastStatus[b.id] = L.t("callingTool", ["tool": liveTool])
                    }
                }
                let seeded = seedRecentTools(from: b.liveTurn)
                if !seeded.isEmpty {
                    var merged = botRecentTools[b.id] ?? []
                    merged.reserveCapacity(Self.maxRecentTools + 1)
                    for t in seeded { appendRecentToolInPlace(t, to: &merged) }
                    botRecentTools[b.id] = merged
                }
            }
        }
        botBusy = botBusy.filter { validIds.contains($0.key) }
        botCompacting = botCompacting.filter { validIds.contains($0.key) }
        botNames = botNames.filter { validIds.contains($0.key) }
        botAvatars = botAvatars.filter { validIds.contains($0.key) }
        botColors = botColors.filter { validIds.contains($0.key) }
        botTaskCounts = botTaskCounts.filter { validIds.contains($0.key) }
        botActiveTasks = botActiveTasks.filter { validIds.contains($0.key) }
        botActiveMainTools = botActiveMainTools.filter { validIds.contains($0.key) && busyBotIds.contains($0.key) }
        botActiveCloneTools = botActiveCloneTools.filter { validIds.contains($0.key) }
        botTaskTools = botTaskTools.filter { validIds.contains($0.key) }
        botQueuedCounts = botQueuedCounts.filter { validIds.contains($0.key) }
        activeApprovalBots = activeApprovalBots.filter { validIds.contains($0) }
        mainApprovalBots = mainApprovalBots.filter { validIds.contains($0) }
        approvalSummaries = approvalSummaries.filter { validIds.contains($0.key) }
        taskApprovalSummaries = taskApprovalSummaries.filter { validIds.contains($0.key) }

        let inactiveIds = Set(botStartedAt.keys).filter { botId in !validIds.contains(botId) || !isBotActive(botId) }
        for botId in inactiveIds { clearPerBotRunState(botId) }

        guard activitiesEnabled else { return }
        syncCurrentActivityTokens()
        if !collectActiveBotSnapshots().isEmpty {
            scheduleBotSync(immediate: true)
            return
        }
        if deferIdleEnd { return }
        if idleEndTask != nil && lastAppliedBotState?.phase == "completed" { return }
        if let act = currentLiveBotActivity() {
            clearBotActivityReference(notifyServer: true)
            enqueueActivityOp { await act.end(nil, dismissalPolicy: .immediate) }
        }
    }

    func endAll() {
        pendingBotSyncTask?.cancel()
        pendingBotSyncTask = nil
        idleEndTask?.cancel()
        idleEndTask = nil
        botActivityStateTask?.cancel()
        botActivityStateTask = nil
        for (_, task) in tokenTasks { task.cancel() }
        tokenTasks.removeAll()
        var toEnd: [String: Activity<PebbleActivityAttributes>] = [:]
        if let act = botActivity { toEnd[act.id] = act }
        for act in desktopActivities.values { toEnd[act.id] = act }
        for act in Activity<PebbleActivityAttributes>.activities { toEnd[act.id] = act }
        botActivity = nil
        lastAppliedBotState = nil
        lastFinishedBotSnapshot = nil
        botStartedAt.removeAll()
        botSteps.removeAll()
        botBusy.removeAll()
        botCompacting.removeAll()
        botNames.removeAll()
        botAvatars.removeAll()
        botColors.removeAll()
        botTaskCounts.removeAll()
        botActiveTasks.removeAll()
        botActiveMainTools.removeAll()
        botActiveCloneTools.removeAll()
        botTaskTools.removeAll()
        botQueuedCounts.removeAll()
        botLastStatus.removeAll()
        botRecentTools.removeAll()
        activeApprovalBots.removeAll()
        mainApprovalBots.removeAll()
        approvalSummaries.removeAll()
        taskApprovalSummaries.removeAll()
        hasSyncedApprovals = false
        desktopActivities.removeAll()
        latestActiveTakeoverTargets.removeAll()
        for act in toEnd.values {
            enqueueActivityOp { await act.end(nil, dismissalPolicy: .immediate) }
        }
        Task { await PushManager.shared.reportActivityToken(activityKey: LiveActivityStatePlanner.unifiedActivityKey, token: "") }
    }

    private func clearPerBotRunState(_ botId: String) {
        botStartedAt.removeValue(forKey: botId)
        botSteps.removeValue(forKey: botId)
        botActiveTasks.removeValue(forKey: botId)
        botActiveMainTools.removeValue(forKey: botId)
        botActiveCloneTools.removeValue(forKey: botId)
        botTaskTools.removeValue(forKey: botId)
        botLastStatus.removeValue(forKey: botId)
        botRecentTools.removeValue(forKey: botId)
        botCompacting.removeValue(forKey: botId)
        activeApprovalBots.remove(botId)
        mainApprovalBots.remove(botId)
        approvalSummaries.removeValue(forKey: botId)
        taskApprovalSummaries.removeValue(forKey: botId)
    }

    private func isBotActive(_ botId: String) -> Bool {
        LiveActivityCloneTracker.shouldKeepBotActivityAlive(
            mainBusy: botBusy[botId] == true,
            activeCloneCount: botTaskCounts[botId] ?? 0
        ) || activeApprovalBots.contains(botId)
    }

    private func cloneStatusText(for botId: String, count: Int) -> String {
        if let tool = botActiveCloneTools[botId]?.trimmingCharacters(in: .whitespacesAndNewlines), !tool.isEmpty {
            return L.t("callingTool", ["tool": tool])
        }
        if count == 1 { return L.t("subBotsWorkingOne") }
        return L.t("subBotsWorkingCount", ["n": max(count, 1)])
    }

    private func activeStatusText(for botId: String, hasBlockedSubBot: Bool) -> String {
        if mainApprovalBots.contains(botId) { return L.t("approvalTitle") }
        if botBusy[botId] == true {
            if botCompacting[botId] == true { return L.t("ctxCompactingStatus") }
            if let tool = botActiveMainTools[botId]?.trimmingCharacters(in: .whitespacesAndNewlines), !tool.isEmpty {
                return L.t("callingTool", ["tool": tool])
            }
            if let last = botLastStatus[botId], !last.isEmpty { return last }
            return L.t("thinking")
        }
        if hasBlockedSubBot { return "Waiting for sub-bot confirmation" }
        let count = botTaskCounts[botId] ?? 0
        if count > 0 { return cloneStatusText(for: botId, count: count) }
        if activeApprovalBots.contains(botId) { return L.t("approvalTitle") }
        return L.t("thinking")
    }

    private func buildBotSnapshot(for botId: String) -> LiveActivityBotSnapshot {
        let now = Date().timeIntervalSince1970
        let parentHex = botColors[botId] ?? botColorHex(botId)
        let subSnap = LiveActivityCloneTracker.buildSubBotSnapshots(
            tasks: botActiveTasks[botId] ?? [],
            liveToolsByTaskId: botTaskTools[botId] ?? [:],
            taskApprovalSummaries: taskApprovalSummaries[botId] ?? [:],
            authoritativeApprovals: hasSyncedApprovals,
            parentBotColor: parentHex
        )
        let hasMainApproval = mainApprovalBots.contains(botId)
        let hasAnyApproval = activeApprovalBots.contains(botId) || subSnap.blockedCount > 0
        let status = activeStatusText(for: botId, hasBlockedSubBot: subSnap.blockedCount > 0)
        if !hasAnyApproval { botLastStatus[botId] = status }
        let resolvedActiveTasks = max(botTaskCounts[botId] ?? 0, subSnap.totalActive)
        return LiveActivityBotSnapshot(
            botId: botId,
            botName: botNames[botId] ?? botId,
            botAvatar: botAvatars[botId],
            botColor: parentHex,
            phase: hasAnyApproval ? "approval" : "running",
            statusText: status,
            startedAt: botStartedAt[botId] ?? now,
            stepCount: botSteps[botId] ?? 0,
            activeTaskCount: resolvedActiveTasks,
            queuedCount: botQueuedCounts[botId] ?? 0,
            summary: hasMainApproval ? approvalSummaries[botId] : (subSnap.displayed.isEmpty && hasAnyApproval ? approvalSummaries[botId] : nil),
            recentTools: botRecentTools[botId] ?? [],
            subBots: subSnap.displayed,
            blockedSubBotCount: subSnap.blockedCount
        )
    }

    private func collectActiveBotSnapshots() -> [LiveActivityBotSnapshot] {
        var ids = Set<String>()
        for (id, busy) in botBusy where busy { ids.insert(id) }
        for (id, count) in botTaskCounts where count > 0 { ids.insert(id) }
        for id in activeApprovalBots { ids.insert(id) }
        return ids.map { buildBotSnapshot(for: $0) }
    }

    private func makeContentState(from snapshot: LiveActivitySessionSnapshot) -> PebbleActivityAttributes.ContentState {
        let botItems: [PebbleActivityAttributes.BotItem]? = snapshot.bots.isEmpty ? nil : snapshot.bots.map { b in
            PebbleActivityAttributes.BotItem(
                botId: b.botId,
                botName: b.botName,
                botAvatar: b.botAvatar,
                botColor: b.botColor,
                phase: b.phase,
                statusText: b.statusText,
                startedAt: b.startedAt,
                summary: b.summary,
                recentTools: b.recentTools.isEmpty ? nil : b.recentTools,
                activeSubBotCount: b.activeTaskCount > 0 ? b.activeTaskCount : nil,
                blockedSubBotCount: b.blockedSubBotCount > 0 ? b.blockedSubBotCount : nil
            )
        }
        let subItems: [PebbleActivityAttributes.SubBotItem]? = snapshot.subBots?.map { s in
            PebbleActivityAttributes.SubBotItem(
                taskId: s.taskId,
                label: s.label,
                avatar: s.avatar,
                color: s.color,
                phase: s.phase,
                statusText: s.statusText
            )
        }
        return PebbleActivityAttributes.ContentState(
            phase: snapshot.phase,
            statusText: snapshot.statusText,
            stepCount: snapshot.stepCount,
            startedAt: snapshot.startedAt,
            summary: snapshot.summary,
            takeoverReason: nil,
            activeTaskCount: snapshot.activeTaskCount,
            queuedCount: snapshot.queuedCount,
            recentTools: snapshot.recentTools,
            botId: snapshot.botId,
            botName: snapshot.botName,
            botAvatar: snapshot.botAvatar,
            botColor: snapshot.botColor,
            bots: botItems,
            totalActiveBots: snapshot.totalActiveBots > 0 ? snapshot.totalActiveBots : nil,
            subBots: subItems,
            overflowSubBotCount: snapshot.overflowSubBotCount,
            blockedSubBotCount: snapshot.blockedSubBotCount
        )
    }

    private func scheduleBotSync(immediate: Bool, finishedSummary: String? = nil) {
        guard activitiesEnabled else { return }
        pendingBotSyncTask?.cancel()
        pendingBotSyncTask = nil
        if immediate {
            applyBotActivitySync(finishedSummary: finishedSummary)
            return
        }
        pendingBotSyncTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: LiveActivityStatePlanner.updateCoalesceNanoseconds)
            guard !Task.isCancelled, let self else { return }
            self.pendingBotSyncTask = nil
            self.applyBotActivitySync(finishedSummary: finishedSummary)
        }
    }

    private nonisolated static func requestActivityOffMain(attributes: PebbleActivityAttributes, state: PebbleActivityAttributes.ContentState) -> Activity<PebbleActivityAttributes>? {
        let content = ActivityContent(state: state, staleDate: nil)
        if let act = try? Activity.request(attributes: attributes, content: content, pushType: .token) { return act }
        return try? Activity.request(attributes: attributes, content: content, pushType: nil)
    }

    private func applyBotActivitySync(finishedSummary: String? = nil) {
        guard activitiesEnabled else { return }
        let now = Date().timeIntervalSince1970
        let activeSnapshots = collectActiveBotSnapshots()
        if let aggregated = LiveActivityStatePlanner.aggregateActive(activeSnapshots, now: now) {
            idleEndTask?.cancel()
            idleEndTask = nil
            let existing = currentLiveBotActivity()
            let decision = LiveActivityStatePlanner.planActiveUpdate(hasReusableActivity: existing != nil, next: aggregated, lastApplied: lastAppliedBotState)
            switch decision {
            case .noop:
                return
            case .reuseExisting:
                guard let act = existing else { return }
                dismissLingeringEndedBotActivities(keeping: act.id)
                lastAppliedBotState = aggregated
                let state = makeContentState(from: aggregated)
                enqueueActivityOp { await act.update(.init(state: state, staleDate: nil)) }
            case .startNew:
                guard !isStartingBotActivity else { return }
                isStartingBotActivity = true
                dismissLingeringEndedBotActivities(keeping: nil)
                let attrs = PebbleActivityAttributes(kind: "bot", botId: aggregated.botId, botName: aggregated.botName, botAvatar: aggregated.botAvatar, botColor: aggregated.botColor, target: nil)
                let state = makeContentState(from: aggregated)
                Task.detached(priority: .utility) { [weak self] in
                    let act = Self.requestActivityOffMain(attributes: attrs, state: state)
                    await MainActor.run { [weak self] in
                        guard let self else { return }
                        self.isStartingBotActivity = false
                        guard let act else { return }
                        if let existing = self.botActivity, self.isReusable(existing), existing.id != act.id {
                            self.enqueueActivityOp { await act.end(nil, dismissalPolicy: .immediate) }
                            return
                        }
                        self.botActivity = act
                        self.lastAppliedBotState = aggregated
                        self.observeActivityToken(act, key: LiveActivityStatePlanner.unifiedActivityKey)
                        self.observeBotActivityState(act)
                        // Re-sync in case newer state arrived while Activity.request ran off-main.
                        self.scheduleBotSync(immediate: false)
                    }
                }
            }
            return
        }
        guard let act = currentLiveBotActivity() else { return }
        if lastAppliedBotState?.phase == "completed" && idleEndTask != nil { return }
        let finishedBot = lastFinishedBotSnapshot ?? LiveActivityBotSnapshot(
            botId: act.content.state.botId ?? act.attributes.botId ?? "bot",
            botName: act.content.state.botName ?? act.attributes.botName ?? "Pebble",
            botAvatar: act.content.state.botAvatar ?? act.attributes.botAvatar,
            botColor: act.content.state.botColor ?? act.attributes.botColor,
            phase: "completed",
            statusText: L.t("taskStatus_completed"),
            startedAt: act.content.state.startedAt,
            stepCount: act.content.state.stepCount,
            activeTaskCount: 0,
            queuedCount: 0,
            summary: nil,
            recentTools: []
        )
        let completed = LiveActivityStatePlanner.completedSnapshot(lastBot: finishedBot, completedStatusText: L.t("taskStatus_completed"), latestSummary: finishedSummary)
        lastAppliedBotState = completed
        let finalState = makeContentState(from: completed)
        enqueueActivityOp { await act.update(.init(state: finalState, staleDate: nil)) }
        scheduleIdleEnd(for: act, finalState: finalState)
    }

    private func scheduleIdleEnd(for act: Activity<PebbleActivityAttributes>, finalState: PebbleActivityAttributes.ContentState) {
        idleEndTask?.cancel()
        let trackedId = act.id
        let delayNs = UInt64(LiveActivityStatePlanner.idleDismissDelaySeconds * 1_000_000_000)
        idleEndTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: delayNs)
            guard !Task.isCancelled, let self else { return }
            self.idleEndTask = nil
            guard self.collectActiveBotSnapshots().isEmpty else { return }
            guard self.botActivity?.id == trackedId else { return }
            self.clearBotActivityReference(notifyServer: true)
            self.enqueueActivityOp { await act.end(.init(state: finalState, staleDate: nil), dismissalPolicy: .immediate) }
        }
    }

    func handleBotStatus(_ bot: BotStatus, bots: [BotStatus] = [], latestSummary: String? = nil) {
        let wasBusy = botBusy[bot.id] == true
        let idx = bots.firstIndex(where: { $0.id == bot.id }) ?? -1
        recordBotMetadata(bot, index: idx)
        if !bot.isBusy { botActiveMainTools.removeValue(forKey: bot.id) }
        guard activitiesEnabled else { return }
        let activeClones = botTaskCounts[bot.id] ?? 0
        if bot.isBusy {
            if !wasBusy {
                let now = Date().timeIntervalSince1970
                let startedAt: Double = {
                    if let ms = bot.liveTurn?.startedAt, ms > 0 { return Double(ms) / 1000.0 }
                    return now
                }()
                if botStartedAt[bot.id] == nil { botStartedAt[bot.id] = startedAt }
                if botSteps[bot.id] == nil { botSteps[bot.id] = bot.liveTurn?.toolCount ?? bot.liveTurn?.steps?.count ?? 0 }
                let seededTools = seedRecentTools(from: bot.liveTurn)
                if !seededTools.isEmpty {
                    botRecentTools[bot.id] = seededTools
                } else {
                    botRecentTools.removeValue(forKey: bot.id)
                }
                botLastStatus.removeValue(forKey: bot.id)
            }
            let liveStepCount = bot.liveTurn?.toolCount ?? bot.liveTurn?.steps?.count ?? 0
            botSteps[bot.id] = max(botSteps[bot.id] ?? 0, liveStepCount)
            if let liveTool = bot.liveTurn?.lastTool?.trimmingCharacters(in: .whitespacesAndNewlines), !liveTool.isEmpty {
                if botActiveMainTools[bot.id] != liveTool || botLastStatus[bot.id] == nil {
                    botActiveMainTools[bot.id] = liveTool
                    botLastStatus[bot.id] = L.t("callingTool", ["tool": liveTool])
                }
                var recent = botRecentTools[bot.id] ?? []
                appendRecentToolInPlace(liveTool, to: &recent)
                botRecentTools[bot.id] = recent
            }
            scheduleBotSync(immediate: !wasBusy)
        } else if LiveActivityCloneTracker.shouldKeepBotActivityAlive(mainBusy: false, activeCloneCount: activeClones) {
            scheduleBotSync(immediate: wasBusy)
        } else {
            if wasBusy || botStartedAt[bot.id] != nil {
                lastFinishedBotSnapshot = buildBotSnapshot(for: bot.id)
            }
            clearPerBotRunState(bot.id)
            scheduleBotSync(immediate: true, finishedSummary: latestSummary)
        }
    }

    func handleToolUse(botId: String, tool: String) {
        let cleanTool = tool.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanTool.isEmpty {
            botActiveMainTools[botId] = cleanTool
            botRecentTools[botId] = appendRecentTool(cleanTool, to: botRecentTools[botId] ?? [])
        }
        guard activitiesEnabled, isBotActive(botId) else { return }
        botSteps[botId] = (botSteps[botId] ?? 0) + 1
        let status = cleanTool.isEmpty ? L.t("thinking") : L.t("callingTool", ["tool": cleanTool])
        botLastStatus[botId] = status
        scheduleBotSync(immediate: false)
    }

    func handleTaskToolUse(botId: String, taskId: String, tool: String) {
        guard !botId.isEmpty else { return }
        if !taskId.isEmpty {
            guard let activeList = botActiveTasks[botId], activeList.contains(where: { $0.id == taskId }) else {
                return
            }
        }
        let activeClones = botTaskCounts[botId] ?? 0
        guard activeClones > 0 else { return }
        let cleanTool = tool.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanTool.isEmpty {
            botActiveCloneTools[botId] = cleanTool
            if !taskId.isEmpty {
                var byTask = botTaskTools[botId] ?? [:]
                byTask[taskId] = cleanTool
                botTaskTools[botId] = byTask
            }
            botRecentTools[botId] = appendRecentTool(cleanTool, to: botRecentTools[botId] ?? [])
        }
        guard activitiesEnabled else { return }
        botSteps[botId] = (botSteps[botId] ?? 0) + 1
        scheduleBotSync(immediate: false)
    }

    func handleTasks(botId: String, tasks: [BotTask], botName: String? = nil, finishedSummary: String? = nil) {
        if let botName, !botName.isEmpty { botNames[botId] = botName }
        let prevCount = botTaskCounts[botId] ?? 0
        let activeList = tasks.filter(LiveActivityCloneTracker.isActiveClone)
        let count = activeList.count
        botTaskCounts[botId] = count
        if activeList.isEmpty {
            botActiveTasks.removeValue(forKey: botId)
            botActiveCloneTools.removeValue(forKey: botId)
            botTaskTools.removeValue(forKey: botId)
        } else {
            botActiveTasks[botId] = activeList
            let activeTaskIds = Set(activeList.map(\.id))
            if var byTask = botTaskTools[botId] {
                byTask = byTask.filter { activeTaskIds.contains($0.key) }
                botTaskTools[botId] = byTask.isEmpty ? nil : byTask
            }
        }
        guard activitiesEnabled else { return }
        let mainBusy = botBusy[botId] == true
        if count > 0 {
            if botStartedAt[botId] == nil { botStartedAt[botId] = Date().timeIntervalSince1970 }
            scheduleBotSync(immediate: prevCount == 0)
        } else if !LiveActivityCloneTracker.shouldKeepBotActivityAlive(mainBusy: mainBusy, activeCloneCount: 0) {
            if prevCount > 0 || botStartedAt[botId] != nil {
                lastFinishedBotSnapshot = buildBotSnapshot(for: botId)
            }
            clearPerBotRunState(botId)
            if prevCount > 0 { scheduleBotSync(immediate: true, finishedSummary: finishedSummary) }
        } else if prevCount > 0 {
            scheduleBotSync(immediate: false)
        }
    }

    func handleTakeovers(_ items: [TakeoverRequest], bots: [BotStatus] = [], tasksByBot: [String: [BotTask]] = [:]) {
        for (idx, b) in bots.enumerated() { recordBotMetadata(b, index: idx) }
        var activeTargets = Set<String>()
        activeTargets.reserveCapacity(items.count)
        for item in items {
            activeTargets.insert(LiveActivityTakeoverPlanner.normalizedTarget(item.target))
        }
        latestActiveTakeoverTargets = activeTargets

        // Always immediately dismiss tracked or orphaned desktop Live Activities that are no longer active,
        // even before activitiesEnabled finishes initializing or when activities were started via push-to-start.
        var endedActivityIds = Set<String>()
        for (target, act) in desktopActivities where !activeTargets.contains(target) {
            desktopActivities.removeValue(forKey: target)
            tokenTasks.removeValue(forKey: "desktop:\(target)")?.cancel()
            endedActivityIds.insert(act.id)
            enqueueActivityOp { await act.end(nil, dismissalPolicy: .immediate) }
            Task { await PushManager.shared.reportActivityToken(activityKey: "desktop:\(target)", token: "") }
        }
        for act in Activity<PebbleActivityAttributes>.activities where act.attributes.kind == "desktop" {
            guard !endedActivityIds.contains(act.id) else { continue }
            let actTarget = LiveActivityTakeoverPlanner.normalizedTarget(act.attributes.target)
            if activeTargets.isEmpty || !activeTargets.contains(actTarget) {
                if desktopActivities[actTarget]?.id == act.id {
                    desktopActivities.removeValue(forKey: actTarget)
                }
                tokenTasks.removeValue(forKey: "desktop:\(actTarget)")?.cancel()
                endedActivityIds.insert(act.id)
                enqueueActivityOp { await act.end(nil, dismissalPolicy: .immediate) }
                Task { await PushManager.shared.reportActivityToken(activityKey: "desktop:\(actTarget)", token: "") }
            } else if desktopActivities[actTarget] == nil && isReusable(act) {
                desktopActivities[actTarget] = act
                observeActivityToken(act, key: "desktop:\(actTarget)")
            }
        }

        guard activitiesEnabled else { return }

        let now = Date().timeIntervalSince1970
        for item in items {
            let cleanBotId = (item.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            var resolvedName: String? = item.botName
            var resolvedAvatar: String? = nil
            var resolvedColor: String? = nil
            if !cleanBotId.isEmpty {
                let cached = PebbleNotificationBotCache.profile(for: cleanBotId)
                resolvedName = botNames[cleanBotId] ?? cached?.name ?? item.botName ?? cleanBotId
                resolvedAvatar = botAvatars[cleanBotId] ?? cached?.avatar
                resolvedColor = botColors[cleanBotId] ?? cached?.color ?? botColorHex(cleanBotId)
            }
            let matchedTask: BotTask? = {
                guard let tid = item.taskId?.trimmingCharacters(in: .whitespacesAndNewlines), !tid.isEmpty else { return nil }
                if !cleanBotId.isEmpty {
                    if let found = tasksByBot[cleanBotId]?.first(where: { $0.id == tid }) { return found }
                    if let found = botActiveTasks[cleanBotId]?.first(where: { $0.id == tid }) { return found }
                }
                for list in tasksByBot.values {
                    if let found = list.first(where: { $0.id == tid }) { return found }
                }
                for list in botActiveTasks.values {
                    if let found = list.first(where: { $0.id == tid }) { return found }
                }
                return nil
            }()
            let snapshot = LiveActivityTakeoverPlanner.buildSnapshot(
                item: item,
                botName: resolvedName,
                botAvatar: resolvedAvatar,
                botColor: resolvedColor,
                task: matchedTask,
                startedAt: now
            )
            let target = snapshot.target
            let built = Self.makeTakeoverContent(from: snapshot)
            if let existing = desktopActivities[target], isReusable(existing) {
                enqueueActivityOp { await existing.update(.init(state: built.state, staleDate: nil)) }
            } else {
                desktopActivities.removeValue(forKey: target)
                let attrs = built.attributes
                let state = built.state
                Task.detached(priority: .utility) { [weak self] in
                    let act = Self.requestActivityOffMain(attributes: attrs, state: state)
                    await MainActor.run { [weak self] in
                        guard let self, let act else { return }
                        guard self.latestActiveTakeoverTargets.contains(target) else {
                            self.enqueueActivityOp { await act.end(nil, dismissalPolicy: .immediate) }
                            return
                        }
                        if let existing = self.desktopActivities[target], self.isReusable(existing), existing.id != act.id {
                            self.enqueueActivityOp { await act.end(nil, dismissalPolicy: .immediate) }
                            return
                        }
                        self.desktopActivities[target] = act
                        self.observeActivityToken(act, key: "desktop:\(target)")
                    }
                }
            }
        }
    }

    private static func makeTakeoverContent(
        from snapshot: LiveActivityTakeoverSnapshot
    ) -> (attributes: PebbleActivityAttributes, state: PebbleActivityAttributes.ContentState) {
        let subBots: [PebbleActivityAttributes.SubBotItem]? = snapshot.subBots?.map { s in
            PebbleActivityAttributes.SubBotItem(
                taskId: s.taskId,
                label: s.label,
                avatar: s.avatar,
                color: s.color,
                phase: s.phase,
                statusText: s.statusText
            )
        }
        let attributes = PebbleActivityAttributes(
            kind: "desktop",
            botId: snapshot.botId,
            botName: snapshot.botName,
            botAvatar: snapshot.botAvatar,
            botColor: snapshot.botColor,
            target: snapshot.target,
            targetName: snapshot.targetName
        )
        let state = PebbleActivityAttributes.ContentState(
            phase: snapshot.phase,
            statusText: snapshot.statusText,
            stepCount: 0,
            startedAt: snapshot.startedAt,
            summary: nil,
            takeoverReason: snapshot.takeoverReason,
            activeTaskCount: snapshot.activeTaskCount,
            queuedCount: nil,
            recentTools: nil,
            botId: snapshot.botId,
            botName: snapshot.botName,
            botAvatar: snapshot.botAvatar,
            botColor: snapshot.botColor,
            targetName: snapshot.targetName,
            bots: nil,
            totalActiveBots: nil,
            subBots: subBots,
            overflowSubBotCount: nil,
            blockedSubBotCount: snapshot.blockedSubBotCount
        )
        return (attributes, state)
    }

    func handleApprovals(_ items: [PendingApproval], bots: [BotStatus] = []) {
        guard activitiesEnabled else { return }
        for (idx, b) in bots.enumerated() { recordBotMetadata(b, index: idx) }

        var nextBots = Set<String>()
        var nextMainBots = Set<String>()
        var nextMainSummaries: [String: String] = [:]
        var nextTaskSummaries: [String: [String: String]] = [:]

        for item in items where !item.botId.isEmpty {
            if let name = item.botName, !name.isEmpty { botNames[item.botId] = name }
            let label = item.toolName.isEmpty ? (item.title ?? "") : item.toolName
            let sum = (item.summary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let body: String? = {
                if !label.isEmpty && !sum.isEmpty { return "\(label): \(sum)" }
                if !label.isEmpty { return label }
                return sum.isEmpty ? nil : sum
            }()
            nextBots.insert(item.botId)
            let taskId = (item.taskId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !taskId.isEmpty {
                var byTask = nextTaskSummaries[item.botId] ?? [:]
                byTask[taskId] = body ?? "Approval required"
                nextTaskSummaries[item.botId] = byTask
                if nextMainSummaries[item.botId] == nil, let body {
                    nextMainSummaries[item.botId] = body
                }
            } else {
                nextMainBots.insert(item.botId)
                if let body { nextMainSummaries[item.botId] = body }
            }
        }

        let changed = nextBots != activeApprovalBots
            || nextMainBots != mainApprovalBots
            || nextMainSummaries != approvalSummaries
            || nextTaskSummaries != taskApprovalSummaries

        activeApprovalBots = nextBots
        mainApprovalBots = nextMainBots
        approvalSummaries = nextMainSummaries
        taskApprovalSummaries = nextTaskSummaries
        hasSyncedApprovals = true

        if changed && !collectActiveBotSnapshots().isEmpty {
            scheduleBotSync(immediate: true)
        }
    }

    func syncCurrentActivityTokens() {
        reconcileExistingActivities()
        if let act = currentLiveBotActivity(), let data = act.pushToken {
            let hex = PebbleHex.encode(data)
            if !hex.isEmpty {
                Task { await PushManager.shared.reportActivityToken(activityKey: LiveActivityStatePlanner.unifiedActivityKey, token: hex) }
            }
        }
        for (target, act) in desktopActivities where isReusable(act) {
            if let data = act.pushToken {
                let hex = PebbleHex.encode(data)
                if !hex.isEmpty {
                    Task { await PushManager.shared.reportActivityToken(activityKey: "desktop:\(target)", token: hex) }
                }
            }
        }
    }

    private func observeActivityToken(_ activity: Activity<PebbleActivityAttributes>, key: String) {
        tokenTasks[key]?.cancel()
        if let initialData = activity.pushToken {
            let initialHex = PebbleHex.encode(initialData)
            if !initialHex.isEmpty {
                Task { await PushManager.shared.reportActivityToken(activityKey: key, token: initialHex) }
            }
        }
        tokenTasks[key] = Task {
            for await data in activity.pushTokenUpdates {
                let hex = PebbleHex.encode(data)
                await PushManager.shared.reportActivityToken(activityKey: key, token: hex)
            }
        }
    }
}
#else
@MainActor @Observable
final class LiveActivityManager {
    static let shared = LiveActivityManager()
    var activitiesEnabled: Bool { false }
    private init() {}
    func startObservingTokens() {}
    func reconcileExistingActivities() {}
    func syncCurrentActivityTokens() {}
    func syncBots(_ bots: [BotStatus], deferIdleEnd: Bool = false) {}
    func endAll() {}
    func handleBotStatus(_ bot: BotStatus, bots: [BotStatus] = [], latestSummary: String? = nil) {}
    func handleToolUse(botId: String, tool: String) {}
    func handleTaskToolUse(botId: String, taskId: String, tool: String) {}
    func handleTasks(botId: String, tasks: [BotTask], botName: String? = nil, finishedSummary: String? = nil) {}
    func handleTakeovers(_ items: [TakeoverRequest], bots: [BotStatus] = [], tasksByBot: [String: [BotTask]] = [:]) {}
    func handleApprovals(_ items: [PendingApproval], bots: [BotStatus] = []) {}
}
#endif
