package ai.pebble.android.data
internal val ACTIVE_CLONE_TASK_STATUSES: Set<String> = setOf("running", "queued", "waiting_approval", "waiting_question", "waiting_secret", "waiting_takeover", "waiting_confirm"); internal fun isWorkingCloneStatus(status: String?): Boolean = status?.trim()?.lowercase() in ACTIVE_CLONE_TASK_STATUSES
internal sealed interface BotActivityNotificationPlan {
    data class Update(val statusText: String, val stepCount: Int, val showInterruptAction: Boolean) : BotActivityNotificationPlan
    data class End(val summary: String) : BotActivityNotificationPlan
    data object Cancel : BotActivityNotificationPlan
    data object None : BotActivityNotificationPlan
}
internal class CloneActivityTracker {
    private val mainBusyBots = HashSet<String>(); private val activeClonesByBot = HashMap<String, LinkedHashSet<String>>(); private val taskToBot = HashMap<String, String>(); private val cloneTools = HashMap<String, String>(); private val ongoingNotifiedBots = HashSet<String>(); private val ignoredCrossBotTasks = HashMap<String, String>()
    fun isMainBusy(botId: String): Boolean = botId in mainBusyBots
    fun activeCloneIds(botId: String): Set<String> = activeClonesByBot[botId]?.toSet().orEmpty()
    fun activeCloneCount(botId: String): Int = activeClonesByBot[botId]?.size ?: 0
    fun isBotActive(botId: String): Boolean = botId in mainBusyBots || activeCloneCount(botId) > 0
    fun activeBotIds(): Set<String> { val out = HashSet<String>(mainBusyBots); for ((bid, clones) in activeClonesByBot) { if (clones.isNotEmpty()) out.add(bid) }; return out }
    fun botIdForTask(taskId: String): String? = taskToBot[taskId]
    fun hasOngoingActivity(botId: String): Boolean = botId in ongoingNotifiedBots
    fun setMainBusy(botId: String, busy: Boolean): Boolean { if (botId.isEmpty()) return false; return if (busy) { ongoingNotifiedBots.add(botId); mainBusyBots.add(botId) } else { mainBusyBots.remove(botId) } }; fun syncTasksForBot(botId: String, taskList: List<BotTask>) { if (botId.isEmpty()) return; val prev = activeClonesByBot.remove(botId).orEmpty(); for (tid in prev) { if (taskToBot[tid] == botId) { taskToBot.remove(tid); cloneTools.remove(tid) } }; ignoredCrossBotTasks.entries.removeAll { it.value == botId }; val next = LinkedHashSet<String>(); for (tk in taskList) { val tid = tk.id.trim(); if (tid.isEmpty()) continue; if (tk.isCrossBotCollab) { ignoredCrossBotTasks[tid] = botId; cloneTools.remove(tid); if (taskToBot[tid] == botId) taskToBot.remove(tid); continue }; ignoredCrossBotTasks.remove(tid); taskToBot[tid] = botId; if (isWorkingCloneStatus(tk.status)) { next.add(tid) } }; if (next.isNotEmpty()) { activeClonesByBot[botId] = next; ongoingNotifiedBots.add(botId) } }; fun onTaskUpserted(task: BotTask): Boolean { val bid = task.botId.trim(); val tid = task.id.trim(); if (bid.isEmpty() || tid.isEmpty()) return false; if (task.isCrossBotCollab) { ignoredCrossBotTasks[tid] = bid; cloneTools.remove(tid); if (taskToBot[tid] == bid) taskToBot.remove(tid); val set = activeClonesByBot[bid]; val removed = set?.remove(tid) == true; if (set != null && set.isEmpty()) { activeClonesByBot.remove(bid) }; return removed }; ignoredCrossBotTasks.remove(tid); taskToBot[tid] = bid; return if (isWorkingCloneStatus(task.status)) { val set = activeClonesByBot.getOrPut(bid) { LinkedHashSet() }; set.add(tid); ongoingNotifiedBots.add(bid); true } else { cloneTools.remove(tid); val set = activeClonesByBot[bid]; val removed = set?.remove(tid) == true; if (set != null && set.isEmpty()) { activeClonesByBot.remove(bid) }; removed } }
    fun onTaskCompleted(task: BotTask): Boolean { val bid = task.botId.trim(); val tid = task.id.trim(); if (tid.isEmpty()) return false; val resolvedBot = bid.ifEmpty { taskToBot[tid].orEmpty() }; cloneTools.remove(tid); if (task.isCrossBotCollab) { ignoredCrossBotTasks[tid] = resolvedBot; if (resolvedBot.isNotEmpty() && taskToBot[tid] == resolvedBot) taskToBot.remove(tid); val set = if (resolvedBot.isNotEmpty()) activeClonesByBot[resolvedBot] else null; val removed = set?.remove(tid) == true; if (set != null && set.isEmpty()) { activeClonesByBot.remove(resolvedBot) }; return removed }; if (resolvedBot.isEmpty()) return false; taskToBot[tid] = resolvedBot; val set = activeClonesByBot[resolvedBot]; val removed = set?.remove(tid) == true; if (set != null && set.isEmpty()) { activeClonesByBot.remove(resolvedBot) }; return removed }; fun onTaskToolUse(taskId: String, botIdHint: String?, tool: String): String? { val tid = taskId.trim(); if (tid.isEmpty() || tid in ignoredCrossBotTasks) return null; val bid = botIdHint?.trim()?.takeIf { it.isNotEmpty() } ?: taskToBot[tid] ?: return null; taskToBot[tid] = bid; val set = activeClonesByBot.getOrPut(bid) { LinkedHashSet() }; set.add(tid); ongoingNotifiedBots.add(bid); val cleanTool = tool.trim(); if (cleanTool.isNotEmpty()) { cloneTools[tid] = cleanTool } else { cloneTools.remove(tid) }; return bid }; fun latestCloneTool(botId: String, preferredTaskId: String? = null): String? { val pref = preferredTaskId?.trim().orEmpty(); if (pref.isNotEmpty()) { val t = cloneTools[pref]?.takeIf { it.isNotBlank() }; if (t != null) return t }; val active = activeClonesByBot[botId] ?: return null; return active.lastOrNull { !cloneTools[it].isNullOrBlank() }?.let { cloneTools[it] } }
    fun removeBot(botId: String) { mainBusyBots.remove(botId); ongoingNotifiedBots.remove(botId); activeClonesByBot.remove(botId)?.forEach { tid -> cloneTools.remove(tid); if (taskToBot[tid] == botId) taskToBot.remove(tid) }; taskToBot.entries.removeAll { it.value == botId }; ignoredCrossBotTasks.entries.removeAll { it.value == botId } }; fun clear() { mainBusyBots.clear(); activeClonesByBot.clear(); taskToBot.clear(); cloneTools.clear(); ongoingNotifiedBots.clear(); ignoredCrossBotTasks.clear() }
    fun resolveNotificationPlan(botId: String, inForeground: Boolean, compacting: Boolean, mainTool: String?, mainSteps: Int, preferredCloneTaskId: String? = null, summaryProvider: () -> String = { "" }, translate: (String, Map<String, Any>) -> String): BotActivityNotificationPlan {
        val mainBusy = isMainBusy(botId); val cloneCount = activeCloneCount(botId)
        if (mainBusy) {
            ongoingNotifiedBots.add(botId); if (inForeground) return BotActivityNotificationPlan.None
            val label = when {
                compacting -> translate("ctxCompactingStatus", emptyMap())
                !mainTool.isNullOrBlank() -> translate("callingTool", mapOf("tool" to mainTool))
                else -> translate("thinking", emptyMap())
            }
            return BotActivityNotificationPlan.Update(statusText = label, stepCount = mainSteps.coerceAtLeast(0), showInterruptAction = true)
        }
        if (cloneCount > 0) { ongoingNotifiedBots.add(botId); if (inForeground) return BotActivityNotificationPlan.None; val cloneCountLabel = if (cloneCount == 1) { translate("subBotsWorkingOne", emptyMap()) } else { translate("subBotsWorkingCount", mapOf("n" to cloneCount)) }; val cloneTool = latestCloneTool(botId, preferredCloneTaskId); val statusText = if (!cloneTool.isNullOrBlank()) { "$cloneCountLabel · ${translate("callingTool", mapOf("tool" to cloneTool))}" } else { cloneCountLabel }; return BotActivityNotificationPlan.Update(statusText = statusText, stepCount = 0, showInterruptAction = false) }; val hadOngoing = ongoingNotifiedBots.remove(botId); return if (hadOngoing && !inForeground) { BotActivityNotificationPlan.End(summary = summaryProvider()) } else { BotActivityNotificationPlan.Cancel }
    }
}
internal class ActivityNotificationThrottle(private val minIntervalMs: Long = 1000L) {
    private val lastPostedAtMs = HashMap<String, Long>()
    fun checkDelayMs(botId: String, nowMs: Long, immediate: Boolean): Long {
        if (immediate || minIntervalMs <= 0L) {
            lastPostedAtMs[botId] = nowMs
            return 0L
        }
        val prev = lastPostedAtMs[botId]
        if (prev == null || (nowMs - prev) >= minIntervalMs) {
            lastPostedAtMs[botId] = nowMs
            return 0L
        }
        return (minIntervalMs - (nowMs - prev)).coerceAtLeast(1L)
    }
    fun onTrailingFired(botId: String, nowMs: Long) {
        lastPostedAtMs[botId] = nowMs
    }
    fun clear(botId: String) {
        lastPostedAtMs.remove(botId)
    }
    fun clearAll() {
        lastPostedAtMs.clear()
    }
}
