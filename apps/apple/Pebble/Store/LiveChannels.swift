import Foundation
import Observation

@MainActor
@Observable
final class BotLiveChannel {
    var liveTurn: LiveTurn? = nil
    var activeTool: String = ""
    var liveTurnActive: Bool = false
    var liveTurnId: String = ""
    var liveSessionId: String? = nil
    var liveTurnNum: Int? = nil
    var liveStartedAt: Int64? = nil

    @ObservationIgnored var rawTool: String = ""

    func update(liveTurn next: LiveTurn?) {
        if liveTurn != next {
            liveTurn = next
        }
        let nextActive = next != nil
        if liveTurnActive != nextActive {
            liveTurnActive = nextActive
        }
        let nextTurnId = next?.turnId ?? ""
        if liveTurnId != nextTurnId {
            liveTurnId = nextTurnId
        }
        let nextSessionId = next?.sessionId
        if liveSessionId != nextSessionId {
            liveSessionId = nextSessionId
        }
        let nextTurnNum = next?.turn
        if liveTurnNum != nextTurnNum {
            liveTurnNum = nextTurnNum
        }
        let nextStartedAt = next?.startedAt
        if liveStartedAt != nextStartedAt {
            liveStartedAt = nextStartedAt
        }
        syncActiveTool()
    }

    func update(tool next: String) {
        if rawTool != next {
            rawTool = next
        }
        syncActiveTool()
    }

    private func syncActiveTool() {
        let fromLive = (liveTurn?.lastTool ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolved = !fromLive.isEmpty ? fromLive : rawTool.trimmingCharacters(in: .whitespacesAndNewlines)
        if activeTool != resolved {
            activeTool = resolved
        }
    }
}

@MainActor
@Observable
final class TaskLiveChannel {
    var streamText: String = ""
    var activeTool: String = ""
    var events: [BotTaskEvent] = []
}

@MainActor
@Observable
final class DraftChannel {
    var externalRevision: Int = 0
    var rippleText: String = ""
}

extension HubStore {
    func botLiveChannel(_ botId: String) -> BotLiveChannel {
        if let existing = botLiveChannels[botId] {
            return existing
        }
        let ch = BotLiveChannel()
        if let tool = tools[botId] {
            ch.update(tool: tool)
        }
        if let lt = liveTurns[botId] {
            ch.update(liveTurn: lt)
        }
        botLiveChannels[botId] = ch
        return ch
    }

    func taskLiveChannel(_ taskId: String) -> TaskLiveChannel {
        if let existing = taskLiveChannels[taskId] {
            return existing
        }
        let ch = TaskLiveChannel()
        if let text = taskStreamText[taskId] {
            ch.streamText = text
        }
        if let tool = taskTools[taskId] {
            ch.activeTool = tool
        }
        if let evs = taskEvents[taskId] {
            ch.events = evs
        }
        taskLiveChannels[taskId] = ch
        return ch
    }

    func draftChannel(_ key: String) -> DraftChannel {
        if let existing = draftChannels[key] {
            return existing
        }
        ensureChatDraftsLoaded()
        let ch = DraftChannel()
        ch.rippleText = chatDrafts[key] ?? ""
        draftChannels[key] = ch
        return ch
    }

    func setLiveTurn(_ botId: String, _ turn: LiveTurn?) {
        if let turn {
            liveTurns[botId] = turn
        } else {
            liveTurns.removeValue(forKey: botId)
        }
        if let ch = botLiveChannels[botId] {
            ch.update(liveTurn: turn)
        }
    }

    @discardableResult
    func removeLiveTurn(_ botId: String) -> LiveTurn? {
        let old = liveTurns.removeValue(forKey: botId)
        if let ch = botLiveChannels[botId] {
            ch.update(liveTurn: nil)
        }
        return old
    }

    func setBotTool(_ botId: String, _ tool: String?) {
        let next = tool ?? ""
        if next.isEmpty {
            tools.removeValue(forKey: botId)
        } else if tools[botId] != next {
            tools[botId] = next
        }
        if let ch = botLiveChannels[botId] {
            ch.update(tool: next)
        }
    }

    func clearAllBotLiveChannels() {
        tools = [:]
        liveTurns = [:]
        for ch in botLiveChannels.values {
            ch.update(tool: "")
            ch.update(liveTurn: nil)
        }
    }

    func setTaskStreamText(_ taskId: String, _ text: String?) {
        let next = text ?? ""
        if let text {
            taskStreamText[taskId] = text
        } else {
            taskStreamText.removeValue(forKey: taskId)
        }
        if let ch = taskLiveChannels[taskId], ch.streamText != next {
            ch.streamText = next
        }
    }

    func setTaskTool(_ taskId: String, _ tool: String?) {
        let next = tool ?? ""
        if next.isEmpty {
            taskTools.removeValue(forKey: taskId)
        } else if taskTools[taskId] != next {
            taskTools[taskId] = next
        }
        if let ch = taskLiveChannels[taskId], ch.activeTool != next {
            ch.activeTool = next
        }
    }

    func setTaskEvents(_ taskId: String, _ events: [BotTaskEvent]) {
        taskEvents[taskId] = events
        if let ch = taskLiveChannels[taskId] {
            ch.events = events
        }
    }

    func clearTaskLiveChannel(_ taskId: String) {
        taskEvents.removeValue(forKey: taskId)
        taskTools.removeValue(forKey: taskId)
        taskStreamText.removeValue(forKey: taskId)
        if let ch = taskLiveChannels[taskId] {
            if !ch.events.isEmpty { ch.events = [] }
            if !ch.activeTool.isEmpty { ch.activeTool = "" }
            if !ch.streamText.isEmpty { ch.streamText = "" }
        }
    }

    func clearAllTaskLiveChannels(includeEvents: Bool) {
        if includeEvents {
            taskEvents = [:]
        }
        taskTools = [:]
        taskStreamText = [:]
        for ch in taskLiveChannels.values {
            if includeEvents && !ch.events.isEmpty { ch.events = [] }
            if !ch.activeTool.isEmpty { ch.activeTool = "" }
            if !ch.streamText.isEmpty { ch.streamText = "" }
        }
    }
}
