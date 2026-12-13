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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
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
import java.time.Instant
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
    "waiting_approval", "waiting_question", "paused_quota" -> p.busyInk to p.busy.copy(alpha = 0.16f)
    "waiting_takeover" -> p.pinkInk to p.pink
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

internal data class SidebarSubBotTree(
    val activeRipples: List<Ripple>,
    val tasksByRipple: Map<String, List<BotTask>>,
    val standalone: List<BotTask>,
) {
    val isEmpty: Boolean get() = activeRipples.isEmpty() && standalone.isEmpty()
    val totalSubCount: Int
        get() = standalone.size + activeRipples.sumOf { rp ->
            tasksByRipple[rp.id]?.size ?: rp.members?.size ?: 0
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
        "running", "queued" -> 0
        "waiting_approval", "waiting_question", "waiting_takeover" -> 1
        "paused_quota" -> 2
        "waiting" -> 3
        else -> 4
    }

    fun sortList(list: List<BotTask>): List<BotTask> =
        list.sortedWith(compareBy<BotTask> { rank(it.status) }.thenByDescending { it.createdAt.orEmpty() })

    for (tk in tasks) {
        val rid = tk.rippleId
        if (!rid.isNullOrEmpty() && rid in activeRippleIds) {
            byRipple.getOrPut(rid) { mutableListOf() }.add(tk)
        } else if (tk.isActive) {
            standalone.add(tk)
        }
    }
    return SidebarSubBotTree(
        activeRipples = activeRipples,
        tasksByRipple = byRipple.mapValues { (_, v) -> sortList(v) },
        standalone = sortList(standalone),
    )
}

private const val RECENT_TERMINAL_STRIP_WINDOW_MS = 15 * 60 * 1000L

private fun parseTaskTimeMs(raw: String?): Long? {
    val clean = raw.orEmpty().trim()
    if (clean.isEmpty()) return null
    return runCatching { Instant.parse(clean).toEpochMilli() }.getOrNull()
}

private fun isRecentTerminalForStrip(task: BotTask, nowMs: Long): Boolean {
    if (task.isActive) return false
    if (task.status == "failed") return true
    if (task.status != "completed" && task.status != "cancelled") return false
    val ts = parseTaskTimeMs(task.finishedAt ?: task.startedAt ?: task.createdAt) ?: return false
    return (nowMs - ts) <= RECENT_TERMINAL_STRIP_WINDOW_MS
}

internal fun stripTasks(
    allTasks: List<BotTask>,
    activeRippleIds: Set<String> = emptySet(),
    dismissed: Set<String> = emptySet(),
    nowMs: Long = System.currentTimeMillis(),
): List<BotTask> =
    allTasks
        .filter { tk ->
            tk.rippleId !in activeRippleIds && (
                tk.isActive ||
                    (tk.id !in dismissed && isRecentTerminalForStrip(tk, nowMs))
                )
        }
        .sortedWith(
            compareByDescending<BotTask> { it.isActive }
                .thenByDescending { it.finishedAt ?: it.createdAt.orEmpty() },
        )
        .take(6)

@Composable
fun BotChatTaskStrip(
    store: PebbleStore,
    botId: String,
    pal: BotAccent,
    onSelectTask: (BotTask) -> Unit,
    onSelectRipple: (Ripple) -> Unit = {},
) {
    val p = LocalPalette.current
    val activeRipples = store.ripples[botId].orEmpty().filter { it.isActive }
    val activeRippleIds = activeRipples.map { it.id }.toHashSet()
    val items = stripTasks(
        allTasks = store.tasks[botId].orEmpty(),
        activeRippleIds = activeRippleIds,
        dismissed = store.dismissedStripTaskIds,
    )
    if (activeRipples.isEmpty() && items.isEmpty()) return

    BoxWithConstraints(modifier = Modifier.fillMaxWidth()) {
        val maxCapsuleWidth = minOf((maxWidth - 8.dp).coerceAtLeast(240.dp), 460.dp)
        LazyRow(
            modifier = Modifier.fillMaxWidth(),
            contentPadding = PaddingValues(horizontal = 4.dp, vertical = 2.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            items(activeRipples, key = { "ripple_${it.id}" }) { r ->
                val (fg, bg) = rippleStatusColors(r.status, p)
                val members = store.tasks[botId].orEmpty().filter { it.rippleId == r.id }
                val total = maxOf(members.size, r.members?.size ?: 0)
                val running = members.count { it.status == "running" }

                Surface(
                    color = p.card,
                    shape = CircleShape,
                    modifier = Modifier
                        .widthIn(max = maxCapsuleWidth)
                        .clip(CircleShape)
                        .border(0.75.dp, pal.accent.copy(alpha = 0.45f), CircleShape)
                        .clickable { onSelectRipple(r) },
                ) {
                    Row(
                        modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Hub),
                            contentDescription = null,
                            tint = pal.accent,
                            modifier = Modifier.size(14.dp),
                        )
                        Text(
                            text = r.displayTitle,
                            color = p.text,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f, fill = false),
                        )
                        if (total > 0) {
                            Text(
                                text = if (running > 0) "$running/$total" else "$total",
                                color = p.text2,
                                fontFamily = MonoFont,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                            )
                        }
                        Surface(color = bg, shape = CircleShape) {
                            Text(
                                text = rippleStatusText(r.status, store),
                                color = fg,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
                            )
                        }
                    }
                }
            }
            items(items, key = { it.id }) { task ->
                val (fg, bg) = taskStatusColors(task.status, p)
                val routing = formatTaskRouting(task.placement, task.deviceId, store.nodes, store::t)
                val deviceLabel = taskDeviceLabel(task.deviceId, store.nodes)
                val activeTool = if (task.status == "running") store.taskTools[task.id].orEmpty() else ""
                val harness = task.harness.orEmpty().trim()
                val isTerminal = !task.isActive
                val borderColor = if (task.isWaiting || task.status == "failed" || task.status == "completed") {
                    fg.copy(alpha = 0.42f)
                } else {
                    p.s2
                }
                val itemMaxWidth = if (isTerminal) (maxCapsuleWidth - 48.dp).coerceAtLeast(160.dp) else maxCapsuleWidth

                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    Surface(
                        color = p.card,
                        shape = CircleShape,
                        modifier = Modifier
                            .widthIn(max = itemMaxWidth)
                            .clip(CircleShape)
                            .border(0.75.dp, borderColor, CircleShape)
                            .clickable {
                                if (isTerminal) {
                                    store.dismissedStripTaskIds = store.dismissedStripTaskIds + task.id
                                }
                                onSelectTask(task)
                            },
                    ) {
                        Row(
                            modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            BotAvatar(
                                id = subBotAvatarSeed(task),
                                size = 18.dp,
                                color = parentBotColorHex(task.botId.ifEmpty { botId }, store.bots),
                                busy = isSubBotRunning(task.status),
                                subBot = true,
                            )
                            Text(
                                text = subBotLabel(task),
                                color = p.text,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = if (activeTool.isEmpty()) {
                                    Modifier.weight(1f, fill = false)
                                } else {
                                    Modifier.widthIn(max = 150.dp)
                                },
                            )
                            if (routing != null) {
                                CompactRoutingBadge(routing)
                                if (routing.isSplit) {
                                    Text(
                                        text = routing.summary,
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.widthIn(max = 120.dp),
                                    )
                                } else if (routing.mode == "remote_same_peer" && routing.targetDeviceLabel.isNotEmpty()) {
                                    Text(
                                        text = routing.targetDeviceLabel,
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.widthIn(max = 96.dp),
                                    )
                                }
                            } else if (deviceLabel != null) {
                                Surface(color = p.lilac, shape = CircleShape) {
                                    Text(
                                        text = deviceLabel,
                                        color = p.lilacInk,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.Medium,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier
                                            .widthIn(max = 96.dp)
                                            .padding(horizontal = 6.dp, vertical = 2.dp),
                                    )
                                }
                            }
                            if (harness.isNotEmpty()) {
                                Text(
                                    text = harness,
                                    color = p.text2,
                                    fontFamily = MonoFont,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.widthIn(max = 72.dp),
                                )
                            }
                            if (activeTool.isNotEmpty()) {
                                Text(
                                    text = activeTool,
                                    color = pal.accent,
                                    fontFamily = MonoFont,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f, fill = false),
                                )
                            }
                            Surface(color = bg, shape = CircleShape) {
                                Text(
                                    text = taskStatusText(task.status, store),
                                    color = fg,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
                                )
                            }
                        }
                    }
                    if (isTerminal) {
                        IconButton(
                            onClick = { store.dismissedStripTaskIds = store.dismissedStripTaskIds + task.id },
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(24.dp)
                                    .clip(CircleShape)
                                    .background(p.card)
                                    .border(0.75.dp, p.s2, CircleShape),
                                contentAlignment = Alignment.Center,
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Close),
                                    contentDescription = store.t("close"),
                                    tint = p.text2,
                                    modifier = Modifier.size(13.dp),
                                )
                            }
                        }
                    }
                }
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

