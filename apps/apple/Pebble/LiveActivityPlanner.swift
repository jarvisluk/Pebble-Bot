import Foundation

enum LiveActivityCloneTracker {
    static let activeCloneStatuses: Set<String> = [
        "running",
        "queued",
        "waiting_approval",
        "waiting_question",
        "waiting_secret",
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
}

struct LiveActivitySessionSnapshot: Equatable {
    var phase: String
    var statusText: String
    var stepCount: Int
    var startedAt: Double
    var summary: String?
    var activeTaskCount: Int?
    var queuedCount: Int?
    var recentTools: [String]?
    var botId: String
    var botName: String
    var botAvatar: String?
    var botColor: String?
    var bots: [LiveActivityBotSnapshot]
    var totalActiveBots: Int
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

    static func aggregateActive(_ inputs: [LiveActivityBotSnapshot], now: Double) -> LiveActivitySessionSnapshot? {
        guard !inputs.isEmpty else { return nil }
        let sorted = inputs.sorted { lhs, rhs in
            let lhsApproval = lhs.phase == "approval"
            let rhsApproval = rhs.phase == "approval"
            if lhsApproval != rhsApproval {
                return lhsApproval
            }
            if lhs.startedAt != rhs.startedAt {
                return lhs.startedAt < rhs.startedAt
            }
            return lhs.botId < rhs.botId
        }
        let total = sorted.count
        let displayed = Array(sorted.prefix(maxDisplayBots)).map { item -> LiveActivityBotSnapshot in
            var copy = item
            if total > 1 {
                copy.recentTools = []
            }
            return copy
        }
        let primary = displayed[0]
        let anyApproval = sorted.contains { $0.phase == "approval" }
        let earliestStarted = sorted.map(\.startedAt).filter { $0 > 0 }.min() ?? now
        let totalSteps = sorted.reduce(0) { $0 + $1.stepCount }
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

        return LiveActivitySessionSnapshot(
            phase: aggPhase,
            statusText: primary.statusText,
            stepCount: totalSteps,
            startedAt: earliestStarted,
            summary: aggSummary,
            activeTaskCount: aggActiveTasks,
            queuedCount: aggQueued,
            recentTools: aggRecentTools,
            botId: primary.botId,
            botName: primary.botName,
            botAvatar: primary.botAvatar,
            botColor: primary.botColor,
            bots: displayed,
            totalActiveBots: total
        )
    }

    static func completedSnapshot(
        lastBot: LiveActivityBotSnapshot,
        completedStatusText: String,
        latestSummary: String?,
        fallbackSummary: String = "Task completed"
    ) -> LiveActivitySessionSnapshot {
        let cleaned = (latestSummary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedSummary: String = {
            if !cleaned.isEmpty {
                return cleaned.count > 90 ? String(cleaned.prefix(89)) + "…" : cleaned
            }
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
            totalActiveBots: 0
        )
    }

    static func planActiveUpdate(
        hasReusableActivity: Bool,
        next: LiveActivitySessionSnapshot,
        lastApplied: LiveActivitySessionSnapshot?
    ) -> LiveActivityReuseDecision {
        guard hasReusableActivity else { return .startNew }
        if lastApplied == next {
            return .noop
        }
        return .reuseExisting
    }
}
