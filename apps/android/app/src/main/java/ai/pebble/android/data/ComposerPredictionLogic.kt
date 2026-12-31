package ai.pebble.android.data

internal fun isBackgroundModelConfigured(cfg: BackgroundModelConfig?): Boolean {
    if (cfg == null) return false
    return cfg.configured || !cfg.effectiveLabel.isNullOrBlank()
}

internal fun findLatestVisibleMessage(messages: List<ChatMessage>?): ChatMessage? {
    if (messages.isNullOrEmpty()) return null
    for (i in messages.lastIndex downTo 0) {
        val m = messages[i]
        if (m.role == "internal" || m.role == "context_rotation") continue
        return m
    }
    return null
}

internal fun resolveActiveComposerPrediction(
    enabled: Boolean,
    bot: BotStatus?,
    draft: CharSequence,
    attachmentCount: Int,
    running: Boolean,
    queuedCount: Int,
    voiceActive: Boolean,
    latestVisibleMessage: ChatMessage?,
): String {
    if (!enabled) return ""
    if (draft.isNotEmpty() || attachmentCount > 0 || voiceActive) return ""
    if (bot == null || running || bot.isBusy || bot.compacting || queuedCount > 0 || (bot.queued ?: 0) > 0) return ""
    val pred = bot.composerPrediction ?: return ""
    val text = pred.text.trim()
    if (text.isEmpty()) return ""

    val predSid = pred.sessionId?.trim().orEmpty()
    val activeSid = bot.session?.id?.trim().orEmpty()
    if (predSid.isNotEmpty() && activeSid.isNotEmpty() && predSid != activeSid) {
        return ""
    }

    if (latestVisibleMessage != null) {
        if (latestVisibleMessage.role != "assistant") return ""
        val predMsgId = pred.messageId?.trim().orEmpty()
        if (predMsgId.isNotEmpty() && latestVisibleMessage.id.isNotEmpty() && latestVisibleMessage.id != predMsgId) {
            return ""
        }
    }

    return text
}

internal fun shouldShowComposerPredictionBgModelHint(
    allowComposerPrediction: Boolean,
    settings: SettingsData?,
    bot: BotStatus?,
    draft: CharSequence,
    attachmentCount: Int,
    running: Boolean,
    queuedCount: Int,
    voiceActive: Boolean,
    pendingForward: Boolean,
    latestVisibleMessage: ChatMessage?,
    dismissed: Boolean,
): Boolean {
    if (!allowComposerPrediction || dismissed || pendingForward) return false
    if (settings == null || settings.composerPredictionsEnabled == false) return false
    if (isBackgroundModelConfigured(settings.backgroundModel)) return false
    if (draft.isNotEmpty() || attachmentCount > 0 || voiceActive) return false
    if (bot == null || running || bot.isBusy || bot.compacting || queuedCount > 0 || (bot.queued ?: 0) > 0) return false
    if (!bot.composerPrediction?.text.isNullOrBlank()) return false
    return latestVisibleMessage?.role == "assistant"
}

internal fun recordComposerPredictionEpoch(
    botId: String,
    epoch: Long,
    epochs: MutableMap<String, Long>,
) {
    val bid = botId.trim()
    if (bid.isEmpty() || epoch <= 0L) return
    val cur = epochs[bid] ?: 0L
    if (epoch > cur) {
        epochs[bid] = epoch
    }
}

internal fun reconcileBotComposerPrediction(
    bot: BotStatus,
    epochs: MutableMap<String, Long>,
): BotStatus {
    val bid = bot.id.trim()
    val pred = bot.composerPrediction ?: return bot
    if (bid.isEmpty()) return bot
    val tracked = epochs[bid] ?: 0L
    if (pred.epoch > 0L && tracked > 0L && pred.epoch < tracked) {
        return bot.copy(composerPrediction = null)
    }
    if (pred.epoch > tracked) {
        epochs[bid] = pred.epoch
    }
    return bot
}

internal fun reconcileBotsComposerPredictions(
    bots: List<BotStatus>,
    epochs: MutableMap<String, Long>,
): List<BotStatus> {
    var changed = false
    val out = bots.map { b ->
        val r = reconcileBotComposerPrediction(b, epochs)
        if (r !== b) changed = true
        r
    }
    return if (changed) out else bots
}

internal fun optimisticClearComposerPrediction(
    bots: List<BotStatus>,
    botId: String,
    epochs: MutableMap<String, Long>,
): List<BotStatus> {
    val bid = botId.trim()
    if (bid.isEmpty()) return bots
    val idx = bots.indexOfFirst { it.id == bid }
    if (idx < 0) return bots
    val curBot = bots[idx]
    val curEpoch = maxOf(curBot.composerPrediction?.epoch ?: 0L, epochs[bid] ?: 0L)
    if (curEpoch > 0L) {
        epochs[bid] = curEpoch + 1L
    }
    if (curBot.composerPrediction == null) return bots
    return bots.toMutableList().apply {
        this[idx] = curBot.copy(composerPrediction = null)
    }
}

internal fun applyComposerPredictionEvent(
    bots: List<BotStatus>,
    pred: ComposerPrediction,
    epochs: MutableMap<String, Long>? = null,
): List<BotStatus> {
    val bid = pred.botId.trim()
    if (bid.isEmpty()) return bots
    val idx = bots.indexOfFirst { it.id == bid }
    if (idx < 0) return bots
    val curBot = bots[idx]
    val curEpoch = maxOf(curBot.composerPrediction?.epoch ?: 0L, epochs?.get(bid) ?: 0L)
    if (pred.epoch > 0L && curEpoch > 0L && pred.epoch < curEpoch) {
        return bots
    }
    if (epochs != null && pred.epoch > curEpoch) {
        epochs[bid] = pred.epoch
    }
    val trimmed = pred.text.trim()
    val nextPred = if (trimmed.isEmpty()) {
        null
    } else {
        pred.copy(botId = bid, text = trimmed)
    }
    if (curBot.composerPrediction == nextPred) return bots
    return bots.toMutableList().apply {
        this[idx] = curBot.copy(composerPrediction = nextPred)
    }
}

internal fun clearStaleComposerPredictionOnMessage(
    bots: List<BotStatus>,
    msg: ChatMessage,
): List<BotStatus> {
    if (msg.role == "internal" || msg.role == "context_rotation") return bots
    val bid = msg.botId?.trim().orEmpty()
    if (bid.isEmpty()) return bots
    val idx = bots.indexOfFirst { it.id == bid }
    if (idx < 0) return bots
    val curBot = bots[idx]
    val pred = curBot.composerPrediction ?: return bots
    if (msg.role == "assistant" && !pred.messageId.isNullOrEmpty() && pred.messageId == msg.id) {
        return bots
    }
    return bots.toMutableList().apply {
        this[idx] = curBot.copy(composerPrediction = null)
    }
}
