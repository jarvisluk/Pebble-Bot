import Foundation

enum CollabGroupStatus: String, Equatable, Hashable, Sendable {
    case running
    case completed
    case failed
}

private let collabActiveTaskStatuses: Set<String> = [
    "queued",
    "running",
    "waiting",
    "paused_quota",
    "paused_offline",
    "waiting_approval",
    "waiting_question",
    "waiting_secret",
    "waiting_takeover",
    "waiting_confirm"
]

private let collabWrapperHeaderPrefixes: [String] = [
    "[message from bot:",
    "[async reply from bot:",
    "[user-facing handoff from bot:"
]

func stripCollabWrapperHeaders(_ raw: String) -> String {
    var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    for _ in 0..<4 {
        guard s.hasPrefix("[") else { break }
        let lower = s.lowercased()
        guard collabWrapperHeaderPrefixes.contains(where: { lower.hasPrefix($0) }) else { break }
        guard let closeBracket = s.firstIndex(of: "]") else { break }
        if let nl = s.firstIndex(of: "\n"), closeBracket > nl { break }
        var rest = String(s[s.index(after: closeBracket)...]).trimmingCharacters(in: .whitespacesAndNewlines)
        if rest.hasPrefix(":") || rest.hasPrefix("\u{FF1A}") {
            rest = String(rest.dropFirst()).trimmingCharacters(in: .whitespacesAndNewlines)
        }
        s = rest
    }
    return s
}

func summarizeCollabGroup(items: [ChatMessage], fallback: String) -> String {
    for item in items {
        let stripped = stripCollabWrapperHeaders(item.body)
        let cleaned = plainPreviewUncached(stripped)
        if !cleaned.isEmpty {
            return cleaned
        }
    }
    return fallback
}

func resolveCollabParticipantNames(
    items: [ChatMessage],
    activeBotName: String,
    peerName: String
) -> (firstSenderName: String, firstTargetName: String) {
    let firstIsOut = (items.first?.role ?? "bot_out") == "bot_out"
    if firstIsOut {
        return (activeBotName, peerName)
    }
    return (peerName, activeBotName)
}

func resolveCollabGroupStatus(
    activeBotId: String,
    peerId: String,
    items: [ChatMessage],
    isLastGroupForPeer: Bool,
    activeBotTasks: [BotTask],
    peerBotTasks: [BotTask],
    peerQueuedItems: [QueuedItem] = []
) -> CollabGroupStatus {
    let cleanActiveId = activeBotId.trimmingCharacters(in: .whitespacesAndNewlines)
    let cleanPeerId = peerId.trimmingCharacters(in: .whitespacesAndNewlines)

    // Step 1: Collect unique non-empty taskIds from items (latest item first) and match against both bots' tasks.
    var orderedTaskIds: [String] = []
    var seenTaskIds: Set<String> = []
    for item in items.reversed() {
        let tid = (item.taskId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !tid.isEmpty, seenTaskIds.insert(tid).inserted {
            orderedTaskIds.append(tid)
        }
    }
    if !orderedTaskIds.isEmpty {
        var matched: [BotTask] = []
        matched.reserveCapacity(orderedTaskIds.count)
        for tid in orderedTaskIds {
            if let tk = activeBotTasks.first(where: { $0.id == tid }) ?? peerBotTasks.first(where: { $0.id == tid }) {
                matched.append(tk)
            }
        }
        if !matched.isEmpty {
            if matched.contains(where: { collabActiveTaskStatuses.contains($0.status) }) {
                return .running
            }
            let latestStatus = matched[0].status
            if latestStatus == "failed" || latestStatus == "cancelled" {
                return .failed
            }
            if latestStatus == "completed" {
                return .completed
            }
        }
    }

    // Step 2: Fallback when no taskId is present or matched tasks are no longer in memory.
    if isLastGroupForPeer && !cleanActiveId.isEmpty && !cleanPeerId.isEmpty {
        let firstItemMs = items.lazy.compactMap { fastEpochMs($0.createdAt) }.first
        let matchesActiveTask: (BotTask, String) -> Bool = { task, expectedReplyTo in
            guard collabActiveTaskStatuses.contains(task.status) else { return false }
            let replyTo = (task.replyToBotId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard replyTo == expectedReplyTo else { return false }
            if let firstMs = firstItemMs {
                guard let taskMs = fastEpochMs(task.createdAt) else { return false }
                return taskMs >= firstMs - 5_000
            }
            return true
        }
        if peerBotTasks.contains(where: { matchesActiveTask($0, cleanActiveId) })
            || activeBotTasks.contains(where: { matchesActiveTask($0, cleanPeerId) }) {
            return .running
        }
        if items.last?.role == "bot_out" {
            let hasQueuedFromActive = peerQueuedItems.contains { item in
                (item.fromBotId ?? "").trimmingCharacters(in: .whitespacesAndNewlines) == cleanActiveId
            }
            if hasQueuedFromActive {
                return .running
            }
        }
    }

    if let lastBody = items.last?.body {
        let normalized = stripCollabWrapperHeaders(lastBody).lowercased()
        if normalized.hasPrefix("error:")
            || normalized.hasPrefix("task failed")
            || normalized.hasPrefix("task cancelled") {
            return .failed
        }
    }

    return .completed
}
