package ai.pebble.android.data

import ai.pebble.android.i18n.L
import ai.pebble.android.notify.NotificationHelper
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.decodeFromJsonElement

internal fun PebbleStore.startStreamImpl(url: String, tok: String) {
    val seq = connSeq
    sseGen += 1
    invalidateSyncedMessages()
    stream.start(
        scope = scope,
        base = url,
        token = tok,
        onStatus = { ok ->
            if (seq != connSeq) return@start
            if (!ok) {
                sseGen += 1
                invalidateSyncedMessages()
            }
            online = ok
        },
        onUnauthorized = {
            if (seq != connSeq) return@start
            sseGen += 1
            invalidateSyncedMessages()
            connState = ConnState.UNAUTHORIZED
            connError = L.t("needsToken")
            clearActiveNotificationsAndService()
        },
        onResyncNeeded = {
            if (seq != connSeq) return@start
            requestResyncSnapshot(url, tok, seq)
        },
        onEvent = { type, payload ->
            if (seq != connSeq) return@start
            handleEvent(type, payload, url, tok, seq)
        },
    )
}

internal fun PebbleStore.appendTaskToolStep(taskId: String, p: JsonObject) {
    val current = taskEvents[taskId].orEmpty()
    val next = mergeTaskToolEvent(current, taskId, p)
    if (next !== current) {
        taskEvents[taskId] = next
    }
}

private fun recentToolsForTurn(turn: LiveTurn?, fallbackTool: String? = null): List<String> {
    val out = mutableListOf<String>()
    fun append(raw: String?) {
        val t = raw?.trim().orEmpty()
        if (t.isEmpty()) return
        val compact = if (t.length > 32) t.take(31) + "…" else t
        if (out.lastOrNull() != compact) {
            out.add(compact)
            if (out.size > 5) out.removeAt(0)
        }
    }
    turn?.steps?.sortedBy { it.seq }?.forEach { append(it.tool) }
    append(turn?.lastTool)
    append(fallbackTool)
    return out
}

internal fun PebbleStore.syncBotActivityNotification(
    botId: String,
    preferredCloneTaskId: String? = null,
    completedSteps: Int = 0,
) {
    if (botId.isBlank()) return
    val botIdx = bots.indexOfFirst { it.id == botId }
    val bot = bots.getOrNull(botIdx)
    val botName = bot?.displayName ?: botId
    val plan = cloneActivity.resolveNotificationPlan(
        botId = botId,
        inForeground = inForeground,
        compacting = bot?.compacting == true,
        mainTool = tools[botId],
        mainSteps = botSteps[botId] ?: 0,
        preferredCloneTaskId = preferredCloneTaskId,
        summaryProvider = {
            val preview = last[botId]?.let { formatLastMessagePreview(it) { key -> L.t(key) } }.orEmpty()
            when {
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
            val turn = liveTurns[botId] ?: bot?.liveTurn
            NotificationHelper.updateBotActivity(
                context = appContext,
                botId = botId,
                botName = botName,
                statusText = plan.statusText,
                stepCount = plan.stepCount,
                showInterruptAction = plan.showInterruptAction,
                botAvatar = bot?.avatar,
                botColor = bot?.color,
                botIndex = botIdx,
                recentTools = recentToolsForTurn(turn, if (plan.showInterruptAction) tools[botId] else null),
            )
        }
        is BotActivityNotificationPlan.End -> {
            NotificationHelper.endBotActivity(
                context = appContext,
                botId = botId,
                botName = botName,
                summary = plan.summary,
                notify = activeChat != botId,
                botAvatar = bot?.avatar,
                botColor = bot?.color,
                botIndex = botIdx,
            )
        }
        BotActivityNotificationPlan.Cancel -> {
            NotificationHelper.cancelBotActivity(appContext, botId)
        }
        BotActivityNotificationPlan.None -> Unit
    }
}

private fun PebbleStore.handleEvent(type: String, p: JsonObject, url: String, tok: String, seq: Int) {
    when (type) {
        "message" -> {
            val bid = p["botId"]?.asDisplayString() ?: return
            val m = runCatching { HubJson.decodeFromJsonElement<ChatMessage>(p) }.getOrNull() ?: return
            if (m.role == "agent_reply") {
                val prevLive = liveTurns[bid]
                val matchesLive = prevLive != null &&
                    (prevLive.turn == null || prevLive.turn <= 0 || m.turn == null || m.turn <= 0 || m.turn == prevLive.turn) &&
                    (prevLive.sessionId.isNullOrEmpty() || m.sessionId.isNullOrEmpty() || prevLive.sessionId == m.sessionId)
                if (matchesLive) {
                    val prevKey = prevLive?.turnId?.takeIf { it.isNotEmpty() } ?: "live_$bid"
                    if (expandedReplyKeys.remove(prevKey) == true && m.id.isNotEmpty()) {
                        expandedReplyKeys[m.id] = true
                    }
                    clearLiveTurn(bid)
                }
            } else if (m.role == "assistant") {
                val isTurnFinal = (m.durationMs ?: 0.0) > 0.0 ||
                    (m.costUsd ?: 0.0) > 0.0 ||
                    (m.contextTokens ?: 0) > 0 ||
                    !m.tools.isNullOrEmpty()
                val prevLive = liveTurns[bid]
                if (isTurnFinal && prevLive != null && prevLive.turn != null && prevLive.turn > 0 && m.turn == prevLive.turn &&
                    (prevLive.sessionId.isNullOrEmpty() || prevLive.sessionId == m.sessionId)
                ) {
                    clearLiveTurn(bid)
                }
            }
            pushIncoming(bid, m)
        }
        "message_updated" -> {
            val bid = p["botId"]?.asDisplayString() ?: return
            val m = runCatching { HubJson.decodeFromJsonElement<ChatMessage>(p) }.getOrNull() ?: return
            updateIncoming(bid, m)
        }
        "bot_status" -> {
            val st = runCatching { HubJson.decodeFromJsonElement<BotStatus>(p) }.getOrNull() ?: return
            val wasBusy = bots.firstOrNull { it.id == st.id }?.isBusy == true
            upsertBot(st)
            if (st.isBusy && !st.compacting) {
                activeBusyBots.add(st.id)
                cloneActivity.setMainBusy(st.id, true)
                if (st.liveTurn != null) {
                    mergeLiveTurnFromStatus(st.id, st.liveTurn)
                } else if (liveTurns[st.id]?.turnId?.isNotEmpty() == true) {
                    clearLiveTurn(st.id)
                }
                if (!wasBusy) botSteps[st.id] = 0
                syncBotActivityNotification(st.id)
            } else if (!st.isBusy) {
                if (tools.containsKey(st.id)) tools.remove(st.id)
                liveTurns[st.id]?.turnId?.takeIf { it.isNotEmpty() }?.let { expandedReplyKeys.remove(it) }
                expandedReplyKeys.remove("live_${st.id}")
                clearLiveTurn(st.id)
                activeBusyBots.remove(st.id)
                cloneActivity.setMainBusy(st.id, false)
                val steps = botSteps.remove(st.id) ?: 0
                syncBotActivityNotification(st.id, completedSteps = steps)
            } else {
                if (tools.containsKey(st.id)) tools.remove(st.id)
                liveTurns[st.id]?.turnId?.takeIf { it.isNotEmpty() }?.let { expandedReplyKeys.remove(it) }
                expandedReplyKeys.remove("live_${st.id}")
                clearLiveTurn(st.id)
                activeBusyBots.add(st.id)
                cloneActivity.setMainBusy(st.id, true)
                syncBotActivityNotification(st.id)
            }
            syncBackgroundService()
        }
        "tool_use" -> {
            val bid = p["botId"]?.asDisplayString() ?: return
            val tool = p["tool"]?.asDisplayString().orEmpty()
            if (tools[bid] != tool) tools[bid] = tool
            applyToolUseEvent(bid, p)
            if (tool.isNotBlank()) {
                val steps = (botSteps[bid] ?: 0) + 1
                botSteps[bid] = steps
                syncBotActivityNotification(bid)
            }
        }
        "bot_created" -> {
            val st = runCatching { HubJson.decodeFromJsonElement<BotStatus>(p) }.getOrNull() ?: return
            if (bots.none { it.id == st.id }) bots = bots + st
        }
        "bot_deleted" -> {
            val bid = p["id"]?.asDisplayString() ?: p["botId"]?.asDisplayString() ?: return
            removeBotState(bid)
        }
        "bot_trash_updated" -> {
            scope.launch {
                if (seq == connSeq) {
                    runCatching { loadTrashedBots() }
                }
            }
        }
        "nodes_changed" -> {
            val arr = p["nodes"] as? JsonArray ?: return
            nodes = runCatching { HubJson.decodeFromJsonElement<List<NodeInfo>>(arr) }.getOrDefault(nodes)
        }
        "settings_changed" -> {
            scope.launch {
                if (seq == connSeq) {
                    runCatching { loadSettings() }
                }
            }
        }
        "projects_changed", "project_updated" -> {
            val projectId = p["projectId"]?.asDisplayString().orEmpty()
            val action = p["action"]?.asDisplayString().orEmpty()
            scope.launch {
                if (seq != connSeq || !supports("projects")) return@launch
                if (action == "deleted" && projectId.isNotBlank()) {
                    projects = projects.filterNot { it.config.id == projectId }
                    projectStatuses.remove(projectId)
                }
                runCatching { refreshProjects() }
                if (projectId.isNotBlank() && action != "deleted" && projectStatuses.containsKey(projectId)) {
                    runCatching { fetchProjectStatus(projectId) }
                }
            }
        }
        "project_synced" -> {
            val projectId = p["projectId"]?.asDisplayString().orEmpty()
            scope.launch {
                if (seq != connSeq || !supports("projects")) return@launch
                if (projectId.isNotBlank()) {
                    runCatching { refreshProject(projectId) }
                    runCatching { fetchProjectStatus(projectId) }
                } else {
                    runCatching { refreshProjects() }
                }
            }
        }
        "vault_updated" -> {
            vaultRefreshSeq += 1
            if (vaultStatus != null || vaultItems.isNotEmpty()) {
                scope.launch {
                    if (seq != connSeq || !supports("vault")) return@launch
                    runCatching { refreshVault(quiet = true) }
                }
            }
        }
        "desktop_target" -> {
            val at = runCatching { HubJson.decodeFromJsonElement<ActiveDesktopTarget>(p) }.getOrNull() ?: return
            activeDesktopTarget = at
        }
        "stage_open" -> {
            val ev = runCatching { HubJson.decodeFromJsonElement<StageOpenEvent>(p) }.getOrNull() ?: return
            pendingStageOpen = ev
        }
        "takeover" -> {
            val arr = p["items"] as? JsonArray ?: return
            val list = runCatching { HubJson.decodeFromJsonElement<List<TakeoverRequest>>(arr) }.getOrDefault(emptyList())
            takeovers = list
            val nextIds = list.map { it.id }.toSet()
            for (oldId in activeTakeoverIds - nextIds) {
                NotificationHelper.cancelTakeoverAlert(appContext, oldId)
            }
            for (item in list) {
                if (item.id !in activeTakeoverIds && !inForeground) {
                    val botIdx = item.botId?.let { bid -> bots.indexOfFirst { it.id == bid } } ?: -1
                    val botObj = if (botIdx >= 0) bots[botIdx] else null
                    NotificationHelper.showTakeoverAlert(
                        context = appContext,
                        id = item.id,
                        reason = item.reason.orEmpty(),
                        target = item.target ?: "local",
                        botId = item.botId,
                        botAvatar = botObj?.avatar,
                        botColor = botObj?.color,
                        botIndex = botIdx,
                    )
                }
            }
            activeTakeoverIds.clear()
            activeTakeoverIds.addAll(nextIds)
        }
        "questions" -> {
            val arr = p["items"] as? JsonArray ?: return
            questions = runCatching { HubJson.decodeFromJsonElement<List<PendingQuestion>>(arr) }.getOrDefault(emptyList())
        }
        "secret_requests" -> {
            val arr = p["items"] as? JsonArray ?: return
            secrets = runCatching { HubJson.decodeFromJsonElement<List<PendingSecretRequest>>(arr) }.getOrDefault(emptyList())
        }
        "approvals" -> {
            val arr = p["items"] as? JsonArray ?: return
            val list = runCatching { HubJson.decodeFromJsonElement<List<PendingApproval>>(arr) }.getOrDefault(emptyList())
            approvals = list
            val nextIds = list.map { it.id }.toSet()
            for (oldId in activeApprovalIds - nextIds) {
                NotificationHelper.cancelApprovalAlert(appContext, oldId)
            }
            for (item in list) {
                if (item.id !in activeApprovalIds && (!inForeground || activeChat != item.botId)) {
                    val botIdx = bots.indexOfFirst { it.id == item.botId }
                    val botObj = bots.getOrNull(botIdx)
                    val bName = item.botName ?: botObj?.displayName ?: item.botId
                    val label = item.toolName.ifBlank { item.title.orEmpty() }
                    val sum = item.summary.orEmpty().trim()
                    val alias = item.taskAlias?.trim()?.removePrefix("@")?.trim().orEmpty()
                    val clonePrefix = when {
                        alias.isNotEmpty() -> L.t("cloneFromBadge", mapOf("name" to alias))
                        !item.taskTitle.isNullOrBlank() -> L.t("cloneSourceBadge", mapOf("name" to item.taskTitle.trim()))
                        !item.taskId.isNullOrBlank() -> L.t("cloneSourceBadge", mapOf("name" to item.taskId.trim()))
                        else -> ""
                    }
                    val detail = listOf(label, sum).filter { it.isNotEmpty() }.joinToString(": ")
                    val body = listOf(clonePrefix, detail).filter { it.isNotEmpty() }.joinToString(" · ")
                    NotificationHelper.showApprovalAlert(
                        context = appContext,
                        id = item.id,
                        botId = item.botId,
                        botName = bName,
                        summary = body,
                        botAvatar = botObj?.avatar,
                        botColor = botObj?.color,
                        botIndex = botIdx,
                    )
                }
            }
            activeApprovalIds.clear()
            activeApprovalIds.addAll(nextIds)
        }
        "routine_updated", "routine_run" -> {
            if (type == "routine_run") {
                val run = runCatching { HubJson.decodeFromJsonElement<RoutineRun>(p) }.getOrNull()
                val bid = p["botId"]?.asDisplayString().orEmpty()
                if (run != null && run.status == "error" && bid.isNotEmpty() && (!inForeground || activeChat != bid)) {
                    val botIdx = bots.indexOfFirst { it.id == bid }
                    val botObj = bots.getOrNull(botIdx)
                    val botName = botObj?.displayName ?: bid
                    val rtName = (run.routineName ?: run.routineId).orEmpty().trim()
                    val subtitle = if (rtName.isEmpty()) null else L.t("rtRunErrorTitle", mapOf("name" to rtName))
                    val title = if (subtitle == null) botName else "$botName · $subtitle"
                    val errBody = plainPreview(run.error.orEmpty().trim()).ifEmpty { L.t("rtStatusError") }
                    NotificationHelper.showBotMessageAlert(
                        context = appContext,
                        id = "routine-err-${run.id}",
                        botId = bid,
                        title = title,
                        body = errBody,
                        botName = botName,
                        botAvatar = botObj?.avatar,
                        botColor = botObj?.color,
                        botIndex = botIdx,
                        subtitle = subtitle,
                    )
                }
            }
            val bid = p["botId"]?.asDisplayString() ?: return
            scope.launch {
                runCatching { ApiClient(url, tok).call<RoutinesResp>("/api/bots/${encodeURIComponent(bid)}/routines") }
                    .getOrNull()?.routines?.let { list ->
                        if (seq == connSeq) {
                            routines[bid] = list.map { item -> if (item.botId.isNullOrBlank()) item.copy(botId = bid) else item }
                            syncBotRoutineErrorCount(bid)
                        }
                    }
            }
        }
        "task_created" -> {
            val task = runCatching { HubJson.decodeFromJsonElement<BotTask>(p) }.getOrNull() ?: return
            taskStreamText[task.id] = task.liveText.orEmpty()
            upsertBotTask(task)
            syncBotActivityNotification(task.botId, preferredCloneTaskId = task.id)
            syncBackgroundService()
        }
        "task_updated" -> {
            val task = runCatching { HubJson.decodeFromJsonElement<BotTask>(p) }.getOrNull() ?: return
            val prevStatus = tasks[task.botId]?.firstOrNull { it.id == task.id }?.status
            val wasRunning = prevStatus == "running"
            if (!task.isActive || task.status != "running") {
                taskTools.remove(task.id)
                taskStreamText.remove(task.id)
            } else if (!wasRunning && task.status == "running") {
                taskStreamText[task.id] = task.liveText.orEmpty()
            }
            upsertBotTask(task)
            syncBotActivityNotification(task.botId, preferredCloneTaskId = task.id)
            syncBackgroundService()
        }
        "task_event" -> {
            val ev = runCatching { HubJson.decodeFromJsonElement<BotTaskEvent>(p) }.getOrNull() ?: return
            if (ev.taskId.isBlank()) return
            val existing = taskEvents[ev.taskId].orEmpty().toMutableList()
            val lastSeq = existing.lastOrNull()?.seq
            if (lastSeq != null && ev.seq > lastSeq) {
                existing.add(ev)
            } else {
                val idx = existing.indexOfFirst { it.seq == ev.seq }
                if (idx >= 0) {
                    existing[idx] = ev
                } else {
                    existing.add(ev)
                    if (existing.size > 1) existing.sortBy { it.seq }
                }
            }
            taskEvents[ev.taskId] = existing
            if (ev.seq > (taskFetchedSeq[ev.taskId] ?: 0L)) {
                taskFetchedSeq[ev.taskId] = ev.seq
            }
        }
        "task_completed" -> {
            val task = runCatching { HubJson.decodeFromJsonElement<BotTask>(p) }.getOrNull() ?: return
            upsertBotTask(task)
            cloneActivity.onTaskCompleted(task)
            taskTools.remove(task.id)
            taskStreamText.remove(task.id)
            syncBotActivityNotification(task.botId)
            syncBackgroundService()
        }
        "task_chunk" -> {
            val taskId = p["taskId"]?.asDisplayString() ?: return
            val chunk = p["chunk"]?.asDisplayString().orEmpty()
            if (chunk.isNotEmpty()) {
                taskStreamText[taskId] = ((taskStreamText[taskId] ?: "") + chunk).takeLast(MAX_LIVE_TEXT_CHARS)
            }
        }
        "turn_chunk" -> {
            val bid = p["botId"]?.asDisplayString() ?: return
            applyTurnChunkEvent(bid, p)
        }
        "turn_plan" -> {
            val bid = p["botId"]?.asDisplayString() ?: return
            applyTurnPlanEvent(bid, p)
        }
        "task_tool_use" -> {
            val taskId = p["taskId"]?.asDisplayString() ?: return
            val tool = p["tool"]?.asDisplayString().orEmpty()
            taskTools[taskId] = tool
            taskToolSeq[taskId] = (taskToolSeq[taskId] ?: 0) + 1
            appendTaskToolStep(taskId, p)
            val botId = cloneActivity.onTaskToolUse(
                taskId = taskId,
                botIdHint = p["botId"]?.asDisplayString(),
                tool = tool,
            )
            if (botId != null) {
                syncBotActivityNotification(botId, preferredCloneTaskId = taskId)
                syncBackgroundService()
            }
        }
        "ripple_created", "ripple_updated" -> {
            val ripple = runCatching { HubJson.decodeFromJsonElement<Ripple>(p) }.getOrNull() ?: return
            upsertRipple(ripple)
            rippleEventSeq[ripple.id] = (rippleEventSeq[ripple.id] ?: 0) + 1
        }
        "ripple_post" -> {
            val post = runCatching { HubJson.decodeFromJsonElement<RipplePost>(p) }.getOrNull() ?: return
            val list = ripplePosts[post.rippleId].orEmpty().toMutableList()
            val lastSeq = list.lastOrNull()?.seq
            if (lastSeq != null && post.seq > lastSeq) {
                list.add(post)
                ripplePosts[post.rippleId] = list
            } else if (list.none { it.seq == post.seq }) {
                list.add(post)
                if (list.size > 1) list.sortBy { it.seq }
                ripplePosts[post.rippleId] = list
            }
            rippleEventSeq[post.rippleId] = (rippleEventSeq[post.rippleId] ?: 0) + 1
        }
        "cache_probe_updated" -> {
            val job = runCatching { HubJson.decodeFromJsonElement<CacheProbeJob>(p) }.getOrNull() ?: return
            upsertCacheProbeJob(job)
            if (job.isTerminal) {
                scope.launch {
                    if (seq == connSeq) {
                        runCatching { loadCacheWindows() }
                    }
                }
            }
        }
        "local_embed_status" -> {
            val st = runCatching { HubJson.decodeFromJsonElement<LocalEmbedStatus>(p) }.getOrNull() ?: return
            localEmbedStatus = st
        }
        "update_status" -> {
            val st = runCatching { HubJson.decodeFromJsonElement<UpdateStatus>(p) }.getOrNull() ?: return
            updateStatus = st
        }
        "sync_merged" -> {
            val synced = p["messagesSynced"]?.asDisplayString()?.toIntOrNull() ?: 0
            if (synced > 0) {
                val targeted = p["botIds"]?.asStringList()?.filter { it.isNotBlank() }?.toSet().orEmpty()
                if (targeted.isEmpty()) {
                    sseGen += 1
                    invalidateSyncedMessages()
                } else {
                    targeted.forEach { bid ->
                        syncedMessageBots.remove(bid)
                        messageEtags.remove(bid)
                    }
                }
                scope.launch {
                    if (seq != connSeq) return@launch
                    activeChat?.let { bid ->
                        if (targeted.isEmpty() || bid in targeted) {
                            runCatching { loadMessages(bid, force = true) }
                        }
                    }
                    runCatching { refreshBots() }
                }
            }
        }
        "mesh_join_request" -> {
            val req = runCatching { HubJson.decodeFromJsonElement<LANJoinRequestView>(p) }.getOrNull() ?: return
            if (req.id.isNotEmpty()) {
                lanJoinRequests = lanJoinRequests.filterNot { it.id == req.id } + req
            }
        }
        "mesh_join_request_resolved" -> {
            val id = p["id"]?.asDisplayString().orEmpty()
            if (id.isNotEmpty()) {
                lanJoinRequests = lanJoinRequests.filterNot { it.id == id }
            }
        }
        "mesh_invite_used" -> {
            val ev = runCatching { HubJson.decodeFromJsonElement<MeshInviteUsedEvent>(p) }.getOrNull() ?: return
            if (ev.inviteId.isNotEmpty()) {
                lastMeshInviteUsed = ev
                val displayName = ev.deviceName.trim().ifEmpty { "Device" }
                showToast(L.t("meshInviteJoinedToast", mapOf("name" to displayName)))
            }
        }
        "resync_required" -> {
            requestResyncSnapshot(url, tok, seq)
        }
    }
}
