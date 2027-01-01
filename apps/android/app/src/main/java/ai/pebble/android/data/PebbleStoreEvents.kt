package ai.pebble.android.data
import ai.pebble.android.i18n.L; import ai.pebble.android.notify.NotificationHelper; import kotlinx.coroutines.delay; import kotlinx.coroutines.launch; import kotlinx.serialization.json.JsonArray; import kotlinx.serialization.json.JsonObject; import kotlinx.serialization.json.JsonPrimitive; import kotlinx.serialization.json.decodeFromJsonElement; import kotlinx.serialization.json.longOrNull
private const val SYNC_MERGED_REFRESH_COOLDOWN_MS = 1000L
private fun PebbleStore.scheduleCoalescedRefresh(
    seq: Int,
    getLastMs: () -> Long,
    setLastMs: (Long) -> Unit,
    getJob: () -> kotlinx.coroutines.Job?,
    setJob: (kotlinx.coroutines.Job?) -> Unit,
    action: suspend kotlinx.coroutines.CoroutineScope.(nowMs: Long) -> Unit,
) {
    val now = android.os.SystemClock.elapsedRealtime()
    val elapsed = now - getLastMs()
    if (elapsed >= SYNC_MERGED_REFRESH_COOLDOWN_MS) {
        getJob()?.cancel()
        setJob(null)
        setLastMs(now)
        scope.launch {
            if (seq != connSeq) return@launch
            action(now)
        }
        return
    }
    if (getJob()?.isActive == true) return
    val waitMs = (SYNC_MERGED_REFRESH_COOLDOWN_MS - elapsed).coerceAtLeast(1L)
    setJob(
        scope.launch {
            delay(waitMs)
            setJob(null)
            if (seq != connSeq) return@launch
            val firedAt = android.os.SystemClock.elapsedRealtime()
            setLastMs(firedAt)
            action(firedAt)
        },
    )
}
private fun PebbleStore.launchSettingsRefreshIfCooledDown(
    nowMs: Long,
    coroutineScope: kotlinx.coroutines.CoroutineScope,
) {
    if (nowMs - lastSettingsRefreshMs < SYNC_MERGED_REFRESH_COOLDOWN_MS) return
    lastSettingsRefreshMs = nowMs
    coroutineScope.launch { runCatching { loadSettings() } }
}
private fun PebbleStore.scheduleSyncMergedRefresh(seq: Int) {
    scheduleCoalescedRefresh(
        seq = seq,
        getLastMs = { lastSyncMergedRefreshMs },
        setLastMs = { lastSyncMergedRefreshMs = it },
        getJob = { syncMergedRefreshJob },
        setJob = { syncMergedRefreshJob = it },
    ) { nowMs ->
        launchSettingsRefreshIfCooledDown(nowMs, this)
        launch { runCatching { fetchClusterStatus() } }
    }
}
private fun PebbleStore.scheduleSettingsRefresh(seq: Int) {
    scheduleCoalescedRefresh(
        seq = seq,
        getLastMs = { lastSettingsRefreshMs },
        setLastMs = { lastSettingsRefreshMs = it },
        getJob = { settingsRefreshJob },
        setJob = { settingsRefreshJob = it },
    ) {
        launch { runCatching { loadSettings() } }
        launch { runCatching { refreshBots() } }
    }
}
private fun PebbleStore.scheduleClusterStatusRefresh(seq: Int) {
    scheduleCoalescedRefresh(
        seq = seq,
        getLastMs = { lastClusterStatusRefreshMs },
        setLastMs = { lastClusterStatusRefreshMs = it },
        getJob = { clusterStatusRefreshJob },
        setJob = { clusterStatusRefreshJob = it },
    ) {
        runCatching { fetchClusterStatus() }
    }
}
internal fun PebbleStore.startStreamImpl(url: String, tok: String) {
    val seq = connSeq; sseGen += 1; invalidateSyncedMessages()
    stream.start(
        scope = scope,
        base = url,
        token = tok,
        clientId = presenceClientId,
        onStatus = { ok -> if (seq != connSeq) return@start; if (!ok) { sseGen += 1; invalidateSyncedMessages() }; online = ok; if (ok) { syncPresenceImpl(force = true) } },
        onUnauthorized = { err ->
            if (seq != connSeq) return@start
            sseGen += 1
            invalidateSyncedMessages()
            handleRuntimeUnauthorized(seq = seq, usedToken = tok, error = err)
        },
        onResyncNeeded = { if (seq != connSeq) return@start; requestResyncSnapshot(url, tok, seq) },
        onConsecutiveFailure = { failures, idleTimedOut ->
            if (seq != connSeq) return@start
            val nowMs = android.os.SystemClock.elapsedRealtime()
            if (!ForegroundFailoverPolicy.shouldTriggerFailover(
                    consecutiveFailures = failures,
                    idleTimedOut = idleTimedOut,
                    inForeground = inForeground,
                    hasActiveServer = activeServer != null,
                    lastFailoverAtMs = lastSilentFailoverAtMs,
                    nowMs = nowMs,
                )
            ) {
                return@start
            }
            lastSilentFailoverAtMs = nowMs
            activeServer?.let { active ->
                val storeHints = ProfileRouteHintsStore.forPrefs(prefs)
                storeHints.invalidateWinner(active.id)
                val deadHostId = serverInfo?.hostId?.trim().orEmpty()
                if (deadHostId.isNotEmpty()) {
                    storeHints.demotePeer(active.id, deadHostId, cooldownMs = 20_000L)
                }
            }
            scope.launch {
                if (seq != connSeq) return@launch
                reconnect(silent = true)
            }
        },
        onEvent = { type, payload -> if (seq != connSeq) return@start; handleEvent(type, payload, url, tok, seq) },
    )
}
internal fun PebbleStore.appendTaskToolStep(taskId: String, p: JsonObject) { val current = taskEvents[taskId].orEmpty(); val next = mergeTaskToolEvent(current, taskId, p); if (next !== current) { taskEvents[taskId] = next } }
internal inline fun <T> insertBySeqOrdered(
    existing: List<T>?,
    item: T,
    replaceOnDuplicate: Boolean,
    crossinline seqOf: (T) -> Long,
): List<T> {
    if (existing.isNullOrEmpty()) return listOf(item)
    val itemSeq = seqOf(item)
    val lastSeq = seqOf(existing[existing.size - 1])
    if (itemSeq > lastSeq) {
        val out = ArrayList<T>(existing.size + 1)
        out.addAll(existing)
        out.add(item)
        return out
    }
    var lo = 0
    var hi = existing.size - 1
    while (lo <= hi) {
        val mid = (lo + hi) ushr 1
        val midSeq = seqOf(existing[mid])
        when {
            midSeq < itemSeq -> lo = mid + 1
            midSeq > itemSeq -> hi = mid - 1
            else -> {
                if (!replaceOnDuplicate || existing[mid] == item) return existing
                val out = ArrayList<T>(existing.size)
                out.addAll(existing)
                out[mid] = item
                return out
            }
        }
    }
    val out = ArrayList<T>(existing.size + 1)
    out.addAll(existing)
    out.add(lo, item)
    return out
}
internal fun recentToolsForTurn(turn: LiveTurn?, fallbackTool: String? = null): List<String> {
    val steps = turn?.steps
    if (!steps.isNullOrEmpty()) {
        var sorted = true
        for (i in 1 until steps.size) {
            if (steps[i].seq < steps[i - 1].seq) { sorted = false; break }
        }
        if (sorted) {
            val out = ArrayList<String>(5)
            fun prepend(raw: String?): Boolean {
                val t = raw?.trim().orEmpty()
                if (t.isEmpty()) return false
                val compact = if (t.length > 32) t.take(31) + "…" else t
                if (out.isEmpty() || out[out.size - 1] != compact) {
                    out.add(compact)
                    if (out.size >= 5) return true
                }
                return false
            }
            if (!prepend(fallbackTool) && !prepend(turn.lastTool)) {
                for (i in steps.lastIndex downTo 0) {
                    if (prepend(steps[i].tool)) break
                }
            }
            if (out.size > 1) out.reverse()
            return out
        }
        val out = ArrayList<String>(6)
        fun append(raw: String?) {
            val t = raw?.trim().orEmpty()
            if (t.isEmpty()) return
            val compact = if (t.length > 32) t.take(31) + "…" else t
            if (out.isEmpty() || out[out.size - 1] != compact) {
                out.add(compact)
                if (out.size > 5) out.removeAt(0)
            }
        }
        val ordered = steps.sortedBy { it.seq }
        for (s in ordered) append(s.tool)
        append(turn.lastTool)
        append(fallbackTool)
        return out
    }
    val out = ArrayList<String>(2)
    val t1 = turn?.lastTool?.trim().orEmpty()
    if (t1.isNotEmpty()) out.add(if (t1.length > 32) t1.take(31) + "…" else t1)
    val t2 = fallbackTool?.trim().orEmpty()
    if (t2.isNotEmpty()) {
        val c2 = if (t2.length > 32) t2.take(31) + "…" else t2
        if (out.isEmpty() || out[out.size - 1] != c2) out.add(c2)
    }
    return out
}
internal fun PebbleStore.syncBotActivityNotification(botId: String, preferredCloneTaskId: String? = null, completedSteps: Int = 0, completedSummary: String? = null, immediate: Boolean = true) {
    if (botId.isBlank()) return; val botIdx = botIndexOf(botId); val bot = bots.getOrNull(botIdx); val botName = bot?.displayName ?: botId
    val plan = cloneActivity.resolveNotificationPlan(
        botId = botId,
        inForeground = inForeground,
        compacting = bot?.compacting == true,
        mainTool = tools[botId],
        mainSteps = botSteps[botId] ?: 0,
        preferredCloneTaskId = preferredCloneTaskId,
        summaryProvider = {
            val custom = completedSummary?.trim().orEmpty()
            val preview = last[botId]?.let { formatLastMessagePreview(it) { key -> L.t(key) } }.orEmpty()
            when {
                custom.isNotEmpty() -> custom.take(90)
                preview.isNotEmpty() -> preview.take(90)
                completedSteps == 1 -> L.t("notifStepDoneOne")
                completedSteps > 1 -> L.t("notifStepsDone", mapOf("n" to completedSteps))
                else -> ""
            }
        },
        translate = { key, vars -> L.t(key, vars) },
    )
    when (plan) {
        is BotActivityNotificationPlan.Update -> {
            val nowMs = android.os.SystemClock.elapsedRealtime()
            val waitMs = botNotifThrottle.checkDelayMs(botId, nowMs, immediate = immediate)
            if (waitMs > 0L) {
                if (!preferredCloneTaskId.isNullOrBlank()) {
                    pendingNotifCloneTaskIds[botId] = preferredCloneTaskId
                }
                if (botNotifFlushJobs[botId]?.isActive != true) {
                    val seq = connSeq
                    botNotifFlushJobs[botId] = scope.launch {
                        delay(waitMs)
                        botNotifFlushJobs.remove(botId)
                        if (seq != connSeq) return@launch
                        botNotifThrottle.onTrailingFired(botId, android.os.SystemClock.elapsedRealtime())
                        val nextCloneTaskId = pendingNotifCloneTaskIds.remove(botId)
                        syncBotActivityNotification(botId, preferredCloneTaskId = nextCloneTaskId, immediate = true)
                    }
                }
                return
            }
            botNotifFlushJobs.remove(botId)?.cancel()
            pendingNotifCloneTaskIds.remove(botId)
            val turn = liveTurns[botId] ?: bot?.liveTurn
            NotificationHelper.updateBotActivity(context = appContext, botId = botId, botName = botName, statusText = plan.statusText, stepCount = plan.stepCount, showInterruptAction = plan.showInterruptAction, botAvatar = bot?.avatar, botColor = bot?.color, botIndex = botIdx, recentTools = recentToolsForTurn(turn, if (plan.showInterruptAction) tools[botId] else null))
        }
        is BotActivityNotificationPlan.End -> {
            botNotifFlushJobs.remove(botId)?.cancel()
            pendingNotifCloneTaskIds.remove(botId)
            botNotifThrottle.clear(botId)
            NotificationHelper.endBotActivity(context = appContext, botId = botId, botName = botName, summary = plan.summary, notify = activeChat != botId, botAvatar = bot?.avatar, botColor = bot?.color, botIndex = botIdx)
        }
        BotActivityNotificationPlan.Cancel -> {
            botNotifFlushJobs.remove(botId)?.cancel()
            pendingNotifCloneTaskIds.remove(botId)
            botNotifThrottle.clear(botId)
            NotificationHelper.cancelBotActivity(appContext, botId)
        }
        BotActivityNotificationPlan.None -> Unit
    }
}
internal fun decodeTakeoverEventItems(payload: JsonObject): List<TakeoverRequest> {
    val arr = payload["items"] as? JsonArray ?: return emptyList()
    return runCatching { HubJson.decodeFromJsonElement<List<TakeoverRequest>>(arr) }.getOrDefault(emptyList())
}
internal fun formatTakeoverSubBotLabel(task: BotTask?, taskId: String?): String? {
    val alias = task?.alias?.trim()?.removePrefix("@")?.trim().orEmpty()
    if (alias.isNotEmpty()) return "@$alias"
    val title = task?.title?.trim().orEmpty()
    if (title.isNotEmpty()) return title
    val tid = taskId?.trim().orEmpty()
    return tid.ifEmpty { null }
}
internal fun reconcileTakeoverNotificationDiff(
    activeIds: MutableSet<String>,
    items: List<TakeoverRequest>,
    notifyNew: Boolean,
    cancelAlert: (String) -> Unit,
    showAlert: (TakeoverRequest) -> Unit,
) {
    val nextIds = if (items.isEmpty()) emptySet() else HashSet<String>(items.size * 2).apply { for (i in items.indices) add(items[i].id) }
    if (activeIds.isNotEmpty()) {
        for (oldId in activeIds) {
            if (oldId !in nextIds) cancelAlert(oldId)
        }
    }
    if (notifyNew) {
        for (item in items) {
            if (item.id !in activeIds) showAlert(item)
        }
    }
    activeIds.clear()
    activeIds.addAll(nextIds)
}
internal fun PebbleStore.syncTakeoverStateAndNotifications(list: List<TakeoverRequest>, notifyNew: Boolean = true) {
    if (takeovers != list) takeovers = list
    reconcileTakeoverNotificationDiff(
        activeIds = activeTakeoverIds,
        items = list,
        notifyNew = notifyNew && !inForeground,
        cancelAlert = { oldId -> NotificationHelper.cancelTakeoverAlert(appContext, oldId) },
        showAlert = { item ->
            val botId = item.botId?.trim().orEmpty()
            val botIdx = if (botId.isNotEmpty()) botIndexOf(botId) else -1
            val botObj = bots.getOrNull(botIdx)
            val botName = item.botName?.trim().orEmpty().ifEmpty { botObj?.displayName ?: botId }
            val taskId = item.taskId?.trim().orEmpty()
            val matchedTask = if (taskId.isNotEmpty()) {
                (if (botId.isNotEmpty()) tasks[botId]?.firstOrNull { it.id == taskId } else null)
                    ?: tasks.values.firstNotNullOfOrNull { tList -> tList.firstOrNull { it.id == taskId } }
            } else {
                null
            }
            val taskLabel = formatTakeoverSubBotLabel(matchedTask, taskId)
            val targetName = ai.pebble.android.ui.desktop.StageStateOps.resolveTakeoverDeviceName(
                takeover = item,
                task = matchedTask,
                desktopTargets = desktopTargets,
                nodes = nodes,
                selfDeviceName = effectiveSelfDeviceName,
            )
            NotificationHelper.showTakeoverAlert(
                context = appContext,
                id = item.id,
                reason = item.reason.orEmpty(),
                target = item.target ?: "local",
                botId = botId.ifEmpty { null },
                botName = botName.ifEmpty { null },
                targetName = targetName.ifEmpty { item.targetName },
                taskId = taskId.ifEmpty { null },
                taskLabel = taskLabel,
                botAvatar = botObj?.avatar,
                botColor = botObj?.color,
                botIndex = botIdx,
            )
        },
    )
}
internal fun filterPendingWakeups(items: List<DeferredWakeup>): List<DeferredWakeup> {
    if (items.isEmpty()) return emptyList()
    var allPending = true
    for (i in items.indices) {
        val status = items[i].status
        if (status.isNotBlank() && status != "pending") {
            allPending = false
            break
        }
    }
    if (allPending) return items
    val out = ArrayList<DeferredWakeup>(items.size)
    for (i in items.indices) {
        val item = items[i]
        if (item.status.isBlank() || item.status == "pending") out.add(item)
    }
    return out
}
internal val LIVE_TURN_HANDOFF_PROBE_DELAYS_MS = longArrayOf(1200L, 2500L, 5000L, 10000L, 15000L)

internal fun isTerminalAssistantMessage(m: ChatMessage): Boolean =
    m.role == "assistant" && (
        (m.durationMs ?: 0.0) > 0.0 ||
            (m.generationDurationMs ?: 0.0) > 0.0 ||
            (m.costUsd ?: 0.0) > 0.0 ||
            (m.contextTokens ?: 0) > 0 ||
            (m.outputTokens ?: 0) > 0 ||
            !m.tools.isNullOrEmpty()
        )

internal fun parseTurnIdentityFromTurnId(turnId: String?): Pair<String, Int>? {
    val raw = turnId?.trim().orEmpty()
    if (raw.isEmpty()) return null
    val first = raw.indexOf(':')
    if (first <= 0) return null
    val second = raw.indexOf(':', first + 1)
    if (second <= first + 1) return null
    val sid = raw.substring(0, first)
    val turnNum = raw.substring(first + 1, second).toIntOrNull() ?: return null
    if (turnNum <= 0) return null
    return sid to turnNum
}

internal fun hasTerminalAssistantReplyForTurn(
    messages: List<ChatMessage>,
    sessionId: String?,
    turn: Int?,
    afterMessageId: String? = null,
    turnId: String? = null,
): Boolean {
    if (messages.isEmpty()) return false
    var effSid = sessionId?.trim().orEmpty()
    var effTurn = turn ?: 0
    if ((effSid.isEmpty() || effTurn <= 0) && !turnId.isNullOrEmpty()) {
        parseTurnIdentityFromTurnId(turnId)?.let { (parsedSid, parsedTurn) ->
            if (effSid.isEmpty()) effSid = parsedSid
            if (effTurn <= 0) effTurn = parsedTurn
        }
    }
    val afterId = afterMessageId?.trim().orEmpty()
    if (effTurn <= 0 && afterId.isEmpty()) return false
    val incomingSteerEpoch = parseTurnSteerEpoch(turnId)
    var anchorIdx = -1
    var unnumberedCandidateIdx = -1
    var steeredTurnCandidateIdx = -1
    for (i in messages.lastIndex downTo 0) {
        val m = messages[i]
        if (afterId.isNotEmpty() && m.id == afterId) {
            anchorIdx = i
            break
        }
        if (m.role == "context_rotation") break
        val mSid = m.sessionId?.trim().orEmpty()
        val sameOrUnscopedSession = effSid.isEmpty() || mSid.isEmpty() || mSid == effSid
        val mTurn = m.turn ?: 0
        if (effTurn > 0 && mTurn > 0 && mTurn < effTurn && sameOrUnscopedSession) {
            break
        }
        if (afterId.isEmpty() && incomingSteerEpoch > 0 && m.role == "user" && m.steered == true && sameOrUnscopedSession && (effTurn <= 0 || mTurn <= 0 || mTurn == effTurn)) {
            break
        }
        if (isTerminalAssistantMessage(m) && sameOrUnscopedSession) {
            if (effTurn > 0 && mTurn > 0) {
                if (mTurn == effTurn) {
                    if (incomingSteerEpoch > 0 && afterId.isNotEmpty()) {
                        if (steeredTurnCandidateIdx < 0) steeredTurnCandidateIdx = i
                    } else {
                        return true
                    }
                }
            } else if (afterId.isNotEmpty() && unnumberedCandidateIdx < 0) {
                unnumberedCandidateIdx = i
            }
        }
    }
    if (steeredTurnCandidateIdx >= 0) {
        return anchorIdx >= 0 && steeredTurnCandidateIdx > anchorIdx
    }
    return unnumberedCandidateIdx >= 0 && anchorIdx >= 0 && unnumberedCandidateIdx > anchorIdx
}

internal fun hasTerminalAssistantReplyForTurn(messages: List<ChatMessage>, liveTurn: LiveTurn?): Boolean {
    if (liveTurn == null) return false
    return hasTerminalAssistantReplyForTurn(
        messages = messages,
        sessionId = liveTurn.sessionId,
        turn = liveTurn.turn,
        afterMessageId = liveTurn.afterMessageId,
        turnId = liveTurn.turnId,
    )
}

internal fun hasTerminalAssistantReplyForEventPayload(
    messages: List<ChatMessage>,
    p: JsonObject,
    afterMessageIdFallbackKey: String? = null,
): Boolean {
    if (messages.isEmpty()) return false
    val turnId = p.strField("turnId").ifEmpty { null }
    val sessionId = p.strField("sessionId").ifEmpty { null }
    val turn = (p["turn"] as? JsonPrimitive)?.longOrNull?.toInt()
    val afterId = p.strField("afterMessageId").ifEmpty {
        afterMessageIdFallbackKey?.let { p.strField(it) }.orEmpty()
    }.ifEmpty { null }
    return hasTerminalAssistantReplyForTurn(
        messages = messages,
        sessionId = sessionId,
        turn = turn,
        afterMessageId = afterId,
        turnId = turnId,
    )
}

internal fun reconcileBotsAgainstTerminalReplies(
    bots: List<BotStatus>,
    messagesByBot: Map<String, List<ChatMessage>>,
): List<BotStatus> {
    if (bots.isEmpty() || messagesByBot.isEmpty()) return bots
    var out: ArrayList<BotStatus>? = null
    for (i in bots.indices) {
        val st = bots[i]
        if (st.isBusy && !st.compacting && st.liveTurn != null) {
            val botMsgs = messagesByBot[st.id]
            if (!botMsgs.isNullOrEmpty() && hasTerminalAssistantReplyForTurn(botMsgs, st.liveTurn)) {
                if (out == null) {
                    out = ArrayList(bots)
                }
                out[i] = st.copy(busy = false, liveTurn = null)
            }
        }
    }
    return out ?: bots
}

internal fun shouldConvergeBotIdleOnDurableReply(
    bot: BotStatus?,
    messages: List<ChatMessage>,
    activeLiveTurn: LiveTurn? = null,
    clearedLiveTurn: LiveTurn? = null,
    terminalMessage: ChatMessage? = null,
): Boolean {
    if (bot == null || !bot.isBusy || bot.compacting) return false
    if (activeLiveTurn != null && !hasDurableReplyForLiveTurn(messages, activeLiveTurn)) {
        return false
    }
    val botLive = bot.liveTurn
    if (botLive != null) {
        if (clearedLiveTurn != null && clearedLiveTurn.turnId.isNotEmpty() && botLive.turnId == clearedLiveTurn.turnId) {
            return true
        }
        return if (terminalMessage != null) {
            hasTerminalAssistantReplyForTurn(messages, botLive) ||
                hasTerminalAssistantReplyForTurn(listOf(terminalMessage), botLive)
        } else {
            hasDurableReplyForLiveTurn(messages, botLive)
        }
    }
    if (terminalMessage != null) {
        val mTurn = terminalMessage.turn ?: 0
        val sessTurn = bot.session?.turnCount ?: 0
        val mSid = terminalMessage.sessionId?.trim().orEmpty()
        val sessId = bot.session?.id?.trim().orEmpty().ifEmpty { bot.session?.sessionId?.trim().orEmpty() }
        val sameSession = mSid.isEmpty() || sessId.isEmpty() || mSid == sessId
        if (sameSession && mTurn > 0 && sessTurn > mTurn) {
            return false
        }
        return true
    }
    return clearedLiveTurn != null
}

internal fun PebbleStore.convergeBotIdleState(
    botId: String,
    notifySideEffects: Boolean = true,
): Boolean {
    val idx = botIndexOf(botId)
    val curBot = bots.getOrNull(idx)
    val clearedBusy = if (curBot != null && (curBot.isBusy || curBot.liveTurn != null) && !curBot.compacting) {
        bots = bots.toMutableList().apply {
            this[idx] = curBot.copy(busy = false, liveTurn = null)
        }
        true
    } else {
        false
    }
    val removedTools = tools.remove(botId) != null
    val removedActive = activeBusyBots.remove(botId)
    val removedCloneMain = cloneActivity.setMainBusy(botId, false)
    val changed = clearedBusy || removedTools || removedActive || removedCloneMain
    if (changed && notifySideEffects) {
        val steps = botSteps.remove(botId) ?: 0
        syncBotActivityNotification(botId, completedSteps = steps)
        syncBackgroundService()
    }
    return changed
}

internal fun PebbleStore.reconcileLiveTurnWithDurableMessages(
    botId: String,
    messages: List<ChatMessage>,
    notifySideEffects: Boolean = true,
): Boolean {
    if (messages.isEmpty()) return false
    val curLive = liveTurns[botId]
    val curBot = botById(botId)
    val effectiveLive = curLive ?: curBot?.liveTurn
    if (effectiveLive == null || !hasDurableReplyForLiveTurn(messages, effectiveLive)) {
        return false
    }
    val durableAssistant = findDurableAssistantForLiveTurn(messages, effectiveLive)
    carryOverLiveProseExpandedState(expandedBubbleIds, botId, effectiveLive, durableAssistant, clearLiveKeys = true)
    liveTurnHandoffJobs.remove(botId)?.cancel()
    effectiveLive.turnId.takeIf { it.isNotEmpty() }?.let { expandedReplyKeys.remove(it) }
    expandedReplyKeys.remove("live_$botId")
    if (curLive != null) {
        clearLiveTurn(botId)
    }
    tools.remove(botId)
    val shouldIdle = shouldConvergeBotIdleOnDurableReply(
        bot = curBot,
        messages = messages,
        activeLiveTurn = liveTurns[botId],
        clearedLiveTurn = effectiveLive,
        terminalMessage = null,
    )
    if (shouldIdle) {
        return convergeBotIdleState(botId, notifySideEffects = notifySideEffects)
    }
    return false
}

internal fun findDurableAssistantForLiveTurn(messages: List<ChatMessage>, liveTurn: LiveTurn?): ChatMessage? {
    if (messages.isEmpty() || liveTurn == null) return null
    val afterId = liveTurn.afterMessageId?.trim().orEmpty()
    val ltTurn = liveTurn.turn ?: 0
    val ltSid = liveTurn.sessionId?.trim().orEmpty()
    for (i in messages.lastIndex downTo 0) {
        val m = messages[i]
        if (afterId.isNotEmpty() && m.id == afterId) return null
        if (m.role == "context_rotation") return null
        val mSid = m.sessionId?.trim().orEmpty()
        val sameOrUnscopedSession = ltSid.isEmpty() || mSid.isEmpty() || mSid == ltSid
        val mTurn = m.turn ?: 0
        if (ltTurn > 0 && mTurn > 0 && mTurn < ltTurn && sameOrUnscopedSession) {
            return null
        }
        if (m.role == "assistant" &&
            m.id.isNotEmpty() &&
            (ltTurn <= 0 || mTurn <= 0 || mTurn == ltTurn) &&
            sameOrUnscopedSession
        ) {
            return m
        }
    }
    return null
}

internal fun hasDurableReplyForLiveTurn(messages: List<ChatMessage>, liveTurn: LiveTurn?): Boolean {
    if (messages.isEmpty() || liveTurn == null) return false
    val afterId = liveTurn.afterMessageId?.trim().orEmpty()
    val ltTurn = liveTurn.turn ?: 0
    val ltSid = liveTurn.sessionId?.trim().orEmpty()
    for (i in messages.lastIndex downTo 0) {
        val m = messages[i]
        if (afterId.isNotEmpty() && m.id == afterId) return false
        if (m.role == "context_rotation") return false
        val mSid = m.sessionId?.trim().orEmpty()
        val sameOrUnscopedSession = ltSid.isEmpty() || mSid.isEmpty() || mSid == ltSid
        val mTurn = m.turn ?: 0
        if (ltTurn > 0 && mTurn > 0 && mTurn < ltTurn && sameOrUnscopedSession) {
            return false
        }
        if ((m.role == "assistant" || m.role == "agent_reply") &&
            (ltTurn <= 0 || mTurn <= 0 || mTurn == ltTurn) &&
            sameOrUnscopedSession
        ) {
            return true
        }
    }
    return false
}

internal suspend fun runLiveTurnHandoff(
    delaysMs: LongArray = LIVE_TURN_HANDOFF_PROBE_DELAYS_MS,
    sleep: suspend (Long) -> Unit = { ms -> if (ms > 0L) delay(ms) },
    isStillHolding: () -> Boolean,
    hasDurableReply: () -> Boolean,
    refreshMessages: suspend () -> Unit,
    clearLiveTurn: () -> Unit,
) {
    for (delayMs in delaysMs) {
        sleep(delayMs)
        if (!isStillHolding()) return
        if (hasDurableReply()) {
            clearLiveTurn()
            return
        }
        runCatching { refreshMessages() }
        if (!isStillHolding()) return
        if (hasDurableReply()) {
            clearLiveTurn()
            return
        }
    }
    if (isStillHolding()) {
        clearLiveTurn()
    }
}

internal fun PebbleStore.handleEvent(type: String, p: JsonObject, url: String, tok: String, seq: Int) {
    when (type) {
        "message" -> {
            val bid = p["botId"]?.asDisplayString() ?: return; val m = runCatching { HubJson.decodeFromJsonElement<ChatMessage>(p) }.getOrNull() ?: return
            fun isBeforeLiveAnchor(msgId: String, afterId: String?): Boolean {
                if (msgId.isEmpty() || afterId.isNullOrEmpty() || msgId == afterId) return false
                val list = msgs[bid] ?: return false
                var msgIdx = -1
                var afterIdx = -1
                for (i in list.lastIndex downTo 0) {
                    val id = list[i].id
                    if (afterIdx < 0 && id == afterId) afterIdx = i
                    if (msgIdx < 0 && id == msgId) msgIdx = i
                    if (afterIdx >= 0 && msgIdx >= 0) break
                }
                return afterIdx >= 0 && msgIdx >= 0 && msgIdx < afterIdx
            }
            var clearedLiveForTerminal: LiveTurn? = null
            if (m.role == "user" && m.steered != true) {
                if (liveTurnHandoffJobs[bid]?.isActive == true) {
                    val heldLive = liveTurns[bid]
                    if (heldLive != null && heldLive.afterMessageId.isNullOrBlank()) {
                        liveTurnHandoffJobs.remove(bid)?.cancel()
                        val durableAssistant = findDurableAssistantForLiveTurn(msgs[bid].orEmpty(), heldLive)
                        carryOverLiveProseExpandedState(expandedBubbleIds, bid, heldLive, durableAssistant, clearLiveKeys = true)
                        heldLive.turnId.takeIf { it.isNotEmpty() }?.let { expandedReplyKeys.remove(it) }
                        expandedReplyKeys.remove("live_$bid")
                        clearLiveTurn(bid)
                        tools.remove(bid)
                    }
                }
            } else if (m.role == "agent_reply") {
                val prevLive = liveTurns[bid]
                val matchesLive = prevLive != null &&
                    !isBeforeLiveAnchor(m.id, prevLive.afterMessageId) &&
                    (prevLive.turn == null || prevLive.turn <= 0 || m.turn == null || m.turn <= 0 || m.turn == prevLive.turn) &&
                    (prevLive.sessionId.isNullOrEmpty() || m.sessionId.isNullOrEmpty() || prevLive.sessionId == m.sessionId)
                if (matchesLive) {
                    liveTurnHandoffJobs.remove(bid)?.cancel()
                    val durableAssistant = findDurableAssistantForLiveTurn(msgs[bid].orEmpty(), prevLive)
                    carryOverLiveProseExpandedState(expandedBubbleIds, bid, prevLive, durableAssistant, clearLiveKeys = true)
                    val prevKey = prevLive.turnId.takeIf { it.isNotEmpty() } ?: "live_$bid"
                    if (expandedReplyKeys.remove(prevKey) == true && m.id.isNotEmpty()) { expandedReplyKeys[m.id] = true }
                    clearLiveTurn(bid)
                    tools.remove(bid)
                }
            } else if (m.role == "assistant") {
                val isTurnFinal = isTerminalAssistantMessage(m)
                val prevLive = liveTurns[bid]
                if (prevLive != null && !isBeforeLiveAnchor(m.id, prevLive.afterMessageId)) {
                    val prevSid = prevLive.sessionId?.trim().orEmpty()
                    val mSid = m.sessionId?.trim().orEmpty()
                    val sameOrUnscopedSession = prevSid.isEmpty() || mSid.isEmpty() || prevSid == mSid
                    val prevTurn = prevLive.turn ?: 0
                    val mTurn = m.turn ?: 0
                    val turnCompatible = sameOrUnscopedSession && (prevTurn <= 0 || mTurn <= 0 || mTurn == prevTurn)
                    val inHandoffGrace = liveTurnHandoffJobs[bid]?.isActive == true
                    if ((isTurnFinal && turnCompatible) || (inHandoffGrace && turnCompatible)) {
                        liveTurnHandoffJobs.remove(bid)?.cancel()
                        carryOverLiveProseExpandedState(expandedBubbleIds, bid, prevLive, m, clearLiveKeys = true)
                        prevLive.turnId.takeIf { it.isNotEmpty() }?.let { expandedReplyKeys.remove(it) }
                        expandedReplyKeys.remove("live_$bid")
                        clearLiveTurn(bid)
                        tools.remove(bid)
                        clearedLiveForTerminal = prevLive
                    } else if (turnCompatible && m.id.isNotEmpty()) {
                        val trailing = trailingLiveProseSegment(prevLive, m.body)
                        if (trailing != null && trailing.text.trim() == m.body.trim()) {
                            carryOverLiveProseExpandedState(expandedBubbleIds, bid, prevLive, m, clearLiveKeys = true)
                        }
                    }
                }
            }
            pushIncoming(bid, m)
            if (isTerminalAssistantMessage(m)) {
                val curBot = botById(bid)
                if (shouldConvergeBotIdleOnDurableReply(
                        bot = curBot,
                        messages = msgs[bid].orEmpty(),
                        activeLiveTurn = liveTurns[bid],
                        clearedLiveTurn = clearedLiveForTerminal,
                        terminalMessage = m,
                    )
                ) {
                    convergeBotIdleState(bid, notifySideEffects = true)
                }
            }
            val nextBots = clearStaleComposerPredictionOnMessage(bots, m)
            if (nextBots !== bots) {
                bots = nextBots
            }
        }
        "message_updated" -> { val bid = p["botId"]?.asDisplayString() ?: return; val m = runCatching { HubJson.decodeFromJsonElement<ChatMessage>(p) }.getOrNull() ?: return; updateIncoming(bid, m) }
        "live_usage" -> {
            val bid = p["botId"]?.asDisplayString().orEmpty()
            if (bid.isNotEmpty()) {
                val idx = botIndexOf(bid)
                if (idx >= 0) {
                    val existing = bots[idx]
                    val sessObj = p["session"] as? JsonObject
                    val parsedSess = sessObj?.let { runCatching { HubJson.decodeFromJsonElement<SessionRecord>(it) }.getOrNull() }
                    val ctxTokens = p.numField("contextTokens", 0L).toInt()
                    val ctxWindow = p.numField("contextWindowTokens", 0L).toInt()
                    val payloadSid = p["sessionId"]?.asDisplayString()?.trim().orEmpty()
                    val nextSess = when {
                        parsedSess != null -> parsedSess
                        ctxTokens > 0 || ctxWindow > 0 -> {
                            val curSess = existing.session
                            val curId = curSess?.id?.trim().orEmpty()
                            val curSessionId = curSess?.sessionId?.trim().orEmpty()
                            val hasCurSid = curId.isNotEmpty() || curSessionId.isNotEmpty()
                            val sessionMismatch = payloadSid.isNotEmpty() && hasCurSid && curId != payloadSid && curSessionId != payloadSid
                            if (sessionMismatch) {
                                null
                            } else {
                                val base = curSess ?: SessionRecord(
                                    id = payloadSid.ifEmpty { null },
                                    sessionId = payloadSid.ifEmpty { null },
                                )
                                base.copy(
                                    lastContextTokens = if (ctxTokens > 0) ctxTokens else base.lastContextTokens,
                                    lastContextWindowTokens = if (ctxWindow > 0) ctxWindow else base.lastContextWindowTokens,
                                    contextWindowTokens = if (ctxWindow > 0) ctxWindow else base.contextWindowTokens,
                                )
                            }
                        }
                        else -> null
                    }
                    if (nextSess != null && existing.session != nextSess) {
                        bots = bots.toMutableList().apply { this[idx] = existing.copy(session = nextSess) }
                    }
                }
            }
        }
        "composer_prediction" -> {
            val pred = runCatching { HubJson.decodeFromJsonElement<ComposerPrediction>(p) }.getOrNull() ?: return
            val bid = pred.botId.trim()
            val prevBot = if (bid.isNotEmpty()) botById(bid) else null
            val prevEpoch = if (bid.isNotEmpty()) maxOf(prevBot?.composerPrediction?.epoch ?: 0L, composerPredEpochs[bid] ?: 0L) else 0L
            val nextBots = applyComposerPredictionEvent(bots, pred, composerPredEpochs)
            if (nextBots !== bots) {
                bots = nextBots
            }
            if (bid.isNotEmpty() && pred.text.isBlank() && (pred.epoch == 0L || pred.epoch >= prevEpoch)) {
                val curBot = botById(bid) ?: prevBot
                val latestVisible = resolveLatestVisibleMessageForPrediction(msgs[bid], curBot?.lastMessage)
                composerPredTrigger.recordDismissed(
                    botId = bid,
                    prediction = pred.takeIf { !it.messageId.isNullOrBlank() } ?: prevBot?.composerPrediction,
                    bot = curBot,
                    latestVisibleMessage = latestVisible,
                )
            }
        }
        "bot_read" -> {
            val payload = runCatching { HubJson.decodeFromJsonElement<BotReadPayload>(p) }.getOrNull() ?: return
            applyBotReadEvent(payload)
        }
        "bot_pinned_artifacts" -> {
            val payload = runCatching { HubJson.decodeFromJsonElement<PinnedArtifactsResp>(p) }.getOrNull() ?: return
            if (payload.botId.isNotBlank()) {
                pinnedArtifacts[payload.botId] = payload.artifacts
            }
        }
        "bot_status" -> {
            val st = runCatching { HubJson.decodeFromJsonElement<BotStatus>(p) }.getOrNull() ?: return
            if (st.isBusy && !st.compacting && st.liveTurn != null && hasTerminalAssistantReplyForTurn(msgs[st.id].orEmpty(), st.liveTurn)) {
                val activeLt = liveTurns[st.id]
                if (activeLt != null && isSameLiveTurnIdentity(activeLt, st.liveTurn.turnId, st.liveTurn.sessionId, st.liveTurn.turn, st.liveTurn.afterMessageId)) {
                    liveTurnHandoffJobs.remove(st.id)?.cancel()
                    val durableAssistant = findDurableAssistantForLiveTurn(msgs[st.id].orEmpty(), activeLt)
                    carryOverLiveProseExpandedState(expandedBubbleIds, st.id, activeLt, durableAssistant, clearLiveKeys = true)
                    activeLt.turnId.takeIf { it.isNotEmpty() }?.let { expandedReplyKeys.remove(it) }
                    expandedReplyKeys.remove("live_${st.id}")
                    clearLiveTurn(st.id)
                    tools.remove(st.id)
                }
                return
            }
            val wasBusy = botById(st.id)?.isBusy == true; resolveBotOutboxFromQueuedItems(st.id, st.queuedItems); upsertBot(st); syncUnreadFromSingleBotStatus(st); val wk = wakeupKey("bot", st.id); val nextWakeups = filterPendingWakeups(st.pendingWakeups); if (wakeups[wk] != nextWakeups) wakeups[wk] = nextWakeups
            if (st.isBusy && !st.compacting) {
                val wasInHandoff = liveTurnHandoffJobs.remove(st.id)?.let { it.cancel(); true } == true
                activeBusyBots.add(st.id); cloneActivity.setMainBusy(st.id, true)
                if (st.liveTurn != null) {
                    if (wasInHandoff && st.liveTurn.turnId.isEmpty()) clearLiveTurn(st.id)
                    mergeLiveTurnFromStatus(st.id, st.liveTurn)
                } else if (liveTurns.containsKey(st.id)) {
                    val oldLive = liveTurns[st.id]
                    if (oldLive != null) {
                        val durableAssistant = findDurableAssistantForLiveTurn(msgs[st.id].orEmpty(), oldLive)
                        carryOverLiveProseExpandedState(expandedBubbleIds, st.id, oldLive, durableAssistant, clearLiveKeys = true)
                        oldLive.turnId.takeIf { it.isNotEmpty() }?.let { expandedReplyKeys.remove(it) }
                    }
                    expandedReplyKeys.remove("live_${st.id}")
                    clearLiveTurn(st.id)
                    tools.remove(st.id)
                }
                if (!wasBusy) botSteps[st.id] = 0; syncBotActivityNotification(st.id)
            } else if (!st.isBusy) {
                if (tools.containsKey(st.id)) tools.remove(st.id)
                val curLive = liveTurns[st.id]
                val liveHasOut = curLive != null && (
                    !curLive.text.isNullOrBlank() ||
                        !curLive.interimText.isNullOrBlank() ||
                        !curLive.steps.isNullOrEmpty() ||
                        !curLive.segments.isNullOrEmpty()
                    )
                val hasDurableReply = hasDurableReplyForLiveTurn(msgs[st.id].orEmpty(), curLive)
                if (liveHasOut && !hasDurableReply) {
                    if (liveTurnHandoffJobs[st.id]?.isActive != true) {
                        val holdTurnId = curLive.turnId
                        val bid = st.id
                        val job = scope.launch {
                            try {
                                runLiveTurnHandoff(
                                    isStillHolding = { seq == connSeq && liveTurns[bid]?.turnId == holdTurnId },
                                    hasDurableReply = { hasDurableReplyForLiveTurn(msgs[bid].orEmpty(), liveTurns[bid]) },
                                    refreshMessages = { if (seq == connSeq) loadMessagesImpl(bid, force = true) },
                                    clearLiveTurn = {
                                        val stillCur = liveTurns[bid]
                                        if (stillCur != null && stillCur.turnId == holdTurnId) {
                                            val durableAssistant = findDurableAssistantForLiveTurn(msgs[bid].orEmpty(), stillCur)
                                            carryOverLiveProseExpandedState(expandedBubbleIds, bid, stillCur, durableAssistant, clearLiveKeys = true)
                                            stillCur.turnId.takeIf { it.isNotEmpty() }?.let { expandedReplyKeys.remove(it) }
                                            expandedReplyKeys.remove("live_$bid")
                                            clearLiveTurn(bid)
                                        }
                                    },
                                )
                            } finally {
                                if (liveTurnHandoffJobs[bid]?.isActive != true) {
                                    liveTurnHandoffJobs.remove(bid)
                                }
                            }
                        }
                        liveTurnHandoffJobs[bid] = job
                    }
                } else {
                    liveTurnHandoffJobs.remove(st.id)?.cancel()
                    if (curLive != null) {
                        val durableAssistant = findDurableAssistantForLiveTurn(msgs[st.id].orEmpty(), curLive)
                        carryOverLiveProseExpandedState(expandedBubbleIds, st.id, curLive, durableAssistant, clearLiveKeys = true)
                    }
                    curLive?.turnId?.takeIf { it.isNotEmpty() }?.let { expandedReplyKeys.remove(it) }
                    expandedReplyKeys.remove("live_${st.id}")
                    clearLiveTurn(st.id)
                }
                activeBusyBots.remove(st.id); cloneActivity.setMainBusy(st.id, false); val steps = botSteps.remove(st.id) ?: 0; syncBotActivityNotification(st.id, completedSteps = steps)
            } else {
                liveTurnHandoffJobs.remove(st.id)?.cancel()
                if (tools.containsKey(st.id)) tools.remove(st.id); liveTurns[st.id]?.turnId?.takeIf { it.isNotEmpty() }?.let { expandedReplyKeys.remove(it) }; expandedReplyKeys.remove("live_${st.id}"); clearLiveTurn(st.id); activeBusyBots.add(st.id); cloneActivity.setMainBusy(st.id, true); syncBotActivityNotification(st.id)
            }
            syncBackgroundService()
        }
        "tool_use" -> {
            val bid = p["botId"]?.asDisplayString() ?: return
            if (hasTerminalAssistantReplyForEventPayload(msgs[bid].orEmpty(), p)) return
            val wasInHandoff = liveTurnHandoffJobs.remove(bid)?.let { it.cancel(); true } == true
            if (wasInHandoff && p.strField("turnId").isEmpty()) {
                clearLiveTurn(bid)
            }
            val tool = p["tool"]?.asDisplayString().orEmpty()
            if (tools[bid] != tool) tools[bid] = tool
            applyToolUseEvent(bid, p)
            if (tool.isNotBlank()) {
                activeBusyBots.add(bid)
                cloneActivity.setMainBusy(bid, true)
                val steps = (botSteps[bid] ?: 0) + 1
                botSteps[bid] = steps
                syncBotActivityNotification(bid, immediate = false)
            }
        }
        "bot_created" -> { val st = runCatching { HubJson.decodeFromJsonElement<BotStatus>(p) }.getOrNull() ?: return; if (botIndexOf(st.id) < 0) bots = bots + st }
        "bot_deleted" -> { val bid = p["id"]?.asDisplayString() ?: p["botId"]?.asDisplayString() ?: return; removeBotState(bid) }
        "bot_trash_updated" -> { scope.launch { if (seq == connSeq) { runCatching { loadTrashedBots() } } } }
        "nodes_changed" -> { val arr = p["nodes"] as? JsonArray ?: return; val nextNodes = runCatching { HubJson.decodeFromJsonElement<List<NodeInfo>>(arr) }.getOrDefault(nodes); if (nodes != nextNodes) nodes = nextNodes; scheduleClusterStatusRefresh(seq) }
        "settings_changed" -> { scheduleSettingsRefresh(seq) }
        "cluster_status", "cluster_handback", "sync_conflict_resolved" -> { scheduleClusterStatusRefresh(seq) }
        "primary_host_offline_alerts" -> {
            val arr = p["alerts"] as? JsonArray
            val list = if (arr != null) runCatching { HubJson.decodeFromJsonElement<List<PrimaryHostOfflineAlert>>(arr) }.getOrDefault(emptyList()) else emptyList()
            liveOfflinePrimaryHosts = list
        }
        "system_alerts" -> {
            val arr = p["alerts"] as? JsonArray
            val list = if (arr != null) runCatching { HubJson.decodeFromJsonElement<List<SystemAlert>>(arr) }.getOrDefault(emptyList()) else emptyList()
            systemAlerts = list
        }
        "projects_changed", "project_updated" -> { val projectId = p["projectId"]?.asDisplayString().orEmpty(); val action = p["action"]?.asDisplayString().orEmpty(); scope.launch { if (seq != connSeq || !supports("projects")) return@launch; if (action == "deleted" && projectId.isNotBlank()) { projects = projects.filterNot { it.config.id == projectId }; projectStatuses.remove(projectId) }; runCatching { refreshProjects() }; if (projectId.isNotBlank() && action != "deleted" && projectStatuses.containsKey(projectId)) { runCatching { fetchProjectStatus(projectId) } } } }
        "project_synced" -> { val projectId = p["projectId"]?.asDisplayString().orEmpty(); scope.launch { if (seq != connSeq || !supports("projects")) return@launch; if (projectId.isNotBlank()) { runCatching { refreshProject(projectId) }; runCatching { fetchProjectStatus(projectId) } } else { runCatching { refreshProjects() } } } }
        "vault_updated" -> { vaultRefreshSeq += 1; if (vaultStatus != null || vaultItems.isNotEmpty()) { scope.launch { if (seq != connSeq || !supports("vault")) return@launch; runCatching { refreshVault(quiet = true) } } } }
        "desktop_target" -> { val at = runCatching { HubJson.decodeFromJsonElement<ActiveDesktopTarget>(p) }.getOrNull() ?: return; activeDesktopTarget = at }
        "stage_open" -> { val ev = runCatching { HubJson.decodeFromJsonElement<StageOpenEvent>(p) }.getOrNull() ?: return; pendingStageOpen = ev }
        "terminal_updated" -> { val term = runCatching { HubJson.decodeFromJsonElement<TerminalSession>(p) }.getOrNull() ?: return; if (term.id.isNotBlank()) terminalsById[term.id] = term }
        "terminal_closed" -> { val term = runCatching { HubJson.decodeFromJsonElement<TerminalSession>(p) }.getOrNull() ?: return; if (term.id.isNotBlank()) { terminalsById.remove(term.id); pendingClosedTerminalId = term.id } }
        "takeover" -> { val list = decodeTakeoverEventItems(p); syncTakeoverStateAndNotifications(list, notifyNew = true); if (list.isNotEmpty()) { val nextBots = clearComposerPredictionForBots(bots, list.mapNotNull { it.botId }); if (nextBots !== bots) bots = nextBots } }
        "questions" -> { val arr = p["items"] as? JsonArray ?: return; val list = runCatching { HubJson.decodeFromJsonElement<List<PendingQuestion>>(arr) }.getOrDefault(emptyList()); if (questions != list) questions = list; if (list.isNotEmpty()) { val nextBots = clearComposerPredictionForBots(bots, list.map { it.botId }); if (nextBots !== bots) bots = nextBots } }
        "secret_requests" -> { val arr = p["items"] as? JsonArray ?: return; val list = runCatching { HubJson.decodeFromJsonElement<List<PendingSecretRequest>>(arr) }.getOrDefault(emptyList()); if (secrets != list) secrets = list; if (list.isNotEmpty()) { val nextBots = clearComposerPredictionForBots(bots, list.map { it.botId }); if (nextBots !== bots) bots = nextBots } }
        "approvals" -> {
            val arr = p["items"] as? JsonArray ?: return; val list = runCatching { HubJson.decodeFromJsonElement<List<PendingApproval>>(arr) }.getOrDefault(emptyList()); if (approvals != list) approvals = list; if (list.isNotEmpty()) { val nextBots = clearComposerPredictionForBots(bots, list.map { it.botId }); if (nextBots !== bots) bots = nextBots }; val nextIds = if (list.isEmpty()) emptySet() else HashSet<String>(list.size * 2).apply { for (i in list.indices) add(list[i].id) }; if (activeApprovalIds.isNotEmpty()) { for (oldId in activeApprovalIds) { if (oldId !in nextIds) NotificationHelper.cancelApprovalAlert(appContext, oldId) } }
            for (item in list) {
                if (item.id !in activeApprovalIds && (!inForeground || activeChat != item.botId)) {
                    val botIdx = botIndexOf(item.botId); val botObj = bots.getOrNull(botIdx); val bName = item.botName ?: botObj?.displayName ?: item.botId; val label = item.toolName.ifBlank { item.title.orEmpty() }; val sum = item.summary.orEmpty().trim(); val alias = item.taskAlias?.trim()?.removePrefix("@")?.trim().orEmpty()
                    val clonePrefix = when {
                        alias.isNotEmpty() -> L.t("cloneFromBadge", mapOf("name" to alias)); !item.taskTitle.isNullOrBlank() -> L.t("cloneSourceBadge", mapOf("name" to item.taskTitle.trim()))
                        !item.taskId.isNullOrBlank() -> L.t("cloneSourceBadge", mapOf("name" to item.taskId.trim()))
                        else -> ""
                    }
                    val detail = listOf(label, sum).filter { it.isNotEmpty() }.joinToString(": "); val body = listOf(clonePrefix, detail).filter { it.isNotEmpty() }.joinToString(" · "); NotificationHelper.showApprovalAlert(context = appContext, id = item.id, botId = item.botId, botName = bName, summary = body, botAvatar = botObj?.avatar, botColor = botObj?.color, botIndex = botIdx)
                }
            }
            activeApprovalIds.clear(); activeApprovalIds.addAll(nextIds)
        }
        "routine_updated", "routine_run" -> {
            if (type == "routine_run") { val run = runCatching { HubJson.decodeFromJsonElement<RoutineRun>(p) }.getOrNull(); val bid = p["botId"]?.asDisplayString().orEmpty(); if (run != null && run.status == "error" && bid.isNotEmpty() && (!inForeground || activeChat != bid)) { val botIdx = botIndexOf(bid); val botObj = bots.getOrNull(botIdx); val botName = botObj?.displayName ?: bid; val rtName = (run.routineName ?: run.routineId).orEmpty().trim(); val subtitle = if (rtName.isEmpty()) null else L.t("rtRunErrorTitle", mapOf("name" to rtName)); val title = if (subtitle == null) botName else "$botName · $subtitle"; val errBody = plainPreview(run.error.orEmpty().trim()).ifEmpty { L.t("rtStatusError") }; NotificationHelper.showBotMessageAlert(context = appContext, id = "routine-err-${run.id}", botId = bid, title = title, body = errBody, botName = botName, botAvatar = botObj?.avatar, botColor = botObj?.color, botIndex = botIdx, subtitle = subtitle) } }
            val bid = p["botId"]?.asDisplayString() ?: return
            scope.launch {
                val client = if (url == baseURL && tok == authToken) api else ApiClient(url, tok)
                runCatching { client.call<RoutinesResp>("/api/bots/${encodeURIComponent(bid)}/routines") }
                    .getOrNull()?.routines?.let { list -> if (seq == connSeq) { routines[bid] = list.map { item -> if (item.botId.isNullOrBlank()) item.copy(botId = bid) else item }; syncBotRoutineErrorCount(bid) } }
            }
        }
        "task_created" -> { val task = runCatching { HubJson.decodeFromJsonElement<BotTask>(p) }.getOrNull() ?: return; taskStreamText[task.id] = task.liveText.orEmpty(); upsertBotTask(task); if (task.isActive && !task.isCrossBotCollab && !(task.kind == "routine" && task.delivery == "silent")) { val nextBots = clearComposerPredictionForBots(bots, listOf(task.botId)); if (nextBots !== bots) bots = nextBots }; if (!task.isCrossBotCollab) { syncBotActivityNotification(task.botId, preferredCloneTaskId = task.id); syncBackgroundService() } }
        "task_updated" -> { val task = runCatching { HubJson.decodeFromJsonElement<BotTask>(p) }.getOrNull() ?: return; val prevStatus = tasks[task.botId]?.firstOrNull { it.id == task.id }?.status; val wasRunning = prevStatus == "running"; if (!task.isActive || task.status != "running") { taskTools.remove(task.id); taskStreamText.remove(task.id); clearLiveProseExpandedKeysForTurn(expandedBubbleIds, "task_live_${task.id}") } else if (!wasRunning && task.status == "running") { taskStreamText[task.id] = task.liveText.orEmpty() }; upsertBotTask(task); reconcileTaskOutbox(task.id, taskEvents[task.id].orEmpty(), task.queuedItems); if (!task.isCrossBotCollab) { syncBotActivityNotification(task.botId, preferredCloneTaskId = task.id); syncBackgroundService() } }
        "task_event" -> { val ev = runCatching { HubJson.decodeFromJsonElement<BotTaskEvent>(p) }.getOrNull() ?: return; if (ev.taskId.isBlank()) return; val curEvents = taskEvents[ev.taskId]; val nextEvents = insertBySeqOrdered(curEvents, ev, replaceOnDuplicate = true) { it.seq }; if (nextEvents !== curEvents) taskEvents[ev.taskId] = nextEvents; if (ev.seq > (taskFetchedSeq[ev.taskId] ?: 0L)) { taskFetchedSeq[ev.taskId] = ev.seq }; if (ev.eventType == "message") { reconcileTaskOutbox(ev.taskId, listOf(ev)) } }
        "task_completed" -> {
            val task = runCatching { HubJson.decodeFromJsonElement<BotTask>(p) }.getOrNull() ?: return
            upsertBotTask(task); cloneActivity.onTaskCompleted(task); taskTools.remove(task.id); taskStreamText.remove(task.id); clearLiveProseExpandedKeysForTurn(expandedBubbleIds, "task_live_${task.id}")
            val taskLabel = task.alias?.trim()?.takeIf { it.isNotEmpty() }?.let { if (it.startsWith("@")) it else "@$it" } ?: task.title?.trim().orEmpty()
            val rawTaskBody = if (task.status == "failed") plainPreview(task.error.orEmpty().trim()) else plainPreview(task.output.orEmpty().trim())
            val finishedSummary = if (rawTaskBody.isNotEmpty()) (if (taskLabel.isNotEmpty()) "$taskLabel: $rawTaskBody" else rawTaskBody) else null
            if (!task.isCrossBotCollab) { syncBotActivityNotification(task.botId, completedSummary = finishedSummary); syncBackgroundService() }
            val shouldNotifyFailed = task.status == "failed" && task.delivery != "receipt"
            val shouldNotifySilentDone = task.status == "completed" && task.delivery == "silent" && !task.isCrossBotCollab
            if ((shouldNotifyFailed || shouldNotifySilentDone) && task.botId.isNotEmpty() && (!inForeground || activeChat != task.botId)) {
                val botIdx = botIndexOf(task.botId); val botObj = bots.getOrNull(botIdx); val botName = botObj?.displayName ?: task.botId
                val title = if (taskLabel.isEmpty()) botName else "$botName · $taskLabel"
                val fallbackBody = if (shouldNotifyFailed) L.t("taskStatus_failed") else L.t("taskStatus_completed")
                NotificationHelper.showBotMessageAlert(context = appContext, id = "task-${task.id}", botId = task.botId, title = title, body = rawTaskBody.ifEmpty { fallbackBody }, botName = botName, botAvatar = botObj?.avatar, botColor = botObj?.color, botIndex = botIdx, subtitle = taskLabel.ifEmpty { null })
            }
        }
        "task_chunk" -> { val taskId = p["taskId"]?.asDisplayString() ?: return; val chunk = p["chunk"]?.asDisplayString().orEmpty(); if (chunk.isNotEmpty()) { taskStreamText[taskId] = appendCappedTail(taskStreamText[taskId].orEmpty(), chunk, MAX_LIVE_TEXT_CHARS) } }
        "turn_chunk" -> {
            val bid = p["botId"]?.asDisplayString() ?: return
            if (hasTerminalAssistantReplyForEventPayload(msgs[bid].orEmpty(), p)) return
            liveTurnHandoffJobs.remove(bid)?.cancel()
            applyTurnChunkEvent(bid, p)
        }
        "turn_plan" -> {
            val bid = p["botId"]?.asDisplayString() ?: return
            if (hasTerminalAssistantReplyForEventPayload(msgs[bid].orEmpty(), p)) return
            applyTurnPlanEvent(bid, p)
        }
        "turn_retry" -> {
            val bid = p["botId"]?.asDisplayString() ?: return
            if (hasTerminalAssistantReplyForEventPayload(msgs[bid].orEmpty(), p)) return
            applyTurnRetryEvent(bid, p)
        }
        "turn_steered" -> {
            val bid = p["botId"]?.asDisplayString() ?: return
            if (p["taskId"]?.asDisplayString().orEmpty().isEmpty()) {
                if (hasTerminalAssistantReplyForEventPayload(msgs[bid].orEmpty(), p, afterMessageIdFallbackKey = "messageId")) return
                val wasInHandoff = liveTurnHandoffJobs.remove(bid)?.let { it.cancel(); true } == true
                if (wasInHandoff && p.strField("turnId").isEmpty()) {
                    clearLiveTurn(bid)
                }
                applyTurnSteeredEvent(bid, p)
            }
        }
        "task_tool_use" -> { val taskId = p["taskId"]?.asDisplayString() ?: return; val tool = p["tool"]?.asDisplayString().orEmpty(); if (taskTools[taskId] != tool) taskTools[taskId] = tool; taskToolSeq[taskId] = (taskToolSeq[taskId] ?: 0) + 1; appendTaskToolStep(taskId, p); val botIdHint = p["botId"]?.asDisplayString(); val knownTask = botIdHint?.takeIf { it.isNotBlank() }?.let { bid -> tasks[bid]?.firstOrNull { it.id == taskId } } ?: tasks.values.firstNotNullOfOrNull { list -> list.firstOrNull { it.id == taskId } }; if (knownTask?.isCrossBotCollab == true) return; val botId = cloneActivity.onTaskToolUse(taskId = taskId, botIdHint = botIdHint, tool = tool); if (botId != null) { syncBotActivityNotification(botId, preferredCloneTaskId = taskId, immediate = false); syncBackgroundService() } }
        "ripple_created", "ripple_updated" -> { val ripple = runCatching { HubJson.decodeFromJsonElement<Ripple>(p) }.getOrNull() ?: return; if (type == "ripple_created" && ripple.status == "active") { val nextBots = clearComposerPredictionForBots(bots, listOf(ripple.botId)); if (nextBots !== bots) bots = nextBots }; upsertRipple(ripple); rippleEventSeq[ripple.id] = (rippleEventSeq[ripple.id] ?: 0) + 1 }
        "ripple_post" -> { val post = runCatching { HubJson.decodeFromJsonElement<RipplePost>(p) }.getOrNull() ?: return; val cur = ripplePosts[post.rippleId]; val next = insertBySeqOrdered(cur, post, replaceOnDuplicate = false) { it.seq }; if (next !== cur) ripplePosts[post.rippleId] = next; rippleEventSeq[post.rippleId] = (rippleEventSeq[post.rippleId] ?: 0) + 1 }
        "cache_probe_updated" -> { val job = runCatching { HubJson.decodeFromJsonElement<CacheProbeJob>(p) }.getOrNull() ?: return; upsertCacheProbeJob(job); if (job.isTerminal) { scope.launch { if (seq == connSeq) { runCatching { loadCacheWindows() } } } } }
        "local_embed_status" -> { val st = runCatching { HubJson.decodeFromJsonElement<LocalEmbedStatus>(p) }.getOrNull() ?: return; localEmbedStatus = st }
        "update_status" -> { val st = runCatching { HubJson.decodeFromJsonElement<UpdateStatus>(p) }.getOrNull() ?: return; updateStatus = st }
        "sync_merged" -> { scheduleSyncMergedRefresh(seq); val synced = p["messagesSynced"]?.asDisplayString()?.toIntOrNull() ?: 0; if (synced > 0) { val targeted = p["botIds"]?.asStringList()?.filter { it.isNotBlank() }?.toSet().orEmpty(); if (targeted.isEmpty()) { sseGen += 1; invalidateSyncedMessages(clearEtags = true) } else { targeted.forEach { bid -> syncedMessageBots.remove(bid); messageEtags.remove(bid) } }; scope.launch { if (seq != connSeq) return@launch; activeChat?.let { bid -> if (targeted.isEmpty() || bid in targeted) { runCatching { loadMessages(bid, force = true) } } }; runCatching { refreshBots() } } } }
        "mesh_join_request" -> { val req = runCatching { HubJson.decodeFromJsonElement<LANJoinRequestView>(p) }.getOrNull() ?: return; if (req.id.isNotEmpty()) { val cur = lanJoinRequests; val next = cur.filterNot { it.id == req.id } + req; if (cur != next) lanJoinRequests = next } }
        "mesh_join_request_resolved" -> { val id = p["id"]?.asDisplayString().orEmpty(); if (id.isNotEmpty()) { val cur = lanJoinRequests; if (cur.any { it.id == id }) lanJoinRequests = cur.filterNot { it.id == id } } }
        "mesh_device_revoked" -> { val id = p["id"]?.asDisplayString().orEmpty(); if (id.isNotEmpty()) { val cur = pairedMeshDevices; val next = cur.filterNot { it.id == id }; if (cur != next) pairedMeshDevices = next }; scope.launch { if (seq == connSeq) runCatching { refreshClusterStatus() } } }
        "mesh_invite_used" -> { val ev = runCatching { HubJson.decodeFromJsonElement<MeshInviteUsedEvent>(p) }.getOrNull() ?: return; if (ev.inviteId.isNotEmpty()) { lastMeshInviteUsed = ev; val displayName = ev.deviceName.trim().ifEmpty { "Device" }; showToast(L.t("meshInviteJoinedToast", mapOf("name" to displayName))) } }
        "wakeup_updated" -> {
            val ev = runCatching { HubJson.decodeFromJsonElement<WakeupUpdatedEvent>(p) }.getOrNull() ?: return
            applyWakeupsUpdate(ev.targetKind, ev.targetId, ev.wakeups)
        }
        "resync_required" -> { requestResyncSnapshot(url, tok, seq) }
    }
}
