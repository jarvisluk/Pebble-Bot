package ai.pebble.android.ui.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.NodeInfo
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.Ripple
import ai.pebble.android.data.StageKind
import ai.pebble.android.data.StageRef
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatDurationMs
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.data.plainPreview
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebblePalette
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.launch
import java.util.Locale

internal enum class TaskFilterKind { ALL, WORKER, ROUTINE, DESKTOP }

internal fun taskDeviceLabel(deviceId: String?, nodes: List<NodeInfo>): String? {
    val clean = deviceId.orEmpty().trim()
    if (clean.isEmpty() || clean == "local") return null
    val match = nodes.firstOrNull { it.id == clean }
    return match?.name?.takeIf { it.isNotEmpty() } ?: clean
}

internal fun taskStatusColors(status: String, p: PebblePalette): Pair<Color, Color> = when (status) {
    "running" -> p.sageInk to p.sage
    "queued", "waiting" -> p.text2 to p.s1
    "waiting_approval", "waiting_question", "waiting_secret", "waiting_takeover", "paused_quota" -> p.busyInk to p.busy.copy(alpha = 0.16f)
    "completed" -> p.sageInk to p.sage
    "failed" -> p.pinkInk to p.pink
    "cancelled" -> p.mute to p.s1
    else -> p.text2 to p.s1
}

internal fun rippleStatusColors(status: String, p: PebblePalette): Pair<Color, Color> = when (status) {
    "active" -> p.sageInk to p.sage
    "paused" -> p.busyInk to p.busy.copy(alpha = 0.16f)
    "completed" -> p.sageInk to p.sage
    "cancelled", "closed" -> p.mute to p.s1
    else -> p.text2 to p.s1
}

internal fun rippleStatusText(status: String, store: PebbleStore): String {
    val key = "rippleStatus_$status"
    val value = store.t(key)
    return if (value == key) status else value
}

internal fun taskStatusText(status: String, store: PebbleStore): String {
    val key = "taskStatus_$status"
    val value = store.t(key)
    return if (value == key) status else value
}

internal fun taskKindText(kind: String, store: PebbleStore): String {
    val key = "taskKind_$kind"
    val value = store.t(key)
    return if (value == key) kind else value
}

internal fun subBotAvatarSeed(task: BotTask): String {
    val key = task.alias?.trim().orEmpty().ifEmpty { task.id.trim() }
    return if (task.botId.isEmpty()) key else "${task.botId}:$key"
}

internal fun parentBotColorHex(botId: String, bots: List<ai.pebble.android.data.BotStatus>): String {
    val idx = bots.indexOfFirst { it.id == botId }
    val custom = if (idx >= 0) bots[idx].color else null
    return ai.pebble.android.ui.theme.botColorHex(botId, idx, custom)
}

internal fun subBotLabel(task: BotTask): String {
    val alias = task.alias?.trim().orEmpty()
    return if (alias.isNotEmpty()) "@$alias" else task.displayTitle
}

internal fun isSubBotRunning(status: String): Boolean =
    status == "running" || status == "queued"

internal fun isSubBotBlocked(status: String): Boolean =
    status == "waiting_approval" || status == "waiting_question" || status == "waiting_secret" || status == "waiting_takeover" || status == "paused_quota"

internal fun isSubBotLive(status: String): Boolean =
    isSubBotRunning(status) || isSubBotBlocked(status)

private fun blockedSubBotPriority(status: String): Int = when (status) {
    "waiting_takeover" -> 0
    "waiting_secret" -> 1
    "waiting_approval" -> 2
    "waiting_question" -> 3
    "paused_quota" -> 4
    else -> 5
}

internal fun blockedTasksForDock(tasks: List<BotTask>): List<BotTask> =
    tasks
        .filter { isSubBotBlocked(it.status) }
        .sortedWith(
            compareBy<BotTask> { blockedSubBotPriority(it.status) }
                .thenByDescending { it.startedAt ?: it.createdAt.orEmpty() },
        )

internal data class SubBotHeaderSummary(
    val runningCount: Int,
    val blockedCount: Int,
) {
    val totalLiveCount: Int get() = runningCount + blockedCount
}

internal fun subBotHeaderSummary(tasks: List<BotTask>): SubBotHeaderSummary {
    var running = 0
    var blocked = 0
    for (tk in tasks) {
        if (isSubBotBlocked(tk.status)) {
            blocked += 1
        } else if (isSubBotRunning(tk.status)) {
            running += 1
        }
    }
    return SubBotHeaderSummary(runningCount = running, blockedCount = blocked)
}

internal fun isRippleIdle(ripple: Ripple, tasks: List<BotTask>): Boolean {
    if (!ripple.isActive) return false
    val linked = tasks.filter { it.rippleId == ripple.id }
    val members = linked.ifEmpty { ripple.members.orEmpty() }
    if (members.any { isSubBotLive(it.status) }) return false
    if (linked.isEmpty() && (ripple.activeCount ?: 0) > 0) return false
    return true
}

internal data class SidebarSubBotTree(
    val activeRipples: List<Ripple>,
    val idleRippleIds: Set<String>,
    val tasksByRipple: Map<String, List<BotTask>>,
    val standalone: List<BotTask>,
) {
    val isEmpty: Boolean get() = activeRipples.isEmpty() && standalone.isEmpty()
    val totalSubCount: Int
        get() = standalone.size + activeRipples.sumOf { rp ->
            if (rp.id in idleRippleIds) {
                1
            } else {
                maxOf(tasksByRipple[rp.id]?.size ?: rp.members?.size ?: 1, 1)
            }
        }
}

internal fun visibleSubBotsForSidebar(
    tasks: List<BotTask>,
    ripples: List<Ripple>,
): SidebarSubBotTree {
    val activeRipples = ripples.filter { it.isActive }
    val activeRippleIds = activeRipples.map { it.id }.toHashSet()
    val byRipple = mutableMapOf<String, MutableList<BotTask>>()
    val standalone = mutableListOf<BotTask>()

    fun rank(status: String): Int = when (status) {
        "waiting_takeover", "waiting_secret", "waiting_approval", "waiting_question" -> 0
        "paused_quota" -> 1
        "running", "queued" -> 2
        "waiting" -> 3
        else -> 4
    }

    fun sortList(list: List<BotTask>): List<BotTask> =
        list.sortedWith(compareBy<BotTask> { rank(it.status) }.thenByDescending { it.createdAt.orEmpty() })

    for (tk in tasks) {
        val rid = tk.rippleId
        if (!rid.isNullOrEmpty() && rid in activeRippleIds) {
            byRipple.getOrPut(rid) { mutableListOf() }.add(tk)
        } else if (isSubBotLive(tk.status)) {
            standalone.add(tk)
        }
    }
    val idleRippleIds = activeRipples.filter { isRippleIdle(it, tasks) }.map { it.id }.toHashSet()
    return SidebarSubBotTree(
        activeRipples = activeRipples,
        idleRippleIds = idleRippleIds,
        tasksByRipple = byRipple.mapValues { (_, v) -> sortList(v) },
        standalone = sortList(standalone),
    )
}

@Composable
fun BotChatTaskStrip(
    store: PebbleStore,
    botId: String,
    pal: BotAccent,
    onSelectTask: (BotTask) -> Unit,
    onSelectRipple: (Ripple) -> Unit = {},
) {
    val p = LocalPalette.current
    val blocked = blockedTasksForDock(store.tasks[botId].orEmpty())
    val top = blocked.firstOrNull() ?: return
    val topLabel = subBotLabel(top)
    val statusLabel = taskStatusText(top.status, store)
    val summaryText = if (blocked.size == 1) {
        store.t("subBotNeedAttentionSingle", mapOf("name" to topLabel, "status" to statusLabel))
    } else {
        store.t("subBotNeedAttentionMulti", mapOf("n" to blocked.size, "name" to topLabel))
    }

    Surface(
        color = p.busy.copy(alpha = if (p.dark) 0.16f else 0.12f),
        shape = RoundedCornerShape(12.dp),
        modifier = Modifier
            .fillMaxWidth()
            .padding(vertical = 2.dp)
            .border(0.75.dp, p.busy.copy(alpha = 0.42f), RoundedCornerShape(12.dp)),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(start = 12.dp, end = 8.dp, top = 6.dp, bottom = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Box(
                modifier = Modifier
                    .size(7.dp)
                    .clip(CircleShape)
                    .background(p.busy),
            )
            BotAvatar(
                id = subBotAvatarSeed(top),
                size = 18.dp,
                color = parentBotColorHex(top.botId.ifEmpty { botId }, store.bots),
                busy = false,
                subBot = true,
            )
            Text(
                text = summaryText,
                color = p.busyInk,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.SemiBold,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            Button(
                onClick = { onSelectTask(top) },
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                colors = ButtonDefaults.buttonColors(
                    containerColor = p.accent,
                    contentColor = p.onAccent,
                ),
            ) {
                Text(
                    text = store.t("subBotHandleAction"),
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                )
            }
        }
    }
}

@Composable
internal fun SubBotTimelineCard(
    store: PebbleStore,
    botId: String,
    stageRef: StageRef? = null,
    task: BotTask? = null,
    inSidebar: Boolean = false,
    onOpenStageRef: ((StageRef) -> Unit)? = null,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val botTasks = store.tasks[botId].orEmpty()
    val botRipples = store.ripples[botId].orEmpty()
    val isRippleKind = stageRef?.resolvedKind == StageKind.RIPPLE
    val maxCardW = if (inSidebar) 460.dp else 460.dp

    if (isRippleKind) {
        val rippleId = stageRef?.rippleId.orEmpty()
        val liveRipple = botRipples.firstOrNull { it.id == rippleId }
        val linked = if (rippleId.isNotEmpty()) botTasks.filter { it.rippleId == rippleId } else emptyList()
        val members = linked.ifEmpty { liveRipple?.members.orEmpty() }
        val title = liveRipple?.displayTitle?.takeIf { it.isNotBlank() }
            ?: stageRef?.title?.takeIf { it.isNotBlank() }
            ?: rippleId.ifEmpty { store.t("stageRippleTab") }
        val status = liveRipple?.status ?: "active"
        val active = liveRipple?.isActive ?: true
        val idle = liveRipple?.let { isRippleIdle(it, botTasks) } ?: false
        val runningMembers = members.filter { isSubBotRunning(it.status) }
        val blockedMembers = members.filter { isSubBotBlocked(it.status) }
        var closing by remember(rippleId) { mutableStateOf(false) }

        val isWarn = active && blockedMembers.isNotEmpty()
        val isSettled = !active || (idle && !isWarn)
        val (pillText, pillFg, pillBg) = when {
            !active -> {
                val (fg, bg) = rippleStatusColors(status, p)
                Triple(rippleStatusText(status, store), fg, bg)
            }
            blockedMembers.isNotEmpty() -> {
                Triple(
                    store.t("subBotBlockedCount", mapOf("n" to blockedMembers.size)),
                    p.busyInk,
                    p.busy.copy(alpha = 0.16f),
                )
            }
            runningMembers.isNotEmpty() -> {
                Triple(
                    store.t("subBotRunningCount", mapOf("n" to runningMembers.size)),
                    p.sageInk,
                    p.sage,
                )
            }
            idle -> Triple(store.t("subBotIdleBadge"), p.text2, p.s1)
            else -> {
                val (fg, bg) = rippleStatusColors(status, p)
                Triple(rippleStatusText(status, store), fg, bg)
            }
        }

        val detailLine = when {
            blockedMembers.isNotEmpty() -> {
                val first = blockedMembers.first()
                "${subBotLabel(first)} · ${taskStatusText(first.status, store)}"
            }
            runningMembers.isNotEmpty() -> {
                runningMembers.take(2).joinToString(" · ") { m ->
                    val tool = store.taskTools[m.id].orEmpty()
                    if (tool.isNotEmpty()) "${subBotLabel(m)} · $tool" else subBotLabel(m)
                }
            }
            idle && members.isNotEmpty() -> store.t("subBotIdleMembersHint", mapOf("n" to members.size))
            members.isNotEmpty() -> store.t("subBotCountBadge", mapOf("n" to members.size))
            else -> stageRef?.subtitle.orEmpty()
        }

        val avatarMembers = (if (runningMembers.isNotEmpty()) runningMembers else members).take(3)
        val cardBg = when {
            isWarn -> p.busy.copy(alpha = if (p.dark) 0.14f else 0.10f)
            isSettled -> if (inSidebar) p.s2 else p.s1
            else -> p.card
        }
        val borderColor = when {
            isWarn -> p.busy.copy(alpha = 0.45f)
            isSettled -> Color.Transparent
            else -> p.s2
        }
        val colorHex = parentBotColorHex(botId, store.bots)
        val openTarget = stageRef ?: StageRef(
            id = "ripple:$rippleId",
            kind = "ripple",
            rippleId = rippleId,
            title = title,
        )

        Surface(
            color = cardBg,
            shape = RoundedCornerShape(12.dp),
            modifier = Modifier
                .widthIn(max = maxCardW)
                .fillMaxWidth()
                .border(0.75.dp, borderColor, RoundedCornerShape(12.dp)),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Row(
                    modifier = Modifier
                        .weight(1f)
                        .heightIn(min = 48.dp)
                        .clip(RoundedCornerShape(12.dp))
                        .clickable { onOpenStageRef?.invoke(openTarget) }
                        .padding(horizontal = 10.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    if (avatarMembers.isNotEmpty()) {
                        Row(horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                            avatarMembers.forEach { m ->
                                BotAvatar(
                                    id = subBotAvatarSeed(m),
                                    size = 20.dp,
                                    color = colorHex,
                                    busy = isSubBotRunning(m.status),
                                    subBot = true,
                                )
                            }
                        }
                    } else {
                        Box(
                            modifier = Modifier
                                .size(28.dp)
                                .clip(CircleShape)
                                .background(p.s1),
                            contentAlignment = Alignment.Center,
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.Hub),
                                contentDescription = null,
                                tint = p.text2,
                                modifier = Modifier.size(15.dp),
                            )
                        }
                    }
                    Column(
                        modifier = Modifier.weight(1f),
                        verticalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                text = title,
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                            TagPill(pillText, pillBg, pillFg)
                        }
                        if (detailLine.isNotEmpty()) {
                            Text(
                                text = detailLine,
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    if (!(idle && rippleId.isNotEmpty())) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Text(
                                text = if (blockedMembers.isNotEmpty()) store.t("subBotHandleAction") else store.t("stageOpenAction"),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                            )
                            Icon(
                                painter = painterResource(PebbleIcons.ChevronRight),
                                contentDescription = null,
                                tint = p.text2,
                                modifier = Modifier.size(14.dp),
                            )
                        }
                    }
                }
                if (idle && rippleId.isNotEmpty()) {
                    OutlinedButton(
                        onClick = {
                            if (!closing) {
                                closing = true
                                scope.launch {
                                    runCatching {
                                        store.updateRipple(rippleId, status = "completed", cleanupWorktrees = true)
                                    }
                                    closing = false
                                }
                            }
                        },
                        enabled = !closing,
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                        modifier = Modifier.padding(end = 8.dp),
                    ) {
                        Text(
                            text = store.t("subBotEndAction"),
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                        )
                    }
                }
            }
        }
        return
    }

    val taskId = task?.id ?: stageRef?.taskId.orEmpty()
    val liveTask = task ?: botTasks.firstOrNull { it.id == taskId }
    val status = liveTask?.status ?: stageRef?.subtitle.orEmpty().ifEmpty { "completed" }
    val running = isSubBotRunning(status)
    val blocked = isSubBotBlocked(status)
    val terminal = liveTask?.let { !it.isActive } ?: (status == "completed" || status == "failed" || status == "cancelled")
    val (fg, bg) = taskStatusColors(status, p)
    val title = liveTask?.let(::subBotLabel)
        ?: stageRef?.title?.takeIf { it.isNotBlank() }
        ?: taskId.ifEmpty { store.t("stageTaskTab") }
    val liveTool = if (running && taskId.isNotEmpty()) store.taskTools[taskId].orEmpty() else ""
    val dur = formatDurationMs(liveTask?.durationMs)
    val metaLine = when {
        liveTool.isNotEmpty() -> liveTool
        status == "failed" && !liveTask?.error.isNullOrBlank() -> liveTask?.error.orEmpty().trim()
        else -> listOfNotNull(
            liveTask?.harness?.takeIf { it.isNotBlank() },
            dur.ifEmpty { null },
        ).joinToString(" · ")
    }
    val cardBg = when {
        blocked -> p.busy.copy(alpha = if (p.dark) 0.14f else 0.10f)
        terminal && status != "failed" -> if (inSidebar) p.s2 else p.s1
        else -> p.card
    }
    val borderColor = when {
        blocked -> p.busy.copy(alpha = 0.45f)
        status == "failed" -> p.pinkInk.copy(alpha = 0.42f)
        terminal -> Color.Transparent
        else -> p.s2
    }
    val actionLabel = when {
        blocked -> store.t("subBotHandleAction")
        status == "failed" -> store.t("subBotViewLogs")
        else -> store.t("stageOpenAction")
    }
    val openRef = stageRef ?: StageRef(
        id = "task:$taskId",
        kind = "task",
        taskId = taskId,
        title = title,
        subtitle = status,
    )

    Surface(
        color = cardBg,
        shape = RoundedCornerShape(12.dp),
        modifier = Modifier
            .widthIn(max = maxCardW)
            .fillMaxWidth()
            .border(0.75.dp, borderColor, RoundedCornerShape(12.dp)),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 48.dp)
                .clip(RoundedCornerShape(12.dp))
                .clickable { onOpenStageRef?.invoke(openRef) }
                .padding(horizontal = 10.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            BotAvatar(
                id = liveTask?.let(::subBotAvatarSeed) ?: "$botId:$taskId",
                size = 22.dp,
                color = parentBotColorHex(botId, store.bots),
                busy = running,
                subBot = true,
            )
            Column(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        text = title,
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                    TagPill(taskStatusText(status, store), bg, fg)
                }
                if (metaLine.isNotEmpty()) {
                    Text(
                        text = metaLine,
                        color = p.text2,
                        fontFamily = if (liveTool.isNotEmpty()) MonoFont else null,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                Text(
                    text = actionLabel,
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                )
                Icon(
                    painter = painterResource(PebbleIcons.ChevronRight),
                    contentDescription = null,
                    tint = p.text2,
                    modifier = Modifier.size(14.dp),
                )
            }
        }
    }
}

@Composable
internal fun BotTasksBlock(
    store: PebbleStore,
    botId: String,
    onSelectTask: (BotTask) -> Unit,
    onError: (String) -> Unit,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    var filter by remember(botId) { mutableStateOf(TaskFilterKind.ALL) }
    var showAll by remember(botId) { mutableStateOf(false) }
    var loading by remember(botId) { mutableStateOf(false) }

    val allTasks = store.tasks[botId].orEmpty()
    val matching = when (filter) {
        TaskFilterKind.ALL -> allTasks
        TaskFilterKind.WORKER -> allTasks.filter { it.kind == "worker" }
        TaskFilterKind.ROUTINE -> allTasks.filter { it.kind == "routine" }
        TaskFilterKind.DESKTOP -> allTasks.filter { it.kind == "desktop" }
    }
    val filtered = if (showAll) matching else matching.take(6)

    SectionHeader(
        title = store.t("tasksTitle"),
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
            ) {
                Icon(
                    painterResource(PebbleIcons.Refresh),
                    contentDescription = store.t("refresh"),
                    tint = p.text2,
                    modifier = Modifier.size(18.dp),
                )
            }
        },
    )

    val filters = listOf(
        TaskFilterKind.ALL to store.t("taskFilterAll"),
        TaskFilterKind.WORKER to store.t("taskFilterWorkers"),
        TaskFilterKind.ROUTINE to store.t("taskFilterRoutines"),
        TaskFilterKind.DESKTOP to store.t("taskFilterDesktop"),
    )
    SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
        filters.forEachIndexed { idx, (kind, label) ->
            SegmentedButton(
                selected = filter == kind,
                onClick = { filter = kind },
                shape = SegmentedButtonDefaults.itemShape(idx, filters.size),
                label = { Text(label, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) },
            )
        }
    }

    SectionCard {
        Column(
            modifier = Modifier.padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (filtered.isEmpty()) {
                Text(store.t("taskEmpty"), color = p.mute, fontSize = PebbleFont.secondary)
            } else {
                filtered.forEachIndexed { idx, task ->
                    if (idx > 0) CardDivider()
                    val (fg, bg) = taskStatusColors(task.status, p)
                    val routing = formatTaskRouting(task.placement, task.deviceId, store.nodes, store::t)
                    val deviceLabel = taskDeviceLabel(task.deviceId, store.nodes)
                    val activeTool = if (task.status == "running") store.taskTools[task.id].orEmpty() else ""
                    val dur = formatDurationMs(task.durationMs)
                    val stamp = formatShortTime(task.startedAt ?: task.createdAt)
                    val meta = listOfNotNull(
                        taskKindText(task.kind, store),
                        routing?.summary?.takeIf { it != routing.badgeText },
                        task.harness?.takeIf { it.isNotEmpty() },
                        task.model?.takeIf { it.isNotEmpty() },
                        dur.ifEmpty { null },
                        task.costUsd?.takeIf { it > 0 }?.let { String.format(Locale.US, "$%.4f", it) },
                        stamp.ifEmpty { null },
                    ).joinToString(" · ")

                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .clickable { onSelectTask(task) }
                            .padding(vertical = 2.dp),
                        verticalArrangement = Arrangement.spacedBy(5.dp),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                text = task.displayTitle,
                                color = p.text,
                                fontSize = PebbleFont.cardTitle,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                            if (routing != null) {
                                CompactRoutingBadge(routing)
                            } else if (deviceLabel != null) {
                                TagPill(deviceLabel, p.lilac, p.lilacInk)
                            }
                            TagPill(taskStatusText(task.status, store), bg, fg)
                        }
                        if (meta.isNotEmpty()) {
                            Text(meta, color = p.text2, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        when {
                            activeTool.isNotEmpty() -> {
                                Text(
                                    text = store.t("callingTool", mapOf("tool" to activeTool)),
                                    color = p.busyInk,
                                    fontFamily = MonoFont,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            !task.error.isNullOrEmpty() -> {
                                Text(task.error, color = p.danger, fontSize = PebbleFont.secondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
                            }
                            !task.output.isNullOrBlank() -> {
                                Text(plainPreview(task.output.trim()), color = p.text2, fontSize = PebbleFont.secondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
                            }
                            task.prompt.isNotEmpty() -> {
                                Text(task.prompt, color = p.mute, fontSize = PebbleFont.secondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
                            }
                        }
                    }
                }
                if (matching.size > 6) {
                    CardDivider()
                    Box(modifier = Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                        TextButton(onClick = { showAll = !showAll }) {
                            Text(
                                text = if (showAll) store.t("tasksShowLess") else store.t("tasksShowAll", mapOf("count" to matching.size)),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                            )
                        }
                    }
                }
            }
        }
    }
}

