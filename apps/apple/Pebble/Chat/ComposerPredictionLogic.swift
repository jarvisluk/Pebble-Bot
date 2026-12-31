import Foundation

enum ComposerPredictionLogic {
    static func isBackgroundModelConfigured(_ cfg: BackgroundModelConfig?) -> Bool {
        guard let cfg else { return false }
        if cfg.configured == true { return true }
        return !(cfg.effectiveLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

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

    static func shouldShowBackgroundModelHint(
        allowComposerPrediction: Bool,
        settings: SettingsData?,
        bot: BotStatus?,
        draft: String,
        attachmentCount: Int,
        isBusy: Bool,
        queuedCount: Int,
        voiceBusy: Bool,
        pendingForward: Bool,
        latestVisibleMessage: ChatMessage?,
        dismissed: Bool
    ) -> Bool {
        guard allowComposerPrediction,
              !dismissed,
              !pendingForward,
              let settings,
              (settings.composerPredictionsEnabled ?? true),
              !isBackgroundModelConfigured(settings.backgroundModel),
              draft.isEmpty,
              attachmentCount == 0,
              !voiceBusy,
              let bot,
              !isBusy,
              !bot.isBusy,
              !bot.isCompacting,
              queuedCount == 0,
              (bot.queued ?? 0) == 0
        else { return false }
        let existing = (bot.composerPrediction?.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard existing.isEmpty else { return false }
        return latestVisibleMessage?.role == "assistant"
    }

    static func recordEpoch(botId: String, epoch: UInt64, epochs: inout [String: UInt64]) {
        let bid = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !bid.isEmpty, epoch > 0 else { return }
        if epoch > (epochs[bid] ?? 0) {
            epochs[bid] = epoch
        }
    }

    static func reconcileBotStatus(_ st: BotStatus, epochs: inout [String: UInt64]) -> BotStatus {
        let bid = st.id.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !bid.isEmpty, let pred = st.composerPrediction else { return st }
        let tracked = epochs[bid] ?? 0
        let predEpoch = pred.epoch ?? 0
        if predEpoch > 0 && tracked > 0 && predEpoch < tracked {
            var copy = st
            copy.composerPrediction = nil
            return copy
        }
        if predEpoch > tracked {
            epochs[bid] = predEpoch
        }
        return st
    }

    static func reconcileBotList(_ list: [BotStatus], epochs: inout [String: UInt64]) -> [BotStatus] {
        list.map { reconcileBotStatus($0, epochs: &epochs) }
    }

    @discardableResult
    static func optimisticClear(botId: String, in bots: inout [BotStatus], epochs: inout [String: UInt64]) -> Bool {
        let bid = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !bid.isEmpty, let idx = bots.firstIndex(where: { $0.id == bid }) else { return false }
        let curEpoch = max(bots[idx].composerPrediction?.epoch ?? 0, epochs[bid] ?? 0)
        if curEpoch > 0 {
            epochs[bid] = curEpoch + 1
        }
        guard bots[idx].composerPrediction != nil else { return false }
        bots[idx].composerPrediction = nil
        return true
    }

    @discardableResult
    static func applyEvent(_ pred: ComposerPrediction, to bots: inout [BotStatus]) -> Bool {
        var ignored: [String: UInt64] = [:]
        return applyEvent(pred, to: &bots, epochs: &ignored)
    }

    @discardableResult
    static func applyEvent(_ pred: ComposerPrediction, to bots: inout [BotStatus], epochs: inout [String: UInt64]) -> Bool {
        let bid = pred.botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !bid.isEmpty, let idx = bots.firstIndex(where: { $0.id == bid }) else { return false }
        let curEpoch = max(bots[idx].composerPrediction?.epoch ?? 0, epochs[bid] ?? 0)
        let nextEpoch = pred.epoch ?? 0
        if nextEpoch > 0 && curEpoch > 0 && nextEpoch < curEpoch {
            return false
        }
        if nextEpoch > curEpoch {
            epochs[bid] = nextEpoch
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
