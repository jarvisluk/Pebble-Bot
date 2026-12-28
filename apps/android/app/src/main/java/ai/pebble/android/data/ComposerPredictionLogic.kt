package ai.pebble.android.data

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

internal fun applyComposerPredictionEvent(
    bots: List<BotStatus>,
    pred: ComposerPrediction,
): List<BotStatus> {
    val bid = pred.botId.trim()
    if (bid.isEmpty()) return bots
    val idx = bots.indexOfFirst { it.id == bid }
    if (idx < 0) return bots
    val curBot = bots[idx]
    val curEpoch = curBot.composerPrediction?.epoch ?: 0L
    if (pred.epoch > 0L && curEpoch > 0L && pred.epoch < curEpoch) {
        return bots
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
