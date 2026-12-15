package ai.pebble.android.ui.chat

import android.content.Context
import android.graphics.BitmapFactory
import android.net.Uri
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.MentionCandidate
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingAttachment
import ai.pebble.android.data.SlashCommandItem
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatStamp
import ai.pebble.android.data.parseIsoInstant
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.BotTagBadge
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.pebbleMoodFor
import ai.pebble.android.ui.theme.StatusTextBanner
import ai.pebble.android.ui.theme.TagPill
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.time.Duration
import java.util.UUID
import androidx.compose.ui.res.painterResource
import ai.pebble.android.ui.theme.PebbleIcons


internal fun orderMessagesForDisplay(messages: List<ChatMessage>): List<ChatMessage> {
    val out = ArrayList<ChatMessage>(messages.size)
    fun hasEarlierSameTurn(beforeIdx: Int, turn: Int, session: String): Boolean {
        for (i in (beforeIdx - 1) downTo 0) {
            val m = out[i]
            if (m.role != "user" && m.role != "assistant" && m.role != "stage" && m.role != "card" && m.role != "bot_out" && m.role != "bot_in") {
                return false
            }
            val ms = m.sessionId.orEmpty()
            if (session.isNotEmpty() && ms.isNotEmpty() && ms != session) return false
            val mt = m.turn ?: 0
            if (mt == turn && (session.isEmpty() || ms == session || m.role == "user")) return true
            if (m.role == "user" && (mt > turn || mt == 0)) continue
            return false
        }
        return false
    }
    for (m in messages) {
        if (m.role == "agent_reply") {
            val mTurn = m.turn ?: 0
            val mSession = m.sessionId.orEmpty()
            if (mTurn <= 0) {
                out.add(m)
                continue
            }
            var idx = out.size
            while (idx > 0) {
                val prev = out[idx - 1]
                val prevTurn = prev.turn ?: 0
                val prevSession = prev.sessionId.orEmpty()
                if ((prev.role == "assistant" || prev.role == "stage" || prev.role == "card" || prev.role == "bot_out" || prev.role == "bot_in") &&
                    prevTurn == mTurn &&
                    prevSession == mSession
                ) {
                    idx -= 1
                    continue
                }
                if (prev.role == "user" && (mSession.isEmpty() || prevSession.isEmpty() || prevSession == mSession)) {
                    if (prevTurn > mTurn && (mSession.isEmpty() || prevSession == mSession)) {
                        idx -= 1
                        continue
                    }
                    if ((prevTurn == mTurn || prevTurn == 0) && hasEarlierSameTurn(idx - 1, mTurn, mSession)) {
                        idx -= 1
                        continue
                    }
                }
                break
            }
            out.add(idx, m)
        } else {
            out.add(m)
        }
    }
    return out
}

internal fun findLiveTurnInsertIndex(
    entries: List<TimelineEntry>,
    sessionId: String?,
    turn: Int?,
    queuedCount: Int = 0,
    liveStartedAtMs: Long = 0L,
): Int {
    if (entries.isEmpty()) return 0
    val targetSession = sessionId.orEmpty()
    val hasTurn = turn != null && turn > 0
    var remainingQueued = queuedCount.coerceAtLeast(0)
    if (!hasTurn && remainingQueued == 0 && liveStartedAtMs <= 0L) return entries.size

    fun sameSessionStrict(msg: ChatMessage): Boolean =
        targetSession.isEmpty() || msg.sessionId.orEmpty() == targetSession

    fun sameSession(msg: ChatMessage): Boolean =
        targetSession.isEmpty() || msg.sessionId.isNullOrEmpty() || msg.sessionId == targetSession

    fun isAfterLiveStart(msg: ChatMessage): Boolean {
        if (liveStartedAtMs <= 0L) return false
        val inst = parseIsoInstant(msg.createdAt) ?: return false
        return inst.toEpochMilli() - liveStartedAtMs > 100L
    }

    fun hasEarlierCurrentTurnEntry(beforeExclusive: Int): Boolean {
        for (i in (beforeExclusive - 1) downTo 0) {
            when (val prev = entries[i]) {
                is TimelineEntry.Collab -> {
                    val first = prev.items.firstOrNull() ?: continue
                    return hasTurn && sameSessionStrict(first) && (first.turn ?: 0) == turn
                }
                is TimelineEntry.Message -> {
                    val m = prev.msg
                    if (m.role != "user" && m.role != "assistant" && m.role != "stage" && m.role != "card") {
                        return false
                    }
                    if (!sameSession(m)) return false
                    if (!hasTurn) {
                        return m.role == "user"
                    }
                    val mTurn = m.turn ?: 0
                    if (mTurn == turn) return true
                    if (m.role == "user" && (mTurn > turn!! || mTurn == 0)) continue
                    return false
                }
            }
        }
        return false
    }

    var idx = entries.size
    while (idx > 0) {
        when (val prevEntry = entries[idx - 1]) {
            is TimelineEntry.Collab -> {
                val first = prevEntry.items.firstOrNull()
                if (hasTurn && first != null && sameSessionStrict(first) && (first.turn ?: 0) == turn) {
                    idx -= 1
                    continue
                }
                break
            }
            is TimelineEntry.Message -> {
                val msg = prevEntry.msg
                val msgTurn = msg.turn ?: 0
                when (msg.role) {
                    "assistant", "stage", "card" -> {
                        if (hasTurn && msgTurn == turn && sameSessionStrict(msg)) {
                            idx -= 1
                        } else {
                            break
                        }
                    }
                    "user" -> {
                        if (msg.steered == true) {
                            break
                        }
                        val strictlyFutureTurn = hasTurn && msgTurn > turn!! && sameSessionStrict(msg)
                        val matchesTurnOrNewer = !hasTurn || msgTurn == 0 || msgTurn >= turn!!
                        val queuedByTime = sameSession(msg) && matchesTurnOrNewer && isAfterLiveStart(msg)
                        val queuedByCount = remainingQueued > 0 && sameSession(msg) && matchesTurnOrNewer && hasEarlierCurrentTurnEntry(idx - 1)
                        if (strictlyFutureTurn || queuedByTime || queuedByCount) {
                            idx -= 1
                            if (remainingQueued > 0) remainingQueued -= 1
                        } else {
                            break
                        }
                    }
                    else -> break
                }
            }
        }
    }
    return idx
}

@Immutable
internal sealed interface TimelineEntry {
    val id: String
    val createdAt: String?
    val showStamp: Boolean
    val stampText: String
    val switchedSide: Boolean

    @Immutable
    data class Message(
        val msg: ChatMessage,
        override val showStamp: Boolean = false,
        override val stampText: String = "",
        override val switchedSide: Boolean = false,
    ) : TimelineEntry {
        override val id: String get() = msg.id
        override val createdAt: String? get() = msg.createdAt
    }

    @Immutable
    data class Collab(
        override val id: String,
        val peerId: String,
        val items: List<ChatMessage>,
        override val createdAt: String?,
        override val showStamp: Boolean = false,
        override val stampText: String = "",
        override val switchedSide: Boolean = false,
    ) : TimelineEntry
}

internal fun buildTimelineEntries(
    messages: List<ChatMessage>,
    showContextStats: Boolean,
): List<TimelineEntry> {
    val raw = ArrayList<TimelineEntry>(messages.size)
    for (m in orderMessagesForDisplay(messages)) {
        if (m.role == "context_rotation" && !showContextStats && m.rotation?.reason != "auto_compact") continue
        if (m.role == "bot_out" || m.role == "bot_in") {
            val rawPeer = if (m.role == "bot_out") m.to.orEmpty() else m.from.orEmpty()
            val peerId = rawPeer.removePrefix("bot:")
            val lastEntry = raw.lastOrNull()
            if (lastEntry is TimelineEntry.Collab && lastEntry.peerId == peerId) {
                raw[raw.lastIndex] = lastEntry.copy(items = lastEntry.items + m)
            } else {
                raw.add(TimelineEntry.Collab("collab_${m.id}", peerId, listOf(m), m.createdAt))
            }
        } else {
            raw.add(TimelineEntry.Message(m))
        }
    }
    if (raw.isEmpty()) return raw
    val out = ArrayList<TimelineEntry>(raw.size)
    var prevEntry: TimelineEntry? = null
    for (entry in raw) {
        val showStamp = shouldShowStamp(entry.createdAt, prevEntry?.createdAt)
        val stampText = if (showStamp) formatStamp(entry.createdAt) else ""
        val switchedSide = !showStamp && prevEntry != null && run {
            val a = timelineEntrySide(prevEntry)
            val b = timelineEntrySide(entry)
            a != TimelineSide.NEUTRAL && b != TimelineSide.NEUTRAL && a != b
        }
        val annotated = when (entry) {
            is TimelineEntry.Message -> entry.copy(
                showStamp = showStamp,
                stampText = stampText,
                switchedSide = switchedSide,
            )
            is TimelineEntry.Collab -> entry.copy(
                showStamp = showStamp,
                stampText = stampText,
                switchedSide = switchedSide,
            )
        }
        out.add(annotated)
        prevEntry = annotated
    }
    return out
}

@Immutable
private data class LiveTurnAnchor(
    val turnId: String,
    val sessionId: String?,
    val turn: Int?,
    val startedAt: Long,
)

private fun timelineEntryContentType(entry: TimelineEntry): String = when (entry) {
    is TimelineEntry.Collab -> "collab"
    is TimelineEntry.Message -> "msg_${entry.msg.role}"
}

@Composable
private fun LiveTurnSlot(
    store: PebbleStore,
    botId: String,
    bot: ai.pebble.android.data.BotStatus?,
    index: Int,
    waiting: Boolean,
    inSidebar: Boolean,
    compact: Boolean = false,
) {
    val liveTurn = store.liveTurns[botId] ?: return
    LiveTurnCard(
        store = store,
        liveTurn = liveTurn,
        inSidebar = inSidebar,
        compact = compact,
        expandKey = liveTurn.turnId.ifEmpty { "live_$botId" },
        botId = botId,
        avatarIndex = index,
        avatar = bot?.avatar,
        avatarColor = bot?.color,
        waiting = waiting,
    )
}

@Composable
internal fun ChatMessageList(
    store: PebbleStore,
    botId: String,
    bot: ai.pebble.android.data.BotStatus?,
    index: Int,
    botName: String,
    pal: ai.pebble.android.ui.theme.BotAccent,
    inDesktopSidebar: Boolean,
    compact: Boolean,
    listState: androidx.compose.foundation.lazy.LazyListState,
    timelineEntries: List<TimelineEntry>,
    botApprovals: List<ai.pebble.android.data.PendingApproval>,
    botQuestions: List<ai.pebble.android.data.PendingQuestion>,
    botSecrets: List<ai.pebble.android.data.PendingSecretRequest> = emptyList(),
    sendErr: String,
    isEmptyMessages: Boolean,
    isSyncingMessages: Boolean = false,
    showSyncIndicator: Boolean = false,
    onCollabClick: (String) -> Unit,
    onPreviewMedia: (MessageMedia) -> Unit,
    onOpenStageRef: (ai.pebble.android.data.StageRef) -> Unit = {},
    onReplyMessage: ((ChatMessage, String?) -> Unit)? = null,
    onSelectTextMessage: ((ChatMessage) -> Unit)? = null,
    onJumpToMessage: ((String) -> Unit)? = null,
    highlightEntryId: String? = null,
    highlightAlpha: () -> Float = { 0f },
    bottomContentPadding: androidx.compose.ui.unit.Dp = 112.dp,
    onLayoutSettled: () -> Unit = {},
    onQueueError: (String) -> Unit = {},
) {
    val p = LocalPalette.current
    val stageTaskIds = remember(timelineEntries) {
        buildSet {
            for (e in timelineEntries) {
                val m = (e as? TimelineEntry.Message)?.msg ?: continue
                val st = m.stage ?: continue
                if (m.role == "stage" && st.resolvedKind == ai.pebble.android.data.StageKind.TASK && !st.taskId.isNullOrBlank()) {
                    add(st.taskId)
                }
            }
        }
    }
    val botTasks = store.tasks[botId].orEmpty()
    val trailingLiveTasks = remember(botTasks, stageTaskIds) {
        botTasks.filter { tk ->
            tk.rippleId.isNullOrBlank() && isSubBotLive(tk.status) && tk.id !in stageTaskIds
        }
    }
    val queuedItems = bot?.queuedItems.orEmpty()
    val queuedCount = bot?.queued ?: 0
    val queueHeld = bot?.queueHeld == true
    val revealedQueue = rememberRevealedQueueState(
        items = queuedItems,
        queuedCount = queuedCount,
        queueHeld = queueHeld,
    )
    val hasQueued = queuedItems.isNotEmpty() || queuedCount > 0 || queueHeld
    val messagesIsEmpty = isEmptyMessages && trailingLiveTasks.isEmpty() && !hasQueued
    val highlightColor = p.sel
    fun Modifier.searchFlash(entryId: String): Modifier =
        if (entryId != highlightEntryId) this else drawBehind {
            val a = highlightAlpha()
            if (a > 0f) {
                drawRoundRect(color = highlightColor.copy(alpha = a), cornerRadius = CornerRadius(12.dp.toPx()))
            }
        }
    val hPad = chatHorizontalPadding(compact = compact, inDesktopSidebar = inDesktopSidebar)

    val isCompacting = bot?.compacting == true
    val liveAnchor by remember(store, botId, isCompacting) {
        derivedStateOf {
            if (isCompacting) {
                null
            } else {
                store.liveTurns[botId]?.let { LiveTurnAnchor(it.turnId, it.sessionId, it.turn, it.startedAt) }
            }
        }
    }
    var departingInterim by remember(botId) { mutableStateOf<DepartingInterimSnapshot?>(null) }
    var heldFinalMsgId by remember(botId) { mutableStateOf<String?>(null) }
    val latestTimelineEntries by rememberUpdatedState(timelineEntries)

    LaunchedEffect(botId, departingInterim?.key) {
        val snapKey = departingInterim?.key ?: return@LaunchedEffect
        kotlinx.coroutines.delay(950L)
        if (departingInterim?.key == snapKey) {
            heldFinalMsgId = null
            departingInterim = null
        }
    }

    LaunchedEffect(botId, isCompacting) {
        var cachedLive: ai.pebble.android.data.LiveTurn? = null
        var cachedMsgCount = 0
        var cachedLastAssistantId: String? = null
        snapshotFlow { if (isCompacting) null else store.liveTurns[botId] }.collect { currentLive ->
            val entries = latestTimelineEntries
            if (currentLive != null) {
                departingInterim = null
                heldFinalMsgId = null
                if (cachedLive?.turnId != currentLive.turnId) {
                    cachedMsgCount = entries.size
                    cachedLastAssistantId = entries.lastOrNull {
                        (it as? TimelineEntry.Message)?.msg?.role == "assistant"
                    }?.let { (it as TimelineEntry.Message).msg.id }
                }
                cachedLive = currentLive
            } else if (cachedLive != null) {
                val prev = cachedLive!!
                val prevText = prev.interimText.orEmpty().trim()
                if (prevText.isNotEmpty() && !isCompacting) {
                    var matchedFinalId: String? = null
                    for (i in entries.lastIndex downTo 0) {
                        val m = (entries[i] as? TimelineEntry.Message)?.msg ?: continue
                        if (m.role == "system" || m.role == "context_rotation") break
                        if (m.role == "assistant") {
                            if (m.id == cachedLastAssistantId) break
                            val sameTurn = prev.turn != null && prev.turn > 0 && m.turn == prev.turn &&
                                (prev.sessionId.isNullOrEmpty() || m.sessionId == prev.sessionId)
                            val newlyAdded = i >= cachedMsgCount &&
                                (prev.sessionId.isNullOrEmpty() || m.sessionId.isNullOrEmpty() || m.sessionId == prev.sessionId)
                            if (sameTurn || newlyAdded) {
                                matchedFinalId = m.id
                            }
                            break
                        }
                    }
                    if (prev.interimKind == "prose" && matchedFinalId != null) {
                        heldFinalMsgId = null
                        departingInterim = null
                    } else {
                        heldFinalMsgId = matchedFinalId
                        val lt = prev.lastTool.orEmpty()
                        departingInterim = DepartingInterimSnapshot(
                            key = "${prev.turnId}_${UUID.randomUUID()}",
                            kind = prev.interimKind.orEmpty().ifEmpty { "prose" },
                            text = prevText,
                            plan = prev.plan,
                            shimmer = if (lt.isNotEmpty()) {
                                store.t("callingTool", mapOf("tool" to lt))
                            } else {
                                store.t("thinking")
                            },
                            sessionId = prev.sessionId,
                            turn = prev.turn,
                            startedAt = prev.startedAt,
                        )
                    }
                }
                cachedLive = null
            }
        }
    }

    val visibleEntries = remember(timelineEntries, heldFinalMsgId, departingInterim != null) {
        val heldId = heldFinalMsgId
        if (heldId == null || departingInterim == null) {
            timelineEntries
        } else {
            timelineEntries.filterNot { entry ->
                entry is TimelineEntry.Message &&
                    entry.msg.role == "assistant" &&
                    heldId == entry.msg.id
            }
        }
    }
    val hasInlineLive = liveAnchor != null && !isCompacting
    val hasInlineDeparting = !hasInlineLive && departingInterim != null && !isCompacting
    val hasInlineFallbackBusy = !hasInlineLive && !hasInlineDeparting && !isCompacting && bot?.isBusy == true
    val waitingHuman = botApprovals.isNotEmpty() || botQuestions.isNotEmpty() || botSecrets.isNotEmpty()
    val liveInsertIdx = remember(visibleEntries, hasInlineLive, hasInlineDeparting, liveAnchor, departingInterim) {
        when {
            hasInlineLive -> findLiveTurnInsertIndex(
                entries = visibleEntries,
                sessionId = liveAnchor!!.sessionId,
                turn = liveAnchor!!.turn,
                queuedCount = 0,
                liveStartedAtMs = liveAnchor!!.startedAt,
            )
            hasInlineDeparting -> findLiveTurnInsertIndex(
                entries = visibleEntries,
                sessionId = departingInterim!!.sessionId,
                turn = departingInterim!!.turn,
                queuedCount = 0,
                liveStartedAtMs = departingInterim!!.startedAt,
            )
            else -> visibleEntries.size
        }
    }
    val entriesBeforeLive = remember(visibleEntries, liveInsertIdx) {
        if (liveInsertIdx < visibleEntries.size) visibleEntries.subList(0, liveInsertIdx) else visibleEntries
    }
    val entriesAfterLive = remember(visibleEntries, liveInsertIdx) {
        if (liveInsertIdx < visibleEntries.size) visibleEntries.subList(liveInsertIdx, visibleEntries.size) else emptyList()
    }

    LazyColumn(
        state = listState,
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(
            start = hPad,
            end = hPad,
            top = 12.dp,
            bottom = bottomContentPadding,
        ),
        verticalArrangement = Arrangement.spacedBy(6.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        if (messagesIsEmpty) {
            item(key = "empty_state", contentType = "empty_state") {
                if (isSyncingMessages) {
                    Column(
                        modifier = Modifier
                            .widthIn(max = ChatThreadMaxWidth)
                            .fillMaxWidth()
                            .padding(top = 80.dp, bottom = 20.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        CircularProgressIndicator(
                            modifier = Modifier.size(24.dp),
                            strokeWidth = 2.5.dp,
                            color = p.mute,
                        )
                        Text(
                            text = store.t("loading"),
                            color = p.mute,
                            fontSize = PebbleFont.secondary,
                            textAlign = TextAlign.Center,
                        )
                    }
                } else {
                    Column(
                        modifier = Modifier
                            .widthIn(max = ChatThreadMaxWidth)
                            .fillMaxWidth()
                            .padding(top = 40.dp, bottom = 20.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        BotAvatar(
                            id = botId,
                            size = 72.dp,
                            index = index,
                            avatar = bot?.avatar,
                            color = bot?.color,
                            interactive = true,
                        )
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(botName, color = p.text, fontSize = PebbleFont.hero, fontWeight = FontWeight.Bold)
                            val heroTag = bot?.trimmedTag.orEmpty()
                            if (heroTag.isNotEmpty()) {
                                BotTagBadge(tag = heroTag)
                            }
                        }
                        Text(
                            text = bot?.description?.takeIf { it.isNotEmpty() } ?: store.t("emptyChatHint"),
                            color = p.text2,
                            fontSize = PebbleFont.body,
                            textAlign = TextAlign.Center,
                        )
                    }
                }
            }
        }

        itemsIndexed(
            items = entriesBeforeLive,
            key = { _, e -> e.id },
            contentType = { _, e -> timelineEntryContentType(e) },
        ) { _, entry ->
            Column(
                modifier = Modifier
                    .widthIn(max = ChatThreadMaxWidth)
                    .fillMaxWidth()
                    .padding(top = if (entry.switchedSide) 6.dp else 0.dp)
                    .searchFlash(entry.id),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                if (entry.showStamp) {
                    Text(
                        text = entry.stampText.ifEmpty { formatStamp(entry.createdAt) },
                        color = p.mute,
                        fontSize = PebbleFont.secondary,
                        textAlign = TextAlign.Center,
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(top = 6.dp, bottom = 2.dp),
                    )
                }
                when (entry) {
                    is TimelineEntry.Collab -> {
                        val peerIdx = store.bots.indexOfFirst { it.id == entry.peerId }
                        val peerBot = if (peerIdx >= 0) store.bots[peerIdx] else null
                        val peerName = peerBot?.displayName ?: entry.peerId
                        val peerPal = p.bot(entry.peerId, peerIdx.coerceAtLeast(0), peerBot?.color)
                        Surface(
                            color = peerPal.collabBg,
                            shape = CircleShape,
                            modifier = Modifier
                                .clip(CircleShape)
                                .clickable {
                                    if (entry.peerId.isNotEmpty()) onCollabClick(entry.peerId)
                                },
                        ) {
                            Row(
                                modifier = Modifier.padding(horizontal = 12.dp, vertical = 7.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                BotAvatar(
                                    id = entry.peerId,
                                    size = 16.dp,
                                    index = peerIdx,
                                    avatar = peerBot?.avatar,
                                    color = peerBot?.color,
                                )
                                Text(
                                    text = "${store.t("collabWith", mapOf("peer" to peerName))} · ${store.t("collabCount", mapOf("count" to entry.items.size))}",
                                    color = peerPal.collabInk,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.SemiBold,
                                )
                                Icon(painterResource( PebbleIcons.ChevronRight),
                                    contentDescription = null,
                                    tint = peerPal.collabInk.copy(alpha = 0.75f),
                                    modifier = Modifier.size(16.dp),
                                )
                            }
                        }
                    }
                    is TimelineEntry.Message -> {
                        MessageBubble(
                            store = store,
                            msg = entry.msg,
                            soft = pal.soft,
                            onPreviewMedia = onPreviewMedia,
                            botId = botId,
                            botName = botName,
                            accentColor = pal.accent,
                            inSidebar = inDesktopSidebar,
                            compact = compact,
                            suppressedTaskFooterIds = stageTaskIds,
                            onOpenStageRef = onOpenStageRef,
                            onReply = onReplyMessage,
                            onSelectText = onSelectTextMessage,
                            onJumpToMessage = onJumpToMessage,
                        )
                    }
                }
            }
        }

        if (hasInlineLive && liveInsertIdx < visibleEntries.size) {
            item(key = "busy_indicator", contentType = "live_turn") {
                Box(
                    modifier = Modifier
                        .widthIn(max = ChatThreadMaxWidth)
                        .fillMaxWidth()
                        .padding(vertical = 4.dp),
                    contentAlignment = Alignment.CenterStart,
                ) {
                    LiveTurnSlot(
                        store = store,
                        botId = botId,
                        bot = bot,
                        index = index,
                        waiting = waitingHuman,
                        inSidebar = inDesktopSidebar,
                        compact = compact,
                    )
                }
            }
        } else if (hasInlineDeparting && liveInsertIdx < visibleEntries.size) {
            val snap = departingInterim!!
            item(key = "departing_${snap.key}", contentType = "departing_interim") {
                Box(
                    modifier = Modifier
                        .widthIn(max = ChatThreadMaxWidth)
                        .fillMaxWidth()
                        .padding(vertical = 4.dp),
                    contentAlignment = Alignment.CenterStart,
                ) {
                    DepartingInterimVapor(
                        store = store,
                        snapshot = snap,
                        inSidebar = inDesktopSidebar,
                        compact = compact,
                        onSwap = {
                            heldFinalMsgId = null
                            onLayoutSettled()
                        },
                        onDone = {
                            heldFinalMsgId = null
                            departingInterim = null
                            onLayoutSettled()
                        },
                    )
                }
            }
        } else if (hasInlineFallbackBusy && liveInsertIdx < visibleEntries.size) {
            item(key = "busy_indicator", contentType = "busy_fallback") {
                Row(
                    modifier = Modifier
                        .widthIn(max = ChatThreadMaxWidth)
                        .fillMaxWidth()
                        .padding(vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    val tool = store.tools[botId].orEmpty()
                    BotAvatar(
                        id = botId,
                        size = 24.dp,
                        index = index,
                        avatar = bot?.avatar,
                        color = bot?.color,
                        showBusyDot = false,
                        mood = pebbleMoodFor(tool, "", waitingHuman),
                    )
                    Text(
                        text = if (tool.isNotEmpty()) {
                            store.t("callingTool", mapOf("tool" to tool))
                        } else {
                            store.t("processing")
                        },
                        color = p.busyInk,
                        fontSize = PebbleFont.body,
                    )
                }
            }
        }

        if (entriesAfterLive.isNotEmpty()) {
            itemsIndexed(
                items = entriesAfterLive,
                key = { _, e -> e.id },
                contentType = { _, e -> timelineEntryContentType(e) },
            ) { _, entry ->
                Column(
                    modifier = Modifier
                        .widthIn(max = ChatThreadMaxWidth)
                        .fillMaxWidth()
                        .padding(top = if (entry.switchedSide) 6.dp else 0.dp)
                        .searchFlash(entry.id),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (entry.showStamp) {
                        Text(
                            text = entry.stampText.ifEmpty { formatStamp(entry.createdAt) },
                            color = p.mute,
                            fontSize = PebbleFont.secondary,
                            textAlign = TextAlign.Center,
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(top = 6.dp, bottom = 2.dp),
                        )
                    }
                    when (entry) {
                        is TimelineEntry.Collab -> {
                            val peerIdx = store.bots.indexOfFirst { it.id == entry.peerId }
                            val peerBot = if (peerIdx >= 0) store.bots[peerIdx] else null
                            val peerName = peerBot?.displayName ?: entry.peerId
                            val peerPal = p.bot(entry.peerId, peerIdx.coerceAtLeast(0), peerBot?.color)
                            Surface(
                                color = peerPal.collabBg,
                                shape = CircleShape,
                                modifier = Modifier
                                    .clip(CircleShape)
                                    .clickable {
                                        if (entry.peerId.isNotEmpty()) onCollabClick(entry.peerId)
                                    },
                            ) {
                                Row(
                                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 7.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    BotAvatar(
                                        id = entry.peerId,
                                        size = 16.dp,
                                        index = peerIdx,
                                        avatar = peerBot?.avatar,
                                        color = peerBot?.color,
                                    )
                                    Text(
                                        text = "${store.t("collabWith", mapOf("peer" to peerName))} · ${store.t("collabCount", mapOf("count" to entry.items.size))}",
                                        color = peerPal.collabInk,
                                        fontSize = PebbleFont.secondary,
                                        fontWeight = FontWeight.SemiBold,
                                    )
                                    Icon(
                                        painterResource(PebbleIcons.ChevronRight),
                                        contentDescription = null,
                                        tint = peerPal.collabInk.copy(alpha = 0.75f),
                                        modifier = Modifier.size(16.dp),
                                    )
                                }
                            }
                        }
                        is TimelineEntry.Message -> {
                            MessageBubble(
                                store = store,
                                msg = entry.msg,
                                soft = pal.soft,
                                onPreviewMedia = onPreviewMedia,
                                botId = botId,
                                botName = botName,
                                accentColor = pal.accent,
                                inSidebar = inDesktopSidebar,
                                compact = compact,
                                suppressedTaskFooterIds = stageTaskIds,
                                onOpenStageRef = onOpenStageRef,
                                onReply = onReplyMessage,
                                onSelectText = onSelectTextMessage,
                                onJumpToMessage = onJumpToMessage,
                            )
                        }
                    }
                }
            }
        }

        if (isCompacting) {
            item(key = "compacting_indicator", contentType = "compacting") {
                Row(
                    modifier = Modifier
                        .widthIn(max = ChatThreadMaxWidth)
                        .fillMaxWidth()
                        .padding(vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    BotAvatar(
                        id = botId,
                        size = 24.dp,
                        index = index,
                        avatar = bot?.avatar,
                        color = bot?.color,
                        busy = true,
                    )
                    Text(
                        text = store.t("ctxCompactingStatus"),
                        color = p.busyInk,
                        fontSize = PebbleFont.body,
                    )
                }
            }
        } else if (liveAnchor != null) {
            if (liveInsertIdx >= visibleEntries.size) {
                item(key = "busy_indicator", contentType = "live_turn") {
                    Box(
                        modifier = Modifier
                            .widthIn(max = ChatThreadMaxWidth)
                            .fillMaxWidth()
                            .padding(vertical = 4.dp),
                        contentAlignment = Alignment.CenterStart,
                    ) {
                        LiveTurnSlot(
                            store = store,
                            botId = botId,
                            bot = bot,
                            index = index,
                            waiting = waitingHuman,
                            inSidebar = inDesktopSidebar,
                            compact = compact,
                        )
                    }
                }
            }
        } else if (departingInterim != null) {
            if (liveInsertIdx >= visibleEntries.size) {
                val snap = departingInterim!!
                item(key = "departing_${snap.key}", contentType = "departing_interim") {
                    Box(
                        modifier = Modifier
                            .widthIn(max = ChatThreadMaxWidth)
                            .fillMaxWidth()
                            .padding(vertical = 4.dp),
                        contentAlignment = Alignment.CenterStart,
                    ) {
                        DepartingInterimVapor(
                            store = store,
                            snapshot = snap,
                            inSidebar = inDesktopSidebar,
                            compact = compact,
                            onSwap = {
                                heldFinalMsgId = null
                                onLayoutSettled()
                            },
                            onDone = {
                                heldFinalMsgId = null
                                departingInterim = null
                                onLayoutSettled()
                            },
                        )
                    }
                }
            }
        } else if (bot?.isBusy == true && liveInsertIdx >= visibleEntries.size) {
            item(key = "busy_indicator", contentType = "busy_fallback") {
                Row(
                    modifier = Modifier
                        .widthIn(max = ChatThreadMaxWidth)
                        .fillMaxWidth()
                        .padding(vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    val tool = store.tools[botId].orEmpty()
                    BotAvatar(
                        id = botId,
                        size = 24.dp,
                        index = index,
                        avatar = bot.avatar,
                        color = bot.color,
                        showBusyDot = false,
                        mood = pebbleMoodFor(tool, "", waitingHuman),
                    )
                    Text(
                        text = if (tool.isNotEmpty()) {
                            store.t("callingTool", mapOf("tool" to tool))
                        } else {
                            store.t("processing")
                        },
                        color = p.busyInk,
                        fontSize = PebbleFont.body,
                    )
                }
            }
        }

        trailingLiveTasks.forEach { tk ->
            item(key = "live_task_${tk.id}", contentType = "live_task") {
                Box(
                    modifier = Modifier.widthIn(max = ChatThreadMaxWidth).fillMaxWidth(),
                    contentAlignment = Alignment.CenterStart,
                ) {
                    SubBotTimelineCard(
                        store = store,
                        botId = botId,
                        task = tk,
                        inSidebar = inDesktopSidebar,
                        onOpenStageRef = onOpenStageRef,
                    )
                }
            }
        }

        botApprovals.forEach { apr ->
            item(key = "apr_${apr.id}", contentType = "approval") {
                Box(modifier = Modifier.widthIn(max = ChatThreadMaxWidth).fillMaxWidth()) {
                    ApprovalCardView(store = store, approval = apr, pal = pal)
                }
            }
        }

        botQuestions.forEach { q ->
            item(key = "q_${q.id}", contentType = "question") {
                Box(modifier = Modifier.widthIn(max = ChatThreadMaxWidth).fillMaxWidth()) {
                    QuestionCardView(store = store, question = q, pal = pal)
                }
            }
        }

        botSecrets.forEach { sec ->
            item(key = "sec_${sec.id}", contentType = "secret") {
                Box(modifier = Modifier.widthIn(max = ChatThreadMaxWidth).fillMaxWidth()) {
                    SecretRequestCardView(
                        store = store,
                        request = sec,
                        showTaskOrigin = true,
                        inSidebar = inDesktopSidebar,
                        onOpenStageRef = onOpenStageRef,
                    )
                }
            }
        }

        if (revealedQueue.hasVisible) {
            item(key = "queued_bubbles", contentType = "queued") {
                Box(modifier = Modifier.widthIn(max = ChatThreadMaxWidth).fillMaxWidth()) {
                    QueuedTray(
                        store = store,
                        items = queuedItems,
                        queuedCount = queuedCount,
                        queueHeld = queueHeld,
                        running = bot?.isBusy == true || bot?.compacting == true,
                        supportsSteer = bot?.supportsSteer == true,
                        pal = pal,
                        inSidebar = inDesktopSidebar,
                        compact = compact,
                        onResume = { store.resumeBotQueue(botId) },
                        onSteerItem = { itemId -> store.steerBotQueueItem(botId, itemId) },
                        onEditItem = { itemId, text -> store.updateBotQueueItem(botId, itemId, text) },
                        onDeleteItem = { itemId -> store.deleteBotQueueItem(botId, itemId) },
                        onError = onQueueError,
                        revealedOverride = revealedQueue,
                    )
                }
            }
        }

        if (sendErr.isNotEmpty()) {
            item(key = "send_err", contentType = "send_err") {
                Box(modifier = Modifier.widthIn(max = ChatThreadMaxWidth).fillMaxWidth()) {
                    StatusTextBanner(text = sendErr, error = true)
                }
            }
        }

        if (showSyncIndicator && !messagesIsEmpty) {
            item(key = "sync_indicator", contentType = "sync_indicator") {
                Row(
                    modifier = Modifier
                        .widthIn(max = ChatThreadMaxWidth)
                        .fillMaxWidth()
                        .padding(vertical = 6.dp),
                    horizontalArrangement = Arrangement.Center,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    CircularProgressIndicator(
                        modifier = Modifier.size(14.dp),
                        strokeWidth = 2.dp,
                        color = p.mute,
                    )
                    Spacer(Modifier.size(6.dp))
                    Text(
                        text = store.t("loading"),
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                    )
                }
            }
        }

        item(key = "bottom_pad", contentType = "spacer") {
            Spacer(Modifier.height(4.dp))
        }
    }
}

private enum class TimelineSide { USER, BOT, NEUTRAL }

private fun timelineEntrySide(entry: TimelineEntry): TimelineSide = when (entry) {
    is TimelineEntry.Collab -> TimelineSide.BOT
    is TimelineEntry.Message -> when (entry.msg.role) {
        "user", "bot_out" -> TimelineSide.USER
        "assistant", "agent_reply", "bot_in", "stage", "card" -> TimelineSide.BOT
        else -> if (entry.msg.from == "command") TimelineSide.BOT else TimelineSide.NEUTRAL
    }
}

private fun shouldShowStamp(cur: String?, prev: String?): Boolean {
    if (prev == null) return true
    val a = parseIsoInstant(cur) ?: return false
    val b = parseIsoInstant(prev) ?: return false
    return Duration.between(b, a).seconds > 300
}
