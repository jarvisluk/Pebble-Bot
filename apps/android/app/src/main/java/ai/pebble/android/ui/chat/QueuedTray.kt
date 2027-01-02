package ai.pebble.android.ui.chat
import androidx.compose.foundation.background; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.runtime.Composable; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableLongStateOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.draw.drawBehind; import androidx.compose.ui.geometry.CornerRadius; import androidx.compose.ui.geometry.Offset; import androidx.compose.ui.geometry.Size; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.PathEffect; import androidx.compose.ui.graphics.drawscope.Stroke; import androidx.compose.ui.platform.testTag; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.Dp; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.DeferredWakeup; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.QueuedItem; import ai.pebble.android.data.parseIsoInstant; import ai.pebble.android.ui.theme.BotAccent; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import kotlinx.coroutines.Job; import kotlinx.coroutines.delay
import androidx.compose.runtime.Immutable
import kotlinx.coroutines.launch; private const val MAX_COLLAPSED_QUEUE = 3; internal const val QUEUE_REVEAL_DELAY_MS = 0L; internal const val SUMMARY_REVEAL_DELAY_MS = 180L
internal fun visibleUserQueuedItems(items: List<QueuedItem>): List<QueuedItem> = items.filter { it.isUserItem }
internal fun effectiveUserQueuedCount(items: List<QueuedItem>, rawQueuedCount: Int): Int =
    if (items.isEmpty()) rawQueuedCount.coerceAtLeast(0) else visibleUserQueuedItems(items).size
@Immutable internal data class RevealedQueueState(val items: List<QueuedItem>, val showSummaryOnly: Boolean, val queueHeld: Boolean, val queuedCount: Int) {
    val hasVisible: Boolean
        get() = queueHeld || items.isNotEmpty() || showSummaryOnly
}
@Composable internal fun rememberRevealedQueueState(items: List<QueuedItem>, queuedCount: Int, queueHeld: Boolean, delayMs: Long = QUEUE_REVEAL_DELAY_MS): RevealedQueueState {
    val userItems = remember(items) { visibleUserQueuedItems(items) }; val effectiveCount = effectiveUserQueuedCount(items = items, rawQueuedCount = queuedCount); val scope = rememberCoroutineScope(); var revealedIds by remember { mutableStateOf<Set<Long>>(emptySet()) }; var summaryRevealed by remember { mutableStateOf(false) }; val itemJobs = remember { mutableMapOf<Long, Job>() }; val itemIds = userItems.map { it.id }
    LaunchedEffect(itemIds, queueHeld, delayMs) { val activeIds = itemIds.toSet(); val iter = itemJobs.entries.iterator(); while (iter.hasNext()) { val (id, job) = iter.next(); if (id !in activeIds || queueHeld || delayMs <= 0L) { job.cancel(); iter.remove() } }; val pruned = revealedIds.filterTo(mutableSetOf()) { it in activeIds }; if (queueHeld || delayMs <= 0L) { pruned.addAll(activeIds) }; if (pruned != revealedIds) { revealedIds = pruned }; if (!queueHeld && delayMs > 0L) { for (id in itemIds) { if (id in revealedIds || itemJobs.containsKey(id)) continue; itemJobs[id] = scope.launch { delay(delayMs); itemJobs.remove(id); revealedIds = revealedIds + id } } } }
    LaunchedEffect(queueHeld, userItems.isEmpty(), effectiveCount) { if (queueHeld || userItems.isNotEmpty() || effectiveCount <= 0) { summaryRevealed = false; return@LaunchedEffect }; delay(SUMMARY_REVEAL_DELAY_MS); summaryRevealed = true }
    DisposableEffect(Unit) { onDispose { itemJobs.values.forEach { it.cancel() }; itemJobs.clear() } }
    val shownItems = if (queueHeld || delayMs <= 0L) userItems else userItems.filter { it.id in revealedIds }; val showSummaryOnly = userItems.isEmpty() && (queueHeld || (effectiveCount > 0 && summaryRevealed)); return RevealedQueueState(items = shownItems, showSummaryOnly = showSummaryOnly, queueHeld = queueHeld, queuedCount = effectiveCount)
}
internal fun Modifier.dashedBorder(color: Color, cornerRadius: Dp, strokeWidth: Dp = 1.5.dp): Modifier = drawBehind { val sw = strokeWidth.toPx(); val half = sw / 2f; val cr = cornerRadius.toPx(); drawRoundRect(color = color, topLeft = Offset(half, half), size = Size(size.width - sw, size.height - sw), cornerRadius = CornerRadius(cr, cr), style = Stroke(width = sw, pathEffect = PathEffect.dashPathEffect(floatArrayOf(5.dp.toPx(), 4.dp.toPx()), 0f))) }
private fun queuedSourceLabel(store: PebbleStore, item: QueuedItem): String = when (item.resolvedKind) {
    "task" -> store.t("queueKindTask")
    "bot" -> {
        val rawFrom = item.fromBotId?.trim().orEmpty(); val src = item.source?.trim().orEmpty()
        val botRef = when {
            rawFrom.isNotEmpty() -> rawFrom; src.startsWith("bot:") -> src.removePrefix("bot:")
            src.startsWith("bot_reply:") -> src.removePrefix("bot_reply:")
            else -> ""
        }
        if (botRef.isNotEmpty()) store.t("queueKindBot", mapOf("bot" to botRef))
        else store.t("queueKindBotGeneric")
    }
    "routine" -> store.t("queueKindRoutine"); "ripple" -> store.t("queueKindRipple")
    "system" -> store.t("queueKindSystem")
    else -> store.t("subBotYou")
}
private fun formatWakeupCountdown(remSec: Long): String {
    val s = remSec.coerceAtLeast(0L)
    val h = s / 3600L
    val m = (s % 3600L) / 60L
    val sec = s % 60L
    return when {
        h > 0L -> String.format("%dh %02dm", h, m)
        m > 0L -> String.format("%d:%02d", m, sec)
        else -> "${sec}s"
    }
}
private fun wakeupStatusLabel(store: PebbleStore, wakeup: DeferredWakeup, nowMs: Long): String {
    val targets = wakeup.waitTargets
    if (targets.isNotEmpty()) {
        val base = if (targets.size == 1) {
            val t = targets[0]
            val name = t.label.ifBlank { t.id }
            store.t("wakeupWaitSingle", mapOf("name" to name))
        } else {
            val done = targets.count { it.done }
            val key = if (wakeup.waitMode == "any") "wakeupWaitMultiAny" else "wakeupWaitMultiAll"
            store.t(key, mapOf("n" to targets.size, "done" to done))
        }
        val timeoutInst = parseIsoInstant(wakeup.timeoutAt)
        if (timeoutInst != null) {
            val remMin = ((timeoutInst.toEpochMilli() - nowMs) / 60_000L).coerceAtLeast(1L)
            return "$base · ${store.t("wakeupTimeoutShort", mapOf("m" to remMin))}"
        }
        return base
    }
    val fireInst = parseIsoInstant(wakeup.fireAt)
    if (fireInst != null) {
        val remSec = (fireInst.toEpochMilli() - nowMs) / 1000L
        if (remSec <= 0L) return store.t("wakeupReadyQueued")
        return store.t("wakeupTimerRemaining", mapOf("time" to formatWakeupCountdown(remSec)))
    }
    return store.t("wakeupReadyQueued")
}
internal fun isQueuedItemInHandoff(
    item: QueuedItem,
    handoffIds: Set<Long>,
    resuming: Boolean = false,
): Boolean = item.isInHandoff || item.id in handoffIds || resuming

internal fun hasPendingTimedWakeup(wakeups: List<DeferredWakeup>, nowMs: Long): Boolean {
    for (wakeup in wakeups) {
        val fireMs = parseIsoInstant(wakeup.fireAt)?.toEpochMilli()
        if (fireMs != null && nowMs < fireMs) return true
        val timeoutMs = parseIsoInstant(wakeup.timeoutAt)?.toEpochMilli()
        if (timeoutMs != null && nowMs < timeoutMs) return true
    }
    return false
}

@Composable internal fun QueuedTray(store: PebbleStore, items: List<QueuedItem>, queuedCount: Int, queueHeld: Boolean, running: Boolean, supportsSteer: Boolean, pal: BotAccent, inSidebar: Boolean = false, compact: Boolean = false, subBotStyle: Boolean = false, wakeups: List<DeferredWakeup> = emptyList(), onFireWakeupNow: (suspend (String) -> Unit)? = null, onCancelWakeup: (suspend (String) -> Unit)? = null, onResume: (suspend () -> Unit)?, onSteerItem: (suspend (Long) -> String?)?, onEditItem: (suspend (Long, String) -> Unit)?, onDeleteItem: (suspend (Long) -> Unit)?, onError: (String) -> Unit, revealedOverride: RevealedQueueState? = null) {
    val p = LocalPalette.current; val scope = rememberCoroutineScope(); var expanded by remember { mutableStateOf(false) }; var editingId by remember { mutableStateOf<Long?>(null) }; var editDraft by remember { mutableStateOf("") }; var handoffIds by remember { mutableStateOf<Set<Long>>(emptySet()) }; var savingEditIds by remember { mutableStateOf<Set<Long>>(emptySet()) }; var busyWakeupId by remember { mutableStateOf<String?>(null) }; var resuming by remember { mutableStateOf(false) }; val revealed = revealedOverride ?: rememberRevealedQueueState(items = items, queuedCount = queuedCount, queueHeld = queueHeld); if (!revealed.hasVisible && wakeups.isEmpty()) return; val shownItems = revealed.items; val count = if (shownItems.isNotEmpty()) shownItems.size else revealed.queuedCount; val visible = if (expanded) shownItems else shownItems.take(MAX_COLLAPSED_QUEUE); val hiddenCount = (shownItems.size - visible.size).coerceAtLeast(0)
    val shownItemIds = remember(shownItems) { shownItems.map { it.id } }
    LaunchedEffect(shownItemIds, shownItems) {
        val activeIds = shownItemIds.toSet()
        val nextHandoff = handoffIds.filterTo(mutableSetOf()) { it in activeIds }
        if (nextHandoff != handoffIds) handoffIds = nextHandoff
        val nextSaving = savingEditIds.filterTo(mutableSetOf()) { it in activeIds }
        if (nextSaving != savingEditIds) savingEditIds = nextSaving
        val editTarget = editingId
        if (editTarget != null) {
            val cur = shownItems.firstOrNull { it.id == editTarget }
            if (cur == null || isQueuedItemInHandoff(cur, nextHandoff, resuming)) {
                editingId = null
                editDraft = ""
            }
        }
    }
    val wakeupDeadlinesKey = remember(wakeups) {
        wakeups.map { Triple(it.id, it.fireAt, it.timeoutAt) }
    }
    val hasTimedWakeup = wakeups.any { it.fireAt.isNotBlank() || it.timeoutAt.isNotBlank() }
    var nowMs by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(hasTimedWakeup, wakeupDeadlinesKey) {
        if (!hasTimedWakeup) return@LaunchedEffect
        while (true) {
            val now = System.currentTimeMillis()
            nowMs = now
            if (!hasPendingTimedWakeup(wakeups, now)) break
            delay(1000L)
        }
    }
    Column(modifier = Modifier .fillMaxWidth() .padding(top = 4.dp) .testTag("chat.composer.queueTray"), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (revealed.hasVisible && (shownItems.isEmpty() || queueHeld || shownItems.size > MAX_COLLAPSED_QUEUE)) {
            Row(modifier = Modifier .fillMaxWidth() .clip(RoundedCornerShape(12.dp)) .background(p.card) .dashedBorder(color = if (queueHeld) p.busy.copy(alpha = 0.55f) else p.s3, cornerRadius = 12.dp, strokeWidth = 1.dp) .padding(horizontal = 12.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Box(modifier = Modifier .size(6.dp) .background(p.busy, CircleShape)); Text(text = if (queueHeld) store.t("queuePaused") else store.t("queueCount", mapOf("n" to count)), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1)
                if (queueHeld && count > 0) { Text(text = "· ${store.t("queueCount", mapOf("n" to count))}", color = p.mute, fontSize = PebbleFont.caption, maxLines = 1) }
                Spacer(modifier = Modifier.weight(1f))
                if (shownItems.size > MAX_COLLAPSED_QUEUE) { TextButton(onClick = { expanded = !expanded }, contentPadding = PaddingValues(horizontal = 6.dp, vertical = 0.dp), modifier = Modifier.heightIn(min = 44.dp)) { Text(text = if (expanded) store.t("queueCollapse") else store.t("queueShowMore", mapOf("n" to hiddenCount)), color = p.text2, fontSize = PebbleFont.caption) } }
                if (queueHeld && onResume != null) {
                    Button(
                        onClick = { if (resuming) return@Button; resuming = true; scope.launch { runCatching { onResume() }.onFailure { onError(it.message ?: store.t("sendFailed")) }; resuming = false } },
                        enabled = !resuming,
                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 2.dp),
                        colors = ButtonDefaults.buttonColors(containerColor = pal.accent, contentColor = pal.onAccent),
                        modifier = Modifier.heightIn(min = 44.dp),
                    ) { Text(store.t("sendResume"), fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold) }
                }
            }
        }
        visible.forEach { item -> val isUser = item.isUserItem
            val isInHandoff = isQueuedItemInHandoff(item = item, handoffIds = handoffIds, resuming = resuming)
            val isEditSaving = item.id in savingEditIds
            val editable = item.isEditable && !isInHandoff; val isEditing = editable && editingId == item.id; val isBusy = isInHandoff || isEditSaving; val steerLabel = if (running && !supportsSteer) { store.t("sendSteerQueuedFront") } else { store.t("queueSteerNow") }; val statusLabel = if (item.mode == "queued_front") { store.t("msgStatusQueuedFront") } else { store.t("queueItemQueued") }; val displayText = item.text.ifBlank { "[${item.mediaCount.coerceAtLeast(1)}]" }
            val actionRow: @Composable () -> Unit = {
                if (!isInHandoff) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(0.dp)) {
                        if (onSteerItem != null) {
                            IconButton(
                                onClick = {
                                    if (isBusy) return@IconButton
                                    if (editingId == item.id) { editingId = null; editDraft = "" }
                                    handoffIds = handoffIds + item.id
                                    scope.launch {
                                        runCatching { onSteerItem(item.id) }
                                            .onSuccess { appliedMode ->
                                                if (appliedMode?.trim()?.lowercase() == "queued_front") {
                                                    handoffIds = handoffIds - item.id
                                                }
                                            }
                                            .onFailure {
                                                handoffIds = handoffIds - item.id
                                                onError(it.message ?: store.t("sendFailed"))
                                            }
                                    }
                                },
                                enabled = !isBusy,
                            ) { Icon(painter = painterResource(PebbleIcons.ArrowUpward), contentDescription = steerLabel, tint = p.text2, modifier = Modifier.size(16.dp)) }
                        }
                        if (editable && onEditItem != null) {
                            IconButton(
                                onClick = { if (!isBusy) { editingId = item.id; editDraft = item.text } },
                                enabled = !isBusy,
                            ) { Icon(painter = painterResource(PebbleIcons.Tune), contentDescription = store.t("queueEdit"), tint = p.text2, modifier = Modifier.size(16.dp)) }
                        }
                        if (onDeleteItem != null) {
                            IconButton(
                                onClick = {
                                    if (isBusy) return@IconButton
                                    if (editingId == item.id) { editingId = null; editDraft = "" }
                                    handoffIds = handoffIds + item.id
                                    scope.launch {
                                        runCatching { onDeleteItem(item.id) }
                                            .onFailure {
                                                handoffIds = handoffIds - item.id
                                                onError(it.message ?: store.t("sendFailed"))
                                            }
                                    }
                                },
                                enabled = !isBusy,
                            ) { Icon(painter = painterResource(PebbleIcons.Close), contentDescription = store.t("queueDelete"), tint = p.text2, modifier = Modifier.size(16.dp)) }
                        }
                    }
                }
            }
            val editBlock: @Composable () -> Unit = {
                Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    OutlinedTextField(value = editDraft, onValueChange = { editDraft = it }, singleLine = true, placeholder = { Text(store.t("queueEditing"), fontSize = PebbleFont.secondary) }, modifier = Modifier.fillMaxWidth())
                    Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.End)) {
                        TextButton(
                            onClick = { editingId = null; editDraft = "" },
                            enabled = !isBusy,
                        ) { Text(store.t("queueCancelEdit"), fontSize = PebbleFont.caption) }
                        Button(
                            onClick = {
                                val trimmed = editDraft.trim()
                                if (trimmed.isEmpty() || onEditItem == null || isBusy) return@Button
                                savingEditIds = savingEditIds + item.id
                                scope.launch {
                                    runCatching { onEditItem(item.id, trimmed) }
                                        .onSuccess { editingId = null; editDraft = "" }
                                        .onFailure { onError(it.message ?: store.t("sendFailed")) }
                                    savingEditIds = savingEditIds - item.id
                                }
                            },
                            enabled = !isBusy && editDraft.trim().isNotEmpty(),
                            colors = ButtonDefaults.buttonColors(containerColor = pal.accent, contentColor = pal.onAccent),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                        ) { Text(store.t("queueSaveEdit"), fontSize = PebbleFont.caption) }
                    }
                }
            }
            if (subBotStyle) {
                val fill = if (isUser) pal.soft.copy(alpha = 0.65f) else p.s1.copy(alpha = 0.55f); val stroke = if (isUser) pal.collabInk.copy(alpha = 0.60f) else p.s3
                Column(modifier = Modifier .fillMaxWidth() .clip(RoundedCornerShape(12.dp)) .background(fill) .dashedBorder(color = stroke, cornerRadius = 12.dp) .padding(horizontal = 12.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) { Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { Box(modifier = Modifier.size(6.dp).background(p.busy, CircleShape)); Text(text = queuedSourceLabel(store, item), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1); Text(text = "· $statusLabel", color = p.mute, fontSize = PebbleFont.caption, maxLines = 1); Spacer(modifier = Modifier.weight(1f)); if (!isEditing) { actionRow() } }; if (isEditing) { editBlock() } else { Text(text = displayText, color = p.text, fontSize = PebbleFont.body, lineHeight = PebbleFont.body * 1.45f) } }
            } else {
                val corner = 20.dp; val hPad = if (inSidebar) 12.dp else if (compact) 14.dp else 16.dp; val vPad = if (inSidebar) 9.dp else 10.dp; val fill = if (isUser) { pal.soft.copy(alpha = 0.72f) } else { (p.card).copy(alpha = 0.65f) }; val stroke = if (isUser) pal.collabInk.copy(alpha = 0.60f) else p.s3; val maxWidthFraction = chatBubbleMaxWidthFraction(inSidebar, compact = compact, isUser = isUser); val maxBubbleWidth = chatBubbleMaxWidthCap(inSidebar)
                Column(modifier = Modifier.fillMaxWidth(), horizontalAlignment = if (isUser) Alignment.End else Alignment.Start, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    ChatBubbleRow(alignEnd = isUser, maxWidthFraction = maxWidthFraction, maxBubbleWidth = maxBubbleWidth) { Column(modifier = Modifier .clip(RoundedCornerShape(corner)) .background(fill) .dashedBorder(color = stroke, cornerRadius = corner) .padding(horizontal = hPad, vertical = vPad), verticalArrangement = Arrangement.spacedBy(6.dp)) { if (!isUser) { Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { Box(modifier = Modifier.size(6.dp).background(p.busy, CircleShape)); Text(text = queuedSourceLabel(store, item), color = p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold, maxLines = 1) } }; item.replyTo?.let { reply -> MessageReplyReferenceCard(store = store, reply = reply, botName = queuedSourceLabel(store, item), accentColor = pal.collabInk, onUserBubble = false) }; if (isEditing) { editBlock() } else { Text(text = displayText, color = p.text, fontSize = PebbleFont.body, lineHeight = PebbleFont.body * 1.45f) } } }
                    if (!isEditing) { Row(modifier = Modifier.padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) { if (isUser) { Box(modifier = Modifier.size(6.dp).background(p.busy, CircleShape)) }; Text(text = statusLabel, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1); actionRow() } }
                }
            }
        }
        wakeups.forEach { wakeup ->
            val isWakeupBusy = busyWakeupId == wakeup.id
            val statusText = wakeupStatusLabel(store, wakeup, nowMs)
            val wakeupActionRow: @Composable () -> Unit = {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(0.dp)) {
                    if (onFireWakeupNow != null) {
                        IconButton(
                            onClick = {
                                if (isWakeupBusy) return@IconButton
                                busyWakeupId = wakeup.id
                                scope.launch {
                                    runCatching { onFireWakeupNow(wakeup.id) }
                                        .onFailure { onError(it.message ?: store.t("sendFailed")) }
                                    busyWakeupId = null
                                }
                            },
                            enabled = !isWakeupBusy,
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.PlayArrow),
                                contentDescription = store.t("wakeupFireNow"),
                                tint = p.text2,
                                modifier = Modifier.size(16.dp),
                            )
                        }
                    }
                    if (onCancelWakeup != null) {
                        IconButton(
                            onClick = {
                                if (isWakeupBusy) return@IconButton
                                busyWakeupId = wakeup.id
                                scope.launch {
                                    runCatching { onCancelWakeup(wakeup.id) }
                                        .onFailure { onError(it.message ?: store.t("sendFailed")) }
                                    busyWakeupId = null
                                }
                            },
                            enabled = !isWakeupBusy,
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.Close),
                                contentDescription = store.t("wakeupCancel"),
                                tint = p.text2,
                                modifier = Modifier.size(16.dp),
                            )
                        }
                    }
                }
            }
            if (subBotStyle) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(p.card)
                        .dashedBorder(color = p.s3, cornerRadius = 12.dp)
                        .padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Icon(
                            painter = painterResource(PebbleIcons.Schedule),
                            contentDescription = null,
                            tint = p.mute,
                            modifier = Modifier.size(14.dp),
                        )
                        Text(
                            text = statusText,
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        wakeupActionRow()
                    }
                    if (wakeup.prompt.isNotBlank()) {
                        Text(
                            text = wakeup.prompt,
                            color = p.text,
                            fontSize = PebbleFont.body,
                            lineHeight = PebbleFont.body * 1.45f,
                        )
                    }
                }
            } else {
                val corner = 20.dp
                val hPad = if (inSidebar) 12.dp else if (compact) 14.dp else 16.dp
                val vPad = if (inSidebar) 9.dp else 10.dp
                val maxWidthFraction = chatBubbleMaxWidthFraction(inSidebar, compact = compact, isUser = true)
                val maxBubbleWidth = chatBubbleMaxWidthCap(inSidebar)
                Column(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalAlignment = Alignment.End,
                    verticalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    ChatBubbleRow(alignEnd = true, maxWidthFraction = maxWidthFraction, maxBubbleWidth = maxBubbleWidth) {
                        Column(
                            modifier = Modifier
                                .clip(RoundedCornerShape(corner))
                                .background(p.card)
                                .dashedBorder(color = p.s3, cornerRadius = corner)
                                .padding(horizontal = hPad, vertical = vPad),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Schedule),
                                    contentDescription = null,
                                    tint = p.mute,
                                    modifier = Modifier.size(14.dp),
                                )
                                Text(
                                    text = statusText,
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            if (wakeup.prompt.isNotBlank()) {
                                Text(
                                    text = wakeup.prompt,
                                    color = p.text,
                                    fontSize = PebbleFont.body,
                                    lineHeight = PebbleFont.body * 1.45f,
                                )
                            }
                        }
                    }
                    Row(
                        modifier = Modifier.padding(horizontal = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        wakeupActionRow()
                    }
                }
            }
        }
    }
}
