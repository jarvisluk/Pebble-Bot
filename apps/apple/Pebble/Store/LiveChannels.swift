import Foundation; import Observation
@MainActor
@Observable
final class BotLiveChannel {
    var liveTurn: LiveTurn? = nil; var activeTool: String = ""; var liveTurnActive: Bool = false; var liveTurnId: String = ""; var liveSessionId: String? = nil; var liveTurnNum: Int? = nil; var liveStartedAt: Int64? = nil; var liveAfterMessageId: String? = nil; var liveInterimKind: String? = nil; var revision: UInt64 = 0
    @ObservationIgnored var rawTool: String = ""
    func update(liveTurn next: LiveTurn?) {
        let changed = (liveTurn == nil) != (next == nil) || liveTurn != next
        if changed { liveTurn = next; revision &+= 1 }
        let nextActive = next != nil; if liveTurnActive != nextActive { liveTurnActive = nextActive }; let nextTurnId = next?.turnId ?? ""; if liveTurnId != nextTurnId { liveTurnId = nextTurnId }; let nextSessionId = next?.sessionId; if liveSessionId != nextSessionId { liveSessionId = nextSessionId }; let nextTurnNum = next?.turn; if liveTurnNum != nextTurnNum { liveTurnNum = nextTurnNum }; let nextStartedAt = next?.startedAt; if liveStartedAt != nextStartedAt { liveStartedAt = nextStartedAt }; let nextAfterMsgId = next?.afterMessageId; if liveAfterMessageId != nextAfterMsgId { liveAfterMessageId = nextAfterMsgId }; let nextInterimKind = next?.interimKind; if liveInterimKind != nextInterimKind { liveInterimKind = nextInterimKind }; syncActiveTool()
    }
    func update(tool next: String) { if rawTool != next { rawTool = next }; syncActiveTool() }; private func syncActiveTool() { let fromLive = fastTrimWhitespace(liveTurn?.lastTool ?? ""); let resolved = !fromLive.isEmpty ? fromLive : fastTrimWhitespace(rawTool); if activeTool != resolved { activeTool = resolved } }
}
@MainActor
@Observable
final class TaskLiveChannel {
    var streamText: String = ""
    var activeTool: String = ""
    var events: [BotTaskEvent] = []
    var cardState: SubBotTaskCardState? = nil
    @ObservationIgnored var latestTask: BotTask? = nil

    func update(task next: BotTask?) {
        latestTask = next
        let nextState = next.map(SubBotTaskCardState.init)
        if cardState != nextState {
            cardState = nextState
        }
    }
}
@MainActor
@Observable
final class BotTaskSummaryChannel {
    var headerSummary = SubBotHeaderSummary(runningCount: 0, blockedCount: 0, firstBlocked: nil, firstRunning: nil)
    var blockedDockTasks: [BotTask] = []
    var liveStandaloneTasks: [BotTask] = []
    @ObservationIgnored private var lastBlockedSigs: [SubBotTaskCardState] = []
    @ObservationIgnored private var lastStandaloneSigs: [SubBotTaskCardState] = []

    func sync(from tasks: [BotTask]) {
        let nextHeader = subBotHeaderSummary(tasks)
        if headerSummary != nextHeader {
            headerSummary = nextHeader
        }
        let nextBlocked = blockedTasksForDock(tasks)
        let nextBlockedSigs = nextBlocked.map(SubBotTaskCardState.init)
        if lastBlockedSigs != nextBlockedSigs {
            lastBlockedSigs = nextBlockedSigs
            blockedDockTasks = nextBlocked
        }
        let nextStandalone = tasks.filter { tk in (tk.rippleId ?? "").isEmpty && !tk.isCrossBotCollab && (isSubBotLive(tk.status, stalledAt: tk.stalledAt) || tk.status == "queued") }
        let nextStandaloneSigs = nextStandalone.map(SubBotTaskCardState.init)
        if lastStandaloneSigs != nextStandaloneSigs {
            lastStandaloneSigs = nextStandaloneSigs
            liveStandaloneTasks = nextStandalone
        }
    }

    func reset() {
        let emptyHeader = SubBotHeaderSummary(runningCount: 0, blockedCount: 0, firstBlocked: nil, firstRunning: nil)
        if headerSummary != emptyHeader { headerSummary = emptyHeader }
        if !blockedDockTasks.isEmpty { blockedDockTasks = []; lastBlockedSigs = [] }
        if !liveStandaloneTasks.isEmpty { liveStandaloneTasks = []; lastStandaloneSigs = [] }
    }
}
@MainActor
@Observable
final class DraftChannel { var externalRevision: Int = 0; var rippleText: String = ""; var pendingForward: PendingForward? = nil }
extension HubStore {
    func botLiveChannel(_ botId: String) -> BotLiveChannel { if let existing = botLiveChannels[botId] { return existing }; let ch = BotLiveChannel(); if let tool = tools[botId] { ch.update(tool: tool) }; if let lt = liveTurns[botId] { ch.update(liveTurn: lt) }; botLiveChannels[botId] = ch; return ch }
    func taskLiveChannel(_ taskId: String) -> TaskLiveChannel {
        if let existing = taskLiveChannels[taskId] { return existing }
        let ch = TaskLiveChannel()
        if let text = taskStreamText[taskId] { ch.streamText = text }
        if let tool = taskTools[taskId] { ch.activeTool = tool }
        if let evs = taskEvents[taskId] { ch.events = evs }
        if let tk = tasksById[taskId] { ch.update(task: tk) }
        taskLiveChannels[taskId] = ch
        return ch
    }
    func botTaskSummaryChannel(_ botId: String) -> BotTaskSummaryChannel {
        if let existing = botTaskSummaryChannels[botId] { return existing }
        let ch = BotTaskSummaryChannel()
        var seeded: [BotTask] = []
        for tk in tasksById.values where tk.botId == botId { seeded.append(tk) }
        if !seeded.isEmpty { ch.sync(from: seeded) }
        botTaskSummaryChannels[botId] = ch
        return ch
    }
    func syncBotTaskChannels(for botId: String, tasks list: [BotTask]) {
        for tk in list {
            tasksById[tk.id] = tk
            if let ch = taskLiveChannels[tk.id] {
                ch.update(task: tk)
            }
        }
        if let summary = botTaskSummaryChannels[botId] {
            summary.sync(from: list)
        }
    }
    func syncSingleTaskChannel(_ task: BotTask, botTaskList: [BotTask]) {
        tasksById[task.id] = task
        if let ch = taskLiveChannels[task.id] {
            ch.update(task: task)
        }
        if let summary = botTaskSummaryChannels[task.botId] {
            summary.sync(from: botTaskList)
        }
    }
    func draftChannel(_ key: String) -> DraftChannel { if let existing = draftChannels[key] { return existing }; ensureChatDraftsLoaded(); let ch = DraftChannel(); ch.rippleText = chatDrafts[key] ?? ""; ch.pendingForward = chatDraftPendingForwards[key]; draftChannels[key] = ch; return ch }; func setLiveTurn(_ botId: String, _ turn: LiveTurn?) { if let turn { liveTurns[botId] = turn } else { liveTurns.removeValue(forKey: botId) }; if let ch = botLiveChannels[botId] { ch.update(liveTurn: turn) } }
    @discardableResult
    func removeLiveTurn(_ botId: String) -> LiveTurn? { let old = liveTurns.removeValue(forKey: botId); if let ch = botLiveChannels[botId] { ch.update(liveTurn: nil) }; return old }; func setBotTool(_ botId: String, _ tool: String?) { let next = tool ?? ""; if next.isEmpty { tools.removeValue(forKey: botId) } else if tools[botId] != next { tools[botId] = next }; if let ch = botLiveChannels[botId] { ch.update(tool: next) } }; func clearAllBotLiveChannels() { tools = [:]; liveTurns = [:]; for ch in botLiveChannels.values { ch.update(tool: ""); ch.update(liveTurn: nil) } }; func setTaskStreamText(_ taskId: String, _ text: String?) { let next = text ?? ""; if let text { taskStreamText[taskId] = text } else { taskStreamText.removeValue(forKey: taskId) }; if let ch = taskLiveChannels[taskId], ch.streamText != next { ch.streamText = next } }; func setTaskTool(_ taskId: String, _ tool: String?) { let next = tool ?? ""; if next.isEmpty { taskTools.removeValue(forKey: taskId) } else if taskTools[taskId] != next { taskTools[taskId] = next }; if let ch = taskLiveChannels[taskId], ch.activeTool != next { ch.activeTool = next } }; func setTaskEvents(_ taskId: String, _ events: [BotTaskEvent]) { taskEvents[taskId] = events; if let ch = taskLiveChannels[taskId] { ch.events = events } }
    func clearTaskLiveChannel(_ taskId: String) { taskEvents.removeValue(forKey: taskId); taskTools.removeValue(forKey: taskId); taskStreamText.removeValue(forKey: taskId); if let ch = taskLiveChannels[taskId] { if !ch.events.isEmpty { ch.events = [] }; if !ch.activeTool.isEmpty { ch.activeTool = "" }; if !ch.streamText.isEmpty { ch.streamText = "" } } }; func clearAllTaskLiveChannels(includeEvents: Bool) { if includeEvents { taskEvents = [:]; tasksById.removeAll(keepingCapacity: false); for ch in botTaskSummaryChannels.values { ch.reset() } }; taskTools = [:]; taskStreamText = [:]; for ch in taskLiveChannels.values { if includeEvents { if !ch.events.isEmpty { ch.events = [] }; ch.update(task: nil) }; if !ch.activeTool.isEmpty { ch.activeTool = "" }; if !ch.streamText.isEmpty { ch.streamText = "" } } }
}
