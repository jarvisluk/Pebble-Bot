import Foundation

struct ComposerPredictionTriggerKey: Hashable, Sendable {
    var botId: String
    var sessionId: String
    var messageId: String

    func matches(_ other: ComposerPredictionTriggerKey) -> Bool {
        guard botId == other.botId, messageId == other.messageId else { return false }
        if sessionId.isEmpty || other.sessionId.isEmpty { return true }
        return sessionId == other.sessionId
    }
}

struct ComposerPredictionTriggerTracker: Equatable, Sendable {
    private(set) var attemptedByBot: [String: ComposerPredictionTriggerKey] = [:]
    private(set) var dismissedByBot: [String: ComposerPredictionTriggerKey] = [:]
    private(set) var inFlightByBot: [String: ComposerPredictionTriggerKey] = [:]

    func shouldSkip(_ key: ComposerPredictionTriggerKey) -> Bool {
        if let dismissed = dismissedByBot[key.botId], dismissed.matches(key) { return true }
        if let inFlight = inFlightByBot[key.botId], inFlight.matches(key) { return true }
        if let attempted = attemptedByBot[key.botId], attempted.matches(key) { return true }
        return false
    }

    func isDismissed(_ key: ComposerPredictionTriggerKey) -> Bool {
        guard let dismissed = dismissedByBot[key.botId] else { return false }
        return dismissed.matches(key)
    }

    mutating func beginRequest(_ key: ComposerPredictionTriggerKey) {
        inFlightByBot[key.botId] = key
        attemptedByBot[key.botId] = key
    }

    mutating func finishRequest(_ key: ComposerPredictionTriggerKey, allowRetry: Bool) {
        if let inFlight = inFlightByBot[key.botId], inFlight.matches(key) {
            inFlightByBot.removeValue(forKey: key.botId)
        }
        if allowRetry, let attempted = attemptedByBot[key.botId], attempted.matches(key) {
            attemptedByBot.removeValue(forKey: key.botId)
        }
    }

    mutating func markHydrated(_ key: ComposerPredictionTriggerKey) {
        attemptedByBot[key.botId] = key
    }

    mutating func markDismissed(_ key: ComposerPredictionTriggerKey) {
        dismissedByBot[key.botId] = key
        attemptedByBot[key.botId] = key
        if let inFlight = inFlightByBot[key.botId], inFlight.matches(key) {
            inFlightByBot.removeValue(forKey: key.botId)
        }
    }

    mutating func clearAttempted() {
        attemptedByBot.removeAll(keepingCapacity: false)
    }

    mutating func reset() {
        attemptedByBot.removeAll(keepingCapacity: false)
        dismissedByBot.removeAll(keepingCapacity: false)
        inFlightByBot.removeAll(keepingCapacity: false)
    }
}

enum ComposerPredictionLogic {
    static let onDemandDebounceMs: Int = 350

    static func isBackgroundModelConfigured(_ cfg: BackgroundModelConfig?) -> Bool {
        guard let cfg else { return false }
        if cfg.configured == true { return true }
        return !(cfg.effectiveLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    static func isPendingInteractiveChatCard(_ card: ChatCard?) -> Bool {
        guard let card else { return false }
        let status = card.status.trimmingCharacters(in: .whitespacesAndNewlines)
        if !status.isEmpty && status != "pending" { return false }
        return !(card.actions ?? []).isEmpty ||
            !(card.options ?? []).isEmpty ||
            !(card.settings ?? []).isEmpty ||
            !(card.items ?? []).isEmpty
    }

    static func hasPendingNextSteps(_ msg: ChatMessage?) -> Bool {
        guard let ns = msg?.nextSteps, !ns.options.isEmpty else { return false }
        return (ns.selectedOptionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    static func hasPendingChatCardInCurrentTurn(_ messages: [ChatMessage]?, sessionId: String?) -> Bool {
        guard let messages, !messages.isEmpty else { return false }
        let sid = (sessionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        for msg in messages.reversed() {
            if msg.role == "internal" || msg.role == "context_rotation" { continue }
            let msgSid = (msg.sessionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !sid.isEmpty && !msgSid.isEmpty && msgSid != sid { continue }
            if msg.role == "user" { break }
            if msg.role == "card" && isPendingInteractiveChatCard(msg.card) {
                return true
            }
        }
        return false
    }

    static func hasPendingInteraction(
        botId: String,
        sessionId: String?,
        messages: [ChatMessage]?,
        latestVisibleMessage: ChatMessage?,
        approvals: [PendingApproval],
        questions: [PendingQuestion],
        secrets: [PendingSecretRequest],
        takeovers: [TakeoverRequest]
    ) -> Bool {
        let bid = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        if !bid.isEmpty {
            if approvals.contains(where: { $0.botId.trimmingCharacters(in: .whitespacesAndNewlines) == bid }) { return true }
            if questions.contains(where: { $0.botId.trimmingCharacters(in: .whitespacesAndNewlines) == bid }) { return true }
            if secrets.contains(where: { $0.botId.trimmingCharacters(in: .whitespacesAndNewlines) == bid }) { return true }
            if takeovers.contains(where: { ($0.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines) == bid }) { return true }
        }
        if latestVisibleMessage?.role == "card" && isPendingInteractiveChatCard(latestVisibleMessage?.card) {
            return true
        }
        if hasPendingNextSteps(latestVisibleMessage) {
            return true
        }
        return hasPendingChatCardInCurrentTurn(messages, sessionId: sessionId)
    }

    @discardableResult
    static func clearForBots(_ botIds: [String], in bots: inout [BotStatus]) -> Bool {
        let targets = Set(botIds.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty })
        guard !targets.isEmpty else { return false }
        var changed = false
        for idx in bots.indices {
            if bots[idx].composerPrediction != nil && targets.contains(bots[idx].id) {
                bots[idx].composerPrediction = nil
                changed = true
            }
        }
        return changed
    }

    static func findLatestVisibleMessage(_ messages: [ChatMessage]?) -> ChatMessage? {
        guard let messages, !messages.isEmpty else { return nil }
        for msg in messages.reversed() {
            if msg.role == "internal" || msg.role == "context_rotation" { continue }
            return msg
        }
        return nil
    }

    static func resolveSessionId(bot: BotStatus?, fallbackSessionId: String? = nil) -> String {
        let candidates = [
            bot?.session?.id,
            bot?.session?.sessionId,
            fallbackSessionId
        ]
        for raw in candidates {
            let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty { return trimmed }
        }
        return ""
    }

    static func triggerKey(bot: BotStatus, latestVisibleMessage: ChatMessage?) -> ComposerPredictionTriggerKey? {
        let bid = bot.id.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !bid.isEmpty,
              let latest = latestVisibleMessage,
              latest.role == "assistant",
              !latest.isLocalOutboxPlaceholder
        else { return nil }
        let msgId = latest.id.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !msgId.isEmpty, !msgId.hasPrefix("local:"), !msgId.hasPrefix("local-") else { return nil }
        let botSid = resolveSessionId(bot: bot)
        let msgSid = (latest.sessionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !botSid.isEmpty && !msgSid.isEmpty && botSid != msgSid {
            return nil
        }
        let sid = !botSid.isEmpty ? botSid : msgSid
        return ComposerPredictionTriggerKey(botId: bid, sessionId: sid, messageId: msgId)
    }

    static func dismissKey(bot: BotStatus, latestVisibleMessage: ChatMessage?) -> ComposerPredictionTriggerKey? {
        if let key = triggerKey(bot: bot, latestVisibleMessage: latestVisibleMessage) {
            return key
        }
        let bid = bot.id.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !bid.isEmpty, let pred = bot.composerPrediction else { return nil }
        let msgId = (pred.messageId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !msgId.isEmpty else { return nil }
        let sid = resolveSessionId(bot: bot, fallbackSessionId: pred.sessionId)
        return ComposerPredictionTriggerKey(botId: bid, sessionId: sid, messageId: msgId)
    }

    static func hasMatchingPrediction(for key: ComposerPredictionTriggerKey, on bot: BotStatus) -> Bool {
        guard let pred = bot.composerPrediction else { return false }
        let text = pred.text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return false }
        let predSid = (pred.sessionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !predSid.isEmpty && !key.sessionId.isEmpty && predSid != key.sessionId {
            return false
        }
        let predMsgId = (pred.messageId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !predMsgId.isEmpty && predMsgId != key.messageId {
            return false
        }
        return true
    }

    static func evaluateTrigger(
        isConnected: Bool,
        isAppActive: Bool,
        isMainWindowOpen: Bool,
        visibleActiveBotId: String?,
        isDetachedHistoryWindow: Bool,
        settings: SettingsData?,
        bot: BotStatus?,
        hasLiveTurn: Bool,
        hasPendingOutbox: Bool,
        hasPendingInteraction: Bool = false,
        isComposerEmpty: Bool,
        latestVisibleMessage: ChatMessage?,
        tracker: ComposerPredictionTriggerTracker
    ) -> ComposerPredictionTriggerKey? {
        guard isConnected,
              isAppActive,
              isMainWindowOpen,
              !isDetachedHistoryWindow,
              !hasPendingInteraction,
              let bot
        else { return nil }

        let bid = bot.id.trimmingCharacters(in: .whitespacesAndNewlines)
        let visibleId = (visibleActiveBotId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !bid.isEmpty, visibleId == bid else { return nil }

        guard let settings,
              (settings.composerPredictionsEnabled ?? true)
        else { return nil }
        if let bg = settings.backgroundModel, !isBackgroundModelConfigured(bg) {
            return nil
        }

        guard isComposerEmpty,
              !bot.isBusy,
              !bot.isCompacting,
              !hasLiveTurn,
              !hasPendingOutbox,
              (bot.queued ?? 0) == 0,
              (bot.queuedItems ?? []).isEmpty
        else { return nil }

        guard !hasPendingNextSteps(latestVisibleMessage),
              let key = triggerKey(bot: bot, latestVisibleMessage: latestVisibleMessage) else {
            return nil
        }

        if let latest = latestVisibleMessage {
            let trimmedText = latest.body.trimmingCharacters(in: .whitespacesAndNewlines)
            if trimmedText.isEmpty || trimmedText.caseInsensitiveCompare("NO_REPLY") == .orderedSame {
                return nil
            }
        }

        if hasMatchingPrediction(for: key, on: bot) {
            return nil
        }

        if tracker.shouldSkip(key) {
            return nil
        }

        return key
    }

    static func isRetryableSkipReason(_ reason: String?) -> Bool {
        let normalized = (reason ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        switch normalized {
        case "busy", "generating", "turn_in_progress", "compacting", "peer_unreachable":
            return true
        default:
            return false
        }
    }

    @discardableResult
    static func applyTriggerResponse(
        _ response: ComposerPredictionTriggerResponse,
        for key: ComposerPredictionTriggerKey,
        latestVisibleMessage: ChatMessage?,
        to bots: inout [BotStatus],
        epochs: inout [String: UInt64],
        tracker: inout ComposerPredictionTriggerTracker
    ) -> Bool {
        let status = (response.status ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let allowRetry = (status == "skipped" && isRetryableSkipReason(response.reason))
        tracker.finishRequest(key, allowRetry: allowRetry)

        if status == "skipped" {
            let reason = (response.reason ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            if reason == "dismissed" {
                tracker.markDismissed(key)
            }
            return false
        }

        guard !tracker.isDismissed(key),
              var pred = response.prediction
        else { return false }

        if pred.botId.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            pred.botId = key.botId
        }
        if (pred.sessionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !key.sessionId.isEmpty {
            pred.sessionId = key.sessionId
        }
        if (pred.messageId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            pred.messageId = key.messageId
        }

        if let latest = latestVisibleMessage {
            guard latest.role == "assistant", latest.id == key.messageId else {
                return false
            }
        }

        let trimmedText = pred.text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedText.isEmpty else { return false }
        tracker.markHydrated(key)
        return applyEvent(pred, to: &bots, epochs: &epochs)
    }

    static func recordIncomingEvent(
        _ pred: ComposerPrediction,
        applied: Bool,
        bot: BotStatus?,
        latestVisibleMessage: ChatMessage?,
        tracker: inout ComposerPredictionTriggerTracker
    ) {
        let bid = pred.botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !bid.isEmpty else { return }
        let trimmedText = pred.text.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedText.isEmpty {
            let msgId = (pred.messageId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let resolvedMsgId = !msgId.isEmpty
                ? msgId
                : (latestVisibleMessage?.role == "assistant" ? (latestVisibleMessage?.id ?? "") : "")
            guard !resolvedMsgId.isEmpty else { return }
            let sid = resolveSessionId(bot: bot, fallbackSessionId: pred.sessionId ?? latestVisibleMessage?.sessionId)
            tracker.markHydrated(ComposerPredictionTriggerKey(botId: bid, sessionId: sid, messageId: resolvedMsgId))
        } else if applied,
                  let bot,
                  let key = triggerKey(bot: bot, latestVisibleMessage: latestVisibleMessage) {
            tracker.markDismissed(key)
        }
    }

    static func resolve(
        enabled: Bool,
        bot: BotStatus?,
        draft: String,
        isComposing: Bool = false,
        attachmentCount: Int,
        isBusy: Bool,
        queuedCount: Int,
        voiceBusy: Bool,
        hasPendingInteraction: Bool = false,
        latestVisibleMessage: ChatMessage?
    ) -> String {
        guard enabled,
              draft.isEmpty,
              !isComposing,
              attachmentCount == 0,
              !voiceBusy,
              !hasPendingInteraction,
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
            guard latest.role == "assistant", !hasPendingNextSteps(latest) else { return "" }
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
        isComposing: Bool = false,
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
              !isComposing,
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
