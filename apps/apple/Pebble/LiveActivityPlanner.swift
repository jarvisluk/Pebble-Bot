import Foundation
enum LiveActivityCloneTracker {
    static let activeCloneStatuses: Set<String> = ["running", "queued", "waiting_approval", "waiting_question", "waiting_secret", "waiting_takeover"]; static func isActiveClone(_ task: BotTask) -> Bool { activeCloneStatuses.contains(task.status) }
    static func activeCloneCount(in tasks: [BotTask]) -> Int {
        tasks.reduce(0) { $0 + (isActiveClone($1) ? 1 : 0) }
    }
    static func shouldKeepBotActivityAlive(mainBusy: Bool, activeCloneCount: Int) -> Bool { mainBusy || activeCloneCount > 0 }
}
struct LiveActivityBotSnapshot: Equatable { var botId: String; var botName: String; var botAvatar: String?; var botColor: String?; var phase: String; var statusText: String; var startedAt: Double; var stepCount: Int; var activeTaskCount: Int; var queuedCount: Int; var summary: String?; var recentTools: [String] }
struct LiveActivitySessionSnapshot: Equatable {
    var phase: String; var statusText: String; var stepCount: Int; var startedAt: Double; var summary: String?; var activeTaskCount: Int?; var queuedCount: Int?; var recentTools: [String]?; var botId: String; var botName: String; var botAvatar: String?; var botColor: String?; var bots: [LiveActivityBotSnapshot]; var totalActiveBots: Int
}
enum LiveActivityReuseDecision: Equatable { case startNew; case reuseExisting; case noop }
enum LiveActivityStatePlanner {
    static let unifiedActivityKey = "bots"; static let maxDisplayBots = 4; static let idleDismissDelaySeconds: TimeInterval = 120; static let updateCoalesceNanoseconds: UInt64 = 150_000_000
    static func aggregateActive(_ inputs: [LiveActivityBotSnapshot], now: Double) -> LiveActivitySessionSnapshot? {
        let total = inputs.count
        guard total > 0 else { return nil }
        @inline(__always)
        func comesBefore(_ lhs: LiveActivityBotSnapshot, _ rhs: LiveActivityBotSnapshot) -> Bool {
            let lhsApproval = lhs.phase == "approval"
            let rhsApproval = rhs.phase == "approval"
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
        for idx in inputs.indices {
            let item = inputs[idx]
            if item.phase == "approval" { anyApproval = true }
            if item.startedAt > 0 {
                if !hasPositiveStart || item.startedAt < earliestStarted {
                    earliestStarted = item.startedAt
                    hasPositiveStart = true
                }
            }
            totalSteps += item.stepCount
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
            if total > 1 { copy.recentTools = [] }
            displayed.append(copy)
        }
        let primary = displayed[0]
        let resolvedEarliest = hasPositiveStart ? earliestStarted : now
        let aggPhase = anyApproval ? "approval" : "running"
        let aggSummary: String?
        let aggActiveTasks: Int?
        let aggQueued: Int?
        let aggRecentTools: [String]?
        if total == 1 {
            aggSummary = primary.summary
            aggActiveTasks = primary.activeTaskCount > 0 ? primary.activeTaskCount : nil
            aggQueued = primary.queuedCount > 0 ? primary.queuedCount : nil
            aggRecentTools = primary.recentTools.isEmpty ? nil : primary.recentTools
        } else {
            aggSummary = anyApproval ? primary.summary : nil
            aggActiveTasks = nil
            aggQueued = nil
            aggRecentTools = nil
        }
        return LiveActivitySessionSnapshot(phase: aggPhase, statusText: primary.statusText, stepCount: totalSteps, startedAt: resolvedEarliest, summary: aggSummary, activeTaskCount: aggActiveTasks, queuedCount: aggQueued, recentTools: aggRecentTools, botId: primary.botId, botName: primary.botName, botAvatar: primary.botAvatar, botColor: primary.botColor, bots: displayed, totalActiveBots: total)
    }
    static func completedSnapshot(lastBot: LiveActivityBotSnapshot, completedStatusText: String, latestSummary: String?, fallbackSummary: String = "Task completed") -> LiveActivitySessionSnapshot {
        let cleaned = (latestSummary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedSummary: String = {
            if !cleaned.isEmpty { return cleaned.count > 90 ? String(cleaned.prefix(89)) + "…" : cleaned }; return fallbackSummary
        }()
        return LiveActivitySessionSnapshot(phase: "completed", statusText: completedStatusText, stepCount: lastBot.stepCount, startedAt: lastBot.startedAt, summary: resolvedSummary, activeTaskCount: nil, queuedCount: nil, recentTools: nil, botId: lastBot.botId, botName: lastBot.botName, botAvatar: lastBot.botAvatar, botColor: lastBot.botColor, bots: [], totalActiveBots: 0)
    }
    static func planActiveUpdate(hasReusableActivity: Bool, next: LiveActivitySessionSnapshot, lastApplied: LiveActivitySessionSnapshot?) -> LiveActivityReuseDecision {
        guard hasReusableActivity else { return .startNew }; if lastApplied == next { return .noop }; return .reuseExisting
    }
}
