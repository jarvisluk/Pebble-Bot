package ai.pebble.android.data

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

internal const val COMPOSER_PREDICTION_DEBOUNCE_MS = 350L
internal const val CAP_COMPOSER_PREDICTION_TRIGGER = "composer_prediction.trigger"
private const val MAX_COMPOSER_PREDICTION_DEDUP_ENTRIES = 500

internal data class ComposerPredictionTriggerKey(
    val botId: String,
    val sessionId: String,
    val messageId: String,
)

internal fun isBackgroundModelConfigured(cfg: BackgroundModelConfig?): Boolean {
    if (cfg == null) return false
    return cfg.configured || !cfg.effectiveLabel.isNullOrBlank()
}

internal fun isPendingInteractiveChatCard(card: ChatCard?): Boolean {
    if (card == null) return false
    val status = card.status.trim()
    if (status.isNotEmpty() && status != "pending") return false
    return !card.actions.isNullOrEmpty() ||
        !card.options.isNullOrEmpty() ||
        !card.settings.isNullOrEmpty() ||
        !card.items.isNullOrEmpty()
}

internal fun hasPendingNextSteps(msg: ChatMessage?): Boolean {
    val ns = msg?.nextSteps ?: return false
    return ns.options.isNotEmpty() && ns.selectedOptionId.trim().isEmpty()
}

internal fun hasPendingChatCardInCurrentTurn(
    messages: List<ChatMessage>?,
    sessionId: String?,
): Boolean {
    if (messages.isNullOrEmpty()) return false
    val sid = sessionId?.trim().orEmpty()
    for (i in messages.lastIndex downTo 0) {
        val m = messages[i]
        if (m.role == "internal" || m.role == "context_rotation") continue
        val msgSid = m.sessionId?.trim().orEmpty()
        if (sid.isNotEmpty() && msgSid.isNotEmpty() && msgSid != sid) continue
        if (m.role == "user") break
        if (m.role == "card" && isPendingInteractiveChatCard(m.card)) {
            return true
        }
    }
    return false
}

internal fun hasPendingComposerPredictionInteraction(
    botId: String,
    sessionId: String?,
    messages: List<ChatMessage>?,
    latestVisibleMessage: ChatMessage?,
    approvals: List<PendingApproval>,
    questions: List<PendingQuestion>,
    secrets: List<PendingSecretRequest>,
    takeovers: List<TakeoverRequest>,
): Boolean {
    val bid = botId.trim()
    if (bid.isNotEmpty()) {
        if (approvals.any { it.botId.trim() == bid }) return true
        if (questions.any { it.botId.trim() == bid }) return true
        if (secrets.any { it.botId.trim() == bid }) return true
        if (takeovers.any { it.botId?.trim() == bid }) return true
    }
    if (latestVisibleMessage?.role == "card" && isPendingInteractiveChatCard(latestVisibleMessage.card)) {
        return true
    }
    if (hasPendingNextSteps(latestVisibleMessage)) return true
    return hasPendingChatCardInCurrentTurn(messages, sessionId)
}

internal fun clearComposerPredictionForBots(
    bots: List<BotStatus>,
    botIds: Collection<String>,
): List<BotStatus> {
    val targets = botIds.mapNotNull { it.trim().takeIf { id -> id.isNotEmpty() } }.toHashSet()
    if (targets.isEmpty()) return bots
    var copy: MutableList<BotStatus>? = null
    for (i in bots.indices) {
        val b = bots[i]
        if (b.composerPrediction == null || b.id !in targets) continue
        if (copy == null) copy = bots.toMutableList()
        copy[i] = b.copy(composerPrediction = null)
    }
    return copy ?: bots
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

internal fun resolveLatestVisibleMessageForPrediction(
    messages: List<ChatMessage>?,
    botLastMessage: ChatMessage?,
): ChatMessage? {
    val fromList = findLatestVisibleMessage(messages)
    val candidateLast = botLastMessage?.takeIf {
        it.role != "internal" && it.role != "context_rotation"
    }
    if (fromList == null) return candidateLast
    if (candidateLast == null || candidateLast.id.isBlank() || candidateLast.id == fromList.id) {
        return fromList
    }
    val listTs = parseIsoInstant(fromList.createdAt)?.toEpochMilli()
    val lastTs = parseIsoInstant(candidateLast.createdAt)?.toEpochMilli()
    return if (listTs != null && lastTs != null && lastTs > listTs) {
        candidateLast
    } else {
        fromList
    }
}

internal fun resolveComposerPredictionSessionId(
    bot: BotStatus?,
    latestVisibleMessage: ChatMessage?,
): String {
    return bot?.session?.id?.trim()?.takeIf { it.isNotEmpty() }
        ?: bot?.session?.sessionId?.trim()?.takeIf { it.isNotEmpty() }
        ?: latestVisibleMessage?.sessionId?.trim()?.takeIf { it.isNotEmpty() }
        ?: ""
}

internal fun hasMatchingComposerPrediction(
    bot: BotStatus?,
    key: ComposerPredictionTriggerKey,
): Boolean {
    val pred = bot?.composerPrediction ?: return false
    if (pred.text.trim().isEmpty()) return false
    val predSid = pred.sessionId?.trim().orEmpty()
    if (key.sessionId.isNotEmpty() && predSid.isNotEmpty() && predSid != key.sessionId) {
        return false
    }
    val predMsgId = pred.messageId?.trim().orEmpty()
    return predMsgId.isNotEmpty() && predMsgId == key.messageId
}

internal fun resolveComposerPredictionTriggerCandidate(
    isConnected: Boolean,
    isChatVisible: Boolean,
    inForeground: Boolean,
    settings: SettingsData?,
    bot: BotStatus?,
    draftEmpty: Boolean,
    attachmentCount: Int,
    pendingForward: Boolean,
    running: Boolean,
    queuedCount: Int,
    voiceActive: Boolean,
    latestVisibleMessage: ChatMessage?,
    hasPendingInteraction: Boolean = false,
): ComposerPredictionTriggerKey? {
    if (!isConnected || !isChatVisible || !inForeground) return null
    if (settings == null || settings.composerPredictionsEnabled == false) return null
    if (!draftEmpty || attachmentCount > 0 || pendingForward || voiceActive || hasPendingInteraction) return null
    if (bot == null || running || bot.isBusy || bot.compacting || queuedCount > 0 || (bot.queued ?: 0) > 0) return null
    val bid = bot.id.trim()
    if (bid.isEmpty()) return null
    val msg = latestVisibleMessage ?: return null
    if (msg.role != "assistant") return null
    if (hasPendingNextSteps(msg)) return null
    val msgId = msg.id.trim()
    if (msgId.isEmpty() || msgId.startsWith("local_")) return null
    val msgText = msg.body.trim()
    if (msgText.isEmpty() || msgText.equals("NO_REPLY", ignoreCase = true)) return null
    val activeSid = bot.session?.id?.trim()?.takeIf { it.isNotEmpty() }
        ?: bot.session?.sessionId?.trim()?.takeIf { it.isNotEmpty() }
        ?: ""
    val msgSid = msg.sessionId?.trim().orEmpty()
    if (activeSid.isNotEmpty() && msgSid.isNotEmpty() && msgSid != activeSid) {
        return null
    }
    val effectiveSid = activeSid.ifEmpty { msgSid }
    val key = ComposerPredictionTriggerKey(botId = bid, sessionId = effectiveSid, messageId = msgId)
    if (hasMatchingComposerPrediction(bot, key)) return null
    return key
}

internal fun isTransientComposerPredictionSkip(resp: ComposerPredictionTriggerResp): Boolean {
    if (!resp.status.equals("skipped", ignoreCase = true)) return false
    val reason = resp.reason?.trim()?.lowercase().orEmpty()
    return reason == "busy" ||
        reason == "compacting" ||
        reason == "queued" ||
        reason == "generating" ||
        reason == "turn_active" ||
        reason == "peer_unreachable"
}

internal class ComposerPredictionTriggerController(
    private val debounceMs: Long = COMPOSER_PREDICTION_DEBOUNCE_MS,
    private val maxTrackedKeys: Int = MAX_COMPOSER_PREDICTION_DEDUP_ENTRIES,
    private val nowMs: () -> Long = { System.nanoTime() / 1_000_000L },
) {
    private val triggeredKeys = LinkedHashSet<ComposerPredictionTriggerKey>()
    private val dismissedKeys = LinkedHashSet<ComposerPredictionTriggerKey>()
    private val inFlightKeys = HashSet<ComposerPredictionTriggerKey>()
    private var pendingJob: Job? = null
    private var pendingKey: ComposerPredictionTriggerKey? = null
    private var pendingOwner: Any? = null
    private var activeOwner: Any? = null
    private var activeBotId: String? = null
    private var activeSinceMs: Long = 0L
    private var lastDraftWasNonEmpty: Boolean = false

    private fun trimSet(set: LinkedHashSet<ComposerPredictionTriggerKey>) {
        if (set.size <= maxTrackedKeys) return
        val it = set.iterator()
        while (set.size > maxTrackedKeys && it.hasNext()) {
            it.next()
            it.remove()
        }
    }

    private fun markTriggered(key: ComposerPredictionTriggerKey) {
        triggeredKeys.remove(key)
        triggeredKeys.add(key)
        trimSet(triggeredKeys)
    }

    private fun markDismissedKey(key: ComposerPredictionTriggerKey) {
        dismissedKeys.remove(key)
        dismissedKeys.add(key)
        trimSet(dismissedKeys)
    }

    fun isDismissed(key: ComposerPredictionTriggerKey): Boolean = key in dismissedKeys

    fun isTriggered(key: ComposerPredictionTriggerKey): Boolean = key in triggeredKeys

    fun cancelPending(botId: String? = null) {
        val clean = botId?.trim().orEmpty()
        if (clean.isEmpty() || pendingKey?.botId == clean) {
            pendingJob?.cancel()
            pendingJob = null
            pendingKey = null
            pendingOwner = null
        }
    }

    fun onForegroundLost() {
        cancelPending()
        activeOwner = null
        activeBotId = null
        activeSinceMs = 0L
        lastDraftWasNonEmpty = false
    }

    fun onChatDisposed(owner: Any, botId: String) {
        val clean = botId.trim()
        if (pendingOwner === owner || (clean.isNotEmpty() && pendingKey?.botId == clean && activeOwner === owner)) {
            cancelPending()
        }
        if (activeOwner === owner) {
            activeOwner = null
            activeBotId = null
            activeSinceMs = 0L
            lastDraftWasNonEmpty = false
        }
    }

    fun onBotRemoved(botId: String) {
        val clean = botId.trim()
        if (clean.isEmpty()) return
        cancelPending(clean)
        triggeredKeys.removeAll { it.botId == clean }
        dismissedKeys.removeAll { it.botId == clean }
        inFlightKeys.removeAll { it.botId == clean }
        if (activeBotId == clean) {
            activeOwner = null
            activeBotId = null
            activeSinceMs = 0L
            lastDraftWasNonEmpty = false
        }
    }

    fun clearTriggeredForReevaluation() {
        cancelPending()
        triggeredKeys.clear()
    }

    fun resetAll() {
        cancelPending()
        triggeredKeys.clear()
        dismissedKeys.clear()
        inFlightKeys.clear()
        activeOwner = null
        activeBotId = null
        activeSinceMs = 0L
        lastDraftWasNonEmpty = false
    }

    fun recordDismissed(
        botId: String,
        prediction: ComposerPrediction?,
        bot: BotStatus?,
        latestVisibleMessage: ChatMessage?,
    ) {
        val cleanBot = botId.trim()
        if (cleanBot.isEmpty()) return
        cancelPending(cleanBot)
        val fallbackSid = resolveComposerPredictionSessionId(bot, latestVisibleMessage)
        val predMsgId = prediction?.messageId?.trim().orEmpty()
        if (predMsgId.isNotEmpty()) {
            val predSid = prediction?.sessionId?.trim()?.takeIf { it.isNotEmpty() } ?: fallbackSid
            markDismissedKey(ComposerPredictionTriggerKey(cleanBot, predSid, predMsgId))
        }
        if (latestVisibleMessage != null && latestVisibleMessage.role == "assistant") {
            val latestId = latestVisibleMessage.id.trim()
            if (latestId.isNotEmpty() && !latestId.startsWith("local_")) {
                val activeSid = resolveComposerPredictionSessionId(bot, latestVisibleMessage)
                markDismissedKey(ComposerPredictionTriggerKey(cleanBot, activeSid, latestId))
            }
        }
    }

    fun observeAndSchedule(
        owner: Any,
        botId: String,
        isActive: Boolean,
        draftEmpty: Boolean,
        candidate: ComposerPredictionTriggerKey?,
        scope: CoroutineScope,
        canStillTrigger: (ComposerPredictionTriggerKey) -> Boolean,
        executeTrigger: suspend (ComposerPredictionTriggerKey) -> ComposerPredictionTriggerResp?,
        onResponse: (ComposerPredictionTriggerKey, ComposerPredictionTriggerResp) -> Unit,
    ) {
        val cleanBot = botId.trim()
        if (!isActive || cleanBot.isEmpty()) {
            if (pendingOwner === owner) {
                cancelPending()
            }
            if (activeOwner === owner) {
                activeOwner = null
                activeBotId = null
                activeSinceMs = 0L
                lastDraftWasNonEmpty = false
            }
            return
        }

        val now = nowMs()
        val sameActiveVisit = activeOwner === owner && activeBotId == cleanBot
        if (!sameActiveVisit) {
            cancelPending()
            activeOwner = owner
            activeBotId = cleanBot
            activeSinceMs = now
            lastDraftWasNonEmpty = !draftEmpty
        }

        val prevDraftNonEmpty = lastDraftWasNonEmpty
        lastDraftWasNonEmpty = !draftEmpty

        if (candidate == null) {
            if (pendingOwner === owner) {
                cancelPending()
            }
            return
        }

        if (candidate in dismissedKeys || candidate in triggeredKeys || candidate in inFlightKeys) {
            if (pendingOwner === owner && pendingKey != candidate) {
                cancelPending()
            }
            return
        }

        if (pendingJob?.isActive == true && pendingKey == candidate && pendingOwner === owner) {
            return
        }

        cancelPending()

        val elapsedSinceActive = (now - activeSinceMs).coerceAtLeast(0L)
        val isImmediateLiveCompletion = sameActiveVisit && elapsedSinceActive >= debounceMs && !prevDraftNonEmpty
        val delayMs = if (isImmediateLiveCompletion) 0L else debounceMs

        pendingKey = candidate
        pendingOwner = owner
        pendingJob = scope.launch {
            var markedInFlight = false
            try {
                if (delayMs > 0L) {
                    delay(delayMs)
                }
                if (pendingOwner !== owner || pendingKey != candidate) return@launch
                if (candidate in dismissedKeys || candidate in triggeredKeys || candidate in inFlightKeys) return@launch
                if (!canStillTrigger(candidate)) return@launch

                inFlightKeys.add(candidate)
                markedInFlight = true
                val resp = executeTrigger(candidate) ?: return@launch
                if (candidate !in dismissedKeys) {
                    onResponse(candidate, resp)
                }
                if (!isTransientComposerPredictionSkip(resp)) {
                    markTriggered(candidate)
                }
            } catch (ce: CancellationException) {
                throw ce
            } finally {
                if (markedInFlight) {
                    inFlightKeys.remove(candidate)
                }
                if (pendingOwner === owner && pendingKey == candidate) {
                    pendingJob = null
                    pendingKey = null
                    pendingOwner = null
                }
            }
        }
    }
}

internal fun shouldAcceptComposerPredictionOnTab(
    isComposing: Boolean,
    shiftPressed: Boolean,
    ctrlPressed: Boolean,
    metaPressed: Boolean,
    autocompleteOpen: Boolean,
    draftEmpty: Boolean,
    ghostPrediction: String,
): Boolean {
    if (isComposing || shiftPressed || ctrlPressed || metaPressed || autocompleteOpen) return false
    return draftEmpty && ghostPrediction.isNotEmpty()
}

internal fun shouldDismissComposerPredictionOnEscape(
    isComposing: Boolean,
    autocompleteOpen: Boolean,
    hasPendingForwardOrReply: Boolean,
    draftEmpty: Boolean,
    ghostPrediction: String,
): Boolean {
    if (isComposing || autocompleteOpen || hasPendingForwardOrReply) return false
    return draftEmpty && ghostPrediction.isNotEmpty()
}

internal fun shouldHandleComposerEnterKey(
    isComposing: Boolean,
    shiftPressed: Boolean,
    autocompleteOpen: Boolean,
): Boolean {
    return !isComposing && !shiftPressed && !autocompleteOpen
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
    hasPendingInteraction: Boolean = false,
    isComposing: Boolean = false,
): String {
    if (!enabled) return ""
    if (draft.isNotEmpty() || isComposing || attachmentCount > 0 || voiceActive || hasPendingInteraction) return ""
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
        if (latestVisibleMessage.role != "assistant" || hasPendingNextSteps(latestVisibleMessage)) return ""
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
    isComposing: Boolean = false,
): Boolean {
    if (!allowComposerPrediction || dismissed || pendingForward) return false
    if (settings == null || settings.composerPredictionsEnabled == false) return false
    if (isBackgroundModelConfigured(settings.backgroundModel)) return false
    if (draft.isNotEmpty() || isComposing || attachmentCount > 0 || voiceActive) return false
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
