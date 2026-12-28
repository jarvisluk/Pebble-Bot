import Foundation

enum ComposerPredictionLogic {
    static func findLatestVisibleMessage(_ messages: [ChatMessage]?) -> ChatMessage? {
        guard let messages, !messages.isEmpty else { return nil }
        for msg in messages.reversed() {
            if msg.role == "internal" || msg.role == "context_rotation" { continue }
            return msg
        }
        return nil
    }

    static func resolve(
        enabled: Bool,
        bot: BotStatus?,
        draft: String,
        attachmentCount: Int,
        isBusy: Bool,
        queuedCount: Int,
        voiceBusy: Bool,
        latestVisibleMessage: ChatMessage?
    ) -> String {
        guard enabled,
              draft.isEmpty,
              attachmentCount == 0,
              !voiceBusy,
              let bot,
              !isBusy,
              !bot.isBusy,
              !bot.isCompacting,
              queuedCount == 0,
              (bot.queued ?? 0) == 0,
              let pred = bot.composerPrediction
        else { return "" }

        let text = pred.text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return "" }

        let predSid = (pred.sessionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let activeSid = (bot.session?.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !predSid.isEmpty && !activeSid.isEmpty && predSid != activeSid {
            return ""
        }

        if let latest = latestVisibleMessage {
            guard latest.role == "assistant" else { return "" }
            let predMsgId = (pred.messageId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !predMsgId.isEmpty && !latest.id.isEmpty && latest.id != predMsgId {
                return ""
            }
        }

        return text
    }

    @discardableResult
    static func applyEvent(_ pred: ComposerPrediction, to bots: inout [BotStatus]) -> Bool {
        let bid = pred.botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !bid.isEmpty, let idx = bots.firstIndex(where: { $0.id == bid }) else { return false }
        let curEpoch = bots[idx].composerPrediction?.epoch ?? 0
        let nextEpoch = pred.epoch ?? 0
        if nextEpoch > 0 && curEpoch > 0 && nextEpoch < curEpoch {
            return false
        }
        let trimmed = pred.text.trimmingCharacters(in: .whitespacesAndNewlines)
        let nextPred: ComposerPrediction? = trimmed.isEmpty
            ? nil
            : ComposerPrediction(
                botId: bid,
                sessionId: pred.sessionId,
                messageId: pred.messageId,
                text: trimmed,
                epoch: pred.epoch,
                createdAt: pred.createdAt
            )
        if bots[idx].composerPrediction == nextPred { return false }
        bots[idx].composerPrediction = nextPred
        return true
    }

    @discardableResult
    static func clearStaleOnMessage(_ msg: ChatMessage, in bots: inout [BotStatus]) -> Bool {
        guard msg.role != "internal" && msg.role != "context_rotation",
              let bid = msg.botId?.trimmingCharacters(in: .whitespacesAndNewlines),
              !bid.isEmpty,
              let idx = bots.firstIndex(where: { $0.id == bid }),
              let pred = bots[idx].composerPrediction
        else { return false }
        if msg.role == "assistant", let predMsgId = pred.messageId, !predMsgId.isEmpty, predMsgId == msg.id {
            return false
        }
        bots[idx].composerPrediction = nil
        return true
    }
}
