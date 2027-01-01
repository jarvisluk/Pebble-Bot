package ai.pebble.android.ui.chat
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.tween
import androidx.compose.runtime.Immutable
import androidx.compose.foundation.background; import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.BoxWithConstraints; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.widthIn; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.HorizontalDivider; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton; import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.SegmentedButton; import androidx.compose.material3.SegmentedButtonDefaults; import androidx.compose.material3.SingleChoiceSegmentedButtonRow; import androidx.compose.material3.Surface; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.derivedStateOf; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.platform.testTag; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.SpanStyle; import androidx.compose.ui.text.buildAnnotatedString; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.text.withStyle; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.BotTask; import ai.pebble.android.data.NodeInfo
import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.Ripple; import ai.pebble.android.data.StageKind; import ai.pebble.android.data.StageRef; import ai.pebble.android.data.TakeoverRequest; import ai.pebble.android.data.errText; import ai.pebble.android.data.formatDurationMs; import ai.pebble.android.data.formatPermissionClampBadgeText; import ai.pebble.android.data.formatShortTime; import ai.pebble.android.data.parseIsoInstant; import ai.pebble.android.data.resolveTaskPermissionClamp; import ai.pebble.android.ui.desktop.StageStateOps; import ai.pebble.android.ui.theme.BotAccent; import ai.pebble.android.ui.theme.BotAvatar; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.LocalReduceMotion; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.PebblePalette; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.StatusIndicator; import ai.pebble.android.ui.theme.TagPill; import ai.pebble.android.ui.theme.WorkspacePanelMetrics; import ai.pebble.android.ui.theme.pebbleMoodFor; import ai.pebble.android.ui.theme.scaledIconDp; import kotlinx.coroutines.launch
internal enum class TaskFilterKind { ALL, WORKER, ROUTINE, DESKTOP }
internal fun taskDeviceLabel(deviceId: String?, nodes: List<NodeInfo>): String? { val clean = deviceId.orEmpty().trim(); if (clean.isEmpty() || clean == "local") return null; val match = nodes.firstOrNull { it.id == clean }; return match?.name?.takeIf { it.isNotEmpty() } ?: clean }
internal fun taskStatusColors(status: String, p: PebblePalette, stalled: Boolean = false, pendingSummary: Boolean = false): Pair<Color, Color> {
    if (stalled) return p.busyInk to p.busy.copy(alpha = 0.18f)
    if (pendingSummary && status == "completed") return p.busyInk to p.s1
    return when (status) {
        "running" -> p.sageInk to p.sage; "queued", "waiting" -> p.text2 to p.s1; "waiting_approval", "waiting_question", "waiting_secret", "waiting_takeover", "waiting_confirm", "paused_quota", "paused_offline" -> p.busyInk to p.busy.copy(alpha = 0.16f); "completed" -> p.sageInk to p.sage; "failed" -> p.pinkInk to p.pink
        "cancelled" -> p.mute to p.s1
        else -> p.text2 to p.s1
    }
}
internal fun rippleStatusColors(status: String, p: PebblePalette): Pair<Color, Color> = when (status) {
    "active" -> p.sageInk to p.sage; "paused" -> p.busyInk to p.busy.copy(alpha = 0.16f); "completed" -> p.sageInk to p.sage
    "cancelled", "closed" -> p.mute to p.s1
    else -> p.text2 to p.s1
}
internal fun rippleStatusText(status: String, store: PebbleStore): String { val key = "rippleStatus_$status"; val value = store.t(key); return if (value == key) status else value }; internal fun taskStatusText(status: String, store: PebbleStore, stalled: Boolean = false, pendingSummary: Boolean = false, waitingDeps: Boolean = false): String { if (stalled) return store.t("taskStatus_stalled"); if (pendingSummary && status == "completed") return store.t("taskStatus_pending_summary"); if (waitingDeps && status == "queued") return store.t("taskStatus_waiting_deps"); val key = "taskStatus_$status"; val value = store.t(key); return if (value == key) status else value }; internal fun taskKindText(kind: String, store: PebbleStore): String { val key = "taskKind_$kind"; val value = store.t(key); return if (value == key) kind else value }; internal fun formatTaskProgressAgo(iso: String?, store: PebbleStore, nowMs: Long = System.currentTimeMillis()): String { val inst = parseIsoInstant(iso) ?: return ""; val deltaSec = ((nowMs - inst.toEpochMilli()) / 1000L).coerceAtLeast(0L); if (deltaSec < 45L) return store.t("taskProgressJustNow"); if (deltaSec < 3600L) { val mins = (deltaSec / 60L).coerceAtLeast(1L); return store.t("taskProgressAgo", mapOf("time" to "${mins}m")) }; val hrs = deltaSec / 3600L; val remMin = (deltaSec % 3600L) / 60L; val span = if (remMin > 0L) "${hrs}h ${remMin}m" else "${hrs}h"; return store.t("taskProgressAgo", mapOf("time" to span)) }; internal fun formatTaskCurrentAction(action: String?, store: PebbleStore): String { val raw = action.orEmpty().trim(); if (raw.isEmpty() || raw == "working") return ""; if (raw == "waiting_deps") return store.t("taskActionWaitingDeps"); if (raw == "waiting_dep_offline") return store.t("taskActionWaitingDepOffline"); if (raw == "host_offline") return store.t("taskActionHostOffline"); if (raw == "resuming") return store.t("taskActionResuming"); return raw }; internal fun subBotAvatarSeed(task: BotTask): String { val key = task.alias?.trim().orEmpty().ifEmpty { task.id.trim() }; return if (task.botId.isEmpty()) key else "${task.botId}:$key" }
internal fun parentBotColorHex(botId: String, bots: List<ai.pebble.android.data.BotStatus>): String { val idx = bots.indexOfFirst { it.id == botId }; val custom = if (idx >= 0) bots[idx].color else null; return ai.pebble.android.ui.theme.botColorHex(botId, idx, custom) }; internal fun subBotLabel(task: BotTask): String { val alias = task.alias?.trim().orEmpty(); return if (alias.isNotEmpty()) "@$alias" else task.displayTitle }; internal fun subBotComposerTargetName(task: BotTask?, fallback: String): String { val alias = task?.alias?.trim().orEmpty(); return if (alias.isNotEmpty()) "@$alias" else fallback }; internal fun subBotComposerPlaceholder(task: BotTask?, t: (String, Map<String, String>) -> String): String { val alias = task?.alias?.trim().orEmpty(); return if (alias.isNotEmpty()) { t("subBotComposerPh", mapOf("name" to "@$alias")) } else { t("subBotComposerPhDefault", emptyMap()) } }; internal fun isSubBotRunning(status: String): Boolean = status == "running"; internal fun isSubBotBlocked(status: String, stalledAt: String? = null): Boolean = (status == "running" && !stalledAt.isNullOrBlank()) || status == "waiting_approval" || status == "waiting_question" || status == "waiting_secret" || status == "waiting_takeover" || status == "waiting_confirm" || status == "paused_quota" || status == "paused_offline"; internal fun isSubBotLive(status: String, stalledAt: String? = null): Boolean = isSubBotRunning(status) || isSubBotBlocked(status, stalledAt)
private fun blockedSubBotPriority(task: BotTask): Int {
    if (task.isStalled) return 5
    return when (task.status) {
        "waiting_takeover" -> 0; "waiting_secret" -> 1; "waiting_approval" -> 2; "waiting_confirm" -> 3; "waiting_question" -> 4
        "paused_quota", "paused_offline" -> 6
        else -> 7
    }
}
internal fun blockedTasksForDock(tasks: List<BotTask>): List<BotTask> = tasks
        .filter { !it.isCrossBotCollab && isSubBotBlocked(it.status, it.stalledAt) }
        .sortedWith(compareBy<BotTask> { blockedSubBotPriority(it) } .thenByDescending { it.stalledAt ?: it.startedAt ?: it.createdAt.orEmpty() })
internal fun selectChatBannerTakeover(takeovers: List<TakeoverRequest>, botId: String): TakeoverRequest? {
    if (takeovers.isEmpty()) return null
    val bid = botId.trim()
    if (bid.isNotEmpty()) {
        takeovers.firstOrNull { it.botId.orEmpty().trim() == bid }?.let { return it }
    }
    return takeovers.firstOrNull()
}
internal fun isTaskCoveredByTopTakeover(
    task: BotTask,
    topTakeover: TakeoverRequest?,
    allTakeovers: List<TakeoverRequest>,
    botId: String,
): Boolean {
    if (topTakeover == null || task.status != "waiting_takeover") return false
    val topTaskId = topTakeover.taskId.orEmpty().trim()
    if (topTaskId.isNotEmpty()) {
        return topTaskId == task.id
    }
    val topBotId = topTakeover.botId.orEmpty().trim()
    val taskBotId = task.botId.trim().ifEmpty { botId.trim() }
    if (topBotId.isNotEmpty() && taskBotId.isNotEmpty() && topBotId != taskBotId) {
        return false
    }
    val ownedByOther = allTakeovers.any { it.id != topTakeover.id && it.taskId.orEmpty().trim() == task.id }
    return !ownedByOther
}
internal fun visibleBlockedTasksForDock(
    tasks: List<BotTask>,
    takeovers: List<TakeoverRequest>,
    botId: String,
): List<BotTask> {
    val blocked = blockedTasksForDock(tasks)
    if (blocked.isEmpty()) return blocked
    val effectiveBotId = botId.trim().ifEmpty { blocked.first().botId.trim() }
    val topTakeover = selectChatBannerTakeover(takeovers, effectiveBotId) ?: return blocked
    return blocked.filterNot { isTaskCoveredByTopTakeover(it, topTakeover, takeovers, effectiveBotId) }
}
@Immutable internal data class SubBotHeaderSummary(val runningCount: Int, val blockedCount: Int) { val totalLiveCount: Int get() = runningCount + blockedCount }
internal fun subBotHeaderSummary(tasks: List<BotTask>): SubBotHeaderSummary { var running = 0; var blocked = 0; for (tk in tasks) { if (tk.isCrossBotCollab) continue; if (isSubBotBlocked(tk.status, tk.stalledAt)) { blocked += 1 } else if (isSubBotRunning(tk.status)) { running += 1 } }; return SubBotHeaderSummary(runningCount = running, blockedCount = blocked) }; internal fun isRippleIdle(ripple: Ripple, tasks: List<BotTask>): Boolean { if (!ripple.isActive) return false; val linked = tasks.filter { it.rippleId == ripple.id }; val members = linked.ifEmpty { ripple.members.orEmpty() }; if (members.any { isSubBotLive(it.status, it.stalledAt) || it.status == "queued" }) return false; if (linked.isEmpty() && ((ripple.activeCount ?: 0) > 0 || (ripple.waitingDepsCount ?: 0) > 0)) return false; return true }
private fun findTakeoverForTask(store: PebbleStore, task: BotTask?, botId: String): TakeoverRequest? {
    if (task != null) {
        store.takeovers.firstOrNull { it.taskId == task.id }?.let { return it }
        if (task.status == "waiting_takeover") {
            val bid = task.botId.ifEmpty { botId }
            store.takeovers.firstOrNull { it.botId == bid }?.let { return it }
        }
    }
    return null
}
@Composable fun BotChatTaskStrip(store: PebbleStore, botId: String, pal: BotAccent, onSelectTask: (BotTask) -> Unit, onSelectRipple: (Ripple) -> Unit = {}, onOpenDesktop: ((String, String?) -> Unit)? = null) {
    val p = LocalPalette.current; val blocked = visibleBlockedTasksForDock(store.tasks[botId].orEmpty(), store.takeovers, botId); val top = blocked.firstOrNull() ?: return; val topLabel = subBotLabel(top); val statusLabel = taskStatusText(top.status, store, stalled = top.isStalled, pendingSummary = top.isPendingSummary)
    val isTakeover = top.status == "waiting_takeover"
    val matchedTakeover = if (isTakeover) findTakeoverForTask(store, top, botId) else null
    val deviceName = if (isTakeover) {
        StageStateOps.resolveTakeoverDeviceName(
            takeover = matchedTakeover,
            task = top,
            desktopTargets = store.desktopTargets,
            nodes = store.nodes,
            selfDeviceName = store.effectiveSelfDeviceName,
        )
    } else ""
    val baseSummary = if (blocked.size == 1) { store.t("subBotNeedAttentionSingle", mapOf("name" to topLabel, "status" to statusLabel)) } else { store.t("subBotNeedAttentionMulti", mapOf("n" to blocked.size, "name" to topLabel)) }
    val summaryText = if (deviceName.isNotEmpty()) "$baseSummary · $deviceName" else baseSummary
    Surface(color = p.busy.copy(alpha = if (p.dark) 0.16f else 0.12f), shape = RoundedCornerShape(12.dp), modifier = Modifier .fillMaxWidth() .padding(vertical = 2.dp) .border(0.75.dp, p.busy.copy(alpha = 0.42f), RoundedCornerShape(12.dp))) { Unit;
        Row(modifier = Modifier .fillMaxWidth() .padding(end = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(
                modifier = Modifier.weight(1f).heightIn(min = 48.dp).clip(RoundedCornerShape(12.dp))
                    .clickable { onSelectTask(top) }
                    .padding(start = 12.dp, end = 4.dp, top = 6.dp, bottom = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Box(modifier = Modifier .size(7.dp) .clip(CircleShape) .background(p.busy))
                BotAvatar(id = subBotAvatarSeed(top), size = 18.dp, color = parentBotColorHex(top.botId.ifEmpty { botId }, store.bots), busy = false, subBot = true, mood = "wait")
                Text(text = summaryText, color = p.busyInk, fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            }
            if (isTakeover && onOpenDesktop != null) {
                Button(
                    onClick = {
                        val dest = StageStateOps.resolveTakeoverTarget(matchedTakeover, top)
                        onOpenDesktop(dest, top.botId.ifEmpty { botId })
                    },
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                    colors = ButtonDefaults.buttonColors(containerColor = p.busy, contentColor = p.onBusy),
                ) {
                    Text(text = store.t("subBotHandleAction"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false)
                }
            } else {
                Button(onClick = { onSelectTask(top) }, contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp), colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent)) { Text(text = store.t("subBotHandleAction"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false) }
            }
        }
    }
}
@Composable internal fun SubBotTimelineCard(store: PebbleStore, botId: String, stageRef: StageRef? = null, task: BotTask? = null, inSidebar: Boolean = false, onOpenStageRef: ((StageRef) -> Unit)? = null, onOpenDesktop: ((String, String?) -> Unit)? = null) {
    val p = LocalPalette.current; val reduceMotion = LocalReduceMotion.current; val scope = rememberCoroutineScope(); val botTasks = store.tasks[botId].orEmpty(); val botRipples = store.ripples[botId].orEmpty(); val isRippleKind = stageRef?.resolvedKind == StageKind.RIPPLE
    if (isRippleKind) {
        val rippleId = stageRef?.rippleId.orEmpty(); val liveRipple = botRipples.firstOrNull { it.id == rippleId }; val linked = if (rippleId.isNotEmpty()) botTasks.filter { it.rippleId == rippleId } else emptyList(); val members = linked.ifEmpty { liveRipple?.members.orEmpty() }; val title = liveRipple?.displayTitle?.takeIf { it.isNotBlank() } ?: stageRef?.title?.takeIf { it.isNotBlank() } ?: rippleId.ifEmpty { store.t("stageRippleTab") }; val status = liveRipple?.status ?: "active"; val active = liveRipple?.isActive ?: true; val idle = liveRipple?.let { isRippleIdle(it, botTasks) } ?: false; val blockedMembers = members.filter { isSubBotBlocked(it.status, it.stalledAt) }; val runningMembers = members.filter { !isSubBotBlocked(it.status, it.stalledAt) && isSubBotRunning(it.status) }; var closing by remember(rippleId) { mutableStateOf(false) }; val isWarn = active && blockedMembers.isNotEmpty()
        val tier = resolveRippleTier(active = active)
        val firstBlocked = blockedMembers.firstOrNull()
        val firstBlockedTakeover = if (firstBlocked?.status == "waiting_takeover") findTakeoverForTask(store, firstBlocked, botId) else null
        val firstBlockedDevName = if (firstBlocked?.status == "waiting_takeover") {
            StageStateOps.resolveTakeoverDeviceName(
                takeover = firstBlockedTakeover,
                task = firstBlocked,
                desktopTargets = store.desktopTargets,
                nodes = store.nodes,
                selfDeviceName = store.effectiveSelfDeviceName,
            )
        } else ""
        val hasDirectTakeoverBtn = firstBlocked?.status == "waiting_takeover" && onOpenDesktop != null
        val (statusLabel, statusFg, dotColor) = when {
            !active -> { val (fg, _) = rippleStatusColors(status, p); Triple(rippleStatusText(status, store), fg, fg) }
            blockedMembers.isNotEmpty() -> Triple(store.t("subBotBlockedCount", mapOf("n" to blockedMembers.size)), p.busyInk, p.busy)
            runningMembers.isNotEmpty() -> Triple(store.t("subBotRunningCount", mapOf("n" to runningMembers.size)), p.sageInk, p.sageInk)
            idle -> Triple(store.t("subBotIdleBadge"), p.text2, p.mute)
            else -> { val (fg, _) = rippleStatusColors(status, p); Triple(rippleStatusText(status, store), fg, fg) }
        }
        val detailLine = when {
            blockedMembers.isNotEmpty() -> { val first = blockedMembers.first(); listOfNotNull(subBotLabel(first), taskStatusText(first.status, store), firstBlockedDevName.takeIf { it.isNotEmpty() }).joinToString(" · ") }
            runningMembers.isNotEmpty() -> { runningMembers.take(2).joinToString(" · ") { m -> val tool = store.taskTools[m.id].orEmpty(); if (tool.isNotEmpty()) "${subBotLabel(m)} · $tool" else subBotLabel(m) } }
            idle && members.isNotEmpty() -> store.t("subBotIdleMembersHint", mapOf("n" to members.size))
            members.isNotEmpty() -> store.t("subBotCountBadge", mapOf("n" to members.size))
            else -> stageRef?.subtitle.orEmpty()
        }
        val avatarMembers = (if (runningMembers.isNotEmpty()) runningMembers else members).take(3)
        val colorHex = parentBotColorHex(botId, store.bots); val openTarget = stageRef ?: StageRef(id = "ripple:$rippleId", kind = "ripple", rippleId = rippleId, title = title)
        AnimatedContent(
            targetState = tier,
            transitionSpec = {
                if (reduceMotion) {
                    fadeIn(snap()) togetherWith fadeOut(snap())
                } else {
                    fadeIn(tween(180)) togetherWith fadeOut(tween(140))
                }
            },
            label = "ripple_tier_transition",
        ) { targetTier ->
            if (targetTier == ChatCardTier.L1_LIGHT_ROW) {
                val isCompleted = status == "completed"
                val l1Meta = listOfNotNull(
                    detailLine.takeIf { it.isNotEmpty() },
                    if (!isCompleted) statusLabel else null,
                ).joinToString(" \u00b7 ")
                val l1Line = remember(title, l1Meta, p.text2, p.mute) {
                    buildAnnotatedString {
                        withStyle(SpanStyle(color = p.text2, fontWeight = FontWeight.Medium)) {
                            append(title)
                        }
                        if (l1Meta.isNotEmpty()) {
                            withStyle(SpanStyle(color = p.mute)) {
                                append(" \u00b7 ")
                                append(l1Meta)
                            }
                        }
                    }
                }
                L1LightRow(
                    onClick = { onOpenStageRef?.invoke(openTarget) },
                    onClickLabel = store.t("stageOpenAction"),
                    testTag = "chat.ripple.l1",
                ) {
                    Icon(
                        painter = painterResource(if (isCompleted) PebbleIcons.Check else PebbleIcons.Close),
                        contentDescription = null,
                        tint = if (isCompleted) p.sageInk else p.mute,
                        modifier = Modifier.size(scaledIconDp(14.dp)),
                    )
                    Text(
                        text = l1Line,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        Text(
                            text = store.t("stageOpenAction"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            maxLines = 1,
                            softWrap = false,
                        )
                        Icon(
                            painter = painterResource(PebbleIcons.ChevronRight),
                            contentDescription = null,
                            tint = p.mute,
                            modifier = Modifier.size(scaledIconDp(14.dp)),
                        )
                    }
                }
            } else {
                L3ActiveCardShell(
                    warn = isWarn,
                    modifier = Modifier.testTag("chat.ripple.l3"),
                ) {
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Row(
                            modifier = Modifier.weight(1f).heightIn(min = 48.dp).clip(CHAT_L3_SHAPE)
                                .clickable { onOpenStageRef?.invoke(openTarget) }
                                .padding(horizontal = 12.dp, vertical = 9.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            if (avatarMembers.isNotEmpty()) {
                                Row(horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                                    avatarMembers.forEach { m ->
                                        val mBlocked = isSubBotBlocked(m.status, m.stalledAt)
                                        val mRun = !mBlocked && isSubBotRunning(m.status)
                                        val mMood = when {
                                            mBlocked -> "wait"
                                            mRun -> pebbleMoodFor(store.taskTools[m.id].orEmpty(), "", false)
                                            else -> ""
                                        }
                                        BotAvatar(id = subBotAvatarSeed(m), size = 20.dp, color = colorHex, busy = mRun, subBot = true, mood = mMood)
                                    }
                                }
                            } else {
                                Box(modifier = Modifier.size(28.dp).clip(CircleShape).background(p.s1), contentAlignment = Alignment.Center) {
                                    Icon(painter = painterResource(PebbleIcons.Hub), contentDescription = null, tint = p.text2, modifier = Modifier.size(15.dp))
                                }
                            }
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Text(
                                    text = title,
                                    color = p.text,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                                ) {
                                    BreathingStatusDot(
                                        color = dotColor,
                                        animate = runningMembers.isNotEmpty() || isWarn,
                                    )
                                    Text(
                                        text = statusLabel,
                                        color = statusFg,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        softWrap = false,
                                    )
                                    if (detailLine.isNotEmpty()) {
                                        Text(
                                            text = "\u00b7 $detailLine",
                                            color = p.mute,
                                            fontSize = PebbleFont.caption,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f, fill = false),
                                        )
                                    }
                                }
                            }
                            if (!(idle && rippleId.isNotEmpty()) && !hasDirectTakeoverBtn) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                                    Text(
                                        text = if (blockedMembers.isNotEmpty()) store.t("subBotHandleAction") else store.t("stageOpenAction"),
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        softWrap = false,
                                    )
                                    Icon(painter = painterResource(PebbleIcons.ChevronRight), contentDescription = null, tint = p.mute, modifier = Modifier.size(scaledIconDp(14.dp)))
                                }
                            }
                        }
                        if (hasDirectTakeoverBtn && firstBlocked != null) {
                            Button(
                                onClick = {
                                    val dest = StageStateOps.resolveTakeoverTarget(firstBlockedTakeover, firstBlocked)
                                    onOpenDesktop?.invoke(dest, firstBlocked.botId.ifEmpty { botId })
                                },
                                colors = ButtonDefaults.buttonColors(containerColor = p.busy, contentColor = p.onBusy),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                                modifier = Modifier.padding(end = 8.dp).heightIn(min = 48.dp),
                            ) {
                                Text(text = store.t("subBotHandleAction"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false)
                            }
                        } else if (idle && rippleId.isNotEmpty()) {
                            OutlinedButton(
                                onClick = { if (!closing) { closing = true; scope.launch { runCatching { store.updateRipple(rippleId, status = "completed", cleanupWorktrees = true) }; closing = false } } },
                                enabled = !closing,
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                modifier = Modifier.padding(end = 8.dp).heightIn(min = 48.dp),
                            ) {
                                Text(text = store.t("subBotEndAction"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1)
                            }
                        }
                    }
                }
            }
        }
        return
    }
    val taskId = task?.id ?: stageRef?.taskId.orEmpty()
    val resolvedLiveTask by remember(store, botId, taskId, task) {
        derivedStateOf { task ?: store.tasks[botId]?.firstOrNull { it.id == taskId } }
    }
    val liveTask = resolvedLiveTask
    val clampInfo = liveTask?.let { resolveTaskPermissionClamp(it) }
    val status = liveTask?.status ?: stageRef?.subtitle.orEmpty().ifEmpty { "completed" }; val stalled = liveTask?.isStalled == true; val pendingSummary = liveTask?.isPendingSummary == true; val running = isSubBotRunning(status); val blocked = isSubBotBlocked(status, liveTask?.stalledAt)
    val tier = resolveSubBotTaskTier(status = status, stalled = stalled, pendingSummary = pendingSummary)
    val (statusFg, _) = taskStatusColors(status, p, stalled = stalled, pendingSummary = pendingSummary)
    val statusDotColor = when {
        blocked || stalled || pendingSummary -> p.busy
        status == "running" -> p.sageInk
        status == "failed" -> p.danger
        else -> p.mute
    }
    val statusLabel = taskStatusText(status, store, stalled = stalled, pendingSummary = pendingSummary, waitingDeps = liveTask?.isWaitingOnDeps == true)
    val title = liveTask?.let(::subBotLabel) ?: stageRef?.title?.takeIf { it.isNotBlank() } ?: taskId.ifEmpty { store.t("stageTaskTab") }; val liveTool = if (running && taskId.isNotEmpty()) store.taskTools[taskId].orEmpty() else ""; val dur = formatDurationMs(liveTask?.durationMs)
    val curAction = formatTaskCurrentAction(liveTool.ifEmpty { liveTask?.currentAction }, store)
    val progressAgo = if (status == "running") formatTaskProgressAgo(liveTask?.lastProgressAt ?: liveTask?.startedAt ?: liveTask?.createdAt, store) else ""
    val resumedHint = if (liveTask?.recoveryState == "auto_resumed") store.t("taskResumedAfterRestart") else null
    val clampLabel = clampInfo?.let { formatPermissionClampBadgeText(it, store::t) }
    val isWaitingTakeover = status == "waiting_takeover"
    val matchedTakeover = if (isWaitingTakeover) findTakeoverForTask(store, liveTask, botId) else null
    val takeoverDevName = if (isWaitingTakeover) {
        StageStateOps.resolveTakeoverDeviceName(
            takeover = matchedTakeover,
            task = liveTask,
            desktopTargets = store.desktopTargets,
            nodes = store.nodes,
            selfDeviceName = store.effectiveSelfDeviceName,
        )
    } else ""
    LaunchedEffect(taskId, liveTask == null, status) {
        if (liveTask == null && taskId.isNotEmpty() && (isSubBotLive(status) || status == "queued")) {
            runCatching { store.fetchBotTasks(botId) }
        }
    }
    val tVars: (String, Map<String, Any>) -> String = { k, vars -> if (vars.isEmpty()) store.t(k) else store.t(k, vars) }
    val metaLine = when {
        status == "queued" -> listOfNotNull(if (!liveTask?.dependsOn.isNullOrEmpty()) store.t("taskActionWaitingDeps") else null, liveTask?.harness?.takeIf { it.isNotBlank() }, clampLabel).joinToString(" · ")
        status == "running" -> listOfNotNull(curAction.ifEmpty { null }, liveTask?.harness?.takeIf { it.isNotBlank() }, progressAgo.ifEmpty { null }, resumedHint, clampLabel).joinToString(" · ")
        status == "waiting_takeover" -> listOfNotNull(matchedTakeover?.reason?.trim()?.takeIf { it.isNotEmpty() }, takeoverDevName.takeIf { it.isNotEmpty() }, liveTask?.harness?.takeIf { it.isNotBlank() }).joinToString(" · ")
        status == "waiting_confirm" -> ai.pebble.android.data.formatTaskStatusReason(liveTask?.statusReason, liveTask?.recoverySummary, tVars).ifEmpty { store.t("taskRecoveryConfirmBanner") }
        status == "paused_offline" -> ai.pebble.android.data.formatTaskStatusReason(liveTask?.statusReason, liveTask?.recoverySummary, tVars).ifEmpty { store.t("taskRecoveryOfflineBanner") }
        status == "waiting" && curAction.isNotEmpty() -> listOfNotNull(curAction, liveTask?.harness?.takeIf { it.isNotBlank() }).joinToString(" · ")
        (status == "failed" || status == "cancelled") && (liveTask?.statusReason != null || !liveTask?.error.isNullOrBlank() || !liveTask?.recoverySummary.isNullOrBlank()) -> {
            val fb = if (liveTask?.recoveryState == "device_offline" && !liveTask.recoverySummary.isNullOrBlank()) liveTask.recoverySummary else liveTask?.error
            ai.pebble.android.data.formatTaskStatusReason(liveTask?.statusReason, fb, tVars)
        }
        else -> listOfNotNull(resumedHint, liveTask?.harness?.takeIf { it.isNotBlank() }, dur.ifEmpty { null }).joinToString(" · ")
    }
    val actionLabel = when {
        blocked || stalled -> store.t("subBotHandleAction")
        status == "failed" -> store.t("subBotViewLogs")
        else -> store.t("stageOpenAction")
    }
    val openRef = stageRef ?: StageRef(id = "task:$taskId", kind = "task", taskId = taskId, title = title, subtitle = status)
    val hasDirectTakeoverBtn = isWaitingTakeover && onOpenDesktop != null
    AnimatedContent(
        targetState = tier,
        transitionSpec = {
            if (reduceMotion) {
                fadeIn(snap()) togetherWith fadeOut(snap())
            } else {
                fadeIn(tween(180)) togetherWith fadeOut(tween(140))
            }
        },
        label = "task_tier_transition",
    ) { targetTier ->
        if (targetTier == ChatCardTier.L1_LIGHT_ROW) {
            val isFailed = status == "failed"
            val isCompleted = status == "completed"
            val leadingIcon = when {
                isCompleted -> PebbleIcons.Check
                isFailed -> PebbleIcons.Warning
                else -> PebbleIcons.Close
            }
            val leadingTint = when {
                isCompleted -> p.sageInk
                isFailed -> p.danger
                else -> p.mute
            }
            val l1Meta = listOfNotNull(
                if (!isCompleted) statusLabel else null,
                metaLine.takeIf { it.isNotEmpty() },
            ).joinToString(" \u00b7 ")
            val l1Line = remember(title, l1Meta, p.text2, p.mute) {
                buildAnnotatedString {
                    withStyle(SpanStyle(color = p.text2, fontWeight = FontWeight.Medium)) {
                        append(title)
                    }
                    if (l1Meta.isNotEmpty()) {
                        withStyle(SpanStyle(color = p.mute)) {
                            append(" \u00b7 ")
                            append(l1Meta)
                        }
                    }
                }
            }
            L1LightRow(
                onClick = { onOpenStageRef?.invoke(openRef) },
                onClickLabel = actionLabel,
                testTag = "chat.task.l1",
            ) {
                Icon(
                    painter = painterResource(leadingIcon),
                    contentDescription = null,
                    tint = leadingTint,
                    modifier = Modifier.size(scaledIconDp(14.dp)),
                )
                Text(
                    text = l1Line,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    Text(
                        text = actionLabel,
                        color = if (isFailed) p.pinkInk else p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        softWrap = false,
                    )
                    Icon(
                        painter = painterResource(PebbleIcons.ChevronRight),
                        contentDescription = null,
                        tint = p.mute,
                        modifier = Modifier.size(scaledIconDp(14.dp)),
                    )
                }
            }
        } else {
            L3ActiveCardShell(
                warn = blocked || stalled,
                modifier = Modifier.testTag("chat.task.l3"),
            ) {
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Row(
                        modifier = Modifier.weight(1f).heightIn(min = 48.dp).clip(CHAT_L3_SHAPE)
                            .clickable { onOpenStageRef?.invoke(openRef) }
                            .padding(horizontal = 12.dp, vertical = 9.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        BotAvatar(
                            id = liveTask?.let(::subBotAvatarSeed) ?: "$botId:$taskId",
                            size = 22.dp,
                            color = parentBotColorHex(botId, store.bots),
                            busy = running && !stalled,
                            subBot = true,
                            mood = when {
                                blocked || stalled -> "wait"
                                running -> pebbleMoodFor(liveTool, "", false)
                                else -> ""
                            },
                        )
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                text = title,
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(5.dp),
                            ) {
                                BreathingStatusDot(
                                    color = statusDotColor,
                                    animate = running || blocked || stalled || pendingSummary,
                                )
                                Text(
                                    text = statusLabel,
                                    color = statusFg,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                    softWrap = false,
                                )
                                if (metaLine.isNotEmpty()) {
                                    Text(
                                        text = "\u00b7 $metaLine",
                                        color = p.mute,
                                        fontFamily = if (liveTool.isNotEmpty() && progressAgo.isEmpty()) MonoFont else null,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f, fill = false),
                                    )
                                }
                            }
                        }
                        if (!hasDirectTakeoverBtn) {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                                Text(
                                    text = actionLabel,
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                    softWrap = false,
                                )
                                Icon(painter = painterResource(PebbleIcons.ChevronRight), contentDescription = null, tint = p.mute, modifier = Modifier.size(scaledIconDp(14.dp)))
                            }
                        }
                    }
                    if (hasDirectTakeoverBtn) {
                        Button(
                            onClick = {
                                val dest = StageStateOps.resolveTakeoverTarget(matchedTakeover, liveTask)
                                onOpenDesktop?.invoke(dest, liveTask?.botId?.ifEmpty { botId } ?: botId)
                            },
                            colors = ButtonDefaults.buttonColors(containerColor = p.busy, contentColor = p.onBusy),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                            modifier = Modifier.padding(end = 8.dp).heightIn(min = 48.dp),
                        ) {
                            Text(text = store.t("subBotHandleAction"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1, softWrap = false)
                        }
                    }
                }
            }
        }
    }
}
@Composable internal fun BotTasksBlock(store: PebbleStore, botId: String, onSelectTask: (BotTask) -> Unit, onError: (String) -> Unit) {
    val p = LocalPalette.current; val scope = rememberCoroutineScope(); var filter by remember(botId) { mutableStateOf(TaskFilterKind.ALL) }; var showAll by remember(botId) { mutableStateOf(false) }; var loading by remember(botId) { mutableStateOf(false) }; val allTasks = store.tasks[botId].orEmpty().filterNot { it.isCrossBotCollab }; val matching = when (filter) { TaskFilterKind.ALL -> allTasks; TaskFilterKind.WORKER -> allTasks.filter { it.kind == "worker" }; TaskFilterKind.ROUTINE -> allTasks.filter { it.kind == "routine" }; TaskFilterKind.DESKTOP -> allTasks.filter { it.kind == "desktop" } }; val filtered = if (showAll) matching else matching.take(6)
    SectionHeader(
        title = store.t("tasksTitle"),
        endPadding = WorkspacePanelMetrics.trailingIconButtonEndPadding(18.dp),
        trailing = {
            IconButton(
                onClick = {
                    if (!loading) {
                        loading = true
                        scope.launch {
                            runCatching { store.fetchBotTasks(botId) }
                                .onFailure { onError(errText(it, store.t("connFailed"))) }
                            loading = false
                        }
                    }
                },
            ) { Icon(painterResource(PebbleIcons.Refresh), contentDescription = store.t("refresh"), tint = p.text2, modifier = Modifier.size(18.dp)) }
        },
    )
    val filters = listOf(TaskFilterKind.ALL to store.t("taskFilterAll"), TaskFilterKind.WORKER to store.t("taskFilterWorkers"), TaskFilterKind.ROUTINE to store.t("taskFilterRoutines"), TaskFilterKind.DESKTOP to store.t("taskFilterDesktop"))
    ai.pebble.android.ui.theme.PebbleSegmentedSelector(options = filters, selected = filter, fontSize = PebbleFont.caption, onSelect = { filter = it })
    SectionCard {
        Column(modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp)) { Unit;
            if (filtered.isEmpty()) { Text(store.t("taskEmpty"), color = p.mute, fontSize = PebbleFont.secondary, modifier = Modifier.fillMaxWidth().padding(horizontal = WorkspacePanelMetrics.cardHorizontalPadding, vertical = WorkspacePanelMetrics.cardVerticalPadding)) } else {
                filtered.forEachIndexed { idx, task -> if (idx > 0) CardDivider()
                    val (fg, _) = taskStatusColors(task.status, p, stalled = task.isStalled, pendingSummary = task.isPendingSummary); val deviceLabel = taskDeviceLabel(task.deviceId, store.nodes); val activeTool = if (task.status == "running") store.taskTools[task.id].orEmpty() else ""; val progressAgo = if (task.status == "running") formatTaskProgressAgo(task.lastProgressAt ?: task.startedAt ?: task.createdAt, store) else ""; val resumedHint = if (task.recoveryState == "auto_resumed") store.t("taskResumedAfterRestart") else null; val dur = formatDurationMs(task.durationMs); val stamp = formatShortTime(task.startedAt ?: task.createdAt); val meta = listOfNotNull(taskKindText(task.kind, store), progressAgo.ifEmpty { null }, resumedHint, deviceLabel, dur.ifEmpty { null }, stamp.ifEmpty { null }).joinToString(" · ")
                    val clampInfo = resolveTaskPermissionClamp(task)
                    Column(
                        modifier = Modifier.fillMaxWidth()
                            .clickable { onSelectTask(task) }
                            .padding(horizontal = WorkspacePanelMetrics.cardHorizontalPadding, vertical = 10.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) { Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { Text(text = task.displayTitle, color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f)); if (clampInfo != null) { TagPill(formatPermissionClampBadgeText(clampInfo, store::t), p.busy.copy(alpha = 0.16f), p.busyInk) }; StatusIndicator(text = taskStatusText(task.status, store, stalled = task.isStalled, pendingSummary = task.isPendingSummary, waitingDeps = task.isWaitingOnDeps), color = fg) }; if (meta.isNotEmpty()) { Text(meta, color = p.text2, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) }; when { activeTool.isNotEmpty() -> { Text(text = store.t("callingTool", mapOf("tool" to activeTool)), color = p.busyInk, fontFamily = MonoFont, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) }; task.statusReason != null || !task.error.isNullOrEmpty() -> { val localizedErr = ai.pebble.android.data.formatTaskStatusReason(task.statusReason, task.error) { k, vars -> if (vars.isEmpty()) store.t(k) else store.t(k, vars) }; if (localizedErr.isNotEmpty()) { Text(localizedErr, color = p.danger, fontSize = PebbleFont.caption, maxLines = 2, overflow = TextOverflow.Ellipsis) } } } }
                }
                if (matching.size > 6) { CardDivider(); Box(modifier = Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { TextButton(onClick = { showAll = !showAll }) { Text(text = if (showAll) store.t("tasksShowLess") else store.t("tasksShowAll", mapOf("count" to matching.size)), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold) } } }
            }
        }
    }
}
